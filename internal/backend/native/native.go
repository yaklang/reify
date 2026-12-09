// Package native adapts github.com/yaklang/yaklang/common/yak/reify to the
// reify schema. It adds no parsing or recovery of its own: every byte-level and
// layout decision stays in the yaklang package.
package native

import (
	"context"
	"errors"
	"fmt"
	"github.com/yaklang/yaklang/common/yak/reify"
	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/core/asm2lowir"
	"github.com/yaklang/yaklang/common/yak/reify/core/lowirtext"
	"github.com/yaklang/yaklang/common/yak/reify/core/ssa2source/csource"
	"github.com/yaklang/yaklang/common/yak/reify/core/structrecover"
	"github.com/yaklang/yaklang/common/yak/reify/core/symbol"
	corexref "github.com/yaklang/yaklang/common/yak/reify/core/xref"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yaklang/reify/schema"
)

// Options controls one native call.
type Options struct {
	// Format forces a loader, as in the yaklang CLI. Empty means magic.
	Format string
	// MaxSymbols caps the symbol list copied into the report. 0 keeps the
	// default of 500; -1 removes the cap.
	MaxSymbols int
	// SymbolsOffset skips the first N symbols before applying MaxSymbols.
	SymbolsOffset int
	// FunctionLimit caps the functions list. 0 keeps the default of 500; -1
	// removes the cap. FunctionOffset skips the first N entries.
	FunctionLimit  int
	FunctionOffset int
	// FuncFilter keeps only functions whose name or address contains the text.
	FuncFilter string
	// IncludeCallTargets adds the full boundary name map to disasm reports so
	// text renderers can name internal call targets.
	IncludeCallTargets bool
	// Targets are image addresses for xref.
	Targets []uint64
	// MaxRefs caps an xref scan. 0 keeps the backend default.
	MaxRefs int
	// StrictBoundary disables extension of a heuristic function boundary.
	StrictBoundary bool
	// MinFields is the smallest recovered aggregate. 0 keeps the backend
	// default of 2.
	MinFields int
	// Function, Address and Size select one lift region.
	Function string
	Address  string
	Size     string
	// Section selects one named executable section.
	Section string
	// Callers, Callees and ClassScope widen a function lift.
	Callers         bool
	Callees         bool
	ClassScope      bool
	ClassScopeLimit int
	// Fast and Workers control the streaming lift.
	Fast    bool
	Workers int
	// ExternalData moves data sections out of a source render.
	ExternalData bool
	// ExtractAddress, ExtractKind and the size fields select one typed data read.
	ExtractAddress    uint64
	ExtractAddresses  []uint64
	ExtractContext    int
	ExtractSection    string
	ExtractFileOffset bool
	ExtractKind       string
	ExtractSize       uint64
	ExtractMaxBytes   uint64
	ExtractEndian     string
	// AsmSyntax is intel or att.
	AsmSyntax string
	// Annotate selects which structured assembly targets are resolved:
	// calls, imports, strings (comma-separated).
	Annotate string
	// Constant search fields.
	ConstantKind            string
	ConstantValue           string
	ConstantMinLen          uint64
	ConstantMaxLen          uint64
	ConstantSections        []string
	ConstantEncoding        string
	ConstantCaseInsensitive bool
	ConstantSubstring       bool
	ConstantLimit           int
	ConstantOffset          int
	ConstantMaxRawBytes     uint64
	ConstantMaxPreview      uint64
	ConstantEndian          string
	ConstantAround          int
	// Xref extra sources.
	SkipInstructions    bool
	IncludeRelocations  bool
	IncludeDataPointers bool
	IncludeGOT          bool
	// Progress receives throttled xref progress ticks.
	Progress func(corexref.Progress)
	// Generic list paging for commands without a dedicated list limit.
	ListLimit  int
	ListOffset int
	// String pool controls.
	StringsMinLen   uint64
	StringsEncoding string
	StringsSections []string
	StringsLimit    int
	StringsOffset   int
	// Dump controls.
	DumpSection  string
	DumpAddress  uint64
	DumpSize     uint64
	DumpMaxBytes uint64
	// LineAddress selects addr2line.
	LineAddress uint64
}

func (o Options) maxSymbols() int {
	if o.MaxSymbols == 0 {
		return 500
	}
	return o.MaxSymbols
}

func (o Options) functionLimit() int {
	// 0 means no cap for the function table; the CLI supplies its own default.
	return o.FunctionLimit
}

func liftOptions(o Options) []reify.Option {
	options := []reify.Option{reify.WithRelatedOnly()}
	if o.Format != "" {
		options = append(options, reify.WithFormat(o.Format))
	}
	if o.Function != "" {
		options = append(options, reify.WithFunction(o.Function))
	}
	if o.Address != "" {
		options = append(options, reify.WithAddress(o.Address, o.Size))
	}
	if o.Section != "" {
		options = append(options, reify.WithSection(o.Section))
	}
	if o.Callers {
		options = append(options, reify.WithCallers(true))
	}
	if o.Callees {
		options = append(options, reify.WithCallees(true))
	}
	if o.ClassScope {
		options = append(options, reify.WithClassScope(true))
		if o.ClassScopeLimit > 0 {
			options = append(options, reify.WithClassScopeLimit(o.ClassScopeLimit))
		}
	}
	if o.Fast {
		options = append(options, reify.WithFast())
	}
	if o.Workers > 0 {
		options = append(options, reify.WithWorkers(o.Workers))
	}
	if o.ExternalData {
		options = append(options, reify.WithExternalData())
	}
	if o.StrictBoundary {
		options = append(options, reify.WithStrictBoundary())
	}
	return options
}

// Detect loads the image metadata and fills the shared envelope.
func Detect(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("detect")
	report.Backend = schema.BackendYaklangReify

	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, err
	}
	defer artifact.Close()

	fillArtifact(report, artifact, o)
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	return report, nil
}

