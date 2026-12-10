package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/yaklang/reify/internal/mcp"
)

func callMCPRaw(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	server := mcp.NewServer(strings.NewReader(string(payload)+"\n"), &out, io.Discard)
	if err := server.Serve(context.Background()); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	var response struct {
		Result struct {
			StructuredContent map[string]any `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &response); err != nil {
		t.Fatalf("MCP JSON: %v\n%s", err, out.String())
	}
	return response.Result.StructuredContent
}

func traceInfo(t *testing.T, report map[string]any) map[string]any {
	t.Helper()
	info, ok := report["trace"].(map[string]any)
	if !ok {
		t.Fatalf("trace block missing: %v", report)
	}
	return info
}

func sourceMapOf(t *testing.T, report map[string]any) map[string]any {
	t.Helper()
	info, ok := report["sourcemap"].(map[string]any)
	if !ok {
		t.Fatalf("sourcemap block missing: %v", report)
	}
	return info
}

// sourceMapLineWithInstructions returns the first emitted line that maps to at
// least one machine instruction.
func sourceMapLineWithInstructions(t *testing.T, info map[string]any) map[string]any {
	t.Helper()
	for _, item := range info["lines"].([]any) {
		line := item.(map[string]any)
		if instructions, _ := line["instructions"].([]any); len(instructions) > 0 {
			return line
		}
	}
	t.Fatalf("sourcemap has no line with instructions: %v", info)
	return nil
}

func TestTraceAddress(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	disasm := runCLI(t, "disasm", path, "--func", "r6_second", "--store", store, "--deterministic", "--json")
	instructions := disasm["instructions"].([]any)
	if len(instructions) < 2 {
		t.Fatalf("fixture instructions: %v", instructions)
	}
	first := instructions[0].(map[string]any)
	address := fmt.Sprintf("0x%x", uint64(first["address"].(float64)))

	report := runCLI(t, "trace", path, "--addr", address, "--store", store, "--deterministic", "--json")
	info := traceInfo(t, report)
	if info["address"] != first["address"] || info["bytes"] != first["bytes"] {
		t.Fatalf("trace bytes: %v want %v", info, first)
	}
	if info["file_offset"] != first["file_offset"] {
		t.Fatalf("file offset: %v want %v", info["file_offset"], first["file_offset"])
	}
	if info["instruction_id"] != "insn_"+address {
		t.Fatalf("instruction id: %v", info["instruction_id"])
	}
	function := info["function"].(map[string]any)
	if function["name"] != "r6_second" || function["address"] != first["address"] {
		t.Fatalf("function: %v", function)
	}
	section := info["section"].(map[string]any)
	if section["name"] != ".text" || section["executable"] != true {
		t.Fatalf("section: %v", section)
	}
	if size, _ := info["size"].(float64); int(size) != len(strings.Fields(info["bytes"].(string))) {
		t.Fatalf("size: %v bytes=%q", info["size"], info["bytes"])
	}
	if report["input"].(map[string]any)["path"] != path {
		t.Fatalf("input: %v", report["input"])
	}

	mcpReport := callMCP(t, "reify_trace", map[string]any{
		"path": path, "address": address, "store": store, "deterministic": true,
	})
	cliJSON, _ := json.Marshal(info)
	mcpJSON, _ := json.Marshal(traceInfo(t, mcpReport))
	if string(cliJSON) != string(mcpJSON) {
		t.Fatalf("trace differs:\n%s\n%s", cliJSON, mcpJSON)
	}
}

func TestTraceAddressUnmapped(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	code, raw, stderr := runCommandRaw(t, "trace", path, "--addr", "0x1", "--store", store, "--json")
	if code != 2 {
		t.Fatalf("unmapped rc=%d stderr=%s", code, stderr)
	}
	var report map[string]any
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	errorInfo, _ := report["error"].(map[string]any)
	if errorInfo["code"] != "E_ADDR_UNMAPPED" {
		t.Fatalf("error: %v", report["error"])
	}

	mcpReport := callMCPRaw(t, "reify_trace", map[string]any{"path": path, "address": "0x1", "store": store})
	if mcpReport["ok"] != false {
		t.Fatalf("MCP unmapped: %v", mcpReport)
	}
}

func TestTraceFormValidation(t *testing.T) {
	path, _ := r6Fixture(t)
	for _, args := range [][]string{
		{"trace", path, "--json"},
		{"trace", path, "--func", "r6_second", "--json"},
		{"trace", path, "--line", "3", "--json"},
		{"trace", path, "--func", "r6_second", "--line", "3", "--addr", "0x40100f", "--json"},
	} {
		if code, _, _ := runCommandRaw(t, args...); code != 2 {
			t.Fatalf("%v rc=%d", args, code)
		}
	}
}

func TestSourceMapEngine(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	report := runCLI(t, "source", path, "--func", "r6_second", "--sourcemap", "--store", store, "--deterministic", "--json")
	info := sourceMapOf(t, report)
	if info["available"] != true || info["reason"] != nil {
		t.Fatalf("sourcemap: %v", info)
	}
	function := info["function"].(map[string]any)
	if function["name"] != "r6_second" || function["address"] == float64(0) {
		t.Fatalf("function: %v", function)
	}
	line := sourceMapLineWithInstructions(t, info)
	if line["line"].(float64) <= 0 || line["text"] == "" {
		t.Fatalf("line: %v", line)
	}
	instruction := line["instructions"].([]any)[0].(map[string]any)
	if instruction["address"] == float64(0) || instruction["id"] == "" ||
		instruction["section"] != ".text" || instruction["bytes"] == "" {
		t.Fatalf("instruction: %v", instruction)
	}
	if size, _ := instruction["size"].(float64); int(size) != len(strings.Fields(instruction["bytes"].(string))) {
		t.Fatalf("instruction size: %v", instruction)
	}
	if offset, _ := instruction["file_offset"].(float64); offset <= 0 {
		t.Fatalf("file offset: %v", instruction)
	}
	// The source text itself is still returned.
	if report["source"] == "" {
		t.Fatal("source text missing")
	}

	mcpReport := callMCP(t, "reify_source", map[string]any{
		"path": path, "function": "r6_second", "sourcemap": true, "detail": "full",
		"store": store, "deterministic": true,
	})
	cliJSON, _ := json.Marshal(info)
	mcpJSON, _ := json.Marshal(sourceMapOf(t, mcpReport))
	if string(cliJSON) != string(mcpJSON) {
		t.Fatalf("sourcemap differs:\n%s\n%s", cliJSON, mcpJSON)
	}
}

func TestSourceMapCacheMissing(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	// A plain source render caches the text without a sourcemap.
	runCLI(t, "source", path, "--func", "r6_second", "--store", store, "--deterministic", "--json")

	cached := runCLI(t, "source", path, "--func", "r6_second", "--sourcemap", "--store", store, "--deterministic", "--json")
	if cache := cached["cache"].(map[string]any); cache["hit"] != true {
		t.Fatalf("expected a cache hit: %v", cache)
	}
	info := sourceMapOf(t, cached)
	if info["available"] != false || info["reason"] != "cache_missing" {
		t.Fatalf("sourcemap: %v", info)
	}
	if lines, _ := info["lines"].([]any); len(lines) != 0 {
		t.Fatalf("cache miss returned lines: %v", info["lines"])
	}
	found := false
	for _, item := range cached["diagnostics"].([]any) {
		diagnostic := item.(map[string]any)
		if diagnostic["code"] == "sourcemap_unavailable" && strings.Contains(fmt.Sprint(diagnostic["message"]), "--refresh") {
			found = true
		}
	}
	if !found {
		t.Fatalf("diagnostics: %v", cached["diagnostics"])
	}

	refreshed := runCLI(t, "source", path, "--func", "r6_second", "--sourcemap", "--refresh", "--store", store, "--deterministic", "--json")
	if info := sourceMapOf(t, refreshed); info["available"] != true {
		t.Fatalf("refreshed sourcemap: %v", info)
	}
}

func TestTraceLine(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	source := runCLI(t, "source", path, "--func", "r6_second", "--sourcemap", "--store", store, "--deterministic", "--json")
	line := sourceMapLineWithInstructions(t, sourceMapOf(t, source))
	number := int(line["line"].(float64))

	traced := runCLI(t, "trace", path, "--func", "r6_second", "--line", strconv.Itoa(number), "--store", store, "--deterministic", "--json")
	info := traceInfo(t, traced)
	if info["line"] != line["line"] || info["source_text"] != line["text"] {
		t.Fatalf("trace line: %v want %v", info, line)
	}
	if info["function"].(map[string]any)["name"] != "r6_second" {
		t.Fatalf("trace function: %v", info["function"])
	}
	cliJSON, _ := json.Marshal(info["instructions"])
	mcpJSON, _ := json.Marshal(line["instructions"])
	if string(cliJSON) != string(mcpJSON) {
		t.Fatalf("trace instructions differ:\n%s\n%s", cliJSON, mcpJSON)
	}

	mcpReport := callMCP(t, "reify_trace", map[string]any{
		"path": path, "function": "r6_second", "line": number, "store": store, "deterministic": true,
	})
	cliJSON, _ = json.Marshal(info)
	mcpJSON, _ = json.Marshal(traceInfo(t, mcpReport))
	if string(cliJSON) != string(mcpJSON) {
		t.Fatalf("trace differs:\n%s\n%s", cliJSON, mcpJSON)
	}
}

func TestTraceLineCacheMissing(t *testing.T) {
	path, _ := r6Fixture(t)
	mapStore := t.TempDir()
	source := runCLI(t, "source", path, "--func", "r6_second", "--sourcemap", "--store", mapStore, "--deterministic", "--json")
	number := int(sourceMapLineWithInstructions(t, sourceMapOf(t, source))["line"].(float64))

	plainStore := t.TempDir()
	runCLI(t, "source", path, "--func", "r6_second", "--store", plainStore, "--deterministic", "--json")
	code, raw, stderr := runCommandRaw(t, "trace", path, "--func", "r6_second", "--line", strconv.Itoa(number), "--store", plainStore, "--deterministic", "--json")
	if code != 4 || !strings.Contains(stderr, "cache_missing") {
		t.Fatalf("cache-missing trace rc=%d stderr=%s", code, stderr)
	}
	var report map[string]any
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if info, _ := report["error"].(map[string]any); info["code"] != "sourcemap_unavailable" {
		t.Fatalf("error: %v", report["error"])
	}

	refreshed := runCLI(t, "trace", path, "--func", "r6_second", "--line", strconv.Itoa(number), "--store", plainStore, "--refresh", "--deterministic", "--cache-status", "--json")
	if cache := refreshed["cache"].(map[string]any); cache["hit"] != false {
		t.Fatalf("refresh hit: %v", cache)
	}
	if info := traceInfo(t, refreshed); len(info["instructions"].([]any)) == 0 {
		t.Fatalf("refreshed trace: %v", info)
	}
}

func TestTraceLineWithoutInstructions(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	source := runCLI(t, "source", path, "--func", "r6_second", "--sourcemap", "--store", store, "--deterministic", "--json")
	var syntaxOnly int
	for _, item := range sourceMapOf(t, source)["lines"].([]any) {
		line := item.(map[string]any)
		if instructions, _ := line["instructions"].([]any); len(instructions) == 0 {
			syntaxOnly = int(line["line"].(float64))
			break
		}
	}
	if syntaxOnly == 0 {
		t.Fatal("fixture has no syntax-only line")
	}
	code, raw, _ := runCommandRaw(t, "trace", path, "--func", "r6_second", "--line", strconv.Itoa(syntaxOnly), "--store", store, "--json")
	if code != 4 {
		t.Fatalf("syntax-only rc=%d json=%s", code, raw)
	}
	var report map[string]any
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	errorInfo, _ := report["error"].(map[string]any)
	if errorInfo["code"] != "sourcemap_unavailable" {
		t.Fatalf("error: %v", report["error"])
	}
}

func TestTraceLineMissingLine(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	code, _, stderr := runCommandRaw(t, "trace", path, "--func", "r6_second", "--line", "9999", "--store", store, "--json")
	if code != 2 || !strings.Contains(stderr, "not in the sourcemap") {
		t.Fatalf("missing line rc=%d stderr=%s", code, stderr)
	}
}
