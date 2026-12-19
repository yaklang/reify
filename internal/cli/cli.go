// Package cli implements the reify command line. It parses flags, calls one
// backend, and renders the unified schema as text or JSON.
package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	cli "github.com/yaklang/urfavecli"

	"github.com/yaklang/reify"
	"github.com/yaklang/reify/internal/command"
	"github.com/yaklang/reify/internal/service"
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
	ctx    context.Context
}

// Run executes one command and returns the process exit code.
func Run(ctx context.Context, args []string, env Env) int {
	if ctx == nil {
		ctx = context.Background()
	}
	env.ctx = ctx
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
	// Common flags are advertised as global. Accept them before the command
	// and move them after it, where the per-command parser sees them.
	common := make([]string, 0, 2)
	for len(args) > 0 {
		switch {
		case args[0] == "--json" || args[0] == "--hex" || strings.HasPrefix(args[0], "--hex="):
			common = append(common, args[0])
			args = args[1:]
		case args[0] == "--no-cache" || args[0] == "--refresh" || args[0] == "--cache-status":
			common = append(common, args[0])
			args = args[1:]
		case strings.HasPrefix(args[0], "--store="):
			common = append(common, args[0])
			args = args[1:]
		case args[0] == "--store" && len(args) > 1:
			common = append(common, args[0], args[1])
			args = args[2:]
		case strings.HasPrefix(args[0], "--timeout="):
			common = append(common, args[0])
			args = args[1:]
		case args[0] == "--timeout" && len(args) > 1:
			common = append(common, args[0], args[1])
			args = args[2:]
		case strings.HasPrefix(args[0], "--loader="),
			strings.HasPrefix(args[0], "--arch="),
			strings.HasPrefix(args[0], "--bits="),
			strings.HasPrefix(args[0], "--base-addr="):
			common = append(common, args[0])
			args = args[1:]
		case (args[0] == "--loader" || args[0] == "--arch" || args[0] == "--bits" || args[0] == "--base-addr") && len(args) > 1:
			common = append(common, args[0], args[1])
			args = args[2:]
		default:
			goto commandReady
		}
	}
commandReady:
	if len(args) == 0 {
		printUsage(env.Stderr)
		return ExitUsage
	}
	command := args[0]
	rest := append(common, args[1:]...)
	ctx = service.WithCacheOptions(ctx, parseCacheOptions(command, rest))
	if containsHelp(rest) {
		if text, ok := commandHelp[command]; ok {
			fmt.Fprint(env.Stdout, formatCommandHelp(command, text))
			return ExitOK
		}
	}
	switch command {
	case "help", "-h", "--help":
		printUsage(env.Stdout)
		return ExitOK
	case "version", "-v", "--version":
		if len(rest) > 0 {
			if command == "version" && len(rest) == 1 && rest[0] == "--json" {
				encoder := json.NewEncoder(env.Stdout)
				encoder.SetIndent("", "  ")
				if err := encoder.Encode(reify.BuildInfo()); err != nil {
					return ExitInternal
				}
				return ExitOK
			}
			fmt.Fprintf(env.Stderr, "reify: usage_error: unknown flag or argument %q for %s\n", rest[0], command)
			return ExitUsage
		}
		printVersion(env.Stdout)
		return ExitOK
	case "detect":
		return runDetect(ctx, rest, env)
	case "entry":
		return runEntry(ctx, rest, env)
	case "calls":
		return runCalls(ctx, rest, env)
	case "verify":
		return runVerify(ctx, rest, env)
	case "table":
		return runTable(ctx, rest, env)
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
	case "explain":
		return runExplain(ctx, rest, env)
	case "extract":
		return runExtract(ctx, rest, env)
	case "search":
		return runSearch(ctx, rest, env, "search")
	case "constants":
		return runSearch(ctx, rest, env, "constants")
	case "java":
		return runJava(ctx, rest, env)
	case "batch":
		return runBatch(ctx, rest, env)
	case "project":
		return runProject(ctx, rest, env)
	case "relocs":
		return runRelocs(ctx, rest, env)
	case "dynamic":
		return runDynamic(ctx, rest, env)
	case "strings":
		return runStrings(ctx, rest, env)
	case "dump":
		return runDump(ctx, rest, env)
	case "debuglink":
		return runDebuglink(ctx, rest, env)
	case "imports":
		return runImports(ctx, rest, env)
	case "addr2line":
		return runAddr2Line(ctx, rest, env)
	case "symbols":
		return runSymbols(ctx, rest, env)
	case "source":
		return runSource(ctx, rest, env)
	case "trace":
		return runTrace(ctx, rest, env)
	case "mcp":
		return runMCP(ctx, rest, env)
	default:
		fmt.Fprintf(env.Stderr, "reify: unknown command %q; no action was performed. Run 'reify --help' for the command list.\n\n", command)
		printUsage(env.Stderr)
		return ExitUsage
	}
}

func containsHelp(args []string) bool {
	// Respect `--` end-of-flags and do not hijack `-h`/`--help` when passed as
	// the argument value of a value-taking flag such as `--match -h`.
	skipNext := false
	for _, arg := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if arg == "--" {
			return false
		}
		if arg == "-h" || arg == "--help" {
			return true
		}
		if strings.HasPrefix(arg, "--") && !strings.Contains(arg, "=") {
			switch arg {
			case "--func", "--class", "--match", "--match-regex", "--filter", "--fields",
				"--format", "--output", "--save", "--store", "--timeout", "--jq",
				"--sort", "--addr", "--section", "--symbol", "--debug-file", "--file",
				"--value", "--used-by", "--dir", "--glob", "--jdk-version", "--target-jdk":
				skipNext = true
			}
		}
	}
	return false
}

