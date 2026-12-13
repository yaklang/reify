package native

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/yaklang/yaklang/common/yak/reify/core"

	"github.com/yaklang/reify/schema"
)

var (
	// ARM32 / Thumb-2 patterns
	armTBBPattern    = regexp.MustCompile(`(?i)^(tbb|tbh)\s+\[pc\s*,`)
	armAddPCReg      = regexp.MustCompile(`(?i)^add\s+pc,\s*([a-z0-9]+),\s*([a-z0-9]+)(?:,\s*lsl\s*#?(0x[0-9a-f]+|\d+))?$`)
	armLdrPCIndexed  = regexp.MustCompile(`(?i)^ldr\s+pc,\s*\[([a-z0-9]+)\s*,\s*([a-z0-9]+)\s*,\s*lsl\s*#?2\]$`)
	armAddRegPCImm   = regexp.MustCompile(`(?i)^(?:add|adr)\s+([a-z0-9]+),\s*pc,\s*#?(0x[0-9a-f]+|\d+)$`)
	armLdrRegIndexed = regexp.MustCompile(`(?i)^(ldr|ldrh|ldrb|ldrsh|ldrsb)\s+([a-z0-9]+),\s*\[([a-z0-9]+)\s*,\s*([a-z0-9]+)(?:,\s*lsl\s*#?(0x[0-9a-f]+|\d+))?\]$`)
	armCmpImm        = regexp.MustCompile(`(?i)^cmp\s+[a-z0-9]+,\s*#?(0x[0-9a-f]+|\d+)$`)
	armCondBranch    = regexp.MustCompile(`(?i)^b(hi|hs|cs|gt|ge)\b`)

	// LoongArch64 patterns
	loongJRPattern = regexp.MustCompile(`(?i)^(?:jr\s+(\$[a-z0-9]+)|jirl\s+\$(?:zero|r0),\s*(\$[a-z0-9]+),\s*0)$`)
	loongPCALAU12I = regexp.MustCompile(`(?i)^pcalau12i\s+(\$[a-z0-9]+),\s*([+-]?(?:0x[0-9a-f]+|\d+))$`)
	loongPCADDU12I = regexp.MustCompile(`(?i)^pcaddu12i\s+(\$[a-z0-9]+),\s*([+-]?(?:0x[0-9a-f]+|\d+))$`)
	loongAddiD     = regexp.MustCompile(`(?i)^addi\.[dw]\s+(\$[a-z0-9]+),\s*(\$[a-z0-9]+),\s*([+-]?(?:0x[0-9a-f]+|\d+))$`)
	loongOriImm    = regexp.MustCompile(`(?i)^ori\s+(\$[a-z0-9]+),\s*\$(?:zero|r0),\s*(0x[0-9a-f]+|\d+)$`)
	loongALSL      = regexp.MustCompile(`(?i)^alsl\.[dw]\s+(\$[a-z0-9]+),\s*(\$[a-z0-9]+),\s*(\$[a-z0-9]+),\s*(0x[0-9a-f]+|\d+)$`)
	loongLoad      = regexp.MustCompile(`(?i)^(ld\.[dw]|ld\.bu|ld\.hu|ld\.b|ld\.h|ldx\.[dw]|ldx\.bu|ldx\.hu)\s+(\$[a-z0-9]+),\s*(\$[a-z0-9]+),\s*([^\s,]+)$`)
	loongAddReg    = regexp.MustCompile(`(?i)^add\.[dw]\s+(\$[a-z0-9]+),\s*(\$[a-z0-9]+),\s*(\$[a-z0-9]+)$`)
	loongBranchCmp = regexp.MustCompile(`(?i)^(bltu|bgeu|blt|bge)\s+(\$[a-z0-9]+),\s*(\$[a-z0-9]+),`)

	// RISC-V 64/32 patterns
	riscvIndirectJump = regexp.MustCompile(`(?i)^(?:jalr\s+(?:x0|zero),\s*0\(([a-z0-9]+)\)|(?:c\.)?jr\s+([a-z0-9]+))$`)
	riscvAUIPC        = regexp.MustCompile(`(?i)^auipc\s+([a-z0-9]+),\s*([+-]?(?:0x[0-9a-f]+|\d+))$`)
	riscvLUI          = regexp.MustCompile(`(?i)^lui\s+([a-z0-9]+),\s*([+-]?(?:0x[0-9a-f]+|\d+))$`)
	riscvADDI         = regexp.MustCompile(`(?i)^addi\s+([a-z0-9]+),\s*([a-z0-9]+),\s*([+-]?(?:0x[0-9a-f]+|\d+))$`)
	riscvADD          = regexp.MustCompile(`(?i)^add\s+([a-z0-9]+),\s*([a-z0-9]+),\s*([a-z0-9]+)$`)
	riscvLoad         = regexp.MustCompile(`(?i)^(ld|lw|lwu|lh|lhu|lb|lbu)\s+([a-z0-9]+),\s*([+-]?(?:0x[0-9a-f]+|\d+))\(([a-z0-9]+)\)$`)
	riscvSLLI         = regexp.MustCompile(`(?i)^slli\s+([a-z0-9]+),\s*([a-z0-9]+),\s*(0x[0-9a-f]+|\d+)$`)
	riscvBranchCmp    = regexp.MustCompile(`(?i)^(bltu|bgeu|blt|bge)\s+([a-z0-9]+),\s*([a-z0-9]+),`)
	riscvSLTIU        = regexp.MustCompile(`(?i)^sltiu\s+([a-z0-9]+),\s*([a-z0-9]+),\s*(0x[0-9a-f]+|\d+)$`)

	// MIPS / MIPS64 patterns
	mipsJR       = regexp.MustCompile(`(?i)^jr\s+([a-z0-9$]+)$`)
	mipsLUI      = regexp.MustCompile(`(?i)^lui\s+([a-z0-9$]+),\s*(0x[0-9a-f]+|\d+)$`)
	mipsAddiuOri = regexp.MustCompile(`(?i)^(addiu|daddiu|ori)\s+([a-z0-9$]+),\s*([a-z0-9$]+),\s*([+-]?(?:0x[0-9a-f]+|\d+))$`)
	mipsAddReg   = regexp.MustCompile(`(?i)^(addu|daddu|add|dadd)\s+([a-z0-9$]+),\s*([a-z0-9$]+),\s*([a-z0-9$]+)$`)
	mipsLoad     = regexp.MustCompile(`(?i)^(lw|ld|lh|lhu|lb|lbu)\s+([a-z0-9$]+),\s*([+-]?(?:0x[0-9a-f]+|\d+))\(([a-z0-9$]+)\)$`)
	mipsShift    = regexp.MustCompile(`(?i)^(sll|dsll)\s+([a-z0-9$]+),\s*([a-z0-9$]+),\s*(0x[0-9a-f]+|\d+)$`)
	mipsSLTIU    = regexp.MustCompile(`(?i)^sltiu\s+([a-z0-9$]+),\s*([a-z0-9$]+),\s*(0x[0-9a-f]+|\d+)$`)
	mipsSLTU     = regexp.MustCompile(`(?i)^sltu?\s+([a-z0-9$]+),\s*([a-z0-9$]+),\s*([a-z0-9$]+)$`)

	// PowerPC 64/32 patterns
	ppcBCTR        = regexp.MustCompile(`(?i)^(?:bctr|bcctr\s+20,\s*0)\b`)
	ppcMTCTR       = regexp.MustCompile(`(?i)^(?:mtctr\s+(r\d+)|mtspr\s+spreg\(9\),\s*(r\d+))$`)
	ppcADDIS       = regexp.MustCompile(`(?i)^(?:addis\s+(r\d+),\s*(r\d+|0),\s*([+-]?(?:0x[0-9a-f]+|\d+))|lis\s+(r\d+),\s*([+-]?(?:0x[0-9a-f]+|\d+)))$`)
	ppcADDI        = regexp.MustCompile(`(?i)^addi\s+(r\d+),\s*(r\d+),\s*([+-]?(?:0x[0-9a-f]+|\d+))$`)
	ppcLoadIndexed = regexp.MustCompile(`(?i)^(ldx|lwax|lwzx|lhax|lhzx|lbzx)\s+(r\d+),\s*(r\d+),\s*(r\d+)$`)
	ppcAddReg      = regexp.MustCompile(`(?i)^add\s+(r\d+),\s*(r\d+),\s*(r\d+)$`)
	ppcCmpImm      = regexp.MustCompile(`(?i)^(cmpldi|cmplwi|cmpdi|cmpwi)\s+(?:cr\d+,\s*)?(r\d+),\s*(0x[0-9a-f]+|\d+)$`)
	ppcBranchCond  = regexp.MustCompile(`(?i)^(?:bc\s+\d+,\s*cond\d+(gt|ge|lt|le)|b(gt|ge|lt|le))\b`)

	// s390x patterns
	s390BR           = regexp.MustCompile(`(?i)^br\s+%?(r\d+)$`)
	s390LARL         = regexp.MustCompile(`(?i)^larl\s+%?(r\d+),\s*(0x[0-9a-f]+|\d+)$`)
	s390LoadIdx      = regexp.MustCompile(`(?i)^(lg|lgf|l|lgh|llgh|llgc)\s+%?(r\d+),\s*([+-]?(?:0x[0-9a-f]+|\d+))\(%?(r\d+),\s*%?(r\d+)\)$`)
	s390AddReg       = regexp.MustCompile(`(?i)^(agr|ag|agrk|ar)\s+%?(r\d+),\s*%?(r\d+)(?:,\s*%?(r\d+))?$`)
	s390CmpBranchImm = regexp.MustCompile(`(?i)^(clgijh|clgijhe|clijh|clijhe|cgijh|cgijhe)\s+%?(r\d+),\s*(0x[0-9a-f]+|\d+),`)
	s390CmpImm       = regexp.MustCompile(`(?i)^(clgfi|clfi|cgfi|chi|cghi)\s+%?(r\d+),\s*(0x[0-9a-f]+|\d+)$`)
	s390CondJump     = regexp.MustCompile(`(?i)^(?:j|b)(h|he|nh|l|le)\b`)
)

