// Package dotnet inspects .NET / CLR PE assemblies (ECMA-335 CLI metadata)
// using only the Go standard library. It parses IMAGE_COR20_HEADER, the BSJB
// metadata root, #~/#- compressed metadata tables, #Strings, and #US user
// strings so reify can surface managed types, methods, entry points, assembly
// references, P/Invoke imports, and user strings in the unified schema.
package dotnet

import (
	"context"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/yaklang/reify/schema"
)

// Options controls filtering, paging, and method selection for dotnet commands.
type Options struct {
	Filter         string
	Function       string
	Address        string
	Mode           string
	FunctionLimit  int
	FunctionOffset int
	MaxSymbols     int
	SymbolsOffset  int
	ListLimit      int
	ListOffset     int
	StringsMinLen  uint64
	Budgets        *CILBudgets
}

type assembly struct {
	arch            string
	bits            int
	imageBase       uint64
	clrVersion      string
	cliFlags        uint32
	entryPointToken uint32
	sections        []schema.Section
	peFile          *pe.File
	filePath        string

	stringsHeap []byte
	usHeap      []byte
	blobHeap    []byte
	tables      map[int][]byte
	rowCounts   [64]uint32
	rowSizes    [64]int
	heapSizes   byte

	types          []typeDefRow
	fields         []fieldRow
	methods        []methodDefRow
	params         []paramRow
	typeRefs       []typeRefRow
	memberRefs     []memberRefRow
	standAloneSigs []uint32 // blob offsets
	typeSpecs      []uint32 // blob offsets
	methodSpecs    []methodSpecRow
	genericParams  []genericParamRow
	moduleRefs     []string
	implMaps       []implMapRow
	assemblyRefs   []assemblyRefRow
}

type typeDefRow struct {
	flags      uint32
	name       string
	namespace  string
	fieldList  uint32
	methodList uint32
}

type fieldRow struct {
	flags uint16
	name  string
	sig   uint32
	owner string
}

type methodDefRow struct {
	rva       uint32
	implFlags uint16
	flags     uint16
	name      string
	sig       uint32
	paramList uint32
	token     uint32
	owner     string
}

type paramRow struct {
	flags    uint16
	sequence uint16
	name     string
}

type memberRefRow struct {
	parentToken uint32
	parentName  string
	name        string
	sig         uint32
}

type methodSpecRow struct {
	methodToken uint32
	instBlob    uint32
}

type genericParamRow struct {
	number     uint16
	ownerToken uint32
	name       string
}

type typeRefRow struct {
	scope     string
	name      string
	namespace string
}

type implMapRow struct {
	importName string
	moduleName string
}

type assemblyRefRow struct {
	name    string
	version string
}

// Detect inspects a .NET PE assembly and populates metadata, sections, methods,
// symbols, and the managed entry point when present.
func Detect(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("detect")
	report.Backend = schema.BackendDotNet
	report.Kind = schema.KindDotNet
	report.Format = "pe-dotnet"

	if err := ctx.Err(); err != nil {
		return report, err
	}
	asm, err := parseAssemblyContext(ctx, path)
	if err != nil {
		return report, err
	}
	fillCommonMeta(report, asm)
	report.Sections = asm.sections

	funcs, err := asm.buildFunctionsContext(ctx)
	if err != nil {
		return report, err
	}
	totalFuncs := len(funcs)
	totalSyms := len(asm.types) + totalFuncs
	symCap := defaultCap(o.MaxSymbols, 500)
	syms := asm.buildSymbolsSliced(funcs, o.SymbolsOffset, symCap)
	funcs = sliceList(funcs, o.FunctionOffset, defaultCap(o.FunctionLimit, 500))
	report.Functions = funcs
	report.Symbols = syms

	if ep := asm.resolveEntry(); ep != nil {
		report.Entry = ep
		report.EntryPoint = ep.Address
	}

	report.Stats = &schema.Stats{
		Sections:          len(asm.sections),
		FunctionsTotal:    totalFuncs,
		FunctionsReturned: len(funcs),
		SymbolsTotal:      totalSyms,
		SymbolsReturned:   len(syms),
		ImportsTotal:      len(asm.assemblyRefs) + len(asm.implMaps),
		ElapsedMS:         time.Since(started).Milliseconds(),
	}
	return report, nil
}

// Functions returns the managed MethodDef table entries (Namespace.Type::Method).
func Functions(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("functions")
	report.Backend = schema.BackendDotNet
	report.Kind = schema.KindDotNet
	report.Format = "pe-dotnet"

	if err := ctx.Err(); err != nil {
		return report, err
	}
	asm, err := parseAssembly(path)
	if err != nil {
		return report, err
	}
	fillCommonMeta(report, asm)
	report.Sections = asm.sections

	all := asm.buildFunctions()
	if o.Filter != "" {
		needle := strings.ToLower(o.Filter)
		filtered := all[:0]
		for _, fn := range all {
			if strings.Contains(strings.ToLower(fn.Name), needle) ||
				strings.Contains(fmt.Sprintf("0x%x", fn.Address), needle) {
				filtered = append(filtered, fn)
			}
		}
		all = filtered
	}
	total := len(all)
	paged := sliceList(all, o.FunctionOffset, defaultCap(o.FunctionLimit, 500))
	report.Functions = paged
	report.Stats = &schema.Stats{
		Sections:          len(asm.sections),
		FunctionsTotal:    total,
		FunctionsReturned: len(paged),
		Total:             total,
		Returned:          len(paged),
		ElapsedMS:         time.Since(started).Milliseconds(),
	}
	return report, nil
}

