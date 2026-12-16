package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/yaklang/reify/schema"
)

func r12Binary(t *testing.T) string {
	t.Helper()
	if _, err := os.Stat("/bin/ls"); err == nil {
		return "/bin/ls"
	}
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("no test binary: %v", err)
	}
	return exe
}

func TestR12EmptyMatchAndFilterExpressions(t *testing.T) {
	if testing.Short() {
		t.Skip("uses /bin/ls")
	}
	cases := []struct {
		name string
		args []string
	}{
		{"missing match-regex value", []string{"strings", "/bin/ls", "--json", "--match-regex"}},
		{"empty match-regex", []string{"strings", "/bin/ls", "--json", "--match-regex", ""}},
		{"empty match", []string{"strings", "/bin/ls", "--json", "--match", ""}},
		{"empty filter", []string{"strings", "/bin/ls", "--json", "--filter", ""}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			code, report, stderr := runCLI(t, test.args...)
			if code != ExitUsage || report.OK || report.Error == nil || report.Error.Code != schema.CodeUsage {
				t.Fatalf("code=%d report=%+v stderr=%s", code, report, stderr)
			}
			if !strings.Contains(stderr, "usage_error") {
				t.Fatalf("stderr does not name usage_error: %q", stderr)
			}
		})
	}
}

func TestR12UnknownFlagAfterValueFlagIsNotSwallowed(t *testing.T) {
	if testing.Short() {
		t.Skip("uses /bin/ls")
	}
	code, report, stderr := runCLI(t, "strings", "/bin/ls", "--json", "--jitless", "--limit", "3")
	if code != ExitUsage || report.OK || report.Error == nil || report.Error.Code != schema.CodeUsage {
		t.Fatalf("code=%d report=%+v stderr=%s", code, report, stderr)
	}
	if !strings.Contains(stderr, "unknown flag") || !strings.Contains(stderr, "--jitless") {
		t.Fatalf("unknown flag was swallowed: %q", stderr)
	}
}

func TestR12ImportsModuleAlias(t *testing.T) {
	if testing.Short() {
		t.Skip("uses host binary")
	}
	path := r12Binary(t)
	code, report, stderr := runCLI(t, "imports", path, "--json", "--limit", "5",
		"--fields", "imports,name,library,module,address")
	if code != ExitOK || !report.OK {
		t.Fatalf("code=%d stderr=%s report=%+v", code, stderr, report)
	}
	if len(report.Imports) == 0 {
		t.Fatal("imports returned no rows")
	}
	var record *schema.ImportRecord
	for i := range report.Imports {
		if report.Imports[i].Library != "" {
			record = &report.Imports[i]
			break
		}
	}
	if record == nil {
		t.Skip("host binary imports carry no library names")
	}
	if record.Module == "" {
		t.Fatalf("module is empty: %+v", *record)
	}
	if record.Module != record.Library {
		t.Fatalf("module=%q library=%q", record.Module, record.Library)
	}
}

func TestR12FilterExclusionSpellings(t *testing.T) {
	if testing.Short() {
		t.Skip("uses host binary")
	}
	path := r12Binary(t)
	baseCode, base, stderr := runCLI(t, "sections", path, "--json", "--limit", "-1")
	if baseCode != ExitOK || !base.OK {
		t.Fatalf("base code=%d stderr=%s", baseCode, stderr)
	}
	targetSec := ""
	for _, section := range base.Sections {
		if section.Name == ".text" {
			targetSec = ".text"
			break
		}
	}
	if targetSec == "" {
		for _, section := range base.Sections {
			if section.Name != "" {
				targetSec = section.Name
				break
			}
		}
	}
	if targetSec == "" {
		t.Fatal("base report has no named sections")
	}
	for _, filter := range []string{"name=!" + targetSec, "name!=" + targetSec} {
		code, report, stderr := runCLI(t, "sections", path, "--json", "--limit", "-1", "--filter", filter)
		if code != ExitOK || !report.OK {
			t.Fatalf("filter %q: code=%d stderr=%s", filter, code, stderr)
		}
		if len(report.Sections) == 0 {
			t.Fatalf("filter %q removed every section", filter)
		}
		for _, section := range report.Sections {
			if section.Name == targetSec {
				t.Fatalf("filter %q kept %s", filter, targetSec)
			}
		}
	}
}

func TestR12StringsCoverageNoteDoesNotImplySymbolTable(t *testing.T) {
	if testing.Short() {
		t.Skip("uses host binary")
	}
	path := r12Binary(t)
	code, report, stderr := runCLI(t, "strings", path, "--json", "--section", ".text", "--min-len", "1", "--limit", "1")
	if code != ExitOK || !report.OK || report.Coverage == nil {
		t.Fatalf("code=%d stderr=%s report=%+v", code, stderr, report)
	}
	note := report.Coverage.Note
	if !strings.Contains(note, "printable runs") || !strings.Contains(note, "not a symbol table") {
		t.Fatalf("coverage note does not distinguish strings from symbols: %q", note)
	}
	if !strings.Contains(note, "selected sections") {
		t.Fatalf("coverage note does not scope the section selection: %q", note)
	}
}
