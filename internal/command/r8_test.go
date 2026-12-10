package command_test

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/yaklang/reify/schema"
)

func TestR8CallsFieldDocumentation(t *testing.T) {
	var documented []string
	for i := 0; i < reflect.TypeOf(schema.CallEdge{}).NumField(); i++ {
		tag := reflect.TypeOf(schema.CallEdge{}).Field(i).Tag.Get("json")
		name := strings.Split(tag, ",")[0]
		if name == "" || name == "-" {
			continue
		}
		documented = append(documented, name)
	}
	if len(documented) != 12 {
		t.Fatalf("CallEdge gained or lost a JSON field: %v; update the calls help and docs", documented)
	}
	code, help, stderr := runCommandRaw(t, "calls", "--help")
	if code != 0 || stderr != "" {
		t.Fatalf("calls --help: rc=%d stderr=%s", code, stderr)
	}
	for _, name := range documented {
		if !strings.Contains(string(help), "\n  "+name+" ") {
			t.Errorf("calls --help does not document calls[].%s", name)
		}
	}

	// Every key an edge actually emits must be one of the documented ones.
	path := r5GitFixture(t)
	r := equivalent(t, "calls", path, []string{"--all"}, map[string]any{"all": true})
	edges := r["calls"].([]any)
	if len(edges) == 0 {
		t.Fatal("fixture has no call edges")
	}
	known := make(map[string]bool, len(documented))
	for _, name := range documented {
		known[name] = true
	}
	direct, indirect := false, false
	for _, raw := range edges {
		for key := range raw.(map[string]any) {
			if !known[key] {
				t.Errorf("edge emits undocumented key %q", key)
			}
		}
		direct = direct || raw.(map[string]any)["kind"] == "call"
		indirect = indirect || raw.(map[string]any)["kind"] == "import"
	}
	if !direct || !indirect {
		t.Fatalf("fixture must emit both direct and import edges: direct=%t indirect=%t", direct, indirect)
	}
}

func TestR8CallSiteOffset(t *testing.T) {
	path := r5GitFixture(t)
	image, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r := equivalent(t, "calls", path, []string{"--all"}, map[string]any{"all": true})
	checked := map[string]bool{}
	for _, raw := range r["calls"].([]any) {
		edge := raw.(map[string]any)
		offset, ok := edge["site_offset"].(float64)
		if !ok {
			t.Fatalf("edge has no site_offset: %v", edge)
		}
		var want = []byte{0xe8} // direct call rel32
		switch edge["kind"] {
		case "import":
			want = []byte{0xff, 0x15} // call qword ptr [rip+disp32]
		case "tail_call":
			// A tail jump is short (eb), near (e9), or indirect (ff 25).
			if int(offset)+2 <= len(image) && image[int(offset)] == 0xff && image[int(offset)+1] == 0x25 {
				want = []byte{0xff, 0x25}
			} else if int(offset) < len(image) && image[int(offset)] == 0xeb {
				want = []byte{0xeb}
			} else {
				want = []byte{0xe9}
			}
		}
		if int(offset)+len(want) > len(image) {
			t.Fatalf("site_offset 0x%x is outside the %d-byte file", uint64(offset), len(image))
		}
		if got := image[int(offset) : int(offset)+len(want)]; string(got) != string(want) {
			t.Fatalf("%s at site 0x%x has site_offset 0x%x with bytes % x; want % x",
				edge["instruction"], uint64(edge["site"].(float64)), uint64(offset), got, want)
		}
		checked[edge["kind"].(string)] = true
	}
	if !checked["call"] || !checked["import"] {
		t.Fatalf("fixture must exercise both call kinds: %v", checked)
	}
}

func TestR8SummaryTextIncludesStats(t *testing.T) {
	path := r5GitFixture(t)
	code, out, stderr := runCommandRaw(t, "detect", path, "--summary", "--format", "text")
	stdout := string(out)
	if code != 0 {
		t.Fatalf("detect --summary: rc=%d stderr=%s", code, stderr)
	}
	for _, want := range []string{"stats.boundaries.symbol=", "stats.functions_total=", "stats.output_bytes=", "stats.clipped="} {
		if !strings.Contains(stdout, want) {
			t.Errorf("text summary lacks %q:\n%s", want, stdout)
		}
	}
	lines := strings.Split(stdout, "\n")
	outputBytes := int64(-1)
	for _, line := range lines {
		if value, ok := strings.CutPrefix(line, "stats.output_bytes="); ok {
			parsed, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				t.Fatalf("output_bytes line %q: %v", line, err)
			}
			outputBytes = parsed
		}
	}
	if outputBytes <= 0 {
		t.Fatalf("text summary output_bytes=%d", outputBytes)
	}

	// The text form must sample the primary list, not print every record.
	code, out, stderr = runCommandRaw(t, "sections", path, "--limit", "-1", "--summary", "--format", "text")
	stdout = string(out)
	if code != 0 {
		t.Fatalf("sections --summary: rc=%d stderr=%s", code, stderr)
	}
	records := 0
	for _, line := range strings.Split(stdout, "\n") {
		if line == "" || strings.HasPrefix(line, "stats.") || line == "truncated=sections" {
			continue
		}
		records++
	}
	sampled := runRawSectionCount(t, path)
	if records != sampled {
		t.Fatalf("text summary printed %d records; JSON summary keeps %d", records, sampled)
	}
	if !strings.Contains(stdout, "truncated=sections") || !strings.Contains(stdout, "stats.clipped=true") {
		t.Fatalf("text summary lacks clipping state:\n%s", stdout)
	}
}

