package command_test

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func TestR9InputAndAddressAliases(t *testing.T) {
	path := r5GitFixture(t)
	summary := []string{"--detail", "summary", "--limit", "1", "--json", "--deterministic"}
	detectPos := runCLI(t, append([]string{"detect", path}, summary...)...)
	detectFile := runCLI(t, append([]string{"detect", "--file", path}, summary...)...)
	detectBoth := runCLI(t, append([]string{"detect", path, "--file", path}, summary...)...)
	if normalized(t, detectPos) != normalized(t, detectFile) || normalized(t, detectPos) != normalized(t, detectBoth) {
		t.Fatal("detect positional, --file and both forms differ")
	}

	dumpAddr := runCLI(t, "dump", path, "--addr", "0x401000", "--size", "8", "--json", "--deterministic")
	dumpAddress := runCLI(t, "dump", "--file", path, "--address", "0x401000", "--size", "8", "--json", "--deterministic")
	if normalized(t, dumpAddr) != normalized(t, dumpAddress) {
		t.Fatal("dump --addr and --address differ")
	}

	r6path, _ := r6Fixture(t)
	functions := runCLI(t, "functions", r6path, "--json", "--deterministic")
	leafAddress := float64(0)
	for _, raw := range functions["functions"].([]any) {
		row := raw.(map[string]any)
		if row["name"] == "leaf_0" {
			leafAddress = row["address"].(float64)
			break
		}
	}
	if leafAddress == 0 {
		t.Fatal("fixture has no leaf_0 boundary")
	}
	addressArg := fmt.Sprintf("0x%x", uint64(leafAddress))
	disasmAddr := runCLI(t, "disasm", r6path, "--addr", addressArg, "--size", "1", "--json", "--deterministic")
	disasmAddress := runCLI(t, "disasm", r6path, "--address", addressArg, "--size", "1", "--json", "--deterministic")
	if normalized(t, disasmAddr) != normalized(t, disasmAddress) {
		t.Fatal("disasm --addr and --address differ")
	}

	// Any command with an address flag accepts both spellings, including the
	// extract spelling that only worked as --addr before.
	extractAddr := runCLI(t, "extract", path, "--addr", "0x401000", "--kind", "u8", "--json", "--deterministic")
	extractAddress := runCLI(t, "extract", path, "--address", "0x401000", "--kind", "u8", "--json", "--deterministic")
	if normalized(t, extractAddr) != normalized(t, extractAddress) {
		t.Fatal("extract --addr and --address differ")
	}

	for _, tc := range []struct {
		name   string
		args   []string
		needle string
	}{
		{"addr-disagree", []string{"dump", path, "--addr", "0x401000", "--address", "0x401001", "--size", "4"}, "disagree"},
		{"file-conflict", []string{"detect", path, "--file", "/bin/ls", "--json"}, "conflicts with positional input"},
		{"file-extra-positional", []string{"disasm", path, "--file", path, "/bin/ls"}, "conflicts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := runCommandRaw(t, tc.args...)
			if code != 2 || !strings.Contains(stderr, tc.needle) {
				t.Fatalf("rc=%d stderr=%s", code, stderr)
			}
		})
	}
}

