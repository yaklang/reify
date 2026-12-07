// Package cli implements the reify command line. It parses flags, calls one
// backend, and renders the unified schema as text or JSON.
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/wlingze/reify"
)

// Exit codes are part of the CLI contract.
const (
	ExitOK          = 0
	ExitInternal    = 1
	ExitUsage       = 2
	ExitNotFound    = 3
	ExitUnsupported = 4
	ExitBackend     = 5
	ExitTimeout     = 6
)

// Env carries the streams so tests can drive the CLI without a process.
type Env struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Run executes one command and returns the process exit code.
func Run(ctx context.Context, args []string, env Env) int {
	if env.Stdin == nil {
		env.Stdin = strings.NewReader("")
	}
	if env.Stdout == nil {
		env.Stdout = io.Discard
	}
	if env.Stderr == nil {
		env.Stderr = io.Discard
	}
	if len(args) == 0 {
		printUsage(env.Stderr)
		return ExitUsage
	}
	command := args[0]
	rest := args[1:]
	switch command {
	case "help", "-h", "--help":
		printUsage(env.Stdout)
		return ExitOK
	case "version", "-v", "--version":
		if command == "version" && len(rest) > 0 && rest[0] == "--json" {
			encoder := json.NewEncoder(env.Stdout)
			encoder.SetIndent("", "  ")
			if err := encoder.Encode(reify.BuildInfo()); err != nil {
				return ExitInternal
			}
			return ExitOK
		}
		printVersion(env.Stdout)
		return ExitOK
	case "detect":
		return runDetect(ctx, rest, env)
	case "structs":
		return runStructs(ctx, rest, env)
	case "lift":
		return runLift(ctx, rest, env)
	case "disasm":
		return runDisasm(ctx, rest, env)
	case "java":
		return runJava(ctx, rest, env)
	case "mcp":
		return runMCP(ctx, rest, env)
	default:
		fmt.Fprintf(env.Stderr, "reify: unknown command %q\n\n", command)
		printUsage(env.Stderr)
		return ExitUsage
	}
}

func printVersion(w io.Writer) {
	build := reify.BuildInfo()
	fmt.Fprintf(w, "reify %s (commit %s, built %s, %s, %s)\n",
		build.Version, build.Commit, build.BuildTime, build.GoVersion, build.Platform)
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `reify - binary reverse-engineering orchestrator

Usage:
  reify <command> [flags] <input>

Commands:
  detect    identify format, architecture, language, symbols and functions
  structs   recover aggregate layouts from SSA memory facts (native images)
  lift      lift code to asm, lowir, ssair or source
  disasm    render assembly (shorthand for lift --mode asm)
  java      list classes and methods in .class/.jar, or decompile one class
  mcp       run the MCP server on stdio
  version   print the version
  help      print this help

Common flags:
  --json              print the unified JSON envelope
  --timeout DURATION  per-call deadline (default 10m; detect 60s, java 5m)

Backends:
  native ELF/PE/Mach-O/COFF/ar  -> yaklang common/yak/reify
  .class/.jar/.war/.zip         -> github.com/yaklang/javajive

Exit codes:
  0 ok, 1 internal, 2 usage, 3 input not found, 4 unsupported input,
  5 backend failure, 6 timeout
`)
}

// flags is a tiny wrapper that allows flags before and after positionals, as
// in "reify structs /bin/ls --json".
type flags struct {
	set *flag.FlagSet
}

func newFlags(name string) *flags {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.Usage = func() {}
	return &flags{set: set}
}

func (f *flags) JSON() *bool      { return f.set.Bool("json", false, "print the unified JSON envelope") }
func (f *flags) Timeout() *string { return f.set.String("timeout", "10m", "per-call deadline") }
func (f *flags) Format() *string {
	return f.set.String("format", "", "force a native loader: elf, pe, macho, coff, archive, mz")
}
func (f *flags) MaxSymbols() *int {
	return f.set.Int("max-symbols", 500, "maximum symbols in the report; 0 keeps the default, -1 removes the cap")
}
func (f *flags) MinFields() *int {
	return f.set.Int("min-fields", 0, "minimum recovered field count; 0 keeps the backend default of 2")
}
func (f *flags) MaxStructs() *int {
	return f.set.Int("max-structs", 0, "maximum recovered structures; 0 means all")
}
func (f *flags) Func() *string { return f.set.String("func", "", "select one recovered function") }
func (f *flags) Address() *string {
	return f.set.String("address", "", "start virtual address or symbol name")
}
func (f *flags) Size() *string {
	return f.set.String("size", "", "region size in bytes; requires --address")
}
func (f *flags) Mode() *string {
	return f.set.String("mode", "asm", "output mode: asm, lowir, ssair, source or all")
}
func (f *flags) AsmSyntax() *string {
	return f.set.String("asm-syntax", "intel", "assembly syntax: intel or att")
}
func (f *flags) Class() *string {
	return f.set.String("class", "", "select one Java class by binary or internal name")
}
func (f *flags) Source() *bool {
	return f.set.Bool("source", false, "decompile the selected Java class")
}
func (f *flags) MaxClasses() *int {
	return f.set.Int("max-classes", 200, "maximum Java classes to parse; 0 means all, -1 removes the cap")
}
func (f *flags) Verbose() *bool {
	return f.set.Bool("verbose", false, "print Java members in text output")
}
func (f *flags) Detail() *string {
	return f.set.String("detail", "full", "detail level: summary or full")
}
func (f *flags) Save() *string {
	return f.set.String("save", "", "write the full JSON report to this path before applying --detail")
}
func (f *flags) Struct() *string {
	return f.set.String("struct", "", "select one recovered structure by id or name")
}
func (f *flags) Offset() *int {
	return f.set.Int("offset", 0, "skip the first N structures or classes")
}
func (f *flags) Deterministic() *bool {
	return f.set.Bool("deterministic", false, "clear timing fields for byte-identical repeat runs")
}

// parse parses arguments with flags interleaved with positionals.
func (f *flags) parse(args []string) ([]string, error) {
	flagArgs := make([]string, 0, len(args))
	positionals := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--" {
			positionals = append(positionals, args[index+1:]...)
			break
		}
		if len(arg) > 1 && arg[0] == '-' {
			name := strings.TrimLeft(arg, "-")
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				name = name[:eq]
			}
			definition := f.set.Lookup(name)
			if definition == nil {
				return nil, fmt.Errorf("unknown flag %q", arg)
			}
			flagArgs = append(flagArgs, arg)
			if !isBoolFlag(definition) && !strings.Contains(arg, "=") {
				if index+1 >= len(args) {
					return nil, fmt.Errorf("flag %s needs a value", arg)
				}
				index++
				flagArgs = append(flagArgs, args[index])
			}
			continue
		}
		positionals = append(positionals, arg)
	}
	if err := f.set.Parse(flagArgs); err != nil {
		return nil, err
	}
	return positionals, nil
}

func isBoolFlag(definition *flag.Flag) bool {
	type boolFlag interface{ IsBoolFlag() bool }
	value, ok := definition.Value.(boolFlag)
	return ok && value.IsBoolFlag()
}

// timeoutDefault changes the default of --timeout before parsing. The value
// must be a valid duration.
func (f *flags) timeoutDefault(value string) {
	if definition := f.set.Lookup("timeout"); definition != nil {
		definition.DefValue = value
		_ = definition.Value.Set(value)
	}
}
