package dotnet

import (
	"context"
	"debug/pe"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yaklang/reify/schema"
)

// Disasm decodes CIL instructions for one or all managed methods in a .NET PE
// assembly and populates the unified schema disassembly and instructions[] list.
func Disasm(ctx context.Context, path string, o Options) (*schema.Report, error) {
	return Lift(ctx, path, "asm", o)
}

// Lift decodes CIL method bodies and lifts them to IL disassembly (asm),
// evaluation-stack SSA IR (ssair), C# source (source), or all three (all).
func Lift(ctx context.Context, path, mode string, o Options) (*schema.Report, error) {
	started := time.Now()
	cmd := "lift"
	if mode == "asm" {
		cmd = "disasm"
	}
	if mode == "" {
		mode = "source"
	}
	report := schema.New(cmd)
	report.Backend = schema.BackendDotNet
	report.Kind = schema.KindDotNet
	report.Format = "pe-dotnet"

	if err := ctx.Err(); err != nil {
		return report, err
	}
	asm, err := parseAssemblyContext(ctx, path)
	if err != nil {
		return report, err
	}
	fillCommonMeta(report, asm)
	report.Sections = asm.sections

	selected, err := asm.selectMethods(o.Function, o.Address)
	if err != nil {
		return report, err
	}
	if len(selected) == 0 {
		return report, fmt.Errorf("dotnet: no matching managed methods found")
	}

	f, err := os.Open(path)
	if err != nil {
		return report, err
	}
	defer f.Close()
	pf, err := pe.NewFile(f)
	if err != nil {
		return report, fmt.Errorf("dotnet: reopen PE: %w", err)
	}
	defer pf.Close()

	var disasmText strings.Builder
	var ssaText strings.Builder
	var csharpText strings.Builder
	var instructions []schema.Instruction
	var liftedFuncs []schema.Function
	totalBlocks := 0
	totalValues := 0

	for _, mIdx := range selected {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		m := asm.methods[mIdx]
		if m.rva == 0 {
			if o.Function != "" || o.Address != "" {
				return report, fmt.Errorf("dotnet: method %s has no IL body (RVA=0)", m.qualifiedName())
			}
			continue
		}
		body, decErr := asm.decodeMethodBody(f, pf, mIdx)
		if decErr != nil {
			report.AddDiagnostic("warning", "cil-decode-error", decErr.Error())
			if o.Function != "" || o.Address != "" {
				return report, decErr
			}
			continue
		}
		for _, d := range body.Diagnostics {
			report.AddDiagnostic("warning", "cil-decode", d)
		}

		fnAddr := asm.imageBase + uint64(body.CodeRVA)
		fnName := m.qualifiedName()
		liftedFuncs = append(liftedFuncs, schema.Function{
			ID:         formatCILTokenID(m.token, fnName),
			Name:       fnName,
			Address:    fnAddr,
			Size:       uint64(body.CodeSize),
			Source:     "cil_metadata",
			Trusted:    true,
			Confidence: "exact",
			Mode:       "cil",
		})

		// Render IL disassembly
		if mode == "asm" || mode == "all" {
			fmt.Fprintf(&disasmText, "// %s (token=0x%08x maxstack=%d code=%d bytes)\n", fnName, m.token, body.MaxStack, body.CodeSize)
			for _, ins := range body.Insns {
				text := ins.Mnemonic
				if ins.OperandStr != "" {
					text += " " + ins.OperandStr
				}
				fmt.Fprintf(&disasmText, "IL_%04x: %-14s %s\n", ins.Offset, formatHexBytes(ins.Raw), text)
				instructions = append(instructions, schema.Instruction{
					Address:      fnAddr + uint64(ins.Offset),
					Bytes:        formatHexBytes(ins.Raw),
					Text:         text,
					Function:     fnAddr,
					FunctionName: fnName,
				})
			}
			for _, eh := range body.EHClauses {
				if eh.Kind == EHClauseCatch {
					fmt.Fprintf(&disasmText, ".try IL_%04x..IL_%04x catch %s handler IL_%04x..IL_%04x\n",
						eh.TryOffset, eh.TryOffset+eh.TryLength, eh.CatchType, eh.HandlerOffset, eh.HandlerOffset+eh.HandlerLength)
				} else {
					fmt.Fprintf(&disasmText, ".try IL_%04x..IL_%04x %s handler IL_%04x..IL_%04x\n",
						eh.TryOffset, eh.TryOffset+eh.TryLength, eh.Kind, eh.HandlerOffset, eh.HandlerOffset+eh.HandlerLength)
				}
			}
			disasmText.WriteByte('\n')
		}

		// Lift evaluation stack -> SSA IR & structured C# source
		if mode == "ssair" || mode == "lowir" || mode == "source" || mode == "all" {
			lifted := asm.liftMethodToSSA(body)
			totalBlocks += len(lifted.blocks)
			totalValues += lifted.valueCount
			if mode == "ssair" || mode == "lowir" || mode == "all" {
				ssaText.WriteString(lifted.renderSSA())
				ssaText.WriteByte('\n')
			}
			if mode == "source" || mode == "all" {
				csharpText.WriteString(lifted.renderCSharp())
				csharpText.WriteByte('\n')
			}
		}
	}

	report.Functions = liftedFuncs
	if mode == "asm" || mode == "all" {
		report.Disassembly = disasmText.String()
		report.Instructions = instructions
	}
	if mode == "ssair" || mode == "lowir" || mode == "all" {
		report.SSAIR = ssaText.String()
	}
	if mode == "source" || mode == "all" {
		report.Source = csharpText.String()
	}
	report.Stats = &schema.Stats{
		Sections:          len(asm.sections),
		FunctionsTotal:    len(asm.methods),
		FunctionsReturned: len(liftedFuncs),
		Instructions:      len(instructions),
		LowIRFunctions:    len(liftedFuncs),
		LowIRBlocks:       totalBlocks,
		LowIRValues:       totalValues,
		ElapsedMS:         time.Since(started).Milliseconds(),
	}
	return report, nil
}

