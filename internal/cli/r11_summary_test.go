package cli

import (
	"fmt"
	"testing"
)

func TestSummarySectionsKeepKeySections(t *testing.T) {
	sections := make([]any, 10)
	for index := range sections {
		sections[index] = map[string]any{"name": fmt.Sprintf(".sec%d", index)}
	}
	sections[4].(map[string]any)["name"] = ".bun"
	sections[5].(map[string]any)["name"] = ".text"
	sections[6].(map[string]any)["name"] = ".rodata"
	root := map[string]any{
		"sections":  sections,
		"stats":     map[string]any{"sections": len(sections)},
		"truncated": []any{},
	}
	summarizeObject(root)
	sample := root["sections"].([]any)
	names := make(map[string]bool, len(sample))
	for _, item := range sample {
		names[item.(map[string]any)["name"].(string)] = true
	}
	for _, key := range []string{".bun", ".text", ".rodata"} {
		if !names[key] {
			t.Fatalf("summary dropped %s: %v", key, names)
		}
	}
	if len(sample) != 9 {
		t.Fatalf("sample=%d want 9", len(sample))
	}
	if got := root["stats"].(map[string]any)["sections_omitted"]; got != 1 {
		t.Fatalf("sections_omitted=%v", got)
	}
	if truncated := root["truncated"].([]any); len(truncated) != 1 || truncated[0] != "sections" {
		t.Fatalf("truncated=%v", truncated)
	}
}

func TestSummarySectionsWithoutKeysDropsMiddleware(t *testing.T) {
	sections := make([]any, 10)
	for index := range sections {
		sections[index] = map[string]any{"name": fmt.Sprintf(".sec%d", index)}
	}
	root := map[string]any{
		"sections":  sections,
		"stats":     map[string]any{"sections": len(sections)},
		"truncated": []any{},
	}
	summarizeObject(root)
	if got := len(root["sections"].([]any)); got != 6 {
		t.Fatalf("sample=%d want 6", got)
	}
	if got := root["stats"].(map[string]any)["sections_omitted"]; got != 4 {
		t.Fatalf("sections_omitted=%v", got)
	}
}
