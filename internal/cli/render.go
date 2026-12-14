package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/yaklang/reify/schema"
)

func renderDetect(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	fmt.Fprintf(w, "Input: %s\n", report.Input.Path)
	fmt.Fprintf(w, "Size: %d bytes\n", report.Input.Size)
	fmt.Fprintf(w, "Kind: %s (%s)\n", report.Kind, report.Format)
	fmt.Fprintf(w, "Backend: %s\n", report.Backend)
	if report.Arch != "" {
		order := report.ByteOrder
		if order == "" {
			order = "unknown"
		}
		fmt.Fprintf(w, "Arch: %s, %d-bit, %s-endian\n", report.Arch, report.Bits, order)
	}
	if report.OS != "" {
		fmt.Fprintf(w, "OS: %s\n", report.OS)
	}
	if report.Stripped != nil {
		fmt.Fprintf(w, "Stripped: %t\n", *report.Stripped)
	}
	if report.Interpreter != nil {
		name := *report.Interpreter
		if name == "" {
			name = "(none)"
		}
		fmt.Fprintf(w, "Interpreter: %s\n", name)
	}
	if report.Language != "" {
		fmt.Fprintf(w, "Language: %s\n", report.Language)
	}
	if report.Stats != nil {
		if report.Stats.SymbolsTotal > 0 {
			fmt.Fprintf(w, "Symbols: %d", report.Stats.SymbolsTotal)
			if report.Stats.TruncatedSymbols > 0 {
				fmt.Fprintf(w, " (%d shown)", len(report.Symbols))
			}
			fmt.Fprintln(w)
		}
		if report.Stats.FunctionsTotal > 0 {
			fmt.Fprintf(w, "Functions: %d\n", report.Stats.FunctionsTotal)
		}
		if report.Stats.ClassesTotal > 0 {
			fmt.Fprintf(w, "Classes: %d\n", report.Stats.ClassesTotal)
		}
		if report.Stats.Sections > 0 {
			fmt.Fprintf(w, "Sections: %d\n", report.Stats.Sections)
		}
	}
	for _, diagnostic := range report.Diagnostics {
		fmt.Fprintf(w, "%s [%s]: %s\n", strings.ToUpper(diagnostic.Severity), diagnostic.Code, diagnostic.Message)
	}
}

func renderStructs(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "STRUCT\tSIZE\tFIELDS\tMEMBERS\tHITS\tCONFIDENCE")
	for _, candidate := range report.Structs {
		shape := make([]string, 0, len(candidate.Fields))
		for _, field := range candidate.Fields {
			shape = append(shape, fmt.Sprintf("%d:%s(%d)", field.Offset, field.Kind, field.Size))
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\t%d\t%d\t%.2f\n",
			candidate.Name, candidate.Size, strings.Join(shape, ","), len(candidate.Members), candidate.Hits, candidate.Confidence)
	}
	_ = tw.Flush()
	if len(report.Structs) == 0 {
		fmt.Fprintln(w, "no structures recovered")
	}
	for _, diagnostic := range report.Diagnostics {
		if diagnostic.Severity == "error" {
			continue
		}
		fmt.Fprintf(w, "%s [%s]: %s\n", strings.ToUpper(diagnostic.Severity), diagnostic.Code, diagnostic.Message)
	}
}

func renderLift(report *schema.Report, w io.Writer, mode string) {
	if report == nil {
		return
	}
	switch mode {
	case "all":
		writeSection(w, "asm", report.Disassembly)
		writeSection(w, "lowir", report.LowIR)
		writeSection(w, "ssair", report.SSAIR)
		writeSection(w, "source", report.Source)
	case "asm":
		writeSection(w, "asm", annotateInstructionAnnotations(annotateDisassembly(report.Disassembly, report), report))
	case "lowir":
		writeSection(w, "lowir", report.LowIR)
	case "ssair":
		writeSection(w, "ssair", report.SSAIR)
	case "source":
		// The source form is valid C. A section header or a stats footer would
		// make the first and last lines uncompilable, so this mode prints the
		// unit alone.
		_, _ = io.WriteString(w, report.Source)
		if report.Source != "" && !strings.HasSuffix(report.Source, "\n") {
			_, _ = io.WriteString(w, "\n")
		}
		return
	}
	if report.Stats != nil {
		if report.Stats.LowIRFunctions > 0 {
			fmt.Fprintf(w, "Functions: %d\n", report.Stats.LowIRFunctions)
		}
		if report.Stats.LowIRBlocks > 0 {
			fmt.Fprintf(w, "Blocks: %d\n", report.Stats.LowIRBlocks)
		}
		if report.Stats.Instructions > 0 {
			fmt.Fprintf(w, "Instructions: %d\n", report.Stats.Instructions)
		}
		if report.Stats.LowIRValues > 0 {
			fmt.Fprintf(w, "Values: %d\n", report.Stats.LowIRValues)
		}
	}
	if len(report.Diagnostics) > 0 {
		fmt.Fprintf(w, "Diagnostics: %d\n", len(report.Diagnostics))
	}
}

