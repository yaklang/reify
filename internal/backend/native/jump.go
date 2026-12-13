package native

import (
	"encoding/binary"
	"regexp"
	"strconv"
	"strings"

	"github.com/yaklang/yaklang/common/yak/reify/core"

	"github.com/yaklang/reify/schema"
)

var (
	attRIPPattern      = regexp.MustCompile(`(?i)([+-]?(?:0x[0-9a-f]+|\d+))\(%rip\)`)
	intelRegJump       = regexp.MustCompile(`(?i)^jmp\s+(?:qword\s+ptr\s+)?(r[a-z0-9]{1,2}|e[a-z]{2})$`)
	intelMemJump       = regexp.MustCompile(`(?i)^jmp\s+(?:qword\s+ptr\s+)?\[(.+)\]$`)
	intelLEARIP        = regexp.MustCompile(`(?i)^lea\s+([a-z0-9]+),\s*(?:qword\s+ptr\s+)?\[rip\s*([+-]\s*(?:0x[0-9a-f]+|\d+))\]`)
	attLEARIP          = regexp.MustCompile(`(?i)^leaq?\s+([+-]?(?:0x[0-9a-f]+|\d+))\(%rip\),\s*%([a-z0-9]+)`)
	intelRelLoad       = regexp.MustCompile(`(?i)^movsx[dq]?\s+[a-z0-9]+,\s*(?:dword\s+ptr\s+)?\[([^\]]+)\]`)
	attRelLoad         = regexp.MustCompile(`(?i)^movslq\s+\(([^)]+)\)`)
	cmpImmPattern      = regexp.MustCompile(`(?i)^cmp[bwlq]?\s+(.+)$`)
	conditionalJumpPat = regexp.MustCompile(`(?i)^(ja|jnbe|jae|jnb|jg|jnle|jge|jnl)\b`)
)

