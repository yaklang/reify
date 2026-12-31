package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/yaklang/reify/internal/command"
)

func TestServerInitializeListAndDetect(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses the test executable as an ELF sample")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	messages := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"reify_inspect","arguments":{"path":"` + exe + `","view":"detect","detail":"summary","deterministic":true}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	server := NewServer(strings.NewReader(messages), &out, io.Discard)
	if err := server.Serve(context.Background()); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 responses, got %d:\n%s", len(lines), out.String())
	}
	var init struct {
		Result struct {
			Capabilities map[string]any `json:"capabilities"`
			ServerInfo   struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &init); err != nil {
		t.Fatal(err)
	}
	if init.Result.ServerInfo.Name != "reify" || init.Result.Capabilities["tools"] == nil {
		t.Fatalf("initialize: %+v", init.Result)
	}
	var list struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Result.Tools) != 4 {
		t.Fatalf("want 4 tools, got %d", len(list.Result.Tools))
	}
	var call struct {
		Result struct {
			IsError           bool           `json:"isError"`
			StructuredContent map[string]any `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &call); err != nil {
		t.Fatal(err)
	}
	if call.Result.IsError || call.Result.StructuredContent["ok"] != true {
		t.Fatalf("detect: %+v", call.Result)
	}
	if call.Result.StructuredContent["format"] != "elf" {
		t.Fatalf("format: %v", call.Result.StructuredContent["format"])
	}
}

func TestUnknownToolIsProtocolError(t *testing.T) {
	messages := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope","arguments":{}}}` + "\n"
	var out bytes.Buffer
	server := NewServer(strings.NewReader(messages), &out, io.Discard)
	_ = server.Serve(context.Background())
	var response struct {
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &response); err != nil {
		t.Fatal(err)
	}
	if response.Error.Code != -32602 {
		t.Fatalf("code=%d", response.Error.Code)
	}
}

func TestToolCatalogueMatchesCommandSpec(t *testing.T) {
	got := make(map[string]bool)
	for _, tool := range tools() {
		name, _ := tool["name"].(string)
		got[name] = true
	}
	want := make(map[string]bool)
	for _, spec := range command.MCPTools() {
		for _, name := range spec.ToolNames() {
			want[name] = true
		}
	}
	if len(got) != len(want) {
		t.Fatalf("tool count: got %d want %d (%v vs %v)", len(got), len(want), got, want)
	}
	for name := range want {
		if !got[name] {
			t.Errorf("missing MCP tool %s", name)
		}
	}
	for name := range got {
		if !want[name] {
			t.Errorf("unexpected MCP tool %s", name)
		}
	}
	if got["reify_constrefs"] {
		t.Error("reify_constrefs must be removed")
	}
}
