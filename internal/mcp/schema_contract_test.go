package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/yaklang/yaklang/common/yak/binary/service"
)

// TestToolsListSchemaContract guards the tools/list response shape that MCP
// clients validate strictly. JSON Schema requires "required" to be an array
// of strings; encoding a nil Go slice as null made clients reject the whole
// tools/list response.
func TestToolsListSchemaContract(t *testing.T) {
	messages := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"schema-test","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	server := NewServer(strings.NewReader(messages), &out, io.Discard)
	if err := server.Serve(context.Background()); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 responses (initialize, tools/list), got %d:\n%s", len(lines), out.String())
	}
	if strings.Contains(lines[1], `"required":null`) {
		t.Fatalf("tools/list contains null required: %s", lines[1])
	}
	var response struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Result.Tools) != 4 {
		t.Fatalf("want 4 tools, got %d", len(response.Result.Tools))
	}
	wantNames := map[string]bool{"reify_inspect": true, "reify_analyze": true, "reify_search": true, "reify_project": true}
	seenNames := map[string]bool{}
	for _, tool := range response.Result.Tools {
		name, _ := tool["name"].(string)
		if !wantNames[name] {
			t.Fatalf("unexpected tool %q", name)
		}
		seenNames[name] = true
		schema, ok := tool["inputSchema"].(map[string]any)
		if !ok {
			t.Fatalf("%s: inputSchema is %T", name, tool["inputSchema"])
		}
		if schema["type"] != "object" {
			t.Fatalf("%s: inputSchema.type=%v", name, schema["type"])
		}
		rawRequired, present := schema["required"]
		required, ok := rawRequired.([]any)
		if !present || !ok {
			t.Fatalf("%s: inputSchema.required must be a JSON array, got %#v", name, rawRequired)
		}
		properties, _ := schema["properties"].(map[string]any)
		for _, item := range required {
			field, ok := item.(string)
			if !ok {
				t.Fatalf("%s: required entry is %T", name, item)
			}
			if _, exists := properties[field]; !exists {
				t.Fatalf("%s: required field %q is not declared in properties", name, field)
			}
		}
		if len(required) == 0 {
			t.Fatalf("%s: want non-empty required array", name)
		}
		output, ok := tool["outputSchema"].(map[string]any)
		if !ok {
			t.Fatalf("%s: outputSchema missing", name)
		}
		if _, ok := output["required"].([]any); !ok {
			t.Fatalf("%s: outputSchema.required=%#v is not an array", name, output["required"])
		}
	}
	if len(seenNames) != len(wantNames) {
		t.Fatalf("saw tools %v, want %v", seenNames, wantNames)
	}
}

// TestToolSchemasMatchArgumentStructs keeps each advertised property wired to
// a real argument field in the shared binary/service parameter structs.
func TestToolSchemasMatchArgumentStructs(t *testing.T) {
	types := map[string]reflect.Type{
		"reify_inspect": reflect.TypeOf(service.InspectParams{}),
		"reify_analyze": reflect.TypeOf(service.AnalyzeParams{}),
		"reify_search":  reflect.TypeOf(service.SearchParams{}),
		"reify_project": reflect.TypeOf(service.ProjectParams{}),
	}
	fieldsOf := func(value reflect.Type) map[string]bool {
		result := map[string]bool{}
		for index := 0; index < value.NumField(); index++ {
			field := value.Field(index)
			tag := strings.SplitN(field.Tag.Get("json"), ",", 2)[0]
			if tag != "" && tag != "-" {
				result[tag] = true
			}
		}
		return result
	}
	toolSet := map[string]bool{}
	for _, tool := range tools() {
		name, _ := tool["name"].(string)
		toolSet[name] = true
		typ, ok := types[name]
		if !ok {
			t.Errorf("tool %s has no argument struct in the schema contract test", name)
			continue
		}
		schema := tool["inputSchema"].(map[string]any)
		properties := schema["properties"].(map[string]any)
		schemaProps := map[string]bool{}
		for key := range properties {
			schemaProps[key] = true
		}
		fields := fieldsOf(typ)
		for key := range schemaProps {
			if !fields[key] {
				t.Errorf("%s: schema property %q is not accepted by %s", name, key, typ)
			}
		}
		for key := range fields {
			if !schemaProps[key] {
				t.Errorf("%s: %s field %q is missing from the tool schema", name, typ, key)
			}
		}
	}
	for name := range types {
		if !toolSet[name] {
			t.Errorf("schema contract maps unknown tool %s", name)
		}
	}
}

func TestUnsupportedMethodsReturnMethodNotFound(t *testing.T) {
	payload := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"proto","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"prompts/list","params":{}}`,
		`{"jsonrpc":"2.0","id":4,"method":"ping"}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	server := NewServer(strings.NewReader(payload), &out, io.Discard)
	if err := server.Serve(context.Background()); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("want 4 responses, got %d:\n%s", len(lines), out.String())
	}
	for _, index := range []int{1, 2} {
		var response struct {
			Error *rpcError `json:"error"`
		}
		if err := json.Unmarshal([]byte(lines[index]), &response); err != nil {
			t.Fatal(err)
		}
		if response.Error == nil || response.Error.Code != -32601 {
			t.Fatalf("line %d: want method-not-found, got %s", index, lines[index])
		}
	}
	var ping struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[3]), &ping); err != nil {
		t.Fatal(err)
	}
	if ping.Result == nil || len(ping.Result) != 0 {
		t.Fatalf("ping result=%v", ping.Result)
	}
}
