// Package service is the orchestration layer. It classifies an input, picks a
// backend, applies the shared limits, and returns the unified schema. The CLI
// and the MCP server both call this package so their answers cannot drift.
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yaklang/reify/internal/backend/java"
	"github.com/yaklang/reify/internal/backend/native"
	"github.com/yaklang/reify/internal/detect"
	"github.com/yaklang/reify/schema"
)

// Options carries every knob the CLI and MCP expose. Zero values select the
// per-command defaults documented on each field.
type Options struct {
	// Timeout bounds the backend call. 0 picks the command default.
	Timeout time.Duration
	// Format forces a native loader.
	Format string
	// MaxSymbols caps the symbol list. 0 keeps the default of 500; -1 means no
	// cap.
	MaxSymbols int
	// MinFields is the smallest recovered aggregate. 0 keeps the backend
	// default of 2.
	MinFields int
	// MaxStructs caps the struct list. 0 means all.
	MaxStructs int
	// Func, Address and Size select one lift region.
	Func      string
	Address   string
	Size      string
	Mode      string
	AsmSyntax string
	// Class, Source and MaxClasses control the Java backend.
	Class      string
	Source     bool
	MaxClasses int
	// Struct filters recovered structures by ID or name.
	Struct string
	// Offset skips the first N structures or classes.
	Offset int
	// Deterministic clears timing fields so two runs of one input produce
	// byte-identical JSON.
	Deterministic bool
}

// Detect identifies an input and, for native images, reports symbols and
// language metadata. Default timeout: 60s.
func Detect(ctx context.Context, path string, o Options) *schema.Report {
	report := schema.New("detect")
	report.Backend = schema.BackendYaklangReify
	input, err := describe(path)
	report.Input = input
	if err != nil {
		return fail(report, schema.CodeInputNotFound, err)
	}
	info, err := detect.Classify(path)
	if err != nil {
		report.Kind, report.Format = schema.KindUnknown, "unknown"
		return fail(report, schema.CodeBackendFailed, err)
	}
	report.Kind, report.Format = info.Kind, info.Format
	if info.Note != "" {
		report.AddDiagnostic("info", "detect_note", info.Note)
	}

	runCtx, cancel := withTimeout(ctx, o.Timeout, 60*time.Second)
	defer cancel()

	switch info.Kind {
	case schema.KindNative:
		report.Backend = schema.BackendYaklangReify
		output, backendErr := native.Detect(runCtx, path, native.Options{
			Format: o.Format, MaxSymbols: o.MaxSymbols,
		})
		if output != nil {
			output.Input = input
			output.Kind, output.Format = info.Kind, fallback(output.Format, info.Format)
			report = output
		}
		if backendErr != nil {
			return fail(report, classify(backendErr), backendErr)
		}
	case schema.KindJava:
		report.Backend = schema.BackendJavaJive
		output, backendErr := java.Detect(runCtx, path, java.Options{})
		if output != nil {
			output.Input = input
			output.Kind = schema.KindJava
			report = output
		}
		if backendErr != nil {
			return fail(report, classify(backendErr), backendErr)
		}
	default:
		return fail(report, schema.CodeUnsupportedInput,
			fmt.Errorf("unsupported input: kind=%s format=%s%s", info.Kind, info.Format, noteSuffix(info.Note)))
	}
	return deterministic(report, o)
}

