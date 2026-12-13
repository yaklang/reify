package native

import (
	"context"
	"debug/dwarf"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yaklang/yaklang/common/yak/reify"
	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/core/asm2lowir"
	"github.com/yaklang/yaklang/common/yak/reify/core/symbol"

	"github.com/yaklang/reify/schema"
)

// applyDebugFile merges symbols from an external debuginfo file into the
// artifact. The artifact's image index is rebuilt so boundary discovery and
// xref naming see the external names on the same pass.
func applyDebugFile(artifact *core.Artifact, o Options) {
	if artifact == nil || artifact.Image == nil {
		return
	}
	path := strings.TrimSpace(o.DebugFile)
	if path == "" && strings.EqualFold(strings.TrimSpace(o.Debuglink), "auto") {
		path = "auto"
	}
	if path == "" {
		return
	}
	if path == "auto" {
		path = discoverDebugFile(artifact)
	}
	if path == "" {
		return
	}
	file, err := elf.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	extra, err := file.Symbols()
	if err != nil {
		return
	}
	all := append([]symbol.Symbol(nil), artifact.Image.Symbols...)
	seen := make(map[string]bool, len(all))
	for _, item := range all {
		seen[fmt.Sprintf("%s@0x%x", item.Name, item.Address)] = true
	}
	for _, item := range extra {
		if item.Name == "" || item.Section == elf.SHN_UNDEF {
			continue
		}
		key := fmt.Sprintf("%s@0x%x", item.Name, item.Value)
		if seen[key] {
			continue
		}
		seen[key] = true
		kind := symbol.SymbolUnknown
		switch elf.ST_TYPE(item.Info) {
		case elf.STT_FUNC:
			kind = symbol.SymbolFunction
		case elf.STT_OBJECT:
			kind = symbol.SymbolObject
		}
		all = append(all, symbol.Symbol{
			Name: item.Name, Address: item.Value, Size: item.Size, Kind: kind,
			Source: symbol.SourceDebuglink,
		})
	}
	artifact.Image.SetSymbols(all)
}

func externalFunctionAddress(ctx context.Context, path string, o Options) (uint64, uint64, bool) {
	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return 0, 0, false
	}
	defer artifact.Close()
	applyDebugFile(artifact, o)
	for _, item := range artifact.Image.Symbols {
		if item.Name == o.Function && item.Kind == symbol.SymbolFunction && !item.Imported {
			return item.Address, item.Size, true
		}
	}
	boundaries, _, discoverErr := asm2lowir.Discover(artifact, asm2lowir.WithAll())
	if discoverErr == nil {
		for _, boundary := range boundaries {
			if boundary.Name == o.Function {
				return boundary.Address, boundary.Size, true
			}
		}
	}
	return 0, 0, false
}

func fillBuildFacts(report *schema.Report, artifact *core.Artifact) {
	if report == nil || artifact == nil || artifact.Format != core.FormatELF || artifact.Origin.Name == "" {
		return
	}
	file, err := elf.Open(artifact.Origin.Name)
	if err != nil {
		return
	}
	defer file.Close()
	report.BuildID = readBuildIDFromELF(file)
	if name, crc := readDebuglinkFromELF(file); name != "" {
		report.Debuglink = &schema.DebuglinkInfo{Name: name, CRC32: crc}
	}
	if section := file.Section(".comment"); section != nil {
		if data, readErr := section.Data(); readErr == nil {
			report.Comment = strings.TrimRight(string(data), "\x00\n")
		}
	}
}

func readDebuglink(path string) (string, uint32) {
	file, err := elf.Open(path)
	if err != nil {
		return "", 0
	}
	defer file.Close()
	return readDebuglinkFromELF(file)
}

func readDebuglinkFromELF(file *elf.File) (string, uint32) {
	section := file.Section(".gnu_debuglink")
	if section == nil {
		return "", 0
	}
	data, err := section.Data()
	if err != nil {
		return "", 0
	}
	end := 0
	for end < len(data) && data[end] != 0 {
		end++
	}
	if end == 0 {
		return "", 0
	}
	offset := (end + 4) &^ 3
	if offset+4 > len(data) {
		return string(data[:end]), 0
	}
	return string(data[:end]), binary.LittleEndian.Uint32(data[offset:])
}