// Structs calls the yaklang backend to lift the whole program to SSA and
// recover aggregate layouts. The argument mapping mirrors the yaklang CLI's
// lift struct section, because that glue lives in package main and cannot be
// imported.
func Structs(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("structs")
	report.Backend = schema.BackendYaklangReify

	options := append(liftOptions(o),
		reify.WithMode(reify.ModeSSAIR),
		reify.WithSkipText(),
		reify.WithProgramName("reify-structs"),
	)
	// The backend recovery reads the whole program; a function-only lift would
	// drop the cross-function evidence.
	options = append(options, reify.WithCallees(false))
	result, err := reify.Lift(ctx, path, options...)
	if err != nil {
		return report, err
	}
	defer result.Close()
	liftDone := time.Now()

	fillArtifact(report, result.Artifact, o)
	if o.IncludeCallTargets {
		fillCallTargets(report, result.Artifact)
	}
	fillFunctionsFromIR(report, result.IR)
	for _, related := range result.Related {
		report.RelatedFunctions = append(report.RelatedFunctions, schema.RelatedFunction{
			Address: related.Address, Name: related.Name, Relation: related.Relation,
		})
	}
	if result.Program == nil {
		return report, fmt.Errorf("struct recovery needs an SSA program")
	}

	layouts, stack, err := recoverLayouts(ctx, result, o.MinFields)
	if err != nil {
		return report, err
	}
	report.Structs = layouts
	report.Stack = stack
	report.Stats.StructsTotal = len(layouts)
	report.Stats.LowIRFunctions = result.Functions
	report.Stats.LowIRBlocks = result.Blocks
	report.Stats.LowIRValues = result.Values
	report.Stats.Instructions = result.Instructions
	report.Stats.LiftMS = liftDone.Sub(started).Milliseconds()
	report.Stats.RecoverMS = time.Since(liftDone).Milliseconds()
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()

	if len(layouts) == 0 {
		report.AddDiagnostic("info", "no_structs", "no aggregate reached the field threshold; the binary may be stripped or use indirect access only")
	}
	return report, nil
}

// Lift renders one representation layer. mode is one of asm, lowir, ssair,
// source, all.
func Lift(ctx context.Context, path, mode string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("lift")
	report.Backend = schema.BackendYaklangReify

	parsed, err := reify.ParseMode(mode)
	if err != nil {
		return report, err
	}
	options := append(liftOptions(o), reify.WithMode(parsed))
	if o.AsmSyntax != "" {
		syntax, err := reify.ParseAsmSyntax(o.AsmSyntax)
		if err != nil {
			return report, err
		}
		options = append(options, reify.WithAsmSyntax(syntax))
	}
	result, err := reify.Lift(ctx, path, options...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer result.Close()

	fillArtifact(report, result.Artifact, o)
	if o.IncludeCallTargets {
		fillCallTargets(report, result.Artifact)
	}
	fillFunctionsFromIR(report, result.IR)
	for _, related := range result.Related {
		report.RelatedFunctions = append(report.RelatedFunctions, schema.RelatedFunction{
			Address: related.Address, Name: related.Name, Relation: related.Relation,
		})
	}
	report.Disassembly = result.Assembly
	report.SSAIR = result.SSAIR
	report.Source = result.Source
	if result.IR != nil && (parsed == reify.ModeLowIR || parsed == reify.ModeAll) {
		report.LowIR = lowirtext.Format(result.IR)
	}
	report.Stats.Instructions = result.Instructions
	report.Stats.LowIRFunctions = result.Functions
	report.Stats.LowIRBlocks = result.Blocks
	report.Stats.LowIRValues = result.Values
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	addCoreDiagnostics(report, result.Diagnostics)
	fillIncomplete(report, result.Incomplete)
	fillDataFiles(report, result.Data)
	return report, nil
}

// Disasm renders assembly for a region or function.
func Disasm(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("disasm")
	report.Backend = schema.BackendYaklangReify

	options := append(liftOptions(o), reify.WithMode(reify.ModeASM))
	if o.AsmSyntax != "" {
		syntax, err := reify.ParseAsmSyntax(o.AsmSyntax)
		if err != nil {
			return report, err
		}
		options = append(options, reify.WithAsmSyntax(syntax))
	}
	result, err := reify.Lift(ctx, path, options...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer result.Close()

	fillArtifact(report, result.Artifact, o)
	if o.IncludeCallTargets {
		fillCallTargets(report, result.Artifact)
	}
	report.Disassembly = result.Assembly
	report.Stats.Instructions = result.Instructions
	fillInstructions(report, result.Artifact, result.Assembly, o.Annotate)
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	addCoreDiagnostics(report, result.Diagnostics)
	fillIncomplete(report, result.Incomplete)
	return report, nil
}

func fillCallTargets(report *schema.Report, artifact *core.Artifact) {
	if artifact == nil {
		return
	}
	boundaries, _, err := asm2lowir.Discover(artifact, asm2lowir.WithAll())
	if err != nil {
		return
	}
	targets := make(map[string]string, len(boundaries))
	for _, boundary := range boundaries {
		name := boundary.Name
		if name == "" {
			name = fmt.Sprintf("sub_0x%x", boundary.Address)
		}
		targets[fmt.Sprintf("0x%x", boundary.Address)] = name
	}
	report.CallTargets = targets
}

// Relocations lists loader relocations.
func Relocations(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("relocs")
	report.Backend = schema.BackendYaklangReify
	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)
	relocations := reify.RelocationsFromArtifact(artifact)
	total := len(relocations)
	offset := o.ListOffset
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	page := relocations[offset:]
	if o.ListLimit > 0 && len(page) > o.ListLimit {
		page = page[:o.ListLimit]
	}
	for _, relocation := range page {
		report.Relocations = append(report.Relocations, schema.Relocation{
			Address: relocation.Address, FileOffset: relocation.FileOffset, Type: relocation.Type,
			Symbol: relocation.Symbol, Value: relocation.Value, Section: relocation.Section,
		})
	}
	report.Stats.RelocationsTotal = total
	report.Stats.Returned = len(page)
	report.Stats.Limit = o.ListLimit
	if len(page) < total {
		report.MarkTruncated("relocations")
	}
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	return report, nil
}

// Dynamic lists dynamic dependencies and symbols.
func Dynamic(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("dynamic")
	report.Backend = schema.BackendYaklangReify
	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)
	info := reify.DynamicFromArtifact(artifact)
	report.Dynamic = &schema.DynamicInfo{Libraries: info.Libraries}
	for _, item := range info.Symbols {
		report.Dynamic.Symbols = append(report.Dynamic.Symbols, schemaSymbol(item))
	}
	report.Stats.DynamicSymbols = len(report.Dynamic.Symbols)
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	return report, nil
}

