package native

import (
	"context"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"github.com/yaklang/yaklang/common/yak/reify"
	"github.com/yaklang/yaklang/common/yak/reify/core"

	"github.com/yaklang/reify/schema"
)

// Table decodes a fixed-stride array into named fields. Relocations are
// applied when requested; .relr.dyn entries are already in Image.Relocations.
func Table(ctx context.Context, path string, o Options) (*schema.Report, error) {
	report := schema.New("table")
	report.Backend = schema.BackendYaklangReify
	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	applyDebugFile(artifact, o)
	fillArtifactMeta(report, artifact)
	fieldSpecs := o.TableFields
	if len(fieldSpecs) == 0 && o.TableDerefString {
		fieldSpecs = []string{"value:ptr:cstr@0"}
	}
	if o.TableStride == 0 || o.TableCount <= 0 || len(fieldSpecs) == 0 {
		report.Fail(schema.CodeUsage, "table requires --stride, --count and at least one --field (or --deref-string)")
		return report, nil
	}
	if artifact == nil || artifact.Image == nil || artifact.Reader == nil {
		report.Fail(schema.CodeAddrUnmapped, "table needs a section-backed image")
		return report, nil
	}
	section, ok := artifact.Image.SectionAt(o.TableAddress)
	if !ok {
		report.Fail(schema.CodeAddrUnmapped, fmt.Sprintf("address 0x%x is not in any section", o.TableAddress))
		return report, nil
	}
	startOffset := section.FileOffset + (o.TableAddress - section.VirtualAddress)
	available := uint64(0)
	if section.FileSize > o.TableAddress-section.VirtualAddress {
		available = section.FileSize - (o.TableAddress - section.VirtualAddress)
	}
	requestedCount := o.TableCount
	requestedBytes := o.TableStride * uint64(requestedCount)
	effectiveBytes := requestedBytes
	if effectiveBytes > available {
		effectiveBytes = available
	}
	effectiveCount := int(effectiveBytes / o.TableStride)
	if effectiveCount < 1 {
		report.Fail(schema.CodeAddrUnmapped, fmt.Sprintf("address 0x%x has %d usable bytes, fewer than one %d-byte row", o.TableAddress, available, o.TableStride))
		return report, nil
	}
	data, err := artifact.Reader.Bytes(startOffset, uint64(effectiveCount)*o.TableStride)
	if err != nil {
		return report, mapBackendError(err)
	}
	relocs := map[uint64]uint64{}
	for _, relocation := range artifact.Image.Relocations {
		relocs[relocation.Address] = relocation.Value
	}
	ptrSize := uint64(8)
	if artifact.Target.Bits == 32 {
		ptrSize = 4
	}
	fields := make([]schema.TableField, 0, len(fieldSpecs))
	for _, spec := range fieldSpecs {
		field, parseErr := parseTableFieldWithPtrSize(spec, ptrSize)
		if parseErr != nil {
			report.Fail(schema.CodeUsage, parseErr.Error())
			return report, nil
		}
		fields = append(fields, field)
	}
	result := &schema.TableResult{
		Address: o.TableAddress, Stride: o.TableStride, Count: 0,
		RequestedCount: requestedCount, AvailableBytes: available, Fields: fields,
		Truncated: effectiveCount < requestedCount,
	}
	if result.Truncated {
		report.MarkTruncated("table_rows")
	}
	for row := 0; row < effectiveCount; row++ {
		base := row * int(o.TableStride)
		result.RowsScanned++
		if !o.TableAllowZeroRows && allZeroBytes(data[base:base+int(o.TableStride)]) {
			result.Terminated = true
			result.Terminator = &schema.TableTerminator{Row: row, Address: o.TableAddress + uint64(base)}
			break
		}
		values := map[string]any{}
		for _, field := range fields {
			offset := base + int(field.Offset)
			if offset < 0 || offset+int(field.Size) > len(data) {
				values[field.Name] = nil
				continue
			}
			raw := data[offset : offset+int(field.Size)]
			address := o.TableAddress + uint64(offset)
			switch field.Type {
			case "string", "cstr", "ptr:cstr":
				pointer := readTableUint(raw, artifact.Target.ByteOrder)
				if resolved, ok := relocs[address]; ok {
					pointer = resolved
					result.Resolved++
				}
				if value, ok := artifact.StringAt(pointer, 512); ok {
					values[field.Name] = value
				} else {
					values[field.Name] = nil
				}
			case "ptr":
				value := readTableUint(raw, artifact.Target.ByteOrder)
				relocated := false
				if resolved, ok := relocs[address]; ok && o.TableResolveRelocations {
					value = resolved
					relocated = true
					result.Resolved++
				}
				if o.TableDerefString || relocated {
					if text, ok := artifact.StringAt(value, 512); ok {
						values[field.Name] = text
						continue
					}
				}
				values[field.Name] = value
			default:
				values[field.Name] = tableNumber(field.Type, raw, artifact.Target.ByteOrder)
			}
		}
		result.Rows = append(result.Rows, values)
	}
	result.Count = len(result.Rows)
	report.Table = result
	return report, nil
}

func allZeroBytes(data []byte) bool {
	for _, value := range data {
		if value != 0 {
			return false
		}
	}
	return true
}

func parseTableField(spec string) (schema.TableField, error) {
	return parseTableFieldWithPtrSize(spec, 8)
}

func parseTableFieldWithPtrSize(spec string, ptrSize uint64) (schema.TableField, error) {
	if ptrSize != 4 && ptrSize != 8 {
		ptrSize = 8
	}
	at := strings.LastIndex(spec, "@")
	if at < 0 {
		return schema.TableField{}, fmt.Errorf("field %q must be NAME:TYPE@OFFSET", spec)
	}
	left := strings.SplitN(spec[:at], ":", 2)
	if len(left) != 2 || strings.TrimSpace(left[0]) == "" {
		return schema.TableField{}, fmt.Errorf("field %q must be NAME:TYPE@OFFSET", spec)
	}
	offset, err := strconv.ParseUint(strings.TrimSpace(spec[at+1:]), 0, 64)
	if err != nil {
		return schema.TableField{}, fmt.Errorf("field %q offset: %w", spec, err)
	}
	kind := strings.ToLower(strings.TrimSpace(left[1]))
	size := map[string]uint64{
		"u8": 1, "i8": 1, "u16": 2, "i16": 2, "u32": 4, "i32": 4, "u64": 8, "i64": 8,
		"ptr": ptrSize, "ptr:cstr": ptrSize, "cstr": ptrSize, "string": ptrSize,
	}[kind]
	if size == 0 {
		return schema.TableField{}, fmt.Errorf("field %q has unknown type %q", spec, kind)
	}
	return schema.TableField{Name: strings.TrimSpace(left[0]), Type: kind, Offset: offset, Size: size}, nil
}

func readTableUint(raw []byte, order core.ByteOrder) uint64 {
	var enc binary.ByteOrder = binary.LittleEndian
	if order == core.BigEndian {
		enc = binary.BigEndian
	}
	switch len(raw) {
	case 8:
		return enc.Uint64(raw)
	case 4:
		return uint64(enc.Uint32(raw))
	case 2:
		return uint64(enc.Uint16(raw))
	case 1:
		return uint64(raw[0])
	}
	return 0
}

func tableNumber(kind string, raw []byte, order core.ByteOrder) any {
	value := readTableUint(raw, order)
	switch kind {
	case "i8":
		return int8(value)
	case "i16":
		return int16(value)
	case "i32":
		return int32(value)
	case "i64":
		return int64(value)
	}
	return value
}
