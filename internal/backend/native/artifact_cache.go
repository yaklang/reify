package native

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yaklang/yaklang/common/yak/reify"
	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/core/asm2lowir"
)

const (
	defaultArtifactCacheSize     = 8
	defaultArtifactCacheMaxBytes = 512 << 20 // 512 MiB resident weight budget
	defaultArtifactCacheIdleTTL  = 2 * time.Minute
	minArtifactEntryWeight       = 1 << 20 // 1 MiB floor per open file + metadata
)

type artifactCacheContextKey struct{}

type artifactCacheKey struct {
	path         string
	size         int64
	mtimeNano    int64
	digest       string
	format       string
	arch         string
	bits         int
	targetEndian string
	baseAddr     uint64
	hasBaseAddr  bool
	targetMode   string
	lite         bool
	debugFile    string
	debugDigest  string
	debuglink    string
}

type cachedArtifactEntry struct {
	key      artifactCacheKey
	artifact *core.Artifact
	weight   int64
	refs     int
	evicted  bool
	order    uint64
	lastUsed time.Time

	boundMu    sync.Mutex
	boundDone  bool
	boundaries []core.FunctionBoundary
	boundStats core.BoundaryStats
}

// ArtifactCache keeps parsed *core.Artifact handles and their discovered
// function boundaries resident across calls within one scoped session (such as
// an MCP server, a batch run, or a multi-step command like Entry/Disasm).
//
// Callers must always call Close when the session ends so OS file handles are
// released cleanly on all platforms (including Windows temporary directories).
type ArtifactCache struct {
	mu         sync.Mutex
	max        int
	maxBytes   int64
	idleTTL    time.Duration
	totalBytes int64
	clock      uint64
	closed     bool
	idleTimer  *time.Timer
	entries    map[artifactCacheKey]*cachedArtifactEntry
	byPtr      map[*core.Artifact]*cachedArtifactEntry
}

// NewArtifactCache creates a bounded, concurrency-safe in-process artifact cache.
func NewArtifactCache(maxEntries int) *ArtifactCache {
	return NewArtifactCacheWithOptions(maxEntries, defaultArtifactCacheMaxBytes, defaultArtifactCacheIdleTTL)
}

// NewArtifactCacheWithOptions creates an artifact cache with explicit entry
// count, resident byte weight budget, and idle handle TTL.
func NewArtifactCacheWithOptions(maxEntries int, maxBytes int64, idleTTL time.Duration) *ArtifactCache {
	if maxEntries <= 0 {
		maxEntries = defaultArtifactCacheSize
	}
	if maxBytes <= 0 {
		maxBytes = defaultArtifactCacheMaxBytes
	}
	return &ArtifactCache{
		max:      maxEntries,
		maxBytes: maxBytes,
		idleTTL:  idleTTL,
		entries:  make(map[artifactCacheKey]*cachedArtifactEntry, maxEntries),
		byPtr:    make(map[*core.Artifact]*cachedArtifactEntry, maxEntries),
	}
}

// WithArtifactCache attaches cache to ctx so all native backend calls under ctx
// share parsed artifacts and discovered boundaries.
func WithArtifactCache(ctx context.Context, cache *ArtifactCache) context.Context {
	if cache == nil {
		return ctx
	}
	return context.WithValue(ctx, artifactCacheContextKey{}, cache)
}

// EnsureArtifactCache returns a context carrying an ArtifactCache. If ctx
// already carries one, it is reused and the returned closer is a no-op.
func EnsureArtifactCache(ctx context.Context) (context.Context, func()) {
	if artifactCacheFromContext(ctx) != nil {
		return ctx, func() {}
	}
	cache := NewArtifactCache(defaultArtifactCacheSize)
	return WithArtifactCache(ctx, cache), func() { _ = cache.Close() }
}

// DetachArtifactCache hides any parent ArtifactCache from ctx so callers
// operating on an ephemeral snapshot file do not retain open file handles
// beyond the snapshot's lifetime or reuse stale entries keyed by another path.
func DetachArtifactCache(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, artifactCacheContextKey{}, (*ArtifactCache)(nil))
}

func artifactCacheFromContext(ctx context.Context) *ArtifactCache {
	if ctx == nil {
		return nil
	}
	cache, _ := ctx.Value(artifactCacheContextKey{}).(*ArtifactCache)
	return cache
}

func hashArtifactFile(ctx context.Context, path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hasher := sha256.New()
	buf := make([]byte, 256*1024)
	for {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return "", err
			}
		}
		n, readErr := file.Read(buf)
		if n > 0 {
			_, _ = hasher.Write(buf[:n])
		}
		if readErr == io.EOF {
			return hex.EncodeToString(hasher.Sum(nil)), nil
		}
		if readErr != nil {
			return "", readErr
		}
	}
}

