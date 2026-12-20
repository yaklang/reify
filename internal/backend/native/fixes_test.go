package native

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/core/symbol"

	"github.com/yaklang/reify/schema"
)

func TestParseRIPDisplacementNegativeAndPositive(t *testing.T) {
	cases := []struct {
		raw  string
		want int64
	}{
		{"+0x20", 0x20},
		{"-0x20", -0x20},
		{"-16", -16},
		{"+ 0x10", 0x10},
		{"- 0x10", -0x10},
		{"0xffffffff", -1},
	}
	for _, tc := range cases {
		got, err := parseRIPDisplacement(tc.raw)
		if err != nil {
			t.Fatalf("parseRIPDisplacement(%q): %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("parseRIPDisplacement(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}

	ins := schema.Instruction{Address: 0x401000, Bytes: "48 8d 05 e0 ff ff ff"}
	target, ok := ripTargetAddress(ins, "lea rax, [rip-0x20]")
	if !ok || target != 0x400fe7 {
		t.Fatalf("negative rip target = (0x%x, %v), want (0x400fe7, true)", target, ok)
	}
}

func TestFillInstructionsUsesIndexedSymbolsAndRelocs(t *testing.T) {
	image := &core.Image{
		Sections: []core.Section{{Name: ".text", VirtualAddress: 0x401000, FileOffset: 0x1000, FileSize: 0x1000, MemorySize: 0x1000}},
		Relocations: []core.Relocation{
			{Address: 0x400fe0, Symbol: "puts@GLIBC_2.2.5", Value: 0x404000},
		},
	}
	image.SetSymbols([]symbol.Symbol{
		{Name: "g_banner", Address: 0x400fe7, Kind: symbol.SymbolObject},
	})
	artifact := &core.Artifact{Image: image}
	report := schema.New("disasm")
	text := "0x401000 48 8d 3d e0 ff ff ff lea rdi, [rip-0x20]\n0x401007 ff 15 d3 ff ff ff call qword ptr [rip-0x2d]"
	fillInstructionsWithBoundaries(report, artifact, text, "calls,imports", false, []core.FunctionBoundary{
		{Name: "main", Address: 0x401000, Size: 0x40},
	})
	if len(report.Instructions) != 2 {
		t.Fatalf("got %d instructions, want 2", len(report.Instructions))
	}
	if report.Instructions[0].Target != "g_banner" || report.Instructions[0].TargetKind != "symbol" {
		t.Fatalf("negative rip symbol = %+v", report.Instructions[0])
	}
	if report.Instructions[1].Target != "puts@GLIBC_2.2.5" || report.Instructions[1].TargetKind != "import" {
		t.Fatalf("negative rip indirect import = %+v", report.Instructions[1])
	}
}

func TestFillJumpTablesIntelAndATT(t *testing.T) {
	tableAddr := uint64(0x140003000)
	entries := []int32{-0x2000, -0x1ff0, -0x1fe0, -0x1fd0}
	buf := make([]byte, len(entries)*4)
	for i, delta := range entries {
		binary.LittleEndian.PutUint32(buf[i*4:], uint32(delta))
	}
	reader, err := core.NewByteReader("mem", bytes.NewReader(buf), int64(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	artifact := &core.Artifact{
		Target: core.Target{Architecture: core.ArchAMD64, Bits: 64, ByteOrder: core.LittleEndian},
		Reader: reader,
		Image: &core.Image{
			Sections: []core.Section{
				{Name: ".rdata", VirtualAddress: tableAddr, FileOffset: 0, FileSize: uint64(len(buf)), MemorySize: uint64(len(buf))},
			},
		},
	}

	// Intel syntax switch with cmp ecx, 3; ja default (inclusive -> 4 entries)
	intelReport := schema.New("disasm")
	intelReport.Instructions = []schema.Instruction{
		{Address: 0x140001000, Bytes: "83 f9 03", Text: "cmp ecx, 0x3"},
		{Address: 0x140001003, Bytes: "77 50", Text: "ja 0x140001055"},
		{Address: 0x140001005, Bytes: "48 8d 15 f4 1f 00 00", Text: "lea rdx, [rip+0x1ff4]"},
		{Address: 0x14000100c, Bytes: "48 63 04 82", Text: "movsxd rax, dword ptr [rdx+rax*4]"},
		{Address: 0x140001010, Bytes: "48 01 d0", Text: "add rax, rdx"},
		{Address: 0x140001013, Bytes: "ff e0", Text: "jmp rax"},
	}
	fillJumpTables(intelReport, artifact)
	if len(intelReport.JumpTables) != 1 || !intelReport.JumpTables[0].Resolved || len(intelReport.JumpTables[0].Targets) != 4 {
		t.Fatalf("intel jump tables = %+v", intelReport.JumpTables)
	}
	if intelReport.JumpTables[0].Targets[0] != 0x140001000 || intelReport.JumpTables[0].Targets[3] != 0x140001030 {
		t.Fatalf("intel targets = %#x", intelReport.JumpTables[0].Targets)
	}

	// AT&T syntax switch with cmp $4, %eax; jae default (exclusive -> 4 entries)
	attReport := schema.New("disasm")
	attReport.Instructions = []schema.Instruction{
		{Address: 0x140001000, Bytes: "83 f8 04", Text: "cmpl $4, %eax"},
		{Address: 0x140001003, Bytes: "73 50", Text: "jae 0x140001055"},
		{Address: 0x140001005, Bytes: "48 8d 1d f4 1f 00 00", Text: "leaq 0x1ff4(%rip), %rbx"},
		{Address: 0x14000100c, Bytes: "48 63 04 83", Text: "movslq (%rbx,%rax,4), %rax"},
		{Address: 0x140001010, Bytes: "48 01 d8", Text: "add %rbx, %rax"},
		{Address: 0x140001013, Bytes: "ff e0", Text: "jmp *%rax"},
	}
	fillJumpTables(attReport, artifact)
	if len(attReport.JumpTables) != 1 || !attReport.JumpTables[0].Resolved || len(attReport.JumpTables[0].Targets) != 4 {
		t.Fatalf("att jump tables = %+v", attReport.JumpTables)
	}
}

func TestSimpleRegisterMoveParsesRegisterOperand(t *testing.T) {
	reg, val, ok := simpleRegisterMove("mov rdi, 0x401234")
	if !ok || reg != "rdi" || val != "0x401234" {
		t.Fatalf("simpleRegisterMove = (%q, %q, %v), want (rdi, 0x401234, true)", reg, val, ok)
	}
	reg, val, ok = simpleRegisterMove("mov edi, 0x401234")
	if !ok || reg != "edi" || val != "0x401234" {
		t.Fatalf("simpleRegisterMove(edi) = (%q, %q, %v)", reg, val, ok)
	}
}

func TestTableBigEndianAnd32BitPointers(t *testing.T) {
	be4 := []byte{0x12, 0x34, 0x56, 0x78}
	if got := readTableUint(be4, core.BigEndian); got != 0x12345678 {
		t.Fatalf("big endian u32 = 0x%x, want 0x12345678", got)
	}
	if got := readTableUint(be4, core.LittleEndian); got != 0x78563412 {
		t.Fatalf("little endian u32 = 0x%x, want 0x78563412", got)
	}
	field32, err := parseTableFieldWithPtrSize("name:ptr:cstr@4", 4)
	if err != nil || field32.Size != 4 {
		t.Fatalf("32-bit ptr field = (%+v, %v), want size 4", field32, err)
	}
	field64, err := parseTableFieldWithPtrSize("name:ptr@8", 8)
	if err != nil || field64.Size != 8 {
		t.Fatalf("64-bit ptr field = (%+v, %v), want size 8", field64, err)
	}
}

func TestFillPackingDistinguishesZeroVaddrSections(t *testing.T) {
	// Two non-allocated sections (vaddr=0) with very different entropies.
	zeros := make([]byte, 256)
	varied := make([]byte, 256)
	for i := range varied {
		varied[i] = byte(i)
	}
	payload := append(zeros, varied...)
	reader, err := core.NewByteReader("mem", bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		t.Fatal(err)
	}
	artifact := &core.Artifact{
		Reader: reader,
		Image: &core.Image{
			Sections: []core.Section{
				{Name: ".comment", VirtualAddress: 0, FileOffset: 0, FileSize: 256},
				{Name: ".symtab", VirtualAddress: 0, FileOffset: 256, FileSize: 256},
			},
		},
	}
	report := schema.New("detect")
	fillSections(report, artifact)
	fillPacking(context.Background(), report, artifact)
	if len(report.Sections) != 2 {
		t.Fatalf("got %d sections", len(report.Sections))
	}
	if report.Sections[0].Entropy != 0 {
		t.Fatalf(".comment entropy = %v, want 0", report.Sections[0].Entropy)
	}
	if report.Sections[1].Entropy < 7.9 {
		t.Fatalf(".symtab entropy = %v, want ~8.0", report.Sections[1].Entropy)
	}
}

func TestArtifactCacheReuseConcurrencyAndClose(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("no executable: %v", err)
	}
	ctx, closeCache := EnsureArtifactCache(context.Background())
	defer closeCache()

	var wg sync.WaitGroup
	ptrs := make([]*core.Artifact, 8)
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			art, release, aErr := inspectArtifact(ctx, exe, Options{}, false)
			if aErr != nil {
				errs[idx] = aErr
				return
			}
			defer release()
			ptrs[idx] = art
			if _, _, bErr := discoverBoundaries(ctx, art); bErr != nil {
				errs[idx] = bErr
			}
		}(i)
	}
	wg.Wait()
	for i, aErr := range errs {
		if aErr != nil {
			t.Fatalf("worker %d: %v", i, aErr)
		}
		if ptrs[i] == nil {
			t.Fatalf("worker %d returned nil artifact", i)
		}
	}
	// Serial acquire after warm cache must return the exact same pointer.
	a1, r1, err := inspectArtifact(ctx, exe, Options{}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer r1()
	a2, r2, err := inspectArtifact(ctx, exe, Options{}, true) // lite reuses full
	if err != nil {
		t.Fatal(err)
	}
	defer r2()
	if a1 != a2 {
		t.Fatalf("expected lite request to reuse cached full artifact")
	}
}

func BenchmarkFillInstructionsLargeSymtab(b *testing.B) {
	const numSyms = 10000
	syms := make([]symbol.Symbol, numSyms)
	for i := range syms {
		syms[i] = symbol.Symbol{
			Name:    fmt.Sprintf("sym_%d", i),
			Address: uint64(0x500000 + i*16),
			Kind:    symbol.SymbolObject,
		}
	}
	image := &core.Image{
		Sections: []core.Section{{Name: ".text", VirtualAddress: 0x401000, FileOffset: 0x1000, FileSize: 0x10000, MemorySize: 0x10000}},
	}
	image.SetSymbols(syms)
	artifact := &core.Artifact{Image: image}
	var lines bytes.Buffer
	for i := 0; i < 200; i++ {
		addr := uint64(0x401000 + i*7)
		disp := int64(0x500000+(i*37%numSyms)*16) - int64(addr+7)
		fmt.Fprintf(&lines, "0x%x 48 8d 05 00 00 00 00 lea rax, [rip+0x%x]\n", addr, disp)
	}
	text := lines.String()
	bounds := []core.FunctionBoundary{{Name: "bench_fn", Address: 0x401000, Size: 0x10000}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		report := schema.New("disasm")
		fillInstructionsWithBoundaries(report, artifact, text, "calls,imports", false, bounds)
	}
}

func BenchmarkArtifactCacheHit(b *testing.B) {
	exe, err := os.Executable()
	if err != nil {
		b.Skip(err)
	}
	ctx, closeCache := EnsureArtifactCache(context.Background())
	defer closeCache()
	art, rel, err := inspectArtifact(ctx, exe, Options{}, false)
	if err != nil {
		b.Fatal(err)
	}
	rel()
	_ = art
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, release, err := inspectArtifact(ctx, exe, Options{}, false)
		if err != nil {
			b.Fatal(err)
		}
		release()
	}
}

func buildMinimalPPC64OpdELF(textAddr, opdAddr uint64) []byte {
	const (
		ehdrSize    = 64
		shdrSize    = 64
		numSections = 6 // NULL, .text, .opd, .shstrtab, .strtab, .symtab
	)
	shstr := []byte("\x00.text\x00.opd\x00.shstrtab\x00.strtab\x00.symtab\x00")
	strtab := []byte("\x00target_fn\x00")
	// 2 symbols: NULL + target_fn (STT_FUNC, STB_GLOBAL, shndx=1, value=textAddr, size=4)
	symtab := make([]byte, 2*24)
	binary.BigEndian.PutUint32(symtab[24+0:], 1) // st_name = "target_fn"
	symtab[24+4] = 0x12                          // STB_GLOBAL<<4 | STT_FUNC
	binary.BigEndian.PutUint16(symtab[24+6:], 1) // st_shndx = .text
	binary.BigEndian.PutUint64(symtab[24+8:], textAddr)
	binary.BigEndian.PutUint64(symtab[24+16:], 4)

	textOff := uint64(0x100)
	textData := []byte{0x4e, 0x80, 0x00, 0x20, 0x60, 0x00, 0x00, 0x00} // blr; nop
	opdOff := textOff + uint64(len(textData))
	opdData := make([]byte, 24)
	binary.BigEndian.PutUint64(opdData[0:], textAddr)
	shstrOff := opdOff + uint64(len(opdData))
	strOff := shstrOff + uint64(len(shstr))
	symOff := (strOff + uint64(len(strtab)) + 7) &^ 7
	shoff := (symOff + uint64(len(symtab)) + 7) &^ 7

	buf := make([]byte, shoff+numSections*shdrSize)
	copy(buf[0:4], []byte{0x7f, 'E', 'L', 'F'})
	buf[4] = 2                               // ELFCLASS64
	buf[5] = 2                               // ELFDATA2MSB (big-endian)
	buf[6] = 1                               // EV_CURRENT
	binary.BigEndian.PutUint16(buf[16:], 2)  // ET_EXEC
	binary.BigEndian.PutUint16(buf[18:], 21) // EM_PPC64
	binary.BigEndian.PutUint32(buf[20:], 1)  // EV_CURRENT
	binary.BigEndian.PutUint64(buf[24:], opdAddr)
	binary.BigEndian.PutUint64(buf[40:], shoff)
	binary.BigEndian.PutUint16(buf[52:], ehdrSize)
	binary.BigEndian.PutUint16(buf[58:], shdrSize)
	binary.BigEndian.PutUint16(buf[60:], numSections)
	binary.BigEndian.PutUint16(buf[62:], 3) // e_shstrndx = .shstrtab

	copy(buf[textOff:], textData)
	copy(buf[opdOff:], opdData)
	copy(buf[shstrOff:], shstr)
	copy(buf[strOff:], strtab)
	copy(buf[symOff:], symtab)

	putShdr := func(idx int, nameOff, typ uint32, flags, addr, off, size uint64, link, info uint32, align, entsize uint64) {
		s := buf[shoff+uint64(idx*shdrSize):]
		binary.BigEndian.PutUint32(s[0:], nameOff)
		binary.BigEndian.PutUint32(s[4:], typ)
		binary.BigEndian.PutUint64(s[8:], flags)
		binary.BigEndian.PutUint64(s[16:], addr)
		binary.BigEndian.PutUint64(s[24:], off)
		binary.BigEndian.PutUint64(s[32:], size)
		binary.BigEndian.PutUint32(s[40:], link)
		binary.BigEndian.PutUint32(s[44:], info)
		binary.BigEndian.PutUint64(s[48:], align)
		binary.BigEndian.PutUint64(s[56:], entsize)
	}
	// .text (SHT_PROGBITS, SHF_ALLOC|SHF_EXECINSTR)
	putShdr(1, 1, 1, 0x6, textAddr, textOff, uint64(len(textData)), 0, 0, 4, 0)
	// .opd (SHT_PROGBITS, SHF_ALLOC|SHF_WRITE)
	putShdr(2, 7, 1, 0x3, opdAddr, opdOff, uint64(len(opdData)), 0, 0, 8, 0)
	// .shstrtab (SHT_STRTAB)
	putShdr(3, 12, 3, 0, 0, shstrOff, uint64(len(shstr)), 0, 0, 1, 0)
	// .strtab (SHT_STRTAB)
	putShdr(4, 22, 3, 0, 0, strOff, uint64(len(strtab)), 0, 0, 1, 0)
	// .symtab (SHT_SYMTAB)
	putShdr(5, 30, 2, 0, 0, symOff, uint64(len(symtab)), 4, 1, 8, 24)
	return buf
}

func TestVerifyPPC64OpdDescriptorFallback(t *testing.T) {
	const textAddr = uint64(0x10000100)
	const opdAddr = uint64(0x10010100)
	elfPath := filepath.Join(t.TempDir(), "ppc64_opd.elf")
	if err := os.WriteFile(elfPath, buildMinimalPPC64OpdELF(textAddr, opdAddr), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := Verify(context.Background(), elfPath, Options{LineAddress: opdAddr})
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if report.Verification == nil || !report.Verification.OK {
		t.Fatalf("expected Verify OK via .opd descriptor fallback, got %+v", report.Verification)
	}
	found := false
	for _, c := range report.Verification.Checks {
		if c.Name == "function_boundary" && c.OK && c.Detail == "function=target_fn" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected function_boundary=target_fn, got %+v", report.Verification.Checks)
	}
}

func buildMinimalPPC64RelocatedOpdELF(textAddr, opdAddr uint64) []byte {
	const (
		ehdrSize    = 64
		shdrSize    = 64
		numSections = 7 // NULL, .text, .opd, .shstrtab, .strtab, .symtab, .rela.opd
	)
	shstr := []byte("\x00.text\x00.opd\x00.shstrtab\x00.strtab\x00.symtab\x00.rela.dyn\x00")
	strtab := []byte("\x00target_fn\x00")
	symtab := make([]byte, 2*24)
	binary.BigEndian.PutUint32(symtab[24+0:], 1)
	symtab[24+4] = 0x12 // STB_GLOBAL | STT_FUNC
	binary.BigEndian.PutUint16(symtab[24+6:], 1)
	binary.BigEndian.PutUint64(symtab[24+8:], textAddr)
	binary.BigEndian.PutUint64(symtab[24+16:], 4)
	// .rela.opd: 1 Elf64_Rela entry at opdAddr, R_PPC64_RELATIVE (22), addend=textAddr
	rela := make([]byte, 24)
	binary.BigEndian.PutUint64(rela[0:], opdAddr)
	binary.BigEndian.PutUint64(rela[8:], 22) // R_PPC64_RELATIVE
	binary.BigEndian.PutUint64(rela[16:], textAddr)

	textOff := uint64(0x100)
	textData := []byte{0x4e, 0x80, 0x00, 0x20, 0x60, 0x00, 0x00, 0x00}
	opdOff := textOff + uint64(len(textData))
	opdData := make([]byte, 24) // raw bytes intentionally zero (PIE relocated)
	shstrOff := opdOff + uint64(len(opdData))
	strOff := shstrOff + uint64(len(shstr))
	symOff := (strOff + uint64(len(strtab)) + 7) &^ 7
	relaOff := (symOff + uint64(len(symtab)) + 7) &^ 7
	shoff := (relaOff + uint64(len(rela)) + 7) &^ 7

	buf := make([]byte, shoff+numSections*shdrSize)
	copy(buf[0:4], []byte{0x7f, 'E', 'L', 'F'})
	buf[4], buf[5], buf[6] = 2, 2, 1
	binary.BigEndian.PutUint16(buf[16:], 3)  // ET_DYN
	binary.BigEndian.PutUint16(buf[18:], 21) // EM_PPC64
	binary.BigEndian.PutUint32(buf[20:], 1)
	binary.BigEndian.PutUint64(buf[24:], opdAddr)
	binary.BigEndian.PutUint64(buf[40:], shoff)
	binary.BigEndian.PutUint16(buf[52:], ehdrSize)
	binary.BigEndian.PutUint16(buf[58:], shdrSize)
	binary.BigEndian.PutUint16(buf[60:], numSections)
	binary.BigEndian.PutUint16(buf[62:], 3)

	copy(buf[textOff:], textData)
	copy(buf[opdOff:], opdData)
	copy(buf[shstrOff:], shstr)
	copy(buf[strOff:], strtab)
	copy(buf[symOff:], symtab)
	copy(buf[relaOff:], rela)

	putShdr := func(idx int, nameOff, typ uint32, flags, addr, off, size uint64, link, info uint32, align, entsize uint64) {
		s := buf[shoff+uint64(idx*shdrSize):]
		binary.BigEndian.PutUint32(s[0:], nameOff)
		binary.BigEndian.PutUint32(s[4:], typ)
		binary.BigEndian.PutUint64(s[8:], flags)
		binary.BigEndian.PutUint64(s[16:], addr)
		binary.BigEndian.PutUint64(s[24:], off)
		binary.BigEndian.PutUint64(s[32:], size)
		binary.BigEndian.PutUint32(s[40:], link)
		binary.BigEndian.PutUint32(s[44:], info)
		binary.BigEndian.PutUint64(s[48:], align)
		binary.BigEndian.PutUint64(s[56:], entsize)
	}
	putShdr(1, 1, 1, 0x6, textAddr, textOff, uint64(len(textData)), 0, 0, 4, 0)
	putShdr(2, 7, 1, 0x3, opdAddr, opdOff, uint64(len(opdData)), 0, 0, 8, 0)
	putShdr(3, 12, 3, 0, 0, shstrOff, uint64(len(shstr)), 0, 0, 1, 0)
	putShdr(4, 22, 3, 0, 0, strOff, uint64(len(strtab)), 0, 0, 1, 0)
	putShdr(5, 30, 2, 0, 0, symOff, uint64(len(symtab)), 4, 1, 8, 24)
	putShdr(6, 38, 4, 0, 0, relaOff, uint64(len(rela)), 5, 0, 8, 24) // SHT_RELA .rela.dyn
	return buf
}

func TestVerifyPPC64RelocatedOpdDescriptorFallback(t *testing.T) {
	const textAddr = uint64(0x10000100)
	const opdAddr = uint64(0x10010100)
	elfPath := filepath.Join(t.TempDir(), "ppc64_pie_opd.elf")
	if err := os.WriteFile(elfPath, buildMinimalPPC64RelocatedOpdELF(textAddr, opdAddr), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := Verify(context.Background(), elfPath, Options{LineAddress: opdAddr})
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if report.Verification == nil || !report.Verification.OK {
		t.Fatalf("expected Verify OK via relocated .opd fallback, got %+v", report.Verification)
	}
}
