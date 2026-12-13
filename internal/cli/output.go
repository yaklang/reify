package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/yaklang/reify/internal/command"
	"github.com/yaklang/reify/schema"
)

// outputOptions is the projection/filter/format layer shared by every command.
type outputOptions struct {
	Primary string
	Fields  []string
	Filters []string
	Format  string
	Limit   int
	Offset  int
	Sort    string
	JQ      string
	JQLines bool
	Summary bool
	Hex     bool
}

func (f *flags) OutputOptions() *outputOptions {
	return &outputOptions{
		Primary: f.command,
		Fields:  splitList(*f.fields),
		Filters: []string(f.filters),
		Format:  strings.ToLower(strings.TrimSpace(*f.outputFormat)),
		Limit:   *f.limit,
		Offset:  *f.offset,
		Sort:    strings.TrimSpace(*f.sortField),
		JQ:      strings.TrimSpace(*f.jq),
		JQLines: *f.jqLines,
		Summary: *f.summary,
		Hex:     *f.hex,
	}
}

func splitList(value string) []string {
	var result []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			result = append(result, item)
		}
	}
	return result
}

// transformReport applies filter, projection, sort, paging and jq in the order
// documented in the plan. It returns a JSON-shaped value.
func transformReport(report *schema.Report, options *outputOptions) (any, error) {
	return transformReportContext(context.Background(), report, options)
}

func transformReportContext(ctx context.Context, report *schema.Report, options *outputOptions) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	root, err := schema.OutputValue(report)
	if err != nil {
		return nil, err
	}
	if options == nil {
		return root, nil
	}
	if object, ok := root.(map[string]any); ok {
		filterObjectArrays(object, options.Filters, options.Primary)
		applyPagingAndSort(object, options, len(options.Filters) > 0)
		if options.Hex {
			schema.HexAddresses(object)
		}
		projectObjectArrays(object, options.Fields)
		if options.Summary {
			summarizeObject(object)
		}
		projectEnvelope(object, options)
	}
	if options.JQ == "" {
		return root, nil
	}
	run := func(expression string) ([]any, error) {
		apply, err := compileJQ(normalizeJQExpression(expression))
		if err != nil {
			return nil, err
		}
		input := any(root)
		if options.Primary == "strings" && !strings.Contains(expression, ".strings") && !wantsTopLevelKeys(expression) {
			if primary, ok := primaryArrayFor(root, options.Primary); ok {
				input = primary
			}
		}
		values, err := apply(ctx, input)
		if err != nil && ctx.Err() == nil && options.Primary == "strings" {
			// The direct array scope is the strings contract. Envelope paths
			// such as .strings[] remain accepted, so retry once on the full report.
			values, err = apply(ctx, root)
		} else if err != nil && ctx.Err() == nil {
			// A list command is most often queried as ".[] | .field". If the whole
			// envelope does not support the expression, retry on its primary list.
			if primary, ok := primaryArrayFor(root, options.Primary); ok {
				if retried, retryErr := apply(ctx, primary); retryErr == nil {
					values, err = retried, nil
				}
			}
		}
		return values, err
	}
	expressions := []string{options.JQ}
	if options.JQLines {
		expressions = splitJQExpressions(options.JQ)
	}
	values := make([]any, 0)
	for _, expression := range expressions {
		part, err := run(expression)
		if err != nil {
			return nil, err
		}
		values = append(values, part...)
	}
	if options.JQLines && len(expressions) > 1 {
		// One line per expression result; never re-collapse the answers into a
		// jq comma expression, which binds inside a pipe.
		return values, nil
	}
	switch len(values) {
	case 0:
		if options.Primary != "" {
			return []any{}, nil
		}
		return nil, nil
	case 1:
		return values[0], nil
	default:
		return values, nil
	}
}

var topLevelKeys = regexp.MustCompile(`^(\.\s*\|\s*)?keys(_unsorted)?\s*(\||\[|$)`)

// wantsTopLevelKeys reports a jq expression that asks for object key names.
func wantsTopLevelKeys(expression string) bool {
	return topLevelKeys.MatchString(strings.TrimSpace(expression))
}

