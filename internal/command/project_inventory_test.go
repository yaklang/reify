package command_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func inventoryRows(t *testing.T, report map[string]any) []any {
	t.Helper()
	rows, _ := report["projects"].([]any)
	return rows
}

func TestProjectListShowsExplicitProjects(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	runCLI(t, "functions", path, "--store", store, "--deterministic", "--json")
	if rows := inventoryRows(t, runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")); len(rows) != 0 {
		t.Fatalf("analysis created implicit project rows: %v", rows)
	}
	created := runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")
	id := projectObject(t, created)["project_id"].(string)
	rows := inventoryRows(t, runCLI(t, "project", "list", "--store", store, "--deterministic", "--json"))
	if len(rows) != 1 {
		t.Fatalf("explicit rows: %v", rows)
	}
	row := rows[0].(map[string]any)
	if row["path"] != path || row["project_id"] != id || len(id) != 64 {
		t.Fatalf("project row: %v", row)
	}
	if bytes, _ := row["database_bytes"].(float64); bytes <= 0 {
		t.Fatalf("database bytes: %v", row["database_bytes"])
	}
}

func TestProjectStatsStoreOverview(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	runCLI(t, "functions", path, "--store", store, "--deterministic", "--json")
	runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")

	stats := projectObject(t, runCLI(t, "project", "stats", "--store", store, "--deterministic", "--json"))
	if stats["binary_count"] != float64(1) || stats["report_count"] != float64(0) {
		t.Fatalf("counts: %v", stats)
	}
	if total, _ := stats["total_bytes"].(float64); total <= 0 {
		t.Fatalf("total bytes: %v", stats["total_bytes"])
	}
	if versions, _ := stats["versions"].([]any); len(versions) != 0 {
		t.Fatalf("disk report cache versions: %v", stats["versions"])
	}
	binaries := stats["binaries"].([]any)
	if len(binaries) != 1 {
		t.Fatalf("binary rows: %v", binaries)
	}
	row := binaries[0].(map[string]any)
	if row["path"] != path || row["report_entries"] != float64(0) {
		t.Fatalf("binary row: %v", row)
	}
}

func TestProjectGCIsDryRunByDefault(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")

	plan := projectObject(t, runCLI(t, "project", "gc", "--max-size", "1B", "--store", store, "--deterministic", "--json"))
	if plan["dry_run"] != true {
		t.Fatalf("gc is not a dry run by default: %v", plan)
	}
	removed := plan["removed"].([]any)
	if len(removed) != 1 || removed[0].(map[string]any)["reason"] != "max_size" {
		t.Fatalf("plan: %v", removed)
	}
	if rows := inventoryRows(t, runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")); len(rows) != 1 {
		t.Fatalf("dry run deleted data: %v", rows)
	}

	fresh := projectObject(t, runCLI(t, "project", "gc", "--older-than", "1d", "--store", store, "--deterministic", "--json"))
	if len(fresh["removed"].([]any)) != 0 {
		t.Fatalf("fresh entries expired: %v", fresh["removed"])
	}

	applied := projectObject(t, runCLI(t, "project", "gc", "--max-size", "1B", "--dry-run=false", "--store", store, "--deterministic", "--json"))
	if len(applied["removed"].([]any)) != 1 || applied["freed_bytes"] == float64(0) {
		t.Fatalf("apply: %v", applied)
	}
	if rows := inventoryRows(t, runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")); len(rows) != 0 {
		t.Fatalf("apply left entries: %v", rows)
	}
}

func TestProjectClearBinary(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")

	clear := projectObject(t, runCLI(t, "project", "clear", "--binary", path, "--store", store, "--deterministic", "--json"))
	if clear["found"] != true || clear["freed_bytes"] == float64(0) {
		t.Fatalf("clear by path: %v", clear)
	}
	if rows := inventoryRows(t, runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")); len(rows) != 0 {
		t.Fatalf("clear left rows: %v", rows)
	}

	runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")
	rows := inventoryRows(t, runCLI(t, "project", "list", "--store", store, "--deterministic", "--json"))
	id := rows[0].(map[string]any)["project_id"].(string)
	byDigest := projectObject(t, runCLI(t, "project", "clear", "--binary", id, "--store", store, "--deterministic", "--json"))
	if byDigest["binary"] != id || byDigest["found"] != true {
		t.Fatalf("clear by digest: %v", byDigest)
	}
	again := projectObject(t, runCLI(t, "project", "clear", "--binary", id, "--store", store, "--deterministic", "--json"))
	if again["found"] != false || len(again["removed"].([]any)) != 0 {
		t.Fatalf("second clear: %v", again)
	}

	code, _, stderr := runCommandRaw(t, "project", "clear", "--binary", filepath.Join(t.TempDir(), "missing"), "--store", store, "--json")
	if code != 3 || stderr == "" {
		t.Fatalf("missing binary: rc=%d stderr=%s", code, stderr)
	}
}

