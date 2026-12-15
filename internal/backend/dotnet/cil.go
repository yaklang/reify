package dotnet

import (
	"debug/pe"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"strings"
	"unicode/utf16"
)

// EHClauseKind classifies one ECMA-335 Part II §25.4.6 exception handling clause.
type EHClauseKind string

const (
	EHClauseCatch   EHClauseKind = "catch"
	EHClauseFilter  EHClauseKind = "filter"
	EHClauseFinally EHClauseKind = "finally"
	EHClauseFault   EHClauseKind = "fault"
)

// EHClause describes one protected try region and its handler region.
type EHClause struct {
	Kind          EHClauseKind
	TryOffset     uint32
	TryLength     uint32
	HandlerOffset uint32
	HandlerLength uint32
	ClassToken    uint32
	CatchType     string
	FilterOffset  uint32
}

// CILMethodBody is the decoded ECMA-335 method header, bytecode stream, local
// variable types, and exception handling clauses.
type CILMethodBody struct {
	Method         methodDefRow
	Signature      methodSig
	ParamNames     []string
	GenericParams  []string
	MaxStack       uint16
	CodeRVA        uint32
	CodeSize       uint32
	LocalVarSigTok uint32
	LocalTypes     []string
	Insns          []CILInsn
	EHClauses      []EHClause
	Diagnostics    []string
}

// CILInsn is one decoded ECMA-335 Part III CIL instruction.
type CILInsn struct {
	Offset     uint32 // IL byte offset from method code start
	Size       uint32
	Raw        []byte
	Op         uint16 // 0x00..0xff for 1-byte, 0xfe00..0xfeff for 2-byte prefix
	Mnemonic   string
	OperandStr string
	IntArg     int64
	FloatArg   float64
	Token      uint32
	Targets    []uint32 // resolved IL offsets for branch / switch / leave
	Invalid    bool
}

type methodSig struct {
	hasThis    bool
	genericCnt int
	returnType string
	paramTypes []string
	parsed     bool
}

func (a *assembly) readBlob(idx uint32) []byte {
	if idx == 0 || uint64(idx) >= uint64(len(a.blobHeap)) {
		return nil
	}
	n, hdr := readCompressedUint(a.blobHeap[idx:])
	if hdr == 0 {
		return nil
	}
	start := uint64(idx) + uint64(hdr)
	if start > uint64(len(a.blobHeap)) || uint64(n) > uint64(len(a.blobHeap))-start {
		return nil
	}
	return a.blobHeap[start : start+uint64(n)]
}

func (a *assembly) readUserString(token uint32) string {
	if (token >> 24) != 0x70 {
		return ""
	}
	off := token & 0x00ffffff
	if off == 0 || uint64(off) >= uint64(len(a.usHeap)) {
		return ""
	}
	n, hdr := readCompressedUint(a.usHeap[off:])
	if hdr == 0 || n == 0 {
		return ""
	}
	start := uint64(off) + uint64(hdr)
	if start >= uint64(len(a.usHeap)) || uint64(n) > uint64(len(a.usHeap))-start {
		return ""
	}
	raw := a.usHeap[start : start+uint64(n)]
	byteLen := len(raw)
	if byteLen > 0 {
		byteLen-- // terminal byte
	}
	byteLen &^= 1
	u16 := make([]uint16, byteLen/2)
	for i := range u16 {
		u16[i] = binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
	}
	return string(utf16.Decode(u16))
}

type sigReader struct {
	data []byte
	pos  int
}

func (r *sigReader) readByte() (byte, bool) {
	if r.pos >= len(r.data) {
		return 0, false
	}
	b := r.data[r.pos]
	r.pos++
	return b, true
}

func (r *sigReader) readCompressed() (uint32, bool) {
	if r.pos >= len(r.data) {
		return 0, false
	}
	v, n := readCompressedUint(r.data[r.pos:])
	if n == 0 {
		return 0, false
	}
	r.pos += n
	return v, true
}

