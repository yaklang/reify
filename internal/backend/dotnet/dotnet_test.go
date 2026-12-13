package dotnet

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

// buildSyntheticDotNetPE constructs a minimal, spec-compliant PE32+ .NET
// assembly containing IMAGE_COR20_HEADER, a BSJB metadata root, #~, #Strings,
// and #US streams with TypeDef, MethodDef, ModuleRef, ImplMap, and AssemblyRef.
func buildSyntheticDotNetPE(t *testing.T) string {
	t.Helper()

	// Build #Strings heap (offset 0 is empty NUL).
	var strHeap bytes.Buffer
	strHeap.WriteByte(0)
	addStr := func(s string) uint16 {
		off := uint16(strHeap.Len())
		strHeap.WriteString(s)
		strHeap.WriteByte(0)
		return off
	}
	offProgram := addStr("Program")
	offAppNS := addStr("Demo.App")
	offMain := addStr("Main")
	offHelper := addStr("ComputeHash")
	offKernel32 := addStr("kernel32.dll")
	offGetTick := addStr("GetTickCount")
	offMscorlib := addStr("mscorlib")

	// Build #US heap with one UTF-16LE user string "HelloDotNet".
	var usHeap bytes.Buffer
	usHeap.WriteByte(0)
	u16 := utf16.Encode([]rune("HelloDotNet"))
	usPayloadLen := len(u16)*2 + 1
	usHeap.WriteByte(byte(usPayloadLen))
	for _, ch := range u16 {
		_ = binary.Write(&usHeap, binary.LittleEndian, ch)
	}
	usHeap.WriteByte(0)

	// Build #~ tables stream:
	// Valid mask: TypeDef (0x02), MethodDef (0x06), ModuleRef (0x1a), ImplMap (0x1c), AssemblyRef (0x23)
	var tilde bytes.Buffer
	putU16 := func(v uint16) { _ = binary.Write(&tilde, binary.LittleEndian, v) }
	putU32 := func(v uint32) { _ = binary.Write(&tilde, binary.LittleEndian, v) }
	putU64 := func(v uint64) { _ = binary.Write(&tilde, binary.LittleEndian, v) }

	putU32(0)                       // Reserved
	tilde.Write([]byte{2, 0, 0, 1}) // Major=2, Minor=0, HeapSizes=0 (2-byte indices), Reserved=1
	validMask := (uint64(1) << 0x02) | (uint64(1) << 0x06) | (uint64(1) << 0x1a) | (uint64(1) << 0x1c) | (uint64(1) << 0x23)
	putU64(validMask)
	putU64(0) // Sorted
	// Row counts in ascending table ID order:
	putU32(1) // 0x02 TypeDef
	putU32(2) // 0x06 MethodDef
	putU32(1) // 0x1a ModuleRef
	putU32(1) // 0x1c ImplMap
	putU32(1) // 0x23 AssemblyRef

	// 0x02 TypeDef row 1: Flags(4) Name(2) Namespace(2) Extends(2) FieldList(2) MethodList(2)
	putU32(0x00100001)
	putU16(offProgram)
	putU16(offAppNS)
	putU16(0) // Extends
	putU16(1) // FieldList
	putU16(1) // MethodList -> starts at MethodDef #1

	// 0x06 MethodDef row 1: RVA(4) ImplFlags(2) Flags(2) Name(2) Signature(2) ParamList(2)
	putU32(0x2050)
	putU16(0)
	putU16(0x0096)
	putU16(offMain)
	putU16(0)
	putU16(1)
	// 0x06 MethodDef row 2:
	putU32(0x2080)
	putU16(0)
	putU16(0x0091)
	putU16(offHelper)
	putU16(0)
	putU16(1)

	// 0x1a ModuleRef row 1: Name(2)
	putU16(offKernel32)

	// 0x1c ImplMap row 1: MappingFlags(2) MemberForwarded(2) ImportName(2) ImportScope(2)
	putU16(0)
	putU16(0x0003) // MethodDef #1 tagged
	putU16(offGetTick)
	putU16(1) // ModuleRef #1

	// 0x23 AssemblyRef row 1: Version(8) Flags(4) PublicKeyOrToken(2) Name(2) Culture(2) HashValue(2)
	putU16(4)
	putU16(0)
	putU16(0)
	putU16(0)
	putU32(0)
	putU16(0)
	putU16(offMscorlib)
	putU16(0)
	putU16(0)

	// Assemble BSJB metadata root.
	pad4 := func(b *bytes.Buffer) {
		for b.Len()%4 != 0 {
			b.WriteByte(0)
		}
	}
	pad4(&tilde)
	pad4(&strHeap)
	pad4(&usHeap)

	var bsjb bytes.Buffer
	_ = binary.Write(&bsjb, binary.LittleEndian, uint32(0x424a5342)) // "BSJB"
	_ = binary.Write(&bsjb, binary.LittleEndian, uint16(1))
	_ = binary.Write(&bsjb, binary.LittleEndian, uint16(1))
	_ = binary.Write(&bsjb, binary.LittleEndian, uint32(0))
	ver := "v4.0.30319\x00\x00"
	_ = binary.Write(&bsjb, binary.LittleEndian, uint32(len(ver)))
	bsjb.WriteString(ver)
	_ = binary.Write(&bsjb, binary.LittleEndian, uint16(0)) // Flags
	_ = binary.Write(&bsjb, binary.LittleEndian, uint16(3)) // Streams: #~, #Strings, #US

	// Stream header table length:
	//   "#~\0\0" = 8+4=12, "#Strings\0\0\0\0" = 8+12=20, "#US\0" = 8+4=12 => total 44 bytes.
	hdrEnd := uint32(bsjb.Len() + 12 + 20 + 12)
	offTilde := hdrEnd
	offStrings := offTilde + uint32(tilde.Len())
	offUS := offStrings + uint32(strHeap.Len())

	writeStreamHdr := func(off, sz uint32, name string) {
		_ = binary.Write(&bsjb, binary.LittleEndian, off)
		_ = binary.Write(&bsjb, binary.LittleEndian, sz)
		bsjb.WriteString(name)
		bsjb.WriteByte(0)
		pad4(&bsjb)
	}
	writeStreamHdr(offTilde, uint32(tilde.Len()), "#~")
	writeStreamHdr(offStrings, uint32(strHeap.Len()), "#Strings")
	writeStreamHdr(offUS, uint32(usHeap.Len()), "#US")
	bsjb.Write(tilde.Bytes())
	bsjb.Write(strHeap.Bytes())
	bsjb.Write(usHeap.Bytes())

	// Build .text section at RVA 0x2000, FileOffset 0x200:
	//   0x2000..0x2048: IMAGE_COR20_HEADER (72 bytes)
	//   0x2100..      : BSJB metadata
	var textSec bytes.Buffer
	metaRVA := uint32(0x2100)
	_ = binary.Write(&textSec, binary.LittleEndian, uint32(72))         // cb
	_ = binary.Write(&textSec, binary.LittleEndian, uint16(2))          // MajorRuntimeVersion
	_ = binary.Write(&textSec, binary.LittleEndian, uint16(5))          // MinorRuntimeVersion
	_ = binary.Write(&textSec, binary.LittleEndian, metaRVA)            // MetaData.RVA
	_ = binary.Write(&textSec, binary.LittleEndian, uint32(bsjb.Len())) // MetaData.Size
	_ = binary.Write(&textSec, binary.LittleEndian, uint32(0x01))       // Flags = ILOnly
	_ = binary.Write(&textSec, binary.LittleEndian, uint32(0x06000001)) // EntryPointToken = MethodDef #1
	for textSec.Len() < 0x100 {
		textSec.WriteByte(0)
	}
	textSec.Write(bsjb.Bytes())
	for textSec.Len()%0x200 != 0 {
		textSec.WriteByte(0)
	}

	// Build full PE32+ file.
	img := make([]byte, 0x200+textSec.Len())
	img[0], img[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(img[0x3c:0x40], 0x80) // e_lfanew
	copy(img[0x80:0x84], "PE\x00\x00")
	// COFF Header at 0x84 (20 bytes)
	binary.LittleEndian.PutUint16(img[0x84:0x86], 0x8664) // Machine = AMD64
	binary.LittleEndian.PutUint16(img[0x86:0x88], 1)      // NumberOfSections = 1
	binary.LittleEndian.PutUint16(img[0x94:0x96], 0xf0)   // SizeOfOptionalHeader = 240
	binary.LittleEndian.PutUint16(img[0x96:0x98], 0x0022) // Characteristics = EXECUTABLE_IMAGE | LARGE_ADDRESS_AWARE
	// PE32+ Optional Header at 0x98 (240 bytes)
	opt := img[0x98 : 0x98+0xf0]
	binary.LittleEndian.PutUint16(opt[0:2], 0x20b)                  // Magic = PE32+
	binary.LittleEndian.PutUint64(opt[24:32], 0x140000000)          // ImageBase
	binary.LittleEndian.PutUint32(opt[32:36], 0x1000)               // SectionAlignment
	binary.LittleEndian.PutUint32(opt[36:40], 0x200)                // FileAlignment
	binary.LittleEndian.PutUint32(opt[56:60], 0x4000)               // SizeOfImage
	binary.LittleEndian.PutUint32(opt[60:64], 0x200)                // SizeOfHeaders
	binary.LittleEndian.PutUint16(opt[68:70], 3)                    // Subsystem = CUI
	binary.LittleEndian.PutUint32(opt[108:112], 16)                 // NumberOfRvaAndSizes
	binary.LittleEndian.PutUint32(opt[112+14*8:112+14*8+4], 0x2000) // DataDirectory[14].VirtualAddress (CLI)
	binary.LittleEndian.PutUint32(opt[112+14*8+4:112+14*8+8], 72)   // DataDirectory[14].Size
	// Section Header ".text" at 0x98+0xf0 = 0x188 (40 bytes)
	sec := img[0x188 : 0x188+40]
	copy(sec[0:8], ".text\x00\x00\x00")
	binary.LittleEndian.PutUint32(sec[8:12], uint32(textSec.Len()))  // VirtualSize
	binary.LittleEndian.PutUint32(sec[12:16], 0x2000)                // VirtualAddress
	binary.LittleEndian.PutUint32(sec[16:20], uint32(textSec.Len())) // SizeOfRawData
	binary.LittleEndian.PutUint32(sec[20:24], 0x200)                 // PointerToRawData
	binary.LittleEndian.PutUint32(sec[36:40], 0x60000020)            // Characteristics
	copy(img[0x200:], textSec.Bytes())

	path := filepath.Join(t.TempDir(), "sample_dotnet.exe")
	if err := os.WriteFile(path, img, 0o600); err != nil {
		t.Fatalf("write synthetic dotnet PE: %v", err)
	}
	return path
}

func TestDotNetMetadataInspection(t *testing.T) {
	path := buildSyntheticDotNetPE(t)
	ctx := context.Background()

	det, err := Detect(ctx, path, Options{})
	if err != nil {
		t.Fatalf("Detect failed: %v", err)
	}
	if det.Format != "pe-dotnet" || det.Language != "cil" || det.Runtime != "clr v4.0.30319" {
		t.Fatalf("unexpected Detect metadata: format=%q lang=%q runtime=%q", det.Format, det.Language, det.Runtime)
	}
	if det.Entry == nil || det.Entry.Address != 0x140002050 {
		t.Fatalf("Entry = %+v, want 0x140002050", det.Entry)
	}

	fns, err := Functions(ctx, path, Options{})
	if err != nil {
		t.Fatalf("Functions failed: %v", err)
	}
	if len(fns.Functions) != 2 || fns.Functions[0].Name != "Demo.App.Program::Main" || fns.Functions[1].Name != "Demo.App.Program::ComputeHash" {
		t.Fatalf("unexpected Functions: %+v", fns.Functions)
	}

	ep, err := Entry(ctx, path, Options{})
	if err != nil {
		t.Fatalf("Entry failed: %v", err)
	}
	if ep.EntryReport == nil || ep.EntryReport.Main == nil || ep.EntryReport.Main.Name != "Demo.App.Program::Main" {
		t.Fatalf("unexpected EntryReport: %+v", ep.EntryReport)
	}

	imps, err := Imports(ctx, path, Options{})
	if err != nil {
		t.Fatalf("Imports failed: %v", err)
	}
	var gotMscorlib, gotPInvoke bool
	for _, imp := range imps.Imports {
		if imp.Name == "mscorlib" {
			gotMscorlib = true
		}
		if imp.Name == "GetTickCount" && imp.Library == "kernel32.dll" {
			gotPInvoke = true
		}
	}
	if !gotMscorlib || !gotPInvoke {
		t.Fatalf("missing expected AssemblyRef or P/Invoke import in %+v", imps.Imports)
	}

	strs, err := Strings(ctx, path, Options{})
	if err != nil {
		t.Fatalf("Strings failed: %v", err)
	}
	gotUS := false
	for _, s := range strs.Strings {
		if s.Value == "HelloDotNet" && s.Section == "#US" && s.Encoding == "utf16le" {
			gotUS = true
		}
	}
	if !gotUS {
		t.Fatalf("missing #US UTF-16LE user string HelloDotNet in %+v", strs.Strings)
	}
}