var commandHelp = map[string]string{
	"entry": `usage: reify entry <file> [--json] [--debug-file PATH|auto]

Recover the process entry stub, the resolved __libc_start_main call, the main
candidate and the argument registers at the call site. For one function's
boundary confidence use functions --check-boundary.
`,
	"calls": `usage: reify calls <file> [--func NAME|@0xADDR|--addr 0xADDR | --all] [--reverse]
                     [--direction callers|callees|both] [--depth N] [--json]

List decoded call edges. --depth counts hops and 0 walks every hop; --reverse
walks callers; --all returns the whole graph. For references to an address or a
string use xref; calls answers callers and callees.

calls[] fields (every edge uses these names; absent keys omitted):
  caller        address of the function that contains the call site
  caller_name   caller symbol or recovered name
  callee        direct target address; absent for an unresolved slot call
  callee_name   callee symbol, import name or recovered name
  site          address of the call instruction
  site_offset   file offset of the call instruction; pass it to dump or
                extract with --file-offset
  kind          "call" for a direct call, "import" for a slot call
  resolved      true when the edge has a target address; a named import
                whose address lives in its slot only at run time is false
  instruction   decoded call instruction text
  depth         hops from the focus; absent when --all returns the graph
  indirect      true when the call goes through a memory slot
  slot          address of that GOT/PLT slot
`,
	"table": `usage: reify table <file> --addr 0xADDR --stride N --count N --field NAME:TYPE@OFFSET [--field ...] [--resolve-relocations] [--json]

Decode a fixed-stride array. Types: u8/i8/u16/i16/u32/i32/u64/i64, ptr, string.
`,
	"verify": `usage: reify verify <file> --addr 0xADDR [--debug-file PATH|auto] [--json]

Read one address through virtual-address and file-offset paths, check the
owning function boundary and line table, and return each comparison.
`,
	"detect": `usage: reify detect <file|--file PATH> [--json] [--loader F] [--max-symbols N] [--symbols-offset N] [--detail full|body|summary]

Identify a native image and report format, architecture, language, entry,
ELF header fields (e_entry/e_phoff/e_shoff...), symbols, sections and the
recovered function table. On ELF, stripped is true when the original file
has no SHT_SYMTAB (a lone .dynsym still counts) and interpreter is the
PT_INTERP loader path, empty for a static image. --limit defaults to 4096 for
detect (pass --limit -1 for all).
`,
	"structs": `usage: reify structs <file> [--func NAME|0xADDR | --addr 0xADDR [--callees]]
                    [--json] [--min-fields N] [--max-structs N] [--struct NAME] [--offset N]
                    [--detail summary|full]

Recover aggregate layouts from SSA memory facts. The default whole-image answer
is bounded; diagnostics name the budget and partial is true. --func and --addr
recover only the containing function, optionally with --callees. --detail
summary (default) omits internal member ids; --detail full adds them and is
honoured by --json.
`,
	"lift": `usage: reify lift <file> [--mode asm|lowir|ssair|source|all] [--func NAME|--address A --size N]
                   [--section NAME] [--callees] [--callers] [--class-scope [--class-scope-limit N]]
                   [--code-only] [--line-addresses] [--strict-boundary] [--detail full|body|summary] [--json]

Render one representation layer. With --func only that function body is parsed;
--callees, --callers and --class-scope add metadata to related_functions and do
not parse another body. --code-only drops inline data initializers from source.
A heuristic boundary is extended to the next trusted start unless
--strict-boundary is set. Every source function carries an ABI comment with the
calling convention, argument registers/stack slots and widths, and the return
register; --line-addresses appends the first machine address of each line.
`,
	"trace": `usage: reify trace <file> --addr 0xADDR [--json]
       reify trace <file> --func NAME|0xADDR --line N [--code-only] [--store DIR] [--json]

Trace one address or one pseudo-source line back to machine bytes.
--addr reports the instruction encoding, file offset, owning function and
section. --func/--line reads the cached source render and reports every
instruction behind that line; --refresh re-renders it. --code-only selects
body-only line numbering. Without it, trace retries the code-only render when
the plain line is a declaration; a label or blank line resolves to the next
emitting line. A source cached before the sourcemap layer existed is rebuilt,
not returned as an empty instruction list.
`,
	"disasm": `usage: reify disasm <file|--file PATH> [--func NAME|0xADDR|@0xADDR | --addr|--address A [--size N] | --range A-B | --funcs A,B | --func-file PATH | --all]
                   [--annotate calls,imports,strings] [--annotate-only]
                   [--lines A-B | --offset N --limit N] [--strict-boundary]
                   [--detail full|body|summary]
                   [--format text|json|tsv|table] [--fields F] [--json]

Render assembly. The default output is text; JSON adds instructions[] with
address, file_offset, bytes, text, target and target_kind. --range accepts
START:END or START-END and clamps at the containing section end. --annotate
resolves direct calls, relocation-backed imports and string targets.
--annotate-only emits annotation rows without unannotated instructions.
--lines and --offset/--limit page the rendered text by body line, and page
instructions[] the same way for --json. --lines is 1-based and inclusive;
"A-" runs to the last line and "-B" starts at line 1.
--funcs takes a comma-separated list; every instruction carries function and
function_name, and text output starts each block with a "; function" header.
--func accepts a symbol name, a bare 0xADDR or @0xADDR. --addr alone renders
the recovered function that contains the address; --size then narrows the
range. --addr and --address are synonyms on every command that takes an
address.
`,
	"functions": `usage: reify functions <file> [--filter TEXT] [--limit N] [--offset N]
                          [--check-boundary] [--addr 0xADDR] [--json]

List recovered function boundaries, including .eh_frame entries a stripped
symbol table does not carry. Default --limit is 200; 0 also means 200; -1 prints
all. The output sets stats.truncated_functions when the list is cut.
--check-boundary adds boundary_issues for overlap, zero size and duplicates;
with --addr it keeps only the issue starting at that boundary. Without
--check-boundary, --addr returns the one function that contains the address.
For the entry -> __libc_start_main -> main chain use entry.
`,
	"sections": `usage: reify sections <file> [--name NAME] [--exec] [--json]

List image sections with vaddr, file offset, sizes, flags, executable and
file_backed facts. size is the declared section size (ELF sh_size, readelf's
Size column); it equals memory_size and stays nonzero for .bss.
`,
	"explain": `usage: reify explain <file> --addr 0xADDR [--json]

Merge the containing function, section, symbols, direct xrefs and assembly for
one address. Loads the image once; useful before a manual join of five commands.
`,
	"xref": `usage: reify xref <file> --address 0xADDR[,0xADDR...] [--addresses LIST] [--addrs-file PATH]
                    [--addr 0xADDR] [--sources insn,reloc,got,data] [--max-refs N]
                    [--progress=false] [--json]

Search direct references to one or more image addresses. --addresses accepts a
comma list; --addrs-file reads one address per line (use @PATH too). All sources
are on by default: instructions, relocations, GOT/PLT slots and data pointers.
Every answer contains coverage: requested/mapped/matched targets, sources,
scanned sections/bytes, complete, truncated and a note. complete=true with 0
hits means the selected sources were scanned and found no direct reference.
Hits carry the containing function and an exact/heuristic confidence. For the
caller/callee graph use calls; xref answers references to an address or value.
Each record uses from/to (aliases from_address/to_address); there is no address
field. Read it as .xrefs[0].from and use --hex to print 0x strings.
`,
	"constants": `usage: reify constants <file> --value VALUE [--kind KIND] [--min-len N] [--max-len N]
                        [--section NAME] [--encoding utf8|ascii|utf16le|utf16be]
                        [--case-sensitive=false] [--substring] [--around N]
                        [--limit N] [--offset N] [--max-raw-bytes N] [--max-preview N] [--json]

Find one value in file-backed sections. This is the legacy name of search and
shares its implementation and report field. Kinds reuse extract: string_c,
string_fixed, bytes, u8/u16/u32/u64, i8/i16/i32/i64, f32, f64, ptr. Matches
carry address, file offset, section, preview, raw_hex and a same-value group id.
--around N adds a hex/ASCII context window before and after each match. Default
--limit is 200; -1 prints all matches.
`,

	"extract": `usage: reify extract <file> (--addr 0xADDR | --addresses LIST | --addrs-file PATH | --section NAME)
                     [--kind KIND] [--size N] [--max-bytes N] [--context N]
                     [--endian auto|little|big] [--file-offset] [--json]

Decode one typed value or a batch. --addr --size is the range form; --section
starts at the named section; --addresses/--addrs-file load the image once and
fill extracts[]. --context N adds before/after hex and ASCII windows. Kinds:
string_c, string_fixed, bytes, u8/u16/u32/u64, i8/i16/i32/i64, f32, f64,
ptr, cstr_ptr. Address errors are reported as E_ADDR_UNMAPPED,
E_ADDR_OUT_OF_RANGE or E_TRUNCATED. Every record repeats the decoded value in
value and keeps the typed field (string_value, uint_value, int_value,
float_value or pointer_value), so --jq '.extracts[0].value' works for any kind.
`,
	"relocs": `usage: reify relocs <file> [--limit N] [--offset N] [--format json|table|tsv|text]
                    [--fields F] [--filter K=V] [--jq EXPR] [--json]

List loader relocations: address, type, symbol, value and section.
Default --limit is 200; use --limit -1 for all. The answer sets stats.returned,
stats.limit and truncated when the page is cut.
`,
	"dynamic": `usage: reify dynamic <file> [--reachability] [--format json|table|tsv|text] [--fields F] [--filter K=V] [--jq EXPR] [--json]

List dynamic dependencies (DT_NEEDED) and dynamic symbols. --reachability joins
every import with decoded call sites in reachability[]; --limit and --offset
page both lists.
`,
	"strings": `usage: reify strings <file> [--min-len N] [--section NAME ...] [--encoding ascii|utf8|utf16le|utf16be]
                       [--count] [--used-by TEXT] [--with-refs] [--address-range A-B]
                       [--format json|table|tsv|text] [--fields F] [--filter K=V] [--jq EXPR] [--json]

Enumerate printable runs with address, file offset, section, length and encoding.
--min-len, --section, --encoding and --address-range bound the enumeration;
--used-by keeps runs referenced by one function and --with-refs attaches the
referencing instructions. To find a value by content use reify search <file>
--value VALUE; search also covers integers, bytes and pointers.
`,
	"search": `usage: reify search <file> --value VALUE [--kind KIND] [--substring|--regex]
                      [--min-len N] [--max-len N] [--section NAME]
                      [--encoding utf8|ascii|utf16le|utf16be] [--case-sensitive=false]
                      [--around N] [--with-refs] [--limit N] [--offset N]
                      [--max-raw-bytes N] [--max-preview N] [--json]

Find a constant by value: strings, bytes, integers, floats or pointers. Kinds
reuse extract: string_c, string_fixed, bytes, u8/u16/u32/u64, i8/i16/i32/i64,
f32, f64, ptr. --substring matches anywhere; --regex treats --value as a Go
regular expression (string kinds only). The report field is constants[].
To enumerate every printable string instead, use reify strings; search is the
only by-value entry and covers strings, bytes, integers, floats and pointers.
`,
	"imports": `usage: reify imports <file> [--with-plt] [--limit N] [--offset N] [--format json|table|tsv|text]
                    [--fields F] [--filter K=V] [--jq EXPR] [--json]

List dynamic imports, deduplicated by name. Each record carries the PLT stub
and GOT slot when the loader resolves them; --with-plt also scans recovered PLT
boundaries and sorts PLT hits first. Default --limit is 200.
`,
	"debuglink": `usage: reify debuglink <file> [--verify] [--format json|table|tsv|text]
                       [--fields F] [--filter K=V] [--jq EXPR] [--json]

Report the .gnu_debuglink name and CRC. --verify locates the referenced file
and compares its CRC32.
`,
	"dump": `usage: reify dump <file|--file PATH> [--section NAME | --addr|--address A --size N] [--file-offset] [--max-bytes N]
                    [--format json|table|tsv|text] [--fields F] [--filter K=V] [--jq EXPR] [--json]

Render a section or address range as 16-byte hex rows with ASCII. One of
--section, --addr or --address is required. --size needs an address.
--file-offset reads --addr as a raw file offset, so a container header or a
section-name table is readable even when it has no virtual address.
`,
	"addr2line": `usage: reify addr2line <file> --addr 0xADDR [--format json|table|tsv|text] [--jq EXPR] [--json]

Map an address through DWARF line tables. Without debug info the answer carries
E_NO_DEBUG_INFO instead of a fabricated file and line.
`,
	"symbols": `usage: reify symbols <file> [--max-symbols N] [--symbols-offset N] [--fields F] [--filter K=V] [--jq EXPR] [--json]

List symbols, including dynamic symbols and demangled C++ names.
`,
	"source": `usage: reify source <file> --func NAME|--address A --size N [--data inline|external --save PATH]
                     [--code-only] [--line-addresses] [--sourcemap] [--detail body|summary] [--format text|json] [--json]

Render one function as pseudo-C reconstructed from SSA. The same lift engine
serves lift --mode source; this entry sets the mode and defaults to text output.
Use --data external --save to keep data blobs out of the C file. --code-only
replaces every inline data initializer with a one-line note. --line-addresses
appends the machine address of each rendered line. The ABI comment above each
function gives the calling convention, argument registers or stack slots and
widths, and the return register. --detail body drops
inline data as well. --sourcemap maps every emitted line to LowIR instructions
(id, address, size, file_offset, bytes, section); a cached report from before
the sourcemap layer returns sourcemap.available=false with a reason.
`,
	"java": `usage: reify java <file.class|file.jar|dir> [--class NAME] [--source] [--max-classes N] [--offset N] [--verbose] [--json]
`,
	"batch": `usage: reify batch [--file PATH] [--fail-fast] [--max-requests N] [--hex] [--jq EXPR] [--jq-lines EXPR] [--json]

Run several reify commands in one process. Requests come from --file or stdin.
Accepted forms: a JSON array, one request per line (JSONL), or {"requests": [...]}.
Each request is {"id": "...", "args": ["sections", "/bin/ls", "--hex"]} or a bare
args array. results[i].report is the exact envelope the single command produces.
Exit code is 0 when every request succeeds, 2 for malformed input, and 5 when
any request fails; --fail-fast marks later requests skipped.
`,
	"project": `usage: reify project create <binary> [--store DIR] [--json]
       reify project list [--store DIR] [--limit N] [--offset N] [--json]
       reify project stats [id] [--store DIR] [--json]
       reify project gc [id] [--store DIR] [--max-size 2GB] [--older-than 7d] [--dry-run=false] [--json]
       reify project clear --binary <sha256|path> [--store DIR] [--json]
       reify project analyze <id> (--func NAME|0xADDR | --all) [--store DIR] [--force] [--max-functions N] [--json]
       reify project read <id> --func NAME|0xADDR [--mode source|ssair] [--store DIR] [--json]

A durable SQLite project store keyed by the binary sha256. create imports
metadata only; analyze materialises LowIR, pseudo-source and SSAIR per
function; read returns the stored view without parsing the binary. project
list and stats also aggregate the report cache written by ordinary commands,
so every binary appears once whether or not create ran. gc is a dry run by
default; --dry-run=false applies it. --store defaults to
$YAKIT_HOME/reify-projects or ~/yakit-projects/reify-projects.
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

// commandWhen is the first paragraph of one command help. It answers "when do
// I use this" before any flag detail, so an assistant or a new user can pick a
// command without reading the whole manual.
var commandWhen = map[string]string{
	"detect":    "Get the format, architecture, language, entry and symbol overview before any deep analysis.",
	"entry":     "Find the entry point, the __libc_start_main call, the main candidate and the argument registers.",
	"calls":     "See the direct callers or callees of one function, or the whole decoded call graph.",
	"verify":    "Cross-check one address through virtual-address and file-offset paths before trusting another answer.",
	"table":     "Decode a fixed-stride array of records (option tables, vtables, config arrays) into named fields.",
	"structs":   "Recover aggregate layouts and field offsets from SSA memory facts.",
	"lift":      "Pick a representation with --mode: asm, lowir, ssair, pseudo-C or all four in one answer.",
	"disasm":    "Render one function or address range as assembly, with structured instructions and annotations.",
	"functions": "List recovered function boundaries, check whether a boundary is trustworthy, or find the function that owns an address.",
	"symbols":   "Inspect the symbol table, including dynamic symbols and demangled C++ names.",
	"sections":  "Inspect section addresses, sizes, offsets and permissions.",
	"xref":      "Find every reference to an address or string: instructions, relocations, GOT/PLT and data pointers.",
	"explain":   "Get function, section, symbols, xrefs and assembly for one address in a single call.",
	"extract":   "Decode a typed value (string, integer, float, pointer) at an address, offset, section or range.",
	"search":    "Find a value anywhere in the image: string, bytes, integer or pointer by exact, substring or regex.",
	"constants": "Legacy name of search; it takes the same value and kind flags and returns the same constants[] records.",
	"strings":   "Enumerate printable strings with --min-len/--section/--encoding; --used-by and --with-refs join references. To find a value by content use search.",
	"relocs":    "List loader relocations and their targets.",
	"dynamic":   "List dynamic dependencies and dynamic symbols, optionally with the import call sites.",
	"dump":      "Dump raw hex and ASCII for a section or address range.",
	"debuglink": "Read the .gnu_debuglink name and verify the referenced debug file CRC.",
	"imports":   "List dynamic imports with their PLT stub and GOT slot.",
	"addr2line": "Map an address to a DWARF file and line.",
	"source":    "Render pseudo-C for one function, with optional line addresses and a source map.",
	"trace":     "Trace one source line or one address back to the exact machine bytes.",
	"java":      "List classes and methods in .class/.jar, or decompile one class.",
	"project":   "Keep a durable per-binary store so analysis does not re-parse on every call.",
	"batch":     "Run several reify commands in one process with one shared load.",
	"mcp":       "Serve the same commands as MCP tools over stdio.",
}

// commandExamples holds two or three commands a caller can copy as-is.
var commandExamples = map[string][]string{
	"detect":    {"reify detect /bin/ls", "reify detect app.exe --json --detail full"},
	"entry":     {"reify entry /bin/ls", "reify entry app.exe --json"},
	"calls":     {"reify calls /bin/ls --func main", "reify calls /bin/ls --all --limit 50", "reify calls /bin/ls --func main --reverse"},
	"verify":    {"reify verify /bin/ls --addr 0x401000", "reify verify app.exe --addr 0x140001000 --json"},
	"table":     {"reify table /bin/ls --addr 0x2000 --stride 32 --count 8 --field name:ptr@0 --field value:u64@8", "reify table app.exe --addr 0x140010000 --stride 16 --count 4 --field id:u32@0 --field ptr:ptr@8 --json"},
	"structs":   {"reify structs /bin/ls", "reify structs app.exe --min-fields 2 --max-structs 50", "reify structs app.exe --struct recovered_0x20 --json"},
	"lift":      {"reify lift /bin/ls --mode asm --func main", "reify lift /bin/ls --mode source --func main --code-only", "reify lift app.exe --mode ssair --func 0x140001000 --json"},
	"disasm":    {"reify disasm /bin/ls --func main", "reify disasm app.exe --addr 0x140001000 --size 64 --annotate calls,strings"},
	"functions": {"reify functions /bin/ls --limit 20", "reify functions app.exe --check-boundary", "reify functions app.exe --addr 0x140001000 --json"},
	"symbols":   {"reify symbols /bin/ls --limit 20", "reify symbols app.exe --filter imported=true --json"},
	"sections":  {"reify sections /bin/ls", "reify sections app.exe --exec --json"},
	"xref":      {"reify xref /bin/ls --address 0x2000", `reify xref app.exe --from-strings "Usage" --with-values`, "reify xref /bin/ls --addresses 0x2000,0x2010 --json"},
	"explain":   {"reify explain /bin/ls --addr 0x401000", "reify explain app.exe --addr 0x140001000 --json"},
	"extract":   {"reify extract /bin/ls --addr 0x2000 --kind string_c", "reify extract app.exe --section .data --kind u64 --size 8 --json"},
	"search":    {"reify search /bin/ls --value GNU --substring", `reify search /bin/ls --value "^Usage:" --regex`, "reify search app.exe --value 0x1000 --kind u32 --json"},
	"constants": {"reify constants /bin/ls --value GNU --substring", "reify constants app.exe --value 0x1000 --kind u32 --json"},
	"strings":   {"reify strings /bin/ls --min-len 8 --limit 20", "reify strings /bin/ls --used-by main --with-refs", "reify strings app.exe --section .rodata --encoding utf16le"},
	"relocs":    {"reify relocs /bin/ls --limit 20", "reify relocs app.exe --json --limit -1"},
	"dynamic":   {"reify dynamic /bin/ls", "reify dynamic app.exe --reachability --limit 50 --json"},
	"dump":      {"reify dump /bin/ls --section .rodata --max-bytes 128", "reify dump app.exe --addr 0x2f0 --size 64 --file-offset --json"},
	"debuglink": {"reify debuglink /bin/ls", "reify debuglink app.exe --verify --json"},
	"imports":   {"reify imports /bin/ls --limit 20", "reify imports app.exe --with-plt --json"},
	"addr2line": {"reify addr2line /bin/ls --addr 0x401000", "reify addr2line app.exe --addr 0x140001000 --json"},
	"source":    {"reify source /bin/ls --func main", "reify source app.exe --func 0x140001000 --code-only --json"},
	"trace":     {"reify trace /bin/ls --addr 0x401000", "reify trace /bin/ls --func main --line 3 --store /tmp/reify-store --json"},
	"java":      {"reify java app.jar --class com.example.Main --source", "reify java app.jar --json"},
	"project":   {"reify project create /bin/ls", "reify project analyze <id> --all", "reify project read <id> --func main --mode source"},
	"batch":     {"reify batch --file requests.json --json", `echo '["sections", "/bin/ls"]' | reify batch`},
	"mcp":       {"reify mcp"},
}

// formatCommandHelp prepends the "when" paragraph and copyable examples to the
// existing flag detail. Every command goes through it, so the first screen of
// --help always answers "when do I use this".
func formatCommandHelp(name, body string) string {
	var b strings.Builder
	if when := commandWhen[name]; when != "" {
		b.WriteString("WHEN TO USE\n  ")
		b.WriteString(when)
		b.WriteString("\n\n")
	}
	if examples := commandExamples[name]; len(examples) > 0 {
		b.WriteString("EXAMPLES\n")
		for _, example := range examples {
			b.WriteString("  ")
			b.WriteString(example)
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	b.WriteString(body)
	return b.String()
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `reify - binary reverse-engineering orchestrator

Usage:
  reify <command> [flags] <input>

Commands:
`)
	for _, spec := range command.CLI() {
		fmt.Fprintf(w, "  %-9s %s\n", spec.Name, spec.Summary)
	}
	fmt.Fprint(w, `
Common tasks (problem -> command):
  find entry / main                 reify entry <file>
  who references a string           reify xref <file> --from-strings TEXT --with-values
  enumerate strings                 reify strings <file> [--min-len N] [--section NAME]
  find any value by content         reify search <file> --value VALUE [--substring|--regex]
  disassemble one function          reify disasm <file> --func NAME
  read pseudo-C                     reify source <file> --func NAME
  switch representation             reify lift <file> --mode asm|lowir|ssair|source --func NAME
  check a function boundary         reify functions <file> --check-boundary [--addr A]
  see struct layouts                reify structs <file>
  see the call graph                reify calls <file> --func NAME --depth N
  which function owns an address    reify functions <file> --addr A  (or explain --addr A)

Common flags:
  --json              print the unified JSON envelope
  --timeout DURATION  per-call deadline (default 10m; detect 60s, java 5m)
  --limit N           cap a list; default 200, 0 keeps 200, -1 means all
                      (detect/symbols default to all; other commands may change it)
  --offset N          skip the first N list records
  --format FORMAT     json, table, tsv or text (disasm/source default text)
  --fields A,B        keep these fields in list records and the envelope
  --filter K=V        keep matching list records; repeatable
  --sort FIELD[:asc|desc]
  --hex               show addresses and offsets as 0x strings in structured output
  --jq EXPR           query the report; use hex(.address) or .address | hex
  --jq-lines [EXPR]   print one raw jq result per line (EXPR defaults to --jq);
                      top-level commas split separate expressions
  --summary           keep counts and first/last samples of large lists
  --detail LEVEL      summary, body or full
  Unknown flags are usage errors; a close name suggests the intended flag.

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
	warn         io.Writer
	fields       *string
	filters      stringList
	outputFormat *string
	sortField    *string
	jq           *string
	jqLines      *bool
	summary      *bool
	hex          *bool
	storeDir     *string
	noCache      *bool
	refresh      *bool
	cacheStatus  *bool
	limit        *int
	offset       *int
	provided     map[string]bool
	addr         *string
	addrAlias    *string
	file         *string
	arch         *string
	bits         *int
	targetEndian *string
	baseAddr     *string
}