func (a *assembly) parseTypeSig(r *sigReader, depth int) string {
	if depth > 12 {
		return "object"
	}
	et, ok := r.readByte()
	if !ok {
		return "object"
	}
	switch et {
	case 0x01:
		return "void"
	case 0x02:
		return "bool"
	case 0x03:
		return "char"
	case 0x04:
		return "sbyte"
	case 0x05:
		return "byte"
	case 0x06:
		return "short"
	case 0x07:
		return "ushort"
	case 0x08:
		return "int"
	case 0x09:
		return "uint"
	case 0x0a:
		return "long"
	case 0x0b:
		return "ulong"
	case 0x0c:
		return "float"
	case 0x0d:
		return "double"
	case 0x0e:
		return "string"
	case 0x0f: // PTR
		return a.parseTypeSig(r, depth+1) + "*"
	case 0x10: // BYREF
		return "ref " + a.parseTypeSig(r, depth+1)
	case 0x11, 0x12: // VALUETYPE, CLASS (TypeDefOrRefOrSpecEncoded)
		enc, ok := r.readCompressed()
		if !ok {
			return "object"
		}
		return a.resolveTypeDefOrRefCoded(enc)
	case 0x13: // VAR (class generic param index)
		idx, _ := r.readCompressed()
		return fmt.Sprintf("T%d", idx)
	case 0x14: // ARRAY
		elem := a.parseTypeSig(r, depth+1)
		rank, _ := r.readCompressed()
		if numSizes, ok := r.readCompressed(); ok {
			for i := uint32(0); i < numSizes; i++ {
				_, _ = r.readCompressed()
			}
		}
		if numLo, ok := r.readCompressed(); ok {
			for i := uint32(0); i < numLo; i++ {
				_, _ = r.readCompressed()
			}
		}
		if rank <= 1 {
			return elem + "[]"
		}
		return elem + "[" + strings.Repeat(",", int(rank-1)) + "]"
	case 0x15: // GENERICINST
		base := a.parseTypeSig(r, depth+1)
		// Strip C# generic arity suffix (`1, `2) for clean C# syntax.
		if tick := strings.IndexByte(base, '`'); tick > 0 {
			base = base[:tick]
		}
		argCnt, _ := r.readCompressed()
		args := make([]string, 0, argCnt)
		for i := uint32(0); i < argCnt && i < 16; i++ {
			args = append(args, a.parseTypeSig(r, depth+1))
		}
		return base + "<" + strings.Join(args, ", ") + ">"
	case 0x18:
		return "nint"
	case 0x19:
		return "nuint"
	case 0x1c:
		return "object"
	case 0x1d: // SZARRAY
		return a.parseTypeSig(r, depth+1) + "[]"
	case 0x1e: // MVAR (method generic param index)
		idx, _ := r.readCompressed()
		return fmt.Sprintf("M%d", idx)
	case 0x1f, 0x20: // CMOD_REQD, CMOD_OPT
		_, _ = r.readCompressed()
		return a.parseTypeSig(r, depth+1)
	case 0x45: // PINNED
		return a.parseTypeSig(r, depth+1)
	default:
		return "object"
	}
}

func (a *assembly) resolveTypeDefOrRefCoded(enc uint32) string {
	tag := enc & 0x3
	row := enc >> 2
	switch tag {
	case 0: // TypeDef
		return a.resolveToken(0x02000000 | row)
	case 1: // TypeRef
		return a.resolveToken(0x01000000 | row)
	case 2: // TypeSpec
		return a.resolveToken(0x1b000000 | row)
	default:
		return fmt.Sprintf("Type_0x%x", enc)
	}
}

func (a *assembly) parseMethodSig(blobIdx uint32) methodSig {
	blob := a.readBlob(blobIdx)
	if len(blob) < 2 {
		return methodSig{returnType: "void"}
	}
	r := &sigReader{data: blob}
	cc, ok := r.readByte()
	if !ok {
		return methodSig{returnType: "void"}
	}
	sig := methodSig{
		hasThis: (cc & 0x20) != 0,
		parsed:  true,
	}
	if (cc & 0x10) != 0 { // GENERIC
		if gc, ok := r.readCompressed(); ok {
			sig.genericCnt = int(gc)
		}
	}
	paramCnt, ok := r.readCompressed()
	if !ok || paramCnt > 128 {
		return methodSig{returnType: "void"}
	}
	sig.returnType = a.parseTypeSig(r, 0)
	sig.paramTypes = make([]string, 0, paramCnt)
	for i := uint32(0); i < paramCnt; i++ {
		sig.paramTypes = append(sig.paramTypes, a.parseTypeSig(r, 0))
	}
	return sig
}

func (a *assembly) parseLocalVarSig(tok uint32) []string {
	if (tok >> 24) != 0x11 {
		return nil
	}
	row := int(tok & 0x00ffffff)
	if row < 1 || row > len(a.standAloneSigs) {
		return nil
	}
	blob := a.readBlob(a.standAloneSigs[row-1])
	if len(blob) < 2 || blob[0] != 0x07 { // LOCAL_SIG = 0x07
		return nil
	}
	r := &sigReader{data: blob[1:]}
	cnt, ok := r.readCompressed()
	if !ok || cnt > 256 {
		return nil
	}
	out := make([]string, 0, cnt)
	for i := uint32(0); i < cnt; i++ {
		out = append(out, a.parseTypeSig(r, 0))
	}
	return out
}

func (a *assembly) parseMethodSpecArgs(blobIdx uint32) []string {
	blob := a.readBlob(blobIdx)
	if len(blob) < 2 || blob[0] != 0x0a { // GENERICINST = 0x0a
		return nil
	}
	r := &sigReader{data: blob[1:]}
	cnt, ok := r.readCompressed()
	if !ok || cnt > 32 {
		return nil
	}
	out := make([]string, 0, cnt)
	for i := uint32(0); i < cnt; i++ {
		out = append(out, a.parseTypeSig(r, 0))
	}
	return out
}

