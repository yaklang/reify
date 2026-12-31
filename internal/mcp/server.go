// Package mcp serves the reify tools over MCP transports.
//
// The stdio transport is newline-delimited JSON-RPC 2.0. A Content-Length
// frame is also accepted so an LSP-style client can drive the server. The HTTP
// transports serve Streamable HTTP and the legacy HTTP+SSE pair on one
// listener. Only stderr may carry logs; stdio stdout is reserved for protocol
// messages.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/yaklang/yaklang/common/yak/binary/service"
)

const (
	protocolVersion = "2025-06-18"
	serverName      = "reify"

	maxMCPContentLength   = 16 << 20 // 16 MiB framed payload cap
	maxMCPLineBytes       = 16 << 20 // 16 MiB NDJSON / header line cap
	maxMCPHeaderLines     = 32       // maximum header lines per LSP frame
	maxMCPAddrsFileBytes  = 4 << 20  // 4 MiB cap on reify_xref addrs_file
	maxMCPPrettyBytes     = 256 << 10
	maxMCPConcurrentCalls = 16
)

// Server is one stdio session.
type Server struct {
	in      io.Reader
	out     io.Writer
	reader  *bufio.Reader
	writer  io.Writer
	writeMu sync.Mutex
	*session
}

// NewServer builds a session over the given streams.
func NewServer(in io.Reader, out, errOut io.Writer) *Server {
	work := &workGroup{}
	return &Server{
		in:      in,
		out:     out,
		reader:  bufio.NewReaderSize(in, 64<<10),
		writer:  out,
		session: newSession(errOut, nil, work),
	}
}