func (a *assembly) selectMethods(funcName, addrStr string) ([]int, error) {
	if addrStr != "" {
		addr, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(addrStr), "@"), 0, 64)
		if err != nil {
			return nil, fmt.Errorf("dotnet: invalid address %q", addrStr)
		}
		for i, m := range a.methods {
			if m.rva != 0 && (a.imageBase+uint64(m.rva) == addr || uint64(m.rva) == addr || uint64(m.token) == addr) {
				return []int{i}, nil
			}
		}
		return nil, fmt.Errorf("dotnet: no managed method at 0x%x", addr)
	}
	if funcName != "" {
		want := strings.TrimSpace(funcName)
		var exact, short []int
		for i, m := range a.methods {
			q := m.qualifiedName()
			if q == want || strings.EqualFold(q, want) || fmt.Sprintf("0x%08x", m.token) == strings.ToLower(want) {
				exact = append(exact, i)
			} else if m.name == want || strings.EqualFold(m.name, want) {
				short = append(short, i)
			}
		}
		if len(exact) > 0 {
			return exact, nil
		}
		if len(short) > 0 {
			return short, nil
		}
		return nil, fmt.Errorf("dotnet: managed method %q not found", funcName)
	}
	// Whole assembly: select up to 200 methods with IL bodies.
	var all []int
	for i, m := range a.methods {
		if m.rva != 0 {
			all = append(all, i)
			if len(all) >= 200 {
				break
			}
		}
	}
	return all, nil
}

func formatHexBytes(raw []byte) string {
	var sb strings.Builder
	for i, b := range raw {
		if i > 0 {
			sb.WriteByte(' ')
		}
		fmt.Fprintf(&sb, "%02x", b)
	}
	return sb.String()
}

// --- Evaluation Stack -> SSA IR & Structured C# Decompiler ------------------

type ssaBlock struct {
	id         int
	startOff   uint32
	endOff     uint32
	insns      []CILInsn
	preds      []int
	succs      []int
	ssaLines   []string
	csStmts    []string
	termCond   string
	termTrue   int
	termFalse  int
	termJump   int
	termSwitch *cilSwitchTerm
	entryStack []string
	exitStack  []string
	hasReturn  bool
	hasThrow   bool
	hasEndFin  bool
	isLeave    bool
	leaveTgt   int
}

type cilSwitchTerm struct {
	expr    string
	targets []int
	defTgt  int
}

type liftedCILMethod struct {
	asm        *assembly
	body       *CILMethodBody
	blocks     []*ssaBlock
	offToBlock map[uint32]int
	valueCount int
	localUsed  map[int]bool
}

