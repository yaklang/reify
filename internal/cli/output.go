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

	"github.com/yaklang/reify/internal/projection"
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
		projection.Apply(object, projection.Options{
			Primary: options.Primary,
			Format:  options.Format,
			Filters: options.Filters,
			Fields:  options.Fields,
			Sort:    options.Sort,
			Limit:   options.Limit,
			Offset:  options.Offset,
			Summary: options.Summary,
			Hex:     options.Hex,
			JQ:      options.JQ,
		})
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

// summarizeObject keeps the first and last samples of every array and leaves
// the counters in stats untouched. It is the output-only --summary mode.
func summarizeObject(object map[string]any) {
	schema.Summarize(object)
}

func primaryArrayFor(root any, commandName string) (any, bool) {
	return projection.PrimaryArrayFor(root, commandName)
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