// Close releases all cached artifacts whose reference count has reached zero
// and marks any still-active entries to close upon release.
func (c *ArtifactCache) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	c.closed = true
	if c.idleTimer != nil {
		c.idleTimer.Stop()
		c.idleTimer = nil
	}
	toClose := make([]*core.Artifact, 0, len(c.entries))
	for key, entry := range c.entries {
		delete(c.entries, key)
		delete(c.byPtr, entry.artifact)
		c.totalBytes -= entry.weight
		entry.evicted = true
		if entry.refs == 0 && entry.artifact != nil {
			toClose = append(toClose, entry.artifact)
		}
	}
	c.totalBytes = 0
	c.mu.Unlock()
	var firstErr error
	for _, artifact := range toClose {
		if err := artifact.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (c *ArtifactCache) acquire(ctx context.Context, path string, o Options, lite bool) (*core.Artifact, func(), error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return inspectUncached(ctx, path, o, lite)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	canonical := abs
	if resolved, rerr := filepath.EvalSymlinks(abs); rerr == nil && resolved != "" {
		canonical = resolved
	}
	digest, err := hashArtifactFile(ctx, abs)
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return inspectUncached(ctx, path, o, lite)
	}
	debugFile := strings.TrimSpace(o.DebugFile)
	debugDigest := ""
	if debugFile != "" && !strings.EqualFold(debugFile, "auto") {
		if dbgAbs, derr := filepath.Abs(debugFile); derr == nil {
			debugFile = dbgAbs
		}
		if d, derr := hashArtifactFile(ctx, debugFile); derr == nil {
			debugDigest = d
		} else if ctx != nil && ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
	}
	key := artifactCacheKey{
		path:         canonical,
		size:         info.Size(),
		mtimeNano:    info.ModTime().UnixNano(),
		digest:       digest,
		format:       strings.ToLower(strings.TrimSpace(o.Format)),
		arch:         strings.ToLower(strings.TrimSpace(o.Arch)),
		bits:         o.Bits,
		targetEndian: strings.ToLower(strings.TrimSpace(o.TargetEndian)),
		baseAddr:     o.BaseAddr,
		hasBaseAddr:  o.HasBaseAddr,
		targetMode:   strings.ToLower(strings.TrimSpace(o.TargetMode)),
		lite:         lite,
		debugFile:    debugFile,
		debugDigest:  debugDigest,
		debuglink:    strings.TrimSpace(o.Debuglink),
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return inspectUncached(ctx, path, o, lite)
	}
	expired := c.evictExpiredLocked(time.Now())
	if entry, ok := c.entries[key]; ok {
		c.clock++
		entry.order = c.clock
		entry.refs++
		entry.lastUsed = time.Now()
		c.mu.Unlock()
		closeArtifacts(expired)
		return entry.artifact, c.releaseFunc(entry), nil
	}
	// A full (non-lite) artifact satisfies a lite request for the same image.
	if lite {
		fullKey := key
		fullKey.lite = false
		if entry, ok := c.entries[fullKey]; ok {
			c.clock++
			entry.order = c.clock
			entry.refs++
			entry.lastUsed = time.Now()
			c.mu.Unlock()
			closeArtifacts(expired)
			return entry.artifact, c.releaseFunc(entry), nil
		}
	}
	c.mu.Unlock()
	closeArtifacts(expired)

	opts := liftOptions(o)
	if lite {
		opts = liteLiftOptions(o)
	}
	artifact, _, inspectErr := reify.Inspect(ctx, path, opts...)
	if inspectErr != nil {
		return nil, nil, inspectErr
	}
	applyDebugFile(artifact, o)

	weight := estimateArtifactWeight(key.size, artifact)
	now := time.Now()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return artifact, func() { _ = artifact.Close() }, nil
	}
	if existing, ok := c.entries[key]; ok {
		c.clock++
		existing.order = c.clock
		existing.refs++
		existing.lastUsed = now
		c.mu.Unlock()
		_ = artifact.Close()
		return existing.artifact, c.releaseFunc(existing), nil
	}
	var toClose []*core.Artifact
	// Evict any idle entries for the same path whose content digest has changed
	// so replaced or overwritten binaries do not retain stale handles.
	for oldKey, oldEntry := range c.entries {
		if oldKey.path == key.path && oldKey.digest != key.digest && oldEntry.refs == 0 {
			delete(c.entries, oldKey)
			delete(c.byPtr, oldEntry.artifact)
			c.totalBytes -= oldEntry.weight
			oldEntry.evicted = true
			if oldEntry.artifact != nil {
				toClose = append(toClose, oldEntry.artifact)
			}
		}
	}
	// Upgrading from lite to full replaces the same image's lite entry so we
	// never retain duplicate parses and duplicate OS file handles.
	if !lite {
		liteKey := key
		liteKey.lite = true
		if liteEntry, ok := c.entries[liteKey]; ok {
			delete(c.entries, liteKey)
			delete(c.byPtr, liteEntry.artifact)
			c.totalBytes -= liteEntry.weight
			liteEntry.evicted = true
			if liteEntry.refs == 0 && liteEntry.artifact != nil {
				toClose = append(toClose, liteEntry.artifact)
			}
		}
	}
	c.clock++
	entry := &cachedArtifactEntry{
		key:      key,
		artifact: artifact,
		weight:   weight,
		refs:     1,
		order:    c.clock,
		lastUsed: now,
	}
	c.entries[key] = entry
	c.byPtr[artifact] = entry
	c.totalBytes += weight
	toClose = append(toClose, c.evictLocked()...)
	c.mu.Unlock()

	closeArtifacts(toClose)
	return entry.artifact, c.releaseFunc(entry), nil
}

