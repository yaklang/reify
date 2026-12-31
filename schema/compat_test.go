package schema

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	yakschema "github.com/yaklang/yaklang/common/yak/binary/schema"
)

func compatJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(data)
}

func compatMap(t *testing.T, raw string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return object
}

func TestCompatTypeAliases(t *testing.T) {
	local := New("detect")
	var shared *yakschema.Report = local
	if shared != local {
		t.Fatal("local Report did not assign to shared Report")
	}
	sharedCreated := yakschema.New("detect")
	var localFromShared *Report = sharedCreated
	if localFromShared != sharedCreated {
		t.Fatal("shared Report did not assign to local Report")
	}
}

func TestCompatConstants(t *testing.T) {
	if Version != yakschema.Version {
		t.Fatalf("Version = %q, want %q", Version, yakschema.Version)
	}
	stringConstants := []struct {
		name string
		got  string
		want string
	}{
		{"BackendYaklangReify", BackendYaklangReify, yakschema.BackendYaklangReify},
		{"BackendJavaJive", BackendJavaJive, yakschema.BackendJavaJive},
		{"BackendDotNet", BackendDotNet, yakschema.BackendDotNet},
		{"KindNative", KindNative, yakschema.KindNative},
		{"KindJava", KindJava, yakschema.KindJava},
		{"KindDotNet", KindDotNet, yakschema.KindDotNet},
		{"KindArchive", KindArchive, yakschema.KindArchive},
		{"KindDirectory", KindDirectory, yakschema.KindDirectory},
		{"KindUnknown", KindUnknown, yakschema.KindUnknown},
		{"CodeUsage", CodeUsage, yakschema.CodeUsage},
		{"CodeInputNotFound", CodeInputNotFound, yakschema.CodeInputNotFound},
		{"CodeUnsupportedInput", CodeUnsupportedInput, yakschema.CodeUnsupportedInput},
		{"CodeBackendFailed", CodeBackendFailed, yakschema.CodeBackendFailed},
		{"CodeTimeout", CodeTimeout, yakschema.CodeTimeout},
		{"CodeClassNotFound", CodeClassNotFound, yakschema.CodeClassNotFound},
		{"CodeInternal", CodeInternal, yakschema.CodeInternal},
		{"CodeAddrUnmapped", CodeAddrUnmapped, yakschema.CodeAddrUnmapped},
		{"CodeAddrOutOfRange", CodeAddrOutOfRange, yakschema.CodeAddrOutOfRange},
		{"CodeSourceMapUnavailable", CodeSourceMapUnavailable, yakschema.CodeSourceMapUnavailable},
	}
	for _, item := range stringConstants {
		if item.got != item.want {
			t.Fatalf("%s = %q, want %q", item.name, item.got, item.want)
		}
	}
}

