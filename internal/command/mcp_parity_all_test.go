package command_test

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// assertCLIMCPParity runs the same operation through the CLI and MCP surfaces
// with deterministic output and requires byte-identical JSON envelopes.
func assertCLIMCPParity(t *testing.T, tool string, cliArgs []string, mcpArgs map[string]any) map[string]any {
	t.Helper()
	cliArgs = append(append([]string{}, cliArgs...), "--json", "--deterministic", "--no-cache")
	mcpArgs["deterministic"] = true
	mcpArgs["no_cache"] = true
	cliReport := runCLI(t, cliArgs...)
	mcpReport := callMCP(t, tool, mcpArgs)
	if normalized(t, cliReport) != normalized(t, mcpReport) {
		cliJSON, _ := json.Marshal(cliReport)
		mcpJSON, _ := json.Marshal(mcpReport)
		want, got := string(cliJSON), string(mcpJSON)
		i := 0
		for i < len(want) && i < len(got) && want[i] == got[i] {
			i++
		}
		lo := i - 120
		if lo < 0 {
			lo = 0
		}
		hi := i + 260
		if hi > len(want) {
			hi = len(want)
		}
		hi2 := i + 260
		if hi2 > len(got) {
			hi2 = len(got)
		}
		t.Fatalf("%s CLI/MCP differ at %d\nCLI: %s\nMCP: %s", tool, i, want[lo:hi], got[lo:hi2])
	}
	return mcpReport
}

