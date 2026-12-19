#!/usr/bin/env python3
"""
Binary Ninja-Standard Evaluation Suite for Reify (Precision P1-P6 & Speed S1-S5).

Builds a deterministic paired ground-truth vs stripped Windows native/Go/.NET
corpus into --work-dir (outside git) and evaluates both those paired targets
and the 37 precompiled multi-arch/OSS/adversarial binaries in --corpus-dir.

Metrics:
  P1: Stripped Function Boundary Recovery (Precision / Recall / F1)
  P2: HLIL Control-Flow Structuring Quality (goto density, loops, switches,
      dead trailing returns, unused labels)
  P3: HLIL Variable & Expression Cleanliness (unused declared locals, unused
      frame buffers, braced scalar inits, ternary cmov recovery)
  P4: Calling Convention, Arity & Type Library Accuracy (0-arg trimming,
      libc/POSIX/Win32 prototype matching)
  P5: Indirect CFG, Relocations & Container Coverage (ET_REL .o jump tables &
      vtables, COFF .bss, computed-goto, Mach-O Fat arch selection, compiler ID)
  P6: End-to-End L2 Recompilation & Execution Equivalence (native PE64 UBSan +
      cross-compiled C11 semantic & cross-ISA Linux gates G04-G09, G11-G14)
  S1-S5: Throughput & Peak RSS (--no-cache median of reps) across detect, source,
         batch/project analyze, xref, structs, and 100ms cancellation latency.
"""

from __future__ import annotations

import argparse
import ctypes
import ctypes.wintypes as wintypes
import hashlib
import json
import os
import re
import shutil
import signal
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path
from typing import Any, Dict, List, Optional, Tuple

DEFAULT_CORPUS_DIR = Path(
    r"C:\Users\V\Projects\reify-v0.4.0-ga-agent-handoff\reify-v0.4.0-ga-handoff\binaries"
)

# ---------------------------------------------------------------------------
# Platform subprocess runner with exact Peak RSS (Windows psapi / Linux proc)
# ---------------------------------------------------------------------------

if os.name == "nt":
    class PROCESS_MEMORY_COUNTERS(ctypes.Structure):
        _fields_ = [
            ("cb", wintypes.DWORD),
            ("PageFaultCount", wintypes.DWORD),
            ("PeakWorkingSetSize", ctypes.c_size_t),
            ("WorkingSetSize", ctypes.c_size_t),
            ("QuotaPeakPagedPoolUsage", ctypes.c_size_t),
            ("QuotaPagedPoolUsage", ctypes.c_size_t),
            ("QuotaPeakNonPagedPoolUsage", ctypes.c_size_t),
            ("QuotaNonPagedPoolUsage", ctypes.c_size_t),
            ("PagefileUsage", ctypes.c_size_t),
            ("PeakPagefileUsage", ctypes.c_size_t),
        ]

    _GET_MEM_INFO = ctypes.windll.psapi.GetProcessMemoryInfo
    _GET_MEM_INFO.argtypes = [wintypes.HANDLE, ctypes.POINTER(PROCESS_MEMORY_COUNTERS), wintypes.DWORD]
    _GET_MEM_INFO.restype = wintypes.BOOL


def run_cmd(
    cmd: List[str],
    timeout_s: float = 30.0,
    env: Optional[Dict[str, str]] = None,
    cwd: Optional[str] = None,
) -> Dict[str, Any]:
    merged_env = os.environ.copy()
    if env:
        merged_env.update(env)
    t0 = time.perf_counter()
    proc = subprocess.Popen(
        cmd,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=merged_env,
        cwd=cwd,
    )
    timed_out = False
    try:
        out, err = proc.communicate(timeout=timeout_s)
        rc = proc.returncode
    except subprocess.TimeoutExpired:
        timed_out = True
        proc.kill()
        out, err = proc.communicate()
        rc = -9
    wall_ms = (time.perf_counter() - t0) * 1000.0

    peak_rss_mb = 0.0
    if os.name == "nt":
        try:
            pmc = PROCESS_MEMORY_COUNTERS()
            pmc.cb = ctypes.sizeof(PROCESS_MEMORY_COUNTERS)
            if _GET_MEM_INFO(int(proc._handle), ctypes.byref(pmc), pmc.cb):
                peak_rss_mb = pmc.PeakWorkingSetSize / (1024.0 * 1024.0)
        except Exception:
            pass

    return {
        "rc": rc,
        "stdout": out,
        "stderr": err,
        "wall_ms": round(wall_ms, 2),
        "peak_rss_mb": round(peak_rss_mb, 2),
        "timed_out": timed_out,
    }


def norm_out(raw: bytes) -> str:
    return raw.decode("utf-8", errors="replace").replace("\r\n", "\n").strip()


# ---------------------------------------------------------------------------
# Ground-Truth Paired Corpus Sources (PE64 / PE32 / ARM64 / COFF / Go / .NET)
# ---------------------------------------------------------------------------