func estimateArtifactWeight(fileSize int64, artifact *core.Artifact) int64 {
	weight := fileSize
	if artifact != nil && artifact.Image != nil {
		weight += int64(len(artifact.Image.Symbols))*160 + int64(len(artifact.Image.Relocations))*48
	}
	if weight < minArtifactEntryWeight {
		weight = minArtifactEntryWeight
	}
	return weight
}

func closeArtifacts(artifacts []*core.Artifact) {
	for _, artifact := range artifacts {
		if artifact != nil {
			_ = artifact.Close()
		}
	}
}

func (c *ArtifactCache) releaseFunc(entry *cachedArtifactEntry) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			var toClose []*core.Artifact
			c.mu.Lock()
			if entry.refs > 0 {
				entry.refs--
			}
			entry.lastUsed = time.Now()
			if entry.refs == 0 && entry.evicted {
				if entry.artifact != nil {
					toClose = append(toClose, entry.artifact)
				}
			} else if !c.closed {
				toClose = append(toClose, c.evictLocked()...)
				c.scheduleIdleSweepLocked()
			}
			c.mu.Unlock()
			closeArtifacts(toClose)
		})
	}
}

func (c *ArtifactCache) scheduleIdleSweepLocked() {
	if c.closed || c.idleTTL <= 0 || c.idleTimer != nil {
		return
	}
	hasIdle := false
	for _, entry := range c.entries {
		if entry.refs == 0 {
			hasIdle = true
			break
		}
	}
	if !hasIdle {
		return
	}
	c.idleTimer = time.AfterFunc(c.idleTTL, c.sweepIdle)
}

func (c *ArtifactCache) sweepIdle() {
	c.mu.Lock()
	c.idleTimer = nil
	if c.closed {
		c.mu.Unlock()
		return
	}
	expired := c.evictExpiredLocked(time.Now())
	// If idle entries remain that are not yet expired, reschedule for the soonest expiry.
	var nextDelay time.Duration
	now := time.Now()
	for _, entry := range c.entries {
		if entry.refs > 0 {
			continue
		}
		rem := c.idleTTL - now.Sub(entry.lastUsed)
		if rem < time.Millisecond {
			rem = time.Millisecond
		}
		if nextDelay == 0 || rem < nextDelay {
			nextDelay = rem
		}
	}
	if nextDelay > 0 && c.idleTimer == nil {
		c.idleTimer = time.AfterFunc(nextDelay, c.sweepIdle)
	}
	c.mu.Unlock()
	closeArtifacts(expired)
}

func (c *ArtifactCache) evictExpiredLocked(now time.Time) []*core.Artifact {
	if c.idleTTL <= 0 {
		return nil
	}
	var toClose []*core.Artifact
	for key, entry := range c.entries {
		if entry.refs > 0 {
			continue
		}
		if !entry.lastUsed.IsZero() && now.Sub(entry.lastUsed) >= c.idleTTL {
			delete(c.entries, key)
			delete(c.byPtr, entry.artifact)
			c.totalBytes -= entry.weight
			entry.evicted = true
			if entry.artifact != nil {
				toClose = append(toClose, entry.artifact)
			}
		}
	}
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
	return toClose
}

func (c *ArtifactCache) evictLocked() []*core.Artifact {
	if len(c.entries) <= c.max && (c.maxBytes <= 0 || c.totalBytes <= c.maxBytes) {
		return nil
	}
	var toClose []*core.Artifact
	for len(c.entries) > c.max || (c.maxBytes > 0 && c.totalBytes > c.maxBytes) {
		var victim *cachedArtifactEntry
		for _, entry := range c.entries {
			if entry.refs > 0 {
				continue
			}
			if victim == nil || entry.order < victim.order {
				victim = entry
			}
		}
		if victim == nil {
			// All entries are currently borrowed; stop evicting until released.
			break
		}
		delete(c.entries, victim.key)
		delete(c.byPtr, victim.artifact)
		c.totalBytes -= victim.weight
		victim.evicted = true
		if victim.artifact != nil {
			toClose = append(toClose, victim.artifact)
		}
	}
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
	return toClose
}

