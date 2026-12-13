package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestAuditBatchBlocksFlagBypassRecursion guards REC-04:
// Global flags (--no-cache, --refresh, --store) placed before "batch" inside a
// batch file must NOT bypass nested-batch rejection and cause stack overflow.
func TestAuditBatchBlocksFlagBypassRecursion(t *testing.T) {
	selfFile := filepath.Join(t.TempDir(), "self.json")
	payload, err := json.Marshal([][]string{
		{"--no-cache", "batch", "--file", selfFile},
		{"--refresh", "--store", "tmp", "batch", "--file", selfFile},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(selfFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"batch", "--file", selfFile, "--json"}, Env{
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if code == ExitOK {
		t.Fatalf("expected nested batch with global flags to fail, got ExitOK:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "nested batch is not supported") {
		t.Fatalf("expected nested batch rejection diagnostic, got stdout=%s stderr=%s", stdout.String(), stderr.String())
	}
}

// TestAuditJQRepeatRespectsTimeoutAndCap guards RES-04:
// An infinite jq expression (--jq 'repeat(.)') must terminate promptly when
// --timeout expires instead of hanging or exhausting memory.
func TestAuditJQRepeatRespectsTimeoutAndCap(t *testing.T) {
	sample := filepath.Join(t.TempDir(), "raw.bin")
	if err := os.WriteFile(sample, []byte("hello world"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	start := time.Now()
	code := Run(context.Background(), []string{"dump", sample, "--addr", "0", "--size", "4", "--file-offset", "--timeout", "150ms", "--jq", "repeat(.)", "--json"}, Env{
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
	})
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("--timeout 150ms --jq 'repeat(.)' took %v (want < 2s)", elapsed)
	}
	if code == ExitOK {
		t.Fatalf("expected non-zero exit code for repeat(.) under timeout/cap, got ExitOK")
	}
}

// TestAuditDumpFileOffsetRejectsHugeSizeAndWrap guards MEM-05:
// dumpFileOffset must enforce a safe default maxBytes cap (1 MiB) and guard
// against uint64 offset+size wraparound without allocating GBs of memory.
func TestAuditDumpFileOffsetRejectsHugeSizeAndWrap(t *testing.T) {
	sample := filepath.Join(t.TempDir(), "small.bin")
	if err := os.WriteFile(sample, make([]byte, 64), 0o644); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	if _, err := dumpFileOffset(sample, 0, 4_000_000_000, 0); err == nil || !strings.Contains(err.Error(), "exceeds maximum") {
		t.Fatalf("4 GB dumpFileOffset: got err=%v, want max-size error", err)
	}
	if _, err := dumpFileOffset(sample, ^uint64(0)-4, 16, 64); err == nil {
		t.Fatal("wraparound offset succeeded unexpectedly")
	}

	runtime.ReadMemStats(&after)
	if delta := after.TotalAlloc - before.TotalAlloc; delta > 4<<20 {
		t.Fatalf("dumpFileOffset rejection allocated %d bytes (want < 4 MiB)", delta)
	}
}
