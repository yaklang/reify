package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yaklang/yaklang/common/yak/reify/project"

	"github.com/yaklang/reify/internal/backend/native"
	"github.com/yaklang/reify/schema"
)

// WithArtifactCache scopes an in-process native artifact cache to ctx so
// multi-request surfaces (MCP server, batch runner) reuse parsed images and
// discovered function boundaries without leaking OS file handles.
func WithArtifactCache(ctx context.Context) (context.Context, func()) {
	return native.EnsureArtifactCache(ctx)
}

// The cache key has three layers: binary sha256, build versions, and the
// normalized options (plus explicit external dependency identities). A rebuild
// changes the commit or Go version, so a stale analyzer can never answer from
// an older cache.
const (
	analyzerVersionEnv = "REIFY_ANALYZER_VERSION"
	loaderVersionEnv   = "REIFY_LOADER_VERSION"
	cacheSchema        = "reify-report-cache-v2"
	reportMetaSchema   = "reify-report-meta-v2"
	locatorSchema      = "reify-cache-locator-v2"
	locatorDirName     = "index-v2"
	missIndexSchema    = "reify-miss-index-v1"
	missIndexFileName  = "miss-index.json"

	maxStabilityRetries = 3
	defaultCopyChunk    = 256 * 1024
	fingerprintHeadSize = 64 << 10
)

var (
	publishGenerationSeq atomic.Uint64

	// ReportMissIndexEnabled enables the PERF-05 digest-partitioned miss index
	// that avoids O(K) sidecar reads on every cache miss under the same binary.
	ReportMissIndexEnabled = true

	// ReportMissSidecarReads counts sidecar .meta.json files opened by
	// cacheMissReason for observability and performance regression tests.
	ReportMissSidecarReads atomic.Int64
)

// AnalyzerVersion is the derived-layer cache key. It changes with the build
// commit and the Go toolchain; the environment override exists for tests and
// diagnostics.
func AnalyzerVersion() string {
	if version := strings.TrimSpace(os.Getenv(analyzerVersionEnv)); version != "" {
		return version
	}
	return "reify-analyzer/" + buildIdentity()
}

// LoaderVersion is the base-layer cache key.
func LoaderVersion() string {
	if version := strings.TrimSpace(os.Getenv(loaderVersionEnv)); version != "" {
		return version
	}
	return "reify-loader/" + buildIdentity()
}

// buildIdentity combines the module version, VCS commit, yaklang and javajive
// engine dependency versions, and Go toolchain. A rebuild after a commit or
// engine update changes the key, so an old derived layer is never reused.
func buildIdentity() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown+" + runtime.Version()
	}
	return buildIdentityFromInfo(info)
}

func depVersionTag(dep *debug.Module) (tag string, replaced bool) {
	if dep == nil {
		return "", false
	}
	if dep.Replace != nil {
		v := dep.Replace.Path + "@" + dep.Replace.Version
		if dep.Replace.Sum != "" {
			v += "#" + dep.Replace.Sum
		}
		return v, true
	}
	v := dep.Version
	if dep.Sum != "" {
		v += "#" + dep.Sum
	}
	return v, false
}

func buildIdentityFromInfo(info *debug.BuildInfo) string {
	if info == nil {
		return "unknown+" + runtime.Version()
	}
	commit := "unknown"
	modified := false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			commit = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	version := info.Main.Version
	if version == "" {
		version = "devel"
	}
	var yakVer, jjVer string
	localReplace := false
	for _, dep := range info.Deps {
		switch dep.Path {
		case "github.com/yaklang/yaklang":
			v, rep := depVersionTag(dep)
			yakVer = v
			localReplace = localReplace || rep
		case "github.com/yaklang/javajive":
			v, rep := depVersionTag(dep)
			jjVer = v
			localReplace = localReplace || rep
		}
	}
	identity := version + "+" + commit + "+" + runtime.Version()
	if yakVer != "" {
		identity += "+yak=" + yakVer
	}
	if jjVer != "" {
		identity += "+jj=" + jjVer
	}
	if modified {
		identity += "+dirty"
	}
	if modified || localReplace {
		if exe, err := os.Executable(); err == nil {
			if st, err := os.Stat(exe); err == nil {
				identity += fmt.Sprintf("+bin=%x:%x", st.Size(), st.ModTime().UnixNano())
			}
		}
	}
	return identity
}

type cacheOptionsKey struct{}

// WithCacheOptions carries MCP cache arguments to the service layer. The CLI
// sets the fields on Options directly; the context keeps the MCP dispatch small.
func WithCacheOptions(ctx context.Context, o Options) context.Context {
	return context.WithValue(ctx, cacheOptionsKey{}, o)
}

func mergeCacheOptions(ctx context.Context, o Options) Options {
	if ctx == nil {
		return o
	}
	override, ok := ctx.Value(cacheOptionsKey{}).(Options)
	if !ok {
		return o
	}
	if override.ProjectStore != "" {
		o.ProjectStore = override.ProjectStore
	}
	o.NoCache = o.NoCache || override.NoCache
	o.Refresh = o.Refresh || override.Refresh
	o.CacheStatus = o.CacheStatus || override.CacheStatus
	if o.Format == "" && override.Format != "" {
		o.Format = override.Format
	}
	if o.Arch == "" && override.Arch != "" {
		o.Arch = override.Arch
	}
	if o.Bits == 0 && override.Bits != 0 {
		o.Bits = override.Bits
	}
	if o.TargetEndian == "" && override.TargetEndian != "" {
		o.TargetEndian = override.TargetEndian
	}
	if !o.HasBaseAddr && override.HasBaseAddr {
		o.BaseAddr = override.BaseAddr
		o.HasBaseAddr = true
	}
	if o.TargetMode == "" && override.TargetMode != "" {
		o.TargetMode = override.TargetMode
	}
	return o
}

// cacheTestHooks allows deterministic barrier-driven testing of copy, analysis,
// and publish phases without sleeping or mutating package globals.
type cacheTestHooks struct {
	copyChunkSize   int
	onCopyStart     func(attempt int)
	onCopyChunk     func(attempt, chunk int)
	onAfterAnalysis func(attempt int)
	onBeforePublish func(attempt int)
	onWriteSidecar  func(metaPath string) error
}

type cacheTestHooksKey struct{}

func withCacheTestHooks(ctx context.Context, hooks *cacheTestHooks) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, cacheTestHooksKey{}, hooks)
}

func cacheTestHooksFromContext(ctx context.Context) *cacheTestHooks {
	if ctx == nil {
		return nil
	}
	hooks, _ := ctx.Value(cacheTestHooksKey{}).(*cacheTestHooks)
	return hooks
}

// keyLockEntry provides per-key read/write serialization so concurrent readers
// and publishers of the same cache entry never observe torn report/sidecar
// pairs or race on atomic renames.
type keyLockEntry struct {
	mu   sync.RWMutex
	refs int
}

var (
	cacheLockPoolMu sync.Mutex
	cacheLockPool   = make(map[string]*keyLockEntry)
)

func acquireCacheKeyLock(lockKey string, write bool) func() {
	cacheLockPoolMu.Lock()
	entry := cacheLockPool[lockKey]
	if entry == nil {
		entry = &keyLockEntry{}
		cacheLockPool[lockKey] = entry
	}
	entry.refs++
	cacheLockPoolMu.Unlock()

	if write {
		entry.mu.Lock()
	} else {
		entry.mu.RLock()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if write {
				entry.mu.Unlock()
			} else {
				entry.mu.RUnlock()
			}
			cacheLockPoolMu.Lock()
			entry.refs--
			if entry.refs == 0 {
				delete(cacheLockPool, lockKey)
			}
			cacheLockPoolMu.Unlock()
		})
	}
}

