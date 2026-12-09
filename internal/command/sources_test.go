package command

import "testing"

func TestParseXrefSources(t *testing.T) {
	all, err := ParseXrefSources("")
	if err != nil || !all.Instructions || !all.Relocations || !all.GOT || !all.DataPointers {
		t.Fatalf("all=%+v err=%v", all, err)
	}
	insn, err := ParseXrefSources("insn")
	if err != nil || !insn.Instructions || insn.Relocations || insn.GOT || insn.DataPointers {
		t.Fatalf("insn=%+v err=%v", insn, err)
	}
	if _, err := ParseXrefSources("nope"); err == nil {
		t.Fatal("unknown source accepted")
	}
	if _, err := ParseXrefSources(","); err == nil {
		t.Fatal("empty source list accepted")
	}
}
