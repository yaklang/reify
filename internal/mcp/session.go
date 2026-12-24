package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/yaklang/reify"
)

// workGroup tracks transport-independent tool work so a shutting-down server
// can stop new work, cancel in-flight requests, and wait before releasing the
// shared artifact cache.
type workGroup struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func (w *workGroup) begin() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return false
	}
	w.wg.Add(1)
	return true
}

func (w *workGroup) end() { w.wg.Done() }

func (w *workGroup) close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
}

func (w *workGroup) wait() { w.wg.Wait() }

type inFlightCall struct {
	cancel   context.CancelFunc
	canceled atomic.Bool
}

// session holds the JSON-RPC protocol state shared by stdio and HTTP
// transports. A transport supplies its own emit function and decides whether
// tools/call runs inline or in the background.
type session struct {
	errOut      io.Writer
	initialized atomic.Bool
	inFlightMu  sync.Mutex
	inFlight    map[string]*inFlightCall
	callSem     chan struct{}
	work        *workGroup

	workMu sync.Mutex
	closed bool
}

func newSession(errOut io.Writer, callSem chan struct{}, work *workGroup) *session {
	if errOut == nil {
		errOut = io.Discard
	}
	if callSem == nil {
		callSem = make(chan struct{}, maxMCPConcurrentCalls)
	}
	if work == nil {
		work = &workGroup{}
	}
	return &session{
		errOut:   errOut,
		inFlight: make(map[string]*inFlightCall),
		callSem:  callSem,
		work:     work,
	}
}

// beginWork registers one tool-call unit on both the session and its shared
// work group. Closing either side prevents new units from starting.
func (s *session) beginWork() bool {
	s.workMu.Lock()
	defer s.workMu.Unlock()
	if s.closed {
		return false
	}
	return s.work.begin()
}

func (s *session) endWork() { s.work.end() }

// close stops accepting new work for this session and cancels every active
// tool call. It does not wait; callers wait on the relevant workGroup.
func (s *session) close() {
	s.workMu.Lock()
	s.closed = true
	s.workMu.Unlock()
	s.cancelInFlight()
}

func (s *session) cancelInFlight() {
	s.inFlightMu.Lock()
	calls := make([]*inFlightCall, 0, len(s.inFlight))
	for _, call := range s.inFlight {
		calls = append(calls, call)
	}
	s.inFlightMu.Unlock()
	for _, call := range calls {
		call.canceled.Store(true)
		call.cancel()
	}
}

func hasRPCID(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && string(trimmed) != "null"
}

func (s *session) handle(ctx context.Context, payload []byte, emit func(rpcResponse), asyncTools bool) {
	var request rpcRequest
	if err := json.Unmarshal(payload, &request); err != nil {
		emit(rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
		})
		return
	}
	hasID := hasRPCID(request.ID)
	respond := func(result any, rpcErr *rpcError) {
		if !hasID {
			return
		}
		emit(rpcResponse{JSONRPC: "2.0", ID: request.ID, Result: result, Error: rpcErr})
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
		s.dispatchToolCall(ctx, request.ID, hasID, request.Params, emit, asyncTools)
	default:
		if hasID {
			emit(rpcResponse{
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

func (s *session) handleCancelled(params json.RawMessage) {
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

func (s *session) dispatchToolCall(ctx context.Context, id json.RawMessage, hasID bool, params json.RawMessage, emit func(rpcResponse), async bool) {
	if !s.beginWork() {
		return
	}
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

	run := func() {
		defer func() {
			cancel()
			if key != "" {
				s.inFlightMu.Lock()
				if s.inFlight[key] == call {
					delete(s.inFlight, key)
				}
				s.inFlightMu.Unlock()
			}
			s.endWork()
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
		emit(rpcResponse{JSONRPC: "2.0", ID: idCopy, Result: result, Error: rpcErr})
	}
	if async {
		go run()
	} else {
		run()
	}
}

func (s *session) initializeResult(params json.RawMessage) map[string]any {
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

func (s *session) callTool(ctx context.Context, raw json.RawMessage) (any, *rpcError) {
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
