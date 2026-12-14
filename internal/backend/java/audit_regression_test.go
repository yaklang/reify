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

// auditValidClassBytes builds a tiny valid JVM classfile (major 52 / Java 8)
// with the given internal name (e.g. "com/example/Foo") extending java/lang/Object.
func auditValidClassBytes(internalName string) []byte {
	var b bytes.Buffer
	writeU16 := func(v uint16) {
		var tmp [2]byte
		binary.BigEndian.PutUint16(tmp[:], v)
		b.Write(tmp[:])
	}
	writeU32 := func(v uint32) {
		var tmp [4]byte
		binary.BigEndian.PutUint32(tmp[:], v)
		b.Write(tmp[:])
	}
	writeUTF8 := func(s string) {
		b.WriteByte(1) // CONSTANT_Utf8
		writeU16(uint16(len(s)))
		b.WriteString(s)
	}
	writeU32(0xCAFEBABE)
	writeU16(0)  // minor
	writeU16(52) // major (Java 8)
	writeU16(5)  // constant_pool_count = 4 entries + 1
	// #1: Utf8 internalName
	writeUTF8(internalName)
	// #2: Class #1
	b.WriteByte(7)
	writeU16(1)
	// #3: Utf8 "java/lang/Object"
	writeUTF8("java/lang/Object")
	// #4: Class #3
	b.WriteByte(7)
	writeU16(3)
	writeU16(0x0021) // ACC_PUBLIC | ACC_SUPER
	writeU16(2)      // this_class
	writeU16(4)      // super_class
	writeU16(0)      // interfaces_count
	writeU16(0)      // fields_count
	writeU16(0)      // methods_count
	writeU16(0)      // attributes_count
	return b.Bytes()
}

// TestAuditJavaZipBombCumulativeBudgetAndOversizedEntry guards MEM-04:
// 1. A >16 MiB single entry fails explicitly instead of silently truncating.
// 2. A multi-entry Zip Bomb exceeding the 256 MiB cumulative budget fails cleanly.
func TestAuditJavaZipBombCumulativeBudgetAndOversizedEntry(t *testing.T) {
	// 1. Single oversized .class on disk (>16 MiB)
	dir := t.TempDir()
	bigClass := filepath.Join(dir, "Huge.class")
	f, err := os.Create(bigClass)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxJavaClassBytes + 1024); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := Analyze(context.Background(), bigClass, Options{}); err == nil || !strings.Contains(err.Error(), "exceeds maximum entry size") {
		t.Fatalf("oversized .class: got err=%v, want size-limit error", err)
	}

	// 2. Multi-entry Zip Bomb: 300 entries * 1 MiB zeros (compresses to ~300 KiB on disk,
	// exceeds 256 MiB cumulative decompression budget when MaxClasses=-1).
	bombJar := filepath.Join(dir, "bomb.jar")
	zf, err := os.Create(bombJar)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	zeros := make([]byte, 1<<20)
	for i := 0; i < 300; i++ {
		w, err := zw.Create("pkg/Bomb" + string(rune('A'+(i/26))) + string(rune('A'+(i%26))) + ".class")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(zeros); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = Analyze(context.Background(), bombJar, Options{MaxClasses: -1})
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("zip bomb JAR: got err=%v, want cumulative budget error", err)
	}
}

// TestAuditJavaMRJarAmbiguityJMODAndCancel guards RES-04 and SEM-07:
// 1. Canceled context aborts immediately.
// 2. Multi-Release JAR entries under META-INF/versions/<N>/ are indexed & selectable.
// 3. Ambiguous suffix match returns an explicit diagnostic error instead of picking silently.
// 4. JMOD (JM\x01\x00 + ZIP with classes/) is parsed cleanly.
func TestAuditJavaMRJarAmbiguityJMODAndCancel(t *testing.T) {
	dir := t.TempDir()

	// Build an MR-JAR containing a/Bar.class, z/Bar.class, and META-INF/versions/21/mr/Only21.class.
	jarPath := filepath.Join(dir, "mr.jar")
	zf, err := os.Create(jarPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	for name, cls := range map[string]string{
		"a/Bar.class":                          "a/Bar",
		"z/Bar.class":                          "z/Bar",
		"META-INF/versions/21/mr/Only21.class": "mr/Only21",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(auditValidClassBytes(cls)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}

	// 1. Canceled context
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Analyze(canceled, jarPath, Options{}); err == nil {
		t.Fatal("expected error on canceled context")
	}

	// 2. MR-JAR version 21 class is discoverable & decompilable
	rep, err := Analyze(context.Background(), jarPath, Options{Class: "mr.Only21", Source: true})
	if err != nil {
		t.Fatalf("MR-JAR mr.Only21 analyze failed: %v", err)
	}
	if rep.Java == nil || rep.Java.SourceClass != "mr.Only21" || !strings.Contains(rep.Java.Source, "class Only21") {
		t.Fatalf("unexpected MR-JAR decompile result: %+v", rep.Java)
	}

	// 3. Ambiguous suffix --class Bar must error instead of picking silently
	if _, err := Analyze(context.Background(), jarPath, Options{Class: "Bar"}); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous class Bar: got err=%v, want ambiguity error", err)
	}
	// Exact match --class a.Bar succeeds
	repExact, err := Analyze(context.Background(), jarPath, Options{Class: "a.Bar"})
	if err != nil || repExact.Java == nil || len(repExact.Java.Classes) != 1 || repExact.Java.Classes[0].Name != "a.Bar" {
		t.Fatalf("exact class a.Bar failed: rep=%+v err=%v", repExact, err)
	}

	// 4. JMOD archive (JM\x01\x00 + ZIP with classes/mod/Hello.class)
	var zipBuf bytes.Buffer
	jw := zip.NewWriter(&zipBuf)
	w, err := jw.Create("classes/mod/Hello.class")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(auditValidClassBytes("mod/Hello")); err != nil {
		t.Fatal(err)
	}
	if err := jw.Close(); err != nil {
		t.Fatal(err)
	}
	jmodPath := filepath.Join(dir, "sample.jmod")
	jmodBytes := append([]byte{'J', 'M', 0x01, 0x00}, zipBuf.Bytes()...)
	if err := os.WriteFile(jmodPath, jmodBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	repJmod, err := Analyze(context.Background(), jmodPath, Options{Class: "mod.Hello", Source: true})
	if err != nil {
		t.Fatalf("JMOD analyze failed: %v", err)
	}
	if repJmod.Format != "jmod" || repJmod.Java == nil || !strings.Contains(repJmod.Java.Source, "class Hello") {
		t.Fatalf("unexpected JMOD result: format=%q java=%+v", repJmod.Format, repJmod.Java)
	}
}