// cacheDependency records an external file whose contents affect the report
// (for example, an explicit --debug-file).
type cacheDependency struct {
	Kind          string `json:"kind"`
	CanonicalPath string `json:"canonical_path"`
	Digest        string `json:"digest"`
}

type dependencyState struct {
	deps       []cacheDependency
	identities []dependencyWatch
}

type dependencyWatch struct {
	absPath string
	id      fileIdentity
	digest  string
}

// inputSnapshot binds analysis execution to one immutable byte snapshot.
// Callers that accept io.ReaderAt can read directly from ReaderAt; path-only
// loaders open Path (a private temp copy preserving extension and basename) and
// never re-open the mutable user path mid-analysis.
type inputSnapshot struct {
	RequestedPath string
	AbsPath       string
	CanonicalPath string
	OriginalDir   string

	Digest      string
	Size        int64
	ModTimeNano int64
	Fingerprint string

	Path     string
	ReaderAt io.ReaderAt

	hasSnapshot bool
	file        *os.File
	tempDir     string
	cleanupOnce sync.Once
}

func passthroughSnapshot(path string) *inputSnapshot {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	canonical := canonicalizePath(abs)
	return &inputSnapshot{
		RequestedPath: path,
		AbsPath:       abs,
		CanonicalPath: canonical,
		OriginalDir:   filepath.Dir(abs),
		Path:          path,
	}
}

func (s *inputSnapshot) ReadAll() ([]byte, error) {
	if s == nil {
		return nil, errors.New("nil snapshot")
	}
	if s.ReaderAt != nil {
		return io.ReadAll(io.NewSectionReader(s.ReaderAt, 0, s.Size))
	}
	return os.ReadFile(s.Path)
}

func (s *inputSnapshot) DisplayInput() schema.Input {
	if s == nil {
		return schema.Input{}
	}
	return schema.Input{
		Path:        s.RequestedPath,
		AbsPath:     s.AbsPath,
		Size:        s.Size,
		Fingerprint: s.Fingerprint,
	}
}

func (s *inputSnapshot) Cleanup() {
	if s == nil {
		return
	}
	s.cleanupOnce.Do(func() {
		if s.file != nil {
			_ = s.file.Close()
			s.file = nil
			s.ReaderAt = nil
		}
		if s.tempDir != "" {
			_ = os.RemoveAll(s.tempDir)
			s.tempDir = ""
		}
	})
}

type fileIdentity struct {
	canonicalPath string
	isSymlink     bool
	linkTarget    string
	info          os.FileInfo
	size          int64
	modTimeNano   int64
	fileID        string
}

func canonicalizePath(absPath string) string {
	clean := filepath.Clean(absPath)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	return clean
}

func inspectLinkMeta(absPath string) (isSymlink bool, linkTarget string, err error) {
	linfo, err := os.Lstat(absPath)
	if err != nil {
		return false, "", err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		target, rerr := os.Readlink(absPath)
		if rerr != nil {
			return true, "", rerr
		}
		return true, target, nil
	}
	return false, "", nil
}

func openAndCaptureIdentity(absPath string) (fileIdentity, *os.File, error) {
	isSym, target, err := inspectLinkMeta(absPath)
	if err != nil {
		return fileIdentity{}, nil, err
	}
	canonical := canonicalizePath(absPath)
	file, err := os.Open(absPath)
	if err != nil {
		return fileIdentity{}, nil, err
	}
	finfo, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return fileIdentity{}, nil, err
	}
	if !finfo.Mode().IsRegular() {
		_ = file.Close()
		return fileIdentity{}, nil, fmt.Errorf("%s is not a regular file", absPath)
	}
	pinfo, err := os.Stat(absPath)
	if err != nil {
		_ = file.Close()
		return fileIdentity{}, nil, err
	}
	if !os.SameFile(finfo, pinfo) || finfo.Size() != pinfo.Size() || !finfo.ModTime().Equal(pinfo.ModTime()) {
		_ = file.Close()
		return fileIdentity{}, nil, errInputUnstable
	}
	canonicalAfter := canonicalizePath(absPath)
	if canonicalAfter != canonical {
		_ = file.Close()
		return fileIdentity{}, nil, errInputUnstable
	}
	fid := fileIdentityID(file, finfo)
	return fileIdentity{
		canonicalPath: canonical,
		isSymlink:     isSym,
		linkTarget:    target,
		info:          finfo,
		size:          finfo.Size(),
		modTimeNano:   finfo.ModTime().UnixNano(),
		fileID:        fid,
	}, file, nil
}

var errInputUnstable = errors.New("input changed during snapshot capture")

func sameFileIdentity(a, b fileIdentity) bool {
	if a.canonicalPath != b.canonicalPath ||
		a.isSymlink != b.isSymlink ||
		a.linkTarget != b.linkTarget ||
		a.size != b.size ||
		a.modTimeNano != b.modTimeNano {
		return false
	}
	if a.info == nil || b.info == nil || !os.SameFile(a.info, b.info) {
		return false
	}
	if a.fileID != "" && b.fileID != "" && a.fileID != b.fileID {
		return false
	}
	return true
}

func checkOpenAndPathIdentity(file *os.File, absPath string, before fileIdentity) bool {
	if file == nil {
		return false
	}
	finfo, err := file.Stat()
	if err != nil || !finfo.Mode().IsRegular() {
		return false
	}
	if finfo.Size() != before.size || finfo.ModTime().UnixNano() != before.modTimeNano || !os.SameFile(before.info, finfo) {
		return false
	}
	if fid := fileIdentityID(file, finfo); fid != "" && before.fileID != "" && fid != before.fileID {
		return false
	}
	return checkPathIdentityOnly(absPath, before)
}

func checkPathIdentityOnly(absPath string, before fileIdentity) bool {
	isSym, target, err := inspectLinkMeta(absPath)
	if err != nil || isSym != before.isSymlink || target != before.linkTarget {
		return false
	}
	canonical := canonicalizePath(absPath)
	if canonical != before.canonicalPath {
		return false
	}
	pinfo, err := os.Stat(absPath)
	if err != nil || !pinfo.Mode().IsRegular() {
		return false
	}
	if pinfo.Size() != before.size || pinfo.ModTime().UnixNano() != before.modTimeNano || !os.SameFile(before.info, pinfo) {
		return false
	}
	return true
}

// verifyStableContent re-checks path identity AND re-hashes the current bytes
// at absPath to detect both path replacement/symlink switching and in-place
// same-size same-mtime overwrites.
func verifyStableContent(ctx context.Context, absPath string, before fileIdentity, expectedDigest string) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	nowID, file, err := openAndCaptureIdentity(absPath)
	if err != nil {
		if errors.Is(err, errInputUnstable) || os.IsNotExist(err) {
			return false, nil
		}
		return false, nil
	}
	defer file.Close()
	if !sameFileIdentity(before, nowID) {
		return false, nil
	}
	digest, readBytes, _, err := hashOpenFileContext(ctx, file, nil, -1)
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	if readBytes != before.size || digest != expectedDigest {
		return false, nil
	}
	if !checkOpenAndPathIdentity(file, absPath, before) {
		return false, nil
	}
	return true, nil
}

