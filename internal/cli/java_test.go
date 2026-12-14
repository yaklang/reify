package cli

import (
	"archive/zip"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildJar(t *testing.T) string {
	t.Helper()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("no javac")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "Hello.java")
	code := `public class Hello {
    public int add(int a, int b) { return a + b; }
    public String name() { return "hello"; }
}
`
	if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	compile := exec.Command(javac, "--release", "21", "-d", dir, src)
	if output, err := compile.CombinedOutput(); err != nil {
		// Fall back when the host JDK is older than 21 (or predates --release).
		compile = exec.Command(javac, "-d", dir, src)
		if output2, err2 := compile.CombinedOutput(); err2 != nil {
			t.Skipf("javac failed: %v\n%s\n%s", err2, output, output2)
		}
	}
	jarPath := filepath.Join(dir, "hello.jar")
	jar, err := os.Create(jarPath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(jar)
	class, err := os.ReadFile(filepath.Join(dir, "Hello.class"))
	if err != nil {
		t.Fatal(err)
	}
	entry, err := writer.Create("Hello.class")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = entry.Write(class)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := jar.Close(); err != nil {
		t.Fatal(err)
	}
	return jarPath
}

func TestJavaListAndSource(t *testing.T) {
	jar := buildJar(t)
	code, report, _ := runCLI(t, "java", jar, "--json", "--max-classes", "1", "--detail", "full")
	if code != 0 || !report.OK || report.Java == nil || len(report.Java.Classes) != 1 {
		t.Fatalf("code=%d report=%+v", code, report)
	}
	class := report.Java.Classes[0]
	if class.Name != "Hello" || class.ID != "class:Hello" || class.MethodCount < 2 {
		t.Fatalf("class=%+v", class)
	}
	if len(class.Methods) == 0 || class.Methods[0].Name == "" {
		t.Fatalf("methods: %+v", class.Methods)
	}

	code, report, _ = runCLI(t, "java", jar, "--class", "Hello", "--source", "--json")
	if code != 0 || !report.OK || report.Java == nil {
		t.Fatalf("source: code=%d report=%+v", code, report)
	}
	if !strings.Contains(report.Java.Source, "class Hello") {
		t.Fatalf("source: %q", report.Java.Source)
	}
	if !bytes.Contains([]byte(report.Java.Source), []byte("add")) {
		t.Fatalf("source missing method: %q", report.Java.Source)
	}
}
