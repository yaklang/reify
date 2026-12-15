package dotnet

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// buildCILTestAssembly builds a spec-compliant PE32+ .NET assembly containing:
//   - TypeDef Demo.App.Program with static field CleanupCount (int)
//   - MethodDef #1: Identity<T>(T x) — generic method with Tiny IL header
//   - MethodDef #2: CheckedBranchAndFinally(int a, int b) — Fat IL header with
//     LocalVarSigTok (StandAloneSig #1), branch (ble.s), checked overflow
//     (add.ovf, sub.ovf), generic MethodSpec call (Identity<int>), and a
//     try / finally EH clause!
func buildCILTestAssembly(t *testing.T) string {
	t.Helper()

	var strHeap bytes.Buffer
	strHeap.WriteByte(0)
	addStr := func(s string) uint16 {
		off := uint16(strHeap.Len())
		strHeap.WriteString(s)
		strHeap.WriteByte(0)
		return off
	}
	offNS := addStr("Demo.App")
	offProg := addStr("Program")
	offCleanup := addStr("CleanupCount")
	offIdentity := addStr("Identity")
	offChecked := addStr("CheckedBranchAndFinally")
	offParamX := addStr("x")
	offParamA := addStr("a")
	offParamB := addStr("b")
	offGenT := addStr("T")

	var blobHeap bytes.Buffer
	blobHeap.WriteByte(0)
	addBlob := func(payload []byte) uint16 {
		off := uint16(blobHeap.Len())
		blobHeap.WriteByte(byte(len(payload)))
		blobHeap.Write(payload)
		return off
	}
	// Field sig: FIELD (0x06), I4 (0x08)
	sigFieldI4 := addBlob([]byte{0x06, 0x08})
	// Identity<T>(T): GENERIC (0x10), genParamCount=1, paramCount=1, ret=MVAR 0 (0x1e 0x00), p0=MVAR 0 (0x1e 0x00)
	sigIdentity := addBlob([]byte{0x10, 0x01, 0x01, 0x1e, 0x00, 0x1e, 0x00})
	// CheckedBranchAndFinally(int a, int b) -> int: DEFAULT (0x00), paramCount=2, ret=I4 (0x08), p0=I4, p1=I4
	sigChecked := addBlob([]byte{0x00, 0x02, 0x08, 0x08, 0x08})
	// LocalVarSig: LOCAL_SIG (0x07), count=1, loc0=I4 (0x08)
	sigLocals := addBlob([]byte{0x07, 0x01, 0x08})
	// MethodSpec instantiation <int>: GENERICINST (0x0a), count=1, I4 (0x08)
	sigInstI4 := addBlob([]byte{0x0a, 0x01, 0x08})

	// Build IL method bodies at known RVAs inside .text (RVA 0x2000):
	//   0x2000..0x2047: IMAGE_COR20_HEADER (72 bytes)
	//   0x2050: Identity<T> Tiny body: ldarg.0 (0x02), ret (0x2a) => 2 bytes => header = (2<<2)|2 = 0x0a
	const rvaIdentity = uint32(0x2050)
	bodyIdentity := []byte{0x0a, 0x02, 0x2a}

	//   0x2060: CheckedBranchAndFinally Fat body + Small EH Finally clause
	const rvaChecked = uint32(0x2060)
	var il bytes.Buffer
	// IL_0000: ldarg.0 (a)
	// IL_0001: ldarg.1 (b)
	// IL_0002: ble.s +10 -> IL_000e (else branch)
	// IL_0004: ldarg.0
	// IL_0005: ldarg.1
	// IL_0006: add.ovf (0xd6)
	// IL_0007: call MethodSpec#1 (0x2b000001) = Identity<int>
	// IL_000c: stloc.0
	// IL_000d: leave.s +7 -> IL_0016 (after finally!) -> wait: put finally at IL_0016, ret at IL_0025!
	// Let's lay out exact offsets carefully:
	//   [0x00] 02             ldarg.0
	//   [0x01] 03             ldarg.1
	//   [0x02] 31 0c          ble.s IL_0010 (next=0x04, +0x0c = 0x10)
	//   [0x04] 02             ldarg.0
	//   [0x05] 03             ldarg.1
	//   [0x06] d6             add.ovf
	//   [0x07] 28 01 00 00 2b call MethodSpec#1 (0x2b000001)
	//   [0x0c] 0a             stloc.0
	//   [0x0d] de 16          leave.s IL_0025 (next=0x0f, +0x16 = 0x25)
	//   [0x0f] 00             nop
	//   [0x10] 02             ldarg.0
	//   [0x11] 03             ldarg.1
	//   [0x12] da             sub.ovf
	//   [0x13] 0a             stloc.0
	//   [0x14] de 0f          leave.s IL_0025 (next=0x16, +0x0f = 0x25)
	//   --- Try ends at 0x16 (TryOffset=0x00, TryLength=0x16) ---
	//   --- Finally starts at 0x16 ---
	//   [0x16] 7e 01 00 00 04 ldsfld Field#1 (0x04000001) CleanupCount
	//   [0x1b] 17             ldc.i4.1
	//   [0x1c] 58             add
	//   [0x1d] 80 01 00 00 04 stsfld Field#1 (0x04000001) CleanupCount
	//   [0x22] dc             endfinally
	//   --- Finally ends at 0x23 (HandlerOffset=0x16, HandlerLength=0x0d) ---
	//   [0x23] 00 00          nop; nop
	//   [0x25] 06             ldloc.0
	//   [0x26] 2a             ret
	il.Write([]byte{0x02, 0x03, 0x31, 0x0c})
	il.Write([]byte{0x02, 0x03, 0xd6})
	il.WriteByte(0x28)
	_ = binary.Write(&il, binary.LittleEndian, uint32(0x2b000001)) // MethodSpec #1
	il.Write([]byte{0x0a, 0xde, 0x16, 0x00})
	il.Write([]byte{0x02, 0x03, 0xda, 0x0a, 0xde, 0x0f})
	// Finally handler at 0x16:
	il.WriteByte(0x7e)
	_ = binary.Write(&il, binary.LittleEndian, uint32(0x04000001)) // Field #1
	il.Write([]byte{0x17, 0x58, 0x80})
	_ = binary.Write(&il, binary.LittleEndian, uint32(0x04000001)) // Field #1
	il.Write([]byte{0xdc, 0x00, 0x00, 0x06, 0x2a})
	ilBytes := il.Bytes()
	if len(ilBytes) != 0x27 {
		t.Fatalf("unexpected IL size 0x%x, want 0x27", len(ilBytes))
	}

	var fatBody bytes.Buffer
	// Fat header (12 bytes):
	//   Flags = 0x301b (Size=3 dwords in high nibble | CorILMethod_InitLocals=0x10 | CorILMethod_MoreSects=0x08 | FatFormat=0x03)
	_ = binary.Write(&fatBody, binary.LittleEndian, uint16(0x301b))
	_ = binary.Write(&fatBody, binary.LittleEndian, uint16(4)) // MaxStack
	_ = binary.Write(&fatBody, binary.LittleEndian, uint32(len(ilBytes)))
	_ = binary.Write(&fatBody, binary.LittleEndian, uint32(0x11000001)) // StandAloneSig #1
	fatBody.Write(ilBytes)
	for fatBody.Len()%4 != 0 {
		fatBody.WriteByte(0)
	}
	// Small EH table section: Kind=0x01 (EHTable, small, no more sects), DataSize=4+12=16, Reserved=0
	fatBody.Write([]byte{0x01, 16, 0x00, 0x00})
	// Small EH clause (12 bytes): Flags=0x0002 (Finally), TryOffset=0, TryLen=0x16, HandlerOff=0x16, HandlerLen=0x0d, ClassTok=0
	_ = binary.Write(&fatBody, binary.LittleEndian, uint16(0x0002))
	_ = binary.Write(&fatBody, binary.LittleEndian, uint16(0x0000))
	fatBody.WriteByte(0x16)
	_ = binary.Write(&fatBody, binary.LittleEndian, uint16(0x0016))
	fatBody.WriteByte(0x0d)
	_ = binary.Write(&fatBody, binary.LittleEndian, uint32(0))

	// Build #~ metadata tables:
	// Valid: TypeDef(0x02), Field(0x04), MethodDef(0x06), Param(0x08), StandAloneSig(0x11), GenericParam(0x2a), MethodSpec(0x2b)
	var tilde bytes.Buffer
	putU16 := func(v uint16) { _ = binary.Write(&tilde, binary.LittleEndian, v) }
	putU32 := func(v uint32) { _ = binary.Write(&tilde, binary.LittleEndian, v) }
	putU64 := func(v uint64) { _ = binary.Write(&tilde, binary.LittleEndian, v) }

	putU32(0)
	tilde.Write([]byte{2, 0, 0, 1}) // Major=2, Minor=0, HeapSizes=0
	validMask := (uint64(1) << 0x02) | (uint64(1) << 0x04) | (uint64(1) << 0x06) |
		(uint64(1) << 0x08) | (uint64(1) << 0x11) | (uint64(1) << 0x2a) | (uint64(1) << 0x2b)
	putU64(validMask)
	putU64(0)
	// Row counts in ascending table ID order:
	putU32(1) // 0x02 TypeDef
	putU32(1) // 0x04 Field
	putU32(2) // 0x06 MethodDef
	putU32(3) // 0x08 Param (x for Identity; a, b for CheckedBranchAndFinally)
	putU32(1) // 0x11 StandAloneSig
	putU32(1) // 0x2a GenericParam
	putU32(1) // 0x2b MethodSpec

	// 0x02 TypeDef #1
	putU32(0x00100001)
	putU16(offProg)
	putU16(offNS)
	putU16(0) // Extends
	putU16(1) // FieldList -> Field #1
	putU16(1) // MethodList -> MethodDef #1

	// 0x04 Field #1: CleanupCount (public static int)
	putU16(0x0016)
	putU16(offCleanup)
	putU16(sigFieldI4)

	// 0x06 MethodDef #1: Identity<T>(T x)
	putU32(rvaIdentity)
	putU16(0)
	putU16(0x0096) // public static
	putU16(offIdentity)
	putU16(sigIdentity)
	putU16(1) // ParamList -> Param #1

	// 0x06 MethodDef #2: CheckedBranchAndFinally(int a, int b)
	putU32(rvaChecked)
	putU16(0)
	putU16(0x0096) // public static
	putU16(offChecked)
	putU16(sigChecked)
	putU16(2) // ParamList -> Param #2

	// 0x08 Param #1..3: Flags(2), Sequence(2), Name(2)
	putU16(0)
	putU16(1)
	putU16(offParamX)
	putU16(0)
	putU16(1)
	putU16(offParamA)
	putU16(0)
	putU16(2)
	putU16(offParamB)

	// 0x11 StandAloneSig #1: LocalVarSig
	putU16(sigLocals)

	// 0x2a GenericParam #1: Number(2), Flags(2), Owner(TypeOrMethodDef: MethodDef#1 => (1<<1)|1 = 3), Name(2)
	putU16(0)
	putU16(0)
	putU16((1 << 1) | 1)
	putU16(offGenT)

	// 0x2b MethodSpec #1: Method(MethodDefOrRef: MethodDef#1 => (1<<1)|0 = 2), Instantiation(2)
	putU16(1 << 1)
	putU16(sigInstI4)

	pad4 := func(b *bytes.Buffer) {
		for b.Len()%4 != 0 {
			b.WriteByte(0)
		}
	}
	pad4(&tilde)
	pad4(&strHeap)
	pad4(&blobHeap)

	var bsjb bytes.Buffer
	_ = binary.Write(&bsjb, binary.LittleEndian, uint32(0x424a5342))
	_ = binary.Write(&bsjb, binary.LittleEndian, uint16(1))
	_ = binary.Write(&bsjb, binary.LittleEndian, uint16(1))
	_ = binary.Write(&bsjb, binary.LittleEndian, uint32(0))
	ver := "v4.0.30319\x00\x00"
	_ = binary.Write(&bsjb, binary.LittleEndian, uint32(len(ver)))
	bsjb.WriteString(ver)
	_ = binary.Write(&bsjb, binary.LittleEndian, uint16(0))
	_ = binary.Write(&bsjb, binary.LittleEndian, uint16(3)) // #~, #Strings, #Blob

	// Stream headers: "#~\0\0"(12), "#Strings\0\0\0\0"(20), "#Blob\0\0\0"(16) => 48 bytes
	hdrEnd := uint32(bsjb.Len() + 12 + 20 + 16)
	offTilde := hdrEnd
	offStrings := offTilde + uint32(tilde.Len())
	offBlob := offStrings + uint32(strHeap.Len())

	writeHdr := func(off, sz uint32, name string) {
		_ = binary.Write(&bsjb, binary.LittleEndian, off)
		_ = binary.Write(&bsjb, binary.LittleEndian, sz)
		bsjb.WriteString(name)
	}
	writeHdr(offTilde, uint32(tilde.Len()), "#~\x00\x00")
	writeHdr(offStrings, uint32(strHeap.Len()), "#Strings\x00\x00\x00\x00")
	writeHdr(offBlob, uint32(blobHeap.Len()), "#Blob\x00\x00\x00")
	bsjb.Write(tilde.Bytes())
	bsjb.Write(strHeap.Bytes())
	bsjb.Write(blobHeap.Bytes())

	// Assemble .text section @ RVA 0x2000, file offset 0x200
	const textRVA = uint32(0x2000)
	const metaRVA = uint32(0x2200)
	textSec := make([]byte, 0x200+bsjb.Len())
	// IMAGE_COR20_HEADER @ textSec[0:72]
	binary.LittleEndian.PutUint32(textSec[0:4], 72)
	binary.LittleEndian.PutUint16(textSec[4:6], 2)
	binary.LittleEndian.PutUint16(textSec[6:8], 5)
	binary.LittleEndian.PutUint32(textSec[8:12], metaRVA)
	binary.LittleEndian.PutUint32(textSec[12:16], uint32(bsjb.Len()))
	binary.LittleEndian.PutUint32(textSec[16:20], 0x00000001) // ILONLY
	binary.LittleEndian.PutUint32(textSec[20:24], 0x06000002) // EntryPoint = MethodDef #2
	copy(textSec[rvaIdentity-textRVA:], bodyIdentity)
	copy(textSec[rvaChecked-textRVA:], fatBody.Bytes())
	copy(textSec[metaRVA-textRVA:], bsjb.Bytes())
	for len(textSec)%0x200 != 0 {
		textSec = append(textSec, 0)
	}

	// Build PE32+ headers (512 bytes)
	peHdr := make([]byte, 0x200)
	peHdr[0], peHdr[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(peHdr[0x3c:0x40], 0x80)
	copy(peHdr[0x80:0x84], "PE\x00\x00")
	binary.LittleEndian.PutUint16(peHdr[0x84:0x86], 0x8664) // AMD64
	binary.LittleEndian.PutUint16(peHdr[0x86:0x88], 1)      // 1 section
	binary.LittleEndian.PutUint16(peHdr[0x94:0x96], 0xf0)   // OptionalHeader64 size
	binary.LittleEndian.PutUint16(peHdr[0x96:0x98], 0x0022) // EXECUTABLE_IMAGE | LARGE_ADDRESS_AWARE

	opt := peHdr[0x98:]
	binary.LittleEndian.PutUint16(opt[0:2], 0x20b) // PE32+
	binary.LittleEndian.PutUint64(opt[24:32], 0x140000000)
	binary.LittleEndian.PutUint32(opt[32:36], 0x2000) // SectionAlignment
	binary.LittleEndian.PutUint32(opt[36:40], 0x200)  // FileAlignment
	binary.LittleEndian.PutUint32(opt[56:60], 0x4000) // SizeOfImage
	binary.LittleEndian.PutUint32(opt[60:64], 0x200)  // SizeOfHeaders
	binary.LittleEndian.PutUint32(opt[108:112], 16)   // NumberOfRvaAndSizes
	// DataDirectory[14] = CLR header @ RVA 0x2000, size 72
	binary.LittleEndian.PutUint32(opt[112+14*8:112+14*8+4], textRVA)
	binary.LittleEndian.PutUint32(opt[112+14*8+4:112+14*8+8], 72)

	// Section header (.text) at 0x98 + 0xf0 = 0x188
	sec := peHdr[0x188:]
	copy(sec[0:8], ".text\x00\x00\x00")
	binary.LittleEndian.PutUint32(sec[8:12], uint32(len(textSec)))
	binary.LittleEndian.PutUint32(sec[12:16], textRVA)
	binary.LittleEndian.PutUint32(sec[16:20], uint32(len(textSec)))
	binary.LittleEndian.PutUint32(sec[20:24], 0x200)
	binary.LittleEndian.PutUint32(sec[36:40], 0x60000020) // CODE | EXECUTE | READ

	out := append(peHdr, textSec...)
	path := filepath.Join(t.TempDir(), "cil_features.dll")
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCILMethodBodyDecodeGenericsOverflowAndTryFinally(t *testing.T) {
	path := buildCILTestAssembly(t)
	ctx := context.Background()

	// 1. Lift all representations (asm + ssair + source) for CheckedBranchAndFinally.
	rep, err := Lift(ctx, path, "all", Options{Function: "CheckedBranchAndFinally"})
	if err != nil {
		t.Fatalf("Lift(all) failed: %v", err)
	}
	if !rep.OK {
		t.Fatalf("report not OK: %+v", rep.Error)
	}

	// Verify IL disassembly covers branches, overflow-checked ops, generic call, and EH finally.
	for _, want := range []string{
		"ble.s IL_0010",
		"add.ovf",
		"sub.ovf",
		"call Demo.App.Program.Identity<int>",
		"leave.s IL_0025",
		"endfinally",
		".try IL_0000..IL_0016 finally handler IL_0016..IL_0023",
	} {
		if !strings.Contains(rep.Disassembly, want) {
			t.Fatalf("IL disassembly missing %q:\n%s", want, rep.Disassembly)
		}
	}

	// Verify SSA IR recovery.
	for _, want := range []string{
		"checked_add.ovf",
		"checked_sub.ovf",
		"Demo.App.Program.Identity<int>",
		"eh: try [IL_0000..IL_0016) -> finally [IL_0016..IL_0023)",
	} {
		if !strings.Contains(rep.SSAIR, want) {
			t.Fatalf("SSA IR missing %q:\n%s", want, rep.SSAIR)
		}
	}

	// Verify structured C# source recovery (signature, locals, checked overflow, generics, try/finally).
	for _, want := range []string{
		"public static int Demo.App.Program.CheckedBranchAndFinally(int a, int b)",
		"int loc0 = default;",
		"try",
		"checked(a + b)",
		"Demo.App.Program.Identity<int>(checked(a + b))",
		"checked(a - b)",
		"finally",
		"Demo.App.Program.CleanupCount = (Demo.App.Program.CleanupCount + 1);",
		"return loc0;",
	} {
		if !strings.Contains(rep.Source, want) {
			t.Fatalf("C# source missing %q:\n%s", want, rep.Source)
		}
	}

	// 2. Verify generic method definition Identity<T>(T x) decompiles with generic param name T.
	genRep, err := Lift(ctx, path, "source", Options{Function: "Identity"})
	if err != nil {
		t.Fatalf("Lift(Identity) failed: %v", err)
	}
	if !strings.Contains(genRep.Source, "Identity<T>(") || !strings.Contains(genRep.Source, "return x;") {
		t.Fatalf("unexpected generic Identity C# source:\n%s", genRep.Source)
	}

	// 3. Verify Disasm endpoint produces structured instructions[].
	disRep, err := Disasm(ctx, path, Options{Function: "CheckedBranchAndFinally"})
	if err != nil {
		t.Fatalf("Disasm failed: %v", err)
	}
	if len(disRep.Instructions) < 15 {
		t.Fatalf("expected >=15 CIL instructions, got %d", len(disRep.Instructions))
	}
}

// TestCILRealDotNetCompileDecompileRecompileL2 compiles a real C# assembly with
// branches, checked overflow arithmetic, generic calls, and try/finally using
// the installed .NET SDK, decompiles it with reify's CIL backend, recompiles
// the decompiled C# source, and asserts identical runtime outputs and
// OverflowException + finally side effects.
func TestCILRealDotNetCompileDecompileRecompileL2(t *testing.T) {
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet SDK not installed; skipping real .NET recompile L2 equivalence test")
	}
	// Detect installed TargetFramework major (e.g. net8.0, net9.0, net10.0).
	verOut, err := exec.Command(dotnetBin, "--version").CombinedOutput()
	if err != nil {
		t.Skipf("dotnet --version failed: %v", err)
	}
	verStr := strings.TrimSpace(string(verOut))
	major := strings.SplitN(verStr, ".", 2)[0]
	if major == "" {
		t.Skipf("unexpected dotnet version %q", verStr)
	}
	tfm := "net" + major + ".0"

	root := t.TempDir()
	origDir := filepath.Join(root, "orig")
	if err := os.MkdirAll(origDir, 0o755); err != nil {
		t.Fatal(err)
	}
	origCsproj := fmt.Sprintf(`<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>%s</TargetFramework>
    <Optimize>true</Optimize>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
  </PropertyGroup>
</Project>
`, tfm)
	origCS := `using System;
using System.Runtime.CompilerServices;

namespace Demo.App
{
    public static class Program
    {
        public static int CleanupCount;

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static T Identity<T>(T x)
        {
            return x;
        }

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int CheckedBranchAndFinally(int a, int b)
        {
            int res = 0;
            try
            {
                if (a > b)
                {
                    res = Identity<int>(checked(a + b));
                }
                else
                {
                    res = checked(a - b);
                }
            }
            finally
            {
                CleanupCount = CleanupCount + 1;
            }
            return res;
        }

        public static void Main()
        {
            int r1 = CheckedBranchAndFinally(10, 5);
            int c1 = CleanupCount;
            int r2 = CheckedBranchAndFinally(5, 12);
            int c2 = CleanupCount;
            string ovf = "none";
            try
            {
                CheckedBranchAndFinally(int.MaxValue, 1);
            }
            catch (OverflowException)
            {
                ovf = "overflow";
            }
            int c3 = CleanupCount;
            Console.WriteLine($"{r1},{c1}|{r2},{c2}|{ovf},{c3}");
        }
    }
}
`
	if err := os.WriteFile(filepath.Join(origDir, "Orig.csproj"), []byte(origCsproj), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(origDir, "Program.cs"), []byte(origCS), 0o600); err != nil {
		t.Fatal(err)
	}

	buildOrig := exec.Command(dotnetBin, "build", "-c", "Release", "--nologo", "-v", "q")
	buildOrig.Dir = origDir
	if out, err := buildOrig.CombinedOutput(); err != nil {
		t.Fatalf("dotnet build orig failed: %v\n%s", err, string(out))
	}
	dllPath := filepath.Join(origDir, "bin", "Release", tfm, "Orig.dll")
	origRunOut, err := exec.Command(dotnetBin, dllPath).CombinedOutput()
	if err != nil {
		t.Fatalf("dotnet run orig failed: %v\n%s", err, string(origRunOut))
	}
	wantOut := strings.TrimSpace(string(origRunOut))
	if wantOut != "15,1|-7,2|overflow,3" {
		t.Fatalf("unexpected original .NET output %q, want 15,1|-7,2|overflow,3", wantOut)
	}

	// Decompile BOTH Identity and CheckedBranchAndFinally from the real Roslyn DLL!
	ctx := context.Background()
	idRep, err := Lift(ctx, dllPath, "source", Options{Function: "Identity"})
	if err != nil || !idRep.OK {
		t.Fatalf("reify dotnet Lift(Identity) failed: err=%v rep=%+v", err, idRep)
	}
	fnRep, err := Lift(ctx, dllPath, "all", Options{Function: "CheckedBranchAndFinally"})
	if err != nil || !fnRep.OK {
		t.Fatalf("reify dotnet Lift(CheckedBranchAndFinally) failed: err=%v rep=%+v", err, fnRep)
	}
	if !strings.Contains(fnRep.Source, "checked(") || !strings.Contains(fnRep.Source, "finally") {
		t.Fatalf("decompiled Roslyn CIL missing checked/finally:\n%s", fnRep.Source)
	}

	// Convert standalone qualified method headers (`Demo.App.Program.Foo`) into class member declarations
	// inside namespace Demo.App { public static class Program { ... } }, preserving call sites as-is!
	stripDeclPrefix := func(src string) string {
		lines := strings.Split(src, "\n")
		if len(lines) > 0 {
			lines[0] = strings.Replace(lines[0], "Demo.App.Program.", "", 1)
		}
		return strings.Join(lines, "\n")
	}

	recompDir := filepath.Join(root, "recomp")
	if err := os.MkdirAll(recompDir, 0o755); err != nil {
		t.Fatal(err)
	}
	recompCS := fmt.Sprintf(`using System;

namespace Demo.App
{
    public static class Program
    {
        public static int CleanupCount;

%s

%s

        public static void Main()
        {
            int r1 = CheckedBranchAndFinally(10, 5);
            int c1 = CleanupCount;
            int r2 = CheckedBranchAndFinally(5, 12);
            int c2 = CleanupCount;
            string ovf = "none";
            try
            {
                CheckedBranchAndFinally(int.MaxValue, 1);
            }
            catch (OverflowException)
            {
                ovf = "overflow";
            }
            int c3 = CleanupCount;
            Console.WriteLine($"{r1},{c1}|{r2},{c2}|{ovf},{c3}");
        }
    }
}
`, stripDeclPrefix(idRep.Source), stripDeclPrefix(fnRep.Source))

	if err := os.WriteFile(filepath.Join(recompDir, "Recomp.csproj"), []byte(origCsproj), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recompDir, "Program.cs"), []byte(recompCS), 0o600); err != nil {
		t.Fatal(err)
	}
	buildRecomp := exec.Command(dotnetBin, "build", "-c", "Release", "--nologo", "-v", "q")
	buildRecomp.Dir = recompDir
	if out, err := buildRecomp.CombinedOutput(); err != nil {
		t.Fatalf("dotnet build recompiled C# failed: %v\n%s\nDecompiled C#:\n%s", err, string(out), recompCS)
	}
	recompDll := filepath.Join(recompDir, "bin", "Release", tfm, "Recomp.dll")
	recompRunOut, err := exec.Command(dotnetBin, recompDll).CombinedOutput()
	if err != nil {
		t.Fatalf("dotnet run recompiled failed: %v\n%s", err, string(recompRunOut))
	}
	gotOut := strings.TrimSpace(string(recompRunOut))
	if gotOut != wantOut {
		t.Fatalf("recompiled .NET output=%q, want %q\nDecompiled C#:\n%s", gotOut, wantOut, recompCS)
	}
}
