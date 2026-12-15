package cli

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yaklang/reify/internal/command"
	"github.com/yaklang/reify/internal/mcp"
	"github.com/yaklang/reify/internal/service"
	"github.com/yaklang/reify/schema"
)

func runDetect(ctx context.Context, args []string, env Env) int {
	f := newFlags("detect", env.Stderr)
	f.File()
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	maxSymbols := f.MaxSymbols()
	symbolsOffset := f.SymbolsOffset()
	limit := f.Limit()
	offset := f.Offset()
	debugFile := f.DebugFile()
	verifyDebuglink := f.VerifyDebuglink()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("detect", env, *jsonOut, err)
	}
	path, err := f.Input(positionals)
	if err != nil {
		return usageFail("detect", env, *jsonOut, fmt.Errorf("%v\nusage: reify detect <file> [--file PATH]", err))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("detect", env, *jsonOut, err)
	}
	const defaultDetectFunctionLimit = 4096
	effectiveMax := *maxSymbols
	functionLimit := *limit
	if f.IsSet("limit") {
		effectiveMax = *limit
	} else if functionLimit < 0 {
		// Default detect caps functions and relocations so mega-binaries stay
		// compact and fast; pass --limit -1 explicitly to emit all records.
		functionLimit = defaultDetectFunctionLimit
	}
	if effectiveMax == 0 {
		effectiveMax = 200
	}
	if functionLimit == 0 {
		functionLimit = 200
	}
	report := service.Detect(ctx, path, service.Options{
		Timeout:         duration,
		Format:          *format,
		MaxSymbols:      effectiveMax,
		SymbolsOffset:   *symbolsOffset,
		FunctionLimit:   functionLimit,
		FunctionOffset:  *offset,
		DebugFile:       *debugFile,
		DebuglinkVerify: *verifyDebuglink,
		Deterministic:   *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderDetect(report, env.Stdout) })
}

func runStructs(ctx context.Context, args []string, env Env) int {
	f := newFlags("structs", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	format := f.Loader()
	maxSymbols := f.MaxSymbols()
	minFields := f.MinFields()
	maxStructs := f.MaxStructs()
	structName := f.Struct()
	function := f.Func()
	address := f.Address()
	callees := f.Callees()
	offset := f.Offset()
	detail := f.StructsDetail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("structs", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("structs", env, *jsonOut, fmt.Errorf("structs requires exactly one input\nusage: reify structs <file>"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("structs", env, *jsonOut, err)
	}
	report := service.Structs(ctx, positionals[0], service.Options{
		Timeout:       duration,
		Format:        *format,
		MaxSymbols:    *maxSymbols,
		MinFields:     *minFields,
		MaxStructs:    *maxStructs,
		Struct:        *structName,
		Func:          *function,
		Address:       *address,
		Callees:       *callees,
		StructMembers: strings.EqualFold(*detail, "full"),
		Offset:        *offset,
		Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderStructs(report, env.Stdout) })
}

func runLift(ctx context.Context, args []string, env Env) int {
	return runLiftCommand(ctx, args, env, "lift")
}

func runLiftCommand(ctx context.Context, args []string, env Env, command string) int {
	f := newFlags(command, env.Stderr)
	if command == "source" {
		f.defaultOutputFormat("text")
	}
	jsonOut := f.JSON()
	timeout := f.Timeout()
	format := f.Loader()
	maxSymbols := f.MaxSymbols()
	f.defaultInt("max-symbols", -1)
	mode := f.Mode()
	function := f.Func()
	address := f.Address()
	size := f.Size()
	asmSyntax := f.AsmSyntax()
	section := f.Section()
	callers := f.Callers()
	callees := f.Callees()
	selfContained := f.set.Bool("self-contained", false, "source: bundle transitive internal callees into one self-contained C unit")
	classScope := f.ClassScope()
	classScopeLimit := f.ClassScopeLimit()
	strictBoundary := f.StrictBoundary()
	codeOnly := f.CodeOnly()
	noExterns := f.set.Bool("no-externs", false, "source: omit the repeated include/extern prelude")
	forceRender := f.set.Bool("force", false, "render a region the decoder flagged as non-code")
	lineAddresses := f.set.Bool("line-addresses", false, "source: append the machine address of each rendered line as a C comment")
	dataMode := f.Data()
	fast := f.Fast()
	workers := f.Workers()
	debugFile := f.DebugFile()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	var sourceMap *bool
	if command == "source" {
		sourceMap = f.set.Bool("sourcemap", false, "map every emitted source line back to machine instructions")
	}
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail(command, env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail(command, env, *jsonOut, fmt.Errorf("%s requires exactly one input\nusage: reify %s <file> --mode ssair", command, command))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail(command, env, *jsonOut, err)
	}
	if *dataMode != "inline" && *dataMode != "external" {
		return usageFail("lift", env, *jsonOut, fmt.Errorf("--data must be inline or external"))
	}
	if *dataMode == "external" && *save == "" {
		return usageFail("lift", env, *jsonOut, fmt.Errorf("--data external requires --save"))
	}
	dataExplicit := f.IsSet("data")
	// --detail body keeps only the rendered body. An inline data initializer is
	// not body: render it as the one-line note --code-only already produces.
	renderCodeOnly := *codeOnly || (*mode == "source" && *detail == "body" && *dataMode == "inline")
	options := service.Options{
		Timeout:            duration,
		Format:             *format,
		MaxSymbols:         *maxSymbols,
		Mode:               *mode,
		Func:               *function,
		Address:            *address,
		Size:               *size,
		AsmSyntax:          *asmSyntax,
		Section:            *section,
		Callers:            *callers,
		Callees:            *callees,
		SelfContained:      *selfContained,
		ClassScope:         *classScope,
		ClassScopeLimit:    *classScopeLimit,
		StrictBoundary:     *strictBoundary,
		Fast:               *fast,
		Workers:            *workers,
		DebugFile:          *debugFile,
		ExternalData:       *dataMode == "external",
		InlineData:         dataExplicit && *dataMode == "inline",
		CodeOnly:           renderCodeOnly,
		Force:              *forceRender,
		NoExterns:          *noExterns,
		LineAddresses:      *lineAddresses,
		SourceMap:          sourceMap != nil && *sourceMap,
		ProjectStore:       *f.Store(),
		Deterministic:      *deterministic,
		IncludeCallTargets: !*jsonOut && f.OutputFormat() == "text" && *mode == "asm",
	}
	report := service.Lift(ctx, positionals[0], options)
	if sourceMap != nil && *sourceMap {
		service.FinalizeSourceMap(report)
	}
	if report.OK && command == "source" && *dataMode == "inline" && shouldWarnInlineData(report.Source) {
		fmt.Fprintf(env.Stderr, "reify: warning: source is %.1f MiB inline; use --data external --save PATH to keep data out of C\n", float64(len(report.Source))/(1<<20))
	}
	if report.OK && *dataMode == "external" {
		if err := writeDataFiles(report, *save); err != nil {
			report.Fail(schema.CodeInternal, err.Error())
		}
	}
	report.Command = command
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderLift(report, env.Stdout, *mode) })
}

func runDisasm(ctx context.Context, args []string, env Env) int {
	f := newFlags("disasm", env.Stderr)
	f.File()
	f.defaultOutputFormat("text")
	f.defaultInt("limit", -1)
	limit := f.Limit()
	offset := f.Offset()
	jsonOut := f.JSON()
	timeout := f.Timeout()
	format := f.Loader()
	maxSymbols := f.MaxSymbols()
	f.defaultInt("max-symbols", -1)
	function := f.Func()
	funcs := f.Funcs()
	address := f.Address()
	size := f.Size()
	all := f.All()
	funcFile := f.FuncFile()
	debugFile := f.DebugFile()
	addressRange := f.Range()
	resolveTargets := f.ResolveTargets()
	jumpTables := f.JumpTables()
	withFunction := f.WithFunction()
	outPath := f.Out()
	asmSyntax := f.AsmSyntax()
	annotate := f.Annotate()
	annotateOnly := f.AnnotateOnly()
	linesSpec := f.Lines()
	strictBoundary := f.StrictBoundary()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("disasm", env, *jsonOut, err)
	}
	path, err := f.Input(positionals)
	if err != nil {
		return usageFail("disasm", env, *jsonOut, fmt.Errorf("%v\nusage: reify disasm <file> [--file PATH]", err))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("disasm", env, *jsonOut, err)
	}
	if strings.TrimSpace(*addressRange) != "" {
		if strings.TrimSpace(*address) != "" || strings.TrimSpace(*size) != "" || *all || strings.TrimSpace(*function) != "" {
			return usageFail("disasm", env, *jsonOut, fmt.Errorf("--range is mutually exclusive with --func, --address/--size and --all"))
		}
		start, end, parseErr := parseAddressRange(*addressRange)
		if parseErr != nil {
			return usageFail("disasm", env, *jsonOut, parseErr)
		}
		*address = fmt.Sprintf("0x%x", start)
		*size = fmt.Sprintf("0x%x", end-start)
	}
	if *all && (strings.TrimSpace(*function) != "" || strings.TrimSpace(*address) != "") {
		return usageFail("disasm", env, *jsonOut, fmt.Errorf("--all is mutually exclusive with --func and --address/--size"))
	}
	lineStart, lineEnd, useLines, err := parseLineWindow(*linesSpec)
	if err != nil {
		return usageFail("disasm", env, *jsonOut, err)
	}
	if useLines {
		if f.IsSet("limit") || f.IsSet("offset") {
			return usageFail("disasm", env, *jsonOut, fmt.Errorf("--lines is mutually exclusive with --limit and --offset"))
		}
		*offset = lineStart - 1
		if lineEnd > 0 {
			*limit = lineEnd - lineStart + 1
		} else {
			*limit = -1
		}
	}
	if strings.TrimSpace(*funcs) != "" {
		if strings.TrimSpace(*function) != "" || strings.TrimSpace(*funcFile) != "" ||
			strings.TrimSpace(*address) != "" || strings.TrimSpace(*size) != "" || *all {
			return usageFail("disasm", env, *jsonOut, fmt.Errorf("--funcs is mutually exclusive with --func, --func-file, --addr/--address/--size and --all"))
		}
		names := service.SplitFunctionList(*funcs)
		if len(names) == 0 {
			return usageFail("disasm", env, *jsonOut, fmt.Errorf("--funcs contains no function names"))
		}
		report := service.DisasmFunctions(ctx, path, names, service.Options{
			Timeout: duration, Format: *format, MaxSymbols: *maxSymbols,
			ResolveTargets: *resolveTargets, WithFunction: *withFunction,
			JumpTables: *jumpTables, AsmSyntax: *asmSyntax, Annotate: *annotate,
			AnnotateOnly: *annotateOnly, StrictBoundary: *strictBoundary,
			Deterministic: *deterministic, DebugFile: *debugFile, IncludeCallTargets: true,
		})
		report = finish(report, *detail, *save)
		if strings.TrimSpace(*outPath) != "" {
			return writeCommandOutput(report, *jsonOut, f, env, *outPath, func(w io.Writer) { renderDisasm(report, w, *offset, *limit) })
		}
		return emit(report, *jsonOut, f, env, func() { renderDisasm(report, env.Stdout, *offset, *limit) })
	}
	if strings.TrimSpace(*funcFile) != "" {
		if strings.TrimSpace(*function) != "" || strings.TrimSpace(*address) != "" || *all {
			return usageFail("disasm", env, *jsonOut, fmt.Errorf("--func-file is mutually exclusive with --func, --address/--size and --all"))
		}
		report := serviceDisasmFile(ctx, path, *funcFile, service.Options{
			Timeout: duration, Format: *format, MaxSymbols: *maxSymbols,
			ResolveTargets: *resolveTargets, WithFunction: *withFunction,
			JumpTables: *jumpTables, AsmSyntax: *asmSyntax, Annotate: *annotate,
			AnnotateOnly: *annotateOnly, StrictBoundary: *strictBoundary,
			Deterministic: *deterministic, DebugFile: *debugFile, IncludeCallTargets: true,
		})
		report = finish(report, *detail, *save)
		if strings.TrimSpace(*outPath) != "" {
			return writeCommandOutput(report, *jsonOut, f, env, *outPath, func(w io.Writer) { renderDisasm(report, w, *offset, *limit) })
		}
		return emit(report, *jsonOut, f, env, func() { renderDisasm(report, env.Stdout, *offset, *limit) })
	}
	report := service.Disasm(ctx, path, service.Options{
		Timeout:            duration,
		Format:             *format,
		MaxSymbols:         *maxSymbols,
		Func:               *function,
		Address:            *address,
		Size:               *size,
		All:                *all,
		ResolveTargets:     *resolveTargets,
		WithFunction:       *withFunction,
		JumpTables:         *jumpTables,
		AsmSyntax:          *asmSyntax,
		Annotate:           *annotate,
		AnnotateOnly:       *annotateOnly,
		StrictBoundary:     *strictBoundary,
		Deterministic:      *deterministic,
		DebugFile:          *debugFile,
		IncludeCallTargets: true,
	})
	report = finish(report, *detail, *save)
	if strings.TrimSpace(*outPath) != "" {
		return writeCommandOutput(report, *jsonOut, f, env, *outPath, func(w io.Writer) { renderDisasm(report, w, *offset, *limit) })
	}
	return emit(report, *jsonOut, f, env, func() { renderDisasm(report, env.Stdout, *offset, *limit) })
}