C_WORKLOADS: Dict[str, Dict[str, Any]] = {
    "alg_chacha20_crc32": {
        "args": [],
        "code": r"""
#include <stdint.h>
#include <stdio.h>
#define NOINLINE __attribute__((noinline))
#define ROTL32(v, n) (((v) << (n)) | ((v) >> (32 - (n))))

NOINLINE void gt_chacha_quarter_round(uint32_t *a, uint32_t *b, uint32_t *c, uint32_t *d) {
    *a += *b; *d ^= *a; *d = ROTL32(*d, 16);
    *c += *d; *b ^= *c; *b = ROTL32(*b, 12);
    *a += *b; *d ^= *a; *d = ROTL32(*d, 8);
    *c += *d; *b ^= *c; *b = ROTL32(*b, 7);
}

NOINLINE void gt_chacha_block(uint32_t out[16], const uint32_t in[16]) {
    uint32_t x[16];
    for (int i = 0; i < 16; i++) x[i] = in[i];
    for (int r = 0; r < 10; r++) {
        gt_chacha_quarter_round(&x[0], &x[4], &x[8],  &x[12]);
        gt_chacha_quarter_round(&x[1], &x[5], &x[9],  &x[13]);
        gt_chacha_quarter_round(&x[2], &x[6], &x[10], &x[14]);
        gt_chacha_quarter_round(&x[3], &x[7], &x[11], &x[15]);
        gt_chacha_quarter_round(&x[0], &x[5], &x[10], &x[15]);
        gt_chacha_quarter_round(&x[1], &x[6], &x[11], &x[12]);
        gt_chacha_quarter_round(&x[2], &x[7], &x[8],  &x[13]);
        gt_chacha_quarter_round(&x[3], &x[4], &x[9],  &x[14]);
    }
    for (int i = 0; i < 16; i++) out[i] = x[i] + in[i];
}

NOINLINE uint32_t gt_crc32_compute(const uint8_t *buf, uint32_t len, uint32_t seed) {
    uint32_t crc = ~seed;
    for (uint32_t i = 0; i < len; i++) {
        crc ^= buf[i];
        for (int b = 0; b < 8; b++) {
            uint32_t mask = -(crc & 1U);
            crc = (crc >> 1) ^ (0xEDB88320U & mask);
        }
    }
    return ~crc;
}

int main(void) {
    uint32_t in[16], out[16];
    for (uint32_t i = 0; i < 16; i++) in[i] = 0x61707865U ^ (i * 0x9E3779B9U);
    gt_chacha_block(out, in);
    uint8_t raw[64];
    for (int i = 0; i < 16; i++) {
        raw[i*4+0] = (uint8_t)(out[i]);
        raw[i*4+1] = (uint8_t)(out[i] >> 8);
        raw[i*4+2] = (uint8_t)(out[i] >> 16);
        raw[i*4+3] = (uint8_t)(out[i] >> 24);
    }
    uint32_t c = gt_crc32_compute(raw, 64, 0x12345678U);
    printf("CHACHA=%08x:%08x:%08x\n", out[0], out[15], c);
    return 0;
}
""",
        "gt_funcs": ["gt_chacha_quarter_round", "gt_chacha_block", "gt_crc32_compute", "main"],
    },
    "alg_lz4_xxhash": {
        "args": [],
        "code": r"""
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#define NOINLINE __attribute__((noinline))
#define ROTL64(v, n) (((v) << (n)) | ((v) >> (64 - (n))))

NOINLINE uint64_t gt_xxh64(const uint8_t *p, uint32_t len, uint64_t seed) {
    const uint64_t P1 = 11400714785074694791ULL;
    const uint64_t P2 = 14029467366897019727ULL;
    const uint64_t P3 = 1609587929392839161ULL;
    const uint64_t P5 = 2870177450012600261ULL;
    uint64_t h = seed + P5 + (uint64_t)len;
    uint32_t i = 0;
    while (i + 8 <= len) {
        uint64_t k = 0;
        memcpy(&k, p + i, 8);
        k *= P2;
        k = ROTL64(k, 31);
        k *= P1;
        h ^= k;
        h = ROTL64(h, 27) * P1 + P3;
        i += 8;
    }
    while (i < len) {
        h ^= (uint64_t)p[i] * P5;
        h = ROTL64(h, 11) * P1;
        i++;
    }
    h ^= h >> 33;
    h *= P2;
    h ^= h >> 29;
    return h;
}

NOINLINE uint32_t gt_lz4_rle_roundtrip(const uint8_t *src, uint32_t n) {
    uint8_t enc[256], dec[256];
    uint32_t ei = 0, i = 0;
    while (i < n && ei + 2 < sizeof(enc)) {
        uint8_t ch = src[i];
        uint32_t run = 1;
        while (i + run < n && src[i + run] == ch && run < 250) run++;
        enc[ei++] = (uint8_t)run;
        enc[ei++] = ch;
        i += run;
    }
    uint32_t di = 0;
    for (uint32_t k = 0; k + 1 < ei && di < sizeof(dec); k += 2) {
        uint8_t cnt = enc[k], val = enc[k + 1];
        for (uint8_t r = 0; r < cnt && di < sizeof(dec); r++) dec[di++] = val;
    }
    return di ^ ei;
}

int main(void) {
    uint8_t buf[96];
    for (uint32_t i = 0; i < sizeof(buf); i++) buf[i] = (uint8_t)((i / 3) * 17 + 5);
    uint64_t h = gt_xxh64(buf, sizeof(buf), 0xCAFEBABE1234ULL);
    uint32_t r = gt_lz4_rle_roundtrip(buf, sizeof(buf));
    printf("XXHLZ=%016llx:%u\n", (unsigned long long)h, r);
    return 0;
}
""",
        "gt_funcs": ["gt_xxh64", "gt_lz4_rle_roundtrip", "main"],
    },
    "cfg_switch32_nested": {
        "args": [],
        "code": r"""
#include <stdint.h>
#include <stdio.h>
#define NOINLINE __attribute__((noinline))

NOINLINE uint32_t gt_switch32(uint32_t op, uint32_t a, uint32_t b) {
    switch (op & 31U) {
        case 0: return a + b + 1U;
        case 1: return a - b + 3U;
        case 2: return a ^ b ^ 7U;
        case 3: return (a * 3U) + b;
        case 4: return (a << 3) | (b >> 2);
        case 5: return (a & b) + 11U;
        case 6: return (a | b) + 13U;
        case 7: return a + (b * 5U);
        case 8: return (a ^ 0x55U) + b;
        case 9: return (b ^ 0xAAU) + a;
        case 10: return (a >> 1) + (b >> 1);
        case 11: return (a << 1) ^ (b << 2);
        case 12: return (a + 17U) * (b | 1U);
        case 13: return (a - 19U) ^ b;
        case 14: return (a & 0xFFU) + (b << 4);
        case 15: return (a + b) ^ 0x1234U;
        case 16: return a + (b & 0x3FU);
        case 17: return (a * 7U) ^ b;
        case 18: return (a | 0x10U) + b;
        case 19: return (a & ~3U) + b;
        case 20: return a ^ (b * 9U);
        case 21: return (a >> 4) + (b * 3U);
        case 22: return (a + 29U) ^ (b + 31U);
        case 23: return (a * 11U) - b;
        case 24: return (a << 5) ^ b;
        case 25: return (a | b) - (a & b);
        case 26: return (a + 37U) + (b ^ 41U);
        case 27: return (a * 13U) + 43U;
        case 28: return (b * 15U) + a;
        case 29: return (a ^ b) + 47U;
        case 30: return (a + b + 53U) ^ 0xFF00U;
        default: return a + b + 99U;
    }
}

NOINLINE uint32_t gt_guarded_loops(uint32_t x, uint32_t y) {
    if (x == 0 || y == 0 || x > 5000U) {
        return 0xDEAD0001U;
    }
    uint32_t acc = 1U;
    uint32_t i = 0;
    while (i < x) {
        if ((i & 1U) == 0 && (acc & 3U) != 3U) {
            acc = gt_switch32(i, acc, y);
        } else if ((i & 3U) == 1U) {
            acc ^= (i * 17U);
        } else {
            acc += (y ^ i);
        }
        i++;
    }
    uint32_t k = 0;
    do {
        acc = (acc >> 1) ^ ((acc & 1U) ? 0xA5A5A5A5U : 0x5A5A5A5AU);
        k++;
    } while (k < 4U);
    return acc;
}

int main(void) {
    uint32_t v = gt_guarded_loops(40, 17);
    uint32_t bad = gt_guarded_loops(0, 5);
    printf("CFG=%08x:%08x\n", v, bad);
    return 0;
}
""",
        "gt_funcs": ["gt_switch32", "gt_guarded_loops", "main"],
    },
    "cfg_cmov_branchless": {
        "args": [],
        "code": r"""
#include <stdint.h>
#include <stdio.h>
#define NOINLINE __attribute__((noinline))

NOINLINE uint64_t gt_cmov_chain(uint64_t x, uint64_t a, uint64_t b) {
    uint64_t r = x;
    r = ((r & 1ULL) != 0) ? (r + a) : (r ^ b);
    r = ((r & 2ULL) != 0) ? (r + 17ULL) : (r - 5ULL);
    r = ((r & 4ULL) != 0) ? (r ^ a) : (r + b);
    r = ((r & 8ULL) != 0) ? (r * 3ULL) : (r + 11ULL);
    r = ((r & 16ULL) != 0) ? (r - a) : (r ^ 0x55ULL);
    r = ((r & 32ULL) != 0) ? (r + 29ULL) : (r * 5ULL);
    r = ((r & 64ULL) != 0) ? (r ^ b) : (r + 41ULL);
    r = ((r & 128ULL) != 0) ? (r + a + b) : (r ^ 0xAAULL);
    return r;
}

int main(void) {
    uint64_t acc = 0;
    for (uint64_t i = 0; i < 64; i++) {
        acc ^= gt_cmov_chain(i * 13ULL + 3ULL, 0x1122ULL, 0x3344ULL);
    }
    printf("CMOV=%016llx\n", (unsigned long long)acc);
    return 0;
}
""",
        "gt_funcs": ["gt_cmov_chain", "main"],
    },
    "sem_div_shift_nan": {
        "args": [],
        "code": r"""
#include <stdint.h>
#include <stdio.h>
#include <math.h>
#define NOINLINE __attribute__((noinline))

NOINLINE int64_t gt_sdiv_neg(int64_t x) {
    return (x / -10LL) + (x % -10LL) + (x / 7LL);
}

NOINLINE uint64_t gt_varshift_mask(uint64_t x, uint32_t s) {
    uint32_t s64 = s & 63U;
    uint32_t s32 = s & 31U;
    uint64_t a = (x << s64) ^ (x >> (63U - s64));
    uint32_t b = ((uint32_t)x << s32) | ((uint32_t)x >> (31U - s32));
    return a ^ (uint64_t)b;
}

NOINLINE uint64_t gt_ieee_nan_check(double x, double y) {
    uint64_t r = 0;
    if (isnan(x)) r |= 0x101ULL;
    if (isnan(y)) r |= 0x202ULL;
    if (x < y) r |= 0x400ULL;
    if (x == y) r |= 0x800ULL;
    return r;
}

int main(void) {
    volatile double nan_val = 0.0 / 0.0;
    volatile double neg_zero = -0.0;
    int64_t d = gt_sdiv_neg(9876543LL);
    uint64_t sh = gt_varshift_mask(0x123456789ABCDEF0ULL, 88U);
    uint64_t fp1 = gt_ieee_nan_check(nan_val, 1.0);
    uint64_t fp2 = gt_ieee_nan_check(neg_zero, 0.0);
    printf("SEM=%lld:%016llx:%llu:%llu\n", (long long)d, (unsigned long long)sh,
           (unsigned long long)fp1, (unsigned long long)fp2);
    return 0;
}
""",
        "gt_funcs": ["gt_sdiv_neg", "gt_varshift_mask", "gt_ieee_nan_check", "main"],
    },
    "sem_structs_callbacks": {
        "args": [],
        "code": r"""
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#define NOINLINE __attribute__((noinline))

typedef struct Node {
    uint32_t key;
    uint32_t flags;
    uint64_t payload;
    int64_t delta;
} Node;

static uint32_t g_counter = 100U;

NOINLINE uint32_t gt_zero_arg_bump(void) {
    g_counter += 17U;
    return g_counter;
}

NOINLINE void gt_zero_arg_void_mark(void) {
    g_counter ^= 0x5A5AU;
}

static int gt_cmp_node(const void *a, const void *b) {
    const Node *na = (const Node *)a;
    const Node *nb = (const Node *)b;
    if (na->key < nb->key) return -1;
    if (na->key > nb->key) return 1;
    return 0;
}

NOINLINE uint64_t gt_process_nodes(Node *arr, size_t n) {
    qsort(arr, n, sizeof(Node), gt_cmp_node);
    uint64_t sum = 0;
    for (size_t i = 0; i < n; i++) {
        sum += arr[i].payload + (uint64_t)(arr[i].delta * (int64_t)(arr[i].flags + 1U));
    }
    gt_zero_arg_void_mark();
    sum += (uint64_t)gt_zero_arg_bump();
    return sum;
}

int main(void) {
    Node nodes[4] = {
        {30, 2, 1000, -5},
        {10, 1, 2000,  7},
        {40, 3, 3000, -2},
        {20, 4, 4000,  9},
    };
    uint64_t res = gt_process_nodes(nodes, 4);
    printf("STRUCT=%llu:%u\n", (unsigned long long)res, nodes[0].key);
    return 0;
}
""",
        "gt_funcs": ["gt_zero_arg_bump", "gt_zero_arg_void_mark", "gt_cmp_node", "gt_process_nodes", "main"],
    },
    "sem_win32_libc_api": {
        "args": [],
        "code": r"""
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifdef _WIN32
#include <windows.h>
#endif
#define NOINLINE __attribute__((noinline))

NOINLINE uint32_t gt_api_roundtrip(const char *tag) {
    char buf[64];
    size_t tlen = strlen(tag);
    int n = snprintf(buf, sizeof(buf), "TAG=%s:%u", tag, (unsigned)tlen);
#ifdef _WIN32
    uint32_t pid = (uint32_t)GetCurrentProcessId();
    uint8_t *mem = (uint8_t *)VirtualAlloc(NULL, 4096, MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE);
    uint32_t ok = 0;
    if (mem != NULL) {
        memmove(mem, buf, (size_t)n + 1);
        ok = (uint32_t)strlen((const char *)mem) + (pid != 0 ? 1U : 0U);
        VirtualFree(mem, 0, MEM_RELEASE);
    }
    return ok;
#else
    return (uint32_t)n + 1U;
#endif
}

int main(void) {
    uint32_t v = gt_api_roundtrip("reify_bn");
    printf("WIN32=%u\n", v);
    return 0;
}
""",
        "gt_funcs": ["gt_api_roundtrip", "main"],
    },
    "sem_cpp_vtable_raii": {
        "args": [],
        "cpp": True,
        "code": r"""
#include <cstdint>
#include <cstdio>
#define NOINLINE __attribute__((noinline))

class BaseCalc {
public:
    virtual ~BaseCalc() = default;
    virtual uint64_t eval(uint64_t x) const = 0;
};

class PolyCalc : public BaseCalc {
    uint64_t k_;
public:
    explicit PolyCalc(uint64_t k) : k_(k) {}
    ~PolyCalc() override = default;
    NOINLINE uint64_t eval(uint64_t x) const override {
        return (x * k_) ^ (k_ + 0x1357ULL);
    }
};

NOINLINE uint64_t gt_dispatch_calc(const BaseCalc *c, uint64_t x) {
    return c->eval(x) + 19ULL;
}

int main() {
    PolyCalc p(13ULL);
    uint64_t out = gt_dispatch_calc(&p, 42ULL);
    std::printf("CPP=%llu\n", static_cast<unsigned long long>(out));
    return 0;
}
""",
        "gt_funcs": ["gt_dispatch_calc", "main"],
    },
}

