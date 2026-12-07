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

	Symbols   []Symbol   `json:"symbols,omitempty"`
	Functions []Function `json:"functions,omitempty"`
	Structs   []Struct   `json:"structs,omitempty"`
	Stack     []StackVar `json:"stack,omitempty"`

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
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Mangled  string `json:"mangled,omitempty"`
	Address  uint64 `json:"address,omitempty"`
	Size     uint64 `json:"size,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Imported bool   `json:"imported,omitempty"`
	Library  string `json:"library,omitempty"`
	Source   string `json:"source,omitempty"`
}

// Function is one recovered code unit.
type Function struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	Address uint64 `json:"address,omitempty"`
	Size    uint64 `json:"size,omitempty"`
	Source  string `json:"source,omitempty"`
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
	SymbolsTotal     int   `json:"symbols_total,omitempty"`
	FunctionsTotal   int   `json:"functions_total,omitempty"`
	StructsTotal     int   `json:"structs_total,omitempty"`
	ClassesTotal     int   `json:"classes_total,omitempty"`
	Instructions     int   `json:"instructions,omitempty"`
	LowIRFunctions   int   `json:"lowir_functions,omitempty"`
	LowIRBlocks      int   `json:"lowir_blocks,omitempty"`
	LowIRValues      int   `json:"lowir_values,omitempty"`
	Sections         int   `json:"sections,omitempty"`
	ElapsedMS        int64 `json:"elapsed_ms,omitempty"`
	LiftMS           int64 `json:"lift_ms,omitempty"`
	RecoverMS        int64 `json:"recover_ms,omitempty"`
	TruncatedSymbols int   `json:"truncated_symbols,omitempty"`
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
