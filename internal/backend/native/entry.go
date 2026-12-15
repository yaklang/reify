package native

import (
	"context"
	"encoding/binary"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/yaklang/reify/schema"
	yakreify "github.com/yaklang/yaklang/common/yak/reify"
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
	entryAddr := meta.Entry.Address
	if strings.EqualFold(meta.Arch, "arm") {
		entryAddr &^= 1
	}
	dis, err := Disasm(ctx, path, Options{
		Format: o.Format, MaxSymbols: o.MaxSymbols, SymbolsOffset: o.SymbolsOffset,
		DebugFile: o.DebugFile, Debuglink: o.Debuglink,
		Address: fmt.Sprintf("0x%x", entryAddr), Size: "0x100",
		Annotate: "calls,imports", IncludeCallTargets: true,
	})
	if err != nil {
		return report, err
	}
	entry := *dis.Entry
	report.Input = dis.Input
	report.Kind, report.Format, report.Arch = dis.Kind, dis.Format, dis.Arch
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
		// Arch-agnostic LowIR entry->main resolver (covers ARM64, ARM/Thumb-2,
		// RISC-V 32/64, MIPS/MIPS64, PPC/PPC64, LoongArch64, s390x, and x86).
		if chain, cerr := yakreify.ResolveEntry(ctx, path); cerr == nil && chain != nil && chain.Main != nil && chain.Main.Address != 0 {
			mname := chain.Main.Name
			if mname == "" {
				mname = fmt.Sprintf("sub_0x%x", chain.Main.Address)
			}
			src := string(chain.Main.Source)
			if src == "" {
				src = "entry"
			}
			conf := string(chain.Main.Confidence)
			if conf == "" {
				conf = chain.Confidence
			}
			if conf == "" {
				conf = "heuristic"
			}
			report.EntryReport.Main = &schema.MainCandidate{
				Address:    chain.Main.Address,
				Name:       mname,
				Source:     src,
				Confidence: conf,
				Symbol:     chain.Main.Symbol || mname == "main",
			}
			if chain.StartMainCall != nil {
				report.EntryReport.StartMainCall = &schema.StartMainCall{
					Address:        chain.StartMainCall.Address,
					CallTarget:     chain.StartMainCall.CallTarget,
					CallTargetName: chain.StartMainCall.CallTargetName,
					Instruction:    chain.StartMainCall.Instruction,
				}
			}
			report.EntryReport.Args = regs
			report.EntryReport.Confidence = conf
			report.EntryReport.Note = "main resolved via LowIR entry-chain analysis"
			return report, nil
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
// (MSVC _mainCRTStartup -> __scrt_common_main_seh, static MSVC CRT,
// MinGW mainCRTStartup -> __tmainCRTStartup, Cygwin/MSYS2 _dll_crt0,
// inline MSVC GUI WinMainCRTStartup, and Windows Native NT NtProcessStartup)
// and locates the user main/wmain/WinMain/wWinMain/NtProcessStartup target.
func resolvePECRTMain(ctx context.Context, path string, meta, entryDis *schema.Report, o Options) (*schema.MainCandidate, string) {
	if entryDis == nil || len(entryDis.Instructions) == 0 {
		return nil, ""
	}
	artifact, release, err := inspectArtifact(ctx, path, o, true)
	if err != nil || artifact == nil || artifact.Image == nil {
		if release != nil {
			release()
		}
		return nil, ""
	}
	defer release()

	makeCandidate := func(dis *schema.Report, addr uint64, confidence, note string) (*schema.MainCandidate, string) {
		name := ""
		if dis != nil && dis.CallTargets != nil {
			name = dis.CallTargets[fmt.Sprintf("0x%x", addr)]
		}
		if name == "" && entryDis.CallTargets != nil {
			name = entryDis.CallTargets[fmt.Sprintf("0x%x", addr)]
		}
		if name == "" {
			name = fmt.Sprintf("sub_0x%x", addr)
		}
		return &schema.MainCandidate{
			Address: addr, Name: name, Source: "crt_entry", Confidence: confidence,
		}, note
	}

	// Rule 0: Cygwin / MSYS2 CRT startup passes &main as arg0 (rcx on x64,
	// stack arg0 on x86) to cygwin_crt0 / msys_crt0 / _dll_crt0.
	if mainAddr, impName := resolveCygwinMSYSMain(ctx, path, artifact, entryDis, o); mainAddr != 0 {
		return makeCandidate(entryDis, mainAddr, "exact", fmt.Sprintf("main resolved from Cygwin/MSYS2 CRT startup (%s)", impName))
	}

	// Follow entry trampoline: either an unconditional tail jump
	// (MSVC jmp __scrt_common_main_seh, including 2-hop incremental-link ILT
	// thunks like `jmp _mainCRTStartup -> jmp __scrt_common_main_seh`) or a
	// direct wrapper call before ret (MinGW64 `call __tmainCRTStartup` or
	// `/GS` `call __security_init_cookie; call __tmainCRTStartup; ret`). When
	// no wrapper is present (e.g. inline MSVC static WinMainCRTStartup), widen
	// the entry disassembly window from 0x100 to 0x600 so the entire startup
	// body is visible.
	isILTThunk := false
	if len(entryDis.Instructions) > 0 {
		t0 := strings.ToLower(strings.TrimSpace(entryDis.Instructions[0].Text))
		isILTThunk = (strings.HasPrefix(t0, "jmp ") && !strings.Contains(t0, "[")) || strings.HasPrefix(t0, "b ")
	}
	crtAddr := findPETailJump(entryDis.Instructions)
	if crtAddr == 0 {
		crtAddr = findPECRTWrapperCall(artifact, entryDis.Instructions)
	}
	if crtAddr == 0 && meta != nil && meta.Entry != nil {
		crtAddr = meta.Entry.Address
	}
	crtDis := entryDis
	if crtAddr != 0 {
		maxHops := 1
		if isILTThunk {
			maxHops = 2
		}
		for hop := 0; hop < maxHops; hop++ {
			crtSize := uint64(0x600)
			// If .pdata or symbol boundaries give an exact size for the CRT function,
			// clamp the disassembly window so we never spill into adjacent functions.
			if meta != nil {
				for _, fn := range meta.Functions {
					if fn.Address == crtAddr && fn.Size >= 0x40 && fn.Size < crtSize {
						crtSize = fn.Size
						break
					}
				}
			}
			followed, err := Disasm(ctx, path, Options{
				Format: o.Format, MaxSymbols: o.MaxSymbols, SymbolsOffset: o.SymbolsOffset,
				DebugFile: o.DebugFile, Debuglink: o.Debuglink,
				Address: fmt.Sprintf("0x%x", crtAddr), Size: fmt.Sprintf("0x%x", crtSize),
				Annotate: "calls,imports", IncludeCallTargets: true,
			})
			if err != nil || followed == nil || len(followed.Instructions) == 0 {
				break
			}
			crtDis = followed
			// Follow one additional trampoline hop only when entry itself was a
			// 1-instruction incremental-link ILT thunk (`jmp _mainCRTStartup` ->
			// `jmp __scrt_common_main_seh`).
			if hop+1 < maxHops {
				nextAddr := findPETailJump(followed.Instructions)
				if nextAddr == 0 {
					nextAddr = findPECRTWrapperCall(artifact, followed.Instructions)
				}
				if nextAddr != 0 && nextAddr != crtAddr && isExecutablePEAddress(artifact, nextAddr) {
					crtAddr = nextAddr
					continue
				}
			}
			break
		}
	}

	type callSite struct {
		idx        int
		target     uint64
		importName string
	}
	var calls []callSite
	hasCRTInit := false
	for i := range entryDis.Instructions {
		ins := &entryDis.Instructions[i]
		text := strings.ToLower(strings.TrimSpace(ins.Text))
		if strings.HasPrefix(text, "call ") || strings.HasPrefix(text, "bl ") {
			if imp := resolvePECallImportName(artifact, ins); isPECRTInitImport(imp) {
				hasCRTInit = true
			}
		}
	}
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
				return makeCandidate(crtDis, calls[m].target, "heuristic", fmt.Sprintf("main resolved from PE CRT startup call after %s", c.importName))
			}
		}
	}

	// Rule 2A: Statically linked MSVC CRT (__scrt_common_main_seh):
	// two tiny static getter stubs (__p___wargv/__p___argv and __p___argc,
	// each `lea rax, [rip+disp]; ret`) followed by loading r8, rdx, ecx and
	// calling main/wmain. Checked before the generic `preceding exit` rule so
	// exact CRT argument patterns always win over cleanup/error helpers.
	for k, c := range calls {
		if c.importName != "" || c.target == 0 || k < 2 {
			continue
		}
		prev1, prev2 := calls[k-1], calls[k-2]
		if prev1.importName != "" || prev2.importName != "" || prev1.target == 0 || prev2.target == 0 {
			continue
		}
		if c.idx-prev2.idx > 12 {
			continue
		}
		if isStaticCRTPtrGetter(artifact, prev1.target) && isStaticCRTPtrGetter(artifact, prev2.target) &&
			hasMainArgSetup(crtDis.Instructions, prev2.idx, c.idx) {
			return makeCandidate(crtDis, c.target, "heuristic", "main resolved from statically linked MSVC CRT (__p___argc/__p___argv getter pair)")
		}
	}

	// Rule 2B: MinGW64 __tmainCRTStartup (and statically linked 3-arg CRT):
	// inside a confirmed CRT startup function, look for a direct local call
	// immediately preceded by loading ecx (argc), rdx (argv), and r8 (envp)
	// from RIP-relative globals and followed by saving eax (mainret).
	if hasCRTInit {
		for _, c := range calls {
			if c.importName != "" || c.target == 0 {
				continue
			}
			start := c.idx - 10
			if start < 0 {
				start = 0
			}
			if hasMinGWMainArgSetup(crtDis.Instructions, start, c.idx) && savesEAXAfterCall(crtDis.Instructions, c.idx) {
				return makeCandidate(crtDis, c.target, "heuristic", "main resolved from MinGW/CRT 3-argument (argc, argv, envp) call site")
			}
		}
	}

	// Rule 2C: Statically linked MSVC GUI WinMain/wWinMain:
	// inside a confirmed CRT startup function, look for a direct local call
	// preceded by WinMain's signature `xor edx, edx` (hPrevInstance == NULL)
	// + rcx (hInstance) + r9/r9d (nShowCmd), followed by saving eax.
	if hasCRTInit {
		for _, c := range calls {
			if c.importName != "" || c.target == 0 {
				continue
			}
			start := c.idx - 10
			if start < 0 {
				start = 0
			}
			if hasWinMainArgSetup(crtDis.Instructions, start, c.idx) && savesEAXAfterCall(crtDis.Instructions, c.idx) {
				return makeCandidate(crtDis, c.target, "heuristic", "main resolved from PE CRT WinMain/wWinMain 4-argument call site")
			}
		}
	}

	// Rule 3: MinGW / MSVC _cexit / exit anchor inside a confirmed CRT startup
	// function: the direct local call immediately preceding _cexit / exit
	// (skipping error exits like `mov ecx, 0x1; call exit`).
	if hasCRTInit {
		for k, c := range calls {
			norm := normalizeUCRTName(c.importName)
			if norm != "_cexit" && norm != "exit" && norm != "_c_exit" {
				continue
			}
			if k > 0 && calls[k-1].importName == "" && calls[k-1].target != 0 && c.idx-calls[k-1].idx <= 12 {
				if isConstantErrorExit(crtDis.Instructions, calls[k-1].idx, c.idx) {
					continue
				}
				return makeCandidate(crtDis, calls[k-1].target, "heuristic", fmt.Sprintf("main resolved from PE CRT startup call preceding %s", c.importName))
			}
		}
	}

	// Rule 4: Windows Native NT Subsystem executables (IMAGE_SUBSYSTEM_NATIVE,
	// pe-subsystem-1, excluding kernel .sys drivers) enter at NtProcessStartup
	// (often wrapped by MSVC /GS `call __security_init_cookie; call body; int3`).
	if artifact.Target.ABI == "pe-subsystem-1" && !strings.HasSuffix(strings.ToLower(path), ".sys") {
		if body := findNativeNTStartupBody(artifact, entryDis.Instructions); body != 0 {
			return makeCandidate(entryDis, body, "heuristic", "native NT subsystem NtProcessStartup body resolved after security cookie init")
		}
		if meta != nil && meta.Entry != nil && meta.Entry.Address != 0 {
			return makeCandidate(entryDis, meta.Entry.Address, "heuristic", "native NT subsystem executable enters directly at NtProcessStartup")
		}
	}

	return nil, ""
}