// summarizeObject keeps the first and last samples of every array and leaves
// the counters in stats untouched. It is the output-only --summary mode.
func summarizeObject(object map[string]any) {
	schema.Summarize(object)
}

var jqDefaultShorthand = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)\s*:\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*([^,}\s]+)`)

// normalizeJQExpression accepts the object-default shorthand that operators
// commonly type, {label:field=0}, and rewrites it to the equivalent jq
// expression {label: (.field // 0)}. Standard jq is unchanged.
func normalizeJQExpression(expression string) string {
	expression = jqDefaultShorthand.ReplaceAllString(expression, `${1}: (.${2} // ${3})`)
	return rewriteJQHex(expression)
}

// rewriteJQHex turns a numeric 0x literal into decimal. jq reads 0x10 as zero
// followed by a name, so an operator copying an address from reify output gets
// a parse error. Text inside a string literal stays untouched.
func rewriteJQHex(expression string) string {
	var out strings.Builder
	inString := false
	for index := 0; index < len(expression); {
		char := expression[index]
		if inString {
			out.WriteByte(char)
			index++
			if char == '\\' && index < len(expression) {
				out.WriteByte(expression[index])
				index++
			} else if char == '"' {
				inString = false
			}
			continue
		}
		if char == '"' {
			inString = true
			out.WriteByte(char)
			index++
			continue
		}
		if char == '0' && index+2 < len(expression) && (expression[index+1] == 'x' || expression[index+1] == 'X') && isHexDigit(expression[index+2]) && (index == 0 || !isIdentByte(expression[index-1])) {
			end := index + 2
			for end < len(expression) && isHexDigit(expression[end]) {
				end++
			}
			if end == len(expression) || !isIdentByte(expression[end]) {
				if value, err := strconv.ParseUint(expression[index+2:end], 16, 64); err == nil {
					out.WriteString(strconv.FormatUint(value, 10))
					index = end
					continue
				}
			}
		}
		out.WriteByte(char)
		index++
	}
	return out.String()
}

func isHexDigit(char byte) bool {
	return char >= '0' && char <= '9' || char >= 'a' && char <= 'f' || char >= 'A' && char <= 'F'
}

func isIdentByte(char byte) bool {
	return char == '_' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9'
}

