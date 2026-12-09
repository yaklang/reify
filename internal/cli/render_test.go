package cli

import (
	"strings"
	"testing"

	"github.com/yaklang/reify/schema"
)

func TestAnnotateDisassemblyUsesFunctionAndSymbolNames(t *testing.T) {
	report := &schema.Report{
		Functions: []schema.Function{{Address: 0x1f2240, Name: "sub_0x1f2240"}},
		Symbols:   []schema.Symbol{{Address: 0x6848850, Name: "sigemptyset"}},
	}
	text := "call 0x1f2240\ncall 0x6848850\ncall 0xdeadbeef\n"
	got := annotateDisassembly(text, report)
	if !strings.Contains(got, "call sub_0x1f2240") {
		t.Fatalf("function name missing: %s", got)
	}
	if !strings.Contains(got, "call sigemptyset") {
		t.Fatalf("symbol name missing: %s", got)
	}
	if !strings.Contains(got, "call 0xdeadbeef") {
		t.Fatalf("unknown target should stay raw: %s", got)
	}
}
