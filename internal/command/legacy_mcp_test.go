package command_test

import (
	"reflect"
	"strings"

	bin "github.com/yaklang/yaklang/common/yak/binary/service"
)

func legacyParamKeys(typ reflect.Type) map[string]bool {
	keys := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		tag := strings.SplitN(field.Tag.Get("json"), ",", 2)[0]
		if tag != "" && tag != "-" {
			keys[tag] = true
		}
	}
	return keys
}

// translateLegacyMCPCall maps the historical per-command MCP tool names used
// by older parity cases onto the unified four-tool MCP contract.
func translateLegacyMCPCall(name string, args map[string]any) (string, map[string]any) {
	merged := map[string]any{}
	for key, value := range args {
		if key == "target_endian" {
			if _, has := args["endian"]; !has {
				merged["endian"] = value
			}
			continue
		}
		merged[key] = value
	}
	if _, hasDetail := merged["detail"]; !hasDetail && name != "reify_structs" {
		// Historical per-command MCP tools defaulted to full output (except
		// structs); unified tool schemas carry the same defaults.
		merged["detail"] = "full"
	}
	newName := name
	var allowed map[string]bool
	switch name {
	case "reify_detect":
		newName = "reify_inspect"
		merged["view"] = "detect"
		allowed = legacyParamKeys(reflect.TypeOf(bin.InspectParams{}))
	case "reify_entry":
		newName = "reify_inspect"
		merged["view"] = "entry"
		allowed = legacyParamKeys(reflect.TypeOf(bin.InspectParams{}))
	case "reify_verify":
		newName = "reify_inspect"
		merged["view"] = "verify"
		allowed = legacyParamKeys(reflect.TypeOf(bin.InspectParams{}))
	case "reify_symbols":
		newName = "reify_inspect"
		merged["view"] = "symbols"
		allowed = legacyParamKeys(reflect.TypeOf(bin.InspectParams{}))
	case "reify_functions":
		newName = "reify_inspect"
		merged["view"] = "functions"
		if view, ok := merged["view"]; ok {
			_ = view
		}
		if oldView, ok := args["view"].(string); ok && oldView != "" {
			merged["functions_view"] = oldView
		}
		allowed = legacyParamKeys(reflect.TypeOf(bin.InspectParams{}))
	case "reify_sections":
		newName = "reify_inspect"
		merged["view"] = "sections"
		if sectionName, ok := merged["name"].(string); ok {
			if _, has := merged["filter"]; !has {
				merged["filter"] = sectionName
			}
			delete(merged, "name")
		}
		allowed = legacyParamKeys(reflect.TypeOf(bin.InspectParams{}))
	case "reify_imports":
		newName = "reify_inspect"
		merged["view"] = "imports"
		allowed = legacyParamKeys(reflect.TypeOf(bin.InspectParams{}))
	case "reify_relocs":
		newName = "reify_inspect"
		merged["view"] = "relocs"
		allowed = legacyParamKeys(reflect.TypeOf(bin.InspectParams{}))
	case "reify_dynamic":
		newName = "reify_inspect"
		merged["view"] = "dynamic"
		allowed = legacyParamKeys(reflect.TypeOf(bin.InspectParams{}))
	case "reify_debuglink":
		newName = "reify_inspect"
		merged["view"] = "debuglink"
		if verify, ok := merged["verify"]; ok {
			merged["debuglink_verify"] = verify
			delete(merged, "verify")
		}
		allowed = legacyParamKeys(reflect.TypeOf(bin.InspectParams{}))
	case "reify_calls":
		newName, merged["action"] = "reify_analyze", "calls"
		allowed = legacyParamKeys(reflect.TypeOf(bin.AnalyzeParams{}))
	case "reify_structs":
		newName, merged["action"] = "reify_analyze", "structs"
		allowed = legacyParamKeys(reflect.TypeOf(bin.AnalyzeParams{}))
	case "reify_lift":
		newName, merged["action"] = "reify_analyze", "lift"
		allowed = legacyParamKeys(reflect.TypeOf(bin.AnalyzeParams{}))
	case "reify_source":
		newName, merged["action"] = "reify_analyze", "source"
		allowed = legacyParamKeys(reflect.TypeOf(bin.AnalyzeParams{}))
	case "reify_disasm":
		newName, merged["action"] = "reify_analyze", "disasm"
		allowed = legacyParamKeys(reflect.TypeOf(bin.AnalyzeParams{}))
	case "reify_explain":
		newName, merged["action"] = "reify_analyze", "explain"
		allowed = legacyParamKeys(reflect.TypeOf(bin.AnalyzeParams{}))
	case "reify_trace":
		newName, merged["action"] = "reify_analyze", "trace"
		allowed = legacyParamKeys(reflect.TypeOf(bin.AnalyzeParams{}))
	case "reify_addr2line":
		newName, merged["action"] = "reify_analyze", "addr2line"
		allowed = legacyParamKeys(reflect.TypeOf(bin.AnalyzeParams{}))
	case "reify_java":
		newName, merged["action"] = "reify_analyze", "java"
		allowed = legacyParamKeys(reflect.TypeOf(bin.AnalyzeParams{}))
	case "reify_table":
		newName, merged["action"] = "reify_search", "table"
		allowed = legacyParamKeys(reflect.TypeOf(bin.SearchParams{}))
	case "reify_extract":
		newName, merged["action"] = "reify_search", "extract"
		allowed = legacyParamKeys(reflect.TypeOf(bin.SearchParams{}))
	case "reify_xref":
		newName, merged["action"] = "reify_search", "xref"
		allowed = legacyParamKeys(reflect.TypeOf(bin.SearchParams{}))
	case "reify_dump":
		newName, merged["action"] = "reify_search", "dump"
		allowed = legacyParamKeys(reflect.TypeOf(bin.SearchParams{}))
	case "reify_strings":
		newName, merged["action"] = "reify_search", "strings"
		if count, ok := merged["count"]; ok {
			merged["strings_count"] = count
			delete(merged, "count")
		}
		allowed = legacyParamKeys(reflect.TypeOf(bin.SearchParams{}))
	case "reify_constants":
		newName, merged["action"] = "reify_search", "constants"
		allowed = legacyParamKeys(reflect.TypeOf(bin.SearchParams{}))
	case "reify_search":
		newName, merged["action"] = "reify_search", "search"
		allowed = legacyParamKeys(reflect.TypeOf(bin.SearchParams{}))
	case "reify_project_create":
		newName, merged["op"] = "reify_project", "create"
		allowed = legacyParamKeys(reflect.TypeOf(bin.ProjectParams{}))
	case "reify_project_list":
		newName, merged["op"] = "reify_project", "list"
		allowed = legacyParamKeys(reflect.TypeOf(bin.ProjectParams{}))
	case "reify_project_stats":
		newName, merged["op"] = "reify_project", "stats"
		allowed = legacyParamKeys(reflect.TypeOf(bin.ProjectParams{}))
	case "reify_project_gc":
		newName, merged["op"] = "reify_project", "gc"
		allowed = legacyParamKeys(reflect.TypeOf(bin.ProjectParams{}))
	case "reify_project_analyze":
		newName, merged["op"] = "reify_project", "analyze"
		allowed = legacyParamKeys(reflect.TypeOf(bin.ProjectParams{}))
	case "reify_project_read":
		newName, merged["op"] = "reify_project", "read"
		allowed = legacyParamKeys(reflect.TypeOf(bin.ProjectParams{}))
	default:
		allowed = map[string]bool{}
		for _, typ := range []reflect.Type{reflect.TypeOf(bin.InspectParams{}), reflect.TypeOf(bin.AnalyzeParams{}), reflect.TypeOf(bin.SearchParams{}), reflect.TypeOf(bin.ProjectParams{})} {
			for key := range legacyParamKeys(typ) {
				allowed[key] = true
			}
		}
	}
	filtered := map[string]any{}
	for key, value := range merged {
		if allowed[key] {
			filtered[key] = value
		}
	}
	return newName, filtered
}
