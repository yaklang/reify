package native

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/yaklang/reify/schema"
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
