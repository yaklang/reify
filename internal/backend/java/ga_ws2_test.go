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

func buildMinimalClassBytes(internalName string) []byte {
	// Minimal valid Java 8 (major 52) classfile with empty body.
	var b bytes.Buffer
	writeU2 := func(v uint16) { b.WriteByte(byte(v >> 8)); b.WriteByte(byte(v)) }
	writeU4 := func(v uint32) {
		b.WriteByte(byte(v >> 24))
		b.WriteByte(byte(v >> 16))
		b.WriteByte(byte(v >> 8))
		b.WriteByte(byte(v))
	}
	writeUtf8 := func(s string) {
		b.WriteByte(1)
		writeU2(uint16(len(s)))
		b.WriteString(s)
	}
	writeU4(0xCAFEBABE)
	writeU2(0)  // minor
	writeU2(52) // major
	writeU2(5)  // constant_pool_count = 5 (entries 1..4)
	// #1 Class -> #2
	b.WriteByte(7)
	writeU2(2)
	// #2 Utf8 internalName
	writeUtf8(internalName)
	// #3 Class -> #4
	b.WriteByte(7)
	writeU2(4)
	// #4 Utf8 java/lang/Object
	writeUtf8("java/lang/Object")
	writeU2(0x0021) // public super
	writeU2(1)      // this_class
	writeU2(3)      // super_class
	writeU2(0)      // interfaces
	writeU2(0)      // fields
	writeU2(0)      // methods
	writeU2(0)      // attributes
	return b.Bytes()
}

