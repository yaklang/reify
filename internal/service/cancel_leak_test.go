package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yaklang/reify/schema"
)

func TestHashFileContextCancelsCleanly(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big.bin")
	if err := os.WriteFile(big, make([]byte, 8<<20), 0o644); err != nil {
		t.Fatal(err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	_, err := hashFileContext(canceled, big)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("cancelled hashFileContext took %v", elapsed)
	}

	// Valid context produces a 64-hex SHA-256 digest.
	sum, err := hashFileContext(context.Background(), big)
	if err != nil {
		t.Fatalf("hashFileContext failed: %v", err)
	}
	if len(sum) != 64 {
		t.Fatalf("unexpected digest length %d (%q)", len(sum), sum)
	}
}

func TestCachedReportCancelledDoesNotLeakHashGoroutine(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big.bin")
	if err := os.WriteFile(big, make([]byte, 16<<20), 0o644); err != nil {
		t.Fatal(err)
	}

	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	rep := cachedReport(ctx, "detect", big, Options{ProjectStore: filepath.Join(dir, "cache")}, func(_ context.Context, _ *inputSnapshot) *schema.Report {
		cancel()
		r := schema.New("detect")
		return fail(r, schema.CodeTimeout, context.Canceled)
	})
	if rep == nil || rep.OK {
		t.Fatalf("expected failed report on cancel, got %+v", rep)
	}
	time.Sleep(30 * time.Millisecond)
	after := runtime.NumGoroutine()
	if after > before {
		t.Fatalf("cachedReport leaked goroutine on cancel: before=%d after=%d", before, after)
	}
}