func serviceDisasmFile(ctx context.Context, path, listPath string, options service.Options) *schema.Report {
	raw, err := os.ReadFile(listPath)
	if err != nil {
		report := schema.New("disasm")
		report.Fail(schema.CodeInputNotFound, fmt.Sprintf("read --func-file %s: %v", listPath, err))
		return report
	}
	names := make([]string, 0)
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		names = append(names, line)
	}
	if len(names) == 0 {
		report := schema.New("disasm")
		report.Fail(schema.CodeUsage, "--func-file contains no function names")
		return report
	}
	return service.DisasmFunctions(ctx, path, names, options)
}

func parseAddressRange(value string) (uint64, uint64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, 0, nil
	}
	separator := ":"
	if !strings.Contains(value, ":") {
		separator = "-"
	}
	parts := strings.SplitN(value, separator, 2)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("range must be START:END or START-END")
	}
	start, err := strconv.ParseUint(strings.TrimSpace(parts[0]), 0, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid range start %q: %w", parts[0], err)
	}
	end, err := strconv.ParseUint(strings.TrimSpace(parts[1]), 0, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid range end %q: %w", parts[1], err)
	}
	if end <= start {
		return 0, 0, fmt.Errorf("range end 0x%x must be greater than start 0x%x", end, start)
	}
	return start, end, nil
}

func writeCommandOutput(report *schema.Report, jsonOut bool, f *flags, env Env, path string, render func(io.Writer)) int {
	file, err := os.Create(path)
	if err != nil {
		fmt.Fprintf(env.Stderr, "reify: write %s: %v\n", path, err)
		return ExitInternal
	}
	defer file.Close()
	fileEnv := env
	fileEnv.Stdout = file
	return emit(report, jsonOut, f, fileEnv, func() { render(file) })
}

