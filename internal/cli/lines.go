package cli

import (
	"fmt"
	"strconv"
	"strings"
)

// parseLineWindow parses one 1-based inclusive text line range. set is false
// when the flag is absent. An empty start means line 1 and an empty end means
// the last line, so "5-", "-8" and "5-8" are all valid.
func parseLineWindow(spec string) (start, end int, set bool, err error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return 0, 0, false, nil
	}
	start, end = 1, 0
	lower, upper, hasDash := strings.Cut(spec, "-")
	if text := strings.TrimSpace(lower); text != "" {
		start, err = strconv.Atoi(text)
		if err != nil || start < 1 {
			return 0, 0, false, fmt.Errorf("--lines start %q must be a line number >= 1", lower)
		}
	}
	if hasDash {
		if text := strings.TrimSpace(upper); text != "" {
			end, err = strconv.Atoi(text)
			if err != nil || end < 1 {
				return 0, 0, false, fmt.Errorf("--lines end %q must be a line number >= 1", upper)
			}
		}
	} else {
		end = start
	}
	if end != 0 && end < start {
		return 0, 0, false, fmt.Errorf("--lines end %d must be >= start %d", end, start)
	}
	return start, end, true, nil
}

// pageText slices rendered text by line. offset is zero-based, limit <= 0 keeps
// every remaining line. It returns the page, its line count and the total.
func pageText(text string, offset, limit int) (string, int, int) {
	if text == "" {
		return "", 0, 0
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	total := len(lines)
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	page := lines[offset:]
	if limit > 0 && limit < len(page) {
		page = page[:limit]
	}
	if len(page) == 0 {
		return "", 0, total
	}
	return strings.Join(page, "\n"), len(page), total
}
