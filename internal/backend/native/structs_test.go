package native

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

func TestStructsGitScopeAndTransparency(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("ELF fixture")
	}
	const git = "/usr/bin/git"
	if _, err := os.Stat(git); err != nil {
		t.Skip("no /usr/bin/git")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	functions, err := Functions(ctx, git, Options{MaxSymbols: 10, FunctionLimit: 5})
	if err != nil || len(functions.Functions) == 0 {
		t.Skipf("no function fixture: %v", err)
	}
	target := functions.Functions[0]
	scoped, err := Structs(ctx, git, Options{Address: fmt.Sprintf("0x%x", target.Address), MaxSymbols: 10})
	if err != nil {
		t.Fatalf("scoped structs: %v", err)
	}
	if scoped.Stats.LowIRFunctions > 1 {
		t.Fatalf("--addr did not focus one function: low_ir_functions=%d", scoped.Stats.LowIRFunctions)
	}

	whole, err := Structs(ctx, git, Options{MaxSymbols: 10})
	if err != nil {
		t.Fatalf("whole structs: %v", err)
	}
	if whole.Stats.Returned != len(whole.Structs) {
		t.Fatalf("returned=%d, structs=%d", whole.Stats.Returned, len(whole.Structs))
	}
	if whole.Stats.FunctionsTotal <= 512 {
		t.Fatalf("functions_total=%d, want the artifact population, not the SSA budget", whole.Stats.FunctionsTotal)
	}
	if !whole.Partial {
		t.Fatal("whole-image recovery that hit the SSA budget must report partial")
	}
	foundBudget := false
	for _, diagnostic := range whole.Diagnostics {
		if diagnostic.Code == "function-budget" {
			foundBudget = true
		}
	}
	if !foundBudget {
		t.Fatalf("budget truncation was silent: %+v", whole.Diagnostics)
	}
	if len(whole.Structs) == 0 {
		t.Skip("git has no recovered aggregate in this build")
	}
	first := whole.Structs[0]
	if len(first.Members) != 0 {
		t.Fatalf("default answer leaked internal member ids: %v", first.Members)
	}
	if len(first.Functions) == 0 {
		t.Fatal("default answer has no functions[] reverse lookup")
	}
	if !strings.HasPrefix(first.Name, "recovered_0x") {
		t.Fatalf("struct name %q is not unified with source naming", first.Name)
	}
	if len(first.Fields) > 0 && !strings.HasPrefix(first.Fields[0].Name, "field_0x") {
		t.Fatalf("field name %q is not unified with source naming", first.Fields[0].Name)
	}

	full, err := Structs(ctx, git, Options{MaxSymbols: 10, StructMembers: true})
	if err != nil {
		t.Fatalf("full structs: %v", err)
	}
	if len(full.Structs) == 0 || len(full.Structs[0].Members) == 0 {
		t.Fatal("--detail full did not keep raw member ids")
	}
}
