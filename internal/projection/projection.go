// Package projection applies the JSON-shaped presentation rules shared by the
// CLI and MCP surfaces: filtering, sorting, list paging, field projection,
// hex addresses, summary reduction and envelope projection.
package projection

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/yaklang/reify/internal/command"
	"github.com/yaklang/reify/schema"
)

// Options is the presentation layer shared by CLI outputOptions and the MCP
// tools/call response builder.
type Options struct {
	Primary string
	Format  string
	Filters []string
	Fields  []string
	Sort    string
	Limit   int
	Offset  int
	Summary bool
	Hex     bool
	// JQ is non-empty when the caller requested jq projection. It only affects
	// primary-list retention in the envelope projection.
	JQ string
}

// DefaultOutputLimit is the default cap on a command's primary list. It is
// shared by the CLI flag defaults and the MCP response builder so both
// surfaces page the same way when --limit/limit is omitted.
func DefaultOutputLimit(commandName string) int {
	switch commandName {
	case "detect", "symbols", "disasm", "calls":
		return -1
	default:
		return 200
	}
}

// Apply mutates a JSON-shaped report object in the same order as the CLI
// output pipeline: filters, paging/sort, hex, fields, summary and envelope.
func Apply(object map[string]any, options Options) {
	if object == nil {
		return
	}
	FilterObjectArrays(object, options.Filters, options.Primary)
	applyPagingAndSort(object, options, len(options.Filters) > 0)
	if options.Hex {
		schema.HexAddresses(object)
	}
	projectObjectArrays(object, options.Fields)
	if options.Summary {
		schema.Summarize(object)
	}
	projectEnvelope(object, options)
}

// FilterObjectArrays keeps only records matching every filter on the primary
// list and on every top-level array.
func FilterObjectArrays(object map[string]any, filters []string, primary string) {
	if len(filters) == 0 {
		return
	}
	filterArray := func(array []any) []any {
		kept := make([]any, 0, len(array))
		for _, item := range array {
			if record, ok := item.(map[string]any); ok && matchesFilters(record, filters) {
				kept = append(kept, item)
			}
		}
		return kept
	}
	for key, value := range object {
		if array, ok := value.([]any); ok {
			object[key] = filterArray(array)
		}
	}
	// table.rows, dump.lines and dynamic.symbols are nested primaries. The
	// top-level loop above cannot see them, so filter the declared path too.
	key := PrimaryKey(primary)
	if !strings.Contains(key, ".") {
		return
	}
	value, ok := lookupField(object, key)
	if !ok {
		return
	}
	if array, ok := value.([]any); ok {
		kept := filterArray(array)
		setPath(object, key, kept)
		if key == "table.rows" {
			if table, ok := object["table"].(map[string]any); ok {
				table["count"] = len(kept)
			}
		}
	}
}

func matchesFilters(record map[string]any, filters []string) bool {
	for _, filter := range filters {
		if !matchesFilter(record, filter) {
			return false
		}
	}
	return true
}

func matchesFilter(record map[string]any, filter string) bool {
	key, operator, want := splitFilter(filter)
	if operator == "" {
		// A bare term keeps records with any string field containing it.
		for _, value := range record {
			if text, ok := value.(string); ok && strings.Contains(strings.ToLower(text), strings.ToLower(key)) {
				return true
			}
		}
		return false
	}
	value, ok := lookupField(record, key)
	if !ok {
		return false
	}
	switch operator {
	case "!=":
		return !equalValue(value, want)
	case ">=", "<=", ">", "<":
		left, leftOK := numberValue(value)
		right, rightErr := strconv.ParseFloat(want, 64)
		if !leftOK || rightErr != nil {
			return false
		}
		switch operator {
		case ">=":
			return left >= right
		case "<=":
			return left <= right
		case ">":
			return left > right
		default:
			return left < right
		}
	case "contains":
		return containsValue(value, want)
	case "~":
		return containsValue(value, want)
	case "!~":
		return !containsValue(value, want)
	default:
		return equalValue(value, want)
	}
}

func splitFilter(filter string) (key, operator, value string) {
	for _, candidate := range []string{"!~", "!=", ">=", "<=", " contains ", "~", "=!", "=", ">", "<"} {
		if index := strings.Index(filter, candidate); index >= 0 {
			operator := strings.TrimSpace(candidate)
			if operator == "=!" {
				// Accept the operator-shaped key=!value spelling as well as the
				// conventional key!=value. Both exclude an exact match.
				operator = "!="
			}
			return strings.TrimSpace(filter[:index]), operator, strings.TrimSpace(filter[index+len(candidate):])
		}
	}
	return strings.TrimSpace(filter), "", ""
}