func filterObjectArrays(object map[string]any, filters []string, primary string) {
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
	key := primaryKey(primary)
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

func projectEnvelope(object map[string]any, options *outputOptions) {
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
	if key := primaryKey(options.Primary); key != "" && keepPrimary {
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

func primaryArrayFor(root any, command string) (any, bool) {
	object, ok := root.(map[string]any)
	if !ok {
		return nil, false
	}
	if key := primaryKey(command); key != "" {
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

func primaryKey(commandName string) string {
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

func applyPagingAndSort(object map[string]any, options *outputOptions, filtered bool) {
	key := ""
	var array []any
	if candidate := primaryKey(options.Primary); candidate != "" {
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

func writeTransformed(w io.Writer, value any, format, primary string, fields []string) error {
	switch format {
	case "table":
		return writeTable(w, value, primary, fields)
	case "tsv":
		return writeTSV(w, value, primary, fields)
	case "text":
		return writeText(w, value, primary)
	default:
		encoder := json.NewEncoder(w)
		encoder.SetEscapeHTML(false)
		return encoder.Encode(value)
	}
}

func writeTable(w io.Writer, value any, command string, fields []string) error {
	if object, ok := value.(map[string]any); ok {
		if list, ok := primaryArrayFor(object, command); ok {
			value = list
		}
	}
	array, ok := value.([]any)
	if !ok || len(array) == 0 {
		return writeTransformed(w, value, "json", command, fields)
	}
	first, ok := array[0].(map[string]any)
	if !ok {
		return writeTransformed(w, value, "json", command, fields)
	}
	columns := outputColumns(first, fields)
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for index, column := range columns {
		if index > 0 {
			fmt.Fprint(tw, "\t")
		}
		fmt.Fprint(tw, strings.ToUpper(column))
	}
	fmt.Fprintln(tw)
	for _, item := range array {
		record, ok := item.(map[string]any)
		if !ok {
			fmt.Fprintln(tw, fmt.Sprint(item))
			continue
		}
		for index, column := range columns {
			if index > 0 {
				fmt.Fprint(tw, "\t")
			}
			fmt.Fprint(tw, tableCell(record[column]))
		}
		fmt.Fprintln(tw)
	}
	return tw.Flush()
}

func outputColumns(first map[string]any, fields []string) []string {
	if len(fields) > 0 {
		columns := make([]string, 0, len(fields))
		for _, field := range fields {
			columns = append(columns, field)
		}
		return columns
	}
	columns := make([]string, 0, len(first))
	for key := range first {
		columns = append(columns, key)
	}
	sort.Strings(columns)
	return columns
}

func writeTSV(w io.Writer, value any, command string, fields []string) error {
	if object, ok := value.(map[string]any); ok {
		if list, ok := primaryArrayFor(object, command); ok {
			value = list
		}
	}
	array, ok := value.([]any)
	if !ok || len(array) == 0 {
		return writeTransformed(w, value, "json", command, fields)
	}
	first, ok := array[0].(map[string]any)
	if !ok {
		return writeTransformed(w, value, "json", command, fields)
	}
	columns := outputColumns(first, fields)
	for index, column := range columns {
		if index > 0 {
			fmt.Fprint(w, "\t")
		}
		fmt.Fprint(w, column)
	}
	fmt.Fprintln(w)
	for _, item := range array {
		record, ok := item.(map[string]any)
		if !ok {
			fmt.Fprintln(w, tableCell(item))
			continue
		}
		for index, column := range columns {
			if index > 0 {
				fmt.Fprint(w, "\t")
			}
			fmt.Fprint(w, tableCell(record[column]))
		}
		fmt.Fprintln(w)
	}
	return nil
}

func tableCell(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	default:
		raw, _ := json.Marshal(typed)
		return string(raw)
	}
}

// writeSummaryText is the text form of --summary: the sampled primary list
// followed by every stats counter. The JSON form already carries the nested
// counters, so the text form must not hide them behind a second command.
func writeSummaryText(w io.Writer, value any, command string) error {
	if err := writeText(w, value, command); err != nil {
		return err
	}
	writeSummaryStats(w, value)
	return nil
}

func writeSummaryStats(w io.Writer, value any) {
	object, ok := value.(map[string]any)
	if !ok {
		return
	}
	if stats, ok := object["stats"].(map[string]any); ok {
		fmt.Fprintln(w)
		writeStats(w, "stats", stats)
	}
	if truncated, ok := object["truncated"].([]any); ok && len(truncated) > 0 {
		parts := make([]string, 0, len(truncated))
		for _, item := range truncated {
			parts = append(parts, fmt.Sprint(item))
		}
		fmt.Fprintf(w, "truncated=%s\n", strings.Join(parts, ","))
	}
}

func writeStats(w io.Writer, prefix string, stats map[string]any) {
	keys := make([]string, 0, len(stats))
	for key := range stats {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		path := prefix + "." + key
		if nested, ok := stats[key].(map[string]any); ok {
			writeStats(w, path, nested)
			continue
		}
		fmt.Fprintf(w, "%s=%s\n", path, tableCell(stats[key]))
	}
}

func writeText(w io.Writer, value any, command string) error {
	if object, ok := value.(map[string]any); ok {
		if list, ok := primaryArrayFor(object, command); ok {
			value = list
		}
	}
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			if record, ok := item.(map[string]any); ok {
				keys := make([]string, 0, len(record))
				for key := range record {
					keys = append(keys, key)
				}
				sort.Strings(keys)
				parts := make([]string, 0, len(keys))
				for _, key := range keys {
					parts = append(parts, key+"="+tableCell(record[key]))
				}
				fmt.Fprintln(w, strings.Join(parts, " "))
				continue
			}
			fmt.Fprintln(w, tableCell(item))
		}
		return nil
	case map[string]any:
		raw, err := json.MarshalIndent(typed, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, string(raw))
		return err
	default:
		_, err := fmt.Fprintln(w, tableCell(typed))
		return err
	}
}