func parseIntAuto(text string) (int64, bool) {
	text = strings.TrimSpace(strings.Trim(text, ",#$()"))
	if text == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(text, 0, 64)
	if err == nil {
		return v, true
	}
	u, uerr := strconv.ParseUint(text, 0, 64)
	if uerr == nil {
		return int64(u), true
	}
	return 0, false
}

func appendResolvedJumpTable(report *schema.Report, artifact *core.Artifact, table schema.JumpTable, decode jumpTableDecode) {
	if table.TableAddress == 0 || table.EntrySize == 0 {
		return
	}
	if decode.relative && decode.baseAddr == 0 {
		decode.baseAddr = table.TableAddress
	}
	if table.Count == 0 {
		table.Note = "entry count not recovered"
		report.JumpTables = append(report.JumpTables, table)
		return
	}
	table.Targets = readJumpTargets(artifact, table, decode)
	table.Resolved = len(table.Targets) == table.Count
	if !table.Resolved {
		table.Note = "target table is truncated or unmapped"
	}
	report.JumpTables = append(report.JumpTables, table)
}

// isThumb2TableBranch detects TBB/TBH either by decoded mnemonic or by raw
// Thumb-2 encoding (`df e8 0X f0` = TBB, `df e8 1X f0` = TBH) so recovery works
// even when an older disassembler prints them as LDRD.
func isThumb2TableBranch(ins schema.Instruction) (entrySize int, ok bool) {
	text := strings.TrimSpace(ins.Text)
	if m := armTBBPattern.FindStringSubmatch(text); m != nil {
		if strings.EqualFold(m[1], "tbh") {
			return 2, true
		}
		return 1, true
	}
	raw := strings.ToLower(strings.ReplaceAll(ins.Bytes, " ", ""))
	if len(raw) == 8 && strings.HasPrefix(raw, "dfe8") && strings.HasSuffix(raw, "f0") {
		switch raw[4] {
		case '0':
			return 1, true
		case '1':
			return 2, true
		}
	}
	return 0, false
}

