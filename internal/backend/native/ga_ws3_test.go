package native

import (
	"bytes"
	"encoding/binary"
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
