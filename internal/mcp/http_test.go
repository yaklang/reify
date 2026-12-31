package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func newTestHTTPServer(t *testing.T, options HTTPOptions) (*HTTPServer, *httptest.Server) {
	t.Helper()
	handler := NewHTTPServer(options)
	server := httptest.NewServer(handler)
	t.Cleanup(func() {
		handler.Close()
		server.Close()
	})
	return handler, server
}

func doJSONRequest(t *testing.T, client *http.Client, method, endpoint, body string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
	}
	for key, value := range headers {
		if value == "" {
			req.Header.Del(key)
		} else {
			req.Header.Set(key, value)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, payload
}

func initializeHTTP(t *testing.T, client *http.Client, endpoint string, headers map[string]string) (string, rpcResponse) {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"http-test","version":"0"}}}`
	resp, payload := doJSONRequest(t, client, http.MethodPost, endpoint, body, headers)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initialize status=%d body=%s", resp.StatusCode, payload)
	}
	sessionID := resp.Header.Get("Mcp-Session-Id")
	if sessionID == "" {
		t.Fatal("initialize response missing Mcp-Session-Id")
	}
	var decoded rpcResponse
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("decode initialize: %v (%s)", err, payload)
	}
	if decoded.Error != nil {
		t.Fatalf("initialize error: %+v", decoded.Error)
	}
	return sessionID, decoded
}

func sessionHeaders(sessionID string) map[string]string {
	return map[string]string{
		"Mcp-Session-Id":       sessionID,
		"MCP-Protocol-Version": protocolVersion,
	}
}

func decodeRPCResponse(t *testing.T, payload []byte) rpcResponse {
	t.Helper()
	var response rpcResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatalf("decode JSON-RPC response: %v (%s)", err, payload)
	}
	return response
}

type sseTestEvent struct {
	event string
	data  string
}

func parseSSEEvents(payload []byte) []sseTestEvent {
	var events []sseTestEvent
	var current sseTestEvent
	for _, line := range strings.Split(string(payload), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			if current.event != "" || current.data != "" {
				events = append(events, current)
				current = sseTestEvent{}
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			current.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		}
		if strings.HasPrefix(line, "data:") {
			value := strings.TrimPrefix(line, "data:")
			value = strings.TrimPrefix(value, " ")
			if current.data != "" {
				current.data += "\n"
			}
			current.data += value
		}
	}
	if current.event != "" || current.data != "" {
		events = append(events, current)
	}
	return events
}

func readNextSSEMessage(t *testing.T, reader *bufio.Reader) (string, string) {
	t.Helper()
	var event, data string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE stream: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if event != "" || data != "" {
				return event, data
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		}
		if strings.HasPrefix(line, "data:") {
			value := strings.TrimPrefix(line, "data:")
			value = strings.TrimPrefix(value, " ")
			if data != "" {
				data += "\n"
			}
			data += value
		}
	}
}

func TestHTTPStreamableLifecycle(t *testing.T) {
	_, server := newTestHTTPServer(t, HTTPOptions{})
	client := server.Client()
	endpoint := server.URL + httpMCPPath

	sessionID, init := initializeHTTP(t, client, endpoint, nil)
	result, ok := init.Result.(map[string]any)
	if !ok {
		t.Fatalf("initialize result: %#v", init.Result)
	}
	if result["protocolVersion"] != protocolVersion {
		t.Fatalf("protocolVersion=%v want %s", result["protocolVersion"], protocolVersion)
	}
	serverInfo, _ := result["serverInfo"].(map[string]any)
	if serverInfo["name"] != serverName {
		t.Fatalf("serverInfo=%v", serverInfo)
	}

	resp, payload := doJSONRequest(t, client, http.MethodPost, endpoint,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`, sessionHeaders(sessionID))
	if resp.StatusCode != http.StatusAccepted || len(payload) != 0 {
		t.Fatalf("initialized notification: status=%d body=%q", resp.StatusCode, payload)
	}

	resp, payload = doJSONRequest(t, client, http.MethodPost, endpoint,
		`{"jsonrpc":"2.0","id":99,"result":{}}`, sessionHeaders(sessionID))
	if resp.StatusCode != http.StatusAccepted || len(payload) != 0 {
		t.Fatalf("client response status=%d body=%q want 202 with no body", resp.StatusCode, payload)
	}

	resp, payload = doJSONRequest(t, client, http.MethodPost, endpoint,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`, sessionHeaders(sessionID))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ping status=%d body=%s", resp.StatusCode, payload)
	}
	if ping := decodeRPCResponse(t, payload); ping.Error != nil || ping.Result == nil {
		t.Fatalf("ping response: %+v", ping)
	}

	resp, payload = doJSONRequest(t, client, http.MethodPost, endpoint,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}`, sessionHeaders(sessionID))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list status=%d body=%s", resp.StatusCode, payload)
	}
	var list struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(payload, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Result.Tools) != 4 {
		t.Fatalf("tools/list count=%d want 4", len(list.Result.Tools))
	}

	if runtime.GOOS == "linux" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		args, err := json.Marshal(map[string]any{
			"name": "reify_inspect",
			"arguments": map[string]any{
				"path": exe, "view": "detect", "detail": "summary", "deterministic": true,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		callBody := fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":%s}`, args)
		resp, payload = doJSONRequest(t, client, http.MethodPost, endpoint, callBody, sessionHeaders(sessionID))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("tools/call status=%d body=%s", resp.StatusCode, payload)
		}
		var call struct {
			Result struct {
				IsError           bool           `json:"isError"`
				StructuredContent map[string]any `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal(payload, &call); err != nil {
			t.Fatal(err)
		}
		if call.Result.IsError || call.Result.StructuredContent["ok"] != true {
			t.Fatalf("tools/call: %s", payload)
		}
	}

	resp, payload = doJSONRequest(t, client, http.MethodDelete, endpoint, "", sessionHeaders(sessionID))
	if resp.StatusCode != http.StatusNoContent || len(payload) != 0 {
		t.Fatalf("delete session: status=%d body=%q", resp.StatusCode, payload)
	}
	resp, _ = doJSONRequest(t, client, http.MethodPost, endpoint,
		`{"jsonrpc":"2.0","id":5,"method":"ping"}`, sessionHeaders(sessionID))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("request after delete: status=%d want 404", resp.StatusCode)
	}
}

func TestHTTPStreamableRejectsInvalidRequests(t *testing.T) {
	handler, server := newTestHTTPServer(t, HTTPOptions{})
	client := server.Client()
	endpoint := server.URL + httpMCPPath
	validBody := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	t.Run("accept header", func(t *testing.T) {
		cases := []struct {
			name  string
			value string
		}{
			{"missing", ""},
			{"json only", "application/json"},
			{"sse only", "text/event-stream"},
			{"zero quality", "application/json;q=0, text/event-stream"},
		}
		for _, tc := range cases {
			resp, _ := doJSONRequest(t, client, http.MethodPost, endpoint, validBody,
				map[string]string{"Accept": tc.value})
			if resp.StatusCode != http.StatusNotAcceptable {
				t.Errorf("%s: status=%d want 406", tc.name, resp.StatusCode)
			}
		}
	})

	t.Run("content type", func(t *testing.T) {
		for _, value := range []string{"", "text/plain", "application/xml"} {
			resp, _ := doJSONRequest(t, client, http.MethodPost, endpoint, validBody,
				map[string]string{"Content-Type": value})
			if resp.StatusCode != http.StatusUnsupportedMediaType {
				t.Errorf("Content-Type %q: status=%d want 415", value, resp.StatusCode)
			}
		}
	})

	t.Run("parse and envelope errors", func(t *testing.T) {
		cases := []struct {
			name string
			body string
			code int
		}{
			{"malformed", `{`, -32700},
			{"batch", `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, -32600},
			{"wrong version", `{"jsonrpc":"1.0","id":1,"method":"ping"}`, -32600},
			{"empty method", `{"jsonrpc":"2.0","id":1,"method":""}`, -32600},
			{"init notification", `{"jsonrpc":"2.0","method":"initialize","params":{}}`, -32600},
		}
		for _, tc := range cases {
			resp, payload := doJSONRequest(t, client, http.MethodPost, endpoint, tc.body, nil)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("%s: status=%d want 400 (%s)", tc.name, resp.StatusCode, payload)
				continue
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("%s: Content-Type=%q", tc.name, ct)
			}
			decoded := decodeRPCResponse(t, payload)
			if decoded.Error == nil || decoded.Error.Code != tc.code {
				t.Errorf("%s: error=%+v want code %d", tc.name, decoded.Error, tc.code)
			}
		}
	})

	t.Run("session and protocol checks", func(t *testing.T) {
		sessionID, _ := initializeHTTP(t, client, endpoint, nil)
		var payload []byte
		resp, _ := doJSONRequest(t, client, http.MethodPost, endpoint,
			`{"jsonrpc":"2.0","id":2,"method":"ping"}`, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("missing session: status=%d want 400", resp.StatusCode)
		}
		resp, _ = doJSONRequest(t, client, http.MethodPost, endpoint,
			`{"jsonrpc":"2.0","id":2,"method":"ping"}`, map[string]string{"Mcp-Session-Id": "not-a-session"})
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("unknown session: status=%d want 404", resp.StatusCode)
		}
		resp, _ = doJSONRequest(t, client, http.MethodPost, endpoint,
			`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
			map[string]string{"Mcp-Session-Id": sessionID, "MCP-Protocol-Version": "1999-01-01"})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("unsupported protocol header: status=%d want 400", resp.StatusCode)
		}
		resp, _ = doJSONRequest(t, client, http.MethodPost, endpoint,
			`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{}}`,
			map[string]string{"Mcp-Session-Id": sessionID})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("initialize with session: status=%d want 400", resp.StatusCode)
		}
		resp, _ = doJSONRequest(t, client, http.MethodPost, endpoint,
			`{"jsonrpc":"2.0","id":2,"method":"ping"}`, map[string]string{"Mcp-Session-Id": sessionID})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request without protocol header status=%d want 200", resp.StatusCode)
		}
		resp, payload = doJSONRequest(t, client, http.MethodPost, endpoint,
			`{"jsonrpc":"2.0","id":2,"method":"no/such_method"}`, sessionHeaders(sessionID))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("unknown method status=%d want 200", resp.StatusCode)
		}
		decoded := decodeRPCResponse(t, payload)
		if decoded.Error == nil || decoded.Error.Code != -32601 {
			t.Fatalf("unknown method error=%+v want -32601", decoded.Error)
		}
	})

	t.Run("methods", func(t *testing.T) {
		sessionID, _ := initializeHTTP(t, client, endpoint, nil)
		resp, _ := doJSONRequest(t, client, http.MethodGet, endpoint, "", nil)
		if resp.StatusCode != http.StatusNotAcceptable {
			t.Fatalf("GET /mcp without Accept status=%d want 406", resp.StatusCode)
		}
		resp, _ = doJSONRequest(t, client, http.MethodGet, endpoint, "", map[string]string{"Accept": "text/event-stream"})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("GET /mcp without session status=%d want 400", resp.StatusCode)
		}
		resp, _ = doJSONRequest(t, client, http.MethodGet, endpoint, "", map[string]string{
			"Accept": "text/event-stream", "Mcp-Session-Id": "missing",
		})
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET /mcp with unknown session status=%d want 404", resp.StatusCode)
		}
		resp, _ = doJSONRequest(t, client, http.MethodGet, endpoint, "", map[string]string{
			"Accept": "text/event-stream", "Mcp-Session-Id": sessionID, "MCP-Protocol-Version": "1999-01-01",
		})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("GET /mcp with unsupported protocol status=%d want 400", resp.StatusCode)
		}
		resp, _ = doJSONRequest(t, client, http.MethodDelete, endpoint, "", nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("DELETE without session status=%d want 400", resp.StatusCode)
		}
		resp, _ = doJSONRequest(t, client, http.MethodDelete, endpoint, "", map[string]string{"Mcp-Session-Id": "missing"})
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("DELETE unknown session status=%d want 404", resp.StatusCode)
		}
		resp, _ = doJSONRequest(t, client, http.MethodPut, endpoint, "", nil)
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("PUT /mcp status=%d want 405", resp.StatusCode)
		}
	})

	t.Run("body limit", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.ContentLength = maxMCPContentLength + 1
		handler.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversized Content-Length status=%d want 413", recorder.Code)
		}
	})
}

func TestHTTPStreamableOriginAuthAndClose(t *testing.T) {
	handler, server := newTestHTTPServer(t, HTTPOptions{AuthToken: "secret-token"})
	client := server.Client()
	endpoint := server.URL + httpMCPPath

	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
	resp, _ := doJSONRequest(t, client, http.MethodPost, endpoint, initBody, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token status=%d want 401", resp.StatusCode)
	}
	if got := resp.Header.Get("WWW-Authenticate"); !strings.Contains(got, "Bearer") {
		t.Fatalf("WWW-Authenticate=%q", got)
	}
	resp, _ = doJSONRequest(t, client, http.MethodPost, endpoint, initBody,
		map[string]string{"Authorization": "Bearer wrong"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status=%d want 401", resp.StatusCode)
	}
	resp, _ = doJSONRequest(t, client, http.MethodPost, endpoint, initBody,
		map[string]string{"Authorization": "Bearer secret-token", "Origin": "https://evil.example"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("evil origin status=%d want 403", resp.StatusCode)
	}
	resp, _ = doJSONRequest(t, client, http.MethodPost, endpoint, initBody,
		map[string]string{"Authorization": "Bearer secret-token", "Origin": "http://localhost:3000"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("loopback origin status=%d want 200", resp.StatusCode)
	}
	// The SSE and legacy POST endpoints share the same guard.
	resp, _ = doJSONRequest(t, client, http.MethodGet, server.URL+httpSSEPath, "",
		map[string]string{"Origin": "https://evil.example"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("legacy unauthenticated status=%d want 401", resp.StatusCode)
	}
	resp, _ = doJSONRequest(t, client, http.MethodGet, server.URL+httpSSEPath, "",
		map[string]string{"Authorization": "Bearer secret-token", "Origin": "https://evil.example"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("legacy evil origin status=%d want 403", resp.StatusCode)
	}
	resp, _ = doJSONRequest(t, client, http.MethodPost, server.URL+httpMessagesPath+"?sessionId=x", initBody,
		map[string]string{"Authorization": "Bearer secret-token", "Origin": "https://evil.example"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("legacy POST evil origin status=%d want 403", resp.StatusCode)
	}

	// Calling Close rejects later requests with 503.
	handler.Close()
	resp, _ = doJSONRequest(t, client, http.MethodPost, endpoint, initBody,
		map[string]string{"Authorization": "Bearer secret-token"})
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("request after Close status=%d want 503", resp.StatusCode)
	}
}

func TestHTTPStreamableSessionLimitsAndTTL(t *testing.T) {
	t.Run("max sessions", func(t *testing.T) {
		_, server := newTestHTTPServer(t, HTTPOptions{MaxSessions: 1})
		client := server.Client()
		endpoint := server.URL + httpMCPPath
		sessionID, _ := initializeHTTP(t, client, endpoint, nil)
		initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
		resp, _ := doJSONRequest(t, client, http.MethodPost, endpoint, initBody, nil)
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("second session status=%d want 503", resp.StatusCode)
		}
		resp, _ = doJSONRequest(t, client, http.MethodDelete, endpoint, "", sessionHeaders(sessionID))
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("delete status=%d want 204", resp.StatusCode)
		}
		initializeHTTP(t, client, endpoint, nil)
	})

	t.Run("ttl", func(t *testing.T) {
		_, server := newTestHTTPServer(t, HTTPOptions{SessionTTL: 15 * time.Millisecond})
		client := server.Client()
		endpoint := server.URL + httpMCPPath
		sessionID, _ := initializeHTTP(t, client, endpoint, nil)
		time.Sleep(35 * time.Millisecond)
		resp, _ := doJSONRequest(t, client, http.MethodPost, endpoint,
			`{"jsonrpc":"2.0","id":2,"method":"ping"}`, sessionHeaders(sessionID))
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expired session status=%d want 404", resp.StatusCode)
		}
	})
}

func TestHTTPStreamableCancellation(t *testing.T) {
	handler, server := newTestHTTPServer(t, HTTPOptions{})
	client := server.Client()
	endpoint := server.URL + httpMCPPath
	sessionID, _ := initializeHTTP(t, client, endpoint, nil)
	otherID, _ := initializeHTTP(t, client, endpoint, nil)

	handler.mu.Lock()
	sess := handler.streamSessions[sessionID]
	other := handler.streamSessions[otherID]
	handler.mu.Unlock()
	if sess == nil || other == nil {
		t.Fatal("sessions not found")
	}
	slowCtx, slowCancel := context.WithCancel(context.Background())
	defer slowCancel()
	otherCtx, otherCancel := context.WithCancel(context.Background())
	defer otherCancel()
	sess.proto.inFlightMu.Lock()
	sess.proto.inFlight["77"] = &inFlightCall{cancel: slowCancel}
	sess.proto.inFlightMu.Unlock()
	other.proto.inFlightMu.Lock()
	other.proto.inFlight["77"] = &inFlightCall{cancel: otherCancel}
	other.proto.inFlightMu.Unlock()
	defer func() {
		sess.proto.inFlightMu.Lock()
		delete(sess.proto.inFlight, "77")
		sess.proto.inFlightMu.Unlock()
		other.proto.inFlightMu.Lock()
		delete(other.proto.inFlight, "77")
		other.proto.inFlightMu.Unlock()
	}()

	resp, payload := doJSONRequest(t, client, http.MethodPost, endpoint,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":77}}`,
		sessionHeaders(sessionID))
	if resp.StatusCode != http.StatusAccepted || len(payload) != 0 {
		t.Fatalf("cancel notification: status=%d body=%q", resp.StatusCode, payload)
	}
	select {
	case <-slowCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("HTTP cancellation notification did not cancel in-flight call")
	}
	if otherCtx.Err() != nil {
		t.Fatal("cancellation leaked into another session")
	}
}

