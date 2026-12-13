package cli

import (
	"testing"
)

func TestSourceExplicitDataInlineAccepted(t *testing.T) {
	if testing.Short() {
		t.Skip("uses host binary")
	}
	path := r12Binary(t)
	code, report, stderr := runCLI(t, "source", path, "--json", "--data", "inline", "--address", "0x0", "--size", "16", "--no-cache")
	// Even if address 0x0 is unmapped in the test binary, usage parsing MUST
	// accept `--data inline` (must NOT return ExitUsage).
	if code == ExitUsage {
		t.Fatalf("`source --data inline` rejected as usage error: code=%d stderr=%s report=%+v", code, stderr, report)
	}
	codeBad, _, _ := runCLI(t, "source", path, "--json", "--data", "bogus")
	if codeBad != ExitUsage {
		t.Fatalf("`source --data bogus` expected ExitUsage, got %d", codeBad)
	}
}
