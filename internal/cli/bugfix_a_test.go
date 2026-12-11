package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yaklang/reify/schema"
)

func runRawMap(t *testing.T, args ...string) (map[string]any, []byte, string) {
	t.Helper()
	code, raw, stderr := runCLIRaw(t, args...)
	if code != 0 {
		t.Fatalf("CLI %v rc=%d stderr=%s", args, code, stderr)
	}
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("decode %v: %v\n%s", args, err, raw)
	}
	return value, raw, stderr
}

func numberField(t *testing.T, object map[string]any, path string) int {
	t.Helper()
	var current any = object
	for _, part := range strings.Split(path, ".") {
		next, ok := current.(map[string]any)
		if !ok {
			t.Fatalf("%s: %q is not an object", path, part)
		}
		current = next[part]
	}
	value, ok := current.(float64)
	if !ok {
		t.Fatalf("%s: not a number: %T %v", path, current, current)
	}
	return int(value)
}

func stringSliceField(t *testing.T, object map[string]any, path string) []string {
	t.Helper()
	var current any = object
	for _, part := range strings.Split(path, ".") {
		next, ok := current.(map[string]any)
		if !ok {
			t.Fatalf("%s: %q is not an object", path, part)
		}
		current = next[part]
	}
	items, ok := current.([]any)
	if !ok {
		t.Fatalf("%s: not an array: %T %v", path, current, current)
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("%s: item is not a string: %T", path, item)
		}
		result = append(result, text)
	}
	return result
}

func TestBugfixASymbolsLimitStatsAndNoFunctions(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	report, _, _ := runRawMap(t, "symbols", "/bin/ls", "--limit", "5", "--json")
	symbols := report["symbols"].([]any)
	functions := report["functions"].([]any)
	if len(symbols) != 5 || len(functions) != 0 {
		t.Fatalf("symbols=%d functions=%d", len(symbols), len(functions))
	}
	if got := numberField(t, report, "stats.returned"); got != 5 {
		t.Fatalf("stats.returned=%d", got)
	}
	if got := numberField(t, report, "stats.symbols_returned"); got != 5 {
		t.Fatalf("stats.symbols_returned=%d", got)
	}
	if got := numberField(t, report, "stats.limit"); got != 5 {
		t.Fatalf("stats.limit=%d", got)
	}
	if total := numberField(t, report, "stats.symbols_total"); total <= 5 {
		t.Fatalf("symbols_total=%d", total)
	}
	if got := numberField(t, report, "stats.truncated_symbols"); got <= 0 {
		t.Fatalf("truncated_symbols=%d", got)
	}
	if got := numberField(t, report, "stats.total"); got <= 5 {
		t.Fatalf("stats.total=%d", got)
	}
	if !containsString(stringSliceField(t, report, "truncated"), "symbols") {
		t.Fatalf("truncated=%v", report["truncated"])
	}
}

func TestBugfixADetectLimitAndFunctionTotal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	detect, _, _ := runRawMap(t, "detect", "/bin/ls", "--limit", "5", "--json")
	functions, _, _ := runRawMap(t, "functions", "/bin/ls", "--limit", "1", "--json")
	if len(detect["symbols"].([]any)) != 5 || len(detect["functions"].([]any)) != 5 {
		t.Fatalf("detect arrays: symbols=%d functions=%d", len(detect["symbols"].([]any)), len(detect["functions"].([]any)))
	}
	if got := numberField(t, detect, "stats.returned"); got != 5 {
		t.Fatalf("detect stats.returned=%d", got)
	}
	if got := numberField(t, detect, "stats.symbols_returned"); got != 5 {
		t.Fatalf("detect stats.symbols_returned=%d", got)
	}
	if got := numberField(t, detect, "stats.functions_returned"); got != 5 {
		t.Fatalf("detect stats.functions_returned=%d", got)
	}
	if got := numberField(t, detect, "stats.limit"); got != 5 {
		t.Fatalf("detect stats.limit=%d", got)
	}
	detectTotal := numberField(t, detect, "stats.functions_total")
	functionsTotal := numberField(t, functions, "stats.functions_total")
	if detectTotal == 0 || detectTotal != functionsTotal {
		t.Fatalf("functions_total mismatch: detect=%d functions=%d", detectTotal, functionsTotal)
	}
	if !containsString(stringSliceField(t, detect, "truncated"), "symbols") ||
		!containsString(stringSliceField(t, detect, "truncated"), "functions") {
		t.Fatalf("detect truncated=%v", detect["truncated"])
	}
}

