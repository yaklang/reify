// Package command is the single command catalogue shared by the CLI and MCP
// adapters. A spec describes a command name, its MCP tool name, and the short
// text shown by both surfaces. The two adapters must not add a command or tool
// outside this list.
package command

import "strings"

// Spec is one user-facing command.
type Spec struct {
	// Name is the CLI subcommand name.
	Name string
	// Summary is one line of help text.
	Summary string
	// MCP controls whether the command is exposed through the MCP tool list.
	MCP bool
	// MCPNames overrides the derived tool name. A command group such as
	// `project` exposes one tool per subcommand, so one CLI command maps to
	// several tools.
	MCPNames []string
	// Primary names the report field that paging, filtering and table output
	// treat as the main list. Empty means the report has no single list.
	Primary string
	// AliasOf names the canonical command this one is kept for compatibility
	// with. It is empty for a canonical command. An alias runs the same
	// implementation and appears after the canonical command in help.
	AliasOf string
}

// MCPName is the stable MCP tool name for a data command.
func (s Spec) MCPName() string { return "reify_" + strings.ReplaceAll(s.Name, "-", "_") }

// ToolNames lists every MCP tool the spec exposes. A command group returns its
// explicit names; a single data command returns its derived name.
func (s Spec) ToolNames() []string {
	if len(s.MCPNames) > 0 {
		return s.MCPNames
	}
	if s.MCP {
		return []string{s.MCPName()}
	}
	return nil
}

// Specs is the authoritative command set. Infrastructure commands such as
// mcp, version and help are deliberately not MCP tools.
var Specs = []Spec{
	{Name: "detect", Summary: "identify format, architecture, language, entry, ELF header, symbols and functions", MCP: true, Primary: "symbols"},
	{Name: "entry", Summary: "recover entry -> __libc_start_main -> main arguments and call site", MCP: true},
	{Name: "calls", Summary: "list direct callers and callees around one function", MCP: true, Primary: "calls"},
	{Name: "verify", Summary: "sample one address through independent paths and compare answers", MCP: true},
	{Name: "table", Summary: "decode a fixed-stride array into named fields", MCP: true},
	{Name: "structs", Summary: "recover aggregate layouts from SSA memory facts (native images)", MCP: true},
	{Name: "lift", Summary: "convert code to asm, lowir, ssair or source; --mode selects the representation", MCP: true},
	{Name: "disasm", Summary: "decode a function or address range as assembly with structured instructions", MCP: true, Primary: "instructions"},
	{Name: "functions", Summary: "list recovered function boundaries (symbols, .eh_frame, scan)", MCP: true, Primary: "functions"},
	{Name: "symbols", Summary: "list symbols with address, size, kind and demangled name", MCP: true, Primary: "symbols"},
	{Name: "sections", Summary: "list image sections with vaddr, offset, flags and permissions", MCP: true, Primary: "sections"},
	{Name: "xref", Summary: "list references plus coverage from instructions, relocations, GOT/PLT and data pointers", MCP: true, Primary: "xrefs"},
	{Name: "explain", Summary: "merge function, section, symbols, xrefs and assembly for one address", MCP: true, Primary: "functions"},
	{Name: "extract", Summary: "decode one value or a batch at an address, file offset, section or range", MCP: true},
	{Name: "search", Summary: "find any constant by value: string, bytes, integer or pointer (exact, substring or regex)", MCP: true, Primary: "constants"},
	{Name: "constants", Summary: "legacy name of search; same flags, results and constants[] report field", MCP: true, Primary: "constants", AliasOf: "search"},
	{Name: "strings", Summary: "enumerate printable strings, or find strings by content with --match/--match-regex/--exact", MCP: true, Primary: "strings"},
	{Name: "relocs", Summary: "list loader relocations", MCP: true, Primary: "relocations"},
	{Name: "dynamic", Summary: "list dynamic dependencies and symbols", MCP: true, Primary: "dynamic.symbols"},
	{Name: "dump", Summary: "dump a section or range as hex and ASCII", MCP: true, Primary: "dump.lines"},
	{Name: "debuglink", Summary: "report and verify the .gnu_debuglink name and CRC", MCP: true},
	{Name: "imports", Summary: "list dynamic imports with an optional PLT join", MCP: true, Primary: "imports"},
	{Name: "addr2line", Summary: "map an address through DWARF line info", MCP: true},
	{Name: "source", Summary: "render pseudo-C for one function, with optional line addresses and source map", MCP: true},
	{Name: "trace", Summary: "trace one source line or address back to machine bytes", MCP: true},
	{Name: "java", Summary: "list classes and methods in .class/.jar, or decompile one class", MCP: true},
	// Project is a command group: one CLI verb family, six MCP tools. clear is
	// CLI-only because it deletes without a dry run.
	{Name: "project", Summary: "create, list, stats, gc, clear, analyze and read a durable binary project store", MCP: true,
		MCPNames: []string{"reify_project_create", "reify_project_list", "reify_project_stats", "reify_project_gc", "reify_project_analyze", "reify_project_read"},
		Primary:  "projects"},
	// Batch is CLI-only: it runs other commands in-process, and an MCP client
	// already batches requests over JSON-RPC.
	{Name: "batch", Summary: "run a list of reify commands and return one report per request"},
	{Name: "mcp", Summary: "run the MCP server over stdio, Streamable HTTP or legacy HTTP+SSE"},
	{Name: "version", Summary: "print the version"},
	{Name: "help", Summary: "print this help"},
}

