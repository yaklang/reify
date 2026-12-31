package command_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bin "github.com/yaklang/yaklang/common/yak/binary/service"
)

func projectObject(t *testing.T, report map[string]any) map[string]any {
	t.Helper()
	object, ok := report["project"].(map[string]any)
	if !ok {
		t.Fatalf("project object missing: %v", report)
	}
	return object
}

func TestAnalyzerVersionOverride(t *testing.T) {
	t.Setenv("REIFY_ANALYZER_VERSION", "analyzer-v1")
	if got := bin.AnalyzerVersion(); got != "analyzer-v1" {
		t.Fatalf("AnalyzerVersion=%q", got)
	}
	t.Setenv("REIFY_LOADER_VERSION", "loader-v1")
	if got := bin.LoaderVersion(); got != "loader-v1" {
		t.Fatalf("LoaderVersion=%q", got)
	}
}

func TestCacheFlagsAcceptedWithoutReportCache(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	first := runCLI(t, "disasm", path, "--func", "_start", "--store", store, "--cache-status", "--deterministic", "--json")
	if _, ok := first["cache"]; ok {
		t.Fatalf("disk report cache was removed but cache block appeared: %v", first["cache"])
	}
	second := runCLI(t, "disasm", path, "--func", "_start", "--store", store, "--refresh", "--deterministic", "--json")
	if first["disassembly"] != second["disassembly"] {
		t.Fatal("repeat disasm changed the disassembly")
	}
	if entries, err := os.ReadDir(store); err == nil && len(entries) > 0 {
		t.Fatalf("analysis wrote report cache files: %v", entries)
	}
	noCache := runCLI(t, "sections", path, "--no-cache", "--store", store, "--deterministic", "--json")
	if _, ok := noCache["cache"]; ok {
		t.Fatalf("--no-cache reported a cache decision: %v", noCache["cache"])
	}
	refreshed := runCLI(t, "sections", path, "--store", store, "--cache-status", "--deterministic", "--refresh", "--json")
	if _, ok := refreshed["cache"]; ok {
		t.Fatalf("--refresh reported a disk cache decision: %v", refreshed["cache"])
	}
	if normalized(t, noCache) != normalized(t, refreshed) {
		t.Fatal("--no-cache and --refresh changed sections output")
	}
}

func TestProjectCLIAndMCPParity(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()

	cliCreate := runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")
	mcpCreate := callMCP(t, "reify_project_create", map[string]any{
		"path": path, "store": store, "deterministic": true,
	})
	cliProject := projectObject(t, cliCreate)
	mcpProject := projectObject(t, mcpCreate)
	if cliProject["project_id"] != mcpProject["project_id"] || cliProject["project_id"] == "" {
		t.Fatalf("project id: %v vs %v", cliProject["project_id"], mcpProject["project_id"])
	}
	cliStats := cliProject["stats"].(map[string]any)
	mcpStats := mcpProject["stats"].(map[string]any)
	for _, key := range []string{"functions", "sections", "symbols"} {
		if cliStats[key] != mcpStats[key] {
			t.Fatalf("stats.%s: %v vs %v", key, cliStats[key], mcpStats[key])
		}
	}
	projectID := cliProject["project_id"].(string)

	cliList := runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")
	mcpList := callMCP(t, "reify_project_list", map[string]any{"store": store, "deterministic": true})
	if len(cliList["projects"].([]any)) != 1 || len(mcpList["projects"].([]any)) != 1 {
		t.Fatalf("list: %v vs %v", cliList["projects"], mcpList["projects"])
	}
	if cliList["projects"].([]any)[0].(map[string]any)["project_id"] != mcpList["projects"].([]any)[0].(map[string]any)["project_id"] {
		t.Fatal("list project id differs")
	}

	cliStatsReport := runCLI(t, "project", "stats", projectID, "--store", store, "--deterministic", "--json")
	if projectObject(t, cliStatsReport)["project_id"] != projectID {
		t.Fatalf("stats project id: %v", projectObject(t, cliStatsReport)["project_id"])
	}

	// --refresh makes both surfaces parse again, so the reports are comparable.
	cliAnalyze := runCLI(t, "project", "analyze", projectID, "--func", "r6_second", "--store", store, "--refresh", "--deterministic", "--json")
	mcpAnalyze := callMCP(t, "reify_project_analyze", map[string]any{
		"project_id": projectID, "function": "r6_second", "store": store, "refresh": true, "deterministic": true,
	})
	cliEntry := projectObject(t, cliAnalyze)["functions"].([]any)[0].(map[string]any)
	mcpEntry := projectObject(t, mcpAnalyze)["functions"].([]any)[0].(map[string]any)
	if cliEntry["function"].(map[string]any)["name"] != "r6_second" || mcpEntry["function"].(map[string]any)["name"] != "r6_second" {
		t.Fatalf("analyze function: %v vs %v", cliEntry, mcpEntry)
	}
	if cliEntry["ssair"].(map[string]any)["cache_hit"] != mcpEntry["ssair"].(map[string]any)["cache_hit"] {
		t.Fatalf("analyze ssair cache_hit: %v vs %v", cliEntry["ssair"], mcpEntry["ssair"])
	}
	if projectObject(t, cliAnalyze)["analyzed"] != projectObject(t, mcpAnalyze)["analyzed"] {
		t.Fatal("analyze count differs")
	}

	cliSource := runCLI(t, "project", "read", projectID, "--func", "r6_second", "--mode", "source", "--store", store, "--deterministic", "--json")
	mcpSource := callMCP(t, "reify_project_read", map[string]any{
		"project_id": projectID, "function": "r6_second", "mode": "source", "store": store, "deterministic": true,
	})
	if projectObject(t, cliSource)["text"] != projectObject(t, mcpSource)["text"] {
		t.Fatal("source text differs")
	}
	if projectObject(t, cliSource)["cache_hit"] != true {
		t.Fatal("source read was not a cache hit")
	}

	cliSSAIR := runCLI(t, "project", "read", projectID, "--func", "r6_second", "--mode", "ssair", "--store", store, "--deterministic", "--json")
	mcpSSAIR := callMCP(t, "reify_project_read", map[string]any{
		"project_id": projectID, "function": "r6_second", "mode": "ssair", "store": store, "deterministic": true,
	})
	if !strings.Contains(projectObject(t, cliSSAIR)["text"].(string), "r6_second") {
		t.Fatalf("ssair text: %v", projectObject(t, cliSSAIR)["text"])
	}
	if projectObject(t, cliSSAIR)["text"] != projectObject(t, mcpSSAIR)["text"] {
		t.Fatal("ssair text differs")
	}
}

