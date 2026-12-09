package native

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"github.com/yaklang/yaklang/common/yak/reify/core"

	"github.com/yaklang/reify/schema"
)

// fillJumpTables recognizes the two common x86 switch dispatch forms:
//   - movslq (%rbx,%rax,4), %rax; add %rbx,%rax; jmp *%rax
//   - jmp *0x...(%rip)
//
// The result is deliberately partial: a table is marked resolved only when the
// entry count and every target could be read.
func fillJumpTables(report *schema.Report, artifact *core.Artifact) {
	if report == nil || artifact == nil || artifact.Image == nil {
		return
	}
	instructions := report.Instructions
	for index, instruction := range instructions {
		text := strings.ToLower(instruction.Text)
		if !strings.HasPrefix(text, "jmp") || !strings.Contains(text, "*") {
			continue
		}
		table := schema.JumpTable{Site: instruction.Address, EntrySize: 8}
		if strings.Contains(text, "%rip") {
			if address, ok := ripTargetAddress(instruction, instruction.Text); ok {
				table.TableAddress = address
			}
		} else {
			for back := index - 1; back >= 0 && back >= index-12; back-- {
				previous := strings.ToLower(instructions[back].Text)
				if strings.Contains(previous, "movslq") && strings.Contains(previous, "(%rbx") {
					table.EntrySize = 4
				}
				if strings.HasPrefix(previous, "lea rbx") {
					if address, ok := ripTargetAddress(instructions[back], instructions[back].Text); ok {
						table.TableAddress = address
					}
				}
				if strings.HasPrefix(previous, "cmp") {
					if count := immediateOperand(previous); count > 0 && count < 1<<20 {
						table.Count = int(count)
					}
				}
			}
		}
		if table.TableAddress == 0 {
			continue
		}
		if table.Count == 0 {
			table.Note = "entry count not recovered"
			report.JumpTables = append(report.JumpTables, table)
			continue
		}
		table.Targets = readJumpTargets(artifact, table)
		table.Resolved = len(table.Targets) == table.Count
		if !table.Resolved {
			table.Note = "target table is truncated or unmapped"
		}
		report.JumpTables = append(report.JumpTables, table)
	}
}

func readJumpTargets(artifact *core.Artifact, table schema.JumpTable) []uint64 {
	region, err := artifact.RegionAt(table.TableAddress, uint64(table.EntrySize*table.Count))
	if err != nil {
		return nil
	}
	data, err := artifact.Reader.Bytes(region.Offset, uint64(table.EntrySize*table.Count))
	if err != nil {
		return nil
	}
	result := make([]uint64, 0, table.Count)
	for offset := 0; offset+table.EntrySize <= len(data); offset += table.EntrySize {
		switch table.EntrySize {
		case 4:
			value := int64(int32(binary.LittleEndian.Uint32(data[offset:])))
			result = append(result, uint64(int64(table.TableAddress)+value))
		case 8:
			result = append(result, binary.LittleEndian.Uint64(data[offset:]))
		}
	}
	return result
}

func immediateOperand(text string) uint64 {
	for _, field := range strings.Fields(text) {
		field = strings.Trim(field, ",$")
		if strings.HasPrefix(field, "0x") {
			value, err := strconv.ParseUint(field[2:], 16, 64)
			if err == nil {
				return value
			}
		}
	}
	return 0
}

var _ = fmt.Sprintf
