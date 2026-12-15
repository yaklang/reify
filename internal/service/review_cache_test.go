package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yaklang/reify/schema"
)

// Never run in parallel; the cross-directory case temporarily changes cwd.
// The fake analyzer copies a short input marker to Source, so cachedReport's
// own identity and persistence behavior can be tested without a compiler.
func reviewCacheGet(t *testing.T, path, store string, refresh bool) *schema.Report {
	t.Helper()
	opts := Options{ProjectStore: store, CacheStatus: true, Refresh: refresh, Mode: "source"}
	r := cachedReport(context.Background(), "lift", path, opts, func(_ context.Context, snap *inputSnapshot) *schema.Report {
		b, err := snap.ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		r := schema.New("lift")
		r.Input = snap.DisplayInput()
		r.Source = string(b)
		return r
	})
	if r == nil || r.Cache == nil || !r.OK {
		t.Fatalf("missing report or cache info: %+v", r)
	}
	t.Logf("path=%s refresh=%v hit=%v digest=%s source=%q", path, refresh, r.Cache.Hit, r.Cache.ProjectID, r.Source)
	return r
}

func reviewCacheWrite(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func TestReviewCacheCrossDirectory(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	}()
	for _, marker := range []string{"AAAA", "BBBB"} {
		dir := filepath.Join(root, marker)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}
		reviewCacheWrite(t, "./a.out", marker)
		r := reviewCacheGet(t, "./a.out", store, false)
		if r.Source != marker {
			t.Errorf("cwd=%q returned another input's source %q", marker, r.Source)
		}
	}
}

func TestReviewCacheRefresh(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	path := filepath.Join(root, "a.out")
	sibling := filepath.Join(root, "copy.out")
	reviewCacheWrite(t, path, "AAAA")
	reviewCacheWrite(t, sibling, "AAAA")
	reviewCacheGet(t, path, store, false)
	reviewCacheGet(t, sibling, store, false)
	reviewCacheWrite(t, path, "BBBB")
	b := reviewCacheGet(t, path, store, true)
	if b.Source != "BBBB" || b.Cache.ProjectID != fmt.Sprintf("%x", sha256.Sum256([]byte("BBBB"))) {
		t.Error("refresh used an obsolete digest")
	}
	if copy := reviewCacheGet(t, sibling, store, false); copy.Source != "AAAA" {
		t.Fatalf("unchanged sibling received %q after refreshing a different file", copy.Source)
	}
}
