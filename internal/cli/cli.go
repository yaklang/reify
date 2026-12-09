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

	"github.com/yaklang/reify"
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
	if containsHelp(rest) {
		if text, ok := commandHelp[command]; ok {
			fmt.Fprint(env.Stdout, text)
			return ExitOK
		}
	}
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
	case "functions":
		return runFunctions(ctx, rest, env)
	case "sections":
		return runSections(ctx, rest, env)
	case "xref":
		return runXref(ctx, rest, env)
	case "extract":
		return runExtract(ctx, rest, env)
	case "constants":
		return runConstants(ctx, rest, env)
	case "constrefs":
		return runConstrefs(ctx, rest, env)
	case "java":
		return runJava(ctx, rest, env)
	case "relocs":
		return runRelocs(ctx, rest, env)
	case "dynamic":
		return runDynamic(ctx, rest, env)
	case "strings":
		return runStrings(ctx, rest, env)
	case "dump":
		return runDump(ctx, rest, env)
	case "addr2line":
		return runAddr2Line(ctx, rest, env)
	case "symbols":
		return runSymbols(ctx, rest, env)
	case "source":
		return runSource(ctx, rest, env)
	case "mcp":
		return runMCP(ctx, rest, env)
	default:
		fmt.Fprintf(env.Stderr, "reify: unknown command %q\n\n", command)
		printUsage(env.Stderr)
		return ExitUsage
	}
}

func containsHelp(args []string) bool {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}

