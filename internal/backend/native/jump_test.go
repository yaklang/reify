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

func TestFillJumpTablesX64HoistedBarePtrAndARM64NegativeADR(t *testing.T) {
	// x86-64: hoisted `lea r11, ptr [rip+...]` (bare `ptr` from x86asm) > 30 insns before jmp.
	buf := make([]byte, 0x100)
	// Relative 32-bit offsets relative to table base 0x140004000.
	off0, off1, off2 := int32(-0x2f00), int32(-0x2ee0), int32(-0x2ec0)
	binary.LittleEndian.PutUint32(buf[0x00:], uint32(off0)) // 0x140001100
	binary.LittleEndian.PutUint32(buf[0x04:], uint32(off1)) // 0x140001120
	binary.LittleEndian.PutUint32(buf[0x08:], uint32(off2)) // 0x140001140
	reader, err := core.NewByteReader("hoisted.exe", bytes.NewReader(buf), int64(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	artifact := &core.Artifact{
		Target: core.Target{Architecture: core.ArchAMD64, Bits: 64, ByteOrder: core.LittleEndian},
		Image: &core.Image{
			Sections: []core.Section{{Name: ".rdata", VirtualAddress: 0x140004000, FileOffset: 0, FileSize: 0x100, MemorySize: 0x100}},
		},
		Reader: reader,
	}
	insns := []schema.Instruction{
		// 0x140001000 + len(7) + 0x2ff9 = 0x140004000
		{Address: 0x140001000, Bytes: "4c 8d 1d f9 2f 00 00", Text: "lea r11, ptr [rip+0x2ff9]"},
	}
	for i := 0; i < 32; i++ {
		insns = append(insns, schema.Instruction{Address: 0x140001010 + uint64(i*2), Bytes: "90 90", Text: "nop"})
	}
	insns = append(insns,
		schema.Instruction{Address: 0x140001060, Text: "cmp eax, 0x2"},
		schema.Instruction{Address: 0x140001063, Text: "ja 0x140001200"},
		schema.Instruction{Address: 0x140001069, Text: "movsxd rax, dword ptr [r11+rax*4]"},
		schema.Instruction{Address: 0x14000106d, Text: "add rax, r11"},
		schema.Instruction{Address: 0x140001070, Text: "jmp rax"},
	)
	report := &schema.Report{Instructions: insns}
	fillJumpTables(report, artifact)
	if len(report.JumpTables) != 1 || !report.JumpTables[0].Resolved || report.JumpTables[0].Count != 3 {
		t.Fatalf("hoisted x64 bare-ptr jump table failed: %+v", report.JumpTables)
	}
	if report.JumpTables[0].Targets[0] != 0x140001100 || report.JumpTables[0].Targets[2] != 0x140001140 {
		t.Fatalf("unexpected hoisted x64 targets: %x", report.JumpTables[0].Targets)
	}

	// ARM64: hoisted adrp+add and negative adr offset `adr x9, .-0x20`.
	armBuf := make([]byte, 0x100)
	armBuf[0x10] = 0 // base 0x140001838 + 0*4
	armBuf[0x11] = 4 // base 0x140001838 + 4*4 = 0x140001848
	armReader, err := core.NewByteReader("arm64_neg.exe", bytes.NewReader(armBuf), int64(len(armBuf)))
	if err != nil {
		t.Fatal(err)
	}
	armArtifact := &core.Artifact{
		Target: core.Target{Architecture: core.ArchARM64, Bits: 64, ByteOrder: core.LittleEndian},
		Image: &core.Image{
			Sections: []core.Section{{Name: ".rdata", VirtualAddress: 0x140004000, FileOffset: 0, FileSize: 0x100, MemorySize: 0x100}},
		},
		Reader: armReader,
	}
	armReport := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x140001800, Text: "adrp x8, .+0x3000"},
			{Address: 0x140001804, Text: "add x8, x8, #0x10"},
			{Address: 0x140001850, Text: "cmp x0, #0x1"},
			{Address: 0x140001854, Text: "b.hi .+0x40"},
			{Address: 0x140001858, Text: "adr x9, .-0x20"},
			{Address: 0x14000185c, Text: "ldrb w10, [x8,x0]"},
			{Address: 0x140001860, Text: "add x9, x9, x10, lsl #2"},
			{Address: 0x140001864, Text: "br x9"},
		},
	}
	fillJumpTables(armReport, armArtifact)
	if len(armReport.JumpTables) != 1 || !armReport.JumpTables[0].Resolved || armReport.JumpTables[0].Count != 2 {
		t.Fatalf("arm64 negative-adr jump table failed: %+v", armReport.JumpTables)
	}
	if armReport.JumpTables[0].Targets[0] != 0x140001838 || armReport.JumpTables[0].Targets[1] != 0x140001848 {
		t.Fatalf("unexpected arm64 negative-adr targets: %x", armReport.JumpTables[0].Targets)
	}
}