// Strings extracts printable runs.
func Strings(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("strings")
	report.Backend = schema.BackendYaklangReify
	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)
	all := reify.StringsFromArtifact(artifact, reify.StringOptions{
		MinLen: o.StringsMinLen, Sections: o.StringsSections, Encoding: o.StringsEncoding,
	})
	total := len(all)
	offset := o.StringsOffset
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	page := all[offset:]
	if o.StringsLimit > 0 && len(page) > o.StringsLimit {
		page = page[:o.StringsLimit]
	}
	for _, item := range page {
		report.Strings = append(report.Strings, schema.StringRecord{
			Address: item.Address, FileOffset: item.FileOffset, Section: item.Section,
			SectionOffset: sectionOffset(artifact, item.Address),
			Length:        item.Length, Encoding: item.Encoding, Value: item.Value,
			Source: "byte_scan", Confidence: "exact",
		})
	}
	report.Stats.StringsTotal = total
	report.Stats.Returned = len(page)
	report.Stats.Limit = o.StringsLimit
	if len(page) < total {
		report.MarkTruncated("strings")
	}
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	return report, nil
}

// Dump renders one section or address range as hex and ASCII.
func Dump(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("dump")
	report.Backend = schema.BackendYaklangReify
	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)
	result, err := reify.DumpFromArtifact(artifact, reify.DumpOptions{
		Section: o.DumpSection, Address: o.DumpAddress, Size: o.DumpSize, MaxBytes: o.DumpMaxBytes,
	})
	if err != nil {
		return report, mapBackendError(err)
	}
	report.Dump = &schema.DumpResult{Address: result.Address, FileOffset: result.FileOffset, Section: result.Section, Size: result.Size}
	for _, line := range result.Lines {
		report.Dump.Lines = append(report.Dump.Lines, schema.DumpLine{Address: line.Address, Hex: line.Hex, ASCII: line.ASCII})
	}
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	return report, nil
}

// Addr2Line maps one address through DWARF line tables.
func Addr2Line(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("addr2line")
	report.Backend = schema.BackendYaklangReify
	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)
	line := reify.Addr2LineFromArtifact(artifact, o.LineAddress)
	report.Line = &schema.LineInfo{Address: line.Address, Found: line.Found, File: line.File, Line: line.Line, Function: line.Function, Reason: line.Reason}
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	if !line.Found {
		report.AddDiagnostic("info", line.Reason, "no DWARF line entry for this address")
	}
	return report, nil
}

func schemaSymbol(item symbol.Symbol) schema.Symbol {
	demangled := ""
	if item.Mangled == "" {
		if text, ok := symbol.DemangledName(item.Name); ok {
			demangled = text
		}
	}
	return schema.Symbol{
		ID: symbolID(item), Name: item.Name, Mangled: item.Mangled, Demangled: demangled,
		Address: item.Address, Size: item.Size, Kind: string(item.Kind),
		Imported: item.Imported, Dynamic: item.Dynamic, Library: item.Library, Source: item.Source,
	}
}

// ErrUsage marks a backend error caused by the request, not the image. The
// service maps it to usage_error so the CLI exits 2.
var ErrUsage = errors.New("usage")

// usageFailure keeps the backend message and matches ErrUsage without adding a
// visible "usage:" prefix.
type usageFailure struct{ err error }

func (u usageFailure) Error() string { return u.err.Error() }
func (u usageFailure) Unwrap() error { return u.err }
func (u usageFailure) Is(target error) bool {
	return target == ErrUsage
}

func mapBackendError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, core.ErrNotExecutable) {
		return usageFailure{err: err}
	}
	return err
}

// Functions lists the recovered function table, including .eh_frame and other
// metadata boundaries that the symbol table does not carry.
func Functions(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("functions")
	report.Backend = schema.BackendYaklangReify

	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)

	boundaries, stats, err := asm2lowir.Discover(artifact, asm2lowir.WithAll())
	if err != nil {
		return report, mapBackendError(err)
	}
	filter := strings.ToLower(strings.TrimSpace(o.FuncFilter))
	functions := make([]schema.Function, 0, len(boundaries))
	for _, boundary := range boundaries {
		name := boundary.Name
		if name == "" {
			name = fmt.Sprintf("sub_0x%x", boundary.Address)
		}
		if filter != "" {
			haystack := strings.ToLower(name)
			if !strings.Contains(haystack, filter) && !strings.Contains(fmt.Sprintf("0x%x", boundary.Address), filter) {
				continue
			}
		}
		functions = append(functions, schema.Function{
			ID:              functionID(boundary.Address, name),
			Name:            name,
			Address:         boundary.Address,
			Size:            boundary.Size,
			Source:          string(boundary.Source),
			Trusted:         boundary.Confidence == core.BoundaryTrusted,
			Confidence:      boundaryConfidence(boundary.Confidence == core.BoundaryTrusted),
			Mode:            boundary.Mode,
			Extended:        boundary.Extended,
			ExtensionCapped: boundary.ExtensionCapped,
			OriginalSize:    boundary.OriginalSize,
		})
	}
	sort.SliceStable(functions, func(i, j int) bool {
		if functions[i].Address != functions[j].Address {
			return functions[i].Address < functions[j].Address
		}
		return functions[i].Name < functions[j].Name
	})
	total := len(functions)
	offset := o.FunctionOffset
	if offset < 0 {
		offset = 0
	}
	if offset > len(functions) {
		offset = len(functions)
	}
	functions = functions[offset:]
	if limit := o.functionLimit(); limit > 0 && len(functions) > limit {
		functions = functions[:limit]
	}
	report.Functions = functions
	report.Stats.FunctionsTotal = total
	report.Stats.Returned = len(functions)
	report.Stats.Limit = o.FunctionLimit
	report.Stats.TruncatedFunctions = total - offset - len(functions)
	if report.Stats.TruncatedFunctions > 0 {
		report.MarkTruncated("functions")
	}
	report.Stats.Boundaries = boundaryStats(stats)
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	return report, nil
}

// Sections lists every image section with the derived executable and file-backed
// facts.
func Sections(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("sections")
	report.Backend = schema.BackendYaklangReify

	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	return report, nil
}