// fillARMJumpTables recovers ARM32 and Thumb-2 switch jump tables:
//   - Thumb-2 TBB [pc, rX] / TBH [pc, rX, lsl #1]
//   - ARM32 relative: add rB, pc, #imm; ldr rO, [rB, rI, lsl #2]; add pc, rB, rO
//   - ARM32 direct:   ldr pc, [pc, rI, lsl #2] / add rB, pc, #imm; ldr pc, [rB, rI, lsl #2]
func fillARMJumpTables(report *schema.Report, artifact *core.Artifact) {
	instructions := report.Instructions
	for index, ins := range instructions {
		text := strings.TrimSpace(ins.Text)
		windowStart := index - 20
		if windowStart < 0 {
			windowStart = 0
		}

		// Case 1: Thumb-2 TBB / TBH (inline unsigned byte/halfword table right after the 4-byte instruction).
		if es, isTB := isThumb2TableBranch(ins); isTB {
			table := schema.JumpTable{
				Site:         ins.Address,
				TableAddress: ins.Address + 4,
				EntrySize:    es,
			}
			decode := jumpTableDecode{relative: true, baseAddr: ins.Address + 4, signed: false, shift: 1}
			table.Count = recoverARMCmpBound(instructions, windowStart, index)
			appendResolvedJumpTable(report, artifact, table, decode)
			continue
		}

		// Case 2: ARM32 `ldr pc, [base, idx, lsl #2]`.
		if m := armLdrPCIndexed.FindStringSubmatch(text); m != nil {
			baseReg := strings.ToLower(m[1])
			table := schema.JumpTable{Site: ins.Address, EntrySize: 4}
			decode := jumpTableDecode{relative: false}
			if baseReg == "pc" {
				table.TableAddress = ins.Address + 8
			} else {
				table.TableAddress = resolveARMPCBase(instructions, windowStart, index, baseReg)
			}
			table.Count = recoverARMCmpBound(instructions, windowStart, index)
			appendResolvedJumpTable(report, artifact, table, decode)
			continue
		}

		// Case 3: ARM32 `add pc, rBase, rOff` preceded by `add rBase, pc, #imm` and `ldr rOff, [rBase, rIdx, lsl #2]`.
		if m := armAddPCReg.FindStringSubmatch(text); m != nil {
			r1 := strings.ToLower(m[1])
			r2 := strings.ToLower(m[2])
			// Inline ARM trampoline table: `add pc, pc, rIdx, lsl #2`
			if r1 == "pc" && m[3] != "" {
				if sh, ok := parseUintAuto(m[3]); ok && sh == 2 {
					count := recoverARMCmpBound(instructions, windowStart, index)
					table := schema.JumpTable{Site: ins.Address, TableAddress: ins.Address + 8, EntrySize: 4, Count: count}
					if count > 0 {
						targets := make([]uint64, count)
						for i := 0; i < count; i++ {
							targets[i] = table.TableAddress + uint64(i*4)
						}
						table.Targets = targets
						table.Resolved = true
					} else {
						table.Note = "entry count not recovered"
					}
					report.JumpTables = append(report.JumpTables, table)
					continue
				}
			}
			table := schema.JumpTable{Site: ins.Address}
			decode := jumpTableDecode{relative: true, signed: true}
			if m[3] != "" {
				if sh, ok := parseUintAuto(m[3]); ok && sh <= 8 {
					decode.shift = uint(sh)
				}
			}
			var tableReg string
			for back := index - 1; back >= windowStart; back-- {
				prev := strings.TrimSpace(instructions[back].Text)
				if lm := armLdrRegIndexed.FindStringSubmatch(prev); lm != nil {
					dst := strings.ToLower(lm[2])
					srcBase := strings.ToLower(lm[3])
					if (dst == r2 && srcBase == r1) || (dst == r1 && srcBase == r2) {
						tableReg = srcBase
						switch strings.ToLower(lm[1]) {
						case "ldrb":
							table.EntrySize, decode.signed = 1, false
						case "ldrsb":
							table.EntrySize, decode.signed = 1, true
						case "ldrh":
							table.EntrySize, decode.signed = 2, false
						case "ldrsh":
							table.EntrySize, decode.signed = 2, true
						default:
							table.EntrySize, decode.signed = 4, true
						}
						break
					}
				}
			}
			if tableReg != "" {
				table.TableAddress = resolveARMPCBase(instructions, windowStart, index, tableReg)
				decode.baseAddr = table.TableAddress
				table.Count = recoverARMCmpBound(instructions, windowStart, index)
				appendResolvedJumpTable(report, artifact, table, decode)
			}
		}
	}
}