// Structs recovers aggregate layouts from a native image. Default timeout:
// 10m.
func Structs(ctx context.Context, path string, o Options) *schema.Report {
	report := schema.New("structs")
	report.Backend = schema.BackendYaklangReify
	input, err := describe(path)
	report.Input = input
	if err != nil {
		return fail(report, schema.CodeInputNotFound, err)
	}
	info, err := detect.Classify(path)
	if err != nil {
		report.Kind, report.Format = schema.KindUnknown, "unknown"
		return fail(report, schema.CodeBackendFailed, err)
	}
	report.Kind, report.Format = info.Kind, info.Format
	if info.Kind != schema.KindNative {
		if info.Note != "" {
			report.AddDiagnostic("info", "detect_note", info.Note)
		}
		return fail(report, schema.CodeUnsupportedInput,
			fmt.Errorf("structs needs a native image, got kind=%s format=%s; use reify java for class and jar inputs", info.Kind, info.Format))
	}

	runCtx, cancel := withTimeout(ctx, o.Timeout, 10*time.Minute)
	defer cancel()

	output, backendErr := native.Structs(runCtx, path, native.Options{
		Format:     o.Format,
		MaxSymbols: o.MaxSymbols,
		MinFields:  o.MinFields,
	})
	if output != nil {
		output.Input = input
		output.Kind, output.Format = info.Kind, fallback(output.Format, info.Format)
		report = output
	}
	if backendErr != nil {
		return fail(report, classify(backendErr), backendErr)
	}
	if o.Struct != "" {
		filtered := report.Structs[:0]
		for _, candidate := range report.Structs {
			if candidate.ID == o.Struct || candidate.Name == o.Struct {
				filtered = append(filtered, candidate)
			}
		}
		report.Structs = filtered
	}
	if o.Offset > 0 {
		if o.Offset >= len(report.Structs) {
			report.Structs = nil
		} else {
			report.Structs = report.Structs[o.Offset:]
		}
	}
	if o.MaxStructs > 0 && len(report.Structs) > o.MaxStructs {
		report.Structs = report.Structs[:o.MaxStructs]
		report.MarkTruncated("structs")
	}
	return deterministic(report, o)
}

// Lift renders one representation layer. mode defaults to ssair when empty.
// Default timeout: 10m.
func Lift(ctx context.Context, path string, o Options) *schema.Report {
	report := schema.New("lift")
	report.Backend = schema.BackendYaklangReify
	o.Func = normalizeFunctionSelector(o.Func)
	if o.Mode == "" {
		o.Mode = "ssair"
	}
	if o.Func != "" && o.Address != "" {
		report.Input, _ = describe(path)
		return fail(report, schema.CodeUsage, fmt.Errorf("--func and --address are mutually exclusive"))
	}
	if (o.Address == "") != (o.Size == "") {
		report.Input, _ = describe(path)
		return fail(report, schema.CodeUsage, fmt.Errorf("--address and --size must be given together"))
	}
	switch o.Mode {
	case "asm", "lowir", "ssair", "source", "all":
	default:
		report.Input, _ = describe(path)
		return fail(report, schema.CodeUsage, fmt.Errorf("unknown lift mode %q (want asm, lowir, ssair, source or all)", o.Mode))
	}
	input, err := describe(path)
	report.Input = input
	if err != nil {
		return fail(report, schema.CodeInputNotFound, err)
	}
	info, err := detect.Classify(path)
	if err != nil {
		report.Kind, report.Format = schema.KindUnknown, "unknown"
		return fail(report, schema.CodeBackendFailed, err)
	}
	report.Kind, report.Format = info.Kind, info.Format
	if info.Kind != schema.KindNative {
		return fail(report, schema.CodeUnsupportedInput,
			fmt.Errorf("lift needs a native image, got kind=%s format=%s; use reify java for class and jar inputs", info.Kind, info.Format))
	}

	runCtx, cancel := withTimeout(ctx, o.Timeout, 10*time.Minute)
	defer cancel()

	output, backendErr := native.Lift(runCtx, path, o.Mode, native.Options{
		Format:     o.Format,
		MaxSymbols: o.MaxSymbols,
		Function:   o.Func,
		Address:    o.Address,
		Size:       o.Size,
		AsmSyntax:  o.AsmSyntax,
	})
	if output != nil {
		output.Input = input
		output.Kind, output.Format = info.Kind, fallback(output.Format, info.Format)
		report = output
	}
	if backendErr != nil {
		return fail(report, classify(backendErr), backendErr)
	}
	return deterministic(report, o)
}