func writeSection(w io.Writer, name, text string) {
	if text == "" {
		return
	}
	fmt.Fprintf(w, "===== %s =====\n", name)
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	fmt.Fprint(w, text)
}

var disasmAddress = regexp.MustCompile(`\b0x[0-9a-fA-F]+\b`)

// annotateInstructionAnnotations appends the structured target annotations
// (import, string, relocation) to the matching text line. Text output keeps the
// same evidence as JSON instructions[] without changing the raw report.
func annotateInstructionAnnotations(text string, report *schema.Report) string {
	if text == "" || report == nil || len(report.Instructions) == 0 {
		return text
	}
	annotations := make(map[uint64][]string, len(report.Instructions))
	for _, instruction := range report.Instructions {
		if len(instruction.Annotations) == 0 {
			continue
		}
		annotations[instruction.Address] = instruction.Annotations
	}
	if len(annotations) == 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(trimmed, "0x") {
			continue
		}
		end := strings.IndexAny(trimmed, " \t")
		if end < 0 {
			continue
		}
		address, err := strconv.ParseUint(trimmed[2:end], 16, 64)
		if err != nil {
			continue
		}
		if values := annotations[address]; len(values) > 0 {
			// An annotation-only body already carries the values in the text.
			if strings.Contains(line, strings.Join(values, " ")) {
				continue
			}
			lines[index] = line + "  ; " + strings.Join(values, " ")
		}
	}
	return strings.Join(lines, "\n")
}

func annotateResolvedTargets(text string, report *schema.Report) string {
	targets := make(map[uint64]uint64, len(report.Instructions))
	for _, instruction := range report.Instructions {
		if instruction.TargetAddress != 0 {
			targets[instruction.Address] = instruction.TargetAddress
		}
	}
	if len(targets) == 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(trimmed, "0x") {
			continue
		}
		end := strings.IndexAny(trimmed, " \t")
		if end < 0 {
			continue
		}
		address, err := strconv.ParseUint(trimmed[2:end], 16, 64)
		if err != nil {
			continue
		}
		if target := targets[address]; target != 0 {
			lines[index] = line + fmt.Sprintf("  ; target=0x%x", target)
		}
	}
	return strings.Join(lines, "\n")
}

func renderDisasm(report *schema.Report, w io.Writer, offset, limit int) {
	if report == nil {
		return
	}
	text := annotateInstructionAnnotations(annotateDisassembly(report.Disassembly, report), report)
	if report.ResolveTargets {
		text = annotateResolvedTargets(text, report)
	}
	body, shown, total := pageText(text, offset, limit)
	if body != "" {
		fmt.Fprint(w, body)
		if !strings.HasSuffix(body, "\n") {
			fmt.Fprintln(w)
		}
	}
	instructions := 0
	if report.Stats != nil {
		instructions = report.Stats.Instructions
	}
	if instructions == 0 && total == 0 {
		return
	}
	if shown < total {
		fmt.Fprintf(w, "Instructions: %d of %d\n", shown, total)
		return
	}
	fmt.Fprintf(w, "Instructions: %d\n", instructions)
}

