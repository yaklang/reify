#!/usr/bin/env python3
"""Benchmark reify against common shell/ELF tools.

Each sample is executed in a fresh child shell.  The parent records wall time
and the child's peak RSS (Linux ru_maxrss, KiB), so a reify invocation pays for
its own image load on every run.  stdout/stderr are discarded by the case
commands; timing therefore excludes terminal output.

Usage:
  scripts/bench/bench_vs_shell.py [--reps 3] [--reify ./bin/reify]
                                  [--sunshine /usr/bin/sunshine]
                                  [--opencode /usr/bin/opencode]
"""

from __future__ import annotations

import argparse
import os
import statistics
import sys
import time


def run_once(command: str) -> tuple[float, int]:
    started = time.monotonic()
    pid = os.fork()
    if pid == 0:
        try:
            os.execve("/bin/bash", ["bash", "-c", command], os.environ.copy())
        except Exception:
            os._exit(127)
    _, status, usage = os.wait4(pid, 0)
    elapsed = time.monotonic() - started
    if not os.WIFEXITED(status) and not os.WIFSIGNALED(status):
        raise RuntimeError("benchmark child disappeared")
    return elapsed, usage.ru_maxrss


def median(values: list[float]) -> float:
    return statistics.median(values)


def cases(reify: str, sunshine: str, opencode: str) -> list[tuple[str, str]]:
    q = lambda value: "'" + value.replace("'", "'\\''") + "'"
    r = q(reify)
    sun = q(sunshine)
    oc = q(opencode)
    return [
        ("grep sunshine Basic realm", f"grep -abo -- 'Basic realm' {sun} >/dev/null"),
        ("reify constants sunshine", f"{r} constants {sun} --value 'Basic realm' --substring --limit -1 --json >/dev/null 2>/dev/null"),
        ("grep opencode auth.json", f"grep -abo -- 'auth.json' {oc} >/dev/null"),
        ("reify constants opencode", f"{r} constants {oc} --value 'auth.json' --substring --limit -1 --json >/dev/null 2>/dev/null"),

        ("dd sunshine 32B", f"dd if={sun} bs=1 skip=20665944 count=32 status=none >/dev/null 2>/dev/null"),
        ("strings sunshine full", f"strings -a -t d {sun} >/dev/null"),
        ("reify extract sunshine 32B", f"{r} extract {sun} --addr 0x13b5658 --kind bytes --size 32 --json >/dev/null 2>/dev/null"),
        ("dd opencode 64B", f"dd if={oc} bs=1 skip=172948429 count=64 status=none >/dev/null 2>/dev/null"),
        ("strings opencode full", f"strings -a -t d {oc} >/dev/null"),
        ("reify extract opencode 64B", f"{r} extract {oc} --addr 0xa6f8bcd --kind bytes --size 64 --json >/dev/null 2>/dev/null"),

        ("nm -D sunshine", f"nm -D --defined-only {sun} >/dev/null"),
        ("readelf -sW sunshine", f"readelf -sW {sun} >/dev/null"),
        ("reify symbols sunshine", f"{r} symbols {sun} --max-symbols -1 --json >/dev/null 2>/dev/null"),

        ("objdump sunshine main", f"objdump -d --start-address=0xd0b00 --stop-address=0xd3b58 {sun} >/dev/null"),
        ("reify disasm sunshine main", f"{r} disasm {sun} --func main --max-symbols -1 --json >/dev/null 2>/dev/null"),

        ("objdump|grep sunshine 0x1f2240", f"objdump -d {sun} | grep -F '1f2240' >/dev/null"),
        ("reify xref sunshine 0x1f2240", f"{r} xref {sun} --addr 0x1f2240 --sources insn --progress=false --json >/dev/null 2>/dev/null"),
    ]


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--reps", type=int, default=3)
    parser.add_argument("--reify", default="./bin/reify")
    parser.add_argument("--sunshine", default="/usr/bin/sunshine")
    parser.add_argument("--opencode", default="/usr/bin/opencode")
    args = parser.parse_args()
    if args.reps < 1:
        parser.error("--reps must be positive")
    print("case\tmedian_wall_s\tmedian_rss_mib\truns_s\t runs_rss_mib")
    for label, command in cases(args.reify, args.sunshine, args.opencode):
        walls, rss = [], []
        for _ in range(args.reps):
            wall, peak = run_once(command)
            walls.append(wall)
            rss.append(peak / 1024.0)
        print(f"{label}\t{median(walls):.4f}\t{median(rss):.1f}\t"
              f"{','.join(f'{v:.4f}' for v in walls)}\t{','.join(f'{v:.1f}' for v in rss)}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
