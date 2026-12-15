package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yaklang/reify/schema"
)

func sha256String(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func sha256Bytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func writeFileFixedTime(t *testing.T, path string, data []byte, stamp time.Time) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func TestCacheSameSizeSameMtimeOverwriteNormalAndRefresh(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	pathA := filepath.Join(root, "a.out")
	pathB := filepath.Join(root, "b.out")
	sibling := filepath.Join(root, "copy.out")
	stamp := time.Unix(1700000000, 0)

	writeFileFixedTime(t, pathA, []byte("AAAA"), stamp)
	writeFileFixedTime(t, pathB, []byte("AAAA"), stamp)
	writeFileFixedTime(t, sibling, []byte("AAAA"), stamp)

	var calls atomic.Int64
	runMarker := func(ctx context.Context, path string, refresh bool) *schema.Report {
		opts := Options{ProjectStore: store, CacheStatus: true, Refresh: refresh, Mode: "source"}
		r := cachedReport(ctx, "lift", path, opts, func(_ context.Context, snap *inputSnapshot) *schema.Report {
			calls.Add(1)
			b, err := snap.ReadAll()
			if err != nil {
				t.Fatalf("snap.ReadAll: %v", err)
			}
			rep := schema.New("lift")
			rep.Input = snap.DisplayInput()
			rep.Source = string(b)
			return rep
		})
		if r == nil || !r.OK || r.Cache == nil {
			t.Fatalf("unexpected report: %+v", r)
		}
		t.Logf("path=%s refresh=%v hit=%v reason=%q digest=%s calls=%d source=%q",
			filepath.Base(path), refresh, r.Cache.Hit, r.Cache.Reason, r.Cache.ProjectID, calls.Load(), r.Source)
		return r
	}

	// Cold fill on pathA: callback runs once.
	r1 := runMarker(context.Background(), pathA, false)
	if r1.Cache.Hit || r1.Source != "AAAA" || r1.Cache.ProjectID != sha256String("AAAA") {
		t.Fatalf("r1 mismatch: %+v", r1)
	}
	if calls.Load() != 1 {
		t.Fatalf("cold fill calls=%d, want 1", calls.Load())
	}

	// Repeated read of unchanged pathA MUST hit without invoking callback.
	r2 := runMarker(context.Background(), pathA, false)
	if !r2.Cache.Hit || r2.Source != "AAAA" || calls.Load() != 1 {
		t.Fatalf("repeat read did not hit: hit=%v source=%q calls=%d", r2.Cache.Hit, r2.Source, calls.Load())
	}

	// Same content at different path (sibling) hits shared report and reflects sibling display path.
	rSib1 := runMarker(context.Background(), sibling, false)
	if !rSib1.Cache.Hit || rSib1.Source != "AAAA" || calls.Load() != 1 {
		t.Fatalf("sibling hit mismatch: hit=%v source=%q calls=%d", rSib1.Cache.Hit, rSib1.Source, calls.Load())
	}
	if rSib1.Input.Path != sibling || rSib1.Input.AbsPath != sibling {
		t.Fatalf("sibling display path leaked: got (%q, %q), want %q", rSib1.Input.Path, rSib1.Input.AbsPath, sibling)
	}

	// Populate locator for pathB too.
	rBInit := runMarker(context.Background(), pathB, false)
	if !rBInit.Cache.Hit || calls.Load() != 1 {
		t.Fatalf("pathB init expected hit, got hit=%v calls=%d", rBInit.Cache.Hit, calls.Load())
	}

	// Overwrite pathA in-place with BBBB (same size, same mtime) -> NORMAL READ must NOT serve AAAA.
	writeFileFixedTime(t, pathA, []byte("BBBB"), stamp)
	rANormal := runMarker(context.Background(), pathA, false)
	if rANormal.Cache.Hit || rANormal.Source != "BBBB" || rANormal.Cache.ProjectID != sha256String("BBBB") {
		t.Fatalf("same-size same-mtime normal read failed: hit=%v source=%q digest=%s",
			rANormal.Cache.Hit, rANormal.Source, rANormal.Cache.ProjectID)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 analyzer calls after BBBB normal read, got %d", calls.Load())
	}

	// Unchanged sibling MUST still return AAAA.
	rSib2 := runMarker(context.Background(), sibling, false)
	if !rSib2.Cache.Hit || rSib2.Source != "AAAA" || rSib2.Cache.ProjectID != sha256String("AAAA") {
		t.Fatalf("sibling polluted after pathA normal read: %+v", rSib2)
	}

	// Overwrite pathB in-place with BBBB (same size, same mtime) -> REFRESH must recompute digest BBBB.
	writeFileFixedTime(t, pathB, []byte("BBBB"), stamp)
	rBRefresh := runMarker(context.Background(), pathB, true)
	if rBRefresh.Cache.Hit || !rBRefresh.Cache.Invalidated || rBRefresh.Cache.Reason != "refresh" ||
		rBRefresh.Source != "BBBB" || rBRefresh.Cache.ProjectID != sha256String("BBBB") {
		t.Fatalf("same-size same-mtime refresh failed: cache=%+v source=%q", rBRefresh.Cache, rBRefresh.Source)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected 3 analyzer calls after refresh, got %d", calls.Load())
	}

	// Unchanged sibling MUST still return AAAA after refresh.
	rSib3 := runMarker(context.Background(), sibling, false)
	if !rSib3.Cache.Hit || rSib3.Source != "AAAA" || rSib3.Cache.ProjectID != sha256String("AAAA") {
		t.Fatalf("sibling polluted after pathB refresh: %+v", rSib3)
	}
}

func TestCacheBarrierReplaceDuringCopyAnalysisAndPublish(t *testing.T) {
	stamp := time.Unix(1700000000, 0)

	t.Run("replace_during_copy", func(t *testing.T) {
		root := t.TempDir()
		store := filepath.Join(root, "store")
		target := filepath.Join(root, "sample.bin")
		writeFileFixedTime(t, target, []byte("AAAA1111"), stamp)

		enterCopy := make(chan struct{})
		mutated := make(chan struct{})
		go func() {
			<-enterCopy
			writeFileFixedTime(t, target, []byte("BBBB2222"), stamp)
			close(mutated)
		}()

		var seenSnapPaths []string
		var attempts atomic.Int32
		hooks := &cacheTestHooks{
			copyChunkSize: 4,
			onCopyChunk: func(attempt, chunk int) {
				if attempt == 0 && chunk == 0 {
					close(enterCopy)
					<-mutated
				}
			},
		}
		ctx := withCacheTestHooks(context.Background(), hooks)
		opts := Options{ProjectStore: store, CacheStatus: true, Mode: "source"}
		rep := cachedReport(ctx, "lift", target, opts, func(_ context.Context, snap *inputSnapshot) *schema.Report {
			attempts.Add(1)
			seenSnapPaths = append(seenSnapPaths, snap.Path)
			b, err := snap.ReadAll()
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			r := schema.New("lift")
			r.Input = snap.DisplayInput()
			r.Source = string(b)
			return r
		})
		if rep == nil || !rep.OK || rep.Cache == nil {
			t.Fatalf("unexpected report: %+v", rep)
		}
		if rep.Source != "BBBB2222" || rep.Cache.ProjectID != sha256String("BBBB2222") {
			t.Fatalf("expected retry result BBBB2222, got source=%q digest=%s", rep.Source, rep.Cache.ProjectID)
		}
		if attempts.Load() != 1 {
			t.Fatalf("expected analyzer to run only on stable retry (1), got %d", attempts.Load())
		}
		for _, sp := range seenSnapPaths {
			if _, err := os.Stat(sp); !os.IsNotExist(err) {
				t.Fatalf("snapshot temp file leaked: %s (err=%v)", sp, err)
			}
		}
	})

	t.Run("replace_during_analysis", func(t *testing.T) {
		root := t.TempDir()
		store := filepath.Join(root, "store")
		target := filepath.Join(root, "sample.bin")
		writeFileFixedTime(t, target, []byte("AAAA1111"), stamp)

		enterAnalysis := make(chan struct{})
		mutated := make(chan struct{})
		go func() {
			<-enterAnalysis
			writeFileFixedTime(t, target, []byte("CCCC3333"), stamp)
			close(mutated)
		}()

		var attempts atomic.Int32
		var snapPaths []string
		hooks := &cacheTestHooks{
			onAfterAnalysis: func(attempt int) {
				if attempt == 0 {
					close(enterAnalysis)
					<-mutated
				}
			},
		}
		ctx := withCacheTestHooks(context.Background(), hooks)
		opts := Options{ProjectStore: store, CacheStatus: true, Mode: "source"}
		rep := cachedReport(ctx, "lift", target, opts, func(_ context.Context, snap *inputSnapshot) *schema.Report {
			attempts.Add(1)
			snapPaths = append(snapPaths, snap.Path)
			b, err := snap.ReadAll()
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			r := schema.New("lift")
			r.Input = snap.DisplayInput()
			r.Source = string(b)
			return r
		})
		if rep == nil || !rep.OK || rep.Cache == nil {
			t.Fatalf("unexpected report: %+v", rep)
		}
		if attempts.Load() != 2 {
			t.Fatalf("expected 2 analysis runs (1 discarded + 1 stable retry), got %d", attempts.Load())
		}
		if rep.Source != "CCCC3333" || rep.Cache.ProjectID != sha256String("CCCC3333") {
			t.Fatalf("got source=%q digest=%s, want CCCC3333", rep.Source, rep.Cache.ProjectID)
		}
		// Ensure AAAA1111 was NEVER published to cache.
		staleDir := filepath.Join(store, "reports", sha256String("AAAA1111"))
		if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
			t.Fatalf("discarded AAAA1111 was published to cache: %s", staleDir)
		}
		for _, sp := range snapPaths {
			if _, err := os.Stat(sp); !os.IsNotExist(err) {
				t.Fatalf("snapshot temp file leaked: %s", sp)
			}
		}
	})

	t.Run("replace_before_publish_repeatedly_skips_cache", func(t *testing.T) {
		root := t.TempDir()
		store := filepath.Join(root, "store")
		target := filepath.Join(root, "sample.bin")
		writeFileFixedTime(t, target, []byte("INIT0000"), stamp)

		stepCh := make(chan int)
		doneCh := make(chan struct{})
		go func() {
			for attempt := range stepCh {
				writeFileFixedTime(t, target, []byte(fmt.Sprintf("MUTA%04d", attempt)), stamp)
				doneCh <- struct{}{}
			}
		}()
		defer close(stepCh)

		hooks := &cacheTestHooks{
			onBeforePublish: func(attempt int) {
				stepCh <- attempt
				<-doneCh
			},
		}
		ctx := withCacheTestHooks(context.Background(), hooks)
		opts := Options{ProjectStore: store, CacheStatus: true, Mode: "source"}
		rep := cachedReport(ctx, "lift", target, opts, func(_ context.Context, snap *inputSnapshot) *schema.Report {
			b, err := snap.ReadAll()
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			r := schema.New("lift")
			r.Input = snap.DisplayInput()
			r.Source = string(b)
			return r
		})
		if rep == nil || !rep.OK || rep.Cache == nil {
			t.Fatalf("unexpected report: %+v", rep)
		}
		if rep.Cache.Hit || rep.Cache.Reason != "input_unstable" || rep.Cache.ReportPath != "" {
			t.Fatalf("expected input_unstable without publish, got cache=%+v", rep.Cache)
		}
		foundDiag := false
		for _, d := range rep.Diagnostics {
			if d.Code == "cache_unstable_input" {
				foundDiag = true
			}
		}
		if !foundDiag {
			t.Fatalf("missing cache_unstable_input diagnostic: %+v", rep.Diagnostics)
		}
		if entries, err := os.ReadDir(filepath.Join(store, "reports")); err == nil && len(entries) > 0 {
			t.Fatalf("persistently unstable input published cache entries: %v", entries)
		}
	})
}

