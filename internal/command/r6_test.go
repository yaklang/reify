package command_test

import (
	"debug/elf"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func r6Fixture(t *testing.T, flags ...string) (string, map[string]uint64) {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture uses amd64 ELF")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no assembler/linker")
	}
	path := filepath.Join(t.TempDir(), "fixture")
	args := append([]string{"-nostdlib", "-no-pie"}, flags...)
	if out, err := exec.Command(cc, append(args, "-o", path, "testdata/r6_amd64.S")...).CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v: %s", err, out)
	}
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	symbols, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	addrs := map[string]uint64{}
	for _, s := range symbols {
		addrs[s.Name] = s.Value
	}
	return path, addrs
}

func equivalent(t *testing.T, cmd, path string, args []string, params map[string]any) map[string]any {
	t.Helper()
	params["path"], params["deterministic"] = path, true
	r := runCLI(t, append([]string{cmd, path, "--json", "--deterministic"}, args...)...)
	if normalized(t, r) != normalized(t, callMCP(t, "reify_"+cmd, params)) {
		t.Fatalf("CLI/MCP differ for %s %v", cmd, args)
	}
	return r
}

func TestR6DetectFunctionLimit(t *testing.T) {
	path, _ := r6Fixture(t)
	full := equivalent(t, "detect", path, nil, map[string]any{})
	total := int(full["stats"].(map[string]any)["functions_total"].(float64))
	if rows := len(full["functions"].([]any)); rows != total || rows <= 500 || slices.Contains(full["truncated"].([]any), any("functions")) {
		t.Fatalf("default: %d/%d, truncated=%v", rows, total, full["truncated"])
	}
	for _, n := range []int{0, 3} {
		page := equivalent(t, "detect", path, []string{"--limit", fmt.Sprint(n)}, map[string]any{"limit": n})
		want := n
		if want == 0 {
			want = 200
		}
		stats := page["stats"].(map[string]any)
		if len(page["functions"].([]any)) != want || stats["functions_returned"] != float64(want) || stats["functions_total"] != float64(total) || stats["clipped"] != true || !slices.Contains(page["truncated"].([]any), any("functions")) {
			t.Fatalf("limit=%d: stats=%v, truncated=%v", n, stats, page["truncated"])
		}
	}
}

func TestR6JQLinesExpression(t *testing.T) {
	path, _ := r6Fixture(t)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"standalone", []string{"detect", path, "--jq-lines", ".format"}},
		{"legacy", []string{"detect", path, "--jq", ".format", "--jq-lines"}},
		{"inline", []string{"detect", path, "--jq-lines=.format"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, raw, stderr := runCommandRaw(t, tc.args...)
			if code != 0 || strings.TrimSpace(string(raw)) != "elf" {
				t.Fatalf("code=%d out=%q stderr=%s", code, raw, stderr)
			}
		})
	}
	code, raw, stderr := runCommandRaw(t, "sections", path, "--jq-lines", ".sections[].name")
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if code != 0 || !slices.Contains(lines, ".text") || !slices.Contains(lines, ".rodata") {
		t.Fatalf("list expression: code=%d lines=%v stderr=%s", code, lines, stderr)
	}
	// The input-first legacy spelling still routes the expression to --jq.
	code, raw, stderr = runCommandRaw(t, "sections", path, "--jq-lines", "--jq", ".sections[].name")
	if code != 0 || !slices.Contains(strings.Split(strings.TrimSpace(string(raw)), "\n"), ".text") {
		t.Fatalf("legacy order: code=%d out=%q stderr=%s", code, raw, stderr)
	}
}

func TestR6ExtractUnifiedShape(t *testing.T) {
	path, addrs := r6Fixture(t)
	label := fmt.Sprintf("0x%x", addrs["r6_label"])
	single := equivalent(t, "extract", path, []string{"--addr", label, "--kind", "string_c"},
		map[string]any{"address": label, "kind": "string_c"})
	extracts, ok := single["extracts"].([]any)
	if !ok || len(extracts) != 1 {
		t.Fatalf("single extracts=%v", single["extracts"])
	}
	first := extracts[0].(map[string]any)
	if first["string_value"] != "report fixture" {
		t.Fatalf("single value=%v", first)
	}
	extract, ok := single["extract"].(map[string]any)
	if !ok || extract["address"] != first["address"] {
		t.Fatalf("extract=%v extracts=%v", single["extract"], extracts)
	}

	second := fmt.Sprintf("0x%x", addrs["r6_shared"])
	batch := equivalent(t, "extract", path, []string{"--addresses", label + "," + second, "--kind", "bytes", "--size", "4"},
		map[string]any{"addresses": []string{label, second}, "kind": "bytes", "size": 4})
	items, ok := batch["extracts"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("batch extracts=%v", batch["extracts"])
	}
	if _, present := batch["extract"]; present {
		if batch["extract"].(map[string]any)["address"] != items[0].(map[string]any)["address"] {
			t.Fatalf("batch extract is not the first record: %v", batch["extract"])
		}
	}
}

