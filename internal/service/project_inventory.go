package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yaklang/yaklang/common/yak/reify/project"

	"github.com/yaklang/reify/schema"
)

// The report cache stores one JSON answer per binary and query key under
// <store>/reports/<sha256>/<key>.json. A sidecar next to each report records the
// binary path, the build versions and the hit counters, so the project
// inventory never reads a report body. Project databases under <store>/<id>.sqlite
// are merged into the same rows.

// cacheEntry is one cached report and its sidecar metadata.
type cacheEntry struct {
	Key             string
	Command         string
	Path            string
	Bytes           int64
	AnalyzerVersion string
	LoaderVersion   string
	CreatedAt       int64
	LastHitAt       int64
	Hits            int64
	Legacy          bool
}

// cacheBinary aggregates every cached report of one binary sha256.
type cacheBinary struct {
	Digest        string
	Entries       []cacheEntry
	Bytes         int64
	LegacyEntries int
	LegacyBytes   int64
	Path          string
	Created       int64
	LastUsed      int64
}

// cacheVersionGroup is one analyzer/loader pair and the entries it produced.
type cacheVersionGroup struct {
	AnalyzerVersion string `json:"analyzer_version"`
	LoaderVersion   string `json:"loader_version"`
	Binaries        int    `json:"binaries"`
	Entries         int    `json:"entries"`
	Bytes           int64  `json:"bytes"`
	binaries        map[string]bool
}

// cacheInventory is the on-disk report cache, scanned without hashing any
// binary and without opening any report body.
type cacheInventory struct {
	Binaries map[string]*cacheBinary
	Groups   []cacheVersionGroup
	Entries  int
	Bytes    int64
}

func isDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		switch {
		case char >= '0' && char <= '9':
		case char >= 'a' && char <= 'f':
		default:
			return false
		}
	}
	return true
}

func scanCacheInventory(storeDir string) (*cacheInventory, error) {
	inventory := &cacheInventory{Binaries: map[string]*cacheBinary{}}
	root := filepath.Join(storeDir, "reports")
	dirs, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return inventory, nil
		}
		return nil, fmt.Errorf("reify project: scan report cache: %w", err)
	}
	groups := map[string]*cacheVersionGroup{}
	for _, dir := range dirs {
		name := strings.ToLower(dir.Name())
		if !dir.IsDir() || !isDigest(name) {
			continue
		}
		dirPath := filepath.Join(root, dir.Name())
		files, err := os.ReadDir(dirPath)
		if err != nil {
			return nil, fmt.Errorf("reify project: scan report cache %s: %w", dirPath, err)
		}
		metas := make(map[string]reportMeta)
		metaBytes := make(map[string]int64)
		for _, file := range files {
			if file.IsDir() || !strings.HasSuffix(file.Name(), ".meta.json") {
				continue
			}
			meta, ok := readReportMeta(filepath.Join(dirPath, file.Name()))
			if !ok {
				continue
			}
			metas[meta.Key] = meta
			if info, err := file.Info(); err == nil {
				metaBytes[meta.Key] = info.Size()
			}
		}
		binary := &cacheBinary{Digest: name}
		for _, file := range files {
			fileName := file.Name()
			if file.IsDir() || !strings.HasSuffix(fileName, ".json") || strings.HasSuffix(fileName, ".meta.json") {
				continue
			}
			key := strings.TrimSuffix(fileName, ".json")
			if !isDigest(key) {
				continue
			}
			info, err := file.Info()
			if err != nil {
				continue
			}
			entry := cacheEntry{Key: key, Bytes: info.Size(), CreatedAt: info.ModTime().UnixMilli(), Legacy: true}
			if meta, ok := metas[key]; ok {
				entry.Legacy = meta.AnalyzerVersion == "" || meta.LoaderVersion == "" ||
					meta.Schema != reportMetaSchema || meta.CacheSchema != cacheSchema
				entry.Command = meta.Command
				entry.Path = meta.Path
				entry.AnalyzerVersion = meta.AnalyzerVersion
				entry.LoaderVersion = meta.LoaderVersion
				entry.LastHitAt = meta.LastHitAt
				entry.Hits = meta.Hits
				if meta.CreatedAt > 0 {
					entry.CreatedAt = meta.CreatedAt
				}
			}
			binary.Entries = append(binary.Entries, entry)
		}
		if len(binary.Entries) == 0 {
			continue
		}
		sort.Slice(binary.Entries, func(i, j int) bool { return binary.Entries[i].Key < binary.Entries[j].Key })
		bestPath := int64(-1)
		for _, entry := range binary.Entries {
			size := entry.Bytes + metaBytes[entry.Key]
			binary.Bytes += size
			if entry.Legacy {
				binary.LegacyEntries++
				binary.LegacyBytes += size
			}
			last := entry.CreatedAt
			if entry.LastHitAt > last {
				last = entry.LastHitAt
			}
			if last > binary.LastUsed {
				binary.LastUsed = last
			}
			if entry.CreatedAt > 0 && (binary.Created == 0 || entry.CreatedAt < binary.Created) {
				binary.Created = entry.CreatedAt
			}
			if entry.Path != "" && last >= bestPath {
				bestPath = last
				binary.Path = entry.Path
			}
			groupKey := versionLabel(entry.AnalyzerVersion) + "\x00" + versionLabel(entry.LoaderVersion)
			group := groups[groupKey]
			if group == nil {
				group = &cacheVersionGroup{
					AnalyzerVersion: versionLabel(entry.AnalyzerVersion),
					LoaderVersion:   versionLabel(entry.LoaderVersion),
					binaries:        map[string]bool{},
				}
				groups[groupKey] = group
			}
			group.Entries++
			group.Bytes += entry.Bytes + metaBytes[entry.Key]
			group.binaries[name] = true
		}
		inventory.Binaries[name] = binary
		inventory.Entries += len(binary.Entries)
		inventory.Bytes += binary.Bytes
	}
	for _, group := range groups {
		group.Binaries = len(group.binaries)
		inventory.Groups = append(inventory.Groups, *group)
	}
	sort.Slice(inventory.Groups, func(i, j int) bool {
		if inventory.Groups[i].AnalyzerVersion != inventory.Groups[j].AnalyzerVersion {
			return inventory.Groups[i].AnalyzerVersion < inventory.Groups[j].AnalyzerVersion
		}
		return inventory.Groups[i].LoaderVersion < inventory.Groups[j].LoaderVersion
	})
	return inventory, nil
}