func newFlags(name string, stderr ...io.Writer) *flags {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.Usage = func() {}
	warn := io.Writer(os.Stderr)
	if len(stderr) > 0 && stderr[0] != nil {
		warn = stderr[0]
	}
	f := &flags{command: name, set: set, warn: warn, provided: map[string]bool{}}
	f.fields = set.String("fields", "", "comma-separated field projection for list records and the top-level envelope")
	set.Var(&f.filters, "filter", "keep records matching key=value, key!=value, key=!value, key>=value, key<=value, key contains value, or a bare substring; repeatable")
	f.outputFormat = set.String("format", "json", "output format: json, table, tsv or text")
	f.sortField = set.String("sort", "", "sort the primary list by field[:asc|desc]")
	f.jq = set.String("jq", "", "apply a jq expression after filter and fields, for example '.sections[] | .name'")
	f.jqLines = set.Bool("jq-lines", false, "print each jq result as one compact JSON line; --jq-lines EXPR is shorthand for --jq EXPR")
	f.hex = set.Bool("hex", false, "write addresses and offsets as hexadecimal strings")
	f.storeDir = set.String("store", "", "project and report cache directory; empty uses the user project store")
	f.noCache = set.Bool("no-cache", false, "bypass the project and report cache")
	f.refresh = set.Bool("refresh", false, "recompute and overwrite the cached answer")
	f.cacheStatus = set.Bool("cache-status", false, "add the cache decision block to the report")
	f.summary = set.Bool("summary", false, "keep only counts and first/last samples of large lists")
	f.arch = set.String("arch", "", "target CPU architecture for firmware (e.g. arm, cortex-m, arm64, riscv32, amd64)")
	f.bits = set.Int("bits", 0, "target address width for firmware (16, 32, or 64)")
	f.baseAddr = set.String("base-addr", "", "load base address for raw binary firmware (decimal or 0x hex)")
	if name == "extract" || name == "search" || name == "constants" {
		f.targetEndian = set.String("target-endian", "", "target byte order for firmware: little or big")
	} else {
		f.targetEndian = set.String("endian", "", "target byte order for firmware: little or big")
	}
	f.limit = set.Int("limit", 200, "cap the primary list; 0 keeps 200, -1 means all")
	if name == "detect" || name == "symbols" {
		*f.limit = -1
		if definition := set.Lookup("limit"); definition != nil {
			definition.DefValue = "-1"
		}
	}
	f.offset = set.Int("offset", 0, "skip the first N records of the primary list")
	return f
}