func computeFingerprint(size, modTimeNano int64, head []byte) string {
	fp := sha256.New()
	fmt.Fprintf(fp, "%d\x00%d\x00", size, modTimeNano)
	_, _ = fp.Write(head)
	return hex.EncodeToString(fp.Sum(nil))
}

func hashOpenFileContext(ctx context.Context, file *os.File, hooks *cacheTestHooks, attempt int) (digest string, total int64, head []byte, err error) {
	hasher := sha256.New()
	chunkSize := defaultCopyChunk
	if hooks != nil && hooks.copyChunkSize > 0 {
		chunkSize = hooks.copyChunkSize
	}
	buf := make([]byte, chunkSize)
	headBuf := make([]byte, 0, fingerprintHeadSize)
	for {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return "", total, nil, err
			}
		}
		n, readErr := file.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			_, _ = hasher.Write(chunk)
			if len(headBuf) < fingerprintHeadSize {
				rem := fingerprintHeadSize - len(headBuf)
				if rem > len(chunk) {
					rem = len(chunk)
				}
				headBuf = append(headBuf, chunk[:rem]...)
			}
			total += int64(n)
		}
		if readErr == io.EOF {
			return hex.EncodeToString(hasher.Sum(nil)), total, headBuf, nil
		}
		if readErr != nil {
			return "", total, nil, readErr
		}
	}
}

func safeSnapshotBaseName(absPath string) string {
	base := filepath.Base(absPath)
	if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
		return "input.bin"
	}
	return base
}

func copyToPrivateSnapshot(ctx context.Context, src *os.File, requestedPath, absPath string, before fileIdentity, hooks *cacheTestHooks, attempt int) (*inputSnapshot, error) {
	tempDir, err := os.MkdirTemp("", "reify-snap-*")
	if err != nil {
		return nil, err
	}
	snapPath := filepath.Join(tempDir, safeSnapshotBaseName(absPath))
	dst, err := os.OpenFile(snapPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		_ = os.RemoveAll(tempDir)
		return nil, err
	}
	cleanupTemp := func() {
		_ = dst.Close()
		_ = os.RemoveAll(tempDir)
	}

	if hooks != nil && hooks.onCopyStart != nil {
		hooks.onCopyStart(attempt)
	}

	hasher := sha256.New()
	chunkSize := defaultCopyChunk
	if hooks != nil && hooks.copyChunkSize > 0 {
		chunkSize = hooks.copyChunkSize
	}
	buf := make([]byte, chunkSize)
	headBuf := make([]byte, 0, fingerprintHeadSize)
	var total int64
	chunkIdx := 0
	for {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				cleanupTemp()
				return nil, err
			}
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if _, werr := dst.Write(chunk); werr != nil {
				cleanupTemp()
				return nil, werr
			}
			_, _ = hasher.Write(chunk)
			if len(headBuf) < fingerprintHeadSize {
				rem := fingerprintHeadSize - len(headBuf)
				if rem > len(chunk) {
					rem = len(chunk)
				}
				headBuf = append(headBuf, chunk[:rem]...)
			}
			total += int64(n)
			if hooks != nil && hooks.onCopyChunk != nil {
				hooks.onCopyChunk(attempt, chunkIdx)
			}
			chunkIdx++
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			cleanupTemp()
			return nil, readErr
		}
	}
	if err := dst.Close(); err != nil {
		_ = os.RemoveAll(tempDir)
		return nil, err
	}

	roFile, err := os.Open(snapPath)
	if err != nil {
		_ = os.RemoveAll(tempDir)
		return nil, err
	}
	digest := hex.EncodeToString(hasher.Sum(nil))
	return &inputSnapshot{
		RequestedPath: requestedPath,
		AbsPath:       absPath,
		CanonicalPath: before.canonicalPath,
		OriginalDir:   filepath.Dir(absPath),
		Digest:        digest,
		Size:          total,
		ModTimeNano:   before.modTimeNano,
		Fingerprint:   computeFingerprint(total, before.modTimeNano, headBuf),
		Path:          snapPath,
		ReaderAt:      roFile,
		hasSnapshot:   true,
		file:          roFile,
		tempDir:       tempDir,
	}, nil
}

func scrubString(s string, snap *inputSnapshot) string {
	if s == "" || snap == nil || snap.tempDir == "" {
		return s
	}
	slashTempDir := filepath.ToSlash(snap.tempDir)
	if !strings.Contains(s, snap.tempDir) && !strings.Contains(s, slashTempDir) {
		return s
	}
	s = strings.ReplaceAll(s, snap.Path, snap.RequestedPath)
	s = strings.ReplaceAll(s, filepath.ToSlash(snap.Path), filepath.ToSlash(snap.RequestedPath))
	s = strings.ReplaceAll(s, snap.tempDir, snap.OriginalDir)
	s = strings.ReplaceAll(s, slashTempDir, filepath.ToSlash(snap.OriginalDir))
	return s
}

func scrubTempPath(report *schema.Report, snap *inputSnapshot) {
	if report == nil || snap == nil {
		return
	}
	if snap.hasSnapshot {
		report.Input = snap.DisplayInput()
	}
	if snap.tempDir == "" {
		return
	}
	report.Source = scrubString(report.Source, snap)
	report.Disassembly = scrubString(report.Disassembly, snap)
	report.LowIR = scrubString(report.LowIR, snap)
	report.SSAIR = scrubString(report.SSAIR, snap)
	if report.Error != nil {
		report.Error.Message = scrubString(report.Error.Message, snap)
		report.Error.Detail = scrubString(report.Error.Detail, snap)
	}
	for i := range report.Diagnostics {
		report.Diagnostics[i].Message = scrubString(report.Diagnostics[i].Message, snap)
	}
	for i := range report.Incomplete {
		report.Incomplete[i].Error = scrubString(report.Incomplete[i].Error, snap)
	}
	for i := range report.DataFiles {
		report.DataFiles[i].Path = scrubString(report.DataFiles[i].Path, snap)
	}
	if report.Line != nil {
		report.Line.File = scrubString(report.Line.File, snap)
	}
	if report.Trace != nil {
		report.Trace.SourceText = scrubString(report.Trace.SourceText, snap)
	}
	if report.Verification != nil {
		for i := range report.Verification.Checks {
			report.Verification.Checks[i].Detail = scrubString(report.Verification.Checks[i].Detail, snap)
		}
	}
	if report.SourceMap != nil {
		report.SourceMap.Reason = scrubString(report.SourceMap.Reason, snap)
		if report.SourceMap.Function != nil {
			report.SourceMap.Function.Name = scrubString(report.SourceMap.Function.Name, snap)
		}
		for i := range report.SourceMap.Lines {
			report.SourceMap.Lines[i].Text = scrubString(report.SourceMap.Lines[i].Text, snap)
		}
	}
}

func hasSiblingDebugFiles(origDir, base string) bool {
	if origDir == "" || base == "" {
		return false
	}
	candidates := []string{
		filepath.Join(origDir, base+".debug"),
		filepath.Join(origDir, ".debug"),
	}
	if ext := filepath.Ext(base); ext != "" && !strings.EqualFold(ext, ".debug") {
		candidates = append(candidates, filepath.Join(origDir, strings.TrimSuffix(base, ext)+".debug"))
	}
	for _, cand := range candidates {
		if _, err := os.Stat(cand); err == nil {
			return true
		}
	}
	return false
}

