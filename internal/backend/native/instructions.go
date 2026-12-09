package native

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/core/asm2lowir"

	"github.com/yaklang/reify/schema"
)

var branchOperand = regexp.MustCompile(`(?i)^(call|jmp|j[a-z]{1,3})\s+([^,\s;]+)`)

// fillInstructions turns the rendered assembly text into the structured
// instructions[] array. The text renderer stays the source of truth for
// formatting; this parser only splits its fixed address/bytes/text columns.
func fillInstructions(report *schema.Report, artifact *core.Artifact, text, annotate string, annotateOnly bool) {
	if report == nil || text == "" {
		return
	}
	selected := make(map[string]bool)
	for _, item := range strings.Split(annotate, ",") {
		item = strings.ToLower(strings.TrimSpace(item))
		if item != "" {
			selected[item] = true
		}
	}
	if len(selected) == 0 {
		selected["calls"] = true
	}
	names := instructionNames(report)
	symbols := make(map[uint64]coreSymbol, len(artifactSymbols(artifact)))
	for _, item := range artifactSymbols(artifact) {
		symbols[item.Address] = item
	}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.HasPrefix(strings.ToLower(fields[0]), "0x") {
			continue
		}
		address, err := strconv.ParseUint(fields[0][2:], 16, 64)
		if err != nil {
			continue
		}
		index := 1
		bytes := make([]string, 0, 8)
		for index < len(fields) && len(fields[index]) == 2 && isHex(fields[index]) {
			bytes = append(bytes, fields[index])
			index++
		}
		if len(bytes) == 0 {
			continue
		}
		text := strings.TrimSpace(strings.Join(fields[index:], " "))
		instruction := schema.Instruction{Address: address, Bytes: strings.Join(bytes, " "), Text: text}
		if artifact != nil && artifact.Image != nil {
			if section, ok := artifact.Image.SectionAt(address); ok && address >= section.VirtualAddress {
				instruction.FileOffset = section.FileOffset + (address - section.VirtualAddress)
			}
		}
		if target, ok := ripTargetAddress(instruction, text); ok {
			instruction.TargetAddress = target
			instruction.TargetKind = "data"
			for _, item := range artifactSymbols(artifact) {
				if item.Address == target {
					instruction.Target = item.Name
					instruction.TargetKind = "symbol"
					break
				}
			}
			if selected["strings"] && artifact != nil {
				if value, ok := artifact.StringAt(target, 80); ok && value != "" {
					instruction.String = value
					instruction.Annotations = append(instruction.Annotations, "string:"+strconv.Quote(value))
				}
			}
		}
		if match := branchOperand.FindStringSubmatch(text); match != nil {
			operand := strings.Trim(match[2], "[]()")
			instruction.TargetKind = strings.ToLower(match[1])
			switch {
			case strings.HasPrefix(operand, "0x") && !strings.Contains(text, "ptr ["):
				if target, err := strconv.ParseUint(operand[2:], 16, 64); err == nil {
					instruction.TargetAddress = target
					instruction.Target = operand
					if name := names[target]; name != "" {
						instruction.Target = name
					}
					if instruction.Target != "" && strings.HasPrefix(strings.ToLower(match[1]), "call") {
						instruction.Call = instruction.Target
						if selected["calls"] {
							instruction.Annotations = append(instruction.Annotations, "call:"+instruction.Target)
						}
					}
					if selected["strings"] && artifact != nil {
						if value, ok := artifact.StringAt(target, 80); ok && value != "" {
							instruction.String = value
							instruction.Annotations = append(instruction.Annotations, "string:"+strconv.Quote(value))
						}
					}
				}
			case strings.Contains(text, "[rip+"):
				if name, target, ok := indirectImport(artifact, instruction, text); ok {
					instruction.Target = name
					instruction.TargetAddress = target
					instruction.TargetKind = "import"
					if selected["imports"] {
						instruction.Annotations = append(instruction.Annotations, "relocation:"+name)
					}
				}
			case operand != "" && !strings.Contains(text, "ptr [") && !strings.ContainsAny(operand, "[]+*"):
				instruction.Target = operand
			}
		}
		if annotateOnly && len(instruction.Annotations) == 0 {
			continue
		}
		report.Instructions = append(report.Instructions, instruction)
	}
	fillInstructionFunctions(report, artifact)
}

// fillAnnotationOnly replaces assembly text with one annotation row per hit.
// The instructions still carry address and function so a caller can join them
// back to disassembly, but no unannotated instruction is emitted.
func fillAnnotationOnly(report *schema.Report) {
	if report == nil {
		return
	}
	rows := make([]schema.Instruction, 0, len(report.Instructions))
	lines := make([]string, 0, len(report.Instructions))
	for _, instruction := range report.Instructions {
		if len(instruction.Annotations) == 0 {
			continue
		}
		parts := make([]string, 0, len(instruction.Annotations)+2)
		parts = append(parts, fmt.Sprintf("0x%x", instruction.Address))
		if instruction.FunctionName != "" {
			parts = append(parts, instruction.FunctionName)
		}
		parts = append(parts, instruction.Annotations...)
		lines = append(lines, strings.Join(parts, "\t"))
		instruction.Text = ""
		instruction.Bytes = ""
		rows = append(rows, instruction)
	}
	report.Instructions = rows
	report.Disassembly = strings.Join(lines, "\n")
}