func (f *flags) JSON() *bool { return f.set.Bool("json", false, "print the unified JSON envelope") }

// Store is the cache directory. Empty means the user project store.
func (f *flags) Store() *string { return f.storeDir }

// NoCache bypasses the durable cache.
func (f *flags) NoCache() *bool { return f.noCache }

// Refresh recomputes and overwrites the cached answer.
func (f *flags) Refresh() *bool { return f.refresh }

func parseCacheOptions(command string, args []string) service.Options {
	var o service.Options
	valueEndianCmd := command == "extract" || command == "search" || command == "constants"
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch {
		case arg == "--no-cache":
			o.NoCache = true
		case arg == "--refresh":
			o.Refresh = true
		case arg == "--cache-status":
			o.CacheStatus = true
		case arg == "--store" && index+1 < len(args):
			o.ProjectStore = args[index+1]
			index++
		case strings.HasPrefix(arg, "--store="):
			o.ProjectStore = strings.TrimPrefix(arg, "--store=")
		case arg == "--loader" && index+1 < len(args):
			o.Format = args[index+1]
			index++
		case strings.HasPrefix(arg, "--loader="):
			o.Format = strings.TrimPrefix(arg, "--loader=")
		case arg == "--arch" && index+1 < len(args):
			o.Arch = args[index+1]
			index++
		case strings.HasPrefix(arg, "--arch="):
			o.Arch = strings.TrimPrefix(arg, "--arch=")
		case arg == "--bits" && index+1 < len(args):
			if v, err := strconv.Atoi(strings.TrimSpace(args[index+1])); err == nil {
				o.Bits = v
			}
			index++
		case strings.HasPrefix(arg, "--bits="):
			if v, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(arg, "--bits="))); err == nil {
				o.Bits = v
			}
		case arg == "--target-endian" && index+1 < len(args):
			o.TargetEndian = args[index+1]
			index++
		case strings.HasPrefix(arg, "--target-endian="):
			o.TargetEndian = strings.TrimPrefix(arg, "--target-endian=")
		case !valueEndianCmd && arg == "--endian" && index+1 < len(args):
			o.TargetEndian = args[index+1]
			index++
		case !valueEndianCmd && strings.HasPrefix(arg, "--endian="):
			o.TargetEndian = strings.TrimPrefix(arg, "--endian=")
		case arg == "--base-addr" && index+1 < len(args):
			if v, err := strconv.ParseUint(strings.TrimSpace(args[index+1]), 0, 64); err == nil {
				o.BaseAddr = v
				o.HasBaseAddr = true
			}
			index++
		case strings.HasPrefix(arg, "--base-addr="):
			if v, err := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(arg, "--base-addr=")), 0, 64); err == nil {
				o.BaseAddr = v
				o.HasBaseAddr = true
			}
		}
	}
	return o
}