// inspectDependencies resolves path-dependent / sidecar inputs.
// Explicit sidecar files (such as --debug-file PATH) are hashed into the cache
// key and checked for pre/post stability. Directory-scanning sidecar modes
// (debuglink, --debug-file auto, standalone .class files with sibling inner
// classes, or stripped ELF with sibling .debug files) skip cache reuse so
// original-directory resolution semantics are preserved without stale cross-path
// sharing.
func inspectDependencies(ctx context.Context, command, absPath string, o Options) (dependencyState, bool, string) {
	if command == "debuglink" || strings.TrimSpace(o.Debuglink) != "" || o.DebuglinkVerify {
		return dependencyState{}, true, "path_dependent"
	}
	if command == "java" && strings.EqualFold(filepath.Ext(absPath), ".class") {
		return dependencyState{}, true, "path_dependent"
	}
	debugFile := strings.TrimSpace(o.DebugFile)
	if strings.EqualFold(debugFile, "auto") {
		return dependencyState{}, true, "path_dependent"
	}
	if debugFile == "" && strings.TrimSpace(o.Func) != "" && hasSiblingDebugFiles(filepath.Dir(absPath), filepath.Base(absPath)) {
		return dependencyState{}, true, "path_dependent"
	}
	if debugFile == "" {
		return dependencyState{}, false, ""
	}
	dbgAbs, err := filepath.Abs(debugFile)
	if err != nil {
		return dependencyState{}, true, "path_dependent"
	}
	dbgID, dbgFile, err := openAndCaptureIdentity(dbgAbs)
	if err != nil {
		return dependencyState{}, true, "path_dependent"
	}
	digest, readBytes, _, hashErr := hashOpenFileContext(ctx, dbgFile, nil, -1)
	stable := hashErr == nil && readBytes == dbgID.size && checkOpenAndPathIdentity(dbgFile, dbgAbs, dbgID)
	_ = dbgFile.Close()
	if !stable {
		return dependencyState{}, true, "path_dependent"
	}
	return dependencyState{
		deps: []cacheDependency{{
			Kind:          "debug_file",
			CanonicalPath: dbgID.canonicalPath,
			Digest:        digest,
		}},
		identities: []dependencyWatch{{
			absPath: dbgAbs,
			id:      dbgID,
			digest:  digest,
		}},
	}, false, ""
}

