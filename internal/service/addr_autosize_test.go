package service

import (
	"context"
	"testing"

	"github.com/yaklang/reify/schema"
)

func TestLiftSizeWithoutAddressIsUsageError(t *testing.T) {
	rep := LiftUncached(context.Background(), "nonexistent.bin", Options{
		Mode: "source",
		Size: "0x40",
	})
	if rep.OK || rep.Error == nil || rep.Error.Code != schema.CodeUsage {
		t.Fatalf("got ok=%v err=%+v, want usage_error for --size without --addr", rep.OK, rep.Error)
	}
}
