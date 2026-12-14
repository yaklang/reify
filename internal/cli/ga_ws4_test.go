package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yaklang/reify/schema"
)

func TestWS4UnknownVersionFlagAndContainsHelp(t *testing.T) {
	var out, errBuf bytes.Buffer
	rc := Run(context.Background(), []string{"version", "--nonexistent-flag"}, Env{
		Stdout: &out,
		Stderr: &errBuf,
	})
	if rc != ExitUsage {
		t.Fatalf("version --nonexistent-flag rc=%d, want %d (stderr=%q)", rc, ExitUsage, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "unknown flag") {
		t.Fatalf("expected unknown flag error, got %q", errBuf.String())
	}
	if containsHelp([]string{"foo.bin", "--match", "-h"}) {
		t.Fatal("containsHelp must not treat -h as help when it is the value of --match")
	}
	if containsHelp([]string{"--", "-h"}) {
		t.Fatal("containsHelp must stop scanning after --")
	}
	if !containsHelp([]string{"foo.bin", "--help"}) {
		t.Fatal("containsHelp must still recognize --help")
	}
}

func TestWS4DirectJSONParity(t *testing.T) {
	rep := schema.New("detect")
	rep.OK = true
	rep.Kind = schema.KindDotNet
	rep.Stats = &schema.Stats{SymbolsTotal: 2}
	rep.Symbols = []schema.Symbol{
		{Name: "A<T>&B"},
		{Name: "C>D"},
	}
	opts := &outputOptions{Primary: "detect"}
	if !canDirectJSONReport(rep, opts) {
		t.Fatal("expected .NET detect report to use direct JSON fast path")
	}
	if canDirectJSONReport(schema.New("disasm"), &outputOptions{Primary: "disasm"}) {
		t.Fatal("disasm must not bypass PageInstructions/OutputValue parity path")
	}

	var directBuf bytes.Buffer
	if err := writeDirectJSONReport(&directBuf, rep, opts); err != nil {
		t.Fatalf("writeDirectJSONReport: %v", err)
	}
	slowVal, err := transformReportContext(context.Background(), rep, opts)
	if err != nil {
		t.Fatalf("transformReportContext: %v", err)
	}
	schema.MeasureOutput(slowVal, rep, false)

	var directObj map[string]any
	if err := json.Unmarshal(directBuf.Bytes(), &directObj); err != nil {
		t.Fatalf("unmarshal direct: %v", err)
	}
	wantRaw, err := json.Marshal(slowVal)
	if err != nil {
		t.Fatal(err)
	}
	gotRaw, err := json.Marshal(directObj)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotRaw) != string(wantRaw) {
		t.Fatalf("direct JSON differs from slow DOM path:\nwant: %s\ngot:  %s", wantRaw, gotRaw)
	}
}
