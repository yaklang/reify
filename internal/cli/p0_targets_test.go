package cli

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildTestBPFELF(machine elf.Machine, etype elf.Type, code []byte, name string) []byte {
	shstrtab := []byte("\x00.text\x00.symtab\x00.strtab\x00.shstrtab\x00")
	strtab := append([]byte{0}, []byte(name)...)
	strtab = append(strtab, 0)
	textVA, entry := uint64(0), uint64(0)
	if etype == elf.ET_DYN {
		textVA, entry = 0x1000, 0x1000
	}
	symtab := make([]byte, 48)
	binary.LittleEndian.PutUint32(symtab[24:], 1)
	symtab[28] = byte(elf.ST_INFO(elf.STB_GLOBAL, elf.STT_FUNC))
	binary.LittleEndian.PutUint16(symtab[30:], 1)
	binary.LittleEndian.PutUint64(symtab[32:], textVA)
	binary.LittleEndian.PutUint64(symtab[40:], uint64(len(code)))

	var buf bytes.Buffer
	buf.Write(make([]byte, 64))
	pad8 := func() {
		for buf.Len()%8 != 0 {
			buf.WriteByte(0)
		}
	}
	textOff := uint64(buf.Len())
	buf.Write(code)
	pad8()
	symOff := uint64(buf.Len())
	buf.Write(symtab)
	pad8()
	strOff := uint64(buf.Len())
	buf.Write(strtab)
	pad8()
	shstrOff := uint64(buf.Len())
	buf.Write(shstrtab)
	pad8()
	shOff := uint64(buf.Len())

	writeShdr := func(nm uint32, typ elf.SectionType, flg elf.SectionFlag, addr, off, sz uint64, link, info uint32, ent uint64) {
		var h [64]byte
		binary.LittleEndian.PutUint32(h[0:], nm)
		binary.LittleEndian.PutUint32(h[4:], uint32(typ))
		binary.LittleEndian.PutUint64(h[8:], uint64(flg))
		binary.LittleEndian.PutUint64(h[16:], addr)
		binary.LittleEndian.PutUint64(h[24:], off)
		binary.LittleEndian.PutUint64(h[32:], sz)
		binary.LittleEndian.PutUint32(h[40:], link)
		binary.LittleEndian.PutUint32(h[44:], info)
		binary.LittleEndian.PutUint64(h[48:], 8)
		binary.LittleEndian.PutUint64(h[56:], ent)
		buf.Write(h[:])
	}
	writeShdr(0, elf.SHT_NULL, 0, 0, 0, 0, 0, 0, 0)
	writeShdr(1, elf.SHT_PROGBITS, elf.SHF_ALLOC|elf.SHF_EXECINSTR, textVA, textOff, uint64(len(code)), 0, 0, 0)
	writeShdr(7, elf.SHT_SYMTAB, 0, 0, symOff, uint64(len(symtab)), 3, 1, 24)
	writeShdr(15, elf.SHT_STRTAB, 0, 0, strOff, uint64(len(strtab)), 0, 0, 0)
	writeShdr(23, elf.SHT_STRTAB, 0, 0, shstrOff, uint64(len(shstrtab)), 0, 0, 0)

	out := buf.Bytes()
	copy(out[0:4], []byte{0x7f, 'E', 'L', 'F'})
	out[4] = byte(elf.ELFCLASS64)
	out[5] = byte(elf.ELFDATA2LSB)
	out[6] = byte(elf.EV_CURRENT)
	binary.LittleEndian.PutUint16(out[16:], uint16(etype))
	binary.LittleEndian.PutUint16(out[18:], uint16(machine))
	binary.LittleEndian.PutUint32(out[20:], 1)
	binary.LittleEndian.PutUint64(out[24:], entry)
	binary.LittleEndian.PutUint64(out[40:], shOff)
	binary.LittleEndian.PutUint16(out[52:], 64)
	binary.LittleEndian.PutUint16(out[58:], 64)
	binary.LittleEndian.PutUint16(out[60:], 5)
	binary.LittleEndian.PutUint16(out[62:], 4)
	return out
}

func buildTestTinyWasm() []byte {
	// Module exporting add1(i32) -> i32: local.get 0; i32.const 1; i32.add; end
	var m bytes.Buffer
	m.Write([]byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00})
	// Type section: 1 type (i32)->(i32)
	m.Write([]byte{1, 6, 1, 0x60, 1, 0x7f, 1, 0x7f})
	// Function section: 1 func of type 0
	m.Write([]byte{3, 2, 1, 0})
	// Export section: "add1" -> func 0
	m.Write([]byte{7, 8, 1, 4, 'a', 'd', 'd', '1', 0x00, 0})
	// Code section: 1 body (len 7): 0 locals, local.get 0, i32.const 1, i32.add, end
	m.Write([]byte{10, 9, 1, 7, 0, 0x20, 0x00, 0x41, 0x01, 0x6a, 0x0b})
	return m.Bytes()
}