func TestCacheBarrierSymlinkSwitch(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	stamp := time.Unix(1700000000, 0)
	targetA := filepath.Join(root, "target-a.bin")
	targetB := filepath.Join(root, "target-b.bin")
	link := filepath.Join(root, "active.bin")
	writeFileFixedTime(t, targetA, []byte("SYMA1111"), stamp)
	writeFileFixedTime(t, targetB, []byte("SYMB2222"), stamp)

	if err := os.Symlink(targetA, link); err != nil {
		// On Windows without Developer Mode / SeCreateSymbolicLinkPrivilege,
		// file os.Symlink returns ERROR_PRIVILEGE_NOT_HELD, whereas directory
		// junctions (mklink /J) work unprivileged and resolve through
		// filepath.EvalSymlinks just like symlinks.
		t.Logf("file os.Symlink unavailable on %s (%v); exercising directory junction + rename target swap", runtime.GOOS, err)
		dirA := filepath.Join(root, "dirA")
		dirB := filepath.Join(root, "dirB")
		linkDir := filepath.Join(root, "active-dir")
		if err := os.MkdirAll(dirA, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dirB, 0o700); err != nil {
			t.Fatal(err)
		}
		writeFileFixedTime(t, filepath.Join(dirA, "active.bin"), []byte("SYMA1111"), stamp)
		writeFileFixedTime(t, filepath.Join(dirB, "active.bin"), []byte("SYMB2222"), stamp)
		if runtime.GOOS == "windows" {
			if out, jerr := exec.Command("cmd", "/c", "mklink", "/J", linkDir, dirA).CombinedOutput(); jerr == nil {
				juncFile := filepath.Join(linkDir, "active.bin")
				enter := make(chan struct{})
				switched := make(chan struct{})
				go func() {
					<-enter
					_ = os.Remove(linkDir)
					if out2, jerr2 := exec.Command("cmd", "/c", "mklink", "/J", linkDir, dirB).CombinedOutput(); jerr2 != nil {
						t.Errorf("switch junction: %v (%s)", jerr2, string(out2))
					}
					close(switched)
				}()
				ctx := withCacheTestHooks(context.Background(), &cacheTestHooks{
					onBeforePublish: func(attempt int) {
						if attempt == 0 {
							close(enter)
							<-switched
						}
					},
				})
				rep := cachedReport(ctx, "lift", juncFile, Options{ProjectStore: store, CacheStatus: true, Mode: "source"}, func(_ context.Context, snap *inputSnapshot) *schema.Report {
					b, err := snap.ReadAll()
					if err != nil {
						t.Fatalf("ReadAll: %v", err)
					}
					r := schema.New("lift")
					r.Input = snap.DisplayInput()
					r.Source = string(b)
					return r
				})
				_ = os.Remove(linkDir)
				if rep == nil || !rep.OK || rep.Source != "SYMB2222" || rep.Cache.ProjectID != sha256String("SYMB2222") {
					t.Fatalf("junction switch failed: %+v", rep)
				}
				if _, err := os.Stat(filepath.Join(store, "reports", sha256String("SYMA1111"))); !os.IsNotExist(err) {
					t.Fatalf("pre-switch junction target was published to cache")
				}
				t.Logf("junction switch verified: source=%q digest=%s", rep.Source, rep.Cache.ProjectID)
				return
			} else {
				t.Logf("mklink /J unavailable (%v: %s); falling back to atomic rename swap", jerr, strings.TrimSpace(string(out)))
			}
		}
		writeFileFixedTime(t, link, []byte("SYMA1111"), stamp)
		enter := make(chan struct{})
		swapped := make(chan struct{})
		go func() {
			<-enter
			replacement := filepath.Join(root, "swap.bin")
			writeFileFixedTime(t, replacement, []byte("SYMB2222"), stamp)
			if rerr := os.Rename(replacement, link); rerr != nil {
				t.Errorf("rename swap: %v", rerr)
			}
			close(swapped)
		}()
		ctx := withCacheTestHooks(context.Background(), &cacheTestHooks{
			onAfterAnalysis: func(attempt int) {
				if attempt == 0 {
					close(enter)
					<-swapped
				}
			},
		})
		rep := cachedReport(ctx, "lift", link, Options{ProjectStore: store, CacheStatus: true, Mode: "source"}, func(_ context.Context, snap *inputSnapshot) *schema.Report {
			b, err := snap.ReadAll()
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			r := schema.New("lift")
			r.Input = snap.DisplayInput()
			r.Source = string(b)
			return r
		})
		if rep == nil || !rep.OK || rep.Source != "SYMB2222" || rep.Cache.ProjectID != sha256String("SYMB2222") {
			t.Fatalf("rename swap failed: %+v", rep)
		}
		return
	}

	enter := make(chan struct{})
	switched := make(chan struct{})
	go func() {
		<-enter
		_ = os.Remove(link)
		if serr := os.Symlink(targetB, link); serr != nil {
			t.Errorf("switch symlink: %v", serr)
		}
		close(switched)
	}()

	hooks := &cacheTestHooks{
		onBeforePublish: func(attempt int) {
			if attempt == 0 {
				close(enter)
				<-switched
			}
		},
	}
	ctx := withCacheTestHooks(context.Background(), hooks)
	rep := cachedReport(ctx, "lift", link, Options{ProjectStore: store, CacheStatus: true, Mode: "source"}, func(_ context.Context, snap *inputSnapshot) *schema.Report {
		b, err := snap.ReadAll()
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		r := schema.New("lift")
		r.Input = snap.DisplayInput()
		r.Source = string(b)
		return r
	})
	if rep == nil || !rep.OK || rep.Cache == nil {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if rep.Source != "SYMB2222" || rep.Cache.ProjectID != sha256String("SYMB2222") {
		t.Fatalf("symlink switch returned stale result: source=%q digest=%s", rep.Source, rep.Cache.ProjectID)
	}
	if _, err := os.Stat(filepath.Join(store, "reports", sha256String("SYMA1111"))); !os.IsNotExist(err) {
		t.Fatalf("pre-switch symlink target was published to cache")
	}
}

func TestCacheBarrierCancelDuringCopyAndAnalysisCleansTempFiles(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	target := filepath.Join(root, "payload.bin")
	if err := os.WriteFile(target, bytes.Repeat([]byte("Z"), 1024), 0o600); err != nil {
		t.Fatal(err)
	}

	// Cancel mid-copy.
	ctx1, cancel1 := context.WithCancel(context.Background())
	var analyzerCalled atomic.Bool
	hooks1 := &cacheTestHooks{
		copyChunkSize: 64,
		onCopyChunk: func(attempt, chunk int) {
			if attempt == 0 && chunk == 1 {
				cancel1()
			}
		},
	}
	rep1 := cachedReport(withCacheTestHooks(ctx1, hooks1), "lift", target, Options{ProjectStore: store, CacheStatus: true}, func(_ context.Context, _ *inputSnapshot) *schema.Report {
		analyzerCalled.Store(true)
		return schema.New("lift")
	})
	if rep1 == nil || rep1.OK || rep1.Error == nil || rep1.Error.Code != schema.CodeTimeout {
		t.Fatalf("expected timeout report on copy cancel, got %+v", rep1)
	}
	if analyzerCalled.Load() {
		t.Fatal("analyzer ran after mid-copy cancel")
	}

	// Cancel after analysis (before publish).
	ctx2, cancel2 := context.WithCancel(context.Background())
	var leakedSnapPath string
	hooks2 := &cacheTestHooks{
		onBeforePublish: func(attempt int) {
			cancel2()
		},
	}
	rep2 := cachedReport(withCacheTestHooks(ctx2, hooks2), "lift", target, Options{ProjectStore: store, CacheStatus: true}, func(_ context.Context, snap *inputSnapshot) *schema.Report {
		leakedSnapPath = snap.Path
		r := schema.New("lift")
		r.Input = snap.DisplayInput()
		r.Source = "computed"
		return r
	})
	if rep2 == nil || rep2.OK || rep2.Error == nil || rep2.Error.Code != schema.CodeTimeout {
		t.Fatalf("expected timeout report on pre-publish cancel, got %+v", rep2)
	}
	if leakedSnapPath == "" {
		t.Fatal("expected snapshot path to be captured")
	}
	if _, err := os.Stat(leakedSnapPath); !os.IsNotExist(err) {
		t.Fatalf("temp snapshot leaked after cancel: %s", leakedSnapPath)
	}
	if entries, err := os.ReadDir(filepath.Join(store, "reports")); err == nil && len(entries) > 0 {
		t.Fatalf("canceled requests wrote to cache store: %v", entries)
	}
}

func TestCacheSidecarWriteFailureAndOldSchemaPollution(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	target := filepath.Join(root, "target.bin")
	stamp := time.Unix(1700000000, 0)
	writeFileFixedTime(t, target, []byte("GOOD-PAYLOAD"), stamp)

	// 1. Inject sidecar write failure on cold publish: must record diagnostic and NOT leave a hit-able entry.
	failHooks := &cacheTestHooks{
		onWriteSidecar: func(_ string) error {
			return errors.New("injected sidecar I/O failure")
		},
	}
	opts := Options{ProjectStore: store, CacheStatus: true, Mode: "source"}
	var calls atomic.Int32
	run := func(ctx context.Context, o Options) *schema.Report {
		return cachedReport(ctx, "lift", target, o, func(_ context.Context, snap *inputSnapshot) *schema.Report {
			calls.Add(1)
			b, err := snap.ReadAll()
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			r := schema.New("lift")
			r.Input = snap.DisplayInput()
			r.Source = string(b)
			return r
		})
	}
	rFail := run(withCacheTestHooks(context.Background(), failHooks), opts)
	if rFail == nil || !rFail.OK || rFail.Cache == nil || rFail.Cache.Hit {
		t.Fatalf("sidecar fail report unexpected: %+v", rFail)
	}
	foundMetaDiag := false
	for _, d := range rFail.Diagnostics {
		if d.Code == "cache_meta" && strings.Contains(d.Message, "injected sidecar I/O failure") {
			foundMetaDiag = true
		}
	}
	if !foundMetaDiag {
		t.Fatalf("expected cache_meta diagnostic on sidecar write failure, got %+v", rFail.Diagnostics)
	}
	if rFail.Cache.ReportPath != "" {
		t.Fatalf("failed publish should not claim ReportPath=%q", rFail.Cache.ReportPath)
	}

	// Next normal read must miss cleanly and publish properly.
	rGood := run(context.Background(), opts)
	if rGood == nil || !rGood.OK || rGood.Cache == nil || rGood.Cache.Hit {
		t.Fatalf("expected miss after failed sidecar publish, got %+v", rGood)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls=%d, want 2", calls.Load())
	}
	rHit := run(context.Background(), opts)
	if !rHit.Cache.Hit || calls.Load() != 2 {
		t.Fatalf("expected hit after healthy publish, hit=%v calls=%d", rHit.Cache.Hit, calls.Load())
	}

	// 2. Inject sidecar write failure during refresh of a warm entry: existing valid entry remains intact!
	rRefreshFail := run(withCacheTestHooks(context.Background(), failHooks), Options{ProjectStore: store, CacheStatus: true, Refresh: true, Mode: "source"})
	if rRefreshFail == nil || !rRefreshFail.OK || rRefreshFail.Cache.Hit {
		t.Fatalf("unexpected refresh failure report: %+v", rRefreshFail)
	}
	rStillHit := run(context.Background(), opts)
	if !rStillHit.Cache.Hit || rStillHit.Source != "GOOD-PAYLOAD" {
		t.Fatalf("failed refresh sidecar corrupted existing entry: hit=%v source=%q", rStillHit.Cache.Hit, rStillHit.Source)
	}

	// 3. Old v1 locator directory & old v1 sidecar pollution must be isolated without deleting old user dirs.
	oldIndexDir := filepath.Join(store, "reports", "index")
	if err := os.MkdirAll(oldIndexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldLocatorFile := filepath.Join(oldIndexDir, "legacy-poison.json")
	poisonLocator := fmt.Sprintf(`{"path":%q,"size":12,"mod_time":%d,"digest":%q}`, target, stamp.UnixNano(), sha256String("POISON"))
	if err := os.WriteFile(oldLocatorFile, []byte(poisonLocator), 0o600); err != nil {
		t.Fatal(err)
	}

	// Corrupt current sidecar into an old v1 schema sidecar -> MUST miss with versions_changed!
	metaPath := reportMetaPath(rGood.Cache.ReportPath)
	oldV1Meta := fmt.Sprintf(`{"schema":"reify-report-meta-v1","key":%q,"command":"lift","analyzer_version":%q,"loader_version":%q}`,
		rGood.Cache.Key, AnalyzerVersion(), LoaderVersion())
	if err := os.WriteFile(metaPath, []byte(oldV1Meta), 0o600); err != nil {
		t.Fatal(err)
	}
	rOldMeta := run(context.Background(), opts)
	if rOldMeta.Cache.Hit || rOldMeta.Cache.Reason != "versions_changed" {
		t.Fatalf("old v1 sidecar must miss with versions_changed, got hit=%v reason=%q", rOldMeta.Cache.Hit, rOldMeta.Cache.Reason)
	}
	// Old user directory must NOT be deleted.
	if _, err := os.Stat(oldLocatorFile); err != nil {
		t.Fatalf("legacy user index directory/file was deleted: %v", err)
	}

	// 4. Truncated report JSON must miss cleanly (corrupted_cache).
	if err := os.WriteFile(rOldMeta.Cache.ReportPath, []byte(`{"schema_version":1`), 0o600); err != nil {
		t.Fatal(err)
	}
	rTrunc := run(context.Background(), opts)
	if rTrunc.Cache.Hit || rTrunc.Cache.Reason != "corrupted_cache" {
		t.Fatalf("truncated report must miss with corrupted_cache, got hit=%v reason=%q", rTrunc.Cache.Hit, rTrunc.Cache.Reason)
	}

	// 5. Incomplete SourceMap (Available=true but empty Lines) must miss when SourceMap=true.
	smOpts := Options{ProjectStore: store, CacheStatus: true, SourceMap: true, Mode: "source"}
	_ = cachedReport(context.Background(), "lift", target, Options{ProjectStore: store, CacheStatus: true, Mode: "source", Refresh: true}, func(_ context.Context, snap *inputSnapshot) *schema.Report {
		r := schema.New("lift")
		r.Input = snap.DisplayInput()
		r.Source = "GOOD-PAYLOAD"
		r.SourceMap = &schema.SourceMapInfo{Available: true, Lines: []schema.SourceMapLine{}}
		return r
	})
	var smRebuilt atomic.Bool
	rSM := cachedReport(context.Background(), "lift", target, smOpts, func(_ context.Context, snap *inputSnapshot) *schema.Report {
		smRebuilt.Store(true)
		r := schema.New("lift")
		r.Input = snap.DisplayInput()
		r.Source = "GOOD-PAYLOAD"
		r.SourceMap = &schema.SourceMapInfo{
			Available: true,
			Function:  &schema.SourceMapSymbol{Name: "main", Address: 0x401000},
			Lines: []schema.SourceMapLine{{
				Line: 1, Text: "return 0;",
				Instructions: []schema.SourceInstruction{{Address: 0x401000, Size: 1, Bytes: "c3"}},
			}},
		}
		return r
	})
	if rSM.Cache.Hit || !smRebuilt.Load() {
		t.Fatalf("incomplete sourcemap was served as hit: hit=%v rebuilt=%v", rSM.Cache.Hit, smRebuilt.Load())
	}
}

func TestCacheNoTempPathLeakInReportAndSourceMap(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	target := filepath.Join(root, "sample.bin")
	if err := os.WriteFile(target, []byte("TEMP-LEAK-CHECK"), 0o600); err != nil {
		t.Fatal(err)
	}

	var observedSnapPath string
	opts := Options{ProjectStore: store, CacheStatus: true, SourceMap: true, Mode: "source"}
	rep := cachedReport(context.Background(), "lift", target, opts, func(_ context.Context, snap *inputSnapshot) *schema.Report {
		observedSnapPath = snap.Path
		r := schema.New("lift")
		r.Input = schema.Input{Path: snap.Path, AbsPath: snap.Path, Size: snap.Size}
		r.Source = "// from " + snap.Path
		r.AddDiagnostic("info", "test_note", "opened "+snap.Path)
		r.SourceMap = &schema.SourceMapInfo{
			Available: true,
			Function:  &schema.SourceMapSymbol{Name: "fn:" + snap.Path, Address: 0x401000},
			Lines: []schema.SourceMapLine{{
				Line: 1, Text: "// " + snap.Path,
				Instructions: []schema.SourceInstruction{{Address: 0x401000, Size: 1, Bytes: "c3"}},
			}},
		}
		return r
	})
	if rep == nil || !rep.OK {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if observedSnapPath == "" || observedSnapPath == target {
		t.Fatalf("expected isolated temp snapshot path, got %q", observedSnapPath)
	}
	snapDir := filepath.Dir(observedSnapPath)
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), snapDir) || strings.Contains(string(raw), filepath.ToSlash(snapDir)) || strings.Contains(string(raw), "reify-snap-") {
		t.Fatalf("temp snapshot path leaked into report JSON: %s", string(raw))
	}
	if rep.Input.Path != target {
		t.Fatalf("report.Input.Path=%q, want %q", rep.Input.Path, target)
	}
	if _, err := os.Stat(observedSnapPath); !os.IsNotExist(err) {
		t.Fatalf("temp snapshot still exists after return: %s", observedSnapPath)
	}
}

func TestCacheConcurrent100ReadAnd100Refresh(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	target := filepath.Join(root, "concurrent.bin")
	payload := []byte("CONCURRENT-PAYLOAD-V2")
	wantDigest := sha256Bytes(payload)
	if err := os.WriteFile(target, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	analyzerVer := AnalyzerVersion()
	loaderVer := LoaderVersion()
	runOnce := func(refresh bool) *schema.Report {
		opts := Options{ProjectStore: store, CacheStatus: true, Refresh: refresh, Mode: "source"}
		return cachedReport(context.Background(), "lift", target, opts, func(_ context.Context, snap *inputSnapshot) *schema.Report {
			b, err := snap.ReadAll()
			if err != nil {
				t.Errorf("ReadAll: %v", err)
				return fail(schema.New("lift"), schema.CodeBackendFailed, err)
			}
			r := schema.New("lift")
			r.Input = snap.DisplayInput()
			r.Source = string(b)
			return r
		})
	}

	// Prime cache once.
	prime := runOnce(false)
	if prime == nil || !prime.OK || prime.Cache == nil || prime.Cache.ProjectID != wantDigest {
		t.Fatalf("prime failed: %+v", prime)
	}

	const nReaders = 100
	const nRefreshers = 100
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan string, nReaders+nRefreshers)

	checkReport := func(role string, idx int, rep *schema.Report) {
		if rep == nil || !rep.OK || rep.Error != nil || rep.Cache == nil {
			errs <- fmt.Sprintf("%s[%d]: bad report %+v", role, idx, rep)
			return
		}
		if rep.Source != string(payload) {
			errs <- fmt.Sprintf("%s[%d]: source=%q want %q", role, idx, rep.Source, string(payload))
			return
		}
		if rep.Cache.ProjectID != wantDigest {
			errs <- fmt.Sprintf("%s[%d]: digest=%q want %q", role, idx, rep.Cache.ProjectID, wantDigest)
			return
		}
		if rep.Cache.AnalyzerVersion != analyzerVer || rep.Cache.LoaderVersion != loaderVer {
			errs <- fmt.Sprintf("%s[%d]: versions=(%q,%q) want (%q,%q)",
				role, idx, rep.Cache.AnalyzerVersion, rep.Cache.LoaderVersion, analyzerVer, loaderVer)
			return
		}
		if rep.Input.Path != target {
			errs <- fmt.Sprintf("%s[%d]: input.path=%q want %q", role, idx, rep.Input.Path, target)
			return
		}
	}

	for i := 0; i < nReaders; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			checkReport("read", idx, runOnce(false))
		}(i)
	}
	for i := 0; i < nRefreshers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			checkReport("refresh", idx, runOnce(true))
		}(i)
	}

	close(start)
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
}