func versionLabel(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}

// projectInventoryRow is one binary in `project list` and `project stats`. It
// merges the explicit project database with the cached reports of the same
// sha256, so a binary appears once whether or not `project create` ran.
type projectInventoryRow struct {
	ProjectID        string   `json:"project_id"`
	Explicit         bool     `json:"explicit"`
	SourcePath       string   `json:"source_path,omitempty"`
	Filename         string   `json:"filename,omitempty"`
	Format           string   `json:"format,omitempty"`
	Architecture     string   `json:"architecture,omitempty"`
	DatabasePath     string   `json:"database_path,omitempty"`
	DatabaseBytes    int64    `json:"database_bytes"`
	ReportEntries    int      `json:"report_entries"`
	ReportBytes      int64    `json:"report_bytes"`
	TotalBytes       int64    `json:"total_bytes"`
	LegacyEntries    int      `json:"legacy_entries"`
	LegacyBytes      int64    `json:"legacy_bytes"`
	Reason           string   `json:"reason,omitempty"`
	Commands         []string `json:"commands"`
	AnalyzerVersions []string `json:"analyzer_versions"`
	LoaderVersions   []string `json:"loader_versions"`
	CreatedAt        string   `json:"created_at,omitempty"`
	LastUsedAt       string   `json:"last_used_at,omitempty"`
	createdMillis    int64
	usedMillis       int64
}

