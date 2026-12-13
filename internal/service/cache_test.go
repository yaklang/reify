package service

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yaklang/reify/schema"
)

func TestReportCacheCompactAndContentAddressed(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	bin1 := filepath.Join(dir, "sample-a.bin")
	bin2 := filepath.Join(dir, "sample-b.bin")
	payload := []byte("\x7fELF\x02\x01\x01\x00content-addressed-cache-test")
	if err := os.WriteFile(bin1, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin2, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	calls := 0
	run := func() *schema.Report {
		calls++
		r := schema.New("detect")
		r.Format = "elf"
		return r
	}

	opts := Options{ProjectStore: store, CacheStatus: true}
	r1 := cachedReport(context.Background(), "detect", bin1, opts, run)
	if r1 == nil || r1.Cache == nil || r1.Cache.Hit {
		t.Fatalf("first call expected miss: %+v", r1)
	}
	// Verify cached JSON is compact (no pretty-print indentation).
	raw, err := os.ReadFile(r1.Cache.ReportPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("\n  \"")) {
		t.Fatalf("cached report is pretty-printed instead of compact JSON")
	}

	r2 := cachedReport(context.Background(), "detect", bin1, opts, run)
	if r2 == nil || r2.Cache == nil || !r2.Cache.Hit {
		t.Fatalf("second call on bin1 expected hit: %+v", r2)
	}
	if calls != 1 {
		t.Fatalf("run called %d times, want 1", calls)
	}

	// Same binary content at a different path produces the identical cache key
	// and shares one report file under reports/<digest>/<key>.json.
	r3 := cachedReport(context.Background(), "detect", bin2, opts, run)
	if r3 == nil || r3.Cache == nil {
		t.Fatalf("bin2 call missing cache info")
	}
	if r3.Cache.Key != r1.Cache.Key || r3.Cache.ReportPath != r1.Cache.ReportPath {
		t.Fatalf("identical binary at another path created a different cache key:\n  bin1: %s\n  bin2: %s", r1.Cache.ReportPath, r3.Cache.ReportPath)
	}
}

func TestBuildIdentityIncludesYaklangAndInlineDataCacheKeySeparation(t *testing.T) {
	id := buildIdentity()
	if id == "" {
		t.Fatal("buildIdentity() returned empty string")
	}
	if !bytes.Contains([]byte(AnalyzerVersion()), []byte("reify-analyzer/")) {
		t.Fatalf("unexpected AnalyzerVersion: %q", AnalyzerVersion())
	}
	// Explicit `--data inline` (InlineData=true) MUST produce a distinct cache
	// key from the default 64 KiB cap (InlineData=false).
	kDefault := reportCacheKey("source", "deadbeef", Options{InlineData: false}, "a1", "l1")
	kInline := reportCacheKey("source", "deadbeef", Options{InlineData: true}, "a1", "l1")
	if kDefault == "" || kInline == "" {
		t.Fatalf("empty cache key: default=%q inline=%q", kDefault, kInline)
	}
	if kDefault == kInline {
		t.Fatalf("InlineData=true collided with InlineData=false cache key: %s", kDefault)
	}
}