// annotateDisassembly replaces absolute targets with recovered function and
// symbol names. The raw address stays in the JSON report.
func annotateDisassembly(text string, report *schema.Report) string {
	if report == nil || text == "" {
		return text
	}
	names := make(map[uint64]string, len(report.CallTargets)+len(report.Functions)+len(report.Symbols))
	for address, name := range report.CallTargets {
		value, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(address), "0x"), 16, 64)
		if err == nil && name != "" {
			names[value] = name
		}
	}
	for _, function := range report.Functions {
		if function.Address == 0 {
			continue
		}
		name := function.Name
		if name == "" {
			name = fmt.Sprintf("sub_0x%x", function.Address)
		}
		names[function.Address] = name
	}
	for _, symbol := range report.Symbols {
		if symbol.Address == 0 || symbol.Name == "" {
			continue
		}
		if _, exists := names[symbol.Address]; !exists {
			names[symbol.Address] = symbol.Name
		}
	}
	replace := func(text string) string {
		return disasmAddress.ReplaceAllStringFunc(text, func(raw string) string {
			value, err := strconv.ParseUint(raw[2:], 16, 64)
			if err != nil {
				return raw
			}
			if name, ok := names[value]; ok {
				return name
			}
			return raw
		})
	}
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		// A "; function NAME (0xADDR)" header keeps its literal address.
		if strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.HasPrefix(trimmed, "0x") {
			lines[index] = replace(line)
			continue
		}
		// Keep the address column. Only operands may carry a call target.
		offset := strings.IndexAny(line, " \t")
		if offset < 0 {
			lines[index] = replace(line)
			continue
		}
		lines[index] = line[:offset] + replace(line[offset:])
	}
	return strings.Join(lines, "\n")
}

func renderJava(report *schema.Report, w io.Writer, verbose bool) {
	if report == nil || report.Java == nil {
		return
	}
	if report.Java.Source != "" {
		fmt.Fprint(w, report.Java.Source)
		if !strings.HasSuffix(report.Java.Source, "\n") {
			fmt.Fprintln(w)
		}
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if verbose {
		for _, class := range report.Java.Classes {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", class.Name, classKind(class), strings.Join(class.AccessFlags, ","))
			for _, field := range class.Fields {
				fmt.Fprintf(tw, "  FIELD\t%s\t%s\t%s\n", field.Name, field.Descriptor, strings.Join(field.AccessFlags, ","))
			}
			for _, method := range class.Methods {
				fmt.Fprintf(tw, "  METHOD\t%s\t%s\t%s\n", method.Name, method.Descriptor, strings.Join(method.AccessFlags, ","))
			}
		}
	} else {
		fmt.Fprintln(tw, "CLASS\tKIND\tSUPER\tMETHODS\tFIELDS")
		for _, class := range report.Java.Classes {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\n", class.Name, classKind(class), class.Super, len(class.Methods), len(class.Fields))
		}
	}
	_ = tw.Flush()
	if len(report.Java.Classes) == 0 {
		fmt.Fprintln(w, "no classes parsed")
	}
	if report.Java.TotalClasses > 0 {
		fmt.Fprintf(w, "Classes: %d (shown %d)\n", report.Java.TotalClasses, len(report.Java.Classes))
	}
}

func classKind(class schema.JavaClass) string {
	for _, flag := range class.AccessFlags {
		switch flag {
		case "interface":
			return "interface"
		case "enum":
			return "enum"
		case "annotation":
			return "annotation"
		}
	}
	return "class"
}

func renderFunctions(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	if report.CountOnly {
		fmt.Fprintf(w, "FDEs: %d\n", report.Count)
		return
	}
	if len(report.FDEs) > 0 {
		tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "PC_BEGIN\tPC_RANGE")
		for _, fde := range report.FDEs {
			fmt.Fprintf(tw, "0x%x\t0x%x\n", fde.PCBegin, fde.PCRange)
		}
		_ = tw.Flush()
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ADDRESS\tSIZE\tSOURCE\tTRUSTED\tNAME")
	for _, function := range report.Functions {
		name := function.Name
		if name == "" {
			name = fmt.Sprintf("sub_0x%x", function.Address)
		}
		fmt.Fprintf(tw, "0x%x\t0x%x\t%s\t%v\t%s\n", function.Address, function.Size, function.Source, function.Trusted, name)
	}
	_ = tw.Flush()
	if report.Stats != nil {
		fmt.Fprintf(w, "Functions: %d", report.Stats.FunctionsTotal)
		if report.Stats.TruncatedFunctions > 0 {
			fmt.Fprintf(w, " (%d shown; pass --limit -1 for all %d)", len(report.Functions), report.Stats.FunctionsTotal)
		}
		fmt.Fprintln(w)
		if report.Stats.Boundaries != nil {
			stats := report.Stats.Boundaries
			fmt.Fprintf(w, "Boundaries: symbol=%d eh_frame=%d function_start=%d init_array=%d plt=%d entry=%d call_target=%d scan=%d duplicates=%d\n",
				stats.Symbol, stats.EHFrame, stats.FunctionStart, stats.InitArray, stats.PLT, stats.Entry, stats.Call, stats.Scan, stats.Duplicates)
		}
	}
}

func renderSections(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tVADDR\tOFFSET\tFILE_SIZE\tSIZE\tMEM_SIZE\tFLAGS\tEXEC\tWRITE")
	for _, section := range report.Sections {
		fmt.Fprintf(tw, "%s\t0x%x\t0x%x\t0x%x\t0x%x\t0x%x\t%s\t%v\t%v\n",
			section.Name, section.VirtualAddress, section.FileOffset, section.FileSize,
			section.Size, section.MemorySize, strings.Join(section.Flags, ","), section.Executable, section.Writable)
	}
	_ = tw.Flush()
	fmt.Fprintf(w, "Sections: %d\n", len(report.Sections))
}

func renderXref(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "FROM\tTO\tREF_TYPE\tKIND\tSECTION\tFUNCTION\tCONFIDENCE\tINSTRUCTION")
	for _, ref := range report.Xrefs {
		name := ref.FunctionName
		if name == "" {
			name = fmt.Sprintf("0x%x", ref.Function)
		}
		from := ref.FromAddress
		if from == 0 {
			from = ref.From
		}
		fmt.Fprintf(tw, "0x%x\t0x%x\t%s\t%s\t%s\t%s\t%s\t%s\n",
			from, ref.To, ref.RefType, ref.Kind, ref.Section, name, ref.Confidence, ref.Instruction)
	}
	_ = tw.Flush()
	fmt.Fprintf(w, "Xrefs: %d\n", len(report.Xrefs))
}

