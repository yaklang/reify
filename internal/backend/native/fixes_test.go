package native

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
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