func (a *assembly) resolveToken(tok uint32) string {
	tbl := tok >> 24
	row := int(tok & 0x00ffffff)
	switch tbl {
	case 0x01: // TypeRef
		if row >= 1 && row <= len(a.typeRefs) {
			tr := a.typeRefs[row-1]
			if tr.namespace != "" {
				return tr.namespace + "." + tr.name
			}
			return tr.name
		}
	case 0x02: // TypeDef
		if row >= 1 && row <= len(a.types) {
			td := a.types[row-1]
			if td.namespace != "" {
				return td.namespace + "." + td.name
			}
			return td.name
		}
	case 0x04: // Field
		if row >= 1 && row <= len(a.fields) {
			f := a.fields[row-1]
			if f.owner != "" {
				return f.owner + "." + f.name
			}
			return f.name
		}
	case 0x06: // MethodDef
		if row >= 1 && row <= len(a.methods) {
			m := a.methods[row-1]
			if m.owner != "" {
				return m.owner + "." + m.name
			}
			return m.name
		}
	case 0x0a: // MemberRef
		if row >= 1 && row <= len(a.memberRefs) {
			mr := a.memberRefs[row-1]
			parent := a.resolveToken(mr.parentToken)
			if parent != "" {
				return parent + "." + mr.name
			}
			return mr.name
		}
	case 0x1b: // TypeSpec
		if row >= 1 && row <= len(a.typeSpecs) {
			blob := a.readBlob(a.typeSpecs[row-1])
			if len(blob) > 0 {
				return a.parseTypeSig(&sigReader{data: blob}, 0)
			}
		}
	case 0x2b: // MethodSpec
		if row >= 1 && row <= len(a.methodSpecs) {
			ms := a.methodSpecs[row-1]
			base := a.resolveToken(ms.methodToken)
			args := a.parseMethodSpecArgs(ms.instBlob)
			if len(args) > 0 {
				return base + "<" + strings.Join(args, ", ") + ">"
			}
			return base
		}
	case 0x70: // UserString
		return fmt.Sprintf("%q", a.readUserString(tok))
	}
	return fmt.Sprintf("token_0x%08x", tok)
}

func (a *assembly) resolveCallSig(tok uint32) (name string, sig methodSig) {
	name = a.resolveToken(tok)
	tbl := tok >> 24
	row := int(tok & 0x00ffffff)
	switch tbl {
	case 0x06: // MethodDef
		if row >= 1 && row <= len(a.methods) {
			sig = a.parseMethodSig(a.methods[row-1].sig)
		}
	case 0x0a: // MemberRef
		if row >= 1 && row <= len(a.memberRefs) {
			sig = a.parseMethodSig(a.memberRefs[row-1].sig)
		}
	case 0x2b: // MethodSpec
		if row >= 1 && row <= len(a.methodSpecs) {
			_, sig = a.resolveCallSig(a.methodSpecs[row-1].methodToken)
			if instArgs := a.parseMethodSpecArgs(a.methodSpecs[row-1].instBlob); len(instArgs) > 0 {
				sig.returnType = substituteGenericTokens(sig.returnType, "M", instArgs)
				params := make([]string, len(sig.paramTypes))
				for i, pt := range sig.paramTypes {
					params[i] = substituteGenericTokens(pt, "M", instArgs)
				}
				sig.paramTypes = params
			}
		}
	}
	return name, sig
}

func (a *assembly) resolveFieldType(tok uint32) string {
	tbl := tok >> 24
	row := int(tok & 0x00ffffff)
	var blobIdx uint32
	switch tbl {
	case 0x04: // Field
		if row >= 1 && row <= len(a.fields) {
			blobIdx = a.fields[row-1].sig
		}
	case 0x0a: // MemberRef
		if row >= 1 && row <= len(a.memberRefs) {
			blobIdx = a.memberRefs[row-1].sig
		}
	}
	blob := a.readBlob(blobIdx)
	if len(blob) >= 2 && blob[0] == 0x06 { // FIELD = 0x06
		return a.parseTypeSig(&sigReader{data: blob[1:]}, 0)
	}
	return "object"
}

func substituteGenericTokens(typ, prefix string, args []string) string {
	if len(args) == 0 || typ == "" {
		return typ
	}
	for i := len(args) - 1; i >= 0; i-- {
		if args[i] == "" {
			continue
		}
		tok := fmt.Sprintf("%s%d", prefix, i)
		if !strings.Contains(typ, tok) {
			continue
		}
		var sb strings.Builder
		for pos := 0; pos < len(typ); {
			idx := strings.Index(typ[pos:], tok)
			if idx < 0 {
				sb.WriteString(typ[pos:])
				break
			}
			abs := pos + idx
			beforeOK := abs == 0 || !isCSIdentChar(typ[abs-1])
			after := abs + len(tok)
			afterOK := after == len(typ) || !isCSIdentChar(typ[after])
			sb.WriteString(typ[pos:abs])
			if beforeOK && afterOK {
				sb.WriteString(args[i])
			} else {
				sb.WriteString(tok)
			}
			pos = after
		}
		typ = sb.String()
	}
	return typ
}

func (a *assembly) methodParamNames(methodIdx int, paramCount int) []string {
	out := make([]string, paramCount)
	for i := range out {
		out[i] = fmt.Sprintf("arg%d", i)
	}
	if methodIdx < 0 || methodIdx >= len(a.methods) || len(a.params) == 0 {
		return out
	}
	start := int(a.methods[methodIdx].paramList)
	if start < 1 || start > len(a.params) {
		return out
	}
	end := len(a.params) + 1
	if methodIdx+1 < len(a.methods) && int(a.methods[methodIdx+1].paramList) >= start {
		end = int(a.methods[methodIdx+1].paramList)
	}
	if end > len(a.params)+1 {
		end = len(a.params) + 1
	}
	for p := start; p < end; p++ {
		pr := a.params[p-1]
		if pr.sequence >= 1 && int(pr.sequence) <= len(out) && pr.name != "" {
			out[pr.sequence-1] = pr.name
		}
	}
	return out
}