// Xref finds direct references to the requested addresses in the executable
// sections.
func Xref(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("xref")
	report.Backend = schema.BackendYaklangReify

	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)
	report.Xrefs = []schema.Xref{}
	if err := validateXrefTargets(artifact, o.Targets, report); err != nil {
		report.Coverage = &schema.Coverage{
			RequestedTargets: len(o.Targets), Sources: selectedSources(o),
			InstructionScan: !o.SkipInstructions, Relocations: o.IncludeRelocations,
			GOT: o.IncludeGOT, DataPointers: o.IncludeDataPointers,
			Complete: false, Note: err.Error(),
		}
		return report, nil
	}

	result, err := corexref.Scan(ctx, artifact, corexref.Options{
		Targets:             o.Targets,
		MaxRefs:             o.MaxRefs,
		Discover:            true,
		SkipInstructions:    o.SkipInstructions,
		IncludeRelocations:  o.IncludeRelocations,
		IncludeDataPointers: o.IncludeDataPointers,
		IncludeGOT:          o.IncludeGOT,
		Progress:            o.Progress,
	})
	if err != nil {
		return report, mapBackendError(err)
	}
	report.Xrefs = make([]schema.Xref, 0, len(result.Refs))
	for _, ref := range result.Refs {
		report.Xrefs = append(report.Xrefs, schema.Xref{
			From:           ref.From,
			FromAddress:    ref.From,
			To:             ref.To,
			Kind:           string(ref.Kind),
			RefType:        string(ref.RefType),
			Instruction:    ref.Instruction,
			Bytes:          ref.Bytes,
			Size:           ref.Size,
			Section:        ref.Section,
			Function:       ref.FuncAddress,
			FunctionName:   ref.FuncName,
			BoundarySource: string(ref.BoundarySource),
			Confidence:     ref.Confidence,
		})
	}
	report.Stats.XrefsTotal = len(result.Refs)
	report.Stats.Returned = len(result.Refs)
	report.Stats.Limit = o.MaxRefs
	report.Coverage = xrefCoverage(report, artifact, o, result)
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	addCoreDiagnostics(report, result.Diagnostics)
	return report, nil
}

// validateXrefTargets is the single address check for every xref source.
func selectedSources(o Options) []string {
	sources := make([]string, 0, 4)
	if !o.SkipInstructions {
		sources = append(sources, "insn")
	}
	if o.IncludeRelocations {
		sources = append(sources, "reloc")
	}
	if o.IncludeGOT {
		sources = append(sources, "got")
	}
	if o.IncludeDataPointers {
		sources = append(sources, "data")
	}
	return sources
}

func xrefCoverage(report *schema.Report, artifact *core.Artifact, o Options, result *corexref.Result) *schema.Coverage {
	if report == nil || artifact == nil || result == nil {
		return nil
	}
	sources := selectedSources(o)
	matched := make(map[uint64]bool)
	for _, ref := range result.Refs {
		matched[ref.To] = true
	}
	unmatched := make([]string, 0)
	requested := make(map[uint64]bool)
	for _, target := range o.Targets {
		if target == 0 {
			continue
		}
		requested[target] = true
		if !matched[target] {
			unmatched = append(unmatched, fmt.Sprintf("0x%x", target))
		}
	}
	maxRefs := o.MaxRefs
	if maxRefs <= 0 {
		maxRefs = corexref.DefaultMaxRefsPerRun
	}
	execSections := 0
	var execBytes uint64
	if artifact.Hints != nil {
		for _, region := range artifact.Hints.ExecSections {
			if region.Size == 0 {
				continue
			}
			execSections++
			execBytes += region.Size
		}
	}
	complete := true
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Code == "xref-region" || diagnostic.Code == "xref-scan" {
			complete = false
		}
	}
	if len(result.Refs) >= maxRefs {
		complete = false
	}
	note := ""
	if !o.SkipInstructions && result.Stats.ScannedSections == 0 {
		complete = false
		note = "instruction scanning was requested but no executable section was readable"
	} else if o.SkipInstructions {
		note = "instruction scan was skipped; only the selected relocation, GOT or data sources were checked"
	} else if result.Stats.ScannedBytes < execBytes {
		complete = false
		note = fmt.Sprintf("scanned %d of %d executable bytes", result.Stats.ScannedBytes, execBytes)
	}
	if len(result.Refs) == 0 && complete {
		note = "all selected sources were scanned; no direct reference was found"
	}
	if len(result.Refs) >= maxRefs {
		note = fmt.Sprintf("max-refs %d reached; more references may exist", maxRefs)
	}
	return &schema.Coverage{
		RequestedTargets: len(requested), MappedTargets: len(requested),
		MatchedTargets: len(matched), UnmatchedTargets: unmatched,
		Sources: sources, InstructionScan: !o.SkipInstructions,
		Relocations: o.IncludeRelocations, GOT: o.IncludeGOT, DataPointers: o.IncludeDataPointers,
		ScannedSections: result.Stats.ScannedSections, ScannedBytes: result.Stats.ScannedBytes,
		ExecSections: execSections, ExecBytes: execBytes, MaxRefs: maxRefs,
		Truncated: len(result.Refs) >= maxRefs, Complete: complete, Note: note,
	}
}

func validateXrefTargets(artifact *core.Artifact, targets []uint64, report *schema.Report) error {
	if artifact == nil || artifact.Image == nil {
		report.Fail(schema.CodeBackendFailed, "xref needs an image")
		return fmt.Errorf("xref needs an image")
	}
	for _, target := range targets {
		section, ok := artifact.Image.SectionAt(target)
		if !ok {
			message := fmt.Sprintf("E_ADDR_UNMAPPED: address 0x%x is not in any section", target)
			report.AddDiagnostic("error", "E_ADDR_UNMAPPED", message)
			report.Fail(schema.CodeAddrUnmapped, message)
			return fmt.Errorf("%s", message)
		}
		if target-section.VirtualAddress >= section.FileSize {
			message := fmt.Sprintf("E_ADDR_OUT_OF_RANGE: address 0x%x is past the file-backed bytes of section %q", target, section.Name)
			report.AddDiagnostic("error", "E_ADDR_OUT_OF_RANGE", message)
			report.Fail(schema.CodeAddrOutOfRange, message)
			return fmt.Errorf("%s", message)
		}
	}
	return nil
}