func buildParityJar(t *testing.T) string {
	t.Helper()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("no javac")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "Hello.java")
	if err := os.WriteFile(src, []byte(`public class Hello {
    public int add(int a, int b) { return a + b; }
    public String name() { return "hello"; }
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	compile := exec.Command(javac, "--release", "21", "-d", dir, src)
	if output, err := compile.CombinedOutput(); err != nil {
		compile = exec.Command(javac, "-d", dir, src)
		if output2, err2 := compile.CombinedOutput(); err2 != nil {
			t.Skipf("javac failed: %v\n%s\n%s", err2, output, output2)
		}
	}
	jarPath := filepath.Join(dir, "hello.jar")
	jar, err := os.Create(jarPath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(jar)
	class, err := os.ReadFile(filepath.Join(dir, "Hello.class"))
	if err != nil {
		t.Fatal(err)
	}
	entry, err := writer.Create("Hello.class")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(class); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := jar.Close(); err != nil {
		t.Fatal(err)
	}
	return jarPath
}

func isUnifiedMCPTool(name string) bool {
	switch name {
	case "reify_inspect", "reify_analyze", "reify_search", "reify_project":
		return true
	default:
		return false
	}
}

// TestMCPCLIAllToolsParity exercises every MCP tool except the project group
// (covered in TestMCPCLIProjectAllToolsParity) against the corresponding CLI
// command, including the argument forms fixed during parity hardening.
func TestMCPCLIAllToolsParity(t *testing.T) {
	path, addrs := r6Fixture(t)
	addr := func(name string) string { return fmt.Sprintf("0x%x", addrs[name]) }
	second := addr("r6_second")
	shared := addr("r6_shared")
	label := addr("r6_label")
	table := addr("r6_table")

	cases := []struct {
		name string
		tool string
		cli  []string
		mcp  map[string]any
	}{
		{"detect-summary", "reify_detect", []string{"detect", path, "--detail", "summary"}, map[string]any{"path": path, "detail": "summary"}},
		{"detect-max0", "reify_detect", []string{"detect", path, "--max-symbols", "0", "--detail", "full"}, map[string]any{"path": path, "max_symbols": 0, "detail": "full"}},
		{"detect-offset", "reify_detect", []string{"detect", path, "--offset", "2", "--detail", "full"}, map[string]any{"path": path, "offset": 2, "detail": "full"}},
		{"entry", "reify_entry", []string{"entry", path, "--max-symbols", "2", "--detail", "full"}, map[string]any{"path": path, "max_symbols": 2, "detail": "full"}},
		{"calls", "reify_calls", []string{"calls", path, "--all", "--limit", "2", "--offset", "1", "--detail", "full"}, map[string]any{"path": path, "all": true, "limit": 2, "offset": 1, "detail": "full"}},
		{"verify", "reify_verify", []string{"verify", path, "--addr", second, "--detail", "full"}, map[string]any{"path": path, "address": second, "detail": "full"}},
		{"table", "reify_table", []string{"table", path, "--addr", table, "--stride", "16", "--count", "5", "--field", "name:ptr:cstr@0", "--field", "value:u64@8", "--detail", "full"}, map[string]any{"path": path, "address": table, "stride": 16, "count": 5, "fields": []string{"name:ptr:cstr@0", "value:u64@8"}, "detail": "full"}},
		{"table-page", "reify_table", []string{"table", path, "--addr", table, "--stride", "16", "--count", "5", "--field", "value:u64@8", "--limit", "1", "--offset", "1", "--deref-string", "--detail", "full"}, map[string]any{"path": path, "address": table, "stride": 16, "count": 5, "fields": []string{"value:u64@8"}, "limit": 1, "offset": 1, "deref_string": true, "detail": "full"}},
		{"structs-summary", "reify_structs", []string{"structs", path}, map[string]any{"path": path}},
		{"structs-full", "reify_structs", []string{"structs", path, "--detail", "full", "--offset", "0"}, map[string]any{"path": path, "detail": "full", "offset": 0}},
		{"lift-default", "reify_lift", []string{"lift", path, "--func", "r6_second"}, map[string]any{"path": path, "function": "r6_second"}},
		{"lift-source", "reify_lift", []string{"lift", path, "--func", "r6_second", "--mode", "source", "--self-contained", "--detail", "body"}, map[string]any{"path": path, "function": "r6_second", "mode": "source", "self_contained": true, "detail": "body"}},
		{"source-default", "reify_source", []string{"source", path, "--func", "r6_second"}, map[string]any{"path": path, "function": "r6_second"}},
		{"source-map", "reify_source", []string{"source", path, "--func", "r6_second", "--sourcemap", "--self-contained", "--debug-file", path, "--detail", "body"}, map[string]any{"path": path, "function": "r6_second", "sourcemap": true, "self_contained": true, "debug_file": path, "detail": "body"}},
		{"trace", "reify_trace", []string{"trace", path, "--addr", second, "--detail", "full"}, map[string]any{"path": path, "address": second, "detail": "full"}},
		{"symbols", "reify_symbols", []string{"symbols", path, "--limit", "4", "--offset", "1", "--max-symbols", "0", "--detail", "full"}, map[string]any{"path": path, "limit": 4, "offset": 1, "max_symbols": 0, "detail": "full"}},
		{"symbols-default", "reify_symbols", []string{"symbols", path, "--detail", "full"}, map[string]any{"path": path, "detail": "full"}},
		{"symbols-limit0", "reify_symbols", []string{"symbols", path, "--limit", "0", "--detail", "full"}, map[string]any{"path": path, "limit": 0, "detail": "full"}},
		{"symbols-max0", "reify_symbols", []string{"symbols", path, "--max-symbols", "0", "--detail", "full"}, map[string]any{"path": path, "max_symbols": 0, "detail": "full"}},
		{"functions", "reify_functions", []string{"functions", path, "--filter", "leaf_4", "--limit", "3", "--detail", "full"}, map[string]any{"path": path, "filter": "leaf_4", "limit": 3, "detail": "full"}},
		{"sections", "reify_sections", []string{"sections", path, "--limit", "2", "--offset", "1", "--summary", "--detail", "full"}, map[string]any{"path": path, "limit": 2, "offset": 1, "summary": true, "detail": "full"}},
		{"relocs", "reify_relocs", []string{"relocs", path, "--limit", "2", "--offset", "0", "--detail", "full"}, map[string]any{"path": path, "limit": 2, "offset": 0, "detail": "full"}},
		{"dynamic", "reify_dynamic", []string{"dynamic", path, "--limit", "5", "--reachability", "--detail", "full"}, map[string]any{"path": path, "limit": 5, "reachability": true, "detail": "full"}},
		{"imports", "reify_imports", []string{"imports", path, "--limit", "5", "--with-plt", "--detail", "full"}, map[string]any{"path": path, "limit": 5, "with_plt": true, "detail": "full"}},
		{"debuglink", "reify_debuglink", []string{"debuglink", path, "--verify", "--detail", "full"}, map[string]any{"path": path, "verify": true, "detail": "full"}},
		{"strings", "reify_strings", []string{"strings", path, "--min-len", "4", "--limit", "3", "--with-refs", "--detail", "full"}, map[string]any{"path": path, "min_len": 4, "limit": 3, "with_refs": true, "detail": "full"}},
		{"dump", "reify_dump", []string{"dump", path, "--section", ".text", "--limit", "2", "--offset", "1", "--detail", "full"}, map[string]any{"path": path, "section": ".text", "limit": 2, "offset": 1, "detail": "full"}},
		{"dump-file-offset", "reify_dump", []string{"dump", path, "--addr", "0", "--size", "16", "--file-offset", "--clamp", "--detail", "full"}, map[string]any{"path": path, "address": "0", "size": 16, "file_offset": true, "clamp": true, "detail": "full"}},
		{"addr2line", "reify_addr2line", []string{"addr2line", path, "--addr", second, "--inline", "--debug-file", path, "--detail", "full"}, map[string]any{"path": path, "address": second, "inline": true, "debug_file": path, "detail": "full"}},
		{"constants", "reify_constants", []string{"constants", path, "--value", "report fixture", "--substring", "--limit", "2", "--detail", "full"}, map[string]any{"path": path, "value": "report fixture", "substring": true, "limit": 2, "detail": "full"}},
		{"search", "reify_search", []string{"search", path, "--value", "report fixture", "--substring", "--limit", "2", "--detail", "full"}, map[string]any{"path": path, "value": "report fixture", "substring": true, "limit": 2, "detail": "full"}},
		{"explain", "reify_explain", []string{"explain", path, "--addr", second, "--limit", "1", "--offset", "0", "--detail", "full"}, map[string]any{"path": path, "address": second, "limit": 1, "offset": 0, "detail": "full"}},
		{"xref", "reify_xref", []string{"xref", path, "--address", shared, "--with-values", "--sources", "data", "--detail", "full"}, map[string]any{"path": path, "address": shared, "with_values": true, "sources": "data", "detail": "full"}},
		{"xref-from-strings", "reify_xref", []string{"xref", path, "--from-strings", "report", "--sources", "data", "--limit", "1", "--detail", "full"}, map[string]any{"path": path, "from_strings": "report", "sources": "data", "limit": 1, "detail": "full"}},
		{"extract", "reify_extract", []string{"extract", path, "--addr", label, "--kind", "string_c", "--detail", "full"}, map[string]any{"path": path, "address": label, "kind": "string_c", "detail": "full"}},
		{"extract-symbol", "reify_extract", []string{"extract", path, "--symbol", "r6_shared", "--kind", "bytes", "--size", "8", "--debug-file", path, "--detail", "full"}, map[string]any{"path": path, "symbol": "r6_shared", "kind": "bytes", "size": 8, "debug_file": path, "detail": "full"}},
		{"disasm", "reify_disasm", []string{"disasm", path, "--func", "r6_second", "--detail", "full"}, map[string]any{"path": path, "function": "r6_second", "detail": "full"}},
		{"disasm-range", "reify_disasm", []string{"disasm", path, "--range", fmt.Sprintf("%s:0x%x", second, addrs["r6_second"]+0x10), "--resolve-targets", "--detail", "full"}, map[string]any{"path": path, "range": fmt.Sprintf("%s:0x%x", second, addrs["r6_second"]+0x10), "resolve_targets": true, "detail": "full"}},
	}
	seen := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seen[tc.tool] = true
			report := assertCLIMCPParity(t, tc.tool, tc.cli, tc.mcp)
			if report["ok"] != true {
				t.Fatalf("%s not ok: %v", tc.tool, report)
			}
		})
	}
	// Java interface contract (skipped automatically when javac is absent).
	t.Run("java", func(t *testing.T) {
		seen["reify_java"] = true
		jar := buildParityJar(t)
		assertCLIMCPParity(t, "reify_java", []string{"java", jar}, map[string]any{"path": jar})
		assertCLIMCPParity(t, "reify_java", []string{"java", jar, "--class", "Hello", "--source", "--detail", "full"}, map[string]any{"path": jar, "class": "Hello", "source": true, "detail": "full"})
	})
	// Every non-project MCP tool must be represented above.
	all := listMCPTools(t)
	for _, tool := range all {
		if strings.HasPrefix(tool, "reify_project_") || isUnifiedMCPTool(tool) {
			continue
		}
		if !seen[tool] {
			t.Errorf("MCP tool %s has no CLI parity case", tool)
		}
	}
	if runtime.GOOS != "linux" {
		t.Skip("native fixture coverage is Linux-only")
	}
}

func resetStoreDir(t *testing.T, store string) {
	t.Helper()
	if err := os.RemoveAll(store); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestMCPCLIProjectAllToolsParity covers the six project tools with exact
// envelope parity. Mutating setup is replayed per surface on the same store
// path so deterministic output is directly comparable.
func TestMCPCLIProjectAllToolsParity(t *testing.T) {
	path, _ := r6Fixture(t)
	secondPath := r5GitFixture(t)
	baseStore := filepath.Join(t.TempDir(), "store")
	setup := func(surface string) {
		resetStoreDir(t, baseStore)
		if surface == "cli" {
			runCLI(t, "project", "create", path, "--store", baseStore, "--deterministic", "--no-cache", "--json")
			runCLI(t, "project", "create", secondPath, "--store", baseStore, "--deterministic", "--no-cache", "--json")
		} else {
			for _, binary := range []string{path, secondPath} {
				callMCP(t, "reify_project_create", map[string]any{"path": binary, "store": baseStore, "deterministic": true, "no_cache": true})
			}
		}
	}
	setupOne := func(surface string) {
		resetStoreDir(t, baseStore)
		if surface == "cli" {
			runCLI(t, "project", "create", path, "--store", baseStore, "--deterministic", "--no-cache", "--json")
		} else {
			callMCP(t, "reify_project_create", map[string]any{"path": path, "store": baseStore, "deterministic": true, "no_cache": true})
		}
	}
	firstProjectID := func() string {
		report := runCLI(t, "project", "list", "--store", baseStore, "--deterministic", "--no-cache", "--json")
		return report["projects"].([]any)[0].(map[string]any)["project_id"].(string)
	}
	// Read-only commands share one store setup so volatile metadata such as
	// the import timestamp cannot differ between the two reads.
	compareSameStore := func(t *testing.T, cli func() map[string]any, tool string, mcpArgs map[string]any) map[string]any {
		t.Helper()
		setup("cli")
		cliReport := cli()
		mcpReport := callMCP(t, tool, mcpArgs)
		if normalized(t, cliReport) != normalized(t, mcpReport) {
			cliJSON, _ := json.Marshal(cliReport)
			mcpJSON, _ := json.Marshal(mcpReport)
			want, got := string(cliJSON), string(mcpJSON)
			i := 0
			for i < len(want) && i < len(got) && want[i] == got[i] {
				i++
			}
			lo := i - 150
			if lo < 0 {
				lo = 0
			}
			hi := i + 300
			if hi > len(want) {
				hi = len(want)
			}
			hi2 := i + 300
			if hi2 > len(got) {
				hi2 = len(got)
			}
			t.Fatalf("%s CLI/MCP differ at %d\nCLI: %s\nMCP: %s", tool, i, want[lo:hi], got[lo:hi2])
		}
		return mcpReport
	}
	t.Run("create", func(t *testing.T) {
		resetStoreDir(t, baseStore)
		cliCreate := runCLI(t, "project", "create", path, "--store", baseStore, "--deterministic", "--no-cache", "--json")
		resetStoreDir(t, baseStore)
		mcpCreate := callMCP(t, "reify_project_create", map[string]any{"path": path, "store": baseStore, "deterministic": true, "no_cache": true})
		if normalized(t, cliCreate) != normalized(t, mcpCreate) {
			t.Fatal("project create differs on fresh store")
		}
	})
	t.Run("list", func(t *testing.T) {
		report := compareSameStore(t, func() map[string]any {
			return runCLI(t, "project", "list", "--store", baseStore, "--limit", "1", "--offset", "1", "--deterministic", "--json")
		}, "reify_project_list", map[string]any{"store": baseStore, "limit": 1, "offset": 1, "deterministic": true})
		if len(report["projects"].([]any)) != 1 {
			t.Fatalf("list rows: %v", report["projects"])
		}
	})
	t.Run("stats", func(t *testing.T) {
		report := compareSameStore(t, func() map[string]any {
			return runCLI(t, "project", "stats", "--store", baseStore, "--limit", "1", "--offset", "0", "--deterministic", "--json")
		}, "reify_project_stats", map[string]any{"store": baseStore, "limit": 1, "offset": 0, "deterministic": true})
		if report["project"] == nil {
			t.Fatal("stats missing project block")
		}
	})
	t.Run("gc", func(t *testing.T) {
		report := compareSameStore(t, func() map[string]any {
			return runCLI(t, "project", "gc", "--store", baseStore, "--max-size", "1B", "--deterministic", "--json")
		}, "reify_project_gc", map[string]any{"store": baseStore, "max_size": "1B", "deterministic": true})
		if projectObject(t, report)["dry_run"] != true {
			t.Fatalf("gc dry_run: %v", report)
		}
	})
	t.Run("analyze", func(t *testing.T) {
		setupOne("cli")
		projectID := firstProjectID()
		cliAnalyze := runCLI(t, "project", "analyze", projectID, "--func", "r6_second", "--store", baseStore, "--deterministic", "--no-cache", "--json")
		setupOne("mcp")
		mcpAnalyze := callMCP(t, "reify_project_analyze", map[string]any{"project_id": projectID, "function": "r6_second", "store": baseStore, "deterministic": true, "no_cache": true})
		if normalized(t, cliAnalyze) != normalized(t, mcpAnalyze) {
			t.Fatal("project analyze differs")
		}
	})
	t.Run("read", func(t *testing.T) {
		setupOne("cli")
		projectID := firstProjectID()
		runCLI(t, "project", "analyze", projectID, "--func", "r6_second", "--store", baseStore, "--deterministic", "--no-cache", "--json")
		cliSource := runCLI(t, "project", "read", projectID, "--func", "r6_second", "--mode", "source", "--store", baseStore, "--deterministic", "--no-cache", "--json")
		cliSSAIR := runCLI(t, "project", "read", projectID, "--func", "r6_second", "--mode", "ssair", "--store", baseStore, "--deterministic", "--no-cache", "--json")
		setupOne("mcp")
		callMCP(t, "reify_project_analyze", map[string]any{"project_id": projectID, "function": "r6_second", "store": baseStore, "deterministic": true, "no_cache": true})
		mcpSource := callMCP(t, "reify_project_read", map[string]any{"project_id": projectID, "function": "r6_second", "mode": "source", "store": baseStore, "deterministic": true, "no_cache": true})
		mcpSSAIR := callMCP(t, "reify_project_read", map[string]any{"project_id": projectID, "function": "r6_second", "mode": "ssair", "store": baseStore, "deterministic": true, "no_cache": true})
		if normalized(t, cliSource) != normalized(t, mcpSource) || normalized(t, cliSSAIR) != normalized(t, mcpSSAIR) {
			t.Fatal("project read differs")
		}
	})
}

// TestProjectAnalyzeAllDefaultParity guards the project analyze default:
// --max-functions 0 (and an omitted flag) analyzes every function on both
// surfaces instead of the CLI list paging default of 200.
func TestProjectAnalyzeAllDefaultParity(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses cc fixture")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no C compiler")
	}
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "many.c")
	binary := filepath.Join(dir, "many")
	var source strings.Builder
	source.WriteString("#include <stdio.h>\n")
	const count = 205
	for index := 0; index < count; index++ {
		fmt.Fprintf(&source, "int f%03d(int x) { return x + %d; }\n", index, index)
	}
	source.WriteString("int main(void) { int s = 0; ")
	for index := 0; index < count; index++ {
		fmt.Fprintf(&source, "s += f%03d(%d); ", index, index)
	}
	source.WriteString("printf(\"%d\\n\", s); return 0; }\n")
	if err := os.WriteFile(srcPath, []byte(source.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(cc, "-O0", "-g", "-o", binary, srcPath).CombinedOutput(); err != nil {
		t.Skipf("cannot build fixture: %v\n%s", err, output)
	}
	store := filepath.Join(t.TempDir(), "store")
	run := func(surface string) map[string]any {
		resetStoreDir(t, store)
		var projectID string
		if surface == "cli" {
			created := runCLI(t, "project", "create", binary, "--store", store, "--deterministic", "--no-cache", "--json")
			projectID = projectObject(t, created)["project_id"].(string)
			return runCLI(t, "project", "analyze", projectID, "--all", "--store", store, "--deterministic", "--no-cache", "--json")
		}
		created := callMCP(t, "reify_project_create", map[string]any{"path": binary, "store": store, "deterministic": true, "no_cache": true})
		projectID = projectObject(t, created)["project_id"].(string)
		return callMCP(t, "reify_project_analyze", map[string]any{"project_id": projectID, "all": true, "store": store, "deterministic": true, "no_cache": true})
	}
	cliReport := run("cli")
	mcpReport := run("mcp")
	if normalized(t, cliReport) != normalized(t, mcpReport) {
		t.Fatalf("project analyze --all differs: CLI total=%v MCP total=%v",
			cliReport["stats"].(map[string]any)["total"], mcpReport["stats"].(map[string]any)["total"])
	}
	total := int(mcpReport["stats"].(map[string]any)["total"].(float64))
	if total < count {
		t.Fatalf("analyze --all default analyzed %d functions, want at least %d", total, count)
	}
}