// buildSyntheticAMD64ELF builds a minimal, valid, self-contained ELF64 x86-64
// executable containing one symbol `answer` at 0x401000:
//
//	push rbp
//	mov  rbp, rsp
//	mov  eax, edi
//	add  eax, imm32
//	pop  rbp
//	ret
//
// Two binaries built with different imm32 values have identical file size.
func buildSyntheticAMD64ELF(imm uint32) []byte {
	code := make([]byte, 12)
	code[0] = 0x55 // push rbp
	code[1] = 0x48 // mov rbp, rsp
	code[2] = 0x89
	code[3] = 0xe5
	code[4] = 0x89 // mov eax, edi
	code[5] = 0xf8
	code[6] = 0x05 // add eax, imm32
	binary.LittleEndian.PutUint32(code[7:11], imm)
	code[11] = 0x5d           // pop rbp
	code = append(code, 0xc3) // ret (total 13 bytes)

	const (
		textVAddr  = 0x401000
		textOffset = 0x1000
	)
	strtab := []byte("\x00answer\x00")
	shstrtab := []byte("\x00.text\x00.symtab\x00.strtab\x00.shstrtab\x00")

	// Build .symtab: null entry + answer (STB_GLOBAL|STT_FUNC)
	symtab := make([]byte, 48)
	// Entry 1 at offset 24:
	binary.LittleEndian.PutUint32(symtab[24:28], 1)                 // st_name ("answer")
	symtab[28] = (1 << 4) | 2                                       // STB_GLOBAL | STT_FUNC
	symtab[29] = 0                                                  // st_other
	binary.LittleEndian.PutUint16(symtab[30:32], 1)                 // st_shndx (.text)
	binary.LittleEndian.PutUint64(symtab[32:40], textVAddr)         // st_value
	binary.LittleEndian.PutUint64(symtab[40:48], uint64(len(code))) // st_size

	symtabOff := uint64(textOffset + ((len(code) + 15) &^ 15))
	strtabOff := symtabOff + uint64(len(symtab))
	shstrtabOff := strtabOff + uint64(len(strtab))
	shoff := (shstrtabOff + uint64(len(shstrtab)) + 7) &^ 7
	totalSize := shoff + 5*64

	buf := make([]byte, totalSize)
	// ELF64 Header (64 bytes)
	copy(buf[0:4], "\x7fELF")
	buf[4] = 2                                    // ELFCLASS64
	buf[5] = 1                                    // ELFDATA2LSB
	buf[6] = 1                                    // EV_CURRENT
	binary.LittleEndian.PutUint16(buf[16:18], 2)  // ET_EXEC
	binary.LittleEndian.PutUint16(buf[18:20], 62) // EM_X86_64
	binary.LittleEndian.PutUint32(buf[20:24], 1)  // EV_CURRENT
	binary.LittleEndian.PutUint64(buf[24:32], textVAddr)
	binary.LittleEndian.PutUint64(buf[32:40], 64)    // e_phoff
	binary.LittleEndian.PutUint64(buf[40:48], shoff) // e_shoff
	binary.LittleEndian.PutUint16(buf[52:54], 64)    // e_ehsize
	binary.LittleEndian.PutUint16(buf[54:56], 56)    // e_phentsize
	binary.LittleEndian.PutUint16(buf[56:58], 1)     // e_phnum
	binary.LittleEndian.PutUint16(buf[58:60], 64)    // e_shentsize
	binary.LittleEndian.PutUint16(buf[60:62], 5)     // e_shnum
	binary.LittleEndian.PutUint16(buf[62:64], 4)     // e_shstrndx

	// Program Header 0: PT_LOAD (PF_R | PF_X)
	ph := buf[64 : 64+56]
	binary.LittleEndian.PutUint32(ph[0:4], 1) // PT_LOAD
	binary.LittleEndian.PutUint32(ph[4:8], 5) // PF_R | PF_X
	binary.LittleEndian.PutUint64(ph[8:16], 0)
	binary.LittleEndian.PutUint64(ph[16:24], 0x400000)
	binary.LittleEndian.PutUint64(ph[24:32], 0x400000)
	binary.LittleEndian.PutUint64(ph[32:40], uint64(textOffset+len(code)))
	binary.LittleEndian.PutUint64(ph[40:48], uint64(textOffset+len(code)))
	binary.LittleEndian.PutUint64(ph[48:56], 0x1000)

	// Sections payload
	copy(buf[textOffset:], code)
	copy(buf[symtabOff:], symtab)
	copy(buf[strtabOff:], strtab)
	copy(buf[shstrtabOff:], shstrtab)

	writeShdr := func(idx int, nameOff, typ uint32, flags, addr, off, size uint64, link, info uint32, align, entsize uint64) {
		sh := buf[shoff+uint64(idx)*64 : shoff+uint64(idx+1)*64]
		binary.LittleEndian.PutUint32(sh[0:4], nameOff)
		binary.LittleEndian.PutUint32(sh[4:8], typ)
		binary.LittleEndian.PutUint64(sh[8:16], flags)
		binary.LittleEndian.PutUint64(sh[16:24], addr)
		binary.LittleEndian.PutUint64(sh[24:32], off)
		binary.LittleEndian.PutUint64(sh[32:40], size)
		binary.LittleEndian.PutUint32(sh[40:44], link)
		binary.LittleEndian.PutUint32(sh[44:48], info)
		binary.LittleEndian.PutUint64(sh[48:56], align)
		binary.LittleEndian.PutUint64(sh[56:64], entsize)
	}
	// shstrtab offsets:
	// 0: "", 1: ".text", 7: ".symtab", 15: ".strtab", 23: ".shstrtab"
	writeShdr(1, 1, 1, 0x6, textVAddr, textOffset, uint64(len(code)), 0, 0, 16, 0) // .text (SHT_PROGBITS, SHF_ALLOC|SHF_EXECINSTR)
	writeShdr(2, 7, 2, 0, 0, symtabOff, uint64(len(symtab)), 3, 1, 8, 24)          // .symtab (SHT_SYMTAB, link=.strtab, info=1)
	writeShdr(3, 15, 3, 0, 0, strtabOff, uint64(len(strtab)), 0, 0, 1, 0)          // .strtab (SHT_STRTAB)
	writeShdr(4, 23, 3, 0, 0, shstrtabOff, uint64(len(shstrtab)), 0, 0, 1, 0)      // .shstrtab (SHT_STRTAB)
	return buf
}

