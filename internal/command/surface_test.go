package command_test

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/yaklang/reify/internal/command"
)

// TestCommandHelpStartsWithWhenAndExamples enforces the help contract: the
// first screen answers "when do I use this" and gives copyable examples. The
// contract is generated from commandWhen/commandExamples, so a new command
// cannot ship without it.
func TestCommandHelpStartsWithWhenAndExamples(t *testing.T) {
	for _, spec := range command.CLI() {
		if spec.Name == "version" || spec.Name == "help" {
			continue
		}
		code, out, stderr := runCommandRaw(t, spec.Name, "--help")
		if code != 0 || stderr != "" {
			t.Errorf("%s --help: rc=%d stderr=%s", spec.Name, code, stderr)
			continue
		}
		help := string(out)
		if !strings.HasPrefix(help, "WHEN TO USE\n  ") {
			t.Errorf("%s --help does not start with WHEN TO USE:\n%s", spec.Name, firstLines(help, 3))
		}
		if !strings.Contains(help, "\nEXAMPLES\n  reify ") {
			t.Errorf("%s --help has no copyable examples", spec.Name)
		}
	}
}

func TestCommandSurfaceAliases(t *testing.T) {
	cases := []struct {
		command string
		want    string
	}{
		{"disasm", "Compatibility alias of lift --mode asm"},
		{"source", "Compatibility alias of lift --mode source"},
		{"constants", "Compatibility alias of search"},
		{"search", "Find a value by content"},
	}
	for _, tc := range cases {
		code, out, _ := runCommandRaw(t, tc.command, "--help")
		if code != 0 || !strings.Contains(string(out), tc.want) {
			t.Errorf("%s --help does not contain %q:\n%s", tc.command, tc.want, firstLines(string(out), 5))
		}
	}
}

func TestTopLevelProblemToCommandMap(t *testing.T) {
	code, out, _ := runCommandRaw(t, "--help")
	if code != 0 {
		t.Fatalf("--help rc=%d", code)
	}
	help := string(out)
	for _, want := range []string{
		"find entry / main", "who references a string", "find a constant",
		"disassemble one function", "read pseudo-C", "check a function boundary",
		"see struct layouts", "see the call graph", "which function owns an address",
		"disasm    = lift --mode asm", "source    = lift --mode source",
		"constants = search",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("top-level help is missing %q", want)
		}
	}
}

// TestSearchAliasRegexAndStringsDeprecation pins the de-duplication contract:
// search and constants are the same capability, regex works, and the old
// strings filters still run with a deprecation warning.
func TestSearchAliasRegexAndStringsDeprecation(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	path := "/bin/ls"
	search := runCLI(t, "search", path, "--value", "GNU", "--substring", "--limit", "3", "--json", "--deterministic")
	if search["command"] != "search" {
		t.Errorf("search report command = %v, want search", search["command"])
	}
	constants := runCLI(t, "constants", path, "--value", "GNU", "--substring", "--limit", "3", "--json", "--deterministic")
	if got, want := len(search["constants"].([]any)), len(constants["constants"].([]any)); got != want || got == 0 {
		t.Fatalf("search returned %d records, constants returned %d", got, want)
	}
	if normalized(t, search["constants"].([]any)[0].(map[string]any)) != normalized(t, constants["constants"].([]any)[0].(map[string]any)) {
		t.Fatal("search and constants disagree on the first match")
	}

	regex := runCLI(t, "search", path, "--value", "GNU .*option", "--regex", "--limit", "3", "--json", "--deterministic")
	matches := regex["constants"].([]any)
	if len(matches) == 0 {
		t.Fatal("regex search found no 'GNU .*option' match")
	}
	preview := matches[0].(map[string]any)["preview"].(string)
	if !strings.Contains(preview, "GNU") || !strings.Contains(preview, "option") {
		t.Errorf("regex preview = %q, want a GNU ... option run", preview)
	}

	code, out, stderr := runCommandRaw(t, "strings", path, "--match", "GNU", "--json", "--limit", "1")
	if code != 0 {
		t.Fatalf("strings --match rc=%d", code)
	}
	if !strings.Contains(stderr, "deprecated") || !strings.Contains(stderr, "reify search") {
		t.Errorf("strings --match has no deprecation warning: %q", stderr)
	}
	var report map[string]any
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("strings --match JSON: %v", err)
	}
	if len(report["strings"].([]any)) == 0 {
		t.Fatal("strings --match returned no rows")
	}
}

func TestMCPExposesSearchAndMarksAliases(t *testing.T) {
	tools := listMCPTools(t)
	have := make(map[string]bool, len(tools))
	for _, name := range tools {
		have[name] = true
	}
	if !have["reify_search"] {
		t.Fatal("MCP has no reify_search tool")
	}
	if !have["reify_constants"] || !have["reify_disasm"] || !have["reify_source"] {
		t.Fatal("compatibility alias tools were removed")
	}
	if runtime.GOOS != "linux" {
		return
	}
	path := "/bin/ls"
	search := callMCP(t, "reify_search", map[string]any{"path": path, "value": "GNU", "substring": true, "limit": 2, "deterministic": true})
	constants := callMCP(t, "reify_constants", map[string]any{"path": path, "value": "GNU", "substring": true, "limit": 2, "deterministic": true})
	if len(search["constants"].([]any)) != len(constants["constants"].([]any)) {
		t.Fatal("reify_search and reify_constants disagree")
	}
}

func firstLines(text string, count int) string {
	lines := strings.Split(text, "\n")
	if len(lines) > count {
		lines = lines[:count]
	}
	return strings.Join(lines, "\n")
}