func renderConstants(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ADDRESS\tSECTION\tKIND\tSIZE\tPREVIEW\tGROUP")
	for _, match := range report.Constants {
		fmt.Fprintf(tw, "0x%x\t%s\t%s\t%d\t%s\t%s\n",
			match.Address, match.Section, match.Kind, match.Size, match.Preview, match.SameValueGroup)
	}
	_ = tw.Flush()
	if report.ConstantGroup != "" {
		fmt.Fprintf(w, "Constants: %d (group %s, count %d)\n", len(report.Constants), report.ConstantGroup, report.ConstantGroupCount)
	} else {
		fmt.Fprintf(w, "Constants: %d (%d value groups)\n", len(report.Constants), report.ConstantGroupCount)
	}
	if report.ConstantError != nil {
		fmt.Fprintf(w, "Error [%s]: %s\n", report.ConstantError.Code, report.ConstantError.Message)
	}
}

func renderExtract(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	items := report.Extracts
	if len(items) == 0 && report.Extract != nil {
		items = []schema.ExtractedData{*report.Extract}
	}
	for index, data := range items {
		if index > 0 {
			fmt.Fprintln(w)
		}
		renderExtractItem(data, w)
	}
}

func renderExtractItem(data schema.ExtractedData, w io.Writer) {
	fmt.Fprintf(w, "Address: 0x%x\n", data.Address)
	fmt.Fprintf(w, "FileOffset: 0x%x\n", data.FileOffset)
	fmt.Fprintf(w, "Kind: %s\n", data.Kind)
	fmt.Fprintf(w, "Size: %d\n", data.Size)
	fmt.Fprintf(w, "Section: %s (%s)\n", data.Section, data.Source)
	fmt.Fprintf(w, "Encoding: %s\n", data.Encoding)
	if data.Truncated {
		fmt.Fprintln(w, "Truncated: true")
	}
	if data.StringValue != "" {
		fmt.Fprintf(w, "String: %q\n", data.StringValue)
	}
	if data.UintValue != nil {
		fmt.Fprintf(w, "Uint: %d (0x%x)\n", *data.UintValue, *data.UintValue)
	}
	if data.IntValue != nil {
		fmt.Fprintf(w, "Int: %d\n", *data.IntValue)
	}
	if data.FloatValue != nil {
		fmt.Fprintf(w, "Float: %v\n", *data.FloatValue)
	}
	if data.PointerValue != nil {
		fmt.Fprintf(w, "Pointer: 0x%x\n", *data.PointerValue)
	}
	if data.ResolvedAddress != 0 {
		fmt.Fprintf(w, "Resolved: 0x%x\n", data.ResolvedAddress)
	}
	if data.Error != nil {
		fmt.Fprintf(w, "Error [%s]: %s\n", data.Error.Code, data.Error.Message)
	}
}

