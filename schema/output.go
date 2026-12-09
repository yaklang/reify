package schema

import (
	"bytes"
	"encoding/json"
)

// OutputValue decodes a report into the JSON-shaped value the CLI projection
// layer and the MCP structured content both use. Numbers stay json.Number, so
// re-encoding is byte-stable and output_bytes matches on both surfaces.
func OutputValue(report *Report) (any, error) {
	raw, err := json.Marshal(report)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var root any
	if err := decoder.Decode(&root); err != nil {
		return nil, err
	}
	return root, nil
}

// MeasureOutput fills stats.output_bytes and stats.clipped on a JSON-shaped
// report value. Both surfaces call it on the same value, so the numbers agree.
// summarized marks --summary or an equivalent output reduction.
func MeasureOutput(value any, report *Report, summarized bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return
	}
	stats, ok := object["stats"].(map[string]any)
	if !ok {
		return
	}
	raw, err := json.Marshal(object)
	if err != nil {
		return
	}
	stats["output_bytes"] = len(raw)
	clipped := summarized
	if report != nil {
		clipped = clipped || len(report.Truncated) > 0
	}
	if list, ok := object["truncated"].([]any); ok && len(list) > 0 {
		clipped = true
	}
	if numberValue(stats["returned"]) < numberValue(stats["total"]) {
		clipped = true
	}
	stats["clipped"] = clipped
}

func numberValue(value any) int64 {
	switch typed := value.(type) {
	case json.Number:
		parsed, err := typed.Int64()
		if err == nil {
			return parsed
		}
	case float64:
		return int64(typed)
	case int64:
		return typed
	case int:
		return int64(typed)
	}
	return 0
}
