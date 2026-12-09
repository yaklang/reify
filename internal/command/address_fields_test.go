package command_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaklang/reify/internal/command"
)

func TestAddressFieldContract(t *testing.T) {
	path, addrs := r6Fixture(t)
	label := fmt.Sprintf("0x%x", addrs["r6_label"])

	sections := equivalent(t, "sections", path, nil, map[string]any{})
	section := sections["sections"].([]any)[0].(map[string]any)
	if section["address"] != section["vaddr"] || section["file_offset"] != section["offset"] {
		t.Fatalf("section aliases: %v", section)
	}

	stringsReport := equivalent(t, "strings", path, []string{"--min-len", "4"}, map[string]any{"min_len": 4})
	for _, item := range stringsReport["strings"].([]any) {
		record := item.(map[string]any)
		if record["size"] != record["length"] {
			t.Fatalf("string aliases: %v", record)
		}
	}

	constants := equivalent(t, "constants", path, []string{"--value", "report fixture"}, map[string]any{"value": "report fixture"})
	for _, item := range constants["constants"].([]any) {
		c := item.(map[string]any)
		if c["value"] != c["preview"] || c["size"] == nil {
			t.Fatalf("constant aliases: %v", c)
		}
	}

	extract := equivalent(t, "extract", path, []string{"--addr", label, "--kind", "string_c"},
		map[string]any{"address": label, "kind": "string_c"})
	extracted := extract["extracts"].([]any)[0].(map[string]any)
	if extracted["value"] != extracted["string_value"] {
		t.Fatalf("extract value mirror: %v", extracted)
	}

	dump := equivalent(t, "dump", path, []string{"--addr", label, "--size", "8"},
		map[string]any{"address": label, "size": 8})
	if dump["dump"].(map[string]any)["section"] != ".rodata" {
		t.Fatalf("dump section not resolved: %v", dump["dump"])
	}

	documented, err := os.ReadFile(filepath.Join("..", "..", "docs", "ADDRESS-FIELDS.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range command.CLI() {
		if !strings.Contains(string(documented), "`reify "+spec.Name+"`") {
			t.Errorf("docs/ADDRESS-FIELDS.md has no row for reify %s", spec.Name)
		}
	}
}

func TestDumpTextJSONIsUsageError(t *testing.T) {
	path, addrs := r6Fixture(t)
	code, _, stderr := runCommandRaw(t, "dump", path, "--addr", fmt.Sprintf("0x%x", addrs["r6_label"]), "--size", "16", "--format", "text", "--json")
	if code != 2 || !strings.Contains(stderr, "cannot be combined with --json") {
		t.Fatalf("rc=%d stderr=%s", code, stderr)
	}
}

func writeBatchFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "requests.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func decodeBatch(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("batch JSON: %v\n%s", err, raw)
	}
	return value
}

func TestBatchRequestsRunInOneProcess(t *testing.T) {
	path, _ := r6Fixture(t)
	file := writeBatchFile(t, `[
  {"id": "sec", "args": ["sections", "`+path+`", "--name", ".text", "--deterministic"]},
  ["strings", "`+path+`", "--min-len", "4", "--deterministic"]
]`)

	for _, args := range [][]string{
		{"batch", "--file", file},
		{"batch", file},
	} {
		code, raw, stderr := runCommandRaw(t, args...)
		if code != 0 {
			t.Fatalf("%v rc=%d stderr=%s", args, code, stderr)
		}
		report := decodeBatch(t, raw)
		results := report["results"].([]any)
		if len(results) != 2 || results[0].(map[string]any)["id"] != "sec" || results[1].(map[string]any)["id"] != "1" {
			t.Fatalf("results: %v", results)
		}
		sections := results[0].(map[string]any)["report"].(map[string]any)
		stringsReport := results[1].(map[string]any)["report"].(map[string]any)
		if normalized(t, sections) != normalized(t, callMCP(t, "reify_sections", map[string]any{
			"path": path, "name": ".text", "deterministic": true,
		})) {
			t.Fatal("batch sections report differs from reify_sections")
		}
		if normalized(t, stringsReport) != normalized(t, callMCP(t, "reify_strings", map[string]any{
			"path": path, "min_len": 4, "deterministic": true,
		})) {
			t.Fatal("batch strings report differs from reify_strings")
		}
		if report["stats"].(map[string]any)["batch_ok"] != float64(2) {
			t.Fatalf("stats: %v", report["stats"])
		}
	}

	code, raw, _ := runCommandRaw(t, "batch", "--file", writeBatchFile(t, "{\"requests\":[{\"args\":[\"detect\",\""+path+"\"]}]}"), "--jq", ".results | length")
	if code != 0 || strings.TrimSpace(string(raw)) != "1" {
		t.Fatalf("envelope + jq: rc=%d out=%q", code, raw)
	}

	code, raw, _ = runCommandRaw(t, "batch", "--file", writeBatchFile(t, "{\"args\":[\"detect\",\""+path+"\"]}"), "--hex")
	hexed := decodeBatch(t, raw)["results"].([]any)[0].(map[string]any)["report"].(map[string]any)
	if code != 0 || !strings.HasPrefix(hexed["entry_point"].(string), "0x") {
		t.Fatalf("hex not propagated: rc=%d entry=%v", code, hexed["entry_point"])
	}
}

func TestBatchJSONLAndFailFast(t *testing.T) {
	path, _ := r6Fixture(t)
	file := writeBatchFile(t, "{\"id\":\"a\",\"args\":[\"detect\",\""+path+"\"]}\n{\"id\":\"b\",\"args\":[\"sections\",\""+path+"\"]}\n")
	code, raw, stderr := runCommandRaw(t, "batch", "--file", file)
	if code != 0 {
		t.Fatalf("JSONL rc=%d stderr=%s", code, stderr)
	}
	if report := decodeBatch(t, raw); len(report["results"].([]any)) != 2 {
		t.Fatalf("JSONL results: %v", report["results"])
	}

	file = writeBatchFile(t, `[{"args":["disasm", "`+path+`", "--func", "missing"]}, {"args":["detect", "`+path+`"]}]`)
	code, raw, _ = runCommandRaw(t, "batch", "--file", file, "--fail-fast")
	report := decodeBatch(t, raw)
	results := report["results"].([]any)
	if code != 5 || len(results) != 2 || results[0].(map[string]any)["ok"] != false || results[1].(map[string]any)["skipped"] != true {
		t.Fatalf("fail-fast rc=%d results=%v", code, results)
	}
	if report["stats"].(map[string]any)["batch_skipped"] != float64(1) {
		t.Fatalf("skipped stats: %v", report["stats"])
	}

	code, raw, _ = runCommandRaw(t, "batch", "--file", writeBatchFile(t, `[{"args":["batch", "`+path+`"]}]`))
	if code != 5 || !strings.Contains(string(raw), "nested batch is not supported") {
		t.Fatalf("nested batch rc=%d out=%s", code, raw)
	}

	for _, content := range []string{"", "{}", "not json"} {
		code, _, stderr := runCommandRaw(t, "batch", "--file", writeBatchFile(t, content))
		if code != 2 || stderr == "" {
			t.Fatalf("malformed %q: rc=%d stderr=%s", content, code, stderr)
		}
	}
}