// Sections lists PE sections of a .NET assembly.
func Sections(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("sections")
	report.Backend = schema.BackendDotNet
	report.Kind = schema.KindDotNet
	report.Format = "pe-dotnet"

	if err := ctx.Err(); err != nil {
		return report, err
	}
	asm, err := parseAssembly(path)
	if err != nil {
		return report, err
	}
	fillCommonMeta(report, asm)
	total := len(asm.sections)
	paged := sliceList(asm.sections, o.ListOffset, defaultCap(o.ListLimit, 200))
	report.Sections = paged
	report.Stats = &schema.Stats{
		Sections:  total,
		Total:     total,
		Returned:  len(paged),
		ElapsedMS: time.Since(started).Milliseconds(),
	}
	return report, nil
}

// Imports lists referenced .NET assemblies (AssemblyRef), P/Invoke native
// imports (ImplMap), and external TypeRefs.
func Imports(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("imports")
	report.Backend = schema.BackendDotNet
	report.Kind = schema.KindDotNet
	report.Format = "pe-dotnet"

	if err := ctx.Err(); err != nil {
		return report, err
	}
	asm, err := parseAssembly(path)
	if err != nil {
		return report, err
	}
	fillCommonMeta(report, asm)

	var imports []schema.ImportRecord
	for _, ref := range asm.assemblyRefs {
		mod := ref.name
		if ref.version != "" {
			mod = fmt.Sprintf("%s (%s)", ref.name, ref.version)
		}
		imports = append(imports, schema.ImportRecord{
			Name:    ref.name,
			Library: mod,
			Module:  mod,
		})
	}
	for _, im := range asm.implMaps {
		imports = append(imports, schema.ImportRecord{
			Name:    im.importName,
			Library: im.moduleName,
			Module:  im.moduleName,
		})
	}
	for _, tr := range asm.typeRefs {
		full := tr.name
		if tr.namespace != "" {
			full = tr.namespace + "." + tr.name
		}
		imports = append(imports, schema.ImportRecord{
			Name:    full,
			Library: tr.scope,
			Module:  tr.scope,
		})
	}
	total := len(imports)
	paged := sliceList(imports, o.ListOffset, defaultCap(o.ListLimit, 200))
	report.Imports = paged
	report.Stats = &schema.Stats{
		ImportsTotal: total,
		Total:        total,
		Returned:     len(paged),
		ElapsedMS:    time.Since(started).Milliseconds(),
	}
	return report, nil
}

// Strings extracts UTF-16LE user string literals from the #US metadata heap
// and printable identifiers from the #Strings metadata heap.
func Strings(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("strings")
	report.Backend = schema.BackendDotNet
	report.Kind = schema.KindDotNet
	report.Format = "pe-dotnet"

	if err := ctx.Err(); err != nil {
		return report, err
	}
	asm, err := parseAssembly(path)
	if err != nil {
		return report, err
	}
	fillCommonMeta(report, asm)
	minLen := int(o.StringsMinLen)
	if minLen <= 0 {
		minLen = 4
	}

	var out []schema.StringRecord
	// 1. User strings (#US): ECMA-335 compressed uint length + UTF-16LE + 1 trailer byte.
	for off := 1; off < len(asm.usHeap); {
		if len(out)&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return report, err
			}
		}
		n, hdrLen := readCompressedUint(asm.usHeap[off:])
		if hdrLen == 0 || n == 0 {
			off++
			continue
		}
		dataStart := off + hdrLen
		if dataStart >= len(asm.usHeap) || uint64(n) > uint64(len(asm.usHeap)-dataStart) {
			break
		}
		dataEnd := dataStart + int(n)
		raw := asm.usHeap[dataStart:dataEnd]
		if len(raw) >= 3 {
			byteLen := len(raw) - 1 // trailing terminal byte
			byteLen &^= 1
			u16 := make([]uint16, byteLen/2)
			for i := 0; i < len(u16); i++ {
				u16[i] = binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
			}
			val := string(utf16.Decode(u16))
			if len(val) >= minLen && isMostlyPrintable(val) {
				out = append(out, schema.StringRecord{
					Section:       "#US",
					SectionOffset: uint64(off),
					Length:        uint64(len(val)),
					Size:          uint64(byteLen),
					Encoding:      "utf16le",
					Source:        "cil_us_heap",
					Confidence:    "exact",
					Value:         val,
				})
			}
		}
		off = dataEnd
	}
	// 2. Metadata identifier strings (#Strings): null-terminated UTF-8.
	for off := 1; off < len(asm.stringsHeap); {
		if len(out)&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return report, err
			}
		}
		end := off
		for end < len(asm.stringsHeap) && asm.stringsHeap[end] != 0 {
			end++
		}
		if end > off {
			val := string(asm.stringsHeap[off:end])
			if len(val) >= minLen && isMostlyPrintable(val) {
				out = append(out, schema.StringRecord{
					Section:       "#Strings",
					SectionOffset: uint64(off),
					Length:        uint64(len(val)),
					Size:          uint64(len(val)),
					Encoding:      "utf8",
					Source:        "cil_strings_heap",
					Confidence:    "exact",
					Value:         val,
				})
			}
		}
		off = end + 1
	}

	total := len(out)
	paged := sliceList(out, o.ListOffset, defaultCap(o.ListLimit, 200))
	report.Strings = paged
	report.Stats = &schema.Stats{
		StringsTotal: total,
		Total:        total,
		Returned:     len(paged),
		ElapsedMS:    time.Since(started).Milliseconds(),
	}
	return report, nil
}