func fillInstructionFunctions(report *schema.Report, artifact *core.Artifact) {
	if report == nil || artifact == nil || len(report.Instructions) == 0 {
		return
	}
	boundaries, _, err := asm2lowir.Discover(artifact, asm2lowir.WithAll())
	if err != nil || len(boundaries) == 0 {
		return
	}
	sort.Slice(boundaries, func(i, j int) bool { return boundaries[i].Address < boundaries[j].Address })
	for index := range report.Instructions {
		instruction := &report.Instructions[index]
		pos := sort.Search(len(boundaries), func(i int) bool { return boundaries[i].Address > instruction.Address })
		for candidate := pos - 1; candidate >= 0; candidate-- {
			boundary := boundaries[candidate]
			if boundary.Size == 0 || instruction.Address >= boundary.Address+boundary.Size {
				break
			}
			name := boundary.Name
			if name == "" {
				name = fmt.Sprintf("sub_0x%x", boundary.Address)
			}
			instruction.Function = boundary.Address
			instruction.FunctionName = name
			break
		}
	}
}

func ripTargetAddress(instruction schema.Instruction, text string) (uint64, bool) {
	index := strings.Index(text, "[rip")
	if index < 0 {
		return 0, false
	}
	rest := text[index+len("[rip"):]
	end := strings.IndexAny(rest, "]")
	if end < 0 {
		return 0, false
	}
	disp, err := parseRIPDisplacement(strings.TrimSpace(rest[:end]))
	if err != nil {
		return 0, false
	}
	length := uint64(len(strings.ReplaceAll(instruction.Bytes, " ", "")) / 2)
	return uint64(int64(instruction.Address+length) + disp), true
}

func indirectImport(artifact *core.Artifact, instruction schema.Instruction, text string) (string, uint64, bool) {
	if artifact == nil || artifact.Image == nil {
		return "", 0, false
	}
	index := strings.Index(text, "[rip+")
	if index < 0 {
		return "", 0, false
	}
	rest := text[index+len("[rip+"):]
	end := strings.IndexAny(rest, "]")
	if end < 0 {
		return "", 0, false
	}
	disp, err := strconv.ParseInt(strings.TrimSpace(rest[:end]), 0, 64)
	if err != nil {
		return "", 0, false
	}
	slot := uint64(int64(instruction.Address+uint64(len(strings.Fields(instruction.Bytes)))) + disp)
	for _, relocation := range artifact.Image.Relocations {
		if relocation.Address != slot {
			continue
		}
		name := relocation.Symbol
		if name == "" && relocation.Value != 0 {
			for _, item := range artifact.Image.Symbols {
				if item.Address == relocation.Value {
					name = item.Name
					break
				}
			}
		}
		if name != "" {
			return name, relocation.Value, true
		}
	}
	return "", 0, false
}

func instructionNames(report *schema.Report) map[uint64]string {
	names := make(map[uint64]string, len(report.CallTargets)+len(report.Functions)+len(report.Symbols))
	for raw, name := range report.CallTargets {
		if value, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(raw), "0x"), 16, 64); err == nil && name != "" {
			names[value] = name
		}
	}
	for _, function := range report.Functions {
		if function.Address != 0 {
			name := function.Name
			if name == "" {
				name = "sub_0x" + strconv.FormatUint(function.Address, 16)
			}
			names[function.Address] = name
		}
	}
	for _, symbol := range report.Symbols {
		if symbol.Address != 0 && symbol.Name != "" {
			if _, ok := names[symbol.Address]; !ok {
				names[symbol.Address] = symbol.Name
			}
		}
	}
	return names
}

type coreSymbol struct {
	Address  uint64
	Name     string
	Imported bool
}

func artifactSymbols(artifact *core.Artifact) []coreSymbol {
	if artifact == nil || artifact.Image == nil {
		return nil
	}
	result := make([]coreSymbol, 0, len(artifact.Image.Symbols))
	for _, item := range artifact.Image.Symbols {
		result = append(result, coreSymbol{Address: item.Address, Name: item.Name, Imported: item.Imported})
	}
	return result
}

func isHex(value string) bool {
	for _, char := range value {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f') || (char >= 'A' && char <= 'F')) {
			return false
		}
	}
	return true
}

func parseRIPDisplacement(raw string) (int64, error) {
	value, err := strconv.ParseUint(strings.TrimPrefix(raw, "+"), 0, 64)
	if err != nil {
		return 0, err
	}
	if value > 0x7fffffff {
		return int64(int32(uint32(value))), nil
	}
	return int64(value), nil
}
