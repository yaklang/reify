package native

import (
	"context"
	"encoding/binary"
	"regexp"
	"strconv"
	"strings"

	reify "github.com/yaklang/yaklang/common/yak/reify"
	"github.com/yaklang/yaklang/common/yak/reify/core"

	"github.com/yaklang/reify/schema"
)

var (
	attRIPPattern      = regexp.MustCompile(`(?i)([+-]?(?:0x[0-9a-f]+|\d+))\(%rip\)`)
	intelRegJump       = regexp.MustCompile(`(?i)^jmp\s+(?:(?:(?:qword|dword)\s+)?ptr\s+)?(r[a-z0-9]{1,2}|e[a-z]{2})$`)
	intelMemJump       = regexp.MustCompile(`(?i)^jmp\s+(?:(?:(?:qword|dword)\s+)?ptr\s+)?\[(.+)\]$`)
	intelLEARIP        = regexp.MustCompile(`(?i)^lea\s+([a-z0-9]+),\s*(?:(?:(?:qword|dword)\s+)?ptr\s+)?\[rip\s*([+-]\s*(?:0x[0-9a-f]+|\d+))\]`)
	attLEARIP          = regexp.MustCompile(`(?i)^leaq?\s+([+-]?(?:0x[0-9a-f]+|\d+))\(%rip\),\s*%([a-z0-9]+)`)
	intelRelLoad       = regexp.MustCompile(`(?i)^movsx[dq]?\s+[a-z0-9]+,\s*(?:(?:dword\s+)?ptr\s+)?\[([^\]]+)\]`)
	intelAbsLoad32     = regexp.MustCompile(`(?i)^mov\s+(e[a-z]{2}),\s*(?:(?:dword\s+)?ptr\s+)?\[([^\]]+)\]`)
	attRelLoad         = regexp.MustCompile(`(?i)^movslq\s+\(([^)]+)\)`)
	cmpImmPattern      = regexp.MustCompile(`(?i)^cmp[bwlq]?\s+(.+)$`)
	subImmPattern      = regexp.MustCompile(`(?i)^sub[bwlq]?\s+([a-z0-9]+),\s*(0x[0-9a-f]+|\d+)$`)
	movRegImmPattern   = regexp.MustCompile(`(?i)^mov\s+([a-z0-9]+),\s*(0x[0-9a-f]+|\d+)$`)
	conditionalJumpPat = regexp.MustCompile(`(?i)^(ja|jnbe|jae|jnb|jg|jnle|jge|jnl|jb|jnae|jbe|jna)\b`)

	// ARM64 jump-table patterns:
	//   Clang: adrp xT, .+0x...; add xT, xT, #imm; adr xB, .+0x...; ldrb/ldrh/ldrsw wO, [xT, xI]; add xB, xB, xO, lsl #2; br xB
	//   Go:    adrp xT, .+0x...; add xT, xT, #imm; ldr xD, [xT, xI, lsl #3]; br xD
	//   GCC:   adrp xT, ...; add xT, xT, #imm; ldrsw xO, [xT, xI, lsl #2]; add xD, xT, xO; br xD
	arm64BranchReg  = regexp.MustCompile(`(?i)^br\s+(x\d+)$`)
	arm64ADRP       = regexp.MustCompile(`(?i)^adrp\s+(x\d+),\s*(.+)$`)
	arm64ADR        = regexp.MustCompile(`(?i)^adr\s+(x\d+),\s*(.+)$`)
	arm64AddImm     = regexp.MustCompile(`(?i)^add\s+(x\d+),\s*(x\d+),\s*#?(0x[0-9a-f]+|\d+)$`)
	arm64AddShift   = regexp.MustCompile(`(?i)^add\s+(x\d+),\s*(x\d+),\s*([xw]\d+)(?:,\s*(?:lsl|sxtw|uxtw|sxtx|uxtx)\s*#?(0x[0-9a-f]+|\d+))?$`)
	arm64TableLoad  = regexp.MustCompile(`(?i)^(ldrb|ldrsb|ldrh|ldrsh|ldrsw|ldr)\s+([xw]\d+),\s*\[(x\d+)\s*,\s*([xw]\d+)(?:,\s*(?:lsl|uxtw|sxtw)\s*#?(0x[0-9a-f]+|\d+))?\]$`)
	arm64CmpImm     = regexp.MustCompile(`(?i)^cmp\s+[xw]\d+,\s*#?(0x[0-9a-f]+|\d+)$`)
	arm64BranchCond = regexp.MustCompile(`(?i)^b\.(hi|hs|cs|gt|ge)\b`)
)

