package native

import (
	"context"
	"errors"
	"os"
	"testing"
)

func TestArtifactCacheTransientTimeoutDoesNotPoisonBoundaries(t *testing.T) {
	// Use the running test binary itself as a guaranteed native image on every OS.
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("os.Executable: %v", err)
	}

	artifact, release, err := inspectArtifact(context.Background(), exe, Options{}, true)
	if err != nil {
		t.Fatalf("inspectArtifact failed: %v", err)
	}
	defer release()

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = discoverBoundaries(canceled, artifact)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on cancelled context, got %v", err)
	}

	// A subsequent call with a live context must succeed rather than observing a
	// cached cancellation error.
	boundaries, _, err := discoverBoundaries(context.Background(), artifact)
	if err != nil {
		t.Fatalf("live discoverBoundaries failed after prior cancel: %v", err)
	}
	if len(boundaries) == 0 {
		t.Fatalf("expected non-empty boundaries on test binary after transient cancel")
	}
}
