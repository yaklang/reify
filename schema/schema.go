// Package schema defines the single JSON envelope every reify entry point
// returns. The CLI, the MCP server and the skill all read this shape, so a
// caller never has to switch on which backend produced the answer.
package schema

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
)

// Version is the envelope version. A breaking field change increments it.
const Version = 1

// Backend names identify the implementation behind an answer.
const (
	BackendYaklangReify = "yaklang.reify"
	BackendJavaJive     = "javajive"
)

// Kinds classify the input.
const (
	KindNative    = "native"
	KindJava      = "java"
	KindArchive   = "archive"
	KindDirectory = "directory"
	KindUnknown   = "unknown"
)

// Error codes are stable strings a caller may switch on. The CLI exit code
// mapping lives in internal/cli.
const (
	CodeUsage            = "usage_error"
	CodeInputNotFound    = "input_not_found"
	CodeUnsupportedInput = "unsupported_input"
	CodeBackendFailed    = "backend_failed"
	CodeTimeout          = "timeout"
	CodeClassNotFound    = "class_not_found"
	CodeInternal         = "internal_error"
	CodeAddrUnmapped     = "E_ADDR_UNMAPPED"
	CodeAddrOutOfRange   = "E_ADDR_OUT_OF_RANGE"
)

// Report is the unified answer. Exactly one command fills the relevant
// sections; the metadata fields are shared by every command.
type Report struct {
	SchemaVersion int    `json:"schema_version"`
	OK            bool   `json:"ok"`
	Command       string `json:"command"`
	Backend       string `json:"backend,omitempty"`
	Detail        string `json:"detail,omitempty"`

	Input Input  `json:"input"`
	Kind  string `json:"kind"`
	// Format is the container format: elf, pe, macho, coff, archive, mz, jar,
	// class, directory or unknown.
	Format string `json:"format"`
	Arch   string `json:"arch,omitempty"`
	Bits   int    `json:"bits,omitempty"`
	OS     string `json:"os,omitempty"`
	// ByteOrder is little or big.
	ByteOrder string `json:"byte_order,omitempty"`
	Language  string `json:"language,omitempty"`
	Runtime   string `json:"runtime,omitempty"`

	Symbols   []Symbol   `json:"symbols,omitempty"`
	Functions []Function `json:"functions,omitempty"`
	// RelatedFunctions lists callers, callees or class methods without parsing
	// their bodies.
	RelatedFunctions []RelatedFunction `json:"related_functions,omitempty"`
	Structs          []Struct          `json:"structs,omitempty"`
	Stack            []StackVar        `json:"stack,omitempty"`
	Sections         []Section         `json:"sections,omitempty"`
	Xrefs            []Xref            `json:"xrefs"`
	Constants        []Constant        `json:"constants,omitempty"`
	Relocations      []Relocation      `json:"relocations,omitempty"`
	Dynamic          *DynamicInfo      `json:"dynamic,omitempty"`
	Strings          []StringRecord    `json:"strings,omitempty"`
	Dump             *DumpResult       `json:"dump,omitempty"`
	Line             *LineInfo         `json:"line,omitempty"`
	// ConstantError carries the stable engine code when a constant search
	// fails. Report.Error stays the command-level usage/backend code.
	ConstantError *ExtractError `json:"constant_error,omitempty"`
	// ConstantGroup is the same-value group id for every match.
	ConstantGroup      string `json:"constant_group,omitempty"`
	ConstantGroupCount int    `json:"constant_group_count,omitempty"`

	// Incomplete lists functions that could not be decoded in a multi-function
	// request. The rest of the answer stays valid.
	Incomplete []Incomplete `json:"incomplete,omitempty"`

	// DataFiles lists the data blobs a --data external source render wrote
	// beside the saved report. Bytes are never encoded; the CLI writes them to
	// Path first.
	DataFiles []DataFile `json:"data_files,omitempty"`

	// CallTargets maps a text address to the recovered function name that owns
	// it. It lets renderers name internal call targets that fall outside the
	// paginated Functions list.
	CallTargets map[string]string `json:"call_targets,omitempty"`

	// Extract is the typed data extraction result.
	Extract *ExtractedData `json:"extract,omitempty"`

	// Disassembly, LowIR, SSAIR and Source carry rendered text. A mode fills
	// only the layer it was asked for.
	Disassembly string `json:"disassembly,omitempty"`
	LowIR       string `json:"lowir,omitempty"`
	SSAIR       string `json:"ssair,omitempty"`
	Source      string `json:"source,omitempty"`

	Java *JavaResult `json:"java,omitempty"`

	Diagnostics []Diagnostic `json:"diagnostics"`
	Stats       *Stats       `json:"stats,omitempty"`
	Truncated   []string     `json:"truncated,omitempty"`
	Error       *Error       `json:"error,omitempty"`
}