// Entry resolves the managed CLR entry point token from IMAGE_COR20_HEADER to
// its owning TypeDef::MethodDef record.
func Entry(ctx context.Context, path string, o Options) (*schema.Report, error) {
	started := time.Now()
	report := schema.New("entry")
	report.Backend = schema.BackendDotNet
	report.Kind = schema.KindDotNet
	report.Format = "pe-dotnet"

	if err := ctx.Err(); err != nil {
		return report, err
	}
	asm, err := parseAssembly(path)
	if err != nil {
		return report, err
	}
	fillCommonMeta(report, asm)

	ep := asm.resolveEntry()
	if ep != nil {
		report.Entry = ep
		report.EntryPoint = ep.Address
		er := &schema.EntryReport{
			Entry:      *ep,
			Confidence: "exact",
			Note:       fmt.Sprintf("managed CLR entry point token 0x%08x", asm.entryPointToken),
		}
		if m := asm.entryMethod(); m != nil {
			er.Main = &schema.MainCandidate{
				Address:    asm.imageBase + uint64(m.rva),
				Name:       m.qualifiedName(),
				Source:     "cil_entry_token",
				Confidence: "exact",
				Symbol:     true,
			}
		}
		report.EntryReport = er
	} else {
		report.EntryReport = &schema.EntryReport{
			Confidence: "unknown",
			Note:       "assembly has no managed entry point token (class library / DLL)",
		}
	}
	report.Stats = &schema.Stats{
		ElapsedMS: time.Since(started).Milliseconds(),
	}
	return report, nil
}

func fillCommonMeta(report *schema.Report, asm *assembly) {
	report.Arch = asm.arch
	report.Bits = asm.bits
	report.OS = "windows"
	report.ByteOrder = "little"
	report.Language = "cil"
	if asm.clrVersion != "" {
		report.Runtime = "clr " + asm.clrVersion
	} else {
		report.Runtime = "clr"
	}
}

func (a *assembly) entryMethod() *methodDefRow {
	if a.entryPointToken == 0 || (a.cliFlags&0x10) != 0 {
		return nil
	}
	// Table 0x06 == MethodDef
	if (a.entryPointToken >> 24) != 0x06 {
		return nil
	}
	row := int(a.entryPointToken & 0x00ffffff)
	if row < 1 || row > len(a.methods) {
		return nil
	}
	return &a.methods[row-1]
}

func (a *assembly) resolveEntry() *schema.EntryInfo {
	if m := a.entryMethod(); m != nil {
		return &schema.EntryInfo{
			Address: a.imageBase + uint64(m.rva),
			Source:  "cil_entry_token",
			Section: ".text",
		}
	}
	return nil
}

func (m methodDefRow) qualifiedName() string {
	if m.owner != "" {
		return m.owner + "::" + m.name
	}
	return m.name
}

const cilHexDigits = "0123456789abcdef"

func formatCILTokenID(token uint32, suffix string) string {
	var buf [14]byte
	buf[0], buf[1], buf[2], buf[3], buf[4], buf[5] = 'c', 'i', 'l', ':', '0', 'x'
	buf[6] = cilHexDigits[(token>>28)&0xf]
	buf[7] = cilHexDigits[(token>>24)&0xf]
	buf[8] = cilHexDigits[(token>>20)&0xf]
	buf[9] = cilHexDigits[(token>>16)&0xf]
	buf[10] = cilHexDigits[(token>>12)&0xf]
	buf[11] = cilHexDigits[(token>>8)&0xf]
	buf[12] = cilHexDigits[(token>>4)&0xf]
	buf[13] = cilHexDigits[token&0xf]
	if suffix == "" {
		return string(buf[:])
	}
	var out strings.Builder
	out.Grow(15 + len(suffix))
	out.Write(buf[:])
	out.WriteByte(':')
	out.WriteString(suffix)
	return out.String()
}

func (a *assembly) buildFunctions() []schema.Function {
	out, _ := a.buildFunctionsContext(context.Background())
	return out
}

func (a *assembly) buildFunctionsContext(ctx context.Context) ([]schema.Function, error) {
	out := make([]schema.Function, len(a.methods))
	for i, m := range a.methods {
		if i&4095 == 0 && ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		addr := uint64(0)
		if m.rva != 0 {
			addr = a.imageBase + uint64(m.rva)
		}
		name := m.qualifiedName()
		out[i] = schema.Function{
			ID:         formatCILTokenID(m.token, name),
			Name:       name,
			Address:    addr,
			Source:     "cil_metadata",
			Trusted:    true,
			Confidence: "exact",
			Mode:       "cil",
		}
	}
	return out, nil
}

func (a *assembly) buildSymbols(funcs []schema.Function) []schema.Symbol {
	return a.buildSymbolsSliced(funcs, 0, -1)
}

func (a *assembly) buildSymbolsSliced(funcs []schema.Function, offset, limit int) []schema.Symbol {
	total := len(a.types) + len(funcs)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return nil
	}
	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	out := make([]schema.Symbol, 0, end-offset)
	typeCount := len(a.types)
	if offset < typeCount {
		typeEnd := end
		if typeEnd > typeCount {
			typeEnd = typeCount
		}
		for i := offset; i < typeEnd; i++ {
			td := a.types[i]
			name := td.name
			if td.namespace != "" {
				name = td.namespace + "." + td.name
			}
			out = append(out, schema.Symbol{
				ID:     formatCILTokenID(0x02000000|uint32(i+1), ""),
				Name:   name,
				Kind:   "type",
				Source: "cil_metadata",
			})
		}
	}
	if end > typeCount {
		fnStart := offset - typeCount
		if fnStart < 0 {
			fnStart = 0
		}
		fnEnd := end - typeCount
		for i := fnStart; i < fnEnd; i++ {
			fn := funcs[i]
			out = append(out, schema.Symbol{
				ID:      fn.ID,
				Name:    fn.Name,
				Address: fn.Address,
				Kind:    "method",
				Source:  "cil_metadata",
			})
		}
	}
	return out
}