func TestBugfixADetectUnlimited(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	report, _, _ := runRawMap(t, "detect", "/bin/ls", "--limit", "-1", "--json")
	symbols := report["symbols"].([]any)
	functions := report["functions"].([]any)
	if len(symbols) != numberField(t, report, "stats.symbols_total") {
		t.Fatalf("symbols page=%d total=%d", len(symbols), numberField(t, report, "stats.symbols_total"))
	}
	if len(functions) != numberField(t, report, "stats.functions_total") {
		t.Fatalf("functions page=%d total=%d", len(functions), numberField(t, report, "stats.functions_total"))
	}
	if got := numberField(t, report, "stats.limit"); got != -1 {
		t.Fatalf("limit=%d", got)
	}
	if items := report["truncated"].([]any); len(items) != 0 {
		t.Fatalf("truncated=%v", items)
	}
}

func TestBugfixADisasmAndExplainStats(t *testing.T) {
	path := requireFixture(t)
	_, address, _ := reifyFunction(t, path)
	addressText := "0x" + hexUint(address)
	disasm, _, _ := runRawMap(t, "disasm", path, "--address", addressText, "--size", "0x20", "--json")
	if len(disasm["instructions"].([]any)) == 0 {
		t.Fatal("no instructions")
	}
	for _, field := range []string{"stats.symbols_total", "stats.functions_total"} {
		if got := numberField(t, disasm, field); got != 0 {
			t.Fatalf("disasm %s=%d", field, got)
		}
	}
	explain, _, _ := runRawMap(t, "explain", path, "--addr", addressText, "--json")
	if got := numberField(t, explain, "stats.functions_total"); got <= 1 {
		t.Fatalf("explain functions_total=%d", got)
	}
	if got := numberField(t, explain, "stats.returned"); got != 1 {
		t.Fatalf("explain returned=%d", got)
	}
	owned, _, _ := runRawMap(t, "functions", path, "--addr", addressText, "--json", "--deterministic")
	rows := owned["functions"].([]any)
	if len(rows) != 1 {
		t.Fatalf("functions --addr returned %d rows", len(rows))
	}
	explained := explain["functions"].([]any)
	if len(explained) != 1 || explained[0].(map[string]any)["address"] != rows[0].(map[string]any)["address"] {
		t.Fatalf("explain function %v is not the listed function %v", explained, rows)
	}
}

func TestBugfixADynamicConstantsAndSections(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	dynamic, _, _ := runRawMap(t, "dynamic", "/bin/ls", "--limit", "5", "--json")
	if got := len(dynamic["dynamic"].(map[string]any)["symbols"].([]any)); got != 5 {
		t.Fatalf("dynamic symbols=%d", got)
	}
	if got := numberField(t, dynamic, "stats.returned"); got != 5 {
		t.Fatalf("dynamic returned=%d", got)
	}
	if got := numberField(t, dynamic, "stats.dynamic_symbols_total"); got <= 5 {
		t.Fatalf("dynamic total=%d", got)
	}
	if !containsString(stringSliceField(t, dynamic, "truncated"), "dynamic_symbols") {
		t.Fatalf("dynamic truncated=%v", dynamic["truncated"])
	}

	constants, _, _ := runRawMap(t, "constants", "/bin/ls", "--value", "GNU", "--substring", "--limit", "1", "--json")
	if len(constants["constants"].([]any)) != 1 {
		t.Fatalf("constants=%d", len(constants["constants"].([]any)))
	}
	if got := numberField(t, constants, "stats.returned"); got != 1 {
		t.Fatalf("constants returned=%d", got)
	}
	if got := numberField(t, constants, "stats.constants_total"); got <= 1 {
		t.Fatalf("constants total=%d", got)
	}
	if !containsString(stringSliceField(t, constants, "truncated"), "constants") {
		t.Fatalf("constants truncated=%v", constants["truncated"])
	}
	empty, _, _ := runRawMap(t, "constants", "/bin/ls", "--value", "ZZZ_NO_SUCH_TEXT_ZZZ", "--substring", "--limit", "1", "--json")
	if got := len(empty["constants"].([]any)); got != 0 {
		t.Fatalf("empty constants=%d", got)
	}
	if got := numberField(t, empty, "stats.constants_total"); got != 0 {
		t.Fatalf("empty constants_total=%d", got)
	}
	if got := numberField(t, empty, "stats.returned"); got != 0 {
		t.Fatalf("empty returned=%d", got)
	}

	sections, _, _ := runRawMap(t, "sections", "/bin/ls", "--json")
	var textFlags, shstrFlags []string
	for _, raw := range sections["sections"].([]any) {
		section := raw.(map[string]any)
		switch section["name"] {
		case ".text":
			textFlags = toStrings(section["flags"])
		case ".shstrtab":
			shstrFlags = toStrings(section["flags"])
			if _, ok := section["flags"]; !ok {
				t.Fatal(".shstrtab has no flags key")
			}
		}
	}
	if !containsString(textFlags, "alloc") || !containsString(textFlags, "exec") {
		t.Fatalf(".text flags=%v", textFlags)
	}
	if len(shstrFlags) != 0 {
		t.Fatalf(".shstrtab flags=%v", shstrFlags)
	}
}

