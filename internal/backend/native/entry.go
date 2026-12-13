package native

import (
	"context"
	"encoding/binary"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/yaklang/reify/schema"
	"github.com/yaklang/yaklang/common/yak/reify/core"
)

var ripOperand = regexp.MustCompile(`(?i)\[rip\s*([+-])\s*(0x[0-9a-f]+|\d+)\]`)

// Entry recovers the entry-to-main chain from the process entry stub. On
// x86-64 the stub loads the first argument with a RIP-relative LEA and then
// calls __libc_start_main; other architectures return the entry fact alone.
func Entry(ctx context.Context, path string, o Options) (*schema.Report, error) {
	ctx, releaseCache := EnsureArtifactCache(ctx)
	defer releaseCache()
	report := schema.New("entry")
	report.Backend = schema.BackendYaklangReify
	meta, err := Detect(ctx, path, o)
	if err != nil {
		return report, err
	}
	if meta.Entry == nil || meta.Entry.Address == 0 {
		report.Input = meta.Input
		report.Kind, report.Format = meta.Kind, meta.Format
		report.EntryReport = &schema.EntryReport{Confidence: "unknown", Note: "entry address is not available"}
		return report, nil
	}
	dis, err := Disasm(ctx, path, Options{
		Format: o.Format, MaxSymbols: o.MaxSymbols, SymbolsOffset: o.SymbolsOffset,
		DebugFile: o.DebugFile, Debuglink: o.Debuglink,
		Address: fmt.Sprintf("0x%x", meta.Entry.Address), Size: "0x100",
		Annotate: "calls,imports", IncludeCallTargets: true,
	})
	if err != nil {
		return report, err
	}
	entry := *dis.Entry
	report.Input = dis.Input
	report.Kind, report.Format = dis.Kind, dis.Format
	report.Entry = &entry
	report.EntryPoint = entry.Address
	report.EntryReport = &schema.EntryReport{Entry: entry}

	regs := make(map[string]string)
	var call *schema.Instruction
	for index := range dis.Instructions {
		ins := &dis.Instructions[index]
		text := strings.ToLower(strings.TrimSpace(ins.Text))
		// Track the first argument and the common argument registers. A
		// register is recorded as text until a concrete RIP-relative address
		// replaces it.
		if value, ok := resolveRIPRegister(ins, text); ok {
			regs[value.register] = fmt.Sprintf("0x%x", value.address)
		} else if register, value, ok := simpleRegisterMove(text); ok {
			regs[register] = value
		}
		if strings.HasPrefix(text, "call") && strings.Contains(text, "libc_start_main") {
			call = ins
			break
		}
		if strings.HasPrefix(text, "call") && ins.TargetKind == "import" && call == nil {
			call = ins
			break
		}
	}
	if call == nil {
		// On PE and Mach-O (or static binaries without __libc_start_main), check
		// whether the entry stub itself or the symbol table exposes a known main
		// entry point.
		if candidate := resolveEntryMainFallback(meta, dis); candidate != nil {
			report.EntryReport.Main = candidate
			report.EntryReport.Args = regs
			report.EntryReport.Confidence = candidate.Confidence
			report.EntryReport.Note = "main resolved from image metadata/symbols (no __libc_start_main stub)"
			return report, nil
		}
		if meta.Format == "pe" {
			if candidate, note := resolvePECRTMain(ctx, path, meta, dis, o); candidate != nil {
				report.EntryReport.Main = candidate
				report.EntryReport.Args = regs
				report.EntryReport.Confidence = candidate.Confidence
				report.EntryReport.Note = note
				return report, nil
			}
		}
		report.EntryReport.Confidence = "partial"
		report.EntryReport.Note = "no __libc_start_main call found in the entry stub"
		report.EntryReport.Args = regs
		return report, nil
	}
	name := call.Target
	if name == "" {
		name = "__libc_start_main"
	}
	report.EntryReport.StartMainCall = &schema.StartMainCall{
		Address: call.Address, CallTarget: call.TargetAddress, CallTargetName: name,
		Instruction: call.Text,
	}
	report.EntryReport.Args = regs
	mainRaw := regs["rdi"]
	if mainRaw == "" {
		mainRaw = regs["edi"]
	}
	mainAddress, _ := strconv.ParseUint(strings.TrimPrefix(mainRaw, "0x"), 16, 64)
	if mainAddress != 0 {
		mainName := dis.CallTargets[fmt.Sprintf("0x%x", mainAddress)]
		if mainName == "" {
			mainName = fmt.Sprintf("sub_0x%x", mainAddress)
		}
		source := "scan"
		confidence := "heuristic"
		if mainName == "main" {
			source, confidence = "symbol", "exact"
		}
		for _, function := range dis.Functions {
			if function.Address == mainAddress {
				source = function.Source
				confidence = function.Confidence
				break
			}
		}
		report.EntryReport.Main = &schema.MainCandidate{
			Address: mainAddress, Name: mainName, Source: source, Confidence: confidence,
			Symbol: mainName == "main",
		}
	}
	if report.EntryReport.Main == nil && meta.Format == "pe" {
		if candidate := resolveEntryMainFallback(meta, dis); candidate != nil {
			report.EntryReport.Main = candidate
			report.EntryReport.Confidence = candidate.Confidence
			report.EntryReport.Note = "main resolved from image metadata/symbols"
			return report, nil
		}
		if candidate, note := resolvePECRTMain(ctx, path, meta, dis, o); candidate != nil {
			report.EntryReport.Main = candidate
			report.EntryReport.Confidence = candidate.Confidence
			report.EntryReport.Note = note
			return report, nil
		}
	}
	report.EntryReport.Confidence = "exact"
	report.EntryReport.Note = "entry stub call resolved from the annotated disassembly"
	return report, nil
}

