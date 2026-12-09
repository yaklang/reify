package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestFlagsAfterPositionals(t *testing.T) {
	f := newFlags("structs")
	jsonOut := f.JSON()
	maxStructs := f.MaxStructs()
	positionals, err := f.parse([]string{"/bin/ls", "--json", "--max-structs", "3"})
	if err != nil {
		t.Fatal(err)
	}
	if len(positionals) != 1 || positionals[0] != "/bin/ls" {
		t.Fatalf("positionals: %v", positionals)
	}
	if !*jsonOut || *maxStructs != 3 {
		t.Fatalf("flags: json=%v max=%d", *jsonOut, *maxStructs)
	}
}

func TestFlagsBoolDoesNotEatValue(t *testing.T) {
	f := newFlags("detect")
	jsonOut := f.JSON()
	positionals, err := f.parse([]string{"--json", "/bin/ls"})
	if err != nil {
		t.Fatal(err)
	}
	if !*jsonOut || len(positionals) != 1 || positionals[0] != "/bin/ls" {
		t.Fatalf("json=%v positionals=%v", *jsonOut, positionals)
	}
}

func TestFlagsRejectUnknown(t *testing.T) {
	var warnings bytes.Buffer
	f := newFlags("detect", &warnings)
	_, err := f.parse([]string{"--nope"})
	if err == nil || !strings.Contains(err.Error(), "unknown flag") || !strings.Contains(err.Error(), "--nope") {
		t.Fatalf("err=%v warnings=%q", err, warnings.String())
	}
}