type contextBoundaryDiscoverer interface {
	DiscoverBoundariesWithContext(ctx context.Context, reader *core.ByteReader, hints core.BoundaryHints, image *core.Image) (core.BoundaryResult, error)
}

func discoverBoundariesDirect(ctx context.Context, artifact *core.Artifact) ([]core.FunctionBoundary, core.BoundaryStats, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, core.BoundaryStats{}, err
		}
	}
	if artifact == nil {
		return nil, core.BoundaryStats{}, errors.New("asm2lowir: nil artifact")
	}
	if cd, ok := any(artifact.Parser).(contextBoundaryDiscoverer); ok && artifact.Hints != nil {
		res, err := cd.DiscoverBoundariesWithContext(ctx, artifact.Reader, *artifact.Hints, artifact.Image)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, core.BoundaryStats{}, err
			}
			return asm2lowir.DiscoverContext(ctx, artifact, asm2lowir.WithAll())
		}
		if len(res.Functions) > 0 {
			clipLocalPLTOverlaps(res.Functions)
			for i := range res.Functions {
				res.Functions[i].Confidence = core.ConfidenceForSource(res.Functions[i].Source)
			}
			return res.Functions, res.Stats, nil
		}
	}
	return asm2lowir.DiscoverContext(ctx, artifact, asm2lowir.WithAll())
}

func clipLocalPLTOverlaps(boundaries []core.FunctionBoundary) {
	var starts []uint64
	for _, b := range boundaries {
		if b.Source == core.BoundaryPLT && b.Size > 0 {
			starts = append(starts, b.Address)
		}
	}
	if len(starts) == 0 {
		return
	}
	sort.Slice(starts, func(i, j int) bool { return starts[i] < starts[j] })
	for i := range boundaries {
		b := &boundaries[i]
		if b.Source == core.BoundaryPLT || b.Size == 0 {
			continue
		}
		end := b.Address + b.Size
		pos := sort.Search(len(starts), func(k int) bool { return starts[k] > b.Address })
		if pos < len(starts) && starts[pos] < end {
			b.Size = starts[pos] - b.Address
		}
	}
}

func (c *ArtifactCache) discover(ctx context.Context, artifact *core.Artifact) ([]core.FunctionBoundary, core.BoundaryStats, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, core.BoundaryStats{}, err
		}
	}
	c.mu.Lock()
	entry := c.byPtr[artifact]
	c.mu.Unlock()
	if entry == nil {
		return discoverBoundariesDirect(ctx, artifact)
	}
	entry.boundMu.Lock()
	if !entry.boundDone {
		boundaries, stats, err := discoverBoundariesDirect(ctx, artifact)
		if err != nil {
			entry.boundMu.Unlock()
			return nil, core.BoundaryStats{}, err
		}
		entry.boundaries = boundaries
		entry.boundStats = stats
		entry.boundDone = true
	}
	cloned := make([]core.FunctionBoundary, len(entry.boundaries))
	copy(cloned, entry.boundaries)
	stats := entry.boundStats
	entry.boundMu.Unlock()
	return cloned, stats, nil
}

func inspectUncached(ctx context.Context, path string, o Options, lite bool) (*core.Artifact, func(), error) {
	opts := liftOptions(o)
	if lite {
		opts = liteLiftOptions(o)
	}
	artifact, _, err := reify.Inspect(ctx, path, opts...)
	if err != nil {
		return nil, nil, err
	}
	applyDebugFile(artifact, o)
	return artifact, func() { _ = artifact.Close() }, nil
}

// inspectArtifact returns a loaded artifact (with debug symbols already merged)
// using the scoped ArtifactCache in ctx when available.
func inspectArtifact(ctx context.Context, path string, o Options, lite bool) (*core.Artifact, func(), error) {
	if cache := artifactCacheFromContext(ctx); cache != nil {
		return cache.acquire(ctx, path, o, lite)
	}
	return inspectUncached(ctx, path, o, lite)
}

// discoverBoundaries returns all discovered function boundaries for artifact,
// reusing the cached boundary table when artifact came from ctx's ArtifactCache.
func discoverBoundaries(ctx context.Context, artifact *core.Artifact) ([]core.FunctionBoundary, core.BoundaryStats, error) {
	if cache := artifactCacheFromContext(ctx); cache != nil {
		return cache.discover(ctx, artifact)
	}
	return discoverBoundariesDirect(ctx, artifact)
}