func renderRelocations(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ADDRESS\tTYPE\tSYMBOL\tVALUE\tSECTION")
	for _, item := range report.Relocations {
		fmt.Fprintf(tw, "0x%x\t%s\t%s\t0x%x\t%s\n", item.Address, item.Type, item.Symbol, item.Value, item.Section)
	}
	_ = tw.Flush()
	fmt.Fprintf(w, "Relocations: %d\n", len(report.Relocations))
}

func renderDynamic(report *schema.Report, w io.Writer) {
	if report == nil || report.Dynamic == nil {
		return
	}
	fmt.Fprintln(w, "Libraries:")
	for _, library := range report.Dynamic.Libraries {
		fmt.Fprintf(w, "  %s\n", library)
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ADDRESS\tNAME\tIMPORTED\tLIBRARY")
	for _, item := range report.Dynamic.Symbols {
		fmt.Fprintf(tw, "0x%x\t%s\t%t\t%s\n", item.Address, item.Name, item.Imported, item.Library)
	}
	_ = tw.Flush()
	fmt.Fprintf(w, "Dynamic symbols: %d\n", len(report.Dynamic.Symbols))
}

func renderStrings(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ADDRESS\tSECTION\tLENGTH\tENCODING\tVALUE")
	for _, item := range report.Strings {
		address := "-"
		if item.Address != nil {
			address = fmt.Sprintf("0x%x", *item.Address)
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\n", address, item.Section, item.Length, item.Encoding, item.Value)
	}
	_ = tw.Flush()
	fmt.Fprintf(w, "Strings: %d\n", len(report.Strings))
}

func renderImports(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tLIBRARY\tADDRESS\tPLT\tGOT")
	for _, item := range report.Imports {
		fmt.Fprintf(tw, "%s\t%s\t0x%x\t0x%x\t0x%x\n", item.Name, item.Library, item.Address, item.PLT, item.GOT)
	}
	_ = tw.Flush()
	fmt.Fprintf(w, "Imports: %d\n", len(report.Imports))
}

func renderTrace(report *schema.Report, w io.Writer) {
	info := report.Trace
	if info == nil {
		return
	}
	if info.Line > 0 {
		if info.Function != nil {
			fmt.Fprintf(w, "function: %s (0x%x) line %d\n", info.Function.Name, info.Function.Address, info.Line)
		} else {
			fmt.Fprintf(w, "line:     %d\n", info.Line)
		}
		fmt.Fprintf(w, "source:   %s\n", info.SourceText)
		for _, instruction := range info.Instructions {
			fmt.Fprintf(w, "  0x%x\t%s\t%s\n", instruction.Address, instruction.Bytes, instruction.Section)
		}
		return
	}
	fmt.Fprintf(w, "address:  0x%x (%d bytes, file 0x%x)\n", info.Address, info.Size, info.FileOffset)
	fmt.Fprintf(w, "bytes:    %s\n", info.Bytes)
	fmt.Fprintf(w, "text:     %s\n", info.Text)
	if info.Function != nil {
		fmt.Fprintf(w, "function: %s (0x%x, %d bytes, %s)\n",
			info.Function.Name, info.Function.Address, info.Function.Size, info.Function.Source)
	}
	if info.Section != nil {
		fmt.Fprintf(w, "section:  %s (0x%x, file 0x%x, %d bytes, exec=%v)\n",
			info.Section.Name, info.Section.Address, info.Section.FileOffset,
			info.Section.Size, info.Section.Executable)
	}
}

func renderDebuglink(report *schema.Report, w io.Writer) {
	if report == nil || report.Debuglink == nil {
		return
	}
	info := report.Debuglink
	fmt.Fprintf(w, "Name: %s\nCRC32: 0x%08x\nFound: %v\n", info.Name, info.CRC32, info.Found)
	if info.Path != "" {
		fmt.Fprintf(w, "Path: %s\n", info.Path)
	}
	if info.Verified {
		fmt.Fprintf(w, "CRC32 match: %v (actual 0x%08x)\n", info.CRC32Match, info.ActualCRC32)
	}
}

func renderProjectCreate(report *schema.Report, w io.Writer) {
	fmt.Fprintf(w, "project:   %s\n", projectString(report, "project_id"))
	fmt.Fprintf(w, "store:     %s\n", projectString(report, "store"))
	fmt.Fprintf(w, "database:  %s (%s)\n", projectString(report, "database_path"), humanBytes(projectInt(report, "database_bytes")))
	if binary, ok := projectField(report, "binary").(map[string]any); ok {
		fmt.Fprintf(w, "binary:    %v (%s, %v/%v)\n", binary["filename"], humanBytes(numberInt(binary["source_size"])),
			binary["format"], binary["architecture"])
	}
	if stats, ok := projectField(report, "stats").(map[string]any); ok {
		fmt.Fprintf(w, "sections:  %v\nsymbols:   %v\nfunctions: %v\nrelocations: %v\n",
			stats["sections"], stats["symbols"], stats["functions"], stats["relocations"])
	}
	fmt.Fprintf(w, "elapsed:   %v ms\n", projectField(report, "elapsed_ms"))
}

func renderProjectList(report *schema.Report, w io.Writer) {
	table := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(table, "PROJECT\tSOURCE\tEXPLICIT\tBYTES\tENTRIES\tLEGACY\tREASON\tLAST USED")
	for _, summary := range report.Projects {
		fmt.Fprintf(table, "%v\t%v\t%v\t%s\t%v\t%v\t%v\t%v\n", summary["project_id"], summary["source_path"],
			summary["explicit"], humanBytes(numberInt(summary["total_bytes"])), summary["report_entries"],
			summary["legacy_entries"], summary["reason"], summary["last_used_at"])
	}
	_ = table.Flush()
	fmt.Fprintf(w, "binaries=%d reports=%d bytes=%s\n", report.Stats.ProjectsTotal,
		report.Stats.ReportEntries, humanBytes(report.Stats.ProjectBytes))
}

func renderProjectStats(report *schema.Report, w io.Writer) {
	if projectField(report, "binary_count") != nil {
		fmt.Fprintf(w, "store:   %s\n", projectString(report, "store"))
		fmt.Fprintf(w, "binaries: %v (reports %v, database %s, reports %s, total %s)\n",
			projectField(report, "binary_count"), projectField(report, "report_count"),
			humanBytes(projectInt(report, "project_bytes")), humanBytes(projectInt(report, "report_bytes")),
			humanBytes(projectInt(report, "total_bytes")))
		fmt.Fprintf(w, "legacy:   %v binaries, %v entries, %s\n",
			projectField(report, "legacy_binaries"), projectField(report, "legacy_entries"),
			humanBytes(projectInt(report, "legacy_bytes")))
		versions, _ := projectField(report, "versions").([]any)
		for _, item := range versions {
			entry, _ := item.(map[string]any)
			fmt.Fprintf(w, "  version analyzer=%v loader=%v binaries=%v entries=%v bytes=%s\n",
				entry["analyzer_version"], entry["loader_version"], entry["binaries"], entry["entries"],
				humanBytes(numberInt(entry["bytes"])))
		}
		binaries, _ := projectField(report, "binaries").([]any)
		for _, item := range binaries {
			entry, _ := item.(map[string]any)
			fmt.Fprintf(w, "%s\t%v\tentries=%v\tbytes=%s\tlast=%v\n", entry["project_id"], entry["source_path"],
				entry["report_entries"], humanBytes(numberInt(entry["total_bytes"])), entry["last_used_at"])
		}
		return
	}
	fmt.Fprintf(w, "project:  %s\n", projectString(report, "project_id"))
	fmt.Fprintf(w, "database: %s (%s)\n", projectString(report, "database_path"), humanBytes(projectInt(report, "database_bytes")))
	if stats, ok := projectField(report, "stats").(map[string]any); ok {
		writeStats(w, "stats", stats)
	}
}

func renderProjectGC(report *schema.Report, w io.Writer) {
	removed, _ := projectField(report, "removed").([]any)
	for _, item := range removed {
		entry, _ := item.(map[string]any)
		target, _ := entry["project_id"].(string)
		if target == "" {
			target, _ = entry["path"].(string)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", humanBytes(numberInt(entry["bytes"])), entry["reason"], target)
	}
	fmt.Fprintf(w, "store=%s dry_run=%v removed=%d freed=%s binaries=%v reports=%v legacy=%v bytes=%s\n",
		projectString(report, "store"), projectField(report, "dry_run"), len(removed),
		humanBytes(projectInt(report, "freed_bytes")), projectField(report, "projects"),
		projectField(report, "report_entries"), projectField(report, "legacy_entries"),
		humanBytes(projectInt(report, "total_bytes")))
}

func renderProjectClear(report *schema.Report, w io.Writer) {
	removed, _ := projectField(report, "removed").([]any)
	for _, item := range removed {
		entry, _ := item.(map[string]any)
		fmt.Fprintf(w, "%s\t%s\t%s\n", humanBytes(numberInt(entry["bytes"])), entry["kind"], entry["path"])
	}
	fmt.Fprintf(w, "binary=%s found=%v removed=%d freed=%s\n", projectString(report, "binary"),
		projectField(report, "found"), len(removed), humanBytes(projectInt(report, "freed_bytes")))
}

func renderProjectAnalyze(report *schema.Report, w io.Writer) {
	functions, _ := projectField(report, "functions").([]any)
	for _, item := range functions {
		entry, _ := item.(map[string]any)
		function, _ := entry["function"].(map[string]any)
		status := "parsed"
		if entry["cache_hit"] == true {
			status = "cached"
		}
		if message, ok := entry["error"].(string); ok && message != "" {
			status = "failed: " + message
		}
		fmt.Fprintf(w, "%s\t0x%x\t%s\t%s\n", function["name"], numberInt(function["address"]), status, entry["mode"])
		if message, ok := entry["ssair_error"].(string); ok && message != "" {
			fmt.Fprintf(w, "  ssair: %s\n", message)
		}
	}
	fmt.Fprintf(w, "analyzed=%v cached=%v failed=%v elapsed=%v ms\n",
		projectField(report, "analyzed"), projectField(report, "cached"), projectField(report, "failed"), projectField(report, "elapsed_ms"))
}

func renderProjectRead(report *schema.Report, w io.Writer) {
	// Text is the default output: a caller redirects it to a .c file. The
	// envelope stays available with --json.
	text, _ := projectField(report, "text").(string)
	fmt.Fprint(w, text)
	if !strings.HasSuffix(text, "\n") {
		fmt.Fprintln(w)
	}
}

func humanBytes(value int64) string {
	const unit = 1024
	if value < unit {
		return fmt.Sprintf("%d B", value)
	}
	div, exp := int64(unit), 0
	for n := value / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(value)/float64(div), "KMGTPE"[exp])
}

func projectInt(report *schema.Report, key string) int64 {
	return numberInt(projectField(report, key))
}

func numberInt(value any) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	case json.Number:
		parsed, _ := typed.Int64()
		return parsed
	default:
		return 0
	}
}