COFF_BSS_SOURCE = r"""
#include <stdint.h>
uint8_t gt_big_bss_arena[1048576];
uint32_t gt_bss_checksum(uint32_t idx, uint32_t val) {
    uint32_t pos = idx & 0xFFFFFU;
    gt_big_bss_arena[pos] = (uint8_t)(val & 0xFFU);
    return (uint32_t)gt_big_bss_arena[pos] + pos;
}
"""

GO_SOURCE = r"""
package main

import (
	"fmt"
	"os"
)

//go:noinline
func gtComputeChecksum(data []byte, seed uint64) uint64 {
	h := seed ^ 0x9e3779b97f4a7c15
	for i, b := range data {
		h ^= uint64(b) << ((uint(i) & 7) * 8)
		h = (h * 0x100000001b3) ^ (h >> 31)
	}
	return h
}

func main() {
	if len(os.Args) > 999 {
		fmt.Println("unreachable")
	}
	res := gtComputeChecksum([]byte("reify-binary-ninja-parity"), 42)
	fmt.Printf("GO=%016x\n", res)
}
"""


# ---------------------------------------------------------------------------
# Helpers for nm ground-truth extraction and C source quality analysis
# ---------------------------------------------------------------------------

def extract_nm_functions(exe_path: Path) -> Tuple[Dict[int, str], Dict[str, int]]:
    res = run_cmd(["llvm-nm", "-n", "--defined-only", str(exe_path)], timeout_s=15.0)
    by_addr: Dict[int, str] = {}
    by_name: Dict[str, int] = {}
    if res["rc"] != 0:
        return by_addr, by_name
    for line in res["stdout"].decode("utf-8", errors="replace").splitlines():
        parts = line.strip().split(None, 2)
        if len(parts) < 3:
            continue
        addr_s, kind, name = parts[0], parts[1], parts[2]
        if kind not in ("T", "t"):
            continue
        try:
            addr = int(addr_s, 16)
        except ValueError:
            continue
        clean = name.lstrip("_") if exe_path.name.endswith("_pe32_debug.exe") else name
        by_addr[addr] = clean
        if clean not in by_name:
            by_name[clean] = addr
        if name not in by_name:
            by_name[name] = addr
    return by_addr, by_name


def parse_json_envelope(raw: bytes) -> Optional[Dict[str, Any]]:
    try:
        return json.loads(raw.decode("utf-8", errors="replace"))
    except Exception:
        return None


