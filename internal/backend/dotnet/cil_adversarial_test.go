package dotnet

import (
	"bytes"
	"context"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func patchMethodBodyTiny(t *testing.T, dllPath, methodName string, il []byte) {
	t.Helper()
	if len(il) > 63 {
		t.Fatalf("IL body for %s (%d bytes) exceeds Tiny header limit 63", methodName, len(il))
	}
	asm, err := parseAssembly(dllPath)
	if err != nil {
		t.Fatalf("parseAssembly(%s): %v", dllPath, err)
	}
	var targetRVA uint32
	for _, m := range asm.methods {
		if m.name == methodName {
			targetRVA = m.rva
			break
		}
	}
	if targetRVA == 0 {
		t.Fatalf("method %s not found or RVA=0 in %s", methodName, dllPath)
	}
	pf, err := pe.Open(dllPath)
	if err != nil {
		t.Fatalf("pe.Open(%s): %v", dllPath, err)
	}
	var fileOff int64 = -1
	for _, s := range pf.Sections {
		if targetRVA >= s.VirtualAddress && targetRVA < s.VirtualAddress+s.Size {
			fileOff = int64(s.Offset) + int64(targetRVA-s.VirtualAddress)
			break
		}
	}
	_ = pf.Close()
	if fileOff < 0 {
		t.Fatalf("RVA 0x%x for %s not mapped to file offset", targetRVA, methodName)
	}
	raw, err := os.ReadFile(dllPath)
	if err != nil {
		t.Fatal(err)
	}
	// Verify the existing stub header is a Fat header large enough to hold our Tiny body.
	origFlags := raw[fileOff] & 0x03
	var origTotal int
	if origFlags == 0x03 {
		hdrSize := int(binary.LittleEndian.Uint16(raw[fileOff:fileOff+2])>>12) * 4
		codeSize := int(binary.LittleEndian.Uint32(raw[fileOff+4 : fileOff+8]))
		origTotal = hdrSize + codeSize
	} else if origFlags == 0x02 {
		origTotal = 1 + int(raw[fileOff]>>2)
	} else {
		t.Fatalf("unexpected method header byte 0x%02x for %s", raw[fileOff], methodName)
	}
	if origTotal < 1+len(il) {
		t.Fatalf("stub slot for %s too small: have %d bytes, need %d", methodName, origTotal, 1+len(il))
	}
	clear(raw[fileOff : fileOff+int64(origTotal)])
	raw[fileOff] = byte(len(il)<<2) | 0x02 // Tiny header: MaxStack=8, no locals, no EH
	copy(raw[fileOff+1:], il)
	if err := os.WriteFile(dllPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func findFieldToken(t *testing.T, dllPath, fieldName string) uint32 {
	t.Helper()
	asm, err := parseAssembly(dllPath)
	if err != nil {
		t.Fatalf("parseAssembly: %v", err)
	}
	for i, fld := range asm.fields {
		if fld.name == fieldName {
			return 0x04000000 | uint32(i+1)
		}
	}
	t.Fatalf("field %s not found in %s", fieldName, dllPath)
	return 0
}

func findMethodToken(t *testing.T, dllPath, methodName string) uint32 {
	t.Helper()
	asm, err := parseAssembly(dllPath)
	if err != nil {
		t.Fatalf("parseAssembly: %v", err)
	}
	for _, m := range asm.methods {
		if m.name == methodName {
			return m.token
		}
	}
	t.Fatalf("method %s not found in %s", methodName, dllPath)
	return 0
}

func runDotNetTimed(t *testing.T, dotnetBin string, timeout time.Duration, args ...string) (string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, dotnetBin, args...)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("dotnet %v timed out after %v\noutput:\n%s", args, timeout, string(out))
	}
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			t.Fatalf("dotnet %v failed: %v\n%s", args, err, string(out))
		}
	}
	return strings.TrimSpace(string(out)), exitCode
}

func appendU32LE(b []byte, v uint32) []byte {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	return append(b, tmp[:]...)
}

