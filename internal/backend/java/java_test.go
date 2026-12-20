package java

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// minimalValidClassBytes builds a tiny valid Java 8 (52.0) class file for `Demo`.
func minimalValidClassBytes(name string) []byte {
	var b bytes.Buffer
	putU16 := func(v uint16) { _ = binary.Write(&b, binary.BigEndian, v) }
	putU32 := func(v uint32) { _ = binary.Write(&b, binary.BigEndian, v) }

	putU32(0xCAFEBABE) // magic
	putU16(0)          // minor_version
	putU16(52)         // major_version (Java 8)
	putU16(5)          // constant_pool_count (indices 1..4)

	// #1: CONSTANT_Class -> #2
	b.WriteByte(7)
	putU16(2)
	// #2: CONSTANT_Utf8 -> name
	b.WriteByte(1)
	putU16(uint16(len(name)))
	b.WriteString(name)
	// #3: CONSTANT_Class -> #4
	b.WriteByte(7)
	putU16(4)
	// #4: CONSTANT_Utf8 -> java/lang/Object
	b.WriteByte(1)
	putU16(uint16(len("java/lang/Object")))
	b.WriteString("java/lang/Object")

	putU16(0x0021) // access_flags: ACC_PUBLIC | ACC_SUPER
	putU16(1)      // this_class: #1
	putU16(3)      // super_class: #3
	putU16(0)      // interfaces_count
	putU16(0)      // fields_count
	putU16(0)      // methods_count
	putU16(0)      // attributes_count
	return b.Bytes()
}

func writeTestJAR(t *testing.T, entries map[string][]byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.jar")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create jar: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create entry %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("write entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
	return path
}

func TestAnalyzeArchiveSkipsMalformedClassWhenListing(t *testing.T) {
	jarPath := writeTestJAR(t, map[string][]byte{
		"com/example/Demo.class":   minimalValidClassBytes("com/example/Demo"),
		"com/example/Broken.class": {0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x34, 0xFF, 0xFF},
	})

	rep, err := Analyze(context.Background(), jarPath, Options{})
	if err != nil {
		t.Fatalf("Analyze(list) failed: %v", err)
	}
	if rep.Java == nil || len(rep.Java.Classes) != 1 {
		t.Fatalf("got %d classes, want 1 valid class", len(rep.Java.Classes))
	}
	if rep.Java.Classes[0].Name != "com.example.Demo" {
		t.Fatalf("got class %q, want com.example.Demo", rep.Java.Classes[0].Name)
	}
	if !rep.Partial {
		t.Fatal("expected rep.Partial = true when a malformed class entry was skipped")
	}
	foundDiag := false
	for _, d := range rep.Diagnostics {
		if d.Code == "java_class_parse_skipped" && strings.Contains(d.Message, "Broken.class") {
			foundDiag = true
		}
	}
	if !foundDiag {
		t.Fatalf("expected java_class_parse_skipped diagnostic for Broken.class, got %+v", rep.Diagnostics)
	}

	// Targeting the broken class directly must still return an error.
	if _, err := Analyze(context.Background(), jarPath, Options{Class: "com.example.Broken"}); err == nil {
		t.Fatal("Analyze(--class Broken) = nil, want parse error")
	}

	// An archive where every .class entry is corrupt must still fail.
	allBad := writeTestJAR(t, map[string][]byte{
		"Broken.class": {0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x34, 0xFF, 0xFF},
	})
	if _, err := Analyze(context.Background(), allBad, Options{}); err == nil {
		t.Fatal("Analyze(all corrupt jar) = nil, want error")
	}
}

