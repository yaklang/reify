package native

import (
	"testing"

	"github.com/yaklang/yaklang/common/yak/reify/core"
	sym "github.com/yaklang/yaklang/common/yak/reify/core/symbol"

	"github.com/yaklang/reify/schema"
)

func fixtureArtifact() *core.Artifact {
	return &core.Artifact{
		Image: &core.Image{Symbols: []sym.Symbol{
			{Name: "main", Kind: sym.SymbolFunction, Address: 0x1000, Size: 0x20},
			{Name: "helper", Kind: sym.SymbolFunction, Address: 0x2000, Size: 0x10},
			{Name: "caller", Kind: sym.SymbolFunction, Address: 0x3000, Size: 0x08},
			{Name: "data", Kind: sym.SymbolObject, Address: 0x4000, Size: 0x08},
		}},
	}
}

func TestFillSymbolsUnlimitedAndPaged(t *testing.T) {
	artifact := fixtureArtifact()

	all := schema.New("detect")
	all.Stats = &schema.Stats{}
	fillSymbols(all, artifact, -1, 0)
	if len(all.Symbols) != 4 || all.Stats.TruncatedSymbols != 0 {
		t.Fatalf("unlimited: symbols=%d truncated=%d", len(all.Symbols), all.Stats.TruncatedSymbols)
	}
	if all.Stats.FunctionsTotal != 0 || len(all.Functions) != 0 {
		t.Fatalf("symbols-only functions: total=%d listed=%d", all.Stats.FunctionsTotal, len(all.Functions))
	}

	page := schema.New("detect")
	page.Stats = &schema.Stats{}
	fillSymbols(page, artifact, 2, 0)
	if len(page.Symbols) != 2 || page.Stats.TruncatedSymbols != 2 {
		t.Fatalf("page: symbols=%d truncated=%d", len(page.Symbols), page.Stats.TruncatedSymbols)
	}
	if len(page.Functions) != 0 || page.Stats.TruncatedFunctions != 0 {
		t.Fatalf("symbols-only page: listed=%d truncated=%d", len(page.Functions), page.Stats.TruncatedFunctions)
	}
	found := false
	for _, field := range page.Truncated {
		if field == "symbols" || field == "functions" {
			found = true
		}
	}
	if !found {
		t.Fatalf("truncated fields: %+v", page.Truncated)
	}
}

func TestFillSectionsMarksExecutable(t *testing.T) {
	artifact := &core.Artifact{
		Image: &core.Image{Sections: []core.Section{
			{Name: ".text", VirtualAddress: 0x1000, FileOffset: 0x1000, FileSize: 0x100, MemorySize: 0x100},
			{Name: ".rodata", VirtualAddress: 0x2000, FileOffset: 0x2000, FileSize: 0x80, MemorySize: 0x80},
		}},
		Hints: &core.BoundaryHints{ExecSections: []core.Region{{Address: 0x1000, Offset: 0x1000, Size: 0x100}}},
	}
	report := schema.New("sections")
	report.Stats = &schema.Stats{}
	fillSections(report, artifact)
	if len(report.Sections) != 2 {
		t.Fatalf("sections: %d", len(report.Sections))
	}
	if !report.Sections[0].Executable || report.Sections[1].Executable {
		t.Fatalf("executable flags: %+v", report.Sections)
	}
	if !report.Sections[0].FileBacked || !report.Sections[1].FileBacked {
		t.Fatalf("file-backed flags: %+v", report.Sections)
	}
}

func TestDemangledNameIsReported(t *testing.T) {
	artifact := &core.Artifact{Image: &core.Image{Symbols: []sym.Symbol{
		{Name: "_ZNSt7__cxx1112basic_stringIcSt11char_traitsIcESaIcEE9_M_createERmm", Kind: sym.SymbolFunction, Address: 0x1000},
	}}}
	report := schema.New("detect")
	report.Stats = &schema.Stats{}
	fillSymbols(report, artifact, 10, 0)
	if len(report.Symbols) != 1 || report.Symbols[0].Demangled == "" {
		t.Fatalf("demangled: %+v", report.Symbols)
	}
}