func TestR9UnknownFlagIsUsageError(t *testing.T) {
	path := r5GitFixture(t)
	for _, tc := range []struct {
		name   string
		args   []string
		needle string
	}{
		{"plain", []string{"sections", path, "--bogus", "--json"}, `unknown flag "--bogus"`},
		{"typo", []string{"disasm", path, "--adress", "0x401017", "--json"}, `did you mean "--address"`},
		{"detect-address", []string{"detect", path, "--addr", "0x401017", "--json"}, `unknown flag "--addr"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runCommandRaw(t, tc.args...)
			if code != 2 || !strings.Contains(stderr, tc.needle) {
				t.Fatalf("rc=%d stderr=%s stdout=%s", code, stderr, stdout)
			}
		})
	}
}

func TestR9DumpRequiresTarget(t *testing.T) {
	path := r5GitFixture(t)
	code, _, stderr := runCommandRaw(t, "dump", path, "--json")
	if code != 2 || !strings.Contains(stderr, "dump requires --section NAME or --addr 0xADDR") {
		t.Fatalf("no target: rc=%d stderr=%s", code, stderr)
	}
	code, _, stderr = runCommandRaw(t, "dump", path, "--size", "4", "--json")
	if code != 2 || !strings.Contains(stderr, "--size requires --addr") {
		t.Fatalf("size without address: rc=%d stderr=%s", code, stderr)
	}
	code, _, stderr = runCommandRaw(t, "dump", path, "--section", ".text", "--size", "16", "--json")
	if code != 2 || !strings.Contains(stderr, "cannot be combined with --section") {
		t.Fatalf("section+size: rc=%d stderr=%s", code, stderr)
	}
	dump := runCLI(t, "dump", path, "--section", ".text", "--json", "--deterministic")
	lines := dump["dump"].(map[string]any)["lines"].([]any)
	if len(lines) == 0 {
		t.Fatal("section dump has no lines")
	}
}

func TestR9DisasmFuncs(t *testing.T) {
	path, _ := r6Fixture(t)
	report := runCLI(t, "disasm", path, "--funcs", "leaf_0,leaf_1", "--json", "--deterministic")
	rows := report["instructions"].([]any)
	if len(rows) != 2 {
		t.Fatalf("funcs kept %d instructions", len(rows))
	}
	for index, want := range []string{"leaf_0", "leaf_1"} {
		row := rows[index].(map[string]any)
		if row["function_name"] != want || row["function"] == nil {
			t.Fatalf("row %d function fields: %v", index, row)
		}
	}
	code, text, stderr := runCommandRaw(t, "disasm", path, "--funcs", "leaf_0,leaf_1")
	if code != 0 {
		t.Fatalf("text: rc=%d stderr=%s", code, stderr)
	}
	for _, want := range []string{"; function leaf_0 (0x", "; function leaf_1 (0x", "Instructions: 2"} {
		if !strings.Contains(string(text), want) {
			t.Fatalf("text lacks %q:\n%s", want, text)
		}
	}

	equivalent(t, "disasm", path, []string{"--funcs", "leaf_0,leaf_1"}, map[string]any{"functions": "leaf_0,leaf_1"})

	// Duplicates collapse, so one requested function keeps the single-function
	// text shape without a batch header.
	code, deduped, stderr := runCommandRaw(t, "disasm", path, "--funcs", "leaf_0,leaf_0")
	if code != 0 || strings.Contains(string(deduped), "; function") || !strings.Contains(string(deduped), "Instructions: 1") {
		t.Fatalf("dedupe: rc=%d stderr=%s\n%s", code, stderr, deduped)
	}

	// One bad name reports a diagnostic and keeps the good block.
	partial := runCLI(t, "disasm", path, "--funcs", "leaf_0,nosuch_function", "--json", "--deterministic")
	diagnostics, _ := json.Marshal(partial["diagnostics"])
	if len(partial["instructions"].([]any)) != 1 || !strings.Contains(string(diagnostics), "function_failed") {
		t.Fatalf("partial: instructions=%d diagnostics=%s", len(partial["instructions"].([]any)), diagnostics)
	}

	for _, tc := range []struct {
		name   string
		args   []string
		needle string
	}{
		{"conflict-func", []string{"disasm", path, "--funcs", "leaf_0,leaf_1", "--func", "leaf_0"}, "mutually exclusive"},
		{"conflict-address", []string{"disasm", path, "--funcs", "leaf_0", "--addr", "0x401017", "--size", "1"}, "mutually exclusive"},
		{"all-fail", []string{"disasm", path, "--funcs", "nosuch_a,nosuch_b"}, "no function disassembled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := runCommandRaw(t, tc.args...)
			if code != 2 || !strings.Contains(stderr, tc.needle) {
				t.Fatalf("rc=%d stderr=%s", code, stderr)
			}
		})
	}
}

func TestR9SectionsSize(t *testing.T) {
	path := r5GitFixture(t)
	report := equivalent(t, "sections", path, nil, map[string]any{})
	sections := report["sections"].([]any)
	if len(sections) == 0 {
		t.Fatal("fixture has no sections")
	}
	for _, raw := range sections {
		section := raw.(map[string]any)
		if section["size"] != section["memory_size"] || section["size"] == nil {
			t.Fatalf("section %v size=%v memory_size=%v", section["name"], section["size"], section["memory_size"])
		}
	}
	code, text, stderr := runCommandRaw(t, "sections", path, "--format", "text")
	if code != 0 || !strings.Contains(string(text), "FILE_SIZE  SIZE") {
		t.Fatalf("text header: rc=%d stderr=%s\n%s", code, stderr, text)
	}

	// .bss has no file bytes but a nonzero declared size.
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	bss := runCLI(t, "sections", "/bin/ls", "--json", "--deterministic", "--jq", `[.sections[] | select(.name == ".bss")][0]`)
	if bss["size"] != bss["memory_size"] || bss["size"].(float64) <= 0 || bss["file_size"] != float64(0) {
		t.Fatalf(".bss size=%v memory_size=%v file_size=%v", bss["size"], bss["memory_size"], bss["file_size"])
	}
}