func (a *assembly) liftMethodToSSA(body *CILMethodBody) *liftedCILMethod {
	lm := &liftedCILMethod{
		asm:        a,
		body:       body,
		offToBlock: make(map[uint32]int),
		localUsed:  make(map[int]bool),
	}
	if len(body.Insns) == 0 {
		return lm
	}

	// 1. Identify basic block leaders (offset 0, branch/switch/leave targets,
	//    post-terminator fallthroughs, and EH try/handler boundaries).
	leaders := map[uint32]bool{body.Insns[0].Offset: true}
	validOff := make(map[uint32]bool, len(body.Insns))
	for _, ins := range body.Insns {
		validOff[ins.Offset] = true
	}
	for i, ins := range body.Insns {
		for _, t := range ins.Targets {
			if validOff[t] {
				leaders[t] = true
			}
		}
		if isCILBlockEnd(ins.Op) && i+1 < len(body.Insns) {
			leaders[body.Insns[i+1].Offset] = true
		}
	}
	for _, eh := range body.EHClauses {
		for _, off := range []uint32{eh.TryOffset, eh.TryOffset + eh.TryLength, eh.HandlerOffset, eh.HandlerOffset + eh.HandlerLength} {
			if validOff[off] {
				leaders[off] = true
			}
		}
	}

	var leaderList []uint32
	for off := range leaders {
		if validOff[off] {
			leaderList = append(leaderList, off)
		}
	}
	sort.Slice(leaderList, func(i, j int) bool { return leaderList[i] < leaderList[j] })

	for idx, off := range leaderList {
		lm.offToBlock[off] = idx
		lm.blocks = append(lm.blocks, &ssaBlock{
			id:        idx,
			startOff:  off,
			termTrue:  -1,
			termFalse: -1,
			termJump:  -1,
			leaveTgt:  -1,
		})
	}
	curIdx := 0
	for _, ins := range body.Insns {
		if bid, ok := lm.offToBlock[ins.Offset]; ok {
			curIdx = bid
		}
		b := lm.blocks[curIdx]
		b.insns = append(b.insns, ins)
		b.endOff = ins.Offset + ins.Size
	}

	// Catch handlers start with the caught exception object on the evaluation stack.
	catchHandlerEntry := make(map[uint32]string)
	for _, eh := range body.EHClauses {
		if eh.Kind == EHClauseCatch {
			catchHandlerEntry[eh.HandlerOffset] = eh.CatchType
		}
	}

	// 2. Simulate the evaluation stack in RPO/block order, producing SSA values
	//    and structured C# statements for every basic block.
	incomingStacks := make(map[int][][]string)
	for _, b := range lm.blocks {
		var stack []string
		if catchType, isCatch := catchHandlerEntry[b.startOff]; isCatch {
			exVar := lm.newVal()
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = catch_exception %s", exVar, catchType))
			stack = append(stack, "ex")
		} else if preds := incomingStacks[b.id]; len(preds) == 1 {
			stack = append(stack, preds[0]...)
		} else if len(preds) > 1 {
			// Merge evaluation stacks from multiple predecessors with SSA phi nodes.
			minDepth := len(preds[0])
			for _, ps := range preds[1:] {
				if len(ps) < minDepth {
					minDepth = len(ps)
				}
			}
			for slot := 0; slot < minDepth; slot++ {
				same := true
				first := preds[0][slot]
				for _, ps := range preds[1:] {
					if ps[slot] != first {
						same = false
						break
					}
				}
				if same {
					stack = append(stack, first)
				} else {
					phi := lm.newVal()
					var arms []string
					for _, ps := range preds {
						arms = append(arms, ps[slot])
					}
					b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = phi(%s)", phi, strings.Join(arms, ", ")))
					stack = append(stack, phi)
				}
			}
		}
		b.entryStack = append([]string(nil), stack...)
		lm.simulateBlock(b, &stack)
		b.exitStack = append([]string(nil), stack...)

		// Record fallthrough edge if block does not end in an unconditional transfer.
		if !b.hasReturn && !b.hasThrow && !b.hasEndFin && !b.isLeave && b.termJump < 0 && b.termTrue < 0 && b.termSwitch == nil {
			if b.id+1 < len(lm.blocks) {
				b.termJump = b.id + 1
			}
		}
		propagate := func(tgt int) {
			if tgt >= 0 && tgt < len(lm.blocks) {
				b.succs = append(b.succs, tgt)
				lm.blocks[tgt].preds = append(lm.blocks[tgt].preds, b.id)
				incomingStacks[tgt] = append(incomingStacks[tgt], append([]string(nil), b.exitStack...))
			}
		}
		if b.termJump >= 0 {
			propagate(b.termJump)
		}
		if b.termTrue >= 0 {
			propagate(b.termTrue)
		}
		if b.termFalse >= 0 {
			propagate(b.termFalse)
		}
		if b.leaveTgt >= 0 {
			propagate(b.leaveTgt)
		}
		if b.termSwitch != nil {
			for _, t := range b.termSwitch.targets {
				propagate(t)
			}
			propagate(b.termSwitch.defTgt)
		}
	}

	return lm
}

func isCILBlockEnd(op uint16) bool {
	if op == 0x2a || op == 0x7a || op == 0xdc || op == 0xfe1a || op == 0x45 || op == 0xdd || op == 0xde {
		return true
	}
	return (op >= 0x2b && op <= 0x44)
}

func (lm *liftedCILMethod) newVal() string {
	v := fmt.Sprintf("v%d", lm.valueCount)
	lm.valueCount++
	return v
}

func (lm *liftedCILMethod) argName(idx int) string {
	if lm.body.Signature.hasThis {
		if idx == 0 {
			return "this"
		}
		idx--
	}
	if idx >= 0 && idx < len(lm.body.ParamNames) {
		return lm.body.ParamNames[idx]
	}
	return fmt.Sprintf("arg%d", idx)
}

func (lm *liftedCILMethod) localName(idx int) string {
	lm.localUsed[idx] = true
	return fmt.Sprintf("loc%d", idx)
}