// Constants searches one typed value in the image. The search reuses the
// extract kind vocabulary; refs for a hit are an xref call with the same
// address, not a second engine.
func Constants(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("constants")
	report.Backend = schema.BackendYaklangReify

	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)

	kindName := o.ConstantKind
	if kindName == "" {
		kindName = reify.ExtractKindStringCName
	}
	kind, err := reify.ParseExtractKind(kindName)
	if err != nil {
		report.ConstantError = &schema.ExtractError{Code: reify.ExtractErrUnknownKind, Message: err.Error()}
		report.Fail(schema.CodeUsage, err.Error())
		return report, nil
	}
	endian, err := reify.ParseExtractEndian(o.ConstantEndian)
	if err != nil {
		report.ConstantError = &schema.ExtractError{Code: reify.ConstantErrValueInvalid, Message: err.Error()}
		report.Fail(schema.CodeUsage, err.Error())
		return report, nil
	}
	result := reify.SearchConstantsFromArtifact(artifact, reify.ConstantSearchRequest{
		Kind:            kind,
		Value:           o.ConstantValue,
		MinLen:          o.ConstantMinLen,
		MaxLen:          o.ConstantMaxLen,
		Sections:        o.ConstantSections,
		Encoding:        reify.ConstantEncoding(o.ConstantEncoding),
		CaseInsensitive: o.ConstantCaseInsensitive,
		Substring:       o.ConstantSubstring,
		Limit:           o.ConstantLimit,
		Offset:          o.ConstantOffset,
		MaxRawBytes:     o.ConstantMaxRawBytes,
		MaxPreview:      o.ConstantMaxPreview,
		Endian:          endian,
	})
	if result.Error != nil {
		report.ConstantError = &schema.ExtractError{Code: result.Error.Code, Message: result.Error.Message}
		switch result.Error.Code {
		case reify.ExtractErrUnknownKind, reify.ConstantErrValueInvalid, reify.ConstantErrValueRequired,
			reify.ConstantErrSectionNotFound, reify.ConstantErrEncodingNotFound, reify.ConstantErrLimitInvalid:
			report.Fail(schema.CodeUsage, result.Error.Message)
		default:
			report.Fail(schema.CodeBackendFailed, result.Error.Message)
		}
		return report, nil
	}
	for _, match := range result.Matches {
		item := schema.Constant{
			Address: match.Address, FileOffset: match.FileOffset, Section: match.Section,
			SectionOffset: sectionOffset(artifact, match.Address), Kind: match.Kind, Size: match.Size, Preview: match.Preview,
			RawHex: match.RawHex, RawBytes: match.RawBytes, RawTruncated: match.RawTruncated,
			SameValueGroup: match.SameValueGroup, SameValueCount: match.SameValueCount,
			Source: "section_scan", Confidence: constantConfidence(o.ConstantSubstring),
		}
		if o.ConstantAround > 0 {
			item.Context = extractContext(artifact, match.Address, match.FileOffset, match.Size, o.ConstantAround)
		}
		report.Constants = append(report.Constants, item)
	}
	report.Stats.ConstantsTotal = result.Total
	report.Stats.Returned = len(report.Constants)
	report.Stats.Limit = o.ConstantLimit
	report.Stats.ConstantGroups = result.GroupCount
	report.ConstantGroup = result.Group
	report.ConstantGroupCount = result.GroupCount
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	addCoreDiagnostics(report, result.Diagnostics)
	return report, nil
}

// Extract decodes one typed value from a file address.
func Extract(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("extract")
	report.Backend = schema.BackendYaklangReify

	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)

	kindName := o.ExtractKind
	if kindName == "" {
		kindName = "string_c"
	}
	kind, err := reify.ParseExtractKind(kindName)
	if err != nil {
		report.Fail(schema.CodeUsage, err.Error())
		return report, nil
	}
	endian, err := reify.ParseExtractEndian(o.ExtractEndian)
	if err != nil {
		report.Fail(schema.CodeUsage, err.Error())
		return report, nil
	}
	addresses := o.ExtractAddresses
	if len(addresses) == 0 {
		addresses = []uint64{o.ExtractAddress}
	}
	if o.ExtractSection != "" {
		var section *core.Section
		if artifact.Image != nil {
			for index := range artifact.Image.Sections {
				if artifact.Image.Sections[index].Name == o.ExtractSection {
					section = &artifact.Image.Sections[index]
					break
				}
			}
		}
		if section == nil {
			report.Fail(schema.CodeUsage, fmt.Sprintf("section %q not found", o.ExtractSection))
			return report, nil
		}
		if len(o.ExtractAddresses) == 0 && o.ExtractAddress == 0 {
			if o.ExtractFileOffset {
				addresses = []uint64{section.FileOffset}
			} else {
				addresses = []uint64{section.VirtualAddress}
			}
		}
	}
	converted := make([]schema.ExtractedData, 0, len(addresses))
	for _, address := range addresses {
		data := reify.ExtractFromArtifact(artifact, reify.ExtractRequest{
			Address:    address,
			FileOffset: o.ExtractFileOffset,
			Kind:       kind,
			Size:       o.ExtractSize,
			MaxBytes:   o.ExtractMaxBytes,
			Endian:     endian,
		})
		item := schema.ExtractedData{
			Address: data.Address, FileOffset: data.FileOffset, Kind: data.Kind, Size: data.Size,
			Truncated: data.Truncated, Section: data.Section, SectionOffset: sectionOffset(artifact, data.Address),
			Source: data.Source, Encoding: data.Encoding,
			RawBytes: data.RawBytes, StringValue: data.StringValue,
			UintValue: data.UintValue, IntValue: data.IntValue, FloatValue: data.FloatValue,
			PointerValue: data.PointerValue, ResolvedAddress: data.ResolvedAddress,
			Confidence: "exact",
		}
		if o.ExtractContext > 0 {
			if item.Section == "<file>" {
				item.Context = rawFileContext(artifact, item.FileOffset, item.Size, o.ExtractContext)
			} else {
				item.Context = extractContext(artifact, item.Address, item.FileOffset, item.Size, o.ExtractContext)
			}
		}
		if data.Error != nil {
			item.Error = &schema.ExtractError{Code: data.Error.Code, Message: data.Error.Message}
			switch data.Error.Code {
			case reify.ExtractErrTruncated:
				report.AddDiagnostic("warning", data.Error.Code, data.Error.Message)
			case reify.ExtractErrAddrUnmapped, reify.ExtractErrAddrOutOfRange, reify.ExtractErrSizeRequired, reify.ExtractErrUnknownKind:
				report.Fail(schema.CodeUsage, data.Error.Message)
			default:
				report.Fail(schema.CodeBackendFailed, data.Error.Message)
			}
		}
		converted = append(converted, item)
	}
	if len(converted) > 0 {
		report.Extract = &converted[0]
	}
	if len(converted) > 1 {
		report.Extracts = converted
	}
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	return report, nil
}