// defaultOutputFormat changes the --format default before parsing. An explicit
// --format on the command line still wins.
func (f *flags) OutputFormat() string {
	if f.outputFormat == nil {
		return ""
	}
	return *f.outputFormat
}

func (f *flags) defaultOutputFormat(value string) {
	if f.outputFormat != nil {
		*f.outputFormat = value
	}
	if definition := f.set.Lookup("format"); definition != nil {
		definition.DefValue = value
	}
}
func (f *flags) Timeout() *string { return f.set.String("timeout", "10m", "per-call deadline") }
func (f *flags) Loader() *string {
	return f.set.String("loader", "", "force a native loader: elf, pe, macho, coff, archive, mz, raw, ihex, srec, wasm")
}
func (f *flags) MaxSymbols() *int {
	return f.set.Int("max-symbols", 500, "maximum symbols in the report; 0 keeps the default, -1 removes the cap")
}

func (f *flags) defaultInt(name string, value int) {
	if definition := f.set.Lookup(name); definition != nil {
		definition.DefValue = strconv.Itoa(value)
		_ = definition.Value.Set(strconv.Itoa(value))
	}
}
func (f *flags) SymbolsOffset() *int {
	return f.set.Int("symbols-offset", 0, "skip the first N symbols before the cap applies")
}
func (f *flags) Limit() *int { return f.limit }