func (a *assembly) methodGenericParams(tok uint32) []string {
	var out []string
	for _, gp := range a.genericParams {
		if gp.ownerToken == tok && gp.name != "" {
			out = append(out, gp.name)
		}
	}
	return out
}

// decodeMethodBody reads and decodes the ECMA-335 Tiny/Fat method body, EH
// clauses, and CIL instructions for method index mIdx.
func (a *assembly) decodeMethodBody(f *os.File, pf *pe.File, mIdx int) (*CILMethodBody, error) {
	m := a.methods[mIdx]
	if m.rva == 0 {
		return nil, fmt.Errorf("dotnet: method %s has RVA 0 (abstract, extern, or runtime-implemented)", m.qualifiedName())
	}
	sig := a.parseMethodSig(m.sig)
	body := &CILMethodBody{
		Method:        m,
		Signature:     sig,
		ParamNames:    a.methodParamNames(mIdx, len(sig.paramTypes)),
		GenericParams: a.methodGenericParams(m.token),
	}

	// Read leading 12 bytes to inspect Tiny vs Fat method header.
	hdrBytes, err := readRVA(f, pf, m.rva, 12)
	if err != nil || len(hdrBytes) < 1 {
		return nil, fmt.Errorf("dotnet: cannot read method body header at RVA 0x%x: %w", m.rva, err)
	}
	fmtBits := hdrBytes[0] & 0x03
	var hdrSize uint32
	var moreSects bool
	switch fmtBits {
	case 0x02: // Tiny header (1 byte)
		hdrSize = 1
		body.CodeSize = uint32(hdrBytes[0] >> 2)
		body.MaxStack = 8
	case 0x03: // Fat header (12 bytes)
		if len(hdrBytes) < 12 {
			return nil, fmt.Errorf("dotnet: truncated fat method header at RVA 0x%x", m.rva)
		}
		flagsAndSize := binary.LittleEndian.Uint16(hdrBytes[0:2])
		hdrSize = uint32(flagsAndSize>>12) * 4
		if hdrSize < 12 {
			return nil, fmt.Errorf("dotnet: invalid fat method header size %d at RVA 0x%x", hdrSize, m.rva)
		}
		moreSects = (flagsAndSize & 0x08) != 0
		body.MaxStack = binary.LittleEndian.Uint16(hdrBytes[2:4])
		body.CodeSize = binary.LittleEndian.Uint32(hdrBytes[4:8])
		body.LocalVarSigTok = binary.LittleEndian.Uint32(hdrBytes[8:12])
		if body.LocalVarSigTok != 0 {
			body.LocalTypes = a.parseLocalVarSig(body.LocalVarSigTok)
		}
	default:
		return nil, fmt.Errorf("dotnet: invalid CIL method header flags 0x%02x at RVA 0x%x", hdrBytes[0], m.rva)
	}

	if body.CodeSize > 16<<20 {
		return nil, fmt.Errorf("dotnet: method %s code size %d exceeds 16 MiB limit", m.qualifiedName(), body.CodeSize)
	}
	body.CodeRVA = m.rva + hdrSize
	codeBytes, err := readRVA(f, pf, body.CodeRVA, body.CodeSize)
	if err != nil || uint32(len(codeBytes)) < body.CodeSize {
		return nil, fmt.Errorf("dotnet: truncated CIL body for %s at RVA 0x%x (want %d bytes)", m.qualifiedName(), body.CodeRVA, body.CodeSize)
	}

	body.Insns, body.Diagnostics = a.decodeCILStream(codeBytes)

	// Parse optional EH sections aligned to 4-byte boundary after IL body.
	if moreSects {
		sectRVA := (body.CodeRVA + body.CodeSize + 3) &^ 3
		eh, ehDiags := a.parseEHSections(f, pf, sectRVA)
		body.EHClauses = eh
		body.Diagnostics = append(body.Diagnostics, ehDiags...)
	}
	return body, nil
}