func resolveARMPCBase(insns []schema.Instruction, start, end int, reg string) uint64 {
	for back := end - 1; back >= start; back-- {
		if m := armAddRegPCImm.FindStringSubmatch(strings.TrimSpace(insns[back].Text)); m != nil {
			if strings.EqualFold(m[1], reg) {
				if imm, ok := parseUintAuto(m[2]); ok {
					// ARM mode PC = instruction address + 8 (Thumb-2 aligned PC + 4).
					pcBase := insns[back].Address + 8
					rawLen := len(strings.ReplaceAll(insns[back].Bytes, " ", "")) / 2
					if rawLen == 2 {
						pcBase = (insns[back].Address + 4) &^ 3
					}
					return pcBase + imm
				}
			}
		}
	}
	return 0
}

func recoverARMCmpBound(insns []schema.Instruction, start, end int) int {
	inclusive := true
	for back := end - 1; back >= start; back-- {
		prev := strings.TrimSpace(insns[back].Text)
		if m := armCondBranch.FindStringSubmatch(prev); m != nil {
			switch strings.ToLower(m[1]) {
			case "hs", "cs", "ge":
				inclusive = false
			case "hi", "gt":
				inclusive = true
			}
			continue
		}
		if m := armCmpImm.FindStringSubmatch(prev); m != nil {
			if bound, ok := parseUintAuto(m[1]); ok && bound < 1<<20 {
				count := int(bound)
				if inclusive {
					count++
				}
				return count
			}
		}
	}
	return 0
}

// fillLoong64JumpTables recovers LoongArch64 jump tables (Go 1.26 PCALAU12I +
// ADDI.D + ALSL.D + LD.D + jr, as well as GCC/Clang PIC LD.W/LDX.W + ADD.D + jr).
func fillLoong64JumpTables(report *schema.Report, artifact *core.Artifact) {
	instructions := report.Instructions
	for index, ins := range instructions {
		mJR := loongJRPattern.FindStringSubmatch(strings.TrimSpace(ins.Text))
		if mJR == nil {
			continue
		}
		jumpReg := strings.ToLower(mJR[1])
		if jumpReg == "" {
			jumpReg = strings.ToLower(mJR[2])
		}
		if jumpReg == "$ra" || jumpReg == "$r1" {
			continue
		}
		regStart := index - 64
		if regStart < 0 {
			regStart = 0
		}
		windowStart := index - 24
		if windowStart < 0 {
			windowStart = 0
		}
		regAddr := make(map[string]uint64, 8)
		regImm := make(map[string]uint64, 8)
		for i := regStart; i < index; i++ {
			cur := instructions[i]
			t := strings.TrimSpace(cur.Text)
			if m := loongPCALAU12I.FindStringSubmatch(t); m != nil {
				if imm, ok := parseIntAuto(m[2]); ok {
					regAddr[strings.ToLower(m[1])] = uint64(int64(cur.Address&^0xfff) + (imm << 12))
				}
			} else if m := loongPCADDU12I.FindStringSubmatch(t); m != nil {
				if imm, ok := parseIntAuto(m[2]); ok {
					regAddr[strings.ToLower(m[1])] = uint64(int64(cur.Address) + (imm << 12))
				}
			} else if m := loongAddiD.FindStringSubmatch(t); m != nil {
				dst, src := strings.ToLower(m[1]), strings.ToLower(m[2])
				if imm, ok := parseIntAuto(m[3]); ok {
					if src == "$zero" || src == "$r0" {
						regImm[dst] = uint64(imm)
					} else if base, okBase := regAddr[src]; okBase {
						regAddr[dst] = uint64(int64(base) + imm)
					}
				}
			} else if m := loongOriImm.FindStringSubmatch(t); m != nil {
				if imm, ok := parseUintAuto(m[2]); ok {
					regImm[strings.ToLower(m[1])] = imm
				}
			}
		}

		var (
			table      = schema.JumpTable{Site: ins.Address}
			decode     jumpTableDecode
			targetReg  = jumpReg
			addrReg    string
			tableReg   string
			loadFound  bool
			boundFound bool
		)
		for back := index - 1; back >= windowStart; back-- {
			prev := strings.TrimSpace(instructions[back].Text)
			if !loadFound {
				if m := loongAddReg.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[1], targetReg) {
					r2, r3 := strings.ToLower(m[2]), strings.ToLower(m[3])
					if addr, ok := regAddr[r2]; ok {
						decode.relative, decode.baseAddr, targetReg = true, addr, r3
						continue
					}
					if addr, ok := regAddr[r3]; ok {
						decode.relative, decode.baseAddr, targetReg = true, addr, r2
						continue
					}
				}
				if m := loongLoad.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[2], targetReg) {
					op := strings.ToLower(m[1])
					addrReg = strings.ToLower(m[3])
					loadFound = true
					switch op {
					case "ld.d", "ldx.d":
						table.EntrySize = 8
						decode.relative = false
					case "ld.w", "ldx.w":
						table.EntrySize = 4
						decode.signed = true
					case "ld.h", "ld.hu", "ldx.hu":
						table.EntrySize = 2
						decode.signed = op == "ld.h"
					case "ld.b", "ld.bu", "ldx.bu":
						table.EntrySize = 1
						decode.signed = op == "ld.b"
					}
					if strings.HasPrefix(op, "ldx.") {
						r4 := strings.ToLower(m[4])
						if addr, ok := regAddr[addrReg]; ok {
							table.TableAddress = addr
						} else if addr, ok := regAddr[r4]; ok {
							table.TableAddress = addr
						}
					} else if addr, ok := regAddr[addrReg]; ok {
						table.TableAddress = addr
					}
					continue
				}
			} else if table.TableAddress == 0 && addrReg != "" {
				if m := loongALSL.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[1], addrReg) {
					r3 := strings.ToLower(m[3])
					if addr, ok := regAddr[r3]; ok {
						tableReg = r3
						table.TableAddress = addr
						continue
					}
				}
				if m := loongAddReg.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[1], addrReg) {
					if addr, ok := regAddr[strings.ToLower(m[2])]; ok {
						table.TableAddress = addr
					} else if addr, ok := regAddr[strings.ToLower(m[3])]; ok {
						table.TableAddress = addr
					}
				}
			}
			if !boundFound {
				if m := loongBranchCmp.FindStringSubmatch(prev); m != nil {
					op := strings.ToLower(m[1])
					r1, r2 := strings.ToLower(m[2]), strings.ToLower(m[3])
					if bound, ok := regImm[r1]; ok && bound < 1<<20 {
						// `BLTU $bound, $idx, default` => valid indices 0..bound (inclusive).
						count := int(bound)
						if op == "bltu" || op == "blt" {
							count++
						}
						table.Count, boundFound = count, true
					} else if bound, ok := regImm[r2]; ok && bound < 1<<20 {
						// `BGEU $idx, $count, default` => valid indices 0..count-1 (exclusive).
						count := int(bound)
						if op == "bltu" || op == "blt" {
							count++
						}
						table.Count, boundFound = count, true
					}
				}
			}
		}
		_ = tableReg
		if loadFound {
			appendResolvedJumpTable(report, artifact, table, decode)
		}
	}
}

