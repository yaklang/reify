package cli

import (
	"runtime"
	"strings"
	"testing"
)

// TestR14FilterRunsBeforePaging pins the filter contract: a filtered list is
// built from the full population, and stats.returned matches the array length.
func TestR14FilterRunsBeforePaging(t *testing.T) {
	path := requireFixture(t)
	listed, _, _ := runRawMap(t, "symbols", path, "--limit", "1", "--json", "--deterministic")
	first, ok := listed["symbols"].([]any)
	if !ok || len(first) == 0 {
		t.Fatal("fixture has no symbols")
	}
	name := first[0].(map[string]any)["name"].(string)
	if !readelfSymbols(t, path)[name] {
		t.Fatalf("%s is not a readelf symbol", name)
	}
	report, _, _ := runRawMap(t, "symbols", path, "--filter", "name="+name, "--limit", "5", "--json")
	symbols, ok := report["symbols"].([]any)
	if !ok {
		t.Fatalf("symbols: %v", report["symbols"])
	}
	if len(symbols) == 0 {
		t.Fatalf("filter matched no symbol for %s", name)
	}
	for _, raw := range symbols {
		if raw.(map[string]any)["name"] != name {
			t.Fatalf("filter returned %v for %s", raw, name)
		}
	}
	stats, ok := report["stats"].(map[string]any)
	if !ok {
		t.Fatalf("stats: %v", report["stats"])
	}
	if stats["returned"] != float64(len(symbols)) {
		t.Fatalf("stats.returned=%v len=%d", stats["returned"], len(symbols))
	}
}

// TestR14FieldsKeepPrimaryList pins that --fields no longer removes the
// primary list when the output stays JSON.
func TestR14FieldsKeepPrimaryList(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	report, _, _ := runRawMap(t, "search", "/bin/ls", "--value", "Usage", "--substring", "--limit", "2", "--fields", "address,section", "--json")
	constants, ok := report["constants"].([]any)
	if !ok || len(constants) != 2 {
		t.Fatalf("constants: %v", report["constants"])
	}
	for _, raw := range constants {
		item := raw.(map[string]any)
		if item["address"] == nil || item["section"] == nil {
			t.Fatalf("projected record: %v", item)
		}
	}
}

// TestR14SummaryDropsRelocations keeps the largest array out of a summary
// answer and says that it did so.
func TestR14SummaryDropsRelocations(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	report, _, _ := runRawMap(t, "detect", "/bin/ls", "--detail", "summary", "--json")
	if relocations, ok := report["relocations"].([]any); ok && len(relocations) > 0 {
		t.Fatalf("summary kept %d relocations", len(relocations))
	}
	if !containsString(stringSliceField(t, report, "truncated"), "relocations") {
		t.Fatalf("truncated: %v", report["truncated"])
	}
}

// TestR14TableCountBeatsDefaultLimit pins that an explicit --count is not cut
// by the generic 200-row list limit.
func TestR14TableCountBeatsDefaultLimit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	sections, _, _ := runRawMap(t, "sections", "/bin/ls", "--json")
	text := sectionByName(t, sections, ".text")
	address := text["vaddr"].(float64)
	report, _, _ := runRawMap(t, "table", "/bin/ls", "--at", "0x"+hexUint(uint64(address)), "--stride", "8", "--count", "300", "--field", "value:u64@0", "--json")
	table, ok := report["table"].(map[string]any)
	if !ok {
		t.Fatalf("table: %v", report["table"])
	}
	rows := table["rows"].([]any)
	if len(rows) != 300 {
		t.Fatalf("rows=%d, want 300", len(rows))
	}
	if table["count"] != float64(300) {
		t.Fatalf("table.count=%v", table["count"])
	}
}

// TestR14FunctionsAddressWithBoundaryCheck keeps --addr effective when the
// caller also asks for boundary issues.
func TestR14FunctionsAddressWithBoundaryCheck(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	all, _, _ := runRawMap(t, "functions", "/bin/ls", "--limit", "1", "--json")
	items := all["functions"].([]any)
	if len(items) == 0 {
		t.Skip("no recovered functions")
	}
	address := items[0].(map[string]any)["address"].(float64)
	report, _, _ := runRawMap(t, "functions", "/bin/ls", "--addr", "0x"+hexUint(uint64(address)), "--check-boundary", "--json")
	functions := report["functions"].([]any)
	if len(functions) != 1 {
		t.Fatalf("--addr kept %d functions: %v", len(functions), report["functions"])
	}
	if uint64(functions[0].(map[string]any)["address"].(float64)) != uint64(address) {
		t.Fatalf("address=%v want %v", functions[0].(map[string]any)["address"], address)
	}
}

// TestR14TextUsageErrorIsShort pins the non-JSON failure shape: one stderr
// line, no machine envelope on stdout.
func TestR14TextUsageErrorIsShort(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, stdout, stderr := runCLIRaw(t, "strings", "/bin/ls", "--match", "Usage")
	if code != ExitUsage {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	if len(stdout) != 0 {
		t.Fatalf("text usage error wrote %d bytes to stdout: %q", len(stdout), stdout)
	}
	if len(stderr) > 300 || !strings.Contains(stderr, "usage_error") {
		t.Fatalf("stderr: %q", stderr)
	}
}

// TestR14JQLinesSourceSlice pins string slicing through --jq-lines.
func TestR14JQLinesSourceSlice(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, stdout, stderr := runCLIRaw(t, "source", "/bin/ls", "--func", "main", "--code-only", "--no-externs", "--jq-lines", ".source|.[0:40]")
	if code != ExitOK {
		t.Skipf("source unavailable: code=%d stderr=%s", code, stderr)
	}
	line := strings.SplitN(strings.TrimSpace(string(stdout)), "\n", 2)[0]
	if len(line) != 40 {
		t.Fatalf("slice length=%d line=%q", len(line), line)
	}
}