func makeJTArtifact(t *testing.T, arch core.Architecture, bits int, order core.ByteOrder, base uint64, buf []byte) *core.Artifact {
	t.Helper()
	reader, err := core.NewByteReader("jt.bin", bytes.NewReader(buf), int64(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	return &core.Artifact{
		Target: core.Target{Architecture: arch, Bits: bits, ByteOrder: order},
		Image: &core.Image{
			Sections: []core.Section{{Name: ".rodata", VirtualAddress: base, FileOffset: 0, FileSize: uint64(len(buf)), MemorySize: uint64(len(buf))}},
		},
		Reader: reader,
	}
}

func putI32LE(buf []byte, off int, v int32) { binary.LittleEndian.PutUint32(buf[off:], uint32(v)) }
func putI32BE(buf []byte, off int, v int32) { binary.BigEndian.PutUint32(buf[off:], uint32(v)) }

func TestFillJumpTablesX64ClangO0SubBound(t *testing.T) {
	buf := make([]byte, 0x100)
	putI32LE(buf, 0x00, -0x1000)
	putI32LE(buf, 0x04, -0xfe0)
	putI32LE(buf, 0x08, -0xfc0)
	art := makeJTArtifact(t, core.ArchAMD64, 64, core.LittleEndian, 0x140003000, buf)
	rep := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x14000145a, Text: "sub rax, 0x2"},
			{Address: 0x14000145e, Text: "jnbe 0x140001b4d"},
			{Address: 0x140001468, Bytes: "48 8d 05 91 1b 00 00", Text: "lea rax, ptr [rip+0x1b91]"},
			{Address: 0x14000146f, Text: "movsxd rcx, dword ptr [rax+rcx*4]"},
			{Address: 0x140001473, Text: "add rax, rcx"},
			{Address: 0x140001476, Text: "jmp rax"},
		},
	}
	fillJumpTables(rep, art)
	if len(rep.JumpTables) != 1 || !rep.JumpTables[0].Resolved || rep.JumpTables[0].Count != 3 {
		t.Fatalf("x64 -O0 sub bound failed: %+v", rep.JumpTables)
	}
	if rep.JumpTables[0].Targets[0] != 0x140002000 || rep.JumpTables[0].Targets[2] != 0x140002040 {
		t.Fatalf("unexpected targets: %x", rep.JumpTables[0].Targets)
	}
}

func TestFillJumpTablesARM32AndThumb2(t *testing.T) {
	// 1. ARM32 relative table: `add r1, pc, #12; ldr r0, [r1, r0, lsl #2]; add pc, r1, r0`
	buf := make([]byte, 0x100)
	binary.LittleEndian.PutUint32(buf[0x00:], 0x100) // 0xb0 + 0x100 = 0x1b0
	binary.LittleEndian.PutUint32(buf[0x04:], 0x120) // 0xb0 + 0x120 = 0x1d0
	binary.LittleEndian.PutUint32(buf[0x08:], 0x140) // 0xb0 + 0x140 = 0x1f0
	art := makeJTArtifact(t, core.ArchARM, 32, core.LittleEndian, 0xb0, buf)
	rep := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x90, Bytes: "02 00 50 e3", Text: "cmp r0, #2"},
			{Address: 0x94, Bytes: "10 00 00 8a", Text: "bhi .+0x48"},
			{Address: 0x9c, Bytes: "0c 10 8f e2", Text: "add r1, pc, #12"},
			{Address: 0xa8, Bytes: "00 01 91 e7", Text: "ldr r0, [r1, r0, lsl #2]"},
			{Address: 0xac, Bytes: "00 f0 81 e0", Text: "add pc, r1, r0"},
		},
	}
	fillJumpTables(rep, art)
	if len(rep.JumpTables) != 1 || !rep.JumpTables[0].Resolved || rep.JumpTables[0].Count != 3 || rep.JumpTables[0].TableAddress != 0xb0 {
		t.Fatalf("arm32 relative jump table failed: %+v", rep.JumpTables)
	}
	if rep.JumpTables[0].Targets[0] != 0x1b0 || rep.JumpTables[0].Targets[2] != 0x1f0 {
		t.Fatalf("arm32 targets = %x", rep.JumpTables[0].Targets)
	}

	// 2. Thumb-2 TBH (and raw-byte fallback): base 0xa0, halfwords {0x40, 0x48, 0x50} -> {0x120, 0x130, 0x140}
	tbBuf := make([]byte, 0x100)
	binary.LittleEndian.PutUint16(tbBuf[0x00:], 0x40)
	binary.LittleEndian.PutUint16(tbBuf[0x02:], 0x48)
	binary.LittleEndian.PutUint16(tbBuf[0x04:], 0x50)
	tbArt := makeJTArtifact(t, core.ArchARM, 32, core.LittleEndian, 0xa0, tbBuf)
	tbRep := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x90, Bytes: "02 28", Text: "cmp r0, #2"},
			{Address: 0x92, Bytes: "00 f2 50 80", Text: "bhi .+0xa4"},
			{Address: 0x9c, Bytes: "df e8 10 f0", Text: "tbh [pc, r0, lsl #1]"},
		},
	}
	fillJumpTables(tbRep, tbArt)
	if len(tbRep.JumpTables) != 1 || !tbRep.JumpTables[0].Resolved || tbRep.JumpTables[0].EntrySize != 2 || tbRep.JumpTables[0].Count != 3 {
		t.Fatalf("thumb2 tbh jump table failed: %+v", tbRep.JumpTables)
	}
	if tbRep.JumpTables[0].Targets[0] != 0x120 || tbRep.JumpTables[0].Targets[2] != 0x140 {
		t.Fatalf("thumb2 tbh targets = %x", tbRep.JumpTables[0].Targets)
	}
}

