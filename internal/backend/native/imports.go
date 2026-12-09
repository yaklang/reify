package native

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/yaklang/yaklang/common/yak/reify"
	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/core/asm2lowir"

	"github.com/yaklang/reify/schema"
)

// Imports lists dynamically imported symbols. WithPLT joins each import to a
// recovered PLT boundary by name.
func Imports(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("imports")
	report.Backend = schema.BackendYaklangReify
	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	applyDebugFile(artifact, o)
	fillArtifactMeta(report, artifact)
	info := reify.DynamicFromArtifact(artifact)
	byName := map[string]schema.ImportRecord{}
	order := make([]string, 0, len(info.Symbols))
	for _, item := range info.Symbols {
		if !item.Imported || item.Name == "" {
			continue
		}
		record, seen := byName[item.Name]
		if !seen {
			order = append(order, item.Name)
			record = schema.ImportRecord{Name: item.Name}
		}
		if record.Library == "" {
			record.Library = item.Library
		}
		if item.Address != 0 && record.Address == 0 {
			record.Address = item.Address
		}
		record.Resolved = record.Address != 0
		byName[item.Name] = record
	}
	records := make([]schema.ImportRecord, 0, len(order))
	for _, name := range order {
		records = append(records, byName[name])
	}
	if o.ImportsWithPLT {
		plt := map[string]uint64{}
		if boundaries, _, discoverErr := asm2lowir.Discover(artifact, asm2lowir.WithAll()); discoverErr == nil {
			for _, boundary := range boundaries {
				if boundary.Source != core.BoundaryPLT || boundary.Name == "" {
					continue
				}
				name := strings.TrimSuffix(boundary.Name, "@plt")
				plt[name] = boundary.Address
			}
		}
		for index := range records {
			name := records[index].Name
			if address, ok := plt[name]; ok {
				records[index].PLT = address
				records[index].PLTName = name + "@plt"
			} else if at := strings.IndexByte(name, '@'); at > 0 {
				if address, ok := plt[name[:at]]; ok {
					records[index].PLT = address
					records[index].PLTName = name[:at] + "@plt"
				}
			}
		}
		sort.SliceStable(records, func(i, j int) bool {
			return records[i].PLT != 0 && records[j].PLT == 0
		})
	}
	total := len(records)
	offset := o.ListOffset
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	page := records[offset:]
	if o.ListLimit > 0 && len(page) > o.ListLimit {
		page = page[:o.ListLimit]
	}
	report.Imports = page
	report.Stats.ImportsTotal = total
	report.Stats.Total = total
	report.Stats.Returned = len(page)
	report.Stats.Limit = o.ListLimit
	if len(page) < total {
		report.MarkTruncated("imports")
	}
	report.Stats.ElapsedMS = time.Since(started).Milliseconds()
	return report, nil
}