func makeZipBytes(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestJDKVersionSelectsMultiReleaseEntry(t *testing.T) {
	dir := t.TempDir()
	jarPath := filepath.Join(dir, "mr.jar")
	jarBytes := makeZipBytes(t, map[string][]byte{
		"META-INF/MANIFEST.MF":                          []byte("Manifest-Version: 1.0\nMulti-Release: true\n"),
		"com/example/Base.class":                        buildMinimalClassBytes("com/example/Base"),
		"META-INF/versions/17/com/example/Only17.class": buildMinimalClassBytes("com/example/Only17"),
	})
	if err := os.WriteFile(jarPath, jarBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	// Default (0) picks highest available version (17).
	rep, err := Analyze(context.Background(), jarPath, Options{Class: "com.example.Only17"})
	if err != nil || rep.Java == nil || len(rep.Java.Classes) != 1 {
		t.Fatalf("default MR-JAR should find Only17: rep=%+v err=%v", rep, err)
	}
	// --jdk-version 11 hides META-INF/versions/17 classes.
	if _, err := Analyze(context.Background(), jarPath, Options{Class: "com.example.Only17", JDKVersion: 11}); err == nil {
		t.Fatal("expected Only17 to be hidden under JDKVersion=11")
	}
}

func TestWARNestedLibEnumerationAndCrossLayerAmbiguity(t *testing.T) {
	dir := t.TempDir()
	nestedJar := makeZipBytes(t, map[string][]byte{
		"com/nested/Foo.class": buildMinimalClassBytes("com/nested/Foo"),
	})
	// WAR with classes only in WEB-INF/lib/*.jar must enumerate them.
	warPath := filepath.Join(dir, "app.war")
	warBytes := makeZipBytes(t, map[string][]byte{
		"WEB-INF/web.xml":      []byte("<web-app/>"),
		"WEB-INF/lib/core.jar": nestedJar,
	})
	if err := os.WriteFile(warPath, warBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Analyze(context.Background(), warPath, Options{})
	if err != nil {
		t.Fatalf("Analyze WAR: %v", err)
	}
	if rep.Format != "war" {
		t.Fatalf("format = %q, want war", rep.Format)
	}
	if rep.Java == nil || len(rep.Java.Classes) != 1 || rep.Java.Classes[0].Name != "com.nested.Foo" {
		t.Fatalf("expected nested WAR class com.nested.Foo, got %+v", rep.Java)
	}

	// Cross-layer ClassLoader precedence: unique match com.outer.Foo in
	// BOOT-INF/classes wins over shadowed com.nested.Foo in BOOT-INF/lib/dep.jar
	// and records an info class_shadowed_dependency diagnostic.
	precedencePath := filepath.Join(dir, "precedence.jar")
	precedenceBytes := makeZipBytes(t, map[string][]byte{
		"BOOT-INF/classes/com/outer/Foo.class": buildMinimalClassBytes("com/outer/Foo"),
		"BOOT-INF/lib/dep.jar":                 nestedJar,
	})
	if err := os.WriteFile(precedencePath, precedenceBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	precRep, err := Analyze(context.Background(), precedencePath, Options{Class: "Foo"})
	if err != nil {
		t.Fatalf("expected BOOT-INF/classes precedence for SimpleName Foo, got err=%v", err)
	}
	if precRep.Java == nil || len(precRep.Java.Classes) != 1 || precRep.Java.Classes[0].Name != "com.outer.Foo" {
		t.Fatalf("expected com.outer.Foo selected, got %+v", precRep.Java)
	}
	sawShadowDiag := false
	for _, d := range precRep.Diagnostics {
		if d.Code == "class_shadowed_dependency" {
			sawShadowDiag = true
		}
	}
	if !sawShadowDiag {
		t.Fatalf("expected class_shadowed_dependency diagnostic, got %+v", precRep.Diagnostics)
	}

	// Same-layer ambiguity across nested JARs must still return an error.
	nestedJar2 := makeZipBytes(t, map[string][]byte{
		"com/other/Foo.class": buildMinimalClassBytes("com/other/Foo"),
	})
	nestedAmbigPath := filepath.Join(dir, "nested-ambig.jar")
	nestedAmbigBytes := makeZipBytes(t, map[string][]byte{
		"BOOT-INF/lib/dep1.jar": nestedJar,
		"BOOT-INF/lib/dep2.jar": nestedJar2,
	})
	if err := os.WriteFile(nestedAmbigPath, nestedAmbigBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Analyze(context.Background(), nestedAmbigPath, Options{Class: "Foo"}); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected same-layer nested ambiguity error for SimpleName Foo, got err=%v", err)
	}
}

func TestParseClassEntryNameJMODOnlyStripsClassesPrefix(t *testing.T) {
	if logical, _, ok := parseClassEntryName("classes/com/Foo.class", false); !ok || logical != "classes/com/Foo" {
		t.Fatalf("non-JMOD must preserve classes/ package, got logical=%q ok=%v", logical, ok)
	}
	if logical, _, ok := parseClassEntryName("classes/com/Foo.class", true); !ok || logical != "com/Foo" {
		t.Fatalf("JMOD must strip classes/ prefix, got logical=%q ok=%v", logical, ok)
	}
}

func TestNestedFatJARAnalyzeSumsTotalClassesAndDEXHeaderCount(t *testing.T) {
	dir := t.TempDir()
	nestedJar := makeZipBytes(t, map[string][]byte{
		"com/nested/One.class": buildMinimalClassBytes("com/nested/One"),
		"com/nested/Two.class": buildMinimalClassBytes("com/nested/Two"),
	})
	fatJarPath := filepath.Join(dir, "fat.jar")
	fatJarBytes := makeZipBytes(t, map[string][]byte{
		"META-INF/MANIFEST.MF":           []byte("Manifest-Version: 1.0\n"),
		"com/outer/Root.class":           buildMinimalClassBytes("com/outer/Root"),
		"BOOT-INF/lib/nested-sample.jar": nestedJar,
	})
	if err := os.WriteFile(fatJarPath, fatJarBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := Analyze(context.Background(), fatJarPath, Options{Class: "com.nested.Two", Source: true})
	if err != nil {
		t.Fatalf("Analyze fat.jar with nested --class: %v", err)
	}
	if rep.Stats == nil || rep.Stats.ClassesTotal != 3 {
		t.Fatalf("Stats.ClassesTotal = %+v, want 3 across outer + nested JARs", rep.Stats)
	}
	if rep.Java == nil || rep.Java.SourceClass != "com.nested.Two" || !strings.Contains(rep.Java.Source, "Two") {
		t.Fatalf("expected nested class com.nested.Two to decompile, got %+v", rep.Java)
	}

	// Verify fastCountDEXHeader parses the little-endian class_defs_size @ 0x60.
	var dexHdr [0x70]byte
	copy(dexHdr[0:8], []byte{'d', 'e', 'x', '\n', '0', '3', '5', 0})
	binary.LittleEndian.PutUint32(dexHdr[0x60:0x64], 42)
	count, ok := fastCountDEXHeader(bytes.NewReader(dexHdr[:]))
	if !ok || count != 42 {
		t.Fatalf("fastCountDEXHeader = (%d, %v), want (42, true)", count, ok)
	}
}