func runExtract(ctx context.Context, args []string, env Env) int {
	f := newFlags("extract", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	addr := f.Addr()
	rangeSpec := f.Range()
	addressList := f.AddressesList()
	addrsFile := f.AddrsFile()
	sectionName := f.Section()
	symbolName := f.Symbol()
	contextBytes := f.ContextBytes()
	kind := f.Kind()
	size := f.Size()
	maxBytes := f.MaxBytes()
	endian := f.Endian()
	fileOffset := f.FileOffset()
	outPath := f.Out()
	debugFile := f.DebugFile()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("extract", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("extract", env, *jsonOut, fmt.Errorf("extract requires exactly one input\nusage: reify extract <file> --addr 0xADDR --kind string_c"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("extract", env, *jsonOut, err)
	}
	if strings.TrimSpace(*rangeSpec) != "" {
		parts := strings.SplitN(*rangeSpec, ":", 2)
		if len(parts) != 2 {
			return usageFail("extract", env, *jsonOut, fmt.Errorf("--range must be START:END"))
		}
		start, startErr := strconv.ParseUint(strings.TrimSpace(parts[0]), 0, 64)
		end, endErr := strconv.ParseUint(strings.TrimSpace(parts[1]), 0, 64)
		if startErr != nil || endErr != nil || end <= start {
			return usageFail("extract", env, *jsonOut, fmt.Errorf("--range must be START:END with END > START"))
		}
		*addr = fmt.Sprintf("0x%x", start)
		*size = fmt.Sprintf("%d", end-start)
	}
	addresses, err := parseAddressInputs(*addr, *addressList, *addrsFile)
	if err != nil {
		return usageFail("extract", env, *jsonOut, err)
	}
	if len(addresses) == 0 && *sectionName == "" && strings.TrimSpace(*symbolName) == "" {
		return usageFail("extract", env, *jsonOut, fmt.Errorf("--addr, --addresses, --section or --symbol is required"))
	}
	var sizeValue uint64
	if *size != "" {
		parsed, err := strconv.ParseUint(*size, 0, 64)
		if err != nil {
			return usageFail("extract", env, *jsonOut, fmt.Errorf("invalid --size %q", *size))
		}
		sizeValue = parsed
	}
	report := service.Extract(ctx, positionals[0], service.Options{
		Timeout:          duration,
		Format:           *format,
		Addr:             *addr,
		ExtractAddresses: addresses,
		ExtractContext:   *contextBytes,
		ExtractSection:   *sectionName,
		ExtractSymbol:    *symbolName,
		ExtractKind:      *kind,
		ExtractSize:      sizeValue,
		MaxBytes:         *maxBytes,
		Endian:           *endian,
		FileOffset:       *fileOffset,
		DebugFile:        *debugFile,
		Deterministic:    *deterministic,
	})
	report = finish(report, *detail, *save)
	if report.OK && strings.TrimSpace(*outPath) != "" {
		if err := writeExtractBytes(report, *outPath); err != nil {
			report.Fail(schema.CodeInternal, err.Error())
		}
	}
	return emit(report, *jsonOut, f, env, func() { renderExtract(report, env.Stdout) })
}

func writeExtractBytes(report *schema.Report, path string) error {
	items := report.Extracts
	if len(items) == 0 && report.Extract != nil {
		items = []schema.ExtractedData{*report.Extract}
	}
	if len(items) == 0 || len(items[0].RawBytes) == 0 {
		return fmt.Errorf("--out: extract produced no raw bytes; use --kind bytes or another binary kind")
	}
	data := make([]byte, 0)
	for _, item := range items {
		data = append(data, item.RawBytes...)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write --out %s: %w", path, err)
	}
	report.AddDiagnostic("info", "out", fmt.Sprintf("wrote %d raw bytes to %s", len(data), path))
	return nil
}

func runFunctions(ctx context.Context, args []string, env Env) int {
	f := newFlags("functions", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("2m")
	format := f.Loader()
	limit := f.Limit()
	view := f.View()
	count := f.Count()
	checkBoundary := f.CheckBoundary()
	checkAddress := f.Addr()
	debugFile := f.DebugFile()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("functions", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("functions", env, *jsonOut, fmt.Errorf("functions requires exactly one input\nusage: reify functions <file>"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("functions", env, *jsonOut, err)
	}
	filterText := ""
	if filters := f.Filter(); len(*filters) > 0 {
		filterText = (*filters)[0]
		if strings.ContainsAny(filterText, "=<>") {
			filterText = ""
		}
	}
	functionLimit := *limit
	if functionLimit == 0 {
		functionLimit = 200
	}
	// Sorting the page cannot produce a global top-N. Ask the service for the
	// full set and let the output layer sort before it pages.
	functionLimit, offsetValue := f.listWindow(functionLimit)
	report := service.Functions(ctx, positionals[0], service.Options{
		Timeout:                duration,
		Format:                 *format,
		Filter:                 filterText,
		FunctionLimit:          functionLimit,
		FunctionOffset:         offsetValue,
		FunctionsView:          *view,
		FunctionsCount:         *count,
		FunctionsCheckBoundary: *checkBoundary,
		FunctionsCheckAddress:  *checkAddress,
		DebugFile:              *debugFile,
		Deterministic:          *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderFunctions(report, env.Stdout) })
}

func runSections(ctx context.Context, args []string, env Env) int {
	f := newFlags("sections", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	name := f.SectionName()
	execOnly := f.ExecOnly()
	programHeaders := f.ProgramHeaders()
	limit := f.Limit()
	debugFile := f.DebugFile()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("sections", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("sections", env, *jsonOut, fmt.Errorf("sections requires exactly one input\nusage: reify sections <file>"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("sections", env, *jsonOut, err)
	}
	limitValue := *limit
	if limitValue == 0 {
		limitValue = 200
	}
	limitValue, offsetValue := f.listWindow(limitValue)
	report := service.Sections(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, SectionsProgramHeaders: *programHeaders,
		ListLimit: limitValue, ListOffset: offsetValue,
		DebugFile: *debugFile, Deterministic: *deterministic,
	})
	if report.OK {
		if *name != "" || *execOnly {
			filtered := report.Sections[:0]
			for _, section := range report.Sections {
				if *name != "" && section.Name != *name {
					continue
				}
				if *execOnly && !section.Executable {
					continue
				}
				filtered = append(filtered, section)
			}
			report.Sections = filtered
			if report.Stats != nil {
				report.Stats.Sections = len(filtered)
			}
		}
	}
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderSections(report, env.Stdout) })
}

func runExplain(ctx context.Context, args []string, env Env) int {
	f := newFlags("explain", env.Stderr)
	f.defaultOutputFormat("text")
	jsonOut := f.JSON()
	timeout := f.Timeout()
	format := f.Loader()
	address := f.Addr()
	addressLong := f.Address()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	debugFile := f.DebugFile()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("explain", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("explain", env, *jsonOut, fmt.Errorf("explain requires exactly one input\nusage: reify explain <file> --addr 0xADDR"))
	}
	raw := strings.TrimSpace(*address)
	if raw == "" {
		raw = strings.TrimSpace(*addressLong)
	}
	if raw == "" {
		return usageFail("explain", env, *jsonOut, fmt.Errorf("explain requires --addr or --address"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("explain", env, *jsonOut, err)
	}
	report := service.Explain(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, Address: raw, Deterministic: *deterministic,
		DebugFile: *debugFile,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderExplain(report, env.Stdout) })
}

func runXref(ctx context.Context, args []string, env Env) int {
	f := newFlags("xref", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("5m")
	format := f.Loader()
	targets := f.Address()
	addressList := f.AddressesList()
	addrsFile := f.AddrsFile()
	addrAlias := f.Addr()
	maxRefs := f.MaxRefs()
	sources := f.Sources()
	progress := f.Progress()
	withValues := f.XrefWithValues()
	fromStrings := f.FromStrings()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("xref", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("xref", env, *jsonOut, fmt.Errorf("xref requires exactly one input\nusage: reify xref <file> --address 0xADDR"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("xref", env, *jsonOut, err)
	}
	addresses, err := parseAddressInputs(*targets, *addressList, *addrsFile)
	if err != nil {
		return usageFail("xref", env, *jsonOut, err)
	}
	if len(addresses) == 0 {
		addresses, err = parseAddressInputs(*addrAlias, "", "")
		if err != nil {
			return usageFail("xref", env, *jsonOut, err)
		}
	}
	if len(addresses) == 0 && strings.TrimSpace(*fromStrings) == "" {
		return usageFail("xref", env, *jsonOut, fmt.Errorf("--address, --addresses or --from-strings is required"))
	}
	debugFile := f.DebugFile()
	selected, err := command.ParseXrefSources(*sources)
	if err != nil {
		return usageFail("xref", env, *jsonOut, err)
	}
	report := service.Xref(ctx, positionals[0], service.Options{
		Timeout:             duration,
		Format:              *format,
		Targets:             addresses,
		MaxRefs:             *maxRefs,
		XrefWithValues:      *withValues,
		XrefFromStrings:     *fromStrings,
		SkipInstructions:    !selected.Instructions,
		IncludeRelocations:  selected.Relocations,
		IncludeDataPointers: selected.DataPointers,
		IncludeGOT:          selected.GOT,
		Progress:            progressReporter("xref", env, *progress),
		DebugFile:           *debugFile,
		Deterministic:       *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderXref(report, env.Stdout) })
}

// runConstants is the legacy name of runSearch. The report field and the
// flags are unchanged, so an existing script keeps working.
func runConstants(ctx context.Context, args []string, env Env) int {
	return runSearch(ctx, args, env, "constants")
}

// runSearch finds a value by content. search and constants share this
// implementation; search also accepts --regex and is not limited to strings.
func runSearch(ctx context.Context, args []string, env Env, command string) int {
	f := newFlags(command, env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	kind := f.Kind()
	value := f.Value()
	minLen := f.MinLen()
	maxLen := f.MaxLen()
	sections := f.Sections()
	encoding := f.Encoding()
	caseSensitive := f.CaseSensitive()
	substring := f.Substring()
	regex := f.Regex()
	limit := f.Limit()
	maxRawBytes := f.MaxRawBytes()
	maxPreview := f.MaxPreview()
	endian := f.Endian()
	around := f.Around()
	withRefs := f.ConstantWithRefs()
	withXrefs := f.ConstantWithXrefs()
	debugFile := f.DebugFile()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail(command, env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail(command, env, *jsonOut, fmt.Errorf("%s requires exactly one input\nusage: reify %s <file> --value VALUE", command, command))
	}
	if strings.TrimSpace(*value) == "" {
		return usageFail(command, env, *jsonOut, fmt.Errorf("%s --value is empty; if the shell expanded a variable (for example \"$bunfs\"), quote or escape it", command))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail(command, env, *jsonOut, err)
	}
	limitValue := *limit
	if limitValue == 0 {
		limitValue = 200
	}
	if filters := f.Filter(); len(*filters) > 0 && limitValue == 200 {
		limitValue = -1
	}
	limitValue, offsetValue := f.listWindow(limitValue)
	report := service.Constants(ctx, positionals[0], service.Options{
		Timeout:                 duration,
		Format:                  *format,
		ConstantKind:            *kind,
		ConstantValue:           *value,
		ConstantMinLen:          *minLen,
		ConstantMaxLen:          *maxLen,
		ConstantSections:        *sections,
		ConstantEncoding:        *encoding,
		ConstantCaseInsensitive: !*caseSensitive,
		ConstantSubstring:       *substring,
		ConstantRegex:           *regex,
		ConstantLimit:           limitValue,
		ConstantOffset:          offsetValue,
		ConstantMaxRawBytes:     *maxRawBytes,
		ConstantMaxPreview:      *maxPreview,
		ConstantEndian:          *endian,
		ConstantAround:          *around,
		ConstantWithRefs:        *withRefs || *withXrefs,
		DebugFile:               *debugFile,
		Deterministic:           *deterministic,
	})
	report.Command = command
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderConstants(report, env.Stdout) })
}

func progressReporter(command string, env Env, enabled bool) func(service.Progress) {
	if !enabled {
		return nil
	}
	return func(p service.Progress) {
		seconds := float64(p.ElapsedMS) / 1000
		if p.Total > 0 {
			percent := float64(p.Done) * 100 / float64(p.Total)
			fmt.Fprintf(env.Stderr, "[%s] %s %d/%d (%.1f%%) functions=%d refs=%d elapsed=%.1fs\n",
				command, p.Phase, p.Done, p.Total, percent, p.Functions, p.Refs, seconds)
			return
		}
		fmt.Fprintf(env.Stderr, "[%s] %s functions=%d refs=%d elapsed=%.1fs\n", command, p.Phase, p.Functions, p.Refs, seconds)
	}
}

func runSymbols(ctx context.Context, args []string, env Env) int {
	f := newFlags("symbols", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	maxSymbols := f.MaxSymbols()
	f.defaultInt("max-symbols", -1)
	limit := f.Limit()
	symbolsOffset := f.SymbolsOffset()
	include := f.SymbolInclude()
	symbolKind := f.Kind()
	debugFile := f.DebugFile()
	debuglink := f.Debuglink()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("symbols", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("symbols", env, *jsonOut, fmt.Errorf("symbols requires exactly one input"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("symbols", env, *jsonOut, err)
	}
	pageLimit, _ := f.listWindow(*limit)
	effectiveMax := *maxSymbols
	if pageLimit >= 0 && (effectiveMax < 0 || pageLimit < effectiveMax) {
		effectiveMax = pageLimit
	}
	if effectiveMax == 0 {
		effectiveMax = 200
	}
	report := service.Detect(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, MaxSymbols: effectiveMax, SymbolsOffset: *symbolsOffset,
		SymbolInclude: *include, SymbolKind: *symbolKind, DebugFile: *debugFile, Debuglink: *debuglink,
		SkipFunctions: true, Deterministic: *deterministic,
	})
	report.Command = "symbols"
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderSymbols(report, env.Stdout) })
}

func runSource(ctx context.Context, args []string, env Env) int {
	return runLiftCommand(ctx, append([]string{"--mode", "source"}, args...), env, "source")
}

// runTrace traces one address or one pseudo-source line back to machine bytes.
func runTrace(ctx context.Context, args []string, env Env) int {
	f := newFlags("trace", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	function := f.Func()
	address := f.Address()
	line := f.set.Int("line", 0, "source line to trace back to machine instructions")
	store := f.Store()
	debugFile := f.DebugFile()
	detail := f.Detail()
	deterministic := f.Deterministic()
	// The line form reuses the `source` report cache, so it must carry the
	// same render options the source command passes.
	maxSymbols := f.MaxSymbols()
	f.defaultInt("max-symbols", -1)
	asmSyntax := f.AsmSyntax()
	strictBoundary := f.StrictBoundary()
	codeOnly := f.CodeOnly()
	fast := f.Fast()
	workers := f.Workers()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("trace", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("trace", env, *jsonOut, fmt.Errorf("trace requires exactly one input"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("trace", env, *jsonOut, err)
	}
	addressSet := strings.TrimSpace(*address) != ""
	functionSet := strings.TrimSpace(*function) != ""
	lineSet := *line > 0
	var report *schema.Report
	switch {
	case addressSet && (functionSet || lineSet):
		return usageFail("trace", env, *jsonOut, fmt.Errorf("--addr is mutually exclusive with --func and --line"))
	case addressSet:
		report = service.TraceAddress(ctx, positionals[0], service.Options{
			Timeout: duration, Format: *format, Address: *address,
			DebugFile: *debugFile, Deterministic: *deterministic,
		})
	case functionSet && lineSet:
		report = service.TraceLine(ctx, positionals[0], service.Options{
			Timeout: duration, Format: *format, MaxSymbols: *maxSymbols,
			Mode: "source", Func: *function, TraceLine: *line,
			AsmSyntax: *asmSyntax, StrictBoundary: *strictBoundary,
			CodeOnly: *codeOnly, Fast: *fast, Workers: *workers,
			DebugFile: *debugFile, ProjectStore: *store, Deterministic: *deterministic,
		})
	case functionSet || lineSet:
		return usageFail("trace", env, *jsonOut, fmt.Errorf("trace --func needs --line N and trace --line needs --func NAME|0xADDR"))
	default:
		return usageFail("trace", env, *jsonOut, fmt.Errorf("trace needs --addr 0xADDR or --func NAME --line N"))
	}
	report.Command = "trace"
	report = finish(report, *detail, "")
	return emit(report, *jsonOut, f, env, func() { renderTrace(report, env.Stdout) })
}

func runRelocs(ctx context.Context, args []string, env Env) int {
	f := newFlags("relocs", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	limit := f.Limit()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("relocs", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("relocs", env, *jsonOut, fmt.Errorf("relocs requires exactly one input"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("relocs", env, *jsonOut, err)
	}
	limitValue := *limit
	if limitValue == 0 {
		limitValue = 200
	}
	limitValue, offsetValue := f.listWindow(limitValue)
	report := service.Relocations(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, ListLimit: limitValue, ListOffset: offsetValue,
		Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderRelocations(report, env.Stdout) })
}

func runDynamic(ctx context.Context, args []string, env Env) int {
	f := newFlags("dynamic", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	limit := f.Limit()
	reachability := f.Reachability()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("dynamic", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("dynamic", env, *jsonOut, fmt.Errorf("dynamic requires exactly one input"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("dynamic", env, *jsonOut, err)
	}
	limitValue := *limit
	if limitValue == 0 {
		limitValue = 200
	}
	limitValue, offsetValue := f.listWindow(limitValue)
	report := service.Dynamic(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, ListLimit: limitValue, ListOffset: offsetValue,
		DynamicReachability: *reachability,
		Deterministic:       *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderDynamic(report, env.Stdout) })
}

// stringsValueFlag returns the removed by-value flag a caller typed, if any.
func stringsValueFlag(args []string) string {
	for _, arg := range args {
		name := arg
		if index := strings.IndexByte(name, '='); index >= 0 {
			name = name[:index]
		}
		switch name {
		case "--match", "--match-regex", "--exact":
			return name
		}
	}
	return ""
}

func runStrings(ctx context.Context, args []string, env Env) int {
	f := newFlags("strings", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	minLen := f.MinLen()
	sections := f.Sections()
	encoding := f.Encoding()
	addressRange := f.AddressRange()
	count := f.Count()
	usedBy := f.StringsUsedBy()
	withRefs := f.StringsWithRefs()
	withXrefs := f.StringsWithXrefs()
	debugFile := f.DebugFile()
	limit := f.Limit()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		// Parse first: --json may precede the rejected value flag, and the
		// rejection must still answer in the requested format.
		if name := stringsValueFlag(args); name != "" {
			return usageFail("strings", env, *jsonOut, fmt.Errorf("%s searches by value and moved to reify search\nusage: reify search <file> --value VALUE [--substring|--regex]", name))
		}
		return usageFail("strings", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("strings", env, *jsonOut, fmt.Errorf("strings requires exactly one input"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("strings", env, *jsonOut, err)
	}
	limitValue := *limit
	if limitValue == 0 {
		limitValue = 200
	}
	if filters := f.Filter(); len(*filters) > 0 && limitValue == 200 {
		limitValue = -1
	}
	limitValue, offsetValue := f.listWindow(limitValue)
	start, end, err := parseAddressRange(*addressRange)
	if err != nil {
		return usageFail("strings", env, *jsonOut, err)
	}
	report := service.Strings(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, StringsMinLen: *minLen, StringsSections: *sections,
		StringsEncoding: *encoding, StringsStart: start, StringsEnd: end,
		StringsCount: *count, StringsUsedBy: *usedBy, StringsWithRefs: *withRefs || *withXrefs,
		DebugFile: *debugFile,
		ListLimit: limitValue, ListOffset: offsetValue, Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	if *count && report.Count == 0 {
		code := emit(report, *jsonOut, f, env, func() { renderStrings(report, env.Stdout) })
		if code != ExitOK {
			return code
		}
		return 1
	}
	return emit(report, *jsonOut, f, env, func() { renderStrings(report, env.Stdout) })
}

func runDump(ctx context.Context, args []string, env Env) int {
	f := newFlags("dump", env.Stderr)
	f.File()
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	section := f.Section()
	address := f.Addr()
	size := f.Size()
	maxBytes := f.MaxBytes()
	clamp := f.Clamp()
	fileOffset := f.FileOffset()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("dump", env, *jsonOut, err)
	}
	path, err := f.Input(positionals)
	if err != nil {
		return usageFail("dump", env, *jsonOut, fmt.Errorf("%v\nusage: reify dump <file> [--file PATH] --section NAME | --addr 0xADDR --size N", err))
	}
	if strings.TrimSpace(*size) != "" && strings.TrimSpace(*address) == "" {
		if *section != "" {
			return usageFail("dump", env, *jsonOut, fmt.Errorf("--size cannot be combined with --section; the whole section is dumped"))
		}
		return usageFail("dump", env, *jsonOut, fmt.Errorf("--size requires --addr\nusage: reify dump <file> --addr 0xADDR --size N"))
	}
	if *section == "" && strings.TrimSpace(*address) == "" {
		return usageFail("dump", env, *jsonOut, fmt.Errorf("dump requires --section NAME or --addr 0xADDR\nusage: reify dump <file> [--file PATH] --section NAME | --addr 0xADDR --size N"))
	}
	if *jsonOut && strings.EqualFold(f.OutputFormat(), "text") {
		return usageFail("dump", env, *jsonOut, fmt.Errorf("--format text cannot be combined with --json; the text format is a hex listing, not a JSON envelope\nusage: reify dump <file> --addr 0xADDR --size N --format text"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("dump", env, *jsonOut, err)
	}
	var addressValue, sizeValue uint64
	if *address != "" {
		addressValue, err = strconv.ParseUint(*address, 0, 64)
		if err != nil {
			return usageFail("dump", env, *jsonOut, fmt.Errorf("invalid --addr %q", *address))
		}
	}
	if *size != "" {
		sizeValue, err = strconv.ParseUint(*size, 0, 64)
		if err != nil {
			return usageFail("dump", env, *jsonOut, fmt.Errorf("invalid --size %q", *size))
		}
	}
	if *fileOffset {
		if *section != "" {
			return usageFail("dump", env, *jsonOut, fmt.Errorf("--file-offset cannot be combined with --section; a section has an image address"))
		}
		report, err := dumpFileOffset(path, addressValue, sizeValue, *maxBytes)
		if err != nil {
			return usageFail("dump", env, *jsonOut, err)
		}
		report = finish(report, *detail, *save)
		return emit(report, *jsonOut, f, env, func() { renderDump(report, env.Stdout) })
	}
	report := service.Dump(ctx, path, service.Options{
		Timeout: duration, Format: *format, DumpSection: *section, DumpAddress: addressValue,
		DumpSize: sizeValue, DumpMaxBytes: *maxBytes, DumpClamp: *clamp, Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderDump(report, env.Stdout) })
}

// dumpFileOffset renders bytes at a raw file offset. It does not load the
// image: the caller asked for bytes the container may not map, such as a PE
// header or a section-name table.
func dumpFileOffset(path string, offset, size, maxBytes uint64) (*schema.Report, error) {
	started := time.Now()
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if size == 0 {
		size = 256
	}
	const defaultDumpFileMaxBytes uint64 = 1 << 20 // 1 MiB safety cap
	if maxBytes == 0 {
		maxBytes = defaultDumpFileMaxBytes
	}
	if size > maxBytes {
		return nil, fmt.Errorf("dump size %d exceeds maximum %d bytes", size, maxBytes)
	}
	fileSize := uint64(info.Size())
	if offset >= fileSize {
		return nil, fmt.Errorf("file offset 0x%x is past the end of %s (0x%x bytes)", offset, path, info.Size())
	}
	remaining := fileSize - offset
	if size > remaining {
		size = remaining
	}
	data := make([]byte, size)
	if _, err := file.ReadAt(data, int64(offset)); err != nil {
		return nil, err
	}
	report := schema.New("dump")
	report.Backend = schema.BackendYaklangReify
	if input, err := schema.DescribeInput(path); err == nil {
		report.Input = input
	}
	report.Format = "unknown"
	report.Dump = &schema.DumpResult{Address: offset, FileOffset: offset, Section: "<file>", Size: size}
	for index := 0; index < len(data); index += 16 {
		end := index + 16
		if end > len(data) {
			end = len(data)
		}
		row := data[index:end]
		var ascii strings.Builder
		for _, value := range row {
			if value >= 0x20 && value <= 0x7e {
				ascii.WriteByte(value)
			} else {
				ascii.WriteByte('.')
			}
		}
		report.Dump.Lines = append(report.Dump.Lines, schema.DumpLine{
			Address: offset + uint64(index), Hex: hex.EncodeToString(row), ASCII: ascii.String(),
		})
	}
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	return report, nil
}

func runImports(ctx context.Context, args []string, env Env) int {
	f := newFlags("imports", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	withPLT := f.WithPLT()
	limit := f.Limit()
	debugFile := f.DebugFile()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("imports", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("imports", env, *jsonOut, fmt.Errorf("imports requires exactly one input"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("imports", env, *jsonOut, err)
	}
	limitValue := *limit
	if limitValue == 0 {
		limitValue = 200
	}
	limitValue, offsetValue := f.listWindow(limitValue)
	report := service.Imports(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, ImportsWithPLT: *withPLT,
		ListLimit: limitValue, ListOffset: offsetValue, DebugFile: *debugFile,
		Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderImports(report, env.Stdout) })
}

func runDebuglink(ctx context.Context, args []string, env Env) int {
	f := newFlags("debuglink", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	verify := f.set.Bool("verify", false, "check that the debuglink target exists and its CRC32 matches")
	debugFile := f.DebugFile()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("debuglink", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("debuglink", env, *jsonOut, fmt.Errorf("debuglink requires exactly one input"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("debuglink", env, *jsonOut, err)
	}
	report := service.Debuglink(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, DebugFile: *debugFile,
		DebuglinkVerify: *verify, Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderDebuglink(report, env.Stdout) })
}

func runAddr2Line(ctx context.Context, args []string, env Env) int {
	f := newFlags("addr2line", env.Stderr)
	debugFile := f.DebugFile()
	inline := f.Inline()
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	address := f.Addr()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("addr2line", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("addr2line", env, *jsonOut, fmt.Errorf("addr2line requires exactly one input"))
	}
	if *address == "" {
		return usageFail("addr2line", env, *jsonOut, fmt.Errorf("addr2line requires --addr"))
	}
	addressValue, err := strconv.ParseUint(*address, 0, 64)
	if err != nil {
		return usageFail("addr2line", env, *jsonOut, fmt.Errorf("invalid --addr %q", *address))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("addr2line", env, *jsonOut, err)
	}
	report := service.Addr2Line(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, LineAddress: addressValue,
		DebugFile: *debugFile, Inline: *inline, Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderLine(report, env.Stdout) })
}

func writeDataFiles(report *schema.Report, savePath string) error {
	if len(report.DataFiles) == 0 {
		return nil
	}
	dir := savePath + ".data"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create data directory %s: %w", dir, err)
	}
	for index := range report.DataFiles {
		file := &report.DataFiles[index]
		path := filepath.Join(dir, file.Name+".bin")
		if err := os.WriteFile(path, file.Bytes, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
		file.Path = path
		report.AddDiagnostic("info", "data_file", fmt.Sprintf("%s base=0x%x size=0x%x section=%s path=%s", file.Name, file.Base, file.Size, file.Section, path))
	}
	return nil
}

func parseAddresses(raw string) ([]uint64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("--address is required")
	}
	parts := strings.Split(raw, ",")
	result := make([]uint64, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		value, err := strconv.ParseUint(part, 0, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid address %q: use a decimal or 0x-prefixed value", part)
		}
		result = append(result, value)
	}
	return result, nil
}

func parseAddressInputs(primary, extra, file string) ([]uint64, error) {
	raw := make([]string, 0)
	for _, field := range []string{primary, extra} {
		for _, part := range strings.Split(field, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if strings.HasPrefix(part, "@") {
				data, err := os.ReadFile(strings.TrimPrefix(part, "@"))
				if err != nil {
					return nil, fmt.Errorf("read address file %q: %w", part, err)
				}
				raw = append(raw, addressLines(string(data))...)
				continue
			}
			raw = append(raw, part)
		}
	}
	if strings.TrimSpace(file) != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("read --addrs-file %q: %w", file, err)
		}
		raw = append(raw, addressLines(string(data))...)
	}
	if len(raw) == 0 {
		return nil, nil
	}
	result := make([]uint64, 0, len(raw))
	for _, part := range raw {
		value, err := strconv.ParseUint(part, 0, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid address %q: use a decimal or 0x-prefixed value", part)
		}
		result = append(result, value)
	}
	return result, nil
}

func addressLines(raw string) []string {
	result := make([]string, 0)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if index := strings.IndexAny(line, "#; \t"); index >= 0 {
			line = strings.TrimSpace(line[:index])
		}
		if line != "" {
			result = append(result, line)
		}
	}
	return result
}

func runJava(ctx context.Context, args []string, env Env) int {
	f := newFlags("java", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("5m")
	class := f.Class()
	source := f.Source()
	maxClasses := f.MaxClasses()
	jdkVersion := f.JDKVersion()
	verbose := f.Verbose()
	offset := f.Offset()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("java", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("java", env, *jsonOut, fmt.Errorf("java requires exactly one input\nusage: reify java <file.jar|file.class|dir>"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("java", env, *jsonOut, err)
	}
	report := service.Java(ctx, positionals[0], service.Options{
		Timeout:       duration,
		Class:         *class,
		Source:        *source,
		MaxClasses:    *maxClasses,
		JDKVersion:    *jdkVersion,
		Offset:        *offset,
		Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderJava(report, env.Stdout, *verbose) })
}

func runMCP(ctx context.Context, args []string, env Env) int {
	f := newFlags("mcp", env.Stderr)
	positionals, err := f.parse(args)
	if err != nil {
		fmt.Fprintf(env.Stderr, "reify: %v\n", err)
		return ExitUsage
	}
	if len(positionals) != 0 {
		fmt.Fprintln(env.Stderr, "reify: mcp takes no positional arguments")
		return ExitUsage
	}
	server := mcp.NewServer(env.Stdin, env.Stdout, env.Stderr)
	if err := server.Serve(ctx); err != nil && err != io.EOF {
		fmt.Fprintf(env.Stderr, "reify: mcp: %v\n", err)
		return ExitBackend
	}
	return ExitOK
}

func parseTimeout(raw string) (time.Duration, error) {
	duration, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid --timeout %q: %w", raw, err)
	}
	if duration <= 0 {
		return 0, fmt.Errorf("--timeout must be positive")
	}
	return duration, nil
}

func finish(report *schema.Report, detail, savePath string) *schema.Report {
	if savePath != "" {
		file, err := os.Create(savePath)
		if err != nil {
			report.Fail(schema.CodeInternal, fmt.Sprintf("write %s: %v", savePath, err))
			return report
		}
		saved := *report
		saved.Detail = "full"
		encodeErr := writeJSON(file, &saved)
		closeErr := file.Close()
		if encodeErr != nil {
			report.Fail(schema.CodeInternal, fmt.Sprintf("write %s: %v", savePath, encodeErr))
			return report
		}
		if closeErr != nil {
			report.Fail(schema.CodeInternal, fmt.Sprintf("write %s: %v", savePath, closeErr))
			return report
		}
		report.AddDiagnostic("info", "saved", "full report written to "+savePath)
	}
	return service.ApplyDetail(report, detail)
}

func validOutputFormat(_ string, format string) bool {
	switch format {
	case "", "json", "table", "tsv", "text":
		return true
	default:
		return false
	}
}

func writeJQLines(w io.Writer, value any) error {
	if array, ok := value.([]any); ok {
		for _, item := range array {
			if err := writeJQLine(w, item); err != nil {
				return err
			}
		}
		return nil
	}
	return writeJQLine(w, value)
}

func writeJQLine(w io.Writer, value any) error {
	switch typed := value.(type) {
	case string:
		_, err := fmt.Fprintln(w, typed)
		return err
	case json.Number:
		_, err := fmt.Fprintln(w, typed.String())
		return err
	case bool:
		_, err := fmt.Fprintln(w, typed)
		return err
	case nil:
		_, err := fmt.Fprintln(w, "null")
		return err
	default:
		encoder := json.NewEncoder(w)
		encoder.SetEscapeHTML(false)
		return encoder.Encode(value)
	}
}

func exitForReport(report *schema.Report) int {
	if report != nil && report.Error != nil {
		return exitFor(report.Error.Code)
	}
	return ExitOK
}

func usageFail(command string, env Env, jsonOut bool, err error) int {
	if !jsonOut {
		// A text caller gets one line. The machine envelope is for --json.
		fmt.Fprintf(env.Stderr, "reify: usage_error: %v\n", err)
		return ExitUsage
	}
	report := schema.New(command)
	report.Backend = backendFor(command)
	report.Fail(schema.CodeUsage, err.Error())
	return emit(report, true, nil, env, nil)
}

func backendFor(command string) string {
	if command == "java" {
		return schema.BackendJavaJive
	}
	return schema.BackendYaklangReify
}

func emit(report *schema.Report, jsonOut bool, f *flags, env Env, render func()) int {
	var options *outputOptions
	if f != nil {
		options = f.OutputOptions()
	}
	format := "json"
	primary := ""
	var fields []string
	if options != nil {
		if options.Format != "" {
			format = options.Format
		}
		primary = options.Primary
		fields = options.Fields
	}
	if f != nil && report != nil && report.OK && !validOutputFormat(report.Command, format) {
		fmt.Fprintf(env.Stderr, "reify: usage_error: unsupported --format %q for %s (want json, table, tsv or text)\n", format, report.Command)
		return ExitUsage
	}
	// Fast path 1: plain text rendering without output transformations skips
	// building a map[string]any DOM and double-marshaling the entire report.
	if !jsonOut && format == "text" && report != nil && report.OK && render != nil &&
		(options == nil || (!options.Summary && !options.JQLines && options.JQ == "" && len(options.Fields) == 0 && len(options.Filters) == 0)) {
		render()
		return ExitOK
	}
	// Fast path 2: untransformed JSON output writes the typed schema.Report
	// directly, avoiding schema.OutputValue's full map[string]any DOM decode
	// and triple marshal on large 70k-method .NET / mega-binary reports.
	if report != nil && (jsonOut || format == "json") && canDirectJSONReport(report, options) {
		if err := writeDirectJSONReport(env.Stdout, report, options); err != nil {
			fmt.Fprintf(env.Stderr, "reify: encode json: %v\n", err)
			return ExitInternal
		}
		if report.Error != nil {
			if strings.HasPrefix(report.Error.Message, report.Error.Code+":") {
				fmt.Fprintf(env.Stderr, "reify: %s\n", report.Error.Message)
			} else {
				fmt.Fprintf(env.Stderr, "reify: %s: %s\n", report.Error.Code, report.Error.Message)
			}
			return exitFor(report.Error.Code)
		}
		return ExitOK
	}
	jqCtx := env.ctx
	if jqCtx == nil {
		jqCtx = context.Background()
	}
	if f != nil && f.set != nil {
		if def := f.set.Lookup("timeout"); def != nil {
			if dur, parseErr := time.ParseDuration(strings.TrimSpace(def.Value.String())); parseErr == nil && dur > 0 {
				var cancel context.CancelFunc
				jqCtx, cancel = context.WithTimeout(jqCtx, dur)
				defer cancel()
			}
		}
	}
	value, err := transformReportContext(jqCtx, report, options)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			fmt.Fprintf(env.Stderr, "reify: timeout: %v\n", err)
			return ExitTimeout
		}
		fmt.Fprintf(env.Stderr, "reify: usage_error: %v\n", err)
		fmt.Fprintln(env.Stderr, `examples: --jq '.sections[] | .name' | --jq 'map(select(.size > 4096))' | --jq '[.[] | {addr, kind}]'`)
		return ExitUsage
	}
	schema.MeasureOutput(value, report, options != nil && options.Summary)
	if options != nil && options.JQLines {
		if err := writeJQLines(env.Stdout, value); err != nil {
			fmt.Fprintf(env.Stderr, "reify: encode json lines: %v\n", err)
			return ExitInternal
		}
		return exitForReport(report)
	}
	switch {
	case jsonOut:
		if err := writeAnyJSON(env.Stdout, value, true); err != nil {
			fmt.Fprintf(env.Stderr, "reify: encode json: %v\n", err)
			return ExitInternal
		}
	case format == "text" && options != nil && options.Summary && options.JQ == "" && len(options.Fields) == 0 && len(options.Filters) == 0:
		if _, ok := primaryArrayFor(value, primary); ok || !report.OK || render == nil {
			if err := writeSummaryText(env.Stdout, value, primary); err != nil {
				fmt.Fprintf(env.Stderr, "reify: encode text: %v\n", err)
				return ExitInternal
			}
		} else {
			// A report without a primary list (entry, verify, table) keeps its
			// readable renderer and still shows the counters.
			render()
			writeSummaryStats(env.Stdout, value)
		}
	case format == "text" && report.OK && render != nil && (options == nil || (options.JQ == "" && len(options.Fields) == 0 && len(options.Filters) == 0)):
		render()
	case format == "table" || format == "tsv" || format == "text":
		if err := writeTransformed(env.Stdout, value, format, primary, fields); err != nil {
			fmt.Fprintf(env.Stderr, "reify: encode %s: %v\n", format, err)
			return ExitInternal
		}
	case format == "json":
		if err := writeTransformed(env.Stdout, value, "json", primary, fields); err != nil {
			fmt.Fprintf(env.Stderr, "reify: encode json: %v\n", err)
			return ExitInternal
		}
	case report.OK && render != nil:
		render()
	}
	if report.Error != nil {
		if strings.HasPrefix(report.Error.Message, report.Error.Code+":") {
			fmt.Fprintf(env.Stderr, "reify: %s\n", report.Error.Message)
		} else {
			fmt.Fprintf(env.Stderr, "reify: %s: %s\n", report.Error.Code, report.Error.Message)
		}
		return exitFor(report.Error.Code)
	}
	return ExitOK
}

func writeAnyJSON(w io.Writer, value any, indent bool) error {
	bw := bufio.NewWriterSize(w, 256<<10)
	encoder := json.NewEncoder(bw)
	encoder.SetEscapeHTML(false)
	if indent {
		encoder.SetIndent("", "  ")
	}
	if err := encoder.Encode(value); err != nil {
		return err
	}
	return bw.Flush()
}

func exitFor(code string) int {
	switch code {
	case schema.CodeUsage, schema.CodeAddrUnmapped, schema.CodeAddrOutOfRange:
		return ExitUsage
	case schema.CodeInputNotFound:
		return ExitNotFound
	case schema.CodeUnsupportedInput, schema.CodeSourceMapUnavailable:
		return ExitUnsupported
	case schema.CodeTimeout:
		return ExitTimeout
	case schema.CodeBackendFailed, schema.CodeClassNotFound:
		return ExitBackend
	default:
		return ExitInternal
	}
}

func writeJSON(w io.Writer, report *schema.Report) error {
	bw := bufio.NewWriterSize(w, 256<<10)
	encoder := json.NewEncoder(bw)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(report); err != nil {
		return err
	}
	return bw.Flush()
}

type jsonCountingWriter struct {
	n int
}

func (c *jsonCountingWriter) Write(p []byte) (int, error) {
	c.n += len(p)
	return len(p), nil
}

// shouldWarnInlineData reports whether inline __reify_data_ initializers are
// large enough (> 2 MiB raw payload or > 25% of a > 2 MiB C file) that
// suggesting --data external is genuinely helpful.
func shouldWarnInlineData(source string) bool {
	if len(source) <= 2<<20 {
		return false
	}
	const marker = "static uint8_t __reify_data_"
	payloadBytes := 0
	textBytes := 0
	pos := 0
	for {
		idx := strings.Index(source[pos:], marker)
		if idx < 0 {
			break
		}
		start := pos + idx
		lineEnd := strings.IndexByte(source[start:], '\n')
		if lineEnd < 0 {
			break
		}
		header := source[start : start+lineEnd]
		pos = start + lineEnd + 1
		if !strings.Contains(header, "= {") {
			continue
		}
		if lb := strings.IndexByte(header, '['); lb >= 0 {
			if rb := strings.IndexByte(header[lb+1:], ']'); rb > 0 {
				if n, err := strconv.Atoi(header[lb+1 : lb+1+rb]); err == nil && n > 0 {
					payloadBytes += n
				}
			}
		}
		if closeIdx := strings.Index(source[pos:], "};\n"); closeIdx >= 0 {
			textBytes += (pos + closeIdx + 3) - start
			pos = pos + closeIdx + 3
		}
	}
	return payloadBytes > 2<<20 || textBytes*4 > len(source)
}

// canDirectJSONReport reports whether an untransformed detect report can be
// serialized straight from *schema.Report without the map[string]any DOM
// decode/re-encode (saving GiBs on mega-binaries and 70k-method assemblies)
// while preserving exact parity with schema.OutputValue + schema.MeasureOutput.
func canDirectJSONReport(report *schema.Report, options *outputOptions) bool {
	if report == nil || !report.OK {
		return false
	}
	if options == nil {
		return false
	}
	if options.Primary != "detect" || options.Offset > 0 {
		return false
	}
	if options.Limit > 0 {
		if report.Stats == nil || report.Stats.Returned != len(report.Symbols) || report.Stats.Limit != options.Limit {
			return false
		}
	}
	if options.JQ != "" || options.JQLines || len(options.Filters) > 0 || len(options.Fields) > 0 ||
		options.Sort != "" || options.Hex || options.Summary {
		return false
	}
	return true
}

func writeDirectJSONReport(w io.Writer, report *schema.Report, options *outputOptions) error {
	// Shallow copy so we never mutate a caller's report slice or stats pointer.
	cloned := *report
	if report.Stats != nil {
		st := *report.Stats
		cloned.Stats = &st
	}
	if options != nil && options.Primary == "detect" && len(cloned.Symbols) > 0 {
		limit := options.Limit
		if limit == 0 {
			limit = 200
		}
		available := len(cloned.Symbols)
		alreadyPaged := cloned.Stats != nil && cloned.Stats.Returned == available && cloned.Stats.Limit == limit
		if !alreadyPaged && limit > 0 && available > limit {
			cloned.Symbols = cloned.Symbols[:limit]
			if cloned.Stats == nil {
				cloned.Stats = &schema.Stats{}
			}
			total := available
			if cloned.Stats.SymbolsTotal > total {
				total = cloned.Stats.SymbolsTotal
			}
			cloned.Stats.Limit = limit
			cloned.Stats.Returned = len(cloned.Symbols)
			cloned.Stats.Total = total
			cloned.Stats.SymbolsTotal = total
			if total > len(cloned.Symbols) {
				cloned.MarkTruncated("symbols")
				cloned.Stats.TruncatedSymbols = total - len(cloned.Symbols)
			}
		}
	}
	if cloned.Stats != nil {
		// Measure compact JSON byte length matching schema.MeasureOutput's
		// json.Marshal(object) (which uses default HTML escaping).
		var counter jsonCountingWriter
		enc := json.NewEncoder(&counter)
		if err := enc.Encode(&cloned); err == nil && counter.n > 0 {
			// json.Encoder.Encode appends a single trailing '\n'.
			cloned.Stats.OutputBytes = int64(counter.n - 1)
		}
		clipped := len(cloned.Truncated) > 0 || cloned.Stats.Returned < cloned.Stats.Total
		cloned.Stats.Clipped = clipped
	}
	return writeJSON(w, &cloned)
}

func runEntry(ctx context.Context, args []string, env Env) int {
	f := newFlags("entry", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	maxSymbols := f.MaxSymbols()
	debugFile := f.DebugFile()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("entry", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("entry", env, *jsonOut, fmt.Errorf("entry requires exactly one input"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("entry", env, *jsonOut, err)
	}
	report := service.Entry(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, MaxSymbols: *maxSymbols,
		DebugFile: *debugFile, Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderEntry(report, env.Stdout) })
}

func runCalls(ctx context.Context, args []string, env Env) int {
	f := newFlags("calls", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("120s")
	format := f.Loader()
	f.defaultInt("limit", -1)
	f.Sites()
	function := f.Func()
	address := f.Addr()
	direction := f.CallDirection()
	depth := f.CallDepth()
	all := f.CallAll()
	reverse := f.Reverse()
	debugFile := f.DebugFile()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("calls", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("calls", env, *jsonOut, fmt.Errorf("calls requires exactly one input"))
	}
	if *depth < 0 {
		return usageFail("calls", env, *jsonOut, fmt.Errorf("calls: --depth must not be negative"))
	}
	if *all && (*function != "" || *address != "") {
		return usageFail("calls", env, *jsonOut, fmt.Errorf("calls accepts --all or a focus, not both"))
	}
	if !*all && *function == "" && *address == "" {
		return usageFail("calls", env, *jsonOut, fmt.Errorf("calls requires --func, --addr or --all"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("calls", env, *jsonOut, err)
	}
	report := service.Calls(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, Func: *function, Address: *address,
		CallDirection: *direction, CallDepth: *depth, DebugFile: *debugFile,
		CallAll: *all, CallReverse: *reverse,
		Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderCalls(report, env.Stdout) })
}

func runVerify(ctx context.Context, args []string, env Env) int {
	f := newFlags("verify", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	address := f.Addr()
	debugFile := f.DebugFile()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("verify", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("verify", env, *jsonOut, fmt.Errorf("verify requires exactly one input"))
	}
	if *address == "" {
		return usageFail("verify", env, *jsonOut, fmt.Errorf("verify requires --addr"))
	}
	value, err := strconv.ParseUint(*address, 0, 64)
	if err != nil {
		return usageFail("verify", env, *jsonOut, fmt.Errorf("invalid --addr %q", *address))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("verify", env, *jsonOut, err)
	}
	report := service.Verify(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, LineAddress: value, DebugFile: *debugFile,
		Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderVerify(report, env.Stdout) })
}

func runTable(ctx context.Context, args []string, env Env) int {
	f := newFlags("table", env.Stderr)
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Loader()
	address := f.Addr()
	atAlias := f.AddrAlias()
	stride := f.Stride()
	count := f.TableCount()
	fields := f.TableFields()
	resolve := f.ResolveRelocations()
	derefString := f.DerefString()
	allowZeroRows := f.AllowZeroRows()
	debugFile := f.DebugFile()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("table", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("table", env, *jsonOut, fmt.Errorf("table requires exactly one input"))
	}
	if f.IsSet("count") && !f.IsSet("limit") {
		// --count states how many rows the caller wants. The generic list cap
		// would otherwise stop at 200 and contradict it.
		f.defaultInt("limit", -1)
	}
	if strings.TrimSpace(*address) == "" {
		*address = strings.TrimSpace(*atAlias)
	}
	if *address == "" {
		return usageFail("table", env, *jsonOut, fmt.Errorf("table requires --addr or --at"))
	}
	value, err := strconv.ParseUint(*address, 0, 64)
	if err != nil {
		return usageFail("table", env, *jsonOut, fmt.Errorf("invalid --addr %q", *address))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("table", env, *jsonOut, err)
	}
	report := service.Table(ctx, positionals[0], service.Options{
		Timeout: duration, Format: *format, TableAddress: value, TableStride: *stride,
		TableCount: *count, TableFields: *fields, TableResolveRelocations: *resolve,
		TableDerefString: *derefString, TableAllowZeroRows: *allowZeroRows, DebugFile: *debugFile, Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, f, env, func() { renderTable(report, env.Stdout) })
}