// Disasm renders assembly. Default timeout: 10m.
func Disasm(ctx context.Context, path string, o Options) *schema.Report {
	report := schema.New("disasm")
	report.Backend = schema.BackendYaklangReify
	o.Func = normalizeFunctionSelector(o.Func)
	if o.Func != "" && o.Address != "" {
		report.Input, _ = describe(path)
		return fail(report, schema.CodeUsage, fmt.Errorf("--func and --address are mutually exclusive"))
	}
	if (o.Address == "") != (o.Size == "") {
		report.Input, _ = describe(path)
		return fail(report, schema.CodeUsage, fmt.Errorf("--address and --size must be given together"))
	}
	input, err := describe(path)
	report.Input = input
	if err != nil {
		return fail(report, schema.CodeInputNotFound, err)
	}
	info, err := detect.Classify(path)
	if err != nil {
		report.Kind, report.Format = schema.KindUnknown, "unknown"
		return fail(report, schema.CodeBackendFailed, err)
	}
	report.Kind, report.Format = info.Kind, info.Format
	if info.Kind != schema.KindNative {
		return fail(report, schema.CodeUnsupportedInput,
			fmt.Errorf("disasm needs a native image, got kind=%s format=%s; use reify java for class and jar inputs", info.Kind, info.Format))
	}

	runCtx, cancel := withTimeout(ctx, o.Timeout, 10*time.Minute)
	defer cancel()

	output, backendErr := native.Disasm(runCtx, path, native.Options{
		Format:     o.Format,
		MaxSymbols: o.MaxSymbols,
		Function:   o.Func,
		Address:    o.Address,
		Size:       o.Size,
		AsmSyntax:  o.AsmSyntax,
	})
	if output != nil {
		output.Input = input
		output.Kind, output.Format = info.Kind, fallback(output.Format, info.Format)
		report = output
	}
	if backendErr != nil {
		return fail(report, classify(backendErr), backendErr)
	}
	return deterministic(report, o)
}

// Java lists classes and optionally decompiles one. Default timeout: 5m.
func Java(ctx context.Context, path string, o Options) *schema.Report {
	report := schema.New("java")
	report.Backend = schema.BackendJavaJive
	o.Class = normalizeClassSelector(o.Class)
	input, err := describe(path)
	report.Input = input
	if err != nil {
		return fail(report, schema.CodeInputNotFound, err)
	}
	info, err := detect.Classify(path)
	if err != nil {
		report.Kind, report.Format = schema.KindUnknown, "unknown"
		return fail(report, schema.CodeBackendFailed, err)
	}
	report.Kind, report.Format = info.Kind, info.Format
	if info.Kind != schema.KindJava {
		return fail(report, schema.CodeUnsupportedInput,
			fmt.Errorf("java needs a .class, .jar or directory of classes, got kind=%s format=%s; use reify detect/structs for native images", info.Kind, info.Format))
	}

	runCtx, cancel := withTimeout(ctx, o.Timeout, 5*time.Minute)
	defer cancel()

	maxClasses := o.MaxClasses
	if o.Offset > 0 && maxClasses > 0 {
		maxClasses += o.Offset
	}
	output, backendErr := java.Analyze(runCtx, path, java.Options{
		Class:      o.Class,
		Source:     o.Source,
		MaxClasses: maxClasses,
	})
	if output != nil {
		output.Input = input
		output.Kind = schema.KindJava
		output.Format = fallback(output.Format, info.Format)
		report = output
	}
	if backendErr != nil {
		code := classify(backendErr)
		if strings.Contains(backendErr.Error(), "class ") && strings.Contains(backendErr.Error(), "not found") {
			code = schema.CodeClassNotFound
		}
		return fail(report, code, backendErr)
	}
	if report.Java != nil && o.Offset > 0 {
		if o.Offset >= len(report.Java.Classes) {
			report.Java.Classes = nil
		} else {
			report.Java.Classes = report.Java.Classes[o.Offset:]
		}
	}
	if o.MaxClasses > 0 && report.Java != nil && len(report.Java.Classes) > o.MaxClasses {
		report.Java.Classes = report.Java.Classes[:o.MaxClasses]
		report.MarkTruncated("java.classes")
	}
	return deterministic(report, o)
}

