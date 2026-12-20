package dotnet

import (
	"context"
	"debug/pe"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yaklang/reify/schema"
)

// CILBudgets bounds CFG/SSA graph construction and C# emission per method.
// Zero fields fall back to defaultCILBudgets.
type CILBudgets struct {
	MaxNodes       int
	MaxStackSlots  int
	MaxExprDepth   int
	MaxOutputBytes int
	MaxWorklist    int
}

var defaultCILBudgets = CILBudgets{
	MaxNodes:       16384,
	MaxStackSlots:  256,
	MaxExprDepth:   32,
	MaxOutputBytes: 1 << 20, // 1 MiB per method
	MaxWorklist:    65536,
}

func resolveCILBudgets(o *CILBudgets) CILBudgets {
	b := defaultCILBudgets
	if o == nil {
		return b
	}
	if o.MaxNodes > 0 {
		b.MaxNodes = o.MaxNodes
	}
	if o.MaxStackSlots > 0 {
		b.MaxStackSlots = o.MaxStackSlots
	}
	if o.MaxExprDepth > 0 {
		b.MaxExprDepth = o.MaxExprDepth
	}
	if o.MaxOutputBytes > 0 {
		b.MaxOutputBytes = o.MaxOutputBytes
	}
	if o.MaxWorklist > 0 {
		b.MaxWorklist = o.MaxWorklist
	}
	return b
}

// cilDecompileError carries structured method + IL offset + failure reason for
// verification conflicts, unsupported EH transfers, and budget overruns.
type cilDecompileError struct {
	code   string
	method string
	offset uint32
	reason string
}

