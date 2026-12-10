package command_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestR7JQLinesInputOrder(t *testing.T) {
	path := r5GitFixture(t)
	const expr = `.strings[] | .value`
	common := []string{"strings", "--json", "--filter", "value~reify_marker"}
	for _, args := range [][]string{
		{"--jq-lines", expr, path},
		{path, "--jq-lines", expr},
		{"--jq-lines=" + expr, path},
		{"--jq", expr, "--jq-lines", path},
		{"--jq-lines", path, "--jq", expr},
		{"--jq-lines", expr, "--limit", "-1", "--", path},
	} {
		code, out, stderr := runCommandRaw(t, append(common, args...)...)
		if code != 0 || string(out) != "alpha_reify_marker_tail\nbeta_reify_marker_tail\n" {
			t.Errorf("%q: code=%d, stdout=%q, stderr=%s", args, code, out, stderr)
		}
	}
	// An explicit jq expression must not hide an actual second input.
	code, _, stderr := runCommandRaw(t, "strings", "--jq", expr, "--jq-lines", path, path)
	if code != 2 || !strings.Contains(stderr, "exactly one input") {
		t.Fatalf("two inputs: rc=%d stderr=%s", code, stderr)
	}
	// Two existing paths are two inputs, not an expression and a path.
	second := filepath.Join(t.TempDir(), "second")
	if err := os.WriteFile(second, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runCommandRaw(t, "strings", "--jq-lines", path, second)
	if code != 2 || !strings.Contains(stderr, "exactly one input") {
		t.Fatalf("--jq-lines with two paths: rc=%d stderr=%s", code, stderr)
	}
}

func TestR7DisasmLineWindow(t *testing.T) {
	path := r5GitFixture(t)
	base := []string{"disasm", path, "--func", "long_rows"}
	run := func(args ...string) ([]string, string) {
		t.Helper()
		code, out, stderr := runCommandRaw(t, append(append([]string{}, base...), args...)...)
		if code != 0 {
			t.Fatalf("%q: rc=%d stderr=%s", args, code, stderr)
		}
		text := strings.TrimSuffix(string(out), "\n")
		return strings.Split(text, "\n"), text
	}
	all, _ := run()
	if len(all) != 373 || !strings.HasPrefix(all[0], "0x") || all[372] != "Instructions: 372" {
		t.Fatalf("default text paging changed: %d lines, first=%q last=%q", len(all), all[0], all[len(all)-1])
	}
	jsonRows := func(args ...string) []any {
		t.Helper()
		return runCLI(t, append(append([]string{}, base...), append([]string{"--json"}, args...)...)...)["instructions"].([]any)
	}
	windowMatches := func(lines []string, args ...string) {
		t.Helper()
		rows := jsonRows(args...)
		if len(rows) == 0 || len(lines) != len(rows)+1 {
			t.Fatalf("%q: %d lines for %d instructions", args, len(lines), len(rows))
		}
		for index, raw := range rows {
			address := uint64(raw.(map[string]any)["address"].(float64))
			if !strings.HasPrefix(lines[index], fmt.Sprintf("0x%x ", address)) {
				t.Fatalf("%q: line %d %q is not instruction 0x%x", args, index+1, lines[index], address)
			}
		}
	}
	lines, text := run("--offset", "2", "--limit", "3")
	windowMatches(lines, "--offset", "2", "--limit", "3")
	if lines[3] != "Instructions: 3 of 372" {
		t.Fatalf("offset/limit footer: %q", lines[3])
	}
	// --lines is the same absolute window as --offset/--limit, 1-based.
	if same, _ := run("--lines", "3-5"); strings.Join(same, "\n") != text {
		t.Fatalf("--lines 3-5 != --offset 2 --limit 3:\n%s", strings.Join(same, "\n"))
	}
	lines, _ = run("--lines", "5-8")
	windowMatches(lines, "--lines", "5-8")
	if len(lines) != 5 || lines[4] != "Instructions: 4 of 372" {
		t.Fatalf("--lines 5-8: %q", lines)
	}
	if tail, _ := run("--lines", "370-"); len(tail) != 4 || !strings.HasPrefix(tail[0], "0x") || tail[3] != "Instructions: 3 of 372" {
		t.Fatalf("open-ended --lines: %q", tail)
	}
	if head, _ := run("--lines", "-2"); len(head) != 3 || head[2] != "Instructions: 2 of 372" {
		t.Fatalf("open-start --lines: %q", head)
	}
	if single, _ := run("--lines", "372"); len(single) != 2 || !strings.HasPrefix(single[0], "0x"+hexAddress(jsonRows("--offset", "371"))+" ") || single[1] != "Instructions: 1 of 372" {
		t.Fatalf("single --lines: %q", single)
	}
	// The same window pages instructions[] for JSON.
	pick := func(report map[string]any) string {
		stats := report["stats"].(map[string]any)
		raw, err := json.Marshal(map[string]any{
			"instructions": report["instructions"], "truncated": report["truncated"],
			"limit": stats["limit"], "returned": stats["returned"], "total": stats["total"],
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if pick(runCLI(t, append(append([]string{}, base...), "--json", "--lines", "5-8")...)) !=
		pick(runCLI(t, append(append([]string{}, base...), "--json", "--offset", "4", "--limit", "4")...)) {
		t.Fatal("--lines and --offset/--limit JSON pages differ")
	}
	if rows := jsonRows("--lines", "5-8"); len(rows) != 4 {
		t.Fatalf("--lines JSON returned %d instructions", len(rows))
	}
	for _, args := range [][]string{
		{"--lines", "0-3"}, {"--lines", "9-2"}, {"--lines", "x"}, {"--lines", "3-5", "--limit", "2"}, {"--lines", "3-5", "--offset", "1"},
	} {
		code, _, stderr := runCommandRaw(t, append(append([]string{}, base...), args...)...)
		if code != 2 || !strings.Contains(stderr, "lines") {
			t.Errorf("%q: rc=%d stderr=%s", args, code, stderr)
		}
	}
}

func hexAddress(rows []any) string {
	return fmt.Sprintf("%x", uint64(rows[0].(map[string]any)["address"].(float64)))
}

func TestR7ExtractValueAlias(t *testing.T) {
	path := r5GitFixture(t)
	report := runCLI(t, "extract", path, "--addr", "1", "--file-offset", "--kind", "u16", "--json")
	items := report["extracts"].([]any)
	if len(items) != 1 {
		t.Fatalf("extracts=%v", report["extracts"])
	}
	item := items[0].(map[string]any)
	if item["value"] != float64(0x4c45) || item["uint_value"] != float64(0x4c45) {
		t.Fatalf("u16 value alias: %v", item)
	}
	single := report["extract"].(map[string]any)
	if single["value"] != item["value"] {
		t.Fatalf("extract.value %v != extracts[0].value %v", single["value"], item["value"])
	}
	code, raw, stderr := runCommandRaw(t, "extract", path, "--addr", "1", "--file-offset", "--kind", "u16", "--json", "--jq", ".extracts[0].value")
	if code != 0 || strings.TrimSpace(string(raw)) != "19525" {
		t.Fatalf("jq value: rc=%d raw=%q stderr=%s", code, raw, stderr)
	}
	// A string kind fills the same alias with text.
	message := runCLI(t, "search", path, "--value", "alpha_reify_marker_tail", "--json", "--limit", "-1")["constants"].([]any)[0].(map[string]any)
	text := runCLI(t, "extract", path, "--addr", fmt.Sprintf("0x%x", uint64(message["address"].(float64))), "--kind", "string_c", "--json")
	if got := text["extracts"].([]any)[0].(map[string]any)["value"]; got != "alpha_reify_marker_tail" {
		t.Fatalf("string value alias: %v", got)
	}
	// bytes has no scalar typed field; value repeats the raw bytes as hex so
	// one key works for every kind.
	binary := runCLI(t, "extract", path, "--addr", "1", "--file-offset", "--kind", "bytes", "--size", "4", "--json")
	binaryItem := binary["extracts"].([]any)[0].(map[string]any)
	value, _ := binaryItem["value"].(string)
	if value == "" || len(value) != 8 {
		t.Fatalf("bytes value alias: %v", binaryItem)
	}
}

func TestR7AnnotateOnlyKeepsAnnotationRows(t *testing.T) {
	path := r5GitFixture(t)
	report := runCLI(t, "disasm", path, "--func", "main", "--json", "--annotate", "strings", "--annotate-only")
	rows := report["instructions"].([]any)
	if len(rows) != 2 {
		t.Fatalf("annotate-only returned %d rows, want 2 string hits", len(rows))
	}
	for _, raw := range rows {
		item := raw.(map[string]any)
		annotations, _ := item["annotations"].([]any)
		if len(annotations) == 0 || item["text"] != "" || item["bytes"] != "" {
			t.Fatalf("non-annotation row: %v", item)
		}
	}
	if disassembly := report["disassembly"].(string); len(strings.Split(disassembly, "\n")) != 2 {
		t.Fatalf("annotate-only text body: %q", disassembly)
	}
	if stats := report["stats"].(map[string]any); stats["instructions"] != float64(2) || stats["returned"] != float64(2) {
		t.Fatalf("annotate-only stats: %v", stats)
	}
	code, out, stderr := runCommandRaw(t, "disasm", path, "--func", "main", "--annotate", "strings", "--annotate-only")
	if code != 0 {
		t.Fatalf("text rc=%d stderr=%s", code, stderr)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 3 || lines[2] != "Instructions: 2" {
		t.Fatalf("annotate-only text rows: %q", lines)
	}
	for _, line := range lines[:2] {
		if strings.Count(line, "string:") != 1 || !strings.Contains(line, "alpha_reify_marker_tail") {
			t.Fatalf("annotate-only text mixed instructions: %q", line)
		}
	}
	// Without --annotate-only the assembly stays complete.
	if all := runCLI(t, "disasm", path, "--func", "main", "--json", "--annotate", "strings"); len(all["instructions"].([]any)) != 9 {
		t.Fatalf("plain disasm dropped instructions: %d", len(all["instructions"].([]any)))
	}
}