func (lm *liftedCILMethod) simulateBlock(b *ssaBlock, stack *[]string) {
	push := func(expr string) {
		*stack = append(*stack, expr)
	}
	pop := func() string {
		if len(*stack) == 0 {
			return "0"
		}
		top := (*stack)[len(*stack)-1]
		*stack = (*stack)[:len(*stack)-1]
		return top
	}
	targetBlock := func(off uint32) int {
		if id, ok := lm.offToBlock[off]; ok {
			return id
		}
		return -1
	}

	for _, ins := range b.insns {
		switch ins.Op {
		case 0x00, 0x01, 0xfe12, 0xfe13, 0xfe14, 0xfe16: // nop, prefixes
		case 0x02, 0x03, 0x04, 0x05, 0x0e, 0xfe09: // ldarg*
			name := lm.argName(int(ins.IntArg))
			v := lm.newVal()
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = ldarg %s", v, name))
			push(name)
		case 0x0f, 0xfe0a: // ldarga*
			name := lm.argName(int(ins.IntArg))
			push("ref " + name)
		case 0x10, 0xfe0b: // starg*
			val := pop()
			name := lm.argName(int(ins.IntArg))
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  starg %s, %s", name, val))
			b.csStmts = append(b.csStmts, fmt.Sprintf("%s = %s;", name, val))
		case 0x06, 0x07, 0x08, 0x09, 0x11, 0xfe0c: // ldloc*
			name := lm.localName(int(ins.IntArg))
			v := lm.newVal()
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = ldloc %s", v, name))
			push(name)
		case 0x12, 0xfe0d: // ldloca*
			name := lm.localName(int(ins.IntArg))
			push("ref " + name)
		case 0x0a, 0x0b, 0x0c, 0x0d, 0x13, 0xfe0e: // stloc*
			val := pop()
			name := lm.localName(int(ins.IntArg))
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  stloc %s, %s", name, val))
			b.csStmts = append(b.csStmts, fmt.Sprintf("%s = %s;", name, val))
		case 0x14: // ldnull
			push("null")
		case 0x15, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f, 0x20:
			push(fmt.Sprintf("%d", ins.IntArg))
		case 0x21:
			push(fmt.Sprintf("%dL", ins.IntArg))
		case 0x22:
			push(fmt.Sprintf("%gf", ins.FloatArg))
		case 0x23:
			push(fmt.Sprintf("%g", ins.FloatArg))
		case 0x72: // ldstr
			lit := fmt.Sprintf("%q", lm.asm.readUserString(ins.Token))
			push(lit)
		case 0x25: // dup
			top := pop()
			push(top)
			push(top)
		case 0x26: // pop
			val := pop()
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  drop %s", val))
			if strings.Contains(val, "(") {
				b.csStmts = append(b.csStmts, val+";")
			}

		// Arithmetic & bitwise (unchecked and checked overflow!)
		case 0x58, 0x59, 0x5a, 0x5b, 0x5c, 0x5d, 0x5e, 0x5f, 0x60, 0x61, 0x62, 0x63, 0x64:
			rhs, lhs := pop(), pop()
			opSym := map[uint16]string{
				0x58: "+", 0x59: "-", 0x5a: "*", 0x5b: "/", 0x5c: "/",
				0x5d: "%", 0x5e: "%", 0x5f: "&", 0x60: "|", 0x61: "^",
				0x62: "<<", 0x63: ">>", 0x64: ">>>",
			}[ins.Op]
			v := lm.newVal()
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = %s %s, %s", v, ins.Mnemonic, lhs, rhs))
			push(fmt.Sprintf("(%s %s %s)", lhs, opSym, rhs))

		case 0xd6, 0xd7, 0xd8, 0xd9, 0xda, 0xdb: // Checked overflow arithmetic!
			rhs, lhs := pop(), pop()
			opSym := map[uint16]string{
				0xd6: "+", 0xd7: "+", 0xd8: "*", 0xd9: "*", 0xda: "-", 0xdb: "-",
			}[ins.Op]
			v := lm.newVal()
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = checked_%s %s, %s", v, ins.Mnemonic, lhs, rhs))
			expr := fmt.Sprintf("checked(%s %s %s)", lhs, opSym, rhs)
			if ins.Op == 0xd7 || ins.Op == 0xd9 || ins.Op == 0xdb {
				expr = fmt.Sprintf("checked((uint)(%s) %s (uint)(%s))", lhs, opSym, rhs)
			}
			push(expr)

		case 0x65: // neg
			a := pop()
			v := lm.newVal()
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = neg %s", v, a))
			push(fmt.Sprintf("(-%s)", a))
		case 0x66: // not
			a := pop()
			v := lm.newVal()
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = not %s", v, a))
			push(fmt.Sprintf("(~%s)", a))

		// Comparisons
		case 0xfe01, 0xfe02, 0xfe03, 0xfe04, 0xfe05:
			rhs, lhs := pop(), pop()
			opSym := map[uint16]string{
				0xfe01: "==", 0xfe02: ">", 0xfe03: ">", 0xfe04: "<", 0xfe05: "<",
			}[ins.Op]
			v := lm.newVal()
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = %s %s, %s", v, ins.Mnemonic, lhs, rhs))
			push(fmt.Sprintf("(%s %s %s)", lhs, opSym, rhs))

		// Conversions (including checked overflow conversions)
		case 0x67, 0x68, 0x69, 0x6a, 0x6b, 0x6c, 0x6d, 0x6e, 0xd1, 0xd2, 0xd3, 0xe0:
			a := pop()
			castType := map[uint16]string{
				0x67: "sbyte", 0x68: "short", 0x69: "int", 0x6a: "long",
				0x6b: "float", 0x6c: "double", 0x6d: "uint", 0x6e: "ulong",
				0xd1: "ushort", 0xd2: "byte", 0xd3: "nint", 0xe0: "nuint",
			}[ins.Op]
			push(fmt.Sprintf("((%s)%s)", castType, a))
		case 0x82, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89, 0x8a, 0x8b,
			0xb3, 0xb4, 0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xd4, 0xd5:
			a := pop()
			castType := "int"
			switch ins.Op {
			case 0x82, 0xb3:
				castType = "sbyte"
			case 0x83, 0xb5:
				castType = "short"
			case 0x85, 0xb9:
				castType = "long"
			case 0x86, 0xb4:
				castType = "byte"
			case 0x87, 0xb6:
				castType = "ushort"
			case 0x88, 0xb8:
				castType = "uint"
			case 0x89, 0xba:
				castType = "ulong"
			}
			v := lm.newVal()
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = checked_conv.%s %s", v, castType, a))
			push(fmt.Sprintf("checked((%s)%s)", castType, a))

		// Calls & object allocation (including generic MethodSpec and TypeSpec!)
		case 0x28, 0x6f, 0x73: // call, callvirt, newobj
			callee, sig := lm.asm.resolveCallSig(ins.Token)
			nArgs := len(sig.paramTypes)
			args := make([]string, nArgs)
			for i := nArgs - 1; i >= 0; i-- {
				args[i] = pop()
			}
			var callExpr string
			if ins.Op == 0x73 { // newobj
				ctorType := strings.TrimSuffix(callee, "..ctor")
				ctorType = strings.TrimSuffix(ctorType, ".ctor")
				callExpr = fmt.Sprintf("new %s(%s)", ctorType, strings.Join(args, ", "))
				v := lm.newVal()
				b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = newobj %s(%s)", v, ctorType, strings.Join(args, ", ")))
				push(callExpr)
			} else {
				if sig.hasThis {
					recv := pop()
					methodOnly := callee
					if dot := strings.LastIndexByte(callee, '.'); dot >= 0 {
						methodOnly = callee[dot+1:]
					}
					callExpr = fmt.Sprintf("%s.%s(%s)", recv, methodOnly, strings.Join(args, ", "))
				} else {
					callExpr = fmt.Sprintf("%s(%s)", callee, strings.Join(args, ", "))
				}
				if sig.parsed && sig.returnType == "void" {
					b.ssaLines = append(b.ssaLines, fmt.Sprintf("  call_void %s", callExpr))
					b.csStmts = append(b.csStmts, callExpr+";")
				} else {
					v := lm.newVal()
					b.ssaLines = append(b.ssaLines, fmt.Sprintf("  %s = call %s", v, callExpr))
					push(callExpr)
				}
			}

		// Fields
		case 0x7b: // ldfld
			obj := pop()
			fld := lm.asm.resolveToken(ins.Token)
			if dot := strings.LastIndexByte(fld, '.'); dot >= 0 {
				fld = fld[dot+1:]
			}
			push(fmt.Sprintf("%s.%s", obj, fld))
		case 0x7d: // stfld
			val, obj := pop(), pop()
			fld := lm.asm.resolveToken(ins.Token)
			if dot := strings.LastIndexByte(fld, '.'); dot >= 0 {
				fld = fld[dot+1:]
			}
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  stfld %s.%s, %s", obj, fld, val))
			b.csStmts = append(b.csStmts, fmt.Sprintf("%s.%s = %s;", obj, fld, val))
		case 0x7e: // ldsfld
			push(lm.asm.resolveToken(ins.Token))
		case 0x80: // stsfld
			val := pop()
			fld := lm.asm.resolveToken(ins.Token)
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  stsfld %s, %s", fld, val))
			b.csStmts = append(b.csStmts, fmt.Sprintf("%s = %s;", fld, val))

		// Arrays & boxing/casting
		case 0x8d: // newarr
			sz := pop()
			push(fmt.Sprintf("new %s[%s]", lm.asm.resolveToken(ins.Token), sz))
		case 0x8e: // ldlen
			arr := pop()
			push(fmt.Sprintf("%s.Length", arr))
		case 0x90, 0x91, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9a, 0xa3:
			idx, arr := pop(), pop()
			push(fmt.Sprintf("%s[%s]", arr, idx))
		case 0x9b, 0x9c, 0x9d, 0x9e, 0x9f, 0xa0, 0xa1, 0xa2, 0xa4:
			val, idx, arr := pop(), pop(), pop()
			b.csStmts = append(b.csStmts, fmt.Sprintf("%s[%s] = %s;", arr, idx, val))
		case 0x8c: // box
			a := pop()
			push(fmt.Sprintf("(object)(%s)", a))
		case 0x74, 0x79, 0xa5: // castclass, unbox, unbox.any
			a := pop()
			push(fmt.Sprintf("((%s)%s)", lm.asm.resolveToken(ins.Token), a))
		case 0x75: // isinst
			a := pop()
			push(fmt.Sprintf("(%s as %s)", a, lm.asm.resolveToken(ins.Token)))

		// Control flow
		case 0x2b, 0x38: // br.s, br
			if len(ins.Targets) == 1 {
				b.termJump = targetBlock(ins.Targets[0])
				b.ssaLines = append(b.ssaLines, fmt.Sprintf("  br bb%d", b.termJump))
			}
		case 0x2c, 0x39: // brfalse
			cond := pop()
			if len(ins.Targets) == 1 {
				b.termCond = fmt.Sprintf("!(%s)", cond)
				b.termTrue = targetBlock(ins.Targets[0])
				b.termFalse = targetBlock(ins.Offset + ins.Size)
				b.ssaLines = append(b.ssaLines, fmt.Sprintf("  br_cond %s, bb%d, bb%d", b.termCond, b.termTrue, b.termFalse))
			}
		case 0x2d, 0x3a: // brtrue
			cond := pop()
			if len(ins.Targets) == 1 {
				b.termCond = cond
				b.termTrue = targetBlock(ins.Targets[0])
				b.termFalse = targetBlock(ins.Offset + ins.Size)
				b.ssaLines = append(b.ssaLines, fmt.Sprintf("  br_cond %s, bb%d, bb%d", b.termCond, b.termTrue, b.termFalse))
			}
		case 0x2e, 0x2f, 0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37,
			0x3b, 0x3c, 0x3d, 0x3e, 0x3f, 0x40, 0x41, 0x42, 0x43, 0x44:
			rhs, lhs := pop(), pop()
			cmpOp := map[uint16]string{
				0x2e: "==", 0x3b: "==",
				0x2f: ">=", 0x3c: ">=", 0x34: ">=", 0x41: ">=",
				0x30: ">", 0x3d: ">", 0x35: ">", 0x42: ">",
				0x31: "<=", 0x3e: "<=", 0x36: "<=", 0x43: "<=",
				0x32: "<", 0x3f: "<", 0x37: "<", 0x44: "<",
				0x33: "!=", 0x40: "!=",
			}[ins.Op]
			if len(ins.Targets) == 1 {
				b.termCond = fmt.Sprintf("(%s %s %s)", lhs, cmpOp, rhs)
				b.termTrue = targetBlock(ins.Targets[0])
				b.termFalse = targetBlock(ins.Offset + ins.Size)
				b.ssaLines = append(b.ssaLines, fmt.Sprintf("  br_cond %s, bb%d, bb%d", b.termCond, b.termTrue, b.termFalse))
			}
		case 0x45: // switch
			expr := pop()
			tgts := make([]int, len(ins.Targets))
			for i, off := range ins.Targets {
				tgts[i] = targetBlock(off)
			}
			b.termSwitch = &cilSwitchTerm{expr: expr, targets: tgts, defTgt: targetBlock(ins.Offset + ins.Size)}
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  switch %s (%d cases)", expr, len(tgts)))

		// Exception handling & return
		case 0xdd, 0xde: // leave, leave.s
			*stack = nil // ECMA-335: leave empties the evaluation stack
			b.isLeave = true
			if len(ins.Targets) == 1 {
				b.leaveTgt = targetBlock(ins.Targets[0])
				b.ssaLines = append(b.ssaLines, fmt.Sprintf("  leave bb%d", b.leaveTgt))
			}
		case 0xdc: // endfinally
			*stack = nil
			b.hasEndFin = true
			b.ssaLines = append(b.ssaLines, "  endfinally")
		case 0x7a: // throw
			ex := pop()
			b.hasThrow = true
			b.ssaLines = append(b.ssaLines, fmt.Sprintf("  throw %s", ex))
			b.csStmts = append(b.csStmts, fmt.Sprintf("throw %s;", ex))
		case 0xfe1a: // rethrow
			b.hasThrow = true
			b.ssaLines = append(b.ssaLines, "  rethrow")
			b.csStmts = append(b.csStmts, "throw;")
		case 0x2a: // ret
			b.hasReturn = true
			if lm.body.Signature.returnType != "void" && len(*stack) > 0 {
				rv := pop()
				b.ssaLines = append(b.ssaLines, fmt.Sprintf("  ret %s", rv))
				b.csStmts = append(b.csStmts, fmt.Sprintf("return %s;", rv))
			} else {
				b.ssaLines = append(b.ssaLines, "  ret")
				b.csStmts = append(b.csStmts, "return;")
			}
		}
	}
}