var commandHelp = map[string]string{
	"detect": `usage: reify detect <file> [--json] [--loader F] [--max-symbols N] [--symbols-offset N] [--detail full|body|summary]

Identify a native image and report format, architecture, language, symbols,
sections and the recovered function table.
`,
	"structs": `usage: reify structs <file> [--json] [--min-fields N] [--max-structs N] [--struct NAME] [--offset N]

Recover aggregate layouts from SSA memory facts.
`,
	"lift": `usage: reify lift <file> [--mode asm|lowir|ssair|source|all] [--func NAME|--address A --size N]
                   [--section NAME] [--callees] [--callers] [--class-scope [--class-scope-limit N]]
                   [--strict-boundary] [--detail full|body|summary] [--json]

Render one representation layer. With --func only that function body is parsed;
--callees, --callers and --class-scope add metadata to related_functions and do
not parse another body. A heuristic boundary is extended to the next trusted
start unless --strict-boundary is set.
`,
	"disasm": `usage: reify disasm <file> [--func NAME|--address A --size N] [--strict-boundary] [--detail full|body|summary] [--json]

Render assembly. --func sub_0x<addr> selects a recovered boundary.
`,
	"functions": `usage: reify functions <file> [--filter TEXT] [--limit N] [--offset N] [--json]

List recovered function boundaries, including .eh_frame entries a stripped
symbol table does not carry. --limit -1 prints all.
`,
	"sections": `usage: reify sections <file> [--name NAME] [--exec] [--json]

List image sections with vaddr, file offset, sizes, flags, executable and
file_backed facts.
`,
	"xref": `usage: reify xref <file> --address 0xADDR[,0xADDR...] [--max-refs N]
                    [--relocations] [--data-pointers] [--got] [--progress=false] [--json]

List direct references to the requested image addresses. Hits carry the
containing function and a confidence of exact or heuristic. Progress is printed
to stderr by default.
`,
	"constants": `usage: reify constants <file> --value VALUE [--kind KIND] [--min-len N] [--max-len N]
                        [--section NAME] [--encoding utf8|ascii|utf16le|utf16be]
                        [--case-sensitive=false] [--substring] [--limit N] [--offset N]
                        [--max-raw-bytes N] [--max-preview N] [--json]

Search one exact value (or a substring) in file-backed sections. Kinds reuse
extract: string_c, string_fixed, bytes, u8/u16/u32/u64, i8/i16/i32/i64, f32,
f64, ptr. Matches carry address, file offset, section, preview, raw_hex and a
same-value group id.
`,
	"constrefs": `usage: reify constrefs <file> --address 0xADDR [--max-refs N] [--json]

Find references to a constant address through the same xref scan. Relocations,
GOT/PLT slots and data pointers are enabled by default. Output is the xref
structure: from_address, function_address, function_name, instruction, ref_type,
section and confidence.
`,
	"extract": `usage: reify extract <file> --addr 0xADDR [--kind KIND] [--size N] [--max-bytes N]
                     [--endian auto|little|big] [--file-offset] [--json]

Decode one typed value at a virtual address or file offset. Kinds:
string_c, string_fixed, bytes, u8/u16/u32/u64, i8/i16/i32/i64, f32, f64,
ptr, cstr_ptr. Address errors are reported as E_ADDR_UNMAPPED,
E_ADDR_OUT_OF_RANGE or E_TRUNCATED.
`,
	"relocs": `usage: reify relocs <file> [--format json|table|text] [--fields F] [--filter K=V] [--jq EXPR] [--json]

List loader relocations: address, type, symbol, value and section.
`,
	"dynamic": `usage: reify dynamic <file> [--format json|table|text] [--fields F] [--filter K=V] [--jq EXPR] [--json]

List dynamic dependencies (DT_NEEDED) and dynamic symbols.
`,
	"strings": `usage: reify strings <file> [--min-len N] [--section NAME ...] [--encoding ascii|utf8|utf16le|utf16be]
                       [--format json|table|text] [--fields F] [--filter K=V] [--jq EXPR] [--json]

Extract printable runs with address, file offset, section, length and encoding.
`,
	"dump": `usage: reify dump <file> [--section NAME | --addr A --size N] [--max-bytes N]
                    [--format json|table|text] [--fields F] [--filter K=V] [--jq EXPR] [--json]

Render a section or address range as 16-byte hex rows with ASCII.
`,
	"addr2line": `usage: reify addr2line <file> --addr 0xADDR [--format json|table|text] [--jq EXPR] [--json]

Map an address through DWARF line tables. Without debug info the answer carries
E_NO_DEBUG_INFO instead of a fabricated file and line.
`,
	"symbols": `usage: reify symbols <file> [--max-symbols N] [--symbols-offset N] [--fields F] [--filter K=V] [--jq EXPR] [--json]

List symbols, including dynamic symbols and demangled C++ names.
`,
	"source": `usage: reify source <file> --func NAME|--address A --size N [--detail body|summary] [--json]

Lift one function to pseudo-C reconstructed from SSA. Alias for lift --mode source.
`,
	"java": `usage: reify java <file.class|file.jar|dir> [--class NAME] [--source] [--max-classes N] [--offset N] [--verbose] [--json]
`,
	"mcp": `usage: reify mcp

Run the MCP stdio server.
`,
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
  functions list recovered function boundaries (symbols, .eh_frame, scan)
  symbols   list symbols with address, size, kind and demangled name
  sections  list image sections with vaddr, offset, flags and permissions
  xref      list direct references to an address
  extract   decode one typed value (string, integer, float, pointer) at an address
  constants search a string or numeric constant across sections
  constrefs find references to a constant address (xref with reloc/GOT/data sources)
  strings   extract printable string runs with addresses
  relocs    list loader relocations
  dynamic   list dynamic dependencies and symbols
  dump      dump a section or range as hex and ASCII
  addr2line map an address through DWARF line info
  source    lift one function to pseudo-C (alias: lift --mode source)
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
	command      string
	set          *flag.FlagSet
	fields       *string
	filters      stringList
	outputFormat *string
	sortField    *string
	jq           *string
	limit        *int
	offset       *int
}

func newFlags(name string) *flags {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.Usage = func() {}
	f := &flags{command: name, set: set}
	f.fields = set.String("fields", "", "comma-separated field projection for list records")
	set.Var(&f.filters, "filter", "keep records matching key=value, key!=value, key>=value, key<=value, key contains value, or a bare substring; repeatable")
	f.outputFormat = set.String("format", "json", "output format: json, table or text")
	f.sortField = set.String("sort", "", "sort the primary list by field[:asc|desc]")
	f.jq = set.String("jq", "", "apply a jq expression after filter and fields, for example '.sections[] | .name'")
	f.limit = set.Int("limit", 200, "cap the primary list; 0 keeps 200, -1 means all")
	if name == "detect" || name == "symbols" {
		*f.limit = -1
	}
	f.offset = set.Int("offset", 0, "skip the first N records of the primary list")
	return f
}

func (f *flags) JSON() *bool      { return f.set.Bool("json", false, "print the unified JSON envelope") }
func (f *flags) Timeout() *string { return f.set.String("timeout", "10m", "per-call deadline") }
func (f *flags) Loader() *string {
	return f.set.String("loader", "", "force a native loader: elf, pe, macho, coff, archive, mz")
}
func (f *flags) MaxSymbols() *int {
	return f.set.Int("max-symbols", 500, "maximum symbols in the report; 0 keeps the default, -1 removes the cap")
}
func (f *flags) SymbolsOffset() *int {
	return f.set.Int("symbols-offset", 0, "skip the first N symbols before the cap applies")
}
func (f *flags) Limit() *int { return f.limit }

