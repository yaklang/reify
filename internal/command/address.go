package command

import "github.com/yaklang/yaklang/common/yak/binary/service"

// ParseAddressInputs parses address strings from --address/--addresses and an
// optional address file. Entries may be comma-separated and a leading @ names
// an address file. The CLI and MCP share this parser so batch address syntax
// stays identical.
func ParseAddressInputs(primary, extra, file string, readFile func(string) ([]byte, error)) ([]uint64, error) {
	return service.ParseAddressInputs(primary, extra, file, readFile)
}

// ParseAddressRange parses "START:END", "START-END" or a single address.
func ParseAddressRange(value string) (uint64, uint64, error) {
	return service.ParseAddressRange(value)
}