func hasCygwinMSYSImport(artifact *core.Artifact) bool {
	if artifact == nil || artifact.Image == nil {
		return false
	}
	for _, name := range artifact.Image.IATSlots {
		if isCygwinMSYSCRTImport(name) {
			return true
		}
	}
	for _, sym := range artifact.Image.Symbols {
		if sym.Imported && isCygwinMSYSCRTImport(sym.Name) {
			return true
		}
	}
	return false
}

// resolveCygwinMSYSMain recognizes Cygwin and MSYS2 CRT entry stubs where
// mainCRTStartup passes &main as arg0 (rcx on x64, stack arg0 on x86) into
// cygwin_crt0/msys_crt0, which invokes the imported _dll_crt0 / cygwin_crt0.
func resolveCygwinMSYSMain(ctx context.Context, path string, artifact *core.Artifact, entryDis *schema.Report, o Options) (uint64, string) {
	if artifact == nil || artifact.Image == nil || entryDis == nil {
		return 0, ""
	}
	// Fast O(1) gate: skip instruction scanning and wrapper Disasm calls on
	// non-Cygwin/MSYS2 PE binaries that do not import dll_crt0/cygwin_crt0.
	if !hasCygwinMSYSImport(artifact) {
		return 0, ""
	}
	var arg0Addr uint64
	limit := len(entryDis.Instructions)
	if limit > 20 {
		limit = 20
	}
	for i := 0; i < limit; i++ {
		ins := &entryDis.Instructions[i]
		text := strings.ToLower(strings.TrimSpace(ins.Text))
		if rr, ok := resolveRIPRegister(ins, text); ok && (rr.register == "rcx" || rr.register == "rdi") {
			arg0Addr = rr.address
		} else if strings.HasPrefix(text, "mov rcx, 0x") || strings.HasPrefix(text, "mov ecx, 0x") ||
			strings.HasPrefix(text, "push 0x") {
			fields := strings.Fields(text)
			if len(fields) >= 2 {
				raw := strings.TrimRight(fields[len(fields)-1], ",;")
				if v, err := strconv.ParseUint(raw, 0, 64); err == nil && v != 0 {
					arg0Addr = v
				}
			}
		} else if strings.HasPrefix(text, "mov dword ptr [esp], 0x") {
			if idx := strings.LastIndex(text, "0x"); idx > 0 {
				if v, err := strconv.ParseUint(strings.TrimSpace(text[idx:]), 0, 64); err == nil && v != 0 {
					arg0Addr = v
				}
			}
		}
		if !strings.HasPrefix(text, "call ") && !strings.HasPrefix(text, "jmp ") {
			continue
		}
		if arg0Addr == 0 || !isExecutablePEAddress(artifact, arg0Addr) {
			continue
		}
		if imp := resolvePECallImportName(artifact, ins); isCygwinMSYSCRTImport(imp) {
			return arg0Addr, imp
		}
		target := ins.TargetAddress
		if target == 0 {
			target = parsePEBranchTarget(ins, text)
		}
		if target == 0 || !isExecutablePEAddress(artifact, target) {
			continue
		}
		if wrapperDis, err := Disasm(ctx, path, Options{
			Format: o.Format, MaxSymbols: o.MaxSymbols, SymbolsOffset: o.SymbolsOffset,
			DebugFile: o.DebugFile, Debuglink: o.Debuglink,
			Address: fmt.Sprintf("0x%x", target), Size: "0x40",
			Annotate: "calls,imports", IncludeCallTargets: true,
		}); err == nil && wrapperDis != nil {
			for j := range wrapperDis.Instructions {
				wIns := &wrapperDis.Instructions[j]
				wText := strings.ToLower(strings.TrimSpace(wIns.Text))
				if strings.HasPrefix(wText, "call ") || strings.HasPrefix(wText, "jmp ") {
					if imp := resolvePECallImportName(artifact, wIns); isCygwinMSYSCRTImport(imp) {
						return arg0Addr, imp
					}
				}
				if wText == "ret" || strings.HasPrefix(wText, "ret ") {
					break
				}
			}
		}
	}
	return 0, ""
}

