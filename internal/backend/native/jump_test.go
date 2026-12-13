package native

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/yaklang/yaklang/common/yak/reify/core"

	"github.com/yaklang/reify/schema"
)

func TestFillJumpTablesX86Absolute32Bit(t *testing.T) {
	// 3-entry absolute 32-bit jump table at 0x404000
	buf := make([]byte, 0x100)
	binary.LittleEndian.PutUint32(buf[0x00:], 0x401020)
	binary.LittleEndian.PutUint32(buf[0x04:], 0x401030)
	binary.LittleEndian.PutUint32(buf[0x08:], 0x401040)
	reader, err := core.NewByteReader("x86.exe", bytes.NewReader(buf), int64(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	artifact := &core.Artifact{
		Target: core.Target{Architecture: core.Arch386, Bits: 32, ByteOrder: core.LittleEndian},
		Image: &core.Image{
			Sections: []core.Section{{Name: ".rdata", VirtualAddress: 0x404000, FileOffset: 0, FileSize: 0x100, MemorySize: 0x100}},
		},
		Reader: reader,
	}
	report := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x401000, Text: "mov edx, 0x2"},
			{Address: 0x401005, Text: "cmp edx, ecx"},
			{Address: 0x401007, Text: "sbb eax, dword ptr [esp+0xc]"},
			{Address: 0x40100b, Text: "jb 0x401050"},
			{Address: 0x401011, Text: "jmp dword ptr [ecx*4+0x404000]"},
		},
	}
	fillJumpTables(report, artifact)
	if len(report.JumpTables) != 1 {
		t.Fatalf("expected 1 jump table, got %d", len(report.JumpTables))
	}
	jt := report.JumpTables[0]
	if !jt.Resolved || jt.EntrySize != 4 || jt.Count != 3 || jt.TableAddress != 0x404000 {
		t.Fatalf("unexpected jump table: %+v", jt)
	}
	want := []uint64{0x401020, 0x401030, 0x401040}
	for i, w := range want {
		if jt.Targets[i] != w {
			t.Fatalf("target[%d] = 0x%x, want 0x%x", i, jt.Targets[i], w)
		}
	}
}

func TestFillJumpTablesARM64ByteRelativeAndAbsolute64(t *testing.T) {
	// 1. Clang-style ARM64 byte-offset jump table (ldrb + adr + add lsl #2 + br)
	buf := make([]byte, 0x100)
	buf[0x10] = 0 // base + 0*4 = 0x140001868
	buf[0x11] = 2 // base + 2*4 = 0x140001870
	buf[0x12] = 5 // base + 5*4 = 0x14000187c
	// 2. Go-style ARM64 absolute 8-byte pointer table at offset 0x40 (0x140004040)
	binary.LittleEndian.PutUint64(buf[0x40:], 0x140002010)
	binary.LittleEndian.PutUint64(buf[0x48:], 0x140002020)

	reader, err := core.NewByteReader("arm64.exe", bytes.NewReader(buf), int64(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	artifact := &core.Artifact{
		Target: core.Target{Architecture: core.ArchARM64, Bits: 64, ByteOrder: core.LittleEndian},
		Image: &core.Image{
			Sections: []core.Section{{Name: ".rdata", VirtualAddress: 0x140004000, FileOffset: 0, FileSize: 0x100, MemorySize: 0x100}},
		},
		Reader: reader,
	}

	report1 := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x140001848, Text: "cmp x0, #0x2"},
			{Address: 0x14000184c, Text: "b.hi .+0xa8"},
			{Address: 0x140001850, Text: "adrp x8, .+0x3000"},
			{Address: 0x140001854, Text: "add x8, x8, #0x10"},
			{Address: 0x140001858, Text: "adr x9, .+0x10"},
			{Address: 0x14000185c, Text: "ldrb w10, [x8,x0]"},
			{Address: 0x140001860, Text: "add x9, x9, x10, lsl #2"},
			{Address: 0x140001864, Text: "br x9"},
		},
	}
	fillJumpTables(report1, artifact)
	if len(report1.JumpTables) != 1 || !report1.JumpTables[0].Resolved || report1.JumpTables[0].EntrySize != 1 || report1.JumpTables[0].Count != 3 {
		t.Fatalf("unexpected arm64 byte jump table: %+v", report1.JumpTables)
	}
	want1 := []uint64{0x140001868, 0x140001870, 0x14000187c}
	for i, w := range want1 {
		if report1.JumpTables[0].Targets[i] != w {
			t.Fatalf("arm64 byte target[%d] = 0x%x, want 0x%x", i, report1.JumpTables[0].Targets[i], w)
		}
	}

	report2 := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x140001900, Text: "cmp x0, #0x1"},
			{Address: 0x140001904, Text: "b.hi .+0x50"},
			{Address: 0x140001908, Text: "adrp x2, .+0x3000"},
			{Address: 0x14000190c, Text: "add x2, x2, #0x40"},
			{Address: 0x140001910, Text: "ldr x27, [x2,x0,lsl #3]"},
			{Address: 0x140001914, Text: "br x27"},
		},
	}
	fillJumpTables(report2, artifact)
	if len(report2.JumpTables) != 1 || !report2.JumpTables[0].Resolved || report2.JumpTables[0].EntrySize != 8 || report2.JumpTables[0].Count != 2 {
		t.Fatalf("unexpected arm64 abs64 jump table: %+v", report2.JumpTables)
	}
	if report2.JumpTables[0].Targets[0] != 0x140002010 || report2.JumpTables[0].Targets[1] != 0x140002020 {
		t.Fatalf("unexpected arm64 abs64 targets: %x", report2.JumpTables[0].Targets)
	}
}
