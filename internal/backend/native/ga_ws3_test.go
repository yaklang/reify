package native

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaklang/yaklang/common/yak/reify/core"

	"github.com/yaklang/reify/schema"
)

func TestWS3PERichHeaderAndJoinComment(t *testing.T) {
	// Synthesize a minimal DOS stub + XOR-encoded Rich Header ("DanS" .. "Rich" + key).
	const xorKey = uint32(0x12345678)
	buf := make([]byte, 0x100)
	copy(buf[0:2], "MZ")
	// DanS @ 0x80, 3 zero-padding dwords, 1 comp.id entry (prod=0x0104, build=30720, count=2), Rich @ 0x98, key @ 0x9c.
	binary.LittleEndian.PutUint32(buf[0x80:], 0x536e6144^xorKey)
	binary.LittleEndian.PutUint32(buf[0x84:], 0^xorKey)
	binary.LittleEndian.PutUint32(buf[0x88:], 0^xorKey)
	binary.LittleEndian.PutUint32(buf[0x8c:], 0^xorKey)
	compID := (uint32(0x0104) << 16) | 30720
	binary.LittleEndian.PutUint32(buf[0x90:], compID^xorKey)
	binary.LittleEndian.PutUint32(buf[0x94:], 2^xorKey)
	copy(buf[0x98:0x9c], "Rich")
	binary.LittleEndian.PutUint32(buf[0x9c:], xorKey)

	reader, err := core.NewByteReader("msvc.exe", bytes.NewReader(buf), int64(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	art := &core.Artifact{
		Format: core.FormatPE,
		Reader: reader,
		Image:  &core.Image{},
	}
	got := detectPECompilerComment(art)
	if !strings.Contains(got, "MSVC") || !strings.Contains(got, "30720") {
		t.Fatalf("detectPECompilerComment = %q, want MSVC Rich Header build 30720", got)
	}

	joined := joinCommentStrings([]byte("\x00GCC: (Debian 12.2.0) 12.2.0\x00clang version 14.0.6\x00GCC: (Debian 12.2.0) 12.2.0\x00"))
	if joined != "GCC: (Debian 12.2.0) 12.2.0; clang version 14.0.6" {
		t.Fatalf("joinCommentStrings = %q", joined)
	}
}

func TestWS3RawFDEsBigEndianAndIATThunkFilter(t *testing.T) {
	// Big-endian 32-bit FDE via rawFDEs.
	var eh []byte
	put32 := func(v uint32) {
		var tmp [4]byte
		binary.BigEndian.PutUint32(tmp[:], v)
		eh = append(eh, tmp[:]...)
	}
	cieBody := []byte{0, 0, 0, 0, 1, 0, 1, 0x7c, 31, 0, 0, 0}
	put32(uint32(len(cieBody)))
	eh = append(eh, cieBody...)
	fdeStart := len(eh)
	var fdeBody []byte
	var tmp [4]byte
	binary.BigEndian.PutUint32(tmp[:], uint32(fdeStart+4))
	fdeBody = append(fdeBody, tmp[:]...)
	binary.BigEndian.PutUint32(tmp[:], 0x00401000)
	fdeBody = append(fdeBody, tmp[:]...)
	binary.BigEndian.PutUint32(tmp[:], 0x30)
	fdeBody = append(fdeBody, tmp[:]...)
	put32(uint32(len(fdeBody)))
	eh = append(eh, fdeBody...)

	art := &core.Artifact{
		Target: core.Target{Architecture: core.ArchMIPS, Bits: 32, ByteOrder: core.BigEndian},
		Hints:  &core.BoundaryHints{EHFrame: eh, EHFrameAddr: 0x00405000},
	}
	fdes := rawFDEs(art)
	if len(fdes) != 1 || fdes[0].PCBegin != 0x00401000 || fdes[0].PCRange != 0x30 {
		t.Fatalf("rawFDEs(BE 32-bit) = %+v", fdes)
	}

	// Bare PE IAT thunk `jmp dword ptr [0x4031ec]` must not emit an unresolved jump table.
	rep := &schema.Report{
		Instructions: []schema.Instruction{
			{Address: 0x402000, Text: "jmp dword ptr [0x4031ec]"},
		},
	}
	peArt := &core.Artifact{
		Target: core.Target{Architecture: core.Arch386, Bits: 32, ByteOrder: core.LittleEndian},
		Image:  &core.Image{},
	}
	fillJumpTables(rep, peArt)
	if len(rep.JumpTables) != 0 {
		t.Fatalf("expected bare IAT thunk to be ignored, got %+v", rep.JumpTables)
	}
}

func buildMinimalELF64WithBuildIDAndSym(buildID []byte, symName string, symAddr, symSize uint64) []byte {
	const (
		ehdrSize = 64
		shdrSize = 64
	)
	note := make([]byte, 12+4+len(buildID))
	binary.LittleEndian.PutUint32(note[0:], 4)
	binary.LittleEndian.PutUint32(note[4:], uint32(len(buildID)))
	binary.LittleEndian.PutUint32(note[8:], 3) // NT_GNU_BUILD_ID
	copy(note[12:16], "GNU\x00")
	copy(note[16:], buildID)

	shstrtab := []byte("\x00.note.gnu.build-id\x00.strtab\x00.symtab\x00.shstrtab\x00")
	var strtab []byte
	if symName != "" {
		strtab = append([]byte{0}, []byte(symName)...)
		strtab = append(strtab, 0)
	} else {
		strtab = []byte{0}
	}

	const symSizeEnt = 24
	var symtab []byte
	if symName != "" {
		symtab = make([]byte, symSizeEnt*2)
		binary.LittleEndian.PutUint32(symtab[symSizeEnt+0:], 1)
		symtab[symSizeEnt+4] = (1 << 4) | 2 // STB_GLOBAL | STT_FUNC
		binary.LittleEndian.PutUint16(symtab[symSizeEnt+6:], 1)
		binary.LittleEndian.PutUint64(symtab[symSizeEnt+8:], symAddr)
		binary.LittleEndian.PutUint64(symtab[symSizeEnt+16:], symSize)
	}

	numSecs := 3
	if symName != "" {
		numSecs = 5
	}
	noteOff := uint64(ehdrSize)
	strOff := noteOff + uint64(len(note))
	symOff := strOff + uint64(len(strtab))
	shstrOff := symOff + uint64(len(symtab))
	shoff := (shstrOff + uint64(len(shstrtab)) + 7) &^ 7

	totalSize := int(shoff) + numSecs*shdrSize
	buf := make([]byte, totalSize)

	copy(buf[0:4], "\x7fELF")
	buf[4] = 2                                  // ELFCLASS64
	buf[5] = 1                                  // ELFDATA2LSB
	buf[6] = 1                                  // EV_CURRENT
	binary.LittleEndian.PutUint16(buf[16:], 3)  // ET_DYN
	binary.LittleEndian.PutUint16(buf[18:], 62) // EM_X86_64
	binary.LittleEndian.PutUint32(buf[20:], 1)  // EV_CURRENT
	binary.LittleEndian.PutUint64(buf[40:], shoff)
	binary.LittleEndian.PutUint16(buf[52:], ehdrSize)
	binary.LittleEndian.PutUint16(buf[58:], shdrSize)
	binary.LittleEndian.PutUint16(buf[60:], uint16(numSecs))
	binary.LittleEndian.PutUint16(buf[62:], uint16(numSecs-1))

	copy(buf[noteOff:], note)
	copy(buf[strOff:], strtab)
	copy(buf[symOff:], symtab)
	copy(buf[shstrOff:], shstrtab)

	writeShdr := func(idx int, nameIdx, typ, flags uint32, off, sz, link, entsize uint64, info uint32) {
		base := int(shoff) + idx*shdrSize
		binary.LittleEndian.PutUint32(buf[base+0:], nameIdx)
		binary.LittleEndian.PutUint32(buf[base+4:], typ)
		binary.LittleEndian.PutUint64(buf[base+8:], uint64(flags))
		binary.LittleEndian.PutUint64(buf[base+24:], off)
		binary.LittleEndian.PutUint64(buf[base+32:], sz)
		binary.LittleEndian.PutUint32(buf[base+40:], uint32(link))
		binary.LittleEndian.PutUint32(buf[base+44:], info)
		binary.LittleEndian.PutUint64(buf[base+48:], 8)
		binary.LittleEndian.PutUint64(buf[base+56:], entsize)
	}
	shstrIdx := strings.Index(string(shstrtab), ".shstrtab")
	strIdx := strings.Index(string(shstrtab), ".strtab")
	symIdx := strings.Index(string(shstrtab), ".symtab")
	writeShdr(1, 1, 7 /* SHT_NOTE */, 2, noteOff, uint64(len(note)), 0, 0, 0)
	if symName == "" {
		writeShdr(2, uint32(shstrIdx), 3 /* SHT_STRTAB */, 0, shstrOff, uint64(len(shstrtab)), 0, 0, 0)
	} else {
		writeShdr(2, uint32(strIdx), 3 /* SHT_STRTAB */, 0, strOff, uint64(len(strtab)), 0, 0, 0)
		writeShdr(3, uint32(symIdx), 2 /* SHT_SYMTAB */, 0, symOff, uint64(len(symtab)), 2, symSizeEnt, 1)
		writeShdr(4, uint32(shstrIdx), 3 /* SHT_STRTAB */, 0, shstrOff, uint64(len(shstrtab)), 0, 0, 0)
	}
	return buf
}

func TestResolveFunctionViaBuildIDDebug(t *testing.T) {
	dir := t.TempDir()
	goodID := []byte{0xde, 0xad, 0xbe, 0xef, 0x01, 0x02, 0x03, 0x04}
	badID := []byte{0xfe, 0xed, 0xfa, 0xce, 0x01, 0x02, 0x03, 0x04}

	binPath := filepath.Join(dir, "libsample.so")
	dbgPath := filepath.Join(dir, "libsample.debug")

	if err := os.WriteFile(binPath, buildMinimalELF64WithBuildIDAndSym(goodID, "", 0, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbgPath, buildMinimalELF64WithBuildIDAndSym(badID, "sqlite3_libversion_number", 0x1234, 0x20), 0o644); err != nil {
		t.Fatal(err)
	}
	if addr, size, ok := resolveFunctionViaBuildIDDebug(binPath, "sqlite3_libversion_number"); ok {
		t.Fatalf("mismatched Build-ID unexpectedly resolved symbol: (0x%x, 0x%x)", addr, size)
	}

	if err := os.WriteFile(dbgPath, buildMinimalELF64WithBuildIDAndSym(goodID, "sqlite3_libversion_number", 0x1234, 0x20), 0o644); err != nil {
		t.Fatal(err)
	}
	addr, size, ok := resolveFunctionViaBuildIDDebug(binPath, "sqlite3_libversion_number")
	if !ok || addr != 0x1234 || size != 0x20 {
		t.Fatalf("matching Build-ID resolveFunctionViaBuildIDDebug = (0x%x, 0x%x, %v), want (0x1234, 0x20, true)", addr, size, ok)
	}
}

func TestFillRelocationsRespectsUnlimitedLimit(t *testing.T) {
	relocs := make([]core.Relocation, 5000)
	for i := range relocs {
		relocs[i] = core.Relocation{
			Address: uint64(0x1000 + i*8),
			Type:    "R_X86_64_RELATIVE",
			Value:   uint64(0x2000 + i*8),
		}
	}
	art := &core.Artifact{
		Image: &core.Image{Relocations: relocs},
	}

	capped := schema.New("detect")
	capped.Stats = &schema.Stats{}
	fillRelocations(capped, art, Options{MaxSymbols: 200, FunctionLimit: 200})
	if capped.Stats.RelocationsTotal != 5000 {
		t.Fatalf("capped RelocationsTotal = %d, want 5000", capped.Stats.RelocationsTotal)
	}
	if len(capped.Relocations) != maxDetectRelocations {
		t.Fatalf("capped len(Relocations) = %d, want %d", len(capped.Relocations), maxDetectRelocations)
	}
	if len(capped.Truncated) != 1 || capped.Truncated[0] != "relocations" {
		t.Fatalf("capped Truncated = %v, want [relocations]", capped.Truncated)
	}

	unlimited := schema.New("detect")
	unlimited.Stats = &schema.Stats{}
	fillRelocations(unlimited, art, Options{MaxSymbols: -1, FunctionLimit: -1})
	if unlimited.Stats.RelocationsTotal != 5000 {
		t.Fatalf("unlimited RelocationsTotal = %d, want 5000", unlimited.Stats.RelocationsTotal)
	}
	if len(unlimited.Relocations) != 5000 {
		t.Fatalf("unlimited len(Relocations) = %d, want 5000", len(unlimited.Relocations))
	}
	if len(unlimited.Truncated) != 0 {
		t.Fatalf("unlimited Truncated = %v, want empty", unlimited.Truncated)
	}
}