func parseAssembly(path string) (*assembly, error) {
	return parseAssemblyContext(context.Background(), path)
}

func parseAssemblyContext(ctx context.Context, path string) (*assembly, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	pf, err := pe.NewFile(f)
	if err != nil {
		return nil, fmt.Errorf("dotnet: open PE: %w", err)
	}
	defer pf.Close()

	asm := &assembly{
		peFile:   pf,
		filePath: path,
		tables:   make(map[int][]byte),
	}
	switch pf.Machine {
	case pe.IMAGE_FILE_MACHINE_AMD64:
		asm.arch, asm.bits = "amd64", 64
	case pe.IMAGE_FILE_MACHINE_I386:
		asm.arch, asm.bits = "386", 32
	case pe.IMAGE_FILE_MACHINE_ARM64:
		asm.arch, asm.bits = "arm64", 64
	case pe.IMAGE_FILE_MACHINE_ARM, pe.IMAGE_FILE_MACHINE_ARMNT:
		asm.arch, asm.bits = "arm", 32
	default:
		asm.arch = fmt.Sprintf("0x%04x", pf.Machine)
	}

	var cliDir pe.DataDirectory
	switch oh := pf.OptionalHeader.(type) {
	case *pe.OptionalHeader32:
		asm.imageBase = uint64(oh.ImageBase)
		if asm.bits == 0 {
			asm.bits = 32
		}
		if len(oh.DataDirectory) > 14 {
			cliDir = oh.DataDirectory[14]
		}
	case *pe.OptionalHeader64:
		asm.imageBase = oh.ImageBase
		if asm.bits == 0 {
			asm.bits = 64
		}
		if len(oh.DataDirectory) > 14 {
			cliDir = oh.DataDirectory[14]
		}
	default:
		return nil, fmt.Errorf("dotnet: PE has no optional header")
	}

	if cliDir.VirtualAddress == 0 || cliDir.Size < 72 {
		return nil, fmt.Errorf("dotnet: PE image has no valid CLI header")
	}

	for _, s := range pf.Sections {
		vaddr := asm.imageBase + uint64(s.VirtualAddress)
		exec := s.Characteristics&0x20000020 != 0
		write := s.Characteristics&0x80000000 != 0
		var flags []string
		if s.Characteristics&0x00000020 != 0 {
			flags = append(flags, "code")
		}
		if s.Characteristics&0x00000040 != 0 {
			flags = append(flags, "initialized_data")
		}
		if exec {
			flags = append(flags, "execute")
		}
		if s.Characteristics&0x40000000 != 0 {
			flags = append(flags, "read")
		}
		if write {
			flags = append(flags, "write")
		}
		memSize := uint64(s.VirtualSize)
		if memSize == 0 {
			memSize = uint64(s.Size)
		}
		asm.sections = append(asm.sections, schema.Section{
			Name:           s.Name,
			VirtualAddress: vaddr,
			Address:        vaddr,
			FileOffset:     uint64(s.Offset),
			OffsetAlias:    uint64(s.Offset),
			FileSize:       uint64(s.Size),
			Size:           memSize,
			MemorySize:     memSize,
			Flags:          flags,
			FlagsRaw:       uint64(s.Characteristics),
			Executable:     exec,
			Writable:       write,
			FileBacked:     s.Size > 0,
		})
	}

	// Read IMAGE_COR20_HEADER (72 bytes)
	corHdr, err := readRVA(f, pf, cliDir.VirtualAddress, 72)
	if err != nil {
		return nil, fmt.Errorf("dotnet: read CLI header at RVA 0x%x: %w", cliDir.VirtualAddress, err)
	}
	if len(corHdr) < 72 {
		return nil, fmt.Errorf("dotnet: truncated CLI header at RVA 0x%x: got %d bytes, want 72", cliDir.VirtualAddress, len(corHdr))
	}
	metaRVA := binary.LittleEndian.Uint32(corHdr[8:12])
	metaSize := binary.LittleEndian.Uint32(corHdr[12:16])
	asm.cliFlags = binary.LittleEndian.Uint32(corHdr[16:20])
	asm.entryPointToken = binary.LittleEndian.Uint32(corHdr[20:24])

	if metaRVA == 0 || metaSize < 16 {
		return asm, nil
	}
	if metaSize > 64*1024*1024 {
		return nil, fmt.Errorf("dotnet: metadata size %d exceeds 64 MiB safety limit", metaSize)
	}
	metaBytes, err := readRVA(f, pf, metaRVA, metaSize)
	if err != nil {
		return nil, fmt.Errorf("dotnet: read BSJB metadata at RVA 0x%x: %w", metaRVA, err)
	}
	if err := asm.parseBSJB(metaBytes); err != nil {
		return nil, err
	}
	return asm, nil
}

func readRVA(f *os.File, pf *pe.File, rva, size uint32) ([]byte, error) {
	rva64 := uint64(rva)
	for _, s := range pf.Sections {
		secStart := uint64(s.VirtualAddress)
		secEnd := secStart + uint64(maxU32(s.VirtualSize, s.Size))
		if rva64 >= secStart && rva64 < secEnd {
			offInSec := rva64 - secStart
			if offInSec >= uint64(s.Size) {
				return nil, fmt.Errorf("RVA 0x%x beyond file-backed section %s", rva, s.Name)
			}
			avail := uint64(s.Size) - offInSec
			want := uint64(size)
			if want > avail {
				want = avail
			}
			buf := make([]byte, want)
			n, err := f.ReadAt(buf, int64(s.Offset)+int64(offInSec))
			if err != nil && uint64(n) < want {
				return nil, err
			}
			return buf[:n], nil
		}
	}
	return nil, fmt.Errorf("RVA 0x%x not mapped in any PE section", rva)
}

