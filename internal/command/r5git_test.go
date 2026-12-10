package command_test

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yaklang/reify/internal/cli"
)

// Use an ELF we control rather than fixed addresses in a distribution's git.
func r5GitFixture(t *testing.T, linkerFlags ...string) string {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture uses x86-64 ELF")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("fixture needs a C linker")
	}
	path := filepath.Join(t.TempDir(), "fixture")
	args := append([]string{"-no-pie", "-o", path}, linkerFlags...)
	if out, err := exec.Command(cc, append(args, "testdata/r5git_amd64.S")...).CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v\n%s", err, out)
	}
	return path
}

func runCommandRaw(t *testing.T, args ...string) (int, []byte, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), args, cli.Env{Stdin: bytes.NewReader(nil), Stdout: &out, Stderr: &errOut})
	return code, out.Bytes(), errOut.String()
}

func TestDisasmInstructionPages(t *testing.T) {
	path := r5GitFixture(t)
	for _, tc := range []struct {
		name                string
		limit, offset, want int
	}{
		{"default", -1, 0, 372}, {"explicit-zero", 0, 0, 372}, {"last", 200, 200, 172}, {"empty", 5, 400, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"disasm", path, "--func", "long_rows", "--json", "--deterministic"}
			params := map[string]any{"path": path, "function": "long_rows", "deterministic": true}
			if tc.name != "default" {
				args = append(args, "--limit", strconv.Itoa(tc.limit), "--offset", strconv.Itoa(tc.offset))
				params["limit"], params["offset"] = tc.limit, tc.offset
			}
			r := runCLI(t, args...)
			if normalized(t, r) != normalized(t, callMCP(t, "reify_disasm", params)) {
				t.Fatal("CLI and MCP instruction pages differ")
			}
			rows := r["instructions"].([]any)
			stats := r["stats"].(map[string]any)
			clipped := tc.want < 372
			if len(rows) != tc.want || stats["returned"] != float64(tc.want) || stats["total"] != float64(372) ||
				stats["clipped"] != clipped || slices.Contains(r["truncated"].([]any), any("instructions")) != clipped {
				t.Fatalf("len=%d stats=%v truncated=%v", len(rows), stats, r["truncated"])
			}
			if tc.want > 0 && rows[len(rows)-1].(map[string]any)["text"] != "ret" {
				t.Fatal("missing final instruction")
			}
			if clipped && !slices.ContainsFunc(r["diagnostics"].([]any), func(v any) bool {
				d := v.(map[string]any)
				return d["code"] == "instructions_paged" && d["message"] == fmt.Sprintf("limit=%d offset=%d returned=%d total=372", tc.limit, tc.offset, tc.want)
			}) {
				t.Fatalf("missing page diagnostic: %v", r["diagnostics"])
			}
		})
	}
}

func TestSearchFindsByValueAndStringsEnumerates(t *testing.T) {
	path := r5GitFixture(t)
	matched := runCLI(t, "search", path, "--value", "REIFY_MARKER", "--substring", "--limit", "-1", "--json", "--deterministic")
	values := constantValues(t, matched)
	if len(values) != 2 {
		t.Fatalf("search --substring returned %d values: %v", len(values), values)
	}
	for _, value := range values {
		if !strings.Contains(value, "reify_marker_tail") {
			t.Fatalf("search --substring preview %q does not contain the match", value)
		}
	}
	mcpMatches := callMCP(t, "reify_search", map[string]any{
		"path": path, "value": "REIFY_MARKER", "substring": true, "limit": -1, "deterministic": true,
	})
	if normalized(t, map[string]any{"constants": matched["constants"]}) != normalized(t, map[string]any{"constants": mcpMatches["constants"]}) {
		t.Fatal("CLI search and MCP reify_search differ")
	}
	// A regex metacharacter is literal text in substring mode.
	if values := constantValues(t, runCLI(t, "search", path, "--value", "alpha(", "--substring", "--limit", "-1", "--json", "--deterministic")); len(values) != 0 {
		t.Fatalf("literal metacharacter matched %v", values)
	}
	if values := constantValues(t, runCLI(t, "search", path, "--value", "alpha_", "--regex", "--limit", "-1", "--json", "--deterministic")); len(values) != 1 || !strings.Contains(values[0], "alpha_") {
		t.Fatalf("search --regex is not a regex: %v", values)
	}
	code, _, stderr := runCommandRaw(t, "strings", path, "--match", "REIFY_MARKER", "--json")
	if code != 2 || !strings.Contains(stderr, "reify search") {
		t.Fatalf("strings --match rc=%d stderr=%s", code, stderr)
	}
	if values := stringValues(t, runCLI(t, "strings", path, "--min-len", "4", "--limit", "-1", "--json", "--deterministic")); !slices.Contains(values, "alpha_reify_marker_tail") {
		t.Fatalf("strings enumeration lost a printable run: %v", values)
	}
}

func stringValues(t *testing.T, report map[string]any) []string {
	t.Helper()
	result := make([]string, 0)
	for _, raw := range report["strings"].([]any) {
		result = append(result, raw.(map[string]any)["value"].(string))
	}
	return result
}

