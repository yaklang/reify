package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/yaklang/reify/schema"
)

func runCLI(t *testing.T, args ...string) (int, schema.Report, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run(context.Background(), args, Env{Stdin: bytes.NewReader(nil), Stdout: &out, Stderr: &errOut})
	var report schema.Report
	if out.Len() > 0 {
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			t.Fatalf("decode %q: %v\n%s", args, err, out.String())
		}
	}
	return code, report, errOut.String()
}

func TestDetectDeterministic(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, first, _ := runCLI(t, "detect", "/bin/ls", "--json", "--deterministic", "--detail", "summary")
	if code != 0 || !first.OK || first.Format != "elf" || first.Arch != "amd64" {
		t.Fatalf("code=%d report=%+v", code, first)
	}
	_, second, _ := runCLI(t, "detect", "/bin/ls", "--json", "--deterministic", "--detail", "summary")
	if first.Input.SHA256 != second.Input.SHA256 || first.Stats.SymbolsTotal != second.Stats.SymbolsTotal {
		t.Fatalf("not deterministic: %+v vs %+v", first, second)
	}
	if len(first.Symbols) != 0 {
		t.Fatalf("summary kept %d symbols", len(first.Symbols))
	}
}

func TestNotFoundExitCode(t *testing.T) {
	code, report, _ := runCLI(t, "detect", filepath.Join(t.TempDir(), "missing"), "--json")
	if code != ExitNotFound || report.OK || report.Error == nil || report.Error.Code != schema.CodeInputNotFound {
		t.Fatalf("code=%d report=%+v", code, report)
	}
}

func TestUnsupportedExitCode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plain.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, report, _ := runCLI(t, "structs", path, "--json")
	if code != ExitUnsupported || report.OK || report.Error == nil || report.Error.Code != schema.CodeUnsupportedInput {
		t.Fatalf("code=%d report=%+v", code, report)
	}
}

func TestHelpExitsZero(t *testing.T) {
	for _, command := range []string{"detect", "lift", "disasm", "functions", "sections", "xref", "extract", "constants", "constrefs", "java"} {
		var out, errOut bytes.Buffer
		code := Run(context.Background(), []string{command, "--help"}, Env{Stdout: &out, Stderr: &errOut})
		if code != ExitOK || out.Len() == 0 || errOut.Len() != 0 {
			t.Fatalf("%s --help: code=%d out=%q err=%q", command, code, out.String(), errOut.String())
		}
	}
}

func TestMaxSymbolsUnlimited(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, report, stderr := runCLI(t, "detect", "/bin/ls", "--json", "--max-symbols", "-1")
	if code != 0 {
		t.Fatalf("code=%d %s", code, stderr)
	}
	if report.Stats == nil || report.Stats.SymbolsTotal == 0 {
		t.Fatalf("no symbols: %+v", report.Stats)
	}
	if len(report.Symbols) != report.Stats.SymbolsTotal || report.Stats.TruncatedSymbols != 0 {
		t.Fatalf("unlimited page: listed=%d total=%d truncated=%d", len(report.Symbols), report.Stats.SymbolsTotal, report.Stats.TruncatedSymbols)
	}
}

func TestDisasmRejectsDataAddress(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	_, sections, _ := runCLI(t, "sections", "/bin/ls", "--json")
	var rodata schema.Section
	for _, section := range sections.Sections {
		if section.Name == ".rodata" {
			rodata = section
			break
		}
	}
	if rodata.Name == "" {
		t.Skip("no .rodata in /bin/ls")
	}
	address := "0x" + strconv.FormatUint(rodata.VirtualAddress, 16)
	code, report, _ := runCLI(t, "disasm", "/bin/ls", "--address", address, "--size", "16", "--json")
	if code != ExitUsage || report.OK || report.Error == nil || report.Error.Code != schema.CodeUsage {
		t.Fatalf("code=%d report=%+v", code, report)
	}
	if report.Disassembly != "" {
		t.Fatalf("data address decoded: %d bytes", len(report.Disassembly))
	}
}

func TestExtractKinds(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	_, sections, _ := runCLI(t, "sections", "/bin/ls", "--json")
	var text schema.Section
	for _, section := range sections.Sections {
		if section.Name == ".text" {
			text = section
			break
		}
	}
	if text.Name == "" {
		t.Skip("no .text in /bin/ls")
	}
	address := "0x" + strconv.FormatUint(text.VirtualAddress, 16)
	code, report, stderr := runCLI(t, "extract", "/bin/ls", "--addr", address, "--kind", "u8", "--json")
	if code != 0 {
		t.Fatalf("code=%d %s", code, stderr)
	}
	if report.Extract == nil || report.Extract.Kind != "u8" || report.Extract.UintValue == nil {
		t.Fatalf("extract: %+v", report.Extract)
	}
	code, report, _ = runCLI(t, "extract", "/bin/ls", "--addr", "0xdeadbeef00", "--kind", "u8", "--json")
	if code != ExitUsage || report.Extract == nil || report.Extract.Error == nil {
		t.Fatalf("unmapped: code=%d report=%+v", code, report)
	}
}