func (lm *liftedCILMethod) renderSSA() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "func %s {\n", lm.signatureHeader())
	for _, eh := range lm.body.EHClauses {
		fmt.Fprintf(&sb, "  // eh: try [IL_%04x..IL_%04x) -> %s [IL_%04x..IL_%04x) %s\n",
			eh.TryOffset, eh.TryOffset+eh.TryLength, eh.Kind, eh.HandlerOffset, eh.HandlerOffset+eh.HandlerLength, eh.CatchType)
	}
	for _, b := range lm.blocks {
		fmt.Fprintf(&sb, "bb%d: // IL_%04x..IL_%04x\n", b.id, b.startOff, b.endOff)
		for _, line := range b.ssaLines {
			sb.WriteString(line)
			sb.WriteByte('\n')
		}
	}
	sb.WriteString("}\n")
	return sb.String()
}

func isCSIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func (lm *liftedCILMethod) resolveGenericType(typ string) string {
	gps := lm.body.GenericParams
	if len(gps) == 0 {
		return typ
	}
	for i := len(gps) - 1; i >= 0; i-- {
		if gps[i] == "" {
			continue
		}
		tok := fmt.Sprintf("M%d", i)
		if !strings.Contains(typ, tok) {
			continue
		}
		var sb strings.Builder
		for pos := 0; pos < len(typ); {
			idx := strings.Index(typ[pos:], tok)
			if idx < 0 {
				sb.WriteString(typ[pos:])
				break
			}
			abs := pos + idx
			beforeOK := abs == 0 || !isCSIdentChar(typ[abs-1])
			after := abs + len(tok)
			afterOK := after == len(typ) || !isCSIdentChar(typ[after])
			sb.WriteString(typ[pos:abs])
			if beforeOK && afterOK {
				sb.WriteString(gps[i])
			} else {
				sb.WriteString(tok)
			}
			pos = after
		}
		typ = sb.String()
	}
	return typ
}