// fillRISCVJumpTables recovers RISC-V 64/32 switch jump tables
// (AUIPC/LUI + ADDI, SLLI + ADD + LD/LW/LH/LB + optional ADD + JALR/JR).
func fillRISCVJumpTables(report *schema.Report, artifact *core.Artifact) {
	instructions := report.Instructions
	is64 := artifact.Target.Bits == 64
	for index, ins := range instructions {
		mJ := riscvIndirectJump.FindStringSubmatch(strings.TrimSpace(ins.Text))
		if mJ == nil {
			continue
		}
		jumpReg := strings.ToLower(mJ[1])
		if jumpReg == "" {
			jumpReg = strings.ToLower(mJ[2])
		}
		if jumpReg == "x1" || jumpReg == "ra" {
			continue
		}
		regStart := index - 64
		if regStart < 0 {
			regStart = 0
		}
		windowStart := index - 24
		if windowStart < 0 {
			windowStart = 0
		}
		regAddr := make(map[string]uint64, 8)
		regImm := make(map[string]uint64, 8)
		for i := regStart; i < index; i++ {
			cur := instructions[i]
			t := strings.TrimSpace(cur.Text)
			if m := riscvAUIPC.FindStringSubmatch(t); m != nil {
				if imm, ok := parseIntAuto(m[2]); ok {
					// riscv64asm prints page-shifted immediate if low 12 bits are 0 and |imm|>=4096,
					// or unshifted 20-bit immediate otherwise.
					delta := imm
					if delta != 0 && (delta&0xfff) != 0 {
						delta <<= 12
					}
					regAddr[strings.ToLower(m[1])] = uint64(int64(cur.Address) + delta)
				}
			} else if m := riscvLUI.FindStringSubmatch(t); m != nil {
				if imm, ok := parseIntAuto(m[2]); ok {
					val := imm
					if val != 0 && (val&0xfff) != 0 {
						val <<= 12
					}
					regAddr[strings.ToLower(m[1])] = uint64(val)
				}
			} else if m := riscvADDI.FindStringSubmatch(t); m != nil {
				dst, src := strings.ToLower(m[1]), strings.ToLower(m[2])
				if imm, ok := parseIntAuto(m[3]); ok {
					if src == "x0" || src == "zero" {
						regImm[dst] = uint64(imm)
					} else if base, okBase := regAddr[src]; okBase {
						regAddr[dst] = uint64(int64(base) + imm)
					}
				}
			}
		}

		var (
			table      = schema.JumpTable{Site: ins.Address}
			decode     jumpTableDecode
			targetReg  = jumpReg
			addrReg    string
			loadFound  bool
			boundFound bool
		)
		for back := index - 1; back >= windowStart; back-- {
			prev := strings.TrimSpace(instructions[back].Text)
			if !loadFound {
				if m := riscvADD.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[1], targetReg) {
					r2, r3 := strings.ToLower(m[2]), strings.ToLower(m[3])
					if addr, ok := regAddr[r2]; ok {
						decode.relative, decode.baseAddr, targetReg = true, addr, r3
						continue
					}
					if addr, ok := regAddr[r3]; ok {
						decode.relative, decode.baseAddr, targetReg = true, addr, r2
						continue
					}
				}
				if m := riscvSLLI.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[1], targetReg) {
					if sh, ok := parseUintAuto(m[3]); ok && sh <= 8 {
						decode.shift = uint(sh)
						targetReg = strings.ToLower(m[2])
					}
					continue
				}
				if m := riscvLoad.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[2], targetReg) {
					op := strings.ToLower(m[1])
					off, _ := parseIntAuto(m[3])
					addrReg = strings.ToLower(m[4])
					loadFound = true
					switch op {
					case "ld":
						table.EntrySize, decode.relative = 8, false
					case "lw", "lwu":
						table.EntrySize = 4
						decode.signed = op == "lw"
						if !is64 && !decode.relative {
							decode.relative = false
						}
					case "lh", "lhu":
						table.EntrySize, decode.signed = 2, op == "lh"
					case "lb", "lbu":
						table.EntrySize, decode.signed = 1, op == "lb"
					}
					if base, ok := regAddr[addrReg]; ok {
						table.TableAddress = uint64(int64(base) + off)
					}
					continue
				}
			} else if table.TableAddress == 0 && addrReg != "" {
				if m := riscvADD.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[1], addrReg) {
					if addr, ok := regAddr[strings.ToLower(m[2])]; ok {
						table.TableAddress = addr
					} else if addr, ok := regAddr[strings.ToLower(m[3])]; ok {
						table.TableAddress = addr
					}
				}
			}
			if !boundFound {
				if m := riscvSLTIU.FindStringSubmatch(prev); m != nil {
					if bound, ok := parseUintAuto(m[3]); ok && bound > 0 && bound < 1<<20 {
						table.Count, boundFound = int(bound), true
					}
				} else if m := riscvBranchCmp.FindStringSubmatch(prev); m != nil {
					op := strings.ToLower(m[1])
					r1, r2 := strings.ToLower(m[2]), strings.ToLower(m[3])
					if bound, ok := regImm[r1]; ok && bound < 1<<20 {
						count := int(bound)
						if op == "bltu" || op == "blt" {
							count++
						}
						table.Count, boundFound = count, true
					} else if bound, ok := regImm[r2]; ok && bound < 1<<20 {
						count := int(bound)
						if op == "bltu" || op == "blt" {
							count++
						}
						table.Count, boundFound = count, true
					}
				}
			}
		}
		if loadFound {
			appendResolvedJumpTable(report, artifact, table, decode)
		}
	}
}