// CLI returns every command shown by reify --help.
func CLI() []Spec { return Specs }

// MCP returns the data commands exposed as MCP tools.
func MCP() []Spec {
	result := make([]Spec, 0, len(Specs))
	for _, spec := range Specs {
		if spec.MCP {
			result = append(result, spec)
		}
	}
	return result
}

// Lookup finds a CLI command.
func Lookup(name string) (Spec, bool) {
	for _, spec := range Specs {
		if spec.Name == name {
			return spec, true
		}
	}
	return Spec{}, false
}

// LookupMCP finds a tool by its MCP name.
func LookupMCP(name string) (Spec, bool) {
	for _, spec := range MCP() {
		if spec.MCPName() == name {
			return spec, true
		}
	}
	return Spec{}, false
}

// MCPToolSpec is one unified MCP tool contract. The CLI keeps its 31 command
// entries; the MCP server exposes exactly these four workflow tools.
type MCPToolSpec struct {
	Name        string
	Summary     string
	CLICommands []string
}

// ToolNames lists the MCP name for compatibility with contract helpers.
func (s MCPToolSpec) ToolNames() []string { return []string{s.Name} }

// MCPTools returns the four unified MCP tools.
func MCPTools() []MCPToolSpec {
	return []MCPToolSpec{
		{Name: "reify_inspect", Summary: "identify and inspect binary metadata, entry, sections, symbols, functions, imports, relocations, dynamic dependencies, debuglink and verification", CLICommands: []string{"detect", "entry", "sections", "symbols", "functions", "imports", "relocs", "dynamic", "debuglink", "verify"}},
		{Name: "reify_analyze", Summary: "disassemble, decompile, lift, recover structs, explain one address, walk calls, trace lines and map addresses for native, .NET and Java inputs", CLICommands: []string{"disasm", "source", "lift", "structs", "explain", "calls", "trace", "addr2line", "java"}},
		{Name: "reify_search", Summary: "search values, enumerate strings, find xrefs, extract typed data, decode tables and dump bytes", CLICommands: []string{"search", "constants", "strings", "xref", "extract", "table", "dump"}},
		{Name: "reify_project", Summary: "create, list, stats, analyze, read and gc persistent SQLite projects", CLICommands: []string{"project"}},
	}
}