func verifyDependenciesStable(ctx context.Context, state dependencyState) (bool, error) {
	for _, watch := range state.identities {
		ok, err := verifyStableContent(ctx, watch.absPath, watch.id, watch.digest)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// cacheOptionsKeyValue lists every option that changes the answer. Progress is
// a function and cannot be marshalled; Timeout, the cache switches and the
// store directory do not change the result.
func cacheOptionsKeyValue(o Options) map[string]any {
	// Normalize canonical option aliases before hashing so equivalent CLI/MCP
	// forms map to the same key.
	o.Format = normalizeForcedFormat(o.Format)
	o.Func = normalizeFunctionSelector(o.Func)
	o.Class = normalizeClassSelector(o.Class)
	o.Arch = strings.ToLower(strings.TrimSpace(o.Arch))
	o.TargetEndian = strings.ToLower(strings.TrimSpace(o.TargetEndian))
	o.TargetMode = strings.ToLower(strings.TrimSpace(o.TargetMode))
	o.Mode = strings.ToLower(strings.TrimSpace(o.Mode))
	o.AsmSyntax = strings.ToLower(strings.TrimSpace(o.AsmSyntax))
	o.Endian = strings.ToLower(strings.TrimSpace(o.Endian))
	if dbg := strings.TrimSpace(o.DebugFile); dbg != "" && !strings.EqualFold(dbg, "auto") {
		if abs, err := filepath.Abs(dbg); err == nil {
			o.DebugFile = canonicalizePath(abs)
		}
	}

	value := reflect.ValueOf(o)
	kind := value.Type()
	result := make(map[string]any, kind.NumField())
	for index := 0; index < kind.NumField(); index++ {
		field := kind.Field(index)
		switch field.Name {
		case "Progress", "Timeout", "NoCache", "Refresh", "ProjectStore", "CacheStatus", "SourceMap", "TraceLine":
			continue
		}
		fv := value.Field(index)
		// Normalize empty slices and nil slices identically.
		if fv.Kind() == reflect.Slice && fv.Len() == 0 {
			result[field.Name] = nil
			continue
		}
		result[field.Name] = fv.Interface()
	}
	return result
}

// reportCacheKey keys a report by binary content digest, command, versions, and
// normalized options so copies or mtime bumps of the same binary share one
// cached report file under reports/<digest>/.
func reportCacheKey(command, digest string, o Options, analyzer, loader string) string {
	return reportCacheKeyWithDeps(command, digest, o, nil, analyzer, loader)
}

func reportCacheKeyWithDeps(command, digest string, o Options, deps []cacheDependency, analyzer, loader string) string {
	if digest == "" {
		return ""
	}
	var sortedDeps []cacheDependency
	if len(deps) > 0 {
		sortedDeps = append([]cacheDependency(nil), deps...)
		sort.Slice(sortedDeps, func(i, j int) bool {
			if sortedDeps[i].Kind != sortedDeps[j].Kind {
				return sortedDeps[i].Kind < sortedDeps[j].Kind
			}
			if sortedDeps[i].CanonicalPath != sortedDeps[j].CanonicalPath {
				return sortedDeps[i].CanonicalPath < sortedDeps[j].CanonicalPath
			}
			return sortedDeps[i].Digest < sortedDeps[j].Digest
		})
	}
	payload := struct {
		Schema          string            `json:"Schema"`
		Command         string            `json:"Command"`
		Digest          string            `json:"Digest"`
		AnalyzerVersion string            `json:"AnalyzerVersion"`
		LoaderVersion   string            `json:"LoaderVersion"`
		Options         map[string]any    `json:"Options"`
		Dependencies    []cacheDependency `json:"Dependencies,omitempty"`
	}{
		Schema: cacheSchema, Command: command, Digest: digest,
		AnalyzerVersion: analyzer, LoaderVersion: loader,
		Options:      cacheOptionsKeyValue(o),
		Dependencies: sortedDeps,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func cacheReportPath(storeDir, digest, key string) string {
	return filepath.Join(storeDir, "reports", digest, key+".json")
}

func sha256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func nextGenerationID() string {
	seq := publishGenerationSeq.Add(1)
	return fmt.Sprintf("g-%d-%d-%d", os.Getpid(), time.Now().UnixNano(), seq)
}

func hasCompleteSourceMap(report *schema.Report) bool {
	if report == nil || report.SourceMap == nil || !report.SourceMap.Available || len(report.SourceMap.Lines) == 0 {
		return false
	}
	hasInst := false
	for _, line := range report.SourceMap.Lines {
		if line.Line <= 0 {
			return false
		}
		if len(line.Instructions) > 0 {
			hasInst = true
		}
	}
	return hasInst
}

func readCachedReport(path string) (*schema.Report, []byte, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, false
	}
	var report schema.Report
	if err := json.Unmarshal(raw, &report); err != nil {
		return nil, nil, false
	}
	return &report, raw, true
}

func writeFileAtomic(path string, prefix string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, prefix)
	if err != nil {
		return err
	}
	name := temp.Name()
	if _, err := temp.Write(raw); err != nil {
		_ = temp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// cacheLocator is a candidate path->digest hint stored under reports/index-v2/.
// It is NEVER trusted alone for a cache hit: every lookup verifies content
// SHA-256 from the opened file, and Refresh bypasses it unconditionally.
type cacheLocator struct {
	Schema        string `json:"schema"`
	CanonicalPath string `json:"canonical_path"`
	Path          string `json:"path,omitempty"`
	Size          int64  `json:"size"`
	ModTime       int64  `json:"mod_time"`
	FileID        string `json:"file_id,omitempty"`
	Digest        string `json:"digest"`
}

// reportMeta is the atomic manifest sidecar next to each cached report. It
// binds one generation ID, report SHA-256, byte size, schema, binary digest,
// and analyzer/loader versions to the report body, and feeds `project list` and
// `project stats`.
type reportMeta struct {
	Schema          string `json:"schema"`
	CacheSchema     string `json:"cache_schema,omitempty"`
	Key             string `json:"key"`
	Digest          string `json:"digest,omitempty"`
	Generation      string `json:"generation,omitempty"`
	ReportSHA256    string `json:"report_sha256,omitempty"`
	Command         string `json:"command,omitempty"`
	Path            string `json:"path,omitempty"`
	AnalyzerVersion string `json:"analyzer_version,omitempty"`
	LoaderVersion   string `json:"loader_version,omitempty"`
	HasSourceMap    bool   `json:"has_sourcemap,omitempty"`
	CreatedAt       int64  `json:"created_at,omitempty"`
	LastHitAt       int64  `json:"last_hit_at,omitempty"`
	Hits            int64  `json:"hits,omitempty"`
	ReportBytes     int64  `json:"report_bytes,omitempty"`
}

func reportMetaPath(reportPath string) string {
	return strings.TrimSuffix(reportPath, ".json") + ".meta.json"
}

func readReportMeta(path string) (reportMeta, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return reportMeta{}, false
	}
	var meta reportMeta
	if err := json.Unmarshal(raw, &meta); err != nil || meta.Key == "" {
		return reportMeta{}, false
	}
	return meta, true
}

func isValidCurrentReportMeta(meta reportMeta, key, digest, analyzer, loader string) bool {
	return meta.Schema == reportMetaSchema &&
		meta.CacheSchema == cacheSchema &&
		meta.Key == key &&
		meta.Digest == digest &&
		meta.AnalyzerVersion == analyzer &&
		meta.LoaderVersion == loader &&
		meta.Generation != "" &&
		isDigest(meta.ReportSHA256) &&
		meta.ReportBytes > 0
}

// writeReportMeta writes one sidecar through a temporary file so a concurrent
// reader never sees a partial record.
func writeReportMeta(path string, meta reportMeta) error {
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, ".meta-*", raw)
}

func readVerifiedCachedReport(storeDir, digest, key, analyzer, loader string, wantSourceMap bool) (*schema.Report, string, bool) {
	lockKey := "entry\x00" + storeDir + "\x00" + digest + "\x00" + key
	unlock := acquireCacheKeyLock(lockKey, false)
	defer unlock()

	reportPath := cacheReportPath(storeDir, digest, key)
	meta, metaOK := readReportMeta(reportMetaPath(reportPath))
	if !metaOK || !isValidCurrentReportMeta(meta, key, digest, analyzer, loader) {
		return nil, "", false
	}
	if wantSourceMap && !meta.HasSourceMap {
		return nil, "", false
	}
	cached, raw, ok := readCachedReport(reportPath)
	if !ok || cached == nil || !cached.OK || cached.Error != nil {
		return nil, "", false
	}
	if int64(len(raw)) != meta.ReportBytes || sha256Hex(raw) != meta.ReportSHA256 {
		return nil, "", false
	}
	if wantSourceMap && !hasCompleteSourceMap(cached) {
		return nil, "", false
	}
	return cached, meta.Generation, true
}

// publishCachedReport atomically publishes the report body and its manifest
// sidecar under a per-key write lock. Both temporary files are staged before
// committing so a sidecar write failure never leaves a torn cache entry.
func publishCachedReport(storeDir, digest, key, command, absPath, analyzer, loader string, report *schema.Report, hooks *cacheTestHooks) (bool, string, error) {
	lockKey := "entry\x00" + storeDir + "\x00" + digest + "\x00" + key
	unlock := acquireCacheKeyLock(lockKey, true)
	defer unlock()

	clone := *report
	clone.Cache = nil
	raw, err := json.Marshal(&clone)
	if err != nil {
		return false, "cache_write", fmt.Errorf("marshal report cache: %w", err)
	}

	reportPath := cacheReportPath(storeDir, digest, key)
	metaPath := reportMetaPath(reportPath)
	dir := filepath.Dir(reportPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, "cache_write", fmt.Errorf("create report cache dir: %w", err)
	}

	_, statReportErr := os.Stat(reportPath)
	hadPrevReport := statReportErr == nil
	_, statMetaErr := os.Stat(metaPath)
	hadPrevMeta := statMetaErr == nil

	previous, prevOK := readReportMeta(metaPath)
	hadValidPrev := prevOK && isValidCurrentReportMeta(previous, key, digest, analyzer, loader)

	gen := nextGenerationID()
	meta := reportMeta{
		Schema:          reportMetaSchema,
		CacheSchema:     cacheSchema,
		Key:             key,
		Digest:          digest,
		Generation:      gen,
		ReportSHA256:    sha256Hex(raw),
		Command:         command,
		Path:            absPath,
		AnalyzerVersion: analyzer,
		LoaderVersion:   loader,
		HasSourceMap:    hasCompleteSourceMap(&clone),
		CreatedAt:       time.Now().UnixMilli(),
		ReportBytes:     int64(len(raw)),
	}
	if hadValidPrev {
		meta.CreatedAt = previous.CreatedAt
		meta.Hits = previous.Hits
		meta.LastHitAt = previous.LastHitAt
	}
	metaRaw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return false, "cache_meta", fmt.Errorf("marshal cache metadata: %w", err)
	}

	// Stage both report and sidecar temp files first.
	tmpReport, err := os.CreateTemp(dir, ".report-*")
	if err != nil {
		return false, "cache_write", fmt.Errorf("stage report cache: %w", err)
	}
	tmpReportName := tmpReport.Name()
	if _, err := tmpReport.Write(raw); err != nil {
		_ = tmpReport.Close()
		_ = os.Remove(tmpReportName)
		return false, "cache_write", fmt.Errorf("write report cache: %w", err)
	}
	if err := tmpReport.Close(); err != nil {
		_ = os.Remove(tmpReportName)
		return false, "cache_write", fmt.Errorf("close report cache: %w", err)
	}

	if hooks != nil && hooks.onWriteSidecar != nil {
		if err := hooks.onWriteSidecar(metaPath); err != nil {
			_ = os.Remove(tmpReportName)
			return false, "cache_meta", fmt.Errorf("write cache metadata: %w", err)
		}
	}

	tmpMeta, err := os.CreateTemp(dir, ".meta-*")
	if err != nil {
		_ = os.Remove(tmpReportName)
		return false, "cache_meta", fmt.Errorf("stage cache metadata: %w", err)
	}
	tmpMetaName := tmpMeta.Name()
	if _, err := tmpMeta.Write(metaRaw); err != nil {
		_ = tmpMeta.Close()
		_ = os.Remove(tmpMetaName)
		_ = os.Remove(tmpReportName)
		return false, "cache_meta", fmt.Errorf("write cache metadata: %w", err)
	}
	if err := tmpMeta.Close(); err != nil {
		_ = os.Remove(tmpMetaName)
		_ = os.Remove(tmpReportName)
		return false, "cache_meta", fmt.Errorf("close cache metadata: %w", err)
	}

	if err := os.Rename(tmpReportName, reportPath); err != nil {
		_ = os.Remove(tmpReportName)
		_ = os.Remove(tmpMetaName)
		return false, "cache_write", fmt.Errorf("publish report cache: %w", err)
	}
	if err := os.Rename(tmpMetaName, metaPath); err != nil {
		_ = os.Remove(tmpMetaName)
		if !hadValidPrev {
			_ = os.Remove(reportPath)
		}
		return false, "cache_meta", fmt.Errorf("publish cache metadata: %w", err)
	}
	if ReportMissIndexEnabled {
		updateMissIndexOnPublish(dir, digest, key, analyzer, loader, hadPrevReport, hadPrevMeta, previous, prevOK)
	}
	return true, "", nil
}

// recordCacheHit bumps the hit counter and last-hit stamp for hitGen. It runs
// under the per-key write lock and skips the update if a newer generation has
// already replaced hitGen.
func recordCacheHit(storeDir, digest, key, hitGen string) error {
	lockKey := "entry\x00" + storeDir + "\x00" + digest + "\x00" + key
	unlock := acquireCacheKeyLock(lockKey, true)
	defer unlock()

	reportPath := cacheReportPath(storeDir, digest, key)
	metaPath := reportMetaPath(reportPath)
	meta, ok := readReportMeta(metaPath)
	if !ok || meta.Generation != hitGen {
		return nil
	}
	meta.Hits++
	meta.LastHitAt = time.Now().UnixMilli()
	return writeReportMeta(metaPath, meta)
}

// digestMissIndex summarizes the cached reports and sidecar version counts
// under one binary digest directory so cacheMissReason can classify misses in
// O(1) without reading every sibling .meta.json file.
type digestMissIndex struct {
	Schema        string         `json:"schema"`
	Digest        string         `json:"digest"`
	TotalReports  int            `json:"total_reports"`
	TotalMetas    int            `json:"total_metas"`
	Versions      map[string]int `json:"versions,omitempty"`
	InvalidMetas  int            `json:"invalid_metas,omitempty"`
	OrphanReports int            `json:"orphan_reports,omitempty"`
}

func missVersionTag(analyzer, loader string) string {
	return analyzer + "\x00" + loader
}

func isValidMetaStructure(meta reportMeta, key, digest string) bool {
	return meta.Schema == reportMetaSchema &&
		meta.CacheSchema == cacheSchema &&
		meta.Key == key &&
		meta.Digest == digest &&
		meta.Generation != "" &&
		isDigest(meta.ReportSHA256) &&
		meta.ReportBytes > 0
}

func readMissSidecar(path string) (reportMeta, bool) {
	ReportMissSidecarReads.Add(1)
	return readReportMeta(path)
}

func readMissIndex(path, digest string) (*digestMissIndex, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var idx digestMissIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, false
	}
	if idx.Schema != missIndexSchema || idx.Digest != digest || idx.TotalReports < 0 || idx.TotalMetas < 0 {
		return nil, false
	}
	if idx.Versions == nil {
		idx.Versions = make(map[string]int)
	}
	return &idx, true
}

