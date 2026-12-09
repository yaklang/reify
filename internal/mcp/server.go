// Package mcp serves the reify tools over the MCP stdio transport.
//
// The transport is newline-delimited JSON-RPC 2.0. A Content-Length frame is
// also accepted so an LSP-style client can drive the server. Only stderr may
// carry logs; stdout is reserved for protocol messages.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/yaklang/reify"
	"github.com/yaklang/reify/internal/service"
	"github.com/yaklang/reify/schema"
)

const (
	protocolVersion = "2025-06-18"
	serverName      = "reify"
)

// Server is one stdio session.
type Server struct {
	in     io.Reader
	out    io.Writer
	errOut io.Writer
	reader *bufio.Reader
	writer io.Writer
	// initialized becomes true after notifications/initialized. Tools still
	// work before it, because some clients call immediately.
	initialized bool
}

// NewServer builds a session over the given streams.
func NewServer(in io.Reader, out, errOut io.Writer) *Server {
	return &Server{
		in:     in,
		out:    out,
		errOut: errOut,
		reader: bufio.NewReaderSize(in, 64<<10),
		writer: out,
	}
}

// Serve reads messages until EOF or ctx cancellation.
func (s *Server) Serve(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		payload, err := s.readMessage()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return io.EOF
			}
			return err
		}
		if len(payload) == 0 {
			continue
		}
		s.handle(ctx, payload)
	}
}

func (s *Server) readMessage() ([]byte, error) {
	line, err := s.reader.ReadString('\n')
	if err != nil && len(line) == 0 {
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
		for {
			header, err := s.reader.ReadString('\n')
			if err != nil {
				return nil, err
			}
			if strings.TrimRight(header, "\r\n") == "" {
				break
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
	var request rpcRequest
	if err := json.Unmarshal(payload, &request); err != nil {
		s.writeResponse(rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
		})
		return
	}
	hasID := len(request.ID) > 0 && string(request.ID) != "null"
	respond := func(result any, rpcErr *rpcError) {
		if !hasID {
			return
		}
		s.writeResponse(rpcResponse{JSONRPC: "2.0", ID: request.ID, Result: result, Error: rpcErr})
	}

	switch request.Method {
	case "initialize":
		respond(s.initializeResult(request.Params), nil)
	case "notifications/initialized":
		s.initialized = true
	case "notifications/cancelled":
		// Request cancellation is advisory; the sequential loop already
		// finished the call.
	case "ping":
		respond(map[string]any{}, nil)
	case "tools/list":
		respond(map[string]any{"tools": tools()}, nil)
	case "tools/call":
		result, rpcErr := s.callTool(ctx, request.Params)
		respond(result, rpcErr)
	default:
		if hasID {
			s.writeResponse(rpcResponse{
				JSONRPC: "2.0",
				ID:      request.ID,
				Error:   &rpcError{Code: -32601, Message: "method not found: " + request.Method},
			})
		}
	}
}

func (s *Server) initializeResult(params json.RawMessage) map[string]any {
	var input struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &input)
	version := protocolVersion
	switch input.ProtocolVersion {
	case "2024-11-05", "2025-03-26", "2025-06-18":
		version = input.ProtocolVersion
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools": map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{
			"name":    serverName,
			"version": reify.BuildInfo().Version,
		},
		"instructions": "Classify a binary or Java artifact with reify_detect, recover native" +
			" layouts with reify_structs, lift code with reify_lift, list or decompile Java" +
			" classes with reify_java, render assembly with reify_disasm, extract typed" +
			" data with reify_extract, list function" +
			" boundaries with reify_functions, list sections with reify_sections, and find" +
			" references with reify_xref. Every result carries the same JSON envelope and a" +
			" stable error code.",
	}
}