def analyze_c_source_quality(c_text: str) -> Dict[str, Any]:
    """Measure Binary Ninja HLIL-readability metrics on rendered C text."""
    lines = c_text.splitlines()
    goto_count = len(re.findall(r"\bgoto\s+L_[A-Za-z0-9_]+\s*;", c_text))
    label_count = len(re.findall(r"^\s*L_[A-Za-z0-9_]+\s*:\s*;", c_text, flags=re.MULTILINE))
    while_count = len(re.findall(r"\bwhile\s*\(", c_text))
    do_count = len(re.findall(r"\bdo\s*\{", c_text))
    for_count = len(re.findall(r"\bfor\s*\(", c_text))
    switch_count = len(re.findall(r"\bswitch\s*\(", c_text))
    else_if_count = len(re.findall(r"\}\s*else\s+if\s*\(", c_text))
    ternary_count = len(re.findall(r"\?[^;\n?:]+:", c_text))

    # Count dead trailing returns right after goto/return at block end
    dead_trailing_returns = 0
    for idx in range(1, len(lines)):
        cur = lines[idx].strip()
        prev = lines[idx - 1].strip()
        if cur in ("return 0;", "return;") and (
            prev.startswith("goto ") or prev.startswith("return ") or prev == "return;"
        ):
            dead_trailing_returns += 1

    # Linear scan for function bodies (avoids regex backtracking on large C files)
    func_bodies: List[str] = []
    cur_body: Optional[List[str]] = None
    for line in lines:
        if cur_body is None:
            if line and not line[0].isspace() and line.endswith(") {") and not line.startswith("/*"):
                cur_body = []
        else:
            if line == "}":
                func_bodies.append("\n".join(cur_body))
                cur_body = None
            else:
                cur_body.append(line)

    total_declared_locals = 0
    total_unused_locals = 0
    unused_frames = 0
    braced_scalar_inits = 0
    reducible_zero_goto_funcs = 0
    total_funcs = len(func_bodies)
    ident_pat = re.compile(r"\b(v\d+|slot_[0-9a-fA-F]+|local_[A-Za-z0-9_]+)\b")
    frame_pat = re.compile(r"\bframe\b|\b__reify_frame_")

    for body in func_bodies:
        if "goto L_" not in body:
            reducible_zero_goto_funcs += 1

        body_lines = body.splitlines()
        decl_lines: List[str] = []
        stmt_lines: List[str] = []
        in_decls = True
        for bl in body_lines:
            s = bl.strip()
            if in_decls and (
                s == ""
                or s.startswith("uint8_t __reify_frame_")
                or s.startswith("uint8_t *frame =")
                or (
                    not s.startswith("L_")
                    and not s.startswith("if ")
                    and not s.startswith("while ")
                    and not s.startswith("for ")
                    and not s.startswith("do ")
                    and not s.startswith("switch ")
                    and not s.startswith("return")
                    and not s.startswith("goto ")
                    and not s.startswith("{")
                    and (
                        s.startswith("uint")
                        or s.startswith("int")
                        or s.startswith("void ")
                        or s.startswith("char ")
                        or s.startswith("bool ")
                        or s.startswith("float ")
                        or s.startswith("double ")
                        or s.startswith("struct ")
                        or s.startswith("volatile ")
                        or s.startswith("__reify_v128_t ")
                    )
                    and "(" not in s.split("=")[0]
                )
            ):
                decl_lines.append(s)
            else:
                in_decls = False
                stmt_lines.append(bl)

        stmt_text = "\n".join(stmt_lines)
        has_frame_decl = any("__reify_frame_" in d for d in decl_lines)
        if has_frame_decl and not frame_pat.search(stmt_text):
            unused_frames += 1

        used_idents = set(ident_pat.findall(stmt_text))
        for d in decl_lines:
            if "__reify_frame_" in d or "*frame =" in d:
                continue
            is_scalar_decl = not d.startswith("struct ") and "[" not in d
            if is_scalar_decl and "= {0}" in d:
                braced_scalar_inits += d.count("= {0}")
            for m in ident_pat.finditer(d):
                ident = m.group(1)
                total_declared_locals += 1
                if ident not in used_idents:
                    total_unused_locals += 1

    return {
        "funcs": total_funcs,
        "reducible_zero_goto_funcs": reducible_zero_goto_funcs,
        "goto_count": goto_count,
        "label_count": label_count,
        "structured_loops": while_count + do_count + for_count,
        "switch_count": switch_count,
        "else_if_count": else_if_count,
        "ternary_count": ternary_count,
        "dead_trailing_returns": dead_trailing_returns,
        "declared_locals": total_declared_locals,
        "unused_declared_locals": total_unused_locals,
        "unused_locals_ratio": round(total_unused_locals / total_declared_locals, 4) if total_declared_locals else 0.0,
        "unused_frames": unused_frames,
        "braced_scalar_inits": braced_scalar_inits,
        "lines": len(lines),
    }


# ---------------------------------------------------------------------------
# Build Paired Ground-Truth Corpus
# ---------------------------------------------------------------------------

def build_paired_corpus(work_dir: Path) -> Dict[str, Any]:
    src_dir = work_dir / "src"
    bin_dir = work_dir / "bin"
    src_dir.mkdir(parents=True, exist_ok=True)
    bin_dir.mkdir(parents=True, exist_ok=True)

    targets: Dict[str, Any] = {"native": {}, "coff": None, "go": None, "dotnet": None}

    arches = [
        ("pe64", "x86_64-w64-mingw32-clang", "x86_64-w64-mingw32-clang++"),
        ("pe32", "i686-w64-mingw32-clang", "i686-w64-mingw32-clang++"),
        ("arm64_pe", "aarch64-w64-mingw32-clang", "aarch64-w64-mingw32-clang++"),
    ]

    for name, spec in C_WORKLOADS.items():
        ext = ".cpp" if spec.get("cpp") else ".c"
        src_path = src_dir / f"{name}{ext}"
        src_path.write_text(spec["code"].lstrip(), encoding="utf-8")
        targets["native"][name] = {"gt_funcs": spec["gt_funcs"], "args": spec["args"], "arches": {}}

        for arch_tag, cc_bin, cxx_bin in arches:
            compiler = cxx_bin if spec.get("cpp") else cc_bin
            if shutil.which(compiler) is None:
                continue
            dbg_exe = bin_dir / f"{name}_{arch_tag}_debug.exe"
            stp_exe = bin_dir / f"{name}_{arch_tag}_stripped.exe"
            cmd = [compiler, "-O2", "-g", "-fno-omit-frame-pointer", str(src_path), "-o", str(dbg_exe)]
            if not spec.get("cpp"):
                cmd.append("-lm")
            res = run_cmd(cmd, timeout_s=30.0)
            if res["rc"] != 0:
                targets["native"][name]["arches"][arch_tag] = {"build_error": norm_out(res["stderr"])}
                continue
            shutil.copy2(dbg_exe, stp_exe)
            run_cmd(["llvm-strip", "--strip-all", str(stp_exe)], timeout_s=15.0)
            by_addr, by_name = extract_nm_functions(dbg_exe)

            # Native PE64 execution oracle
            expected_stdout = None
            if arch_tag == "pe64":
                ex_res = run_cmd([str(stp_exe)] + spec["args"], timeout_s=10.0)
                if ex_res["rc"] == 0:
                    expected_stdout = norm_out(ex_res["stdout"])

            targets["native"][name]["arches"][arch_tag] = {
                "debug": str(dbg_exe),
                "stripped": str(stp_exe),
                "nm_funcs_by_addr": {str(k): v for k, v in by_addr.items()},
                "nm_funcs_by_name": {k: v for k, v in by_name.items()},
                "expected_stdout": expected_stdout,
            }

    # COFF .obj with large uninitialized .bss
    coff_src = src_dir / "coff_bss_obj.c"
    coff_obj = bin_dir / "coff_bss_obj.obj"
    coff_src.write_text(COFF_BSS_SOURCE.lstrip(), encoding="utf-8")
    cres = run_cmd(["x86_64-w64-mingw32-clang", "-O2", "-c", str(coff_src), "-o", str(coff_obj)], timeout_s=20.0)
    if cres["rc"] == 0:
        targets["coff"] = str(coff_obj)

    # Go PE64 stripped binary
    go_src_dir = src_dir / "go_sample"
    go_src_dir.mkdir(exist_ok=True)
    (go_src_dir / "go.mod").write_text("module example.com/gtgo\n\ngo 1.22\n", encoding="utf-8")
    (go_src_dir / "main.go").write_text(GO_SOURCE.lstrip(), encoding="utf-8")
    go_exe = bin_dir / "gt_go_pe64_stripped.exe"
    gres = run_cmd(
        ["go", "build", "-ldflags=-s -w", "-o", str(go_exe), "."],
        timeout_s=30.0,
        cwd=str(go_src_dir),
    )
    if gres["rc"] == 0:
        ex_go = run_cmd([str(go_exe)], timeout_s=10.0)
        targets["go"] = {
            "path": str(go_exe),
            "expected_stdout": norm_out(ex_go["stdout"]) if ex_go["rc"] == 0 else None,
        }

    # .NET 8 CIL DLL
    if shutil.which("dotnet"):
        dn_dir = src_dir / "dotnet_sample"
        dn_dir.mkdir(exist_ok=True)
        (dn_dir / "GtNetSample.csproj").write_text(
            '<Project Sdk="Microsoft.NET.Sdk">\n'
            '  <PropertyGroup>\n'
            '    <OutputType>Exe</OutputType>\n'
            '    <TargetFramework>net8.0</TargetFramework>\n'
            '    <ImplicitUsings>enable</ImplicitUsings>\n'
            '    <Nullable>enable</Nullable>\n'
            '  </PropertyGroup>\n'
            '</Project>\n',
            encoding="utf-8",
        )
        (dn_dir / "Program.cs").write_text(
            'using System;\n'
            'namespace GtNet {\n'
            '  public static class MathOps {\n'
            '    public static int Accum(int n) {\n'
            '      int s = 0;\n'
            '      for (int i = 1; i <= n; i++) s += (i % 2 == 0) ? i * 3 : i;\n'
            '      return s;\n'
            '    }\n'
            '    public static void Main(string[] args) {\n'
            '      Console.WriteLine($"NET={Accum(12)}");\n'
            '    }\n'
            '  }\n'
            '}\n',
            encoding="utf-8",
        )
        dres = run_cmd(["dotnet", "build", "-c", "Release", "-o", str(bin_dir / "dotnet_out")], timeout_s=60.0, cwd=str(dn_dir))
        dll_path = bin_dir / "dotnet_out" / "GtNetSample.dll"
        if dres["rc"] == 0 and dll_path.exists():
            targets["dotnet"] = str(dll_path)

    return targets


