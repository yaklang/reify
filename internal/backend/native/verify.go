package native

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"

	"github.com/yaklang/yaklang/common/yak/reify"

	"github.com/yaklang/reify/schema"
)

// Verify samples one address through independent paths and compares the
// answers. A mismatch is a real contract failure, not a warning.
func Verify(ctx context.Context, path string, o Options) (*schema.Report, error) {
	report := schema.New("verify")
	report.Backend = schema.BackendYaklangReify
	artifact, release, err := inspectArtifact(ctx, path, o, false)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer release()
	fillArtifactMeta(report, artifact)
	fillPacking(ctx, report, artifact)

	result := &schema.Verification{Address: o.LineAddress}
	failedRequired := false
	degraded := false
	check := func(name string, required bool, status, detail string) {
		result.Checks = append(result.Checks, schema.VerifyCheck{
			Name: name, OK: status == "ok", Status: status, Required: required, Detail: detail,
		})
		switch status {
		case "ok":
		case "skipped":
			degraded = true
		default:
			if required {
				failedRequired = true
			} else {
				degraded = true
			}
		}
	}
	checkStatus := func(ok bool) string {
		if ok {
			return "ok"
		}
		return "failed"
	}
	section, mapped := artifact.Image.SectionAt(o.LineAddress)
	sectionText := ""
	if mapped {
		sectionText = section.Name
	}
	check("address_mapped", true, checkStatus(mapped), "section="+sectionText)

	virtual := reify.ExtractFromArtifact(artifact, reify.ExtractRequest{
		Address: o.LineAddress, Kind: reify.ExtractKindBytes, Size: 8,
	})
	fileOffset := reify.ExtractFromArtifact(artifact, reify.ExtractRequest{
		Address: virtual.FileOffset, FileOffset: true, Kind: reify.ExtractKindBytes, Size: 8,
	})
	check("virtual_file_bytes_equal", true, checkStatus(bytes.Equal(virtual.RawBytes, fileOffset.RawBytes)),
		fmt.Sprintf("virtual=%x file=%x", virtual.RawBytes, fileOffset.RawBytes))

	boundaries, _, discoverErr := discoverBoundaries(ctx, artifact)
	owner := ""
	lookupAddr := o.LineAddress
	if discoverErr == nil {
		findOwner := func(addr uint64) string {
			for _, boundary := range boundaries {
				if boundary.Address <= addr && addr < boundary.Address+boundary.Size {
					if boundary.Name != "" {
						return boundary.Name
					}
					return fmt.Sprintf("sub_0x%x", boundary.Address)
				}
			}
			return ""
		}
		owner = findOwner(o.LineAddress)
		if owner == "" && artifact.Target.Architecture == "ppc64" && sectionText == ".opd" {
			var descTarget uint64
			if artifact.Hints != nil && len(artifact.Hints.OpdDescriptors) > 0 {
				descTarget = artifact.Hints.OpdDescriptors[o.LineAddress]
			}
			if descTarget == 0 && artifact.Image != nil {
				for _, r := range artifact.Image.Relocations {
					if r.Address == o.LineAddress && r.Value != 0 {
						descTarget = r.Value
						break
					}
				}
			}
			if descTarget == 0 && len(virtual.RawBytes) == 8 {
				if artifact.Target.ByteOrder == "little" {
					descTarget = binary.LittleEndian.Uint64(virtual.RawBytes)
				} else {
					descTarget = binary.BigEndian.Uint64(virtual.RawBytes)
				}
			}
			if descTarget != 0 {
				if found := findOwner(descTarget); found != "" {
					owner = found
					lookupAddr = descTarget
				}
			}
		}
	}
	check("function_boundary", true, checkStatus(owner != ""), "function="+owner)

	lineFound := false
	lineDetail := ""
	debugPath := o.DebugFile
	if debugPath == "" && o.Debuglink == "auto" {
		debugPath = "auto"
	}
	if debugPath == "auto" {
		debugPath = discoverDebugFile(artifact)
	}
	if debugPath != "" {
		if file, line, function, ok := externalLine(debugPath, o.LineAddress); ok {
			lineFound = true
			lineDetail = fmt.Sprintf("file=%s line=%d function=%s", file, line, function)
		}
	}
	if !lineFound {
		line := reify.Addr2LineFromArtifact(artifact, o.LineAddress)
		if !line.Found && lookupAddr != o.LineAddress {
			line = reify.Addr2LineFromArtifact(artifact, lookupAddr)
		}
		lineFound = line.Found
		lineDetail = fmt.Sprintf("file=%s line=%d", line.File, line.Line)
	}
	if !lineFound {
		if artifact.DWARF == nil {
			check("line_table", false, "skipped", "no DWARF line info on this input or its debug file")
		} else {
			check("line_table", false, "failed", fmt.Sprintf("no line entry for 0x%x", o.LineAddress))
		}
	} else {
		check("line_table", false, "ok", lineDetail)
	}

	result.OK = !failedRequired
	switch {
	case !result.OK:
		result.Status = "failed"
	case degraded:
		result.Status = "degraded"
	default:
		result.Status = "ok"
	}
	report.Verification = result
	return report, nil
}
