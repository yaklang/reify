package service

import "testing"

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