func projectInventoryRows(inventory *cacheInventory, summaries []project.ProjectSummary) []projectInventoryRow {
	rows := map[string]*projectInventoryRow{}
	rowFor := func(id string) *projectInventoryRow {
		id = strings.ToLower(strings.TrimSpace(id))
		row := rows[id]
		if row == nil {
			row = &projectInventoryRow{ProjectID: id, Commands: []string{}, AnalyzerVersions: []string{}, LoaderVersions: []string{}}
			rows[id] = row
		}
		return row
	}
	for _, summary := range summaries {
		row := rowFor(summary.ProjectID)
		row.Explicit = true
		row.SourcePath = summary.Binary.SourcePath
		row.Filename = summary.Binary.Filename
		row.Format = summary.Binary.Format
		row.Architecture = summary.Binary.Architecture
		row.DatabasePath = summary.DatabasePath
		row.DatabaseBytes = summary.DatabaseBytes
		if created := summary.CreatedAt.UnixMilli(); created > 0 && (row.createdMillis == 0 || created < row.createdMillis) {
			row.createdMillis = created
		}
		if imported := summary.Binary.ImportedAt.UnixMilli(); imported > row.usedMillis {
			row.usedMillis = imported
		}
	}
	for id, binary := range inventory.Binaries {
		row := rowFor(id)
		row.ReportEntries += len(binary.Entries)
		row.ReportBytes += binary.Bytes
		row.LegacyEntries += binary.LegacyEntries
		row.LegacyBytes += binary.LegacyBytes
		if row.SourcePath == "" {
			row.SourcePath = binary.Path
		}
		if binary.LastUsed > row.usedMillis {
			row.usedMillis = binary.LastUsed
		}
		if binary.Created > 0 && (row.createdMillis == 0 || binary.Created < row.createdMillis) {
			row.createdMillis = binary.Created
		}
		analyzers := map[string]bool{}
		loaders := map[string]bool{}
		commands := map[string]bool{}
		for _, entry := range binary.Entries {
			analyzers[versionLabel(entry.AnalyzerVersion)] = true
			loaders[versionLabel(entry.LoaderVersion)] = true
			if entry.Command != "" {
				commands[entry.Command] = true
			}
		}
		row.AnalyzerVersions = mergeKeys(row.AnalyzerVersions, analyzers)
		row.LoaderVersions = mergeKeys(row.LoaderVersions, loaders)
		row.Commands = mergeKeys(row.Commands, commands)
	}
	result := make([]projectInventoryRow, 0, len(rows))
	for _, row := range rows {
		row.TotalBytes = row.DatabaseBytes + row.ReportBytes
		row.CreatedAt = formatMillis(row.createdMillis)
		row.LastUsedAt = formatMillis(row.usedMillis)
		if row.LegacyEntries > 0 {
			// Legacy entries have no recorded analyzer/loader version, so a
			// normal command can never use them. Say why they are dead weight.
			row.Reason = "legacy"
		}
		result = append(result, *row)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].usedMillis != result[j].usedMillis {
			return result[i].usedMillis > result[j].usedMillis
		}
		return result[i].ProjectID < result[j].ProjectID
	})
	return result
}