// fillJumpTables recognizes common x86-64 switch dispatch forms in both Intel
// and AT&T syntax:
//   - Relative 32-bit entry tables:
//     Intel: lea reg, [rip+disp]; movsxd idx, dword ptr [reg+idx*4]; add idx, reg; jmp idx
//     AT&T:  leaq disp(%rip), %reg; movslq (%reg,%idx,4), %idx; add %reg, %idx; jmp *%idx
//   - Direct pointer tables:
//     Intel: jmp qword ptr [rip+disp] / jmp qword ptr [base+idx*8]
//     AT&T:  jmp *disp(%rip) / jmp *disp(,%idx,8)
//
// A table is marked resolved only when the entry count and every target could
// be read from file-backed bytes.
func fillJumpTables(report *schema.Report, artifact *core.Artifact) {
	if report == nil || artifact == nil || artifact.Image == nil {
		return
	}
	instructions := report.Instructions
	for index, instruction := range instructions {
		text := strings.TrimSpace(instruction.Text)
		lower := strings.ToLower(text)
		if !isIndirectJump(lower) {
			continue
		}
		table := schema.JumpTable{Site: instruction.Address, EntrySize: 8}
		if address, ok := ripTargetAnySyntax(instruction, text); ok {
			table.TableAddress = address
		}
		var baseReg string
		inclusiveBound := true
		for back := index - 1; back >= 0 && back >= index-16; back-- {
			prev := strings.TrimSpace(instructions[back].Text)
			prevLower := strings.ToLower(prev)
			if match := intelRelLoad.FindStringSubmatch(prev); match != nil {
				if strings.Contains(match[1], "*4") {
					table.EntrySize = 4
				}
				if addr, ok := extractTableAddressFromMem(instructions[back], prev, match[1]); ok && table.TableAddress == 0 {
					table.TableAddress = addr
				}
			} else if match := attRelLoad.FindStringSubmatch(prev); match != nil {
				if strings.Contains(match[1], ",4") {
					table.EntrySize = 4
				}
			}
			if match := intelLEARIP.FindStringSubmatch(prev); match != nil {
				if baseReg == "" || strings.EqualFold(baseReg, match[1]) {
					if addr, ok := ripTargetAddress(instructions[back], prev); ok {
						table.TableAddress = addr
						baseReg = strings.ToLower(match[1])
					}
				}
			} else if match := attLEARIP.FindStringSubmatch(prev); match != nil {
				if baseReg == "" || strings.EqualFold(baseReg, match[2]) {
					if addr, ok := attRIPTargetAddress(instructions[back], prev); ok {
						table.TableAddress = addr
						baseReg = strings.ToLower(match[2])
					}
				}
			} else if strings.HasPrefix(prevLower, "lea") && table.TableAddress == 0 {
				if addr, ok := ripTargetAnySyntax(instructions[back], prev); ok {
					table.TableAddress = addr
				}
			}
			if match := conditionalJumpPat.FindStringSubmatch(prevLower); match != nil {
				switch match[1] {
				case "jae", "jnb", "jge", "jnl":
					inclusiveBound = false
				case "ja", "jnbe", "jg", "jnle":
					inclusiveBound = true
				}
			}
			if table.Count == 0 && cmpImmPattern.MatchString(prevLower) {
				if bound, ok := immediateOperand(prevLower); ok && bound < 1<<20 {
					count := int(bound)
					if inclusiveBound {
						count++
					}
					if count > 0 {
						table.Count = count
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

func isIndirectJump(lower string) bool {
	if !strings.HasPrefix(lower, "jmp") {
		return false
	}
	if strings.Contains(lower, "*") {
		return true
	}
	if intelRegJump.MatchString(lower) {
		return true
	}
	if intelMemJump.MatchString(lower) {
		return true
	}
	return false
}

func ripTargetAnySyntax(instruction schema.Instruction, text string) (uint64, bool) {
	if addr, ok := ripTargetAddress(instruction, text); ok {
		return addr, true
	}
	return attRIPTargetAddress(instruction, text)
}

func attRIPTargetAddress(instruction schema.Instruction, text string) (uint64, bool) {
	match := attRIPPattern.FindStringSubmatch(text)
	if match == nil {
		return 0, false
	}
	disp, err := parseRIPDisplacement(match[1])
	if err != nil {
		return 0, false
	}
	length := uint64(len(strings.ReplaceAll(instruction.Bytes, " ", "")) / 2)
	return uint64(int64(instruction.Address+length) + disp), true
}

func extractTableAddressFromMem(instruction schema.Instruction, text, expr string) (uint64, bool) {
	if strings.Contains(strings.ToLower(expr), "rip") {
		return ripTargetAnySyntax(instruction, text)
	}
	// Match absolute base address inside [reg*4+0x140003090] or [0x402000+rax*4].
	for _, token := range strings.FieldsFunc(expr, func(r rune) bool {
		return r == '+' || r == '-' || r == ' ' || r == '\t'
	}) {
		if strings.HasPrefix(strings.ToLower(token), "0x") {
			if value, err := strconv.ParseUint(token[2:], 16, 64); err == nil && value >= 0x1000 {
				return value, true
			}
		}
	}
	return 0, false
}

func readJumpTargets(artifact *core.Artifact, table schema.JumpTable) []uint64 {
	total := uint64(table.EntrySize * table.Count)
	region, err := artifact.RegionAt(table.TableAddress, total)
	if err != nil {
		return nil
	}
	data, err := artifact.Reader.Bytes(region.Offset, total)
	if err != nil {
		return nil
	}
	var order binary.ByteOrder = binary.LittleEndian
	if artifact.Target.ByteOrder == core.BigEndian {
		order = binary.BigEndian
	}
	result := make([]uint64, 0, table.Count)
	for offset := 0; offset+table.EntrySize <= len(data); offset += table.EntrySize {
		switch table.EntrySize {
		case 4:
			value := int64(int32(order.Uint32(data[offset:])))
			result = append(result, uint64(int64(table.TableAddress)+value))
		case 8:
			result = append(result, order.Uint64(data[offset:]))
		}
	}
	return result
}

func immediateOperand(text string) (uint64, bool) {
	for _, field := range strings.Fields(text) {
		field = strings.Trim(field, ",$()")
		if field == "" {
			continue
		}
		if strings.HasPrefix(field, "0x") || strings.HasPrefix(field, "0X") {
			if value, err := strconv.ParseUint(field[2:], 16, 64); err == nil {
				return value, true
			}
			continue
		}
		if value, err := strconv.ParseUint(field, 10, 64); err == nil {
			return value, true
		}
	}
	return 0, false
}