func writeMissIndex(path string, idx *digestMissIndex) error {
	raw, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, ".missidx-*", raw)
}

func updateMissIndexOnPublish(dir, digest, key, analyzer, loader string, hadPrevReport, hadPrevMeta bool, previous reportMeta, prevOK bool) {
	unlock := acquireCacheKeyLock("missidx\x00"+dir, true)
	defer unlock()

	idxPath := filepath.Join(dir, missIndexFileName)
	// If a previously corrupted sidecar was overwritten, invalidate the index
	// so the next miss rebuilds exact counts cleanly.
	if hadPrevMeta && !prevOK {
		_ = os.Remove(idxPath)
		return
	}

	idx, ok := readMissIndex(idxPath, digest)
	if !ok {
		// Fast initialization when this is the first entry in the digest dir;
		// otherwise let the next cache miss rebuild once from disk.
		if !hadPrevReport && !hadPrevMeta {
			entries, err := os.ReadDir(dir)
			if err == nil {
				repCount, metaCount := countDirReportsAndMetas(entries)
				if repCount == 1 && metaCount == 1 {
					fresh := &digestMissIndex{
						Schema:       missIndexSchema,
						Digest:       digest,
						TotalReports: 1,
						TotalMetas:   1,
						Versions: map[string]int{
							missVersionTag(analyzer, loader): 1,
						},
					}
					_ = writeMissIndex(idxPath, fresh)
				}
			}
		}
		return
	}

	if !hadPrevReport {
		idx.TotalReports++
	}
	if !hadPrevMeta {
		idx.TotalMetas++
	}
	if hadPrevReport && !hadPrevMeta {
		if idx.OrphanReports > 0 {
			idx.OrphanReports--
		}
	}
	if prevOK {
		if isValidMetaStructure(previous, key, digest) {
			oldTag := missVersionTag(previous.AnalyzerVersion, previous.LoaderVersion)
			if idx.Versions[oldTag] > 1 {
				idx.Versions[oldTag]--
			} else {
				delete(idx.Versions, oldTag)
			}
		} else if idx.InvalidMetas > 0 {
			idx.InvalidMetas--
		}
	}

	newTag := missVersionTag(analyzer, loader)
	idx.Versions[newTag]++
	_ = writeMissIndex(idxPath, idx)
}

func countDirReportsAndMetas(entries []os.DirEntry) (reportCount, metaCount int) {
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		if strings.HasSuffix(name, ".meta.json") {
			metaCount++
			continue
		}
		if isDigest(strings.TrimSuffix(name, ".json")) {
			reportCount++
		}
	}
	return reportCount, metaCount
}

func classifyFromMissIndex(idx *digestMissIndex, analyzer, loader string) string {
	curTag := missVersionTag(analyzer, loader)
	same := idx.Versions[curTag]
	if same > 0 {
		return "options_changed"
	}
	other := idx.InvalidMetas + idx.OrphanReports
	for tag, n := range idx.Versions {
		if tag != curTag {
			other += n
		}
	}
	if other > 0 {
		return "versions_changed"
	}
	return "no_cache"
}

// cacheMissReason compares the requested key with the entries already stored
// for the same binary. It distinguishes an empty cache from a version/schema
// change, an options change, a missing sourcemap, and a corrupted entry.
func cacheMissReason(storeDir, digest, key, analyzer, loader string, refresh, wantSourceMap bool) string {
	if refresh {
		return "refresh"
	}
	if digest == "" {
		return "no_cache"
	}
	dir := filepath.Join(storeDir, "reports", digest)
	if ReportMissIndexEnabled {
		// Fast path 1: exact key report exists on disk -> inspect only its own sidecar.
		if key != "" && isDigest(key) {
			if info, err := os.Stat(filepath.Join(dir, key+".json")); err == nil && !info.IsDir() {
				meta, hasMeta := readMissSidecar(filepath.Join(dir, key+".meta.json"))
				if !hasMeta || !isValidCurrentReportMeta(meta, key, digest, analyzer, loader) {
					return "versions_changed"
				}
				if wantSourceMap && !meta.HasSourceMap {
					return "sourcemap_missing"
				}
				return "corrupted_cache"
			}
		}

		// Fast path 2: validate digest-partitioned miss index against live dir counts.
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "no_cache"
		}
		reportCount, metaCount := countDirReportsAndMetas(entries)
		if reportCount == 0 && metaCount == 0 {
			return "no_cache"
		}
		idxPath := filepath.Join(dir, missIndexFileName)
		unlock := acquireCacheKeyLock("missidx\x00"+dir, false)
		idx, ok := readMissIndex(idxPath, digest)
		unlock()
		if ok && idx.TotalReports == reportCount && idx.TotalMetas == metaCount {
			return classifyFromMissIndex(idx, analyzer, loader)
		}

		// Self-healing fallback: full scan once, persist rebuilt index for subsequent misses.
		reason, rebuilt := scanCacheMissReason(dir, entries, digest, key, analyzer, loader, wantSourceMap)
		wUnlock := acquireCacheKeyLock("missidx\x00"+dir, true)
		_ = writeMissIndex(idxPath, rebuilt)
		wUnlock()
		return reason
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return "no_cache"
	}
	reason, _ := scanCacheMissReason(dir, entries, digest, key, analyzer, loader, wantSourceMap)
	return reason
}

