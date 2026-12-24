package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type mcpLineWriter struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	line chan string
}

func newMCPLineWriter() *mcpLineWriter {
	return &mcpLineWriter{line: make(chan string, 16)}
}

func (w *mcpLineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	for {
		data := w.buf.Bytes()
		index := bytes.IndexByte(data, '\n')
		if index < 0 {
			break
		}
		line := string(data[:index])
		w.buf.Next(index + 1)
		select {
		case w.line <- line:
		default:
		}
	}
	return len(p), nil
}

func waitForMCPLogLine(t *testing.T, lines <-chan string, needle string) string {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case line := <-lines:
			if strings.Contains(line, needle) {
				return line
			}
		case <-timeout.C:
			t.Fatalf("timed out waiting for log line containing %q", needle)
		}
	}
}

func TestMCPHTTPListenCLI(t *testing.T) {
	t.Setenv("REIFY_MCP_AUTH_TOKEN", "cli-token")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logs := newMCPLineWriter()
	done := make(chan int, 1)
	go func() {
		done <- Run(ctx, []string{"mcp", "--listen", "127.0.0.1:0"}, Env{Stderr: logs})
	}()

	line := waitForMCPLogLine(t, logs.line, "listening on http://")
	start := strings.Index(line, "http://")
	if start < 0 {
		t.Fatalf("startup line has no URL: %q", line)
	}
	rest := line[start:]
	end := strings.IndexByte(rest, ' ')
	if end >= 0 {
		rest = rest[:end]
	}
	endpoint := strings.TrimSpace(rest)
	if !strings.HasSuffix(endpoint, "/mcp") {
		t.Fatalf("startup endpoint=%q", endpoint)
	}

	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"cli-test","version":"0"}}}`
	newRequest := func(body string, auth bool) *http.Request {
		req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if auth {
			req.Header.Set("Authorization", "Bearer cli-token")
		}
		return req
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(newRequest(initBody, false))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated initialize status=%d want 401", resp.StatusCode)
	}
	resp, err = client.Do(newRequest(initBody, true))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initialize status=%d body=%s", resp.StatusCode, body)
	}
	sessionID := resp.Header.Get("Mcp-Session-Id")
	if sessionID == "" {
		t.Fatal("initialize response missing Mcp-Session-Id")
	}
	listReq := newRequest(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`, true)
	listReq.Header.Set("Mcp-Session-Id", sessionID)
	listReq.Header.Set("MCP-Protocol-Version", "2025-06-18")
	resp, err = client.Do(listReq)
	if err != nil {
		t.Fatal(err)
	}
	body, err = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list status=%d body=%s", resp.StatusCode, body)
	}
	var list struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode tools/list: %v (%s)", err, body)
	}
	if len(list.Result.Tools) != 32 {
		t.Fatalf("tools/list count=%d want 32", len(list.Result.Tools))
	}

	cancel()
	select {
	case code := <-done:
		if code != ExitOK {
			t.Fatalf("mcp --listen exit code=%d want %d", code, ExitOK)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("mcp --listen did not exit after context cancellation")
	}
}

func TestMCPHTTPListenRequiresAuthForNonLoopback(t *testing.T) {
	t.Setenv("REIFY_MCP_AUTH_TOKEN", "")
	var stderr bytes.Buffer
	code := Run(context.Background(), []string{"mcp", "--listen", "0.0.0.0:0"}, Env{Stderr: &stderr})
	if code != ExitUsage {
		t.Fatalf("exit code=%d want %d (stderr=%s)", code, ExitUsage, stderr.String())
	}
	if !strings.Contains(stderr.String(), "non-loopback") {
		t.Fatalf("stderr=%q does not explain non-loopback authentication requirement", stderr.String())
	}
}

func TestMCPHelpMentionsHTTPTransports(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"mcp", "--help"}, Env{Stdout: &stdout, Stderr: &stderr})
	if code != ExitOK {
		t.Fatalf("mcp --help exit code=%d stderr=%s", code, stderr.String())
	}
	for _, want := range []string{"--listen", "/mcp", "/sse", "/messages", "Streamable HTTP"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("mcp --help missing %q:\n%s", want, stdout.String())
		}
	}
}
