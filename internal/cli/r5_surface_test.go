package cli

import (
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestR5CallsAllDepthReverse(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	all, _, _ := runRawMap(t, "calls", "/bin/ls", "--all", "--json", "--deterministic")
	edges := all["calls"].([]any)
	if len(edges) == 0 {
		t.Fatal("--all returned no call edges")
	}
	if _, ok := all["function"]; ok {
		t.Fatal("--all must not report a focus function")
	}
	if got := numberField(t, all, "stats.calls_total"); got != len(edges) {
		t.Fatalf("calls_total=%d edges=%d", got, len(edges))
	}
	focus := ""
	for _, raw := range edges {
		edge := raw.(map[string]any)
		// A tail call can target a PLT stub that has no function row of its
		// own; focus the reverse walk on a real direct call.
		if edge["kind"] != "call" {
			continue
		}
		callee, ok := edge["callee"].(float64)
		if ok && callee != 0 {
			focus = "0x" + strconv.FormatUint(uint64(callee), 16)
			break
		}
	}
	if focus == "" {
		t.Fatal("no direct call edge")
	}
	reverse, _, _ := runRawMap(t, "calls", "/bin/ls", "--func", "@"+focus, "--depth", "2", "--reverse", "--json", "--deterministic")
	reverseEdges := reverse["calls"].([]any)
	if len(reverseEdges) == 0 {
		t.Fatalf("reverse graph for @%s is empty", focus)
	}
	for _, raw := range reverseEdges {
		if depth := numberField(t, raw.(map[string]any), "depth"); depth < 1 || depth > 2 {
			t.Fatalf("reverse depth=%d, want 1 or 2", depth)
		}
	}
	code, _, stderr := runCLIRaw(t, "calls", "/bin/ls", "--func", focus, "--depth", "-1", "--json")
	if code != ExitUsage || !strings.Contains(stderr, "depth must not be negative") {
		t.Fatalf("negative depth rc=%d stderr=%s", code, stderr)
	}
	code, _, stderr = runCLIRaw(t, "calls", "/bin/ls", "--all", "--func", focus, "--json")
	if code != ExitUsage || !strings.Contains(stderr, "accepts --all or a focus") {
		t.Fatalf("all+focus rc=%d stderr=%s", code, stderr)
	}
}

func TestR5DynamicReachability(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	report, _, _ := runRawMap(t, "dynamic", "/bin/ls", "--reachability", "--limit", "5", "--json", "--deterministic")
	entries := report["reachability"].([]any)
	if len(entries) == 0 || len(entries) > 5 {
		t.Fatalf("reachability returned %d entries", len(entries))
	}
	if total := numberField(t, report, "stats.reachability_total"); total < len(entries) {
		t.Fatalf("reachability_total=%d returned=%d", total, len(entries))
	}
	if !containsString(stringSliceField(t, report, "truncated"), "reachability") {
		t.Fatalf("truncated=%v", report["truncated"])
	}
	reachable := 0
	for _, raw := range entries {
		if raw.(map[string]any)["reachable"] == true {
			reachable++
		}
	}
	if reachable == 0 {
		t.Fatal("no reachable import in /bin/ls")
	}
	plain, _, _ := runRawMap(t, "dynamic", "/bin/ls", "--limit", "5", "--json", "--deterministic")
	if got := len(plain["reachability"].([]any)); got != 0 {
		t.Fatalf("plain dynamic returned %d reachability entries", got)
	}
}

func TestR5FunctionsCheckBoundary(t *testing.T) {
	path := requireFixture(t)
	report, _, _ := runRawMap(t, "functions", path, "--check-boundary", "--json", "--deterministic")
	issues, ok := report["boundary_issues"].([]any)
	if !ok {
		t.Fatalf("boundary_issues missing: %T", report["boundary_issues"])
	}
	if got := numberField(t, report, "stats.boundary_issues_total"); got != len(issues) {
		t.Fatalf("boundary_issues_total=%d issues=%d", got, len(issues))
	}
	rows, ok := report["functions"].([]any)
	if !ok || len(rows) == 0 {
		t.Fatal("fixture recovered no functions")
	}
	function := rows[0].(map[string]any)
	base := uint64(function["address"].(float64))
	size := uint64(function["size"].(float64))
	address := base + size/2
	owned, _, _ := runRawMap(t, "functions", path, "--addr", "0x"+hexUint(address), "--json", "--deterministic")
	matched := owned["functions"].([]any)
	if len(matched) != 1 {
		t.Fatalf("--addr without --check-boundary returned %d functions", len(matched))
	}
	row := matched[0].(map[string]any)
	if row["address"].(float64) > float64(address) || float64(address) >= row["address"].(float64)+row["size"].(float64) {
		t.Fatalf("--addr returned a function that does not contain 0x%x: %v", address, row)
	}
	if uint64(row["address"].(float64)) != base {
		t.Fatalf("--addr returned 0x%x, want the listed function 0x%x", uint64(row["address"].(float64)), base)
	}
}

func TestR5SourceCodeOnly(t *testing.T) {
	path := requireFixture(t)
	name, _, _ := reifyFunction(t, path)
	full, _, _ := runRawMap(t, "source", path, "--func", name, "--detail", "full", "--json", "--deterministic")
	code, _, _ := runRawMap(t, "source", path, "--func", name, "--code-only", "--detail", "full", "--json", "--deterministic")
	fullSource := full["source"].(string)
	codeSource := code["source"].(string)
	if codeSource == "" {
		t.Fatal("--code-only returned empty source")
	}
	if strings.Contains(codeSource, "__reify_data_") {
		t.Fatal("--code-only kept a data initializer")
	}
	if !strings.Contains(fullSource, "__reify_data_") {
		t.Skip("fixture function has no data initializer")
	}
	if len(codeSource) >= len(fullSource) {
		t.Fatalf("code-only %d bytes not shorter than full %d", len(codeSource), len(fullSource))
	}
	omitted := regexp.MustCompile(`data omitted: 0x[0-9a-f]+ bytes`)
	if !omitted.MatchString(codeSource) {
		t.Fatal("--code-only did not replace a data initializer")
	}
}