type ripRegister struct {
	register string
	address  uint64
}

func resolveRIPRegister(ins *schema.Instruction, text string) (ripRegister, bool) {
	if !strings.Contains(text, "rip") {
		return ripRegister{}, false
	}
	match := ripOperand.FindStringSubmatch(text)
	if match == nil {
		return ripRegister{}, false
	}
	disp, err := parseRIPDisplacement(match[2])
	if err != nil {
		return ripRegister{}, false
	}
	if match[1] == "-" {
		disp = -disp
	}
	length := uint64(len(strings.ReplaceAll(ins.Bytes, " ", "")) / 2)
	address := uint64(int64(ins.Address+length) + disp)
	register := ""
	for _, part := range []string{"rdi", "rsi", "rdx", "rcx", "r8", "r9"} {
		if strings.Contains(text, " "+part+",") || strings.HasPrefix(text, part+",") {
			register = part
			break
		}
	}
	if register == "" {
		return ripRegister{}, false
	}
	return ripRegister{register: register, address: address}, true
}

func resolveEntryMainFallback(meta, dis *schema.Report) *schema.MainCandidate {
	if meta == nil {
		return nil
	}
	// Mach-O LC_MAIN points directly at main when no stub is present.
	preferred := []string{"main", "_main", "wmain", "WinMain", "wWinMain", "main.main"}
	byName := make(map[string]schema.Function, len(meta.Functions))
	for _, fn := range meta.Functions {
		if fn.Address != 0 && fn.Name != "" {
			if _, exists := byName[fn.Name]; !exists {
				byName[fn.Name] = fn
			}
		}
	}
	for _, want := range preferred {
		if fn, ok := byName[want]; ok {
			return &schema.MainCandidate{
				Address: fn.Address, Name: fn.Name, Source: fn.Source,
				Confidence: fn.Confidence, Symbol: true,
			}
		}
	}
	for _, sym := range meta.Symbols {
		if sym.Imported || sym.Address == 0 {
			continue
		}
		for _, want := range preferred {
			if sym.Name == want {
				return &schema.MainCandidate{
					Address: sym.Address, Name: sym.Name, Source: "symbol",
					Confidence: "exact", Symbol: true,
				}
			}
		}
	}
	if dis != nil {
		for addrHex, name := range dis.CallTargets {
			for _, want := range preferred {
				if name == want {
					if addr, err := strconv.ParseUint(strings.TrimPrefix(addrHex, "0x"), 16, 64); err == nil && addr != 0 {
						return &schema.MainCandidate{
							Address: addr, Name: name, Source: "symbol",
							Confidence: "exact", Symbol: true,
						}
					}
				}
			}
		}
	}
	return nil
}

