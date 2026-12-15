package dotnet

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Run with the existing cil_test.go fixture.
// Only MethodDef #2's body in a temporary PE copy changes. The replacement
// uses a Tiny header (no local signature, no EH, MaxStack=8).
func reviewLift(t *testing.T, il []byte) (string, string) {
	t.Helper()
	if len(il) > 63 {
		t.Fatal("body exceeds Tiny header limit")
	}
	path := buildCILTestAssembly(t)
	pe, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const off = 0x200 + (0x2060 - 0x2000)
	if !bytes.Equal(pe[off:off+2], []byte{0x1b, 0x30}) {
		t.Fatal("fixture layout changed")
	}
	clear(pe[off : off+68])
	pe[off] = byte(len(il)<<2) | 2
	copy(pe[off+1:], il)
	if err = os.WriteFile(path, pe, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := Lift(context.Background(), path, "all", Options{Function: "CheckedBranchAndFinally"})
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK || r.SSAIR == "" || r.Source == "" {
		t.Fatalf("missing expected representations, report error %v", r.Error)
	}
	return r.SSAIR, r.Source
}

func TestReviewCILDiamond(t *testing.T) {
	// (a > b) ? 2 : 1. The first predecessor leaves 1 on the stack and the second leaves 2.
	s, c := reviewLift(t, []byte{0x02, 0x03, 0x30, 0x03, 0x17, 0x2b, 0x01, 0x18, 0x2a})
	t.Logf("SSA\n%sC#\n%s", s, c)
	// Focused guard for bare phi identifiers, not a general C# verifier.
	if m := regexp.MustCompile(`return (v[0-9]+);`).FindStringSubmatch(c); len(m) > 0 &&
		!regexp.MustCompile(`\b`+m[1]+`\s*=`).MatchString(c) {
		t.Fatalf("C# returns %s without a definition", m[1])
	}
}

func TestReviewCILLoop(t *testing.T) {
	// int i=0; do { i++; } while (i<a); return i; The backedge carries i.
	s, c := reviewLift(t, []byte{0x16, 0x17, 0x58, 0x25, 0x02, 0x32, 0xfa, 0x2a})
	t.Logf("SSA\n%sC#\n%s", s, c)
	if strings.Contains(c, "return (0 + 1);") && strings.Contains(c, "goto IL_0001;") {
		t.Fatal("loop-carried value lost; for a=2 this render never exits, expected 2")
	}
}

func TestReviewCILSnapshot(t *testing.T) {
	// return CleanupCount++; IL dup copies the old value, not a future field load.
	s, c := reviewLift(t, []byte{0x7e, 1, 0, 0, 4, 0x25, 0x17, 0x58, 0x80, 1, 0, 0, 4, 0x2a})
	t.Logf("SSA\n%sC#\n%s", s, c)
	if strings.Contains(c, "CleanupCount = (Demo.App.Program.CleanupCount + 1);") &&
		strings.Contains(c, "return Demo.App.Program.CleanupCount;") {
		t.Fatal("post-increment returns the updated field, expected its old value")
	}
}

func TestReviewCILGrowth(t *testing.T) {
	// Start with a, double n times. Keep n small and measure bytes (not timing).
	for _, n := range []int{4, 8, 12, 16} {
		il := append([]byte{0x02}, bytes.Repeat([]byte{0x25, 0x58}, n)...)
		il = append(il, 0x2a)
		s, c := reviewLift(t, il)
		t.Logf("n=%d IL=%d SSA=%d C#=%d bytes", n, len(il), len(s), len(c))
		if len(c) > 65536 {
			t.Errorf("compact input expanded beyond the 64 KiB regression threshold")
		}
	}
}
