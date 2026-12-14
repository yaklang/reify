package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"
)

func TestWS4NormalizeRequestIDNumericEquivalence(t *testing.T) {
	a := normalizeRequestID(json.RawMessage(`1`))
	b := normalizeRequestID(json.RawMessage(`1.0`))
	c := normalizeRequestID(json.RawMessage(` 1e0 `))
	if a == "" || a != b || a != c {
		t.Fatalf("numeric IDs did not canonicalize identically: %q, %q, %q", a, b, c)
	}
	s := normalizeRequestID(json.RawMessage(`"1"`))
	if s == a {
		t.Fatalf("string ID %q must not collide with numeric ID %q", s, a)
	}
}

func TestWS4ServeExitsImmediatelyOnContextCancel(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()

	var out, errOut bytes.Buffer
	srv := NewServer(pr, &out, &errOut)
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		done <- srv.Serve(ctx)
	}()

	time.Sleep(25 * time.Millisecond)
	start := time.Now()
	cancel()

	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("Serve returned %v, want context.Canceled", err)
		}
		if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
			t.Fatalf("Serve took %v to exit after cancel, want <200ms", elapsed)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("Serve blocked in readMessage after context cancellation")
	}
}