func lookupField(record map[string]any, path string) (any, bool) {
	current := any(record)
	for _, part := range strings.Split(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = object[part]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func equalValue(value any, want string) bool {
	switch typed := value.(type) {
	case string:
		return typed == want
	case json.Number:
		return typed.String() == want
	case bool:
		parsed, err := strconv.ParseBool(want)
		return err == nil && parsed == typed
	case nil:
		return want == "null" || want == ""
	default:
		left, leftOK := numberValue(typed)
		right, err := strconv.ParseFloat(want, 64)
		return leftOK && err == nil && left == right
	}
}

func containsValue(value any, want string) bool {
	switch typed := value.(type) {
	case string:
		return strings.Contains(strings.ToLower(typed), strings.ToLower(want))
	case []any:
		for _, item := range typed {
			if equalValue(item, want) {
				return true
			}
		}
	}
	return false
}

func numberValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case json.Number:
		number, err := typed.Float64()
		return number, err == nil
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	}
	return 0, false
}

func projectObjectArrays(object map[string]any, fields []string) {
	if len(fields) == 0 {
		return
	}
	for key, value := range object {
		array, ok := value.([]any)
		if !ok {
			continue
		}
		projected := make([]any, 0, len(array))
		for _, item := range array {
			record, ok := item.(map[string]any)
			if !ok {
				projected = append(projected, item)
				continue
			}
			next := make(map[string]any, len(fields))
			for _, field := range fields {
				if value, ok := lookupField(record, field); ok {
					next[field] = value
				}
			}
			projected = append(projected, next)
		}
		object[key] = projected
	}
}

// envelopeFieldNames are the report-level keys --fields may project without
// asking for the primary list.
var envelopeFieldNames = map[string]bool{
	"schema_version": true, "ok": true, "command": true, "stats": true, "truncated": true,
	"partial": true, "input": true, "backend": true, "detail": true, "kind": true,
	"format": true, "arch": true, "bits": true, "os": true, "byte_order": true,
	"language": true, "runtime": true, "build_id": true, "comment": true,
	"pdb_path": true, "entry": true, "iat": true, "coverage": true, "packed": true,
	"count": true, "count_only": true, "diagnostics": true, "error": true,
}

func projectEnvelope(object map[string]any, options Options) {
	if len(options.Fields) == 0 {
		return
	}
	// The machine envelope and the counters survive every projection. --fields
	// then also cuts the top level, so "detect --fields format,arch" is small.
	keep := map[string]bool{"schema_version": true, "ok": true, "command": true, "stats": true, "truncated": true}
	for _, field := range options.Fields {
		keep[strings.SplitN(field, ".", 2)[0]] = true
	}
	// The primary list is the command's answer when the caller projects one of
	// its record fields. Dropping it for --json turned
	// "search --fields address" into an empty object even though the match
	// existed; a pure metadata projection still drops it, so
	// "detect --fields format,arch" stays small.
	keepPrimary := options.Format != "json" || options.JQ != ""
	for _, field := range options.Fields {
		if !envelopeFieldNames[strings.SplitN(field, ".", 2)[0]] {
			keepPrimary = true
		}
	}
	if key := PrimaryKey(options.Primary); key != "" && keepPrimary {
		keep[strings.SplitN(key, ".", 2)[0]] = true
	}
	if array, ok := object["diagnostics"].([]any); ok && len(array) > 0 {
		keep["diagnostics"] = true
	}
	if object["error"] != nil {
		keep["error"] = true
	}
	for key := range object {
		if !keep[key] {
			delete(object, key)
		}
	}
}

// PrimaryArrayFor returns the list the command treats as its main answer.
func PrimaryArrayFor(root any, commandName string) (any, bool) {
	object, ok := root.(map[string]any)
	if !ok {
		return nil, false
	}
	if key := PrimaryKey(commandName); key != "" {
		if value, ok := lookupField(object, key); ok {
			if array, ok := value.([]any); ok {
				return array, true
			}
		}
	}
	for _, candidate := range primaryArrays {
		if value, ok := object[candidate].([]any); ok && len(value) > 0 {
			return value, true
		}
	}
	return nil, false
}

// PrimaryKey maps a command name to the field that holds its primary list.
func PrimaryKey(commandName string) string {
	if spec, ok := command.Lookup(commandName); ok && spec.Primary != "" {
		return spec.Primary
	}
	switch commandName {
	case "constants":
		return "constants"
	case "xref":
		return "xrefs"
	case "strings":
		return "strings"
	case "relocs":
		return "relocations"
	case "functions":
		return "functions"
	case "sections":
		return "sections"
	case "symbols", "detect":
		return "symbols"
	case "table":
		return "table.rows"
	case "dump":
		return "dump.lines"
	case "dynamic":
		return "dynamic.symbols"
	default:
		return ""
	}
}

var primaryArrays = []string{"constants", "xrefs", "strings", "relocations", "functions", "sections", "symbols", "related_functions", "dynamic_symbols", "instructions", "imports", "lines"}