func (s *Server) writeResponse(response rpcResponse) {
	encoder := json.NewEncoder(s.writer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(response); err != nil {
		fmt.Fprintf(s.errOut, "reify mcp: write: %v\n", err)
	}
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (s *Server) callTool(ctx context.Context, raw json.RawMessage) (any, *rpcError) {
	var params toolCallParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}
	}
	if params.Name == "" {
		return nil, &rpcError{Code: -32602, Message: "invalid params: name is required"}
	}
	var report *schema.Report
	switch params.Name {
	case "reify_detect":
		var args detectArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Detect(ctx, args.Path, service.Options{Timeout: args.timeout(), Deterministic: args.Deterministic})
		report = service.ApplyDetail(report, detail(args.Detail, "summary"))
	case "reify_structs":
		var args structsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Structs(ctx, args.Path, service.Options{
			Timeout: args.timeout(), MinFields: args.MinFields, MaxStructs: args.MaxStructs,
			Struct: args.Struct, Offset: args.Offset, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "summary"))
	case "reify_lift":
		var args liftArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Lift(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Mode: args.Mode, Func: args.Function,
			Address: args.Address, Size: args.Size, Section: args.Section,
			Callers: args.Callers, Callees: args.Callees, StrictBoundary: args.StrictBoundary,
			Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "body"))
	case "reify_java":
		var args javaArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Java(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Class: args.Class, Source: args.Source, MaxClasses: args.MaxClasses,
			Offset: args.Offset, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "summary"))
	case "reify_disasm":
		var args disasmArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Disasm(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Func: args.Function, Address: args.Address, Size: args.Size,
			StrictBoundary: args.StrictBoundary, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "body"))
	case "reify_functions":
		var args functionsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Functions(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Filter: args.Filter, FunctionLimit: args.Limit,
			FunctionOffset: args.Offset, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_sections":
		var args sectionsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Sections(ctx, args.Path, service.Options{Timeout: args.timeout(), Deterministic: args.Deterministic})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
		if report.OK && (args.Name != "" || args.Exec) {
			filtered := report.Sections[:0]
			for _, section := range report.Sections {
				if args.Name != "" && section.Name != args.Name {
					continue
				}
				if args.Exec && !section.Executable {
					continue
				}
				filtered = append(filtered, section)
			}
			report.Sections = filtered
			report.Stats.Sections = len(filtered)
		}
	case "reify_xref":
		var args xrefArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		targets, err := parseMCPAddresses(args.Addresses)
		if err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Xref(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Targets: targets, MaxRefs: args.MaxRefs, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_extract":
		var args extractArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Extract(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Addr: args.Address, ExtractKind: args.Kind,
			ExtractSize: args.Size, MaxBytes: args.MaxBytes, Endian: args.Endian,
			FileOffset: args.FileOffset, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	default:
		return nil, &rpcError{Code: -32602, Message: "unknown tool: " + params.Name}
	}

	text, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return nil, &rpcError{Code: -32603, Message: "encode result: " + err.Error()}
	}
	content := []map[string]any{{
		"type": "text",
		"text": string(text),
	}}
	result := map[string]any{
		"content":           content,
		"structuredContent": report,
	}
	if !report.OK {
		result["isError"] = true
	}
	return result, nil
}

func decodeArgs(raw json.RawMessage, target any) error {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("{}")
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

type detectArgs struct {
	Path           string  `json:"path"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type structsArgs struct {
	Path           string  `json:"path"`
	MinFields      int     `json:"min_fields"`
	MaxStructs     int     `json:"max_structs"`
	Struct         string  `json:"struct"`
	Offset         int     `json:"offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type liftArgs struct {
	Path           string  `json:"path"`
	Mode           string  `json:"mode"`
	Function       string  `json:"function"`
	Address        string  `json:"address"`
	Size           string  `json:"size"`
	Section        string  `json:"section"`
	Callers        bool    `json:"callers"`
	Callees        bool    `json:"callees"`
	StrictBoundary bool    `json:"strict_boundary"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type javaArgs struct {
	Path           string  `json:"path"`
	Class          string  `json:"class"`
	Source         bool    `json:"source"`
	MaxClasses     int     `json:"max_classes"`
	Offset         int     `json:"offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type disasmArgs struct {
	Path           string  `json:"path"`
	Function       string  `json:"function"`
	Address        string  `json:"address"`
	Size           string  `json:"size"`
	StrictBoundary bool    `json:"strict_boundary"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type functionsArgs struct {
	Path           string  `json:"path"`
	Filter         string  `json:"filter"`
	Limit          int     `json:"limit"`
	Offset         int     `json:"offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type sectionsArgs struct {
	Path           string  `json:"path"`
	Name           string  `json:"name"`
	Exec           bool    `json:"exec"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type extractArgs struct {
	Path           string  `json:"path"`
	Address        string  `json:"address"`
	Kind           string  `json:"kind"`
	Size           uint64  `json:"size"`
	MaxBytes       uint64  `json:"max_bytes"`
	Endian         string  `json:"endian"`
	FileOffset     bool    `json:"file_offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type xrefArgs struct {
	Path           string   `json:"path"`
	Addresses      []string `json:"addresses"`
	MaxRefs        int      `json:"max_refs"`
	TimeoutSeconds float64  `json:"timeout_seconds"`
	Detail         string   `json:"detail"`
	Deterministic  bool     `json:"deterministic"`
}

func parseMCPAddresses(raw []string) ([]uint64, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("addresses is required")
	}
	result := make([]uint64, 0, len(raw))
	for _, item := range raw {
		value, err := strconv.ParseUint(strings.TrimSpace(item), 0, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid address %q", item)
		}
		result = append(result, value)
	}
	return result, nil
}