func renderBatch(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	for _, item := range report.Results {
		status := "ok"
		switch {
		case item.Skipped:
			status = "skipped"
		case !item.OK:
			status = "failed"
		}
		line := fmt.Sprintf("%s\t%s\trc=%d", item.ID, status, item.ExitCode)
		if item.Command != "" {
			line += "\t" + item.Command
		}
		if item.Error != "" {
			line += "\t" + item.Error
		}
		fmt.Fprintln(w, line)
	}
	fmt.Fprintf(w, "total %d ok %d failed %d skipped %d\n",
		report.Stats.Total, report.Stats.BatchOK, report.Stats.BatchFailed, report.Stats.BatchSkipped)
}

func renderDump(report *schema.Report, w io.Writer) {
	if report == nil || report.Dump == nil {
		return
	}
	fmt.Fprintf(w, "Address: 0x%x\nFileOffset: 0x%x\nSection: %s\nSize: %d\n",
		report.Dump.Address, report.Dump.FileOffset, report.Dump.Section, report.Dump.Size)
	for _, line := range report.Dump.Lines {
		fmt.Fprintf(w, "%08x  %-32s  |%s|\n", line.Address, line.Hex, line.ASCII)
	}
}

func renderLine(report *schema.Report, w io.Writer) {
	if report == nil || report.Line == nil {
		return
	}
	line := report.Line
	if !line.Found {
		fmt.Fprintf(w, "0x%x: %s\n", line.Address, line.Reason)
		return
	}
	fmt.Fprintf(w, "0x%x: %s:%d\n", line.Address, line.File, line.Line)
	for _, frame := range line.InlineStack {
		fmt.Fprintf(w, "  inline[%d] %s %s:%d\n", frame.Depth, frame.Function, frame.File, frame.Line)
	}
}

