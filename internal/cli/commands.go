package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/wlingze/reify/internal/mcp"
	"github.com/wlingze/reify/internal/service"
	"github.com/wlingze/reify/schema"
)

func runDetect(ctx context.Context, args []string, env Env) int {
	f := newFlags("detect")
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("60s")
	format := f.Format()
	maxSymbols := f.MaxSymbols()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("detect", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("detect", env, *jsonOut, fmt.Errorf("detect requires exactly one input\nusage: reify detect <file>"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("detect", env, *jsonOut, err)
	}
	report := service.Detect(ctx, positionals[0], service.Options{
		Timeout:       duration,
		Format:        *format,
		MaxSymbols:    *maxSymbols,
		Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, env, func() { renderDetect(report, env.Stdout) })
}

func runStructs(ctx context.Context, args []string, env Env) int {
	f := newFlags("structs")
	jsonOut := f.JSON()
	timeout := f.Timeout()
	format := f.Format()
	maxSymbols := f.MaxSymbols()
	minFields := f.MinFields()
	maxStructs := f.MaxStructs()
	structName := f.Struct()
	offset := f.Offset()
	detail := f.Detail()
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
		Offset:        *offset,
		Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, env, func() { renderStructs(report, env.Stdout) })
}

func runLift(ctx context.Context, args []string, env Env) int {
	f := newFlags("lift")
	jsonOut := f.JSON()
	timeout := f.Timeout()
	format := f.Format()
	maxSymbols := f.MaxSymbols()
	mode := f.Mode()
	function := f.Func()
	address := f.Address()
	size := f.Size()
	asmSyntax := f.AsmSyntax()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("lift", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("lift", env, *jsonOut, fmt.Errorf("lift requires exactly one input\nusage: reify lift <file> --mode ssair"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("lift", env, *jsonOut, err)
	}
	report := service.Lift(ctx, positionals[0], service.Options{
		Timeout:       duration,
		Format:        *format,
		MaxSymbols:    *maxSymbols,
		Mode:          *mode,
		Func:          *function,
		Address:       *address,
		Size:          *size,
		AsmSyntax:     *asmSyntax,
		Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, env, func() { renderLift(report, env.Stdout, *mode) })
}

func runDisasm(ctx context.Context, args []string, env Env) int {
	f := newFlags("disasm")
	jsonOut := f.JSON()
	timeout := f.Timeout()
	format := f.Format()
	maxSymbols := f.MaxSymbols()
	function := f.Func()
	address := f.Address()
	size := f.Size()
	asmSyntax := f.AsmSyntax()
	detail := f.Detail()
	save := f.Save()
	deterministic := f.Deterministic()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("disasm", env, *jsonOut, err)
	}
	if len(positionals) != 1 {
		return usageFail("disasm", env, *jsonOut, fmt.Errorf("disasm requires exactly one input\nusage: reify disasm <file>"))
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("disasm", env, *jsonOut, err)
	}
	report := service.Disasm(ctx, positionals[0], service.Options{
		Timeout:       duration,
		Format:        *format,
		MaxSymbols:    *maxSymbols,
		Func:          *function,
		Address:       *address,
		Size:          *size,
		AsmSyntax:     *asmSyntax,
		Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, env, func() { renderDisasm(report, env.Stdout) })
}

func runJava(ctx context.Context, args []string, env Env) int {
	f := newFlags("java")
	jsonOut := f.JSON()
	timeout := f.Timeout()
	f.timeoutDefault("5m")
	class := f.Class()
	source := f.Source()
	maxClasses := f.MaxClasses()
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
		Offset:        *offset,
		Deterministic: *deterministic,
	})
	report = finish(report, *detail, *save)
	return emit(report, *jsonOut, env, func() { renderJava(report, env.Stdout, *verbose) })
}

func runMCP(ctx context.Context, args []string, env Env) int {
	f := newFlags("mcp")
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

func usageFail(command string, env Env, jsonOut bool, err error) int {
	report := schema.New(command)
	report.Backend = backendFor(command)
	report.Fail(schema.CodeUsage, err.Error())
	return emit(report, jsonOut, env, nil)
}

func backendFor(command string) string {
	if command == "java" {
		return schema.BackendJavaJive
	}
	return schema.BackendYaklangReify
}

func emit(report *schema.Report, jsonOut bool, env Env, render func()) int {
	if jsonOut {
		if err := writeJSON(env.Stdout, report); err != nil {
			fmt.Fprintf(env.Stderr, "reify: encode json: %v\n", err)
			return ExitInternal
		}
	} else if report.OK && render != nil {
		render()
	}
	if report.Error != nil {
		fmt.Fprintf(env.Stderr, "reify: %s: %s\n", report.Error.Code, report.Error.Message)
		return exitFor(report.Error.Code)
	}
	return ExitOK
}

func exitFor(code string) int {
	switch code {
	case schema.CodeUsage:
		return ExitUsage
	case schema.CodeInputNotFound:
		return ExitNotFound
	case schema.CodeUnsupportedInput:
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
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(report)
}
