package native

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// largePEs are optional fixtures on the development host. ForzaHorizon4.exe
// reproduced the unbounded --with-refs query; v8.dll is the smaller second
// sample. A host without the games skips these tests.
var largePEs = []string{
	"/mnt/game/SteamLibrary/steamapps/common/ForzaHorizon4/ForzaHorizon4.exe",
	"/mnt/game/SteamLibrary/steamapps/common/CONTROL Resonant/v8.dll",
}

func availableLargePEs(t *testing.T) []string {
	t.Helper()
	var result []string
	for _, path := range largePEs {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			result = append(result, path)
		}
	}
	if len(result) == 0 {
		t.Skip("large PE fixtures are not present")
	}
	return result
}

// TestStringsWithRefsBoundedOnLargePE reproduces the fifth hang. The page is
// the only target set, so the query must answer inside the time bound and must
// report the executable-byte budget instead of scanning the whole image.
func TestStringsWithRefsBoundedOnLargePE(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fixtures are hosted on Linux")
	}
	for _, path := range availableLargePEs(t) {
		started := time.Now()
		report, err := Strings(context.Background(), path, Options{
			StringsMinLen: 16, StringsLimit: 12, StringsWithRefs: true,
		})
		elapsed := time.Since(started)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if report == nil || !report.OK {
			t.Fatalf("%s: report is not ok", path)
		}
		if elapsed > 10*time.Second {
			t.Fatalf("%s: %s exceeds the 10s bound", path, elapsed)
		}
		if len(report.Strings) != 12 {
			t.Fatalf("%s: returned %d strings", path, len(report.Strings))
		}
		if !report.Stats.Clipped {
			t.Fatalf("%s: stats.clipped is false", path)
		}
		codes := map[string]bool{}
		for _, diagnostic := range report.Diagnostics {
			codes[diagnostic.Code] = true
		}
		if !codes["xref_scan_truncated"] {
			t.Fatalf("%s: missing the byte-budget diagnostic: %v", path, codes)
		}
		if report.Coverage == nil || report.Coverage.Complete {
			t.Fatalf("%s: coverage claims a complete answer", path)
		}
	}
}

// TestStringsUsedByBoundedOnLargePE keeps --used-by inside the same bound: the
// enumeration is capped and a stripped image stops before scanning.
func TestStringsUsedByBoundedOnLargePE(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fixtures are hosted on Linux")
	}
	for _, path := range availableLargePEs(t) {
		started := time.Now()
		report, err := Strings(context.Background(), path, Options{
			StringsMinLen: 16, StringsLimit: 12, StringsUsedBy: "main",
		})
		elapsed := time.Since(started)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if report == nil || !report.OK {
			t.Fatalf("%s: report is not ok", path)
		}
		if elapsed > 10*time.Second {
			t.Fatalf("%s: %s exceeds the 10s bound", path, elapsed)
		}
	}
}

// TestStringsCancellationStopsLargePE checks that a cancelled context stops the
// query between chunks instead of at the end of the image.
func TestStringsCancellationStopsLargePE(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fixtures are hosted on Linux")
	}
	path := availableLargePEs(t)[0]
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()
	started := time.Now()
	_, err := Strings(ctx, path, Options{
		StringsMinLen: 16, StringsLimit: 12, StringsWithRefs: true,
	})
	elapsed := time.Since(started)
	if err == nil {
		t.Fatal("a cancelled query returned no error")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("cancellation took %s", elapsed)
	}
}

// TestStringsWithRefsNameOwnerWithoutDiscovery checks that a stripped ELF still
// names the owning function from .eh_frame while no boundary pass runs. The
// fixture is built here so the byte budget does not depend on the host's
// /bin/ls build.
func TestStringsWithRefsNameOwnerWithoutDiscovery(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("ELF fixture")
	}
	path := buildStrippedFixture(t)
	report, err := Strings(context.Background(), path, Options{
		StringsMinLen: 40, StringsLimit: 200, StringsWithRefs: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report == nil || !report.OK {
		t.Fatal("report is not ok")
	}
	named := 0
	for _, item := range report.Strings {
		for _, ref := range item.UsedBy {
			if ref.FunctionName != "" {
				named++
			}
		}
	}
	if named == 0 {
		t.Fatalf("no reference carries a function name: %+v", report.Strings)
	}
	for _, diagnostic := range report.Diagnostics {
		if diagnostic.Code == "xref_scan_truncated" {
			t.Fatalf("a small image must not reach the byte budget: %+v", report.Diagnostics)
		}
	}
}

// buildStrippedFixture compiles and strips a small ELF with one long string
// referenced from a function.
func buildStrippedFixture(t *testing.T) string {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		cc, err = exec.LookPath("gcc")
	}
	if err != nil {
		t.Skip("no C compiler")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "fixture.c")
	binary := filepath.Join(dir, "fixture")
	const code = `
static const char marker[] = "reify-strings-xref-fixture-marker-0123456789";
const char *marker_ref(void) { return marker; }
int main(void) { return marker_ref()[0] == 'r' ? 0 : 1; }
`
	if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	build := exec.Command(cc, "-O0", "-s", "-o", binary, src)
	if output, err := build.CombinedOutput(); err != nil {
		t.Skipf("cannot build fixture: %v\n%s", err, output)
	}
	return binary
}