func constantValues(t *testing.T, report map[string]any) []string {
	t.Helper()
	result := make([]string, 0)
	for _, raw := range report["constants"].([]any) {
		result = append(result, raw.(map[string]any)["preview"].(string))
	}
	return result
}

func TestCallsFocusContainedInFunction(t *testing.T) {
	path := r5GitFixture(t)
	var mainAddress uint64
	for _, raw := range runCLI(t, "functions", path, "--limit", "-1", "--json", "--deterministic")["functions"].([]any) {
		function := raw.(map[string]any)
		if function["name"] == "main" {
			mainAddress = uint64(function["address"].(float64))
		}
	}
	if mainAddress == 0 {
		t.Fatal("fixture has no main")
	}
	report := runCLI(t, "calls", path, "--func", fmt.Sprintf("0x%x", mainAddress+1), "--depth", "1", "--json", "--deterministic")
	if normalized(t, report) != normalized(t, callMCP(t, "reify_calls", map[string]any{
		"path": path, "function": fmt.Sprintf("0x%x", mainAddress+1), "depth": 1, "deterministic": true,
	})) {
		t.Fatal("CLI and MCP focus snapping differ")
	}
	edges := report["calls"].([]any)
	if len(edges) == 0 {
		t.Fatal("a call-site address inside main returned no call")
	}
	for _, raw := range edges {
		if uint64(raw.(map[string]any)["caller"].(float64)) != mainAddress {
			t.Fatalf("edge caller is not main: %v", raw)
		}
	}
	functions := report["functions"].([]any)
	if len(functions) != 1 || uint64(functions[0].(map[string]any)["address"].(float64)) != mainAddress {
		t.Fatalf("focus did not snap to main: %v", functions)
	}
	if !slices.ContainsFunc(report["diagnostics"].([]any), func(v any) bool {
		d := v.(map[string]any)
		return d["code"] == "focus_contained" && strings.Contains(d["message"].(string), "main")
	}) {
		t.Fatalf("missing focus_contained diagnostic: %v", report["diagnostics"])
	}
	empty := runCLI(t, "calls", path, "--func", "long_rows", "--direction", "callees", "--json", "--deterministic")
	if value, ok := empty["calls"]; !ok || value == nil || len(value.([]any)) != 0 {
		t.Fatalf("empty call list must be []: %v", empty["calls"])
	}
	code, _, stderr := runCommandRaw(t, "calls", path, "--addr", "0x1", "--json", "--deterministic")
	if code != 2 || !strings.Contains(stderr, "not inside a recovered function") {
		t.Fatalf("bad focus rc=%d stderr=%s", code, stderr)
	}
}

func TestImportsPLTAndGOT(t *testing.T) {
	path := r5GitFixture(t)
	check := func(args []string) {
		t.Helper()
		records := map[string]map[string]any{}
		for _, raw := range runCLI(t, args...)["imports"].([]any) {
			record := raw.(map[string]any)
			records[record["name"].(string)] = record
		}
		puts := records["puts"]
		plt, got := uint64(puts["plt"].(float64)), uint64(puts["got"].(float64))
		if plt == 0 || got == 0 || plt == got {
			t.Fatalf("puts plt=%#x got=%#x", plt, got)
		}
		strlen := records["strlen"]
		if strlen == nil || uint64(strlen["got"].(float64)) == 0 {
			t.Fatalf("strlen has no GOT slot: %v", strlen)
		}
	}
	check([]string{"imports", path, "--limit", "-1", "--json", "--deterministic"})
	// --with-plt scans boundaries; the loader join must already be present.
	check([]string{"imports", path, "--with-plt", "--limit", "-1", "--json", "--deterministic"})
	cli := runCLI(t, "imports", path, "--limit", "-1", "--json", "--deterministic")
	mcp := callMCP(t, "reify_imports", map[string]any{"path": path, "limit": -1, "deterministic": true})
	if normalized(t, cli) != normalized(t, mcp) {
		t.Fatal("CLI and MCP import joins differ")
	}
}

func TestJQHexLiteral(t *testing.T) {
	path := r5GitFixture(t)
	code, raw, stderr := runCommandRaw(t, "sections", path, "--jq", `["0x10", 0x10, 0xFF]`)
	if code != 0 {
		t.Fatalf("hex literals rc=%d stderr=%s", code, stderr)
	}
	if got := strings.TrimSpace(string(raw)); got != `["0x10",16,255]` {
		t.Fatalf("hex literal rewrite: %s", got)
	}
	var textAddress uint64
	for _, raw := range runCLI(t, "sections", path, "--json", "--deterministic")["sections"].([]any) {
		section := raw.(map[string]any)
		if section["name"] == ".text" {
			textAddress = uint64(section["vaddr"].(float64))
		}
	}
	if textAddress == 0 {
		t.Fatal("fixture has no .text")
	}
	code, raw, stderr = runCommandRaw(t, "sections", path, "--jq", fmt.Sprintf(".[] | select(.vaddr == 0x%x) | .name", textAddress))
	if code != 0 || strings.TrimSpace(string(raw)) != `".text"` {
		t.Fatalf("hex comparison rc=%d out=%q stderr=%s", code, raw, stderr)
	}
}
