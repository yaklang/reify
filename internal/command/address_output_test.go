package command_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestAddressHexOnBothSurfaces(t *testing.T) {
	path, symbols := r6Fixture(t)
	params := map[string]any{"limit": 1, "hex": true}
	r := equivalent(t, "detect", path, []string{"--limit", "1", "--hex"}, params)
	entry := fmt.Sprintf("%#x", symbols["_start"])
	if r["entry_point"] != entry || r["elf_header"].(map[string]any)["e_entry"] != entry {
		t.Fatalf("entry not hex: %v", r["entry"])
	}
	global := runCLI(t, "--hex", "detect", path, "--limit", "1", "--json", "--deterministic")
	if normalized(t, r) != normalized(t, global) {
		t.Fatal("--hex before and after command differ")
	}
	plain := equivalent(t, "detect", path, []string{"--limit", "1"}, map[string]any{"limit": 1})
	if plain["entry_point"] != float64(symbols["_start"]) {
		t.Fatal("default VA is not numeric")
	}
	for _, tc := range []struct{ expr, want string }{
		{"hex(.entry.address)", entry}, {".entry.address | hex", entry},
		{"hex(18446744073709551615)", "0xffffffffffffffff"}, {"hex(-32)", "-0x20"},
	} {
		code, raw, stderr := runCommandRaw(t, "detect", path, "--limit", "1", "--jq-lines", tc.expr)
		if code != 0 || strings.TrimSpace(string(raw)) != tc.want {
			t.Errorf("%s: rc=%d got=%q stderr=%s", tc.expr, code, raw, stderr)
		}
	}
	code, _, stderr := runCommandRaw(t, "sections", path, "--jq", `hex("not a number")`)
	if code != 2 || !strings.Contains(stderr, "hex expects an integer") {
		t.Fatalf("hex argument error: rc=%d stderr=%s", code, stderr)
	}
}