func simpleRegisterMove(text string) (string, string, bool) {
	fields := strings.SplitN(text, ",", 2)
	if len(fields) != 2 {
		return "", "", false
	}
	parts := strings.Fields(fields[0])
	if len(parts) < 2 {
		return "", "", false
	}
	left := strings.TrimPrefix(parts[len(parts)-1], "%")
	switch left {
	case "rdi", "edi", "rsi", "esi", "rdx", "edx", "rcx", "ecx", "r8", "r9":
		value := strings.TrimPrefix(strings.TrimSpace(fields[1]), "$")
		if strings.HasPrefix(value, "0x") || value == "rsp" || value == "rbp" {
			return left, value, true
		}
	}
	return "", "", false
}

// resolvePECRTMain follows stripped Windows PE CRT entry wrappers
// (MSVC _mainCRTStartup -> __scrt_common_main_seh and MinGW mainCRTStartup ->
// __tmainCRTStartup) and locates the user main/wmain/WinMain/wWinMain call
// using IAT thunk anchors.
func resolvePECRTMain(ctx context.Context, path string, meta, entryDis *schema.Report, o Options) (*schema.MainCandidate, string) {
	if entryDis == nil || len(entryDis.Instructions) == 0 {
		return nil, ""
	}
	crtDis := entryDis
	if tailAddr := findPETailJump(entryDis.Instructions); tailAddr != 0 {
		if followed, err := Disasm(ctx, path, Options{
			Format: o.Format, MaxSymbols: o.MaxSymbols, SymbolsOffset: o.SymbolsOffset,
			DebugFile: o.DebugFile, Debuglink: o.Debuglink,
			Address: fmt.Sprintf("0x%x", tailAddr), Size: "0x400",
			Annotate: "calls,imports", IncludeCallTargets: true,
		}); err == nil && followed != nil && len(followed.Instructions) > 0 {
			crtDis = followed
		}
	}
	artifact, release, err := inspectArtifact(ctx, path, o, true)
	if err != nil || artifact == nil || artifact.Image == nil || len(artifact.Image.IATSlots) == 0 {
		if release != nil {
			release()
		}
		return nil, ""
	}
	defer release()

	type callSite struct {
		idx        int
		target     uint64
		importName string
	}
	var calls []callSite
	hasCRTInit := false
	for i := range crtDis.Instructions {
		ins := &crtDis.Instructions[i]
		text := strings.ToLower(strings.TrimSpace(ins.Text))
		isCall := strings.HasPrefix(text, "call ") || strings.HasPrefix(text, "bl ")
		if !isCall {
			continue
		}
		imp := resolvePECallImportName(artifact, ins)
		if imp != "" {
			if isPECRTInitImport(imp) {
				hasCRTInit = true
			}
			calls = append(calls, callSite{idx: i, target: ins.TargetAddress, importName: imp})
			continue
		}
		target := ins.TargetAddress
		if target == 0 {
			target = parsePEBranchTarget(ins, text)
		}
		if target != 0 {
			calls = append(calls, callSite{idx: i, target: target})
		}
	}

	makeCandidate := func(addr uint64, note string) (*schema.MainCandidate, string) {
		name := ""
		if crtDis.CallTargets != nil {
			name = crtDis.CallTargets[fmt.Sprintf("0x%x", addr)]
		}
		if name == "" {
			name = fmt.Sprintf("sub_0x%x", addr)
		}
		return &schema.MainCandidate{
			Address: addr, Name: name, Source: "crt_entry", Confidence: "heuristic",
		}, note
	}

	// Rule 1: MSVC / UCRT WinMain/main anchor (the very next non-import local
	// call after fetching the command line / argv / initial environment).
	for k, c := range calls {
		if !isPEPreMainAnchor(c.importName) {
			continue
		}
		for m := k + 1; m < len(calls); m++ {
			if calls[m].idx-c.idx > 15 {
				break
			}
			if calls[m].importName == "" && calls[m].target != 0 {
				return makeCandidate(calls[m].target, fmt.Sprintf("main resolved from PE CRT startup call after %s", c.importName))
			}
		}
	}

	// Rule 2: MinGW / MSVC _cexit / exit anchor inside a confirmed CRT startup
	// function: the direct local call immediately preceding _cexit / exit.
	if hasCRTInit {
		for k, c := range calls {
			norm := normalizeUCRTName(c.importName)
			if norm != "_cexit" && norm != "exit" && norm != "_c_exit" {
				continue
			}
			if k > 0 && calls[k-1].importName == "" && calls[k-1].target != 0 && c.idx-calls[k-1].idx <= 12 {
				return makeCandidate(calls[k-1].target, fmt.Sprintf("main resolved from PE CRT startup call preceding %s", c.importName))
			}
		}
	}
	return nil, ""
}