func TestConstantsAndConstrefs(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, constants, stderr := runCLI(t, "constants", "/bin/ls", "--value", "GNU", "--kind", "string_c",
		"--substring", "--limit", "5", "--json")
	if code != 0 || !constants.OK {
		t.Fatalf("code=%d stderr=%s report=%+v", code, stderr, constants)
	}
	if len(constants.Constants) == 0 || constants.Stats.ConstantsTotal == 0 {
		t.Fatalf("no matches: %+v", constants.Stats)
	}
	match := constants.Constants[0]
	code, refs, stderr := runCLI(t, "constrefs", "/bin/ls", "--address",
		"0x"+strconv.FormatUint(match.Address, 16), "--max-refs", "10", "--progress=false", "--json")
	if code != 0 || !refs.OK {
		t.Fatalf("code=%d stderr=%s report=%+v", code, stderr, refs)
	}
	if refs.Command != "constrefs" {
		t.Fatalf("command=%q", refs.Command)
	}
	for _, ref := range refs.Xrefs {
		if ref.FromAddress != ref.From {
			t.Fatalf("from alias mismatch: %+v", ref)
		}
	}
}

func TestConstantsUnknownKind(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, report, _ := runCLI(t, "constants", "/bin/ls", "--value", "x", "--kind", "nope", "--json")
	if code != ExitUsage || report.OK || report.ConstantError == nil || report.ConstantError.Code != "E_UNKNOWN_KIND" {
		t.Fatalf("code=%d report=%+v", code, report)
	}
}

func runCLIRaw(t *testing.T, args ...string) (int, []byte, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run(context.Background(), args, Env{Stdin: bytes.NewReader(nil), Stdout: &out, Stderr: &errOut})
	return code, out.Bytes(), errOut.String()
}

func TestOutputControlsAndJQ(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, raw, stderr := runCLIRaw(t, "sections", "/bin/ls", "--jq", ".[] | .name")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, stderr)
	}
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil || len(names) == 0 {
		t.Fatalf("jq names: %v %s", err, raw)
	}
	code, raw, stderr = runCLIRaw(t, "sections", "/bin/ls", "--fields", "name,vaddr", "--filter", "name=.text", "--format", "table")
	if code != 0 || !bytes.Contains(raw, []byte(".text")) {
		t.Fatalf("table: code=%d out=%s stderr=%s", code, raw, stderr)
	}
	code, _, stderr = runCLIRaw(t, "sections", "/bin/ls", "--jq", ".[")
	if code != ExitUsage || !strings.Contains(stderr, "offset") {
		t.Fatalf("bad jq: code=%d stderr=%s", code, stderr)
	}
}

func TestToolParityCommands(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, relocs, stderr := runCLI(t, "relocs", "/bin/ls", "--limit", "-1", "--json")
	if code != 0 || len(relocs.Relocations) == 0 || relocs.Relocations[0].Type == "" {
		t.Fatalf("relocs: code=%d stderr=%s report=%+v", code, stderr, relocs)
	}
	code, dynamic, stderr := runCLI(t, "dynamic", "/bin/ls", "--json")
	if code != 0 || dynamic.Dynamic == nil || len(dynamic.Dynamic.Libraries) == 0 {
		t.Fatalf("dynamic: code=%d stderr=%s report=%+v", code, stderr, dynamic)
	}
	code, stringsReport, stderr := runCLI(t, "strings", "/bin/ls", "--min-len", "8", "--limit", "5", "--json")
	if code != 0 || len(stringsReport.Strings) == 0 || stringsReport.Strings[0].Section == "" {
		t.Fatalf("strings: code=%d stderr=%s report=%+v", code, stderr, stringsReport)
	}
	code, dump, stderr := runCLI(t, "dump", "/bin/ls", "--section", ".text", "--max-bytes", "32", "--json")
	if code != 0 || dump.Dump == nil || len(dump.Dump.Lines) == 0 {
		t.Fatalf("dump: code=%d stderr=%s report=%+v", code, stderr, dump)
	}
	code, line, stderr := runCLI(t, "addr2line", "/bin/ls", "--addr", "0x4000", "--json")
	if code != 0 || line.Line == nil || line.Line.Found {
		t.Fatalf("addr2line: code=%d stderr=%s report=%+v", code, stderr, line)
	}
	if line.Line.Reason != "E_NO_DEBUG_INFO" {
		t.Fatalf("reason=%q", line.Line.Reason)
	}
}