func sectionOffset(artifact *core.Artifact, address uint64) uint64 {
	if artifact == nil || artifact.Image == nil {
		return 0
	}
	if section, ok := artifact.Image.SectionAt(address); ok && address >= section.VirtualAddress {
		return address - section.VirtualAddress
	}
	return 0
}

func boundaryConfidence(trusted bool) string {
	if trusted {
		return "exact"
	}
	return "heuristic"
}

func constantConfidence(substring bool) string {
	if substring {
		return "substring"
	}
	return "exact"
}

func boundaryStats(stats core.BoundaryStats) *schema.BoundaryStats {
	return &schema.BoundaryStats{
		Symbol: stats.Symbol, EHFrame: stats.EHFrame, FunctionStart: stats.FunctionStart,
		InitArray: stats.InitArray, PLT: stats.PLT, Entry: stats.Entry,
		Call: stats.Call, Scan: stats.Scan, Duplicates: stats.Duplicates,
	}
}

func trustedBoundary(source string) bool {
	switch core.BoundarySource(source) {
	case core.BoundarySymbol, core.BoundaryEHFrame, core.BoundaryFunctionStart:
		return true
	default:
		return false
	}
}

func fillDataFiles(report *schema.Report, data []csource.DataBlobOutput) {
	for _, blob := range data {
		report.DataFiles = append(report.DataFiles, schema.DataFile{
			Name: blob.Name, Base: blob.Base, Size: blob.Size, Section: blob.Section, Bytes: blob.Bytes,
		})
	}
}

func fillIncomplete(report *schema.Report, incomplete []core.IncompleteFunction) {
	for _, item := range incomplete {
		report.Incomplete = append(report.Incomplete, schema.Incomplete{
			Address: item.Address, Name: item.Name, Error: item.Error,
		})
	}
}

func fillArtifact(report *schema.Report, artifact *core.Artifact, o Options) {
	fillArtifactMeta(report, artifact)
	if artifact == nil || artifact.Image == nil {
		return
	}
	report.Stats.SymbolsTotal = len(artifact.Image.Symbols)
	fillSymbols(report, artifact, o.maxSymbols(), o.SymbolsOffset)
}

// fillArtifactMeta fills everything that does not depend on the symbol list.
// Commands that never return symbols use it so truncated_symbols stays absent.
func fillArtifactMeta(report *schema.Report, artifact *core.Artifact) {
	if artifact == nil {
		return
	}
	report.Kind = schema.KindNative
	report.Format = string(artifact.Format)
	report.Arch = string(artifact.Target.Architecture)
	report.Bits = artifact.Target.Bits
	report.OS = string(artifact.Target.OS)
	report.ByteOrder = string(artifact.Target.ByteOrder)
	if artifact.Language != nil {
		report.Language = string(artifact.Language.Language)
	}
	if runtime := embeddedRuntime(artifact); runtime != "" {
		report.Runtime = runtime
		if report.Language == "rust" {
			report.Language = "c"
			report.AddDiagnostic("info", "embedded-runtime", runtime+" runtime detected; Rust symbol evidence does not identify the host image language")
		}
	}
	if report.Stats == nil {
		report.Stats = &schema.Stats{}
	}
	if artifact.Image != nil {
		report.Stats.Sections = len(artifact.Image.Sections)
	}
	fillEntryAndELFHeader(report, artifact)
	fillSections(report, artifact)
	addCoreDiagnostics(report, artifact.Diagnostics)
}

// embeddedRuntime recognizes packed JavaScript runtimes by their section
// names. It is deliberately narrow: absent one of these markers, the loader's
// language result is unchanged.
func embeddedRuntime(artifact *core.Artifact) string {
	if artifact == nil || artifact.Image == nil {
		return ""
	}
	hasBun, hasBuiltins := false, false
	hasNode, hasDeno := false, false
	for _, section := range artifact.Image.Sections {
		switch section.Name {
		case ".bun":
			hasBun = true
		case ".bun_builtins":
			hasBuiltins = true
		case ".sea", ".node_sea", ".nodejs":
			hasNode = true
		case ".deno":
			hasDeno = true
		}
	}
	switch {
	case hasBun:
		_ = hasBuiltins
		return "bun"
	case hasNode:
		return "node_sea"
	case hasDeno:
		return "deno"
	default:
		return ""
	}
}

func fillSections(report *schema.Report, artifact *core.Artifact) {
	for _, section := range artifact.SectionInfos() {
		report.Sections = append(report.Sections, schema.Section{
			Name:           section.Name,
			VirtualAddress: section.VirtualAddress,
			FileOffset:     section.FileOffset,
			FileSize:       section.FileSize,
			MemorySize:     section.MemorySize,
			Flags:          section.Flags,
			Executable:     section.Executable,
			Writable:       section.Writable,
			FileBacked:     section.FileBacked,
		})
	}
}

func fillSymbols(report *schema.Report, artifact *core.Artifact, limit, offset int) {
	if artifact == nil || artifact.Image == nil {
		return
	}
	all := artifact.Image.Symbols
	report.Stats.SymbolsTotal = len(all)
	if offset < 0 {
		offset = 0
	}
	if offset > len(all) {
		offset = len(all)
	}
	page := all[offset:]
	if limit >= 0 && len(page) > limit {
		page = page[:limit]
	}
	report.Stats.Returned = len(page)
	report.Stats.Limit = limit
	report.Stats.TruncatedSymbols = len(all) - offset - len(page)
	if report.Stats.TruncatedSymbols > 0 {
		report.MarkTruncated("symbols")
	}
	for index := range page {
		item := page[index]
		demangled := ""
		if item.Mangled == "" {
			if text, ok := symbol.DemangledName(item.Name); ok {
				demangled = text
			}
		}
		report.Symbols = append(report.Symbols, schema.Symbol{
			ID:        symbolID(item),
			Name:      item.Name,
			Mangled:   item.Mangled,
			Demangled: demangled,
			Address:   item.Address,
			Size:      item.Size,
			Kind:      string(item.Kind),
			Imported:  item.Imported,
			Dynamic:   item.Dynamic,
			Library:   item.Library,
			Source:    item.Source,
		})
	}
	totalFunctions := 0
	for index := range all {
		item := all[index]
		if item.Kind == symbol.SymbolFunction && !item.Imported && item.Address != 0 {
			totalFunctions++
		}
	}
	report.Stats.FunctionsTotal = totalFunctions
	report.Functions = functionSymbols(all, limit, offset)
	if limit >= 0 && totalFunctions > offset+len(report.Functions) {
		report.Stats.TruncatedFunctions = totalFunctions - offset - len(report.Functions)
		report.MarkTruncated("functions")
	}
}