func TestProjectAnalyzeResumes(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	report := runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")
	projectID := projectObject(t, report)["project_id"].(string)
	first := runCLI(t, "project", "analyze", projectID, "--func", "r6_second", "--store", store, "--deterministic", "--json")
	if projectObject(t, first)["analyzed"] != float64(1) {
		t.Fatalf("first analyze: %v", projectObject(t, first))
	}
	second := runCLI(t, "project", "analyze", projectID, "--func", "r6_second", "--store", store, "--deterministic", "--json")
	secondProject := projectObject(t, second)
	if secondProject["cached"] != float64(1) || secondProject["analyzed"] != float64(0) {
		t.Fatalf("resume analyze: %v", secondProject)
	}
	ssair := secondProject["functions"].([]any)[0].(map[string]any)["ssair"].(map[string]any)
	if ssair["cache_hit"] != true {
		t.Fatalf("ssair was rendered again: %v", ssair)
	}
}

func TestProjectReadRejectsStaleAnalyzerVersion(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	t.Setenv("REIFY_ANALYZER_VERSION", "project-v1")
	report := runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")
	projectID := projectObject(t, report)["project_id"].(string)
	runCLI(t, "project", "analyze", projectID, "--func", "r6_second", "--store", store, "--deterministic", "--json")

	t.Setenv("REIFY_ANALYZER_VERSION", "project-v2")
	code, _, stderr := runCommandRaw(t, "project", "read", projectID, "--func", "r6_second", "--mode", "source", "--store", store, "--deterministic", "--json")
	if code != 2 || !strings.Contains(stderr, "not cached") {
		t.Fatalf("stale analyzer version: rc=%d stderr=%s", code, stderr)
	}
	runCLI(t, "project", "analyze", projectID, "--func", "r6_second", "--store", store, "--deterministic", "--json")
	code, raw, stderr := runCommandRaw(t, "project", "read", projectID, "--func", "r6_second", "--mode", "source", "--store", store, "--deterministic", "--json")
	if code != 0 {
		t.Fatalf("re-analyzed read: rc=%d stderr=%s", code, stderr)
	}
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil || value["ok"] != true {
		t.Fatalf("read JSON: %v %s", err, raw)
	}
}

func TestProjectGC(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	report := runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")
	projectID := projectObject(t, report)["project_id"].(string)
	gc := runCLI(t, "project", "gc", projectID, "--store", store, "--dry-run=false", "--deterministic", "--json")
	removed := projectObject(t, gc)["removed"].([]any)
	if len(removed) == 0 || projectObject(t, gc)["freed_bytes"] == float64(0) {
		t.Fatalf("gc removed nothing: %v", projectObject(t, gc))
	}
	list := runCLI(t, "project", "list", "--store", store, "--deterministic", "--json")
	if got, _ := list["projects"].([]any); len(got) != 0 {
		t.Fatalf("gc left projects: %v", list["projects"])
	}
	// A dry run keeps the project.
	report = runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")
	projectID = projectObject(t, report)["project_id"].(string)
	dry := runCLI(t, "project", "gc", projectID, "--store", store, "--dry-run", "--deterministic", "--json")
	if projectObject(t, dry)["dry_run"] != true || len(projectObject(t, dry)["removed"].([]any)) == 0 {
		t.Fatalf("dry run: %v", projectObject(t, dry))
	}
	if _, err := os.Stat(filepath.Join(store, projectID+".sqlite")); err != nil {
		t.Fatalf("dry run deleted the project: %v", err)
	}
}

func TestProjectReadMissingView(t *testing.T) {
	path, _ := r6Fixture(t)
	store := t.TempDir()
	report := runCLI(t, "project", "create", path, "--store", store, "--deterministic", "--json")
	projectID := projectObject(t, report)["project_id"].(string)
	code, _, stderr := runCommandRaw(t, "project", "read", projectID, "--func", "r6_second", "--mode", "source", "--store", store, "--json")
	if code != 2 || !strings.Contains(stderr, "not cached") {
		t.Fatalf("missing view: rc=%d stderr=%s", code, stderr)
	}
	code, _, stderr = runCommandRaw(t, "project", "read", projectID, "--func", "r6_second", "--mode", "ssair", "--store", store, "--json")
	if code != 2 || !strings.Contains(stderr, "stored SSAIR") && !strings.Contains(stderr, "not cached") {
		t.Fatalf("missing ssair: rc=%d stderr=%s", code, stderr)
	}
}

func TestProjectCreateRejectsMissingBinary(t *testing.T) {
	code, _, stderr := runCommandRaw(t, "project", "create", fmt.Sprintf("%s/missing", t.TempDir()), "--store", t.TempDir(), "--json")
	if code != 3 || (!strings.Contains(stderr, "input_not_found") && !strings.Contains(stderr, "no such file")) {
		t.Fatalf("missing binary: rc=%d stderr=%s", code, stderr)
	}
}