func TestAnalyzeInlinedNonStaticInnerClassUsesStaticModifier(t *testing.T) {
	type miniCP struct {
		buf   bytes.Buffer
		count uint16
	}
	utf8 := func(cp *miniCP, s string) uint16 {
		cp.count++
		cp.buf.WriteByte(1)
		_ = binary.Write(&cp.buf, binary.BigEndian, uint16(len(s)))
		cp.buf.WriteString(s)
		return cp.count
	}
	cls := func(cp *miniCP, name string) uint16 {
		nIdx := utf8(cp, name)
		cp.count++
		cp.buf.WriteByte(7)
		_ = binary.Write(&cp.buf, binary.BigEndian, nIdx)
		return cp.count
	}
	nat := func(cp *miniCP, name, desc string) uint16 {
		nIdx := utf8(cp, name)
		dIdx := utf8(cp, desc)
		cp.count++
		cp.buf.WriteByte(12)
		_ = binary.Write(&cp.buf, binary.BigEndian, nIdx)
		_ = binary.Write(&cp.buf, binary.BigEndian, dIdx)
		return cp.count
	}
	writeIC := func(out *bytes.Buffer, attrName, innerCls, outerCls, innerName, innerFlags uint16) {
		_ = binary.Write(out, binary.BigEndian, attrName)
		_ = binary.Write(out, binary.BigEndian, uint32(10))
		_ = binary.Write(out, binary.BigEndian, uint16(1))
		_ = binary.Write(out, binary.BigEndian, innerCls)
		_ = binary.Write(out, binary.BigEndian, outerCls)
		_ = binary.Write(out, binary.BigEndian, innerName)
		_ = binary.Write(out, binary.BigEndian, innerFlags)
	}

	var outerBytes, innerBytes []byte
	{
		var cp miniCP
		outerCls := cls(&cp, "Outer")
		objCls := cls(&cp, "java/lang/Object")
		innerCls := cls(&cp, "Outer$Inner")
		innerSimple := utf8(&cp, "Inner")
		icAttr := utf8(&cp, "InnerClasses")
		var out bytes.Buffer
		_ = binary.Write(&out, binary.BigEndian, uint32(0xCAFEBABE))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(55))
		_ = binary.Write(&out, binary.BigEndian, cp.count+1)
		out.Write(cp.buf.Bytes())
		_ = binary.Write(&out, binary.BigEndian, uint16(0x0021))
		_ = binary.Write(&out, binary.BigEndian, outerCls)
		_ = binary.Write(&out, binary.BigEndian, objCls)
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		writeIC(&out, icAttr, innerCls, outerCls, innerSimple, 0)
		outerBytes = out.Bytes()
	}
	{
		var cp miniCP
		innerCls := cls(&cp, "Outer$Inner")
		objCls := cls(&cp, "java/lang/Object")
		outerCls := cls(&cp, "Outer")
		innerSimple := utf8(&cp, "Inner")
		icAttr := utf8(&cp, "InnerClasses")
		this0Name := utf8(&cp, "this$0")
		this0Desc := utf8(&cp, "LOuter;")
		this0Nat := nat(&cp, "this$0", "LOuter;")
		cp.count++
		cp.buf.WriteByte(9)
		_ = binary.Write(&cp.buf, binary.BigEndian, innerCls)
		_ = binary.Write(&cp.buf, binary.BigEndian, this0Nat)
		this0Ref := cp.count
		initName := utf8(&cp, "<init>")
		initDesc := utf8(&cp, "(LOuter;)V")
		objInitNat := nat(&cp, "<init>", "()V")
		cp.count++
		cp.buf.WriteByte(10)
		_ = binary.Write(&cp.buf, binary.BigEndian, objCls)
		_ = binary.Write(&cp.buf, binary.BigEndian, objInitNat)
		objInitRef := cp.count
		codeAttr := utf8(&cp, "Code")
		code := []byte{
			0x2a, 0x2b, 0xb5, byte(this0Ref >> 8), byte(this0Ref),
			0x2a, 0xb7, byte(objInitRef >> 8), byte(objInitRef),
			0xb1,
		}
		var out bytes.Buffer
		_ = binary.Write(&out, binary.BigEndian, uint32(0xCAFEBABE))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(55))
		_ = binary.Write(&out, binary.BigEndian, cp.count+1)
		out.Write(cp.buf.Bytes())
		_ = binary.Write(&out, binary.BigEndian, uint16(0x0020))
		_ = binary.Write(&out, binary.BigEndian, innerCls)
		_ = binary.Write(&out, binary.BigEndian, objCls)
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		_ = binary.Write(&out, binary.BigEndian, uint16(0x1010))
		_ = binary.Write(&out, binary.BigEndian, this0Name)
		_ = binary.Write(&out, binary.BigEndian, this0Desc)
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, initName)
		_ = binary.Write(&out, binary.BigEndian, initDesc)
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		_ = binary.Write(&out, binary.BigEndian, codeAttr)
		_ = binary.Write(&out, binary.BigEndian, uint32(12+len(code)))
		_ = binary.Write(&out, binary.BigEndian, uint16(2))
		_ = binary.Write(&out, binary.BigEndian, uint16(2))
		_ = binary.Write(&out, binary.BigEndian, uint32(len(code)))
		out.Write(code)
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		writeIC(&out, icAttr, innerCls, outerCls, innerSimple, 0)
		innerBytes = out.Bytes()
	}

	jarPath := writeTestJAR(t, map[string][]byte{
		"Outer.class":       outerBytes,
		"Outer$Inner.class": innerBytes,
	})
	rep, err := Analyze(context.Background(), jarPath, Options{Class: "Outer", Source: true})
	if err != nil {
		t.Fatalf("Analyze(Outer, source) failed: %v", err)
	}
	if rep.Java == nil || !strings.Contains(rep.Java.Source, "static class Inner") {
		t.Fatalf("expected javajive v1.4.2 to emit static class Inner natively, got:\n%s", rep.Java.Source)
	}
}