func (a *assembly) parseEHSections(f *os.File, pf *pe.File, rva uint32) ([]EHClause, []string) {
	var clauses []EHClause
	var diags []string
	curRVA := rva
	for iter := 0; iter < 16; iter++ {
		hdr, err := readRVA(f, pf, curRVA, 4)
		if err != nil || len(hdr) < 4 {
			diags = append(diags, fmt.Sprintf("truncated EH section header at RVA 0x%x", curRVA))
			break
		}
		flags := hdr[0]
		isEH := (flags & 0x3f) == 0x01
		isFat := (flags & 0x40) != 0
		hasMore := (flags & 0x80) != 0

		var dataSize uint32
		if isFat {
			dataSize = uint32(hdr[1]) | (uint32(hdr[2]) << 8) | (uint32(hdr[3]) << 16)
		} else {
			dataSize = uint32(hdr[1])
		}
		if dataSize < 4 || dataSize > 1<<20 {
			diags = append(diags, fmt.Sprintf("invalid EH section size %d at RVA 0x%x", dataSize, curRVA))
			break
		}
		raw, err := readRVA(f, pf, curRVA, dataSize)
		if err != nil || uint32(len(raw)) < dataSize {
			diags = append(diags, fmt.Sprintf("truncated EH section data at RVA 0x%x", curRVA))
			break
		}
		if isEH {
			payload := raw[4:]
			if isFat {
				for off := 0; off+24 <= len(payload); off += 24 {
					cFlags := binary.LittleEndian.Uint32(payload[off : off+4])
					cl := EHClause{
						Kind:          ehKindFromFlags(cFlags),
						TryOffset:     binary.LittleEndian.Uint32(payload[off+4 : off+8]),
						TryLength:     binary.LittleEndian.Uint32(payload[off+8 : off+12]),
						HandlerOffset: binary.LittleEndian.Uint32(payload[off+12 : off+16]),
						HandlerLength: binary.LittleEndian.Uint32(payload[off+16 : off+20]),
					}
					tokOrFilter := binary.LittleEndian.Uint32(payload[off+20 : off+24])
					if cl.Kind == EHClauseCatch {
						cl.ClassToken = tokOrFilter
						cl.CatchType = a.resolveToken(tokOrFilter)
					} else if cl.Kind == EHClauseFilter {
						cl.FilterOffset = tokOrFilter
					}
					clauses = append(clauses, cl)
				}
			} else {
				for off := 0; off+12 <= len(payload); off += 12 {
					cFlags := uint32(binary.LittleEndian.Uint16(payload[off : off+2]))
					cl := EHClause{
						Kind:          ehKindFromFlags(cFlags),
						TryOffset:     uint32(binary.LittleEndian.Uint16(payload[off+2 : off+4])),
						TryLength:     uint32(payload[off+4]),
						HandlerOffset: uint32(binary.LittleEndian.Uint16(payload[off+5 : off+7])),
						HandlerLength: uint32(payload[off+7]),
					}
					tokOrFilter := binary.LittleEndian.Uint32(payload[off+8 : off+12])
					if cl.Kind == EHClauseCatch {
						cl.ClassToken = tokOrFilter
						cl.CatchType = a.resolveToken(tokOrFilter)
					} else if cl.Kind == EHClauseFilter {
						cl.FilterOffset = tokOrFilter
					}
					clauses = append(clauses, cl)
				}
			}
		}
		if !hasMore {
			break
		}
		curRVA = (curRVA + dataSize + 3) &^ 3
	}
	return clauses, diags
}

func ehKindFromFlags(flags uint32) EHClauseKind {
	switch flags {
	case 0x0000:
		return EHClauseCatch
	case 0x0001:
		return EHClauseFilter
	case 0x0002:
		return EHClauseFinally
	case 0x0004:
		return EHClauseFault
	default:
		return EHClauseCatch
	}
}