func scanCacheMissReason(dir string, entries []os.DirEntry, digest, key, analyzer, loader string, wantSourceMap bool) (string, *digestMissIndex) {
	metas := make(map[string]reportMeta)
	reports := make(map[string]bool)
	metaFileCount := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		if strings.HasSuffix(name, ".meta.json") {
			metaFileCount++
			if meta, ok := readMissSidecar(filepath.Join(dir, name)); ok {
				metas[meta.Key] = meta
			}
			continue
		}
		reportKey := strings.TrimSuffix(name, ".json")
		if isDigest(reportKey) {
			reports[reportKey] = true
		}
	}

	idx := &digestMissIndex{
		Schema:       missIndexSchema,
		Digest:       digest,
		TotalReports: len(reports),
		TotalMetas:   metaFileCount,
		Versions:     make(map[string]int),
	}
	same, other := 0, 0
	for k, meta := range metas {
		if isValidMetaStructure(meta, k, digest) {
			idx.Versions[missVersionTag(meta.AnalyzerVersion, meta.LoaderVersion)]++
		} else {
			idx.InvalidMetas++
		}
		if isValidCurrentReportMeta(meta, k, digest, analyzer, loader) {
			same++
		} else {
			other++
		}
	}
	// A report without a valid current sidecar has no trusted version.
	for reportKey := range reports {
		if _, ok := metas[reportKey]; !ok {
			idx.OrphanReports++
			other++
		}
	}

	if reports[key] {
		meta, hasMeta := metas[key]
		if !hasMeta || !isValidCurrentReportMeta(meta, key, digest, analyzer, loader) {
			return "versions_changed", idx
		}
		if wantSourceMap && !meta.HasSourceMap {
			return "sourcemap_missing", idx
		}
		return "corrupted_cache", idx
	}
	switch {
	case same > 0:
		return "options_changed", idx
	case other > 0:
		return "versions_changed", idx
	default:
		return "no_cache", idx
	}
}

func locatorPath(storeDir, canonicalPath string, info os.FileInfo, fileID string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%s",
		locatorSchema, filepath.Clean(canonicalPath), info.Size(), info.ModTime().UnixNano(), fileID)))
	return filepath.Join(storeDir, "reports", locatorDirName, hex.EncodeToString(sum[:])+".json")
}

func readLocator(locatorFile, canonicalPath string, info os.FileInfo, fileID string) (string, bool) {
	raw, err := os.ReadFile(locatorFile)
	if err != nil {
		return "", false
	}
	var locator cacheLocator
	if err := json.Unmarshal(raw, &locator); err != nil {
		return "", false
	}
	if locator.Schema != locatorSchema ||
		locator.CanonicalPath != filepath.Clean(canonicalPath) ||
		locator.Size != info.Size() ||
		locator.ModTime != info.ModTime().UnixNano() ||
		locator.FileID != fileID ||
		!isDigest(locator.Digest) {
		return "", false
	}
	return locator.Digest, true
}

func writeLocator(locatorFile string, id fileIdentity, digest string) error {
	unlock := acquireCacheKeyLock("locator\x00"+locatorFile, true)
	defer unlock()
	raw, err := json.Marshal(cacheLocator{
		Schema:        locatorSchema,
		CanonicalPath: filepath.Clean(id.canonicalPath),
		Path:          filepath.Clean(id.canonicalPath),
		Size:          id.size,
		ModTime:       id.modTimeNano,
		FileID:        id.fileID,
		Digest:        digest,
	})
	if err != nil {
		return err
	}
	return writeFileAtomic(locatorFile, ".locator-*", raw)
}

// hashFileContext computes the lowercase hex SHA-256 digest of path while
// honoring ctx cancellation between 256 KiB chunks so a timed-out or failed
// request never leaks a goroutine hashing gigabytes in the background.
func hashFileContext(ctx context.Context, path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest, _, _, err := hashOpenFileContext(ctx, file, nil, -1)
	return digest, err
}

func canceledReport(command, requestedPath, absPath string, err error) *schema.Report {
	report := schema.New(command)
	report.Input = schema.Input{Path: requestedPath, AbsPath: absPath}
	return fail(report, schema.CodeTimeout, err)
}