func (lm *liftedCILMethod) signatureHeader() string {
	m := lm.body.Method
	sig := lm.body.Signature
	ret := lm.resolveGenericType(sig.returnType)
	if ret == "" {
		ret = "void"
	}
	mod := "public "
	if (m.flags & 0x0010) != 0 { // mdStatic
		mod += "static "
	}
	name := m.name
	if m.owner != "" {
		name = m.owner + "." + m.name
	}
	gen := ""
	if len(lm.body.GenericParams) > 0 {
		gen = "<" + strings.Join(lm.body.GenericParams, ", ") + ">"
	} else if sig.genericCnt > 0 {
		gp := make([]string, sig.genericCnt)
		for i := range gp {
			gp[i] = fmt.Sprintf("M%d", i)
		}
		gen = "<" + strings.Join(gp, ", ") + ">"
	}
	params := make([]string, len(sig.paramTypes))
	for i, pt := range sig.paramTypes {
		pName := fmt.Sprintf("arg%d", i)
		if i < len(lm.body.ParamNames) && lm.body.ParamNames[i] != "" {
			pName = lm.body.ParamNames[i]
		}
		params[i] = lm.resolveGenericType(pt) + " " + pName
	}
	return fmt.Sprintf("%s%s %s%s(%s)", mod, ret, name, gen, strings.Join(params, ", "))
}