func maxU32(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}

func (a *assembly) parseBSJB(meta []byte) error {
	if len(meta) < 16 || binary.LittleEndian.Uint32(meta[0:4]) != 0x424a5342 {
		return fmt.Errorf("dotnet: missing BSJB metadata signature")
	}
	verLen := int(binary.LittleEndian.Uint32(meta[12:16]))
	if verLen < 0 || 16+verLen+4 > len(meta) {
		return fmt.Errorf("dotnet: truncated BSJB version string")
	}
	a.clrVersion = strings.TrimRight(string(meta[16:16+verLen]), "\x00")
	pos := 16 + ((verLen + 3) &^ 3)
	if pos+4 > len(meta) {
		return nil
	}
	streamCount := int(binary.LittleEndian.Uint16(meta[pos+2 : pos+4]))
	pos += 4

	var tildeStream []byte
	for i := 0; i < streamCount && pos+8 < len(meta); i++ {
		off := binary.LittleEndian.Uint32(meta[pos : pos+4])
		sz := binary.LittleEndian.Uint32(meta[pos+4 : pos+8])
		pos += 8
		nameStart := pos
		for pos < len(meta) && meta[pos] != 0 {
			pos++
		}
		name := string(meta[nameStart:pos])
		if pos < len(meta) {
			pos++ // NUL terminator
		}
		pos = (pos + 3) &^ 3

		if uint64(off)+uint64(sz) > uint64(len(meta)) {
			continue
		}
		payload := meta[off : off+sz]
		switch name {
		case "#~", "#-":
			tildeStream = payload
		case "#Strings":
			a.stringsHeap = payload
		case "#US":
			a.usHeap = payload
		case "#Blob":
			a.blobHeap = payload
		}
	}
	if len(tildeStream) >= 24 {
		a.parseTables(tildeStream)
	}
	return nil
}

func (a *assembly) readString(idx uint32) string {
	if uint64(idx) >= uint64(len(a.stringsHeap)) {
		return ""
	}
	end := uint64(idx)
	for end < uint64(len(a.stringsHeap)) && a.stringsHeap[end] != 0 {
		end++
	}
	return string(a.stringsHeap[idx:end])
}