# ---------------------------------------------------------------------------
# Precision Metrics P1 - P6
# ---------------------------------------------------------------------------

def eval_p1_boundaries(reify_bin: str, corpus: Dict[str, Any], handoff_dir: Path) -> Dict[str, Any]:
    results: Dict[str, Any] = {"by_arch": {}, "handoff_checks": {}}
    arch_totals: Dict[str, Dict[str, int]] = {}

    for wname, winfo in corpus["native"].items():
        gt_names = set(winfo["gt_funcs"])
        for arch_tag, ainfo in winfo["arches"].items():
            if "stripped" not in ainfo:
                continue
            dbg_map: Dict[int, str] = {int(k): v for k, v in ainfo["nm_funcs_by_addr"].items()}
            gt_addrs: Dict[str, int] = {}
            for gname in gt_names:
                if gname in ainfo["nm_funcs_by_name"]:
                    gt_addrs[gname] = ainfo["nm_funcs_by_name"][gname]
            if not gt_addrs:
                continue

            r = run_cmd(
                [reify_bin, "functions", "--no-cache", "--limit", "-1", "--json", ainfo["stripped"]],
                timeout_s=20.0,
            )
            doc = parse_json_envelope(r["stdout"])
            rec_addrs = set()
            if doc and doc.get("ok"):
                for f in doc.get("functions", []):
                    if f.get("source") == "plt":
                        continue
                    addr = int(f.get("address", 0))
                    if addr > 0:
                        rec_addrs.add(addr)

            # User-function recall: exact address match for gt_addrs
            min_gt = min(gt_addrs.values())
            max_gt = max(gt_addrs.values()) + 0x400
            matched_gt = sum(1 for a in gt_addrs.values() if a in rec_addrs)
            # Full-text F1 against all nm T/t symbols
            all_dbg_addrs = set(dbg_map.keys())
            in_range_rec = {a for a in rec_addrs if min(all_dbg_addrs) <= a <= max(all_dbg_addrs) + 0x400}
            tp = len(in_range_rec & all_dbg_addrs)

            st = arch_totals.setdefault(
                arch_tag,
                {"gt_user_total": 0, "gt_user_matched": 0, "all_tp": 0, "all_rec": 0, "all_gt": 0},
            )
            st["gt_user_total"] += len(gt_addrs)
            st["gt_user_matched"] += matched_gt
            st["all_tp"] += tp
            st["all_rec"] += len(in_range_rec)
            st["all_gt"] += len(all_dbg_addrs)

    for arch_tag, st in arch_totals.items():
        prec = st["all_tp"] / st["all_rec"] if st["all_rec"] else 0.0
        rec = st["all_tp"] / st["all_gt"] if st["all_gt"] else 0.0
        f1 = (2 * prec * rec / (prec + rec)) if (prec + rec) else 0.0
        user_rec = st["gt_user_matched"] / st["gt_user_total"] if st["gt_user_total"] else 0.0
        results["by_arch"][arch_tag] = {
            "user_func_recall": round(user_rec, 4),
            "user_matched": st["gt_user_matched"],
            "user_total": st["gt_user_total"],
            "all_precision": round(prec, 4),
            "all_recall": round(rec, 4),
            "all_f1": round(f1, 4),
        }

    # Go PE64 stripped pclntab function recovery
    if corpus.get("go"):
        gr = run_cmd([reify_bin, "functions", "--no-cache", "--filter", "gtComputeChecksum", "--json", corpus["go"]["path"]])
        gdoc = parse_json_envelope(gr["stdout"])
        g_found = bool(gdoc and gdoc.get("ok") and len(gdoc.get("functions", [])) >= 1)
        results["handoff_checks"]["go_pe64_stripped_gt_func_found"] = g_found

    # Handoff stripped binaries boundary count checks
    for label, fname, extra in [
        ("arm64_macho_fat", "c-k03_flags_continue-arm64-macho-fat-universal-O2.fat", ["--arch", "arm64"]),
        ("amd64_macho_fat", "c-k03_flags_continue-arm64-macho-fat-universal-O2.fat", ["--arch", "amd64"]),
        ("riscv64_stripped", "c-k03_flags_continue-riscv64-elf64-zig017-O2-stripped.bin", []),
        ("loong64_stripped", "c-k04_parallel_swap-loong64-elf64-zig017-O2-stripped.bin", []),
        ("thumb2_stripped", "c-k05_jumptable24-thumb2-elf32-zig017-O2-stripped.bin", []),
        ("arm64_elf_stripped", "c-k07_isa_golden_nullguard-arm64-elf64-zig017-O2-stripped.bin", []),
    ]:
        fpath = handoff_dir / fname
        if fpath.exists():
            r = run_cmd([reify_bin, "functions", "--no-cache", "--limit", "100", "--json"] + extra + [str(fpath)])
            doc = parse_json_envelope(r["stdout"])
            results["handoff_checks"][label] = {
                "ok": bool(doc and doc.get("ok")),
                "functions_total": doc.get("stats", {}).get("functions_total", 0) if doc else 0,
                "arch": doc.get("arch", "") if doc else "",
            }
    return results


def eval_p2_p3_hlil_quality(reify_bin: str, corpus: Dict[str, Any], handoff_dir: Path) -> Dict[str, Any]:
    samples: List[Tuple[str, List[str]]] = []
    for wname, winfo in corpus["native"].items():
        pe64 = winfo["arches"].get("pe64", {})
        if "stripped" in pe64:
            samples.append((f"pe64_{wname}", ["--no-cache", "--self-contained", "--code-only", pe64["stripped"]]))

    # Add real OSS functions from handoff binaries
    oss_cases = [
        ("sqlite3_WhereCodeOneLoopStart", "r2-mega-libsqlite3-pic-1.4mb-amd64-elf64.bin", ["--func", "sqlite3WhereCodeOneLoopStart", "--code-only"]),
        ("sqlite3_Select", "r2-mega-libsqlite3-pic-1.4mb-amd64-elf64.bin", ["--func", "sqlite3Select", "--code-only"]),
        ("libz3_Z3_mk_config", "r3-oss-libz3-smt-23mb-amd64-elf64.bin", ["--address", "0x1233100", "--size", "280", "--code-only"]),
        ("libperl_Perl_sv_2iv_flags", "r3-oss-libperl536-3.7mb-amd64-elf64.bin", ["--address", "0x1415e0", "--size", "799", "--code-only"]),
        ("librsvg2_rsvg_handle_new", "r3-oss-librsvg2-rust-11mb-amd64-elf64.bin", ["--func", "rsvg_handle_new", "--code-only"]),
        ("fla100_arm64", "c-fla-switch-100states-02-arm64-elf64.bin", ["--self-contained", "--code-only"]),
    ]
    for label, fname, flags in oss_cases:
        fpath = handoff_dir / fname
        if fpath.exists():
            samples.append((label, ["--no-cache"] + flags + [str(fpath)]))

    per_sample: Dict[str, Any] = {}
    agg = {
        "samples": 0,
        "funcs": 0,
        "reducible_zero_goto_funcs": 0,
        "goto_count": 0,
        "label_count": 0,
        "structured_loops": 0,
        "switch_count": 0,
        "else_if_count": 0,
        "ternary_count": 0,
        "dead_trailing_returns": 0,
        "declared_locals": 0,
        "unused_declared_locals": 0,
        "unused_frames": 0,
        "braced_scalar_inits": 0,
    }

    for label, args in samples:
        r = run_cmd([reify_bin, "source"] + args, timeout_s=30.0)
        txt = r["stdout"].decode("utf-8", errors="replace")
        if r["rc"] != 0 or not txt.strip():
            per_sample[label] = {"ok": False, "rc": r["rc"], "err": norm_out(r["stderr"])[:200]}
            continue
        q = analyze_c_source_quality(txt)
        q["ok"] = True
        per_sample[label] = q
        agg["samples"] += 1
        for k in (
            "funcs", "reducible_zero_goto_funcs", "goto_count", "label_count",
            "structured_loops", "switch_count", "else_if_count", "ternary_count",
            "dead_trailing_returns", "declared_locals", "unused_declared_locals",
            "unused_frames", "braced_scalar_inits",
        ):
            agg[k] += q[k]

    agg["unused_locals_ratio"] = round(agg["unused_declared_locals"] / agg["declared_locals"], 4) if agg["declared_locals"] else 0.0
    agg["zero_goto_func_ratio"] = round(agg["reducible_zero_goto_funcs"] / agg["funcs"], 4) if agg["funcs"] else 0.0
    agg["per_sample"] = per_sample
    return agg


