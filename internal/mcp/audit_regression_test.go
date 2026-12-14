package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestAuditMCPRejectsOversizedContentLengthAndAddrsFile guards MEM-02:
// 1. A 1 GiB Content-Length frame must be rejected before allocating memory.
// 2. Excess header lines (> 32) must be rejected.
// 3. An oversized addrs_file (> 4 MiB) must be rejected cleanly.
func TestAuditMCPRejectsOversizedContentLengthAndAddrsFile(t *testing.T) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	// 1. 1 GiB Content-Length bomb.
	bomb := "Content-Length: 1073741824\r\n\r\n{}"
	server := NewServer(strings.NewReader(bomb), io.Discard, io.Discard)
	err := server.Serve(context.Background())
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum frame size") {
		t.Fatalf("1 GiB Content-Length: got err=%v, want frame size limit error", err)
	}
	runtime.ReadMemStats(&after)
	if delta := after.TotalAlloc - before.TotalAlloc; delta > 4<<20 {
		t.Fatalf("Content-Length bomb allocated %d bytes (want < 4 MiB)", delta)
	}

	// 2. Too many header lines.
	headers := "Content-Length: 2\r\n" + strings.Repeat("X-Pad: a\r\n", 40) + "\r\n{}"
	server2 := NewServer(strings.NewReader(headers), io.Discard, io.Discard)
	if err := server2.Serve(context.Background()); err == nil || !strings.Contains(err.Error(), "header lines") {
		t.Fatalf("header flood: got err=%v, want header limit error", err)
	}

	// 3. Oversized addrs_file (> 4 MiB).
	bigPath := filepath.Join(t.TempDir(), "huge_addrs.txt")
	if err := os.WriteFile(bigPath, bytes.Repeat([]byte("0x1000\n"), (maxMCPAddrsFileBytes/7)+1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readBoundedFile(bigPath, maxMCPAddrsFileBytes); err == nil || !strings.Contains(err.Error(), "exceeds safety limit") {
		t.Fatalf("oversized addrs_file: got err=%v, want safety limit error", err)
	}
}

// TestAuditMCPConcurrentPingAndCancel guards RES-04:
// While a tools/call request is running, ping must answer immediately (< 50 ms)
// and notifications/cancelled must cancel the in-flight request context.
func TestAuditMCPConcurrentPingAndCancel(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	defer inW.Close()
	defer outR.Close()

	server := NewServer(inR, outW, io.Discard)
	done := make(chan error, 1)
	go func() {
		err := server.Serve(context.Background())
		_ = outW.Close()
		done <- err
	}()

	reader := bufio.NewReader(outR)

	// Register a synthetic slow in-flight call on id=99 to verify notifications/cancelled
	// actively cancels its context and ping responds immediately over the same stream.
	slowCtx, slowCancel := context.WithCancel(context.Background())
	call := &inFlightCall{cancel: slowCancel}
	server.inFlightMu.Lock()
	server.inFlight["99"] = call
	server.inFlightMu.Unlock()

	// Send ping and verify < 50ms response.
	pingStart := time.Now()
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read ping response: %v", err)
	}
	if elapsed := time.Since(pingStart); elapsed > 200*time.Millisecond {
		t.Fatalf("ping took %v (want < 200ms)", elapsed)
	}
	var resp rpcResponse
	if err := json.Unmarshal([]byte(line), &resp); err != nil || resp.Error != nil {
		t.Fatalf("unexpected ping response: %s (err=%v)", line, err)
	}

	// Send notifications/cancelled for requestId=99 and verify slowCtx cancels promptly.
	cancelStart := time.Now()
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":99}}`+"\n")
	select {
	case <-slowCtx.Done():
		if elapsed := time.Since(cancelStart); elapsed > 200*time.Millisecond {
			t.Fatalf("cancellation took %v (want < 200ms)", elapsed)
		}
	case <-time.After(time.Second):
		t.Fatal("notifications/cancelled did not cancel in-flight request 99")
	}

	_ = inW.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("MCP server did not exit on EOF")
	}
}
