package schema

import "testing"

// TestAuditPageInstructionsNoPanicOnSummaryOrError guards PAN-05:
// PageInstructions must use safe type assertions and never panic when invoked on
// summary, missing-instructions, or error envelopes.
func TestAuditPageInstructionsNoPanicOnSummaryOrError(t *testing.T) {
	cases := []map[string]any{
		nil,
		{"ok": false},
		{"ok": true},
		{"ok": true, "instructions": "not-a-slice"},
		{"ok": true, "instructions": []any{"a", "b", "c"}}, // missing stats/truncated/diagnostics
	}
	for i, obj := range cases {
		PageInstructions(obj, 1, 0)
		if i == len(cases)-1 {
			rows, _ := obj["instructions"].([]any)
			if len(rows) != 1 {
				t.Fatalf("case %d: got %d rows, want 1", i, len(rows))
			}
		}
	}
}
