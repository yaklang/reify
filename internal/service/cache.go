package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"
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
// normalized options. A rebuild changes the commit or Go version, so a stale
// analyzer can never answer from an older cache.
const (
	analyzerVersionEnv = "REIFY_ANALYZER_VERSION"
	loaderVersionEnv   = "REIFY_LOADER_VERSION"
	cacheSchema        = "reify-report-cache-v1"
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

// cacheOptionsKeyValue lists every option that changes the answer. Progress is
// a function and cannot be marshalled; Timeout, the cache switches and the
// store directory do not change the result.
func cacheOptionsKeyValue(o Options) map[string]any {
	value := reflect.ValueOf(o)
	kind := value.Type()
	result := make(map[string]any, kind.NumField())
	for index := 0; index < kind.NumField(); index++ {
		field := kind.Field(index)
		switch field.Name {
		case "Progress", "Timeout", "NoCache", "Refresh", "ProjectStore", "CacheStatus", "SourceMap", "TraceLine":
			continue
		}
		result[field.Name] = value.Field(index).Interface()
	}
	return result
}

// reportCacheKey keys a report by binary content digest, command, versions, and
// normalized options so copies or mtime bumps of the same binary share one
// cached report file under reports/<digest>/.
func reportCacheKey(command, digest string, o Options, analyzer, loader string) string {
	if digest == "" {
		return ""
	}
	payload := struct {
		Schema          string
		Command         string
		Digest          string
		AnalyzerVersion string
		LoaderVersion   string
		Options         map[string]any
	}{
		Schema: cacheSchema, Command: command, Digest: digest,
		AnalyzerVersion: analyzer, LoaderVersion: loader,
		Options: cacheOptionsKeyValue(o),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func readCachedReport(path string) (*schema.Report, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var report schema.Report
	if err := json.Unmarshal(raw, &report); err != nil {
		return nil, false
	}
	return &report, true
}

func writeCachedReport(path string, report *schema.Report) error {
	clone := *report
	clone.Cache = nil
	raw, err := json.Marshal(&clone)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".report-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

// cacheLocator remembers the sha256 of a file identified by its path, size and
// mtime. Hashing a large image is expensive, so the hot path reads this record
// instead. A stale record is harmless: the report file is keyed by the old
// digest and the next run adds a new one.
type cacheLocator struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
	Digest  string `json:"digest"`
}

// reportMeta is the sidecar that makes `project list` and `project stats`
// cheap: one small JSON per cached report records the binary path, the build
// versions that produced the entry, and how often the entry was served. The
// report file itself is never opened to build the inventory.
const reportMetaSchema = "reify-report-meta-v1"

type reportMeta struct {
	Schema          string `json:"schema"`
	Key             string `json:"key"`
	Command         string `json:"command,omitempty"`
	Path            string `json:"path,omitempty"`
	AnalyzerVersion string `json:"analyzer_version,omitempty"`
	LoaderVersion   string `json:"loader_version,omitempty"`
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

// writeReportMeta writes one sidecar through a temporary file so a concurrent
// reader never sees a partial record.
func writeReportMeta(path string, meta reportMeta) error {
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".meta-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

// recordCacheHit bumps the hit counter and the last-hit stamp. The write is
// best effort: a missing sidecar must never turn a cache hit into a failure.
func recordCacheHit(reportPath, key, command, sourcePath, analyzer, loader string) error {
	metaPath := reportMetaPath(reportPath)
	meta, ok := readReportMeta(metaPath)
	if !ok {
		meta = reportMeta{
			Schema: reportMetaSchema, Key: key, Command: command, Path: sourcePath,
			AnalyzerVersion: analyzer, LoaderVersion: loader, CreatedAt: time.Now().UnixMilli(),
		}
		if info, err := os.Stat(reportPath); err == nil {
			meta.ReportBytes = info.Size()
		}
	}
	meta.Hits++
	meta.LastHitAt = time.Now().UnixMilli()
	return writeReportMeta(metaPath, meta)
}

// writeReportSidecar records a freshly built entry. A refresh keeps the
// original creation time and the accumulated hit counter.
func writeReportSidecar(reportPath, key, command, sourcePath, analyzer, loader string) error {
	metaPath := reportMetaPath(reportPath)
	previous, ok := readReportMeta(metaPath)
	meta := reportMeta{
		Schema: reportMetaSchema, Key: key, Command: command, Path: sourcePath,
		AnalyzerVersion: analyzer, LoaderVersion: loader, CreatedAt: time.Now().UnixMilli(),
	}
	if ok {
		meta.CreatedAt = previous.CreatedAt
		meta.Hits = previous.Hits
		meta.LastHitAt = previous.LastHitAt
	}
	if info, err := os.Stat(reportPath); err == nil {
		meta.ReportBytes = info.Size()
	}
	return writeReportMeta(metaPath, meta)
}

// cacheMissReason compares the requested key with the entries already stored
// for the same binary. It distinguishes an empty cache from a version change
// and from the same build with different options.
func cacheMissReason(storeDir, digest, key, analyzer, loader string, refresh bool) string {
	if refresh {
		return "refresh"
	}
	if digest == "" {
		return "no_cache"
	}
	dir := filepath.Join(storeDir, "reports", digest)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "no_cache"
	}
	metas := make(map[string]reportMeta)
	reports := make(map[string]bool)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		if strings.HasSuffix(name, ".meta.json") {
			if meta, ok := readReportMeta(filepath.Join(dir, name)); ok {
				metas[meta.Key] = meta
			}
			continue
		}
		reports[strings.TrimSuffix(name, ".json")] = true
	}
	same, other, otherKey := 0, 0, false
	for _, meta := range metas {
		if meta.AnalyzerVersion == analyzer && meta.LoaderVersion == loader {
			same++
			if meta.Key != key {
				otherKey = true
			}
			continue
		}
		other++
	}
	// A report without a sidecar has no recorded version. Treat it like an
	// entry from another build: it must not be reused.
	for reportKey := range reports {
		if _, ok := metas[reportKey]; !ok {
			other++
		}
	}
	switch {
	case same > 0 && otherKey:
		return "options_changed"
	case other > 0:
		return "versions_changed"
	default:
		return "no_cache"
	}
}

func locatorPath(storeDir, path string, info os.FileInfo) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%d", filepath.Clean(path), info.Size(), info.ModTime().UnixNano())))
	return filepath.Join(storeDir, "reports", "index", hex.EncodeToString(sum[:])+".json")
}

func readLocator(path string, info os.FileInfo) (string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var locator cacheLocator
	if err := json.Unmarshal(raw, &locator); err != nil {
		return "", false
	}
	if locator.Digest == "" || locator.Size != info.Size() || locator.ModTime != info.ModTime().UnixNano() {
		return "", false
	}
	return locator.Digest, true
}

func writeLocator(path, file string, info os.FileInfo, digest string) error {
	raw, err := json.Marshal(cacheLocator{Path: file, Size: info.Size(), ModTime: info.ModTime().UnixNano(), Digest: digest})
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".locator-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, path)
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

// cachedReport serves one native command from the sha256-keyed report cache. On
// a cold locator the service call and the content hash run in parallel, so the
// first answer is not delayed by a second pass over the image.
func cachedReport(ctx context.Context, command, path string, o Options, run func() *schema.Report) *schema.Report {
	o = mergeCacheOptions(ctx, o)
	if command == "project" {
		return run()
	}
	if o.NoCache {
		report := run()
		if o.CacheStatus && report != nil {
			report.Cache = &schema.CacheInfo{Hit: false, Reason: "cache_disabled"}
		}
		return report
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return run()
	}
	store, err := project.OpenStore(o.ProjectStore)
	if err != nil {
		return run()
	}
	abs, absErr := filepath.Abs(path)
	if absErr != nil {
		abs = path
	}
	analyzer, loader := AnalyzerVersion(), LoaderVersion()
	locator := locatorPath(store.Dir(), path, info)
	digest, indexed := readLocator(locator, info)
	key := ""
	var hashed chan string
	var cancelHash context.CancelFunc
	if !indexed {
		var hashCtx context.Context
		hashCtx, cancelHash = context.WithCancel(ctx)
		hashed = make(chan string, 1)
		go func() {
			value, hashErr := hashFileContext(hashCtx, path)
			if hashErr != nil {
				value = ""
			}
			hashed <- value
		}()
		defer func() {
			cancelHash()
			if hashed != nil {
				<-hashed
			}
		}()
	} else {
		key = reportCacheKey(command, digest, o, analyzer, loader)
		if key != "" && !o.Refresh {
			reportPath := filepath.Join(store.Dir(), "reports", digest, key+".json")
			// A report is reusable only when its sidecar names the same build. A
			// report without a sidecar has no recorded version, so it is a version
			// mismatch and must never be served.
			meta, metaOK := readReportMeta(reportMetaPath(reportPath))
			if metaOK && meta.Key == key && meta.AnalyzerVersion == analyzer && meta.LoaderVersion == loader {
				if cached, ok := readCachedReport(reportPath); ok {
					// A cache entry written before the sourcemap layer has no map.
					// A caller that asked for one must get a real rebuild, and the
					// rebuild rewrites the same key with the map.
					if !o.SourceMap || (cached.SourceMap != nil && cached.SourceMap.Available) {
						if input, descErr := describe(path); descErr == nil {
							cached.Input = input
						}
						cached = deterministic(cached, o)
						if o.CacheStatus || o.SourceMap {
							cached.Cache = &schema.CacheInfo{
								Hit: true, Key: key, ProjectID: digest, ReportPath: reportPath,
								AnalyzerVersion: analyzer, LoaderVersion: loader,
							}
						}
						if err := recordCacheHit(reportPath, key, command, abs, analyzer, loader); err != nil && o.CacheStatus {
							cached.AddDiagnostic("warning", "cache_meta", fmt.Sprintf("update cache metadata: %v", err))
						}
						return cached
					}
				}
			}
		}
	}
	report := run()
	if report == nil {
		return report
	}
	if !report.OK || report.Error != nil || (ctx != nil && ctx.Err() != nil) {
		return report
	}
	if !indexed {
		digest = <-hashed
		hashed = nil
		if digest == "" {
			return report
		}
		if err := writeLocator(locator, path, info, digest); err != nil {
			report.AddDiagnostic("warning", "cache_locator", fmt.Sprintf("write cache locator: %v", err))
		}
		key = reportCacheKey(command, digest, o, analyzer, loader)
	}
	if key == "" {
		return report
	}
	reportPath := filepath.Join(store.Dir(), "reports", digest, key+".json")
	if o.CacheStatus || o.SourceMap {
		report.Cache = &schema.CacheInfo{
			Hit: false, Key: key, ProjectID: digest, ReportPath: reportPath,
			AnalyzerVersion: analyzer, LoaderVersion: loader, Invalidated: o.Refresh,
			Reason: cacheMissReason(store.Dir(), digest, key, analyzer, loader, o.Refresh),
		}
	}
	if report.OK && report.Error == nil {
		if err := writeCachedReport(reportPath, report); err != nil {
			report.AddDiagnostic("warning", "cache_write", fmt.Sprintf("write report cache: %v", err))
		} else if err := writeReportSidecar(reportPath, key, command, abs, analyzer, loader); err != nil && o.CacheStatus {
			report.AddDiagnostic("warning", "cache_meta", fmt.Sprintf("write cache metadata: %v", err))
		}
	}
	return report
}
