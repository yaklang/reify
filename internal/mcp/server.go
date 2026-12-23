// Package mcp serves the reify tools over the MCP stdio transport.
//
// The transport is newline-delimited JSON-RPC 2.0. A Content-Length frame is
// also accepted so an LSP-style client can drive the server. Only stderr may
// carry logs; stdout is reserved for protocol messages.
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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yaklang/reify"
	"github.com/yaklang/reify/internal/command"
	"github.com/yaklang/reify/internal/projection"
	"github.com/yaklang/reify/internal/service"
	"github.com/yaklang/reify/schema"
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
	in     io.Reader
	out    io.Writer
	errOut io.Writer
	reader *bufio.Reader
	writer io.Writer
	// initialized becomes true after notifications/initialized. Tools still
	// work before it, because some clients call immediately.
	initialized atomic.Bool

	writeMu    sync.Mutex
	inFlightMu sync.Mutex
	inFlight   map[string]*inFlightCall
	callSem    chan struct{}
	wg         sync.WaitGroup
}

type inFlightCall struct {
	cancel   context.CancelFunc
	canceled atomic.Bool
}

// NewServer builds a session over the given streams.
func NewServer(in io.Reader, out, errOut io.Writer) *Server {
	return &Server{
		in:       in,
		out:      out,
		errOut:   errOut,
		reader:   bufio.NewReaderSize(in, 64<<10),
		writer:   out,
		inFlight: make(map[string]*inFlightCall),
		callSem:  make(chan struct{}, maxMCPConcurrentCalls),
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
		cancelServe()
		s.wg.Wait()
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
					s.wg.Wait()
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
		s.initialized.Store(true)
	case "notifications/cancelled":
		s.handleCancelled(request.Params)
	case "ping":
		respond(map[string]any{}, nil)
	case "tools/list":
		respond(map[string]any{"tools": tools()}, nil)
	case "tools/call":
		s.dispatchToolCall(ctx, request.ID, hasID, request.Params)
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

func normalizeRequestID(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	// Canonicalize JSON numeric IDs so 1, 1.0, and 1e0 map to the same key ("1"),
	// distinct from quoted JSON string IDs ("\"1\"").
	if trimmed[0] != '"' {
		if f, err := strconv.ParseFloat(string(trimmed), 64); err == nil {
			if i := int64(f); float64(i) == f {
				return strconv.FormatInt(i, 10)
			}
			return strconv.FormatFloat(f, 'g', -1, 64)
		}
	}
	return string(trimmed)
}

func (s *Server) handleCancelled(params json.RawMessage) {
	var input struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if err := json.Unmarshal(params, &input); err != nil {
		return
	}
	key := normalizeRequestID(input.RequestID)
	if key == "" {
		return
	}
	s.inFlightMu.Lock()
	call := s.inFlight[key]
	s.inFlightMu.Unlock()
	if call != nil {
		call.canceled.Store(true)
		call.cancel()
	}
}

func (s *Server) dispatchToolCall(ctx context.Context, id json.RawMessage, hasID bool, params json.RawMessage) {
	reqCtx, cancel := context.WithCancel(ctx)
	key := normalizeRequestID(id)
	call := &inFlightCall{cancel: cancel}
	if key != "" {
		s.inFlightMu.Lock()
		prev := s.inFlight[key]
		s.inFlight[key] = call
		s.inFlightMu.Unlock()
		if prev != nil {
			prev.canceled.Store(true)
			prev.cancel()
		}
	}
	idCopy := append(json.RawMessage(nil), id...)
	paramsCopy := append(json.RawMessage(nil), params...)

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			cancel()
			if key != "" {
				s.inFlightMu.Lock()
				if s.inFlight[key] == call {
					delete(s.inFlight, key)
				}
				s.inFlightMu.Unlock()
			}
		}()
		select {
		case s.callSem <- struct{}{}:
			defer func() { <-s.callSem }()
		case <-reqCtx.Done():
			return
		}
		result, rpcErr := s.callTool(reqCtx, paramsCopy)
		if !hasID || call.canceled.Load() {
			return
		}
		s.writeResponse(rpcResponse{JSONRPC: "2.0", ID: idCopy, Result: result, Error: rpcErr})
	}()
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
		"instructions": "Problem -> tool: find entry/main -> reify_entry; who references a string ->" +
			" reify_strings with with_refs, or reify_xref from_strings; enumerate strings ->" +
			" reify_strings; find strings by content -> reify_strings with match, match_regex or exact;" +
			" find any constant by value -> reify_search; disassemble a function -> reify_disasm or" +
			" reify_lift mode=asm; read pseudo-C -> reify_source or reify_lift mode=source;" +
			" switch representation -> reify_lift mode=asm|lowir|ssair|source; check a function" +
			" boundary -> reify_functions check_boundary=true; struct layouts -> reify_structs;" +
			" call graph -> reify_calls; which function owns an address -> reify_functions address=A" +
			" or reify_explain address=A. Every result carries the same JSON envelope and a stable" +
			" error code.",
	}
}

func (s *Server) writeResponse(response rpcResponse) {
	// Marshal outside writeMu so a large tool result never head-of-line blocks
	// a concurrent ping or error reply on stdout.
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(response); err != nil {
		fmt.Fprintf(s.errOut, "reify mcp: encode: %v\n", err)
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.writer.Write(buf.Bytes()); err != nil {
		fmt.Fprintf(s.errOut, "reify mcp: write: %v\n", err)
	}
}

type toolCallParams struct {
	Name      string                     `json:"name"`
	Arguments map[string]json.RawMessage `json:"arguments"`
}

func (s *Server) callTool(ctx context.Context, raw json.RawMessage) (any, *rpcError) {
	var params toolCallParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}
	}
	if params.Name == "" {
		return nil, &rpcError{Code: -32602, Message: "invalid params: name is required"}
	}
	value, rpcErr := queryValue(ctx, params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	compact, err := json.Marshal(value)
	if err != nil {
		return nil, &rpcError{Code: -32603, Message: "encode result: " + err.Error()}
	}
	textStr := string(compact)
	if len(compact) <= maxMCPPrettyBytes {
		var indented bytes.Buffer
		if err := json.Indent(&indented, compact, "", "  "); err == nil {
			textStr = indented.String()
		}
	}
	result := map[string]any{
		"content":           []map[string]any{{"type": "text", "text": textStr}},
		"structuredContent": json.RawMessage(compact),
	}
	if value["ok"] == false {
		result["isError"] = true
	}
	return result, nil
}