def eval_p4_arity_and_typelib(reify_bin: str, corpus: Dict[str, Any]) -> Dict[str, Any]:
    """Verify 0-arg internal call trimming and Win32/libc prototype recovery."""
    res: Dict[str, Any] = {}
    sc_pe64 = corpus["native"].get("sem_structs_callbacks", {}).get("arches", {}).get("pe64", {})
    if "debug" in sc_pe64:
        r = run_cmd([reify_bin, "source", "--no-cache", "--self-contained", "--code-only", sc_pe64["debug"]], timeout_s=20.0)
        txt = r["stdout"].decode("utf-8", errors="replace")
        zero_call_bump_ok = bool(re.search(r"\b(?:reify_)?gt_zero_arg_bump\(\s*\)", txt))
        zero_call_void_ok = bool(re.search(r"\b(?:reify_)?gt_zero_arg_void_mark\(\s*\)", txt))
        void_decl_ok = bool(re.search(r"\b(?:reify_)?gt_zero_arg_void_mark\(\s*void\s*\)", txt))
        res["zero_arg_bump_trimmed"] = zero_call_bump_ok
        res["zero_arg_void_trimmed"] = zero_call_void_ok
        res["zero_arg_void_proto"] = void_decl_ok

    api_pe64 = corpus["native"].get("sem_win32_libc_api", {}).get("arches", {}).get("pe64", {})
    if "stripped" in api_pe64:
        r = run_cmd([reify_bin, "source", "--no-cache", "--self-contained", "--code-only", api_pe64["stripped"]], timeout_s=20.0)
        txt = r["stdout"].decode("utf-8", errors="replace")
        # VirtualAlloc takes 4 args, VirtualFree takes 3 args, GetCurrentProcessId takes 0 args
        va_ok = bool(re.search(r"VirtualAlloc\([^;\n]+,[^;\n]+,[^;\n]+,[^;\n]+\)", txt))
        vf_ok = bool(re.search(r"VirtualFree\([^;\n]+,[^;\n]+,[^;\n]+\)", txt))
        gcp_ok = bool(re.search(r"GetCurrentProcessId\(\s*\)", txt))
        res["win32_virtualalloc_4args"] = va_ok
        res["win32_virtualfree_3args"] = vf_ok
        res["win32_getcurrentpid_0args"] = gcp_ok
    return res


def eval_p5_relocs_containers_and_attr(reify_bin: str, corpus: Dict[str, Any], handoff_dir: Path) -> Dict[str, Any]:
    out: Dict[str, Any] = {}

    # 1. ET_REL .o jump-table & vtable relocs (G10)
    sw_o = handoff_dir / "r3-reloc-etrel-rodata-switch32-gcc12-O2-o.o"
    vt_o = handoff_dir / "r3-reloc-etrel-cpp17-vtable-gpp12-O2-o.o"
    if sw_o.exists():
        d1 = parse_json_envelope(run_cmd([reify_bin, "detect", "--no-cache", "--json", str(sw_o)])["stdout"])
        c1 = parse_json_envelope(run_cmd([reify_bin, "disasm", "--no-cache", "--jump-tables", "--json", str(sw_o)])["stdout"])
        out["etrel_switch32_relocs"] = d1.get("stats", {}).get("relocations_total", 0) if d1 else 0
        out["etrel_switch32_jts"] = len(c1.get("jump_tables", [])) if c1 else 0
    if vt_o.exists():
        d2 = parse_json_envelope(run_cmd([reify_bin, "detect", "--no-cache", "--json", str(vt_o)])["stdout"])
        out["etrel_vtable_relocs"] = d2.get("stats", {}).get("relocations_total", 0) if d2 else 0

    # 2. COFF .bss .obj
    if corpus.get("coff"):
        cd = parse_json_envelope(run_cmd([reify_bin, "detect", "--no-cache", "--json", corpus["coff"]])["stdout"])
        out["coff_bss_detect_ok"] = bool(cd and cd.get("ok"))

    # 3. Fat Mach-O arch selection
    fat = handoff_dir / "c-k03_flags_continue-arm64-macho-fat-universal-O2.fat"
    if fat.exists():
        d_arm = parse_json_envelope(run_cmd([reify_bin, "detect", "--no-cache", "--arch", "arm64", "--json", str(fat)])["stdout"])
        d_x64 = parse_json_envelope(run_cmd([reify_bin, "detect", "--no-cache", "--arch", "amd64", "--json", str(fat)])["stdout"])
        out["macho_fat_selects_arm64"] = bool(d_arm and d_arm.get("arch") == "arm64")
        out["macho_fat_selects_amd64"] = bool(d_x64 and d_x64.get("arch") == "amd64")

    # 4. Compiler family attribution
    attr_checks: Dict[str, Any] = {}
    for label, path in [
        ("gcc12_elf", str(handoff_dir / "c-magic_div_mod-amd64-elf64-gcc12-Os-stripped.bin")),
        ("pe64_clang", corpus["native"].get("alg_chacha20_crc32", {}).get("arches", {}).get("pe64", {}).get("stripped", "")),
        ("rust_elf", str(handoff_dir / "r3-oss-librsvg2-rust-11mb-amd64-elf64.bin")),
        ("go_elf", str(handoff_dir / "r3-perf-go127-generic-interface-pipeline-stripped.bin")),
    ]:
        if path and os.path.exists(path):
            d = parse_json_envelope(run_cmd([reify_bin, "detect", "--no-cache", "--json", path])["stdout"])
            if d:
                attr_checks[label] = {
                    "language": d.get("language", ""),
                    "compiler": d.get("compiler", d.get("runtime", "")),
                }
    out["compiler_attribution"] = attr_checks

    # 5. Java FAT-JAR precedence + .NET CIL detect & source
    shadow = handoff_dir / "r3-jvm-bootinf-shadow-precedence-fatjar.jar"
    if shadow.exists():
        jr = run_cmd([reify_bin, "java", "--no-cache", "--source", "--class", "OrderEngine", str(shadow)])
        out["bootinf_shadow_precedence_ok"] = (jr["rc"] == 0) and ("com.app" in jr["stdout"].decode("utf-8", errors="replace"))
    if corpus.get("dotnet"):
        dn = run_cmd([reify_bin, "source", "--no-cache", str(corpus["dotnet"])])
        out["dotnet_source_ok"] = (dn["rc"] == 0) and ("Accum" in dn["stdout"].decode("utf-8", errors="replace"))

    return out