// fillMIPSJumpTables recovers MIPS and MIPS64 (LE/BE) switch jump tables
// (LUI + ADDIU/DADDIU/ORI, SLL/DSLL + ADDU/DADDU + LW/LD + optional ADD + JR).
func fillMIPSJumpTables(report *schema.Report, artifact *core.Artifact) {
	instructions := report.Instructions
	for index, ins := range instructions {
		mJR := mipsJR.FindStringSubmatch(strings.TrimSpace(ins.Text))
		if mJR == nil {
			continue
		}
		jumpReg := strings.TrimPrefix(strings.ToLower(mJR[1]), "$")
		if jumpReg == "ra" || jumpReg == "r31" || jumpReg == "31" {
			continue
		}
		regStart := index - 64
		if regStart < 0 {
			regStart = 0
		}
		windowStart := index - 24
		if windowStart < 0 {
			windowStart = 0
		}
		regAddr := make(map[string]uint64, 8)
		regImm := make(map[string]uint64, 8)
		for i := regStart; i < index; i++ {
			t := strings.TrimSpace(instructions[i].Text)
			if m := mipsLUI.FindStringSubmatch(t); m != nil {
				if hi, ok := parseUintAuto(m[2]); ok {
					regAddr[strings.TrimPrefix(strings.ToLower(m[1]), "$")] = hi << 16
				}
			} else if m := mipsAddiuOri.FindStringSubmatch(t); m != nil {
				op := strings.ToLower(m[1])
				dst := strings.TrimPrefix(strings.ToLower(m[2]), "$")
				src := strings.TrimPrefix(strings.ToLower(m[3]), "$")
				if imm, ok := parseIntAuto(m[4]); ok {
					if src == "zero" || src == "r0" || src == "0" {
						regImm[dst] = uint64(imm)
					} else if base, okBase := regAddr[src]; okBase {
						if op == "ori" {
							regAddr[dst] = base | (uint64(imm) & 0xffff)
						} else {
							regAddr[dst] = uint64(int64(base) + int64(int16(imm)))
						}
					}
				}
			}
		}

		var (
			table      = schema.JumpTable{Site: ins.Address}
			decode     jumpTableDecode
			targetReg  = jumpReg
			addrReg    string
			loadFound  bool
			boundFound bool
		)
		for back := index - 1; back >= windowStart; back-- {
			prev := strings.TrimSpace(instructions[back].Text)
			if !loadFound {
				if m := mipsAddReg.FindStringSubmatch(prev); m != nil && strings.TrimPrefix(strings.ToLower(m[2]), "$") == targetReg {
					r3 := strings.TrimPrefix(strings.ToLower(m[3]), "$")
					r4 := strings.TrimPrefix(strings.ToLower(m[4]), "$")
					if addr, ok := regAddr[r3]; ok {
						decode.relative, decode.baseAddr, targetReg = true, addr, r4
						continue
					}
					if addr, ok := regAddr[r4]; ok {
						decode.relative, decode.baseAddr, targetReg = true, addr, r3
						continue
					}
				}
				if m := mipsLoad.FindStringSubmatch(prev); m != nil && strings.TrimPrefix(strings.ToLower(m[2]), "$") == targetReg {
					op := strings.ToLower(m[1])
					off, _ := parseIntAuto(m[3])
					addrReg = strings.TrimPrefix(strings.ToLower(m[4]), "$")
					loadFound = true
					switch op {
					case "ld":
						table.EntrySize, decode.relative = 8, false
					case "lw":
						table.EntrySize = 4
						decode.signed = decode.relative
					case "lh", "lhu":
						table.EntrySize, decode.signed = 2, op == "lh"
					case "lb", "lbu":
						table.EntrySize, decode.signed = 1, op == "lb"
					}
					if base, ok := regAddr[addrReg]; ok {
						table.TableAddress = uint64(int64(base) + off)
					}
					continue
				}
			} else if table.TableAddress == 0 && addrReg != "" {
				if m := mipsAddReg.FindStringSubmatch(prev); m != nil && strings.TrimPrefix(strings.ToLower(m[2]), "$") == addrReg {
					r3 := strings.TrimPrefix(strings.ToLower(m[3]), "$")
					r4 := strings.TrimPrefix(strings.ToLower(m[4]), "$")
					if addr, ok := regAddr[r3]; ok {
						table.TableAddress = addr
					} else if addr, ok := regAddr[r4]; ok {
						table.TableAddress = addr
					}
				}
			}
			if !boundFound {
				if m := mipsSLTIU.FindStringSubmatch(prev); m != nil {
					if bound, ok := parseUintAuto(m[3]); ok && bound > 0 && bound < 1<<20 {
						table.Count, boundFound = int(bound), true
					}
				} else if m := mipsSLTU.FindStringSubmatch(prev); m != nil {
					r2 := strings.TrimPrefix(strings.ToLower(m[2]), "$")
					r3 := strings.TrimPrefix(strings.ToLower(m[3]), "$")
					if bound, ok := regImm[r2]; ok && bound < 1<<20 {
						table.Count, boundFound = int(bound)+1, true
					} else if bound, ok := regImm[r3]; ok && bound < 1<<20 {
						table.Count, boundFound = int(bound), true
					}
				}
			}
		}
		if loadFound {
			appendResolvedJumpTable(report, artifact, table, decode)
		}
	}
}

