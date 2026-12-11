package cli

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func sectionByName(t *testing.T, report map[string]any, name string) map[string]any {
	t.Helper()
	for _, raw := range report["sections"].([]any) {
		section := raw.(map[string]any)
		if section["name"] == name {
			return section
		}
	}
	t.Fatalf("section %s not found", name)
	return nil
}

func TestR4JQFullAndLines(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	code, raw, stderr := runCLIRaw(t, "sections", "/bin/ls", "--json", "--jq",
		`.sections | map(select(.executable)) | map({name, size: (.memory_size // 0)}) | sort_by(.name) | length`)
	if code != 0 {
		t.Fatalf("jq rc=%d stderr=%s", code, stderr)
	}
	var count int
	if err := json.Unmarshal(raw, &count); err != nil || count == 0 {
		t.Fatalf("jq result=%s err=%v", raw, err)
	}
	code, raw, stderr = runCLIRaw(t, "sections", "/bin/ls", "--jq", ".sections[].name", "--jq-lines")
	if code != 0 {
		t.Fatalf("jq-lines rc=%d stderr=%s", code, stderr)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) == 0 || strings.HasPrefix(lines[0], `"`) || lines[0] == "" {
		t.Fatalf("jq-lines did not emit raw strings: %q", raw)
	}
	code, raw, stderr = runCLIRaw(t, "constants", "/bin/ls", "--value", "GNU", "--substring", "--limit", "1", "--json", "--jq", `.constants[] | {address,s:_section=0,preview}`)
	if code != 0 || !bytes.Contains(raw, []byte(`"s": 0`)) {
		t.Fatalf("object-default jq rc=%d raw=%s stderr=%s", code, raw, stderr)
	}
	code, _, stderr = runCLIRaw(t, "sections", "/bin/ls", "--json", "--jq", ".sections[")
	if code != ExitUsage || !strings.Contains(stderr, "usage_error") {
		t.Fatalf("bad jq rc=%d stderr=%s", code, stderr)
	}
}

func TestR4SummaryAndOutputStats(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	report, _, _ := runRawMap(t, "sections", "/bin/ls", "--json", "--limit", "-1", "--summary")
	sections := report["sections"].([]any)
	names := make(map[string]bool, len(sections))
	for _, item := range sections {
		names[item.(map[string]any)["name"].(string)] = true
	}
	for _, key := range []string{".text", ".rodata", ".data"} {
		if !names[key] {
			t.Fatalf("summary dropped %s: %v", key, names)
		}
	}
	total := numberField(t, report, "stats.sections")
	if len(sections) >= total {
		t.Fatalf("summary kept %d of %d sections", len(sections), total)
	}
	if omitted := numberField(t, report, "stats.sections_omitted"); omitted != total-len(sections) {
		t.Fatalf("sections_omitted=%d want %d", omitted, total-len(sections))
	}
	if !containsString(stringSliceField(t, report, "truncated"), "sections") {
		t.Fatalf("summary truncated=%v", report["truncated"])
	}
	if got := numberField(t, report, "stats.output_bytes"); got <= 0 {
		t.Fatalf("output_bytes=%d", got)
	}
	if clipped := report["stats"].(map[string]any)["clipped"]; clipped != true {
		t.Fatalf("clipped=%v", clipped)
	}
	plain, _, _ := runRawMap(t, "sections", "/bin/ls", "--json")
	if got := numberField(t, plain, "stats.output_bytes"); got <= 0 {
		t.Fatalf("plain output_bytes=%d", got)
	}
}

func TestR4DetectSummaryLimitAndRelocations(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	report, _, _ := runRawMap(t, "detect", "/bin/ls", "--json", "--limit", "1", "--detail", "summary")
	if len(report["functions"].([]any)) != 0 || len(report["symbols"].([]any)) != 0 {
		t.Fatalf("summary arrays: functions=%d symbols=%d", len(report["functions"].([]any)), len(report["symbols"].([]any)))
	}
	if total := numberField(t, report, "stats.functions_total"); total <= 1 {
		t.Fatalf("functions_total=%d", total)
	}
	// A summary answer drops the relocation table and says so: it is the
	// largest array a large PE carries.
	if relocations := report["relocations"].([]any); len(relocations) != 0 {
		t.Fatalf("summary kept %d relocations", len(relocations))
	}
	if !containsString(stringSliceField(t, report, "truncated"), "relocations") {
		t.Fatalf("truncated=%v", report["truncated"])
	}
}