func isCygwinMSYSCRTImport(name string) bool {
	switch strings.ToLower(strings.TrimPrefix(name, "_")) {
	case "dll_crt0", "cygwin_crt0", "msys_crt0":
		return true
	}
	return false
}

func isExecutablePEAddress(artifact *core.Artifact, addr uint64) bool {
	if artifact == nil || artifact.Image == nil || addr == 0 {
		return false
	}
	if artifact.Hints != nil {
		for _, reg := range artifact.Hints.ExecSections {
			if addr >= reg.Address && addr < reg.Address+reg.Size {
				return true
			}
		}
	}
	if sec, ok := artifact.Image.SectionAt(addr); ok {
		// PE IMAGE_SCN_MEM_EXECUTE (0x20000000) or IMAGE_SCN_CNT_CODE (0x00000020)
		return sec.Flags&0x20000020 != 0
	}
	return false
}

// findPECRTWrapperCall detects a thin CRT entry stub that calls a single local
// helper right before epilogue `ret` (e.g. MinGW64 mainCRTStartup calling
// __tmainCRTStartup).
func findPECRTWrapperCall(artifact *core.Artifact, insns []schema.Instruction) uint64 {
	limit := len(insns)
	if limit > 12 {
		limit = 12
	}
	var lastCall uint64
	callCount := 0
	for i := 0; i < limit; i++ {
		text := strings.ToLower(strings.TrimSpace(insns[i].Text))
		if strings.HasPrefix(text, "call ") && !strings.Contains(text, "[") {
			if resolvePECallImportName(artifact, &insns[i]) != "" {
				continue
			}
			target := insns[i].TargetAddress
			if target == 0 {
				target = parsePEBranchTarget(&insns[i], text)
			}
			if target != 0 {
				lastCall = target
				callCount++
			}
		}
		if text == "ret" || strings.HasPrefix(text, "ret ") {
			if callCount == 1 || callCount == 2 {
				return lastCall
			}
			return 0
		}
	}
	return 0
}

