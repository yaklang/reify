package service

import (
	"testing"

	"github.com/yaklang/reify/schema"
)

func TestNormalizeFunctionSelector(t *testing.T) {
	cases := map[string]string{
		"main":                   "main",
		"fn:0x401000:main":       "main",
		"fn:0x401000:_Z3fooi":    "_Z3fooi",
		"fn:0x401000:operator()": "operator()",
		"sym:0x401000:main":      "sym:0x401000:main",
		"fn:0x401000":            "fn:0x401000",
	}
	for in, want := range cases {
		if got := normalizeFunctionSelector(in); got != want {
			t.Fatalf("normalizeFunctionSelector(%q)=%q want %q", in, got, want)
		}
	}
}

func TestNormalizeClassSelector(t *testing.T) {
	cases := map[string]string{
		"org/abego/treelayout/Configuration":       "org/abego/treelayout/Configuration",
		"class:org/abego/treelayout/Configuration": "org/abego/treelayout/Configuration",
		"class:com/example/Outer$Inner":            "com/example/Outer$Inner",
	}
	for in, want := range cases {
		if got := normalizeClassSelector(in); got != want {
			t.Fatalf("normalizeClassSelector(%q)=%q want %q", in, got, want)
		}
	}
}

func TestApplyDetailBodyKeepsPayload(t *testing.T) {
	report := schema.New("lift")
	report.Source = "int main(void) { return 0; }"
	report.Disassembly = "0x1000 ret"
	report.Symbols = []schema.Symbol{{Name: "main"}}
	report.Functions = []schema.Function{{Name: "main"}}
	report.Structs = []schema.Struct{{Name: "s"}}
	report.Sections = []schema.Section{{Name: ".text"}}
	report = ApplyDetail(report, "body")
	if report.Detail != "body" || report.Source == "" || report.Disassembly == "" {
		t.Fatalf("body dropped payload: %+v", report)
	}
	if len(report.Symbols) != 0 || len(report.Functions) != 0 || len(report.Structs) != 0 || len(report.Sections) != 0 {
		t.Fatalf("body kept indexes: %+v", report)
	}
	found := false
	for _, field := range report.Truncated {
		if field == "functions" {
			found = true
		}
	}
	if !found {
		t.Fatalf("truncated: %+v", report.Truncated)
	}
}