// Sort returns the requested primary-list ordering. A sorted answer must be
// taken from the full population, so callers disable service paging first.
func (f *flags) Sort() string { return strings.TrimSpace(*f.sortField) }

// listWindow returns the service paging window. A sorted or filtered answer
// must be built from the full population; the output layer then applies
// filter, sort, offset and limit in that order.
func (f *flags) listWindow(limit int) (int, int) {
	if f.Sort() != "" || len(*f.Filter()) > 0 {
		return -1, 0
	}
	return limit, *f.offset
}

// IsSet reports whether the caller supplied the named flag. It lets a command
// distinguish an explicit --limit from the built-in default.
func (f *flags) IsSet(name string) bool {
	return f.provided[name]
}

func (f *flags) Filter() *stringList { return &f.filters }

func (f *flags) addressFlags() {
	if f.addr != nil {
		return
	}
	f.addr = f.set.String("addr", "", "virtual address or file offset to decode")
	f.addrAlias = f.set.String("address", "", "alias for --addr")
}

func (f *flags) Addr() *string { f.addressFlags(); return f.addr }

// File registers --file, the named form of the single positional input.
func (f *flags) File() *string {
	if f.file == nil {
		f.file = f.set.String("file", "", "input file path; same as the positional input")
	}
	return f.file
}