func TestCacheStatusReportsMissReason(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	for _, extra := range [][]string{
		{"--store", store},
		{"--store", store, "--no-cache"},
		{"--store", store, "--cache-status"},
		{"--store", store, "--cache-status", "--refresh"},
	} {
		args := append([]string{"functions", path}, extra...)
		args = append(args, "--deterministic", "--json")
		report := runCLI(t, args...)
		if _, ok := report["cache"]; ok {
			t.Fatalf("report cache block returned for %v: %v", extra, report["cache"])
		}
	}
	if entries, err := os.ReadDir(store); err == nil && len(entries) > 0 {
		t.Fatalf("analysis created store entries: %v", entries)
	}
}

func TestProjectInventoryCLIAndMCPParity(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")

	cliList := runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")
	mcpList := callMCP(t, "reify_project_list", map[string]any{"store": store, "deterministic": true})
	cliJSON, _ := json.Marshal(cliList["projects"])
	mcpJSON, _ := json.Marshal(mcpList["projects"])
	if string(cliJSON) != string(mcpJSON) {
		t.Fatalf("list rows differ:\n%s\n%s", cliJSON, mcpJSON)
	}

	cliStats := projectObject(t, runCLI(t, "project", "stats", "--store", store, "--deterministic", "--json"))
	mcpStats := projectObject(t, callMCP(t, "reify_project_stats", map[string]any{"store": store, "deterministic": true}))
	cliStatsJSON, _ := json.Marshal(cliStats)
	mcpStatsJSON, _ := json.Marshal(mcpStats)
	if string(cliStatsJSON) != string(mcpStatsJSON) {
		t.Fatalf("stats differ:\n%s\n%s", cliStatsJSON, mcpStatsJSON)
	}

	cliPlan := projectObject(t, runCLI(t, "project", "gc", "--max-size", "1B", "--store", store, "--deterministic", "--json"))
	mcpPlan := projectObject(t, callMCP(t, "reify_project_gc", map[string]any{
		"store": store, "max_size": "1B", "deterministic": true,
	}))
	if fmt.Sprint(cliPlan["removed"]) != fmt.Sprint(mcpPlan["removed"]) {
		t.Fatalf("gc plan differs:\n%v\n%v", cliPlan["removed"], mcpPlan["removed"])
	}
	if mcpPlan["dry_run"] != true {
		t.Fatalf("MCP gc is not a dry run: %v", mcpPlan)
	}

	applied := projectObject(t, callMCP(t, "reify_project_gc", map[string]any{
		"store": store, "max_size": "1B", "dry_run": false, "deterministic": true,
	}))
	if len(applied["removed"].([]any)) != 1 {
		t.Fatalf("MCP apply: %v", applied)
	}
	if rows := inventoryRows(t, runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")); len(rows) != 0 {
		t.Fatalf("MCP apply left rows: %v", rows)
	}
}

func TestProjectGCRejectsInvalidPolicy(t *testing.T) {
	store := t.TempDir()
	code, _, _ := runCommandRaw(t, "project", "gc", "--max-size", "2 elephants", "--store", store, "--json")
	if code != 2 {
		t.Fatalf("invalid max-size rc=%d", code)
	}
	code, _, _ = runCommandRaw(t, "project", "gc", "--older-than", "soon", "--store", store, "--json")
	if code != 2 {
		t.Fatalf("invalid older-than rc=%d", code)
	}
	if _, err := os.Stat(filepath.Join(store, "reports")); err == nil {
		t.Fatal("invalid gc created the store")
	}
}

func TestAnalysisDoesNotCreateLegacyReportCache(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	runCLI(t, "functions", path, "--store", store, "--cache-status", "--deterministic", "--json")
	if _, err := os.Stat(filepath.Join(store, "reports")); err == nil {
		t.Fatal("analysis created a legacy reports directory")
	}
	if entries, err := os.ReadDir(store); err == nil && len(entries) > 0 {
		t.Fatalf("analysis created store entries: %v", entries)
	}
}