// TestCILRealDotNetCLRDifferentialSuite builds a real .NET 8 assembly, patches
// exact CIL method bodies (diamond, swapped diamond, do-while loop, field
// post-increment, side-effect getter once, field snapshot before mutating call,
// 2-slot loop, and dup/add n=4,8,12,16), runs the ORIGINAL IL on the real CLR,
// lifts each method with reify, recompiles the lifted C# with dotnet 8 (only
// wrapping in the class shell and stripping the qualified decl prefix), runs
// the RECOMPILED C# on the real CLR with independent timeouts, and asserts
// per-input output and exit-code equivalence plus linear node/byte bounds.
func TestCILRealDotNetCLRDifferentialSuite(t *testing.T) {
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Fatalf("dotnet SDK required for CLR differential acceptance: %v", err)
	}
	verOut, err := exec.Command(dotnetBin, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("dotnet --version failed: %v", err)
	}
	verStr := strings.TrimSpace(string(verOut))
	major := strings.SplitN(verStr, ".", 2)[0]
	if major == "" {
		t.Fatalf("unexpected dotnet version %q", verStr)
	}
	tfm := "net" + major + ".0"
	t.Logf("dotnet SDK version=%s tfm=%s", verStr, tfm)

	root := t.TempDir()
	origDir := filepath.Join(root, "orig")
	if err := os.MkdirAll(origDir, 0o755); err != nil {
		t.Fatal(err)
	}

	csproj := fmt.Sprintf(`<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>%s</TargetFramework>
    <Optimize>false</Optimize>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
  </PropertyGroup>
</Project>
`, tfm)

	// Padding body guarantees every target method gets a >= 80-byte Fat slot in
	// Orig.dll so we can patch exact Tiny IL method bodies in-place.
	const padBody = `{
            int t = a + b + 1 + 2 + 3 + 4 + 5 + 6;
            t = (t ^ a) + (t ^ b) + (t ^ 11) + (t ^ 13) + (t ^ 17);
            t = (t + 19) ^ (t + 23) ^ (t + 29) ^ (t + 31);
            t = (t * 3) + (t * 5) + (t * 7);
            return t;
        }`

	const driverMain = `        public static void Main()
        {
            // 1. Diamond: (a > b) ? 2 : 1
            Console.WriteLine($"diamond(2,1)={Diamond(2, 1)}");
            Console.WriteLine($"diamond(1,1)={Diamond(1, 1)}");
            Console.WriteLine($"diamond(0,1)={Diamond(0, 1)}");

            // 2. Swapped-layout Diamond
            Console.WriteLine($"diamond_swapped(2,1)={DiamondSwapped(2, 1)}");
            Console.WriteLine($"diamond_swapped(1,1)={DiamondSwapped(1, 1)}");
            Console.WriteLine($"diamond_swapped(0,1)={DiamondSwapped(0, 1)}");

            // 3. Do-while loop: a in {-1, 0, 1, 2, 7}
            foreach (int a in new[] { -1, 0, 1, 2, 7 })
            {
                Console.WriteLine($"dowhile({a})={DoWhileLoop(a, 0)}");
            }

            // 4. Field post-increment: initial 7 -> returns 7, 8; final 9
            CleanupCount = 7;
            int p1 = PostIncField(0, 0);
            int f1 = CleanupCount;
            int p2 = PostIncField(0, 0);
            int f2 = CleanupCount;
            Console.WriteLine($"postinc={p1},{f1}|{p2},{f2}");

            // 5. Side-effect getter called once under dup/add
            CleanupCount = 5;
            SideEffectCalls = 0;
            int se1 = SideEffectGetterOnce(0, 0);
            Console.WriteLine($"sideeffect_once={se1},calls={SideEffectCalls}");

            // 6. Field read snapshotted before mutating call
            CleanupCount = 10;
            SideEffectCalls = 0;
            int snap1 = FieldSnapshotBeforeCall(0, 0);
            Console.WriteLine($"field_snapshot={snap1},field={CleanupCount},calls={SideEffectCalls}");

            // 7. Two-slot stack loop carrying (p0, p1)
            foreach (int a in new[] { 0, 1, 3, 5 })
            {
                Console.WriteLine($"twoslot({a})={TwoSlotStackLoop(a, 0)}");
            }

            // 8. dup/add n=4,8,12,16 with 32-bit wrap-around inputs
            foreach (int a in new[] { 1, 3, -1, 0x12345678, int.MaxValue })
            {
                Console.WriteLine($"dupadd4({a})={DupAdd4(a, 0)}");
                Console.WriteLine($"dupadd8({a})={DupAdd8(a, 0)}");
                Console.WriteLine($"dupadd12({a})={DupAdd12(a, 0)}");
                Console.WriteLine($"dupadd16({a})={DupAdd16(a, 0)}");
            }
        }`

	origCS := fmt.Sprintf(`using System;
using System.Runtime.CompilerServices;

namespace Demo.App
{
    public static class Program
    {
        public static int CleanupCount;
        public static int SideEffectCalls;

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int SideEffectGetter()
        {
            SideEffectCalls = SideEffectCalls + 1;
            return CleanupCount;
        }

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int BumpAndReturn()
        {
            SideEffectCalls = SideEffectCalls + 1;
            CleanupCount = CleanupCount + 1;
            return 100;
        }

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int Diamond(int a, int b) %s

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int DiamondSwapped(int a, int b) %s

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int DoWhileLoop(int a, int b) %s

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int PostIncField(int a, int b) %s

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int SideEffectGetterOnce(int a, int b) %s

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int FieldSnapshotBeforeCall(int a, int b) %s

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int TwoSlotStackLoop(int a, int b) %s

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int DupAdd4(int a, int b) %s

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int DupAdd8(int a, int b) %s

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int DupAdd12(int a, int b) %s

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int DupAdd16(int a, int b) %s

%s
    }
}
`, padBody, padBody, padBody, padBody, padBody, padBody, padBody, padBody, padBody, padBody, padBody, driverMain)

	if err := os.WriteFile(filepath.Join(origDir, "Orig.csproj"), []byte(csproj), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(origDir, "Program.cs"), []byte(origCS), 0o600); err != nil {
		t.Fatal(err)
	}
	buildOrig := exec.Command(dotnetBin, "build", "-c", "Debug", "--nologo", "-v", "q")
	buildOrig.Dir = origDir
	if out, err := buildOrig.CombinedOutput(); err != nil {
		t.Fatalf("dotnet build orig failed: %v\n%s", err, string(out))
	}

	origDll := filepath.Join(origDir, "bin", "Debug", tfm, "Orig.dll")
	cleanupTok := findFieldToken(t, origDll, "CleanupCount")
	getterTok := findMethodToken(t, origDll, "SideEffectGetter")
	bumpTok := findMethodToken(t, origDll, "BumpAndReturn")

	// Construct exact raw IL bodies using Orig.dll's real metadata tokens.
	// 1. Diamond: exact review_cil_test.go IL: (a > b) ? 2 : 1
	ilDiamond := []byte{0x02, 0x03, 0x30, 0x03, 0x17, 0x2b, 0x01, 0x18, 0x2a}

	// 2. DiamondSwapped: swapped block order where merge `ret` is BEFORE the `2` arm!
	//   IL_0000: ldarg.0 (02)
	//   IL_0001: ldarg.1 (03)
	//   IL_0002: bgt.s IL_0007 (30 03) -> jumps OVER ret to push 2 then jumps BACK to IL_0006!
	//   IL_0004: ldc.i4.1 (17)
	//   IL_0005: br.s IL_0006 (2b 00)
	//   IL_0006: ret (2a)          <-- merge block placed BEFORE the true arm!
	//   IL_0007: ldc.i4.2 (18)
	//   IL_0008: br.s IL_0006 (2b fc)  (next=0x0a, -4 = 0x06)
	ilDiamondSwapped := []byte{0x02, 0x03, 0x30, 0x03, 0x17, 0x2b, 0x00, 0x2a, 0x18, 0x2b, 0xfb}
	// Verify offsets:
	//   [0]=02 [1]=03 [2]=30 [3]=04 (next=4, +4 = 8!)
	//   [4]=17 [5]=2b [6]=00 (next=7, +0 = 7)
	//   [7]=2a (ret!)
	//   [8]=18 [9]=2b [10]=fc (next=11, -4 = 7!)
	ilDiamondSwapped = []byte{0x02, 0x03, 0x30, 0x04, 0x17, 0x2b, 0x00, 0x2a, 0x18, 0x2b, 0xfc}

	// 3. DoWhileLoop: exact review_cil_test.go IL: int i=0; do { i++; } while (i<a); return i;
	ilDoWhile := []byte{0x16, 0x17, 0x58, 0x25, 0x02, 0x32, 0xfa, 0x2a}

	// 4. PostIncField: exact review_cil_test.go IL: return CleanupCount++;
	ilPostInc := []byte{0x7e}
	ilPostInc = appendU32LE(ilPostInc, cleanupTok)
	ilPostInc = append(ilPostInc, 0x25, 0x17, 0x58, 0x80)
	ilPostInc = appendU32LE(ilPostInc, cleanupTok)
	ilPostInc = append(ilPostInc, 0x2a)

	// 5. SideEffectGetterOnce: call SideEffectGetter(); dup; add; ret
	ilSideEffectOnce := []byte{0x28}
	ilSideEffectOnce = appendU32LE(ilSideEffectOnce, getterTok)
	ilSideEffectOnce = append(ilSideEffectOnce, 0x25, 0x58, 0x2a)

	// 6. FieldSnapshotBeforeCall: ldsfld CleanupCount; call BumpAndReturn(); add; ret
	ilFieldSnapCall := []byte{0x7e}
	ilFieldSnapCall = appendU32LE(ilFieldSnapCall, cleanupTok)
	ilFieldSnapCall = append(ilFieldSnapCall, 0x28)
	ilFieldSnapCall = appendU32LE(ilFieldSnapCall, bumpTok)
	ilFieldSnapCall = append(ilFieldSnapCall, 0x58, 0x2a)

	// 7. TwoSlotStackLoop: 2-slot evaluation stack loop carrying [sum, i] across backedge!
	//   IL_0000: ldc.i4.0 (16)        // slot0 = 0 (base)
	//   IL_0001: ldc.i4.0 (16)        // slot1 = 0 (i)
	//   L_loop (IL_0002): stack [p0, p1]
	//   IL_0002: dup (25)             // [p0, p1, p1]
	//   IL_0003: ldarg.0 (02)         // [p0, p1, p1, a]
	//   IL_0004: bge.s IL_000d (2f 07)// next=6, +7=13 (0x0d): if p1 >= a goto L_done [p0, p1]
	//   IL_0006: ldc.i4.1 (17)        // [p0, p1, 1]
	//   IL_0007: add (58)             // [p0, p1+1]
	//   IL_0008: dup (25)             // [p0, p1+1, p1+1]
	//   IL_0009: starg.s 1 (10 01)    // b = p1+1; stack [p0, p1+1]
	//   IL_000b: add (58)             // [p0 + p1 + 1]
	//   IL_000c: ldarg.1 (03)         // [p0 + p1 + 1, p1 + 1]
	//   IL_000d: br.s IL_0002 (2b f3) // next=0x0f, -13 = 0x02!
	//   Wait: check offset of L_done = 0x0f!
	//   Let's recompute exact offsets:
	//   [0x00] 16       ldc.i4.0
	//   [0x01] 16       ldc.i4.0
	//   [0x02] 25       dup
	//   [0x03] 02       ldarg.0
	//   [0x04] 2f 09    bge.s IL_000f (next=0x06, +9 = 0x0f)
	//   [0x06] 17       ldc.i4.1
	//   [0x07] 58       add
	//   [0x08] 25       dup
	//   [0x09] 10 01    starg.s 1
	//   [0x0b] 58       add
	//   [0x0c] 03       ldarg.1
	//   [0x0d] 2b f3    br.s IL_0002 (next=0x0f, -13 = 0x02)
	//   [0x0f] 58       add          // returns sum + i
	//   [0x10] 2a       ret
	ilTwoSlotLoop := []byte{
		0x16, 0x16,
		0x25, 0x02, 0x2f, 0x09,
		0x17, 0x58, 0x25, 0x10, 0x01, 0x58, 0x03, 0x2b, 0xf3,
		0x58, 0x2a,
	}

	makeDupAdd := func(n int) []byte {
		il := append([]byte{0x02}, bytes.Repeat([]byte{0x25, 0x58}, n)...)
		return append(il, 0x2a)
	}

	patches := []struct {
		name string
		il   []byte
	}{
		{"Diamond", ilDiamond},
		{"DiamondSwapped", ilDiamondSwapped},
		{"DoWhileLoop", ilDoWhile},
		{"PostIncField", ilPostInc},
		{"SideEffectGetterOnce", ilSideEffectOnce},
		{"FieldSnapshotBeforeCall", ilFieldSnapCall},
		{"TwoSlotStackLoop", ilTwoSlotLoop},
		{"DupAdd4", makeDupAdd(4)},
		{"DupAdd8", makeDupAdd(8)},
		{"DupAdd12", makeDupAdd(12)},
		{"DupAdd16", makeDupAdd(16)},
	}
	for _, p := range patches {
		patchMethodBodyTiny(t, origDll, p.name, p.il)
	}

	// Execute ORIGINAL patched IL on real .NET 8 CLR with independent timeout.
	origOut, origExit := runDotNetTimed(t, dotnetBin, 15*time.Second, origDll)
	if origExit != 0 {
		t.Fatalf("original IL exited with %d:\n%s", origExit, origOut)
	}
	t.Logf("ORIGINAL IL (exit=%d):\n%s", origExit, origOut)

	// Sanity-check key oracle results on the original IL first.
	for _, must := range []string{
		"diamond(2,1)=2",
		"diamond(1,1)=1",
		"diamond(0,1)=1",
		"diamond_swapped(2,1)=2",
		"diamond_swapped(1,1)=1",
		"diamond_swapped(0,1)=1",
		"dowhile(-1)=1",
		"dowhile(0)=1",
		"dowhile(1)=1",
		"dowhile(2)=2",
		"dowhile(7)=7",
		"postinc=7,8|8,9",
		"sideeffect_once=10,calls=1",
		"field_snapshot=110,field=11,calls=1",
	} {
		if !strings.Contains(origOut, must) {
			t.Fatalf("original IL oracle missing %q:\n%s", must, origOut)
		}
	}

	// Lift EVERY patched method from Orig.dll with reify (no hand-written method bodies!).
	ctx := context.Background()
	stripDeclPrefix := func(src string) string {
		lines := strings.Split(src, "\n")
		if len(lines) > 0 {
			lines[0] = strings.Replace(lines[0], "Demo.App.Program.", "", 1)
		}
		return strings.Join(lines, "\n")
	}

	var liftedBodies strings.Builder
	dupAddNodes := make(map[string]int)
	for _, p := range patches {
		rep, err := Lift(ctx, origDll, "all", Options{Function: p.name})
		if err != nil {
			t.Fatalf("Lift(%s) error: %v", p.name, err)
		}
		if !rep.OK || rep.Error != nil || rep.Source == "" || rep.SSAIR == "" {
			t.Fatalf("Lift(%s) failed: ok=%v err=%+v diags=%+v", p.name, rep.OK, rep.Error, rep.Diagnostics)
		}
		t.Logf("LIFT %-24s IL=%2d bytes  nodes=%2d  blocks=%d  SSA=%4d bytes  C#=%4d bytes",
			p.name, len(p.il), rep.Stats.LowIRValues, rep.Stats.LowIRBlocks, len(rep.SSAIR), len(rep.Source))
		if strings.HasPrefix(p.name, "DupAdd") {
			if len(rep.Source) > 65536 {
				t.Fatalf("%s C# exceeded 64 KiB: %d bytes", p.name, len(rep.Source))
			}
			dupAddNodes[p.name] = rep.Stats.LowIRValues
			// Count arithmetic `= add ` lines in SSA: must be <= n (at most 1 per dup/add).
			addCount := strings.Count(rep.SSAIR, "= add ")
			var wantN int
			_, _ = fmt.Sscanf(p.name, "DupAdd%d", &wantN)
			if addCount > wantN {
				t.Fatalf("%s emitted %d arithmetic add definitions, want <= %d\nSSA:\n%s", p.name, addCount, wantN, rep.SSAIR)
			}
		}
		liftedBodies.WriteString(stripDeclPrefix(rep.Source))
		liftedBodies.WriteString("\n")
	}
	// Verify linear node growth across n=4,8,12,16 (at most +1 node per dup/add step).
	if dupAddNodes["DupAdd8"]-dupAddNodes["DupAdd4"] > 4 ||
		dupAddNodes["DupAdd12"]-dupAddNodes["DupAdd8"] > 4 ||
		dupAddNodes["DupAdd16"]-dupAddNodes["DupAdd12"] > 4 {
		t.Fatalf("non-linear node growth in DupAdd: %+v", dupAddNodes)
	}

	// Recompile ONLY the lifted C# inside the class shell (same helper methods & driver).
	recompDir := filepath.Join(root, "recomp")
	if err := os.MkdirAll(recompDir, 0o755); err != nil {
		t.Fatal(err)
	}
	recompCS := fmt.Sprintf(`using System;
using System.Runtime.CompilerServices;

namespace Demo.App
{
    public static class Program
    {
        public static int CleanupCount;
        public static int SideEffectCalls;

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int SideEffectGetter()
        {
            SideEffectCalls = SideEffectCalls + 1;
            return CleanupCount;
        }

        [MethodImpl(MethodImplOptions.NoInlining)]
        public static int BumpAndReturn()
        {
            SideEffectCalls = SideEffectCalls + 1;
            CleanupCount = CleanupCount + 1;
            return 100;
        }

%s

%s
    }
}
`, liftedBodies.String(), driverMain)

	if err := os.WriteFile(filepath.Join(recompDir, "Recomp.csproj"), []byte(csproj), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recompDir, "Program.cs"), []byte(recompCS), 0o600); err != nil {
		t.Fatal(err)
	}
	buildRecomp := exec.Command(dotnetBin, "build", "-c", "Debug", "--nologo", "-v", "q")
	buildRecomp.Dir = recompDir
	if out, err := buildRecomp.CombinedOutput(); err != nil {
		t.Fatalf("dotnet build recompiled C# failed: %v\n%s\nDecompiled C#:\n%s", err, string(out), recompCS)
	}

	recompDll := filepath.Join(recompDir, "bin", "Debug", tfm, "Recomp.dll")
	recompOut, recompExit := runDotNetTimed(t, dotnetBin, 15*time.Second, recompDll)
	t.Logf("RECOMPILED C# (exit=%d):\n%s", recompExit, recompOut)

	if recompExit != origExit {
		t.Fatalf("exit code mismatch: orig=%d recomp=%d", origExit, recompExit)
	}
	if recompOut != origOut {
		t.Fatalf("CLR differential output mismatch!\n--- ORIGINAL IL ---\n%s\n--- RECOMPILED C# ---\n%s\n--- GENERATED C# ---\n%s",
			origOut, recompOut, liftedBodies.String())
	}
}

