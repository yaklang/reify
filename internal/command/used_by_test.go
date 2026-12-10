package command_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func buildUsedByFixture(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture uses amd64 ELF")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no assembler/linker")
	}
	path := filepath.Join(t.TempDir(), "used-by")
	if out, err := exec.Command(cc, "-nostdlib", "-no-pie", "-o", path, "testdata/r11_used_by_amd64.S").CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v: %s", err, out)
	}
	return path
}

func TestStringsUsedByAttributesOnlyTheFunctionRange(t *testing.T) {
	path := buildUsedByFixture(t)
	started := time.Now()
	report := runCLI(t, "strings", path, "--used-by", "_start", "--limit", "5", "--json")
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("--used-by took %s", elapsed)
	}
	items, ok := report["strings"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("strings: %v", report["strings"])
	}
	item := items[0].(map[string]any)
	if item["value"] != "used-by-fixture" {
		t.Fatalf("value: %v", item["value"])
	}
	refs, ok := item["used_by"].([]any)
	if !ok || len(refs) != 1 {
		t.Fatalf("used_by: %v", item["used_by"])
	}
	if refs[0].(map[string]any)["function_name"] != "_start" {
		t.Fatalf("function name: %v", refs[0])
	}
	if report["stats"].(map[string]any)["clipped"] == true {
		t.Fatal("a small range was reported as clipped")
	}
}

func TestStringsUsedByStrippedImageStopsBeforeScanning(t *testing.T) {
	strip, err := exec.LookPath("strip")
	if err != nil {
		t.Skip("no strip")
	}
	path := buildUsedByFixture(t)
	if out, err := exec.Command(strip, "-o", path+".stripped", path).CombinedOutput(); err != nil {
		t.Fatalf("strip: %v: %s", err, out)
	}
	started := time.Now()
	report := runCLI(t, "strings", path+".stripped", "--used-by", "_start", "--limit", "5", "--json")
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("stripped --used-by took %s", elapsed)
	}
	if items, _ := report["strings"].([]any); len(items) != 0 {
		t.Fatalf("stripped image returned strings: %v", items)
	}
	found := false
	for _, raw := range report["diagnostics"].([]any) {
		if raw.(map[string]any)["code"] == "used_by_unavailable" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing diagnostic: %v", report["diagnostics"])
	}
}

func TestStringsUsedByRealBinariesReturnQuickly(t *testing.T) {
	for _, path := range []string{"/usr/bin/sunshine", "/usr/bin/git"} {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		started := time.Now()
		report := runCLI(t, "strings", path, "--used-by", "main", "--limit", "5", "--json")
		elapsed := time.Since(started)
		if elapsed > 2*time.Second {
			t.Errorf("%s --used-by main took %s", path, elapsed)
		}
		if report["ok"] != true {
			t.Errorf("%s failed: %v", path, report["error"])
		}
	}
}

func TestStringsWithRefsStillWorks(t *testing.T) {
	path := buildUsedByFixture(t)
	report := runCLI(t, "strings", path, "--with-refs", "--limit", "5", "--json")
	items, ok := report["strings"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("strings: %v", report["strings"])
	}
	refs, _ := items[0].(map[string]any)["used_by"].([]any)
	if len(refs) == 0 {
		t.Fatal("--with-refs returned no references")
	}
}

// buildFrameFixture compiles and strips a C fixture. The compiler emits
// .eh_frame, so the stripped image still has function ranges even though the
// symbol table is gone.
func buildFrameFixture(t *testing.T) string {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no C compiler")
	}
	strip, err := exec.LookPath("strip")
	if err != nil {
		t.Skip("no strip")
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "frame.c")
	// marker_ptr keeps the RIP-relative load: return marker[0] alone folded
	// the string into a constant and left no reference to attribute.
	code := "static const char marker[] = \"used-by-frame-fixture\";\nconst char *marker_ptr(void) { return marker; }\nint main(void) { return marker_ptr()[0]; }\n"
	if err := os.WriteFile(source, []byte(code), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	path := filepath.Join(dir, "frame")
	if out, err := exec.Command(cc, "-O0", "-o", path, source).CombinedOutput(); err != nil {
		t.Skipf("compile fixture: %v: %s", err, out)
	}
	if out, err := exec.Command(strip, "--strip-all", path).CombinedOutput(); err != nil {
		t.Skipf("strip fixture: %v: %s", err, out)
	}
	return path
}

// TestStringsUsedByStrippedFrameBoundaries pins --used-by on an image without
// a symbol table: a recovered boundary name and the same address both resolve
// through .eh_frame instead of reporting the function as unavailable.
func TestStringsUsedByStrippedFrameBoundaries(t *testing.T) {
	path := buildFrameFixture(t)
	functions := runCLI(t, "functions", path, "--limit", "20", "--json")
	items, _ := functions["functions"].([]any)
	if len(items) == 0 {
		t.Skip("no recovered functions")
	}
	for _, raw := range items {
		function := raw.(map[string]any)
		address := uint64(function["address"].(float64))
		name, _ := function["name"].(string)
		byAddress := runCLI(t, "strings", path, "--min-len", "8", "--used-by", fmt.Sprintf("0x%x", address), "--limit", "5", "--json")
		if !hasUsedByMarker(byAddress) {
			continue
		}
		byName := runCLI(t, "strings", path, "--min-len", "8", "--used-by", name, "--limit", "5", "--json")
		if !hasUsedByMarker(byName) {
			t.Fatalf("--used-by %s lost the string that --used-by 0x%x found", name, address)
		}
		return
	}
	t.Fatalf("no recovered function attributed the marker string")
}

func hasUsedByMarker(report map[string]any) bool {
	for _, raw := range report["strings"].([]any) {
		if raw.(map[string]any)["value"] == "used-by-frame-fixture" {
			return true
		}
	}
	return false
}

// TestStringsUsedByUnknownAddressExplains keeps the negative case explicit.
func TestStringsUsedByUnknownAddressExplains(t *testing.T) {
	path := buildFrameFixture(t)
	report := runCLI(t, "strings", path, "--used-by", "0xdeadbeef", "--limit", "5", "--json")
	if items, _ := report["strings"].([]any); len(items) != 0 {
		t.Fatalf("unknown address returned strings: %v", items)
	}
	found := false
	for _, raw := range report["diagnostics"].([]any) {
		diagnostic := raw.(map[string]any)
		if diagnostic["code"] == "used_by_unavailable" && strings.Contains(diagnostic["message"].(string), "no function boundary contains") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing address diagnostic: %v", report["diagnostics"])
	}
}
