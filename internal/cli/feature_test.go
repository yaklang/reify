package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEntryReportForLS(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, report, stderr := runCLI(t, "entry", "/bin/ls", "--json", "--deterministic")
	if code != 0 || !report.OK || report.EntryReport == nil {
		t.Fatalf("code=%d stderr=%s report=%+v", code, stderr, report.EntryReport)
	}
	if report.EntryReport.Entry.Address == 0 || report.EntryReport.StartMainCall == nil {
		t.Fatalf("incomplete entry report: %+v", report.EntryReport)
	}
	if report.EntryReport.Main == nil || report.EntryReport.Main.Address == 0 {
		t.Fatalf("no main candidate: %+v", report.EntryReport)
	}
}

func TestSectionsProgramHeadersAndTypes(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, report, stderr := runCLI(t, "sections", "/bin/ls", "--program-headers", "--json")
	if code != 0 || !report.OK || len(report.ProgramHeaders) == 0 {
		t.Fatalf("code=%d stderr=%s headers=%d", code, stderr, len(report.ProgramHeaders))
	}
	for _, section := range report.Sections {
		if section.Name == ".text" && section.TypeName == "" {
			t.Fatalf(".text has no type_name: %+v", section)
		}
	}
}

func TestFunctionsFDEViewAndCount(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, report, stderr := runCLI(t, "functions", "/bin/ls", "--view", "fde", "--count", "--json")
	if code != 0 || !report.OK || report.Count == 0 || report.Stats == nil || report.Stats.FDETotal == 0 {
		t.Fatalf("code=%d stderr=%s count=%d stats=%+v", code, stderr, report.Count, report.Stats)
	}
	code, listed, stderr := runCLI(t, "functions", "/bin/ls", "--view", "fde", "--limit", "3", "--json")
	if code != 0 || len(listed.FDEs) != 3 || listed.FDEs[0].PCBegin == 0 {
		t.Fatalf("code=%d stderr=%s fdes=%d", code, stderr, len(listed.FDEs))
	}
}

func TestDisasmRangeTargetsAndOut(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, report, stderr := runCLI(t, "disasm", "/bin/ls", "--range", "0x3580:0x35b0", "--resolve-targets", "--json")
	if code != 0 || !report.OK || len(report.Instructions) == 0 {
		t.Fatalf("code=%d stderr=%s instructions=%d", code, stderr, len(report.Instructions))
	}
	out := filepath.Join(t.TempDir(), "range.dis")
	code, raw, stderr := runCLIRaw(t, "disasm", "/bin/ls", "--range", "0x3580:0x35b0", "--out", out)
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	data, err := os.ReadFile(out)
	if err != nil || len(data) == 0 || len(raw) != 0 {
		t.Fatalf("out file: err=%v bytes=%d stdout=%d", err, len(data), len(raw))
	}
}

func TestStringsAndConstantsAttachRefs(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, stringsReport, stderr := runCLI(t, "strings", "/bin/ls", "--min-len", "40", "--with-refs", "--limit", "10", "--json")
	if code != 0 || !stringsReport.OK || len(stringsReport.Strings) == 0 {
		t.Fatalf("strings: code=%d stderr=%s n=%d", code, stderr, len(stringsReport.Strings))
	}
	withRefs := false
	for _, item := range stringsReport.Strings {
		if item.UsedBy != nil {
			withRefs = true
			break
		}
	}
	if !withRefs {
		t.Fatalf("no string has a used_by field: %+v", stringsReport.Strings[0])
	}
	code, constantsReport, stderr := runCLI(t, "constants", "/bin/ls", "--value", "Usage", "--substring", "--with-xrefs", "--limit", "1", "--json")
	if code != 0 || !constantsReport.OK || len(constantsReport.Constants) != 1 {
		t.Fatalf("constants: code=%d stderr=%s n=%d", code, stderr, len(constantsReport.Constants))
	}
}

func TestCallsAndVerifyForLS(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, calls, stderr := runCLI(t, "calls", "/bin/ls", "--addr", "0x3580", "--limit", "-1", "--sites", "--json")
	if code != 0 || !calls.OK || calls.Calls == nil {
		t.Fatalf("calls: code=%d stderr=%s", code, stderr)
	}
	code, verify, stderr := runCLI(t, "verify", "/bin/ls", "--addr", "0x3580", "--json")
	if code != 0 || !verify.OK || verify.Verification == nil || len(verify.Verification.Checks) < 3 {
		t.Fatalf("verify: code=%d stderr=%s", code, stderr)
	}
}