func TestHTTPLegacySSE(t *testing.T) {
	handler, server := newTestHTTPServer(t, HTTPOptions{})
	client := server.Client()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+httpSSEPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	sseResp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status=%d want 200", sseResp.StatusCode)
	}
	if ct := sseResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("SSE Content-Type=%q", ct)
	}
	reader := bufio.NewReader(sseResp.Body)
	readEvent := func() (string, string) {
		t.Helper()
		var event, data string
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("read SSE event: %v", err)
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if event != "" || data != "" {
					return event, data
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			if strings.HasPrefix(line, "event:") {
				event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			}
			if strings.HasPrefix(line, "data:") {
				value := strings.TrimPrefix(line, "data:")
				value = strings.TrimPrefix(value, " ")
				if data != "" {
					data += "\n"
				}
				data += value
			}
		}
	}

	event, endpointData := readEvent()
	if event != "endpoint" {
		t.Fatalf("first SSE event=%q data=%q want endpoint", event, endpointData)
	}
	base, err := url.Parse(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	messagesURL, err := base.Parse(endpointData)
	if err != nil {
		t.Fatal(err)
	}
	sessionID := messagesURL.Query().Get("sessionId")
	if messagesURL.Path != httpMessagesPath || sessionID == "" {
		t.Fatalf("endpoint data=%q parsed=%s session=%q", endpointData, messagesURL, sessionID)
	}

	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"sse-test","version":"0"}}}`
	resp, payload := doJSONRequest(t, client, http.MethodPost, messagesURL.String(), initBody, nil)
	if resp.StatusCode != http.StatusAccepted || len(payload) != 0 {
		t.Fatalf("legacy initialize POST status=%d body=%q", resp.StatusCode, payload)
	}
	event, data := readEvent()
	if event != "message" {
		t.Fatalf("initialize SSE event=%q", event)
	}
	initResp := decodeRPCResponse(t, []byte(data))
	initResult, ok := initResp.Result.(map[string]any)
	if !ok || initResult["protocolVersion"] != "2024-11-05" {
		t.Fatalf("legacy initialize result=%s", data)
	}

	resp, payload = doJSONRequest(t, client, http.MethodPost, messagesURL.String(),
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if resp.StatusCode != http.StatusAccepted || len(payload) != 0 {
		t.Fatalf("legacy initialized notification status=%d body=%q", resp.StatusCode, payload)
	}

	resp, payload = doJSONRequest(t, client, http.MethodPost, messagesURL.String(),
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`, nil)
	if resp.StatusCode != http.StatusAccepted || len(payload) != 0 {
		t.Fatalf("legacy tools/list POST status=%d body=%q", resp.StatusCode, payload)
	}
	event, data = readEvent()
	if event != "message" {
		t.Fatalf("tools/list SSE event=%q", event)
	}
	var list struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(data), &list); err != nil {
		t.Fatalf("decode legacy tools/list: %v (%s)", err, data)
	}
	if len(list.Result.Tools) != 4 {
		t.Fatalf("legacy tools/list count=%d want 4", len(list.Result.Tools))
	}

	if runtime.GOOS == "linux" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		args, err := json.Marshal(map[string]any{
			"name": "reify_inspect",
			"arguments": map[string]any{
				"path": exe, "view": "detect", "detail": "summary", "deterministic": true,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		callBody := fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":%s}`, args)
		resp, _ = doJSONRequest(t, client, http.MethodPost, messagesURL.String(), callBody, nil)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("legacy tools/call POST status=%d", resp.StatusCode)
		}
		event, data = readEvent()
		if event != "message" {
			t.Fatalf("tools/call SSE event=%q", event)
		}
		var call struct {
			Result struct {
				IsError           bool           `json:"isError"`
				StructuredContent map[string]any `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(data), &call); err != nil {
			t.Fatalf("decode legacy tools/call: %v (%s)", err, data)
		}
		if call.Result.IsError || call.Result.StructuredContent["ok"] != true {
			t.Fatalf("legacy tools/call: %s", data)
		}
	}

	// Endpoint validation while the stream is open.
	resp, _ = doJSONRequest(t, client, http.MethodPost, server.URL+httpMessagesPath, initBody, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("legacy missing sessionId status=%d want 400", resp.StatusCode)
	}
	resp, _ = doJSONRequest(t, client, http.MethodPost, server.URL+httpMessagesPath+"?sessionId=missing", initBody, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("legacy unknown session status=%d want 404", resp.StatusCode)
	}
	resp, _ = doJSONRequest(t, client, http.MethodPost, messagesURL.String(), "{", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("legacy malformed JSON status=%d want 400", resp.StatusCode)
	}
	resp, _ = doJSONRequest(t, client, http.MethodGet, server.URL+httpMessagesPath, "", nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("legacy GET messages status=%d want 405", resp.StatusCode)
	}
	resp, _ = doJSONRequest(t, client, http.MethodPost, server.URL+httpSSEPath, "", nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("legacy POST sse status=%d want 405", resp.StatusCode)
	}

	// Closing the stream terminates the session.
	cancel()
	_ = sseResp.Body.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		handler.mu.Lock()
		_, exists := handler.legacySessions[sessionID]
		handler.mu.Unlock()
		if !exists {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("legacy session was not removed after SSE closed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	resp, _ = doJSONRequest(t, client, http.MethodPost, messagesURL.String(), initBody, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("legacy POST after close status=%d want 404", resp.StatusCode)
	}
}

func TestHTTPStreamableSSEPostResponses(t *testing.T) {
	_, server := newTestHTTPServer(t, HTTPOptions{})
	client := server.Client()
	client.Timeout = 5 * time.Second
	endpoint := server.URL + httpMCPPath
	sseAccept := "application/json;q=0.5, text/event-stream;q=1.0"

	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"sse-test","version":"0"}}}`
	resp, payload := doJSONRequest(t, client, http.MethodPost, endpoint, initBody,
		map[string]string{"Accept": sseAccept})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE initialize status=%d body=%s", resp.StatusCode, payload)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("SSE initialize Content-Type=%q", ct)
	}
	sessionID := resp.Header.Get("Mcp-Session-Id")
	if sessionID == "" {
		t.Fatal("SSE initialize missing Mcp-Session-Id")
	}
	events := parseSSEEvents(payload)
	if len(events) != 1 || events[0].event != "message" {
		t.Fatalf("SSE initialize events=%+v payload=%q", events, payload)
	}
	initResp := decodeRPCResponse(t, []byte(events[0].data))
	initResult, ok := initResp.Result.(map[string]any)
	if !ok || initResult["protocolVersion"] != protocolVersion {
		t.Fatalf("SSE initialize response=%s", events[0].data)
	}

	headers := sessionHeaders(sessionID)
	headers["Accept"] = sseAccept
	resp, payload = doJSONRequest(t, client, http.MethodPost, endpoint,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`, headers)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE tools/list status=%d body=%s", resp.StatusCode, payload)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("SSE tools/list Content-Type=%q", ct)
	}
	events = parseSSEEvents(payload)
	if len(events) != 1 || events[0].event != "message" {
		t.Fatalf("SSE tools/list events=%+v payload=%q", events, payload)
	}
	var list struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(events[0].data), &list); err != nil {
		t.Fatalf("decode SSE tools/list: %v (%s)", err, events[0].data)
	}
	if len(list.Result.Tools) != 4 {
		t.Fatalf("SSE tools/list count=%d want 4", len(list.Result.Tools))
	}

	headers = sessionHeaders(sessionID)
	headers["Accept"] = sseAccept
	resp, payload = doJSONRequest(t, client, http.MethodPost, endpoint,
		`{"jsonrpc":"2.0","id":3,"method":"no/such_method"}`, headers)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE error response status=%d", resp.StatusCode)
	}
	events = parseSSEEvents(payload)
	if len(events) != 1 {
		t.Fatalf("SSE error events=%+v", events)
	}
	errorResp := decodeRPCResponse(t, []byte(events[0].data))
	if errorResp.Error == nil || errorResp.Error.Code != -32601 {
		t.Fatalf("SSE error response=%s", events[0].data)
	}

	// Equal quality keeps the default JSON response.
	resp, payload = doJSONRequest(t, client, http.MethodPost, endpoint,
		`{"jsonrpc":"2.0","id":4,"method":"ping"}`, sessionHeaders(sessionID))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("JSON ping status=%d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("equal quality Content-Type=%q want application/json", ct)
	}
	if ping := decodeRPCResponse(t, payload); ping.Error != nil {
		t.Fatalf("JSON ping response: %s", payload)
	}
}

func TestHTTPStreamableGETSSEStream(t *testing.T) {
	handler, server := newTestHTTPServer(t, HTTPOptions{SSEKeepAlive: 20 * time.Millisecond})
	client := server.Client()
	endpoint := server.URL + httpMCPPath
	sessionID, _ := initializeHTTP(t, client, endpoint, nil)
	handler.mu.Lock()
	sess := handler.streamSessions[sessionID]
	handler.mu.Unlock()
	if sess == nil {
		t.Fatal("streamable session not found")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", sessionID)
	req.Header.Set("MCP-Protocol-Version", protocolVersion)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /mcp SSE status=%d want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("GET /mcp SSE Content-Type=%q", ct)
	}
	reader := bufio.NewReader(resp.Body)

	notification := `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":"p1","progress":1,"total":2}}`
	if !sess.queueServerMessage([]byte(notification)) {
		t.Fatal("queueServerMessage rejected")
	}
	event, data := readNextSSEMessage(t, reader)
	if event != "message" {
		t.Fatalf("GET /mcp SSE event=%q data=%q", event, data)
	}
	var serverMessage struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal([]byte(data), &serverMessage); err != nil {
		t.Fatalf("decode server message: %v (%s)", err, data)
	}
	if serverMessage.Method != "notifications/progress" {
		t.Fatalf("server message=%s", data)
	}

	sawKeepAlive := false
	for i := 0; i < 16; i++ {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read keepalive: %v", err)
		}
		if strings.TrimRight(line, "\r\n") == ": keepalive" {
			sawKeepAlive = true
			break
		}
	}
	if !sawKeepAlive {
		t.Fatal("GET /mcp SSE stream did not emit keepalive")
	}

	cancel()
	_ = resp.Body.Close()
	resp, payload := doJSONRequest(t, client, http.MethodPost, endpoint,
		`{"jsonrpc":"2.0","id":5,"method":"ping"}`, sessionHeaders(sessionID))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("session unusable after GET stream close: status=%d body=%s", resp.StatusCode, payload)
	}
}

func TestValidateHTTPListen(t *testing.T) {
	cases := []struct {
		addr  string
		token string
		ok    bool
	}{
		{"127.0.0.1:7331", "", true},
		{"localhost:7331", "", true},
		{"[::1]:7331", "", true},
		{"127.0.0.1:0", "", true},
		{"0.0.0.0:7331", "", false},
		{":7331", "", false},
		{"192.0.2.1:7331", "", false},
		{"0.0.0.0:7331", "token", true},
		{"", "", false},
		{"127.0.0.1", "", false},
	}
	for _, tc := range cases {
		err := ValidateHTTPListen(tc.addr, tc.token)
		if (err == nil) != tc.ok {
			t.Errorf("ValidateHTTPListen(%q, %q) err=%v want ok=%v", tc.addr, tc.token, err, tc.ok)
		}
	}
}

func TestHTTPLegacySSEStreamRemovalDoesNotLeakSession(t *testing.T) {
	handler, server := newTestHTTPServer(t, HTTPOptions{MaxSessions: 1})
	client := server.Client()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+httpSSEPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	defer cancel()
	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "event: endpoint") {
		t.Fatalf("first SSE line=%q err=%v", line, err)
	}
	_, _ = reader.ReadString('\n') // data
	_, _ = reader.ReadString('\n') // blank

	// The legacy session consumes the only slot.
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
	r, _ := doJSONRequest(t, client, http.MethodPost, server.URL+httpMCPPath, initBody, nil)
	if r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("streamable init while legacy session open status=%d want 503", r.StatusCode)
	}
	cancel()
	_ = resp.Body.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		handler.mu.Lock()
		count := len(handler.legacySessions)
		handler.mu.Unlock()
		if count == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("legacy session did not close")
		}
		time.Sleep(10 * time.Millisecond)
	}
	initializeHTTP(t, client, server.URL+httpMCPPath, nil)
}