// Input resolves the single input from one positional argument or from --file.
// Both forms may appear together only when they name the same path.
func (f *flags) Input(positionals []string) (string, error) {
	named := ""
	if f.file != nil {
		named = strings.TrimSpace(*f.file)
	}
	switch {
	case named == "" && len(positionals) == 1:
		return positionals[0], nil
	case named == "":
		return "", fmt.Errorf("%s requires exactly one input", f.command)
	case len(positionals) == 0:
		return named, nil
	case len(positionals) == 1 && positionals[0] == named:
		return named, nil
	default:
		return "", fmt.Errorf("--file %q conflicts with positional input %q", named, positionals[0])
	}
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
func (f *flags) AddressesList() *string {
	return f.set.String("addresses", "", "comma-separated virtual addresses for a batch operation")
}
func (f *flags) AddrsFile() *string {
	return f.set.String("addrs-file", "", "read virtual addresses from a file (one per line; # comments)")
}
func (f *flags) Range() *string {
	return f.set.String("range", "", "read START:END (end exclusive) as a virtual address or file-offset range")
}
func (f *flags) ContextBytes() *int {
	return f.set.Int("context", 0, "include N bytes before and after each extracted value")
}
func (f *flags) Around() *int {
	return f.set.Int("around", 0, "include N bytes before and after each constant match")
}
func (f *flags) AnnotateOnly() *bool {
	return f.set.Bool("annotate-only", false, "emit only annotated instructions or annotation rows")
}
func (f *flags) Annotate() *string {
	return f.set.String("annotate", "calls", "structured disassembly annotations: calls,imports,strings")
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
func (f *flags) Symbol() *string {
	return f.set.String("symbol", "", "symbol name; address and default size come from the symbol table")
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
	return f.set.Bool("case-sensitive", false, "match string case exactly; the default folds ascii case")
}

func (f *flags) Regex() *bool {
	return f.set.Bool("regex", false, "treat --value as a regular expression over section bytes (string_c, string_fixed, bytes)")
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
	return f.set.Bool("progress", false, "print scan progress to stderr; off by default")
}

func (f *flags) XrefWithValues() *bool {
	return f.set.Bool("with-values", false, "decode the target string or constant for every xref hit")
}
func (f *flags) WithPLT() *bool {
	return f.set.Bool("with-plt", false, "also scan recovered PLT boundaries and sort PLT hits first")
}
func (f *flags) FromStrings() *string {
	return f.set.String("from-strings", "", "find strings matching this regex, then xref their addresses")
}
func (f *flags) Sources() *string {
	return f.set.String("sources", "", "xref sources: insn,reloc,got,data; default all")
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
func (f *flags) Funcs() *string {
	return f.set.String("funcs", "", "comma-separated function names; render them into one report")
}
func (f *flags) Out() *string {
	return f.set.String("out", "", "write the rendered result to this path")
}
func (f *flags) ProgramHeaders() *bool {
	return f.set.Bool("program-headers", false, "include the ELF program-header table")
}
func (f *flags) View() *string {
	return f.set.String("view", "functions", "functions view: functions or fde")
}
func (f *flags) Count() *bool {
	return f.set.Bool("count", false, "print only the match count")
}
func (f *flags) AddrAlias() *string {
	return f.set.String("at", "", "alias for --addr: start address of the table")
}
func (f *flags) DerefString() *bool {
	return f.set.Bool("deref-string", false, "decode every ptr field as a NUL-terminated string")
}
func (f *flags) AllowZeroRows() *bool {
	return f.set.Bool("allow-zero-rows", false, "keep all-zero rows; by default the first one ends the scan")
}
func (f *flags) TableCount() *int {
	return f.set.Int("count", 0, "number of table rows")
}
func (f *flags) Stride() *uint64 {
	return f.set.Uint64("stride", 0, "table row stride in bytes")
}
func (f *flags) TableFields() *stringList {
	values := &stringList{}
	f.set.Var(values, "field", "field NAME:TYPE@OFFSET; repeatable")
	return values
}
func (f *flags) ResolveRelocations() *bool {
	return f.set.Bool("resolve-relocations", false, "apply loader relocations to pointer fields")
}
func (f *flags) AddressRange() *string {
	return f.set.String("address-range", "", "keep records in START-END or START:END, end exclusive")
}
func (f *flags) StringsUsedBy() *string {
	return f.set.String("used-by", "", "keep strings referenced by a function whose name contains this text")
}
func (f *flags) ConstantWithRefs() *bool {
	return f.set.Bool("with-refs", false, "attach direct references to each constant match")
}
func (f *flags) ConstantWithXrefs() *bool {
	return f.set.Bool("with-xrefs", false, "alias for --with-refs")
}
func (f *flags) StringsWithRefs() *bool {
	return f.set.Bool("with-refs", false, "attach direct references to each string")
}
func (f *flags) StringsWithXrefs() *bool {
	return f.set.Bool("with-xrefs", false, "alias for --with-refs")
}
func (f *flags) SymbolInclude() *string {
	return f.set.String("include", "all", "symbol origin filter: all, dynamic, local or imported")
}
func (f *flags) Debuglink() *string {
	return f.set.String("debuglink", "", "merge symbols from .gnu_debuglink: auto or none")
}
func (f *flags) VerifyDebuglink() *bool {
	return f.set.Bool("verify-debuglink", false, "check the .gnu_debuglink target and CRC from detect")
}
func (f *flags) DebugFile() *string {
	return f.set.String("debug-file", "", "external debuginfo file, or auto to discover it by Build ID or .gnu_debuglink")
}
func (f *flags) Inline() *bool {
	return f.set.Bool("inline", false, "include the inline frame stack in addr2line output")
}
func (f *flags) CallDirection() *string {
	return f.set.String("direction", "both", "calls direction: callers, callees or both")
}
func (f *flags) Sites() *bool {
	return f.set.Bool("sites", true, "include the call-site address on every edge")
}
func (f *flags) CallDepth() *int {
	return f.set.Int("depth", 1, "call graph depth in hops; 0 walks every hop")
}
func (f *flags) CallAll() *bool {
	return f.set.Bool("all", false, "return every decoded call edge instead of a focus")
}
func (f *flags) Reverse() *bool {
	return f.set.Bool("reverse", false, "walk callers instead of callees")
}
func (f *flags) CheckBoundary() *bool {
	return f.set.Bool("check-boundary", false, "report overlap, zero-size and duplicate boundary issues")
}
func (f *flags) Reachability() *bool {
	return f.set.Bool("reachability", false, "join dynamic imports with decoded call sites")
}
func (f *flags) CodeOnly() *bool {
	return f.set.Bool("code-only", false, "source: replace every data initializer with a one-line note")
}
func (f *flags) WithFunction() *bool {
	return f.set.Bool("with-function", true, "fill the owning function on each disassembled instruction")
}
func (f *flags) JumpTables() *bool {
	return f.set.Bool("jump-tables", false, "recover switch dispatch tables")
}
func (f *flags) ResolveTargets() *bool {
	return f.set.Bool("resolve-targets", false, "append target=0x... to each text instruction with a resolved target")
}
func (f *flags) All() *bool { return f.set.Bool("all", false, "disassemble every executable section") }
func (f *flags) FuncFile() *string {
	return f.set.String("func-file", "", "read one function name per line and disassemble each")
}
func (f *flags) Address() *string { f.addressFlags(); return f.addr }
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
func (f *flags) JDKVersion() *int {
	return f.set.Int("jdk-version", 0, "JEP 238 Multi-Release JAR target JDK version (0 = highest available)")
}
func (f *flags) Verbose() *bool {
	return f.set.Bool("verbose", false, "print Java members in text output")
}
func (f *flags) Detail() *string {
	return f.set.String("detail", "full", "detail level: summary or full")
}

// StructsDetail defaults to summary: raw member ids are internal evidence and
// only --detail full asks for them.
func (f *flags) StructsDetail() *string {
	return f.set.String("detail", "summary", "detail level: summary or full (full adds raw member ids)")
}
func (f *flags) Save() *string {
	return f.set.String("save", "", "write the full JSON report to this path before applying --detail")
}
func (f *flags) Struct() *string {
	return f.set.String("struct", "", "select one recovered structure by id or name")
}
func (f *flags) Clamp() *bool {
	return f.set.Bool("clamp", false, "stop at the section end instead of failing when a range crosses it")
}
func (f *flags) Offset() *int { return f.offset }

func (f *flags) Lines() *string {
	return f.set.String("lines", "", "text output: print body lines A-B (1-based, inclusive; A- or -B open ends). Maps to instruction paging for --json")
}
func (f *flags) Deterministic() *bool {
	return f.set.Bool("deterministic", false, "clear timing fields for byte-identical repeat runs")
}

// parse parses arguments with flags interleaved with positionals. Flag
// parsing is delegated to the shared yaklang urfavecli library. Unknown flags
// are rejected before the library sees them, so a typo cannot silently change
// the answer.
func (f *flags) parse(args []string) ([]string, error) {
	flagArgs := make([]string, 0, len(args))
	positionals := make([]string, 0, len(args))
	jqLinesCandidate := -1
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
			if name == "jq-lines" {
				flagArgs = append(flagArgs, "--jq-lines")
				f.provided[name] = true
				if _, expr, inline := strings.Cut(arg, "="); inline {
					flagArgs = append(flagArgs, "--jq="+expr)
					f.provided["jq"] = true
				} else if index+1 < len(args) && !strings.HasPrefix(args[index+1], "-") {
					// This token could also be the sole input. Decide after all
					// positionals (including those after --) are accounted for.
					jqLinesCandidate = len(positionals)
				}
				continue
			}
			definition := f.set.Lookup(name)
			if definition == nil {
				// A misspelled flag used to warn and then run with different
				// semantics, which silently produced empty or wrong results.
				message := fmt.Sprintf("unknown flag %q", arg)
				if suggestion := f.suggestFlag(name); suggestion != "" {
					message += fmt.Sprintf("; did you mean %q?", "--"+suggestion)
				}
				f.applyEarlyJSON(args)
				return nil, fmt.Errorf("%s", message)
			}
			f.provided[name] = true
			flagArgs = append(flagArgs, arg)
			if !isBoolFlag(definition) && !strings.Contains(arg, "=") {
				if index+1 >= len(args) {
					f.applyEarlyJSON(args)
					return nil, fmt.Errorf("flag %s needs a value", arg)
				}
				next := args[index+1]
				if looksLikeFlagValue(next) {
					if f.set.Lookup(strings.TrimLeft(next, "-")) == nil {
						f.applyEarlyJSON(args)
						return nil, fmt.Errorf("flag %s needs a value; %q is an unknown flag", arg, next)
					}
					f.applyEarlyJSON(args)
					return nil, fmt.Errorf("flag %s needs a value; got flag %q", arg, next)
				}
				index++
				flagArgs = append(flagArgs, args[index])
			}
			continue
		}
		positionals = append(positionals, arg)
	}
	if jqLinesCandidate >= 0 && jqLinesCandidate < len(positionals) && !f.IsSet("jq") {
		// --file already names the input, so the candidate is always the
		// expression. Without --file, a lone existing path is the input and two
		// existing paths are two inputs; the expression then needs the
		// --jq-lines=EXPR form. Any other candidate is the expression.
		expression := positionals[jqLinesCandidate]
		fileSet := f.file != nil && strings.TrimSpace(*f.file) != ""
		useAsExpression := fileSet
		if !fileSet {
			_, statErr := os.Stat(expression)
			useAsExpression = statErr != nil
		}
		if useAsExpression {
			flagArgs = append(flagArgs, "--jq="+expression)
			f.provided["jq"] = true
			positionals = append(positionals[:jqLinesCandidate], positionals[jqLinesCandidate+1:]...)
		}
	}
	if err := f.parseShared(flagArgs); err != nil {
		return nil, err
	}
	if err := f.reconcileAddress(); err != nil {
		return nil, err
	}
	if err := f.validateExpressionFlags(); err != nil {
		return nil, err
	}
	if err := f.validateTargetFlags(); err != nil {
		return nil, err
	}
	return positionals, nil
}

func (f *flags) validateTargetFlags() error {
	if f.bits != nil && *f.bits != 0 && *f.bits != 16 && *f.bits != 32 && *f.bits != 64 {
		return fmt.Errorf("invalid --bits %d (want 16, 32, or 64)", *f.bits)
	}
	if f.baseAddr != nil && f.IsSet("base-addr") {
		raw := strings.TrimSpace(*f.baseAddr)
		if raw == "" {
			return fmt.Errorf("--base-addr requires a decimal or 0x-prefixed address")
		}
		if _, err := strconv.ParseUint(raw, 0, 64); err != nil {
			return fmt.Errorf("invalid --base-addr %q: use a decimal or 0x-prefixed uint64 address", raw)
		}
	}
	if f.targetEndian != nil && strings.TrimSpace(*f.targetEndian) != "" {
		switch strings.ToLower(strings.TrimSpace(*f.targetEndian)) {
		case "little", "le", "lsb", "big", "be", "msb":
		default:
			return fmt.Errorf("invalid --endian %q (want little or big)", *f.targetEndian)
		}
	}
	return nil
}

// applyEarlyJSON honors --json when flag collection stops early. Without it an
// unknown flag would hide the machine envelope the caller asked for.
func (f *flags) applyEarlyJSON(args []string) {
	if !jsonFlagPresent(args) {
		return
	}
	if definition := f.set.Lookup("json"); definition != nil {
		_ = definition.Value.Set("true")
	}
	f.provided["json"] = true
}

// jsonFlagPresent reports a --json switch in the raw arguments.
func jsonFlagPresent(args []string) bool {
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if name != "json" {
			continue
		}
		if !hasValue {
			return true
		}
		return value == "" || strings.EqualFold(value, "true")
	}
	return false
}