func findPETailJump(insns []schema.Instruction) uint64 {
	limit := len(insns)
	if limit > 12 {
		limit = 12
	}
	for i := 0; i < limit; i++ {
		text := strings.ToLower(strings.TrimSpace(insns[i].Text))
		isTail := (strings.HasPrefix(text, "jmp ") && !strings.Contains(text, "[")) || strings.HasPrefix(text, "b ")
		if !isTail {
			continue
		}
		if insns[i].TargetAddress != 0 {
			return insns[i].TargetAddress
		}
		if addr := parsePEBranchTarget(&insns[i], text); addr != 0 {
			return addr
		}
	}
	return 0
}

func parsePEBranchTarget(ins *schema.Instruction, text string) uint64 {
	if addr := parseDirectBranchTarget(text); addr != 0 {
		return addr
	}
	fields := strings.Fields(text)
	if len(fields) >= 2 && ins != nil {
		if addr, ok := parseARM64PCAddr(ins.Address, fields[1], false); ok && addr != 0 {
			return addr
		}
	}
	return 0
}

func parseDirectBranchTarget(text string) uint64 {
	fields := strings.Fields(text)
	if len(fields) < 2 {
		return 0
	}
	raw := strings.TrimPrefix(fields[1], "sub_")
	raw = strings.TrimRight(raw, ",;")
	if !strings.HasPrefix(raw, "0x") {
		return 0
	}
	v, err := strconv.ParseUint(raw, 0, 64)
	if err != nil {
		return 0
	}
	return v
}

