package native

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestStructsTinyELF(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("ELF fixture")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		cc, err = exec.LookPath("gcc")
	}
	if err != nil {
		t.Skip("no C compiler")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "fixture.c")
	binary := filepath.Join(dir, "fixture")
	code := `
struct point { int x; int y; long z; };
struct holder { struct point p; char name[16]; };
struct holder g;
int main(void) {
    g.p.x = 1;
    g.p.y = 2;
    g.p.z = 3;
    g.name[0] = 'a';
    return g.p.x;
}
`
	if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	build := exec.Command(cc, "-O0", "-g", "-o", binary, src)
	if output, err := build.CombinedOutput(); err != nil {
		t.Skipf("cannot build fixture: %v\n%s", err, output)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	report, err := Structs(ctx, binary, Options{MaxSymbols: 50})
	if err != nil {
		t.Fatalf("structs: %v", err)
	}
	if !report.OK {
		t.Fatalf("report: %+v", report.Error)
	}
	if len(report.Structs) == 0 {
		t.Fatalf("no structs recovered")
	}
	for _, candidate := range report.Structs {
		if candidate.ID == "" || candidate.Size <= 0 {
			t.Fatalf("bad struct: %+v", candidate)
		}
		for _, field := range candidate.Fields {
			if field.Offset < 0 || field.Size <= 0 {
				t.Fatalf("bad field: %+v", field)
			}
		}
	}
}
