package native

import (
	"bytes"
	"context"
	"testing"

	"github.com/yaklang/yaklang/common/yak/reify/core"

	"github.com/yaklang/reify/schema"
)

// packedProbeParser is a parser stub whose disassembler decodes nothing, so the
// decode coverage of a section is zero.
type packedProbeParser struct{}

func (packedProbeParser) Kind() core.Architecture { return core.ArchAMD64 }

func (packedProbeParser) Name() string { return "packed-probe" }

func (packedProbeParser) Available() bool { return true }

func (packedProbeParser) Check(core.Target) error { return nil }

func (packedProbeParser) Parse(context.Context, core.ParseRequest) (*core.ParseResult, error) {
	return &core.ParseResult{}, nil
}

func (packedProbeParser) Disassemble(context.Context, core.ParseRequest) (*core.Disassembly, error) {
	return &core.Disassembly{Instructions: 0}, nil
}

func packedArtifact(t *testing.T, data []byte) *core.Artifact {
	t.Helper()
	reader, err := core.NewByteReader("packed.bin", bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("reader: %v", err)
	}
	return &core.Artifact{
		Parser: packedProbeParser{},
		Reader: reader,
		Image: &core.Image{Sections: []core.Section{{
			Name:           ".text",
			VirtualAddress: 0x140001000,
			FileOffset:     0,
			FileSize:       uint64(len(data)),
			MemorySize:     uint64(len(data)),
		}}},
	}
}

// highEntropyBytes returns a deterministic byte stream with no repeats.
func highEntropyBytes(size int) []byte {
	data := make([]byte, size)
	state := uint64(0x9e3779b97f4a7c15)
	for index := range data {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		data[index] = byte(state)
	}
	return data
}

func TestFillPackingMarksHighEntropySection(t *testing.T) {
	artifact := packedArtifact(t, highEntropyBytes(64<<10))
	report := schema.New("verify")
	report.Sections = []schema.Section{{VirtualAddress: 0x140001000, FileSize: 64 << 10}}

	fillPacking(context.Background(), report, artifact)

	if !report.Packed {
		t.Fatalf("packed=false, want true")
	}
	if len(report.Sections) != 1 || report.Sections[0].Entropy < 7.2 {
		t.Fatalf("entropy=%v, want a high-entropy section", report.Sections)
	}
	codes := make([]string, 0, len(report.Diagnostics))
	for _, diagnostic := range report.Diagnostics {
		codes = append(codes, diagnostic.Code)
	}
	if len(codes) != 1 || codes[0] != "packed-section" {
		t.Fatalf("diagnostics=%v, want [packed-section]", codes)
	}
}

func TestFillPackingIgnoresReadableSection(t *testing.T) {
	artifact := packedArtifact(t, make([]byte, 64<<10))
	report := schema.New("verify")
	report.Sections = []schema.Section{{VirtualAddress: 0x140001000, FileSize: 64 << 10}}

	fillPacking(context.Background(), report, artifact)

	if report.Packed {
		t.Fatalf("packed=true for a zero-filled section")
	}
	if len(report.Diagnostics) != 0 {
		t.Fatalf("diagnostics=%v, want none", report.Diagnostics)
	}
}
