package cli

import (
	"fmt"
	"testing"
)

func TestSourceExplicitDataInlineAccepted(t *testing.T) {
	if testing.Short() {
		t.Skip("uses host binary")
	}
	path := r12Binary(t)
	// First verify `--data inline` is accepted by CLI flag parsing even on an
	// unmapped address (avoid 0x0, which collides with non-alloc ELF sections
	// such as .gnu_debuglink on Ubuntu 26.04 /bin/ls and returns region-not-exec
	// ExitUsage).
	code, report, stderr := runCLI(t, "source", path, "--json", "--data", "inline", "--address", "0xdeadbeef0000", "--size", "16", "--no-cache")
	if code == ExitUsage {
		t.Fatalf("`source --data inline` rejected as usage error: code=%d stderr=%s report=%+v", code, stderr, report)
	}
	// Also verify `--data inline` succeeds on an actual executable function.
	fnCode, fnReport, fnErr := runCLI(t, "functions", path, "--json", "--limit", "1", "--no-cache")
	if fnCode == ExitOK && len(fnReport.Functions) > 0 && fnReport.Functions[0].Address != 0 {
		addr := fmt.Sprintf("0x%x", fnReport.Functions[0].Address)
		okCode, okReport, okErr := runCLI(t, "source", path, "--json", "--data", "inline", "--address", addr, "--size", "32", "--no-cache")
		if okCode == ExitUsage {
			t.Fatalf("`source --data inline` on %s returned ExitUsage: stderr=%s report=%+v", addr, okErr, okReport)
		}
	}
	_ = fnErr
	codeBad, _, _ := runCLI(t, "source", path, "--json", "--data", "bogus")
	if codeBad != ExitUsage {
		t.Fatalf("`source --data bogus` expected ExitUsage, got %d", codeBad)
	}
}
