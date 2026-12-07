package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/wlingze/reify/schema"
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