func (a detectArgs) timeout() time.Duration    { return seconds(a.TimeoutSeconds) }
func (a structsArgs) timeout() time.Duration   { return seconds(a.TimeoutSeconds) }
func (a liftArgs) timeout() time.Duration      { return seconds(a.TimeoutSeconds) }
func (a javaArgs) timeout() time.Duration      { return seconds(a.TimeoutSeconds) }
func (a disasmArgs) timeout() time.Duration    { return seconds(a.TimeoutSeconds) }
func (a functionsArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }
func (a sectionsArgs) timeout() time.Duration  { return seconds(a.TimeoutSeconds) }
func (a xrefArgs) timeout() time.Duration      { return seconds(a.TimeoutSeconds) }
func (a extractArgs) timeout() time.Duration   { return seconds(a.TimeoutSeconds) }

func detail(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func seconds(value float64) time.Duration {
	if value <= 0 {
		return 0
	}
	return time.Duration(value * float64(time.Second))
}

func tools() []map[string]any {
	path := map[string]any{"type": "string", "description": "absolute or relative path to the input file or directory"}
	timeout := map[string]any{"type": "number", "description": "deadline in seconds; the per-tool default applies when omitted"}
	detail := map[string]any{"type": "string", "enum": []string{"summary", "body", "full"}, "description": "summary drops lists and rendered text; body keeps rendered payload but drops indexes; full keeps everything. Default summary, or body for lift/disasm."}
	deterministic := map[string]any{"type": "boolean", "description": "clear timing fields so repeat runs are byte-identical"}
	return []map[string]any{
		{
			"name":        "reify_detect",
			"title":       "Detect binary format",
			"description": "Classify an input as native (ELF/PE/Mach-O/COFF/ar) or Java (.class/.jar), then report format, architecture, language, symbols and functions. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_structs",
			"title":       "Recover struct layouts",
			"description": "Lift a native image to SSA and recover aggregate layouts (offset, size, kind, hits, confidence) from memory facts, including cross-function evidence. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"min_fields":      map[string]any{"type": "integer", "minimum": 1, "description": "smallest field count; default 2"},
				"max_structs":     map[string]any{"type": "integer", "minimum": 0, "description": "cap the returned structures; 0 means all"},
				"struct":          map[string]any{"type": "string", "description": "select one structure by id or name"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N structures"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_lift",
			"title":       "Lift code",
			"description": "Lift a native image to asm, LowIR, SSAIR or pseudo source. Optionally select one function or an address range. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"mode":            map[string]any{"type": "string", "enum": []string{"asm", "lowir", "ssair", "source", "all"}, "description": "deepest layer to render; default ssair"},
				"function":        map[string]any{"type": "string", "description": "function name or symbol"},
				"address":         map[string]any{"type": "string", "description": "start address or symbol; requires size"},
				"size":            map[string]any{"type": "string", "description": "region size in bytes; requires address"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_java",
			"title":       "Inspect or decompile Java",
			"description": "List classes, fields and methods in a .class, .jar/.war/.zip or directory. With class and source=true, decompile that one class. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"class":           map[string]any{"type": "string", "description": "binary name (a.b.C) or internal name (a/b/C)"},
				"source":          map[string]any{"type": "boolean", "description": "decompile the selected class"},
				"max_classes":     map[string]any{"type": "integer", "description": "cap parsed classes; default 200, -1 removes the cap"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N classes"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_functions",
			"title":       "List recovered functions",
			"description": "List function boundaries recovered from symbols, .eh_frame, function starts and scan. A stripped image can report thousands; use filter, limit and offset. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"filter":          map[string]any{"type": "string", "description": "keep functions whose name or address contains the text"},
				"limit":           map[string]any{"type": "integer", "description": "cap the returned functions; default 500, -1 removes the cap"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N functions"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_sections",
			"title":       "List sections",
			"description": "List image sections with virtual address, file offset, file/memory size, flags, executable, writable and file_backed. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"name":            map[string]any{"type": "string", "description": "keep only the named section"},
				"exec":            map[string]any{"type": "boolean", "description": "keep only executable sections"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_xref",
			"title":       "Find references",
			"description": "Find direct instructions that reference requested image addresses. Each hit carries the containing function and exact/heuristic confidence. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"addresses":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "image addresses such as 0x13b5658"},
				"max_refs":        map[string]any{"type": "integer", "minimum": 0, "description": "cap the number of hits"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path", "addresses"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_extract",
			"title":       "Extract typed data",
			"description": "Decode one typed value at a virtual address or file offset: C/fixed string, bytes, integers, floats, pointer or char pointer. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"address":         map[string]any{"type": "string", "description": "virtual address or file offset, such as 0x13b5658"},
				"kind":            map[string]any{"type": "string", "enum": []string{"string_c", "string_fixed", "bytes", "u8", "u16", "u32", "u64", "i8", "i16", "i32", "i64", "f32", "f64", "ptr", "cstr_ptr"}, "description": "decoder; default string_c"},
				"size":            map[string]any{"type": "integer", "minimum": 0, "description": "byte count for string_fixed and bytes"},
				"max_bytes":       map[string]any{"type": "integer", "minimum": 0, "description": "bound a string read; default 256"},
				"endian":          map[string]any{"type": "string", "enum": []string{"auto", "little", "big"}, "description": "numeric byte order; default auto (target order)"},
				"file_offset":     map[string]any{"type": "boolean", "description": "read address as a file offset"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path", "address"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_disasm",
			"title":       "Disassemble",
			"description": "Render assembly for a whole native image, one function, or an address range. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"function":        map[string]any{"type": "string", "description": "function name or symbol"},
				"address":         map[string]any{"type": "string", "description": "start address or symbol; requires size"},
				"size":            map[string]any{"type": "string", "description": "region size in bytes; requires address"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
	}
}

func objectSchema(properties map[string]any, required []string) map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           properties,
		"required":             required,
		"additionalProperties": false,
	}
}

func outputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"schema_version": map[string]any{"type": "integer"},
			"ok":             map[string]any{"type": "boolean"},
			"command":        map[string]any{"type": "string"},
			"backend":        map[string]any{"type": "string"},
			"kind":           map[string]any{"type": "string"},
			"format":         map[string]any{"type": "string"},
			"arch":           map[string]any{"type": "string"},
			"error": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code":    map[string]any{"type": "string"},
					"message": map[string]any{"type": "string"},
				},
			},
			"structs":     map[string]any{"type": "array"},
			"functions":   map[string]any{"type": "array"},
			"symbols":     map[string]any{"type": "array"},
			"sections":    map[string]any{"type": "array"},
			"xrefs":       map[string]any{"type": "array"},
			"incomplete":  map[string]any{"type": "array"},
			"data_files":  map[string]any{"type": "array"},
			"extract":     map[string]any{"type": "object"},
			"diagnostics": map[string]any{"type": "array"},
		},
		"required": []string{"schema_version", "ok", "command", "kind", "format", "diagnostics"},
	}
}