func TestR4StringsEnumerationRangeAndJQScope(t *testing.T) {
	path := requireFixture(t)
	sections, _, _ := runRawMap(t, "sections", path, "--json")
	rodata := sectionByName(t, sections, ".rodata")
	start := uint64(rodata["vaddr"].(float64))
	size := uint64(rodata["file_size"].(float64))
	addressRange := "0x" + strings.TrimPrefix(strings.ToLower(hexUint(start)), "0x") + "-0x" + strings.TrimPrefix(strings.ToLower(hexUint(start+size)), "0x")

	// objdump -h is the reference for the section range.
	reference, ok := objdumpSections(t, path)[".rodata"]
	if !ok {
		t.Skip("objdump reports no .rodata")
	}
	if reference.Address != start || reference.Size != size || reference.Offset != uint64(rodata["offset"].(float64)) {
		t.Fatalf(".rodata reify=%v objdump=%+v", rodata, reference)
	}

	report, _, _ := runRawMap(t, "strings", path, "--json", "--address-range", addressRange)
	stringsList := report["strings"].([]any)
	if len(stringsList) == 0 {
		t.Fatal("range produced no strings")
	}
	value := ""
	for _, raw := range stringsList {
		item := raw.(map[string]any)
		address := uint64(item["address"].(float64))
		length := uint64(item["length"].(float64))
		if item["section"] != ".rodata" || address < start || address+length > start+size {
			t.Fatalf("string %v is outside .rodata", item)
		}
		if value == "" {
			if candidate, ok := item["value"].(string); ok && printableValue.MatchString(candidate) {
				value = candidate
			}
		}
	}
	if value == "" {
		t.Skip("range has no printable value")
	}

	filtered, _, _ := runRawMap(t, "strings", path, "--filter", "value="+value, "--json")
	matches := filtered["strings"].([]any)
	if len(matches) == 0 {
		t.Fatalf("filter matched no string %q", value)
	}
	for _, raw := range matches {
		if raw.(map[string]any)["value"] != value {
			t.Fatalf("filter returned %v for %q", raw, value)
		}
	}
	code, raw, stderr := runCLIRaw(t, "strings", path, "--filter", "value="+value, "--json", "--jq", `.[] | .value`, "--jq-lines")
	if code != 0 {
		t.Fatalf("strings jq rc=%d stderr=%s", code, stderr)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != len(matches) {
		t.Fatalf("jq emitted %d lines for %d matches", len(lines), len(matches))
	}
	for _, line := range lines {
		if line != value {
			t.Fatalf("jq line %q != %q", line, value)
		}
	}
	code, raw, stderr = runCLIRaw(t, "strings", path, "--filter", "value="+value, "--json", "--jq", ".strings | length")
	if code != 0 || strings.TrimSpace(string(raw)) != strconv.Itoa(len(matches)) {
		t.Fatalf("strings envelope jq rc=%d raw=%q matches=%d stderr=%s", code, raw, len(matches), stderr)
	}
}

func TestR4DisasmRangeAnnotateTSVAndFormat(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	sections, _, _ := runRawMap(t, "sections", "/bin/ls", "--json")
	text := sectionByName(t, sections, ".text")
	start := uint64(text["vaddr"].(float64))
	size := uint64(text["file_size"].(float64))
	end := start + size
	rangeSpec := "0x" + hexUint(start) + "-0x" + hexUint(end+0x100)
	report, _, _ := runRawMap(t, "disasm", "/bin/ls", "--json", "--range", rangeSpec)
	instructions := report["instructions"].([]any)
	if len(instructions) == 0 {
		t.Fatal("range produced no instructions")
	}
	if !containsString(stringSliceField(t, report, "truncated"), "range") {
		t.Fatalf("range truncated=%v", report["truncated"])
	}
	last := uint64(instructions[len(instructions)-1].(map[string]any)["address"].(float64))
	if last >= end {
		t.Fatalf("last instruction 0x%x passed section end 0x%x", last, end)
	}
	annotated, _, _ := runRawMap(t, "disasm", "/bin/ls", "--json", "--range", "0x"+hexUint(start)+"-0x"+hexUint(start+0x400), "--annotate-only", "--annotate", "strings,calls")
	for _, raw := range annotated["instructions"].([]any) {
		item := raw.(map[string]any)
		annotations, _ := item["annotations"].([]any)
		if len(annotations) == 0 && item["call"] == nil && item["string"] == nil {
			t.Fatalf("annotate-only emitted plain instruction: %v", item)
		}
		if item["text"] != "" {
			t.Fatalf("annotate-only kept assembly text: %v", item)
		}
	}
	code, raw, stderr := runCLIRaw(t, "disasm", "/bin/ls", "--range", "0x"+hexUint(start)+"-0x"+hexUint(start+0x20), "--format", "tsv", "--fields", "address,text")
	if code != 0 || !strings.HasPrefix(string(raw), "address\ttext\n") {
		t.Fatalf("tsv rc=%d raw=%q stderr=%s", code, raw, stderr)
	}
	code, raw, stderr = runCLIRaw(t, "disasm", "/bin/ls", "--range", "0x"+hexUint(start)+"-0x"+hexUint(start+0x20), "--format", "table", "--fields", "address,text")
	if code != 0 || !bytes.HasPrefix(raw, []byte("ADDRESS")) {
		t.Fatalf("disasm table rc=%d raw=%q stderr=%s", code, raw, stderr)
	}
	code, raw, stderr = runCLIRaw(t, "sections", "/bin/ls", "--format", "tsv", "--fields", "name,vaddr")
	if code != 0 || !bytes.HasPrefix(raw, []byte("name\tvaddr\n")) {
		t.Fatalf("sections tsv rc=%d raw=%q stderr=%s", code, raw, stderr)
	}
	code, _, stderr = runCLIRaw(t, "sections", "/bin/ls", "--format", "yaml")
	if code != ExitUsage || !strings.Contains(stderr, "unsupported --format") {
		t.Fatalf("sections yaml rc=%d stderr=%s", code, stderr)
	}
}

func TestR4DumpClamp(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	sections, _, _ := runRawMap(t, "sections", "/bin/ls", "--json")
	rodata := sectionByName(t, sections, ".rodata")
	start := uint64(rodata["vaddr"].(float64)) + uint64(rodata["file_size"].(float64)) - 0x8
	report, _, _ := runRawMap(t, "dump", "/bin/ls", "--json", "--addr", "0x"+hexUint(start), "--size", "0x100", "--clamp")
	if !containsString(stringSliceField(t, report, "truncated"), "dump") {
		t.Fatalf("dump truncated=%v", report["truncated"])
	}
	dump := report["dump"].(map[string]any)
	if size := uint64(dump["size"].(float64)); size == 0 || size > 0x8 {
		t.Fatalf("dump size=%d", size)
	}
}

func TestR4FuncFile(t *testing.T) {
	path := requireFixture(t)
	listed, _, _ := runRawMap(t, "functions", path, "--limit", "2", "--json", "--deterministic")
	rows := listed["functions"].([]any)
	if len(rows) != 2 {
		t.Fatalf("fixture recovered %d functions", len(rows))
	}
	first := rows[0].(map[string]any)
	second := rows[1].(map[string]any)
	selected := map[uint64]bool{
		uint64(first["address"].(float64)):  true,
		uint64(second["address"].(float64)): true,
	}
	list := filepath.Join(t.TempDir(), "funcs.txt")
	if err := os.WriteFile(list, []byte(first["name"].(string)+"\n"+second["name"].(string)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, _, _ := runRawMap(t, "disasm", path, "--json", "--func-file", list)
	seen := map[uint64]bool{}
	for _, raw := range report["instructions"].([]any) {
		item := raw.(map[string]any)
		value, ok := item["function"].(float64)
		if !ok {
			t.Fatalf("instruction without function: %+v", item)
		}
		if !selected[uint64(value)] {
			t.Fatalf("instruction from a function outside --func-file: %+v", item)
		}
		seen[uint64(value)] = true
	}
	if len(seen) == 0 {
		t.Fatal("--func-file produced no instructions")
	}
}

func TestR4ExtractBytesOut(t *testing.T) {
	path := requireFixture(t)
	_, address, _ := reifyFunction(t, path)
	outPath := filepath.Join(t.TempDir(), "bytes.bin")
	report, _, _ := runRawMap(t, "extract", path, "--json", "--addr", "0x"+hexUint(address), "--kind", "bytes", "--size", "8", "--out", outPath)
	data, err := os.ReadFile(outPath)
	if err != nil || len(data) != 8 {
		t.Fatalf("out bytes=%d err=%v", len(data), err)
	}
	item := report["extract"].(map[string]any)
	if item["kind"] != "bytes" || uint64(item["size"].(float64)) != 8 {
		t.Fatalf("extract=%v", item)
	}
}

func TestR4TableCSTRTruncationAndAliases(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	sections, _, _ := runRawMap(t, "sections", "/bin/ls", "--json")
	data := sectionByName(t, sections, ".data")
	rodata := sectionByName(t, sections, ".rodata")
	file, err := os.ReadFile("/bin/ls")
	if err != nil {
		t.Fatal(err)
	}
	offset := uint64(data["offset"].(float64))
	vaddr := uint64(data["vaddr"].(float64))
	roStart := uint64(rodata["vaddr"].(float64))
	roEnd := roStart + uint64(rodata["file_size"].(float64))
	var tableAddress uint64
	for index := uint64(0); index+8 <= uint64(data["file_size"].(float64)); index += 8 {
		value := binary.LittleEndian.Uint64(file[offset+index:])
		if value >= roStart && value < roEnd {
			tableAddress = vaddr + index
			break
		}
	}
	if tableAddress == 0 {
		t.Fatal("no pointer to .rodata in .data")
	}
	report, _, _ := runRawMap(t, "table", "/bin/ls", "--json", "--at", "0x"+hexUint(tableAddress), "--stride", "8", "--count", "2", "--field", "value:ptr:cstr@0")
	rows := report["table"].(map[string]any)["rows"].([]any)
	if len(rows) == 0 || rows[0].(map[string]any)["value"] == nil {
		t.Fatalf("ptr:cstr rows=%v", rows)
	}
	got, _, _ := runRawMap(t, "table", "/bin/ls", "--json", "--at", "0x"+hexUint(tableAddress), "--stride", "8", "--count", "2", "--deref-string")
	if len(got["table"].(map[string]any)["rows"].([]any)) == 0 {
		t.Fatal("deref-string produced no rows")
	}
	gotSection := sectionByName(t, sections, ".got")
	gotAddress := uint64(gotSection["vaddr"].(float64))
	clamped, _, _ := runRawMap(t, "table", "/bin/ls", "--json", "--at", "0x"+hexUint(gotAddress), "--stride", "8", "--count", "100000", "--field", "value:u64@0")
	table := clamped["table"].(map[string]any)
	if table["truncated"] != true {
		t.Fatalf("table truncated=%v", table["truncated"])
	}
	if int(table["count"].(float64)) >= int(table["requested_count"].(float64)) {
		t.Fatalf("table count=%v requested=%v", table["count"], table["requested_count"])
	}
	if !containsString(stringSliceField(t, clamped, "truncated"), "table_rows") {
		t.Fatalf("table report truncated=%v", clamped["truncated"])
	}
}

func TestR4XrefContainerValuesAndFromStrings(t *testing.T) {
	path := requireFixture(t)
	referenced, _, _ := runRawMap(t, "strings", path, "--min-len", "8", "--limit", "20", "--with-refs", "--json", "--deterministic")
	value := ""
	for _, raw := range referenced["strings"].([]any) {
		item := raw.(map[string]any)
		usedBy, _ := item["used_by"].([]any)
		candidate, _ := item["value"].(string)
		if len(usedBy) > 0 && printableValue.MatchString(candidate) {
			value = candidate
			break
		}
	}
	if value == "" {
		t.Skip("fixture has no referenced string")
	}
	report, _, _ := runRawMap(t, "xref", path, "--json", "--from-strings", value, "--with-values", "--max-refs", "10")
	xrefs := report["xrefs"].([]any)
	if len(xrefs) == 0 {
		t.Skipf("no xref for %q", value)
	}
	low, high := mappedRange(t, path)
	resolved := 0
	for _, raw := range xrefs {
		item := raw.(map[string]any)
		container, ok := item["container"].(map[string]any)
		if !ok || container["kind"] == "" || container["address"] == nil {
			t.Fatalf("container=%v", item["container"])
		}
		for _, field := range []string{"from", "to"} {
			at := uint64(item[field].(float64))
			if at < low || at >= high {
				t.Fatalf("%s 0x%x is outside the mapped range [0x%x, 0x%x)", field, at, low, high)
			}
		}
		// The same address may be loaded as a string pointer or as an integer.
		switch item["target_kind"] {
		case "string":
			if item["target_value"] != value {
				t.Fatalf("value=%v want %q", item["target_value"], value)
			}
			resolved++
		case "uint64":
			resolved++
		}
	}
	if resolved == 0 {
		t.Fatalf("--from-strings resolved no reference for %q", value)
	}
	from := uint64(xrefs[0].(map[string]any)["from"].(float64))
	code, _, stderr := runCLIRaw(t, "xref", path, "--addr", "0x"+hexUint(from), "--max-refs", "2", "--json")
	if code != 0 || strings.Contains(stderr, "[xref]") {
		t.Fatalf("xref progress rc=%d stderr=%s", code, stderr)
	}
}

func TestR4ImportsDynamicTruncationAndDebuglink(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	imports, _, _ := runRawMap(t, "imports", "/bin/ls", "--json", "--with-plt", "--limit", "5")
	if len(imports["imports"].([]any)) != 5 || numberField(t, imports, "stats.imports_total") <= 5 {
		t.Fatalf("imports=%d total=%d", len(imports["imports"].([]any)), numberField(t, imports, "stats.imports_total"))
	}
	if !containsString(stringSliceField(t, imports, "truncated"), "imports") {
		t.Fatalf("imports truncated=%v", imports["truncated"])
	}
	seen := map[string]bool{}
	for _, raw := range imports["imports"].([]any) {
		name := raw.(map[string]any)["name"].(string)
		if seen[name] {
			t.Fatalf("duplicate import %s", name)
		}
		seen[name] = true
	}
	dynamic, _, _ := runRawMap(t, "dynamic", "/bin/ls", "--json", "--limit", "3")
	if len(dynamic["dynamic"].(map[string]any)["symbols"].([]any)) != 3 ||
		!containsString(stringSliceField(t, dynamic, "truncated"), "dynamic_symbols") {
		t.Fatalf("dynamic truncated=%v", dynamic["truncated"])
	}
	debuglink, _, _ := runRawMap(t, "debuglink", "/bin/ls", "--json", "--verify")
	info := debuglink["debuglink"].(map[string]any)
	if info["name"] == "" {
		t.Fatalf("debuglink=%v", info)
	}
	if info["found"] == true && info["crc32_match"] != true {
		t.Fatalf("debuglink crc mismatch: %v", info)
	}
}

func TestR4CallsNonFunctionAddress(t *testing.T) {
	path := requireFixture(t)
	sections, _, _ := runRawMap(t, "sections", path, "--json")
	bss := sectionByName(t, sections, ".bss")
	if bss == nil {
		t.Skip("fixture has no .bss")
	}
	address := uint64(bss["vaddr"].(float64))
	code, _, stderr := runCLIRaw(t, "calls", path, "--json", "--addr", "0x"+hexUint(address))
	if code != ExitUsage || !strings.Contains(stderr, "not inside a recovered function") {
		t.Fatalf("bss address rc=%d stderr=%s", code, stderr)
	}
}

func hexUint(value uint64) string {
	const digits = "0123456789abcdef"
	if value == 0 {
		return "0"
	}
	var out [16]byte
	index := len(out)
	for value > 0 {
		index--
		out[index] = digits[value&0xf]
		value >>= 4
	}
	return string(out[index:])
}

// TestR4XrefFromStringsNoMatchIsEmpty pins the empty-resolution contract: a
// pattern that matches no mapped string must return no xrefs, not a scan with
// an empty target list that invents targets.
func TestR4XrefFromStringsNoMatchIsEmpty(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/ls")
	}
	report, _, _ := runRawMap(t, "xref", "/bin/ls", "--json", "--from-strings", "no-such-string-zzz-9182")
	xrefs, ok := report["xrefs"].([]any)
	if !ok || len(xrefs) != 0 {
		t.Fatalf("xrefs=%v", report["xrefs"])
	}
	coverage, ok := report["coverage"].(map[string]any)
	if !ok {
		t.Fatalf("coverage=%v", report["coverage"])
	}
	if coverage["resolved_strings"] != float64(0) {
		t.Fatalf("resolved_strings=%v", coverage["resolved_strings"])
	}
	if coverage["matched_targets"] != float64(0) {
		t.Fatalf("matched_targets=%v", coverage["matched_targets"])
	}
	if coverage["complete"] != true {
		t.Fatalf("complete=%v note=%v", coverage["complete"], coverage["note"])
	}
}