func (e *cilDecompileError) Error() string {
	return fmt.Sprintf("%s at IL_%04x: %s", e.method, e.offset, e.reason)
}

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

	budgets := resolveCILBudgets(o.Budgets)
	wantSSA := mode == "ssair" || mode == "lowir" || mode == "all"
	wantCS := mode == "source" || mode == "all"
	wantLift := wantSSA || wantCS

	var disasmText strings.Builder
	var ssaText strings.Builder
	var csharpText strings.Builder
	var instructions []schema.Instruction
	var liftedFuncs []schema.Function
	totalBlocks := 0
	totalValues := 0
	liftedOK := 0
	var firstFail *cilDecompileError

	recordMethodFailure := func(fnAddr uint64, fnName string, derr *cilDecompileError) {
		report.Partial = true
		report.AddDiagnostic("error", derr.code, derr.Error())
		report.Incomplete = append(report.Incomplete, schema.Incomplete{
			Address: fnAddr,
			Name:    fnName,
			Error:   derr.Error(),
		})
		if firstFail == nil {
			firstFail = derr
		}
	}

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

		// Always render verifiable IL disassembly first so failure/budget
		// degradation preserves IL + diagnostics while omitting invalid C#.
		var methodDisasm strings.Builder
		if mode == "asm" || mode == "all" || wantLift {
			fmt.Fprintf(&methodDisasm, "// %s (token=0x%08x maxstack=%d code=%d bytes)\n", fnName, m.token, body.MaxStack, body.CodeSize)
			for _, ins := range body.Insns {
				text := ins.Mnemonic
				if ins.OperandStr != "" {
					text += " " + ins.OperandStr
				}
				fmt.Fprintf(&methodDisasm, "IL_%04x: %-14s %s\n", ins.Offset, formatHexBytes(ins.Raw), text)
				if mode == "asm" || mode == "all" {
					instructions = append(instructions, schema.Instruction{
						Address:      fnAddr + uint64(ins.Offset),
						Bytes:        formatHexBytes(ins.Raw),
						Text:         text,
						Function:     fnAddr,
						FunctionName: fnName,
					})
				}
			}
			for _, eh := range body.EHClauses {
				if eh.Kind == EHClauseCatch {
					fmt.Fprintf(&methodDisasm, ".try IL_%04x..IL_%04x catch %s handler IL_%04x..IL_%04x\n",
						eh.TryOffset, eh.TryOffset+eh.TryLength, eh.CatchType, eh.HandlerOffset, eh.HandlerOffset+eh.HandlerLength)
				} else {
					fmt.Fprintf(&methodDisasm, ".try IL_%04x..IL_%04x %s handler IL_%04x..IL_%04x\n",
						eh.TryOffset, eh.TryOffset+eh.TryLength, eh.Kind, eh.HandlerOffset, eh.HandlerOffset+eh.HandlerLength)
				}
			}
			methodDisasm.WriteByte('\n')
		}
		if mode == "asm" || mode == "all" {
			disasmText.WriteString(methodDisasm.String())
		}

		if wantLift {
			lifted, liftErr := asm.liftMethodToSSA(body, budgets)
			if liftErr != nil {
				if mode != "asm" && mode != "all" {
					disasmText.WriteString(methodDisasm.String())
				}
				recordMethodFailure(fnAddr, fnName, liftErr)
				continue
			}

			var methodSSA, methodCS string
			if wantSSA {
				s, sErr := lifted.renderSSA()
				if sErr != nil {
					if mode != "asm" && mode != "all" {
						disasmText.WriteString(methodDisasm.String())
					}
					recordMethodFailure(fnAddr, fnName, sErr)
					continue
				}
				methodSSA = s
			}
			if wantCS {
				c, cErr := lifted.renderCSharp()
				if cErr != nil {
					if mode != "asm" && mode != "all" {
						disasmText.WriteString(methodDisasm.String())
					}
					recordMethodFailure(fnAddr, fnName, cErr)
					continue
				}
				methodCS = c
			}

			liftedOK++
			totalBlocks += lifted.reachableBlockCount()
			totalValues += lifted.activeValueCount()
			if wantSSA {
				ssaText.WriteString(methodSSA)
				ssaText.WriteByte('\n')
			}
			if wantCS {
				csharpText.WriteString(methodCS)
				csharpText.WriteByte('\n')
			}
		}
	}

	report.Functions = liftedFuncs
	if disasmText.Len() > 0 {
		report.Disassembly = disasmText.String()
	}
	if mode == "asm" || mode == "all" {
		report.Instructions = instructions
	}
	if wantSSA {
		report.SSAIR = ssaText.String()
	}
	if wantCS {
		report.Source = csharpText.String()
	}
	report.Stats = &schema.Stats{
		Sections:          len(asm.sections),
		FunctionsTotal:    len(asm.methods),
		FunctionsReturned: len(liftedFuncs),
		Instructions:      len(instructions),
		LowIRFunctions:    liftedOK,
		LowIRBlocks:       totalBlocks,
		LowIRValues:       totalValues,
		ElapsedMS:         time.Since(started).Milliseconds(),
	}
	if wantLift && liftedOK == 0 && firstFail != nil {
		report.OK = false
		report.Error = &schema.Error{
			Code:    firstFail.code,
			Message: firstFail.Error(),
			Backend: report.Backend,
		}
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

// --- Typed CIL Evaluation-Stack Lattice (ECMA-335 Part III §1.8.1.3) --------

type cilStackKind int

const (
	stkInvalid cilStackKind = iota
	stkInt32
	stkInt64
	stkNativeInt
	stkFloat
	stkRef
	stkManagedPtr
	stkValueType
)

type cilType struct {
	kind   cilStackKind
	csType string
	isNull bool
}

var (
	typeInt32  = cilType{kind: stkInt32, csType: "int"}
	typeUInt32 = cilType{kind: stkInt32, csType: "uint"}
	typeBool   = cilType{kind: stkInt32, csType: "bool"}
	typeInt64  = cilType{kind: stkInt64, csType: "long"}
	typeUInt64 = cilType{kind: stkInt64, csType: "ulong"}
	typeNInt   = cilType{kind: stkNativeInt, csType: "nint"}
	typeNUInt  = cilType{kind: stkNativeInt, csType: "nuint"}
	typeFloat  = cilType{kind: stkFloat, csType: "float"}
	typeDouble = cilType{kind: stkFloat, csType: "double"}
	typeString = cilType{kind: stkRef, csType: "string"}
	typeObject = cilType{kind: stkRef, csType: "object"}
	typeNull   = cilType{kind: stkRef, csType: "object", isNull: true}
)

func (t cilType) desc() string {
	if t.isNull {
		return "null"
	}
	if t.csType != "" {
		return t.csType
	}
	return fmt.Sprintf("kind(%d)", t.kind)
}

func (t cilType) declType() string {
	if t.isNull || t.csType == "" || t.csType == "void" {
		return "object"
	}
	return t.csType
}

func cilTypeFromCSharp(raw string, genericParams []string) cilType {
	t := strings.TrimSpace(raw)
	if t == "" || t == "object" || t == "System.Object" {
		return typeObject
	}
	if strings.HasPrefix(t, "ref ") {
		return cilType{kind: stkManagedPtr, csType: t}
	}
	if strings.HasSuffix(t, "*") {
		return typeNInt
	}
	if strings.HasSuffix(t, "[]") || strings.Contains(t, "[,") {
		return cilType{kind: stkRef, csType: t}
	}
	switch t {
	case "bool", "System.Boolean":
		return typeBool
	case "sbyte", "System.SByte":
		return cilType{kind: stkInt32, csType: "sbyte"}
	case "byte", "System.Byte":
		return cilType{kind: stkInt32, csType: "byte"}
	case "short", "System.Int16":
		return cilType{kind: stkInt32, csType: "short"}
	case "ushort", "System.UInt16":
		return cilType{kind: stkInt32, csType: "ushort"}
	case "char", "System.Char":
		return cilType{kind: stkInt32, csType: "char"}
	case "int", "System.Int32":
		return typeInt32
	case "uint", "System.UInt32":
		return typeUInt32
	case "long", "System.Int64":
		return typeInt64
	case "ulong", "System.UInt64":
		return typeUInt64
	case "nint", "System.IntPtr":
		return typeNInt
	case "nuint", "System.UIntPtr":
		return typeNUInt
	case "float", "System.Single":
		return typeFloat
	case "double", "System.Double":
		return typeDouble
	case "string", "System.String":
		return typeString
	}
	for _, gp := range genericParams {
		if gp == t {
			return cilType{kind: stkValueType, csType: t}
		}
	}
	if strings.HasPrefix(t, "System.Runtime") || t == "System.Decimal" || t == "System.Guid" || t == "System.DateTime" || t == "System.TimeSpan" {
		return cilType{kind: stkValueType, csType: t}
	}
	// Reference type (class / interface / exception).
	return cilType{kind: stkRef, csType: t}
}

func mergeCILTypes(a, b cilType) (cilType, bool) {
	if a == b {
		return a, true
	}
	if a.kind == stkInvalid || b.kind == stkInvalid {
		return cilType{}, false
	}
	if a.kind != b.kind {
		return cilType{}, false
	}
	switch a.kind {
	case stkInt32:
		if a.csType == b.csType {
			return a, true
		}
		return typeInt32, true
	case stkInt64:
		if a.csType == b.csType {
			return a, true
		}
		return typeInt64, true
	case stkNativeInt:
		if a.csType == b.csType {
			return a, true
		}
		return typeNInt, true
	case stkFloat:
		if a.csType == b.csType {
			return a, true
		}
		return typeDouble, true
	case stkRef:
		if a.isNull {
			return b, true
		}
		if b.isNull {
			return a, true
		}
		if a.csType == b.csType {
			return a, true
		}
		return typeObject, true
	case stkManagedPtr, stkValueType:
		if a.csType == b.csType {
			return a, true
		}
		return cilType{}, false
	default:
		return cilType{}, false
	}
}

func isAssignableTo(val, target cilType) bool {
	if target.kind == stkInvalid || val.kind == stkInvalid {
		return false
	}
	if val == target {
		return true
	}
	switch target.kind {
	case stkInt32:
		return val.kind == stkInt32
	case stkInt64:
		return val.kind == stkInt64
	case stkNativeInt:
		return val.kind == stkNativeInt || val.kind == stkInt32
	case stkFloat:
		return val.kind == stkFloat
	case stkRef:
		if val.kind != stkRef {
			return false
		}
		if val.isNull || target.csType == "object" || target.csType == "System.Object" || val.csType == target.csType {
			return true
		}
		// Allow derived/base reference assignment when full class hierarchy is unavailable.
		return true
	case stkManagedPtr, stkValueType:
		return val.kind == target.kind && val.csType == target.csType
	default:
		return false
	}
}

func binaryArithResult(lhs, rhs cilType, op uint16) (cilType, bool) {
	isBitwise := op == 0x5f || op == 0x60 || op == 0x61
	isShift := op == 0x62 || op == 0x63 || op == 0x64
	isOvf := op >= 0xd6 && op <= 0xdb
	isUnsigned := op == 0x5c || op == 0x5e || op == 0x64 || op == 0xd7 || op == 0xd9 || op == 0xdb

	if isShift {
		if rhs.kind != stkInt32 && rhs.kind != stkNativeInt {
			return cilType{}, false
		}
		switch lhs.kind {
		case stkInt32:
			return typeInt32, true
		case stkInt64:
			return typeInt64, true
		case stkNativeInt:
			return typeNInt, true
		default:
			return cilType{}, false
		}
	}
	if isBitwise || isOvf {
		if lhs.kind == stkFloat || rhs.kind == stkFloat {
			return cilType{}, false
		}
	}
	switch {
	case lhs.kind == stkInt32 && rhs.kind == stkInt32:
		if isUnsigned && op != 0x5c && op != 0x5e && !isOvf {
			return typeInt32, true
		}
		return typeInt32, true
	case lhs.kind == stkInt64 && rhs.kind == stkInt64:
		return typeInt64, true
	case lhs.kind == stkNativeInt && rhs.kind == stkNativeInt:
		return typeNInt, true
	case (lhs.kind == stkNativeInt && rhs.kind == stkInt32) || (lhs.kind == stkInt32 && rhs.kind == stkNativeInt):
		return typeNInt, true
	case lhs.kind == stkFloat && rhs.kind == stkFloat:
		if lhs.csType == "float" && rhs.csType == "float" {
			return typeFloat, true
		}
		return typeDouble, true
	default:
		return cilType{}, false
	}
}

func comparableTypes(lhs, rhs cilType, eqOnly bool) bool {
	if lhs.kind == stkInvalid || rhs.kind == stkInvalid {
		return false
	}
	switch {
	case lhs.kind == stkInt32 && rhs.kind == stkInt32:
		return true
	case lhs.kind == stkInt64 && rhs.kind == stkInt64:
		return true
	case lhs.kind == stkNativeInt && rhs.kind == stkNativeInt:
		return true
	case (lhs.kind == stkInt32 && rhs.kind == stkNativeInt) || (lhs.kind == stkNativeInt && rhs.kind == stkInt32):
		return true
	case lhs.kind == stkFloat && rhs.kind == stkFloat:
		return true
	case lhs.kind == stkRef && rhs.kind == stkRef:
		return true
	case eqOnly && lhs.kind == stkManagedPtr && rhs.kind == stkManagedPtr:
		return true
	default:
		return false
	}
}

// --- Phase 1: CFG & EH Representation ---------------------------------------

type edgeKind int

const (
	edgeFallthrough edgeKind = iota
	edgeJump
	edgeCondTrue
	edgeCondFalse
	edgeSwitchCase
	edgeSwitchDefault
	edgeLeave
)

type cfgEdge struct {
	id      int
	from    int
	to      int
	kind    edgeKind
	caseIdx int
}

type termKind int

const (
	termFallthrough termKind = iota
	termJump
	termCond
	termSwitch
	termLeave
	termReturn
	termThrow
	termRethrow
	termEndFinally
)

type ehScopeFrame struct {
	isHandler bool
	clauseIdx int
}

type ssaBlock struct {
	id          int
	startOff    uint32
	endOff      uint32
	insns       []CILInsn
	outEdges    []cfgEdge
	inEdges     []cfgEdge
	term        termKind
	fallsOffEnd bool
	ehScope     []ehScopeFrame

	// Phase 2 output
	entryTypes []cilType
	exitTypes  []cilType

	// Phase 3 output
	phis      []int
	entryVals []int
	exitVals  []int
	stmts     []ssaStmt

	// Terminator value operands (resolved ValueIDs)
	termCondLHS   int
	termCondRHS   int
	termCondVal   int
	termCondOp    string
	termUnsigned  bool
	termNegate    bool
	termSwitchVal int
	termTrueEdge  int
	termFalseEdge int
	termJumpEdge  int
	termLeaveEdge int
	termCaseEdges []int
	termDefEdge   int
}

// --- Phase 3: SSA IR Representation -----------------------------------------

type ssaValOp int

const (
	valPhi ssaValOp = iota
	valConstInt
	valConstLong
	valConstFloat
	valConstDouble
	valConstString
	valConstNull
	valArg
	valArgAddr
	valLocalLoad
	valLocalAddr
	valCatchException
	valBinary
	valCheckedBinary
	valUnary
	valCompare
	valConv
	valCheckedConv
	valCall
	valNewObj
	valFieldLoad
	valFieldAddr
	valStaticFieldLoad
	valStaticFieldAddr
	valNewArr
	valArrayLen
	valArrayLoad
	valArrayElemAddr
	valIndLoad
	valBox
	valCast
	valIsInst
	valToken
	valSizeOf
	valFnPtr
	valLocAlloc
)

type phiIncoming struct {
	edgeID    int
	predBlock int
	valID     int
}

type ssaValue struct {
	id         int
	name       string
	blockID    int
	stmtIdx    int
	offset     uint32
	op         ssaValOp
	mnemonic   string
	typ        cilType
	args       []int
	phiArgs    []phiIncoming
	phiSlot    int
	intVal     int64
	floatVal   float64
	strVal     string
	opSym      string
	unsigned   bool
	checked    bool
	hasThis    bool
	argIdx     int
	localIdx   int
	replacedBy int
	useCount   int
}

type ssaStmtKind int

const (
	stmtEval ssaStmtKind = iota
	stmtStoreArg
	stmtStoreLocal
	stmtStoreField
	stmtStoreStaticField
	stmtStoreElem
	stmtStoreInd
	stmtInitObj
	stmtCallVoid
	stmtDrop
	stmtThrow
	stmtRethrow
	stmtReturn
	stmtEndFinally
)

type ssaStmt struct {
	kind     ssaStmtKind
	offset   uint32
	mnemonic string
	valID    int    // for stmtEval, stmtDrop, stmtThrow, stmtReturn (-1 if void)
	target   string // arg/local/field/callee/type name
	args     []int  // operands: [val] or [obj, val] or [arr, idx, val] or call args
	hasThis  bool
	argIdx   int
	localIdx int
}

type liftedCILMethod struct {
	asm           *assembly
	body          *CILMethodBody
	budgets       CILBudgets
	blocks        []*ssaBlock
	offToBlock    map[uint32]int
	edges         []cfgEdge
	reached       []bool
	values        []*ssaValue
	materialized  []bool
	localUsed     map[int]bool
	writtenArgs   map[int]bool
	writtenLocals map[int]bool
	catchByBlock  map[int]EHClause
	finallyBlocks map[int]bool
	faultBlocks   map[int]bool
}

func (lm *liftedCILMethod) fail(code string, offset uint32, reason string) *cilDecompileError {
	return &cilDecompileError{
		code:   code,
		method: lm.body.Method.qualifiedName(),
		offset: offset,
		reason: reason,
	}
}

func (lm *liftedCILMethod) reachableBlockCount() int {
	n := 0
	for _, r := range lm.reached {
		if r {
			n++
		}
	}
	return n
}

func (lm *liftedCILMethod) activeValueCount() int {
	n := 0
	for _, v := range lm.values {
		if v.replacedBy < 0 {
			n++
		}
	}
	return n
}

func (lm *liftedCILMethod) resolve(id int) int {
	if id < 0 || id >= len(lm.values) {
		return id
	}
	cur := id
	for steps := 0; steps < len(lm.values)+1; steps++ {
		next := lm.values[cur].replacedBy
		if next < 0 || next == cur {
			break
		}
		cur = next
	}
	// Path compression.
	for id != cur {
		next := lm.values[id].replacedBy
		lm.values[id].replacedBy = cur
		id = next
	}
	return cur
}

func (lm *liftedCILMethod) allocValue(v *ssaValue) (int, *cilDecompileError) {
	if len(lm.values) >= lm.budgets.MaxNodes {
		return -1, lm.fail("cil-budget-exceeded", v.offset,
			fmt.Sprintf("SSA node count exceeded budget MaxNodes=%d", lm.budgets.MaxNodes))
	}
	v.id = len(lm.values)
	v.replacedBy = -1
	lm.values = append(lm.values, v)
	return v.id, nil
}

func (lm *liftedCILMethod) totalArgCount() int {
	n := len(lm.body.Signature.paramTypes)
	if lm.body.Signature.hasThis {
		n++
	}
	return n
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

func (lm *liftedCILMethod) argType(idx int) (cilType, bool) {
	if idx < 0 || idx >= lm.totalArgCount() {
		return cilType{}, false
	}
	if lm.body.Signature.hasThis {
		if idx == 0 {
			owner := lm.body.Method.owner
			if owner == "" {
				owner = "object"
			}
			return cilTypeFromCSharp(owner, lm.body.GenericParams), true
		}
		idx--
	}
	raw := lm.resolveGenericType(lm.body.Signature.paramTypes[idx])
	return cilTypeFromCSharp(raw, lm.body.GenericParams), true
}

func (lm *liftedCILMethod) localType(idx int) (cilType, bool) {
	if idx < 0 || idx >= len(lm.body.LocalTypes) {
		return cilType{}, false
	}
	lm.localUsed[idx] = true
	raw := lm.resolveGenericType(lm.body.LocalTypes[idx])
	return cilTypeFromCSharp(raw, lm.body.GenericParams), true
}

func (lm *liftedCILMethod) localName(idx int) string {
	lm.localUsed[idx] = true
	return fmt.Sprintf("loc%d", idx)
}

func (lm *liftedCILMethod) resolveGenericType(typ string) string {
	return substituteGenericTokens(typ, "M", lm.body.GenericParams)
}

// --- Driver: Phase 1 -> Phase 2 -> Phase 3 ----------------------------------

func (a *assembly) liftMethodToSSA(body *CILMethodBody, budgets CILBudgets) (*liftedCILMethod, *cilDecompileError) {
	lm := &liftedCILMethod{
		asm:           a,
		body:          body,
		budgets:       budgets,
		offToBlock:    make(map[uint32]int),
		localUsed:     make(map[int]bool),
		writtenArgs:   make(map[int]bool),
		writtenLocals: make(map[int]bool),
		catchByBlock:  make(map[int]EHClause),
		finallyBlocks: make(map[int]bool),
		faultBlocks:   make(map[int]bool),
	}
	if len(body.Insns) == 0 {
		return nil, lm.fail("cil-verify-error", 0, "empty CIL instruction stream")
	}

	if err := lm.buildCFG(); err != nil {
		return nil, err
	}
	if err := lm.propagateTypes(); err != nil {
		return nil, err
	}
	if err := lm.buildSSAValues(); err != nil {
		return nil, err
	}
	return lm, nil
}

func isCILBlockEnd(op uint16) bool {
	if op == 0x2a || op == 0x7a || op == 0xdc || op == 0xfe1a || op == 0xfe11 || op == 0x45 || op == 0xdd || op == 0xde {
		return true
	}
	return (op >= 0x2b && op <= 0x44)
}

func intervalsProperlyNested(a1, b1, a2, b2 uint32) bool {
	if b1 <= a2 || b2 <= a1 {
		return true // disjoint
	}
	if a1 <= a2 && b2 <= b1 {
		return true // 1 contains 2
	}
	if a2 <= a1 && b1 <= b2 {
		return true // 2 contains 1
	}
	return false
}

// Phase 1: Build explicit basic blocks, edges, and validated EH scopes.
func (lm *liftedCILMethod) buildCFG() *cilDecompileError {
	insns := lm.body.Insns
	validOff := make(map[uint32]bool, len(insns))
	for _, ins := range insns {
		if ins.Invalid {
			return lm.fail("cil-verify-error", ins.Offset, fmt.Sprintf("invalid or unsupported CIL instruction %s (0x%x)", ins.Mnemonic, ins.Op))
		}
		validOff[ins.Offset] = true
	}

	// Validate all branch/switch/leave targets before constructing CFG.
	for _, ins := range insns {
		for _, t := range ins.Targets {
			if !validOff[t] {
				return lm.fail("cil-verify-error", ins.Offset,
					fmt.Sprintf("illegal jump target IL_%04x from %s", t, ins.Mnemonic))
			}
		}
	}

	// Validate EH clauses for bounds, supported kinds, proper nesting, and C# representability.
	type span struct {
		start, end uint32
		clauseIdx  int
		isHandler  bool
	}
	var allSpans []span
	for i, eh := range lm.body.EHClauses {
		if eh.Kind != EHClauseCatch && eh.Kind != EHClauseFinally && eh.Kind != EHClauseFault {
			return lm.fail("cil-eh-unsupported", eh.HandlerOffset,
				fmt.Sprintf("unsupported exception handler kind %q", eh.Kind))
		}
		tryEnd := eh.TryOffset + eh.TryLength
		hEnd := eh.HandlerOffset + eh.HandlerLength
		if eh.TryLength == 0 || eh.HandlerLength == 0 ||
			tryEnd < eh.TryOffset || hEnd < eh.HandlerOffset ||
			tryEnd > lm.body.CodeSize || hEnd > lm.body.CodeSize {
			return lm.fail("cil-eh-unsupported", eh.TryOffset,
				fmt.Sprintf("malformed EH clause #%d bounds try [IL_%04x..IL_%04x) handler [IL_%04x..IL_%04x)", i, eh.TryOffset, tryEnd, eh.HandlerOffset, hEnd))
		}
		if !validOff[eh.TryOffset] || !validOff[eh.HandlerOffset] {
			return lm.fail("cil-eh-unsupported", eh.TryOffset,
				fmt.Sprintf("EH clause #%d entry offset does not align with instruction boundary", i))
		}
		if !(tryEnd <= eh.HandlerOffset || hEnd <= eh.TryOffset) {
			return lm.fail("cil-eh-unsupported", eh.TryOffset,
				fmt.Sprintf("EH clause #%d try and handler regions overlap", i))
		}
		// Check structured C# adjacency: handler starts at tryEnd or immediately
		// after another handler for the exact same try region.
		adjacent := eh.HandlerOffset == tryEnd
		if !adjacent {
			for j, other := range lm.body.EHClauses {
				if j != i && other.TryOffset == eh.TryOffset && other.TryLength == eh.TryLength &&
					other.HandlerOffset+other.HandlerLength == eh.HandlerOffset {
					adjacent = true
					break
				}
			}
		}
		if !adjacent {
			return lm.fail("cil-eh-unsupported", eh.HandlerOffset,
				fmt.Sprintf("non-adjacent EH handler [IL_%04x..IL_%04x) for try [IL_%04x..IL_%04x) cannot be structured in C#", eh.HandlerOffset, hEnd, eh.TryOffset, tryEnd))
		}
		allSpans = append(allSpans,
			span{start: eh.TryOffset, end: tryEnd, clauseIdx: i, isHandler: false},
			span{start: eh.HandlerOffset, end: hEnd, clauseIdx: i, isHandler: true},
		)
	}
	for i := 0; i < len(allSpans); i++ {
		for j := i + 1; j < len(allSpans); j++ {
			if !intervalsProperlyNested(allSpans[i].start, allSpans[i].end, allSpans[j].start, allSpans[j].end) {
				return lm.fail("cil-eh-unsupported", allSpans[j].start,
					fmt.Sprintf("overlapping non-nested EH regions [IL_%04x..IL_%04x) and [IL_%04x..IL_%04x)",
						allSpans[i].start, allSpans[i].end, allSpans[j].start, allSpans[j].end))
			}
		}
	}

	// 1. Identify basic block leaders.
	leaders := map[uint32]bool{insns[0].Offset: true}
	for i, ins := range insns {
		for _, t := range ins.Targets {
			leaders[t] = true
		}
		if isCILBlockEnd(ins.Op) && i+1 < len(insns) {
			leaders[insns[i+1].Offset] = true
		}
	}
	for _, eh := range lm.body.EHClauses {
		for _, off := range []uint32{eh.TryOffset, eh.TryOffset + eh.TryLength, eh.HandlerOffset, eh.HandlerOffset + eh.HandlerLength} {
			if validOff[off] {
				leaders[off] = true
			}
		}
	}

	leaderList := make([]uint32, 0, len(leaders))
	for off := range leaders {
		if validOff[off] {
			leaderList = append(leaderList, off)
		}
	}
	sort.Slice(leaderList, func(i, j int) bool { return leaderList[i] < leaderList[j] })

	for idx, off := range leaderList {
		lm.offToBlock[off] = idx
		lm.blocks = append(lm.blocks, &ssaBlock{
			id:            idx,
			startOff:      off,
			termCondLHS:   -1,
			termCondRHS:   -1,
			termCondVal:   -1,
			termSwitchVal: -1,
			termTrueEdge:  -1,
			termFalseEdge: -1,
			termJumpEdge:  -1,
			termLeaveEdge: -1,
			termDefEdge:   -1,
		})
	}
	curIdx := 0
	for _, ins := range insns {
		if bid, ok := lm.offToBlock[ins.Offset]; ok {
			curIdx = bid
		}
		b := lm.blocks[curIdx]
		b.insns = append(b.insns, ins)
		b.endOff = ins.Offset + ins.Size
	}

	// Compute enclosing EH scope frames (outermost to innermost) for every block.
	for _, b := range lm.blocks {
		var frames []struct {
			ehScopeFrame
			spanLen uint32
		}
		for ci, eh := range lm.body.EHClauses {
			if b.startOff >= eh.TryOffset && b.endOff <= eh.TryOffset+eh.TryLength {
				frames = append(frames, struct {
					ehScopeFrame
					spanLen uint32
				}{ehScopeFrame{isHandler: false, clauseIdx: ci}, eh.TryLength})
			}
			if b.startOff >= eh.HandlerOffset && b.endOff <= eh.HandlerOffset+eh.HandlerLength {
				frames = append(frames, struct {
					ehScopeFrame
					spanLen uint32
				}{ehScopeFrame{isHandler: true, clauseIdx: ci}, eh.HandlerLength})
			}
		}
		sort.SliceStable(frames, func(i, j int) bool {
			if frames[i].spanLen != frames[j].spanLen {
				return frames[i].spanLen > frames[j].spanLen
			}
			if frames[i].clauseIdx != frames[j].clauseIdx {
				return frames[i].clauseIdx < frames[j].clauseIdx
			}
			return !frames[i].isHandler && frames[j].isHandler
		})
		for _, fr := range frames {
			b.ehScope = append(b.ehScope, fr.ehScopeFrame)
		}
	}

	// Mark catch and finally handler entry blocks.
	for _, eh := range lm.body.EHClauses {
		hid := lm.offToBlock[eh.HandlerOffset]
		if eh.Kind == EHClauseCatch {
			lm.catchByBlock[hid] = eh
		} else if eh.Kind == EHClauseFinally {
			lm.finallyBlocks[hid] = true
		} else if eh.Kind == EHClauseFault {
			lm.faultBlocks[hid] = true
		}
	}

	// 2. Wire explicit outgoing CFG edges for every block.
	addEdge := func(from, to int, kind edgeKind, caseIdx int) int {
		e := cfgEdge{id: len(lm.edges), from: from, to: to, kind: kind, caseIdx: caseIdx}
		lm.edges = append(lm.edges, e)
		lm.blocks[from].outEdges = append(lm.blocks[from].outEdges, e)
		lm.blocks[to].inEdges = append(lm.blocks[to].inEdges, e)
		return e.id
	}

	for _, b := range lm.blocks {
		last := b.insns[len(b.insns)-1]
		switch last.Op {
		case 0x2b, 0x38: // br.s, br
			b.term = termJump
			tgt := lm.offToBlock[last.Targets[0]]
			b.termJumpEdge = addEdge(b.id, tgt, edgeJump, -1)

		case 0x2c, 0x2d, 0x2e, 0x2f, 0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37,
			0x39, 0x3a, 0x3b, 0x3c, 0x3d, 0x3e, 0x3f, 0x40, 0x41, 0x42, 0x43, 0x44:
			b.term = termCond
			if b.id+1 >= len(lm.blocks) {
				return lm.fail("cil-verify-error", last.Offset, "conditional branch fallthrough past end of method")
			}
			tTgt := lm.offToBlock[last.Targets[0]]
			fTgt := b.id + 1
			b.termTrueEdge = addEdge(b.id, tTgt, edgeCondTrue, -1)
			b.termFalseEdge = addEdge(b.id, fTgt, edgeCondFalse, -1)

		case 0x45: // switch
			b.term = termSwitch
			if b.id+1 >= len(lm.blocks) {
				return lm.fail("cil-verify-error", last.Offset, "switch default fallthrough past end of method")
			}
			b.termCaseEdges = make([]int, len(last.Targets))
			for ci, tOff := range last.Targets {
				b.termCaseEdges[ci] = addEdge(b.id, lm.offToBlock[tOff], edgeSwitchCase, ci)
			}
			b.termDefEdge = addEdge(b.id, b.id+1, edgeSwitchDefault, -1)

		case 0xdd, 0xde: // leave, leave.s
			b.term = termLeave
			tgt := lm.offToBlock[last.Targets[0]]
			b.termLeaveEdge = addEdge(b.id, tgt, edgeLeave, -1)

		case 0x2a: // ret
			b.term = termReturn

		case 0x7a: // throw
			b.term = termThrow

		case 0xfe1a: // rethrow
			b.term = termRethrow

		case 0xdc: // endfinally
			b.term = termEndFinally

		case 0xfe11: // endfilter
			return lm.fail("cil-eh-unsupported", last.Offset, "endfilter is not supported")

		default:
			b.term = termFallthrough
			if b.id+1 < len(lm.blocks) {
				b.termJumpEdge = addEdge(b.id, b.id+1, edgeFallthrough, -1)
			} else {
				b.fallsOffEnd = true
			}
		}
	}

	return nil
}

func sameEHScope(a, b []ehScopeFrame) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (lm *liftedCILMethod) inCatchHandler(b *ssaBlock) bool {
	for _, fr := range b.ehScope {
		if fr.isHandler && lm.body.EHClauses[fr.clauseIdx].Kind == EHClauseCatch {
			return true
		}
	}
	return false
}

func (lm *liftedCILMethod) inFinallyHandler(b *ssaBlock) bool {
	for _, fr := range b.ehScope {
		if fr.isHandler {
			k := lm.body.EHClauses[fr.clauseIdx].Kind
			if k == EHClauseFinally || k == EHClauseFault {
				return true
			}
		}
	}
	return false
}

func (lm *liftedCILMethod) inFaultHandler(b *ssaBlock) bool {
	for _, fr := range b.ehScope {
		if fr.isHandler && lm.body.EHClauses[fr.clauseIdx].Kind == EHClauseFault {
			return true
		}
	}
	return false
}

func (lm *liftedCILMethod) checkEHTransition(e cfgEdge) *cilDecompileError {
	src := lm.blocks[e.from]
	dst := lm.blocks[e.to]
	lastOff := src.insns[len(src.insns)-1].Offset

	if e.kind == edgeLeave {
		// Cannot leave out of any enclosing finally or fault handler.
		for _, fr := range src.ehScope {
			if fr.isHandler && (lm.body.EHClauses[fr.clauseIdx].Kind == EHClauseFinally || lm.body.EHClauses[fr.clauseIdx].Kind == EHClauseFault) {
				stillInside := false
				for _, dfr := range dst.ehScope {
					if dfr == fr {
						stillInside = true
						break
					}
				}
				if !stillInside {
					return lm.fail("cil-eh-unsupported", lastOff,
						fmt.Sprintf("illegal leave to IL_%04x exiting finally handler", dst.startOff))
				}
			}
		}
		// Cannot leave directly into a handler or into the interior of a try region not already entered.
		for _, dfr := range dst.ehScope {
			wasInside := false
			for _, sfr := range src.ehScope {
				if sfr == dfr {
					wasInside = true
					break
				}
			}
			if !wasInside {
				if dfr.isHandler {
					return lm.fail("cil-eh-unsupported", lastOff,
						fmt.Sprintf("illegal leave targeting handler interior IL_%04x", dst.startOff))
				}
				if dst.startOff != lm.body.EHClauses[dfr.clauseIdx].TryOffset {
					return lm.fail("cil-eh-unsupported", lastOff,
						fmt.Sprintf("illegal leave targeting try interior IL_%04x", dst.startOff))
				}
			}
		}
		return nil
	}

	// Non-leave edge: must preserve enclosing EH scope, or enter a nested try at its exact TryOffset.
	if sameEHScope(src.ehScope, dst.ehScope) {
		return nil
	}
	// Check if dst simply enters one or more nested try blocks at their TryOffset.
	if len(dst.ehScope) > len(src.ehScope) && sameEHScope(src.ehScope, dst.ehScope[:len(src.ehScope)]) {
		allTryEntries := true
		for _, extra := range dst.ehScope[len(src.ehScope):] {
			if extra.isHandler || dst.startOff != lm.body.EHClauses[extra.clauseIdx].TryOffset {
				allTryEntries = false
				break
			}
		}
		if allTryEntries {
			return nil
		}
	}
	return lm.fail("cil-eh-unsupported", lastOff,
		fmt.Sprintf("illegal control transfer from IL_%04x to IL_%04x across exception region boundary", lastOff, dst.startOff))
}

// Phase 2: Worklist stack-height and type propagation (ECMA-335 rules).
func (lm *liftedCILMethod) propagateTypes() *cilDecompileError {
	n := len(lm.blocks)
	lm.reached = make([]bool, n)
	inQueue := make([]bool, n)
	queue := make([]int, 0, n)

	enqueue := func(bid int) {
		if !inQueue[bid] {
			inQueue[bid] = true
			queue = append(queue, bid)
		}
	}

	mergeInto := func(fromOff uint32, dst int, incoming []cilType) *cilDecompileError {
		b := lm.blocks[dst]
		if !lm.reached[dst] {
			lm.reached[dst] = true
			b.entryTypes = append([]cilType{}, incoming...)
			enqueue(dst)
			return nil
		}
		if len(b.entryTypes) != len(incoming) {
			return lm.fail("cil-verify-error", b.startOff,
				fmt.Sprintf("stack height conflict at merge IL_%04x from IL_%04x: expected %d slot(s), got %d",
					b.startOff, fromOff, len(b.entryTypes), len(incoming)))
		}
		changed := false
		for s := range incoming {
			merged, ok := mergeCILTypes(b.entryTypes[s], incoming[s])
			if !ok {
				return lm.fail("cil-verify-error", b.startOff,
					fmt.Sprintf("stack type conflict at merge IL_%04x slot %d from IL_%04x: %s vs %s",
						b.startOff, s, fromOff, b.entryTypes[s].desc(), incoming[s].desc()))
			}
			if merged != b.entryTypes[s] {
				b.entryTypes[s] = merged
				changed = true
			}
		}
		if changed {
			enqueue(dst)
		}
		return nil
	}

	// Method entry bb0 starts with known empty stack ([]cilType{}).
	lm.reached[0] = true
	lm.blocks[0].entryTypes = []cilType{}
	enqueue(0)

	retTypeStr := lm.resolveGenericType(lm.body.Signature.returnType)
	isVoidRet := retTypeStr == "" || retTypeStr == "void"
	expectedRetType := cilTypeFromCSharp(retTypeStr, lm.body.GenericParams)

	visits := 0
	for head := 0; head < len(queue); head++ {
		visits++
		if visits > lm.budgets.MaxWorklist {
			return lm.fail("cil-budget-exceeded", lm.blocks[queue[head]].startOff,
				fmt.Sprintf("type propagation worklist exceeded budget MaxWorklist=%d", lm.budgets.MaxWorklist))
		}
		bid := queue[head]
		inQueue[bid] = false
		b := lm.blocks[bid]

		if b.fallsOffEnd {
			last := b.insns[len(b.insns)-1]
			return lm.fail("cil-verify-error", last.Offset, "control flow falls off end of method body")
		}

		// Seed any EH handlers protecting this reachable block.
		for _, fr := range b.ehScope {
			if !fr.isHandler {
				eh := lm.body.EHClauses[fr.clauseIdx]
				hid := lm.offToBlock[eh.HandlerOffset]
				var hStack []cilType
				if eh.Kind == EHClauseCatch {
					ct := eh.CatchType
					if ct == "" {
						ct = "System.Exception"
					}
					hStack = []cilType{cilTypeFromCSharp(ct, lm.body.GenericParams)}
				} else {
					hStack = []cilType{}
				}
				if err := mergeInto(b.startOff, hid, hStack); err != nil {
					return err
				}
			}
		}

		stk := append([]cilType{}, b.entryTypes...)
		push := func(off uint32, t cilType) *cilDecompileError {
			stk = append(stk, t)
			if lm.body.MaxStack > 0 && len(stk) > int(lm.body.MaxStack) {
				return lm.fail("cil-verify-error", off,
					fmt.Sprintf("evaluation stack depth %d exceeds MaxStack %d", len(stk), lm.body.MaxStack))
			}
			if len(stk) > lm.budgets.MaxStackSlots {
				return lm.fail("cil-budget-exceeded", off,
					fmt.Sprintf("evaluation stack depth %d exceeds budget MaxStackSlots=%d", len(stk), lm.budgets.MaxStackSlots))
			}
			return nil
		}
		pop := func(off uint32, mn string) (cilType, *cilDecompileError) {
			if len(stk) == 0 {
				return cilType{}, lm.fail("cil-verify-error", off,
					fmt.Sprintf("evaluation stack underflow on %s", mn))
			}
			top := stk[len(stk)-1]
			stk = stk[:len(stk)-1]
			return top, nil
		}

		for _, ins := range b.insns {
			switch ins.Op {
			case 0x00, 0x01, 0xfe12, 0xfe13, 0xfe14, 0xfe16: // nop, break, prefixes

			case 0x02, 0x03, 0x04, 0x05, 0x0e, 0xfe09: // ldarg*
				at, ok := lm.argType(int(ins.IntArg))
				if !ok {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("argument index %d out of range (count=%d)", ins.IntArg, lm.totalArgCount()))
				}
				if err := push(ins.Offset, at); err != nil {
					return err
				}

			case 0x0f, 0xfe0a: // ldarga*
				at, ok := lm.argType(int(ins.IntArg))
				if !ok {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("argument index %d out of range (count=%d)", ins.IntArg, lm.totalArgCount()))
				}
				if err := push(ins.Offset, cilType{kind: stkManagedPtr, csType: "ref " + at.declType()}); err != nil {
					return err
				}

			case 0x10, 0xfe0b: // starg*
				val, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				at, ok := lm.argType(int(ins.IntArg))
				if !ok {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("argument index %d out of range (count=%d)", ins.IntArg, lm.totalArgCount()))
				}
				if !isAssignableTo(val, at) {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("starg type mismatch: cannot store %s into %s", val.desc(), at.desc()))
				}

			case 0x06, 0x07, 0x08, 0x09, 0x11, 0xfe0c: // ldloc*
				lt, ok := lm.localType(int(ins.IntArg))
				if !ok {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("local index %d out of range (locals=%d)", ins.IntArg, len(lm.body.LocalTypes)))
				}
				if err := push(ins.Offset, lt); err != nil {
					return err
				}

			case 0x12, 0xfe0d: // ldloca*
				lt, ok := lm.localType(int(ins.IntArg))
				if !ok {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("local index %d out of range (locals=%d)", ins.IntArg, len(lm.body.LocalTypes)))
				}
				if err := push(ins.Offset, cilType{kind: stkManagedPtr, csType: "ref " + lt.declType()}); err != nil {
					return err
				}

			case 0x0a, 0x0b, 0x0c, 0x0d, 0x13, 0xfe0e: // stloc*
				val, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				lt, ok := lm.localType(int(ins.IntArg))
				if !ok {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("local index %d out of range (locals=%d)", ins.IntArg, len(lm.body.LocalTypes)))
				}
				if !isAssignableTo(val, lt) {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("stloc.%d type mismatch: cannot store %s into %s", ins.IntArg, val.desc(), lt.desc()))
				}

			case 0x14: // ldnull
				if err := push(ins.Offset, typeNull); err != nil {
					return err
				}
			case 0x15, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f, 0x20:
				if err := push(ins.Offset, typeInt32); err != nil {
					return err
				}
			case 0x21:
				if err := push(ins.Offset, typeInt64); err != nil {
					return err
				}
			case 0x22:
				if err := push(ins.Offset, typeFloat); err != nil {
					return err
				}
			case 0x23:
				if err := push(ins.Offset, typeDouble); err != nil {
					return err
				}
			case 0x72: // ldstr
				if err := push(ins.Offset, typeString); err != nil {
					return err
				}

			case 0x25: // dup
				top, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if err := push(ins.Offset, top); err != nil {
					return err
				}
				if err := push(ins.Offset, top); err != nil {
					return err
				}

			case 0x26: // pop
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}

			case 0x58, 0x59, 0x5a, 0x5b, 0x5c, 0x5d, 0x5e, 0x5f, 0x60, 0x61, 0x62, 0x63, 0x64,
				0xd6, 0xd7, 0xd8, 0xd9, 0xda, 0xdb:
				rhs, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				lhs, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				res, ok := binaryArithResult(lhs, rhs, ins.Op)
				if !ok {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("incompatible operand types for %s: %s and %s", ins.Mnemonic, lhs.desc(), rhs.desc()))
				}
				if err := push(ins.Offset, res); err != nil {
					return err
				}

			case 0x65: // neg
				a, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if a.kind != stkInt32 && a.kind != stkInt64 && a.kind != stkNativeInt && a.kind != stkFloat {
					return lm.fail("cil-verify-error", ins.Offset, fmt.Sprintf("invalid operand type %s for neg", a.desc()))
				}
				if err := push(ins.Offset, a); err != nil {
					return err
				}

			case 0x66: // not
				a, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if a.kind != stkInt32 && a.kind != stkInt64 && a.kind != stkNativeInt {
					return lm.fail("cil-verify-error", ins.Offset, fmt.Sprintf("invalid operand type %s for not", a.desc()))
				}
				if err := push(ins.Offset, a); err != nil {
					return err
				}

			case 0xfe01, 0xfe02, 0xfe03, 0xfe04, 0xfe05: // ceq, cgt, cgt.un, clt, clt.un
				rhs, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				lhs, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if !comparableTypes(lhs, rhs, ins.Op == 0xfe01) {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("incompatible comparison operands for %s: %s and %s", ins.Mnemonic, lhs.desc(), rhs.desc()))
				}
				if err := push(ins.Offset, typeInt32); err != nil {
					return err
				}

			case 0x67, 0x68, 0x69, 0x6a, 0x6b, 0x6c, 0x6d, 0x6e, 0x76, 0xd1, 0xd2, 0xd3, 0xe0,
				0x82, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89, 0x8a, 0x8b,
				0xb3, 0xb4, 0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xd4, 0xd5:
				a, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if a.kind != stkInt32 && a.kind != stkInt64 && a.kind != stkNativeInt && a.kind != stkFloat {
					return lm.fail("cil-verify-error", ins.Offset, fmt.Sprintf("invalid operand type %s for %s", a.desc(), ins.Mnemonic))
				}
				if err := push(ins.Offset, convResultType(ins.Op)); err != nil {
					return err
				}

			case 0x28, 0x6f, 0x73: // call, callvirt, newobj
				callee, sig := lm.asm.resolveCallSig(ins.Token)
				if !sig.parsed {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("unresolved method signature for %s token 0x%08x (%s)", ins.Mnemonic, ins.Token, callee))
				}
				for i := len(sig.paramTypes) - 1; i >= 0; i-- {
					argVal, err := pop(ins.Offset, ins.Mnemonic)
					if err != nil {
						return err
					}
					pt := cilTypeFromCSharp(lm.resolveGenericType(sig.paramTypes[i]), lm.body.GenericParams)
					if !isAssignableTo(argVal, pt) {
						return lm.fail("cil-verify-error", ins.Offset,
							fmt.Sprintf("call %s arg %d type mismatch: got %s, want %s", callee, i, argVal.desc(), pt.desc()))
					}
				}
				if ins.Op == 0x73 { // newobj
					ctorType := strings.TrimSuffix(strings.TrimSuffix(callee, "..ctor"), ".ctor")
					if err := push(ins.Offset, cilTypeFromCSharp(ctorType, lm.body.GenericParams)); err != nil {
						return err
					}
				} else {
					if sig.hasThis {
						if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
							return err
						}
					}
					rt := lm.resolveGenericType(sig.returnType)
					if rt != "" && rt != "void" {
						if err := push(ins.Offset, cilTypeFromCSharp(rt, lm.body.GenericParams)); err != nil {
							return err
						}
					}
				}

			case 0x7b: // ldfld
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}
				ft := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveFieldType(ins.Token)), lm.body.GenericParams)
				if err := push(ins.Offset, ft); err != nil {
					return err
				}
			case 0x7c: // ldflda
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}
				ft := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveFieldType(ins.Token)), lm.body.GenericParams)
				if err := push(ins.Offset, cilType{kind: stkManagedPtr, csType: "ref " + ft.declType()}); err != nil {
					return err
				}
			case 0x7d: // stfld
				val, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}
				ft := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveFieldType(ins.Token)), lm.body.GenericParams)
				if !isAssignableTo(val, ft) {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("stfld type mismatch: cannot store %s into %s", val.desc(), ft.desc()))
				}
			case 0x7e: // ldsfld
				ft := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveFieldType(ins.Token)), lm.body.GenericParams)
				if err := push(ins.Offset, ft); err != nil {
					return err
				}
			case 0x7f: // ldsflda
				ft := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveFieldType(ins.Token)), lm.body.GenericParams)
				if err := push(ins.Offset, cilType{kind: stkManagedPtr, csType: "ref " + ft.declType()}); err != nil {
					return err
				}
			case 0x80: // stsfld
				val, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				ft := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveFieldType(ins.Token)), lm.body.GenericParams)
				if !isAssignableTo(val, ft) {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("stsfld type mismatch: cannot store %s into %s", val.desc(), ft.desc()))
				}

			case 0x8d: // newarr
				sz, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if sz.kind != stkInt32 && sz.kind != stkNativeInt {
					return lm.fail("cil-verify-error", ins.Offset, fmt.Sprintf("newarr length must be integer, got %s", sz.desc()))
				}
				elemType := lm.resolveGenericType(lm.asm.resolveToken(ins.Token))
				if err := push(ins.Offset, cilType{kind: stkRef, csType: elemType + "[]"}); err != nil {
					return err
				}
			case 0x8e: // ldlen
				arr, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if arr.kind != stkRef {
					return lm.fail("cil-verify-error", ins.Offset, fmt.Sprintf("ldlen requires array reference, got %s", arr.desc()))
				}
				if err := push(ins.Offset, typeNInt); err != nil {
					return err
				}
			case 0x90, 0x91, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9a, 0xa3: // ldelem*
				idx, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				arr, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if (idx.kind != stkInt32 && idx.kind != stkNativeInt) || arr.kind != stkRef {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("invalid %s operands: array=%s index=%s", ins.Mnemonic, arr.desc(), idx.desc()))
				}
				if err := push(ins.Offset, lm.ldelemType(ins)); err != nil {
					return err
				}
			case 0x8f: // ldelema
				idx, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				arr, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if (idx.kind != stkInt32 && idx.kind != stkNativeInt) || arr.kind != stkRef {
					return lm.fail("cil-verify-error", ins.Offset, "invalid ldelema operands")
				}
				et := lm.resolveGenericType(lm.asm.resolveToken(ins.Token))
				if err := push(ins.Offset, cilType{kind: stkManagedPtr, csType: "ref " + et}); err != nil {
					return err
				}
			case 0x9b, 0x9c, 0x9d, 0x9e, 0x9f, 0xa0, 0xa1, 0xa2, 0xa4: // stelem*
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}
				idx, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				arr, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if (idx.kind != stkInt32 && idx.kind != stkNativeInt) || arr.kind != stkRef {
					return lm.fail("cil-verify-error", ins.Offset, "invalid stelem operands")
				}

			case 0x46, 0x47, 0x48, 0x49, 0x4a, 0x4b, 0x4c, 0x4d, 0x4e, 0x4f, 0x50, 0x71: // ldind*, ldobj
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}
				if err := push(ins.Offset, lm.ldindType(ins)); err != nil {
					return err
				}
			case 0x51, 0x52, 0x53, 0x54, 0x55, 0x56, 0x57, 0xdf, 0x81: // stind*, stobj
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}
			case 0xfe15: // initobj
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}

			case 0x8c: // box
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}
				if err := push(ins.Offset, typeObject); err != nil {
					return err
				}
			case 0x74, 0x79, 0xa5: // castclass, unbox, unbox.any
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}
				tt := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveToken(ins.Token)), lm.body.GenericParams)
				if ins.Op == 0x79 {
					tt = cilType{kind: stkManagedPtr, csType: "ref " + tt.declType()}
				}
				if err := push(ins.Offset, tt); err != nil {
					return err
				}
			case 0x75: // isinst
				v, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if v.kind != stkRef {
					return lm.fail("cil-verify-error", ins.Offset, fmt.Sprintf("isinst requires object reference, got %s", v.desc()))
				}
				tt := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveToken(ins.Token)), lm.body.GenericParams)
				if err := push(ins.Offset, tt); err != nil {
					return err
				}

			case 0xd0: // ldtoken
				if err := push(ins.Offset, cilType{kind: stkValueType, csType: "System.RuntimeHandle"}); err != nil {
					return err
				}
			case 0xfe1c: // sizeof
				if err := push(ins.Offset, typeInt32); err != nil {
					return err
				}
			case 0xfe06: // ldftn
				if err := push(ins.Offset, typeNInt); err != nil {
					return err
				}
			case 0xfe07, 0xfe0f: // ldvirtftn, localloc
				if _, err := pop(ins.Offset, ins.Mnemonic); err != nil {
					return err
				}
				if err := push(ins.Offset, typeNInt); err != nil {
					return err
				}

			case 0x2b, 0x38: // br.s, br

			case 0x2c, 0x39, 0x2d, 0x3a: // brfalse*, brtrue*
				cond, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if cond.kind != stkInt32 && cond.kind != stkInt64 && cond.kind != stkNativeInt && cond.kind != stkRef {
					return lm.fail("cil-verify-error", ins.Offset, fmt.Sprintf("invalid branch condition type %s for %s", cond.desc(), ins.Mnemonic))
				}

			case 0x2e, 0x2f, 0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37,
				0x3b, 0x3c, 0x3d, 0x3e, 0x3f, 0x40, 0x41, 0x42, 0x43, 0x44:
				rhs, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				lhs, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				eqOnly := ins.Op == 0x2e || ins.Op == 0x3b || ins.Op == 0x33 || ins.Op == 0x40
				if !comparableTypes(lhs, rhs, eqOnly) {
					return lm.fail("cil-verify-error", ins.Offset,
						fmt.Sprintf("incompatible branch operands for %s: %s and %s", ins.Mnemonic, lhs.desc(), rhs.desc()))
				}

			case 0x45: // switch
				val, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if val.kind != stkInt32 && val.kind != stkNativeInt {
					return lm.fail("cil-verify-error", ins.Offset, fmt.Sprintf("switch operand must be integer, got %s", val.desc()))
				}

			case 0xdd, 0xde: // leave, leave.s
				stk = []cilType{}

			case 0xdc: // endfinally
				if !lm.inFinallyHandler(b) {
					return lm.fail("cil-eh-unsupported", ins.Offset, "endfinally outside finally handler")
				}
				stk = []cilType{}

			case 0x7a: // throw
				ex, err := pop(ins.Offset, ins.Mnemonic)
				if err != nil {
					return err
				}
				if ex.kind != stkRef {
					return lm.fail("cil-verify-error", ins.Offset, fmt.Sprintf("throw requires reference type, got %s", ex.desc()))
				}
				stk = []cilType{}

			case 0xfe1a: // rethrow
				if !lm.inCatchHandler(b) {
					return lm.fail("cil-eh-unsupported", ins.Offset, "rethrow outside catch handler")
				}
				stk = []cilType{}

			case 0x2a: // ret
				if lm.inFinallyHandler(b) {
					return lm.fail("cil-eh-unsupported", ins.Offset, "ret is illegal inside finally handler")
				}
				if isVoidRet {
					if len(stk) != 0 {
						return lm.fail("cil-verify-error", ins.Offset,
							fmt.Sprintf("void method returns with non-empty evaluation stack (depth=%d)", len(stk)))
					}
				} else {
					if len(stk) != 1 {
						return lm.fail("cil-verify-error", ins.Offset,
							fmt.Sprintf("non-void method (%s) ret expects stack height 1, got %d", retTypeStr, len(stk)))
					}
					rv := stk[0]
					stk = []cilType{}
					if !isAssignableTo(rv, expectedRetType) {
						return lm.fail("cil-verify-error", ins.Offset,
							fmt.Sprintf("return type mismatch: stack has %s, signature expects %s", rv.desc(), expectedRetType.desc()))
					}
				}

			default:
				return lm.fail("cil-verify-error", ins.Offset,
					fmt.Sprintf("unsupported CIL opcode %s (0x%x)", ins.Mnemonic, ins.Op))
			}
		}

		b.exitTypes = stk

		// Propagate along all explicit outgoing CFG edges.
		for _, e := range b.outEdges {
			if err := lm.checkEHTransition(e); err != nil {
				return err
			}
			outStk := b.exitTypes
			if e.kind == edgeLeave {
				outStk = []cilType{}
			}
			if err := mergeInto(b.insns[len(b.insns)-1].Offset, e.to, outStk); err != nil {
				return err
			}
		}
	}

	return nil
}