func mergeKeys(current []string, extra map[string]bool) []string {
	seen := make(map[string]bool, len(current)+len(extra))
	result := make([]string, 0, len(current)+len(extra))
	for _, value := range current {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	for value := range extra {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	sort.Strings(result)
	return result
}

func formatMillis(millis int64) string {
	if millis <= 0 {
		return ""
	}
	return time.UnixMilli(millis).UTC().Format(time.RFC3339)
}

func projectInventoryTotal(rows []projectInventoryRow) int64 {
	var total int64
	for _, row := range rows {
		total += row.TotalBytes
	}
	return total
}

func legacyTotals(rows []projectInventoryRow) (binaries, entries int, bytes int64) {
	for _, row := range rows {
		if row.LegacyEntries == 0 {
			continue
		}
		binaries++
		entries += row.LegacyEntries
		bytes += row.LegacyBytes
	}
	return binaries, entries, bytes
}

func pageWindow[T any](items []T, offset, limit int) []T {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(items) {
		return nil
	}
	items = items[offset:]
	if limit < 0 {
		return items
	}
	if limit == 0 {
		limit = 200
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return items
}

func pageLimit(limit int) int {
	if limit == 0 {
		return 200
	}
	return limit
}

func loadProjectInventory(ctx context.Context, o Options) (*project.Store, *cacheInventory, []project.ProjectSummary, error) {
	store, err := project.OpenStore(o.ProjectStore)
	if err != nil {
		return nil, nil, nil, err
	}
	inventory, err := scanCacheInventory(store.Dir())
	if err != nil {
		return nil, nil, nil, err
	}
	summaries, err := store.List(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	return store, inventory, summaries, nil
}

// ProjectList lists every binary in one store: the explicit project databases
// and the binaries only the report cache knows.
func ProjectList(ctx context.Context, o Options) *schema.Report {
	o = mergeCacheOptions(ctx, o)
	report := projectReport()
	store, inventory, summaries, err := loadProjectInventory(ctx, o)
	if err != nil {
		return projectFail(report, err)
	}
	rows := projectInventoryRows(inventory, summaries)
	page := pageWindow(rows, o.ProjectOffset, o.ProjectLimit)
	report.Projects = make([]map[string]any, 0, len(page))
	for _, row := range page {
		report.Projects = append(report.Projects, projectMap(row))
	}
	report.Project = map[string]any{"store": store.Dir()}
	report.Stats.ProjectsTotal = len(rows)
	report.Stats.ProjectBytes = projectInventoryTotal(rows)
	report.Stats.ReportEntries = inventory.Entries
	report.Stats.ReportBytes = inventory.Bytes
	report.Stats.Total = len(rows)
	report.Stats.Returned = len(page)
	report.Stats.Limit = pageLimit(o.ProjectLimit)
	if len(page) < len(rows) {
		report.MarkTruncated("projects")
	}
	if o.Deterministic {
		zeroProjectTiming(report.Projects)
	}
	return report
}

// ProjectStats reports one project when an id is given, and the whole store
// otherwise: total size, entry count, version groups and the recent binaries.
func ProjectStats(ctx context.Context, o Options) *schema.Report {
	o = mergeCacheOptions(ctx, o)
	if strings.TrimSpace(o.ProjectID) != "" {
		return projectStatsOne(ctx, o)
	}
	report := projectReport()
	store, inventory, summaries, err := loadProjectInventory(ctx, o)
	if err != nil {
		return projectFail(report, err)
	}
	rows := projectInventoryRows(inventory, summaries)
	page := pageWindow(rows, o.ProjectOffset, o.ProjectLimit)
	var databaseBytes int64
	for _, summary := range summaries {
		databaseBytes += summary.DatabaseBytes
	}
	binaries := make([]map[string]any, 0, len(page))
	for _, row := range page {
		binaries = append(binaries, projectMap(row))
	}
	versions := make([]map[string]any, 0, len(inventory.Groups))
	for _, group := range inventory.Groups {
		versions = append(versions, projectMap(group))
	}
	legacyBinaries, legacyEntries, legacyBytes := legacyTotals(rows)
	report.Project = map[string]any{
		"store":           store.Dir(),
		"binary_count":    len(rows),
		"report_count":    inventory.Entries,
		"report_bytes":    inventory.Bytes,
		"project_bytes":   databaseBytes,
		"total_bytes":     inventory.Bytes + databaseBytes,
		"legacy_binaries": legacyBinaries,
		"legacy_entries":  legacyEntries,
		"legacy_bytes":    legacyBytes,
		"versions":        versions,
		"binaries":        binaries,
	}
	report.Stats.ProjectsTotal = len(rows)
	report.Stats.ProjectBytes = inventory.Bytes + databaseBytes
	report.Stats.ReportEntries = inventory.Entries
	report.Stats.ReportBytes = inventory.Bytes
	report.Stats.Total = len(rows)
	report.Stats.Returned = len(page)
	report.Stats.Limit = pageLimit(o.ProjectLimit)
	if len(page) < len(rows) {
		report.MarkTruncated("binaries")
	}
	if o.Deterministic {
		zeroProjectTiming(report.Project)
	}
	return report
}

func parseByteSize(text string) (int64, error) {
	value := strings.TrimSpace(strings.ToUpper(text))
	if value == "" {
		return 0, nil
	}
	units := []struct {
		suffix     string
		multiplier int64
	}{
		{"KIB", 1 << 10}, {"MIB", 1 << 20}, {"GIB", 1 << 30}, {"TIB", 1 << 40},
		{"KB", 1 << 10}, {"MB", 1 << 20}, {"GB", 1 << 30}, {"TB", 1 << 40},
		{"K", 1 << 10}, {"M", 1 << 20}, {"G", 1 << 30}, {"T", 1 << 40},
		{"B", 1},
	}
	for _, unit := range units {
		if !strings.HasSuffix(value, unit.suffix) {
			continue
		}
		number := strings.TrimSpace(strings.TrimSuffix(value, unit.suffix))
		parsed, err := strconv.ParseFloat(number, 64)
		if err != nil || parsed < 0 {
			return 0, fmt.Errorf("invalid --max-size %q (want a byte count such as 2GB)", text)
		}
		return int64(parsed * float64(unit.multiplier)), nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 0 {
		return 0, fmt.Errorf("invalid --max-size %q (want a byte count such as 2GB)", text)
	}
	return parsed, nil
}

func parseAge(text string) (time.Duration, error) {
	value := strings.TrimSpace(strings.ToLower(text))
	if value == "" {
		return 0, nil
	}
	units := []struct {
		suffix     string
		multiplier time.Duration
	}{
		{"d", 24 * time.Hour},
		{"w", 7 * 24 * time.Hour},
	}
	for _, unit := range units {
		if !strings.HasSuffix(value, unit.suffix) {
			continue
		}
		number := strings.TrimSuffix(value, unit.suffix)
		parsed, err := strconv.ParseFloat(number, 64)
		if err != nil || parsed < 0 {
			return 0, fmt.Errorf("invalid --older-than %q (want 7d, 24h or 30m)", text)
		}
		return time.Duration(parsed * float64(unit.multiplier)), nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration < 0 {
		return 0, fmt.Errorf("invalid --older-than %q (want 7d, 24h or 30m)", text)
	}
	return duration, nil
}

type projectGCPlan struct {
	row    projectInventoryRow
	reason string
}

func planProjectGC(rows []projectInventoryRow, o Options, maxBytes int64, olderThan time.Duration, now time.Time) ([]projectGCPlan, error) {
	if id := strings.ToLower(strings.TrimSpace(o.ProjectID)); id != "" {
		for _, row := range rows {
			if row.ProjectID == id {
				return []projectGCPlan{{row: row, reason: "selected"}}, nil
			}
		}
		return nil, fmt.Errorf("%w: %s (no project database and no cached report)", project.ErrProjectNotFound, id)
	}
	var plans []projectGCPlan
	selected := map[string]bool{}
	if olderThan > 0 {
		cutoff := now.Add(-olderThan).UnixMilli()
		for _, row := range rows {
			if row.usedMillis > 0 && row.usedMillis < cutoff {
				plans = append(plans, projectGCPlan{row: row, reason: "expired"})
				selected[row.ProjectID] = true
			}
		}
	}
	if maxBytes > 0 {
		remaining := projectInventoryTotal(rows)
		for _, plan := range plans {
			remaining -= plan.row.TotalBytes
		}
		var legacyRows, currentRows []projectInventoryRow
		for _, row := range rows {
			if selected[row.ProjectID] {
				continue
			}
			if row.LegacyEntries > 0 {
				legacyRows = append(legacyRows, row)
				continue
			}
			currentRows = append(currentRows, row)
		}
		byAge := func(items []projectInventoryRow) {
			sort.Slice(items, func(i, j int) bool {
				if items[i].usedMillis != items[j].usedMillis {
					return items[i].usedMillis < items[j].usedMillis
				}
				return items[i].ProjectID < items[j].ProjectID
			})
		}
		byAge(legacyRows)
		byAge(currentRows)
		evict := func(items []projectInventoryRow, reason string) {
			for _, row := range items {
				if remaining <= maxBytes {
					return
				}
				plans = append(plans, projectGCPlan{row: row, reason: reason})
				remaining -= row.TotalBytes
			}
		}
		evict(legacyRows, "legacy")
		evict(currentRows, "max_size")
	}
	return plans, nil
}

func removeFileWithSize(path string, apply bool) (int64, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0, false
	}
	if apply {
		if err := os.Remove(path); err != nil {
			return 0, false
		}
	}
	return info.Size(), true
}

func removeTreeWithSize(path string, apply bool) (int64, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return 0, false
	}
	var total int64
	_ = filepath.WalkDir(path, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	if apply {
		if err := os.RemoveAll(path); err != nil {
			return 0, false
		}
	}
	return total, true
}

// locatorFilesForDigest lists the path/size/mtime locators that point at one
// binary. They are cheap JSON records, so a targeted cleanup can drop them.
func locatorFilesForDigest(storeDir, digest string) []string {
	var paths []string
	for _, sub := range []string{"index", locatorDirName} {
		dir := filepath.Join(storeDir, "reports", sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var locator cacheLocator
			if json.Unmarshal(raw, &locator) == nil && locator.Digest == digest {
				paths = append(paths, path)
			}
		}
	}
	return paths
}

// removeProjectBinary deletes the project database, the cached reports and the
// locators of one binary. It reports the bytes it removed, or would remove when
// apply is false.
func removeProjectBinary(storeDir string, plan projectGCPlan, apply bool) (map[string]any, int64) {
	digest := plan.row.ProjectID
	databasePath := filepath.Join(storeDir, digest+".sqlite")
	databaseBytes, databaseGone := removeFileWithSize(databasePath, apply)
	for _, suffix := range []string{"-wal", "-shm", ".lock"} {
		size, gone := removeFileWithSize(databasePath+suffix, apply)
		databaseBytes += size
		databaseGone = databaseGone || gone
	}
	reportBytes, reportsGone := removeTreeWithSize(filepath.Join(storeDir, "reports", digest), apply)
	var locatorBytes int64
	locatorsRemoved := 0
	for _, path := range locatorFilesForDigest(storeDir, digest) {
		size, gone := removeFileWithSize(path, apply)
		locatorBytes += size
		if gone {
			locatorsRemoved++
		}
	}
	entry := map[string]any{
		"project_id":     digest,
		"source_path":    plan.row.SourcePath,
		"reason":         plan.reason,
		"database_bytes": databaseBytes,
		"report_bytes":   reportBytes,
		"locator_bytes":  locatorBytes,
		"locators":       locatorsRemoved,
		"bytes":          databaseBytes + reportBytes + locatorBytes,
		"found":          databaseGone || reportsGone,
	}
	return entry, databaseBytes + reportBytes + locatorBytes
}

func cleanupStagingFiles(storeDir string, apply bool, now time.Time) ([]map[string]any, int64) {
	entries, err := os.ReadDir(storeDir)
	if err != nil {
		return nil, 0
	}
	cutoff := now.Add(-time.Hour)
	removed := make([]map[string]any, 0)
	var freed int64
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.Contains(name, ".sqlite.building.") {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		size, gone := removeFileWithSize(filepath.Join(storeDir, name), apply)
		if !gone {
			continue
		}
		removed = append(removed, map[string]any{"path": filepath.Join(storeDir, name), "reason": "staging", "bytes": size})
		freed += size
	}
	return removed, freed
}

// ProjectGC removes binaries selected by age or by a size budget. A dry run is
// the safe default: only --dry-run=false deletes files.
func ProjectGC(ctx context.Context, o Options) *schema.Report {
	o = mergeCacheOptions(ctx, o)
	report := projectReport()
	maxBytes, err := parseByteSize(o.ProjectMaxSize)
	if err != nil {
		return projectUsageFail(report, err)
	}
	olderThan, err := parseAge(o.ProjectOlderThan)
	if err != nil {
		return projectUsageFail(report, err)
	}
	store, inventory, summaries, err := loadProjectInventory(ctx, o)
	if err != nil {
		return projectFail(report, err)
	}
	rows := projectInventoryRows(inventory, summaries)
	now := time.Now()
	plans, err := planProjectGC(rows, o, maxBytes, olderThan, now)
	if err != nil {
		return projectFail(report, err)
	}
	apply := !o.ProjectDryRun
	removed := make([]map[string]any, 0, len(plans))
	var freed int64
	for _, plan := range plans {
		entry, size := removeProjectBinary(store.Dir(), plan, apply)
		removed = append(removed, entry)
		freed += size
	}
	if strings.TrimSpace(o.ProjectID) == "" {
		staging, stagingBytes := cleanupStagingFiles(store.Dir(), apply, now)
		removed = append(removed, staging...)
		freed += stagingBytes
	}
	remaining := len(rows) - len(plans)
	remainingBytes := projectInventoryTotal(rows)
	remainingEntries := inventory.Entries
	remainingReportBytes := inventory.Bytes
	remainingLegacyBinaries, remainingLegacyEntries, remainingLegacyBytes := legacyTotals(rows)
	for _, plan := range plans {
		remainingBytes -= plan.row.TotalBytes
		remainingEntries -= plan.row.ReportEntries
		remainingReportBytes -= plan.row.ReportBytes
		if plan.row.LegacyEntries > 0 {
			remainingLegacyBinaries--
		}
		remainingLegacyEntries -= plan.row.LegacyEntries
		remainingLegacyBytes -= plan.row.LegacyBytes
	}
	if apply {
		store, inventory, summaries, err = loadProjectInventory(ctx, o)
		if err != nil {
			return projectFail(report, err)
		}
		rows = projectInventoryRows(inventory, summaries)
		remaining = len(rows)
		remainingBytes = projectInventoryTotal(rows)
		remainingEntries = inventory.Entries
		remainingReportBytes = inventory.Bytes
		remainingLegacyBinaries, remainingLegacyEntries, remainingLegacyBytes = legacyTotals(rows)
	}
	if remainingEntries < 0 {
		remainingEntries = 0
	}
	if remainingReportBytes < 0 {
		remainingReportBytes = 0
	}
	if remainingLegacyBinaries < 0 {
		remainingLegacyBinaries = 0
	}
	if remainingLegacyEntries < 0 {
		remainingLegacyEntries = 0
	}
	if remainingLegacyBytes < 0 {
		remainingLegacyBytes = 0
	}
	report.Project = map[string]any{
		"store":           store.Dir(),
		"dry_run":         o.ProjectDryRun,
		"max_size":        o.ProjectMaxSize,
		"max_bytes":       maxBytes,
		"older_than":      o.ProjectOlderThan,
		"older_than_ms":   olderThan.Milliseconds(),
		"removed":         removed,
		"projects":        remaining,
		"report_entries":  remainingEntries,
		"report_bytes":    remainingReportBytes,
		"project_bytes":   remainingBytes - remainingReportBytes,
		"total_bytes":     remainingBytes,
		"legacy_binaries": remainingLegacyBinaries,
		"legacy_entries":  remainingLegacyEntries,
		"legacy_bytes":    remainingLegacyBytes,
		"freed_bytes":     freed,
	}
	report.Stats.ProjectsTotal = remaining
	report.Stats.ProjectBytes = remainingBytes
	report.Stats.ReportEntries = remainingEntries
	report.Stats.ReportBytes = remainingReportBytes
	report.Stats.Total = len(rows)
	report.Stats.Returned = len(removed)
	report.Stats.Limit = pageLimit(o.ProjectLimit)
	if o.Deterministic {
		zeroProjectTiming(report.Project)
	}
	return report
}

// resolveProjectBinary accepts a sha256 or a path. A path is hashed with the
// same function the cache locator uses.
func resolveProjectBinary(reference string) (string, error) {
	value := strings.TrimSpace(reference)
	if value == "" {
		return "", fmt.Errorf("project clear requires --binary <sha256|path>")
	}
	lower := strings.ToLower(value)
	if isDigest(lower) {
		return lower, nil
	}
	absolute, err := filepath.Abs(value)
	if err != nil {
		return "", fmt.Errorf("reify project: resolve --binary: %w", err)
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return "", fmt.Errorf("reify project: resolve --binary: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("reify project: --binary path %s is not a regular file", absolute)
	}
	digest, _, err := project.HashFile(absolute)
	if err != nil {
		return "", fmt.Errorf("reify project: hash --binary: %w", err)
	}
	return digest, nil
}

// ProjectClear deletes every cached artefact of one binary. Unlike gc it always
// applies and never touches another binary.
func ProjectClear(ctx context.Context, o Options) *schema.Report {
	o = mergeCacheOptions(ctx, o)
	report := projectReport()
	digest, err := resolveProjectBinary(o.ProjectBinary)
	if err != nil {
		return projectFail(report, err)
	}
	store, err := project.OpenStore(o.ProjectStore)
	if err != nil {
		return projectFail(report, err)
	}
	databasePath := filepath.Join(store.Dir(), digest+".sqlite")
	removed := make([]map[string]any, 0)
	var freed int64
	add := func(kind, path string, size int64, gone bool) {
		if !gone {
			return
		}
		removed = append(removed, map[string]any{"path": path, "kind": kind, "bytes": size})
		freed += size
	}
	for _, suffix := range []string{"", "-wal", "-shm", ".lock"} {
		path := databasePath + suffix
		size, gone := removeFileWithSize(path, true)
		add("project", path, size, gone)
	}
	reportsPath := filepath.Join(store.Dir(), "reports", digest)
	reportBytes, reportsGone := removeTreeWithSize(reportsPath, true)
	add("reports", reportsPath, reportBytes, reportsGone)
	for _, path := range locatorFilesForDigest(store.Dir(), digest) {
		size, gone := removeFileWithSize(path, true)
		add("locator", path, size, gone)
	}
	report.Project = map[string]any{
		"store":       store.Dir(),
		"binary":      digest,
		"removed":     removed,
		"freed_bytes": freed,
		"found":       len(removed) > 0,
	}
	report.Stats.ProjectBytes = freed
	if o.Deterministic {
		zeroProjectTiming(report.Project)
	}
	return report
}

func projectUsageFail(report *schema.Report, err error) *schema.Report {
	report.Fail(schema.CodeUsage, err.Error())
	return report
}