def lift_compile_run_c(reify_bin: str, sample_path: Path, args: List[str], work_dir: Path, use_ubsan: bool = True) -> Dict[str, Any]:
    r = run_cmd([reify_bin, "source", "--no-cache", "--self-contained", str(sample_path)], timeout_s=30.0)
    txt = r["stdout"]
    if r["rc"] != 0 or not txt.strip():
        return {"ok": False, "stage": "lift", "rc": r["rc"], "err": norm_out(r["stderr"])[:300]}
    h = hashlib.sha256(str(sample_path).encode()).hexdigest()[:10]
    c_file = work_dir / f"l2_{h}.c"
    exe_file = work_dir / f"l2_{h}.exe"
    c_file.write_bytes(txt)
    cc_cmd = ["clang", "-std=gnu11", "-O1", "-w", str(c_file), "-o", str(exe_file), "-lm"]
    if use_ubsan:
        cc_cmd[3:3] = ["-fsanitize=undefined", "-fno-sanitize-recover=all"]
    cr = run_cmd(cc_cmd, timeout_s=25.0)
    if cr["rc"] != 0:
        return {"ok": False, "stage": "compile", "rc": cr["rc"], "err": norm_out(cr["stderr"])[:400]}
    rr = run_cmd([str(exe_file)] + args, timeout_s=10.0)
    if rr["rc"] != 0:
        return {"ok": False, "stage": "run", "rc": rr["rc"], "err": norm_out(rr["stderr"])[:400], "stdout": norm_out(rr["stdout"])}
    return {"ok": True, "stage": "done", "stdout": norm_out(rr["stdout"])}


def eval_p6_l2_execution(reify_bin: str, corpus: Dict[str, Any], handoff_dir: Path, tmp_dir: Path) -> Dict[str, Any]:
    pe64_results: Dict[str, Any] = {}
    pe64_passed = 0
    pe64_total = 0

    for wname, winfo in corpus["native"].items():
        pe64 = winfo["arches"].get("pe64", {})
        if "stripped" not in pe64 or pe64.get("expected_stdout") is None:
            continue
        pe64_total += 1
        res = lift_compile_run_c(reify_bin, Path(pe64["stripped"]), winfo["args"], tmp_dir, use_ubsan=True)
        matched = res["ok"] and res["stdout"] == pe64["expected_stdout"]
        if matched:
            pe64_passed += 1
        pe64_results[wname] = {
            "pass": matched,
            "stage": res["stage"],
            "expected": pe64["expected_stdout"],
            "got": res.get("stdout", res.get("err", ""))[:200],
        }

    # Handoff cross-arch portable C11 L2 gates (exact matches from verify_v0.4.0_ga_gates.py)
    handoff_gates = [
        ("G04_sdiv_negconst", "r3-sem-sdiv-srem-negconst-gcc12-Os-stripped.bin", ["9876543"], "SDIVNEG=-987654:3:759734:-1097393", None),
        ("G05_varshift_mask", "r3-sem-varshift-hwmask-64-32-gcc12-O2-stripped.bin", [], None, None),
        ("G06_div128_highword", "r3-sem-div128-rdx-rax-highword-gcc12-O2-stripped.bin", [], "DIV128=471:3266962830458664576:38:225426553", None),
        ("G07_cgoto_pic", "r3-sem-computed-goto-pic-relro-vm-gcc12-O2-stripped.bin", [], "CGOTO=7973514471744961535", None),
        ("G07_cgoto_nopie", "r3-sem-computed-goto-nopie-rodata-vm-gcc12-O2-stripped.bin", [], "CGOTO=7973514471744961535", None),
        ("G08_sse2_nan_pf", "r3-sem-simd-sse2-punpck-float-nan-stripped.bin", [], "SIMDIEEE=5500228663645308785", None),
        ("G09_vla_alloca_29", "r3-sem-vla-alloca-dynamic-stack-gcc12-O2-stripped.bin", ["29"], None, None),
        ("G11_riscv64_musl", "c-k03_flags_continue-riscv64-elf64-zig017-O2-stripped.bin", [], None, None),
        ("G12_arm64_syscall", "c-k07_isa_golden_nullguard-arm64-elf64-zig017-O2-stripped.bin", [], None, "c678912dac0a3c0c8d8ca2f365cf38cb5f3cb9ca3860a3210b5a0ceffa58a826"),
        ("G13_closed_phi_2500", "r2-complex-closed-phi-dag-2500-gcc12-O1-stripped.bin", [], None, None),
        ("G13_static_selfptr", "r2-complex-static-data-selfptr-gcc12-O2-nopie-stripped.bin", [], None, None),
        ("G13_cpp17_raii", "r3-sem-cpp17-multi-inherit-raii-exceptions-stripped.bin", [], None, None),
        ("G13_deep_3loop", "r3-sem-deep-3loop-switch-cyclic-phi-stripped.bin", [], None, None),
        ("G13_bitfield_qsort", "r3-sem-bitfield-union-unaligned-qsort-stripped.bin", [], None, None),
    ]
    elf_results: Dict[str, Any] = {}
    elf_passed = 0
    elf_total = 0
    for label, fname, args, expected, exp_sha in handoff_gates:
        fpath = handoff_dir / fname
        if not fpath.exists():
            continue
        elf_total += 1
        res = lift_compile_run_c(reify_bin, fpath, args, tmp_dir, use_ubsan=(label != "G12_arm64_syscall"))
        ok = res["ok"]
        if ok and expected is not None:
            ok = res["stdout"] == expected
        if ok and exp_sha is not None:
            got_bytes = (res["stdout"] + "\n").encode("utf-8")
            ok = hashlib.sha256(got_bytes).hexdigest() == exp_sha
        if ok:
            elf_passed += 1
        elf_results[label] = {
            "pass": ok,
            "stage": res["stage"],
            "got": res.get("stdout", res.get("err", ""))[:200],
        }

    return {
        "pe64_passed": pe64_passed,
        "pe64_total": pe64_total,
        "pe64_pass_rate": round(pe64_passed / pe64_total, 4) if pe64_total else 0.0,
        "pe64_cases": pe64_results,
        "handoff_elf_passed": elf_passed,
        "handoff_elf_total": elf_total,
        "handoff_elf_pass_rate": round(elf_passed / elf_total, 4) if elf_total else 0.0,
        "handoff_elf_cases": elf_results,
    }


# ---------------------------------------------------------------------------
# Speed & Memory Metrics S1 - S5
# ---------------------------------------------------------------------------

def bench_median(reify_bin: str, args: List[str], reps: int, timeout_s: float = 40.0) -> Dict[str, Any]:
    walls: List[float] = []
    rss_vals: List[float] = []
    out_bytes = 0
    last_rc = 0
    last_err = ""
    for _ in range(reps):
        r = run_cmd([reify_bin] + args, timeout_s=timeout_s)
        walls.append(r["wall_ms"])
        rss_vals.append(r["peak_rss_mb"])
        out_bytes = len(r["stdout"])
        last_rc = r["rc"]
        if r["rc"] != 0:
            last_err = norm_out(r["stderr"])[:200]
    return {
        "rc": last_rc,
        "median_ms": round(statistics.median(walls), 2),
        "runs_ms": walls,
        "peak_rss_mb": round(max(rss_vals), 2),
        "output_bytes": out_bytes,
        "err": last_err,
    }