func (a *assembly) parseTables(stream []byte) {
	a.heapSizes = stream[6]
	valid := binary.LittleEndian.Uint64(stream[8:16])
	pos := 24
	for tbl := 0; tbl < 64; tbl++ {
		if (valid & (uint64(1) << uint(tbl))) == 0 {
			continue
		}
		if pos+4 > len(stream) {
			return
		}
		a.rowCounts[tbl] = binary.LittleEndian.Uint32(stream[pos : pos+4])
		pos += 4
	}

	strSz := 2
	if a.heapSizes&0x01 != 0 {
		strSz = 4
	}
	guidSz := 2
	if a.heapSizes&0x02 != 0 {
		guidSz = 4
	}
	blobSz := 2
	if a.heapSizes&0x04 != 0 {
		blobSz = 4
	}
	tblIdx := func(t int) int {
		if a.rowCounts[t] >= 65536 {
			return 4
		}
		return 2
	}
	coded := func(tagBits uint, tables ...int) int {
		limit := uint32(1) << (16 - tagBits)
		for _, t := range tables {
			if t >= 0 && t < 64 && a.rowCounts[t] >= limit {
				return 4
			}
		}
		return 2
	}

	typeDefOrRef := coded(2, 0x02, 0x01, 0x1b)
	hasConstant := coded(2, 0x04, 0x08, 0x17)
	hasCustomAttr := coded(5, 0x06, 0x04, 0x01, 0x02, 0x08, 0x09, 0x0a, 0x00, 0x0e, 0x17, 0x14, 0x11, 0x1a, 0x1b, 0x20, 0x23, 0x26, 0x27, 0x28, 0x2a, 0x2c, 0x2b)
	hasFieldMarshal := coded(1, 0x04, 0x08)
	hasDeclSecurity := coded(2, 0x02, 0x06, 0x20)
	memberRefParent := coded(3, 0x02, 0x01, 0x1a, 0x06, 0x1b)
	hasSemantics := coded(1, 0x14, 0x17)
	methodDefOrRef := coded(1, 0x06, 0x0a)
	memberForwarded := coded(1, 0x04, 0x06)
	implementation := coded(2, 0x26, 0x23, 0x27)
	customAttrType := coded(3, 0x06, 0x0a)
	resScope := coded(2, 0x00, 0x1a, 0x23, 0x01)
	typeOrMethodDef := coded(1, 0x02, 0x06)

	rowSize := func(tbl int) int {
		switch tbl {
		case 0x00: // Module
			return 2 + strSz + guidSz*3
		case 0x01: // TypeRef
			return resScope + strSz*2
		case 0x02: // TypeDef
			return 4 + strSz*2 + typeDefOrRef + tblIdx(0x04) + tblIdx(0x06)
		case 0x03: // FieldPtr
			return tblIdx(0x04)
		case 0x04: // Field
			return 2 + strSz + blobSz
		case 0x05: // MethodPtr
			return tblIdx(0x06)
		case 0x06: // MethodDef
			return 4 + 2 + 2 + strSz + blobSz + tblIdx(0x08)
		case 0x07: // ParamPtr
			return tblIdx(0x08)
		case 0x08: // Param
			return 2 + 2 + strSz
		case 0x09: // InterfaceImpl
			return tblIdx(0x02) + typeDefOrRef
		case 0x0a: // MemberRef
			return memberRefParent + strSz + blobSz
		case 0x0b: // Constant
			return 2 + hasConstant + blobSz
		case 0x0c: // CustomAttribute
			return hasCustomAttr + customAttrType + blobSz
		case 0x0d: // FieldMarshal
			return hasFieldMarshal + blobSz
		case 0x0e: // DeclSecurity
			return 2 + hasDeclSecurity + blobSz
		case 0x0f: // ClassLayout
			return 2 + 4 + tblIdx(0x02)
		case 0x10: // FieldLayout
			return 4 + tblIdx(0x04)
		case 0x11: // StandAloneSig
			return blobSz
		case 0x12: // EventMap
			return tblIdx(0x02) + tblIdx(0x14)
		case 0x13: // EventPtr
			return tblIdx(0x14)
		case 0x14: // Event
			return 2 + strSz + typeDefOrRef
		case 0x15: // PropertyMap
			return tblIdx(0x02) + tblIdx(0x17)
		case 0x16: // PropertyPtr
			return tblIdx(0x17)
		case 0x17: // Property
			return 2 + strSz + blobSz
		case 0x18: // MethodSemantics
			return 2 + tblIdx(0x06) + hasSemantics
		case 0x19: // MethodImpl
			return tblIdx(0x02) + methodDefOrRef*2
		case 0x1a: // ModuleRef
			return strSz
		case 0x1b: // TypeSpec
			return blobSz
		case 0x1c: // ImplMap
			return 2 + memberForwarded + strSz + tblIdx(0x1a)
		case 0x1d: // FieldRVA
			return 4 + tblIdx(0x04)
		case 0x1e: // ENCLog
			return 8
		case 0x1f: // ENCMap
			return 4
		case 0x20: // Assembly
			return 4 + 8 + 4 + blobSz + strSz*2
		case 0x21: // AssemblyProcessor
			return 4
		case 0x22: // AssemblyOS
			return 12
		case 0x23: // AssemblyRef
			return 8 + 4 + blobSz + strSz*2 + blobSz
		case 0x24: // AssemblyRefProcessor
			return 4 + tblIdx(0x23)
		case 0x25: // AssemblyRefOS
			return 12 + tblIdx(0x23)
		case 0x26: // File
			return 4 + strSz + blobSz
		case 0x27: // ExportedType
			return 4 + 4 + strSz*2 + implementation
		case 0x28: // ManifestResource
			return 4 + 4 + strSz + implementation
		case 0x29: // NestedClass
			return tblIdx(0x02) * 2
		case 0x2a: // GenericParam
			return 2 + 2 + typeOrMethodDef + strSz
		case 0x2b: // MethodSpec
			return methodDefOrRef + blobSz
		case 0x2c: // GenericParamConstraint
			return tblIdx(0x2a) + typeDefOrRef
		default:
			return -1
		}
	}

	for tbl := 0; tbl < 64; tbl++ {
		if a.rowCounts[tbl] == 0 {
			continue
		}
		rs := rowSize(tbl)
		if rs <= 0 {
			break // unknown table id; stop advancing further tables
		}
		totalBytes64 := uint64(a.rowCounts[tbl]) * uint64(rs)
		if totalBytes64 > uint64(len(stream)-pos) {
			break
		}
		totalBytes := int(totalBytes64)
		a.rowSizes[tbl] = rs
		a.tables[tbl] = stream[pos : pos+totalBytes]
		pos += totalBytes
	}

	readIdx := func(b []byte, sz int) uint32 {
		if sz == 4 {
			return binary.LittleEndian.Uint32(b[:4])
		}
		return uint32(binary.LittleEndian.Uint16(b[:2]))
	}

	// Decode ModuleRef (0x1a)
	if data := a.tables[0x1a]; len(data) > 0 {
		rs := a.rowSizes[0x1a]
		for i := 0; i < int(a.rowCounts[0x1a]); i++ {
			row := data[i*rs:]
			a.moduleRefs = append(a.moduleRefs, a.readString(readIdx(row, strSz)))
		}
	}

	// Decode AssemblyRef (0x23)
	if data := a.tables[0x23]; len(data) > 0 {
		rs := a.rowSizes[0x23]
		nameOff := 8 + 4 + blobSz
		for i := 0; i < int(a.rowCounts[0x23]); i++ {
			row := data[i*rs:]
			maj := binary.LittleEndian.Uint16(row[0:2])
			min := binary.LittleEndian.Uint16(row[2:4])
			bld := binary.LittleEndian.Uint16(row[4:6])
			rev := binary.LittleEndian.Uint16(row[6:8])
			name := a.readString(readIdx(row[nameOff:], strSz))
			a.assemblyRefs = append(a.assemblyRefs, assemblyRefRow{
				name:    name,
				version: fmt.Sprintf("%d.%d.%d.%d", maj, min, bld, rev),
			})
		}
	}

	// Decode ImplMap (0x1c) — P/Invoke native imports
	if data := a.tables[0x1c]; len(data) > 0 {
		rs := a.rowSizes[0x1c]
		nameOff := 2 + memberForwarded
		modOff := nameOff + strSz
		modIdxSz := tblIdx(0x1a)
		for i := 0; i < int(a.rowCounts[0x1c]); i++ {
			row := data[i*rs:]
			impName := a.readString(readIdx(row[nameOff:], strSz))
			modIdx := int(readIdx(row[modOff:], modIdxSz))
			modName := ""
			if modIdx >= 1 && modIdx <= len(a.moduleRefs) {
				modName = a.moduleRefs[modIdx-1]
			}
			a.implMaps = append(a.implMaps, implMapRow{
				importName: impName,
				moduleName: modName,
			})
		}
	}

	// Decode TypeRef (0x01)
	if data := a.tables[0x01]; len(data) > 0 {
		rs := a.rowSizes[0x01]
		a.typeRefs = make([]typeRefRow, 0, int(a.rowCounts[0x01]))
		for i := 0; i < int(a.rowCounts[0x01]); i++ {
			row := data[i*rs:]
			scopeVal := readIdx(row[0:], resScope)
			tag := scopeVal & 0x3
			idx := int(scopeVal >> 2)
			scope := ""
			switch tag {
			case 2: // AssemblyRef
				if idx >= 1 && idx <= len(a.assemblyRefs) {
					scope = a.assemblyRefs[idx-1].name
				}
			case 1: // ModuleRef
				if idx >= 1 && idx <= len(a.moduleRefs) {
					scope = a.moduleRefs[idx-1]
				}
			}
			name := a.readString(readIdx(row[resScope:], strSz))
			ns := a.readString(readIdx(row[resScope+strSz:], strSz))
			a.typeRefs = append(a.typeRefs, typeRefRow{scope: scope, name: name, namespace: ns})
		}
	}

	// Decode TypeDef (0x02)
	if data := a.tables[0x02]; len(data) > 0 {
		rs := a.rowSizes[0x02]
		fieldIdxSz := tblIdx(0x04)
		methodIdxSz := tblIdx(0x06)
		fieldOff := 4 + strSz*2 + typeDefOrRef
		methodOff := fieldOff + fieldIdxSz
		nTypes := int(a.rowCounts[0x02])
		a.types = make([]typeDefRow, nTypes)
		for i := 0; i < nTypes; i++ {
			row := data[i*rs:]
			flags := binary.LittleEndian.Uint32(row[0:4])
			name := a.readString(readIdx(row[4:], strSz))
			ns := a.readString(readIdx(row[4+strSz:], strSz))
			fList := readIdx(row[fieldOff:], fieldIdxSz)
			mList := readIdx(row[methodOff:], methodIdxSz)
			a.types[i] = typeDefRow{
				flags:      flags,
				name:       name,
				namespace:  ns,
				fieldList:  fList,
				methodList: mList,
			}
		}
	}

	// Decode Field (0x04)
	if data := a.tables[0x04]; len(data) > 0 {
		rs := a.rowSizes[0x04]
		nFields := int(a.rowCounts[0x04])
		a.fields = make([]fieldRow, nFields)
		for i := 0; i < nFields; i++ {
			row := data[i*rs:]
			a.fields[i] = fieldRow{
				flags: binary.LittleEndian.Uint16(row[0:2]),
				name:  a.readString(readIdx(row[2:], strSz)),
				sig:   readIdx(row[2+strSz:], blobSz),
			}
		}
		fHigh := 1
		for i, td := range a.types {
			start := int(td.fieldList)
			if start < fHigh {
				start = fHigh
			}
			if start > len(a.fields) {
				continue
			}
			end := len(a.fields) + 1
			if i+1 < len(a.types) && int(a.types[i+1].fieldList) >= start {
				end = int(a.types[i+1].fieldList)
			}
			if end > len(a.fields)+1 {
				end = len(a.fields) + 1
			}
			owner := td.name
			if td.namespace != "" {
				owner = td.namespace + "." + td.name
			}
			for f := start; f < end; f++ {
				a.fields[f-1].owner = owner
			}
			if end > fHigh {
				fHigh = end
			}
		}
	}

	// Decode MethodDef (0x06)
	if data := a.tables[0x06]; len(data) > 0 {
		rs := a.rowSizes[0x06]
		paramIdxSz := tblIdx(0x08)
		nMethods := int(a.rowCounts[0x06])
		a.methods = make([]methodDefRow, nMethods)
		for i := 0; i < nMethods; i++ {
			row := data[i*rs:]
			rva := binary.LittleEndian.Uint32(row[0:4])
			implFlags := binary.LittleEndian.Uint16(row[4:6])
			flags := binary.LittleEndian.Uint16(row[6:8])
			name := a.readString(readIdx(row[8:], strSz))
			sig := readIdx(row[8+strSz:], blobSz)
			pList := readIdx(row[8+strSz+blobSz:], paramIdxSz)
			a.methods[i] = methodDefRow{
				rva:       rva,
				implFlags: implFlags,
				flags:     flags,
				name:      name,
				sig:       sig,
				paramList: pList,
				token:     0x06000000 | uint32(i+1),
			}
		}
	}

	// Decode Param (0x08)
	if data := a.tables[0x08]; len(data) > 0 {
		rs := a.rowSizes[0x08]
		nParams := int(a.rowCounts[0x08])
		a.params = make([]paramRow, nParams)
		for i := 0; i < nParams; i++ {
			row := data[i*rs:]
			a.params[i] = paramRow{
				flags:    binary.LittleEndian.Uint16(row[0:2]),
				sequence: binary.LittleEndian.Uint16(row[2:4]),
				name:     a.readString(readIdx(row[4:], strSz)),
			}
		}
	}

	// Decode StandAloneSig (0x11)
	if data := a.tables[0x11]; len(data) > 0 {
		rs := a.rowSizes[0x11]
		n := int(a.rowCounts[0x11])
		a.standAloneSigs = make([]uint32, n)
		for i := 0; i < n; i++ {
			a.standAloneSigs[i] = readIdx(data[i*rs:], blobSz)
		}
	}

	// Decode TypeSpec (0x1b)
	if data := a.tables[0x1b]; len(data) > 0 {
		rs := a.rowSizes[0x1b]
		n := int(a.rowCounts[0x1b])
		a.typeSpecs = make([]uint32, n)
		for i := 0; i < n; i++ {
			a.typeSpecs[i] = readIdx(data[i*rs:], blobSz)
		}
	}

	// Decode GenericParam (0x2a)
	if data := a.tables[0x2a]; len(data) > 0 {
		rs := a.rowSizes[0x2a]
		n := int(a.rowCounts[0x2a])
		a.genericParams = make([]genericParamRow, n)
		for i := 0; i < n; i++ {
			row := data[i*rs:]
			num := binary.LittleEndian.Uint16(row[0:2])
			codedOwner := readIdx(row[4:], typeOrMethodDef)
			var ownerTok uint32
			if codedOwner&1 == 0 {
				ownerTok = 0x02000000 | (codedOwner >> 1)
			} else {
				ownerTok = 0x06000000 | (codedOwner >> 1)
			}
			name := a.readString(readIdx(row[4+typeOrMethodDef:], strSz))
			a.genericParams[i] = genericParamRow{number: num, ownerToken: ownerTok, name: name}
		}
	}

	// Decode MemberRef (0x0a)
	if data := a.tables[0x0a]; len(data) > 0 {
		rs := a.rowSizes[0x0a]
		n := int(a.rowCounts[0x0a])
		a.memberRefs = make([]memberRefRow, n)
		for i := 0; i < n; i++ {
			row := data[i*rs:]
			codedParent := readIdx(row[0:], memberRefParent)
			tag := codedParent & 0x7
			idx := codedParent >> 3
			var parentTok uint32
			switch tag {
			case 0:
				parentTok = 0x02000000 | idx
			case 1:
				parentTok = 0x01000000 | idx
			case 2:
				parentTok = 0x1a000000 | idx
			case 3:
				parentTok = 0x06000000 | idx
			case 4:
				parentTok = 0x1b000000 | idx
			}
			a.memberRefs[i] = memberRefRow{
				parentToken: parentTok,
				name:        a.readString(readIdx(row[memberRefParent:], strSz)),
				sig:         readIdx(row[memberRefParent+strSz:], blobSz),
			}
		}
	}

	// Decode MethodSpec (0x2b)
	if data := a.tables[0x2b]; len(data) > 0 {
		rs := a.rowSizes[0x2b]
		n := int(a.rowCounts[0x2b])
		a.methodSpecs = make([]methodSpecRow, n)
		for i := 0; i < n; i++ {
			row := data[i*rs:]
			codedM := readIdx(row[0:], methodDefOrRef)
			var mTok uint32
			if codedM&1 == 0 {
				mTok = 0x06000000 | (codedM >> 1)
			} else {
				mTok = 0x0a000000 | (codedM >> 1)
			}
			a.methodSpecs[i] = methodSpecRow{
				methodToken: mTok,
				instBlob:    readIdx(row[methodDefOrRef:], blobSz),
			}
		}
	}

	// Map each MethodDef to its owning TypeDef via MethodList ranges.
	// Valid ECMA-335 MethodList indices are non-decreasing; track a monotonic
	// high-water mark so corrupted or overlapping ranges stay O(T + M) instead
	// of degrading into O(T * M).
	highWater := 1
	for i, td := range a.types {
		start := int(td.methodList)
		if start < highWater {
			start = highWater
		}
		if start > len(a.methods) {
			continue
		}
		end := len(a.methods) + 1
		if i+1 < len(a.types) && int(a.types[i+1].methodList) >= start {
			end = int(a.types[i+1].methodList)
		}
		if end > len(a.methods)+1 {
			end = len(a.methods) + 1
		}
		owner := td.name
		if td.namespace != "" {
			owner = td.namespace + "." + td.name
		}
		for m := start; m < end; m++ {
			a.methods[m-1].owner = owner
		}
		if end > highWater {
			highWater = end
		}
	}
}

