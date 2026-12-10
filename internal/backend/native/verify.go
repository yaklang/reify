package native

import (
	"bytes"
	"context"
	"fmt"

	"github.com/yaklang/yaklang/common/yak/reify"
	"github.com/yaklang/yaklang/common/yak/reify/core/asm2lowir"

	"github.com/yaklang/reify/schema"
)

// Verify samples one address through independent paths and compares the
// answers. A mismatch is a real contract failure, not a warning.
func Verify(ctx context.Context, path string, o Options) (*schema.Report, error) {
	report := schema.New("verify")
	report.Backend = schema.BackendYaklangReify
	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, mapBackendError(err)
	}
	defer artifact.Close()
	applyDebugFile(artifact, o)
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

	boundaries, _, discoverErr := asm2lowir.Discover(artifact, asm2lowir.WithAll())
	owner := ""
	if discoverErr == nil {
		for _, boundary := range boundaries {
			if boundary.Address <= o.LineAddress && o.LineAddress < boundary.Address+boundary.Size {
				owner = boundary.Name
				if owner == "" {
					owner = fmt.Sprintf("sub_0x%x", boundary.Address)
				}
				break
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
