// Package reify is the public facade for the reify binary reverse-engineering
// orchestrator.
//
// It does not parse or decompile anything itself. Native images go to
// github.com/yaklang/yaklang/common/yak/reify; Java class files go to
// github.com/yaklang/javajive. This package classifies the input, chooses a
// backend, applies limits, and returns one stable JSON envelope.
//
//	report, err := reify.Structs(ctx, "/bin/ls", reify.Options{})
//	if err != nil {
//		var reifyErr *reify.Error
//		if errors.As(err, &reifyErr) {
//			log.Println(reifyErr.Code, reifyErr.Report.Diagnostics)
//		}
//	}
package reify

import (
	"context"
	"fmt"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/yaklang/reify/internal/service"
	"github.com/yaklang/reify/schema"
)

// Report is the unified answer returned by every entry point.
type Report = schema.Report

// Struct, Field, Function, Symbol, Diagnostic and JavaResult are re-exported so
// a caller can use the facade without importing schema.
type (
	Struct     = schema.Struct
	Field      = schema.Field
	StackVar   = schema.StackVar
	Function   = schema.Function
	Symbol     = schema.Symbol
	Diagnostic = schema.Diagnostic
	JavaResult = schema.JavaResult
	JavaClass  = schema.JavaClass
	JavaMember = schema.JavaMember
)

// Error is a structured backend or usage failure. Report is always non-nil and
// carries the same code plus diagnostics.
type Error struct {
	Code    string
	Message string
	Report  *Report
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Options controls one call. Zero values select the documented defaults.
type Options struct {
	// Timeout bounds the backend call; 0 selects the command default.
	Timeout time.Duration
	// Format forces a native loader: elf, pe, macho, coff, archive or mz.
	Format string
	// MaxSymbols caps the symbol list. 0 keeps 500; -1 removes the cap.
	MaxSymbols int
	// MinFields is the smallest recovered aggregate. 0 keeps the backend
	// default of 2.
	MinFields int
	// MaxStructs caps the struct list; 0 means all.
	MaxStructs int
	// Function, Address and Size select one lift or disassembly region.
	Function string
	Address  string
	Size     string
	// Mode is asm, lowir, ssair, source or all. Empty means ssair.
	Mode string
	// AsmSyntax is intel or att.
	AsmSyntax string
	// Class selects one Java class; Source decompiles it.
	Class      string
	Source     bool
	MaxClasses int
	// Struct filters recovered structures by ID or name.
	Struct string
	// Offset skips the first N structures or classes.
	Offset int
	// Detail is summary or full. Empty means full.
	Detail string
	// Deterministic clears timing fields so equal inputs give equal JSON.
	Deterministic bool
}

func options(o Options) service.Options {
	return service.Options{
		Timeout:       o.Timeout,
		Format:        o.Format,
		MaxSymbols:    o.MaxSymbols,
		MinFields:     o.MinFields,
		MaxStructs:    o.MaxStructs,
		Func:          o.Function,
		Address:       o.Address,
		Size:          o.Size,
		Mode:          o.Mode,
		AsmSyntax:     o.AsmSyntax,
		Class:         o.Class,
		Source:        o.Source,
		MaxClasses:    o.MaxClasses,
		Struct:        o.Struct,
		Offset:        o.Offset,
		Deterministic: o.Deterministic,
	}
}

func detail(report *Report, o Options) *Report {
	return service.ApplyDetail(report, o.Detail)
}

// Detect classifies an input and reports format, architecture, language,
// symbols and functions.
func Detect(ctx context.Context, path string, o Options) (*Report, error) {
	return result(detail(service.Detect(ctx, path, options(o)), o))
}

// Structs asks the native backend to recover aggregate layouts from a native image.
func Structs(ctx context.Context, path string, o Options) (*Report, error) {
	return result(detail(service.Structs(ctx, path, options(o)), o))
}

// Lift renders asm, LowIR, SSAIR or pseudo source.
func Lift(ctx context.Context, path string, o Options) (*Report, error) {
	return result(detail(service.Lift(ctx, path, options(o)), o))
}

// Disasm renders assembly for a whole image, one function or an address range.
func Disasm(ctx context.Context, path string, o Options) (*Report, error) {
	return result(detail(service.Disasm(ctx, path, options(o)), o))
}

// Java lists classes in a .class, archive or directory, and optionally
// decompiles one selected class.
func Java(ctx context.Context, path string, o Options) (*Report, error) {
	return result(detail(service.Java(ctx, path, options(o)), o))
}

func result(report *Report) (*Report, error) {
	if report == nil {
		return nil, &Error{Code: schema.CodeInternal, Message: "backend returned no report"}
	}
	if report.OK {
		return report, nil
	}
	code := schema.CodeInternal
	message := "reify failed"
	if report.Error != nil {
		code = report.Error.Code
		message = report.Error.Message
	}
	return report, &Error{Code: code, Message: message, Report: report}
}

// Build describes the running binary. Version, Commit and BuildTime are set
// through -ldflags at release time; the vcs settings of go build fill Commit
// and BuildTime for a local checkout.
type Build struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"build_time"`
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
}

// Version is the semantic version. Release builds override it.
var Version = "0.1.0"

// Commit and BuildTime are overridden by release builds.
var (
	Commit    = ""
	BuildTime = ""
)

// BuildInfo returns the version, commit, build time, Go version and target
// platform of the running binary.
func BuildInfo() Build {
	commit, built := Commit, BuildTime
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				if commit == "" {
					commit = setting.Value
				}
			case "vcs.time":
				if built == "" {
					built = setting.Value
				}
			}
		}
	}
	if commit == "" {
		commit = "unknown"
	}
	if built == "" {
		built = "unknown"
	}
	return Build{
		Version:   Version,
		Commit:    commit,
		BuildTime: built,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
}