func renderSymbols(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ADDRESS\tKIND\tSIZE\tNAME\tDEMANGLED")
	for _, item := range report.Symbols {
		fmt.Fprintf(tw, "0x%x\t%s\t%d\t%s\t%s\n", item.Address, item.Kind, item.Size, item.Name, item.Demangled)
	}
	_ = tw.Flush()
	fmt.Fprintf(w, "Symbols: %d\n", len(report.Symbols))
}

func renderExplain(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	for _, function := range report.Functions {
		fmt.Fprintf(w, "Function: %s (0x%x, %d bytes, %s)\n", function.Name, function.Address, function.Size, function.Source)
	}
	for _, section := range report.Sections {
		fmt.Fprintf(w, "Section: %s (0x%x, %d bytes)\n", section.Name, section.VirtualAddress, section.FileSize)
	}
	if len(report.Symbols) > 0 {
		fmt.Fprintln(w, "Symbols:")
		for _, symbol := range report.Symbols {
			fmt.Fprintf(w, "  0x%x %s\n", symbol.Address, symbol.Name)
		}
	}
	if len(report.Xrefs) > 0 {
		fmt.Fprintln(w, "Xrefs:")
		for _, ref := range report.Xrefs {
			name := ref.FunctionName
			if name == "" {
				name = fmt.Sprintf("sub_0x%x", ref.Function)
			}
			fmt.Fprintf(w, "  0x%x -> 0x%x %s %s\n", ref.FromAddress, ref.To, ref.RefType, name)
		}
	}
	if report.Disassembly != "" {
		writeSection(w, "asm", annotateDisassembly(report.Disassembly, report))
	}
}