type jumpTableDecode struct {
	relative bool
	baseAddr uint64
	signed   bool
	shift    uint
}

// fillJumpTables recognizes switch jump-table dispatch forms across all native
// architectures supported by yaklang/reify:
//   - x86-64 / x86-32 (Intel & AT&T, relative 32-bit PIC, direct 32/64-bit, hoisted lea)
//   - ARM64 (Clang byte/halfword/word relative, GCC word relative, Go abs64)
//   - ARM32 & Thumb-2 (TBB/TBH, ARM relative `add rB, pc, #imm; ldr; add pc, rB, rO`, direct `ldr pc`)
//   - LoongArch64 (Go PCALAU12I+ADDI.D+ALSL.D+LD.D+jr, GCC/Clang PIC LD.W+ADD.D+jr)
//   - RISC-V 64/32 (AUIPC/LUI+ADDI, LD/LW/LH/LB + optional ADD + JALR/JR)
//   - MIPS / MIPS64 LE/BE (LUI+ADDIU/ORI, SLL/DSLL+ADDU+LW/LD + optional ADD + JR)
//   - PowerPC 64/32 LE/BE (ADDIS+ADDI, LWAX/LWZX/LDX + optional ADD + MTCTR + BCTR)
//   - s390x (LARL, SLLG + LGF/LG + optional AGR + BR)
//
// A table is marked resolved only when the entry count and every target could
// be read from file-backed bytes.
func fillJumpTables(report *schema.Report, artifact *core.Artifact) {
	if report == nil || artifact == nil || artifact.Image == nil {
		return
	}
	switch artifact.Target.Architecture {
	case core.ArchARM64:
		fillARM64JumpTables(report, artifact)
	case core.ArchARM:
		fillARMJumpTables(report, artifact)
	case core.ArchLOONG64:
		fillLoong64JumpTables(report, artifact)
	case core.ArchRISCV64, core.ArchRISCV32:
		fillRISCVJumpTables(report, artifact)
	case core.ArchMIPS, core.ArchMIPS64:
		fillMIPSJumpTables(report, artifact)
	case core.ArchPPC64, core.ArchPPC:
		fillPPCJumpTables(report, artifact)
	case core.ArchS390X:
		fillS390XJumpTables(report, artifact)
	default:
		fillX86JumpTables(report, artifact)
	}
}