// isStaticCRTPtrGetter reports whether addr points to an 8-byte statically
// linked MSVC CRT global-pointer getter (`lea rax, [rip+disp32]; ret`, i.e.
// `48 8d 05 xx xx xx xx c3`, used by __p___argc / __p___argv / __p___wargv).
func isStaticCRTPtrGetter(artifact *core.Artifact, addr uint64) bool {
	if artifact == nil || artifact.Image == nil || artifact.Reader == nil || addr == 0 {
		return false
	}
	sec, ok := artifact.Image.SectionAt(addr)
	if !ok || addr < sec.VirtualAddress || addr-sec.VirtualAddress+8 > sec.FileSize {
		return false
	}
	var buf [8]byte
	if n, err := artifact.Reader.ReadAt(buf[:], int64(sec.FileOffset+(addr-sec.VirtualAddress))); err != nil || n < 8 {
		return false
	}
	// x64: `48 8d 05 <disp32> c3` (`lea rax, [rip+disp32]; ret`)
	if buf[0] == 0x48 && buf[1] == 0x8d && buf[2] == 0x05 && buf[7] == 0xc3 {
		return true
	}
	// x86: `b8 <imm32> c3` (`mov eax, imm32; ret`)
	if artifact.Target.Bits == 32 && buf[0] == 0xb8 && buf[5] == 0xc3 {
		return true
	}
	return false
}

