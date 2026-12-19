package service

import (
	"bytes"
	"context"
	"encoding/json"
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
	run := func(_ context.Context, _ *inputSnapshot) *schema.Report {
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

// TestCachedReportRefreshesSiblingInputAndDeterministicJSON guards G11:
// when two identical-SHA256 sibling paths share a cached report, a cache hit
// must refresh report.Input.Path/AbsPath to the requested sibling path and
// zero timing fields under Deterministic=true.
func TestCachedReportRefreshesSiblingInputAndDeterministicJSON(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	binA := filepath.Join(dir, "sibling-a.bin")
	binB := filepath.Join(dir, "sibling-b.bin")
	payload := []byte("\x7fELF\x02\x01\x01\x00sibling-cache-determinism-test")
	if err := os.WriteFile(binA, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binB, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	makeRun := func() func(context.Context, *inputSnapshot) *schema.Report {
		return func(_ context.Context, snap *inputSnapshot) *schema.Report {
			r := schema.New("detect")
			r.Format = "elf"
			r.Input = snap.DisplayInput()
			r.Stats.ElapsedMS = 42
			return r
		}
	}

	// Prime cache with binA (non-deterministic ElapsedMS=42 written to disk).
	optsA := Options{ProjectStore: store, Deterministic: true, CacheStatus: true}
	rA1 := cachedReport(context.Background(), "detect", binA, optsA, func(ctx context.Context, snap *inputSnapshot) *schema.Report {
		return deterministic(makeRun()(ctx, snap), optsA)
	})
	if rA1.Cache == nil || rA1.Cache.Hit {
		t.Fatalf("expected initial miss on binA: %+v", rA1.Cache)
	}

	// First call on binB hits shared content-addressed cache; second call also hits.
	optsB := Options{ProjectStore: store, Deterministic: true, CacheStatus: true}
	rB1 := cachedReport(context.Background(), "detect", binB, optsB, func(ctx context.Context, snap *inputSnapshot) *schema.Report {
		return deterministic(makeRun()(ctx, snap), optsB)
	})
	rB2 := cachedReport(context.Background(), "detect", binB, optsB, makeRun())
	if rB2.Cache == nil || !rB2.Cache.Hit {
		t.Fatalf("expected cache hit on second call for binB: %+v", rB2.Cache)
	}
	if rB2.Cache.Key != rA1.Cache.Key || rB2.Cache.ProjectID != rA1.Cache.ProjectID {
		t.Fatalf("sibling paths diverged on cache key: A=%+v B=%+v", rA1.Cache, rB2.Cache)
	}
	if rB2.Input.Path != binB || rB2.Input.AbsPath == rA1.Input.AbsPath {
		t.Fatalf("cache hit leaked stale sibling path: got (%q, %q), want %q", rB2.Input.Path, rB2.Input.AbsPath, binB)
	}
	if rB2.Stats.ElapsedMS != 0 || rB2.Stats.LiftMS != 0 || rB2.Stats.RecoverMS != 0 {
		t.Fatalf("deterministic cache hit retained non-zero timings: %+v", rB2.Stats)
	}

	// Verify byte-identical deterministic JSON for repeated binB runs.
	rB1.Cache = nil
	rB2.Cache = nil
	b1, err := json.Marshal(rB1)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := json.Marshal(rB2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("deterministic sibling JSON mismatch:\n  run1=%s\n  run2=%s", b1, b2)
	}
}