func (a *assembly) decodeCILStream(code []byte) ([]CILInsn, []string) {
	var out []CILInsn
	var diags []string
	n := uint32(len(code))
	for pos := uint32(0); pos < n; {
		start := pos
		b0 := code[pos]
		pos++
		var op uint16
		if b0 == 0xfe {
			if pos >= n {
				diags = append(diags, fmt.Sprintf("truncated 0xFE prefix at IL_%04x", start))
				break
			}
			op = 0xfe00 | uint16(code[pos])
			pos++
		} else {
			op = uint16(b0)
		}

		ins := CILInsn{Offset: start, Op: op}
		need := func(k uint32) bool {
			if pos+k > n {
				ins.Invalid = true
				ins.Mnemonic = fmt.Sprintf(".truncated_0x%02x", op)
				diags = append(diags, fmt.Sprintf("truncated operand for opcode 0x%02x at IL_%04x", op, start))
				pos = n
				return false
			}
			return true
		}

		switch op {
		// Zero-operand opcodes
		case 0x00:
			ins.Mnemonic = "nop"
		case 0x01:
			ins.Mnemonic = "break"
		case 0x02, 0x03, 0x04, 0x05:
			ins.Mnemonic = fmt.Sprintf("ldarg.%d", op-0x02)
			ins.IntArg = int64(op - 0x02)
		case 0x06, 0x07, 0x08, 0x09:
			ins.Mnemonic = fmt.Sprintf("ldloc.%d", op-0x06)
			ins.IntArg = int64(op - 0x06)
		case 0x0a, 0x0b, 0x0c, 0x0d:
			ins.Mnemonic = fmt.Sprintf("stloc.%d", op-0x0a)
			ins.IntArg = int64(op - 0x0a)
		case 0x14:
			ins.Mnemonic = "ldnull"
		case 0x15:
			ins.Mnemonic = "ldc.i4.m1"
			ins.IntArg = -1
		case 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e:
			ins.Mnemonic = fmt.Sprintf("ldc.i4.%d", op-0x16)
			ins.IntArg = int64(op - 0x16)
		case 0x25:
			ins.Mnemonic = "dup"
		case 0x26:
			ins.Mnemonic = "pop"
		case 0x2a:
			ins.Mnemonic = "ret"
		case 0x46:
			ins.Mnemonic = "ldind.i1"
		case 0x47:
			ins.Mnemonic = "ldind.u1"
		case 0x48:
			ins.Mnemonic = "ldind.i2"
		case 0x49:
			ins.Mnemonic = "ldind.u2"
		case 0x4a:
			ins.Mnemonic = "ldind.i4"
		case 0x4b:
			ins.Mnemonic = "ldind.u4"
		case 0x4c:
			ins.Mnemonic = "ldind.i8"
		case 0x4d:
			ins.Mnemonic = "ldind.i"
		case 0x4e:
			ins.Mnemonic = "ldind.r4"
		case 0x4f:
			ins.Mnemonic = "ldind.r8"
		case 0x50:
			ins.Mnemonic = "ldind.ref"
		case 0x51:
			ins.Mnemonic = "stind.ref"
		case 0x52:
			ins.Mnemonic = "stind.i1"
		case 0x53:
			ins.Mnemonic = "stind.i2"
		case 0x54:
			ins.Mnemonic = "stind.i4"
		case 0x55:
			ins.Mnemonic = "stind.i8"
		case 0x56:
			ins.Mnemonic = "stind.r4"
		case 0x57:
			ins.Mnemonic = "stind.r8"
		case 0x58:
			ins.Mnemonic = "add"
		case 0x59:
			ins.Mnemonic = "sub"
		case 0x5a:
			ins.Mnemonic = "mul"
		case 0x5b:
			ins.Mnemonic = "div"
		case 0x5c:
			ins.Mnemonic = "div.un"
		case 0x5d:
			ins.Mnemonic = "rem"
		case 0x5e:
			ins.Mnemonic = "rem.un"
		case 0x5f:
			ins.Mnemonic = "and"
		case 0x60:
			ins.Mnemonic = "or"
		case 0x61:
			ins.Mnemonic = "xor"
		case 0x62:
			ins.Mnemonic = "shl"
		case 0x63:
			ins.Mnemonic = "shr"
		case 0x64:
			ins.Mnemonic = "shr.un"
		case 0x65:
			ins.Mnemonic = "neg"
		case 0x66:
			ins.Mnemonic = "not"
		case 0x67:
			ins.Mnemonic = "conv.i1"
		case 0x68:
			ins.Mnemonic = "conv.i2"
		case 0x69:
			ins.Mnemonic = "conv.i4"
		case 0x6a:
			ins.Mnemonic = "conv.i8"
		case 0x6b:
			ins.Mnemonic = "conv.r4"
		case 0x6c:
			ins.Mnemonic = "conv.r8"
		case 0x6d:
			ins.Mnemonic = "conv.u4"
		case 0x6e:
			ins.Mnemonic = "conv.u8"
		case 0x76:
			ins.Mnemonic = "conv.r.un"
		case 0x7a:
			ins.Mnemonic = "throw"
		case 0x82:
			ins.Mnemonic = "conv.ovf.i1.un"
		case 0x83:
			ins.Mnemonic = "conv.ovf.i2.un"
		case 0x84:
			ins.Mnemonic = "conv.ovf.i4.un"
		case 0x85:
			ins.Mnemonic = "conv.ovf.i8.un"
		case 0x86:
			ins.Mnemonic = "conv.ovf.u1.un"
		case 0x87:
			ins.Mnemonic = "conv.ovf.u2.un"
		case 0x88:
			ins.Mnemonic = "conv.ovf.u4.un"
		case 0x89:
			ins.Mnemonic = "conv.ovf.u8.un"
		case 0x8a:
			ins.Mnemonic = "conv.ovf.i.un"
		case 0x8b:
			ins.Mnemonic = "conv.ovf.u.un"
		case 0x8e:
			ins.Mnemonic = "ldlen"
		case 0x90:
			ins.Mnemonic = "ldelem.i1"
		case 0x91:
			ins.Mnemonic = "ldelem.u1"
		case 0x92:
			ins.Mnemonic = "ldelem.i2"
		case 0x93:
			ins.Mnemonic = "ldelem.u2"
		case 0x94:
			ins.Mnemonic = "ldelem.i4"
		case 0x95:
			ins.Mnemonic = "ldelem.u4"
		case 0x96:
			ins.Mnemonic = "ldelem.i8"
		case 0x97:
			ins.Mnemonic = "ldelem.i"
		case 0x98:
			ins.Mnemonic = "ldelem.r4"
		case 0x99:
			ins.Mnemonic = "ldelem.r8"
		case 0x9a:
			ins.Mnemonic = "ldelem.ref"
		case 0x9b:
			ins.Mnemonic = "stelem.i"
		case 0x9c:
			ins.Mnemonic = "stelem.i1"
		case 0x9d:
			ins.Mnemonic = "stelem.i2"
		case 0x9e:
			ins.Mnemonic = "stelem.i4"
		case 0x9f:
			ins.Mnemonic = "stelem.i8"
		case 0xa0:
			ins.Mnemonic = "stelem.r4"
		case 0xa1:
			ins.Mnemonic = "stelem.r8"
		case 0xa2:
			ins.Mnemonic = "stelem.ref"
		case 0xb3:
			ins.Mnemonic = "conv.ovf.i1"
		case 0xb4:
			ins.Mnemonic = "conv.ovf.u1"
		case 0xb5:
			ins.Mnemonic = "conv.ovf.i2"
		case 0xb6:
			ins.Mnemonic = "conv.ovf.u2"
		case 0xb7:
			ins.Mnemonic = "conv.ovf.i4"
		case 0xb8:
			ins.Mnemonic = "conv.ovf.u4"
		case 0xb9:
			ins.Mnemonic = "conv.ovf.i8"
		case 0xba:
			ins.Mnemonic = "conv.ovf.u8"
		case 0xd1:
			ins.Mnemonic = "conv.u2"
		case 0xd2:
			ins.Mnemonic = "conv.u1"
		case 0xd3:
			ins.Mnemonic = "conv.i"
		case 0xd4:
			ins.Mnemonic = "conv.ovf.i"
		case 0xd5:
			ins.Mnemonic = "conv.ovf.u"
		case 0xd6:
			ins.Mnemonic = "add.ovf"
		case 0xd7:
			ins.Mnemonic = "add.ovf.un"
		case 0xd8:
			ins.Mnemonic = "mul.ovf"
		case 0xd9:
			ins.Mnemonic = "mul.ovf.un"
		case 0xda:
			ins.Mnemonic = "sub.ovf"
		case 0xdb:
			ins.Mnemonic = "sub.ovf.un"
		case 0xdc:
			ins.Mnemonic = "endfinally"
		case 0xdf:
			ins.Mnemonic = "stind.i"
		case 0xe0:
			ins.Mnemonic = "conv.u"

		// 1-byte u8/i8 operand opcodes
		case 0x0e, 0x0f, 0x10, 0x11, 0x12, 0x13:
			if need(1) {
				v := code[pos]
				pos++
				ins.IntArg = int64(v)
				ins.Mnemonic = map[uint16]string{
					0x0e: "ldarg.s", 0x0f: "ldarga.s", 0x10: "starg.s",
					0x11: "ldloc.s", 0x12: "ldloca.s", 0x13: "stloc.s",
				}[op]
				ins.OperandStr = fmt.Sprintf("%d", v)
			}
		case 0x1f: // ldc.i4.s
			if need(1) {
				v := int8(code[pos])
				pos++
				ins.Mnemonic = "ldc.i4.s"
				ins.IntArg = int64(v)
				ins.OperandStr = fmt.Sprintf("%d", v)
			}

		// 4-byte immediate numeric constants
		case 0x20: // ldc.i4
			if need(4) {
				v := int32(binary.LittleEndian.Uint32(code[pos : pos+4]))
				pos += 4
				ins.Mnemonic = "ldc.i4"
				ins.IntArg = int64(v)
				ins.OperandStr = fmt.Sprintf("%d", v)
			}
		case 0x21: // ldc.i8
			if need(8) {
				v := int64(binary.LittleEndian.Uint64(code[pos : pos+8]))
				pos += 8
				ins.Mnemonic = "ldc.i8"
				ins.IntArg = v
				ins.OperandStr = fmt.Sprintf("%d", v)
			}
		case 0x22: // ldc.r4
			if need(4) {
				v := math.Float32frombits(binary.LittleEndian.Uint32(code[pos : pos+4]))
				pos += 4
				ins.Mnemonic = "ldc.r4"
				ins.FloatArg = float64(v)
				ins.OperandStr = fmt.Sprintf("%g", v)
			}
		case 0x23: // ldc.r8
			if need(8) {
				v := math.Float64frombits(binary.LittleEndian.Uint64(code[pos : pos+8]))
				pos += 8
				ins.Mnemonic = "ldc.r8"
				ins.FloatArg = v
				ins.OperandStr = fmt.Sprintf("%g", v)
			}

		// Short branches (1-byte signed relative offset from next IL instruction)
		case 0x2b, 0x2c, 0x2d, 0x2e, 0x2f, 0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37, 0xde:
			if need(1) {
				rel := int8(code[pos])
				pos++
				target := uint32(int64(pos) + int64(rel))
				ins.Targets = []uint32{target}
				ins.Mnemonic = shortBranchName(op)
				ins.OperandStr = fmt.Sprintf("IL_%04x", target)
			}

		// Long branches (4-byte signed relative offset from next IL instruction)
		case 0x38, 0x39, 0x3a, 0x3b, 0x3c, 0x3d, 0x3e, 0x3f, 0x40, 0x41, 0x42, 0x43, 0x44, 0xdd:
			if need(4) {
				rel := int32(binary.LittleEndian.Uint32(code[pos : pos+4]))
				pos += 4
				target := uint32(int64(pos) + int64(rel))
				ins.Targets = []uint32{target}
				ins.Mnemonic = longBranchName(op)
				ins.OperandStr = fmt.Sprintf("IL_%04x", target)
			}

		// switch (count u32 + count * i32 rel offsets)
		case 0x45:
			ins.Mnemonic = "switch"
			if need(4) {
				cnt := binary.LittleEndian.Uint32(code[pos : pos+4])
				pos += 4
				if cnt > 4096 || !need(cnt*4) {
					ins.Invalid = true
				} else {
					base := pos + cnt*4
					ins.Targets = make([]uint32, cnt)
					labels := make([]string, cnt)
					for i := uint32(0); i < cnt; i++ {
						rel := int32(binary.LittleEndian.Uint32(code[pos : pos+4]))
						pos += 4
						t := uint32(int64(base) + int64(rel))
						ins.Targets[i] = t
						labels[i] = fmt.Sprintf("IL_%04x", t)
					}
					ins.OperandStr = "(" + strings.Join(labels, ", ") + ")"
				}
			}

		// 4-byte metadata token opcodes
		case 0x27, 0x28, 0x29, 0x6f, 0x70, 0x71, 0x72, 0x73, 0x74, 0x75, 0x79,
			0x7b, 0x7c, 0x7d, 0x7e, 0x7f, 0x80, 0x81, 0x8c, 0x8d, 0x8f, 0xa3, 0xa4, 0xa5, 0xd0:
			if need(4) {
				tok := binary.LittleEndian.Uint32(code[pos : pos+4])
				pos += 4
				ins.Token = tok
				ins.Mnemonic = tokenOpName(op)
				ins.OperandStr = a.resolveToken(tok)
			}

		// Two-byte 0xFE prefixed opcodes
		case 0xfe01:
			ins.Mnemonic = "ceq"
		case 0xfe02:
			ins.Mnemonic = "cgt"
		case 0xfe03:
			ins.Mnemonic = "cgt.un"
		case 0xfe04:
			ins.Mnemonic = "clt"
		case 0xfe05:
			ins.Mnemonic = "clt.un"
		case 0xfe06, 0xfe07: // ldftn, ldvirtftn
			if need(4) {
				tok := binary.LittleEndian.Uint32(code[pos : pos+4])
				pos += 4
				ins.Token = tok
				if op == 0xfe06 {
					ins.Mnemonic = "ldftn"
				} else {
					ins.Mnemonic = "ldvirtftn"
				}
				ins.OperandStr = a.resolveToken(tok)
			}
		case 0xfe09, 0xfe0a, 0xfe0b, 0xfe0c, 0xfe0d, 0xfe0e: // 2-byte arg/loc index
			if need(2) {
				v := binary.LittleEndian.Uint16(code[pos : pos+2])
				pos += 2
				ins.IntArg = int64(v)
				ins.Mnemonic = map[uint16]string{
					0xfe09: "ldarg", 0xfe0a: "ldarga", 0xfe0b: "starg",
					0xfe0c: "ldloc", 0xfe0d: "ldloca", 0xfe0e: "stloc",
				}[op]
				ins.OperandStr = fmt.Sprintf("%d", v)
			}
		case 0xfe0f:
			ins.Mnemonic = "localloc"
		case 0xfe11:
			ins.Mnemonic = "endfilter"
		case 0xfe12: // unaligned.
			if need(1) {
				ins.IntArg = int64(code[pos])
				pos++
				ins.Mnemonic = "unaligned."
			}
		case 0xfe13:
			ins.Mnemonic = "volatile."
		case 0xfe14:
			ins.Mnemonic = "tail."
		case 0xfe15, 0xfe16, 0xfe1c: // initobj, constrained., sizeof
			if need(4) {
				tok := binary.LittleEndian.Uint32(code[pos : pos+4])
				pos += 4
				ins.Token = tok
				ins.Mnemonic = map[uint16]string{0xfe15: "initobj", 0xfe16: "constrained.", 0xfe1c: "sizeof"}[op]
				ins.OperandStr = a.resolveToken(tok)
			}
		case 0xfe1a:
			ins.Mnemonic = "rethrow"

		default:
			ins.Invalid = true
			ins.Mnemonic = fmt.Sprintf(".unsupported_0x%02x", op)
			diags = append(diags, fmt.Sprintf("cil-unsupported-opcode: 0x%02x at IL_%04x", op, start))
		}

		ins.Size = pos - start
		ins.Raw = append([]byte(nil), code[start:pos]...)
		out = append(out, ins)
	}
	return out, diags
}

