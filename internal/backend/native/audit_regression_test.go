package native

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/loader/arch"

	"github.com/yaklang/reify/schema"
)

// TestAuditAll13ArchParsersSupportContextCancel guards INT-01:
// Every architecture parser registered in yaklang must satisfy
// contextBoundaryDiscoverer and return context.Canceled promptly (< 50 ms).
func TestAuditAll13ArchParsersSupportContextCancel(t *testing.T) {
	parsers := arch.All()
	if len(parsers) < 13 {
		t.Fatalf("expected at least 13 arch parsers, got %d", len(parsers))
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	buf := make([]byte, 64<<10)
	reader, err := core.NewByteReader("mem", bytes.NewReader(buf), int64(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	img := &core.Image{
		Sections: []core.Section{{
			Name:           ".text",
			VirtualAddress: 0x1000,
			FileOffset:     0,
			FileSize:       64 << 10,
			MemorySize:     64 << 10,
			Flags:          0x6,
			Alloc:          true,
		}},
	}
	hints := core.BoundaryHints{
		ExecSections: []core.Region{{Address: 0x1000, Offset: 0, Size: 64 << 10}},
	}
	for _, p := range parsers {
		cd, ok := any(p).(contextBoundaryDiscoverer)
		if !ok {
			t.Errorf("parser %T does not implement contextBoundaryDiscoverer — yaklang version drift?", p)
			continue
		}
		start := time.Now()
		_, err := cd.DiscoverBoundariesWithContext(canceled, reader, hints, img)
		elapsed := time.Since(start)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("parser %T returned err=%v on canceled ctx, want context.Canceled", p, err)
		}
		if elapsed > 50*time.Millisecond {
			t.Errorf("parser %T took %v to cancel (want < 50ms)", p, elapsed)
		}
	}
}

// TestAuditArtifactCacheByteBudgetUpgradeAndIdleTTL guards MEM-08:
// 1. lite=false replaces lite=true in-place without retaining duplicate handles.
// 2. Byte budget eviction triggers on releaseFunc when totalBytes exceeds maxBytes.
// 3. Idle TTL closes idle OS file handles so files can be removed (crucial on Windows).
func TestAuditArtifactCacheByteBudgetUpgradeAndIdleTTL(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	raw, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	binA := filepath.Join(tmpDir, "copyA.bin")
	binB := filepath.Join(tmpDir, "copyB.bin")
	if err := os.WriteFile(binA, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binB, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Lite -> full in-place upgrade and byte budget eviction on release.
	cache := NewArtifactCacheWithOptions(8, 1, 0) // 1-byte budget forces eviction once idle
	defer cache.Close()

	_, relLite, err := cache.acquire(context.Background(), binA, Options{}, true)
	if err != nil {
		t.Fatalf("acquire lite: %v", err)
	}
	_, relFull, err := cache.acquire(context.Background(), binA, Options{}, false)
	if err != nil {
		relLite()
		t.Fatalf("acquire full: %v", err)
	}
	cache.mu.Lock()
	countAfterUpgrade := len(cache.entries)
	cache.mu.Unlock()
	if countAfterUpgrade != 1 {
		t.Fatalf("expected lite->full upgrade to keep 1 entry, got %d", countAfterUpgrade)
	}
	relLite()
	relFull()

	cache.mu.Lock()
	countAfterRelease := len(cache.entries)
	cache.mu.Unlock()
	if countAfterRelease != 0 {
		t.Fatalf("releaseFunc did not evict entry exceeding byte budget: remaining=%d", countAfterRelease)
	}

	// 2. Idle TTL releases open OS file handle so file can be deleted on Windows.
	ttlCache := NewArtifactCacheWithOptions(8, 512<<20, 40*time.Millisecond)
	defer ttlCache.Close()

	_, relB, err := ttlCache.acquire(context.Background(), binB, Options{}, true)
	if err != nil {
		t.Fatalf("acquire binB: %v", err)
	}
	relB()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := os.Remove(binB); err == nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("idle TTL did not release file handle on %s so os.Remove kept failing", binB)
}

// TestAuditTableRejectsOverflowOutOfStrideAndCancel guards MEM-05:
// Overflowing stride*count, huge row count, and out-of-stride field offsets must
// fail cleanly as usage errors with bounded allocation.
func TestAuditTableRejectsOverflowOutOfStrideAndCancel(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	// 1. uint64 multiplication overflow (stride * count).
	rep, err := Table(context.Background(), exe, Options{
		TableAddress: 0x1000,
		TableStride:  1 << 60,
		TableCount:   32,
		TableFields:  []string{"a:u64@0"},
	})
	if err != nil || rep == nil || rep.OK || rep.Error == nil || rep.Error.Code != schema.CodeUsage {
		t.Fatalf("overflow stride*count: rep=%+v err=%v, want usage error", rep, err)
	}

	// 2. Excessively large row count.
	rep, err = Table(context.Background(), exe, Options{
		TableAddress: 0x1000,
		TableStride:  1,
		TableCount:   100_000_000,
		TableFields:  []string{"a:u8@0"},
	})
	if err != nil || rep == nil || rep.OK || rep.Error == nil || rep.Error.Code != schema.CodeUsage {
		t.Fatalf("huge count: rep=%+v err=%v, want usage error", rep, err)
	}

	// 3. Field offset beyond row stride (including uint64 high-bit wraparound).
	rep, err = Table(context.Background(), exe, Options{
		TableAddress: 0x1000,
		TableStride:  16,
		TableCount:   4,
		TableFields:  []string{"bad:u64@0xfffffffffffffff8"},
	})
	if err != nil || rep == nil || rep.OK || rep.Error == nil || rep.Error.Code != schema.CodeUsage {
		t.Fatalf("out-of-stride field: rep=%+v err=%v, want usage error", rep, err)
	}

	runtime.ReadMemStats(&after)
	if delta := after.TotalAlloc - before.TotalAlloc; delta > 16<<20 {
		t.Fatalf("table validation allocated %d bytes (want < 16 MiB)", delta)
	}
}