func convResultType(op uint16) cilType {
	switch op {
	case 0x67, 0x82, 0xb3:
		return cilType{kind: stkInt32, csType: "sbyte"}
	case 0x68, 0x83, 0xb5:
		return cilType{kind: stkInt32, csType: "short"}
	case 0x69, 0x84, 0xb7:
		return typeInt32
	case 0x6a, 0x85, 0xb9:
		return typeInt64
	case 0x6b:
		return typeFloat
	case 0x6c, 0x76:
		return typeDouble
	case 0x6d, 0x88, 0xb8:
		return typeUInt32
	case 0x6e, 0x89, 0xba:
		return typeUInt64
	case 0xd1, 0x87, 0xb6:
		return cilType{kind: stkInt32, csType: "ushort"}
	case 0xd2, 0x86, 0xb4:
		return cilType{kind: stkInt32, csType: "byte"}
	case 0xd3, 0x8a, 0xd4:
		return typeNInt
	case 0xe0, 0x8b, 0xd5:
		return typeNUInt
	default:
		return typeInt32
	}
}

func (lm *liftedCILMethod) ldelemType(ins CILInsn) cilType {
	switch ins.Op {
	case 0x90:
		return cilType{kind: stkInt32, csType: "sbyte"}
	case 0x91:
		return cilType{kind: stkInt32, csType: "byte"}
	case 0x92:
		return cilType{kind: stkInt32, csType: "short"}
	case 0x93:
		return cilType{kind: stkInt32, csType: "ushort"}
	case 0x94:
		return typeInt32
	case 0x95:
		return typeUInt32
	case 0x96:
		return typeInt64
	case 0x97:
		return typeNInt
	case 0x98:
		return typeFloat
	case 0x99:
		return typeDouble
	case 0x9a:
		return typeObject
	case 0xa3:
		return cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveToken(ins.Token)), lm.body.GenericParams)
	default:
		return typeObject
	}
}