func applyPagingAndSort(object map[string]any, options Options, filtered bool) {
	key := ""
	var array []any
	if candidate := PrimaryKey(options.Primary); candidate != "" {
		if value, ok := lookupField(object, candidate); ok {
			if list, ok := value.([]any); ok && (len(list) > 0 || options.Primary == "disasm") {
				key, array = candidate, list
			}
		}
		// The command declares one primary list. Do not page some other array
		// when that list is empty, for example after --detail summary.
		if key == "" {
			return
		}
	}
	if key == "" {
		for _, candidate := range primaryArrays {
			if value, ok := object[candidate].([]any); ok && len(value) > 0 {
				key, array = candidate, value
				break
			}
		}
	}
	if key == "" {
		return
	}
	if options.Sort != "" {
		field, direction := options.Sort, "asc"
		if index := strings.LastIndex(options.Sort, ":"); index >= 0 {
			field, direction = options.Sort[:index], strings.ToLower(options.Sort[index+1:])
		}
		sort.SliceStable(array, func(i, j int) bool {
			left, _ := lookupField(array[i].(map[string]any), field)
			right, _ := lookupField(array[j].(map[string]any), field)
			less := compareValues(left, right)
			if direction == "desc" {
				return !less
			}
			return less
		})
	}
	if options.Primary == "disasm" {
		schema.PageInstructions(object, options.Limit, options.Offset)
		return
	}
	limit := options.Limit
	if limit == 0 {
		limit = 200
	}
	returned := len(array)
	// A service that already applied offset and limit reports the page it
	// returned. The output layer must not apply them a second time.
	paged := servicePaged(object, limit, returned)
	available := len(array)
	if !paged {
		if options.Offset > 0 {
			if options.Offset >= len(array) {
				array = nil
			} else {
				array = array[options.Offset:]
			}
		}
		if limit > 0 && len(array) > limit {
			array = array[:limit]
		}
		returned = len(array)
	}
	setPath(object, key, array)
	if !paged && (filtered || returned != available) {
		// The output layer changed the list, so the backend's counters no
		// longer describe the answer. stats.returned must equal the array
		// length after filtering and paging; truncated only marks a page cut.
		updateListStats(object, key, limit, returned, returned < available)
	}
}

func servicePaged(object map[string]any, limit, returned int) bool {
	stats, ok := object["stats"].(map[string]any)
	if !ok {
		return false
	}
	reported, ok := numberValue(stats["returned"])
	if !ok || int(reported) != returned {
		return false
	}
	reportedLimit, ok := numberValue(stats["limit"])
	return ok && int(reportedLimit) == limit
}

func updateListStats(object map[string]any, key string, limit, returned int, pageCut bool) {
	stats, ok := object["stats"].(map[string]any)
	if !ok {
		stats = map[string]any{}
		object["stats"] = stats
	}
	totals, exists := listTotals[key]
	totalKey, truncatedName := "", ""
	if exists {
		totalKey, truncatedName = totals.totalKey, totals.truncatedName
	}
	total := returned
	if totalKey != "" {
		if value, ok := numberValue(stats[totalKey]); ok && int(value) > total {
			total = int(value)
		}
	}
	stats["limit"] = limit
	stats["returned"] = returned
	stats["total"] = total
	if totalKey != "" {
		stats[totalKey] = total
	}
	if pageCut && total > returned {
		appendTruncated(object, truncatedName)
		if key == "symbols" {
			stats["truncated_symbols"] = total - returned
		}
		if key == "functions" {
			stats["truncated_functions"] = total - returned
		}
	}
}

var listTotals = map[string]struct {
	totalKey      string
	truncatedName string
}{
	"symbols":         {"symbols_total", "symbols"},
	"functions":       {"functions_total", "functions"},
	"xrefs":           {"xrefs_total", "xrefs"},
	"constants":       {"constants_total", "constants"},
	"relocations":     {"relocations_total", "relocations"},
	"strings":         {"strings_total", "strings"},
	"sections":        {"sections", "sections"},
	"dynamic.symbols": {"dynamic_symbols_total", "dynamic_symbols"},
	"instructions":    {"instructions", "instructions"},
	"fdes":            {"fde_total", "fdes"},
	"calls":           {"calls_total", "calls"},
	"jump_tables":     {"", "jump_tables"},
	"imports":         {"imports_total", "imports"},
}

func appendTruncated(object map[string]any, name string) {
	if name == "" {
		return
	}
	current, _ := object["truncated"].([]any)
	for _, item := range current {
		if item == name {
			return
		}
	}
	object["truncated"] = append(current, name)
}

func setPath(object map[string]any, path string, value any) {
	parts := strings.Split(path, ".")
	current := object
	for _, part := range parts[:len(parts)-1] {
		next, ok := current[part].(map[string]any)
		if !ok {
			return
		}
		current = next
	}
	current[parts[len(parts)-1]] = value
}

func compareValues(left, right any) bool {
	if leftNumber, ok := numberValue(left); ok {
		if rightNumber, ok := numberValue(right); ok {
			return leftNumber < rightNumber
		}
	}
	return fmt.Sprint(left) < fmt.Sprint(right)
}