func runRawSectionCount(t *testing.T, path string) int {
	t.Helper()
	code, stdout, stderr := runCommandRaw(t, "sections", path, "--limit", "-1", "--summary", "--json")
	if code != 0 {
		t.Fatalf("sections --summary --json: rc=%d stderr=%s", code, stderr)
	}
	var report map[string]any
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("decode sections summary: %v", err)
	}
	if _, ok := report["stats"].(map[string]any); !ok {
		t.Fatalf("summary has no stats object: %v", report)
	}
	return len(report["sections"].([]any))
}

func TestR8JQTopLevelKeys(t *testing.T) {
	path := r5GitFixture(t)
	code, envelope, stderr := runCommandRaw(t, "strings", path, "--limit", "2", "--json")
	if code != 0 {
		t.Fatalf("strings --json: rc=%d stderr=%s", code, stderr)
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(envelope), &root); err != nil {
		t.Fatalf("decode strings envelope: %v", err)
	}
	code, rawKeys, stderr := runCommandRaw(t, "strings", path, "--limit", "2", "--json", "--jq", "keys")
	if code != 0 {
		t.Fatalf("strings --jq keys: rc=%d stderr=%s", code, stderr)
	}
	var keys []string
	if err := json.Unmarshal([]byte(rawKeys), &keys); err != nil {
		t.Fatalf("decode keys %q: %v", rawKeys, err)
	}
	if len(keys) == 1 && keys[0] == "0" {
		t.Fatal("strings --jq keys returned the array index instead of envelope keys")
	}
	want := make([]string, 0, len(root))
	for key := range root {
		want = append(want, key)
	}
	sort.Strings(want)
	if !slices.Equal(keys, want) {
		t.Fatalf("strings keys=%v; envelope keys=%v", keys, want)
	}

	// Every other command already uses the envelope; keep that path covered
	// against its own envelope, because omitempty differs per command.
	code, sectionEnvelope, stderr := runCommandRaw(t, "sections", path, "--limit", "1", "--json")
	if code != 0 {
		t.Fatalf("sections --json: rc=%d stderr=%s", code, stderr)
	}
	var sectionRoot map[string]any
	if err := json.Unmarshal(sectionEnvelope, &sectionRoot); err != nil {
		t.Fatalf("decode sections envelope: %v", err)
	}
	sectionWant := make([]string, 0, len(sectionRoot))
	for key := range sectionRoot {
		sectionWant = append(sectionWant, key)
	}
	sort.Strings(sectionWant)
	code, rawKeys, stderr = runCommandRaw(t, "sections", path, "--limit", "1", "--json", "--jq", "keys")
	if code != 0 {
		t.Fatalf("sections --jq keys: rc=%d stderr=%s", code, stderr)
	}
	var sectionKeys []string
	if err := json.Unmarshal([]byte(rawKeys), &sectionKeys); err != nil || !slices.Equal(sectionKeys, sectionWant) {
		t.Fatalf("sections keys=%v err=%v; envelope keys=%v", sectionKeys, err, sectionWant)
	}

	code, piped, stderr := runCommandRaw(t, "strings", path, "--limit", "2", "--json", "--jq", ". | keys")
	if code != 0 {
		t.Fatalf("strings --jq '. | keys': rc=%d stderr=%s", code, stderr)
	}
	var pipedKeys []string
	if err := json.Unmarshal([]byte(piped), &pipedKeys); err != nil || !slices.Equal(pipedKeys, keys) {
		t.Fatalf(". | keys=%v err=%v; keys=%v", pipedKeys, err, keys)
	}

	// The direct array scope must survive: keys is the only envelope escape.
	code, rawLength, _ := runCommandRaw(t, "strings", path, "--limit", "2", "--json", "--jq", "length")
	if code != 0 || strings.TrimSpace(string(rawLength)) != strconv.Itoa(len(root["strings"].([]any))) {
		t.Fatalf("strings --jq length=%q; want %d", rawLength, len(root["strings"].([]any)))
	}
	code, values, _ := runCommandRaw(t, "strings", path, "--limit", "2", "--json", "--jq-lines", ".[] | .value")
	if code != 0 || strings.Count(strings.TrimSpace(string(values)), "\n") != 1 {
		t.Fatalf("strings --jq-lines .[].value=%q", values)
	}
}