func renderEntry(report *schema.Report, w io.Writer) {
	if report == nil || report.EntryReport == nil {
		return
	}
	entry := report.EntryReport
	fmt.Fprintf(w, "Entry: 0x%x", entry.Entry.Address)
	if entry.Entry.Section != "" {
		fmt.Fprintf(w, " (%s)", entry.Entry.Section)
	}
	fmt.Fprintln(w)
	if entry.StartMainCall != nil {
		fmt.Fprintf(w, "StartMainCall: 0x%x %s at 0x%x\n",
			entry.StartMainCall.CallTarget, entry.StartMainCall.CallTargetName, entry.StartMainCall.Address)
	}
	if entry.Main != nil {
		fmt.Fprintf(w, "Main: 0x%x %s (%s, %s)\n", entry.Main.Address, entry.Main.Name, entry.Main.Source, entry.Main.Confidence)
	}
	for _, key := range []string{"rdi", "rsi", "rdx", "rcx", "r8", "r9"} {
		if value := entry.Args[key]; value != "" {
			fmt.Fprintf(w, "Arg %s: %s\n", key, value)
		}
	}
	if entry.Note != "" {
		fmt.Fprintf(w, "Note: %s\n", entry.Note)
	}
}

func renderCalls(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SITE\tCALLER\tCALLEE\tKIND\tRESOLVED\tINSTRUCTION")
	for _, edge := range report.Calls {
		caller := edge.CallerName
		if caller == "" {
			caller = fmt.Sprintf("sub_0x%x", edge.Caller)
		}
		callee := edge.CalleeName
		if callee == "" {
			callee = fmt.Sprintf("sub_0x%x", edge.Callee)
		}
		fmt.Fprintf(tw, "0x%x\t%s\t%s\t%s\t%v\t%s\n", edge.Site, caller, callee, edge.Kind, edge.Resolved, edge.Instruction)
	}
	_ = tw.Flush()
	fmt.Fprintf(w, "Calls: %d\n", len(report.Calls))
}

func renderVerify(report *schema.Report, w io.Writer) {
	if report == nil || report.Verification == nil {
		return
	}
	fmt.Fprintf(w, "Address: 0x%x\n", report.Verification.Address)
	for _, check := range report.Verification.Checks {
		fmt.Fprintf(w, "%s\t%v\t%s\trequired=%v\t%s\n", check.Name, check.OK, check.Status, check.Required, check.Detail)
	}
	fmt.Fprintf(w, "OK: %v\n", report.Verification.OK)
	fmt.Fprintf(w, "Status: %s\n", report.Verification.Status)
}

func renderTable(report *schema.Report, w io.Writer) {
	if report == nil || report.Table == nil {
		return
	}
	fmt.Fprintf(w, "Address: 0x%x Stride: %d Count: %d\n", report.Table.Address, report.Table.Stride, report.Table.Count)
	for index, row := range report.Table.Rows {
		fmt.Fprintf(w, "%d\t%v\n", index, row)
	}
}
