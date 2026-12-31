package cli

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yaklang/reify/internal/mcp"
)

func testIhexRecord(addr uint16, recType byte, data []byte) string {
	buf := make([]byte, 0, len(data)+5)
	buf = append(buf, byte(len(data)), byte(addr>>8), byte(addr), recType)
	buf = append(buf, data...)
	var sum byte
	for _, b := range buf {
		sum += b
	}
	buf = append(buf, byte(-sum))
	var sb strings.Builder
	sb.WriteByte(':')
	for _, b := range buf {
		fmt.Fprintf(&sb, "%02X", b)
	}
	return sb.String()
}

func testBuildIntelHEX(base uint32, data []byte, entry uint32) string {
	var lines []string
	upper := uint16(base >> 16)
	lines = append(lines, testIhexRecord(0, 0x04, []byte{byte(upper >> 8), byte(upper)}))
	for off := 0; off < len(data); off += 16 {
		end := off + 16
		if end > len(data) {
			end = len(data)
		}
		lines = append(lines, testIhexRecord(uint16((base+uint32(off))&0xffff), 0x00, data[off:end]))
	}
	lines = append(lines, testIhexRecord(0, 0x05, []byte{byte(entry >> 24), byte(entry >> 16), byte(entry >> 8), byte(entry)}))
	lines = append(lines, testIhexRecord(0, 0x01, nil))
	return strings.Join(lines, "\n") + "\n"
}

func testSrecLine(recType byte, addr uint32, addrBytes int, data []byte) string {
	count := byte(addrBytes + len(data) + 1)
	buf := make([]byte, 0, 1+addrBytes+len(data)+1)
	buf = append(buf, count)
	for i := addrBytes - 1; i >= 0; i-- {
		buf = append(buf, byte(addr>>(8*i)))
	}
	buf = append(buf, data...)
	var sum byte
	for _, b := range buf {
		sum += b
	}
	buf = append(buf, ^sum)
	var sb strings.Builder
	sb.WriteByte('S')
	sb.WriteByte(recType)
	for _, b := range buf {
		fmt.Fprintf(&sb, "%02X", b)
	}
	return sb.String()
}

func testBuildSREC(base uint32, data []byte, entry uint32) string {
	var lines []string
	lines = append(lines, testSrecLine('0', 0, 2, []byte("FW")))
	cnt := uint32(0)
	for off := 0; off < len(data); off += 16 {
		end := off + 16
		if end > len(data) {
			end = len(data)
		}
		lines = append(lines, testSrecLine('3', base+uint32(off), 4, data[off:end]))
		cnt++
	}
	lines = append(lines, testSrecLine('5', cnt, 2, nil))
	lines = append(lines, testSrecLine('7', entry, 4, nil))
	return strings.Join(lines, "\n") + "\n"
}

func testCortexMFirmware(flashBase uint32) []byte {
	img := make([]byte, 0x54)
	binary.LittleEndian.PutUint32(img[0:4], 0x20004000)
	binary.LittleEndian.PutUint32(img[4:8], (flashBase+0x40)|1)
	binary.LittleEndian.PutUint32(img[8:12], (flashBase+0x48)|1)
	binary.LittleEndian.PutUint32(img[12:16], (flashBase+0x4C)|1)
	binary.LittleEndian.PutUint32(img[60:64], (flashBase+0x50)|1)
	// Reset_Handler: movs r0, #42; adds r0, #1; bx lr; nop
	binary.LittleEndian.PutUint16(img[0x40:], 0x202A)
	binary.LittleEndian.PutUint16(img[0x42:], 0x3001)
	binary.LittleEndian.PutUint16(img[0x44:], 0x4770)
	binary.LittleEndian.PutUint16(img[0x46:], 0xBF00)
	// NMI_Handler
	binary.LittleEndian.PutUint16(img[0x48:], 0x2001)
	binary.LittleEndian.PutUint16(img[0x4A:], 0x4770)
	// HardFault_Handler
	binary.LittleEndian.PutUint16(img[0x4C:], 0x2002)
	binary.LittleEndian.PutUint16(img[0x4E:], 0x4770)
	// SysTick_Handler
	binary.LittleEndian.PutUint16(img[0x50:], 0x2003)
	binary.LittleEndian.PutUint16(img[0x52:], 0x4770)
	return img
}