func TestFillJumpTablesLoong64RISCVMIPSPPCS390X(t *testing.T) {
	// 1. LoongArch64 (Go 1.26 abs64): PCALAU12I + ADDI.D + ALSL.D + LD.D + jr
	lBuf := make([]byte, 0x100)
	binary.LittleEndian.PutUint64(lBuf[0x40:], 0xb462c)
	binary.LittleEndian.PutUint64(lBuf[0x48:], 0xb463c)
	binary.LittleEndian.PutUint64(lBuf[0x50:], 0xb464c)
	lArt := makeJTArtifact(t, core.ArchLOONG64, 64, core.LittleEndian, 0xf1400, lBuf)
	lRep := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0xb4610, Text: "ORI $a3, $zero, 0x2"},
			{Address: 0xb4614, Text: "BLTU $a3, $a0, 660"},
			{Address: 0xb4618, Text: "PCALAU12I $a3, 61"},
			{Address: 0xb461c, Text: "ADDI.D $a3, $a3, 1088"},
			{Address: 0xb4620, Text: "ALSL.D $s7, $a0, $a3, 0x3"},
			{Address: 0xb4624, Text: "LD.D $s7, $s7, 0"},
			{Address: 0xb4628, Text: "jr $s7"},
		},
	}
	fillJumpTables(lRep, lArt)
	if len(lRep.JumpTables) != 1 || !lRep.JumpTables[0].Resolved || lRep.JumpTables[0].Count != 3 || lRep.JumpTables[0].TableAddress != 0xf1440 {
		t.Fatalf("loong64 jump table failed: %+v", lRep.JumpTables)
	}
	if lRep.JumpTables[0].Targets[0] != 0xb462c || lRep.JumpTables[0].Targets[2] != 0xb464c {
		t.Fatalf("loong64 targets = %x", lRep.JumpTables[0].Targets)
	}

	// 2. RISC-V 64 (PIC rel32): AUIPC + ADDI + SLLI + ADD + LW + ADD + JALR
	rvBuf := make([]byte, 0x100)
	putI32LE(rvBuf, 0x00, -0x1000) // 0x12000 - 0x1000 = 0x11000
	putI32LE(rvBuf, 0x04, -0xfe0)  // 0x11020
	rvArt := makeJTArtifact(t, core.ArchRISCV64, 64, core.LittleEndian, 0x12000, rvBuf)
	rvRep := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x10100, Text: "SLTIU x5, x10, 2"},
			{Address: 0x10104, Text: "BEQ x5, x0, 128"},
			{Address: 0x10108, Text: "AUIPC x6, 2"},
			{Address: 0x1010c, Text: "ADDI x6, x6, -264"}, // 0x12108 - 264 = 0x12000
			{Address: 0x10110, Text: "SLLI x7, x10, 2"},
			{Address: 0x10114, Text: "ADD x7, x6, x7"},
			{Address: 0x10118, Text: "LW x7, 0(x7)"},
			{Address: 0x1011c, Text: "ADD x7, x6, x7"},
			{Address: 0x10120, Text: "JALR x0, 0(x7)"},
		},
	}
	fillJumpTables(rvRep, rvArt)
	if len(rvRep.JumpTables) != 1 || !rvRep.JumpTables[0].Resolved || rvRep.JumpTables[0].Count != 2 || rvRep.JumpTables[0].TableAddress != 0x12000 {
		t.Fatalf("riscv64 jump table failed: %+v", rvRep.JumpTables)
	}
	if rvRep.JumpTables[0].Targets[0] != 0x11000 || rvRep.JumpTables[0].Targets[1] != 0x11020 {
		t.Fatalf("riscv64 targets = %x", rvRep.JumpTables[0].Targets)
	}

	// 3. MIPS32 Big-Endian: LUI + ADDIU + SLL + ADDU + LW + JR
	mBuf := make([]byte, 0x100)
	binary.BigEndian.PutUint32(mBuf[0x00:], 0x401040)
	binary.BigEndian.PutUint32(mBuf[0x04:], 0x401060)
	binary.BigEndian.PutUint32(mBuf[0x08:], 0x401080)
	mArt := makeJTArtifact(t, core.ArchMIPS, 32, core.BigEndian, 0x410000, mBuf)
	mRep := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x401000, Text: "sltiu v0, a0, 3"},
			{Address: 0x401004, Text: "beq v0, zero, 128"},
			{Address: 0x401008, Text: "lui t0, 0x41"},
			{Address: 0x40100c, Text: "addiu t0, t0, 0"},
			{Address: 0x401010, Text: "sll t1, a0, 2"},
			{Address: 0x401014, Text: "addu t1, t0, t1"},
			{Address: 0x401018, Text: "lw t1, 0(t1)"},
			{Address: 0x40101c, Text: "jr t1"},
		},
	}
	fillJumpTables(mRep, mArt)
	if len(mRep.JumpTables) != 1 || !mRep.JumpTables[0].Resolved || mRep.JumpTables[0].Count != 3 {
		t.Fatalf("mips jump table failed: %+v", mRep.JumpTables)
	}
	if mRep.JumpTables[0].Targets[0] != 0x401040 || mRep.JumpTables[0].Targets[2] != 0x401080 {
		t.Fatalf("mips targets = %x", mRep.JumpTables[0].Targets)
	}

	// 4. PPC64LE: ADDIS + ADDI + LWAX + ADD + MTCTR + BCTR
	pBuf := make([]byte, 0x100)
	putI32LE(pBuf, 0x00, -0x2000) // 0x12000 - 0x2000 = 0x10000
	putI32LE(pBuf, 0x04, -0x1fe0) // 0x10020
	pArt := makeJTArtifact(t, core.ArchPPC64, 64, core.LittleEndian, 0x12000, pBuf)
	pRep := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x10080, Text: "cmpldi CR0, r3, 1"},
			{Address: 0x10084, Text: "bc 12, Cond0GT, PC+0x80"},
			{Address: 0x10088, Text: "addis r9, 0, 1"},
			{Address: 0x1008c, Text: "addi r9, r9, 8192"}, // 0x10000 + 0x2000 = 0x12000
			{Address: 0x10090, Text: "lwax r10, r9, r4"},
			{Address: 0x10094, Text: "add r10, r9, r10"},
			{Address: 0x10098, Text: "mtspr SpReg(9), r10"},
			{Address: 0x1009c, Text: "bctr"},
		},
	}
	fillJumpTables(pRep, pArt)
	if len(pRep.JumpTables) != 1 || !pRep.JumpTables[0].Resolved || pRep.JumpTables[0].Count != 2 {
		t.Fatalf("ppc64le jump table failed: %+v", pRep.JumpTables)
	}
	if pRep.JumpTables[0].Targets[0] != 0x10000 || pRep.JumpTables[0].Targets[1] != 0x10020 {
		t.Fatalf("ppc64le targets = %x", pRep.JumpTables[0].Targets)
	}

	// 5. s390x Big-Endian: LARL + LGF + AGR + BR
	sBuf := make([]byte, 0x100)
	putI32BE(sBuf, 0x00, -0x1000) // 0x22000 - 0x1000 = 0x21000
	putI32BE(sBuf, 0x04, -0xfe0)  // 0x21020
	putI32BE(sBuf, 0x08, -0xfc0)  // 0x21040
	sArt := makeJTArtifact(t, core.ArchS390X, 64, core.BigEndian, 0x22000, sBuf)
	sRep := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x20100, Text: "clgijh %r2,2,0x20300"},
			{Address: 0x20106, Text: "larl %r3,0x22000"},
			{Address: 0x2010c, Text: "sllg %r1,%r2,2"},
			{Address: 0x20112, Text: "lgf %r1,0(%r1,%r3)"},
			{Address: 0x20118, Text: "agr %r1,%r3"},
			{Address: 0x2011c, Text: "br %r1"},
		},
	}
	fillJumpTables(sRep, sArt)
	if len(sRep.JumpTables) != 1 || !sRep.JumpTables[0].Resolved || sRep.JumpTables[0].Count != 3 {
		t.Fatalf("s390x jump table failed: %+v", sRep.JumpTables)
	}
	if sRep.JumpTables[0].Targets[0] != 0x21000 || sRep.JumpTables[0].Targets[2] != 0x21040 {
		t.Fatalf("s390x targets = %x", sRep.JumpTables[0].Targets)
	}
}