// fillPPCJumpTables recovers PowerPC 64/32 (LE/BE) switch jump tables
// (ADDIS/LIS + ADDI, LWAX/LWZX/LDX + optional ADD + MTCTR + BCTR).
func fillPPCJumpTables(report *schema.Report, artifact *core.Artifact) {
	instructions := report.Instructions
	for index, ins := range instructions {
		if !ppcBCTR.MatchString(strings.TrimSpace(ins.Text)) {
			continue
		}
		regStart := index - 64
		if regStart < 0 {
			regStart = 0
		}
		windowStart := index - 24
		if windowStart < 0 {
			windowStart = 0
		}
		regAddr := make(map[string]uint64, 8)
		for i := regStart; i < index; i++ {
			t := strings.TrimSpace(instructions[i].Text)
			if m := ppcADDIS.FindStringSubmatch(t); m != nil {
				if m[1] != "" {
					dst, src := strings.ToLower(m[1]), strings.ToLower(m[2])
					if imm, ok := parseIntAuto(m[3]); ok {
						if src == "0" || src == "r0" {
							regAddr[dst] = uint64(imm << 16)
						} else if base, okBase := regAddr[src]; okBase {
							regAddr[dst] = uint64(int64(base) + (imm << 16))
						}
					}
				} else if m[4] != "" {
					if imm, ok := parseIntAuto(m[5]); ok {
						regAddr[strings.ToLower(m[4])] = uint64(imm << 16)
					}
				}
			} else if m := ppcADDI.FindStringSubmatch(t); m != nil {
				dst, src := strings.ToLower(m[1]), strings.ToLower(m[2])
				if imm, ok := parseIntAuto(m[3]); ok {
					if base, okBase := regAddr[src]; okBase {
						regAddr[dst] = uint64(int64(base) + int64(int16(imm)))
					}
				}
			}
		}

		var (
			table      = schema.JumpTable{Site: ins.Address}
			decode     jumpTableDecode
			targetReg  string
			loadFound  bool
			inclusive  = true
			boundFound bool
		)
		for back := index - 1; back >= windowStart; back-- {
			prev := strings.TrimSpace(instructions[back].Text)
			if targetReg == "" {
				if m := ppcMTCTR.FindStringSubmatch(prev); m != nil {
					targetReg = strings.ToLower(m[1])
					if targetReg == "" {
						targetReg = strings.ToLower(m[2])
					}
					continue
				}
				continue
			}
			if !loadFound {
				if m := ppcAddReg.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[1], targetReg) {
					r2, r3 := strings.ToLower(m[2]), strings.ToLower(m[3])
					if addr, ok := regAddr[r2]; ok {
						decode.relative, decode.baseAddr, targetReg = true, addr, r3
						continue
					}
					if addr, ok := regAddr[r3]; ok {
						decode.relative, decode.baseAddr, targetReg = true, addr, r2
						continue
					}
				}
				if m := ppcLoadIndexed.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[2], targetReg) {
					op := strings.ToLower(m[1])
					r3, r4 := strings.ToLower(m[3]), strings.ToLower(m[4])
					loadFound = true
					switch op {
					case "ldx":
						table.EntrySize, decode.relative = 8, false
					case "lwax":
						table.EntrySize, decode.signed = 4, true
					case "lwzx":
						table.EntrySize, decode.signed = 4, false
					case "lhax", "lhzx":
						table.EntrySize, decode.signed = 2, op == "lhax"
					case "lbzx":
						table.EntrySize, decode.signed = 1, false
					}
					if addr, ok := regAddr[r3]; ok {
						table.TableAddress = addr
					} else if addr, ok := regAddr[r4]; ok {
						table.TableAddress = addr
					}
					continue
				}
			}
			if m := ppcBranchCond.FindStringSubmatch(prev); m != nil {
				cc := strings.ToLower(m[1])
				if cc == "" {
					cc = strings.ToLower(m[2])
				}
				if cc == "ge" {
					inclusive = false
				} else if cc == "gt" {
					inclusive = true
				}
				continue
			}
			if !boundFound {
				if m := ppcCmpImm.FindStringSubmatch(prev); m != nil {
					if bound, ok := parseUintAuto(m[3]); ok && bound < 1<<20 {
						count := int(bound)
						if inclusive {
							count++
						}
						table.Count, boundFound = count, true
					}
				}
			}
		}
		if loadFound {
			appendResolvedJumpTable(report, artifact, table, decode)
		}
	}
}