func hasMainArgSetup(insns []schema.Instruction, start, callIdx int) bool {
	var hasECX, hasRDX, hasR8 bool
	for i := start; i < callIdx; i++ {
		t := strings.ToLower(strings.TrimSpace(insns[i].Text))
		if strings.Contains(t, "ecx,") || strings.Contains(t, "rcx,") {
			hasECX = true
		}
		if strings.Contains(t, "rdx,") || strings.Contains(t, "edx,") {
			hasRDX = true
		}
		if strings.Contains(t, "r8,") || strings.Contains(t, "r8d,") {
			hasR8 = true
		}
	}
	return hasECX && hasRDX && hasR8
}

func hasMinGWMainArgSetup(insns []schema.Instruction, start, callIdx int) bool {
	var hasECX, hasRDX, hasR8 bool
	for i := start; i < callIdx; i++ {
		t := strings.ToLower(strings.TrimSpace(insns[i].Text))
		if !strings.Contains(t, "[rip") {
			continue
		}
		if strings.HasPrefix(t, "mov ecx,") || strings.HasPrefix(t, "mov rcx,") {
			hasECX = true
		}
		if strings.HasPrefix(t, "mov rdx,") || strings.HasPrefix(t, "mov edx,") {
			hasRDX = true
		}
		if strings.HasPrefix(t, "mov r8,") || strings.HasPrefix(t, "mov r8d,") {
			hasR8 = true
		}
	}
	return hasECX && hasRDX && hasR8
}

