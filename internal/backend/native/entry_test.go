package native

import (
	"bytes"
	"testing"

	"github.com/yaklang/reify/schema"
	"github.com/yaklang/yaklang/common/yak/reify/core"
)

func TestPECRTEntryHelpers(t *testing.T) {
	// Cygwin / MSYS2 CRT import detection.
	for _, want := range []string{"_dll_crt0", "dll_crt0", "cygwin_crt0", "_cygwin_crt0", "msys_crt0"} {
		if !isCygwinMSYSCRTImport(want) {
			t.Fatalf("isCygwinMSYSCRTImport(%q) = false, want true", want)
		}
	}
	if isCygwinMSYSCRTImport("printf") {
		t.Fatal("isCygwinMSYSCRTImport(printf) = true, want false")
	}

	// MinGW64 mainCRTStartup wrapper call (`call __tmainCRTStartup; add rsp, 0x28; ret`).
	mingwStub := []schema.Instruction{
		{Address: 0x1400013f0, Text: "sub rsp, 0x28"},
		{Address: 0x1400013f4, Text: "mov rax, qword ptr [rip+0x3552c5]"},
		{Address: 0x1400013fb, Text: "mov dword ptr [rax], 0x0"},
		{Address: 0x140001401, Text: "call sub_0x140001180", TargetAddress: 0x140001180},
		{Address: 0x140001408, Text: "add rsp, 0x28"},
		{Address: 0x14000140c, Text: "ret"},
	}
	if got := findPECRTWrapperCall(nil, mingwStub); got != 0x140001180 {
		t.Fatalf("findPECRTWrapperCall = 0x%x, want 0x140001180", got)
	}

	// Static MSVC CRT getter (`lea rax, [rip+disp32]; ret`).
	secBytes := []byte{
		0x48, 0x8d, 0x05, 0x75, 0x00, 0x06, 0x00, 0xc3, // lea rax, [rip+0x60075]; ret
		0x90, 0x90, 0x90, 0x90, 0x90, 0x90, 0x90, 0x90,
	}
	br, err := core.NewByteReader("mem", bytes.NewReader(secBytes), int64(len(secBytes)))
	if err != nil {
		t.Fatalf("NewByteReader: %v", err)
	}
	art := &core.Artifact{
		Target: core.Target{Architecture: core.ArchAMD64, Bits: 64},
		Reader: br,
		Image: &core.Image{
			Sections: []core.Section{{
				Name: ".text", VirtualAddress: 0x1400706cc, FileOffset: 0,
				FileSize: uint64(len(secBytes)), MemorySize: uint64(len(secBytes)),
				Flags: 0x60000020,
			}},
		},
	}
	if !isStaticCRTPtrGetter(art, 0x1400706cc) {
		t.Fatal("isStaticCRTPtrGetter(lea rax, [rip+...]; ret) = false, want true")
	}
	if isStaticCRTPtrGetter(art, 0x1400706d4) {
		t.Fatal("isStaticCRTPtrGetter(nop sled) = true, want false")
	}

	// MinGW 3-argument (argc, argv, envp) setup + mainret save.
	mingwCall := []schema.Instruction{
		{Address: 0x1400012d0, Text: "mov r8, qword ptr [rip+0x385d41]"},
		{Address: 0x1400012d7, Text: "mov ecx, dword ptr [rip+0x385d4b]"},
		{Address: 0x1400012dd, Text: "mov rax, qword ptr [rax]"},
		{Address: 0x1400012e0, Text: "mov qword ptr [rax], r8"},
		{Address: 0x1400012e3, Text: "mov rdx, qword ptr [rip+0x385d36]"},
		{Address: 0x1400012ea, Text: "call sub_0x140284010", TargetAddress: 0x140284010},
		{Address: 0x1400012ef, Text: "mov ecx, dword ptr [rip+0x385d17]"},
		{Address: 0x1400012f5, Text: "mov dword ptr [rip+0x385d15], eax"},
	}
	if !hasMinGWMainArgSetup(mingwCall, 0, 5) {
		t.Fatal("hasMinGWMainArgSetup = false, want true")
	}
	if !savesEAXAfterCall(mingwCall, 5) {
		t.Fatal("savesEAXAfterCall = false, want true")
	}

	// WinMain 4-argument setup (`xor edx, edx` + rcx + r9d).
	winMainCall := []schema.Instruction{
		{Address: 0x496b51, Text: "mov r9d, 0xa"},
		{Address: 0x496b57, Text: "xor edx, edx"},
		{Address: 0x496b59, Text: "mov rcx, rdi"},
		{Address: 0x496b5c, Text: "call sub_0x4570d4", TargetAddress: 0x4570d4},
		{Address: 0x496b61, Text: "mov edi, eax"},
	}
	if !hasWinMainArgSetup(winMainCall, 0, 3) {
		t.Fatal("hasWinMainArgSetup = false, want true")
	}
	if !savesEAXAfterCall(winMainCall, 3) {
		t.Fatal("savesEAXAfterCall(WinMain) = false, want true")
	}

	// Reject constant error exits (`mov ecx, 0x1; call exit`).
	errExit := []schema.Instruction{
		{Address: 0x140001567, Text: "call sub_0x140002f00"},
		{Address: 0x14000156c, Text: "mov ecx, 0x1"},
		{Address: 0x140001571, Text: "call sub_0x14000fa48"},
	}
	if !isConstantErrorExit(errExit, 0, 2) {
		t.Fatal("isConstantErrorExit = false, want true")
	}

	// Native NT subsystem /GS startup stub (`call cookie; mov rcx, rbx; call body; int3`).
	ntStub := []schema.Instruction{
		{Address: 0x140005a40, Text: "push rbx"},
		{Address: 0x140005a42, Text: "sub rsp, 0x20"},
		{Address: 0x140005a46, Text: "mov rbx, rcx"},
		{Address: 0x140005a49, Text: "call sub_0x140001eb4", TargetAddress: 0x140001eb4},
		{Address: 0x140005a4e, Text: "mov rcx, rbx"},
		{Address: 0x140005a51, Text: "call sub_0x140005a60", TargetAddress: 0x140005a60},
		{Address: 0x140005a56, Text: "int3"},
	}
	if got := findNativeNTStartupBody(nil, ntStub); got != 0x140005a60 {
		t.Fatalf("findNativeNTStartupBody = 0x%x, want 0x140005a60", got)
	}
}