func resolvePECallImportName(artifact *core.Artifact, ins *schema.Instruction) string {
	if ins.TargetKind == "import" && ins.Target != "" {
		return ins.Target
	}
	if artifact == nil || artifact.Image == nil || len(artifact.Image.IATSlots) == 0 {
		return ""
	}
	// Indirect call through IAT slot:
	//   x64: call qword ptr [rip+disp]
	//   x86: call dword ptr [0xabs32] (ff 15 <abs32>)
	text := strings.ToLower(strings.TrimSpace(ins.Text))
	if strings.Contains(text, "[rip") {
		if m := ripOperand.FindStringSubmatch(text); m != nil {
			if disp, err := parseRIPDisplacement(m[2]); err == nil {
				if m[1] == "-" {
					disp = -disp
				}
				insLen := uint64(len(strings.ReplaceAll(ins.Bytes, " ", "")) / 2)
				slot := uint64(int64(ins.Address+insLen) + disp)
				if name := artifact.Image.IATSlots[slot]; name != "" {
					return name
				}
			}
		}
	}
	if artifact.Target.Bits == 32 && strings.Contains(text, "[0x") {
		if start := strings.Index(text, "[0x"); start >= 0 {
			rest := text[start+1:]
			if end := strings.IndexByte(rest, ']'); end > 0 {
				if slot, err := strconv.ParseUint(rest[:end], 0, 64); err == nil {
					if name := artifact.Image.IATSlots[slot]; name != "" {
						return name
					}
				}
			}
		}
	}
	// Direct call to an IAT thunk:
	//   x86/x64: ff 25 <disp32>
	//   ARM64:   adrp x16/x17, #page; ldr x16/x17, [x16/x17, #off]; br x16/x17
	target := ins.TargetAddress
	if target == 0 {
		target = parsePEBranchTarget(ins, text)
	}
	if target == 0 || artifact.Reader == nil {
		return ""
	}
	sec, ok := artifact.Image.SectionAt(target)
	if !ok || target < sec.VirtualAddress || target-sec.VirtualAddress+6 > sec.FileSize {
		return ""
	}
	avail := sec.FileSize - (target - sec.VirtualAddress)
	if avail > 12 {
		avail = 12
	}
	buf := make([]byte, avail)
	if n, err := artifact.Reader.ReadAt(buf, int64(sec.FileOffset+(target-sec.VirtualAddress))); err != nil || n < 6 {
		return ""
	}
	if artifact.Target.Architecture == core.ArchARM64 && len(buf) >= 12 {
		i0 := binary.LittleEndian.Uint32(buf[0:4])
		i1 := binary.LittleEndian.Uint32(buf[4:8])
		i2 := binary.LittleEndian.Uint32(buf[8:12])
		if (i0 & 0x9f000000) == 0x90000000 {
			rd := i0 & 0x1f
			if (i1&0xffc00000) == 0xf9400000 && ((i1>>5)&0x1f) == rd && (i1&0x1f) == rd &&
				i2 == (0xd61f0000|(rd<<5)) {
				immlo := (i0 >> 29) & 0x3
				immhi := (i0 >> 5) & 0x7ffff
				imm21 := int64((immhi << 2) | immlo)
				if (imm21 & (1 << 20)) != 0 {
					imm21 |= ^int64((1 << 21) - 1)
				}
				page := uint64(int64(target&^uint64(0xfff)) + imm21*4096)
				off := uint64(((i1 >> 10) & 0xfff) * 8)
				if name := artifact.Image.IATSlots[page+off]; name != "" {
					return name
				}
			}
		}
	}
	if buf[0] == 0xff && buf[1] == 0x25 {
		disp := binary.LittleEndian.Uint32(buf[2:6])
		var slot uint64
		if artifact.Target.Bits == 64 {
			slot = uint64(int64(target+6) + int64(int32(disp)))
		} else {
			slot = uint64(disp)
		}
		if name := artifact.Image.IATSlots[slot]; name != "" {
			return name
		}
	}
	return ""
}

func normalizeUCRTName(name string) string {
	// Windows OS inbox binaries link against private UCRT `_o_`-prefixed
	// exports (e.g. `_o__get_wide_winmain_command_line`, `_o__cexit`).
	return strings.TrimPrefix(name, "_o_")
}

func isPEPreMainAnchor(name string) bool {
	switch normalizeUCRTName(name) {
	case "_get_wide_winmain_command_line", "_get_narrow_winmain_command_line",
		"_get_initial_wide_environment", "_get_initial_narrow_environment",
		"__p___argv", "__p___wargv", "__p___argc", "__p___initenv",
		"__getmainargs", "__wgetmainargs":
		return true
	}
	return false
}

func isPECRTInitImport(name string) bool {
	switch normalizeUCRTName(name) {
	case "_initterm", "_initterm_e", "__getmainargs", "__wgetmainargs",
		"_configure_narrow_argv", "_configure_wide_argv", "__set_app_type",
		"__p__environ", "__p___initenv", "_get_wide_winmain_command_line",
		"_get_narrow_winmain_command_line":
		return true
	}
	return false
}
