package service

import (
	"context"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"

	"github.com/yaklang/reify/schema"
)

// TestAuditBuildIdentityTracksJavajiveVersion guards INT-02:
// Upgrading or replacing github.com/yaklang/javajive must change the cache
// build identity so stale disk reports are automatically invalidated.
func TestAuditBuildIdentityTracksJavajiveVersion(t *testing.T) {
	base := &debug.BuildInfo{
		Main: debug.Module{Path: "github.com/yaklang/reify", Version: "v0.1.0"},
		Deps: []*debug.Module{
			{Path: "github.com/yaklang/yaklang", Version: "v1.4.9"},
			{Path: "github.com/yaklang/javajive", Version: "v1.3.1"},
		},
	}
	upgraded := &debug.BuildInfo{
		Main: debug.Module{Path: "github.com/yaklang/reify", Version: "v0.1.0"},
		Deps: []*debug.Module{
			{Path: "github.com/yaklang/yaklang", Version: "v1.4.9"},
			{Path: "github.com/yaklang/javajive", Version: "v1.4.0"},
		},
	}
	idBase := buildIdentityFromInfo(base)
	idUpgraded := buildIdentityFromInfo(upgraded)
	if idBase == idUpgraded {
		t.Fatalf("buildIdentity ignored javajive upgrade: both %q", idBase)
	}
}

// TestAuditServiceTimeoutCoversAllEntrypoints guards RES-05:
// Entry, Calls, Verify, Table, TraceAddress, Lift, and Disasm must all honor
// canceled contexts and safely normalize nil contexts without panicking.
func TestAuditServiceTimeoutCoversAllEntrypoints(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	opts := Options{
		NoCache:      true,
		Timeout:      20 * time.Millisecond,
		Address:      "0x1000",
		TableAddress: 0x1000,
		TableStride:  8,
		TableCount:   4,
		TableFields:  []string{"a:u64@0"},
	}

	checks := []struct {
		name string
		fn   func(context.Context) *schema.Report
	}{
		{"Entry", func(ctx context.Context) *schema.Report { return EntryUncached(ctx, exe, opts) }},
		{"Calls", func(ctx context.Context) *schema.Report { return CallsUncached(ctx, exe, opts) }},
		{"Verify", func(ctx context.Context) *schema.Report { return VerifyUncached(ctx, exe, opts) }},
		{"Table", func(ctx context.Context) *schema.Report { return TableUncached(ctx, exe, opts) }},
		{"TraceAddress", func(ctx context.Context) *schema.Report { return TraceAddress(ctx, exe, opts) }},
		{"Lift", func(ctx context.Context) *schema.Report { return LiftUncached(ctx, exe, opts) }},
		{"Disasm", func(ctx context.Context) *schema.Report { return DisasmUncached(ctx, exe, opts) }},
	}

	for _, tc := range checks {
		t.Run(tc.name+"/canceled", func(t *testing.T) {
			start := time.Now()
			rep := tc.fn(canceled)
			if rep == nil {
				t.Fatalf("%s returned nil report", tc.name)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("%s did not respect canceled context: took %v", tc.name, elapsed)
			}
			if rep.OK {
				t.Fatalf("%s unexpectedly succeeded on canceled context", tc.name)
			}
		})
	}

	// Verify nil context does not panic on missing input.
	missing := filepath.Join(t.TempDir(), "does-not-exist.bin")
	if rep := EntryUncached(nil, missing, Options{NoCache: true}); rep == nil || rep.OK {
		t.Fatalf("EntryUncached(nil, missing) = %+v, want error report", rep)
	}
}