func TestBugfixAXrefZeroAndTruncatedArrayShape(t *testing.T) {
	path := requireFixture(t)
	// Unwind tables are mapped but no instruction references them, so the
	// zero-result shape does not depend on one distribution's layout.
	sections, _, _ := runRawMap(t, "sections", path, "--json")
	ehFrame := sectionByName(t, sections, ".eh_frame")
	if ehFrame == nil {
		t.Skip("fixture has no .eh_frame")
	}
	address := "0x" + hexUint(uint64(ehFrame["vaddr"].(float64)))
	xref, _, _ := runRawMap(t, "xref", path, "--addr", address, "--progress=false", "--json")
	if len(xref["xrefs"].([]any)) != 0 {
		t.Fatalf("xrefs=%d", len(xref["xrefs"].([]any)))
	}
	if got := numberField(t, xref, "stats.xrefs_total"); got != 0 {
		t.Fatalf("xrefs_total=%d", got)
	}
	if got := numberField(t, xref, "stats.returned"); got != 0 {
		t.Fatalf("xref returned=%d", got)
	}
	if items, ok := xref["truncated"].([]any); !ok || len(items) != 0 {
		t.Fatalf("truncated must be an empty array, got %T %v", xref["truncated"], xref["truncated"])
	}

	for _, command := range []string{"symbols", "strings", "relocs", "dynamic"} {
		report, _, _ := runRawMap(t, command, "/bin/ls", "--limit", "2", "--json")
		if items, ok := report["truncated"].([]any); !ok {
			t.Fatalf("%s truncated is %T %v", command, report["truncated"], report["truncated"])
		} else {
			_ = items
		}
	}
}

func TestBugfixAStaticDynamicAndRelocations(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses a Linux static binary")
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	if err := os.WriteFile(source, []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "static-demo")
	command := exec.Command("go", "build", "-o", binary, source)
	command.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := command.CombinedOutput(); err != nil {
		t.Skipf("cannot build a static Go fixture: %v\n%s", err, output)
	}
	dynamic, _, _ := runRawMap(t, "dynamic", binary, "--json")
	dynamicInfo := dynamic["dynamic"].(map[string]any)
	if items, ok := dynamicInfo["libraries"].([]any); !ok || len(items) != 0 {
		t.Fatalf("static dynamic.libraries=%T %v", dynamicInfo["libraries"], dynamicInfo["libraries"])
	}
	if items, ok := dynamicInfo["symbols"].([]any); !ok || len(items) != 0 {
		t.Fatalf("static dynamic.symbols=%T %v", dynamicInfo["symbols"], dynamicInfo["symbols"])
	}
	if got := numberField(t, dynamic, "stats.dynamic_symbols_total"); got != 0 {
		t.Fatalf("static dynamic total=%d", got)
	}
	relocs, _, _ := runRawMap(t, "relocs", binary, "--limit", "20", "--json")
	if items, ok := relocs["relocations"].([]any); !ok || len(items) != 0 {
		t.Fatalf("static relocations=%T %v", relocs["relocations"], relocs["relocations"])
	}
	if got := numberField(t, relocs, "stats.relocations_total"); got != 0 {
		t.Fatalf("static relocations_total=%d", got)
	}
	if items, ok := relocs["truncated"].([]any); !ok || len(items) != 0 {
		t.Fatalf("static truncated=%T %v", relocs["truncated"], relocs["truncated"])
	}
}

func TestBugfixAEmptyListsAndZeroStats(t *testing.T) {
	report := schema.New("detect")
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"symbols", "functions", "sections", "xrefs", "constants", "relocations", "strings", "instructions", "fdes", "calls", "truncated"} {
		if _, ok := object[key].([]any); !ok {
			t.Fatalf("%s is %T, want empty array; JSON=%s", key, object[key], raw)
		}
	}
	stats := object["stats"].(map[string]any)
	for _, key := range []string{"symbols_total", "symbols_returned", "functions_total", "functions_returned", "returned", "total", "limit", "truncated_symbols", "truncated_functions"} {
		if _, ok := stats[key]; !ok {
			t.Fatalf("stats.%s missing: %v", key, stats)
		}
	}
	report = schema.New("dynamic")
	report.Dynamic = &schema.DynamicInfo{}
	raw, _ = json.Marshal(report)
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatal(err)
	}
	dynamic := object["dynamic"].(map[string]any)
	if _, ok := dynamic["libraries"].([]any); !ok {
		t.Fatalf("dynamic.libraries=%T", dynamic["libraries"])
	}
	if _, ok := dynamic["symbols"].([]any); !ok {
		t.Fatalf("dynamic.symbols=%T", dynamic["symbols"])
	}
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func toStrings(value any) []string {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			result = append(result, text)
		}
	}
	return result
}
