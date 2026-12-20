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

func TestNormalizeExplicitOuterThisInnerClasses(t *testing.T) {
	in := `public class Outer {
	int secret;

	public static void main(String[] args) {
		Outer o = new Outer();
		System.out.println(new Outer.Inner(o).bump(9));
	}

	class Inner {
		final Outer this$0;

		Inner(Outer var1) {
			this.this$0 = var1;
		}
		int bump(int var1) {
			Outer var2 = this.this$0;
			var2.secret = var2.secret + var1;
			return this.this$0.secret * 2;
		}
	}

	private final class PrivInner {
		final Outer this$0;

		PrivInner(Outer var1) {
			this.this$0 = var1;
		}
	}

	static class AlreadyStatic {
		final Outer this$0;
		AlreadyStatic(Outer o) { this.this$0 = o; }
	}

	class UsesQualifiedOuterThis {
		final Outer this$0;
		UsesQualifiedOuterThis(Outer o) { this.this$0 = o; }
		int read() { return Outer.this.secret; }
	}
}
`
	got := normalizeExplicitOuterThisInnerClasses(in)
	for _, want := range []string{
		"\tstatic class Inner {",
		"\tprivate static final class PrivInner {",
		"\tstatic class AlreadyStatic {",
		"\tclass UsesQualifiedOuterThis {",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("normalized source missing %q:\n%s", want, got)
		}
	}
	if strings.HasPrefix(got, "static public class Outer") || strings.Contains(got, "static public class Outer") {
		t.Fatalf("top-level class must stay unchanged:\n%s", got)
	}
	if strings.Contains(got, "static static class AlreadyStatic") {
		t.Fatalf("already-static class duplicated modifier:\n%s", got)
	}
}
