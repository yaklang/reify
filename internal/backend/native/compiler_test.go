package native

import (
	"testing"

	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/core/symbol"

	"github.com/yaklang/reify/schema"
)

func TestInferCompilerAttribution(t *testing.T) {
	goReport := &schema.Report{Language: "go", Runtime: "Go"}
	goArt := &core.Artifact{Format: core.FormatELF, Language: &core.LanguageReport{Language: core.LanguageGo, Runtime: "go1.22.5"}}
	if got := inferCompilerAttribution(goReport, goArt); got != "gc (go1.22.5)" {
		t.Fatalf("go compiler = %q, want gc (go1.22.5)", got)
	}

	rustReport := &schema.Report{Language: "rust"}
	if got := inferCompilerAttribution(rustReport, &core.Artifact{Format: core.FormatELF}); got != "rustc" {
		t.Fatalf("rust compiler = %q, want rustc", got)
	}

	elfGCC := &schema.Report{Language: "c", Comment: "GCC: (Debian 12.2.0-14) 12.2.0"}
	if got := inferCompilerAttribution(elfGCC, &core.Artifact{Format: core.FormatELF}); !containsCompilerToken(got, "GCC") {
		t.Fatalf("elf gcc compiler = %q", got)
	}

	strippedELF := &core.Artifact{
		Format: core.FormatELF,
		Image: &core.Image{
			Sections: []core.Section{{Name: ".note.ABI-tag"}, {Name: ".gnu.version_r"}},
			Symbols:  []symbol.Symbol{{Name: "_ITM_registerTMCloneTable"}, {Name: "__libc_start_main", Library: "libc.so.6"}},
		},
	}
	// Populate via Image types check below if needed; verify helper directly with core types.
	if got := inferCompilerAttribution(&schema.Report{Language: "c"}, strippedELF); !containsCompilerToken(got, "GNU") {
		t.Fatalf("stripped elf gnu compiler = %q", got)
	}
}

func containsCompilerToken(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || indexString(s, sub) >= 0)
}

func indexString(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