// queryValue executes a typed query without sending JSON-RPC or starting a CLI.
func queryValue(ctx context.Context, params toolCallParams) (map[string]any, *rpcError) {
	hex := false
	if raw, ok := params.Arguments["hex"]; ok {
		if err := json.Unmarshal(raw, &hex); err != nil || string(raw) == "null" {
			return nil, &rpcError{Code: -32602, Message: "hex must be a boolean"}
		}
		delete(params.Arguments, "hex")
	}
	summary := false
	if raw, ok := params.Arguments["summary"]; ok {
		if err := json.Unmarshal(raw, &summary); err != nil || string(raw) == "null" {
			return nil, &rpcError{Code: -32602, Message: "summary must be a boolean"}
		}
		delete(params.Arguments, "summary")
	}
	cacheOptions := service.Options{}
	if raw, ok := params.Arguments["store"]; ok {
		if err := json.Unmarshal(raw, &cacheOptions.ProjectStore); err != nil {
			return nil, &rpcError{Code: -32602, Message: "store must be a string"}
		}
		delete(params.Arguments, "store")
	}
	for key, target := range map[string]*bool{"no_cache": &cacheOptions.NoCache, "refresh": &cacheOptions.Refresh, "cache_status": &cacheOptions.CacheStatus} {
		if raw, ok := params.Arguments[key]; ok {
			if err := json.Unmarshal(raw, target); err != nil || string(raw) == "null" {
				return nil, &rpcError{Code: -32602, Message: key + " must be a boolean"}
			}
			delete(params.Arguments, key)
		}
	}
	if raw, ok := params.Arguments["loader"]; ok {
		if err := json.Unmarshal(raw, &cacheOptions.Format); err != nil {
			return nil, &rpcError{Code: -32602, Message: "loader must be a string"}
		}
		delete(params.Arguments, "loader")
	}
	if raw, ok := params.Arguments["arch"]; ok {
		if err := json.Unmarshal(raw, &cacheOptions.Arch); err != nil {
			return nil, &rpcError{Code: -32602, Message: "arch must be a string"}
		}
		delete(params.Arguments, "arch")
	}
	if raw, ok := params.Arguments["bits"]; ok {
		if err := json.Unmarshal(raw, &cacheOptions.Bits); err != nil {
			return nil, &rpcError{Code: -32602, Message: "bits must be an integer (16, 32, or 64)"}
		}
		delete(params.Arguments, "bits")
	}
	valueEndianTool := params.Name == "reify_extract" || params.Name == "reify_search" || params.Name == "reify_constants"
	if raw, ok := params.Arguments["target_endian"]; ok {
		if err := json.Unmarshal(raw, &cacheOptions.TargetEndian); err != nil {
			return nil, &rpcError{Code: -32602, Message: "target_endian must be a string"}
		}
		delete(params.Arguments, "target_endian")
	}
	if !valueEndianTool {
		if raw, ok := params.Arguments["endian"]; ok {
			if err := json.Unmarshal(raw, &cacheOptions.TargetEndian); err != nil {
				return nil, &rpcError{Code: -32602, Message: "endian must be a string (little or big)"}
			}
			delete(params.Arguments, "endian")
		}
	}
	if raw, ok := params.Arguments["base_addr"]; ok {
		var strAddr string
		var numAddr uint64
		switch {
		case json.Unmarshal(raw, &strAddr) == nil:
			parsed, err := strconv.ParseUint(strings.TrimSpace(strAddr), 0, 64)
			if err != nil {
				return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("invalid base_addr %q: want decimal or 0x-prefixed integer", strAddr)}
			}
			cacheOptions.BaseAddr = parsed
			cacheOptions.HasBaseAddr = true
		case json.Unmarshal(raw, &numAddr) == nil:
			cacheOptions.BaseAddr = numAddr
			cacheOptions.HasBaseAddr = true
		default:
			return nil, &rpcError{Code: -32602, Message: "base_addr must be a hex/decimal string or non-negative integer"}
		}
		delete(params.Arguments, "base_addr")
	}
	if cacheOptions.ProjectStore != "" || cacheOptions.NoCache || cacheOptions.Refresh || cacheOptions.CacheStatus ||
		cacheOptions.Format != "" || cacheOptions.Arch != "" || cacheOptions.Bits != 0 ||
		cacheOptions.TargetEndian != "" || cacheOptions.HasBaseAddr {
		ctx = service.WithCacheOptions(ctx, cacheOptions)
	}
	var report *schema.Report
	cliCommand := strings.TrimPrefix(params.Name, "reify_")
	if strings.HasPrefix(params.Name, "reify_project_") {
		cliCommand = "project"
	}
	outputLimit := projection.DefaultOutputLimit(cliCommand)
	outputOffset := 0
	switch params.Name {
	case "reify_detect":
		var args detectArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		// Mirror the CLI detect defaults: effective MaxSymbols is 500 unless
		// --max-symbols is given; --limit replaces it and defaults 0 to 200.
		maxSymbols := 500
		if args.MaxSymbols != nil {
			maxSymbols = *args.MaxSymbols
		}
		functionLimit := -1
		if args.Limit != nil {
			functionLimit = *args.Limit
		}
		if args.Limit != nil {
			maxSymbols = functionLimit
		} else if functionLimit < 0 {
			functionLimit = 4096
		}
		if maxSymbols == 0 {
			maxSymbols = 200
		}
		if functionLimit == 0 {
			functionLimit = 200
		}
		outputLimit = -1
		if args.Limit != nil {
			outputLimit = *args.Limit
		}
		outputOffset = args.Offset
		report = service.Detect(ctx, args.Path, service.Options{
			Timeout: args.timeout(), MaxSymbols: maxSymbols, SymbolsOffset: args.SymbolsOffset,
			FunctionLimit: functionLimit, FunctionOffset: args.Offset,
			Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_entry":
		var args entryArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		maxSymbols := 500
		if args.MaxSymbols != nil {
			maxSymbols = *args.MaxSymbols
		}
		report = service.Entry(ctx, args.Path, service.Options{
			Timeout: args.timeout(), MaxSymbols: maxSymbols,
			DebugFile: args.DebugFile, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_calls":
		var args callsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		depth := 1
		if args.Depth != nil {
			depth = *args.Depth
		}
		outputLimit = -1
		if args.Limit != nil {
			outputLimit = *args.Limit
		}
		outputOffset = args.Offset
		report = service.Calls(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Func: args.Function, Address: args.Address,
			CallDirection: args.Direction, CallDepth: depth, DebugFile: args.DebugFile,
			CallAll: args.All, CallReverse: args.Reverse,
			Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_verify":
		var args verifyArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		address, parseErr := strconv.ParseUint(args.Address, 0, 64)
		if parseErr != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid address"}
		}
		report = service.Verify(ctx, args.Path, service.Options{
			Timeout: args.timeout(), LineAddress: address, DebugFile: args.DebugFile,
			Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_table":
		var args tableArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		address, parseErr := strconv.ParseUint(args.Address, 0, 64)
		if parseErr != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid address"}
		}
		if args.Limit != nil {
			outputLimit = *args.Limit
		} else if args.Count != 0 {
			// Table --count states how many rows the caller wants; the CLI
			// disables the generic list cap unless --limit was explicit.
			outputLimit = -1
		}
		outputOffset = args.Offset
		report = service.Table(ctx, args.Path, service.Options{
			Timeout: args.timeout(), TableAddress: address, TableStride: args.Stride,
			TableCount: args.Count, TableFields: args.Fields, TableResolveRelocations: args.Resolve,
			TableDerefString: args.DerefString, TableAllowZeroRows: args.AllowZeroRows,
			DebugFile: args.DebugFile, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_structs":
		var args structsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		maxSymbols := 500
		if args.MaxSymbols != nil {
			maxSymbols = *args.MaxSymbols
		}
		if args.Limit != nil {
			outputLimit = *args.Limit
		}
		outputOffset = args.Offset
		structDetail := detail(args.Detail, "summary")
		report = service.Structs(ctx, args.Path, service.Options{
			Timeout: args.timeout(), MaxSymbols: maxSymbols, MinFields: args.MinFields,
			MaxStructs: args.MaxStructs, Struct: args.Struct, Func: args.Function,
			Address: args.Address, Callees: args.Callees,
			StructMembers: strings.EqualFold(structDetail, "full"),
			Offset:        args.Offset, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, structDetail)
	case "reify_lift":
		var args liftArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		mode := args.Mode
		if mode == "" {
			mode = "asm"
		}
		maxSymbols := -1
		if args.MaxSymbols != nil {
			maxSymbols = *args.MaxSymbols
		}
		asmSyntax := args.AsmSyntax
		if asmSyntax == "" {
			asmSyntax = "intel"
		}
		if args.Limit != nil {
			outputLimit = *args.Limit
		}
		outputOffset = args.Offset
		// The body level never inlines data; the renderer's one-line note keeps
		// the symbol and the references intact.
		liftDetail := detail(args.Detail, "full")
		codeOnly := args.CodeOnly || (mode == "source" && liftDetail == "body")
		report = service.Lift(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Mode: mode, Func: args.Function,
			Address: args.Address, Size: args.Size, Section: args.Section,
			AsmSyntax: asmSyntax, Callers: args.Callers, Callees: args.Callees,
			SelfContained: args.SelfContained, ClassScope: args.ClassScope,
			ClassScopeLimit: args.ClassScopeLimit, StrictBoundary: args.StrictBoundary,
			Fast: args.Fast, Workers: args.Workers, Force: args.Force,
			NoExterns: args.NoExterns, DebugFile: args.DebugFile,
			CodeOnly: codeOnly, LineAddresses: args.LineAddresses, MaxSymbols: maxSymbols,
			Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, liftDetail)
	case "reify_source":
		var args sourceArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		maxSymbols := -1
		if args.MaxSymbols != nil {
			maxSymbols = *args.MaxSymbols
		}
		asmSyntax := args.AsmSyntax
		if asmSyntax == "" {
			asmSyntax = "intel"
		}
		if args.Limit != nil {
			outputLimit = *args.Limit
		}
		outputOffset = args.Offset
		sourceDetail := detail(args.Detail, "full")
		options := service.Options{
			Timeout: args.timeout(), Mode: "source", Func: args.Function,
			Address: args.Address, Size: args.Size, Section: args.Section,
			AsmSyntax: asmSyntax, Callers: args.Callers, Callees: args.Callees,
			SelfContained: args.SelfContained, ClassScope: args.ClassScope,
			ClassScopeLimit: args.ClassScopeLimit, StrictBoundary: args.StrictBoundary,
			Fast: args.Fast, Workers: args.Workers, Force: args.Force,
			NoExterns: args.NoExterns, DebugFile: args.DebugFile,
			CodeOnly:      args.CodeOnly || sourceDetail == "body",
			LineAddresses: args.LineAddresses, MaxSymbols: maxSymbols,
			SourceMap: args.SourceMap, ProjectStore: args.Store, Deterministic: args.Deterministic,
		}
		report = service.Lift(ctx, args.Path, options)
		if args.SourceMap {
			service.FinalizeSourceMap(report)
		}
		report.Command = "source"
		report = service.ApplyDetail(report, sourceDetail)
	case "reify_trace":
		var args traceArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		addressSet := strings.TrimSpace(args.Address) != ""
		functionSet := strings.TrimSpace(args.Function) != ""
		lineSet := args.Line > 0
		switch {
		case addressSet && (functionSet || lineSet):
			return nil, &rpcError{Code: -32602, Message: "address is mutually exclusive with function and line"}
		case addressSet:
			report = service.TraceAddress(ctx, args.Path, service.Options{
				Timeout: args.timeout(), Address: args.Address, DebugFile: args.DebugFile,
				Deterministic: args.Deterministic,
			})
		case functionSet && lineSet:
			report = service.TraceLine(ctx, args.Path, service.Options{
				Timeout: args.timeout(), Mode: "source", Func: args.Function,
				TraceLine: args.Line, MaxSymbols: -1,
				DebugFile: args.DebugFile, ProjectStore: args.Store, Deterministic: args.Deterministic,
			})
		case functionSet || lineSet:
			return nil, &rpcError{Code: -32602, Message: "function needs line and line needs function"}
		default:
			return nil, &rpcError{Code: -32602, Message: "trace needs address or function+line"}
		}
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_java":
		var args javaArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Java(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Class: args.Class, Source: args.Source, MaxClasses: args.MaxClasses,
			JDKVersion: args.JDKVersion, Offset: args.Offset, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_project_create":
		var args projectCreateArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.ProjectCreate(ctx, service.Options{
			Timeout: args.timeout(), ProjectBinary: args.Path, ProjectStore: args.Store,
			Deterministic: args.Deterministic,
		})
	case "reify_project_list":
		var args projectListArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		outputLimit = args.Limit
		outputOffset = args.Offset
		report = service.ProjectList(ctx, service.Options{
			ProjectStore: args.Store, ProjectLimit: args.Limit, ProjectOffset: args.Offset,
			Deterministic: args.Deterministic,
		})
	case "reify_project_stats":
		var args projectStatsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		outputLimit = args.Limit
		outputOffset = args.Offset
		report = service.ProjectStats(ctx, service.Options{
			ProjectID: args.ProjectID, ProjectStore: args.Store, ProjectLimit: args.Limit,
			ProjectOffset: args.Offset, Deterministic: args.Deterministic,
		})
	case "reify_project_gc":
		var args projectGCArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		dryRun := true
		if args.DryRun != nil {
			dryRun = *args.DryRun
		}
		report = service.ProjectGC(ctx, service.Options{
			ProjectID: args.ProjectID, ProjectStore: args.Store, ProjectMaxSize: args.MaxSize,
			ProjectOlderThan: args.OlderThan, ProjectDryRun: dryRun, Deterministic: args.Deterministic,
		})
	case "reify_project_analyze":
		var args projectAnalyzeArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.ProjectAnalyze(ctx, service.Options{
			Timeout: args.timeout(), ProjectID: args.ProjectID, ProjectStore: args.Store,
			ProjectFunction: args.Function, ProjectAll: args.All, ProjectForce: args.Force,
			ProjectLimit: args.MaxFunctions, Deterministic: args.Deterministic,
		})
	case "reify_project_read":
		var args projectReadArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.ProjectRead(ctx, service.Options{
			Timeout: args.timeout(), ProjectID: args.ProjectID, ProjectStore: args.Store,
			ProjectFunction: args.Function, ProjectMode: args.Mode,
			Deterministic: args.Deterministic,
		})
	case "reify_disasm":
		var args disasmArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		outputLimit = args.Limit
		outputOffset = args.Offset
		address, size := args.Address, args.Size
		if args.Functions != "" {
			if args.Function != "" || args.Address != "" || args.Size != "" || args.Range != "" || args.All {
				return nil, &rpcError{Code: -32602, Message: "functions is mutually exclusive with function, address, size, range and all"}
			}
			names := service.SplitFunctionList(args.Functions)
			if len(names) == 0 {
				return nil, &rpcError{Code: -32602, Message: "functions contains no function names"}
			}
			report = service.DisasmFunctions(ctx, args.Path, names, service.Options{
				Timeout: args.timeout(), MaxSymbols: -1,
				ResolveTargets: args.ResolveTargets, WithFunction: args.WithFunction,
				JumpTables: args.JumpTables, DebugFile: args.DebugFile,
				Annotate: args.Annotate, StrictBoundary: args.StrictBoundary,
				IncludeCallTargets: true, Deterministic: args.Deterministic,
			})
			report = service.ApplyDetail(report, detail(args.Detail, "full"))
			break
		}
		if args.Range != "" {
			start, end, rangeErr := command.ParseAddressRange(args.Range)
			if rangeErr != nil {
				return nil, &rpcError{Code: -32602, Message: rangeErr.Error()}
			}
			address = fmt.Sprintf("0x%x", start)
			size = fmt.Sprintf("0x%x", end-start)
		}
		report = service.Disasm(ctx, args.Path, service.Options{
			Timeout: args.timeout(), MaxSymbols: -1,
			Func: args.Function, Address: address, Size: size,
			All: args.All, ResolveTargets: args.ResolveTargets, WithFunction: args.WithFunction,
			JumpTables: args.JumpTables, DebugFile: args.DebugFile,
			Annotate: args.Annotate, StrictBoundary: args.StrictBoundary,
			IncludeCallTargets: true, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_symbols":
		var args symbolsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		maxSymbols := -1
		if args.MaxSymbols != nil {
			maxSymbols = *args.MaxSymbols
		}
		pageLimit := -1
		if args.Limit != nil {
			pageLimit = *args.Limit
		}
		if pageLimit >= 0 && (maxSymbols < 0 || pageLimit < maxSymbols) {
			maxSymbols = pageLimit
		}
		if maxSymbols == 0 {
			maxSymbols = 200
		}
		outputLimit = pageLimit
		outputOffset = args.Offset
		report = service.Detect(ctx, args.Path, service.Options{
			Timeout: args.timeout(), MaxSymbols: maxSymbols, SymbolsOffset: args.SymbolsOffset,
			SymbolInclude: args.Include, SymbolKind: args.Kind, DebugFile: args.DebugFile,
			Debuglink: args.Debuglink, SkipFunctions: true, Deterministic: args.Deterministic,
		})
		report.Command = "symbols"
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_functions":
		var args functionsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		limit := args.Limit
		if limit == 0 {
			limit = 200
		}
		outputLimit = args.Limit
		outputOffset = args.Offset
		report = service.Functions(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Filter: args.Filter, FunctionLimit: limit,
			FunctionOffset: args.Offset, FunctionsView: args.View, FunctionsCount: args.Count,
			FunctionsCheckBoundary: args.CheckBoundary, FunctionsCheckAddress: args.Address,
			DebugFile: args.DebugFile, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_sections":
		var args sectionsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		limit := args.Limit
		if limit == 0 {
			limit = 200
		}
		outputLimit = args.Limit
		outputOffset = args.Offset
		report = service.Sections(ctx, args.Path, service.Options{
			Timeout: args.timeout(), SectionsProgramHeaders: args.ProgramHeaders,
			ListLimit: limit, ListOffset: args.Offset,
			DebugFile: args.DebugFile, Deterministic: args.Deterministic,
		})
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
			if report.Stats != nil {
				report.Stats.Sections = len(filtered)
			}
		}
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_constants", "reify_search":
		var args constantsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		limit := args.Limit
		if limit == 0 {
			limit = 200
		}
		outputLimit = args.Limit
		outputOffset = args.Offset
		caseInsensitive := true
		if args.CaseInsensitive != nil {
			caseInsensitive = *args.CaseInsensitive
		}
		report = service.Constants(ctx, args.Path, service.Options{
			Timeout: args.timeout(), ConstantKind: args.Kind, ConstantValue: args.Value,
			ConstantMinLen: args.MinLen, ConstantMaxLen: args.MaxLen, ConstantSections: args.Sections,
			ConstantEncoding: args.Encoding, ConstantCaseInsensitive: caseInsensitive,
			ConstantSubstring: args.Substring, ConstantRegex: args.Regex, ConstantLimit: limit, ConstantOffset: args.Offset,
			ConstantMaxRawBytes: args.MaxRawBytes, ConstantMaxPreview: args.MaxPreview,
			ConstantEndian: args.Endian, ConstantAround: args.Around,
			ConstantWithRefs: args.WithRefs || args.WithXrefs, DebugFile: args.DebugFile,
			Deterministic: args.Deterministic,
		})
		report.Command = "constants"
		if params.Name == "reify_search" {
			report.Command = "search"
		}
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_relocs":
		var args simpleArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		limit := args.Limit
		if limit == 0 {
			limit = 200
		}
		outputLimit = args.Limit
		outputOffset = args.Offset
		report = service.Relocations(ctx, args.Path, service.Options{
			Timeout: args.timeout(), ListLimit: limit, ListOffset: args.Offset,
			Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_dynamic":
		var args dynamicArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		limit := args.Limit
		if limit == 0 {
			limit = 200
		}
		outputLimit = args.Limit
		outputOffset = args.Offset
		report = service.Dynamic(ctx, args.Path, service.Options{
			Timeout: args.timeout(), ListLimit: limit, ListOffset: args.Offset,
			DynamicReachability: args.Reachability,
			Deterministic:       args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_imports":
		var args importsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		limit := args.Limit
		if limit == 0 {
			limit = 200
		}
		outputLimit = args.Limit
		outputOffset = args.Offset
		report = service.Imports(ctx, args.Path, service.Options{
			Timeout: args.timeout(), ImportsWithPLT: args.WithPLT,
			ListLimit: limit, ListOffset: args.Offset, DebugFile: args.DebugFile,
			Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_debuglink":
		var args debuglinkArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Debuglink(ctx, args.Path, service.Options{
			Timeout: args.timeout(), DebugFile: args.DebugFile,
			DebuglinkVerify: args.Verify, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_strings":
		var args stringsArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		if args.Limit == 0 {
			args.Limit = 200
		}
		outputLimit = args.Limit
		outputOffset = args.Offset
		if args.Encoding == "" {
			args.Encoding = "utf8"
		}
		report = service.Strings(ctx, args.Path, service.Options{
			Timeout: args.timeout(), StringsMinLen: args.MinLen, StringsSections: args.Sections,
			StringsEncoding: args.Encoding, ListLimit: args.Limit, ListOffset: args.Offset,
			StringsCount:  args.Count,
			StringsUsedBy: args.UsedBy, StringsWithRefs: args.WithRefs || args.WithXrefs,
			DebugFile:     args.DebugFile,
			Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_dump":
		var args dumpArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		address := uint64(0)
		if args.Address != "" {
			parsed, err := parseMCPAddress(args.Address)
			if err != nil {
				return nil, &rpcError{Code: -32602, Message: err.Error()}
			}
			address = parsed
		}
		if args.Limit != nil {
			outputLimit = *args.Limit
		}
		outputOffset = args.Offset
		if args.FileOffset {
			if args.Section != "" {
				return nil, &rpcError{Code: -32602, Message: "--file-offset cannot be combined with --section; a section has an image address"}
			}
			var dumpErr error
			report, dumpErr = service.DumpFileOffset(args.Path, address, args.Size, args.MaxBytes)
			if dumpErr != nil {
				return nil, &rpcError{Code: -32602, Message: dumpErr.Error()}
			}
			report = service.ApplyDetail(report, detail(args.Detail, "full"))
			break
		}
		report = service.Dump(ctx, args.Path, service.Options{
			Timeout: args.timeout(), DumpSection: args.Section, DumpAddress: address,
			DumpSize: args.Size, DumpMaxBytes: args.MaxBytes, DumpClamp: args.Clamp,
			Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_addr2line":
		var args addr2lineArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		address, err := parseMCPAddress(args.Address)
		if err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Addr2Line(ctx, args.Path, service.Options{
			Timeout: args.timeout(), LineAddress: address, DebugFile: args.DebugFile,
			Inline: args.Inline, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_explain":
		var args explainArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		if args.Limit != nil {
			outputLimit = *args.Limit
		}
		outputOffset = args.Offset
		report = service.Explain(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Address: args.Address, DebugFile: args.DebugFile,
			Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_xref":
		var args xrefArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		if args.Limit != nil {
			outputLimit = *args.Limit
		}
		outputOffset = args.Offset
		targets, err := command.ParseAddressInputs(args.Address, strings.Join(args.Addresses, ","), args.AddrsFile,
			func(path string) ([]byte, error) { return readBoundedFile(path, maxMCPAddrsFileBytes) })
		if err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		selected, err := command.ParseXrefSources(args.Sources)
		if err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Xref(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Targets: targets, MaxRefs: args.MaxRefs,
			XrefWithValues: args.WithValues, XrefFromStrings: args.FromStrings,
			SkipInstructions: !selected.Instructions, IncludeRelocations: selected.Relocations,
			IncludeDataPointers: selected.DataPointers, IncludeGOT: selected.GOT,
			DebugFile: args.DebugFile, Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	case "reify_extract":
		var args extractArgs
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		if args.Range != "" {
			start, end, rangeErr := command.ParseAddressRange(args.Range)
			if rangeErr != nil {
				return nil, &rpcError{Code: -32602, Message: rangeErr.Error()}
			}
			args.Address = fmt.Sprintf("0x%x", start)
			args.Size = end - start
		}
		addresses, err := command.ParseAddressInputs(args.Address, strings.Join(args.Addresses, ","), args.AddrsFile,
			func(path string) ([]byte, error) { return readBoundedFile(path, maxMCPAddrsFileBytes) })
		if err != nil {
			return nil, &rpcError{Code: -32602, Message: err.Error()}
		}
		report = service.Extract(ctx, args.Path, service.Options{
			Timeout: args.timeout(), Addr: args.Address, ExtractAddresses: addresses,
			ExtractSection: args.Section, ExtractSymbol: args.Symbol,
			ExtractContext: args.Context, ExtractKind: args.Kind,
			ExtractSize: args.Size, MaxBytes: args.MaxBytes, Endian: args.Endian,
			FileOffset: args.FileOffset, DebugFile: args.DebugFile,
			Deterministic: args.Deterministic,
		})
		report = service.ApplyDetail(report, detail(args.Detail, "full"))
	default:
		return nil, &rpcError{Code: -32602, Message: "unknown tool: " + params.Name}
	}

	value, err := schema.OutputValue(report)
	if err != nil {
		return nil, &rpcError{Code: -32603, Message: "encode result: " + err.Error()}
	}
	object := value.(map[string]any)
	projection.Apply(object, projection.Options{
		Primary: cliCommand,
		Format:  "json",
		Limit:   outputLimit,
		Offset:  outputOffset,
		Summary: summary,
		Hex:     hex,
	})
	schema.MeasureOutput(object, report, summary)
	return object, nil
}

func decodeArgs(args map[string]json.RawMessage, target any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

type detectArgs struct {
	Path           string  `json:"path"`
	Limit          *int    `json:"limit"`
	Offset         int     `json:"offset"`
	MaxSymbols     *int    `json:"max_symbols"`
	SymbolsOffset  int     `json:"symbols_offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type entryArgs struct {
	Path           string  `json:"path"`
	MaxSymbols     *int    `json:"max_symbols"`
	DebugFile      string  `json:"debug_file"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a entryArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type callsArgs struct {
	Path           string  `json:"path"`
	Function       string  `json:"function"`
	Address        string  `json:"address"`
	Direction      string  `json:"direction"`
	Depth          *int    `json:"depth"`
	All            bool    `json:"all"`
	Reverse        bool    `json:"reverse"`
	Limit          *int    `json:"limit"`
	Offset         int     `json:"offset"`
	DebugFile      string  `json:"debug_file"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a callsArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type verifyArgs struct {
	Path           string  `json:"path"`
	Address        string  `json:"address"`
	DebugFile      string  `json:"debug_file"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a verifyArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type tableArgs struct {
	Path           string   `json:"path"`
	Address        string   `json:"address"`
	Stride         uint64   `json:"stride"`
	Count          int      `json:"count"`
	Fields         []string `json:"fields"`
	Resolve        bool     `json:"resolve_relocations"`
	DerefString    bool     `json:"deref_string"`
	AllowZeroRows  bool     `json:"allow_zero_rows"`
	Limit          *int     `json:"limit"`
	Offset         int      `json:"offset"`
	DebugFile      string   `json:"debug_file"`
	TimeoutSeconds float64  `json:"timeout_seconds"`
	Detail         string   `json:"detail"`
	Deterministic  bool     `json:"deterministic"`
}

func (a tableArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type structsArgs struct {
	Path           string  `json:"path"`
	MinFields      int     `json:"min_fields"`
	MaxStructs     int     `json:"max_structs"`
	Struct         string  `json:"struct"`
	Function       string  `json:"function"`
	Address        string  `json:"address"`
	Callees        bool    `json:"callees"`
	MaxSymbols     *int    `json:"max_symbols"`
	Limit          *int    `json:"limit"`
	Offset         int     `json:"offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type liftCommonArgs struct {
	Path            string  `json:"path"`
	MaxSymbols      *int    `json:"max_symbols"`
	Function        string  `json:"function"`
	Address         string  `json:"address"`
	Size            string  `json:"size"`
	Section         string  `json:"section"`
	Callers         bool    `json:"callers"`
	Callees         bool    `json:"callees"`
	SelfContained   bool    `json:"self_contained"`
	ClassScope      bool    `json:"class_scope"`
	ClassScopeLimit int     `json:"class_scope_limit"`
	AsmSyntax       string  `json:"asm_syntax"`
	Fast            bool    `json:"fast"`
	Workers         int     `json:"workers"`
	Force           bool    `json:"force"`
	NoExterns       bool    `json:"no_externs"`
	DebugFile       string  `json:"debug_file"`
	CodeOnly        bool    `json:"code_only"`
	LineAddresses   bool    `json:"line_addresses"`
	StrictBoundary  bool    `json:"strict_boundary"`
	Store           string  `json:"store"`
	Limit           *int    `json:"limit"`
	Offset          int     `json:"offset"`
	TimeoutSeconds  float64 `json:"timeout_seconds"`
	Detail          string  `json:"detail"`
	Deterministic   bool    `json:"deterministic"`
}

type liftArgs struct {
	liftCommonArgs
	Mode string `json:"mode"`
}

type sourceArgs struct {
	liftCommonArgs
	SourceMap bool `json:"sourcemap"`
}

func (a liftCommonArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

func (a liftArgs) timeout() time.Duration   { return seconds(a.TimeoutSeconds) }
func (a sourceArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type traceArgs struct {
	Path           string  `json:"path"`
	Address        string  `json:"address"`
	Function       string  `json:"function"`
	Line           int     `json:"line"`
	Store          string  `json:"store"`
	DebugFile      string  `json:"debug_file"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a traceArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type javaArgs struct {
	Path           string  `json:"path"`
	Class          string  `json:"class"`
	Source         bool    `json:"source"`
	MaxClasses     int     `json:"max_classes"`
	JDKVersion     int     `json:"jdk_version"`
	Offset         int     `json:"offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type disasmArgs struct {
	Limit          int     `json:"limit"`
	Offset         int     `json:"offset"`
	Path           string  `json:"path"`
	Function       string  `json:"function"`
	Functions      string  `json:"functions"`
	Address        string  `json:"address"`
	Size           string  `json:"size"`
	Range          string  `json:"range"`
	All            bool    `json:"all"`
	ResolveTargets bool    `json:"resolve_targets"`
	WithFunction   bool    `json:"with_function"`
	JumpTables     bool    `json:"jump_tables"`
	Annotate       string  `json:"annotate"`
	DebugFile      string  `json:"debug_file"`
	StrictBoundary bool    `json:"strict_boundary"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type symbolsArgs struct {
	Path           string  `json:"path"`
	MaxSymbols     *int    `json:"max_symbols"`
	Limit          *int    `json:"limit"`
	Offset         int     `json:"offset"`
	SymbolsOffset  int     `json:"symbols_offset"`
	Include        string  `json:"include"`
	Kind           string  `json:"kind"`
	DebugFile      string  `json:"debug_file"`
	Debuglink      string  `json:"debuglink"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a symbolsArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type functionsArgs struct {
	Path           string  `json:"path"`
	Filter         string  `json:"filter"`
	Limit          int     `json:"limit"`
	Offset         int     `json:"offset"`
	View           string  `json:"view"`
	Count          bool    `json:"count"`
	CheckBoundary  bool    `json:"check_boundary"`
	Address        string  `json:"address"`
	DebugFile      string  `json:"debug_file"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type sectionsArgs struct {
	Path           string  `json:"path"`
	Name           string  `json:"name"`
	Exec           bool    `json:"exec"`
	ProgramHeaders bool    `json:"program_headers"`
	Limit          int     `json:"limit"`
	Offset         int     `json:"offset"`
	DebugFile      string  `json:"debug_file"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

type extractArgs struct {
	Path           string   `json:"path"`
	Address        string   `json:"address"`
	Addresses      []string `json:"addresses"`
	AddrsFile      string   `json:"addrs_file"`
	Section        string   `json:"section"`
	Symbol         string   `json:"symbol"`
	Context        int      `json:"context"`
	Range          string   `json:"range"`
	Kind           string   `json:"kind"`
	Size           uint64   `json:"size"`
	MaxBytes       uint64   `json:"max_bytes"`
	Endian         string   `json:"endian"`
	FileOffset     bool     `json:"file_offset"`
	DebugFile      string   `json:"debug_file"`
	TimeoutSeconds float64  `json:"timeout_seconds"`
	Detail         string   `json:"detail"`
	Deterministic  bool     `json:"deterministic"`
}

type explainArgs struct {
	Path           string  `json:"path"`
	Address        string  `json:"address"`
	DebugFile      string  `json:"debug_file"`
	Limit          *int    `json:"limit"`
	Offset         int     `json:"offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a explainArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type xrefArgs struct {
	Path           string   `json:"path"`
	Address        string   `json:"address"`
	Addresses      []string `json:"addresses"`
	AddrsFile      string   `json:"addrs_file"`
	Sources        string   `json:"sources"`
	MaxRefs        int      `json:"max_refs"`
	WithValues     bool     `json:"with_values"`
	FromStrings    string   `json:"from_strings"`
	DebugFile      string   `json:"debug_file"`
	Limit          *int     `json:"limit"`
	Offset         int      `json:"offset"`
	TimeoutSeconds float64  `json:"timeout_seconds"`
	Detail         string   `json:"detail"`
	Deterministic  bool     `json:"deterministic"`
}

func parseMCPAddress(raw string) (uint64, error) {
	if strings.TrimSpace(raw) == "" {
		return 0, fmt.Errorf("address is required")
	}
	value, err := strconv.ParseUint(strings.TrimSpace(raw), 0, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid address %q", raw)
	}
	return value, nil
}

func (a detectArgs) timeout() time.Duration    { return seconds(a.TimeoutSeconds) }
func (a structsArgs) timeout() time.Duration   { return seconds(a.TimeoutSeconds) }
func (a javaArgs) timeout() time.Duration      { return seconds(a.TimeoutSeconds) }
func (a disasmArgs) timeout() time.Duration    { return seconds(a.TimeoutSeconds) }
func (a functionsArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }
func (a sectionsArgs) timeout() time.Duration  { return seconds(a.TimeoutSeconds) }
func (a xrefArgs) timeout() time.Duration      { return seconds(a.TimeoutSeconds) }
func (a extractArgs) timeout() time.Duration   { return seconds(a.TimeoutSeconds) }
func (a constantsArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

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

type projectCreateArgs struct {
	Path           string  `json:"path"`
	Store          string  `json:"store"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Deterministic  bool    `json:"deterministic"`
}

func (a projectCreateArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type projectListArgs struct {
	Store          string  `json:"store"`
	Limit          int     `json:"limit"`
	Offset         int     `json:"offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Deterministic  bool    `json:"deterministic"`
}

type projectStatsArgs struct {
	ProjectID      string  `json:"project_id"`
	Store          string  `json:"store"`
	Limit          int     `json:"limit"`
	Offset         int     `json:"offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Deterministic  bool    `json:"deterministic"`
}

type projectGCArgs struct {
	ProjectID      string  `json:"project_id"`
	Store          string  `json:"store"`
	MaxSize        string  `json:"max_size"`
	OlderThan      string  `json:"older_than"`
	DryRun         *bool   `json:"dry_run"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Deterministic  bool    `json:"deterministic"`
}

type projectAnalyzeArgs struct {
	ProjectID      string  `json:"project_id"`
	Store          string  `json:"store"`
	Function       string  `json:"function"`
	All            bool    `json:"all"`
	Force          bool    `json:"force"`
	MaxFunctions   int     `json:"max_functions"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Deterministic  bool    `json:"deterministic"`
}

func (a projectAnalyzeArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type projectReadArgs struct {
	ProjectID      string  `json:"project_id"`
	Store          string  `json:"store"`
	Function       string  `json:"function"`
	Mode           string  `json:"mode"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Deterministic  bool    `json:"deterministic"`
}

func (a projectReadArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type constantsArgs struct {
	Path            string   `json:"path"`
	Value           string   `json:"value"`
	Kind            string   `json:"kind"`
	MinLen          uint64   `json:"min_len"`
	MaxLen          uint64   `json:"max_len"`
	Sections        []string `json:"sections"`
	Encoding        string   `json:"encoding"`
	CaseInsensitive *bool    `json:"case_insensitive"`
	Substring       bool     `json:"substring"`
	Regex           bool     `json:"regex"`
	Limit           int      `json:"limit"`
	Offset          int      `json:"offset"`
	MaxRawBytes     uint64   `json:"max_raw_bytes"`
	MaxPreview      uint64   `json:"max_preview"`
	Endian          string   `json:"endian"`
	Around          int      `json:"around"`
	WithRefs        bool     `json:"with_refs"`
	WithXrefs       bool     `json:"with_xrefs"`
	DebugFile       string   `json:"debug_file"`
	TimeoutSeconds  float64  `json:"timeout_seconds"`
	Detail          string   `json:"detail"`
	Deterministic   bool     `json:"deterministic"`
}

type simpleArgs struct {
	Path           string  `json:"path"`
	Limit          int     `json:"limit"`
	Offset         int     `json:"offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a simpleArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type dynamicArgs struct {
	Path           string  `json:"path"`
	Limit          int     `json:"limit"`
	Offset         int     `json:"offset"`
	Reachability   bool    `json:"reachability"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a dynamicArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type importsArgs struct {
	Path           string  `json:"path"`
	WithPLT        bool    `json:"with_plt"`
	Limit          int     `json:"limit"`
	Offset         int     `json:"offset"`
	DebugFile      string  `json:"debug_file"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a importsArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type debuglinkArgs struct {
	Path           string  `json:"path"`
	Verify         bool    `json:"verify"`
	DebugFile      string  `json:"debug_file"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a debuglinkArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type stringsArgs struct {
	Path           string   `json:"path"`
	MinLen         uint64   `json:"min_len"`
	Sections       []string `json:"sections"`
	Encoding       string   `json:"encoding"`
	Count          bool     `json:"count"`
	UsedBy         string   `json:"used_by"`
	WithRefs       bool     `json:"with_refs"`
	WithXrefs      bool     `json:"with_xrefs"`
	DebugFile      string   `json:"debug_file"`
	Limit          int      `json:"limit"`
	Offset         int      `json:"offset"`
	TimeoutSeconds float64  `json:"timeout_seconds"`
	Detail         string   `json:"detail"`
	Deterministic  bool     `json:"deterministic"`
}

func (a stringsArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type dumpArgs struct {
	Path           string  `json:"path"`
	Section        string  `json:"section"`
	Address        string  `json:"address"`
	Size           uint64  `json:"size"`
	MaxBytes       uint64  `json:"max_bytes"`
	Clamp          bool    `json:"clamp"`
	FileOffset     bool    `json:"file_offset"`
	Limit          *int    `json:"limit"`
	Offset         int     `json:"offset"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a dumpArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

type addr2lineArgs struct {
	Path           string  `json:"path"`
	Address        string  `json:"address"`
	DebugFile      string  `json:"debug_file"`
	Inline         bool    `json:"inline"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
	Detail         string  `json:"detail"`
	Deterministic  bool    `json:"deterministic"`
}

func (a addr2lineArgs) timeout() time.Duration { return seconds(a.TimeoutSeconds) }

func tools() []map[string]any {
	path := map[string]any{"type": "string", "description": "absolute or relative path to the input file or directory"}
	timeout := map[string]any{"type": "number", "description": "deadline in seconds; the per-tool default applies when omitted"}
	detail := map[string]any{"type": "string", "enum": []string{"summary", "body", "full"}, "description": "summary drops lists and rendered text; body keeps rendered payload but drops indexes; full keeps everything. Defaults to the matching CLI command (summary for structs, full otherwise)."}
	deterministic := map[string]any{"type": "boolean", "description": "clear timing fields so repeat runs are byte-identical"}
	result := []map[string]any{
		{
			"name":        "reify_detect",
			"title":       "Detect binary format",
			"description": "Classify an input as native (ELF/PE/Mach-O/COFF/ar) or Java (.class/.jar), then report format, architecture, language, symbols, functions, plus ELF stripped state and PT_INTERP interpreter. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"limit":           map[string]any{"type": "integer", "description": "cap symbols and functions; functions default to all, 0 caps at 200, -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N recovered functions"},
				"max_symbols":     map[string]any{"type": "integer", "description": "cap symbols when limit is absent"},
				"symbols_offset":  map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N symbols"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_entry",
			"title":       "Recover entry-to-main chain",
			"description": "Recover the process entry stub, the resolved __libc_start_main call, the main candidate and the argument registers at the call site. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"max_symbols":     map[string]any{"type": "integer", "description": "cap symbols in the report; default 500, -1 returns all"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_calls",
			"title":       "List call edges",
			"description": "List decoded call edges around one function or the whole graph. Edge fields: caller, caller_name, callee, callee_name, site, site_offset, kind, resolved, instruction, depth, indirect, slot. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"function":        map[string]any{"type": "string", "description": "function name, 0xADDR or @0xADDR"},
				"address":         map[string]any{"type": "string", "description": "function address"},
				"direction":       map[string]any{"type": "string", "enum": []string{"callers", "callees", "both"}, "description": "edge direction; default both"},
				"depth":           map[string]any{"type": "integer", "minimum": 0, "description": "hops from the focus; default 1, 0 walks every hop"},
				"all":             map[string]any{"type": "boolean", "description": "return every decoded call edge; ignores function and address"},
				"reverse":         map[string]any{"type": "boolean", "description": "walk callers instead of callees"},
				"limit":           map[string]any{"type": "integer", "description": "cap returned edges; default all, 0 uses 200, -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N edges"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_verify",
			"title":       "Verify one address",
			"description": "Read one address through virtual-address and file-offset paths, check the owning function boundary and line table. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"address":         map[string]any{"type": "string", "description": "image address"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path", "address"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_table",
			"title":       "Decode table",
			"description": "Decode a fixed-stride array into named fields, optionally applying loader relocations. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":                path,
				"address":             map[string]any{"type": "string", "description": "table address"},
				"stride":              map[string]any{"type": "integer", "minimum": 1, "description": "row stride"},
				"count":               map[string]any{"type": "integer", "minimum": 1, "description": "row count"},
				"fields":              map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "NAME:TYPE@OFFSET"},
				"resolve_relocations": map[string]any{"type": "boolean", "description": "apply loader relocations to pointer fields"},
				"deref_string":        map[string]any{"type": "boolean", "description": "decode every ptr field as a NUL-terminated string"},
				"allow_zero_rows":     map[string]any{"type": "boolean", "description": "keep all-zero rows; by default the first one ends the scan"},
				"limit":               map[string]any{"type": "integer", "description": "cap returned rows; default all when count is set, 0/200 otherwise"},
				"offset":              map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N rows"},
				"debug_file":          map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"timeout_seconds":     timeout,
				"detail":              detail,
				"deterministic":       deterministic,
			}, []string{"path", "address", "stride", "count", "fields"}),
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
				"function":        map[string]any{"type": "string", "description": "recover only the containing function"},
				"address":         map[string]any{"type": "string", "description": "recover only the function containing this address"},
				"callees":         map[string]any{"type": "boolean", "description": "include direct callees of the selected function"},
				"max_symbols":     map[string]any{"type": "integer", "description": "cap symbols copied into the report; default 500, -1 returns all"},
				"limit":           map[string]any{"type": "integer", "description": "cap returned structures; default 200, -1 returns all"},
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
			"description": "Convert code to asm, LowIR, SSAIR or pseudo source; mode selects the representation. reify_disasm and reify_source are dedicated entries for the two common modes and share the same backend. Optionally select one function or an address range. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":              path,
				"mode":              map[string]any{"type": "string", "enum": []string{"asm", "lowir", "ssair", "source", "all"}, "description": "deepest layer to render; default asm"},
				"max_symbols":       map[string]any{"type": "integer", "description": "cap symbols copied into the report; default -1 returns all"},
				"function":          map[string]any{"type": "string", "description": "function name or symbol"},
				"address":           map[string]any{"type": "string", "description": "start address or symbol; requires size"},
				"size":              map[string]any{"type": "string", "description": "region size in bytes; requires address"},
				"section":           map[string]any{"type": "string", "description": "decode one named executable section"},
				"callers":           map[string]any{"type": "boolean", "description": "append the direct callers of the selected function"},
				"callees":           map[string]any{"type": "boolean", "description": "append the direct callees of the selected function"},
				"self_contained":    map[string]any{"type": "boolean", "description": "source: bundle transitive internal callees into one self-contained C unit"},
				"class_scope":       map[string]any{"type": "boolean", "description": "append every method of the selected C++ class"},
				"class_scope_limit": map[string]any{"type": "integer", "minimum": 0, "description": "cap class-scope methods"},
				"asm_syntax":        map[string]any{"type": "string", "enum": []string{"intel", "att"}, "description": "assembly syntax; default intel"},
				"fast":              map[string]any{"type": "boolean", "description": "skip the whole-program pre-pass"},
				"workers":           map[string]any{"type": "integer", "minimum": 0, "description": "bound parallel batch workers"},
				"force":             map[string]any{"type": "boolean", "description": "render a region the decoder flagged as non-code"},
				"no_externs":        map[string]any{"type": "boolean", "description": "source: omit the repeated include/extern prelude"},
				"debug_file":        map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"code_only":         map[string]any{"type": "boolean", "description": "source: replace every data initializer with a one-line note"},
				"line_addresses":    map[string]any{"type": "boolean", "description": "source: append the machine address of each line as a comment"},
				"strict_boundary":   map[string]any{"type": "boolean", "description": "keep a heuristic boundary size instead of extending it"},
				"limit":             map[string]any{"type": "integer", "description": "cap primary result rows; default 200, -1 returns all"},
				"offset":            map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N primary rows"},
				"timeout_seconds":   timeout,
				"detail":            detail,
				"deterministic":     deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_source",
			"title":       "Decompile one function to C",
			"description": "Render one recovered function as pseudo-C. The function name, address or size selects the body; data sections may be external. This is the source-mode entry; reify_lift mode=source returns the same source with the generic lift envelope. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":              path,
				"function":          map[string]any{"type": "string", "description": "function name or recovered boundary"},
				"max_symbols":       map[string]any{"type": "integer", "description": "cap symbols copied into the report; default -1 returns all"},
				"address":           map[string]any{"type": "string", "description": "start address or symbol; requires size"},
				"size":              map[string]any{"type": "string", "description": "region size in bytes; requires address"},
				"section":           map[string]any{"type": "string", "description": "decode one named executable section"},
				"callers":           map[string]any{"type": "boolean", "description": "append the direct callers of the selected function"},
				"callees":           map[string]any{"type": "boolean", "description": "append the direct callees of the selected function"},
				"self_contained":    map[string]any{"type": "boolean", "description": "bundle transitive internal callees into one self-contained C unit"},
				"class_scope":       map[string]any{"type": "boolean", "description": "append every method of the selected C++ class"},
				"class_scope_limit": map[string]any{"type": "integer", "minimum": 0, "description": "cap class-scope methods"},
				"asm_syntax":        map[string]any{"type": "string", "enum": []string{"intel", "att"}, "description": "assembly syntax; default intel"},
				"fast":              map[string]any{"type": "boolean", "description": "skip the whole-program pre-pass"},
				"workers":           map[string]any{"type": "integer", "minimum": 0, "description": "bound parallel batch workers"},
				"force":             map[string]any{"type": "boolean", "description": "render a region the decoder flagged as non-code"},
				"no_externs":        map[string]any{"type": "boolean", "description": "omit the repeated include/extern prelude"},
				"debug_file":        map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"code_only":         map[string]any{"type": "boolean", "description": "replace every data initializer with a one-line note"},
				"line_addresses":    map[string]any{"type": "boolean", "description": "append the machine address of each line as a comment"},
				"strict_boundary":   map[string]any{"type": "boolean", "description": "keep a heuristic boundary size instead of extending it"},
				"sourcemap":         map[string]any{"type": "boolean", "description": "map every emitted source line back to machine instructions"},
				"limit":             map[string]any{"type": "integer", "description": "cap primary result rows; default 200, -1 returns all"},
				"offset":            map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N primary rows"},
				"store":             map[string]any{"type": "string", "description": "project store directory for the sourcemap"},
				"timeout_seconds":   timeout,
				"detail":            detail,
				"deterministic":     deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_trace",
			"title":       "Trace machine bytes behind an address or line",
			"description": "With address: return the instruction encoding, file offset, owning function and section. With function and line: return every machine instruction behind one pseudo-source line, reusing the cached source render. A source cached before the sourcemap layer existed returns sourcemap_unavailable with reason cache_missing. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"address":         map[string]any{"type": "string", "description": "image address of the instruction"},
				"function":        map[string]any{"type": "string", "description": "function name or 0xADDR for the line form"},
				"line":            map[string]any{"type": "integer", "minimum": 1, "description": "pseudo-source line for the function form"},
				"store":           map[string]any{"type": "string", "description": "project store directory for the line form"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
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
				"jdk_version":     map[string]any{"type": "integer", "minimum": 0, "description": "JEP 238 Multi-Release JAR target JDK version (0 = highest available)"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N classes"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_project_create",
			"title":       "Create a binary project",
			"description": "Import a binary into the durable project store keyed by sha256. Only metadata and lightweight indexes are written; no function is parsed. Read-only on the input.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"store":           map[string]any{"type": "string", "description": "project store directory; defaults to the user project store"},
				"timeout_seconds": timeout, "deterministic": deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_project_list",
			"title":       "List binary projects",
			"description": "List every binary in one store with binary identity, report cache entry count, bytes and last use. Explicit projects and binaries only seen by the report cache are merged into one row. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"store":           map[string]any{"type": "string", "description": "project store directory"},
				"limit":           map[string]any{"type": "integer", "description": "cap projects; -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N projects"},
				"timeout_seconds": timeout, "deterministic": deterministic,
			}, nil),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_project_stats",
			"title":       "Report cache statistics",
			"description": "Report total bytes, entry and binary counts, the analyzer/loader version groups and the per-binary entry count and last use of one store. With project_id, report one explicit project database. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"project_id":      map[string]any{"type": "string", "description": "optional project id (binary sha256); omit for the whole store"},
				"store":           map[string]any{"type": "string", "description": "project store directory"},
				"limit":           map[string]any{"type": "integer", "description": "cap the per-binary rows; default 200, -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N binaries"},
				"timeout_seconds": timeout, "deterministic": deterministic,
			}, nil),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_project_gc",
			"title":       "Clean the project store",
			"description": "Select binaries by age or by a size budget and delete their report cache and project database. dry_run defaults to true, so the response lists the plan; pass dry_run=false to delete.",
			"inputSchema": objectSchema(map[string]any{
				"project_id":      map[string]any{"type": "string", "description": "remove only this binary; omit to apply the policy to the whole store"},
				"store":           map[string]any{"type": "string", "description": "project store directory"},
				"max_size":        map[string]any{"type": "string", "description": "keep the store under this size, for example 2GB"},
				"older_than":      map[string]any{"type": "string", "description": "remove binaries unused for this long, for example 7d or 24h"},
				"dry_run":         map[string]any{"type": "boolean", "description": "default true; false deletes the selected binaries"},
				"timeout_seconds": timeout, "deterministic": deterministic,
			}, nil),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": false, "destructiveHint": true},
		},
		{
			"name":        "reify_project_analyze",
			"title":       "Analyze a project",
			"description": "Persist LowIR, pseudo-source and SSAIR for one function or every function in a project. Cached layers are skipped, so an interrupted run resumes where it stopped.",
			"inputSchema": objectSchema(map[string]any{
				"project_id":      map[string]any{"type": "string", "description": "project id (binary sha256)"},
				"store":           map[string]any{"type": "string", "description": "project store directory"},
				"function":        map[string]any{"type": "string", "description": "function name, 0xADDR or @0xADDR"},
				"all":             map[string]any{"type": "boolean", "description": "analyze every function"},
				"force":           map[string]any{"type": "boolean", "description": "recompute even when a layer is cached"},
				"max_functions":   map[string]any{"type": "integer", "minimum": 0, "description": "cap analyze --all; 0 analyzes every function"},
				"timeout_seconds": timeout, "deterministic": deterministic,
			}, []string{"project_id"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_project_read",
			"title":       "Read a project view",
			"description": "Return the stored pseudo-source or SSAIR of one function without parsing the binary. The function must have been analyzed first.",
			"inputSchema": objectSchema(map[string]any{
				"project_id":      map[string]any{"type": "string", "description": "project id (binary sha256)"},
				"store":           map[string]any{"type": "string", "description": "project store directory"},
				"function":        map[string]any{"type": "string", "description": "function name, 0xADDR or @0xADDR"},
				"mode":            map[string]any{"type": "string", "enum": []string{"source", "ssair"}, "description": "stored view to return; default source"},
				"timeout_seconds": timeout, "deterministic": deterministic,
			}, []string{"project_id", "function"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_symbols",
			"title":       "List symbols",
			"description": "List symbols with address, size, kind and demangled name. Dynamic symbols are included. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"max_symbols":     map[string]any{"type": "integer", "description": "cap symbols; -1 returns all, 0 uses the default"},
				"limit":           map[string]any{"type": "integer", "description": "cap symbols; -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N symbols"},
				"symbols_offset":  map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N symbols before the cap"},
				"include":         map[string]any{"type": "string", "description": "origin filter: all, dynamic, local or imported"},
				"kind":            map[string]any{"type": "string", "description": "symbol kind: function, object or unknown"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"debuglink":       map[string]any{"type": "string", "description": "auto to merge .gnu_debuglink symbols"},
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
				"limit":           map[string]any{"type": "integer", "description": "cap returned functions; default 200, -1 removes the cap"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N functions"},
				"view":            map[string]any{"type": "string", "enum": []string{"functions", "fde"}, "description": "functions list or raw FDE list"},
				"count":           map[string]any{"type": "boolean", "description": "print only the FDE count"},
				"check_boundary":  map[string]any{"type": "boolean", "description": "add boundary_issues for overlap, zero size and duplicates"},
				"address":         map[string]any{"type": "string", "description": "with check_boundary, keep only the issue at this boundary address"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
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
				"program_headers": map[string]any{"type": "boolean", "description": "include ELF program headers"},
				"limit":           map[string]any{"type": "integer", "description": "cap returned sections; default 200, -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N sections"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_relocs",
			"title":       "List relocations",
			"description": "List loader relocations with address, type, symbol, value and section. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"limit":           map[string]any{"type": "integer", "description": "cap returned relocations; default 200, -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N relocations"},
				"timeout_seconds": timeout, "detail": detail, "deterministic": deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_dynamic",
			"title":       "List dynamic surface",
			"description": "List dynamic dependencies (DT_NEEDED) and dynamic symbols. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"limit":           map[string]any{"type": "integer", "description": "cap symbols and imports; default 200, -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N symbols and imports"},
				"reachability":    map[string]any{"type": "boolean", "description": "join imports with decoded call sites into reachability[]"},
				"timeout_seconds": timeout, "detail": detail, "deterministic": deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_imports",
			"title":       "List dynamic imports",
			"description": "List dynamically imported symbols with PLT stub and GOT slot addresses when the loader resolves them. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"with_plt":        map[string]any{"type": "boolean", "description": "also scan recovered PLT boundaries and sort PLT hits first"},
				"limit":           map[string]any{"type": "integer", "description": "cap returned imports; default 200, -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N imports"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"timeout_seconds": timeout, "detail": detail, "deterministic": deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_debuglink",
			"title":       "Report .gnu_debuglink",
			"description": "Report the .gnu_debuglink name and CRC, and optionally verify the referenced file and CRC32. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"verify":          map[string]any{"type": "boolean", "description": "locate the target file and compare its CRC32"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"timeout_seconds": timeout, "detail": detail, "deterministic": deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_strings",
			"title":       "Extract strings",
			"description": "Enumerate printable runs with address, file offset, section, length and encoding. This is the only enumeration entry: it lists strings and joins references (used_by, with_refs). To find a value by content use reify_search. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"min_len":         map[string]any{"type": "integer", "minimum": 0, "description": "minimum run length; default 4"},
				"sections":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "restrict to these sections"},
				"encoding":        map[string]any{"type": "string", "enum": []string{"ascii", "utf8", "utf16le", "utf16be"}, "description": "default ascii"},
				"count":           map[string]any{"type": "boolean", "description": "print only the string count"},
				"used_by":         map[string]any{"type": "string", "description": "keep strings referenced by a function containing this text"},
				"with_refs":       map[string]any{"type": "boolean", "description": "attach direct references to each string"},
				"with_xrefs":      map[string]any{"type": "boolean", "description": "alias for with_refs"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"limit":           map[string]any{"type": "integer", "description": "cap returned runs; default 200, -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N runs"},
				"timeout_seconds": timeout, "detail": detail, "deterministic": deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_dump",
			"title":       "Dump bytes",
			"description": "Render a section or address range as 16-byte hex rows with ASCII. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"section":         map[string]any{"type": "string", "description": "section to dump"},
				"address":         map[string]any{"type": "string", "description": "start address when section is empty"},
				"size":            map[string]any{"type": "integer", "minimum": 0, "description": "byte count"},
				"max_bytes":       map[string]any{"type": "integer", "minimum": 0, "description": "cap the dump; default 1 MiB"},
				"clamp":           map[string]any{"type": "boolean", "description": "stop at the section end instead of failing when a range crosses it"},
				"file_offset":     map[string]any{"type": "boolean", "description": "treat address as a raw file offset instead of a virtual address"},
				"limit":           map[string]any{"type": "integer", "description": "cap returned dump lines; default 200, -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N dump lines"},
				"timeout_seconds": timeout, "detail": detail, "deterministic": deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_addr2line",
			"title":       "Map address to line",
			"description": "Map an address through DWARF line tables. Without debug info the answer carries E_NO_DEBUG_INFO. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path": path, "address": map[string]any{"type": "string", "description": "image address"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"inline":          map[string]any{"type": "boolean", "description": "include the inline frame stack"},
				"timeout_seconds": timeout, "detail": detail, "deterministic": deterministic,
			}, []string{"path", "address"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_constants",
			"title":       "Search constants (legacy name)",
			"description": "Legacy name of reify_search; it takes the same value, kind and regex flags and returns the same constants records. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":             path,
				"value":            map[string]any{"type": "string", "description": "text, decimal or 0x hex value"},
				"kind":             map[string]any{"type": "string", "enum": []string{"string_c", "string_fixed", "bytes", "u8", "u16", "u32", "u64", "i8", "i16", "i32", "i64", "f32", "f64", "ptr"}, "description": "decoder; default string_c"},
				"min_len":          map[string]any{"type": "integer", "minimum": 0, "description": "minimum matched size in bytes"},
				"max_len":          map[string]any{"type": "integer", "minimum": 0, "description": "maximum matched size in bytes"},
				"sections":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "restrict the scan to these sections"},
				"encoding":         map[string]any{"type": "string", "enum": []string{"utf8", "ascii", "utf16le", "utf16be"}, "description": "string encoding; default utf8"},
				"case_insensitive": map[string]any{"type": "boolean", "description": "fold ascii case; default true"},
				"substring":        map[string]any{"type": "boolean", "description": "match a substring instead of the whole value"},
				"regex":            map[string]any{"type": "boolean", "description": "treat value as a regular expression over section bytes (string kinds)"},
				"limit":            map[string]any{"type": "integer", "description": "cap returned matches; default 200, -1 returns all"},
				"offset":           map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N matches"},
				"max_raw_bytes":    map[string]any{"type": "integer", "minimum": 0, "description": "bound raw_hex; default 64"},
				"max_preview":      map[string]any{"type": "integer", "minimum": 0, "description": "bound preview text; default 80"},
				"endian":           map[string]any{"type": "string", "enum": []string{"auto", "little", "big"}, "description": "numeric byte order; default auto"},
				"around":           map[string]any{"type": "integer", "minimum": 0, "description": "include N bytes before and after each match"},
				"with_refs":        map[string]any{"type": "boolean", "description": "attach direct references to each match"},
				"with_xrefs":       map[string]any{"type": "boolean", "description": "alias for with_refs"},
				"debug_file":       map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"timeout_seconds":  timeout,
				"detail":           detail,
				"deterministic":    deterministic,
			}, []string{"path", "value"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_search",
			"title":       "Search a value",
			"description": "Find any constant by value: string, bytes, integer or pointer, by exact value, substring or regex. This is the only by-value entry. To enumerate every printable string use reify_strings. Results carry address, section, preview, raw_hex and a same-value group. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":             path,
				"value":            map[string]any{"type": "string", "description": "text, decimal or 0x hex value; a regular expression when regex=true"},
				"kind":             map[string]any{"type": "string", "enum": []string{"string_c", "string_fixed", "bytes", "u8", "u16", "u32", "u64", "i8", "i16", "i32", "i64", "f32", "f64", "ptr"}, "description": "decoder; default string_c"},
				"min_len":          map[string]any{"type": "integer", "minimum": 0, "description": "minimum matched size in bytes"},
				"max_len":          map[string]any{"type": "integer", "minimum": 0, "description": "maximum matched size in bytes"},
				"sections":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "restrict the scan to these sections"},
				"encoding":         map[string]any{"type": "string", "enum": []string{"utf8", "ascii", "utf16le", "utf16be"}, "description": "string encoding; default utf8"},
				"case_insensitive": map[string]any{"type": "boolean", "description": "fold ascii case"},
				"substring":        map[string]any{"type": "boolean", "description": "match a substring instead of the whole value"},
				"regex":            map[string]any{"type": "boolean", "description": "treat value as a regular expression over section bytes (string kinds)"},
				"limit":            map[string]any{"type": "integer", "description": "cap returned matches; default 200, -1 returns all"},
				"offset":           map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N matches"},
				"max_raw_bytes":    map[string]any{"type": "integer", "minimum": 0, "description": "bound raw_hex; default 64"},
				"max_preview":      map[string]any{"type": "integer", "minimum": 0, "description": "bound preview text; default 80"},
				"endian":           map[string]any{"type": "string", "enum": []string{"auto", "little", "big"}, "description": "numeric byte order; default auto"},
				"around":           map[string]any{"type": "integer", "minimum": 0, "description": "include N bytes before and after each match"},
				"with_refs":        map[string]any{"type": "boolean", "description": "attach direct references to each match"},
				"with_xrefs":       map[string]any{"type": "boolean", "description": "alias for with_refs"},
				"debug_file":       map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"timeout_seconds":  timeout,
				"detail":           detail,
				"deterministic":    deterministic,
			}, []string{"path", "value"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_explain",
			"title":       "Explain one address",
			"description": "Merge the containing function, section, symbols, xrefs and assembly for one address. Loads the image once. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"address":         map[string]any{"type": "string", "description": "image address such as 0x3040"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"limit":           map[string]any{"type": "integer", "description": "cap returned primary rows; default 200, -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N primary rows"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path", "address"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_xref",
			"title":       "Find references",
			"description": "Find references to requested image addresses from every source: instructions (absolute/rip-relative), relocations, GOT/PLT slots and data pointers. Every answer carries coverage (scanned bytes/sections, complete/truncated, unmatched targets), so 0 hits is distinguishable from an unscanned source. This is also the constant-reference entry point. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"address":         map[string]any{"type": "string", "description": "one image address or comma-separated addresses"},
				"addresses":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "image addresses such as 0x13b5658"},
				"addrs_file":      map[string]any{"type": "string", "description": "read addresses from a file, one per line"},
				"sources":         map[string]any{"type": "string", "description": "comma-separated sources: insn,reloc,got,data; default all"},
				"max_refs":        map[string]any{"type": "integer", "minimum": 0, "description": "cap the number of hits"},
				"with_values":     map[string]any{"type": "boolean", "description": "decode the target value of each hit"},
				"from_strings":    map[string]any{"type": "string", "description": "find strings matching this regex, then xref their addresses"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"limit":           map[string]any{"type": "integer", "description": "cap returned xref rows; default 200, -1 returns all"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip the first N xref rows"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_extract",
			"title":       "Extract typed data",
			"description": "Decode one typed value or a batch at a virtual address, file offset or section. JSON carries extract plus extracts[]; --context adds byte windows. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"address":         map[string]any{"type": "string", "description": "virtual address or file offset, such as 0x13b5658"},
				"addresses":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "batch addresses; one load, extracts[] in the answer"},
				"addrs_file":      map[string]any{"type": "string", "description": "read batch addresses from a file, one per line"},
				"section":         map[string]any{"type": "string", "description": "start at this section when address is omitted"},
				"symbol":          map[string]any{"type": "string", "description": "symbol name; address and default size come from the symbol table"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"context":         map[string]any{"type": "integer", "minimum": 0, "description": "include N bytes before and after each value"},
				"range":           map[string]any{"type": "string", "description": "START:END range (end exclusive); sets address and size"},
				"kind":            map[string]any{"type": "string", "enum": []string{"string_c", "string_fixed", "bytes", "u8", "u16", "u32", "u64", "i8", "i16", "i32", "i64", "f32", "f64", "ptr", "cstr_ptr"}, "description": "decoder; default string_c"},
				"size":            map[string]any{"type": "integer", "minimum": 0, "description": "byte count for string_fixed and bytes"},
				"max_bytes":       map[string]any{"type": "integer", "minimum": 0, "description": "bound a string read; default 256"},
				"endian":          map[string]any{"type": "string", "enum": []string{"auto", "little", "big"}, "description": "numeric byte order; default auto (target order)"},
				"file_offset":     map[string]any{"type": "boolean", "description": "read address as a file offset"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
		{
			"name":        "reify_disasm",
			"title":       "Disassemble",
			"description": "Render assembly for a whole native image, one function, several comma-separated functions, or an address range. Every instruction carries function and function_name. Read-only.",
			"inputSchema": objectSchema(map[string]any{
				"path":            path,
				"function":        map[string]any{"type": "string", "description": "function name or symbol"},
				"functions":       map[string]any{"type": "string", "description": "comma-separated function names rendered into one report; mutually exclusive with function, address, range and all"},
				"address":         map[string]any{"type": "string", "description": "start address or symbol; requires size"},
				"size":            map[string]any{"type": "string", "description": "region size in bytes; requires address"},
				"range":           map[string]any{"type": "string", "description": "START:END or START-END address range (end exclusive)"},
				"all":             map[string]any{"type": "boolean", "description": "disassemble every executable section"},
				"resolve_targets": map[string]any{"type": "boolean", "description": "append resolved target addresses to annotated instructions"},
				"with_function":   map[string]any{"type": "boolean", "description": "fill the owning function on every instruction; default true"},
				"jump_tables":     map[string]any{"type": "boolean", "description": "recover switch dispatch tables"},
				"strict_boundary": map[string]any{"type": "boolean", "description": "keep a heuristic boundary size instead of extending it"},
				"debug_file":      map[string]any{"type": "string", "description": "external debuginfo file, or auto"},
				"limit":           map[string]any{"type": "integer", "minimum": -1, "description": "cap instructions[]; omitted, 0 or -1 returns all rows"},
				"offset":          map[string]any{"type": "integer", "minimum": 0, "description": "skip this many instruction rows"},
				"annotate":        map[string]any{"type": "string", "description": "structured target annotations: calls,imports,strings; default calls"},
				"timeout_seconds": timeout,
				"detail":          detail,
				"deterministic":   deterministic,
			}, []string{"path"}),
			"outputSchema": outputSchema(),
			"annotations":  map[string]any{"readOnlyHint": true},
		},
	}
	for _, tool := range result {
		name, _ := tool["name"].(string)
		if spec, ok := command.LookupMCP(name); ok {
			tool["description"] = spec.Summary
		}
	}
	return result
}

func objectSchema(properties map[string]any, required []string) map[string]any {
	if required == nil {
		required = []string{}
	}
	properties["hex"] = map[string]any{"type": "boolean", "description": "write addresses and offsets as 0x strings; sizes and counts stay numeric"}
	properties["summary"] = map[string]any{"type": "boolean", "description": "keep first/last samples, always keep key sections, and report omissions"}
	properties["store"] = map[string]any{"type": "string", "description": "project and report cache directory; empty uses the user project store"}
	properties["no_cache"] = map[string]any{"type": "boolean", "description": "bypass the project and report cache"}
	properties["refresh"] = map[string]any{"type": "boolean", "description": "recompute and overwrite the cached answer"}
	properties["cache_status"] = map[string]any{"type": "boolean", "description": "add the cache decision block to the report"}
	if _, hasPath := properties["path"]; hasPath {
		properties["loader"] = map[string]any{"type": "string", "description": "force a native loader: elf, pe, macho, coff, archive, mz, raw, ihex, srec, wasm"}
		properties["arch"] = map[string]any{"type": "string", "description": "target CPU architecture for headerless firmware (e.g. arm, cortex-m, arm64, riscv32, amd64)"}
		properties["bits"] = map[string]any{"type": "integer", "enum": []int{16, 32, 64}, "description": "target address width in bits (16, 32, or 64)"}
		properties["base_addr"] = map[string]any{"type": "string", "description": "load base address for raw binary firmware (decimal or 0x hex, e.g. 0x08000000)"}
		if _, hasEndian := properties["endian"]; !hasEndian {
			properties["endian"] = map[string]any{"type": "string", "enum": []string{"little", "big"}, "description": "target byte order for firmware: little or big"}
		} else {
			properties["target_endian"] = map[string]any{"type": "string", "enum": []string{"little", "big"}, "description": "target byte order for firmware: little or big"}
		}
	}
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
			"constants":   map[string]any{"type": "array"},
			"relocations": map[string]any{"type": "array"},
			"imports":     map[string]any{"type": "array"},
			"debuglink":   map[string]any{"type": "object"},
			"stats":       map[string]any{"type": "object"},
			"strings":     map[string]any{"type": "array"},
			"dynamic":     map[string]any{"type": "object"},
			"dump":        map[string]any{"type": "object"},
			"line":        map[string]any{"type": "object"},
			"incomplete":  map[string]any{"type": "array"},
			"data_files":  map[string]any{"type": "array"},
			"extract":     map[string]any{"type": "object"},
			"diagnostics": map[string]any{"type": "array"},
		},
		"required": []string{"schema_version", "ok", "command", "kind", "format", "diagnostics"},
	}
}
