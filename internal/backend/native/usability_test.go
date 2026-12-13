package native

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/yaklang/reify/schema"
	"github.com/yaklang/yaklang/common/yak/reify/core"
)

func TestResolveCallFocusPE32LeadingUnderscoreAndStdcall(t *testing.T) {
	boundaries := []core.FunctionBoundary{
		{Address: 0x401000, Size: 0x40, Name: "_he_gcd"},
		{Address: 0x401100, Size: 0x40, Name: "_main"},
		{Address: 0x401200, Size: 0x40, Name: "_win_cb@12"},
		{Address: 0x401300, Size: 0x40, Name: "_dup@4"},
		{Address: 0x401400, Size: 0x40, Name: "_dup@8"},
		{Address: 0x401500, Size: 0x40, Name: "exact"},
		{Address: 0x401600, Size: 0x40, Name: "_exact"},
	}

	if addr, snapped, err := resolveCallFocus(boundaries, "he_gcd"); err != nil || snapped || addr != 0x401000 {
		t.Fatalf("resolveCallFocus(he_gcd) = (0x%x, %v, %v), want 0x401000", addr, snapped, err)
	}
	if addr, snapped, err := resolveCallFocus(boundaries, "main"); err != nil || snapped || addr != 0x401100 {
		t.Fatalf("resolveCallFocus(main) = (0x%x, %v, %v), want 0x401100", addr, snapped, err)
	}
	if addr, snapped, err := resolveCallFocus(boundaries, "win_cb"); err != nil || snapped || addr != 0x401200 {
		t.Fatalf("resolveCallFocus(win_cb) = (0x%x, %v, %v), want 0x401200", addr, snapped, err)
	}
	if _, _, err := resolveCallFocus(boundaries, "dup"); err == nil {
		t.Fatalf("resolveCallFocus(dup) unexpectedly matched ambiguous stdcall names")
	}
	if addr, _, err := resolveCallFocus(boundaries, "exact"); err != nil || addr != 0x401500 {
		t.Fatalf("resolveCallFocus(exact) = (0x%x, %v), want exact match 0x401500", addr, err)
	}
}

func TestResolvePECallImportNameAndUCRTAnchors(t *testing.T) {
	const (
		textVA  = uint64(0x140001000)
		thunkVA = uint64(0x140001020)
		iatSlot = uint64(0x140005000)
	)
	raw := make([]byte, 0x100)
	off := int(thunkVA - textVA)
	// ff 25 <rel32> -> jmp qword ptr [rip + disp] targeting iatSlot
	raw[off] = 0xff
	raw[off+1] = 0x25
	binary.LittleEndian.PutUint32(raw[off+2:off+6], uint32(int32(iatSlot-(thunkVA+6))))

	reader, err := core.NewByteReader("test.text", bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("NewByteReader failed: %v", err)
	}
	artifact := &core.Artifact{
		Target: core.Target{Architecture: core.ArchAMD64, Bits: 64, ByteOrder: core.LittleEndian},
		Image: &core.Image{
			Sections: []core.Section{{
				Name:           ".text",
				VirtualAddress: textVA,
				FileOffset:     0,
				FileSize:       uint64(len(raw)),
				MemorySize:     uint64(len(raw)),
			}},
			IATSlots: map[uint64]string{
				iatSlot: "_o__get_wide_winmain_command_line",
			},
		},
		Reader: reader,
	}

	ins := &schema.Instruction{
		Address:       0x140001000,
		Text:          "call sub_0x140001020",
		TargetAddress: thunkVA,
	}
	got := resolvePECallImportName(artifact, ins)
	if got != "_o__get_wide_winmain_command_line" {
		t.Fatalf("resolvePECallImportName = %q, want _o__get_wide_winmain_command_line", got)
	}
	if !isPEPreMainAnchor(got) {
		t.Fatalf("isPEPreMainAnchor(%q) = false, want true", got)
	}
	if !isPECRTInitImport("_o__configure_wide_argv") {
		t.Fatalf("isPECRTInitImport(_o__configure_wide_argv) = false, want true")
	}
	tail := findPETailJump([]schema.Instruction{
		{Address: 0x1400019c0, Text: "sub rsp, 0x28"},
		{Address: 0x1400019c4, Text: "call sub_0x140001f98", TargetAddress: 0x140001f98},
		{Address: 0x1400019c9, Text: "add rsp, 0x28"},
		{Address: 0x1400019cd, Text: "jmp sub_0x140001840", TargetAddress: 0x140001840},
	})
	if tail != 0x140001840 {
		t.Fatalf("findPETailJump = 0x%x, want 0x140001840", tail)
	}
}

func TestResolvePE32AndARM64CallImport(t *testing.T) {
	// 1. x86-32 direct IAT indirect call: `call dword ptr [0x405000]`
	x86Artifact := &core.Artifact{
		Target: core.Target{Architecture: core.Arch386, Bits: 32, ByteOrder: core.LittleEndian},
		Image: &core.Image{
			IATSlots: map[uint64]string{
				0x405000: "__getmainargs",
			},
		},
	}
	got32 := resolvePECallImportName(x86Artifact, &schema.Instruction{
		Address: 0x401000,
		Text:    "call dword ptr [0x405000]",
	})
	if got32 != "__getmainargs" {
		t.Fatalf("x86 IAT indirect call = %q, want __getmainargs", got32)
	}

	// 2. ARM64 PE IAT thunk: adrp x16, .+0x4000; ldr x16, [x16, #0x20]; br x16
	const (
		textVA  = uint64(0x140001000)
		thunkVA = uint64(0x140001040)
		iatSlot = uint64(0x140005020)
	)
	raw := make([]byte, 0x100)
	off := int(thunkVA - textVA)
	// adrp x16, +4 pages (immhi=1, immlo=0 -> +0x4000): 0x90000030
	binary.LittleEndian.PutUint32(raw[off:], 0x90000030)
	// ldr x16, [x16, #0x20] (imm12=4): 0xf9401210
	binary.LittleEndian.PutUint32(raw[off+4:], 0xf9401210)
	// br x16: 0xd61f0200
	binary.LittleEndian.PutUint32(raw[off+8:], 0xd61f0200)
	reader, err := core.NewByteReader("arm64_pe.text", bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	armArtifact := &core.Artifact{
		Target: core.Target{Architecture: core.ArchARM64, Bits: 64, ByteOrder: core.LittleEndian},
		Image: &core.Image{
			Sections: []core.Section{{
				Name:           ".text",
				VirtualAddress: textVA,
				FileOffset:     0,
				FileSize:       uint64(len(raw)),
				MemorySize:     uint64(len(raw)),
			}},
			IATSlots: map[uint64]string{
				iatSlot: "_cexit",
			},
		},
		Reader: reader,
	}
	gotARM := resolvePECallImportName(armArtifact, &schema.Instruction{
		Address:       0x140001010,
		Text:          "bl .+0x30",
		TargetAddress: thunkVA,
	})
	if gotARM != "_cexit" {
		t.Fatalf("ARM64 IAT thunk = %q, want _cexit", gotARM)
	}
}
