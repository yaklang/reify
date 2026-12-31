package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildTestELF32(machine elf.Machine, bigEndian bool, textFlags elf.SectionFlag, code []byte, baseVA uint32, name string) []byte {
	var bo binary.ByteOrder = binary.LittleEndian
	dataEnc := byte(elf.ELFDATA2LSB)
	if bigEndian {
		bo = binary.BigEndian
		dataEnc = byte(elf.ELFDATA2MSB)
	}
	shstrtab := []byte("\x00.text\x00.symtab\x00.strtab\x00.shstrtab\x00")
	strtab := append([]byte{0}, []byte(name)...)
	strtab = append(strtab, 0)

	symtab := make([]byte, 32)
	bo.PutUint32(symtab[16+0:], 1)
	bo.PutUint32(symtab[16+4:], baseVA)
	bo.PutUint32(symtab[16+8:], uint32(len(code)))
	symtab[16+12] = byte(elf.ST_INFO(elf.STB_GLOBAL, elf.STT_FUNC))
	bo.PutUint16(symtab[16+14:], 1)

	var buf bytes.Buffer
	buf.Write(make([]byte, 52))
	pad4 := func() {
		for buf.Len()%4 != 0 {
			buf.WriteByte(0)
		}
	}
	textOff := uint32(buf.Len())
	buf.Write(code)
	pad4()
	symOff := uint32(buf.Len())
	buf.Write(symtab)
	pad4()
	strOff := uint32(buf.Len())
	buf.Write(strtab)
	pad4()
	shstrOff := uint32(buf.Len())
	buf.Write(shstrtab)
	pad4()
	shOff := uint32(buf.Len())

	writeShdr := func(nm uint32, typ elf.SectionType, flg elf.SectionFlag, addr, off, sz, link, info, ent uint32) {
		var h [40]byte
		bo.PutUint32(h[0:], nm)
		bo.PutUint32(h[4:], uint32(typ))
		bo.PutUint32(h[8:], uint32(flg))
		bo.PutUint32(h[12:], addr)
		bo.PutUint32(h[16:], off)
		bo.PutUint32(h[20:], sz)
		bo.PutUint32(h[24:], link)
		bo.PutUint32(h[28:], info)
		bo.PutUint32(h[32:], 4)
		bo.PutUint32(h[36:], ent)
		buf.Write(h[:])
	}
	writeShdr(0, elf.SHT_NULL, 0, 0, 0, 0, 0, 0, 0)
	writeShdr(1, elf.SHT_PROGBITS, elf.SHF_ALLOC|elf.SHF_EXECINSTR|textFlags, baseVA, textOff, uint32(len(code)), 0, 0, 0)
	writeShdr(7, elf.SHT_SYMTAB, 0, 0, symOff, uint32(len(symtab)), 3, 1, 16)
	writeShdr(15, elf.SHT_STRTAB, 0, 0, strOff, uint32(len(strtab)), 0, 0, 0)
	writeShdr(23, elf.SHT_STRTAB, 0, 0, shstrOff, uint32(len(shstrtab)), 0, 0, 0)

	out := buf.Bytes()
	copy(out[0:4], []byte{0x7f, 'E', 'L', 'F'})
	out[4] = byte(elf.ELFCLASS32)
	out[5] = dataEnc
	out[6] = byte(elf.EV_CURRENT)
	bo.PutUint16(out[16:], uint16(elf.ET_EXEC))
	bo.PutUint16(out[18:], uint16(machine))
	bo.PutUint32(out[20:], 1)
	bo.PutUint32(out[24:], baseVA)
	bo.PutUint32(out[32:], shOff)
	bo.PutUint16(out[40:], 52)
	bo.PutUint16(out[46:], 40)
	bo.PutUint16(out[48:], 5)
	bo.PutUint16(out[50:], 4)
	return out
}

func makeTestIHex(base uint32, data []byte) string {
	var sb strings.Builder
	if hi := uint16(base >> 16); hi != 0 {
		rec := []byte{0x02, 0x00, 0x00, 0x04, byte(hi >> 8), byte(hi)}
		var sum byte
		for _, b := range rec {
			sum += b
		}
		fmt.Fprintf(&sb, ":%02X%02X%02X%02X%02X%02X%02X\n", rec[0], rec[1], rec[2], rec[3], rec[4], rec[5], byte(-sum))
	}
	off := uint16(base & 0xffff)
	var sum byte
	sum += byte(len(data)) + byte(off>>8) + byte(off)
	fmt.Fprintf(&sb, ":%02X%04X00", len(data), off)
	for _, b := range data {
		sum += b
		fmt.Fprintf(&sb, "%02X", b)
	}
	fmt.Fprintf(&sb, "%02X\n:00000001FF\n", byte(-sum))
	return sb.String()
}

