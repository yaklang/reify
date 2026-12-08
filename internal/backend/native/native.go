// Package native adapts github.com/yaklang/yaklang/common/yak/reify to the
// reify schema. It adds no parsing or recovery of its own: every byte-level and
// layout decision stays in the yaklang package.
package native

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yaklang/yaklang/common/yak/reify"
	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/core/lowirtext"
	"github.com/yaklang/yaklang/common/yak/reify/core/structrecover"
	"github.com/yaklang/yaklang/common/yak/reify/core/symbol"

	"github.com/yaklang/reify/schema"
)

// Options controls one native call.
type Options struct {
	// Format forces a loader, as in the yaklang CLI. Empty means magic.
	Format string
	// MaxSymbols caps the symbol list copied into the report. 0 keeps the
	// default of 500.
	MaxSymbols int
	// MinFields is the smallest recovered aggregate. 0 keeps the backend
	// default of 2.
	MinFields int
	// Function, Address and Size select one lift region.
	Function string
	Address  string
	Size     string
	// AsmSyntax is intel or att.
	AsmSyntax string
}

func (o Options) maxSymbols() int {
	if o.MaxSymbols < 0 {
		return 0
	}
	if o.MaxSymbols == 0 {
		return 500
	}
	return o.MaxSymbols
}

func liftOptions(o Options) []reify.Option {
	var options []reify.Option
	if o.Format != "" {
		options = append(options, reify.WithFormat(o.Format))
	}
	if o.Function != "" {
		options = append(options, reify.WithFunction(o.Function))
	}
	if o.Address != "" {
		options = append(options, reify.WithAddress(o.Address, o.Size))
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
	fillFunctionsFromIR(report, result.IR)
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
		return report, err
	}
	defer result.Close()

	fillArtifact(report, result.Artifact, o)
	fillFunctionsFromIR(report, result.IR)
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
		return report, err
	}
	defer result.Close()

	fillArtifact(report, result.Artifact, o)
	report.Disassembly = result.Assembly
	report.Stats.Instructions = result.Instructions
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	addCoreDiagnostics(report, result.Diagnostics)
	return report, nil
}

func fillArtifact(report *schema.Report, artifact *core.Artifact, o Options) {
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
	if report.Stats == nil {
		report.Stats = &schema.Stats{}
	}
	if artifact.Image != nil {
		report.Stats.Sections = len(artifact.Image.Sections)
	}
	addCoreDiagnostics(report, artifact.Diagnostics)
	fillSymbols(report, artifact, o.maxSymbols())
}

func fillSymbols(report *schema.Report, artifact *core.Artifact, limit int) {
	if artifact == nil || artifact.Image == nil {
		return
	}
	all := artifact.Image.Symbols
	report.Stats.SymbolsTotal = len(all)
	for index := range all {
		if len(report.Symbols) >= limit {
			report.Stats.TruncatedSymbols = len(all) - len(report.Symbols)
			report.MarkTruncated("symbols")
			break
		}
		item := all[index]
		report.Symbols = append(report.Symbols, schema.Symbol{
			ID:       symbolID(item),
			Name:     item.Name,
			Mangled:  item.Mangled,
			Address:  item.Address,
			Size:     item.Size,
			Kind:     string(item.Kind),
			Imported: item.Imported,
			Library:  item.Library,
			Source:   item.Source,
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
	report.Functions = functionSymbols(all, limit)
}

func functionSymbols(all []symbol.Symbol, limit int) []schema.Function {
	functions := make([]schema.Function, 0, len(all))
	for index := range all {
		item := all[index]
		if item.Kind != symbol.SymbolFunction || item.Imported || item.Address == 0 {
			continue
		}
		functions = append(functions, schema.Function{
			ID:      functionID(item.Address, item.Name),
			Name:    item.Name,
			Address: item.Address,
			Size:    item.Size,
			Source:  item.Source,
		})
	}
	sort.SliceStable(functions, func(i, j int) bool {
		if functions[i].Address != functions[j].Address {
			return functions[i].Address < functions[j].Address
		}
		return functions[i].Name < functions[j].Name
	})
	if limit > 0 && len(functions) > limit {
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
			ID:      functionID(fn.Address, fn.Name),
			Name:    fn.Name,
			Address: fn.Address,
			Size:    fn.Size,
			Source:  string(fn.Boundary),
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