func assertLiftSemanticParity(t *testing.T, label string, cachedRep, noCacheRep *schema.Report) {
	t.Helper()
	if cachedRep == nil || !cachedRep.OK || noCacheRep == nil || !noCacheRep.OK {
		t.Fatalf("%s: non-OK report: cached=%+v nocache=%+v", label, cachedRep, noCacheRep)
	}
	if cachedRep.Format != noCacheRep.Format || cachedRep.Arch != noCacheRep.Arch || cachedRep.Bits != noCacheRep.Bits {
		t.Fatalf("%s: target metadata mismatch: (%s,%s,%d) vs (%s,%s,%d)",
			label, cachedRep.Format, cachedRep.Arch, cachedRep.Bits, noCacheRep.Format, noCacheRep.Arch, noCacheRep.Bits)
	}
	if cachedRep.Source != noCacheRep.Source {
		t.Fatalf("%s: Source mismatch:\n--- cached ---\n%s\n--- nocache ---\n%s", label, cachedRep.Source, noCacheRep.Source)
	}
	if cachedRep.SSAIR != noCacheRep.SSAIR {
		t.Fatalf("%s: SSAIR mismatch:\n--- cached ---\n%s\n--- nocache ---\n%s", label, cachedRep.SSAIR, noCacheRep.SSAIR)
	}
	if cachedRep.Input.Path != noCacheRep.Input.Path || cachedRep.Input.AbsPath != noCacheRep.Input.AbsPath || cachedRep.Input.Size != noCacheRep.Input.Size {
		t.Fatalf("%s: Input mismatch: cached=%+v nocache=%+v", label, cachedRep.Input, noCacheRep.Input)
	}
	smCached, _ := json.Marshal(cachedRep.SourceMap)
	smNoCache, _ := json.Marshal(noCacheRep.SourceMap)
	if !bytes.Equal(smCached, smNoCache) {
		t.Fatalf("%s: SourceMap mismatch:\n  cached=%s\n  nocache=%s", label, smCached, smNoCache)
	}
	if cachedRep.Stats.ElapsedMS != 0 || cachedRep.Stats.LiftMS != 0 || cachedRep.Stats.RecoverMS != 0 {
		t.Fatalf("%s: deterministic timings non-zero: %+v", label, cachedRep.Stats)
	}
	raw, _ := json.Marshal(cachedRep)
	if strings.Contains(string(raw), "reify-snap-") {
		t.Fatalf("%s: temp snapshot path leaked into Lift report", label)
	}
}