func hasWinMainArgSetup(insns []schema.Instruction, start, callIdx int) bool {
	var hasRCX, hasZeroEDX, hasR9 bool
	for i := start; i < callIdx; i++ {
		t := strings.ToLower(strings.TrimSpace(insns[i].Text))
		if strings.HasPrefix(t, "mov rcx,") || strings.HasPrefix(t, "lea rcx,") {
			hasRCX = true
		}
		if t == "xor edx, edx" || t == "xor rdx, rdx" || t == "mov edx, 0x0" {
			hasZeroEDX = true
		}
		if strings.HasPrefix(t, "mov r9d,") || strings.HasPrefix(t, "movzx r9d,") || strings.HasPrefix(t, "mov r9,") {
			hasR9 = true
		}
	}
	return hasRCX && hasZeroEDX && hasR9
}

func savesEAXAfterCall(insns []schema.Instruction, callIdx int) bool {
	end := callIdx + 6
	if end > len(insns) {
		end = len(insns)
	}
	for i := callIdx + 1; i < end; i++ {
		t := strings.ToLower(strings.TrimSpace(insns[i].Text))
		if strings.HasPrefix(t, "mov ") && strings.HasSuffix(t, ", eax") {
			return true
		}
	}
	return false
}

func isConstantErrorExit(insns []schema.Instruction, prevCallIdx, exitCallIdx int) bool {
	for i := prevCallIdx + 1; i < exitCallIdx; i++ {
		t := strings.ToLower(strings.TrimSpace(insns[i].Text))
		if strings.HasPrefix(t, "mov ecx, 0x") || strings.HasPrefix(t, "mov rcx, 0x") ||
			strings.HasPrefix(t, "push 0x") {
			return true
		}
	}
	return false
}

func findNativeNTStartupBody(artifact *core.Artifact, insns []schema.Instruction) uint64 {
	limit := len(insns)
	if limit > 12 {
		limit = 12
	}
	var calls []uint64
	for i := 0; i < limit; i++ {
		t := strings.ToLower(strings.TrimSpace(insns[i].Text))
		if strings.HasPrefix(t, "call ") && !strings.Contains(t, "[") {
			if resolvePECallImportName(artifact, &insns[i]) != "" {
				continue
			}
			target := insns[i].TargetAddress
			if target == 0 {
				target = parsePEBranchTarget(&insns[i], t)
			}
			if target != 0 {
				calls = append(calls, target)
			}
		}
		if t == "int3" || t == "ret" || strings.HasPrefix(t, "ret ") {
			break
		}
	}
	if len(calls) == 2 {
		return calls[1]
	}
	return 0
}

func findPETailJump(insns []schema.Instruction) uint64 {
	limit := len(insns)
	if limit > 12 {
		limit = 12
	}
	for i := 0; i < limit; i++ {
		text := strings.ToLower(strings.TrimSpace(insns[i].Text))
		if text == "ret" || strings.HasPrefix(text, "ret ") {
			return 0
		}
		// Stop at conditional branches so an internal `if/else` jump is never
		// mistaken for a straight-line CRT trampoline.
		if strings.HasPrefix(text, "j") && !strings.HasPrefix(text, "jmp ") {
			return 0
		}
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
	if len(buf) >= 7 && buf[0] == 0x48 && buf[1] == 0xff && buf[2] == 0x25 {
		disp := binary.LittleEndian.Uint32(buf[3:7])
		slot := uint64(int64(target+7) + int64(int32(disp)))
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
		"_get_narrow_winmain_command_line",
		"GetStartupInfoA", "GetStartupInfoW", "GetCommandLineA", "GetCommandLineW",
		"SetUnhandledExceptionFilter", "Sleep", "ExitProcess":
		return true
	}
	return false
}