func fillX86JumpTables(report *schema.Report, artifact *core.Artifact) {
	instructions := report.Instructions
	is32 := artifact.Target.Bits == 32
	for index, instruction := range instructions {
		text := strings.TrimSpace(instruction.Text)
		lower := strings.ToLower(text)
		if !isIndirectJump(lower) {
			continue
		}
		table := schema.JumpTable{Site: instruction.Address, EntrySize: 8}
		decode := jumpTableDecode{relative: false}
		if is32 {
			table.EntrySize = 4
		}
		if address, ok := ripTargetAnySyntax(instruction, text); ok {
			table.TableAddress = address
		}
		isBareMemIndirect := false
		if match := intelMemJump.FindStringSubmatch(text); match != nil {
			expr := match[1]
			if !strings.Contains(expr, "*") && !hasNonRIPRegister(expr) {
				isBareMemIndirect = true
			}
			if addr, ok := extractTableAddressFromMem(instruction, text, expr); ok && table.TableAddress == 0 {
				table.TableAddress = addr
			}
			if is32 || strings.Contains(lower, "dword ptr") || strings.Contains(expr, "*4") {
				table.EntrySize = 4
				decode.relative = false
			}
		}
		var baseReg string
		inclusiveBound := true
		regImms := map[string]uint64{}
		var pendingCmpRegs []string
		// Pre-collect immediate loads in the local window so `mov edx, 0xb; cmp edx, ecx` resolves.
		windowStart := index - 20
		if windowStart < 0 {
			windowStart = 0
		}
		for i := windowStart; i < index; i++ {
			if m := movRegImmPattern.FindStringSubmatch(strings.TrimSpace(instructions[i].Text)); m != nil {
				if v, ok := parseUintAuto(m[2]); ok && v < 1<<20 {
					regImms[strings.ToLower(m[1])] = v
				}
			}
		}
		for back := index - 1; back >= windowStart; back-- {
			prev := strings.TrimSpace(instructions[back].Text)
			prevLower := strings.ToLower(prev)
			if match := intelRelLoad.FindStringSubmatch(prev); match != nil {
				if strings.Contains(match[1], "*4") {
					table.EntrySize = 4
					decode.relative = true
					decode.signed = true
					if reg := extractBaseRegFromIndexedMem(match[1]); reg != "" && baseReg == "" {
						baseReg = reg
					}
				}
				if addr, ok := extractTableAddressFromMem(instructions[back], prev, match[1]); ok && table.TableAddress == 0 {
					table.TableAddress = addr
				}
			} else if match := attRelLoad.FindStringSubmatch(prev); match != nil {
				if strings.Contains(match[1], ",4") {
					table.EntrySize = 4
					decode.relative = true
					decode.signed = true
					if reg := extractBaseRegFromATTMem(match[1]); reg != "" && baseReg == "" {
						baseReg = reg
					}
				}
			} else if is32 && table.TableAddress == 0 {
				if match := intelAbsLoad32.FindStringSubmatch(prev); match != nil && strings.Contains(match[2], "*4") {
					if addr, ok := extractTableAddressFromMem(instructions[back], prev, match[2]); ok {
						table.TableAddress = addr
						table.EntrySize = 4
						decode.relative = false
					}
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
				case "ja", "jnbe", "jg", "jnle", "jb", "jnae":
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
				} else if m := cmpImmPattern.FindStringSubmatch(prevLower); m != nil {
					parts := strings.Split(m[1], ",")
					for _, p := range parts {
						reg := strings.TrimSpace(p)
						if bound, ok := regImms[reg]; ok {
							pendingCmpRegs = append(pendingCmpRegs, reg)
							count := int(bound)
							if inclusiveBound {
								count++
							}
							if count > 0 {
								table.Count = count
								break
							}
						}
					}
				}
			} else if table.Count == 0 {
				// Clang -O0 lowers range checks to `sub reg, maxCase; jnbe default`.
				if m := subImmPattern.FindStringSubmatch(prevLower); m != nil {
					reg := m[1]
					if reg != "rsp" && reg != "esp" && reg != "sp" {
						if bound, ok := parseUintAuto(m[2]); ok && bound < 1<<20 {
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
			}
		}
		// Compilers hoist `lea baseReg, [rip+disp]` before interpreter/VM loops
		// (20..128 instructions before the indirect jump). If we identified the
		// table base register from `[base+idx*4]` but didn't see its `lea` inside
		// the 20-instruction local window, scan backwards up to 128 instructions.
		if table.TableAddress == 0 && baseReg != "" {
			hoistStart := index - 128
			if hoistStart < 0 {
				hoistStart = 0
			}
			for back := windowStart - 1; back >= hoistStart; back-- {
				prev := strings.TrimSpace(instructions[back].Text)
				if match := intelLEARIP.FindStringSubmatch(prev); match != nil && strings.EqualFold(baseReg, match[1]) {
					if addr, ok := ripTargetAddress(instructions[back], prev); ok {
						table.TableAddress = addr
						break
					}
				} else if match := attLEARIP.FindStringSubmatch(prev); match != nil && strings.EqualFold(baseReg, match[2]) {
					if addr, ok := attRIPTargetAddress(instructions[back], prev); ok {
						table.TableAddress = addr
						break
					}
				}
			}
		}
		_ = pendingCmpRegs
		if table.TableAddress == 0 {
			continue
		}
		// Skip bare non-indexed IAT/PLT indirect jump thunks such as
		// `jmp dword ptr [0x4031ec]` or `jmp qword ptr [rip+0x2000]`:
		// they jump through a single import/GOT slot, not a switch table.
		if isBareMemIndirect && !decode.relative && table.Count == 0 {
			continue
		}
		if decode.relative && decode.baseAddr == 0 {
			decode.baseAddr = table.TableAddress
		}
		if table.Count == 0 {
			table.Note = "entry count not recovered"
			report.JumpTables = append(report.JumpTables, table)
			continue
		}
		table.Targets = readJumpTargets(artifact, table, decode)
		table.Resolved = len(table.Targets) == table.Count
		if !table.Resolved {
			table.Note = "target table is truncated or unmapped"
		}
		report.JumpTables = append(report.JumpTables, table)
	}
}

func fillARM64JumpTables(report *schema.Report, artifact *core.Artifact) {
	instructions := report.Instructions
	for index, instruction := range instructions {
		text := strings.TrimSpace(instruction.Text)
		mBr := arm64BranchReg.FindStringSubmatch(text)
		if mBr == nil {
			continue
		}
		jumpReg := strings.ToLower(mBr[1])
		windowStart := index - 16
		if windowStart < 0 {
			windowStart = 0
		}
		// Track register values defined via ADRP / ADRP+ADD / ADR in forward
		// order over a wider 128-instruction window so hoisted loop-invariant
		// jump-table bases (e.g. VM interpreters) are captured.
		regWindowStart := index - 128
		if regWindowStart < 0 {
			regWindowStart = 0
		}
		regAddr := make(map[string]uint64, 8)
		for i := regWindowStart; i < index; i++ {
			cur := instructions[i]
			curText := strings.TrimSpace(cur.Text)
			if m := arm64ADRP.FindStringSubmatch(curText); m != nil {
				if addr, ok := parseARM64PCAddr(cur.Address, m[2], true); ok {
					regAddr[strings.ToLower(m[1])] = addr
				}
				continue
			}
			if m := arm64ADR.FindStringSubmatch(curText); m != nil {
				if addr, ok := parseARM64PCAddr(cur.Address, m[2], false); ok {
					regAddr[strings.ToLower(m[1])] = addr
				}
				continue
			}
			if m := arm64AddImm.FindStringSubmatch(curText); m != nil {
				dst := strings.ToLower(m[1])
				src := strings.ToLower(m[2])
				if base, ok := regAddr[src]; ok {
					if imm, okImm := parseUintAuto(m[3]); okImm {
						regAddr[dst] = base + imm
						continue
					}
				}
			}
			// Clear tracked address if another instruction overwrites the register,
			// except the final `add jumpReg, jumpReg, offset, lsl #N` dispatch itself.
			if m := arm64AddShift.FindStringSubmatch(curText); m != nil && strings.EqualFold(m[1], jumpReg) && strings.EqualFold(m[2], jumpReg) {
				continue
			}
			if dst := arm64WrittenReg(curText); dst != "" {
				delete(regAddr, dst)
			}
		}

		var (
			table      = schema.JumpTable{Site: instruction.Address}
			decode     jumpTableDecode
			offsetReg  string
			baseReg    string
			tableReg   string
			loadFound  bool
			inclusive  = true
			boundFound bool
		)
		// Walk backward from `br xD` to find the add (optional), load, and cmp+b.cond.
		for back := index - 1; back >= windowStart; back-- {
			prev := strings.TrimSpace(instructions[back].Text)
			if !loadFound && offsetReg == "" {
				if m := arm64AddShift.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[1], jumpReg) {
					baseReg = strings.ToLower(m[2])
					offsetReg = arm64CanonicalReg(m[3])
					decode.relative = true
					if m[4] != "" {
						if sh, ok := parseUintAuto(m[4]); ok && sh <= 8 {
							decode.shift = uint(sh)
						}
					}
					if addr, ok := regAddr[baseReg]; ok {
						decode.baseAddr = addr
					}
					continue
				}
			}
			if !loadFound {
				if m := arm64TableLoad.FindStringSubmatch(prev); m != nil {
					op := strings.ToLower(m[1])
					dstReg := arm64CanonicalReg(m[2])
					srcTableReg := strings.ToLower(m[3])
					if (offsetReg != "" && dstReg == offsetReg) || (offsetReg == "" && dstReg == jumpReg) {
						loadFound = true
						tableReg = srcTableReg
						switch op {
						case "ldrb":
							table.EntrySize = 1
							decode.signed = false
						case "ldrsb":
							table.EntrySize = 1
							decode.signed = true
						case "ldrh":
							table.EntrySize = 2
							decode.signed = false
						case "ldrsh":
							table.EntrySize = 2
							decode.signed = true
						case "ldrsw":
							table.EntrySize = 4
							decode.signed = true
						case "ldr":
							if strings.HasPrefix(strings.ToLower(m[2]), "w") {
								table.EntrySize = 4
								decode.signed = false
							} else {
								table.EntrySize = 8
								decode.relative = false
							}
						}
						if addr, ok := regAddr[tableReg]; ok {
							table.TableAddress = addr
						}
						continue
					}
				}
			}
			if m := arm64BranchCond.FindStringSubmatch(prev); m != nil {
				switch strings.ToLower(m[1]) {
				case "hs", "cs", "ge":
					inclusive = false
				case "hi", "gt":
					inclusive = true
				}
				continue
			}
			if !boundFound {
				if m := arm64CmpImm.FindStringSubmatch(prev); m != nil {
					if bound, ok := parseUintAuto(m[1]); ok && bound < 1<<20 {
						count := int(bound)
						if inclusive {
							count++
						}
						if count > 0 {
							table.Count = count
							boundFound = true
						}
					}
				}
			}
		}

		if !loadFound || table.TableAddress == 0 || table.EntrySize == 0 {
			continue
		}
		if decode.relative && decode.baseAddr == 0 {
			decode.baseAddr = table.TableAddress
		}
		if table.Count == 0 {
			table.Note = "entry count not recovered"
			report.JumpTables = append(report.JumpTables, table)
			continue
		}
		table.Targets = readJumpTargets(artifact, table, decode)
		table.Resolved = len(table.Targets) == table.Count
		if !table.Resolved {
			table.Note = "target table is truncated or unmapped"
		}
		report.JumpTables = append(report.JumpTables, table)
	}
}

func arm64CanonicalReg(reg string) string {
	lower := strings.ToLower(strings.TrimSpace(reg))
	if strings.HasPrefix(lower, "w") {
		return "x" + lower[1:]
	}
	return lower
}

func arm64WrittenReg(text string) string {
	fields := strings.Fields(text)
	if len(fields) < 2 {
		return ""
	}
	op := strings.ToLower(fields[0])
	switch op {
	case "b", "bl", "br", "blr", "ret", "cmp", "cmn", "tst", "cbz", "cbnz", "tbz", "tbnz",
		"str", "strb", "strh", "stp", "stur", "nop":
		return ""
	}
	if strings.HasPrefix(op, "b.") {
		return ""
	}
	dst := strings.TrimRight(fields[1], ",")
	canon := arm64CanonicalReg(dst)
	if strings.HasPrefix(canon, "x") && len(canon) >= 2 && canon[1] >= '0' && canon[1] <= '9' {
		return canon
	}
	return ""
}

func extractBaseRegFromIndexedMem(memExpr string) string {
	// Parse `base+idx*4` or `idx*4+base` -> return `base`.
	for _, part := range strings.Split(memExpr, "+") {
		p := strings.TrimSpace(part)
		if p == "" || strings.Contains(p, "*") || strings.HasPrefix(strings.ToLower(p), "0x") || (p[0] >= '0' && p[0] <= '9') {
			continue
		}
		return strings.ToLower(p)
	}
	return ""
}

func extractBaseRegFromATTMem(memExpr string) string {
	parts := strings.Split(memExpr, ",")
	if len(parts) < 2 {
		return ""
	}
	base := strings.TrimPrefix(strings.TrimSpace(parts[0]), "%")
	if base == "" {
		return ""
	}
	return strings.ToLower(base)
}

func parseARM64PCAddr(pc uint64, expr string, pageAligned bool) (uint64, bool) {
	expr = strings.TrimSpace(expr)
	base := pc
	if pageAligned {
		base = pc &^ 0xfff
	}
	if strings.HasPrefix(expr, ".+") || strings.HasPrefix(expr, ".-") {
		sign := int64(1)
		rest := expr[2:]
		if expr[1] == '-' {
			sign = -1
		}
		mag, ok := parseUintAuto(rest)
		if !ok {
			return 0, false
		}
		delta := int64(mag)
		// Some ARM64 disassemblers print negative 32-bit offsets as 8 hex digits.
		if strings.HasPrefix(strings.ToLower(rest), "0x") && len(rest) == 10 && mag >= 0x80000000 && mag <= 0xffffffff {
			delta = int64(int32(mag))
		}
		return uint64(int64(base) + sign*delta), true
	}
	if expr == "." {
		return base, true
	}
	if strings.HasPrefix(expr, "0x") || strings.HasPrefix(expr, "0X") {
		return parseUintAuto(expr)
	}
	return 0, false
}

func parseUintAuto(text string) (uint64, bool) {
	text = strings.TrimSpace(strings.Trim(text, ",#$()"))
	if text == "" {
		return 0, false
	}
	if strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X") {
		v, err := strconv.ParseUint(text[2:], 16, 64)
		return v, err == nil
	}
	v, err := strconv.ParseUint(text, 10, 64)
	return v, err == nil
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

func readJumpTargets(artifact *core.Artifact, table schema.JumpTable, decode jumpTableDecode) []uint64 {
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
		case 1:
			var delta int64
			if decode.signed {
				delta = int64(int8(data[offset]))
			} else {
				delta = int64(data[offset])
			}
			result = append(result, uint64(int64(decode.baseAddr)+(delta<<decode.shift)))
		case 2:
			var delta int64
			if decode.signed {
				delta = int64(int16(order.Uint16(data[offset:])))
			} else {
				delta = int64(order.Uint16(data[offset:]))
			}
			result = append(result, uint64(int64(decode.baseAddr)+(delta<<decode.shift)))
		case 4:
			if decode.relative {
				var delta int64
				if decode.signed {
					delta = int64(int32(order.Uint32(data[offset:])))
				} else {
					delta = int64(order.Uint32(data[offset:]))
				}
				result = append(result, uint64(int64(decode.baseAddr)+(delta<<decode.shift)))
			} else {
				result = append(result, uint64(order.Uint32(data[offset:])))
			}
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

// hasNonRIPRegister reports whether an Intel memory expression contains a
// general-purpose base or index register other than RIP (e.g., [rax+rcx*4] or
// [ebx+0x404000]), distinguishing jump-table lookups from bare IAT/GOT slots
// like [0x4031ec] or [rip+0x2000].
func hasNonRIPRegister(expr string) bool {
	lower := strings.ToLower(expr)
	for _, token := range strings.FieldsFunc(lower, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		if token == "" || token == "rip" || token == "eip" || strings.HasPrefix(token, "0x") {
			continue
		}
		if token[0] >= 'a' && token[0] <= 'z' {
			return true
		}
	}
	return false
}

// mergeLowIRJumpTables supplements assembly-pattern jump table recovery with
// yaklang/reify's LowIR-level jump table resolver whenever the assembly scan
// left a site unresolved or found no resolved tables.
func mergeLowIRJumpTables(ctx context.Context, report *schema.Report, artifact *core.Artifact, o Options) {
	if report == nil || artifact == nil || artifact.Parser == nil {
		return
	}
	hasUnresolved := false
	resolvedBySite := make(map[uint64]int, len(report.JumpTables))
	for i, jt := range report.JumpTables {
		if jt.Resolved && len(jt.Targets) >= 2 {
			resolvedBySite[jt.Site] = i
		} else {
			hasUnresolved = true
		}
	}
	if len(resolvedBySite) > 0 && !hasUnresolved {
		return
	}
	var names []string
	if o.Function != "" {
		names = []string{o.Function}
	}
	lowTables, err := reify.JumpTables(ctx, artifact, names...)
	if err != nil || len(lowTables) == 0 {
		return
	}
	for _, lt := range lowTables {
		if len(lt.Entries) < 2 {
			continue
		}
		if _, already := resolvedBySite[lt.Site]; already {
			continue
		}
		converted := schema.JumpTable{
			Site:         lt.Site,
			TableAddress: lt.Base,
			EntrySize:    lt.EntrySize,
			Count:        len(lt.Entries),
			Targets:      lt.Entries,
			Resolved:     true,
			Note:         lt.Note,
		}
		replaced := false
		for i := range report.JumpTables {
			if report.JumpTables[i].Site == lt.Site {
				report.JumpTables[i] = converted
				replaced = true
				break
			}
		}
		if !replaced {
			report.JumpTables = append(report.JumpTables, converted)
		}
		resolvedBySite[lt.Site] = len(report.JumpTables) - 1
	}
}
