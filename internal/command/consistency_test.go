package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/yaklang/reify/internal/cli"
	"github.com/yaklang/reify/internal/command"
	"github.com/yaklang/reify/internal/mcp"
)

func runCLI(t *testing.T, args ...string) map[string]any {
	t.Helper()
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), args, cli.Env{Stdin: bytes.NewReader(nil), Stdout: &out, Stderr: &errOut})
	if code != 0 {
		t.Fatalf("CLI %v rc=%d stderr=%s", args, code, errOut.String())
	}
	var value map[string]any
	if err := json.Unmarshal(out.Bytes(), &value); err != nil {
		t.Fatalf("CLI JSON: %v\n%s", err, out.String())
	}
	return value
}

func callMCP(t *testing.T, name string, args map[string]any) map[string]any {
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
	if response.Result.StructuredContent["ok"] != true {
		t.Fatalf("MCP error: %+v", response.Result.StructuredContent)
	}
	return response.Result.StructuredContent
}

func normalized(t *testing.T, value map[string]any) string {
	t.Helper()
	// output_bytes and clipped are CLI output-layer measurements. MCP returns
	// the service report before projection and pretty encoding.
	if stats, ok := value["stats"].(map[string]any); ok {
		delete(stats, "output_bytes")
		delete(stats, "clipped")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCLIAndMCPAreEquivalent(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	path := "/bin/ls"
	sections := runCLI(t, "sections", path, "--json", "--deterministic")
	var textAddress uint64
	for _, raw := range sections["sections"].([]any) {
		section := raw.(map[string]any)
		if section["name"] == ".text" {
			textAddress = uint64(section["vaddr"].(float64))
			break
		}
	}
	if textAddress == 0 {
		t.Fatal("no .text section")
	}
	cases := []struct {
		name string
		cli  []string
		mcp  map[string]any
		tool string
	}{
		{"sections", []string{"sections", path, "--json", "--deterministic"}, map[string]any{"path": path, "deterministic": true}, ""},
		{"functions", []string{"functions", path, "--json", "--deterministic"}, map[string]any{"path": path, "deterministic": true}, ""},
		{"dump", []string{"dump", path, "--section", ".rodata", "--max-bytes", "64", "--json", "--deterministic"}, map[string]any{"path": path, "section": ".rodata", "max_bytes": 64, "deterministic": true}, ""},
		{"strings", []string{"strings", path, "--limit", "5", "--json", "--deterministic"}, map[string]any{"path": path, "limit": 5, "deterministic": true}, ""},
		{"constants", []string{"constants", path, "--value", "GNU", "--substring", "--limit", "5", "--json", "--deterministic"}, map[string]any{"path": path, "value": "GNU", "substring": true, "limit": 5, "deterministic": true}, ""},
		{"relocs", []string{"relocs", path, "--limit", "5", "--json", "--deterministic"}, map[string]any{"path": path, "limit": 5, "deterministic": true}, ""},
		{"xref", []string{"xref", path, "--address", "0x" + strconv.FormatUint(textAddress, 16), "--max-refs", "10", "--progress=false", "--json", "--deterministic"}, map[string]any{"path": path, "addresses": []string{"0x" + strconv.FormatUint(textAddress, 16)}, "max_refs": 10, "deterministic": true}, ""},
		{"extract", []string{"extract", path, "--addr", "0x" + strconv.FormatUint(textAddress, 16), "--kind", "bytes", "--size", "8", "--context", "4", "--json", "--deterministic"}, map[string]any{"path": path, "address": "0x" + strconv.FormatUint(textAddress, 16), "kind": "bytes", "size": 8, "context": 4, "deterministic": true}, ""},
		{"disasm", []string{"disasm", path, "--func", "sub_0x" + strconv.FormatUint(textAddress, 16), "--annotate", "calls,imports,strings", "--detail", "full", "--json", "--deterministic"}, map[string]any{"path": path, "function": "sub_0x" + strconv.FormatUint(textAddress, 16), "annotate": "calls,imports,strings", "detail": "full", "deterministic": true}, ""},
		{"sections-program-headers", []string{"sections", path, "--program-headers", "--json", "--deterministic"}, map[string]any{"path": path, "program_headers": true, "deterministic": true}, "reify_sections"},
		{"functions-fde", []string{"functions", path, "--view", "fde", "--limit", "3", "--json", "--deterministic"}, map[string]any{"path": path, "view": "fde", "limit": 3, "deterministic": true}, "reify_functions"},
		{"strings-refs", []string{"strings", path, "--match-regex", "Usage", "--with-refs", "--limit", "2", "--json", "--deterministic"}, map[string]any{"path": path, "match_regex": "Usage", "with_refs": true, "limit": 2, "deterministic": true}, "reify_strings"},
		{"constants-refs", []string{"constants", path, "--value", "GNU", "--substring", "--with-refs", "--limit", "2", "--json", "--deterministic"}, map[string]any{"path": path, "value": "GNU", "substring": true, "with_refs": true, "limit": 2, "deterministic": true}, "reify_constants"},
		{"disasm-range", []string{"disasm", path, "--range", "0x" + strconv.FormatUint(textAddress, 16) + ":0x" + strconv.FormatUint(textAddress+0x20, 16), "--resolve-targets", "--detail", "full", "--json", "--deterministic"}, map[string]any{"path": path, "range": "0x" + strconv.FormatUint(textAddress, 16) + ":0x" + strconv.FormatUint(textAddress+0x20, 16), "resolve_targets": true, "detail": "full", "deterministic": true}, "reify_disasm"},
		{"symbols-limit", []string{"symbols", path, "--limit", "5", "--json", "--deterministic"}, map[string]any{"path": path, "limit": 5, "deterministic": true}, "reify_symbols"},
		{"detect-limit", []string{"detect", path, "--limit", "5", "--detail", "full", "--json", "--deterministic"}, map[string]any{"path": path, "limit": 5, "detail": "full", "deterministic": true}, "reify_detect"},
		{"sections-limit", []string{"sections", path, "--limit", "5", "--json", "--deterministic"}, map[string]any{"path": path, "limit": 5, "deterministic": true}, "reify_sections"},
		{"dynamic-limit", []string{"dynamic", path, "--limit", "5", "--json", "--deterministic"}, map[string]any{"path": path, "limit": 5, "deterministic": true}, "reify_dynamic"},
		{"constants-limit", []string{"constants", path, "--value", "GNU", "--substring", "--limit", "1", "--json", "--deterministic"}, map[string]any{"path": path, "value": "GNU", "substring": true, "limit": 1, "deterministic": true}, "reify_constants"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fromCLI := runCLI(t, tc.cli...)
			tool := tc.tool
			if tool == "" {
				tool = "reify_" + tc.name
			}
			fromMCP := callMCP(t, tool, tc.mcp)
			if got, want := normalized(t, fromMCP), normalized(t, fromCLI); got != want {
				t.Fatalf("CLI/MCP differ\nCLI: %s\nMCP: %s", want, got)
			}
		})
	}
}

func TestCommandSetsMatch(t *testing.T) {
	// The MCP catalogue test checks the tool implementation; this test checks
	// that every MCP data command is a real CLI command and every spec is unique.
	seen := make(map[string]bool)
	for _, spec := range command.CLI() {
		if seen[spec.Name] {
			t.Fatalf("duplicate CLI command %s", spec.Name)
		}
		seen[spec.Name] = true
	}
	for _, spec := range command.MCP() {
		var out, errOut bytes.Buffer
		code := cli.Run(context.Background(), []string{spec.Name, "--help"}, cli.Env{Stdout: &out, Stderr: &errOut})
		if code != 0 || out.Len() == 0 {
			t.Errorf("CLI command %s missing help: rc=%d out=%q err=%q", spec.Name, code, out.String(), errOut.String())
		}
	}
}
