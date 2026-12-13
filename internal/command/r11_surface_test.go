package command_test

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func instructionJSON(t *testing.T, report map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(report["instructions"])
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestBatchJQFlagsTakeSeparateExpressions(t *testing.T) {
	path, _ := r6Fixture(t)
	file := writeBatchFile(t, `{"id":"one","args":["detect","`+path+`","--json"]}`)
	for _, args := range [][]string{
		{"batch", "--file", file, "--jq-lines", ".results[] | .id"},
		{"batch", "--jq-lines", ".results[] | .id", "--file", file},
	} {
		code, raw, stderr := runCommandRaw(t, args...)
		if code != 0 || strings.TrimSpace(string(raw)) != "one" {
			t.Fatalf("%v rc=%d out=%q stderr=%s", args, code, raw, stderr)
		}
	}
	code, raw, stderr := runCommandRaw(t, "batch", "--file", file, "--jq", ".results[] | .id")
	if code != 0 || strings.TrimSpace(string(raw)) != `"one"` {
		t.Fatalf("--jq rc=%d out=%q stderr=%s", code, raw, stderr)
	}
}

func TestJQHexAcceptsHexString(t *testing.T) {
	path := "/bin/ls"
	if _, err := os.Stat(path); err != nil {
		exe, exeErr := os.Executable()
		if exeErr != nil {
			t.Skipf("no host binary: %v", exeErr)
		}
		path = exe
	}
	code, raw, stderr := runCommandRaw(t, "sections", path, "--hex", "--json", "--jq", "hex(.sections[0].address)")
	if code != 0 || !strings.HasPrefix(strings.TrimSpace(string(raw)), `"0x`) {
		t.Fatalf("hex string rc=%d out=%q stderr=%s", code, raw, stderr)
	}
	code, raw, stderr = runCommandRaw(t, "sections", path, "--json", "--jq", "hex(.sections[0].address)")
	if code != 0 || !strings.HasPrefix(strings.TrimSpace(string(raw)), `"0x`) {
		t.Fatalf("hex number rc=%d out=%q stderr=%s", code, raw, stderr)
	}
	code, _, stderr = runCommandRaw(t, "sections", path, "--json", "--jq", `hex("nope")`)
	if code != 2 || !strings.Contains(stderr, "0x-prefixed") {
		t.Fatalf("bad hex rc=%d stderr=%s", code, stderr)
	}
}

func TestDisasmAddressImpliesFunction(t *testing.T) {
	path, addrs := r6Fixture(t)
	start := addrs["r6_second"]
	byName := runCLI(t, "disasm", path, "--func", "r6_second", "--json", "--deterministic")
	if len(byName["instructions"].([]any)) == 0 {
		t.Fatal("fixture function has no instructions")
	}
	byAddress := runCLI(t, "disasm", path, "--addr", fmt.Sprintf("0x%x", start), "--json", "--deterministic")
	if got, want := instructionJSON(t, byAddress), instructionJSON(t, byName); got != want {
		t.Fatalf("--addr differs from --func:\n%s\n%s", got, want)
	}
	mcp := callMCP(t, "reify_disasm", map[string]any{
		"path": path, "address": fmt.Sprintf("0x%x", start), "detail": "full", "deterministic": true,
	})
	if got, want := instructionJSON(t, mcp), instructionJSON(t, byAddress); got != want {
		t.Fatalf("MCP --addr differs:\n%s\n%s", got, want)
	}
	for _, selector := range []string{fmt.Sprintf("0x%x", start), fmt.Sprintf("@0x%x", start)} {
		report := runCLI(t, "disasm", path, "--func", selector, "--json", "--deterministic")
		if got := instructionJSON(t, report); got != instructionJSON(t, byName) {
			t.Fatalf("--func %s differs:\n%s", selector, got)
		}
		mcp := callMCP(t, "reify_disasm", map[string]any{
			"path": path, "function": selector, "detail": "full", "deterministic": true,
		})
		if got := instructionJSON(t, mcp); got != instructionJSON(t, byName) {
			t.Fatalf("MCP --func %s differs:\n%s", selector, got)
		}
	}
	second := byName["instructions"].([]any)[1].(map[string]any)["address"].(float64)
	mid := runCLI(t, "disasm", path, "--addr", fmt.Sprintf("0x%x", uint64(second)), "--json", "--deterministic")
	if got := instructionJSON(t, mid); got != instructionJSON(t, byName) {
		t.Fatalf("mid-function --addr differs:\n%s", got)
	}
	code, _, stderr := runCommandRaw(t, "disasm", path, "--addr", "0x1", "--json")
	if code != 2 || !strings.Contains(stderr, "E_ADDR_UNMAPPED") {
		t.Fatalf("unmapped rc=%d stderr=%s", code, stderr)
	}
	code, _, stderr = runCommandRaw(t, "disasm", path+".missing", "--addr", "0x1", "--json")
	if code != 3 || !strings.Contains(stderr, "input_not_found") {
		t.Fatalf("missing input rc=%d stderr=%s", code, stderr)
	}
}

func TestSourceDetailBodyOmitsInlineData(t *testing.T) {
	path, _ := r6Fixture(t)
	full := runCLI(t, "source", path, "--func", "r6_second", "--detail", "full", "--json", "--deterministic")
	body := runCLI(t, "source", path, "--func", "r6_second", "--detail", "body", "--json", "--deterministic")
	fullSource, bodySource := full["source"].(string), body["source"].(string)
	if !strings.Contains(fullSource, "static uint8_t __reify_data_") {
		t.Fatalf("fixture has no inline data: %s", fullSource)
	}
	if strings.Contains(bodySource, "static uint8_t __reify_data_") || !strings.Contains(bodySource, "data omitted") {
		t.Fatalf("body still inlines data: %s", bodySource)
	}
	if len(bodySource) >= len(fullSource) {
		t.Fatalf("body %d >= full %d", len(bodySource), len(fullSource))
	}
	mcp := callMCP(t, "reify_source", map[string]any{
		"path": path, "function": "r6_second", "detail": "body", "deterministic": true,
	})
	if mcp["source"] != bodySource {
		t.Fatal("MCP source body differs from CLI")
	}
	code, raw, stderr := runCommandRaw(t, "source", "--help")
	if code != 0 || !strings.Contains(string(raw), "--sourcemap") {
		t.Fatalf("source help rc=%d stderr=%s out=%s", code, stderr, raw)
	}
}

func TestJQLinesMultipleExpressionsAndXrefFields(t *testing.T) {
	path, addrs := r6Fixture(t)
	address := fmt.Sprintf("0x%x", addrs["r6_label"])
	code, raw, stderr := runCommandRaw(t, "xref", path, "--addr", address, "--json", "--deterministic", "--jq-lines", ".xrefs|length, .coverage.complete")
	if code != 0 {
		t.Fatalf("xref jq-lines rc=%d stderr=%s", code, stderr)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 || lines[1] != "true" {
		t.Fatalf("jq-lines lines=%v", lines)
	}
	if count, err := strconv.Atoi(lines[0]); err != nil || count == 0 {
		t.Fatalf("xref count %q: %v", lines[0], err)
	}

	report := runCLI(t, "xref", path, "--addr", address, "--json", "--deterministic")
	xrefs := report["xrefs"].([]any)
	if len(xrefs) == 0 {
		t.Fatal("xref fixture has no references")
	}
	first := xrefs[0].(map[string]any)
	if first["from"] == nil || first["to"] == nil {
		t.Fatalf("xref fields: %v", first)
	}
	if _, present := first["address"]; present {
		t.Fatalf("xref record unexpectedly has address: %v", first)
	}
	code, help, _ := runCommandRaw(t, "xref", "--help")
	if code != 0 || !strings.Contains(string(help), "from/to") {
		t.Fatalf("xref help rc=%d out=%s", code, help)
	}
}

func TestSectionsSummaryCLIAndMCPMatch(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	cli := runCLI(t, "sections", "/bin/ls", "--limit", "-1", "--summary", "--json", "--deterministic")
	mcp := callMCP(t, "reify_sections", map[string]any{
		"path": "/bin/ls", "limit": -1, "summary": true, "deterministic": true,
	})
	if got, want := normalized(t, mcp), normalized(t, cli); got != want {
		t.Fatalf("summary differs:\n%s\n%s", got, want)
	}
	if mcp["stats"].(map[string]any)["sections_omitted"] == nil {
		t.Fatalf("MCP summary has no sections_omitted: %v", mcp["stats"])
	}
}
