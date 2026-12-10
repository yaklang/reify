package native

import (
	"strings"
	"testing"
)

// TestPESectionFlagNames pins the PE characteristics decoding: an ELF-style
// renderer used to call a code section "strings" and every type "SHT_NULL".
func TestPESectionFlagNames(t *testing.T) {
	names := peSectionFlagNames(0x60000020) // code | execute | read
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "code") || !strings.Contains(joined, "execute") || !strings.Contains(joined, "read") {
		t.Fatalf("flags: %v", names)
	}
	if strings.Contains(joined, "strings") {
		t.Fatalf("ELF name leaked into PE flags: %v", names)
	}
	write := peSectionFlagNames(0xC0000040) // initialized_data | read | write
	joined = strings.Join(write, ",")
	if !strings.Contains(joined, "write") || !strings.Contains(joined, "initialized_data") {
		t.Fatalf("flags: %v", write)
	}
}
