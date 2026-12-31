package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/yaklang/yaklang/common/yak/reify/project"

	"github.com/yaklang/reify/schema"
	"github.com/yaklang/yaklang/common/yak/binary/service"
)

// runProject dispatches the durable project store verbs. The store owns the
// data; the CLI only parses arguments and renders the envelope.
func runProject(ctx context.Context, args []string, env Env) int {
	f := newFlags("project", env.Stderr)
	function := f.set.String("func", "", "function name, 0xADDR or @0xADDR")
	all := f.set.Bool("all", false, "analyze every function")
	force := f.set.Bool("force", false, "recompute even when a layer is cached")
	dryRun := f.set.Bool("dry-run", true, "report the cleanup plan without deleting; pass --dry-run=false to apply")
	maxSize := f.set.String("max-size", "", "gc size budget, for example 2GB")
	olderThan := f.set.String("older-than", "", "gc age limit, for example 7d or 24h")
	binary := f.set.String("binary", "", "clear target: binary sha256 or path")
	mode := f.set.String("mode", "source", "read mode: source or ssair")
	maxFunctions := f.set.Int("max-functions", 0, "cap analyze --all; 0 analyzes every function")
	timeout := f.Timeout()
	deterministic := f.set.Bool("deterministic", false, "drop timings and paths that change between runs")
	jsonOut := f.JSON()
	positionals, err := f.parse(args)
	if err != nil {
		return usageFail("project", env, *jsonOut, err)
	}
	if len(positionals) == 0 {
		return usageFail("project", env, *jsonOut, fmt.Errorf("project requires a subcommand\nusage: reify project create|list|stats|gc|clear|analyze|read"))
	}
	subcommand, rest := positionals[0], positionals[1:]
	if subcommand == "read" && !*jsonOut {
		// A saved view is source text by default; --json keeps the envelope.
		f.defaultOutputFormat("text")
	}
	duration, err := parseTimeout(*timeout)
	if err != nil {
		return usageFail("project", env, *jsonOut, err)
	}
	storeValue := strings.TrimSpace(*f.Store())
	if storeValue == "" {
		storeValue = project.DefaultStoreDir()
	}
	options := service.Options{
		Timeout:          duration,
		Deterministic:    *deterministic,
		ProjectStore:     storeValue,
		ProjectAll:       *all,
		ProjectForce:     *force,
		ProjectDryRun:    *dryRun,
		ProjectMaxSize:   *maxSize,
		ProjectOlderThan: *olderThan,
		ProjectBinary:    *binary,
		ProjectMode:      *mode,
		ProjectLimit:     *f.Limit(),
		ProjectOffset:    *f.Offset(),
	}
	requireArgs := func(want int, usage string) (bool, int) {
		if len(rest) != want {
			return false, usageFail("project", env, *jsonOut, fmt.Errorf("%s\nusage: %s", usage, usage))
		}
		return true, ExitOK
	}
	switch subcommand {
	case "create":
		if ok, code := requireArgs(1, "project create needs exactly one binary path"); !ok {
			return code
		}
		options.ProjectBinary = rest[0]
		report := service.ProjectCreate(ctx, options)
		return emit(report, *jsonOut, f, env, func() { renderProjectCreate(report, env.Stdout) })
	case "list":
		if ok, code := requireArgs(0, "project list takes no positional argument"); !ok {
			return code
		}
		report := service.ProjectList(ctx, options)
		return emit(report, *jsonOut, f, env, func() { renderProjectList(report, env.Stdout) })
	case "stats":
		if len(rest) > 1 {
			return usageFail("project", env, *jsonOut, fmt.Errorf("project stats takes at most one project id"))
		}
		if len(rest) == 1 {
			options.ProjectID = rest[0]
		}
		report := service.ProjectStats(ctx, options)
		return emit(report, *jsonOut, f, env, func() { renderProjectStats(report, env.Stdout) })
	case "gc":
		if len(rest) > 1 {
			return usageFail("project", env, *jsonOut, fmt.Errorf("project gc takes at most one project id"))
		}
		if len(rest) == 1 {
			options.ProjectID = rest[0]
		}
		report := service.ProjectGC(ctx, options)
		return emit(report, *jsonOut, f, env, func() { renderProjectGC(report, env.Stdout) })
	case "clear":
		if ok, code := requireArgs(0, "project clear takes no positional argument; use --binary"); !ok {
			return code
		}
		if strings.TrimSpace(*binary) == "" {
			return usageFail("project", env, *jsonOut, fmt.Errorf("project clear requires --binary <sha256|path>"))
		}
		report := service.ProjectClear(ctx, options)
		return emit(report, *jsonOut, f, env, func() { renderProjectClear(report, env.Stdout) })
	case "analyze":
		if ok, code := requireArgs(1, "project analyze needs one project id"); !ok {
			return code
		}
		if *all && strings.TrimSpace(*function) != "" {
			return usageFail("project", env, *jsonOut, fmt.Errorf("--all and --func are mutually exclusive"))
		}
		if !*all && strings.TrimSpace(*function) == "" {
			return usageFail("project", env, *jsonOut, fmt.Errorf("project analyze requires --func NAME|0xADDR or --all"))
		}
		options.ProjectID = rest[0]
		options.ProjectFunction = *function
		// project analyze uses --max-functions (0 keeps every function), not
		// the generic list paging default.
		options.ProjectLimit = *maxFunctions
		report := service.ProjectAnalyze(ctx, options)
		return emit(report, *jsonOut, f, env, func() { renderProjectAnalyze(report, env.Stdout) })
	case "read":
		if ok, code := requireArgs(1, "project read needs one project id"); !ok {
			return code
		}
		if strings.TrimSpace(*function) == "" {
			return usageFail("project", env, *jsonOut, fmt.Errorf("project read requires --func NAME|0xADDR"))
		}
		options.ProjectID = rest[0]
		options.ProjectFunction = *function
		report := service.ProjectRead(ctx, options)
		return emit(report, *jsonOut, f, env, func() { renderProjectRead(report, env.Stdout) })
	default:
		return usageFail("project", env, *jsonOut, fmt.Errorf("unknown project subcommand %q (want create, list, stats, gc, clear, analyze or read)", subcommand))
	}
}

func projectField(report *schema.Report, key string) any {
	if report == nil || report.Project == nil {
		return nil
	}
	return report.Project[key]
}

func projectString(report *schema.Report, key string) string {
	value, _ := projectField(report, key).(string)
	return value
}
