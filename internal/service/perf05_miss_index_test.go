package service

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/yaklang/reify/schema"
)

func makeHexDigest(tag string) string {
	sum := sha256.Sum256([]byte(tag))
	return hex.EncodeToString(sum[:])
}

func makeDummyReport(cmd string) *schema.Report {
	r := schema.New(cmd)
	r.OK = true
	return r
}

func TestPERF05_ReportMissIndexLinearityAndEquivalence(t *testing.T) {
	orig := ReportMissIndexEnabled
	t.Cleanup(func() { ReportMissIndexEnabled = orig })

	digest := makeHexDigest("binary-perf05")
	analyzerV1, loaderV1 := "analyzer-v1", "loader-v1"
	analyzerV2 := "analyzer-v2"

	for _, k := range []int{1, 16, 128} {
		t.Run(fmt.Sprintf("K=%d", k), func(t *testing.T) {
			store := t.TempDir()
			ReportMissIndexEnabled = true
			ReportMissSidecarReads.Store(0)

			for i := 0; i < k; i++ {
				key := makeHexDigest(fmt.Sprintf("opt-%d", i))
				wantReason := "options_changed"
				if i == 0 {
					wantReason = "no_cache"
				}
				got := cacheMissReason(store, digest, key, analyzerV1, loaderV1, false, false)
				if got != wantReason {
					t.Fatalf("step %d: got reason %q, want %q", i, got, wantReason)
				}
				ok, _, err := publishCachedReport(store, digest, key, "asm", "/tmp/bin", analyzerV1, loaderV1, makeDummyReport("asm"), nil)
				if err != nil || !ok {
					t.Fatalf("publish step %d failed: ok=%v err=%v", i, ok, err)
				}
			}

			readsEnabled := ReportMissSidecarReads.Load()
			if readsEnabled > int64(2*k+1) {
				t.Fatalf("K=%d: expected <= %d sidecar reads with index enabled, got %d", k, 2*k+1, readsEnabled)
			}
			if readsEnabled != 0 {
				t.Fatalf("K=%d: expected 0 sidecar reads during steady-state indexed misses, got %d", k, readsEnabled)
			}

			// Verify exact equivalence against disabled full scan across all miss classifications.
			unseenKey := makeHexDigest("opt-unseen")
			existingKey := makeHexDigest("opt-0")
			cases := []struct {
				name          string
				key           string
				analyzer      string
				loader        string
				refresh       bool
				wantSourceMap bool
			}{
				{"options_changed", unseenKey, analyzerV1, loaderV1, false, false},
				{"versions_changed_unseen", unseenKey, analyzerV2, loaderV1, false, false},
				{"versions_changed_existing", existingKey, analyzerV2, loaderV1, false, false},
				{"corrupted_existing", existingKey, analyzerV1, loaderV1, false, false},
				{"sourcemap_missing", existingKey, analyzerV1, loaderV1, false, true},
				{"refresh", unseenKey, analyzerV1, loaderV1, true, false},
			}
			for _, tc := range cases {
				ReportMissIndexEnabled = true
				gotOn := cacheMissReason(store, digest, tc.key, tc.analyzer, tc.loader, tc.refresh, tc.wantSourceMap)
				ReportMissIndexEnabled = false
				gotOff := cacheMissReason(store, digest, tc.key, tc.analyzer, tc.loader, tc.refresh, tc.wantSourceMap)
				if gotOn != gotOff {
					t.Fatalf("case %s: indexed=%q != fullscan=%q", tc.name, gotOn, gotOff)
				}
			}

			// External mutation self-healing: delete a sidecar directly on disk.
			ReportMissIndexEnabled = true
			dir := filepath.Join(store, "reports", digest)
			if err := os.Remove(filepath.Join(dir, existingKey+".meta.json")); err != nil {
				t.Fatalf("remove sidecar: %v", err)
			}
			// After deleting the sidecar, count mismatch forces fallback scan + rebuild.
			gotAfterDelete := cacheMissReason(store, digest, unseenKey, analyzerV2, loaderV1, false, false)
			ReportMissIndexEnabled = false
			wantAfterDelete := cacheMissReason(store, digest, unseenKey, analyzerV2, loaderV1, false, false)
			if gotAfterDelete != wantAfterDelete {
				t.Fatalf("after external sidecar delete: indexed=%q != fullscan=%q", gotAfterDelete, wantAfterDelete)
			}
			// Subsequent miss after self-heal should again do 0 sidecar reads.
			ReportMissIndexEnabled = true
			ReportMissSidecarReads.Store(0)
			gotAfterHeal := cacheMissReason(store, digest, makeHexDigest("opt-unseen-2"), analyzerV2, loaderV1, false, false)
			if gotAfterHeal != wantAfterDelete {
				t.Fatalf("after self-heal: got %q want %q", gotAfterHeal, wantAfterDelete)
			}
			if reads := ReportMissSidecarReads.Load(); reads != 0 {
				t.Fatalf("expected 0 sidecar reads after self-heal, got %d", reads)
			}
		})
	}
}

func TestPERF05_ReportMissIndexConcurrentRace(t *testing.T) {
	orig := ReportMissIndexEnabled
	ReportMissIndexEnabled = true
	t.Cleanup(func() { ReportMissIndexEnabled = orig })

	store := t.TempDir()
	digest := makeHexDigest("binary-race")
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 16; i++ {
				key := makeHexDigest(fmt.Sprintf("g%d-i%d", id, i))
				_ = cacheMissReason(store, digest, key, "an-v1", "ld-v1", false, false)
				_, _, _ = publishCachedReport(store, digest, key, "asm", "/tmp/bin", "an-v1", "ld-v1", makeDummyReport("asm"), nil)
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkReportMissIndex(b *testing.B) {
	const k = 256
	digest := makeHexDigest("bench-binary")
	store := b.TempDir()

	orig := ReportMissIndexEnabled
	defer func() { ReportMissIndexEnabled = orig }()

	ReportMissIndexEnabled = true
	for i := 0; i < k; i++ {
		key := makeHexDigest(fmt.Sprintf("bench-opt-%d", i))
		if _, _, err := publishCachedReport(store, digest, key, "asm", "/tmp/bin", "an-v1", "ld-v1", makeDummyReport("asm"), nil); err != nil {
			b.Fatalf("seed publish %d: %v", i, err)
		}
	}
	missKey := makeHexDigest("bench-miss-key")

	for _, enabled := range []bool{false, true} {
		name := "IndexDisabled_K256"
		if enabled {
			name = "IndexEnabled_K256"
		}
		b.Run(name, func(b *testing.B) {
			ReportMissIndexEnabled = enabled
			ReportMissSidecarReads.Store(0)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if reason := cacheMissReason(store, digest, missKey, "an-v1", "ld-v1", false, false); reason != "options_changed" {
					b.Fatalf("unexpected reason %q", reason)
				}
			}
			b.ReportMetric(float64(ReportMissSidecarReads.Load())/float64(b.N), "sidecars/op")
		})
	}
}
