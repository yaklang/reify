package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/yaklang/yaklang/common/yak/reify/project"

	"github.com/yaklang/reify/schema"
)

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

// buildIdentity combines the module version, VCS commit and Go toolchain. A
// rebuild after a commit changes the key, so an old derived layer is never
// reused by new code.
func buildIdentity() string {
	identity := "unknown+" + runtime.Version()
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return identity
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
	identity = version + "+" + commit + "+" + runtime.Version()
	if modified {
		identity += "+dirty"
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
		case "Progress", "Timeout", "NoCache", "Refresh", "ProjectStore", "CacheStatus":
			continue
		}
		result[field.Name] = value.Field(index).Interface()
	}
	return result
}

func reportCacheKey(command, path string, info os.FileInfo, o Options, analyzer, loader string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	payload := struct {
		Schema          string
		Command         string
		Path            string
		Size            int64
		MTime           int64
		AnalyzerVersion string
		LoaderVersion   string
		Options         map[string]any
	}{
		Schema: cacheSchema, Command: command, Path: abs, Size: info.Size(),
		MTime: info.ModTime().UnixNano(), AnalyzerVersion: analyzer, LoaderVersion: loader,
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
	raw, err := json.MarshalIndent(&clone, "", "  ")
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

// cachedReport serves one native command from the sha256-keyed report cache. On
// a cold locator the service call and the content hash run in parallel, so the
// first answer is not delayed by a second pass over the image.
func cachedReport(ctx context.Context, command, path string, o Options, run func() *schema.Report) *schema.Report {
	o = mergeCacheOptions(ctx, o)
	if o.NoCache || command == "project" {
		return run()
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return run()
	}
	store, err := project.OpenStore(o.ProjectStore)
	if err != nil {
		return run()
	}
	analyzer, loader := AnalyzerVersion(), LoaderVersion()
	key := reportCacheKey(command, path, info, o, analyzer, loader)
	if key == "" {
		return run()
	}
	locator := locatorPath(store.Dir(), path, info)
	digest, indexed := readLocator(locator, info)
	var hashed chan string
	if !indexed {
		hashed = make(chan string, 1)
		go func() {
			value, _, err := project.HashFile(path)
			if err != nil {
				value = ""
			}
			hashed <- value
		}()
	} else if !o.Refresh {
		reportPath := filepath.Join(store.Dir(), "reports", digest, key+".json")
		if cached, ok := readCachedReport(reportPath); ok {
			if o.CacheStatus {
				cached.Cache = &schema.CacheInfo{
					Hit: true, Key: key, ProjectID: digest, ReportPath: reportPath,
					AnalyzerVersion: analyzer, LoaderVersion: loader,
				}
			}
			return cached
		}
	}
	report := run()
	if report == nil {
		return report
	}
	if !indexed {
		digest = <-hashed
		if digest == "" {
			return report
		}
		if err := writeLocator(locator, path, info, digest); err != nil {
			report.AddDiagnostic("warning", "cache_locator", fmt.Sprintf("write cache locator: %v", err))
		}
	}
	reportPath := filepath.Join(store.Dir(), "reports", digest, key+".json")
	if o.CacheStatus {
		report.Cache = &schema.CacheInfo{
			Hit: false, Key: key, ProjectID: digest, ReportPath: reportPath,
			AnalyzerVersion: analyzer, LoaderVersion: loader, Invalidated: o.Refresh,
		}
	}
	if report.OK && report.Error == nil {
		if err := writeCachedReport(reportPath, report); err != nil {
			report.AddDiagnostic("warning", "cache_write", fmt.Sprintf("write report cache: %v", err))
		}
	}
	return report
}
