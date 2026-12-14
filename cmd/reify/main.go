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
	"syscall"

	"github.com/yaklang/reify/internal/cli"
)

func main() {
	os.Exit(run())
}

func run() int {
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(520 << 20)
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
