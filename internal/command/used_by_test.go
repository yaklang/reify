package command_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