func callMCPToolForTest(t *testing.T, name string, arguments map[string]any) (bool, map[string]any) {
	t.Helper()
	name, arguments = translateLegacyMCPCall(name, arguments)
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": arguments,
		},
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	server := mcp.NewServer(bytes.NewReader(append(raw, '\n')), &out, io.Discard)
	if err := server.Serve(context.Background()); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	var resp struct {
		Error  *struct{ Message string } `json:"error"`
		Result struct {
			IsError           bool           `json:"isError"`
			StructuredContent map[string]any `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &resp); err != nil {
		t.Fatalf("unmarshal MCP reply: %v\n%s", err, out.String())
	}
	if resp.Error != nil {
		t.Fatalf("unexpected RPC error: %s", resp.Error.Message)
	}
	return resp.Result.IsError, resp.Result.StructuredContent
}

func TestFirmwareCLIMCPParityAndCortexM(t *testing.T) {
	const flashBase = uint32(0x08000000)
	const wantEntry = uint64(flashBase + 0x40)
	img := testCortexMFirmware(flashBase)
	dir := t.TempDir()
	binPath := filepath.Join(dir, "fw.bin")
	hexPath := filepath.Join(dir, "fw.hex")
	srecPath := filepath.Join(dir, "fw.srec")
	if err := os.WriteFile(binPath, img, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hexPath, []byte(testBuildIntelHEX(flashBase, img, uint32(wantEntry|1))), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srecPath, []byte(testBuildSREC(flashBase, img, uint32(wantEntry|1))), 0o600); err != nil {
		t.Fatal(err)
	}

	errorCode := func(rep map[string]any) string {
		if e, ok := rep["error"].(map[string]any); ok {
			s, _ := e["code"].(string)
			return s
		}
		return ""
	}

	// 1. Raw binary without --loader raw MUST fail with actionable diagnostic.
	isErr, report := callMCPToolForTest(t, "reify_detect", map[string]any{
		"path":          binPath,
		"arch":          "cortex-m",
		"base_addr":     "0x08000000",
		"no_cache":      true,
		"deterministic": true,
	})
	if !isErr || errorCode(report) != "usage_error" {
		t.Fatalf("raw without loader: isErr=%v code=%v report=%v", isErr, errorCode(report), report)
	}

	// 2. Raw binary with --loader raw but missing --arch MUST fail with usage_error.
	isErr, report = callMCPToolForTest(t, "reify_detect", map[string]any{
		"path":          binPath,
		"loader":        "raw",
		"no_cache":      true,
		"deterministic": true,
	})
	if !isErr || errorCode(report) != "usage_error" {
		t.Fatalf("raw without arch: isErr=%v code=%v report=%v", isErr, errorCode(report), report)
	}

	// 3. Conflicting --arch and --bits MUST fail with usage_error.
	isErr, report = callMCPToolForTest(t, "reify_detect", map[string]any{
		"path":          binPath,
		"loader":        "raw",
		"arch":          "arm",
		"bits":          64,
		"no_cache":      true,
		"deterministic": true,
	})
	if !isErr || errorCode(report) != "usage_error" {
		t.Fatalf("conflicting bits: isErr=%v code=%v report=%v", isErr, errorCode(report), report)
	}

	// 4. All three formats (raw, ihex, srec) must agree on entry, sections, functions, and CLI vs MCP parity!
	cases := []struct {
		name    string
		path    string
		format  string
		cliArgs []string
		mcpArgs map[string]any
	}{
		{
			name:   "raw",
			path:   binPath,
			format: "raw",
			cliArgs: []string{
				"detect", binPath, "--loader", "raw", "--arch", "cortex-m",
				"--bits", "32", "--endian", "little", "--base-addr", "0x08000000",
				"--no-cache", "--deterministic", "--json",
			},
			mcpArgs: map[string]any{
				"path": binPath, "loader": "raw", "arch": "cortex-m",
				"bits": 32, "endian": "little", "base_addr": "0x08000000",
				"no_cache": true, "deterministic": true,
			},
		},
		{
			name:   "ihex",
			path:   hexPath,
			format: "ihex",
			cliArgs: []string{
				"detect", hexPath, "--arch", "cortex-m", "--no-cache", "--deterministic", "--json",
			},
			mcpArgs: map[string]any{
				"path": hexPath, "arch": "cortex-m", "no_cache": true, "deterministic": true,
			},
		},
		{
			name:   "srec",
			path:   srecPath,
			format: "srec",
			cliArgs: []string{
				"detect", srecPath, "--arch", "cortex-m", "--no-cache", "--deterministic", "--json",
			},
			mcpArgs: map[string]any{
				"path": srecPath, "arch": "cortex-m", "no_cache": true, "deterministic": true,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run(context.Background(), tc.cliArgs, Env{Stdout: &stdout, Stderr: &stderr})
			if code != ExitOK {
				t.Fatalf("cli exit=%d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
			}
			var cliReport map[string]any
			if err := json.Unmarshal(stdout.Bytes(), &cliReport); err != nil {
				t.Fatalf("cli json: %v\n%s", err, stdout.String())
			}
			isErr, mcpReport := callMCPToolForTest(t, "reify_detect", tc.mcpArgs)
			if isErr || mcpReport["ok"] != true {
				t.Fatalf("mcp detect failed: %+v", mcpReport)
			}
			for _, label := range []struct {
				who string
				rep map[string]any
			}{{"cli", cliReport}, {"mcp", mcpReport}} {
				if label.rep["format"] != tc.format {
					t.Fatalf("%s format=%v want %s", label.who, label.rep["format"], tc.format)
				}
				if label.rep["arch"] != "arm" {
					t.Fatalf("%s arch=%v want arm", label.who, label.rep["arch"])
				}
				var gotEntry uint64
				switch ev := label.rep["entry"].(type) {
				case float64:
					gotEntry = uint64(ev)
				case map[string]any:
					if v, ok := ev["entry"].(float64); ok {
						gotEntry = uint64(v)
					} else if v, ok := ev["address"].(float64); ok {
						gotEntry = uint64(v)
					}
				}
				if gotEntry != wantEntry {
					t.Fatalf("%s entry=%v (parsed 0x%x) want 0x%x", label.who, label.rep["entry"], gotEntry, wantEntry)
				}
				funcs, _ := label.rep["functions"].([]any)
				if len(funcs) < 4 {
					t.Fatalf("%s expected >=4 Cortex-M handlers, got %d (%v)", label.who, len(funcs), funcs)
				}
			}

			// Verify CLI disasm of Reset_Handler works end-to-end on all three formats.
			disasmArgs := []string{"disasm", tc.path, "--func", "Reset_Handler", "--arch", "cortex-m", "--no-cache", "--json"}
			if tc.format == "raw" {
				disasmArgs = append(disasmArgs, "--loader", "raw", "--base-addr", "0x08000000")
			}
			var dOut, dErr bytes.Buffer
			if dCode := Run(context.Background(), disasmArgs, Env{Stdout: &dOut, Stderr: &dErr}); dCode != ExitOK {
				t.Fatalf("cli disasm exit=%d stderr=%s stdout=%s", dCode, dErr.String(), dOut.String())
			}
			var dRep map[string]any
			if err := json.Unmarshal(dOut.Bytes(), &dRep); err != nil {
				t.Fatalf("disasm json: %v", err)
			}
			insns, _ := dRep["instructions"].([]any)
			if len(insns) < 3 {
				t.Fatalf("expected >=3 Thumb instructions in Reset_Handler, got %d (%v)", len(insns), dRep)
			}
		})
	}
}