// fillS390XJumpTables recovers IBM s390x switch jump tables
// (LARL + SLLG + LGF/LG + optional AGR + BR).
func fillS390XJumpTables(report *schema.Report, artifact *core.Artifact) {
	instructions := report.Instructions
	for index, ins := range instructions {
		mBR := s390BR.FindStringSubmatch(strings.TrimSpace(ins.Text))
		if mBR == nil {
			continue
		}
		jumpReg := strings.ToLower(mBR[1])
		if jumpReg == "r14" {
			continue
		}
		regStart := index - 64
		if regStart < 0 {
			regStart = 0
		}
		windowStart := index - 24
		if windowStart < 0 {
			windowStart = 0
		}
		regAddr := make(map[string]uint64, 8)
		for i := regStart; i < index; i++ {
			t := strings.TrimSpace(instructions[i].Text)
			if m := s390LARL.FindStringSubmatch(t); m != nil {
				if addr, ok := parseUintAuto(m[2]); ok {
					regAddr[strings.ToLower(m[1])] = addr
				}
			}
		}

		var (
			table      = schema.JumpTable{Site: ins.Address}
			decode     jumpTableDecode
			targetReg  = jumpReg
			loadFound  bool
			inclusive  = true
			boundFound bool
		)
		for back := index - 1; back >= windowStart; back-- {
			prev := strings.TrimSpace(instructions[back].Text)
			if !loadFound {
				if m := s390AddReg.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[2], targetReg) {
					r3 := strings.ToLower(m[3])
					r4 := strings.ToLower(m[4])
					if r4 == "" {
						// 2-operand `agr %rT, %rBase`
						if addr, ok := regAddr[r3]; ok {
							decode.relative, decode.baseAddr = true, addr
							continue
						}
					} else {
						// 3-operand `agrk %rT, %rA, %rB`
						if addr, ok := regAddr[r3]; ok {
							decode.relative, decode.baseAddr, targetReg = true, addr, r4
							continue
						}
						if addr, ok := regAddr[r4]; ok {
							decode.relative, decode.baseAddr, targetReg = true, addr, r3
							continue
						}
					}
				}
				if m := s390LoadIdx.FindStringSubmatch(prev); m != nil && strings.EqualFold(m[2], targetReg) {
					op := strings.ToLower(m[1])
					off, _ := parseIntAuto(m[3])
					rIdx, rBase := strings.ToLower(m[4]), strings.ToLower(m[5])
					loadFound = true
					switch op {
					case "lg":
						table.EntrySize, decode.relative = 8, false
					case "lgf", "l":
						table.EntrySize, decode.signed = 4, true
					case "lgh", "llgh":
						table.EntrySize, decode.signed = 2, op == "lgh"
					case "llgc":
						table.EntrySize, decode.signed = 1, false
					}
					if addr, ok := regAddr[rBase]; ok {
						table.TableAddress = uint64(int64(addr) + off)
					} else if addr, ok := regAddr[rIdx]; ok {
						table.TableAddress = uint64(int64(addr) + off)
					}
					continue
				}
			}
			if !boundFound {
				if m := s390CmpBranchImm.FindStringSubmatch(prev); m != nil {
					op := strings.ToLower(m[1])
					if bound, ok := parseUintAuto(m[3]); ok && bound < 1<<20 {
						count := int(bound)
						if !strings.HasSuffix(op, "he") {
							count++
						}
						table.Count, boundFound = count, true
					}
					continue
				}
				if m := s390CondJump.FindStringSubmatch(prev); m != nil {
					if strings.EqualFold(m[1], "he") {
						inclusive = false
					} else if strings.EqualFold(m[1], "h") {
						inclusive = true
					}
					continue
				}
				if m := s390CmpImm.FindStringSubmatch(prev); m != nil {
					if bound, ok := parseUintAuto(m[3]); ok && bound < 1<<20 {
						count := int(bound)
						if inclusive {
							count++
						}
						table.Count, boundFound = count, true
					}
				}
			}
		}
		if loadFound {
			appendResolvedJumpTable(report, artifact, table, decode)
		}
	}
}
