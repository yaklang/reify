package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestWS4UnknownVersionFlagAndContainsHelp(t *testing.T) {
	var out, errBuf bytes.Buffer
	rc := Run(context.Background(), []string{"version", "--nonexistent-flag"}, Env{
		Stdout: &out,
		Stderr: &errBuf,
	})
	if rc != ExitUsage {
		t.Fatalf("version --nonexistent-flag rc=%d, want %d (stderr=%q)", rc, ExitUsage, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "unknown flag") {
		t.Fatalf("expected unknown flag error, got %q", errBuf.String())
	}
	if containsHelp([]string{"foo.bin", "--match", "-h"}) {
		t.Fatal("containsHelp must not treat -h as help when it is the value of --match")
	}
	if containsHelp([]string{"--", "-h"}) {
		t.Fatal("containsHelp must stop scanning after --")
	}
	if !containsHelp([]string{"foo.bin", "--help"}) {
		t.Fatal("containsHelp must still recognize --help")
	}
}