func discoverDebugFile(artifact *core.Artifact) string {
	path := artifact.Origin.Name
	if path == "" || artifact.Format != core.FormatELF {
		return ""
	}
	file, err := elf.Open(path)
	if err != nil {
		return ""
	}
	buildID := readBuildIDFromELF(file)
	debugName, _ := readDebuglinkFromELF(file)
	_ = file.Close()
	if buildID != "" {
		prefix := buildID[:2]
		rest := buildID[2:]
		home, _ := os.UserHomeDir()
		candidates := []string{
			filepath.Join("/usr/lib/debug/.build-id", prefix, rest+".debug"),
			filepath.Join(home, ".cache/debuginfod_client", buildID, "debuginfo"),
		}
		for _, candidate := range candidates {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Size() > 0 {
				return candidate
			}
		}
	}
	if debugName != "" {
		dir := filepath.Dir(path)
		for _, candidate := range []string{
			filepath.Join(dir, debugName),
			filepath.Join(dir, ".debug", debugName),
			filepath.Join("/usr/lib/debug", dir, debugName),
		} {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

func readBuildID(path string) string {
	file, err := elf.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	return readBuildIDFromELF(file)
}

func readBuildIDFromELF(file *elf.File) string {
	section := file.Section(".note.gnu.build-id")
	if section == nil {
		return ""
	}
	data, err := section.Data()
	if err != nil {
		return ""
	}
	for offset := 0; offset+12 <= len(data); {
		namesz := int(binary.LittleEndian.Uint32(data[offset:]))
		descsz := int(binary.LittleEndian.Uint32(data[offset+4:]))
		typ := binary.LittleEndian.Uint32(data[offset+8:])
		offset += 12
		if namesz < 0 || descsz < 0 || offset+namesz+descsz > len(data) {
			return ""
		}
		name := strings.TrimRight(string(data[offset:offset+namesz]), "\x00")
		offset += namesz
		desc := data[offset : offset+descsz]
		offset += descsz
		offset = (offset + 3) &^ 3
		if name == "GNU" && typ == 3 && len(desc) > 0 {
			return hex.EncodeToString(desc)
		}
	}
	return ""
}

func readDebuglinkName(path string) string {
	file, err := elf.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	section := file.Section(".gnu_debuglink")
	if section == nil {
		return ""
	}
	data, err := section.Data()
	if err != nil {
		return ""
	}
	end := 0
	for end < len(data) && data[end] != 0 {
		end++
	}
	return string(data[:end])
}

// externalLine maps one PC through an external debug file. It is used when
// the main image is stripped and the line table lives in a separate debuginfo
// file. The caller supplies a path discovered from Build ID or debuglink.
func externalLine(path string, address uint64) (string, int, string, bool) {
	file, err := elf.Open(path)
	if err != nil {
		return "", 0, "", false
	}
	defer file.Close()
	data, err := file.DWARF()
	if err != nil {
		return "", 0, "", false
	}
	reader := data.Reader()
	cu, err := reader.SeekPC(address)
	if err != nil || cu == nil {
		return "", 0, "", false
	}
	function := ""
	for {
		entry, nextErr := reader.Next()
		if nextErr != nil || entry == nil {
			break
		}
		if entry.Tag != dwarf.TagSubprogram {
			continue
		}
		matched := false
		if ranges, rangeErr := data.Ranges(entry); rangeErr == nil {
			for _, item := range ranges {
				if address >= item[0] && address < item[1] {
					matched = true
					break
				}
			}
		}
		if !matched {
			low, okLow := entry.Val(dwarf.AttrLowpc).(uint64)
			high, okHigh := entry.Val(dwarf.AttrHighpc).(uint64)
			matched = okLow && okHigh && address >= low && address < high
		}
		if matched {
			if name, ok := entry.Val(dwarf.AttrName).(string); ok {
				function = name
			}
			if function == "" {
				if origin, ok := entry.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset); ok {
					_ = origin
				}
			}
		}
	}
	lineReader, err := data.LineReader(cu)
	if err != nil || lineReader == nil {
		return "", 0, function, false
	}
	var entry dwarf.LineEntry
	if err := lineReader.SeekPC(address, &entry); err != nil {
		return "", 0, function, false
	}
	name := ""
	if entry.File != nil {
		name = entry.File.Name
	}
	if function == "" {
		if symbols, symbolErr := file.Symbols(); symbolErr == nil {
			for _, item := range symbols {
				if item.Value <= address && item.Size > 0 && address < item.Value+item.Size {
					function = item.Name
					break
				}
			}
		}
	}
	return name, entry.Line, function, name != ""
}
