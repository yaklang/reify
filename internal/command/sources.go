package command

import "github.com/yaklang/yaklang/common/yak/binary/service"

// XrefSources is the explicit xref source selection. The zero value means all
// sources, matching the default of reify xref.
type XrefSources = service.XrefSources

// AllXrefSources selects every source.
func AllXrefSources() XrefSources { return service.AllXrefSources() }

// ParseXrefSources parses "insn,reloc,got,data". Empty and "all" mean every
// source.
func ParseXrefSources(raw string) (XrefSources, error) {
	return service.ParseXrefSources(raw)
}