func (lm *liftedCILMethod) ldindType(ins CILInsn) cilType {
	switch ins.Op {
	case 0x46:
		return cilType{kind: stkInt32, csType: "sbyte"}
	case 0x47:
		return cilType{kind: stkInt32, csType: "byte"}
	case 0x48:
		return cilType{kind: stkInt32, csType: "short"}
	case 0x49:
		return cilType{kind: stkInt32, csType: "ushort"}
	case 0x4a:
		return typeInt32
	case 0x4b:
		return typeUInt32
	case 0x4c:
		return typeInt64
	case 0x4d:
		return typeNInt
	case 0x4e:
		return typeFloat
	case 0x4f:
		return typeDouble
	case 0x50:
		return typeObject
	case 0x71:
		return cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveToken(ins.Token)), lm.body.GenericParams)
	default:
		return typeObject
	}
}

// Phase 3: Build SSA value graph with pre-allocated PHIs, edge backfilling,
// loop-safe trivial PHI elimination, and side-effect materialization analysis.
func (lm *liftedCILMethod) buildSSAValues() *cilDecompileError {
	// Identify mutated arguments and locals across all reachable blocks.
	for _, b := range lm.blocks {
		if !lm.reached[b.id] {
			continue
		}
		for _, ins := range b.insns {
			switch ins.Op {
			case 0x10, 0xfe0b, 0x0f, 0xfe0a: // starg, ldarga
				lm.writtenArgs[int(ins.IntArg)] = true
			case 0x0a, 0x0b, 0x0c, 0x0d, 0x13, 0xfe0e, 0x12, 0xfe0d: // stloc, ldloca
				lm.writtenLocals[int(ins.IntArg)] = true
			}
		}
	}

	// 1. Pre-allocate entry PHIs (or catch exception node) for every reachable
	//    block with a non-empty entry stack.
	for _, b := range lm.blocks {
		if !lm.reached[b.id] {
			continue
		}
		if eh, isCatch := lm.catchByBlock[b.id]; isCatch {
			ct := eh.CatchType
			if ct == "" {
				ct = "System.Exception"
			}
			vid, err := lm.allocValue(&ssaValue{
				name:     fmt.Sprintf("v_%04x_ex", b.startOff),
				blockID:  b.id,
				stmtIdx:  -1,
				offset:   b.startOff,
				op:       valCatchException,
				mnemonic: "catch_exception",
				typ:      b.entryTypes[0],
				strVal:   ct,
			})
			if err != nil {
				return err
			}
			b.entryVals = []int{vid}
			continue
		}
		if len(b.entryTypes) > 0 {
			b.phis = make([]int, len(b.entryTypes))
			b.entryVals = make([]int, len(b.entryTypes))
			for slot, t := range b.entryTypes {
				pid, err := lm.allocValue(&ssaValue{
					name:     fmt.Sprintf("p_b%d_s%d", b.id, slot),
					blockID:  b.id,
					stmtIdx:  -1,
					offset:   b.startOff,
					op:       valPhi,
					mnemonic: "phi",
					typ:      t,
					phiSlot:  slot,
				})
				if err != nil {
					return err
				}
				b.phis[slot] = pid
				b.entryVals[slot] = pid
			}
		}
	}

	// 2. Simulate every reachable block independently to produce exit value vectors.
	retTypeStr := lm.resolveGenericType(lm.body.Signature.returnType)
	isVoidRet := retTypeStr == "" || retTypeStr == "void"

	for _, b := range lm.blocks {
		if !lm.reached[b.id] {
			continue
		}
		stk := append([]int(nil), b.entryVals...)
		pop := func() int {
			top := stk[len(stk)-1]
			stk = stk[:len(stk)-1]
			return top
		}
		push := func(id int) {
			stk = append(stk, id)
		}

		for _, ins := range b.insns {
			resSeq := 0
			emitVal := func(v *ssaValue) (int, *cilDecompileError) {
				v.name = fmt.Sprintf("v_%04x_%d", ins.Offset, resSeq)
				resSeq++
				v.blockID = b.id
				v.offset = ins.Offset
				v.stmtIdx = len(b.stmts)
				id, err := lm.allocValue(v)
				if err != nil {
					return -1, err
				}
				b.stmts = append(b.stmts, ssaStmt{
					kind:     stmtEval,
					offset:   ins.Offset,
					mnemonic: ins.Mnemonic,
					valID:    id,
				})
				return id, nil
			}

			switch ins.Op {
			case 0x00, 0x01, 0xfe12, 0xfe13, 0xfe14, 0xfe16: // nop, prefixes

			case 0x02, 0x03, 0x04, 0x05, 0x0e, 0xfe09: // ldarg*
				idx := int(ins.IntArg)
				at, _ := lm.argType(idx)
				id, err := emitVal(&ssaValue{
					op:       valArg,
					mnemonic: "ldarg",
					typ:      at,
					strVal:   lm.argName(idx),
					argIdx:   idx,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x0f, 0xfe0a: // ldarga*
				idx := int(ins.IntArg)
				at, _ := lm.argType(idx)
				id, err := emitVal(&ssaValue{
					op:       valArgAddr,
					mnemonic: "ldarga",
					typ:      cilType{kind: stkManagedPtr, csType: "ref " + at.declType()},
					strVal:   lm.argName(idx),
					argIdx:   idx,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x10, 0xfe0b: // starg*
				idx := int(ins.IntArg)
				val := pop()
				b.stmts = append(b.stmts, ssaStmt{
					kind:     stmtStoreArg,
					offset:   ins.Offset,
					mnemonic: "starg",
					target:   lm.argName(idx),
					args:     []int{val},
					argIdx:   idx,
				})

			case 0x06, 0x07, 0x08, 0x09, 0x11, 0xfe0c: // ldloc*
				idx := int(ins.IntArg)
				lt, _ := lm.localType(idx)
				id, err := emitVal(&ssaValue{
					op:       valLocalLoad,
					mnemonic: "ldloc",
					typ:      lt,
					strVal:   lm.localName(idx),
					localIdx: idx,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x12, 0xfe0d: // ldloca*
				idx := int(ins.IntArg)
				lt, _ := lm.localType(idx)
				id, err := emitVal(&ssaValue{
					op:       valLocalAddr,
					mnemonic: "ldloca",
					typ:      cilType{kind: stkManagedPtr, csType: "ref " + lt.declType()},
					strVal:   lm.localName(idx),
					localIdx: idx,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x0a, 0x0b, 0x0c, 0x0d, 0x13, 0xfe0e: // stloc*
				idx := int(ins.IntArg)
				val := pop()
				b.stmts = append(b.stmts, ssaStmt{
					kind:     stmtStoreLocal,
					offset:   ins.Offset,
					mnemonic: "stloc",
					target:   lm.localName(idx),
					args:     []int{val},
					localIdx: idx,
				})

			case 0x14: // ldnull
				id, err := emitVal(&ssaValue{op: valConstNull, mnemonic: "ldnull", typ: typeNull})
				if err != nil {
					return err
				}
				push(id)

			case 0x15, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f, 0x20:
				id, err := emitVal(&ssaValue{op: valConstInt, mnemonic: ins.Mnemonic, typ: typeInt32, intVal: ins.IntArg})
				if err != nil {
					return err
				}
				push(id)

			case 0x21:
				id, err := emitVal(&ssaValue{op: valConstLong, mnemonic: ins.Mnemonic, typ: typeInt64, intVal: ins.IntArg})
				if err != nil {
					return err
				}
				push(id)

			case 0x22:
				id, err := emitVal(&ssaValue{op: valConstFloat, mnemonic: ins.Mnemonic, typ: typeFloat, floatVal: ins.FloatArg})
				if err != nil {
					return err
				}
				push(id)

			case 0x23:
				id, err := emitVal(&ssaValue{op: valConstDouble, mnemonic: ins.Mnemonic, typ: typeDouble, floatVal: ins.FloatArg})
				if err != nil {
					return err
				}
				push(id)

			case 0x72: // ldstr
				id, err := emitVal(&ssaValue{
					op:       valConstString,
					mnemonic: "ldstr",
					typ:      typeString,
					strVal:   fmt.Sprintf("%q", lm.asm.readUserString(ins.Token)),
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x25: // dup — copies ValueID only (0 new nodes!)
				top := stk[len(stk)-1]
				push(top)

			case 0x26: // pop
				val := pop()
				b.stmts = append(b.stmts, ssaStmt{
					kind:     stmtDrop,
					offset:   ins.Offset,
					mnemonic: "pop",
					valID:    val,
				})

			case 0x58, 0x59, 0x5a, 0x5b, 0x5c, 0x5d, 0x5e, 0x5f, 0x60, 0x61, 0x62, 0x63, 0x64:
				rhs, lhs := pop(), pop()
				resType, _ := binaryArithResult(lm.values[lhs].typ, lm.values[rhs].typ, ins.Op)
				opSym := map[uint16]string{
					0x58: "+", 0x59: "-", 0x5a: "*", 0x5b: "/", 0x5c: "/",
					0x5d: "%", 0x5e: "%", 0x5f: "&", 0x60: "|", 0x61: "^",
					0x62: "<<", 0x63: ">>", 0x64: ">>",
				}[ins.Op]
				id, err := emitVal(&ssaValue{
					op:       valBinary,
					mnemonic: ins.Mnemonic,
					typ:      resType,
					args:     []int{lhs, rhs},
					opSym:    opSym,
					unsigned: ins.Op == 0x5c || ins.Op == 0x5e || ins.Op == 0x64,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0xd6, 0xd7, 0xd8, 0xd9, 0xda, 0xdb: // checked arithmetic
				rhs, lhs := pop(), pop()
				resType, _ := binaryArithResult(lm.values[lhs].typ, lm.values[rhs].typ, ins.Op)
				opSym := map[uint16]string{
					0xd6: "+", 0xd7: "+", 0xd8: "*", 0xd9: "*", 0xda: "-", 0xdb: "-",
				}[ins.Op]
				id, err := emitVal(&ssaValue{
					op:       valCheckedBinary,
					mnemonic: "checked_" + ins.Mnemonic,
					typ:      resType,
					args:     []int{lhs, rhs},
					opSym:    opSym,
					unsigned: ins.Op == 0xd7 || ins.Op == 0xd9 || ins.Op == 0xdb,
					checked:  true,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x65, 0x66: // neg, not
				a := pop()
				sym := "-"
				if ins.Op == 0x66 {
					sym = "~"
				}
				id, err := emitVal(&ssaValue{
					op:       valUnary,
					mnemonic: ins.Mnemonic,
					typ:      lm.values[a].typ,
					args:     []int{a},
					opSym:    sym,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0xfe01, 0xfe02, 0xfe03, 0xfe04, 0xfe05: // ceq, cgt, cgt.un, clt, clt.un
				rhs, lhs := pop(), pop()
				sym := map[uint16]string{
					0xfe01: "==", 0xfe02: ">", 0xfe03: ">", 0xfe04: "<", 0xfe05: "<",
				}[ins.Op]
				id, err := emitVal(&ssaValue{
					op:       valCompare,
					mnemonic: ins.Mnemonic,
					typ:      typeInt32,
					args:     []int{lhs, rhs},
					opSym:    sym,
					unsigned: ins.Op == 0xfe03 || ins.Op == 0xfe05,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x67, 0x68, 0x69, 0x6a, 0x6b, 0x6c, 0x6d, 0x6e, 0x76, 0xd1, 0xd2, 0xd3, 0xe0:
				a := pop()
				rt := convResultType(ins.Op)
				id, err := emitVal(&ssaValue{
					op:       valConv,
					mnemonic: ins.Mnemonic,
					typ:      rt,
					args:     []int{a},
					strVal:   rt.declType(),
					unsigned: ins.Op == 0x76,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x82, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89, 0x8a, 0x8b,
				0xb3, 0xb4, 0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xd4, 0xd5:
				a := pop()
				rt := convResultType(ins.Op)
				id, err := emitVal(&ssaValue{
					op:       valCheckedConv,
					mnemonic: "checked_conv." + rt.declType(),
					typ:      rt,
					args:     []int{a},
					strVal:   rt.declType(),
					unsigned: ins.Op >= 0x82 && ins.Op <= 0x8b,
					checked:  true,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x28, 0x6f, 0x73: // call, callvirt, newobj
				callee, sig := lm.asm.resolveCallSig(ins.Token)
				nArgs := len(sig.paramTypes)
				callArgs := make([]int, nArgs)
				for i := nArgs - 1; i >= 0; i-- {
					callArgs[i] = pop()
				}
				if ins.Op == 0x73 {
					ctorType := strings.TrimSuffix(strings.TrimSuffix(callee, "..ctor"), ".ctor")
					id, err := emitVal(&ssaValue{
						op:       valNewObj,
						mnemonic: "newobj",
						typ:      cilTypeFromCSharp(ctorType, lm.body.GenericParams),
						args:     callArgs,
						strVal:   ctorType,
					})
					if err != nil {
						return err
					}
					push(id)
				} else {
					var fullArgs []int
					target := callee
					if sig.hasThis {
						recv := pop()
						fullArgs = append([]int{recv}, callArgs...)
						if dot := strings.LastIndexByte(callee, '.'); dot >= 0 {
							target = callee[dot+1:]
						}
					} else {
						fullArgs = callArgs
					}
					rt := lm.resolveGenericType(sig.returnType)
					if rt == "" || rt == "void" {
						b.stmts = append(b.stmts, ssaStmt{
							kind:     stmtCallVoid,
							offset:   ins.Offset,
							mnemonic: "call_void",
							target:   target,
							args:     fullArgs,
							hasThis:  sig.hasThis,
						})
					} else {
						id, err := emitVal(&ssaValue{
							op:       valCall,
							mnemonic: "call",
							typ:      cilTypeFromCSharp(rt, lm.body.GenericParams),
							args:     fullArgs,
							strVal:   target,
							hasThis:  sig.hasThis,
						})
						if err != nil {
							return err
						}
						push(id)
					}
				}

			case 0x7b: // ldfld
				obj := pop()
				fld := lm.asm.resolveToken(ins.Token)
				if dot := strings.LastIndexByte(fld, '.'); dot >= 0 {
					fld = fld[dot+1:]
				}
				ft := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveFieldType(ins.Token)), lm.body.GenericParams)
				id, err := emitVal(&ssaValue{
					op:       valFieldLoad,
					mnemonic: "ldfld",
					typ:      ft,
					args:     []int{obj},
					strVal:   fld,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x7c: // ldflda
				obj := pop()
				fld := lm.asm.resolveToken(ins.Token)
				if dot := strings.LastIndexByte(fld, '.'); dot >= 0 {
					fld = fld[dot+1:]
				}
				ft := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveFieldType(ins.Token)), lm.body.GenericParams)
				id, err := emitVal(&ssaValue{
					op:       valFieldAddr,
					mnemonic: "ldflda",
					typ:      cilType{kind: stkManagedPtr, csType: "ref " + ft.declType()},
					args:     []int{obj},
					strVal:   fld,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x7d: // stfld
				val, obj := pop(), pop()
				fld := lm.asm.resolveToken(ins.Token)
				if dot := strings.LastIndexByte(fld, '.'); dot >= 0 {
					fld = fld[dot+1:]
				}
				b.stmts = append(b.stmts, ssaStmt{
					kind:     stmtStoreField,
					offset:   ins.Offset,
					mnemonic: "stfld",
					target:   fld,
					args:     []int{obj, val},
				})

			case 0x7e: // ldsfld
				fld := lm.asm.resolveToken(ins.Token)
				ft := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveFieldType(ins.Token)), lm.body.GenericParams)
				id, err := emitVal(&ssaValue{
					op:       valStaticFieldLoad,
					mnemonic: "ldsfld",
					typ:      ft,
					strVal:   fld,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x7f: // ldsflda
				fld := lm.asm.resolveToken(ins.Token)
				ft := cilTypeFromCSharp(lm.resolveGenericType(lm.asm.resolveFieldType(ins.Token)), lm.body.GenericParams)
				id, err := emitVal(&ssaValue{
					op:       valStaticFieldAddr,
					mnemonic: "ldsflda",
					typ:      cilType{kind: stkManagedPtr, csType: "ref " + ft.declType()},
					strVal:   fld,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x80: // stsfld
				val := pop()
				fld := lm.asm.resolveToken(ins.Token)
				b.stmts = append(b.stmts, ssaStmt{
					kind:     stmtStoreStaticField,
					offset:   ins.Offset,
					mnemonic: "stsfld",
					target:   fld,
					args:     []int{val},
				})

			case 0x8d: // newarr
				sz := pop()
				et := lm.resolveGenericType(lm.asm.resolveToken(ins.Token))
				id, err := emitVal(&ssaValue{
					op:       valNewArr,
					mnemonic: "newarr",
					typ:      cilType{kind: stkRef, csType: et + "[]"},
					args:     []int{sz},
					strVal:   et,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x8e: // ldlen
				arr := pop()
				id, err := emitVal(&ssaValue{
					op:       valArrayLen,
					mnemonic: "ldlen",
					typ:      typeNInt,
					args:     []int{arr},
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x90, 0x91, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9a, 0xa3:
				idx, arr := pop(), pop()
				id, err := emitVal(&ssaValue{
					op:       valArrayLoad,
					mnemonic: ins.Mnemonic,
					typ:      lm.ldelemType(ins),
					args:     []int{arr, idx},
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x8f: // ldelema
				idx, arr := pop(), pop()
				et := lm.resolveGenericType(lm.asm.resolveToken(ins.Token))
				id, err := emitVal(&ssaValue{
					op:       valArrayElemAddr,
					mnemonic: "ldelema",
					typ:      cilType{kind: stkManagedPtr, csType: "ref " + et},
					args:     []int{arr, idx},
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x9b, 0x9c, 0x9d, 0x9e, 0x9f, 0xa0, 0xa1, 0xa2, 0xa4:
				val, idx, arr := pop(), pop(), pop()
				b.stmts = append(b.stmts, ssaStmt{
					kind:     stmtStoreElem,
					offset:   ins.Offset,
					mnemonic: ins.Mnemonic,
					args:     []int{arr, idx, val},
				})

			case 0x46, 0x47, 0x48, 0x49, 0x4a, 0x4b, 0x4c, 0x4d, 0x4e, 0x4f, 0x50, 0x71:
				ptr := pop()
				id, err := emitVal(&ssaValue{
					op:       valIndLoad,
					mnemonic: ins.Mnemonic,
					typ:      lm.ldindType(ins),
					args:     []int{ptr},
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x51, 0x52, 0x53, 0x54, 0x55, 0x56, 0x57, 0xdf, 0x81:
				val, ptr := pop(), pop()
				b.stmts = append(b.stmts, ssaStmt{
					kind:     stmtStoreInd,
					offset:   ins.Offset,
					mnemonic: ins.Mnemonic,
					args:     []int{ptr, val},
				})

			case 0xfe15: // initobj
				ptr := pop()
				b.stmts = append(b.stmts, ssaStmt{
					kind:     stmtInitObj,
					offset:   ins.Offset,
					mnemonic: "initobj",
					target:   lm.resolveGenericType(lm.asm.resolveToken(ins.Token)),
					args:     []int{ptr},
				})

			case 0x8c: // box
				a := pop()
				id, err := emitVal(&ssaValue{op: valBox, mnemonic: "box", typ: typeObject, args: []int{a}})
				if err != nil {
					return err
				}
				push(id)

			case 0x74, 0x79, 0xa5: // castclass, unbox, unbox.any
				a := pop()
				tn := lm.resolveGenericType(lm.asm.resolveToken(ins.Token))
				tt := cilTypeFromCSharp(tn, lm.body.GenericParams)
				if ins.Op == 0x79 {
					tt = cilType{kind: stkManagedPtr, csType: "ref " + tt.declType()}
				}
				id, err := emitVal(&ssaValue{op: valCast, mnemonic: ins.Mnemonic, typ: tt, args: []int{a}, strVal: tn})
				if err != nil {
					return err
				}
				push(id)

			case 0x75: // isinst
				a := pop()
				tn := lm.resolveGenericType(lm.asm.resolveToken(ins.Token))
				id, err := emitVal(&ssaValue{
					op:       valIsInst,
					mnemonic: "isinst",
					typ:      cilTypeFromCSharp(tn, lm.body.GenericParams),
					args:     []int{a},
					strVal:   tn,
				})
				if err != nil {
					return err
				}
				push(id)

			case 0xd0: // ldtoken
				id, err := emitVal(&ssaValue{
					op:       valToken,
					mnemonic: "ldtoken",
					typ:      cilType{kind: stkValueType, csType: "System.RuntimeHandle"},
					strVal:   lm.asm.resolveToken(ins.Token),
				})
				if err != nil {
					return err
				}
				push(id)

			case 0xfe1c: // sizeof
				id, err := emitVal(&ssaValue{
					op:       valSizeOf,
					mnemonic: "sizeof",
					typ:      typeInt32,
					strVal:   lm.resolveGenericType(lm.asm.resolveToken(ins.Token)),
				})
				if err != nil {
					return err
				}
				push(id)

			case 0xfe06: // ldftn
				id, err := emitVal(&ssaValue{
					op:       valFnPtr,
					mnemonic: "ldftn",
					typ:      typeNInt,
					strVal:   lm.asm.resolveToken(ins.Token),
				})
				if err != nil {
					return err
				}
				push(id)

			case 0xfe07: // ldvirtftn
				obj := pop()
				id, err := emitVal(&ssaValue{
					op:       valFnPtr,
					mnemonic: "ldvirtftn",
					typ:      typeNInt,
					args:     []int{obj},
					strVal:   lm.asm.resolveToken(ins.Token),
				})
				if err != nil {
					return err
				}
				push(id)

			case 0xfe0f: // localloc
				sz := pop()
				id, err := emitVal(&ssaValue{
					op:       valLocAlloc,
					mnemonic: "localloc",
					typ:      typeNInt,
					args:     []int{sz},
				})
				if err != nil {
					return err
				}
				push(id)

			case 0x2b, 0x38: // br.s, br

			case 0x2c, 0x39: // brfalse
				b.termCondVal = pop()
				b.termNegate = true

			case 0x2d, 0x3a: // brtrue
				b.termCondVal = pop()
				b.termNegate = false

			case 0x2e, 0x2f, 0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37,
				0x3b, 0x3c, 0x3d, 0x3e, 0x3f, 0x40, 0x41, 0x42, 0x43, 0x44:
				b.termCondRHS = pop()
				b.termCondLHS = pop()
				b.termCondOp = map[uint16]string{
					0x2e: "==", 0x3b: "==",
					0x2f: ">=", 0x3c: ">=", 0x34: ">=", 0x41: ">=",
					0x30: ">", 0x3d: ">", 0x35: ">", 0x42: ">",
					0x31: "<=", 0x3e: "<=", 0x36: "<=", 0x43: "<=",
					0x32: "<", 0x3f: "<", 0x37: "<", 0x44: "<",
					0x33: "!=", 0x40: "!=",
				}[ins.Op]
				b.termUnsigned = (ins.Op >= 0x33 && ins.Op <= 0x37) || (ins.Op >= 0x40 && ins.Op <= 0x44)

			case 0x45: // switch
				b.termSwitchVal = pop()

			case 0xdd, 0xde: // leave, leave.s
				stk = nil

			case 0xdc: // endfinally
				stk = nil
				b.stmts = append(b.stmts, ssaStmt{kind: stmtEndFinally, offset: ins.Offset, mnemonic: "endfinally"})

			case 0x7a: // throw
				ex := pop()
				stk = nil
				b.stmts = append(b.stmts, ssaStmt{kind: stmtThrow, offset: ins.Offset, mnemonic: "throw", valID: ex})

			case 0xfe1a: // rethrow
				stk = nil
				b.stmts = append(b.stmts, ssaStmt{kind: stmtRethrow, offset: ins.Offset, mnemonic: "rethrow"})

			case 0x2a: // ret
				if !isVoidRet {
					rv := pop()
					b.stmts = append(b.stmts, ssaStmt{kind: stmtReturn, offset: ins.Offset, mnemonic: "ret", valID: rv})
				} else {
					b.stmts = append(b.stmts, ssaStmt{kind: stmtReturn, offset: ins.Offset, mnemonic: "ret", valID: -1})
				}
				stk = nil
			}
		}

		b.exitVals = stk
	}

	// 3. Backfill all PHI arms along real reachable CFG edges (covers loops & multiple latches).
	for _, b := range lm.blocks {
		if !lm.reached[b.id] {
			continue
		}
		for _, e := range b.outEdges {
			if e.kind == edgeLeave {
				continue
			}
			dst := lm.blocks[e.to]
			if len(dst.phis) == 0 {
				continue
			}
			for slot, phiID := range dst.phis {
				lm.values[phiID].phiArgs = append(lm.values[phiID].phiArgs, phiIncoming{
					edgeID:    e.id,
					predBlock: b.id,
					valID:     b.exitVals[slot],
				})
			}
		}
	}

	// 4. Eliminate trivial PHIs to fixed point ONLY AFTER every arm is populated.
	//    A PHI is trivial iff all non-self incoming values resolve to one unique ID.
	//    Loop-carried PHIs (e.g. phi(0, v_add)) have >=2 distinct non-self inputs
	//    and are NEVER folded to their first input.
	for changed := true; changed; {
		changed = false
		for _, v := range lm.values {
			if v.op != valPhi || v.replacedBy >= 0 {
				continue
			}
			unique := -1
			multi := false
			for _, arm := range v.phiArgs {
				r := lm.resolve(arm.valID)
				if r == v.id {
					continue
				}
				if unique < 0 {
					unique = r
				} else if unique != r {
					multi = true
					break
				}
			}
			if !multi && unique >= 0 {
				v.replacedBy = unique
				changed = true
			}
		}
	}

	// 5. Canonicalize all ValueID references and compute exact use counts & materialization.
	lm.canonicalizeAndAnalyzeUses()
	return nil
}

func (lm *liftedCILMethod) isValueImpure(v *ssaValue) bool {
	switch v.op {
	case valCall, valNewObj, valNewArr, valCheckedBinary, valCheckedConv,
		valCast, valIndLoad, valArrayLoad, valArrayLen, valLocAlloc:
		return true
	case valBinary:
		// Division and remainder can throw DivideByZeroException / OverflowException.
		return v.opSym == "/" || v.opSym == "%"
	default:
		return false
	}
}

func (lm *liftedCILMethod) isValueMutableRead(v *ssaValue) bool {
	switch v.op {
	case valFieldLoad, valStaticFieldLoad, valLocalLoad, valArrayLoad, valIndLoad:
		return true
	case valArg:
		return lm.writtenArgs[v.argIdx]
	default:
		return false
	}
}

func (lm *liftedCILMethod) isValuePureLeaf(v *ssaValue) bool {
	switch v.op {
	case valConstInt, valConstLong, valConstFloat, valConstDouble, valConstString, valConstNull:
		return true
	case valArg:
		return !lm.writtenArgs[v.argIdx]
	default:
		return false
	}
}

func (lm *liftedCILMethod) isStmtSideEffectBarrier(st ssaStmt) bool {
	switch st.kind {
	case stmtStoreArg, stmtStoreLocal, stmtStoreField, stmtStoreStaticField,
		stmtStoreElem, stmtStoreInd, stmtInitObj, stmtCallVoid, stmtThrow, stmtRethrow:
		return true
	case stmtEval:
		v := lm.values[st.valID]
		return v.replacedBy < 0 && lm.isValueImpure(v)
	default:
		return false
	}
}

func (lm *liftedCILMethod) canonicalizeAndAnalyzeUses() {
	for _, v := range lm.values {
		if v.replacedBy >= 0 {
			continue
		}
		for i, a := range v.args {
			v.args[i] = lm.resolve(a)
		}
		for i, arm := range v.phiArgs {
			v.phiArgs[i].valID = lm.resolve(arm.valID)
		}
	}

	type useSite struct {
		blockID int
		stmtIdx int // -1 for terminator/edge use
		inEdge  bool
	}
	useSites := make([][]useSite, len(lm.values))
	addUse := func(id int, site useSite) {
		if id < 0 {
			return
		}
		id = lm.resolve(id)
		lm.values[id].useCount++
		useSites[id] = append(useSites[id], site)
	}

	for _, b := range lm.blocks {
		if !lm.reached[b.id] {
			continue
		}
		// Resolve exitVals for edge copy analysis.
		for i, id := range b.exitVals {
			b.exitVals[i] = lm.resolve(id)
		}
		// Record uses inside statements.
		for si := range b.stmts {
			st := &b.stmts[si]
			if st.valID >= 0 {
				st.valID = lm.resolve(st.valID)
			}
			for i, a := range st.args {
				st.args[i] = lm.resolve(a)
			}
			switch st.kind {
			case stmtEval:
				v := lm.values[st.valID]
				if v.replacedBy < 0 {
					for _, a := range v.args {
						addUse(a, useSite{blockID: b.id, stmtIdx: si})
					}
				}
			case stmtStoreArg, stmtStoreLocal, stmtStoreField, stmtStoreStaticField,
				stmtStoreElem, stmtStoreInd, stmtInitObj, stmtCallVoid:
				for _, a := range st.args {
					addUse(a, useSite{blockID: b.id, stmtIdx: si})
				}
			case stmtDrop:
				// Only count drop as a use if the dropped value has side effects or can throw.
				if st.valID >= 0 && lm.isValueImpure(lm.values[st.valID]) {
					addUse(st.valID, useSite{blockID: b.id, stmtIdx: si})
				}
			case stmtThrow, stmtReturn:
				if st.valID >= 0 {
					addUse(st.valID, useSite{blockID: b.id, stmtIdx: si})
				}
			}
		}
		// Terminator operand uses.
		termSite := useSite{blockID: b.id, stmtIdx: len(b.stmts)}
		if b.termCondVal >= 0 {
			b.termCondVal = lm.resolve(b.termCondVal)
			addUse(b.termCondVal, termSite)
		}
		if b.termCondLHS >= 0 {
			b.termCondLHS = lm.resolve(b.termCondLHS)
			addUse(b.termCondLHS, termSite)
		}
		if b.termCondRHS >= 0 {
			b.termCondRHS = lm.resolve(b.termCondRHS)
			addUse(b.termCondRHS, termSite)
		}
		if b.termSwitchVal >= 0 {
			b.termSwitchVal = lm.resolve(b.termSwitchVal)
			addUse(b.termSwitchVal, termSite)
		}
		// Outgoing edge PHI copy uses.
		for _, e := range b.outEdges {
			if e.kind == edgeLeave {
				continue
			}
			dst := lm.blocks[e.to]
			for slot, phiID := range dst.phis {
				if lm.values[phiID].replacedBy >= 0 {
					continue
				}
				srcID := lm.resolve(b.exitVals[slot])
				if srcID != phiID {
					addUse(srcID, useSite{blockID: b.id, stmtIdx: len(b.stmts) + 1, inEdge: true})
				}
			}
		}
	}

	lm.materialized = make([]bool, len(lm.values))
	for _, v := range lm.values {
		if v.replacedBy >= 0 {
			continue
		}
		if v.op == valPhi {
			lm.materialized[v.id] = true
			continue
		}
		if v.op == valCatchException {
			lm.materialized[v.id] = false
			continue
		}
		if lm.isValuePureLeaf(v) {
			lm.materialized[v.id] = false
			continue
		}
		// Any value used more than once MUST be evaluated once into a typed local
		// (eliminates exponential dup/add blowup and duplicate side effects).
		if v.useCount > 1 {
			lm.materialized[v.id] = true
			continue
		}
		// Unused effectful/throwing value must still execute once.
		if v.useCount == 0 {
			if lm.isValueImpure(v) {
				lm.materialized[v.id] = true
			}
			continue
		}
		// Single use: check cross-block / edge crossing / intervening side effects.
		site := useSites[v.id][0]
		if site.blockID != v.blockID || site.inEdge {
			lm.materialized[v.id] = true
			continue
		}
		// Check statements strictly between def (v.stmtIdx) and use (site.stmtIdx).
		b := lm.blocks[v.blockID]
		needMat := false
		isSensitive := lm.isValueImpure(v) || lm.isValueMutableRead(v)
		for k := v.stmtIdx + 1; k < site.stmtIdx && k < len(b.stmts); k++ {
			st := b.stmts[k]
			if lm.isStmtSideEffectBarrier(st) {
				needMat = true
				break
			}
			if isSensitive && st.kind == stmtEval {
				iv := lm.values[st.valID]
				if iv.replacedBy < 0 && (lm.isValueImpure(iv) || lm.isValueMutableRead(iv)) {
					needMat = true
					break
				}
			}
		}
		if needMat {
			lm.materialized[v.id] = true
		}
	}
}

// --- Phase 4A: Linear SSA IR Rendering --------------------------------------

func (lm *liftedCILMethod) valRefName(id int) string {
	id = lm.resolve(id)
	v := lm.values[id]
	switch v.op {
	case valConstInt:
		return fmt.Sprintf("%d", int32(v.intVal))
	case valConstLong:
		return fmt.Sprintf("%dL", v.intVal)
	case valConstFloat:
		return fmt.Sprintf("%gf", v.floatVal)
	case valConstDouble:
		return fmt.Sprintf("%g", v.floatVal)
	case valConstString:
		return v.strVal
	case valConstNull:
		return "null"
	case valArg:
		if !lm.writtenArgs[v.argIdx] {
			return v.strVal
		}
	}
	return v.name
}

func (lm *liftedCILMethod) renderSSA() (string, *cilDecompileError) {
	var sb strings.Builder
	checkBytes := func(off uint32) *cilDecompileError {
		if sb.Len() > lm.budgets.MaxOutputBytes {
			return lm.fail("cil-budget-exceeded", off,
				fmt.Sprintf("SSA output exceeded budget MaxOutputBytes=%d", lm.budgets.MaxOutputBytes))
		}
		return nil
	}

	fmt.Fprintf(&sb, "func %s {\n", lm.signatureHeader())
	for _, eh := range lm.body.EHClauses {
		fmt.Fprintf(&sb, "  // eh: try [IL_%04x..IL_%04x) -> %s [IL_%04x..IL_%04x) %s\n",
			eh.TryOffset, eh.TryOffset+eh.TryLength, eh.Kind, eh.HandlerOffset, eh.HandlerOffset+eh.HandlerLength, eh.CatchType)
	}
	if err := checkBytes(0); err != nil {
		return "", err
	}

	for _, b := range lm.blocks {
		if !lm.reached[b.id] {
			continue
		}
		fmt.Fprintf(&sb, "bb%d: // IL_%04x..IL_%04x\n", b.id, b.startOff, b.endOff)
		if _, isCatch := lm.catchByBlock[b.id]; isCatch && len(b.entryVals) == 1 {
			v := lm.values[b.entryVals[0]]
			fmt.Fprintf(&sb, "  %s:%s = catch_exception %s\n", v.name, v.typ.declType(), v.strVal)
		}
		for _, pid := range b.phis {
			p := lm.values[pid]
			if p.replacedBy >= 0 {
				continue
			}
			arms := make([]string, 0, len(p.phiArgs))
			for _, arm := range p.phiArgs {
				arms = append(arms, fmt.Sprintf("bb%d:%s", arm.predBlock, lm.valRefName(arm.valID)))
			}
			fmt.Fprintf(&sb, "  %s:%s = phi(%s)\n", p.name, p.typ.declType(), strings.Join(arms, ", "))
		}
		for _, st := range b.stmts {
			switch st.kind {
			case stmtEval:
				v := lm.values[st.valID]
				if v.replacedBy >= 0 || lm.isValuePureLeaf(v) {
					continue
				}
				fmt.Fprintf(&sb, "  %s:%s = %s\n", v.name, v.typ.declType(), lm.formatSSARHS(v))
			case stmtStoreArg:
				fmt.Fprintf(&sb, "  starg %s, %s\n", st.target, lm.valRefName(st.args[0]))
			case stmtStoreLocal:
				fmt.Fprintf(&sb, "  stloc %s, %s\n", st.target, lm.valRefName(st.args[0]))
			case stmtStoreField:
				fmt.Fprintf(&sb, "  stfld %s.%s, %s\n", lm.valRefName(st.args[0]), st.target, lm.valRefName(st.args[1]))
			case stmtStoreStaticField:
				fmt.Fprintf(&sb, "  stsfld %s, %s\n", st.target, lm.valRefName(st.args[0]))
			case stmtStoreElem:
				fmt.Fprintf(&sb, "  %s %s[%s], %s\n", st.mnemonic, lm.valRefName(st.args[0]), lm.valRefName(st.args[1]), lm.valRefName(st.args[2]))
			case stmtStoreInd:
				fmt.Fprintf(&sb, "  %s *%s, %s\n", st.mnemonic, lm.valRefName(st.args[0]), lm.valRefName(st.args[1]))
			case stmtInitObj:
				fmt.Fprintf(&sb, "  initobj %s, %s\n", st.target, lm.valRefName(st.args[0]))
			case stmtCallVoid:
				fmt.Fprintf(&sb, "  call_void %s\n", lm.formatSSACall(st.target, st.args, st.hasThis))
			case stmtDrop:
				fmt.Fprintf(&sb, "  drop %s\n", lm.valRefName(st.valID))
			case stmtThrow:
				fmt.Fprintf(&sb, "  throw %s\n", lm.valRefName(st.valID))
			case stmtRethrow:
				sb.WriteString("  rethrow\n")
			case stmtEndFinally:
				sb.WriteString("  endfinally\n")
			case stmtReturn:
				if st.valID >= 0 {
					fmt.Fprintf(&sb, "  ret %s\n", lm.valRefName(st.valID))
				} else {
					sb.WriteString("  ret\n")
				}
			}
			if err := checkBytes(st.offset); err != nil {
				return "", err
			}
		}
		switch b.term {
		case termJump:
			fmt.Fprintf(&sb, "  br bb%d\n", lm.edges[b.termJumpEdge].to)
		case termCond:
			tB := lm.edges[b.termTrueEdge].to
			fB := lm.edges[b.termFalseEdge].to
			if b.termCondVal >= 0 {
				if b.termNegate {
					fmt.Fprintf(&sb, "  br_cond !%s, bb%d, bb%d\n", lm.valRefName(b.termCondVal), tB, fB)
				} else {
					fmt.Fprintf(&sb, "  br_cond %s, bb%d, bb%d\n", lm.valRefName(b.termCondVal), tB, fB)
				}
			} else {
				fmt.Fprintf(&sb, "  br_cond (%s %s %s), bb%d, bb%d\n",
					lm.valRefName(b.termCondLHS), b.termCondOp, lm.valRefName(b.termCondRHS), tB, fB)
			}
		case termSwitch:
			fmt.Fprintf(&sb, "  switch %s (%d cases, default bb%d)\n",
				lm.valRefName(b.termSwitchVal), len(b.termCaseEdges), lm.edges[b.termDefEdge].to)
		case termLeave:
			fmt.Fprintf(&sb, "  leave bb%d\n", lm.edges[b.termLeaveEdge].to)
		}
		if err := checkBytes(b.endOff); err != nil {
			return "", err
		}
	}
	sb.WriteString("}\n")
	if err := checkBytes(lm.body.CodeSize); err != nil {
		return "", err
	}
	return sb.String(), nil
}

func (lm *liftedCILMethod) formatSSACall(target string, args []int, hasThis bool) string {
	if hasThis && len(args) > 0 {
		rest := make([]string, len(args)-1)
		for i := 1; i < len(args); i++ {
			rest[i-1] = lm.valRefName(args[i])
		}
		return fmt.Sprintf("%s.%s(%s)", lm.valRefName(args[0]), target, strings.Join(rest, ", "))
	}
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = lm.valRefName(a)
	}
	return fmt.Sprintf("%s(%s)", target, strings.Join(parts, ", "))
}

func (lm *liftedCILMethod) formatSSARHS(v *ssaValue) string {
	switch v.op {
	case valArg:
		return "ldarg " + v.strVal
	case valArgAddr:
		return "ldarga " + v.strVal
	case valLocalLoad:
		return "ldloc " + v.strVal
	case valLocalAddr:
		return "ldloca " + v.strVal
	case valBinary, valCheckedBinary, valCompare:
		return fmt.Sprintf("%s %s, %s", v.mnemonic, lm.valRefName(v.args[0]), lm.valRefName(v.args[1]))
	case valUnary, valConv, valCheckedConv, valBox, valIndLoad, valArrayLen, valLocAlloc:
		return fmt.Sprintf("%s %s", v.mnemonic, lm.valRefName(v.args[0]))
	case valCast, valIsInst:
		return fmt.Sprintf("%s %s, %s", v.mnemonic, v.strVal, lm.valRefName(v.args[0]))
	case valCall:
		return "call " + lm.formatSSACall(v.strVal, v.args, v.hasThis)
	case valNewObj:
		parts := make([]string, len(v.args))
		for i, a := range v.args {
			parts[i] = lm.valRefName(a)
		}
		return fmt.Sprintf("newobj %s(%s)", v.strVal, strings.Join(parts, ", "))
	case valFieldLoad, valFieldAddr:
		return fmt.Sprintf("%s %s.%s", v.mnemonic, lm.valRefName(v.args[0]), v.strVal)
	case valStaticFieldLoad, valStaticFieldAddr:
		return fmt.Sprintf("%s %s", v.mnemonic, v.strVal)
	case valNewArr:
		return fmt.Sprintf("newarr %s[%s]", v.strVal, lm.valRefName(v.args[0]))
	case valArrayLoad, valArrayElemAddr:
		return fmt.Sprintf("%s %s[%s]", v.mnemonic, lm.valRefName(v.args[0]), lm.valRefName(v.args[1]))
	case valToken, valSizeOf, valFnPtr:
		if len(v.args) == 1 {
			return fmt.Sprintf("%s %s, %s", v.mnemonic, lm.valRefName(v.args[0]), v.strVal)
		}
		return fmt.Sprintf("%s %s", v.mnemonic, v.strVal)
	default:
		return v.mnemonic
	}
}

// --- Phase 4B: Typed C# Source Emission with Parallel Edge Copies -----------

func isCSIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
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

type csEdgeCopy struct {
	dstID   int
	dstName string
	dstType string
	srcID   int
}

func (lm *liftedCILMethod) collectEdgeCopies(edgeID int) []csEdgeCopy {
	if edgeID < 0 || edgeID >= len(lm.edges) {
		return nil
	}
	e := lm.edges[edgeID]
	if e.kind == edgeLeave {
		return nil
	}
	srcBlk := lm.blocks[e.from]
	dstBlk := lm.blocks[e.to]
	if len(dstBlk.phis) == 0 {
		return nil
	}
	var copies []csEdgeCopy
	for slot, phiID := range dstBlk.phis {
		p := lm.values[phiID]
		if p.replacedBy >= 0 {
			continue
		}
		srcID := lm.resolve(srcBlk.exitVals[slot])
		if srcID == p.id {
			continue
		}
		copies = append(copies, csEdgeCopy{
			dstID:   p.id,
			dstName: p.name,
			dstType: p.typ.declType(),
			srcID:   srcID,
		})
	}
	return copies
}

func (lm *liftedCILMethod) formatCSExpr(id int, depth int) (string, *cilDecompileError) {
	id = lm.resolve(id)
	v := lm.values[id]
	if depth > lm.budgets.MaxExprDepth {
		return "", lm.fail("cil-budget-exceeded", v.offset,
			fmt.Sprintf("expression nesting depth %d exceeds budget MaxExprDepth=%d", depth, lm.budgets.MaxExprDepth))
	}
	if lm.materialized[id] {
		return v.name, nil
	}
	return lm.formatCSValueRHS(v, depth)
}

func (lm *liftedCILMethod) formatCSValueRHS(v *ssaValue, depth int) (string, *cilDecompileError) {
	if depth > lm.budgets.MaxExprDepth {
		return "", lm.fail("cil-budget-exceeded", v.offset,
			fmt.Sprintf("expression nesting depth %d exceeds budget MaxExprDepth=%d", depth, lm.budgets.MaxExprDepth))
	}
	switch v.op {
	case valPhi:
		return v.name, nil
	case valCatchException:
		return "ex", nil
	case valConstInt:
		if int32(v.intVal) == math.MinInt32 {
			return "int.MinValue", nil
		}
		return fmt.Sprintf("%d", int32(v.intVal)), nil
	case valConstLong:
		if v.intVal == math.MinInt64 {
			return "long.MinValue", nil
		}
		return fmt.Sprintf("%dL", v.intVal), nil
	case valConstFloat:
		return fmt.Sprintf("%gf", v.floatVal), nil
	case valConstDouble:
		return fmt.Sprintf("%g", v.floatVal), nil
	case valConstString:
		return v.strVal, nil
	case valConstNull:
		return "null", nil
	case valArg:
		return v.strVal, nil
	case valArgAddr:
		return "ref " + v.strVal, nil
	case valLocalLoad:
		return v.strVal, nil
	case valLocalAddr:
		return "ref " + v.strVal, nil

	case valBinary:
		lhs, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		rhs, err := lm.formatCSExpr(v.args[1], depth+1)
		if err != nil {
			return "", err
		}
		if v.unsigned {
			if v.typ.kind == stkInt64 {
				if v.opSym == ">>" {
					return fmt.Sprintf("unchecked((long)((ulong)(%s) >> (int)(%s)))", lhs, rhs), nil
				}
				return fmt.Sprintf("unchecked((long)((ulong)(%s) %s (ulong)(%s)))", lhs, v.opSym, rhs), nil
			}
			if v.opSym == ">>" {
				return fmt.Sprintf("unchecked((int)((uint)(%s) >> (int)(%s)))", lhs, rhs), nil
			}
			return fmt.Sprintf("unchecked((int)((uint)(%s) %s (uint)(%s)))", lhs, v.opSym, rhs), nil
		}
		return fmt.Sprintf("(%s %s %s)", lhs, v.opSym, rhs), nil

	case valCheckedBinary:
		lhs, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		rhs, err := lm.formatCSExpr(v.args[1], depth+1)
		if err != nil {
			return "", err
		}
		if v.unsigned {
			if v.typ.kind == stkInt64 {
				return fmt.Sprintf("unchecked((long)checked((ulong)(%s) %s (ulong)(%s)))", lhs, v.opSym, rhs), nil
			}
			return fmt.Sprintf("unchecked((int)checked((uint)(%s) %s (uint)(%s)))", lhs, v.opSym, rhs), nil
		}
		return fmt.Sprintf("checked(%s %s %s)", lhs, v.opSym, rhs), nil

	case valUnary:
		a, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("(%s%s)", v.opSym, a), nil

	case valCompare:
		lhs, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		rhs, err := lm.formatCSExpr(v.args[1], depth+1)
		if err != nil {
			return "", err
		}
		cmp := lm.formatCSCmp(lm.values[v.args[0]].typ, lm.values[v.args[1]].typ, lhs, rhs, v.opSym, v.unsigned)
		return fmt.Sprintf("(%s ? 1 : 0)", cmp), nil

	case valConv:
		a, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		if v.unsigned {
			return fmt.Sprintf("((%s)(uint)(%s))", v.strVal, a), nil
		}
		return fmt.Sprintf("((%s)(%s))", v.strVal, a), nil

	case valCheckedConv:
		a, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		if v.unsigned {
			return fmt.Sprintf("checked((%s)(uint)(%s))", v.strVal, a), nil
		}
		return fmt.Sprintf("checked((%s)(%s))", v.strVal, a), nil

	case valCall:
		return lm.formatCSCall(v.strVal, v.args, v.hasThis, depth)

	case valNewObj:
		parts := make([]string, len(v.args))
		for i, a := range v.args {
			s, err := lm.formatCSExpr(a, depth+1)
			if err != nil {
				return "", err
			}
			parts[i] = s
		}
		return fmt.Sprintf("new %s(%s)", v.strVal, strings.Join(parts, ", ")), nil

	case valFieldLoad:
		obj, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s.%s", obj, v.strVal), nil

	case valFieldAddr:
		obj, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("ref %s.%s", obj, v.strVal), nil

	case valStaticFieldLoad:
		return v.strVal, nil

	case valStaticFieldAddr:
		return "ref " + v.strVal, nil

	case valNewArr:
		sz, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("new %s[%s]", v.strVal, sz), nil

	case valArrayLen:
		arr, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s.Length", arr), nil

	case valArrayLoad:
		arr, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		idx, err := lm.formatCSExpr(v.args[1], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s[%s]", arr, idx), nil

	case valArrayElemAddr:
		arr, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		idx, err := lm.formatCSExpr(v.args[1], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("ref %s[%s]", arr, idx), nil

	case valIndLoad:
		ptr, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("(*(%s))", ptr), nil

	case valBox:
		a, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("(object)(%s)", a), nil

	case valCast:
		a, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("((%s)(%s))", v.strVal, a), nil

	case valIsInst:
		a, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("(%s as %s)", a, v.strVal), nil

	case valToken:
		return fmt.Sprintf("typeof(%s).TypeHandle", v.strVal), nil

	case valSizeOf:
		return fmt.Sprintf("sizeof(%s)", v.strVal), nil

	case valFnPtr:
		return fmt.Sprintf("/* %s %s */ (nint)0", v.mnemonic, v.strVal), nil

	case valLocAlloc:
		sz, err := lm.formatCSExpr(v.args[0], depth+1)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("/* localloc(%s) */ (nint)0", sz), nil

	default:
		return "default", nil
	}
}

func (lm *liftedCILMethod) formatCSCall(target string, args []int, hasThis bool, depth int) (string, *cilDecompileError) {
	if hasThis && len(args) > 0 {
		recv, err := lm.formatCSExpr(args[0], depth+1)
		if err != nil {
			return "", err
		}
		rest := make([]string, len(args)-1)
		for i := 1; i < len(args); i++ {
			s, err := lm.formatCSExpr(args[i], depth+1)
			if err != nil {
				return "", err
			}
			rest[i-1] = s
		}
		return fmt.Sprintf("%s.%s(%s)", recv, target, strings.Join(rest, ", ")), nil
	}
	parts := make([]string, len(args))
	for i, a := range args {
		s, err := lm.formatCSExpr(a, depth+1)
		if err != nil {
			return "", err
		}
		parts[i] = s
	}
	return fmt.Sprintf("%s(%s)", target, strings.Join(parts, ", ")), nil
}

func (lm *liftedCILMethod) formatCSCmp(lt, rt cilType, lhs, rhs, op string, unsigned bool) string {
	if unsigned && op != "==" && op != "!=" {
		if lt.kind == stkInt64 || rt.kind == stkInt64 {
			return fmt.Sprintf("((ulong)(%s) %s (ulong)(%s))", lhs, op, rhs)
		}
		if lt.kind == stkInt32 && rt.kind == stkInt32 {
			return fmt.Sprintf("((uint)(%s) %s (uint)(%s))", lhs, op, rhs)
		}
		if lt.kind == stkRef && rt.kind == stkRef && op == ">" {
			return fmt.Sprintf("(%s != %s)", lhs, rhs)
		}
	}
	return fmt.Sprintf("(%s %s %s)", lhs, op, rhs)
}

func (lm *liftedCILMethod) formatCSBranchCond(valID int, negate bool) (string, *cilDecompileError) {
	v := lm.values[lm.resolve(valID)]
	expr, err := lm.formatCSExpr(valID, 1)
	if err != nil {
		return "", err
	}
	switch v.typ.kind {
	case stkRef:
		if negate {
			return fmt.Sprintf("(%s == null)", expr), nil
		}
		return fmt.Sprintf("(%s != null)", expr), nil
	case stkInt64:
		if negate {
			return fmt.Sprintf("(%s == 0L)", expr), nil
		}
		return fmt.Sprintf("(%s != 0L)", expr), nil
	default:
		if v.typ.csType == "bool" {
			if negate {
				return fmt.Sprintf("!(%s)", expr), nil
			}
			return expr, nil
		}
		if negate {
			return fmt.Sprintf("(%s == 0)", expr), nil
		}
		return fmt.Sprintf("(%s != 0)", expr), nil
	}
}

func (lm *liftedCILMethod) emitParallelCopies(sb *strings.Builder, indent string, copies []csEdgeCopy, off uint32) *cilDecompileError {
	if len(copies) == 0 {
		return nil
	}
	if len(copies) == 1 {
		rhs, err := lm.formatCSExpr(copies[0].srcID, 1)
		if err != nil {
			return err
		}
		fmt.Fprintf(sb, "%s%s = %s;\n", indent, copies[0].dstName, rhs)
		return nil
	}

	// Check if any destination is read by another copy (cycle or write-before-read hazard).
	dstSet := make(map[int]bool, len(copies))
	for _, c := range copies {
		dstSet[c.dstID] = true
	}
	hazard := false
	for _, c := range copies {
		if dstSet[c.srcID] {
			hazard = true
			break
		}
	}
	if !hazard {
		for _, c := range copies {
			rhs, err := lm.formatCSExpr(c.srcID, 1)
			if err != nil {
				return err
			}
			fmt.Fprintf(sb, "%s%s = %s;\n", indent, c.dstName, rhs)
		}
		return nil
	}

	// Parallel copy via scoped typed temporaries to prevent lost-copy / swap corruption.
	fmt.Fprintf(sb, "%s{\n", indent)
	inner := indent + "    "
	for i, c := range copies {
		rhs, err := lm.formatCSExpr(c.srcID, 1)
		if err != nil {
			return err
		}
		fmt.Fprintf(sb, "%s%s __pc%d = %s;\n", inner, c.dstType, i, rhs)
	}
	for i, c := range copies {
		fmt.Fprintf(sb, "%s%s = __pc%d;\n", inner, c.dstName, i)
	}
	fmt.Fprintf(sb, "%s}\n", indent)
	if sb.Len() > lm.budgets.MaxOutputBytes {
		return lm.fail("cil-budget-exceeded", off,
			fmt.Sprintf("C# output exceeded budget MaxOutputBytes=%d", lm.budgets.MaxOutputBytes))
	}
	return nil
}

func (lm *liftedCILMethod) renderCSharp() (string, *cilDecompileError) {
	var sb strings.Builder
	checkBytes := func(off uint32) *cilDecompileError {
		if sb.Len() > lm.budgets.MaxOutputBytes {
			return lm.fail("cil-budget-exceeded", off,
				fmt.Sprintf("C# output exceeded budget MaxOutputBytes=%d", lm.budgets.MaxOutputBytes))
		}
		return nil
	}

	fmt.Fprintf(&sb, "%s\n{\n", lm.signatureHeader())

	// 1. Emit IL local variable declarations.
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

	// 2. Emit typed declarations for all active PHIs and materialized SSA temporaries
	//    at method top so every definition dominates all uses under arbitrary layouts.
	for _, v := range lm.values {
		if v.replacedBy >= 0 || !lm.materialized[v.id] {
			continue
		}
		fmt.Fprintf(&sb, "    %s %s = default;\n", v.typ.declType(), v.name)
	}
	if err := checkBytes(0); err != nil {
		return "", err
	}

	// 3. Build EH try/handler start/end tables.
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

	// Determine which blocks have an EH open or close boundary immediately after them.
	nextReachable := func(idx int) int {
		for j := idx + 1; j < len(lm.blocks); j++ {
			if lm.reached[j] {
				return j
			}
		}
		return -1
	}
	canFallthroughDirectly := func(srcIdx, dstIdx int) bool {
		if dstIdx != nextReachable(srcIdx) {
			return false
		}
		srcScope := lm.blocks[srcIdx].ehScope
		dstScope := lm.blocks[dstIdx].ehScope
		if sameEHScope(srcScope, dstScope) {
			return true
		}
		// Falling directly into one or more nested try blocks at their TryOffset
		// is natural C# control flow (and C# forbids goto into a try block).
		if len(dstScope) > len(srcScope) && sameEHScope(srcScope, dstScope[:len(srcScope)]) {
			for _, extra := range dstScope[len(srcScope):] {
				if extra.isHandler || lm.blocks[dstIdx].startOff != lm.body.EHClauses[extra.clauseIdx].TryOffset {
					return false
				}
			}
			return true
		}
		return false
	}

	// Jump label helper: if an edge enters a nested try block from outside,
	// its target label must be placed immediately BEFORE the `try` keyword so
	// C# allows the goto into the try region.
	entersTryFromOutside := func(srcIdx, dstIdx int) bool {
		srcScope := lm.blocks[srcIdx].ehScope
		dstScope := lm.blocks[dstIdx].ehScope
		return len(dstScope) > len(srcScope) && sameEHScope(srcScope, dstScope[:len(srcScope)])
	}
	targetLabelName := func(srcIdx, dstIdx int) string {
		if entersTryFromOutside(srcIdx, dstIdx) {
			return fmt.Sprintf("IL_%04x_try", lm.blocks[dstIdx].startOff)
		}
		return fmt.Sprintf("IL_%04x", lm.blocks[dstIdx].startOff)
	}

	// Track which reachable blocks need explicit inner or pre-try labels.
	needsLabel := make(map[int]bool)
	needsPreTryLabel := make(map[int]bool)
	markJumpTarget := func(srcIdx, dstIdx int) {
		if entersTryFromOutside(srcIdx, dstIdx) {
			needsPreTryLabel[dstIdx] = true
		} else {
			needsLabel[dstIdx] = true
		}
	}
	for _, b := range lm.blocks {
		if !lm.reached[b.id] {
			continue
		}
		switch b.term {
		case termCond:
			markJumpTarget(b.id, lm.edges[b.termTrueEdge].to)
			fDst := lm.edges[b.termFalseEdge].to
			if !canFallthroughDirectly(b.id, fDst) {
				markJumpTarget(b.id, fDst)
			}
		case termSwitch:
			for _, eid := range b.termCaseEdges {
				markJumpTarget(b.id, lm.edges[eid].to)
			}
			markJumpTarget(b.id, lm.edges[b.termDefEdge].to)
		case termLeave:
			markJumpTarget(b.id, lm.edges[b.termLeaveEdge].to)
		case termJump, termFallthrough:
			if b.termJumpEdge >= 0 {
				dst := lm.edges[b.termJumpEdge].to
				if !canFallthroughDirectly(b.id, dst) {
					markJumpTarget(b.id, dst)
				}
			}
		}
	}

	indent := 1
	pad := func() string { return strings.Repeat("    ", indent) }
	openedTry := make(map[uint64]bool)
	openedHandler := make(map[uint64]bool)

	for _, b := range lm.blocks {
		if lm.reached[b.id] && needsPreTryLabel[b.id] {
			fmt.Fprintf(&sb, "IL_%04x_try:\n", b.startOff)
		}
		// Open try blocks starting at b.startOff (only if try entry is reachable).
		for _, eh := range tryStart[b.startOff] {
			if !lm.reached[lm.offToBlock[eh.TryOffset]] {
				continue
			}
			key := (uint64(eh.TryOffset) << 32) | uint64(eh.TryLength)
			if !openedTry[key] {
				openedTry[key] = true
				fmt.Fprintf(&sb, "%stry\n%s{\n", pad(), pad())
				indent++
			}
		}
		// Open catch/finally handlers starting at b.startOff (if try was opened).
		for _, eh := range handlerStart[b.startOff] {
			tryKey := (uint64(eh.TryOffset) << 32) | uint64(eh.TryLength)
			if !openedTry[tryKey] {
				continue
			}
			hKey := (uint64(eh.HandlerOffset) << 32) | uint64(eh.HandlerLength)
			if !openedHandler[hKey] {
				openedHandler[hKey] = true
				switch eh.Kind {
				case EHClauseCatch:
					ct := eh.CatchType
					if ct == "" {
						ct = "System.Exception"
					}
					fmt.Fprintf(&sb, "%scatch (%s ex)\n%s{\n", pad(), ct, pad())
				case EHClauseFinally:
					fmt.Fprintf(&sb, "%sfinally\n%s{\n", pad(), pad())
				case EHClauseFault:
					fmt.Fprintf(&sb, "%scatch // fault (exception-only finally)\n%s{\n", pad(), pad())
				}
				indent++
			}
		}

		if lm.reached[b.id] {
			if needsLabel[b.id] {
				fmt.Fprintf(&sb, "IL_%04x:\n", b.startOff)
			}

			for _, st := range b.stmts {
				switch st.kind {
				case stmtEval:
					v := lm.values[st.valID]
					if v.replacedBy >= 0 || !lm.materialized[v.id] {
						continue
					}
					rhs, err := lm.formatCSValueRHS(v, 1)
					if err != nil {
						return "", err
					}
					if v.useCount == 0 {
						fmt.Fprintf(&sb, "%s%s;\n", pad(), rhs)
					} else {
						fmt.Fprintf(&sb, "%s%s = %s;\n", pad(), v.name, rhs)
					}

				case stmtStoreArg:
					rhs, err := lm.formatCSExpr(st.args[0], 1)
					if err != nil {
						return "", err
					}
					fmt.Fprintf(&sb, "%s%s = %s;\n", pad(), st.target, rhs)

				case stmtStoreLocal:
					rhs, err := lm.formatCSExpr(st.args[0], 1)
					if err != nil {
						return "", err
					}
					fmt.Fprintf(&sb, "%s%s = %s;\n", pad(), st.target, rhs)

				case stmtStoreField:
					obj, err := lm.formatCSExpr(st.args[0], 1)
					if err != nil {
						return "", err
					}
					rhs, err := lm.formatCSExpr(st.args[1], 1)
					if err != nil {
						return "", err
					}
					fmt.Fprintf(&sb, "%s%s.%s = %s;\n", pad(), obj, st.target, rhs)

				case stmtStoreStaticField:
					rhs, err := lm.formatCSExpr(st.args[0], 1)
					if err != nil {
						return "", err
					}
					fmt.Fprintf(&sb, "%s%s = %s;\n", pad(), st.target, rhs)

				case stmtStoreElem:
					arr, err := lm.formatCSExpr(st.args[0], 1)
					if err != nil {
						return "", err
					}
					idx, err := lm.formatCSExpr(st.args[1], 1)
					if err != nil {
						return "", err
					}
					rhs, err := lm.formatCSExpr(st.args[2], 1)
					if err != nil {
						return "", err
					}
					fmt.Fprintf(&sb, "%s%s[%s] = %s;\n", pad(), arr, idx, rhs)

				case stmtStoreInd:
					ptr, err := lm.formatCSExpr(st.args[0], 1)
					if err != nil {
						return "", err
					}
					rhs, err := lm.formatCSExpr(st.args[1], 1)
					if err != nil {
						return "", err
					}
					fmt.Fprintf(&sb, "%s*(%s) = %s;\n", pad(), ptr, rhs)

				case stmtInitObj:
					ptr, err := lm.formatCSExpr(st.args[0], 1)
					if err != nil {
						return "", err
					}
					fmt.Fprintf(&sb, "%s*(%s) = default(%s);\n", pad(), ptr, st.target)

				case stmtCallVoid:
					callExpr, err := lm.formatCSCall(st.target, st.args, st.hasThis, 1)
					if err != nil {
						return "", err
					}
					fmt.Fprintf(&sb, "%s%s;\n", pad(), callExpr)

				case stmtDrop:
					if st.valID >= 0 && !lm.materialized[st.valID] && lm.isValueImpure(lm.values[st.valID]) {
						expr, err := lm.formatCSExpr(st.valID, 1)
						if err != nil {
							return "", err
						}
						fmt.Fprintf(&sb, "%s_ = %s;\n", pad(), expr)
					}

				case stmtThrow:
					ex, err := lm.formatCSExpr(st.valID, 1)
					if err != nil {
						return "", err
					}
					fmt.Fprintf(&sb, "%sthrow %s;\n", pad(), ex)

				case stmtRethrow:
					fmt.Fprintf(&sb, "%sthrow;\n", pad())

				case stmtEndFinally:
					if lm.inFaultHandler(b) {
						fmt.Fprintf(&sb, "%sthrow;\n", pad())
					}
					// Structured finally {} exits at its closing brace.

				case stmtReturn:
					if st.valID >= 0 {
						rv, err := lm.formatCSExpr(st.valID, 1)
						if err != nil {
							return "", err
						}
						fmt.Fprintf(&sb, "%sreturn %s;\n", pad(), rv)
					} else {
						fmt.Fprintf(&sb, "%sreturn;\n", pad())
					}
				}
				if err := checkBytes(st.offset); err != nil {
					return "", err
				}
			}

			// Emit terminator with per-edge parallel PHI copies AFTER selecting each edge.
			termOff := b.insns[len(b.insns)-1].Offset
			switch b.term {
			case termCond:
				var condExpr string
				var err *cilDecompileError
				if b.termCondVal >= 0 {
					condExpr, err = lm.formatCSBranchCond(b.termCondVal, b.termNegate)
				} else {
					lhs, lerr := lm.formatCSExpr(b.termCondLHS, 1)
					if lerr != nil {
						return "", lerr
					}
					rhs, rerr := lm.formatCSExpr(b.termCondRHS, 1)
					if rerr != nil {
						return "", rerr
					}
					condExpr = lm.formatCSCmp(lm.values[b.termCondLHS].typ, lm.values[b.termCondRHS].typ, lhs, rhs, b.termCondOp, b.termUnsigned)
				}
				if err != nil {
					return "", err
				}
				tEdge := lm.edges[b.termTrueEdge]
				fEdge := lm.edges[b.termFalseEdge]
				fmt.Fprintf(&sb, "%sif (%s)\n%s{\n", pad(), condExpr, pad())
				if err := lm.emitParallelCopies(&sb, pad()+"    ", lm.collectEdgeCopies(tEdge.id), termOff); err != nil {
					return "", err
				}
				fmt.Fprintf(&sb, "%s    goto %s;\n%s}\n", pad(), targetLabelName(b.id, tEdge.to), pad())
				if err := lm.emitParallelCopies(&sb, pad(), lm.collectEdgeCopies(fEdge.id), termOff); err != nil {
					return "", err
				}
				if !canFallthroughDirectly(b.id, fEdge.to) {
					fmt.Fprintf(&sb, "%sgoto %s;\n", pad(), targetLabelName(b.id, fEdge.to))
				}

			case termSwitch:
				swExpr, err := lm.formatCSExpr(b.termSwitchVal, 1)
				if err != nil {
					return "", err
				}
				fmt.Fprintf(&sb, "%sswitch (%s)\n%s{\n", pad(), swExpr, pad())
				for ci, eid := range b.termCaseEdges {
					e := lm.edges[eid]
					fmt.Fprintf(&sb, "%s    case %d:\n%s    {\n", pad(), ci, pad())
					if err := lm.emitParallelCopies(&sb, pad()+"        ", lm.collectEdgeCopies(eid), termOff); err != nil {
						return "", err
					}
					fmt.Fprintf(&sb, "%s        goto %s;\n%s    }\n", pad(), targetLabelName(b.id, e.to), pad())
				}
				defE := lm.edges[b.termDefEdge]
				fmt.Fprintf(&sb, "%s    default:\n%s    {\n", pad(), pad())
				if err := lm.emitParallelCopies(&sb, pad()+"        ", lm.collectEdgeCopies(defE.id), termOff); err != nil {
					return "", err
				}
				fmt.Fprintf(&sb, "%s        goto %s;\n%s    }\n%s}\n", pad(), targetLabelName(b.id, defE.to), pad(), pad())

			case termLeave:
				e := lm.edges[b.termLeaveEdge]
				fmt.Fprintf(&sb, "%sgoto %s;\n", pad(), targetLabelName(b.id, e.to))

			case termJump, termFallthrough:
				if b.termJumpEdge >= 0 {
					e := lm.edges[b.termJumpEdge]
					if err := lm.emitParallelCopies(&sb, pad(), lm.collectEdgeCopies(e.id), termOff); err != nil {
						return "", err
					}
					if !canFallthroughDirectly(b.id, e.to) {
						fmt.Fprintf(&sb, "%sgoto %s;\n", pad(), targetLabelName(b.id, e.to))
					}
				}
			}
			if err := checkBytes(termOff); err != nil {
				return "", err
			}
		}

		// Close try blocks ending at b.endOff.
		if clauses := tryEnd[b.endOff]; len(clauses) > 0 {
			closedTry := make(map[uint64]bool)
			for _, eh := range clauses {
				key := (uint64(eh.TryOffset) << 32) | uint64(eh.TryLength)
				if openedTry[key] && !closedTry[key] {
					closedTry[key] = true
					if indent > 1 {
						indent--
					}
					fmt.Fprintf(&sb, "%s}\n", pad())
				}
			}
		}
		// Close catch/finally handlers ending at b.endOff.
		if clauses := handlerEnd[b.endOff]; len(clauses) > 0 {
			closedH := make(map[uint64]bool)
			for _, eh := range clauses {
				hKey := (uint64(eh.HandlerOffset) << 32) | uint64(eh.HandlerLength)
				if openedHandler[hKey] && !closedH[hKey] {
					closedH[hKey] = true
					if indent > 1 {
						indent--
					}
					fmt.Fprintf(&sb, "%s}\n", pad())
				}
			}
		}
	}

	for indent > 1 {
		indent--
		fmt.Fprintf(&sb, "%s}\n", pad())
	}
	sb.WriteString("}\n")
	if err := checkBytes(lm.body.CodeSize); err != nil {
		return "", err
	}
	return sb.String(), nil
}
