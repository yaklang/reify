package command_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func inventoryRows(t *testing.T, report map[string]any) []any {
	t.Helper()
	rows, _ := report["projects"].([]any)
	return rows
}

func TestProjectListMergesReportCache(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	runCLI(t, "functions", path, "--store", store, "--deterministic", "--json")

	list := runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")
	rows := inventoryRows(t, list)
	if len(rows) != 1 {
		t.Fatalf("implicit entries: %v", list["projects"])
	}
	row := rows[0].(map[string]any)
	if row["explicit"] != false {
		t.Fatalf("implicit row claims an explicit project: %v", row)
	}
	if row["source_path"] != path {
		t.Fatalf("source path: %v want %s", row["source_path"], path)
	}
	if entries, _ := row["report_entries"].(float64); entries < 1 {
		t.Fatalf("report entries: %v", row["report_entries"])
	}
	id, _ := row["project_id"].(string)
	if len(id) != 64 {
		t.Fatalf("project id: %v", row["project_id"])
	}

	// A later explicit import must not duplicate the row.
	runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")
	merged := runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")
	rows = inventoryRows(t, merged)
	if len(rows) != 1 {
		t.Fatalf("merged rows: %v", merged["projects"])
	}
	row = rows[0].(map[string]any)
	if row["explicit"] != true || row["project_id"] != id {
		t.Fatalf("merged row: %v", row)
	}
	if bytes, _ := row["database_bytes"].(float64); bytes <= 0 {
		t.Fatalf("database bytes: %v", row["database_bytes"])
	}
	if entries, _ := row["report_entries"].(float64); entries < 1 {
		t.Fatalf("merged report entries: %v", row["report_entries"])
	}
}

func TestProjectStatsStoreOverview(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	t.Setenv("REIFY_ANALYZER_VERSION", "analyzer-a")
	runCLI(t, "functions", path, "--store", store, "--deterministic", "--json")
	runCLI(t, "sections", path, "--store", store, "--deterministic", "--json")
	t.Setenv("REIFY_ANALYZER_VERSION", "analyzer-b")
	runCLI(t, "functions", path, "--store", store, "--deterministic", "--json")

	stats := projectObject(t, runCLI(t, "project", "stats", "--store", store, "--deterministic", "--json"))
	if stats["binary_count"] != float64(1) || stats["report_count"] != float64(3) {
		t.Fatalf("counts: %v", stats)
	}
	if total, _ := stats["total_bytes"].(float64); total <= 0 {
		t.Fatalf("total bytes: %v", stats["total_bytes"])
	}
	versions := stats["versions"].([]any)
	if len(versions) != 2 {
		t.Fatalf("version groups: %v", versions)
	}
	seen := map[string]float64{}
	for _, item := range versions {
		entry := item.(map[string]any)
		seen[entry["analyzer_version"].(string)] = entry["entries"].(float64)
		if entry["binaries"] != float64(1) {
			t.Fatalf("group binaries: %v", entry)
		}
	}
	if seen["analyzer-a"] != 2 || seen["analyzer-b"] != 1 {
		t.Fatalf("group entries: %v", seen)
	}
	binaries := stats["binaries"].([]any)
	if len(binaries) != 1 {
		t.Fatalf("binary rows: %v", binaries)
	}
	row := binaries[0].(map[string]any)
	if row["report_entries"] != float64(3) || row["last_used_at"] == "" {
		t.Fatalf("binary row: %v", row)
	}
	if commands, _ := row["commands"].([]any); len(commands) != 2 {
		t.Fatalf("commands: %v", row["commands"])
	}
}

func TestProjectGCIsDryRunByDefault(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	runCLI(t, "functions", path, "--store", store, "--deterministic", "--json")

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
	runCLI(t, "functions", path, "--store", store, "--deterministic", "--json")

	clear := projectObject(t, runCLI(t, "project", "clear", "--binary", path, "--store", store, "--deterministic", "--json"))
	if clear["found"] != true || clear["freed_bytes"] == float64(0) {
		t.Fatalf("clear by path: %v", clear)
	}
	if rows := inventoryRows(t, runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")); len(rows) != 0 {
		t.Fatalf("clear left rows: %v", rows)
	}

	runCLI(t, "functions", path, "--store", store, "--deterministic", "--json")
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
	cacheOf := func(report map[string]any) map[string]any {
		value, ok := report["cache"].(map[string]any)
		if !ok {
			t.Fatalf("cache block missing: %v", report)
		}
		return value
	}
	first := cacheOf(runCLI(t, "functions", path, "--store", store, "--cache-status", "--deterministic", "--json"))
	if first["hit"] != false || first["reason"] != "no_cache" {
		t.Fatalf("cold miss: %v", first)
	}
	hit := cacheOf(runCLI(t, "functions", path, "--store", store, "--cache-status", "--deterministic", "--json"))
	if hit["hit"] != true || hit["reason"] != nil {
		t.Fatalf("hit: %v", hit)
	}
	// A report without its sidecar has no recorded version. It must be a
	// version mismatch even when the file name matches the current key.
	reportPath := hit["report_path"].(string)
	if err := os.Remove(strings.TrimSuffix(reportPath, ".json") + ".meta.json"); err != nil {
		t.Fatal(err)
	}
	legacy := cacheOf(runCLI(t, "functions", path, "--store", store, "--cache-status", "--deterministic", "--json"))
	if legacy["hit"] != false || legacy["reason"] != "versions_changed" {
		t.Fatalf("legacy miss: %v", legacy)
	}
	recomputed := cacheOf(runCLI(t, "functions", path, "--store", store, "--cache-status", "--deterministic", "--json"))
	if recomputed["hit"] != true {
		t.Fatalf("recomputed entry did not hit: %v", recomputed)
	}
	options := cacheOf(runCLI(t, "functions", path, "--limit", "1", "--store", store, "--cache-status", "--deterministic", "--json"))
	if options["hit"] != false || options["reason"] != "options_changed" {
		t.Fatalf("options miss: %v", options)
	}
	t.Setenv("REIFY_ANALYZER_VERSION", "analyzer-v2")
	versions := cacheOf(runCLI(t, "functions", path, "--store", store, "--cache-status", "--deterministic", "--json"))
	if versions["hit"] != false || versions["reason"] != "versions_changed" {
		t.Fatalf("version miss: %v", versions)
	}
	disabled := cacheOf(runCLI(t, "functions", path, "--no-cache", "--store", store, "--cache-status", "--deterministic", "--json"))
	if disabled["hit"] != false || disabled["reason"] != "cache_disabled" {
		t.Fatalf("disabled cache: %v", disabled)
	}
}

