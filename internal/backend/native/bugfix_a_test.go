package native

import (
	"context"
	"runtime"
	"testing"

	"github.com/yaklang/yaklang/common/yak/reify/core"

	"github.com/yaklang/reify/schema"
)

func TestSectionFlagNamesAlwaysReturnsSlice(t *testing.T) {
	if got := sectionFlagNames(0); got == nil || len(got) != 0 {
		t.Fatalf("zero flags=%v", got)
	}
	got := sectionFlagNames(0x6)
	if len(got) != 2 || got[0] != "alloc" || got[1] != "exec" {
		t.Fatalf("flags 0x6=%v", got)
	}
}

func TestDetectFunctionLimitMatchesFunctionsCommand(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	ctx := context.Background()
	detect, err := Detect(ctx, "/bin/ls", Options{MaxSymbols: 5, FunctionLimit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(detect.Symbols) != 5 || len(detect.Functions) != 5 {
		t.Fatalf("detect symbols=%d functions=%d", len(detect.Symbols), len(detect.Functions))
	}
	if detect.Stats.SymbolsTotal <= 5 || detect.Stats.FunctionsTotal <= 5 {
		t.Fatalf("totals: symbols=%d functions=%d", detect.Stats.SymbolsTotal, detect.Stats.FunctionsTotal)
	}
	if detect.Stats.Returned != 5 || detect.Stats.Limit != 5 {
		t.Fatalf("page: returned=%d limit=%d", detect.Stats.Returned, detect.Stats.Limit)
	}
	if detect.Stats.TruncatedSymbols <= 0 || detect.Stats.TruncatedFunctions <= 0 {
		t.Fatalf("truncated: symbols=%d functions=%d", detect.Stats.TruncatedSymbols, detect.Stats.TruncatedFunctions)
	}
	functions, err := Functions(ctx, "/bin/ls", Options{FunctionLimit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if detect.Stats.FunctionsTotal != functions.Stats.FunctionsTotal {
		t.Fatalf("detect functions_total=%d functions=%d", detect.Stats.FunctionsTotal, functions.Stats.FunctionsTotal)
	}
}

func TestFillFunctionBoundariesEmpty(t *testing.T) {
	report := schema.New("detect")
	fillFunctionBoundaries(report, &core.Artifact{Image: &core.Image{}}, Options{FunctionLimit: 5})
	if report.Stats.FunctionsTotal != 0 || len(report.Functions) != 0 {
		t.Fatalf("functions_total=%d functions=%d", report.Stats.FunctionsTotal, len(report.Functions))
	}
}

func TestSymbolsOnlyReportHasNoFunctions(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	report, err := Detect(context.Background(), "/bin/ls", Options{MaxSymbols: 5, SkipFunctions: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Symbols) != 5 || len(report.Functions) != 0 {
		t.Fatalf("symbols=%d functions=%d", len(report.Symbols), len(report.Functions))
	}
	if report.Stats.FunctionsTotal != 0 {
		t.Fatalf("functions_total=%d", report.Stats.FunctionsTotal)
	}
}

func TestDynamicPagingRecordsTotals(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	report, err := Dynamic(context.Background(), "/bin/ls", Options{ListLimit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if report.Dynamic == nil || len(report.Dynamic.Symbols) != 5 {
		t.Fatalf("dynamic=%+v", report.Dynamic)
	}
	if report.Stats.DynamicSymbols <= 5 || report.Stats.Returned != 5 || report.Stats.Limit != 5 {
		t.Fatalf("stats=%+v", report.Stats)
	}
	found := false
	for _, field := range report.Truncated {
		found = found || field == "dynamic_symbols"
	}
	if !found {
		t.Fatalf("truncated=%v", report.Truncated)
	}
}