func functionSymbols(all []symbol.Symbol, limit, offset int) []schema.Function {
	functions := make([]schema.Function, 0, len(all))
	for index := range all {
		item := all[index]
		if item.Kind != symbol.SymbolFunction || item.Imported || item.Address == 0 {
			continue
		}
		functions = append(functions, schema.Function{
			ID:         functionID(item.Address, item.Name),
			Name:       item.Name,
			Address:    item.Address,
			Size:       item.Size,
			Source:     item.Source,
			Trusted:    true,
			Confidence: "exact",
		})
	}
	sort.SliceStable(functions, func(i, j int) bool {
		if functions[i].Address != functions[j].Address {
			return functions[i].Address < functions[j].Address
		}
		return functions[i].Name < functions[j].Name
	})
	if offset < 0 {
		offset = 0
	}
	if offset > len(functions) {
		offset = len(functions)
	}
	functions = functions[offset:]
	if limit >= 0 && len(functions) > limit {
		functions = functions[:limit]
	}
	return functions
}

func fillFunctionsFromIR(report *schema.Report, ir *core.LowIR) {
	if ir == nil || len(ir.Functions) == 0 {
		return
	}
	functions := make([]schema.Function, 0, len(ir.Functions))
	for _, fn := range ir.Functions {
		functions = append(functions, schema.Function{
			ID:         functionID(fn.Address, fn.Name),
			Name:       fn.Name,
			Address:    fn.Address,
			Size:       fn.Size,
			Source:     string(fn.Boundary),
			Trusted:    trustedBoundary(string(fn.Boundary)),
			Confidence: boundaryConfidence(trustedBoundary(string(fn.Boundary))),
		})
	}
	sort.SliceStable(functions, func(i, j int) bool {
		if functions[i].Address != functions[j].Address {
			return functions[i].Address < functions[j].Address
		}
		return functions[i].Name < functions[j].Name
	})
	if len(functions) > 0 {
		report.Functions = functions
		report.Stats.FunctionsTotal = len(functions)
		report.Stats.Returned = len(functions)
	}
}

func addCoreDiagnostics(report *schema.Report, diagnostics []core.Diagnostic) {
	for _, item := range diagnostics {
		report.AddDiagnostic("warning", item.Code, item.Message)
	}
}

// recoverLayouts calls the backend recovery through the public structrecover
// API. The upstream CLI glue is in package main, so it cannot be imported; the
// logic below only maps options and result fields.
func recoverLayouts(ctx context.Context, result *reify.Result, minFields int) ([]schema.Struct, []schema.StackVar, error) {
	language := ""
	if result.Artifact != nil && result.Artifact.Language != nil {
		language = string(result.Artifact.Language.Language)
	}
	switch strings.ToLower(language) {
	case "go":
		language = "golang"
	case "c++":
		language = "cpp"
	}
	options := []structrecover.Option{structrecover.WithLanguage(language)}
	if minFields > 0 {
		options = append(options, structrecover.WithMinFields(minFields))
	}
	if result.Artifact != nil && result.Artifact.Image != nil {
		image := result.Artifact.Image
		options = append(options, structrecover.WithAddressBase(func(address uint64) (uint64, uint64, bool) {
			entry, ok := image.SymbolAt(address)
			if !ok || entry.Imported || entry.Address == 0 || entry.Kind != symbol.SymbolObject {
				return 0, 0, false
			}
			return entry.Address, entry.Size, true
		}))
		hints := make([]structrecover.RelocationHint, 0, len(image.Relocations))
		for _, relocation := range image.Relocations {
			hints = append(hints, structrecover.RelocationHint{Address: relocation.Address, Value: relocation.Value})
		}
		if result.Artifact.Hints != nil {
			for slot, target := range result.Artifact.Hints.GOTRelocs {
				hints = append(hints, structrecover.RelocationHint{Address: slot, Value: target})
			}
		}
		options = append(options, structrecover.WithRelocationHints(hints))
	}
	recovered, err := structrecover.RecoverDetailed(result.Program, options...)
	if err != nil {
		return nil, nil, err
	}
	if err := (structrecover.HeuristicNamer{}).Name(ctx, recovered.Structs); err != nil {
		return nil, nil, err
	}
	structs := make([]schema.Struct, 0, len(recovered.Structs))
	for _, item := range recovered.Structs {
		structs = append(structs, convertStruct(item))
	}
	stack := make([]schema.StackVar, 0, len(recovered.Stack))
	for _, item := range recovered.Stack {
		stack = append(stack, convertStackVar(item))
	}
	return structs, stack, nil
}

func convertStruct(item *structrecover.Struct) schema.Struct {
	if item == nil {
		return schema.Struct{}
	}
	fields := make([]schema.Field, 0, len(item.Fields))
	for index := range item.Fields {
		fields = append(fields, convertField(item.Fields[index]))
	}
	union := make([]schema.Field, 0, len(item.UnionMembers))
	for index := range item.UnionMembers {
		union = append(union, convertField(item.UnionMembers[index]))
	}
	return schema.Struct{
		ID:           "struct:" + item.Name,
		Name:         item.Name,
		Size:         item.Size,
		Fields:       fields,
		Members:      append([]int64(nil), item.Members...),
		Hits:         item.Hits,
		Conflicts:    item.Conflicts,
		Score:        item.Score,
		Confidence:   item.Confidence,
		Union:        item.Union,
		UnionMembers: union,
		Recursive:    item.Recursive,
		Stack:        item.Stack,
		Interior:     item.Interior,
		FixedBase:    item.FixedBase,
		Flavor:       item.Flavor,
	}
}