// Serve reads messages until EOF or ctx cancellation.
func (s *Server) Serve(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	serveCtx, cancelServe := context.WithCancel(ctx)
	serveCtx, releaseCache := service.WithArtifactCache(serveCtx)
	defer func() {
		s.session.close()
		s.work.close()
		cancelServe()
		s.work.wait()
		releaseCache()
	}()
	type readResult struct {
		payload []byte
		err     error
	}
	incoming := make(chan readResult, 1)
	go func() {
		for {
			payload, err := s.readMessage()
			select {
			case incoming <- readResult{payload: payload, err: err}:
			case <-serveCtx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		select {
		case <-serveCtx.Done():
			return serveCtx.Err()
		case msg := <-incoming:
			if msg.err != nil {
				if errors.Is(msg.err, io.EOF) {
					// Drain in-flight requests cleanly before returning EOF.
					s.work.wait()
					return io.EOF
				}
				cancelServe()
				return msg.err
			}
			if len(msg.payload) == 0 {
				continue
			}
			s.handle(serveCtx, msg.payload)
		}
	}
}

func readBoundedFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > maxBytes {
		return nil, fmt.Errorf("file %s (%d bytes) exceeds safety limit of %d bytes", path, info.Size(), maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file %s exceeds safety limit of %d bytes", path, maxBytes)
	}
	return data, nil
}

func readBoundedLine(r *bufio.Reader, maxBytes int) (string, error) {
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(buf)+len(frag) > maxBytes {
			return "", fmt.Errorf("MCP line exceeds maximum size of %d bytes", maxBytes)
		}
		buf = append(buf, frag...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil && len(buf) == 0 {
			return "", err
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return string(buf), nil
	}
}

func (s *Server) readMessage() ([]byte, error) {
	line, err := readBoundedLine(s.reader, maxMCPLineBytes)
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return nil, nil
	}
	if strings.HasPrefix(strings.ToLower(line), "content-length:") {
		length, err := strconv.Atoi(strings.TrimSpace(line[len("content-length:"):]))
		if err != nil || length < 0 {
			return nil, fmt.Errorf("invalid Content-Length %q", line)
		}
		if length > maxMCPContentLength {
			return nil, fmt.Errorf("Content-Length %d exceeds maximum frame size of %d bytes", length, maxMCPContentLength)
		}
		headerLines := 1
		for {
			header, err := readBoundedLine(s.reader, maxMCPLineBytes)
			if err != nil {
				return nil, err
			}
			if strings.TrimRight(header, "\r\n") == "" {
				break
			}
			headerLines++
			if headerLines > maxMCPHeaderLines {
				return nil, fmt.Errorf("MCP frame exceeds maximum %d header lines", maxMCPHeaderLines)
			}
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(s.reader, payload); err != nil {
			return nil, err
		}
		return payload, nil
	}
	return []byte(line), nil
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (s *Server) handle(ctx context.Context, payload []byte) {
	s.session.handle(ctx, payload, s.writeResponse, true)
}

func (s *Server) writeResponse(response rpcResponse) {
	// Marshal outside writeMu so a large tool result never head-of-line blocks
	// a concurrent ping or error reply on stdout.
	payload, err := encodeRPCResponse(response)
	if err != nil {
		fmt.Fprintf(s.errOut, "reify mcp: encode: %v\n", err)
		return
	}
	payload = append(payload, '\n')
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.writer.Write(payload); err != nil {
		fmt.Fprintf(s.errOut, "reify mcp: write: %v\n", err)
	}
}

func encodeRPCResponse(response rpcResponse) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(response); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

type toolCallParams struct {
	Name      string                     `json:"name"`
	Arguments map[string]json.RawMessage `json:"arguments"`
}

// queryValue executes one unified reify tool through the shared service layer.
// Parameter validation errors become JSON-RPC invalid-params errors; backend
// failures stay inside the structured report with ok=false.
func queryValue(ctx context.Context, params toolCallParams) (map[string]any, *rpcError) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, &rpcError{Code: -32602, Message: err.Error()}
	}
	if err := validateRPCArgumentTypes(params.Arguments); err != nil {
		return nil, &rpcError{Code: -32602, Message: err.Error()}
	}
	switch params.Name {
	case "reify_inspect":
		var p service.InspectParams
		if err := decodeToolArguments(params.Arguments, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		result, _, err := service.RunInspect(ctx, p)
		return rpcToolResult(result, err)
	case "reify_analyze":
		var p service.AnalyzeParams
		if err := decodeToolArguments(params.Arguments, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		result, _, err := service.RunAnalyze(ctx, p)
		return rpcToolResult(result, err)
	case "reify_search":
		var p service.SearchParams
		if err := decodeToolArguments(params.Arguments, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		result, _, err := service.RunSearch(ctx, p)
		return rpcToolResult(result, err)
	case "reify_project":
		var p service.ProjectParams
		if err := decodeToolArguments(params.Arguments, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		result, _, err := service.RunProject(ctx, p)
		return rpcToolResult(result, err)
	default:
		return nil, &rpcError{Code: -32602, Message: "unknown tool: " + params.Name}
	}
}

func rpcToolResult(result map[string]any, err error) (map[string]any, *rpcError) {
	if err != nil {
		return nil, &rpcError{Code: -32602, Message: err.Error()}
	}
	if result == nil {
		return nil, &rpcError{Code: -32603, Message: "empty tool result"}
	}
	return result, nil
}

func decodeToolArguments(arguments map[string]json.RawMessage, target any) error {
	if arguments == nil {
		arguments = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(arguments)
	if err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

// validateRPCArgumentTypes checks fields that carry tight numeric ranges before
// decoding into Go integer types, so invalid values produce -32602 instead of
// being silently treated as defaults.
func validateRPCArgumentTypes(arguments map[string]json.RawMessage) error {
	checkInt := func(key string, min, max float64) error {
		raw, ok := arguments[key]
		if !ok || len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
			return nil
		}
		var value float64
		dec := json.NewDecoder(bytes.NewReader(raw))
		if err := dec.Decode(&value); err != nil {
			return fmt.Errorf("%s must be a number", key)
		}
		if value < min || (max > 0 && value > max) {
			if max > 0 {
				return fmt.Errorf("%s=%v is out of range [%g,%g]", key, value, min, max)
			}
			return fmt.Errorf("%s=%v is below the minimum %g", key, value, min)
		}
		return nil
	}
	const maxMCPTimeoutSeconds = 600
	if err := checkInt("timeout_seconds", 1, maxMCPTimeoutSeconds); err != nil {
		return err
	}
	if _, present := arguments["timeout_seconds"]; present {
		// The shared tool defaults only apply when timeout_seconds is absent.
	}
	for _, spec := range []struct {
		key      string
		min, max float64
	}{
		{"limit", -1, 0}, {"offset", 0, 0}, {"depth", 0, 16},
		{"min_fields", 1, 0}, {"max_bytes", 1, 65536}, {"context", 0, 4096},
		{"workers", 0, 0},
	} {
		if err := checkInt(spec.key, spec.min, spec.max); err != nil {
			return err
		}
	}
	return nil
}

func tools() []map[string]any {
	descriptions := map[string]map[string]string{
		"reify_inspect": {
			"path": "input file or directory path", "view": "detect|entry|sections|symbols|functions|imports|relocs|dynamic|debuglink|verify",
			"detail": "summary|body|full", "address": "address filter for sections/functions/verify", "filter": "function or section name filter",
		},
		"reify_analyze": {
			"path": "input file or directory path", "action": "disasm|source|lift|structs|explain|calls|trace|addr2line|java",
			"function": "function name, address or comma-separated functions for disasm", "range": "START:END or START-END address range",
			"address": "virtual address", "size": "byte size", "detail": "summary|body|full",
		},
		"reify_search": {
			"path": "input file or directory path", "action": "search|strings|xref|extract|table|dump",
			"value": "value to search", "address": "address", "range": "START:END or START-END", "detail": "summary|body|full",
		},
		"reify_project": {
			"op": "create|list|stats|analyze|read|gc", "store": "project store directory", "path": "input binary path for create",
			"id": "project id", "function": "target function", "mode": "source|ssair",
		},
	}
	targetDescriptions := map[string]string{
		"loader": "loader override: elf|pe|macho|coff|archive|mz|wasm|raw|ihex|srec", "arch": "target architecture",
		"bits": "target bit width (16/32/64 or 0)", "endian": "target byte order: little|big", "base_addr": "load base address",
		"target_mode": "target mode such as thumb", "store": "project store directory", "hex": "render address fields as 0x strings",
		"timeout_seconds": "timeout in seconds (1-600)", "deterministic": "clear timing fields",
	}
	projectEnums := map[string][]string{
		"op":   {"create", "list", "stats", "analyze", "read", "gc"},
		"mode": {"", "source", "ssair"},
	}
	makeTool := func(name, title, description string, params any, required []string, descriptions map[string]string, enumMap map[string][]string, searchMode bool) map[string]any {
		properties := schemaPropertiesFromType(reflect.TypeOf(params), descriptions, enumMap, targetDescriptions)
		if name == "reify_analyze" && len(enumMap) == 0 {
			properties = schemaPropertiesFromType(reflect.TypeOf(params), descriptions, map[string][]string{
				"action":     {"disasm", "source", "lift", "structs", "explain", "calls", "trace", "addr2line", "java"},
				"detail":     {"summary", "body", "full"},
				"mode":       {"asm", "lowir", "ssair", "source", "all"},
				"asm_syntax": {"intel", "att"},
				"loader":     {"", "elf", "pe", "macho", "coff", "archive", "mz", "wasm", "raw", "ihex", "srec"},
				"endian":     {"", "little", "big"},
			}, targetDescriptions)
		}
		if name == "reify_inspect" {
			properties = schemaPropertiesFromType(reflect.TypeOf(params), descriptions, map[string][]string{
				"view":   {"detect", "entry", "sections", "symbols", "functions", "imports", "relocs", "dynamic", "debuglink", "verify"},
				"detail": {"summary", "body", "full"},
				"loader": {"", "elf", "pe", "macho", "coff", "archive", "mz", "wasm", "raw", "ihex", "srec"},
				"endian": {"", "little", "big"},
			}, targetDescriptions)
		}
		if name == "reify_search" {
			properties = schemaPropertiesFromType(reflect.TypeOf(params), descriptions, map[string][]string{
				"action":   {"search", "strings", "xref", "extract", "table", "dump"},
				"detail":   {"summary", "body", "full"},
				"encoding": {"ascii", "utf8", "utf16le", "utf16be"},
				"loader":   {"", "elf", "pe", "macho", "coff", "archive", "mz", "wasm", "raw", "ihex", "srec"},
				"endian":   {"", "little", "big"},
			}, targetDescriptions)
		}
		if name == "reify_project" {
			properties = schemaPropertiesFromType(reflect.TypeOf(params), descriptions, projectEnums, targetDescriptions)
		}
		if required == nil {
			required = []string{}
		}
		return map[string]any{
			"name":        name,
			"title":       title,
			"description": description,
			"inputSchema": map[string]any{
				"type":                 "object",
				"properties":           properties,
				"required":             required,
				"additionalProperties": false,
			},
			"outputSchema": outputSchema(),
		}
	}
	return []map[string]any{
		makeTool("reify_inspect", "Reify Binary Inspect",
			"Identify and inspect native binaries, .NET assemblies, Java bytecode and firmware: detect/entry/sections/symbols/functions/imports/relocs/dynamic/debuglink/verify. Read-only.",
			service.InspectParams{}, []string{"path"}, descriptions["reify_inspect"], nil, false),
		makeTool("reify_analyze", "Reify Binary Analyze",
			"Analyze a binary: disasm, source/decompile, lift, structs, explain, calls, trace, addr2line or java. Supports disasm all=true and address ranges.",
			service.AnalyzeParams{}, []string{"path", "action"}, descriptions["reify_analyze"], nil, false),
		makeTool("reify_search", "Reify Binary Search & Data",
			"Search values, enumerate strings, find xrefs, extract typed data, decode tables and dump bytes from a binary.",
			service.SearchParams{}, []string{"path", "action"}, descriptions["reify_search"], nil, true),
		makeTool("reify_project", "Reify Project Store",
			"Manage persistent SQLite projects for large binaries: create, list, stats, analyze, read and gc.",
			service.ProjectParams{}, []string{"op"}, descriptions["reify_project"], nil, false),
	}
}

func schemaPropertiesFromType(typ reflect.Type, descriptions map[string]string, enumMap map[string][]string, targetDescriptions map[string]string) map[string]any {
	properties := map[string]any{}
	for index := 0; index < typ.NumField(); index++ {
		field := typ.Field(index)
		tag := strings.SplitN(field.Tag.Get("json"), ",", 2)[0]
		if tag == "" || tag == "-" {
			continue
		}
		prop := schemaForGoType(field.Type)
		if desc := descriptions[tag]; desc != "" {
			prop["description"] = desc
		} else if desc := targetDescriptions[tag]; desc != "" {
			prop["description"] = desc
		} else if tag == "path" {
			prop["description"] = "input file or directory path"
		}
		if values, ok := enumMap[tag]; ok {
			prop["enum"] = values
		}
		properties[tag] = prop
	}
	return properties
}

func schemaForGoType(typ reflect.Type) map[string]any {
	switch typ.Kind() {
	case reflect.Pointer:
		return schemaForGoType(typ.Elem())
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		return map[string]any{"type": "array", "items": schemaForGoType(typ.Elem())}
	default:
		return map[string]any{"type": "string"}
	}
}

func outputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"schema_version": map[string]any{"type": "integer"},
			"ok":             map[string]any{"type": "boolean"},
			"command":        map[string]any{"type": "string"},
			"kind":           map[string]any{"type": "string"},
			"format":         map[string]any{"type": "string"},
			"error":          map[string]any{"type": "object"},
			"diagnostics":    map[string]any{"type": "array"},
			"stats":          map[string]any{"type": "object"},
			"truncated":      map[string]any{"type": "array"},
			"input":          map[string]any{"type": "object"},
		},
		"required": []string{"schema_version", "ok", "command", "kind", "format", "diagnostics"},
	}
}
