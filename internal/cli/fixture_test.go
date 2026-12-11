package cli

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// requireFixture returns the ELF the CLI tests dogfood. Tests read addresses
// from the tool's own output instead of pinning one distribution's build.
// REIFY_TEST_BINARY swaps the fixture for another ELF.
func requireFixture(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("ELF fixture")
	}
	path := os.Getenv("REIFY_TEST_BINARY")
	if path == "" {
		path = "/bin/ls"
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("missing %s", path)
	}
	return path
}

// reifyFunction returns the first recovered function of path. The address is
// the tool's answer, not a constant, so the same test runs on any ELF.
func reifyFunction(t *testing.T, path string) (name string, address, size uint64) {
	t.Helper()
	addresses := reifyFunctionAddresses(t, path, 1)
	return addresses[0].name, addresses[0].address, addresses[0].size
}

type reifyFunctionRow struct {
	name    string
	address uint64
	size    uint64
}

// reifyFunctionAddresses returns the first n recovered functions, ordered by
// address.
func reifyFunctionAddresses(t *testing.T, path string, n int) []reifyFunctionRow {
	t.Helper()
	report, _, _ := runRawMap(t, "functions", path, "--limit", strconv.Itoa(n), "--json", "--deterministic")
	rows, ok := report["functions"].([]any)
	if !ok || len(rows) < n {
		t.Fatalf("%s recovered %d functions, want %d", path, len(rows), n)
	}
	result := make([]reifyFunctionRow, 0, n)
	for _, raw := range rows {
		row := raw.(map[string]any)
		result = append(result, reifyFunctionRow{
			name:    row["name"].(string),
			address: uint64(row["address"].(float64)),
			size:    uint64(row["size"].(float64)),
		})
	}
	return result
}

var objdumpLine = regexp.MustCompile(`^\s*([0-9a-f]+):\s`)

// objdumpInstructions returns the instruction addresses objdump reports in
// [start, stop). It is the independent disassembler reference.
func objdumpInstructions(t *testing.T, path string, start, stop uint64) map[uint64]bool {
	t.Helper()
	objdump, err := exec.LookPath("objdump")
	if err != nil {
		t.Skip("objdump is required for this test")
	}
	output, err := exec.Command(objdump, "-d",
		fmt.Sprintf("--start-address=0x%x", start),
		fmt.Sprintf("--stop-address=0x%x", stop), path).Output()
	if err != nil {
		t.Skipf("objdump %s: %v", path, err)
	}
	addresses := map[uint64]bool{}
	for _, line := range strings.Split(string(output), "\n") {
		match := objdumpLine.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		if address, err := strconv.ParseUint(match[1], 16, 64); err == nil {
			addresses[address] = true
		}
	}
	return addresses
}

type objdumpSection struct {
	Address uint64
	Size    uint64
	Offset  uint64
}

// objdumpSections returns the section table objdump reports.
func objdumpSections(t *testing.T, path string) map[string]objdumpSection {
	t.Helper()
	objdump, err := exec.LookPath("objdump")
	if err != nil {
		t.Skip("objdump is required for this test")
	}
	output, err := exec.Command(objdump, "-h", path).Output()
	if err != nil {
		t.Skipf("objdump -h %s: %v", path, err)
	}
	sections := map[string]objdumpSection{}
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		if _, err := strconv.Atoi(fields[0]); err != nil {
			continue
		}
		size, sizeErr := strconv.ParseUint(fields[2], 16, 64)
		address, addressErr := strconv.ParseUint(fields[3], 16, 64)
		offset, offsetErr := strconv.ParseUint(fields[5], 16, 64)
		if sizeErr != nil || addressErr != nil || offsetErr != nil {
			continue
		}
		sections[fields[1]] = objdumpSection{Address: address, Size: size, Offset: offset}
	}
	return sections
}

// readelfSymbols returns the symbol names readelf reports.
func readelfSymbols(t *testing.T, path string) map[string]bool {
	t.Helper()
	readelf, err := exec.LookPath("readelf")
	if err != nil {
		t.Skip("readelf is required for this test")
	}
	output, err := exec.Command(readelf, "-sW", path).Output()
	if err != nil {
		t.Skipf("readelf -sW %s: %v", path, err)
	}
	names := map[string]bool{}
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 8 || fields[0] == "Num:" || fields[0] == "Symbol" {
			continue
		}
		name := fields[7]
		names[name] = true
		if base, _, ok := strings.Cut(name, "@"); ok {
			names[base] = true
		}
	}
	return names
}

// mappedRange returns the lowest and highest mapped addresses of the image.
func mappedRange(t *testing.T, path string) (uint64, uint64) {
	t.Helper()
	report, _, _ := runRawMap(t, "sections", path, "--json")
	rows, _ := report["sections"].([]any)
	low, high := ^uint64(0), uint64(0)
	for _, raw := range rows {
		row := raw.(map[string]any)
		address := uint64(row["address"].(float64))
		size := uint64(row["memory_size"].(float64))
		if address == 0 || size == 0 {
			continue
		}
		if address < low {
			low = address
		}
		if address+size > high {
			high = address + size
		}
	}
	if low > high {
		t.Fatal("section table has no mapped range")
	}
	return low, high
}

// printableValue keeps a fixture string usable as a single CLI argument.
var printableValue = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_./-]{7,}$`)