// looksLikeFlagValue reports a long option where the preceding option needs a
// value. A single-dash token and negative numbers stay values, so regexes such
// as -foo and --limit -1 keep working.
func looksLikeFlagValue(token string) bool {
	return strings.HasPrefix(token, "--")
}

// validateExpressionFlags rejects an explicitly supplied but empty match or
// filter expression. An absent flag keeps its documented "no filter" meaning;
// an empty value is almost always a swallowed flag or a shell expansion bug.
func (f *flags) validateExpressionFlags() error {
	for _, name := range []string{"match", "match-regex"} {
		if !f.IsSet(name) {
			continue
		}
		definition := f.set.Lookup(name)
		if definition != nil && strings.TrimSpace(definition.Value.String()) == "" {
			return fmt.Errorf("--%s requires a non-empty expression", name)
		}
	}
	if f.IsSet("filter") {
		for _, filter := range f.filters {
			if strings.TrimSpace(filter) == "" {
				return fmt.Errorf("--filter requires a non-empty expression")
			}
		}
	}
	return nil
}

// reconcileAddress copies the value of --addr or its --address alias onto both
// spellings. Two different values are a usage error, not a silent preference.
func (f *flags) reconcileAddress() error {
	if f.addr == nil || f.addrAlias == nil {
		return nil
	}
	short, long := *f.addr, *f.addrAlias
	if f.IsSet("addr") && f.IsSet("address") && strings.TrimSpace(short) != strings.TrimSpace(long) {
		return fmt.Errorf("--addr %q and --address %q disagree", short, long)
	}
	effective := short
	if strings.TrimSpace(effective) == "" {
		effective = long
	}
	*f.addr, *f.addrAlias = effective, effective
	return nil
}

func (f *flags) suggestFlag(name string) string {
	best := ""
	bestDistance := 3
	f.set.VisitAll(func(definition *flag.Flag) {
		distance := editDistance(name, definition.Name)
		if distance < bestDistance || (distance == bestDistance && best == "") {
			best, bestDistance = definition.Name, distance
		}
	})
	return best
}

func editDistance(a, b string) int {
	previous := make([]int, len(b)+1)
	for index := range previous {
		previous[index] = index
	}
	for i := 1; i <= len(a); i++ {
		current := make([]int, len(b)+1)
		current[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			current[j] = minInt(current[j-1]+1, previous[j]+1, previous[j-1]+cost)
		}
		previous = current
	}
	return previous[len(b)]
}

func minInt(values ...int) int {
	result := values[0]
	for _, value := range values[1:] {
		if value < result {
			result = value
		}
	}
	return result
}

func (f *flags) parseShared(args []string) error {
	command := cli.Command{
		Name:   f.command,
		Flags:  f.sharedFlags(),
		Action: func(c *cli.Context) error { f.applyShared(c); return nil },
	}
	app := cli.NewApp()
	app.Name = "reify"
	app.HideHelp = true
	app.HideVersion = true
	app.IgnoreUnknownFlags = true
	app.Writer = io.Discard
	app.ErrWriter = io.Discard
	app.Commands = []cli.Command{command}
	argv := append([]string{"reify", f.command}, args...)
	if err := app.Run(argv); err != nil {
		return err
	}
	return nil
}

func (f *flags) sharedFlags() []cli.Flag {
	flags := make([]cli.Flag, 0)
	f.set.VisitAll(func(definition *flag.Flag) {
		switch value := definition.Value.(type) {
		case *stringList:
			flags = append(flags, cli.StringSliceFlag{Name: definition.Name, Usage: definition.Usage})
		case interface{ IsBoolFlag() bool }:
			flags = append(flags, cli.BoolFlag{Name: definition.Name, Usage: definition.Usage})
		case flag.Getter:
			switch value.Get().(type) {
			case int:
				fallback := 0
				if parsed, err := strconv.Atoi(definition.DefValue); err == nil {
					fallback = parsed
				}
				flags = append(flags, cli.IntFlag{Name: definition.Name, Usage: definition.Usage, Value: fallback})
			case uint64:
				fallback := uint64(0)
				if parsed, err := strconv.ParseUint(definition.DefValue, 0, 64); err == nil {
					fallback = parsed
				}
				flags = append(flags, cli.Uint64Flag{Name: definition.Name, Usage: definition.Usage, Value: fallback})
			default:
				flags = append(flags, cli.StringFlag{Name: definition.Name, Usage: definition.Usage, Value: definition.DefValue})
			}
		default:
			flags = append(flags, cli.StringFlag{Name: definition.Name, Usage: definition.Usage, Value: definition.DefValue})
		}
	})
	return flags
}

func (f *flags) applyShared(c *cli.Context) {
	f.set.VisitAll(func(definition *flag.Flag) {
		name := definition.Name
		switch value := definition.Value.(type) {
		case *stringList:
			*value = nil
			for _, item := range c.StringSlice(name) {
				_ = value.Set(item)
			}
		case interface{ IsBoolFlag() bool }:
			selected := c.Bool(name)
			if !c.IsSet(name) {
				selected = definition.DefValue == "true"
			}
			_ = f.set.Set(name, strconv.FormatBool(selected))
		case flag.Getter:
			switch value.Get().(type) {
			case int:
				_ = f.set.Set(name, strconv.Itoa(c.Int(name)))
			case uint64:
				_ = f.set.Set(name, strconv.FormatUint(c.Uint64(name), 10))
			default:
				_ = f.set.Set(name, c.String(name))
			}
		default:
			_ = f.set.Set(name, c.String(name))
		}
	})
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
