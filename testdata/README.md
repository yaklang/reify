# testdata

No binary samples are committed.

Tests generate their inputs:

- `internal/backend/native/structs_test.go` compiles a tiny C program with `cc`
  into a temporary ELF, runs `structs`, and checks IDs, sizes and field offsets.
  The test is skipped when no C compiler is available.
- `internal/cli/java_test.go` compiles a tiny `Hello.java` with `javac`, packs
  the class into a temporary jar, and checks class listing, member names and
  source decompilation. The test is skipped when no JDK is available.
- `internal/detect/detect_test.go` writes synthetic headers (ELF, PE, ar, Java
  class, Mach-O fat, jar, directory) into `t.TempDir()`.

Real reports from released samples live in `../data/reports/`; the index with
sha256 and commands is `../data/index.json`.