func convertField(item structrecover.Field) schema.Field {
	var nested *schema.Struct
	if item.Nested != nil {
		value := convertStruct(item.Nested)
		nested = &value
	}
	return schema.Field{
		Offset:          item.Offset,
		Size:            item.Size,
		Kind:            item.Kind.String(),
		Name:            item.Name,
		Stride:          item.Stride,
		Count:           item.Count,
		PointerTo:       item.PointerTo,
		CharPointer:     item.CharPointer,
		Char:            item.Char,
		PointerDepth:    item.PointerDepth,
		Pointee:         item.Pointee,
		Unsigned:        item.Unsigned,
		FunctionPointer: item.FunctionPointer,
		Nested:          nested,
		Read:            item.Read,
		Write:           item.Write,
		Hits:            item.Hits,
		Confidence:      item.Confidence,
	}
}

func symbolID(item symbol.Symbol) string {
	if item.Address != 0 {
		return fmt.Sprintf("sym:0x%x:%s", item.Address, item.Name)
	}
	return "sym:" + item.Name
}

func functionID(address uint64, name string) string {
	if address != 0 {
		return fmt.Sprintf("fn:0x%x:%s", address, name)
	}
	return "fn:" + name
}

func convertStackVar(item *structrecover.StackVar) schema.StackVar {
	if item == nil {
		return schema.StackVar{}
	}
	fields := make([]schema.Field, 0, len(item.Fields))
	for index := range item.Fields {
		fields = append(fields, convertField(item.Fields[index]))
	}
	return schema.StackVar{
		ID:        fmt.Sprintf("stack:%d:%d", item.FuncID, item.Offset),
		FuncID:    item.FuncID,
		Offset:    item.Offset,
		Size:      item.Size,
		Aggregate: item.Aggregate,
		Fields:    fields,
		Object:    item.Object,
		Flavor:    item.Flavor,
	}
}

// Explain merges the facts a reverse engineer needs for one address: the
// containing function, symbols in that function, the containing section,
// direct xrefs and the function disassembly. It loads the image once.
func Explain(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("explain")
	report.Backend = schema.BackendYaklangReify

	targetValue := strings.TrimSpace(o.Address)
	target, err := strconv.ParseUint(targetValue, 0, 64)
	if err != nil || targetValue == "" {
		report.Fail(schema.CodeUsage, "explain requires --address 0xADDR")
		return report, nil
	}
	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)
	report.Xrefs = []schema.Xref{}

	boundaries, _, err := asm2lowir.Discover(artifact, asm2lowir.WithAll())
	if err != nil {
		return report, mapBackendError(err)
	}
	var owner *core.FunctionBoundary
	for index := range boundaries {
		boundary := &boundaries[index]
		if target >= boundary.Address && target < boundary.Address+boundary.Size {
			owner = boundary
			break
		}
	}
	if owner == nil {
		report.Fail(schema.CodeAddrUnmapped, fmt.Sprintf("E_ADDR_UNMAPPED: address 0x%x is not in any recovered function", target))
		return report, nil
	}
	name := owner.Name
	if name == "" {
		name = fmt.Sprintf("sub_0x%x", owner.Address)
	}
	report.Functions = []schema.Function{{
		ID: functionID(owner.Address, name), Name: name, Address: owner.Address, Size: owner.Size,
		Source: string(owner.Source), Trusted: owner.Confidence == core.BoundaryTrusted,
		Confidence: boundaryConfidence(owner.Confidence == core.BoundaryTrusted),
		Mode:       owner.Mode, Extended: owner.Extended, ExtensionCapped: owner.ExtensionCapped,
		OriginalSize: owner.OriginalSize,
	}}
	report.Function = &report.Functions[0]
	report.Stats.FunctionsTotal = 1
	report.Stats.Sections = len(artifact.Image.Sections)
	report.Sections = report.Sections[:0]
	for _, section := range artifact.SectionInfos() {
		if target >= section.VirtualAddress && target < section.VirtualAddress+section.MemorySize {
			report.Sections = append(report.Sections, schema.Section{
				Name: section.Name, VirtualAddress: section.VirtualAddress, FileOffset: section.FileOffset,
				FileSize: section.FileSize, MemorySize: section.MemorySize, Flags: section.Flags,
				Executable: section.Executable, Writable: section.Writable, FileBacked: section.FileBacked,
			})
			report.Section = &report.Sections[len(report.Sections)-1]
			break
		}
	}
	report.Symbols = []schema.Symbol{}
	for _, symbol := range artifact.Image.Symbols {
		if symbol.Address >= owner.Address && symbol.Address < owner.Address+owner.Size {
			report.Symbols = append(report.Symbols, schemaSymbol(symbol))
		}
	}
	report.Stats.SymbolsTotal = len(report.Symbols)

	xrefOptions := corexref.Options{
		Targets: []uint64{target}, Discover: true,
		IncludeRelocations: true, IncludeDataPointers: true, IncludeGOT: true,
	}
	refs, err := corexref.Scan(ctx, artifact, xrefOptions)
	if err != nil {
		return report, mapBackendError(err)
	}
	for _, ref := range refs.Refs {
		report.Xrefs = append(report.Xrefs, schema.Xref{
			From: ref.From, FromAddress: ref.From, To: ref.To,
			Kind: string(ref.Kind), RefType: string(ref.RefType),
			Instruction: ref.Instruction, Bytes: ref.Bytes, Size: ref.Size,
			Section: ref.Section, Function: ref.FuncAddress, FunctionName: ref.FuncName,
			BoundarySource: string(ref.BoundarySource), Confidence: ref.Confidence,
		})
	}
	report.Stats.XrefsTotal = len(report.Xrefs)
	report.Coverage = xrefCoverage(report, artifact, Options{
		Targets: []uint64{target}, IncludeRelocations: true,
		IncludeDataPointers: true, IncludeGOT: true,
	}, refs)

	region, err := artifact.RegionAt(owner.Address, owner.Size)
	if err == nil {
		dis, disErr := asm2lowir.Disassemble(ctx, artifact, asm2lowir.WithRegion(region))
		if disErr == nil {
			report.Disassembly = dis.Text
			report.Stats.Instructions = dis.Instructions
			fillInstructions(report, artifact, dis.Text, o.Annotate)
			addCoreDiagnostics(report, dis.Diagnostics)
		} else {
			report.AddDiagnostic("warning", "disassembly_failed", disErr.Error())
		}
	}
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	return report, nil
}