func TestP1P2EmbeddedAndDSPCLIMCPParity(t *testing.T) {
	dir := t.TempDir()

	// P1: Xtensa raw firmware (`entry a1, 32; add.n a2, a2, a3; retw.n`)
	xtensaPath := filepath.Join(dir, "esp32.bin")
	if err := os.WriteFile(xtensaPath, []byte{0x36, 0x41, 0x00, 0x3a, 0x22, 0x1d, 0xf0}, 0o600); err != nil {
		t.Fatal(err)
	}

	// P1: TriCore Intel HEX (`mov d2, d4; add d2, d5; ret`)
	tcPath := filepath.Join(dir, "tc16.hex")
	if err := os.WriteFile(tcPath, []byte(makeTestIHex(0x80000000, []byte{0x02, 0x42, 0x42, 0x52, 0x00, 0x90})), 0o600); err != nil {
		t.Fatal(err)
	}

	// P1: sw_64 ELF64 (`addl r16, r17, r0; ret r31, (r26)`)
	var swBuf bytes.Buffer
	_ = binary.Write(&swBuf, binary.LittleEndian, uint32((0x10<<26)|(16<<21)|(17<<16)|(0x08<<5)|0))
	_ = binary.Write(&swBuf, binary.LittleEndian, uint32((0x02<<26)|(31<<21)|(26<<16)))
	swPath := filepath.Join(dir, "sw64.elf")
	if err := os.WriteFile(swPath, buildTestBPFELF(elf.Machine(0x9916), elf.ET_DYN, swBuf.Bytes(), "sw_add"), 0o600); err != nil {
		t.Fatal(err)
	}

	// P1: C-SKY V2 ELF32 (`addu16 r0, r1; rts16`)
	var cskyBuf bytes.Buffer
	_ = binary.Write(&cskyBuf, binary.LittleEndian, uint16(0x6004))
	_ = binary.Write(&cskyBuf, binary.LittleEndian, uint16(0x783c))
	cskyPath := filepath.Join(dir, "csky.elf")
	if err := os.WriteFile(cskyPath, buildTestELF32(elf.Machine(252), false, 0, cskyBuf.Bytes(), 0x10000, "csky_add"), 0o600); err != nil {
		t.Fatal(err)
	}

	// P2: V850/RH850 Intel HEX (`mov r6, r10; add r7, r10; jmp [r31]`)
	var v850Buf bytes.Buffer
	for _, h := range []uint16{0x5006, 0x51c7, 0x007f} {
		_ = binary.Write(&v850Buf, binary.LittleEndian, h)
	}
	v850Path := filepath.Join(dir, "rh850.hex")
	if err := os.WriteFile(v850Path, []byte(makeTestIHex(0x1000, v850Buf.Bytes())), 0o600); err != nil {
		t.Fatal(err)
	}

	// P2: ARCv2 Intel HEX (`add_s r0, r0, r1; j_s [blink]`)
	var arcBuf bytes.Buffer
	for _, h := range []uint16{0x6020, 0x7ee0} {
		_ = binary.Write(&arcBuf, binary.LittleEndian, h)
	}
	arcPath := filepath.Join(dir, "arcv2.hex")
	if err := os.WriteFile(arcPath, []byte(makeTestIHex(0x2000, arcBuf.Bytes())), 0o600); err != nil {
		t.Fatal(err)
	}

	// P2: PowerPC VLE ELF32 (`SHF_PPC_VLE = 0x10000000`: `se_add r3, r4; se_blr`)
	var vleBuf bytes.Buffer
	_ = binary.Write(&vleBuf, binary.BigEndian, uint16(0x0443))
	_ = binary.Write(&vleBuf, binary.BigEndian, uint16(0x0004))
	vlePath := filepath.Join(dir, "ppc_vle.elf")
	if err := os.WriteFile(vlePath, buildTestELF32(elf.EM_PPC, true, elf.SectionFlag(0x10000000), vleBuf.Bytes(), 0x4000, "vle_add"), 0o600); err != nil {
		t.Fatal(err)
	}

	// P2: Hexagon VLIW ELF32 (`{ r0 = r1; r1 = r0 }; { r0 = sub(r0, r1); jumpr r31 }`)
	withPP := func(w, pp uint32) uint32 { return (w &^ (3 << 14)) | ((pp & 3) << 14) }
	var hexBuf bytes.Buffer
	for _, w := range []uint32{
		withPP((0x7<<28)|(1<<16)|0, 1),
		withPP((0x7<<28)|(0<<16)|1, 3),
		withPP((0xf<<28)|(0x3<<24)|(0x1<<21)|(0<<16)|(1<<8)|0, 1),
		withPP((0x5<<28)|(0x2<<24)|(31<<16), 3),
	} {
		_ = binary.Write(&hexBuf, binary.LittleEndian, w)
	}
	hexPath := filepath.Join(dir, "hexagon.elf")
	if err := os.WriteFile(hexPath, buildTestELF32(elf.Machine(164), false, 0, hexBuf.Bytes(), 0x8000, "hex_swap"), 0o600); err != nil {
		t.Fatal(err)
	}

	// P2: TMS320C6x VLIW ELF32 (`MV B4, A4 || MV A4, B4; SUB A4, B4, A4; B B3`)
	c6xL := func(side, xbit, dst, src2, src1 int, op7 uint32, p bool) uint32 {
		w := (uint32(dst&31) << 23) | (uint32(src2&31) << 18) | (uint32(src1&31) << 13) | (uint32(xbit&1) << 12) | ((op7 & 0x7f) << 5) | (0x6 << 2) | (uint32(side&1) << 1)
		if p {
			w |= 1
		}
		return w
	}
	var c6xBuf bytes.Buffer
	for _, w := range []uint32{
		c6xL(0, 1, 4, 4, 0, 0x02, true),
		c6xL(1, 1, 4, 4, 0, 0x02, false),
		c6xL(0, 1, 4, 4, 4, 0x07, false),
		(3 << 18) | (0x0d8 << 2) | (1 << 1),
	} {
		_ = binary.Write(&c6xBuf, binary.LittleEndian, w)
	}
	c6xPath := filepath.Join(dir, "c6x.elf")
	if err := os.WriteFile(c6xPath, buildTestELF32(elf.Machine(140), false, 0, c6xBuf.Bytes(), 0x9000, "c6x_swap"), 0o600); err != nil {
		t.Fatal(err)
	}

	type targetCase struct {
		name      string
		path      string
		extraCLI  []string
		extraMCP  map[string]any
		wantArch  string
		funcName  string
		wantAsm   string
		wantSrcIn string
	}
	cases := []targetCase{
		{
			name: "xtensa", path: xtensaPath,
			extraCLI: []string{"--loader", "raw", "--arch", "esp32", "--base-addr", "0x40000000"},
			extraMCP: map[string]any{"loader": "raw", "arch": "esp32", "base_addr": "0x40000000"},
			wantArch: "xtensa", funcName: "0x40000000", wantAsm: "entry a1, 32", wantSrcIn: "(p0) + p1",
		},
		{
			name: "tricore", path: tcPath,
			extraCLI: []string{"--arch", "tc16"},
			extraMCP: map[string]any{"arch": "tc16"},
			wantArch: "tricore", funcName: "0x80000000", wantAsm: "mov d2, d4", wantSrcIn: "(p0) + p1",
		},
		{
			name: "sw_64", path: swPath,
			wantArch: "sw_64", funcName: "sw_add", wantAsm: "addl r16, r17, r0", wantSrcIn: "reify_sw_add",
		},
		{
			name: "csky", path: cskyPath,
			wantArch: "csky", funcName: "csky_add", wantAsm: "addu16 r0, r1", wantSrcIn: "reify_csky_add",
		},
		{
			name: "v850", path: v850Path,
			extraCLI: []string{"--arch", "rh850"},
			extraMCP: map[string]any{"arch": "rh850"},
			wantArch: "v850", funcName: "0x1000", wantAsm: "jmp [r31]", wantSrcIn: "(p0) + p1",
		},
		{
			name: "arc", path: arcPath,
			extraCLI: []string{"--arch", "arcv2"},
			extraMCP: map[string]any{"arch": "arcv2"},
			wantArch: "arc", funcName: "0x2000", wantAsm: "j_s [blink]", wantSrcIn: "(p0) + p1",
		},
		{
			name: "ppc_vle", path: vlePath,
			wantArch: "ppc", funcName: "vle_add", wantAsm: "se_add r3, r4", wantSrcIn: "reify_vle_add",
		},
		{
			name: "hexagon", path: hexPath,
			wantArch: "hexagon", funcName: "hex_swap", wantAsm: "{ r0 = r1; r1 = r0 }", wantSrcIn: "reify_hex_swap",
		},
		{
			name: "tms320c6x", path: c6xPath,
			wantArch: "tms320c6x", funcName: "c6x_swap", wantAsm: "MV B4, A4 || MV A4, B4", wantSrcIn: "reify_c6x_swap",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 1. CLI detect vs MCP detect
			detArgs := append([]string{"detect", tc.path, "--no-cache", "--deterministic", "--json"}, tc.extraCLI...)
			var dOut1, dOut2, dErr bytes.Buffer
			if code := Run(context.Background(), detArgs, Env{Stdout: &dOut1, Stderr: &dErr}); code != ExitOK {
				t.Fatalf("cli detect failed rc=%d stderr=%s stdout=%s", code, dErr.String(), dOut1.String())
			}
			// Dual-run SHA-256 determinism check
			if code := Run(context.Background(), detArgs, Env{Stdout: &dOut2, Stderr: &dErr}); code != ExitOK {
				t.Fatalf("cli detect run2 failed rc=%d", code)
			}
			if sha256.Sum256(dOut1.Bytes()) != sha256.Sum256(dOut2.Bytes()) {
				t.Fatalf("cli detect non-deterministic for %s", tc.name)
			}
			var cliDet map[string]any
			if err := json.Unmarshal(dOut1.Bytes(), &cliDet); err != nil {
				t.Fatalf("cli detect json: %v", err)
			}
			mcpDetArgs := map[string]any{"path": tc.path, "no_cache": true, "deterministic": true}
			for k, v := range tc.extraMCP {
				mcpDetArgs[k] = v
			}
			isErr, mcpDet := callMCPToolForTest(t, "reify_detect", mcpDetArgs)
			if isErr || mcpDet["ok"] != true {
				t.Fatalf("mcp detect failed: %+v", mcpDet)
			}
			if cliDet["arch"] != tc.wantArch || mcpDet["arch"] != tc.wantArch {
				t.Fatalf("arch cli=%v mcp=%v, want %s", cliDet["arch"], mcpDet["arch"], tc.wantArch)
			}

			// 2. CLI disasm vs MCP disasm
			disArgs := append([]string{"disasm", tc.path, "--func", tc.funcName, "--no-cache", "--deterministic", "--json"}, tc.extraCLI...)
			var aOut, aErr bytes.Buffer
			if code := Run(context.Background(), disArgs, Env{Stdout: &aOut, Stderr: &aErr}); code != ExitOK {
				t.Fatalf("cli disasm failed rc=%d stderr=%s stdout=%s", code, aErr.String(), aOut.String())
			}
			var cliDis map[string]any
			if err := json.Unmarshal(aOut.Bytes(), &cliDis); err != nil {
				t.Fatalf("cli disasm json: %v", err)
			}
			mcpDisArgs := map[string]any{"path": tc.path, "function": tc.funcName, "no_cache": true, "deterministic": true}
			for k, v := range tc.extraMCP {
				mcpDisArgs[k] = v
			}
			isErr, mcpDis := callMCPToolForTest(t, "reify_disasm", mcpDisArgs)
			if isErr || mcpDis["ok"] != true {
				t.Fatalf("mcp disasm failed: %+v", mcpDis)
			}
			if !strings.Contains(fmt.Sprint(cliDis["disassembly"]), tc.wantAsm) || !strings.Contains(fmt.Sprint(mcpDis["disassembly"]), tc.wantAsm) {
				t.Fatalf("disasm missing %q:\nCLI:\n%v\nMCP:\n%v", tc.wantAsm, cliDis["disassembly"], mcpDis["disassembly"])
			}

			// 3. CLI source vs MCP source
			srcArgs := append([]string{"source", tc.path, "--func", tc.funcName, "--no-cache", "--deterministic", "--json"}, tc.extraCLI...)
			var sOut, sErr bytes.Buffer
			if code := Run(context.Background(), srcArgs, Env{Stdout: &sOut, Stderr: &sErr}); code != ExitOK {
				t.Fatalf("cli source failed rc=%d stderr=%s stdout=%s", code, sErr.String(), sOut.String())
			}
			var cliSrc map[string]any
			if err := json.Unmarshal(sOut.Bytes(), &cliSrc); err != nil {
				t.Fatalf("cli source json: %v", err)
			}
			mcpSrcArgs := map[string]any{"path": tc.path, "function": tc.funcName, "no_cache": true, "deterministic": true}
			for k, v := range tc.extraMCP {
				mcpSrcArgs[k] = v
			}
			isErr, mcpSrc := callMCPToolForTest(t, "reify_source", mcpSrcArgs)
			if isErr || mcpSrc["ok"] != true {
				t.Fatalf("mcp source failed: %+v", mcpSrc)
			}
			if !strings.Contains(fmt.Sprint(cliSrc["source"]), tc.wantSrcIn) || !strings.Contains(fmt.Sprint(mcpSrc["source"]), tc.wantSrcIn) {
				t.Fatalf("source missing %q:\nCLI:\n%v\nMCP:\n%v", tc.wantSrcIn, cliSrc["source"], mcpSrc["source"])
			}
		})
	}
}