// Input identifies the bytes an answer describes.
type Input struct {
	Path    string `json:"path"`
	AbsPath string `json:"abs_path,omitempty"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256,omitempty"`
}

// Symbol is one named address.
type Symbol struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Mangled   string `json:"mangled,omitempty"`
	Demangled string `json:"demangled,omitempty"`
	Address   uint64 `json:"address,omitempty"`
	Size      uint64 `json:"size,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Imported  bool   `json:"imported,omitempty"`
	Dynamic   bool   `json:"dynamic,omitempty"`
	Library   string `json:"library,omitempty"`
	Source    string `json:"source,omitempty"`
}

// Function is one recovered code unit. Source names the discovery channel:
// symbol, eh_frame, function_start, init_array, plt, entry, call_target or
// scan. Trusted is true only for metadata-backed starts.
type Function struct {
	ID              string `json:"id,omitempty"`
	Name            string `json:"name"`
	Address         uint64 `json:"address,omitempty"`
	Size            uint64 `json:"size,omitempty"`
	Source          string `json:"source,omitempty"`
	Trusted         bool   `json:"trusted"`
	Mode            string `json:"mode,omitempty"`
	Extended        bool   `json:"extended,omitempty"`
	ExtensionCapped bool   `json:"extension_capped,omitempty"`
	OriginalSize    uint64 `json:"original_size,omitempty"`
}

// Section is one image section. Executable comes from the loader's executable
// ranges, not from format-specific flags. FileBacked is false for a zero-fill
// section.
type Section struct {
	Name           string `json:"name"`
	VirtualAddress uint64 `json:"vaddr"`
	FileOffset     uint64 `json:"offset"`
	FileSize       uint64 `json:"file_size"`
	MemorySize     uint64 `json:"memory_size"`
	Flags          uint64 `json:"flags,omitempty"`
	Executable     bool   `json:"executable"`
	Writable       bool   `json:"writable"`
	FileBacked     bool   `json:"file_backed"`
}

// Xref is one direct reference to the requested address.
type Xref struct {
	// From is the compatibility spelling. FromAddress is the canonical field;
	// both carry the same value in an emitted report.
	From           uint64 `json:"from"`
	FromAddress    uint64 `json:"from_address"`
	To             uint64 `json:"to"`
	Kind           string `json:"kind"`
	RefType        string `json:"ref_type,omitempty"`
	Instruction    string `json:"instruction,omitempty"`
	Bytes          string `json:"bytes,omitempty"`
	Size           int    `json:"size,omitempty"`
	Section        string `json:"section,omitempty"`
	Function       uint64 `json:"function,omitempty"`
	FunctionName   string `json:"function_name,omitempty"`
	BoundarySource string `json:"boundary_source,omitempty"`
	Confidence     string `json:"confidence"`
}

// Relocation is one loader-written fix.
type Relocation struct {
	Address    uint64 `json:"address"`
	FileOffset uint64 `json:"file_offset,omitempty"`
	Type       string `json:"type,omitempty"`
	Symbol     string `json:"symbol,omitempty"`
	Value      uint64 `json:"value,omitempty"`
	Section    string `json:"section,omitempty"`
}

// DynamicInfo is the dynamic dependency and symbol surface.
type DynamicInfo struct {
	Libraries []string `json:"libraries,omitempty"`
	Symbols   []Symbol `json:"symbols,omitempty"`
}

// StringRecord is one printable run extracted from a section.
type StringRecord struct {
	Address    uint64 `json:"address"`
	FileOffset uint64 `json:"file_offset"`
	Section    string `json:"section"`
	Length     uint64 `json:"length"`
	Encoding   string `json:"encoding"`
	Value      string `json:"value"`
}

// DumpLine is one hex row.
type DumpLine struct {
	Address uint64 `json:"address"`
	Hex     string `json:"hex"`
	ASCII   string `json:"ascii"`
}

// DumpResult is one section or address range dump.
type DumpResult struct {
	Address    uint64     `json:"address"`
	FileOffset uint64     `json:"file_offset"`
	Section    string     `json:"section,omitempty"`
	Size       uint64     `json:"size"`
	Lines      []DumpLine `json:"lines"`
}

// LineInfo is one addr2line answer.
type LineInfo struct {
	Address  uint64 `json:"address"`
	Found    bool   `json:"found"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Function string `json:"function,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// RelatedFunction is a caller, callee or class method reported beside a
// focused lift. It is metadata: the function body was not parsed.
type RelatedFunction struct {
	Address  uint64 `json:"address,omitempty"`
	Name     string `json:"name"`
	Relation string `json:"relation"`
}

// Constant is one searched value and its provenance.
type Constant struct {
	Address        uint64 `json:"address"`
	FileOffset     uint64 `json:"file_offset"`
	Section        string `json:"section,omitempty"`
	Kind           string `json:"kind"`
	Size           uint64 `json:"size"`
	Preview        string `json:"preview,omitempty"`
	RawHex         string `json:"raw_hex,omitempty"`
	RawBytes       uint64 `json:"raw_bytes,omitempty"`
	RawTruncated   bool   `json:"raw_truncated,omitempty"`
	SameValueGroup string `json:"same_value_group,omitempty"`
	SameValueCount int    `json:"same_value_count,omitempty"`
}

// ExtractedData is one value decoded from a file address.
type ExtractedData struct {
	Address         uint64        `json:"address"`
	FileOffset      uint64        `json:"file_offset"`
	Kind            string        `json:"kind"`
	Size            uint64        `json:"size"`
	Truncated       bool          `json:"truncated"`
	Section         string        `json:"section,omitempty"`
	Source          string        `json:"source,omitempty"`
	Encoding        string        `json:"encoding,omitempty"`
	RawBytes        []byte        `json:"raw_bytes,omitempty"`
	StringValue     string        `json:"string_value,omitempty"`
	UintValue       *uint64       `json:"uint_value,omitempty"`
	IntValue        *int64        `json:"int_value,omitempty"`
	FloatValue      *float64      `json:"float_value,omitempty"`
	PointerValue    *uint64       `json:"pointer_value,omitempty"`
	ResolvedAddress uint64        `json:"resolved_address,omitempty"`
	Error           *ExtractError `json:"error,omitempty"`
}

// ExtractError is one extraction failure.
type ExtractError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// DataFile is one external data blob.
type DataFile struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	Base    uint64 `json:"base"`
	Size    uint64 `json:"size"`
	Section string `json:"section,omitempty"`
	Bytes   []byte `json:"-"`
}

// Incomplete is one function a batch decode could not handle.
type Incomplete struct {
	Address uint64 `json:"address"`
	Name    string `json:"name,omitempty"`
	Error   string `json:"error"`
}

// Struct mirrors core/structrecover.Struct. The JSON field names match the
// yaklang `reify lift --json` output so a caller can diff the two directly.
type Struct struct {
	ID           string  `json:"id,omitempty"`
	Name         string  `json:"name,omitempty"`
	Size         int64   `json:"size"`
	Fields       []Field `json:"fields"`
	Members      []int64 `json:"members,omitempty"`
	Hits         int     `json:"hits"`
	Conflicts    int     `json:"conflicts,omitempty"`
	Score        float64 `json:"score,omitempty"`
	Confidence   float64 `json:"confidence"`
	Union        bool    `json:"union,omitempty"`
	UnionMembers []Field `json:"union_members,omitempty"`
	Recursive    bool    `json:"recursive,omitempty"`
	Stack        bool    `json:"stack,omitempty"`
	Interior     bool    `json:"interior,omitempty"`
	FixedBase    bool    `json:"fixed_base,omitempty"`
	Flavor       string  `json:"flavor,omitempty"`
}

// Field mirrors core/structrecover.Field.
type Field struct {
	Offset          int64   `json:"offset"`
	Size            int64   `json:"size"`
	Kind            string  `json:"kind"`
	Name            string  `json:"name,omitempty"`
	Stride          int64   `json:"stride,omitempty"`
	Count           int64   `json:"count,omitempty"`
	PointerTo       int64   `json:"pointer_to,omitempty"`
	CharPointer     bool    `json:"char_pointer,omitempty"`
	Char            bool    `json:"char,omitempty"`
	PointerDepth    int     `json:"pointer_depth,omitempty"`
	Pointee         string  `json:"pointee,omitempty"`
	Unsigned        bool    `json:"unsigned,omitempty"`
	FunctionPointer bool    `json:"function_pointer,omitempty"`
	Nested          *Struct `json:"nested,omitempty"`
	Read            bool    `json:"read,omitempty"`
	Write           bool    `json:"write,omitempty"`
	Hits            int     `json:"hits"`
	Confidence      float64 `json:"confidence"`
}

// StackVar mirrors core/structrecover.StackVar.
type StackVar struct {
	ID        string  `json:"id,omitempty"`
	FuncID    int64   `json:"func_id"`
	Offset    int64   `json:"offset"`
	Size      int64   `json:"size"`
	Aggregate bool    `json:"aggregate,omitempty"`
	Fields    []Field `json:"fields,omitempty"`
	Object    int64   `json:"object,omitempty"`
	Flavor    string  `json:"flavor,omitempty"`
}

// JavaResult is the javajive answer.
type JavaResult struct {
	Classes      []JavaClass `json:"classes"`
	TotalClasses int         `json:"total_classes"`
	Source       string      `json:"source,omitempty"`
	SourceClass  string      `json:"source_class,omitempty"`
}

// JavaClass is one parsed .class file.
type JavaClass struct {
	ID           string       `json:"id,omitempty"`
	Name         string       `json:"name"`
	InternalName string       `json:"internal_name,omitempty"`
	Super        string       `json:"super,omitempty"`
	Interfaces   []string     `json:"interfaces,omitempty"`
	AccessFlags  []string     `json:"access_flags,omitempty"`
	Major        int          `json:"major_version,omitempty"`
	Minor        int          `json:"minor_version,omitempty"`
	Fields       []JavaMember `json:"fields,omitempty"`
	Methods      []JavaMember `json:"methods,omitempty"`
	FieldCount   int          `json:"field_count"`
	MethodCount  int          `json:"method_count"`
	SourceFile   string       `json:"source_file,omitempty"`
}

// JavaMember is a field or method of a Java class.
type JavaMember struct {
	Name        string   `json:"name"`
	Descriptor  string   `json:"descriptor,omitempty"`
	Type        string   `json:"type,omitempty"`
	AccessFlags []string `json:"access_flags,omitempty"`
}

// Diagnostic is one non-fatal finding.
type Diagnostic struct {
	Severity string `json:"severity"`
	Code     string `json:"code,omitempty"`
	Message  string `json:"message"`
}

// Stats records counts and timing.
type Stats struct {
	SymbolsTotal       int            `json:"symbols_total,omitempty"`
	FunctionsTotal     int            `json:"functions_total,omitempty"`
	StructsTotal       int            `json:"structs_total,omitempty"`
	ClassesTotal       int            `json:"classes_total,omitempty"`
	Instructions       int            `json:"instructions,omitempty"`
	LowIRFunctions     int            `json:"lowir_functions,omitempty"`
	LowIRBlocks        int            `json:"lowir_blocks,omitempty"`
	LowIRValues        int            `json:"lowir_values,omitempty"`
	Sections           int            `json:"sections,omitempty"`
	XrefsTotal         int            `json:"xrefs_total,omitempty"`
	ConstantsTotal     int            `json:"constants_total,omitempty"`
	RelocationsTotal   int            `json:"relocations_total,omitempty"`
	StringsTotal       int            `json:"strings_total,omitempty"`
	DynamicSymbols     int            `json:"dynamic_symbols_total,omitempty"`
	ConstantGroups     int            `json:"constant_groups,omitempty"`
	ElapsedMS          int64          `json:"elapsed_ms,omitempty"`
	LiftMS             int64          `json:"lift_ms,omitempty"`
	RecoverMS          int64          `json:"recover_ms,omitempty"`
	TruncatedSymbols   int            `json:"truncated_symbols,omitempty"`
	TruncatedFunctions int            `json:"truncated_functions,omitempty"`
	Boundaries         *BoundaryStats `json:"boundaries,omitempty"`
}

// BoundaryStats mirrors core.BoundaryStats so a caller can see which channel
// produced each function.
type BoundaryStats struct {
	Symbol        int `json:"symbol"`
	EHFrame       int `json:"eh_frame"`
	FunctionStart int `json:"function_start"`
	InitArray     int `json:"init_array"`
	PLT           int `json:"plt"`
	Entry         int `json:"entry"`
	Call          int `json:"call_target"`
	Scan          int `json:"scan"`
	Duplicates    int `json:"duplicates"`
}

// Error is the machine-readable failure. A non-nil Error always pairs with
// OK=false; the process exit code is derived from Code, not from Message.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Backend string `json:"backend,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// DescribeInput fills the shared input block. It hashes files up to 512 MiB;
// a larger file is described by size only so one call cannot read it twice.
func DescribeInput(path string) (Input, error) {
	stat, err := os.Stat(path)
	if err != nil {
		return Input{}, err
	}
	result := Input{Path: path, Size: stat.Size()}
	if abs, err := filepath.Abs(path); err == nil {
		result.AbsPath = abs
	}
	if !stat.Mode().IsRegular() || stat.Size() > 512<<20 {
		return result, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return result, err
	}
	result.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return result, nil
}

// New returns a report with the version, command and empty diagnostics.
func New(command string) *Report {
	return &Report{
		SchemaVersion: Version,
		OK:            true,
		Command:       command,
		Diagnostics:   []Diagnostic{},
	}
}

// Fail marks the report as failed and attaches a structured error.
func (r *Report) Fail(code, message string) *Report {
	r.OK = false
	r.Error = &Error{Code: code, Message: message, Backend: r.Backend}
	r.Diagnostics = append(r.Diagnostics, Diagnostic{Severity: "error", Code: code, Message: message})
	return r
}

// AddDiagnostic appends one finding.
func (r *Report) AddDiagnostic(severity, code, message string) {
	r.Diagnostics = append(r.Diagnostics, Diagnostic{Severity: severity, Code: code, Message: message})
}

// MarkTruncated records that a list was cut and why.
func (r *Report) MarkTruncated(field string) {
	for _, item := range r.Truncated {
		if item == field {
			return
		}
	}
	r.Truncated = append(r.Truncated, field)
}
