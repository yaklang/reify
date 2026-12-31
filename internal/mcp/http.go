package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yaklang/yaklang/common/yak/binary/service"
)

// HTTP endpoint paths. A single listener hosts the current Streamable HTTP
// endpoint and the legacy 2024-11-05 HTTP+SSE pair.
const (
	httpMCPPath      = "/mcp"
	httpSSEPath      = "/sse"
	httpMessagesPath = "/messages"

	defaultHTTPSessionTTL  = 30 * time.Minute
	defaultHTTPMaxSessions = 128
	legacyEventBufferSize  = 64
	serverEventBufferSize  = 32
	defaultSSEKeepAlive    = 15 * time.Second
)

var (
	errServerClosing   = errors.New("server is closing")
	errTooManySessions = errors.New("too many MCP sessions")
)

// HTTPOptions configures the HTTP transports. Zero values select safe default
// session limits and disable bearer authentication.
type HTTPOptions struct {
	AuthToken    string
	ErrOut       io.Writer
	SessionTTL   time.Duration
	MaxSessions  int
	SSEKeepAlive time.Duration
}

// ValidateHTTPListen checks an HTTP listen address and requires a token when
// the server would bind beyond loopback.
func ValidateHTTPListen(addr, token string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return errors.New("HTTP listen address is empty")
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid HTTP listen address %q: %w", addr, err)
	}
	if strings.TrimSpace(token) == "" && !isLoopbackHost(host) {
		return fmt.Errorf("refusing non-loopback listen %q without authentication; set --auth-token or REIFY_MCP_AUTH_TOKEN", addr)
	}
	return nil
}

func isLoopbackHost(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

type httpSession struct {
	id           string
	proto        *session
	ctx          context.Context
	cancel       context.CancelFunc
	lastUsed     atomic.Int64
	serverEvents chan json.RawMessage
}

type legacySession struct {
	id     string
	proto  *session
	ctx    context.Context
	cancel context.CancelFunc
	events chan rpcResponse
}

// HTTPServer serves the MCP tool surface over Streamable HTTP at /mcp and the
// legacy HTTP+SSE transport at /sse and /messages.
type HTTPServer struct {
	errOut       io.Writer
	token        string
	sessionTTL   time.Duration
	maxSessions  int
	sseKeepAlive time.Duration

	baseCtx      context.Context
	cancelBase   context.CancelFunc
	releaseCache func()
	callSem      chan struct{}
	work         *workGroup

	closeOnce sync.Once
	mu        sync.Mutex
	closing   bool
	reqWG     sync.WaitGroup

	streamSessions map[string]*httpSession
	legacySessions map[string]*legacySession
}

// NewHTTPServer builds an HTTP transport handler. Call Close when the server
// stops to cancel active sessions and release the shared artifact cache.
func NewHTTPServer(options HTTPOptions) *HTTPServer {
	errOut := options.ErrOut
	if errOut == nil {
		errOut = io.Discard
	}
	ttl := options.SessionTTL
	if ttl <= 0 {
		ttl = defaultHTTPSessionTTL
	}
	maxSessions := options.MaxSessions
	if maxSessions <= 0 {
		maxSessions = defaultHTTPMaxSessions
	}
	keepAlive := options.SSEKeepAlive
	if keepAlive <= 0 {
		keepAlive = defaultSSEKeepAlive
	}
	baseCtx, cancelBase := context.WithCancel(context.Background())
	baseCtx, releaseCache := service.WithArtifactCache(baseCtx)
	return &HTTPServer{
		errOut:         errOut,
		token:          strings.TrimSpace(options.AuthToken),
		sessionTTL:     ttl,
		maxSessions:    maxSessions,
		sseKeepAlive:   keepAlive,
		baseCtx:        baseCtx,
		cancelBase:     cancelBase,
		releaseCache:   releaseCache,
		callSem:        make(chan struct{}, maxMCPConcurrentCalls),
		work:           &workGroup{},
		streamSessions: make(map[string]*httpSession),
		legacySessions: make(map[string]*legacySession),
	}
}

// ServeHTTP starts both HTTP transports on addr and shuts them down when ctx
// is canceled.
func ServeHTTP(ctx context.Context, addr string, options HTTPOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ValidateHTTPListen(addr, options.AuthToken); err != nil {
		return err
	}
	if options.ErrOut == nil {
		options.ErrOut = io.Discard
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	handler := NewHTTPServer(options)
	defer handler.Close()
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	fmt.Fprintf(options.ErrOut, "reify mcp: listening on http://%s%s (legacy SSE: %s, %s)\n",
		ln.Addr().String(), httpMCPPath, httpSSEPath, httpMessagesPath)
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(ln) }()
	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	closeDone := make(chan struct{})
	go func() {
		handler.Close()
		close(closeDone)
	}()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	shutdownErr := server.Shutdown(shutdownCtx)
	cancel()
	if shutdownErr != nil {
		_ = server.Close()
	}
	<-closeDone
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return shutdownErr
}

func (h *HTTPServer) beginRequest() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return false
	}
	h.reqWG.Add(1)
	return true
}

