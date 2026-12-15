// Command reify is the CLI entry point. It only wires signals and streams;
// every decision lives in internal/cli.
package main

import (
	"context"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"strconv"
	"strings"
	"syscall"

	"github.com/yaklang/reify/internal/cli"
)

func main() {
	os.Exit(run())
}

func parseMemLimit(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	lower := strings.ToLower(s)
	if lower == "off" || lower == "none" || lower == "unlimited" || lower == "-1" {
		return -1, true
	}
	type suffix struct {
		unit string
		mult int64
	}
	suffixes := []suffix{
		{"tib", 1 << 40}, {"gib", 1 << 30}, {"mib", 1 << 20}, {"kib", 1 << 10},
		{"tb", 1 << 40}, {"gb", 1 << 30}, {"mb", 1 << 20}, {"kb", 1 << 10},
		{"t", 1 << 40}, {"g", 1 << 30}, {"m", 1 << 20}, {"k", 1 << 10},
		{"b", 1},
	}
	mult := int64(1)
	numPart := lower
	for _, sf := range suffixes {
		if strings.HasSuffix(lower, sf.unit) {
			numPart = strings.TrimSpace(strings.TrimSuffix(lower, sf.unit))
			mult = sf.mult
			break
		}
	}
	n, err := strconv.ParseInt(numPart, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n * mult, true
}

func run() int {
	if raw := os.Getenv("REIFY_GOMEMLIMIT"); raw != "" {
		if limit, ok := parseMemLimit(raw); ok && limit > 0 {
			debug.SetMemoryLimit(limit)
		}
	} else if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(300 << 20)
	}
	if cpuPath := os.Getenv("REIFY_CPUPROFILE"); cpuPath != "" {
		if f, err := os.Create(cpuPath); err == nil {
			if err := pprof.StartCPUProfile(f); err == nil {
				defer func() {
					pprof.StopCPUProfile()
					_ = f.Close()
				}()
			} else {
				_ = f.Close()
			}
		}
	}
	if memPath := os.Getenv("REIFY_MEMPROFILE"); memPath != "" {
		defer func() {
			if f, err := os.Create(memPath); err == nil {
				runtime.GC()
				_ = pprof.WriteHeapProfile(f)
				_ = f.Close()
			}
		}()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cli.Run(ctx, os.Args[1:], cli.Env{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	})
}
