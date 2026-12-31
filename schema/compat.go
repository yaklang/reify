package schema

import yakschema "github.com/yaklang/yaklang/common/yak/binary/schema"

// Version and stable string constants re-exported from the shared schema package.
const Version = yakschema.Version

const (
	BackendYaklangReify = yakschema.BackendYaklangReify
	BackendJavaJive     = yakschema.BackendJavaJive
	BackendDotNet       = yakschema.BackendDotNet
)

const (
	KindNative    = yakschema.KindNative
	KindJava      = yakschema.KindJava
	KindDotNet    = yakschema.KindDotNet
	KindArchive   = yakschema.KindArchive
	KindDirectory = yakschema.KindDirectory
	KindUnknown   = yakschema.KindUnknown
)

const (
	CodeUsage                = yakschema.CodeUsage
	CodeInputNotFound        = yakschema.CodeInputNotFound
	CodeUnsupportedInput     = yakschema.CodeUnsupportedInput
	CodeBackendFailed        = yakschema.CodeBackendFailed
	CodeTimeout              = yakschema.CodeTimeout
	CodeClassNotFound        = yakschema.CodeClassNotFound
	CodeInternal             = yakschema.CodeInternal
	CodeAddrUnmapped         = yakschema.CodeAddrUnmapped
	CodeAddrOutOfRange       = yakschema.CodeAddrOutOfRange
	CodeSourceMapUnavailable = yakschema.CodeSourceMapUnavailable
)

// Type aliases keep the independent reify API source-compatible with the shared schema.
type (
	BatchItem          = yakschema.BatchItem
	BoundaryIssue      = yakschema.BoundaryIssue
	BoundaryStats      = yakschema.BoundaryStats
	CacheInfo          = yakschema.CacheInfo
	CallEdge           = yakschema.CallEdge
	Constant           = yakschema.Constant
	ConstantRef        = yakschema.ConstantRef
	ContextWindow      = yakschema.ContextWindow
	Coverage           = yakschema.Coverage
	DataFile           = yakschema.DataFile
	DebuglinkInfo      = yakschema.DebuglinkInfo
	DescribeOptions    = yakschema.DescribeOptions
	Diagnostic         = yakschema.Diagnostic
	DumpLine           = yakschema.DumpLine
	DumpResult         = yakschema.DumpResult
	DynamicInfo        = yakschema.DynamicInfo
	ELFHeader          = yakschema.ELFHeader
	EntryInfo          = yakschema.EntryInfo
	EntryReport        = yakschema.EntryReport
	Error              = yakschema.Error
	ExtractContext     = yakschema.ExtractContext
	ExtractError       = yakschema.ExtractError
	ExtractedData      = yakschema.ExtractedData
	FDE                = yakschema.FDE
	Field              = yakschema.Field
	Function           = yakschema.Function
	IATInfo            = yakschema.IATInfo
	ImportReachability = yakschema.ImportReachability
	ImportRecord       = yakschema.ImportRecord
	Incomplete         = yakschema.Incomplete
	InlineFrame        = yakschema.InlineFrame
	Input              = yakschema.Input
	Instruction        = yakschema.Instruction
	JavaClass          = yakschema.JavaClass
	JavaMember         = yakschema.JavaMember
	JavaResult         = yakschema.JavaResult
	JumpTable          = yakschema.JumpTable
	LineInfo           = yakschema.LineInfo
	MainCandidate      = yakschema.MainCandidate
	ProgramHeader      = yakschema.ProgramHeader
	RelatedFunction    = yakschema.RelatedFunction
	Relocation         = yakschema.Relocation
	Report             = yakschema.Report
	Section            = yakschema.Section
	SourceInstruction  = yakschema.SourceInstruction
	SourceMapInfo      = yakschema.SourceMapInfo
	SourceMapLine      = yakschema.SourceMapLine
	SourceMapSymbol    = yakschema.SourceMapSymbol
	StackVar           = yakschema.StackVar
	StartMainCall      = yakschema.StartMainCall
	Stats              = yakschema.Stats
	StringRecord       = yakschema.StringRecord
	StringRef          = yakschema.StringRef
	Struct             = yakschema.Struct
	Symbol             = yakschema.Symbol
	TableField         = yakschema.TableField
	TableResult        = yakschema.TableResult
	TableTerminator    = yakschema.TableTerminator
	TraceFunction      = yakschema.TraceFunction
	TraceInfo          = yakschema.TraceInfo
	TraceSectionInfo   = yakschema.TraceSectionInfo
	Verification       = yakschema.Verification
	VerifyCheck        = yakschema.VerifyCheck
	Xref               = yakschema.Xref
	XrefContainer      = yakschema.XrefContainer
)

// HexAddresses rewrites address fields in a JSON-shaped report to 0x strings.
func HexAddresses(root map[string]any) { yakschema.HexAddresses(root) }

// OutputValue decodes a report into the JSON-shaped value used by CLI and MCP.
func OutputValue(report *Report) (any, error) { return yakschema.OutputValue(report) }

// PageInstructions slices structured instruction rows.
func PageInstructions(object map[string]any, limit, offset int) {
	yakschema.PageInstructions(object, limit, offset)
}

// MeasureOutput records output size and clipping flags.
func MeasureOutput(value any, report *Report, summarized bool) {
	yakschema.MeasureOutput(value, report, summarized)
}

// Summarize trims long arrays in a JSON-shaped report.
func Summarize(object map[string]any) { yakschema.Summarize(object) }

// New builds an empty report envelope.
func New(command string) *Report { return yakschema.New(command) }

// DescribeInput inspects a file header and fingerprint.
func DescribeInput(path string) (Input, error) { return yakschema.DescribeInput(path) }

// DescribeInputWith inspects a file header with options.
func DescribeInputWith(path string, options DescribeOptions) (Input, error) {
	return yakschema.DescribeInputWith(path, options)
}
