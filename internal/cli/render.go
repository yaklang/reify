package cli

import (
	"fmt"
	"io"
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
		writeSection(w, "asm", report.Disassembly)
	case "lowir":
		writeSection(w, "lowir", report.LowIR)
	case "ssair":
		writeSection(w, "ssair", report.SSAIR)
	case "source":
		writeSection(w, "source", report.Source)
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

func renderDisasm(report *schema.Report, w io.Writer) {
	if report == nil {
		return
	}
	fmt.Fprint(w, report.Disassembly)
	if report.Disassembly != "" && !strings.HasSuffix(report.Disassembly, "\n") {
		fmt.Fprintln(w)
	}
	if report.Stats != nil && report.Stats.Instructions > 0 {
		fmt.Fprintf(w, "Instructions: %d\n", report.Stats.Instructions)
	}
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