// normalizeFunctionSelector accepts either a symbol name or the stable
// "fn:<addr>:<name>" ID printed by the schema. The backend selects functions by
// name, so the ID is reduced to its trailing name.
func normalizeFunctionSelector(s string) string {
	if strings.HasPrefix(s, "fn:") {
		if parts := strings.SplitN(s, ":", 3); len(parts) == 3 && parts[2] != "" {
			return parts[2]
		}
	}
	return s
}

// normalizeClassSelector accepts either the dotted/internal class name or the
// stable "class:<internal/name>" ID.
func normalizeClassSelector(s string) string {
	return strings.TrimPrefix(s, "class:")
}

// ApplyDetail trims a full report for agent consumption. "full" keeps every
// section. "summary" drops lists and rendered text, keeps counts, diagnostics
// and recovered struct layouts, and records what was removed in truncated.
func ApplyDetail(report *schema.Report, detail string) *schema.Report {
	if report == nil {
		return nil
	}
	switch detail {
	case "", "full":
		report.Detail = "full"
		return report
	case "summary":
		report.Detail = "summary"
		if len(report.Symbols) > 0 {
			report.Symbols = nil
			report.MarkTruncated("symbols")
		}
		if len(report.Functions) > 0 {
			report.Functions = nil
			report.MarkTruncated("functions")
		}
		if len(report.Stack) > 0 {
			report.Stack = nil
			report.MarkTruncated("stack")
		}
		if report.Disassembly != "" {
			report.Disassembly = ""
			report.MarkTruncated("disassembly")
		}
		if report.LowIR != "" {
			report.LowIR = ""
			report.MarkTruncated("lowir")
		}
		if report.SSAIR != "" {
			report.SSAIR = ""
			report.MarkTruncated("ssair")
		}
		if report.Source != "" {
			report.Source = ""
			report.MarkTruncated("source")
		}
		if report.Java != nil {
			for index := range report.Java.Classes {
				if len(report.Java.Classes[index].Fields) > 0 || len(report.Java.Classes[index].Methods) > 0 {
					report.Java.Classes[index].Fields = nil
					report.Java.Classes[index].Methods = nil
					report.MarkTruncated("java.members")
				}
			}
		}
	}
	return report
}

func deterministic(report *schema.Report, o Options) *schema.Report {
	if o.Deterministic && report != nil && report.Stats != nil {
		report.Stats.ElapsedMS = 0
		report.Stats.LiftMS = 0
		report.Stats.RecoverMS = 0
	}
	return report
}

func describe(path string) (schema.Input, error) {
	input, err := schema.DescribeInput(path)
	if err != nil {
		return schema.Input{Path: path}, err
	}
	return input, nil
}

func withTimeout(ctx context.Context, configured, fallback time.Duration) (context.Context, context.CancelFunc) {
	duration := configured
	if duration <= 0 {
		duration = fallback
	}
	return context.WithTimeout(ctx, duration)
}

func fallback(value, other string) string {
	if value == "" || value == "unknown" {
		return other
	}
	return value
}

func noteSuffix(note string) string {
	if note == "" {
		return ""
	}
	return "; " + note
}

func classify(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return schema.CodeTimeout
	}
	if errors.Is(err, errUsage) {
		return schema.CodeUsage
	}
	return schema.CodeBackendFailed
}

var errUsage = errors.New("usage")

func fail(report *schema.Report, code string, err error) *schema.Report {
	report.Fail(code, err.Error())
	return report
}