func TestProjectInventoryCLIAndMCPParity(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	runCLI(t, "functions", path, "--store", store, "--deterministic", "--json")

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

func TestLegacyCacheEntries(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	first := runCLI(t, "functions", path, "--store", store, "--cache-status", "--deterministic", "--json")
	reportPath := first["cache"].(map[string]any)["report_path"].(string)
	metaPath := strings.TrimSuffix(reportPath, ".json") + ".meta.json"
	if err := os.Remove(metaPath); err != nil {
		t.Fatal(err)
	}

	list := runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")
	rows := inventoryRows(t, list)
	if len(rows) != 1 {
		t.Fatalf("legacy rows: %v", list["projects"])
	}
	row := rows[0].(map[string]any)
	if row["reason"] != "legacy" || row["legacy_entries"] != float64(1) {
		t.Fatalf("legacy row: %v", row)
	}
	if legacyBytes, _ := row["legacy_bytes"].(float64); legacyBytes <= 0 {
		t.Fatalf("legacy bytes: %v", row["legacy_bytes"])
	}
	if versions := row["analyzer_versions"].([]any); len(versions) != 1 || versions[0] != "unknown" {
		t.Fatalf("legacy versions: %v", row["analyzer_versions"])
	}

	stats := projectObject(t, runCLI(t, "project", "stats", "--store", store, "--deterministic", "--json"))
	if stats["legacy_binaries"] != float64(1) || stats["legacy_entries"] != float64(1) {
		t.Fatalf("legacy stats: %v", stats)
	}
	if legacyBytes, _ := stats["legacy_bytes"].(float64); legacyBytes <= 0 {
		t.Fatalf("legacy stats bytes: %v", stats["legacy_bytes"])
	}
	unknownGroup := false
	for _, item := range stats["versions"].([]any) {
		group := item.(map[string]any)
		if group["analyzer_version"] == "unknown" {
			unknownGroup = true
			if group["entries"] != float64(1) {
				t.Fatalf("unknown group: %v", group)
			}
		}
	}
	if !unknownGroup {
		t.Fatalf("no unknown version group: %v", stats["versions"])
	}

	miss := runCLI(t, "functions", path, "--store", store, "--cache-status", "--deterministic", "--json")
	cache := miss["cache"].(map[string]any)
	if cache["hit"] != false || cache["reason"] != "versions_changed" {
		t.Fatalf("legacy entry was served: %v", cache)
	}
	if _, err := os.Stat(metaPath); err != nil {
		t.Fatalf("recompute did not record a sidecar: %v", err)
	}

	// Drop the sidecar again and let gc remove the dead entry first.
	if err := os.Remove(metaPath); err != nil {
		t.Fatal(err)
	}
	plan := projectObject(t, runCLI(t, "project", "gc", "--max-size", "1B", "--store", store, "--deterministic", "--json"))
	removed := plan["removed"].([]any)
	if len(removed) != 1 || removed[0].(map[string]any)["reason"] != "legacy" {
		t.Fatalf("gc priority: %v", removed)
	}
	if rows := inventoryRows(t, runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")); len(rows) != 1 {
		t.Fatalf("gc dry run deleted the legacy entry: %v", rows)
	}
	applied := projectObject(t, runCLI(t, "project", "gc", "--max-size", "1B", "--dry-run=false", "--store", store, "--deterministic", "--json"))
	removed = applied["removed"].([]any)
	if len(removed) != 1 || removed[0].(map[string]any)["reason"] != "legacy" {
		t.Fatalf("gc apply: %v", removed)
	}
	if rows := inventoryRows(t, runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")); len(rows) != 0 {
		t.Fatalf("gc left the legacy entry: %v", rows)
	}
}
