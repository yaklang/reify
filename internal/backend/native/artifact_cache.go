package native

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/yaklang/yaklang/common/yak/reify"
	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/core/asm2lowir"
)

const defaultArtifactCacheSize = 8

type artifactCacheContextKey struct{}

type artifactCacheKey struct {
	path      string
	size      int64
	mtimeNano int64
	format    string
	lite      bool
	debugFile string
	debuglink string
}

type cachedArtifactEntry struct {
	key      artifactCacheKey
	artifact *core.Artifact
	refs     int
	evicted  bool
	order    uint64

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
	mu      sync.Mutex
	max     int
	clock   uint64
	closed  bool
	entries map[artifactCacheKey]*cachedArtifactEntry
	byPtr   map[*core.Artifact]*cachedArtifactEntry
}

// NewArtifactCache creates a bounded, concurrency-safe in-process artifact cache.
func NewArtifactCache(maxEntries int) *ArtifactCache {
	if maxEntries <= 0 {
		maxEntries = defaultArtifactCacheSize
	}
	return &ArtifactCache{
		max:     maxEntries,
		entries: make(map[artifactCacheKey]*cachedArtifactEntry, maxEntries),
		byPtr:   make(map[*core.Artifact]*cachedArtifactEntry, maxEntries),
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

func artifactCacheFromContext(ctx context.Context) *ArtifactCache {
	if ctx == nil {
		return nil
	}
	cache, _ := ctx.Value(artifactCacheContextKey{}).(*ArtifactCache)
	return cache
}

// Close releases all cached artifacts whose reference count has reached zero
// and marks any still-active entries to close upon release.
func (c *ArtifactCache) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	c.closed = true
	toClose := make([]*core.Artifact, 0, len(c.entries))
	for key, entry := range c.entries {
		delete(c.entries, key)
		delete(c.byPtr, entry.artifact)
		entry.evicted = true
		if entry.refs == 0 && entry.artifact != nil {
			toClose = append(toClose, entry.artifact)
		}
	}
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
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return inspectUncached(ctx, path, o, lite)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	key := artifactCacheKey{
		path:      abs,
		size:      info.Size(),
		mtimeNano: info.ModTime().UnixNano(),
		format:    strings.ToLower(strings.TrimSpace(o.Format)),
		lite:      lite,
		debugFile: strings.TrimSpace(o.DebugFile),
		debuglink: strings.TrimSpace(o.Debuglink),
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return inspectUncached(ctx, path, o, lite)
	}
	if entry, ok := c.entries[key]; ok {
		c.clock++
		entry.order = c.clock
		entry.refs++
		c.mu.Unlock()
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
			c.mu.Unlock()
			return entry.artifact, c.releaseFunc(entry), nil
		}
	}
	c.mu.Unlock()

	opts := liftOptions(o)
	if lite {
		opts = liteLiftOptions(o)
	}
	artifact, _, inspectErr := reify.Inspect(ctx, path, opts...)
	if inspectErr != nil {
		return nil, nil, inspectErr
	}
	applyDebugFile(artifact, o)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return artifact, func() { _ = artifact.Close() }, nil
	}
	if existing, ok := c.entries[key]; ok {
		c.clock++
		existing.order = c.clock
		existing.refs++
		c.mu.Unlock()
		_ = artifact.Close()
		return existing.artifact, c.releaseFunc(existing), nil
	}
	c.clock++
	entry := &cachedArtifactEntry{
		key:      key,
		artifact: artifact,
		refs:     1,
		order:    c.clock,
	}
	c.entries[key] = entry
	c.byPtr[artifact] = entry
	evicted := c.evictLocked()
	c.mu.Unlock()

	for _, victim := range evicted {
		_ = victim.Close()
	}
	return entry.artifact, c.releaseFunc(entry), nil
}

func (c *ArtifactCache) releaseFunc(entry *cachedArtifactEntry) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			var toClose *core.Artifact
			c.mu.Lock()
			if entry.refs > 0 {
				entry.refs--
			}
			if entry.refs == 0 && entry.evicted {
				toClose = entry.artifact
			}
			c.mu.Unlock()
			if toClose != nil {
				_ = toClose.Close()
			}
		})
	}
}

func (c *ArtifactCache) evictLocked() []*core.Artifact {
	if len(c.entries) <= c.max {
		return nil
	}
	var toClose []*core.Artifact
	for len(c.entries) > c.max {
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
		victim.evicted = true
		if victim.artifact != nil {
			toClose = append(toClose, victim.artifact)
		}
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
			return asm2lowir.Discover(artifact, asm2lowir.WithAll())
		}
		if len(res.Functions) > 0 {
			clipLocalPLTOverlaps(res.Functions)
			for i := range res.Functions {
				res.Functions[i].Confidence = core.ConfidenceForSource(res.Functions[i].Source)
			}
			return res.Functions, res.Stats, nil
		}
	}
	return asm2lowir.Discover(artifact, asm2lowir.WithAll())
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