func containsImmediate(text string, imm uint32) bool {
	return strings.Contains(strings.ToLower(text), fmt.Sprintf("0x%x", imm)) ||
		strings.Contains(text, fmt.Sprintf("%d", imm))
}

func TestCacheRealNativeLiftSameSizeImmediateParity(t *testing.T) {
	const immA = uint32(0x11223344)
	const immB = uint32(0x55667788)

	elfA := buildSyntheticAMD64ELF(immA)
	elfB := buildSyntheticAMD64ELF(immB)
	if len(elfA) != len(elfB) {
		t.Fatalf("native fixtures must have identical size: %d vs %d", len(elfA), len(elfB))
	}
	if bytes.Equal(elfA, elfB) {
		t.Fatal("native fixtures must differ")
	}

	root := t.TempDir()
	store := filepath.Join(root, "store")
	target := filepath.Join(root, "prog.elf")
	sibling := filepath.Join(root, "prog-copy.elf")
	stamp := time.Unix(1700000000, 0)

	writeFileFixedTime(t, target, elfA, stamp)
	writeFileFixedTime(t, sibling, elfA, stamp)

	// Share one in-process ArtifactCache across both cached and NoCache calls.
	ctx, release := WithArtifactCache(context.Background())
	defer release()

	baseOpts := Options{
		ProjectStore:  store,
		Func:          "answer",
		Mode:          "source",
		SourceMap:     true,
		Deterministic: true,
		CacheStatus:   true,
	}
	noCacheOpts := baseOpts
	noCacheOpts.NoCache = true

	// 1. Fixture A: cold Lift vs NoCache.
	rA1 := Lift(ctx, target, baseOpts)
	rANoCache := Lift(ctx, target, noCacheOpts)
	assertLiftSemanticParity(t, "fixtureA/cold", rA1, rANoCache)
	if rA1.Cache == nil || rA1.Cache.Hit || rA1.Cache.ProjectID != sha256Bytes(elfA) {
		t.Fatalf("fixtureA cold cache info unexpected: %+v", rA1.Cache)
	}
	if !containsImmediate(rA1.Source, immA) {
		t.Fatalf("fixtureA source missing immediate 0x%x:\n%s", immA, rA1.Source)
	}
	if rA1.SourceMap == nil || !rA1.SourceMap.Available || len(rA1.SourceMap.Lines) == 0 {
		t.Fatalf("fixtureA missing sourcemap: %+v", rA1.SourceMap)
	}

	// 2. Fixture A: warm hit vs NoCache.
	rA2 := Lift(ctx, target, baseOpts)
	if rA2.Cache == nil || !rA2.Cache.Hit {
		t.Fatalf("fixtureA second call expected cache hit: %+v", rA2.Cache)
	}
	assertLiftSemanticParity(t, "fixtureA/hit", rA2, rANoCache)

	// Warm sibling copy of Fixture A.
	rSibA := Lift(ctx, sibling, baseOpts)
	if rSibA.Cache == nil || !rSibA.Cache.Hit || rSibA.Input.Path != sibling {
		t.Fatalf("sibling A expected hit with sibling path: cache=%+v input=%+v", rSibA.Cache, rSibA.Input)
	}

	// 3. Overwrite target IN-PLACE with same-size same-mtime Fixture B.
	writeFileFixedTime(t, target, elfB, stamp)

	// Both normal cached Lift and NoCache (under shared ArtifactCache!) must observe immB.
	rBNormal := Lift(ctx, target, baseOpts)
	rBNoCache := Lift(ctx, target, noCacheOpts)
	assertLiftSemanticParity(t, "fixtureB/normal", rBNormal, rBNoCache)
	if rBNormal.Cache == nil || rBNormal.Cache.Hit || rBNormal.Cache.ProjectID != sha256Bytes(elfB) {
		t.Fatalf("fixtureB normal read cache info unexpected: %+v", rBNormal.Cache)
	}
	if !containsImmediate(rBNormal.Source, immB) || containsImmediate(rBNormal.Source, immA) {
		t.Fatalf("fixtureB normal read returned wrong immediate:\n%s", rBNormal.Source)
	}
	if !containsImmediate(rBNoCache.Source, immB) || containsImmediate(rBNoCache.Source, immA) {
		t.Fatalf("fixtureB NoCache under shared ArtifactCache returned stale immediate:\n%s", rBNoCache.Source)
	}

	// 4. Refresh on Fixture B must also match NoCache and keep digest B.
	refreshOpts := baseOpts
	refreshOpts.Refresh = true
	rBRefresh := Lift(ctx, target, refreshOpts)
	assertLiftSemanticParity(t, "fixtureB/refresh", rBRefresh, rBNoCache)
	if rBRefresh.Cache == nil || rBRefresh.Cache.Hit || !rBRefresh.Cache.Invalidated || rBRefresh.Cache.ProjectID != sha256Bytes(elfB) {
		t.Fatalf("fixtureB refresh cache info unexpected: %+v", rBRefresh.Cache)
	}

	// 5. Unchanged sibling must still return Fixture A's immediate!
	rSibAfter := Lift(ctx, sibling, baseOpts)
	if rSibAfter.Cache == nil || !rSibAfter.Cache.Hit || rSibAfter.Cache.ProjectID != sha256Bytes(elfA) {
		t.Fatalf("sibling A corrupted after target B overwrite/refresh: %+v", rSibAfter.Cache)
	}
	if !containsImmediate(rSibAfter.Source, immA) || containsImmediate(rSibAfter.Source, immB) {
		t.Fatalf("sibling A source polluted with B:\n%s", rSibAfter.Source)
	}
	t.Logf("native parity verified: size=%d digestA=%s digestB=%s sourceMapLinesA=%d sourceMapLinesB=%d",
		len(elfA), sha256Bytes(elfA), sha256Bytes(elfB), len(rA1.SourceMap.Lines), len(rBNormal.SourceMap.Lines))
}