func shortBranchName(op uint16) string {
	return map[uint16]string{
		0x2b: "br.s", 0x2c: "brfalse.s", 0x2d: "brtrue.s",
		0x2e: "beq.s", 0x2f: "bge.s", 0x30: "bgt.s", 0x31: "ble.s", 0x32: "blt.s",
		0x33: "bne.un.s", 0x34: "bge.un.s", 0x35: "bgt.un.s", 0x36: "ble.un.s", 0x37: "blt.un.s",
		0xde: "leave.s",
	}[op]
}

func longBranchName(op uint16) string {
	return map[uint16]string{
		0x38: "br", 0x39: "brfalse", 0x3a: "brtrue",
		0x3b: "beq", 0x3c: "bge", 0x3d: "bgt", 0x3e: "ble", 0x3f: "blt",
		0x40: "bne.un", 0x41: "bge.un", 0x42: "bgt.un", 0x43: "ble.un", 0x44: "blt.un",
		0xdd: "leave",
	}[op]
}

func tokenOpName(op uint16) string {
	return map[uint16]string{
		0x27: "jmp", 0x28: "call", 0x29: "calli", 0x6f: "callvirt",
		0x70: "cpobj", 0x71: "ldobj", 0x72: "ldstr", 0x73: "newobj",
		0x74: "castclass", 0x75: "isinst", 0x79: "unbox",
		0x7b: "ldfld", 0x7c: "ldflda", 0x7d: "stfld",
		0x7e: "ldsfld", 0x7f: "ldsflda", 0x80: "stsfld", 0x81: "stobj",
		0x8c: "box", 0x8d: "newarr", 0x8f: "ldelema",
		0xa3: "ldelem", 0xa4: "stelem", 0xa5: "unbox.any", 0xd0: "ldtoken",
	}[op]
}