func TestR6TableZeroTermination(t *testing.T) {
	path, addrs := r6Fixture(t)
	address := fmt.Sprintf("0x%x", addrs["r6_table"])
	fields := []string{"name:ptr:cstr@0", "value:u64@8"}
	run := func(extra []string, params map[string]any) map[string]any {
		t.Helper()
		args := []string{"--addr", address, "--stride", "16", "--count", "5"}
		for _, field := range fields {
			args = append(args, "--field", field)
		}
		args = append(extra, args...)
		params["path"], params["address"], params["stride"], params["count"] = path, address, 16, 5
		params["fields"], params["deterministic"] = fields, true
		return equivalent(t, "table", path, args, params)
	}
	stopped := run(nil, map[string]any{})["table"].(map[string]any)
	terminator, _ := stopped["terminator"].(map[string]any)
	if stopped["count"] != float64(2) || stopped["terminated"] != true || stopped["rows_scanned"] != float64(3) ||
		terminator == nil || terminator["row"] != float64(2) || terminator["address"] != float64(addrs["r6_table"]+32) {
		t.Fatalf("default table=%v", stopped)
	}
	rows := stopped["rows"].([]any)
	if len(rows) != 2 || rows[1].(map[string]any)["name"] != "report fixture" {
		t.Fatalf("default rows=%v", rows)
	}

	kept := run([]string{"--allow-zero-rows"}, map[string]any{"allow_zero_rows": true})["table"].(map[string]any)
	if kept["count"] != float64(5) || kept["terminated"] != false || kept["terminator"] != nil {
		t.Fatalf("allow-zero-rows table=%v", kept)
	}
}

func TestR6FieldsProjectEnvelope(t *testing.T) {
	path, _ := r6Fixture(t)
	code, raw, stderr := runCommandRaw(t, "detect", path, "--fields", "format,arch", "--json", "--deterministic")
	var report map[string]any
	if err := json.Unmarshal(raw, &report); err != nil || code != 0 {
		t.Fatalf("code=%d err=%v stderr=%s", code, err, stderr)
	}
	for _, key := range []string{"format", "arch", "ok", "command", "stats"} {
		if _, present := report[key]; !present {
			t.Fatalf("missing %q in %v", key, report)
		}
	}
	for _, key := range []string{"functions", "symbols", "sections", "imports", "relocations", "input", "backend"} {
		if _, present := report[key]; present {
			t.Fatalf("envelope kept %q: %v", key, report)
		}
	}
	if len(report) > 8 {
		t.Fatalf("envelope has %d keys: %v", len(report), report)
	}
	if report["stats"].(map[string]any)["clipped"] == nil {
		t.Fatalf("stats=%v", report["stats"])
	}

	code, raw, stderr = runCommandRaw(t, "sections", path, "--fields", "name,vaddr", "--format", "tsv")
	if code != 0 || !strings.HasPrefix(string(raw), "name\tvaddr\n") {
		t.Fatalf("tsv projection: code=%d raw=%q stderr=%s", code, string(raw), stderr)
	}

	// --jq keeps the primary list available for its list scope.
	code, raw, stderr = runCommandRaw(t, "functions", path, "--fields", "name,address", "--jq", ".[] | .name", "--jq-lines")
	if code != 0 || !strings.Contains(string(raw), "_start") {
		t.Fatalf("jq projection: code=%d raw=%q stderr=%s", code, string(raw), stderr)
	}
}

func TestR6XrefDataOwnerAndContainer(t *testing.T) {
	path, addrs := r6Fixture(t)
	label := fmt.Sprintf("0x%x", addrs["r6_label"])
	report := equivalent(t, "xref", path, []string{"--addr", label, "--sources", "data"},
		map[string]any{"addresses": []string{label}, "sources": "data"})
	refs := report["xrefs"].([]any)
	if len(refs) != 4 {
		t.Fatalf("refs=%v", refs)
	}
	owned, orphan := 0, 0
	for _, raw := range refs {
		ref := raw.(map[string]any)
		container, _ := ref["container"].(map[string]any)
		if container["name"] != "r6_label" || container["kind"] != "symbol" {
			t.Fatalf("container=%v", ref["container"])
		}
		if ref["function_name"] == "_start" && strings.Contains(fmt.Sprint(ref["note"]), "inferred") {
			owned++
			continue
		}
		if ref["function_name"] != nil {
			t.Fatalf("unexpected owner: %v", ref)
		}
		if ref["from"] != float64(addrs["r6_orphan"]) || !strings.Contains(fmt.Sprint(ref["note"]), "no function owner") {
			t.Fatalf("orphan=%v", ref)
		}
		orphan++
	}
	if owned != 3 || orphan != 1 {
		t.Fatalf("owned=%d orphan=%d refs=%v", owned, orphan, refs)
	}
	coverage := report["coverage"].(map[string]any)
	if !strings.Contains(fmt.Sprint(coverage["note"]), "1 data hit(s) have no function owner") {
		t.Fatalf("coverage=%v", coverage)
	}
}

func TestR6VerifyPerCheckStatus(t *testing.T) {
	path, addrs := r6Fixture(t)
	address := fmt.Sprintf("0x%x", addrs["_start"])
	report := equivalent(t, "verify", path, []string{"--addr", address}, map[string]any{"address": address})
	verification := report["verification"].(map[string]any)
	if verification["ok"] != true || verification["status"] != "degraded" {
		t.Fatalf("verification=%v", verification)
	}
	statuses := map[string]map[string]any{}
	for _, raw := range verification["checks"].([]any) {
		check := raw.(map[string]any)
		statuses[check["name"].(string)] = check
	}
	for _, name := range []string{"address_mapped", "virtual_file_bytes_equal", "function_boundary"} {
		check := statuses[name]
		if check == nil || check["status"] != "ok" || check["required"] != true {
			t.Fatalf("%s=%v", name, check)
		}
	}
	if check := statuses["line_table"]; check == nil || check["status"] != "skipped" || check["required"] != false || check["ok"] != false {
		t.Fatalf("line_table=%v", check)
	}

	failed := equivalent(t, "verify", path, []string{"--addr", "0x0"}, map[string]any{"address": "0x0"})
	verification = failed["verification"].(map[string]any)
	if verification["ok"] != false || verification["status"] != "failed" {
		t.Fatalf("unmapped verification=%v", verification)
	}
}