func (f *flags) Filter() *stringList { return &f.filters }
func (f *flags) Addr() *string {
	return f.set.String("addr", "", "virtual address or file offset to decode")
}
func (f *flags) Kind() *string {
	return f.set.String("kind", "string_c", "extract kind: string_c, string_fixed, bytes, u8/u16/u32/u64, i8/i16/i32/i64, f32, f64, ptr, cstr_ptr")
}
func (f *flags) MaxBytes() *uint64 {
	return f.set.Uint64("max-bytes", 0, "bound a string read; 0 uses 256")
}
func (f *flags) Endian() *string {
	return f.set.String("endian", "auto", "numeric byte order: auto, little or big")
}
func (f *flags) FileOffset() *bool {
	return f.set.Bool("file-offset", false, "read --addr as a file offset instead of a virtual address")
}
func (f *flags) Data() *string {
	return f.set.String("data", "inline", "data sections: inline or external (external requires --save)")
}
func (f *flags) StrictBoundary() *bool {
	return f.set.Bool("strict-boundary", false, "keep a heuristic boundary size instead of extending it")
}
func (f *flags) Section() *string {
	return f.set.String("section", "", "decode one named executable section")
}
func (f *flags) Callers() *bool {
	return f.set.Bool("callers", false, "append the direct callers of --func")
}
func (f *flags) Callees() *bool {
	return f.set.Bool("callees", false, "append the direct callees of --func")
}
func (f *flags) ClassScope() *bool {
	return f.set.Bool("class-scope", false, "append every method of the selected C++ class")
}
func (f *flags) ClassScopeLimit() *int {
	return f.set.Int("class-scope-limit", 0, "bound the methods --class-scope appends")
}
func (f *flags) Fast() *bool {
	return f.set.Bool("fast", false, "skip the whole-program pre-pass")
}
func (f *flags) Workers() *int {
	return f.set.Int("workers", 0, "bound parallel batch workers")
}
func (f *flags) SectionName() *string {
	return f.set.String("name", "", "keep only the named section")
}
func (f *flags) ExecOnly() *bool {
	return f.set.Bool("exec", false, "keep only executable sections")
}
func (f *flags) MaxRefs() *int {
	return f.set.Int("max-refs", 0, "cap the number of xref hits")
}

func (f *flags) Value() *string {
	return f.set.String("value", "", "constant value to search: text, decimal or 0x hex")
}

func (f *flags) MinLen() *uint64 {
	return f.set.Uint64("min-len", 0, "minimum matched value size in bytes")
}

func (f *flags) MaxLen() *uint64 {
	return f.set.Uint64("max-len", 0, "maximum matched value size in bytes")
}

func (f *flags) Sections() *stringList {
	values := &stringList{}
	f.set.Var(values, "section", "restrict a constant search to this section; repeatable")
	return values
}

func (f *flags) Encoding() *string {
	return f.set.String("encoding", "utf8", "string encoding: utf8, ascii, utf16le or utf16be")
}

func (f *flags) CaseSensitive() *bool {
	return f.set.Bool("case-sensitive", true, "match string case exactly")
}

func (f *flags) Substring() *bool {
	return f.set.Bool("substring", false, "match the value as a substring instead of the whole value")
}

func (f *flags) MaxRawBytes() *uint64 {
	return f.set.Uint64("max-raw-bytes", 0, "bound raw_hex; 0 uses 64")
}

func (f *flags) MaxPreview() *uint64 {
	return f.set.Uint64("max-preview", 0, "bound preview text; 0 uses 80")
}

func (f *flags) Progress() *bool {
	return f.set.Bool("progress", true, "print scan progress to stderr")
}

func (f *flags) Relocations() *bool {
	return f.set.Bool("relocations", false, "include relocation-table references in xref")
}

func (f *flags) DataPointers() *bool {
	return f.set.Bool("data-pointers", false, "include pointer-sized data references in xref")
}

func (f *flags) GOT() *bool {
	return f.set.Bool("got", false, "include GOT/PLT slot references in xref")
}

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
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
func (f *flags) Offset() *int { return f.offset }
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