func (lm *liftedCILMethod) renderCSharp() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\n{\n", lm.signatureHeader())

	// Emit local variable declarations from LocalVarSigTok or inferred uses.
	maxLoc := len(lm.body.LocalTypes)
	for idx := range lm.localUsed {
		if idx+1 > maxLoc {
			maxLoc = idx + 1
		}
	}
	for i := 0; i < maxLoc; i++ {
		lt := "int"
		if i < len(lm.body.LocalTypes) && lm.body.LocalTypes[i] != "" {
			lt = lm.resolveGenericType(lm.body.LocalTypes[i])
		}
		fmt.Fprintf(&sb, "    %s loc%d = default;\n", lt, i)
	}

	// Build EH try/handler ranges so we emit structured try / catch / finally blocks!
	tryStart := make(map[uint32][]EHClause)
	tryEnd := make(map[uint32][]EHClause)
	handlerStart := make(map[uint32][]EHClause)
	handlerEnd := make(map[uint32][]EHClause)
	for _, eh := range lm.body.EHClauses {
		tryStart[eh.TryOffset] = append(tryStart[eh.TryOffset], eh)
		tryEnd[eh.TryOffset+eh.TryLength] = append(tryEnd[eh.TryOffset+eh.TryLength], eh)
		handlerStart[eh.HandlerOffset] = append(handlerStart[eh.HandlerOffset], eh)
		handlerEnd[eh.HandlerOffset+eh.HandlerLength] = append(handlerEnd[eh.HandlerOffset+eh.HandlerLength], eh)
	}

	// Track which blocks actually need explicit labels (loop back-edges or goto targets).
	needsLabel := make(map[int]bool)
	for _, b := range lm.blocks {
		if b.termTrue >= 0 {
			needsLabel[b.termTrue] = true
		}
		if b.termJump >= 0 && b.termJump != b.id+1 {
			needsLabel[b.termJump] = true
		}
		if b.isLeave && b.leaveTgt >= 0 {
			needsLabel[b.leaveTgt] = true
		}
		if b.termSwitch != nil {
			for _, t := range b.termSwitch.targets {
				needsLabel[t] = true
			}
			needsLabel[b.termSwitch.defTgt] = true
		}
	}

	indent := 1
	pad := func() string { return strings.Repeat("    ", indent) }
	openedTry := make(map[uint64]bool)

	for i, b := range lm.blocks {
		// Open try block(s) starting at b.startOff (deduplicated per [TryOffset, TryLength)).
		for _, eh := range tryStart[b.startOff] {
			key := (uint64(eh.TryOffset) << 32) | uint64(eh.TryLength)
			if !openedTry[key] {
				openedTry[key] = true
				fmt.Fprintf(&sb, "%stry\n%s{\n", pad(), pad())
				indent++
			}
		}
		// Open catch/finally/fault handler starting at b.startOff.
		for _, eh := range handlerStart[b.startOff] {
			switch eh.Kind {
			case EHClauseCatch:
				fmt.Fprintf(&sb, "%scatch (%s ex)\n%s{\n", pad(), eh.CatchType, pad())
			case EHClauseFinally:
				fmt.Fprintf(&sb, "%sfinally\n%s{\n", pad(), pad())
			case EHClauseFault:
				fmt.Fprintf(&sb, "%sfault\n%s{\n", pad(), pad())
			default:
				fmt.Fprintf(&sb, "%scatch\n%s{\n", pad(), pad())
			}
			indent++
		}

		if needsLabel[b.id] {
			fmt.Fprintf(&sb, "IL_%04x:\n", b.startOff)
		}
		for _, st := range b.csStmts {
			fmt.Fprintf(&sb, "%s%s\n", pad(), st)
		}

		// Emit structured branch / switch / goto terminator.
		switch {
		case b.termTrue >= 0:
			tOff := lm.blocks[b.termTrue].startOff
			fmt.Fprintf(&sb, "%sif (%s)\n%s{\n%s    goto IL_%04x;\n%s}\n", pad(), b.termCond, pad(), pad(), tOff, pad())
			if b.termFalse >= 0 && b.termFalse != i+1 {
				fOff := lm.blocks[b.termFalse].startOff
				fmt.Fprintf(&sb, "%sgoto IL_%04x;\n", pad(), fOff)
			}
		case b.termSwitch != nil:
			fmt.Fprintf(&sb, "%sswitch (%s)\n%s{\n", pad(), b.termSwitch.expr, pad())
			for ci, t := range b.termSwitch.targets {
				if t >= 0 && t < len(lm.blocks) {
					fmt.Fprintf(&sb, "%s    case %d: goto IL_%04x;\n", pad(), ci, lm.blocks[t].startOff)
				}
			}
			if b.termSwitch.defTgt >= 0 && b.termSwitch.defTgt < len(lm.blocks) {
				fmt.Fprintf(&sb, "%s    default: goto IL_%04x;\n", pad(), lm.blocks[b.termSwitch.defTgt].startOff)
			}
			fmt.Fprintf(&sb, "%s}\n", pad())
		case b.isLeave && b.leaveTgt >= 0:
			fmt.Fprintf(&sb, "%sgoto IL_%04x;\n", pad(), lm.blocks[b.leaveTgt].startOff)
		case b.termJump >= 0 && b.termJump != i+1:
			fmt.Fprintf(&sb, "%sgoto IL_%04x;\n", pad(), lm.blocks[b.termJump].startOff)
		}

		// Close try or handler blocks ending at b.endOff.
		if clauses := tryEnd[b.endOff]; len(clauses) > 0 {
			closedTry := make(map[uint64]bool)
			for _, eh := range clauses {
				key := (uint64(eh.TryOffset) << 32) | uint64(eh.TryLength)
				if !closedTry[key] {
					closedTry[key] = true
					if indent > 1 {
						indent--
					}
					fmt.Fprintf(&sb, "%s}\n", pad())
				}
			}
		}
		for range handlerEnd[b.endOff] {
			if indent > 1 {
				indent--
			}
			fmt.Fprintf(&sb, "%s}\n", pad())
		}
	}

	// Ensure all braces balanced even for malformed EH bounds.
	for indent > 1 {
		indent--
		fmt.Fprintf(&sb, "%s}\n", pad())
	}
	sb.WriteString("}\n")
	return sb.String()
}