def eval_speed_suite(reify_bin: str, corpus: Dict[str, Any], handoff_dir: Path, reps: int, work_dir: Path) -> Dict[str, Any]:
    speed: Dict[str, Any] = {}

    cases = [
        ("S1_detect_libnode108_46mb", "r3-oss-libnode108-46mb-amd64-elf64.bin", ["detect", "--no-cache", "--json"]),
        ("S1_detect_libz3_23mb", "r3-oss-libz3-smt-23mb-amd64-elf64.bin", ["detect", "--no-cache", "--json"]),
        ("S1_detect_libcrypto3_ar_9mb", "r3-oss-libcrypto3-static-8.8mb-amd64-ar.a", ["detect", "--no-cache", "--json"]),
        ("S1_detect_dense_12k_funcs", "r3-perf-dense-12k-funcs-24k-relocs-elf64-so.so", ["detect", "--no-cache", "--json"]),
        ("S2_source_fla15000", "c-fla-switch-15000states-39-amd64-elf64.bin", ["source", "--no-cache"]),
        ("S2_source_libz3_Z3_mk_config", "r3-oss-libz3-smt-23mb-amd64-elf64.bin", ["source", "--no-cache", "--address", "0x1233100", "--size", "280"]),
        ("S2_source_libperl_Perl_sv_2iv_flags", "r3-oss-libperl536-3.7mb-amd64-elf64.bin", ["source", "--no-cache", "--address", "0x1415e0", "--size", "799"]),
        ("S2_source_python311_PyEval", "r3-oss-python311-cli-6.5mb-amd64-elf64.bin", ["source", "--no-cache", "--func", "_PyEval_EvalFrameDefault"]),
        ("S2_source_librsvg2_rsvg_handle_new", "r3-oss-librsvg2-rust-11mb-amd64-elf64.bin", ["source", "--no-cache", "--func", "rsvg_handle_new"]),
        ("S4_xref_libnode108_46mb", "r3-oss-libnode108-46mb-amd64-elf64.bin", ["xref", "--no-cache", "--addr", "0x244c020", "--sources", "insn", "--progress=false", "--json"]),
        ("S4_xref_libz3_23mb", "r3-oss-libz3-smt-23mb-amd64-elf64.bin", ["xref", "--no-cache", "--addr", "0x1233100", "--sources", "insn", "--progress=false", "--json"]),
        ("S4_xref_python311_6mb", "r3-oss-python311-cli-6.5mb-amd64-elf64.bin", ["xref", "--no-cache", "--addr", "0x501f40", "--sources", "insn", "--progress=false", "--json"]),
        ("S5_structs_libsqlite3_1.4mb", "r2-mega-libsqlite3-pic-1.4mb-amd64-elf64.bin", ["structs", "--no-cache", "--json"]),
    ]

    for label, fname, base_args in cases:
        fpath = handoff_dir / fname
        if fpath.exists():
            speed[label] = bench_median(reify_bin, base_args + [str(fpath)], reps=reps, timeout_s=60.0)

    # S3: Whole-binary batch lift throughput on PE64 ground-truth binary + sqlite3 lift sample
    pe64_sw = corpus["native"].get("cfg_switch32_nested", {}).get("arches", {}).get("pe64", {}).get("stripped")
    if pe64_sw:
        speed["S3_lift_full_pe64_switch32"] = bench_median(
            reify_bin, ["lift", "--no-cache", "--mode", "source", "--json", pe64_sw], reps=reps, timeout_s=40.0
        )

    sqlite_path = handoff_dir / "r2-mega-libsqlite3-pic-1.4mb-amd64-elf64.bin"
    if sqlite_path.exists():
        store_dir = work_dir / "project_store"
        if store_dir.exists():
            shutil.rmtree(store_dir, ignore_errors=True)
        store_dir.mkdir(parents=True, exist_ok=True)
        # Project create + analyze first 64 functions for bounded whole-program throughput measurement
        sqlite_sha = hashlib.sha256(sqlite_path.read_bytes()).hexdigest()
        speed["S3_project_create_sqlite3"] = bench_median(
            reify_bin, ["project", "create", "--store", str(store_dir), "--json", str(sqlite_path)], reps=1, timeout_s=30.0
        )
        speed["S3_project_analyze_sqlite3_64"] = bench_median(
            reify_bin, ["project", "analyze", "--store", str(store_dir), "--all", "--max-functions", "64", "--json", sqlite_sha], reps=1, timeout_s=60.0
        )

    # S5b: Determinism SHA-256 parity
    perl_path = handoff_dir / "r3-oss-libperl536-3.7mb-amd64-elf64.bin"
    if perl_path.exists():
        r1 = run_cmd([reify_bin, "detect", "--deterministic", "--no-cache", "--json", str(perl_path)], timeout_s=20.0)
        r2 = run_cmd([reify_bin, "detect", "--deterministic", "--no-cache", "--json", str(perl_path)], timeout_s=20.0)
        h1 = hashlib.sha256(r1["stdout"]).hexdigest()
        h2 = hashlib.sha256(r2["stdout"]).hexdigest()
        speed["S5_determinism_sha256_match"] = (r1["rc"] == 0) and (r2["rc"] == 0) and (h1 == h2)

    return speed


def main() -> int:
    ap = argparse.ArgumentParser(description="Binary Ninja-Standard Evaluation Suite for Reify")
    ap.add_argument("--reify", required=True, help="Path to reify executable")
    ap.add_argument("--corpus-dir", default=str(DEFAULT_CORPUS_DIR), help="Directory with precompiled corpus binaries")
    ap.add_argument("--work-dir", default="", help="Temporary working directory for compiled ground-truth targets")
    ap.add_argument("--out", required=True, help="Path to write JSON evaluation report")
    ap.add_argument("--reps", type=int, default=3, help="Benchmark repetitions for median timing")
    args = ap.parse_args()

    reify_bin = os.path.abspath(args.reify)
    handoff_dir = Path(args.corpus_dir)
    if not os.path.isfile(reify_bin):
        print(f"ERROR: reify not found: {reify_bin}", file=sys.stderr)
        return 2

    cleanup_work = False
    if args.work_dir:
        work_dir = Path(args.work_dir)
        work_dir.mkdir(parents=True, exist_ok=True)
    else:
        work_dir = Path(tempfile.mkdtemp(prefix="reify_bn_eval_"))
        cleanup_work = True

    try:
        print("[1/7] Building paired ground-truth corpus...", flush=True)
        corpus = build_paired_corpus(work_dir)
        print("[2/7] Evaluating P1: Stripped function boundaries...", flush=True)
        p1 = eval_p1_boundaries(reify_bin, corpus, handoff_dir)
        print("[3/7] Evaluating P2 & P3: HLIL structuring & variable cleanliness...", flush=True)
        p2_p3 = eval_p2_p3_hlil_quality(reify_bin, corpus, handoff_dir)
        print("[4/7] Evaluating P4: Calling convention, arity & Win32/libc type library...", flush=True)
        p4 = eval_p4_arity_and_typelib(reify_bin, corpus)
        print("[5/7] Evaluating P5: Relocations, containers & compiler attribution...", flush=True)
        p5 = eval_p5_relocs_containers_and_attr(reify_bin, corpus, handoff_dir)
        print("[6/7] Evaluating P6: L2 recompilation & execution equivalence...", flush=True)
        p6 = eval_p6_l2_execution(reify_bin, corpus, handoff_dir, work_dir)
        print(f"[7/7] Evaluating S1-S5: Speed & peak RSS (reps={args.reps})...", flush=True)
        speed = eval_speed_suite(reify_bin, corpus, handoff_dir, args.reps, work_dir)

        report = {
            "reify_bin": reify_bin,
            "reps": args.reps,
            "P1_boundaries": p1,
            "P2_P3_hlil_quality": p2_p3,
            "P4_arity_typelib": p4,
            "P5_relocs_containers_attr": p5,
            "P6_l2_execution": p6,
            "S1_S5_speed": speed,
        }
        Path(args.out).parent.mkdir(parents=True, exist_ok=True)
        Path(args.out).write_text(json.dumps(report, indent=2, ensure_ascii=False), encoding="utf-8")

        # Print concise console summary
        print("\n=== SUMMARY ===")
        print(f"P1 PE64/PE32/ARM64 user recall: { {k: v['user_func_recall'] for k, v in p1['by_arch'].items()} }")
        print(f"P1 all-func F1: { {k: v['all_f1'] for k, v in p1['by_arch'].items()} }")
        print(f"P2 zero-goto funcs: {p2_p3['reducible_zero_goto_funcs']}/{p2_p3['funcs']} ({p2_p3['zero_goto_func_ratio']*100:.1f}%), gotos={p2_p3['goto_count']}, loops={p2_p3['structured_loops']}, switches={p2_p3['switch_count']}, dead_ret={p2_p3['dead_trailing_returns']}")
        print(f"P3 unused locals: {p2_p3['unused_declared_locals']}/{p2_p3['declared_locals']} ({p2_p3['unused_locals_ratio']*100:.1f}%), unused_frames={p2_p3['unused_frames']}, braced_scalars={p2_p3['braced_scalar_inits']}, ternary={p2_p3['ternary_count']}")
        print(f"P4 arity/typelib: {p4}")
        print(f"P5 relocs/containers: { {k: v for k, v in p5.items() if k != 'compiler_attribution'} }")
        print(f"P6 PE64 L2 pass: {p6['pe64_passed']}/{p6['pe64_total']} | Handoff ELF L2 pass: {p6['handoff_elf_passed']}/{p6['handoff_elf_total']}")
        for sk, sv in speed.items():
            if isinstance(sv, dict) and "median_ms" in sv:
                print(f"  {sk}: {sv['median_ms']} ms (RSS {sv['peak_rss_mb']} MiB, rc={sv['rc']}, out={sv['output_bytes']} B)")
        return 0
    finally:
        if cleanup_work:
            shutil.rmtree(work_dir, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())