func TestCacheProjectInventoryAndMissReasons(t *testing.T) {
	elfA := buildSyntheticAMD64ELF(0x11223344)
	root := t.TempDir()
	store := filepath.Join(root, "store")
	target := filepath.Join(root, "prog.elf")
	if err := os.WriteFile(target, elfA, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	base := Options{ProjectStore: store, CacheStatus: true, Deterministic: true}

	// Cold miss -> no_cache
	r1 := Functions(ctx, target, base)
	if !r1.OK || r1.Cache == nil || r1.Cache.Hit || r1.Cache.Reason != "no_cache" {
		t.Fatalf("cold miss unexpected: %+v", r1.Cache)
	}
	// Repeat -> hit
	r2 := Functions(ctx, target, base)
	if !r2.OK || r2.Cache == nil || !r2.Cache.Hit || r2.Cache.Reason != "" {
		t.Fatalf("repeat hit unexpected: %+v", r2.Cache)
	}
	// Options changed -> options_changed
	optDiff := base
	optDiff.FunctionLimit = 1
	r3 := Functions(ctx, target, optDiff)
	if !r3.OK || r3.Cache == nil || r3.Cache.Hit || r3.Cache.Reason != "options_changed" {
		t.Fatalf("options miss unexpected: %+v", r3.Cache)
	}
	// Remove sidecar -> legacy in inventory & versions_changed miss
	metaPath := reportMetaPath(r1.Cache.ReportPath)
	if err := os.Remove(metaPath); err != nil {
		t.Fatal(err)
	}
	list := ProjectList(ctx, Options{ProjectStore: store, Deterministic: true})
	if !list.OK || len(list.Projects) != 1 {
		t.Fatalf("ProjectList unexpected: ok=%v projects=%+v", list.OK, list.Projects)
	}
	if list.Projects[0]["reason"] != "legacy" {
		t.Fatalf("expected legacy inventory row after removing sidecar: %+v", list.Projects[0])
	}
	r4 := Functions(ctx, target, base)
	if !r4.OK || r4.Cache == nil || r4.Cache.Hit || r4.Cache.Reason != "versions_changed" {
		t.Fatalf("missing sidecar miss unexpected: %+v", r4.Cache)
	}
	// ProjectStats & ProjectGC
	stats := ProjectStats(ctx, Options{ProjectStore: store, Deterministic: true})
	if !stats.OK || stats.Project["binary_count"] != 1 {
		t.Fatalf("ProjectStats unexpected: %+v", stats.Project)
	}
	gc := ProjectGC(ctx, Options{ProjectStore: store, ProjectMaxSize: "1B", ProjectDryRun: false, Deterministic: true})
	if !gc.OK {
		t.Fatalf("ProjectGC failed: %+v", gc.Error)
	}
	afterList := ProjectList(ctx, Options{ProjectStore: store, Deterministic: true})
	if !afterList.OK || len(afterList.Projects) != 0 {
		t.Fatalf("ProjectGC left projects: %+v", afterList.Projects)
	}
	// NoCache must not recreate store entries.
	noCache := base
	noCache.NoCache = true
	r5 := Functions(ctx, target, noCache)
	if !r5.OK || r5.Cache == nil || r5.Cache.Hit || r5.Cache.Reason != "cache_disabled" {
		t.Fatalf("NoCache unexpected: %+v", r5.Cache)
	}
	t.Logf("inventory & miss reasons verified: cold=no_cache, diff_opt=options_changed, missing_meta=versions_changed, nocache=cache_disabled")
}