func TestP0TargetsEBPFSBPFAndWasmCLIMCPParity(t *testing.T) {
	dir := t.TempDir()

	// 1. eBPF (EM_BPF=247, ET_REL): mov64 r0, r1; add64 r0, 7; exit
	ebpfCode := []byte{
		0xbf, 0x10, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x07, 0x00, 0x00, 0x00, 0x07, 0x00, 0x00, 0x00,
		0x95, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	ebpfPath := filepath.Join(dir, "ebpf.o")
	if err := os.WriteFile(ebpfPath, buildTestBPFELF(elf.Machine(247), elf.ET_REL, ebpfCode, "ebpf_prog"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. sBPF (EM_SBPF=263, ET_DYN): mov64 r0, r1; add64 r0, 9; exit
	sbpfCode := []byte{
		0xbf, 0x10, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x07, 0x00, 0x00, 0x00, 0x09, 0x00, 0x00, 0x00,
		0x95, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	sbpfPath := filepath.Join(dir, "sbpf.so")
	if err := os.WriteFile(sbpfPath, buildTestBPFELF(elf.Machine(263), elf.ET_DYN, sbpfCode, "entrypoint"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. WebAssembly Core (.wasm)
	wasmPath := filepath.Join(dir, "tiny.wasm")
	if err := os.WriteFile(wasmPath, buildTestTinyWasm(), 0o600); err != nil {
		t.Fatal(err)
	}

	// 4. Malformed .wasm for L0 diagnostic check
	badWasmPath := filepath.Join(dir, "bad.wasm")
	if err := os.WriteFile(badWasmPath, []byte{0x00, 'a', 's', 'm', 0x09, 0x00, 0x00, 0x00}, 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		path     string
		wantFmt  string
		wantArch string
		funcName string
		wantSrc  string
	}{
		{"ebpf", ebpfPath, "elf", "bpf", "ebpf_prog", "reify_ebpf_prog"},
		{"sbpf", sbpfPath, "elf", "sbpf", "entrypoint", "reify_entrypoint"},
		{"wasm", wasmPath, "wasm", "wasm", "add1", "reify_add1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// CLI detect
			var out, errBuf bytes.Buffer
			if code := Run(context.Background(), []string{"detect", tc.path, "--no-cache", "--deterministic", "--json"}, Env{Stdout: &out, Stderr: &errBuf}); code != ExitOK {
				t.Fatalf("cli detect exit=%d stderr=%s stdout=%s", code, errBuf.String(), out.String())
			}
			var cliDet map[string]any
			if err := json.Unmarshal(out.Bytes(), &cliDet); err != nil {
				t.Fatalf("cli detect json: %v", err)
			}
			// MCP detect
			isErr, mcpDet := callMCPToolForTest(t, "reify_detect", map[string]any{
				"path": tc.path, "no_cache": true, "deterministic": true,
			})
			if isErr || mcpDet["ok"] != true {
				t.Fatalf("mcp detect failed: %+v", mcpDet)
			}
			for _, pair := range []struct {
				who string
				rep map[string]any
			}{{"cli", cliDet}, {"mcp", mcpDet}} {
				if pair.rep["format"] != tc.wantFmt || pair.rep["arch"] != tc.wantArch {
					t.Fatalf("%s format/arch=%v/%v, want %s/%s", pair.who, pair.rep["format"], pair.rep["arch"], tc.wantFmt, tc.wantArch)
				}
			}

			// CLI source vs MCP source
			var sOut, sErr bytes.Buffer
			if code := Run(context.Background(), []string{"source", tc.path, "--func", tc.funcName, "--no-cache", "--deterministic", "--json"}, Env{Stdout: &sOut, Stderr: &sErr}); code != ExitOK {
				t.Fatalf("cli source exit=%d stderr=%s stdout=%s", code, sErr.String(), sOut.String())
			}
			var cliSrc map[string]any
			if err := json.Unmarshal(sOut.Bytes(), &cliSrc); err != nil {
				t.Fatalf("cli source json: %v", err)
			}
			isErr, mcpSrc := callMCPToolForTest(t, "reify_source", map[string]any{
				"path": tc.path, "function": tc.funcName, "no_cache": true, "deterministic": true,
			})
			if isErr || mcpSrc["ok"] != true {
				t.Fatalf("mcp source failed: %+v", mcpSrc)
			}
			if !strings.Contains(cliSrc["source"].(string), tc.wantSrc) || !strings.Contains(mcpSrc["source"].(string), tc.wantSrc) {
				t.Fatalf("source missing %q:\nCLI:\n%v\nMCP:\n%v", tc.wantSrc, cliSrc["source"], mcpSrc["source"])
			}
		})
	}

	// Verify malformed .wasm returns structured error without crashing.
	isErr, badRep := callMCPToolForTest(t, "reify_detect", map[string]any{
		"path": badWasmPath, "no_cache": true, "deterministic": true,
	})
	if !isErr || badRep["ok"] != false {
		t.Fatalf("expected malformed wasm to fail cleanly, got isErr=%v rep=%+v", isErr, badRep)
	}
}