// Close cancels all sessions, waits for in-flight requests and tool calls,
// and releases the shared artifact cache. It is safe to call more than once.
func (h *HTTPServer) Close() {
	h.closeOnce.Do(func() {
		h.mu.Lock()
		h.closing = true
		streams := make([]*httpSession, 0, len(h.streamSessions))
		for _, sess := range h.streamSessions {
			streams = append(streams, sess)
		}
		h.streamSessions = make(map[string]*httpSession)
		legacies := make([]*legacySession, 0, len(h.legacySessions))
		for _, sess := range h.legacySessions {
			legacies = append(legacies, sess)
		}
		h.legacySessions = make(map[string]*legacySession)
		h.mu.Unlock()

		h.work.close()
		for _, sess := range streams {
			sess.proto.close()
			sess.cancel()
		}
		for _, sess := range legacies {
			sess.proto.close()
			sess.cancel()
		}
		h.cancelBase()
		h.reqWG.Wait()
		h.work.wait()
		h.releaseCache()
	})
}

// ServeHTTP routes requests to the Streamable HTTP or legacy HTTP+SSE surface.
func (h *HTTPServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.beginRequest() {
		http.Error(w, "reify mcp: server is shutting down", http.StatusServiceUnavailable)
		return
	}
	defer h.reqWG.Done()
	if !h.authorize(w, r) {
		return
	}
	if !h.originAllowed(w, r) {
		return
	}
	switch r.URL.Path {
	case httpMCPPath:
		h.serveStreamable(w, r)
	case httpSSEPath:
		h.serveLegacySSE(w, r)
	case httpMessagesPath:
		h.serveLegacyMessages(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h *HTTPServer) authorize(w http.ResponseWriter, r *http.Request) bool {
	if h.token == "" {
		return true
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") ||
		subtle.ConstantTimeCompare([]byte(parts[1]), []byte(h.token)) != 1 {
		w.Header().Set("WWW-Authenticate", `Bearer realm="reify-mcp"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func (h *HTTPServer) originAllowed(w http.ResponseWriter, r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		!isLoopbackHost(parsed.Hostname()) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return false
	}
	return true
}

func writeRPCResponse(w http.ResponseWriter, status int, response rpcResponse) {
	payload, err := encodeRPCResponse(response)
	if err != nil {
		http.Error(w, "encode response: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

func writeRPCError(w http.ResponseWriter, status, code int, message string) {
	writeRPCResponse(w, status, rpcResponse{
		JSONRPC: "2.0",
		ID:      json.RawMessage("null"),
		Error:   &rpcError{Code: code, Message: message},
	})
}

func readHTTPBody(w http.ResponseWriter, r *http.Request) ([]byte, int, error) {
	if r.ContentLength > maxMCPContentLength {
		return nil, http.StatusRequestEntityTooLarge,
			fmt.Errorf("request body exceeds maximum size of %d bytes", maxMCPContentLength)
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMCPContentLength))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, http.StatusRequestEntityTooLarge,
				fmt.Errorf("request body exceeds maximum size of %d bytes", maxMCPContentLength)
		}
		return nil, http.StatusBadRequest, fmt.Errorf("read request body: %w", err)
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, http.StatusBadRequest, errors.New("empty request body")
	}
	return body, 0, nil
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  *string         `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

func (e *rpcEnvelope) hasID() bool {
	return hasRPCID(e.ID)
}

func parseRPCEnvelope(body []byte) (*rpcEnvelope, *rpcError) {
	trimmed := bytes.TrimSpace(body)
	if !json.Valid(trimmed) {
		return nil, &rpcError{Code: -32700, Message: "parse error: invalid JSON"}
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, &rpcError{Code: -32600, Message: "invalid request: expected one JSON-RPC object (batching is not supported)"}
	}
	var env rpcEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, &rpcError{Code: -32600, Message: "invalid request: " + err.Error()}
	}
	if env.JSONRPC != "2.0" {
		return nil, &rpcError{Code: -32600, Message: `invalid request: jsonrpc must be "2.0"`}
	}
	if env.Method == nil {
		hasResult := len(bytes.TrimSpace(env.Result)) > 0
		hasError := len(bytes.TrimSpace(env.Error)) > 0
		if len(bytes.TrimSpace(env.ID)) == 0 || hasResult == hasError {
			return nil, &rpcError{Code: -32600, Message: "invalid request: malformed JSON-RPC response"}
		}
		return &env, nil
	}
	if *env.Method == "" {
		return nil, &rpcError{Code: -32600, Message: "invalid request: method is empty"}
	}
	return &env, nil
}

func parseAcceptQualities(header string) map[string]float64 {
	qualities := make(map[string]float64)
	for _, part := range strings.Split(header, ",") {
		media, params, err := mime.ParseMediaType(strings.TrimSpace(part))
		if err != nil {
			continue
		}
		q := 1.0
		if rawQ, ok := params["q"]; ok {
			parsed, err := strconv.ParseFloat(rawQ, 64)
			if err != nil || parsed < 0 || parsed > 1 {
				continue
			}
			q = parsed
		}
		if q <= 0 {
			continue
		}
		media = strings.ToLower(media)
		if q > qualities[media] {
			qualities[media] = q
		}
	}
	return qualities
}

// negotiateStreamableAccept requires both media types and reports whether the
// client prefers an SSE response over JSON.
func negotiateStreamableAccept(header string) (preferSSE bool, ok bool) {
	qualities := parseAcceptQualities(header)
	jsonQ, jsonOK := qualities["application/json"]
	sseQ, sseOK := qualities["text/event-stream"]
	if !jsonOK || !sseOK {
		return false, false
	}
	return sseQ > jsonQ, true
}

func acceptsEventStream(header string) bool {
	qualities := parseAcceptQualities(header)
	return qualities["text/event-stream"] > 0
}

func (s *httpSession) queueServerMessage(payload []byte) bool {
	if len(payload) == 0 {
		return false
	}
	message := append(json.RawMessage(nil), payload...)
	select {
	case s.serverEvents <- message:
		return true
	case <-s.ctx.Done():
		return false
	default:
		return false
	}
}

func isJSONContentType(header string) bool {
	media, _, err := mime.ParseMediaType(strings.TrimSpace(header))
	return err == nil && strings.EqualFold(media, "application/json")
}

func validProtocolHeader(r *http.Request) bool {
	raw := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version"))
	if raw == "" {
		return true
	}
	switch raw {
	case "2024-11-05", "2025-03-26", "2025-06-18":
		return true
	default:
		return false
	}
}

func newSessionID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func (h *HTTPServer) pruneExpiredLocked(now time.Time) []*httpSession {
	var expired []*httpSession
	for id, sess := range h.streamSessions {
		if now.Sub(time.Unix(0, sess.lastUsed.Load())) > h.sessionTTL {
			delete(h.streamSessions, id)
			expired = append(expired, sess)
		}
	}
	return expired
}

func closeStreamSessions(sessions []*httpSession) {
	for _, sess := range sessions {
		sess.proto.close()
		sess.cancel()
	}
}

func (h *HTTPServer) createStreamSession() (*httpSession, error) {
	var expired []*httpSession
	h.mu.Lock()
	if h.closing {
		h.mu.Unlock()
		return nil, errServerClosing
	}
	now := time.Now()
	expired = h.pruneExpiredLocked(now)
	if len(h.streamSessions)+len(h.legacySessions) >= h.maxSessions {
		h.mu.Unlock()
		closeStreamSessions(expired)
		return nil, errTooManySessions
	}
	id, err := newSessionID()
	if err != nil {
		h.mu.Unlock()
		closeStreamSessions(expired)
		return nil, err
	}
	ctx, cancel := context.WithCancel(h.baseCtx)
	sess := &httpSession{
		id:           id,
		proto:        newSession(h.errOut, h.callSem, h.work),
		ctx:          ctx,
		cancel:       cancel,
		serverEvents: make(chan json.RawMessage, serverEventBufferSize),
	}
	sess.lastUsed.Store(now.UnixNano())
	h.streamSessions[id] = sess
	h.mu.Unlock()
	closeStreamSessions(expired)
	return sess, nil
}

func (h *HTTPServer) createLegacySession() (*legacySession, error) {
	var expired []*httpSession
	h.mu.Lock()
	if h.closing {
		h.mu.Unlock()
		return nil, errServerClosing
	}
	now := time.Now()
	expired = h.pruneExpiredLocked(now)
	if len(h.streamSessions)+len(h.legacySessions) >= h.maxSessions {
		h.mu.Unlock()
		closeStreamSessions(expired)
		return nil, errTooManySessions
	}
	id, err := newSessionID()
	if err != nil {
		h.mu.Unlock()
		closeStreamSessions(expired)
		return nil, err
	}
	ctx, cancel := context.WithCancel(h.baseCtx)
	sess := &legacySession{
		id:     id,
		proto:  newSession(h.errOut, h.callSem, h.work),
		ctx:    ctx,
		cancel: cancel,
		events: make(chan rpcResponse, legacyEventBufferSize),
	}
	h.legacySessions[id] = sess
	h.mu.Unlock()
	closeStreamSessions(expired)
	return sess, nil
}

func (h *HTTPServer) getStreamSession(id string) (*httpSession, bool) {
	now := time.Now()
	h.mu.Lock()
	sess, ok := h.streamSessions[id]
	if ok && now.Sub(time.Unix(0, sess.lastUsed.Load())) > h.sessionTTL {
		delete(h.streamSessions, id)
		h.mu.Unlock()
		sess.proto.close()
		sess.cancel()
		return nil, false
	}
	if ok {
		sess.lastUsed.Store(now.UnixNano())
	}
	h.mu.Unlock()
	return sess, ok
}

func (h *HTTPServer) removeStreamSession(id string) bool {
	h.mu.Lock()
	sess, ok := h.streamSessions[id]
	if ok {
		delete(h.streamSessions, id)
	}
	h.mu.Unlock()
	if ok {
		sess.proto.close()
		sess.cancel()
	}
	return ok
}

func (h *HTTPServer) getLegacySession(id string) (*legacySession, bool) {
	h.mu.Lock()
	sess, ok := h.legacySessions[id]
	h.mu.Unlock()
	return sess, ok
}

func (h *HTTPServer) removeLegacySession(id string, target *legacySession) {
	h.mu.Lock()
	if h.legacySessions[id] == target {
		delete(h.legacySessions, id)
	}
	h.mu.Unlock()
	target.proto.close()
	target.cancel()
}

func sessionErrorStatus(err error) int {
	switch {
	case errors.Is(err, errTooManySessions):
		return http.StatusServiceUnavailable
	case errors.Is(err, errServerClosing):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func bindRequestContext(r *http.Request, base context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(base)
	stop := context.AfterFunc(r.Context(), cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func (h *HTTPServer) serveStreamable(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.serveStreamableGet(w, r)
	case http.MethodPost:
		h.serveStreamablePost(w, r)
	case http.MethodDelete:
		h.serveStreamableDelete(w, r)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *HTTPServer) serveStreamableGet(w http.ResponseWriter, r *http.Request) {
	if !validProtocolHeader(r) {
		http.Error(w, "unsupported MCP-Protocol-Version", http.StatusBadRequest)
		return
	}
	if !acceptsEventStream(r.Header.Get("Accept")) {
		http.Error(w, "Accept must list text/event-stream", http.StatusNotAcceptable)
		return
	}
	id := strings.TrimSpace(r.Header.Get("Mcp-Session-Id"))
	if id == "" {
		http.Error(w, "missing Mcp-Session-Id", http.StatusBadRequest)
		return
	}
	sess, ok := h.getStreamSession(id)
	if !ok {
		http.Error(w, "MCP session not found", http.StatusNotFound)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return
	}
	flusher.Flush()
	sess.lastUsed.Store(time.Now().UnixNano())
	ticker := time.NewTicker(h.sseKeepAlive)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sess.ctx.Done():
			return
		case message := <-sess.serverEvents:
			if len(message) == 0 {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", message); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			sess.lastUsed.Store(time.Now().UnixNano())
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (h *HTTPServer) serveStreamableDelete(w http.ResponseWriter, r *http.Request) {
	if !validProtocolHeader(r) {
		http.Error(w, "unsupported MCP-Protocol-Version", http.StatusBadRequest)
		return
	}
	id := strings.TrimSpace(r.Header.Get("Mcp-Session-Id"))
	if id == "" {
		http.Error(w, "missing Mcp-Session-Id", http.StatusBadRequest)
		return
	}
	if !h.removeStreamSession(id) {
		http.Error(w, "MCP session not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *HTTPServer) serveStreamablePost(w http.ResponseWriter, r *http.Request) {
	preferSSE, ok := negotiateStreamableAccept(r.Header.Get("Accept"))
	if !ok {
		http.Error(w, "Accept must list application/json and text/event-stream", http.StatusNotAcceptable)
		return
	}
	if !isJSONContentType(r.Header.Get("Content-Type")) {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	body, status, err := readHTTPBody(w, r)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	env, rpcErr := parseRPCEnvelope(body)
	if rpcErr != nil {
		writeRPCError(w, http.StatusBadRequest, rpcErr.Code, rpcErr.Message)
		return
	}
	if env.Method != nil && *env.Method == "initialize" {
		if strings.TrimSpace(r.Header.Get("Mcp-Session-Id")) != "" {
			http.Error(w, "initialize must not include Mcp-Session-Id", http.StatusBadRequest)
			return
		}
		if !env.hasID() {
			writeRPCError(w, http.StatusBadRequest, -32600, "initialize must be a JSON-RPC request with an id")
			return
		}
		h.serveStreamableInitialize(w, r, body, env, preferSSE)
		return
	}
	if !validProtocolHeader(r) {
		http.Error(w, "unsupported MCP-Protocol-Version", http.StatusBadRequest)
		return
	}
	sid := strings.TrimSpace(r.Header.Get("Mcp-Session-Id"))
	if sid == "" {
		http.Error(w, "missing Mcp-Session-Id", http.StatusBadRequest)
		return
	}
	sess, ok := h.getStreamSession(sid)
	if !ok {
		http.Error(w, "MCP session not found", http.StatusNotFound)
		return
	}
	if env.Method == nil {
		// A JSON-RPC response from the client is accepted and discarded: this
		// server does not currently issue server-to-client requests.
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if !env.hasID() {
		sess.proto.handle(sess.ctx, body, func(rpcResponse) {}, true)
		w.WriteHeader(http.StatusAccepted)
		return
	}
	ctx, done := bindRequestContext(r, sess.ctx)
	defer done()
	h.respondStreamable(w, ctx, sess, body, env, preferSSE)
}

func (h *HTTPServer) serveStreamableInitialize(w http.ResponseWriter, r *http.Request, body []byte, env *rpcEnvelope, preferSSE bool) {
	sess, err := h.createStreamSession()
	if err != nil {
		http.Error(w, err.Error(), sessionErrorStatus(err))
		return
	}
	keep := false
	defer func() {
		if !keep {
			h.removeStreamSession(sess.id)
		}
	}()
	ctx, done := bindRequestContext(r, sess.ctx)
	defer done()
	if preferSSE {
		w.Header().Set("Mcp-Session-Id", sess.id)
		response, completed := h.respondStreamable(w, ctx, sess, body, env, true)
		if completed && response.Error == nil {
			keep = true
		}
		return
	}
	response := h.dispatchStreamRequest(sess, ctx, body, env)
	if response.Error != nil {
		writeRPCResponse(w, http.StatusOK, response)
		return
	}
	keep = true
	w.Header().Set("Mcp-Session-Id", sess.id)
	writeRPCResponse(w, http.StatusOK, response)
}

// respondStreamable writes one JSON-RPC request response either as JSON or as
// a Streamable HTTP SSE stream. The SSE path flushes headers immediately,
// sends keepalive comments while work runs, then emits one message event and
// closes.
func (h *HTTPServer) respondStreamable(w http.ResponseWriter, ctx context.Context, sess *httpSession, body []byte, env *rpcEnvelope, preferSSE bool) (rpcResponse, bool) {
	if !preferSSE {
		response := h.dispatchStreamRequest(sess, ctx, body, env)
		writeRPCResponse(w, http.StatusOK, response)
		return response, true
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		response := h.dispatchStreamRequest(sess, ctx, body, env)
		writeRPCResponse(w, http.StatusOK, response)
		return response, true
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return rpcResponse{}, false
	}
	flusher.Flush()
	results := make(chan rpcResponse, 1)
	go func() {
		results <- h.dispatchStreamRequest(sess, ctx, body, env)
	}()
	ticker := time.NewTicker(h.sseKeepAlive)
	defer ticker.Stop()
	for {
		select {
		case response := <-results:
			payload, err := encodeRPCResponse(response)
			if err != nil {
				fmt.Fprintf(h.errOut, "reify mcp: encode SSE response: %v\n", err)
				return rpcResponse{}, false
			}
			if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload); err != nil {
				return rpcResponse{}, false
			}
			flusher.Flush()
			return response, true
		case <-ticker.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return rpcResponse{}, false
			}
			flusher.Flush()
		case <-ctx.Done():
			return rpcResponse{}, false
		}
	}
}

func (h *HTTPServer) dispatchStreamRequest(sess *httpSession, ctx context.Context, body []byte, env *rpcEnvelope) rpcResponse {
	var responses []rpcResponse
	sess.proto.handle(ctx, body, func(response rpcResponse) {
		responses = append(responses, response)
	}, false)
	if len(responses) > 0 {
		return responses[0]
	}
	// A synchronous request produced no response only when it was cancelled
	// (notifications/cancelled, session close, or client disconnect).
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      env.ID,
		Error:   &rpcError{Code: -32000, Message: "request cancelled"},
	}
}

func (h *HTTPServer) serveLegacySSE(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	sess, err := h.createLegacySession()
	if err != nil {
		http.Error(w, err.Error(), sessionErrorStatus(err))
		return
	}
	defer h.removeLegacySession(sess.id, sess)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	endpoint := httpMessagesPath + "?sessionId=" + url.QueryEscape(sess.id)
	if _, err := fmt.Fprintf(w, "event: endpoint\ndata: %s\n\n", endpoint); err != nil {
		return
	}
	flusher.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sess.ctx.Done():
			return
		case response := <-sess.events:
			payload, err := encodeRPCResponse(response)
			if err != nil {
				fmt.Fprintf(h.errOut, "reify mcp: encode SSE response: %v\n", err)
				return
			}
			if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (h *HTTPServer) serveLegacyMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ids := r.URL.Query()["sessionId"]
	if len(ids) != 1 || strings.TrimSpace(ids[0]) == "" {
		http.Error(w, "missing or invalid sessionId", http.StatusBadRequest)
		return
	}
	sess, ok := h.getLegacySession(ids[0])
	if !ok {
		http.Error(w, "MCP session not found", http.StatusNotFound)
		return
	}
	body, status, err := readHTTPBody(w, r)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	env, rpcErr := parseRPCEnvelope(body)
	if rpcErr != nil {
		writeRPCError(w, http.StatusBadRequest, rpcErr.Code, rpcErr.Message)
		return
	}
	if env.Method == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	sess.proto.handle(sess.ctx, body, func(response rpcResponse) {
		select {
		case sess.events <- response:
		case <-sess.ctx.Done():
		}
	}, true)
	w.WriteHeader(http.StatusAccepted)
}
