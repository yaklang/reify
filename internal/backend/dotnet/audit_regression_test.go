package dotnet

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// TestAuditTruncatedCLIHeaderNoPanic guards PAN-04:
// A PE whose CLR DataDirectory[14] RVA points 8 bytes before the end of its
// section causes readRVA to return a truncated 8-byte slice. loadAssembly must
// return a clean format error instead of panicking on corHdr[8:12].
func TestAuditTruncatedCLIHeaderNoPanic(t *testing.T) {
	// Build a minimal valid PE32+ image with 1 section (.text at RVA 0x1000, size 0x200)
	// and DataDirectory[14] (CLR header) pointing at RVA 0x11f8 (only 8 bytes left).
	buf := make([]byte, 0x400)
	copy(buf[0:2], "MZ")
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], 0x80)
	peOff := 0x80
	copy(buf[peOff:peOff+4], "PE\x00\x00")
	// COFF Header (20 bytes)
	coff := peOff + 4
	binary.LittleEndian.PutUint16(buf[coff+0:coff+2], 0x8664) // AMD64
	binary.LittleEndian.PutUint16(buf[coff+2:coff+4], 1)      // NumberOfSections
	binary.LittleEndian.PutUint16(buf[coff+16:coff+18], 240)  // SizeOfOptionalHeader (PE32+)
	binary.LittleEndian.PutUint16(buf[coff+18:coff+20], 0x22) // Characteristics
	// Optional Header PE32+ (240 bytes)
	opt := coff + 20
	binary.LittleEndian.PutUint16(buf[opt+0:opt+2], 0x20b)  // PE32+ magic
	binary.LittleEndian.PutUint32(buf[opt+108:opt+112], 16) // NumberOfRvaAndSizes
	dd14 := opt + 112 + 14*8
	binary.LittleEndian.PutUint32(buf[dd14+0:dd14+4], 0x11f8) // CLI header RVA (8 bytes before section end!)
	binary.LittleEndian.PutUint32(buf[dd14+4:dd14+8], 72)     // CLI header Size
	// Section Header (40 bytes) immediately after Optional Header
	sec := opt + 240
	copy(buf[sec+0:sec+8], ".text\x00\x00\x00")
	binary.LittleEndian.PutUint32(buf[sec+8:sec+12], 0x200)   // VirtualSize
	binary.LittleEndian.PutUint32(buf[sec+12:sec+16], 0x1000) // VirtualAddress
	binary.LittleEndian.PutUint32(buf[sec+16:sec+20], 0x200)  // SizeOfRawData
	binary.LittleEndian.PutUint32(buf[sec+20:sec+24], 0x200)  // PointerToRawData
	binary.LittleEndian.PutUint32(buf[sec+36:sec+40], 0x60000020)

	path := filepath.Join(t.TempDir(), "trunc_cli.dll")
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Detect(context.Background(), path, Options{})
	if err == nil {
		t.Fatal("expected error for truncated CLI header, got nil")
	}

	// Unsigned readString guard on high-bit uint32 index.
	a := &assembly{stringsHeap: []byte("abc\x00")}
	if got := a.readString(0x80000001); got != "" {
		t.Fatalf("readString(0x80000001) = %q, want empty", got)
	}
}