func liftPatchedFixture(t *testing.T, il []byte, opts Options) *CILReportCheck {
	t.Helper()
	path := buildCILTestAssembly(t)
	peBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const off = 0x200 + (0x2060 - 0x2000)
	clear(peBytes[off : off+68])
	peBytes[off] = byte(len(il)<<2) | 2
	copy(peBytes[off+1:], il)
	if err := os.WriteFile(path, peBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if opts.Function == "" {
		opts.Function = "CheckedBranchAndFinally"
	}
	mode := opts.Mode
	if mode == "" {
		mode = "all"
	}
	rep, err := Lift(context.Background(), path, mode, opts)
	if err != nil {
		t.Fatalf("unexpected Lift transport error: %v", err)
	}
	return &CILReportCheck{
		ok:      rep.OK,
		partial: rep.Partial,
		errCode: func() string {
			if rep.Error != nil {
				return rep.Error.Code
			}
			return ""
		}(),
		errMsg: func() string {
			if rep.Error != nil {
				return rep.Error.Message
			}
			return ""
		}(),
		disasm: rep.Disassembly,
		ssa:    rep.SSAIR,
		source: rep.Source,
		nodes:  rep.Stats.LowIRValues,
	}
}

type CILReportCheck struct {
	ok      bool
	partial bool
	errCode string
	errMsg  string
	disasm  string
	ssa     string
	source  string
	nodes   int
}

func TestCILVerifyStackConflictsAndIllegalControlFlow(t *testing.T) {
	cases := []struct {
		name       string
		il         []byte
		wantCode   string
		wantOffset string
		wantSubstr string
	}{
		{
			name: "stack_height_conflict_at_merge",
			// IL_0000: ldc.i4.1; IL_0001: ldarg.0; IL_0002: brfalse.s IL_0005 (height 1);
			// IL_0004: ldc.i4.2 (height 2 -> falls through to IL_0005); IL_0005: ret
			il:         []byte{0x17, 0x02, 0x2c, 0x01, 0x18, 0x2a},
			wantCode:   "cil-verify-error",
			wantOffset: "IL_0005",
			wantSubstr: "stack height conflict",
		},
		{
			name: "stack_type_conflict_int_vs_null",
			// IL_0000: ldarg.0; IL_0001: brfalse.s IL_0006; IL_0003: ldc.i4.1; IL_0004: br.s IL_0007; IL_0006: ldnull; IL_0007: ret
			il:         []byte{0x02, 0x2c, 0x03, 0x17, 0x2b, 0x01, 0x14, 0x2a},
			wantCode:   "cil-verify-error",
			wantOffset: "IL_0007",
			wantSubstr: "stack type conflict",
		},
		{
			name: "stack_underflow_on_add",
			// IL_0000: add; IL_0001: ret
			il:         []byte{0x58, 0x2a},
			wantCode:   "cil-verify-error",
			wantOffset: "IL_0000",
			wantSubstr: "underflow",
		},
		{
			name: "maxstack_exceeded_tiny_8",
			// 9 pushes of ldc.i4.1 on Tiny header (MaxStack=8)
			il:         []byte{0x17, 0x17, 0x17, 0x17, 0x17, 0x17, 0x17, 0x17, 0x17, 0x2a},
			wantCode:   "cil-verify-error",
			wantOffset: "IL_0008",
			wantSubstr: "MaxStack 8",
		},
		{
			name: "illegal_jump_target_oob",
			// IL_0000: br.s +50; IL_0002: ldc.i4.0; IL_0003: ret
			il:         []byte{0x2b, 0x32, 0x16, 0x2a},
			wantCode:   "cil-verify-error",
			wantOffset: "IL_0000",
			wantSubstr: "illegal jump target",
		},
		{
			name: "illegal_jump_mid_instruction",
			// IL_0000: br.s IL_0003 (inside ldc.i4 at IL_0002..IL_0007)
			il:         []byte{0x2b, 0x01, 0x20, 0x01, 0x00, 0x00, 0x00, 0x2a},
			wantCode:   "cil-verify-error",
			wantOffset: "IL_0000",
			wantSubstr: "illegal jump target",
		},
		{
			name: "return_type_mismatch_null_for_int",
			// IL_0000: ldnull; IL_0001: ret (method returns int)
			il:         []byte{0x14, 0x2a},
			wantCode:   "cil-verify-error",
			wantOffset: "IL_0001",
			wantSubstr: "return type mismatch",
		},
		{
			name: "return_extra_stack_slot",
			// IL_0000: ldc.i4.1; IL_0001: ldc.i4.2; IL_0002: ret
			il:         []byte{0x17, 0x18, 0x2a},
			wantCode:   "cil-verify-error",
			wantOffset: "IL_0002",
			wantSubstr: "stack height 1",
		},
		{
			name: "endfinally_outside_finally",
			// IL_0000: endfinally
			il:         []byte{0xdc},
			wantCode:   "cil-eh-unsupported",
			wantOffset: "IL_0000",
			wantSubstr: "endfinally outside finally",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := liftPatchedFixture(t, tc.il, Options{})
			t.Logf("%s -> ok=%v code=%s msg=%q", tc.name, res.ok, res.errCode, res.errMsg)
			if res.ok {
				t.Fatalf("expected verification failure (no fake success), got OK with C#:\n%s", res.source)
			}
			if res.source != "" {
				t.Fatalf("failed method must not emit bogus C#, got:\n%s", res.source)
			}
			if res.disasm == "" {
				t.Fatal("failed method must preserve IL disassembly")
			}
			if res.errCode != tc.wantCode {
				t.Fatalf("errCode=%q want %q (msg=%q)", res.errCode, tc.wantCode, res.errMsg)
			}
			for _, want := range []string{"CheckedBranchAndFinally", tc.wantOffset, tc.wantSubstr} {
				if !strings.Contains(res.errMsg, want) {
					t.Fatalf("error %q missing %q", res.errMsg, want)
				}
			}
		})
	}

	// Unsupported EH tests using the Fat EH fixture from buildCILTestAssembly:
	t.Run("eh_fault_clause_supported", func(t *testing.T) {
		path := buildCILTestAssembly(t)
		peBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// In buildCILTestAssembly: Fat body at 0x260: 12-byte hdr + 0x27 IL + 1 pad = 52 bytes,
		// EH header (4 bytes) at 0x260+52, EH clause Flags (2 bytes) at 0x260+56 (was 0x0002 = Finally).
		const ehFlagsOff = 0x260 + 56
		if binary.LittleEndian.Uint16(peBytes[ehFlagsOff:ehFlagsOff+2]) != 0x0002 {
			t.Fatalf("fixture EH flags offset changed: got 0x%04x", binary.LittleEndian.Uint16(peBytes[ehFlagsOff:ehFlagsOff+2]))
		}
		binary.LittleEndian.PutUint16(peBytes[ehFlagsOff:ehFlagsOff+2], 0x0004) // EHClauseFault
		if err := os.WriteFile(path, peBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := Lift(context.Background(), path, "all", Options{Function: "CheckedBranchAndFinally"})
		if err != nil {
			t.Fatal(err)
		}
		if !rep.OK || !strings.Contains(rep.Source, "catch") || !strings.Contains(rep.Source, "throw;") {
			t.Fatalf("expected fault EH clause to decompile to catch { ... throw; }, got ok=%v err=%+v src=%q", rep.OK, rep.Error, rep.Source)
		}
	})

	t.Run("eh_filter_clause_unsupported", func(t *testing.T) {
		path := buildCILTestAssembly(t)
		peBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		const ehFlagsOff = 0x260 + 56
		if binary.LittleEndian.Uint16(peBytes[ehFlagsOff:ehFlagsOff+2]) != 0x0002 {
			t.Fatalf("fixture EH flags offset changed: got 0x%04x", binary.LittleEndian.Uint16(peBytes[ehFlagsOff:ehFlagsOff+2]))
		}
		binary.LittleEndian.PutUint16(peBytes[ehFlagsOff:ehFlagsOff+2], 0x0001) // EHClauseFilter
		if err := os.WriteFile(path, peBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := Lift(context.Background(), path, "all", Options{Function: "CheckedBranchAndFinally"})
		if err != nil {
			t.Fatal(err)
		}
		if rep.OK || rep.Source != "" || rep.Disassembly == "" || rep.Error == nil ||
			rep.Error.Code != "cil-eh-unsupported" || !strings.Contains(rep.Error.Message, "IL_0016") {
			t.Fatalf("expected clean filter EH degradation at IL_0016, got ok=%v err=%+v src=%q", rep.OK, rep.Error, rep.Source)
		}
	})

	t.Run("eh_illegal_br_exiting_try", func(t *testing.T) {
		path := buildCILTestAssembly(t)
		peBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// Replace IL_000d `leave.s IL_0025` (0xde 0x16) with illegal `br.s IL_0025` (0x2b 0x16).
		const leaveOff = 0x260 + 12 + 0x0d
		if peBytes[leaveOff] != 0xde {
			t.Fatalf("fixture leave.s offset changed: got 0x%02x", peBytes[leaveOff])
		}
		peBytes[leaveOff] = 0x2b // br.s across try boundary!
		if err := os.WriteFile(path, peBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := Lift(context.Background(), path, "all", Options{Function: "CheckedBranchAndFinally"})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("eh_br_exit_try -> ok=%v err=%+v", rep.OK, rep.Error)
		if rep.OK || rep.Source != "" || rep.Disassembly == "" || rep.Error == nil ||
			rep.Error.Code != "cil-eh-unsupported" || !strings.Contains(rep.Error.Message, "IL_000d") {
			t.Fatalf("expected clean illegal EH transfer error at IL_000d, got ok=%v err=%+v", rep.OK, rep.Error)
		}
	})

	t.Run("eh_illegal_leave_exiting_finally", func(t *testing.T) {
		path := buildCILTestAssembly(t)
		peBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// Replace IL_0022 `endfinally` (0xdc) + IL_0023 `nop` (0x00) inside finally
		// with `leave.s IL_0025` (0xde 0x01) — wait: finally ends at 0x23, so patch IL_0021..0x22?
		// Better: patch IL_0016 (first bytes of finally) with `leave.s IL_0025` (0xde 0x0d: next=0x18, +0x0d=0x25).
		const finStart = 0x260 + 12 + 0x16
		if peBytes[finStart] != 0x7e {
			t.Fatalf("fixture finally offset changed: got 0x%02x", peBytes[finStart])
		}
		peBytes[finStart] = 0xde
		peBytes[finStart+1] = 0x0d
		peBytes[finStart+2] = 0x00
		peBytes[finStart+3] = 0x00
		peBytes[finStart+4] = 0x00
		if err := os.WriteFile(path, peBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := Lift(context.Background(), path, "all", Options{Function: "CheckedBranchAndFinally"})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("eh_leave_finally -> ok=%v err=%+v", rep.OK, rep.Error)
		if rep.OK || rep.Source != "" || rep.Disassembly == "" || rep.Error == nil ||
			rep.Error.Code != "cil-eh-unsupported" || !strings.Contains(rep.Error.Message, "IL_0016") {
			t.Fatalf("expected clean illegal leave-out-of-finally error at IL_0016, got ok=%v err=%+v", rep.OK, rep.Error)
		}
	})
}

func TestCILBudgetBoundaries(t *testing.T) {
	// 1. MaxNodes exact boundary (B passes, B-1 stops cleanly with IL + diagnostic).
	t.Run("max_nodes_boundary", func(t *testing.T) {
		il := append([]byte{0x02}, bytes.Repeat([]byte{0x25, 0x58}, 4)...)
		il = append(il, 0x2a) // 1 ldarg + 4 add = 5 SSA nodes!
		base := liftPatchedFixture(t, il, Options{})
		if !base.ok || base.nodes <= 1 {
			t.Fatalf("baseline failed: %+v", base)
		}
		pass := liftPatchedFixture(t, il, Options{Budgets: &CILBudgets{MaxNodes: base.nodes}})
		fail := liftPatchedFixture(t, il, Options{Budgets: &CILBudgets{MaxNodes: base.nodes - 1}})
		t.Logf("MaxNodes boundary=%d: at=%v(ok) below=%v(%s)", base.nodes, pass.ok, fail.ok, fail.errMsg)
		if !pass.ok || fail.ok || fail.errCode != "cil-budget-exceeded" || fail.source != "" || fail.disasm == "" {
			t.Fatalf("MaxNodes boundary mismatch: pass=%+v fail=%+v", pass, fail)
		}
	})

	// 2. MaxStackSlots exact boundary (peak stack=4: passes at 4, stops at 3).
	t.Run("max_stack_slots_boundary", func(t *testing.T) {
		// 1 + 2 + 3 + 4 -> pushes 4 values onto stack simultaneously before adding.
		il := []byte{0x17, 0x18, 0x19, 0x1a, 0x58, 0x58, 0x58, 0x2a}
		pass := liftPatchedFixture(t, il, Options{Budgets: &CILBudgets{MaxStackSlots: 4}})
		fail := liftPatchedFixture(t, il, Options{Budgets: &CILBudgets{MaxStackSlots: 3}})
		t.Logf("MaxStackSlots boundary=4: at=%v(ok) below=%v(%s)", pass.ok, fail.ok, fail.errMsg)
		if !pass.ok || fail.ok || fail.errCode != "cil-budget-exceeded" || fail.source != "" || fail.disasm == "" {
			t.Fatalf("MaxStackSlots boundary mismatch: pass=%+v fail=%+v", pass, fail)
		}
	})

	// 3. MaxExprDepth exact boundary on single-use expression (((a + b) + 1) + 2) (depth=4).
	t.Run("max_expr_depth_boundary", func(t *testing.T) {
		// ((a + b) + 1) + 2: depth 1 (root +2) -> 2 (+1) -> 3 (a+b) -> 4 (a, b)
		il := []byte{0x02, 0x03, 0x58, 0x17, 0x58, 0x18, 0x58, 0x2a}
		pass := liftPatchedFixture(t, il, Options{Mode: "source", Budgets: &CILBudgets{MaxExprDepth: 4}})
		fail := liftPatchedFixture(t, il, Options{Mode: "source", Budgets: &CILBudgets{MaxExprDepth: 3}})
		t.Logf("MaxExprDepth boundary=4: at=%v(ok) below=%v(%s)", pass.ok, fail.ok, fail.errMsg)
		if !pass.ok || fail.ok || fail.errCode != "cil-budget-exceeded" || fail.source != "" || fail.disasm == "" {
			t.Fatalf("MaxExprDepth boundary mismatch: pass=%+v fail=%+v", pass, fail)
		}
	})

	// 4. MaxOutputBytes exact boundary (passes at len(C#), stops cleanly at len(C#)-1).
	t.Run("max_output_bytes_boundary", func(t *testing.T) {
		il := []byte{0x02, 0x03, 0x30, 0x03, 0x17, 0x2b, 0x01, 0x18, 0x2a}
		base := liftPatchedFixture(t, il, Options{Mode: "source"})
		if !base.ok || len(base.source) == 0 {
			t.Fatalf("baseline source failed: %+v", base)
		}
		// Lift appends one trailing newline after renderCSharp(), so renderCSharp length is len(base.source)-1.
		exactBytes := len(base.source) - 1
		pass := liftPatchedFixture(t, il, Options{Mode: "source", Budgets: &CILBudgets{MaxOutputBytes: exactBytes}})
		fail := liftPatchedFixture(t, il, Options{Mode: "source", Budgets: &CILBudgets{MaxOutputBytes: exactBytes - 1}})
		t.Logf("MaxOutputBytes boundary=%d: at=%v(ok) below=%v(%s)", exactBytes, pass.ok, fail.ok, fail.errMsg)
		if !pass.ok || fail.ok || fail.errCode != "cil-budget-exceeded" || fail.source != "" || fail.disasm == "" {
			t.Fatalf("MaxOutputBytes boundary mismatch: pass=%+v fail=%+v", pass, fail)
		}
	})
}

func TestCILParallelCopyCycleEmission(t *testing.T) {
	lm := &liftedCILMethod{
		budgets: defaultCILBudgets,
		values: []*ssaValue{
			{id: 0, name: "p_b1_s0", op: valPhi, typ: typeInt32, replacedBy: -1},
			{id: 1, name: "p_b1_s1", op: valPhi, typ: typeInt32, replacedBy: -1},
		},
		materialized: []bool{true, true},
	}
	var sb strings.Builder
	copies := []csEdgeCopy{
		{dstID: 0, dstName: "p_b1_s0", dstType: "int", srcID: 1},
		{dstID: 1, dstName: "p_b1_s1", dstType: "int", srcID: 0},
	}
	if err := lm.emitParallelCopies(&sb, "    ", copies, 0x10); err != nil {
		t.Fatalf("emitParallelCopies failed: %v", err)
	}
	got := sb.String()
	t.Logf("parallel swap emission:\n%s", got)
	for _, want := range []string{"int __pc0 = p_b1_s1;", "int __pc1 = p_b1_s0;", "p_b1_s0 = __pc0;", "p_b1_s1 = __pc1;"} {
		if !strings.Contains(got, want) {
			t.Fatalf("parallel copy missing %q:\n%s", want, got)
		}
	}
}