func readCompressedUint(b []byte) (uint32, int) {
	if len(b) == 0 {
		return 0, 0
	}
	b0 := b[0]
	if (b0 & 0x80) == 0 {
		return uint32(b0), 1
	}
	if (b0 & 0xc0) == 0x80 {
		if len(b) < 2 {
			return 0, 0
		}
		return (uint32(b0&0x3f) << 8) | uint32(b[1]), 2
	}
	if (b0 & 0xe0) == 0xc0 {
		if len(b) < 4 {
			return 0, 0
		}
		return (uint32(b0&0x1f) << 24) | (uint32(b[1]) << 16) | (uint32(b[2]) << 8) | uint32(b[3]), 4
	}
	return 0, 0
}

func isMostlyPrintable(s string) bool {
	if s == "" {
		return false
	}
	printable := 0
	total := 0
	for _, r := range s {
		total++
		if (r >= 0x20 && r <= 0x7e) || r == '\t' || r == '\n' || r == '\r' || r >= 0xa0 {
			printable++
		}
	}
	return total > 0 && printable*4 >= total*3
}

func defaultCap(v, fallback int) int {
	if v == 0 {
		return fallback
	}
	return v
}

func sliceList[T any](items []T, offset, limit int) []T {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(items) {
		return []T{}
	}
	items = items[offset:]
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items
}
