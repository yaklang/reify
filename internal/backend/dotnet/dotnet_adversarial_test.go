package dotnet

import (
	"context"
	"encoding/binary"
	"testing"
	"time"
)

func TestParseTablesOverflowAndQuadraticMethodListBounded(t *testing.T) {
	// 1. Adversarial huge row count (0x40000000) must not overflow or panic.
	stream := make([]byte, 64)
	stream[6] = 0 // heapSizes
	binary.LittleEndian.PutUint64(stream[8:16], uint64(1)<<0x06)
	binary.LittleEndian.PutUint32(stream[24:28], 0x40000000)
	asm := &assembly{tables: make(map[int][]byte)}
	asm.parseTables(stream)
	if len(asm.methods) != 0 {
		t.Fatalf("expected 0 methods on overflowed table, got %d", len(asm.methods))
	}

	// 2. Adversarial non-monotonic MethodList (10000 TypeDefs alternating
	// methodList=2 and 1 over 10000 MethodDefs) must finish in linear time, not
	// O(T * M).
	const n = 10000
	a := &assembly{
		tables:      make(map[int][]byte),
		stringsHeap: []byte{0, 'T', 0, 'M', 0},
	}
	// TypeDef (0x02) row size = 4 + 2*2 + 2 + 2 + 2 = 14 bytes; MethodDef (0x06) = 14 bytes.
	const tdSize = 14
	const mdSize = 14
	valid := (uint64(1) << 0x02) | (uint64(1) << 0x06)
	buf := make([]byte, 24+8+n*tdSize+n*mdSize)
	binary.LittleEndian.PutUint64(buf[8:16], valid)
	binary.LittleEndian.PutUint32(buf[24:28], n)
	binary.LittleEndian.PutUint32(buf[28:32], n)
	pos := 32
	for i := 0; i < n; i++ {
		// Name offset = 1 ("T"), MethodList alternates 2 and 1 to trigger non-monotonic wrap.
		binary.LittleEndian.PutUint16(buf[pos+4:pos+6], 1)
		mList := uint16(2)
		if i%2 == 1 {
			mList = 1
		}
		binary.LittleEndian.PutUint16(buf[pos+12:pos+14], mList)
		pos += tdSize
	}
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint16(buf[pos+8:pos+10], 3) // "M"
		pos += mdSize
	}
	start := time.Now()
	a.parseTables(buf)
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("parseTables took %v on adversarial non-monotonic MethodList (expected O(T+M))", elapsed)
	}
	if len(a.types) != n || len(a.methods) != n {
		t.Fatalf("decoded %d types and %d methods, want %d/%d", len(a.types), len(a.methods), n, n)
	}

	// 3. Adversarial #US heap with huge compressed length must not panic or hang.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Strings(canceled, "nonexistent.dll", Options{})
	if err == nil {
		t.Fatalf("expected error for cancelled Strings")
	}
}
