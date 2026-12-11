package command_test

import (
	"fmt"
	"os"
	"runtime"
	"testing"
)

func requireFixture(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("ELF fixture")
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("missing %s", path)
	}
}

func TestFunctionsAddressOwnsContainingFunction(t *testing.T) {
	requireFixture(t, "/usr/bin/git")
	page := runCLI(t, "functions", "/usr/bin/git", "--limit", "1", "--no-cache", "--json")
	rows := page["functions"].([]any)
	if len(rows) == 0 {
		t.Skip("git has no functions")
	}
	address := rows[0].(map[string]any)["address"].(float64)
	owned := runCLI(t, "functions", "/usr/bin/git", "--addr", formatAddress(uint64(address)), "--no-cache", "--json")
	ownedRows := owned["functions"].([]any)
	if len(ownedRows) != 1 {
		t.Fatalf("--addr returned %d functions, want the containing one", len(ownedRows))
	}
	row := ownedRows[0].(map[string]any)
	if row["address"].(float64) > address || address >= row["address"].(float64)+row["size"].(float64) {
		t.Fatalf("--addr returned a function that does not contain it: %v", row)
	}
}

func TestSortAppliesBeforeLimit(t *testing.T) {
	requireFixture(t, "/bin/ls")
	report := runCLI(t, "functions", "/bin/ls", "--limit", "5", "--sort", "size:desc", "--no-cache", "--json")
	rows := report["functions"].([]any)
	if len(rows) != 5 {
		t.Fatalf("limit=5 returned %d rows", len(rows))
	}
	first := rows[0].(map[string]any)["size"].(float64)
	last := rows[len(rows)-1].(map[string]any)["size"].(float64)
	if first < 1000 || first < last {
		t.Fatalf("sort ran after the limit: first=%v last=%v", first, last)
	}
}

func TestExplainCarriesTopLevelAddress(t *testing.T) {
	requireFixture(t, "/usr/bin/git")
	page := runCLI(t, "functions", "/usr/bin/git", "--limit", "1", "--no-cache", "--json")
	rows := page["functions"].([]any)
	if len(rows) == 0 {
		t.Skip("git has no functions")
	}
	address := rows[0].(map[string]any)["address"].(float64)
	report := runCLI(t, "explain", "/usr/bin/git", "--addr", formatAddress(uint64(address)), "--no-cache", "--json")
	if report["address"].(float64) != address {
		t.Fatalf("explain address=%v want %v", report["address"], address)
	}
}

func TestDetectCountsImports(t *testing.T) {
	requireFixture(t, "/bin/ls")
	report := runCLI(t, "detect", "/bin/ls", "--no-cache", "--json")
	stats := report["stats"].(map[string]any)
	if stats["imports_total"].(float64) == 0 {
		t.Fatal("detect did not count dynamic imports")
	}
}

func TestTableFilterAppliesToNestedRows(t *testing.T) {
	requireFixture(t, "/usr/bin/git")
	address := formatAddress(sectionAddress(t, "/usr/bin/git", ".data"))
	base := []string{"table", "/usr/bin/git", "--addr", address, "--stride", "32", "--count", "4",
		"--field", "name:ptr@0", "--field", "val:u64@8", "--no-cache", "--json"}
	full := runCLI(t, base...)
	table, ok := full["table"].(map[string]any)
	if !ok || len(table["rows"].([]any)) == 0 {
		t.Skip("table fixture address has no rows")
	}
	filtered := runCLI(t, append(base, "--filter", "val=999999999")...)
	table = filtered["table"].(map[string]any)
	if rows := table["rows"].([]any); len(rows) != 0 {
		t.Fatalf("--filter was ignored for table.rows: %d rows", len(rows))
	}
	if count := table["count"].(float64); count != 0 {
		t.Fatalf("table.count=%v after filter, want 0", count)
	}
}

func TestExtractBytesHasValue(t *testing.T) {
	requireFixture(t, "/bin/ls")
	report := runCLI(t, "extract", "/bin/ls", "--addr", "0x0", "--size", "16", "--kind", "bytes", "--no-cache", "--json")
	extract := report["extract"].(map[string]any)
	if value, _ := extract["value"].(string); value == "" {
		t.Fatalf("extract bytes value is missing: %v", extract)
	}
}

func formatAddress(value uint64) string {
	return fmt.Sprintf("0x%x", value)
}

// sectionAddress returns the virtual address of a named section so the table
// test does not pin one git build.
func sectionAddress(t *testing.T, path, name string) uint64 {
	t.Helper()
	report := runCLI(t, "sections", path, "--json")
	sections, ok := report["sections"].([]any)
	if !ok {
		t.Fatalf("sections: %T", report["sections"])
	}
	for _, raw := range sections {
		section, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if section["name"] == name {
			return uint64(section["address"].(float64))
		}
	}
	t.Skipf("%s has no %s section", path, name)
	return 0
}