func TestCompatWrapperBehavior(t *testing.T) {
	localReport := New("detect")
	sharedReport := yakschema.New("detect")
	if got, want := compatJSON(t, localReport), compatJSON(t, sharedReport); got != want {
		t.Fatalf("New mismatch:\nlocal  %s\nshared %s", got, want)
	}

	localValue, localErr := OutputValue(localReport)
	sharedValue, sharedErr := yakschema.OutputValue(sharedReport)
	if localErr != nil || sharedErr != nil {
		t.Fatalf("OutputValue errors: local=%v shared=%v", localErr, sharedErr)
	}
	if got, want := compatJSON(t, localValue), compatJSON(t, sharedValue); got != want {
		t.Fatalf("OutputValue mismatch:\nlocal  %s\nshared %s", got, want)
	}

	hexRaw := `{"ok":true,"address":16,"sections":[{"vaddr":4096,"offset":512}],"stats":{"total":16}}`
	localHex := compatMap(t, hexRaw)
	sharedHex := compatMap(t, hexRaw)
	HexAddresses(localHex)
	yakschema.HexAddresses(sharedHex)
	if got, want := compatJSON(t, localHex), compatJSON(t, sharedHex); got != want {
		t.Fatalf("HexAddresses mismatch:\nlocal  %s\nshared %s", got, want)
	}
	if localHex["address"] != "0x10" {
		t.Fatalf("HexAddresses address = %v, want 0x10", localHex["address"])
	}

	summarizeRaw := `{"ok":true,"sections":[{"name":"s0"},{"name":"s1"},{"name":"s2"},{"name":"s3"},{"name":"s4"},{"name":".text"},{"name":".rodata"},{"name":".data"},{"name":".bun"},{"name":"s9"}],"symbols":[1,2,3,4,5,6,7,8],"stats":{"total":10}}`
	localSummary := compatMap(t, summarizeRaw)
	sharedSummary := compatMap(t, summarizeRaw)
	Summarize(localSummary)
	yakschema.Summarize(sharedSummary)
	sortTruncated := func(object map[string]any) {
		values, _ := object["truncated"].([]any)
		sort.Slice(values, func(i, j int) bool {
			return fmt.Sprint(values[i]) < fmt.Sprint(values[j])
		})
	}
	sortTruncated(localSummary)
	sortTruncated(sharedSummary)
	if got, want := compatJSON(t, localSummary), compatJSON(t, sharedSummary); got != want {
		t.Fatalf("Summarize mismatch:\nlocal  %s\nshared %s", got, want)
	}
	stats, _ := localSummary["stats"].(map[string]any)
	if stats == nil || stats["sections_omitted"] == nil {
		t.Fatalf("Summarize did not record sections_omitted: %+v", localSummary)
	}

	pageRaw := `{"ok":true,"instructions":[{"address":1},{"address":2},{"address":3},{"address":4},{"address":5}],"stats":{"returned":5,"total":5,"limit":-1}}`
	localPage := compatMap(t, pageRaw)
	sharedPage := compatMap(t, pageRaw)
	PageInstructions(localPage, 2, 1)
	yakschema.PageInstructions(sharedPage, 2, 1)
	if got, want := compatJSON(t, localPage), compatJSON(t, sharedPage); got != want {
		t.Fatalf("PageInstructions mismatch:\nlocal  %s\nshared %s", got, want)
	}
	if rows, _ := localPage["instructions"].([]any); len(rows) != 2 {
		t.Fatalf("PageInstructions returned %d rows, want 2", len(rows))
	}

	measureRaw := `{"ok":true,"stats":{"returned":1,"total":3}}`
	localMeasure := compatMap(t, measureRaw)
	sharedMeasure := compatMap(t, measureRaw)
	MeasureOutput(localMeasure, localReport, false)
	yakschema.MeasureOutput(sharedMeasure, sharedReport, false)
	if got, want := compatJSON(t, localMeasure), compatJSON(t, sharedMeasure); got != want {
		t.Fatalf("MeasureOutput mismatch:\nlocal  %s\nshared %s", got, want)
	}
	measureStats, _ := localMeasure["stats"].(map[string]any)
	if measureStats == nil || measureStats["clipped"] != true || measureStats["output_bytes"] == nil {
		t.Fatalf("MeasureOutput stats = %+v", measureStats)
	}

	path := filepath.Join(t.TempDir(), "sample.bin")
	data := make([]byte, 4096)
	for index := range data {
		data[index] = byte(index)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write sample: %v", err)
	}
	for _, full := range []bool{false, true} {
		localInput, localErr := DescribeInputWith(path, DescribeOptions{FullSHA256: full})
		sharedInput, sharedErr := yakschema.DescribeInputWith(path, yakschema.DescribeOptions{FullSHA256: full})
		if localErr != nil || sharedErr != nil {
			t.Fatalf("DescribeInputWith full=%v errors: local=%v shared=%v", full, localErr, sharedErr)
		}
		if got, want := compatJSON(t, localInput), compatJSON(t, sharedInput); got != want {
			t.Fatalf("DescribeInputWith full=%v mismatch:\nlocal  %s\nshared %s", full, got, want)
		}
	}
	localInput, localErr := DescribeInput(path)
	sharedInput, sharedErr := yakschema.DescribeInput(path)
	if localErr != nil || sharedErr != nil {
		t.Fatalf("DescribeInput errors: local=%v shared=%v", localErr, sharedErr)
	}
	if got, want := compatJSON(t, localInput), compatJSON(t, sharedInput); got != want {
		t.Fatalf("DescribeInput mismatch:\nlocal  %s\nshared %s", got, want)
	}
	missing := filepath.Join(t.TempDir(), "missing.bin")
	_, localErr = DescribeInput(missing)
	_, sharedErr = yakschema.DescribeInput(missing)
	if (localErr == nil) != (sharedErr == nil) {
		t.Fatalf("DescribeInput missing error mismatch: local=%v shared=%v", localErr, sharedErr)
	}
}