// cachedReport serves one command from the content-verified report cache.
// Analysis closures receive an explicit immutable snapshot instead of re-opening
// the mutable user path. Normal hits always verify file content SHA-256, and
// Refresh unconditionally snapshots and recomputes SHA-256 from fresh bytes.
func cachedReport(ctx context.Context, command, path string, o Options, run func(context.Context, *inputSnapshot) *schema.Report) *schema.Report {
	o = mergeCacheOptions(ctx, o)
	if command == "project" {
		return run(ctx, passthroughSnapshot(path))
	}
	if o.NoCache {
		report := run(ctx, passthroughSnapshot(path))
		if o.CacheStatus && report != nil {
			report.Cache = &schema.CacheInfo{Hit: false, Reason: "cache_disabled"}
		}
		return report
	}
	absPath, absErr := filepath.Abs(path)
	if absErr != nil {
		absPath = path
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return canceledReport(command, path, absPath, err)
		}
	}
	info, err := os.Stat(absPath)
	if err != nil || !info.Mode().IsRegular() {
		return run(ctx, passthroughSnapshot(path))
	}
	store, err := project.OpenStore(o.ProjectStore)
	if err != nil {
		return run(ctx, passthroughSnapshot(path))
	}
	analyzer, loader := AnalyzerVersion(), LoaderVersion()
	depState, skipCache, skipReason := inspectDependencies(ctx, command, absPath, o)
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return canceledReport(command, path, absPath, err)
		}
	}
	if skipCache {
		report := run(ctx, passthroughSnapshot(path))
		if (o.CacheStatus || o.SourceMap) && report != nil && report.OK && report.Error == nil {
			report.Cache = &schema.CacheInfo{
				Hit:             false,
				Reason:          skipReason,
				AnalyzerVersion: analyzer,
				LoaderVersion:   loader,
				Invalidated:     o.Refresh,
			}
		}
		return report
	}

	hooks := cacheTestHooksFromContext(ctx)
	var lastUnstableReport *schema.Report

	for attempt := 0; attempt < maxStabilityRetries; attempt++ {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return canceledReport(command, path, absPath, err)
			}
		}
		beforeID, srcFile, openErr := openAndCaptureIdentity(absPath)
		if openErr != nil {
			if errors.Is(openErr, errInputUnstable) {
				continue
			}
			if attempt == 0 {
				return run(ctx, passthroughSnapshot(path))
			}
			continue
		}

		// Candidate locator lookup & content-verified hit check (skipped on Refresh).
		var fastDigest string
		var locatorFile string
		var hasLocator bool
		var candDigest string
		if !o.Refresh {
			locatorFile = locatorPath(store.Dir(), beforeID.canonicalPath, beforeID.info, beforeID.fileID)
			candDigest, hasLocator = readLocator(locatorFile, beforeID.canonicalPath, beforeID.info, beforeID.fileID)

			digest, readBytes, head, hashErr := hashOpenFileContext(ctx, srcFile, hooks, attempt)
			if hashErr != nil {
				_ = srcFile.Close()
				if ctx != nil && ctx.Err() != nil {
					return canceledReport(command, path, absPath, ctx.Err())
				}
				continue
			}
			if readBytes != beforeID.size || !checkOpenAndPathIdentity(srcFile, absPath, beforeID) {
				_ = srcFile.Close()
				continue
			}
			fastDigest = digest
			key := reportCacheKeyWithDeps(command, fastDigest, o, depState.deps, analyzer, loader)
			if key != "" {
				if cached, hitGen, ok := readVerifiedCachedReport(store.Dir(), fastDigest, key, analyzer, loader, o.SourceMap); ok {
					_ = srcFile.Close()
					cached.Input = schema.Input{
						Path:        path,
						AbsPath:     absPath,
						Size:        beforeID.size,
						Fingerprint: computeFingerprint(beforeID.size, beforeID.modTimeNano, head),
					}
					cached = deterministic(cached, o)
					reportPath := cacheReportPath(store.Dir(), fastDigest, key)
					if o.CacheStatus || o.SourceMap {
						cached.Cache = &schema.CacheInfo{
							Hit: true, Key: key, ProjectID: fastDigest, ReportPath: reportPath,
							AnalyzerVersion: analyzer, LoaderVersion: loader,
						}
					}
					if err := recordCacheHit(store.Dir(), fastDigest, key, hitGen); err != nil && o.CacheStatus {
						cached.AddDiagnostic("warning", "cache_meta", fmt.Sprintf("update cache metadata: %v", err))
					}
					if (!hasLocator || candDigest != fastDigest) && checkPathIdentityOnly(absPath, beforeID) {
						_ = writeLocator(locatorFile, beforeID, fastDigest)
					}
					return cached
				}
			}
			// Cache missed: rewind the opened handle so we snapshot from offset 0.
			if _, seekErr := srcFile.Seek(0, io.SeekStart); seekErr != nil {
				_ = srcFile.Close()
				continue
			}
		}

		// Copy into an immutable private temp snapshot while hashing chunks.
		snap, copyErr := copyToPrivateSnapshot(ctx, srcFile, path, absPath, beforeID, hooks, attempt)
		openStableAfterCopy := copyErr == nil && snap.Size == beforeID.size && checkOpenAndPathIdentity(srcFile, absPath, beforeID)
		_ = srcFile.Close()
		if copyErr != nil {
			if ctx != nil && ctx.Err() != nil {
				return canceledReport(command, path, absPath, ctx.Err())
			}
			continue
		}

		if !openStableAfterCopy || (fastDigest != "" && snap.Digest != fastDigest) {
			snap.Cleanup()
			continue
		}
		stableAfterCopy, verifyErr := verifyStableContent(ctx, absPath, beforeID, snap.Digest)
		if verifyErr != nil {
			snap.Cleanup()
			return canceledReport(command, path, absPath, verifyErr)
		}
		if !stableAfterCopy {
			snap.Cleanup()
			continue
		}

		// Execute analysis closure strictly against the immutable snapshot.
		runCtx := native.DetachArtifactCache(ctx)
		report := func() *schema.Report {
			defer snap.Cleanup()
			rep := run(runCtx, snap)
			if hooks != nil && hooks.onAfterAnalysis != nil {
				hooks.onAfterAnalysis(attempt)
			}
			scrubTempPath(rep, snap)
			return rep
		}()

		if report == nil {
			return nil
		}
		if ctx != nil && ctx.Err() != nil {
			if report.OK && report.Error == nil {
				return fail(report, schema.CodeTimeout, ctx.Err())
			}
			return report
		}
		if !report.OK || report.Error != nil {
			return report
		}

		if hooks != nil && hooks.onBeforePublish != nil {
			hooks.onBeforePublish(attempt)
		}
		if ctx != nil && ctx.Err() != nil {
			return fail(report, schema.CodeTimeout, ctx.Err())
		}

		// Re-verify stability (identity + bytes + explicit sidecars) before commit.
		stableBeforeCommit, commitVerifyErr := verifyStableContent(ctx, absPath, beforeID, snap.Digest)
		if commitVerifyErr != nil {
			return fail(report, schema.CodeTimeout, commitVerifyErr)
		}
		depsStable, depsErr := verifyDependenciesStable(ctx, depState)
		if depsErr != nil {
			return fail(report, schema.CodeTimeout, depsErr)
		}
		if !stableBeforeCommit || !depsStable {
			lastUnstableReport = report
			continue
		}

		key := reportCacheKeyWithDeps(command, snap.Digest, o, depState.deps, analyzer, loader)
		if key == "" {
			return report
		}
		missReason := cacheMissReason(store.Dir(), snap.Digest, key, analyzer, loader, o.Refresh, o.SourceMap)
		published, diagCode, pubErr := publishCachedReport(store.Dir(), snap.Digest, key, command, absPath, analyzer, loader, report, hooks)
		if pubErr != nil {
			report.AddDiagnostic("warning", diagCode, pubErr.Error())
			if o.CacheStatus || o.SourceMap {
				report.Cache = &schema.CacheInfo{
					Hit: false, Key: key, ProjectID: snap.Digest,
					AnalyzerVersion: analyzer, LoaderVersion: loader,
					Invalidated: o.Refresh, Reason: missReason,
				}
			}
			return report
		}

		reportPath := cacheReportPath(store.Dir(), snap.Digest, key)
		if published && checkPathIdentityOnly(absPath, beforeID) {
			loc := locatorPath(store.Dir(), beforeID.canonicalPath, beforeID.info, beforeID.fileID)
			if err := writeLocator(loc, beforeID, snap.Digest); err != nil {
				report.AddDiagnostic("warning", "cache_locator", fmt.Sprintf("write cache locator: %v", err))
			}
		}
		if o.CacheStatus || o.SourceMap {
			report.Cache = &schema.CacheInfo{
				Hit: false, Key: key, ProjectID: snap.Digest, ReportPath: reportPath,
				AnalyzerVersion: analyzer, LoaderVersion: loader,
				Invalidated: o.Refresh, Reason: missReason,
			}
		}
		return report
	}

	// Input kept changing across bounded retries: diagnose and skip cache publish.
	if lastUnstableReport == nil {
		lastUnstableReport = run(ctx, passthroughSnapshot(path))
	}
	if lastUnstableReport != nil {
		lastUnstableReport.AddDiagnostic("warning", "cache_unstable_input", "input file changed repeatedly during analysis; skipped cache publish")
		if o.CacheStatus || o.SourceMap {
			lastUnstableReport.Cache = &schema.CacheInfo{
				Hit: false, Reason: "input_unstable",
				AnalyzerVersion: analyzer, LoaderVersion: loader,
				Invalidated: o.Refresh,
			}
		}
	}
	return lastUnstableReport
}
