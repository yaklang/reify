package native

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/yaklang/yaklang/common/yak/reify"
	"github.com/yaklang/yaklang/common/yak/reify/core"
	"github.com/yaklang/yaklang/common/yak/reify/core/asm2lowir"
	corexref "github.com/yaklang/yaklang/common/yak/reify/core/xref"

	"github.com/yaklang/reify/schema"
)

// Calls returns one level of direct call edges around a function. It uses the
// same boundary and xref passes as the other commands, so an external debug
// file changes names here as well.
func Calls(ctx context.Context, path string, o Options) (*schema.Report, error) {
	report := schema.New("calls")
	report.Backend = schema.BackendYaklangReify
	artifact, _, err := reify.Inspect(ctx, path, liftOptions(o)...)
	if err != nil {
		return report, err
	}
	defer artifact.Close()
	fillArtifactMeta(report, artifact)
	boundaries, _, err := asm2lowir.Discover(artifact, asm2lowir.WithAll())
	if err != nil {
		return report, mapBackendError(err)
	}
	address, err := callTargetAddress(boundaries, o.Function, o.Address)
	if err != nil {
		report.Fail(schema.CodeUsage, err.Error())
		return report, nil
	}
	name := functionNameAt(boundaries, address)
	direction := strings.ToLower(strings.TrimSpace(o.CallDirection))
	if direction == "" {
		direction = "both"
	}
	if direction != "both" && direction != "callers" && direction != "callees" {
		report.Fail(schema.CodeUsage, fmt.Sprintf("unknown call direction %q: use callers, callees or both", direction))
		return report, nil
	}
	report.Functions = []schema.Function{{
		ID: functionID(address, name), Name: name, Address: address, Size: functionSizeAt(boundaries, address),
		Source: "boundary", Trusted: true, Confidence: "exact",
	}}
	report.Function = &report.Functions[0]

	edges := make([]schema.CallEdge, 0)
	if direction == "callers" || direction == "both" {
		scan, scanErr := corexref.Scan(ctx, artifact, corexref.Options{
			Targets: []uint64{address}, Discover: true, IncludeRelocations: true,
			IncludeDataPointers: true, IncludeGOT: true,
		})
		if scanErr != nil {
			return report, mapBackendError(scanErr)
		}
		for _, ref := range scan.Refs {
			if string(ref.Kind) != "call" {
				continue
			}
			edges = append(edges, schema.CallEdge{
				Caller: ref.FuncAddress, CallerName: ref.FuncName, Callee: address, CalleeName: name,
				Site: ref.From, SiteOffset: ref.From, Kind: string(ref.Kind), Resolved: true,
				Instruction: ref.Instruction, Depth: 1,
			})
		}
	}
	if direction == "callees" || direction == "both" {
		boundary := boundaryAt(boundaries, address)
		if boundary != nil {
			region, regionErr := artifact.ExecutableRegionAt(boundary.Address, boundary.Size)
			if regionErr == nil {
				dis, disErr := asm2lowir.Disassemble(ctx, artifact, asm2lowir.WithRegion(region))
				if disErr == nil {
					tmp := schema.New("disasm")
					tmp.CallTargets = map[string]string{}
					for _, item := range boundaries {
						tmp.CallTargets[fmt.Sprintf("0x%x", item.Address)] = item.Name
					}
					fillInstructions(tmp, artifact, dis.Text, "calls,imports", false)
					for _, instruction := range tmp.Instructions {
						kind := instruction.TargetKind
						if kind != "call" && kind != "import" {
							continue
						}
						resolved := instruction.TargetAddress != 0 && instruction.TargetKind == "call"
						calleeName := instruction.Target
						if instruction.TargetAddress != 0 {
							if name := functionNameAt(boundaries, instruction.TargetAddress); name != "" {
								calleeName = name
							}
						}
						if calleeName == "" && instruction.TargetAddress != 0 {
							calleeName = fmt.Sprintf("sub_0x%x", instruction.TargetAddress)
						}
						edges = append(edges, schema.CallEdge{
							Caller: address, CallerName: name, Callee: instruction.TargetAddress,
							CalleeName: calleeName, Site: instruction.Address, SiteOffset: instruction.Address,
							Kind: kind, Resolved: resolved, Instruction: instruction.Text, Depth: 1,
						})
					}
				}
			}
		}
	}
	sort.SliceStable(edges, func(i, j int) bool { return edges[i].Site < edges[j].Site })
	report.Calls = edges
	report.Stats.CallsTotal = len(edges)
	report.Stats.ElapsedMS = 0
	return report, nil
}

func callTargetAddress(boundaries []core.FunctionBoundary, name, rawAddress string) (uint64, error) {
	if strings.TrimSpace(rawAddress) != "" {
		value, err := strconv.ParseUint(strings.TrimSpace(rawAddress), 0, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid --addr %q: %w", rawAddress, err)
		}
		return value, nil
	}
	if strings.TrimSpace(name) != "" {
		for _, boundary := range boundaries {
			if boundary.Name == name || fmt.Sprintf("sub_0x%x", boundary.Address) == name {
				return boundary.Address, nil
			}
		}
	}
	return 0, fmt.Errorf("calls requires --func NAME or --addr 0xADDR")
}

func functionNameAt(boundaries []core.FunctionBoundary, address uint64) string {
	for _, boundary := range boundaries {
		if boundary.Address == address {
			if boundary.Name != "" {
				return boundary.Name
			}
			return fmt.Sprintf("sub_0x%x", address)
		}
	}
	return fmt.Sprintf("sub_0x%x", address)
}

func functionSizeAt(boundaries []core.FunctionBoundary, address uint64) uint64 {
	for _, boundary := range boundaries {
		if boundary.Address == address {
			return boundary.Size
		}
	}
	return 0
}

func boundaryAt(boundaries []core.FunctionBoundary, address uint64) *core.FunctionBoundary {
	for index := range boundaries {
		if boundaries[index].Address == address {
			return &boundaries[index]
		}
	}
	return nil
}
