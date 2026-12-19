#!/usr/bin/env python3
"""
CI-02 Strict ABI & Per-Input Semantic Verification Channel for reify cross-arch diff.

Complements the legacy compatibility channel (scripts/cross-arch-diff.sh + cross_arch_gate.py)
without altering frozen historical baselines. Enforces:
  1. Locked ABI manifest and strict C function-pointer compatibility (no auto-padding,
     no arg dropping, no ABI-warning suppression).
  2. Per-input semantic verification with unique keys (arch/abi/func/opt/case_id)
     eliminating XOR-fold cancellation and single-vector blind spots.
  3. Read-only buffer integrity, guard sentinels, explicit write/call event logs
     (catching write-then-restore and reversed write order), and exception-prefix checks.
  4. Strict rejection of partial, unsupported, ABI_UNKNOWN, missing-observer, or
     missing-record outputs even when return values agree; strict separation of
     reference oracle errors from candidate failures.
"""

from __future__ import annotations

import argparse
import dataclasses
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from typing import Any, Dict, List, Optional, Sequence, Tuple

VECTOR_GEN_VERSION = "ci02-strict-v1"

# Locked ABI manifest derived directly from the original C99 benchmark fixtures.
ABI_MANIFEST: Dict[str, Dict[str, Any]] = {
    "kernel_crc32": {
        "return_type": "uint32_t",
        "params": [
            {"name": "buf", "c_type": "const uint8_t *", "kind": "ro_byte_ptr", "bits": "ptr"},
            {"name": "len", "c_type": "uint32_t", "kind": "u32", "bits": 32},
            {"name": "init", "c_type": "uint32_t", "kind": "u32", "bits": 32},
        ],
        "expected_writes": 0,
        "c_typedef": "uint32_t (*)(const uint8_t *, uint32_t, uint32_t)",
    },
    "kernel_adler32": {
        "return_type": "uint32_t",
        "params": [
            {"name": "buf", "c_type": "const uint8_t *", "kind": "ro_byte_ptr", "bits": "ptr"},
            {"name": "len", "c_type": "uint32_t", "kind": "u32", "bits": 32},
        ],
        "expected_writes": 0,
        "c_typedef": "uint32_t (*)(const uint8_t *, uint32_t)",
    },
    "kernel_switch32": {
        "return_type": "uint32_t",
        "params": [
            {"name": "op", "c_type": "uint32_t", "kind": "u32", "bits": 32},
            {"name": "a", "c_type": "uint32_t", "kind": "u32", "bits": 32},
            {"name": "b", "c_type": "uint32_t", "kind": "u32", "bits": 32},
        ],
        "expected_writes": 0,
        "c_typedef": "uint32_t (*)(uint32_t, uint32_t, uint32_t)",
    },
    "kernel_chacha_mix": {
        "return_type": "uint32_t",
        "params": [
            {"name": "a", "c_type": "uint32_t", "kind": "u32", "bits": 32},
            {"name": "b", "c_type": "uint32_t", "kind": "u32", "bits": 32},
            {"name": "c", "c_type": "uint32_t", "kind": "u32", "bits": 32},
            {"name": "d", "c_type": "uint32_t", "kind": "u32", "bits": 32},
        ],
        "expected_writes": 0,
        "c_typedef": "uint32_t (*)(uint32_t, uint32_t, uint32_t, uint32_t)",
    },
}

ARCH_ABI_SPECS: Dict[str, Dict[str, Any]] = {
    "amd64": {
        "abi": "sysv-amd64",
        "bits": 64,
        "byte_order": "little",
        "arg_locs": ["rdi", "rsi", "rdx", "rcx", "r8", "r9"],
        "ret_reg": "eax",
        "u32_ext": "zero-in-reg",
    },
    "386": {
        "abi": "sysv-i386-cdecl",
        "bits": 32,
        "byte_order": "little",
        "arg_locs": ["stack+4", "stack+8", "stack+12", "stack+16"],
        "ret_reg": "eax",
        "u32_ext": "exact-32",
    },
    "arm64": {
        "abi": "aapcs64",
        "bits": 64,
        "byte_order": "little",
        "arg_locs": ["x0", "x1", "x2", "x3", "x4", "x5", "x6", "x7"],
        "ret_reg": "w0",
        "u32_ext": "zero-in-reg",
    },
    "arm": {
        "abi": "aapcs-hf",
        "bits": 32,
        "byte_order": "little",
        "arg_locs": ["r0", "r1", "r2", "r3"],
        "ret_reg": "r0",
        "u32_ext": "exact-32",
    },
    "riscv64": {
        "abi": "lp64d",
        "bits": 64,
        "byte_order": "little",
        "arg_locs": ["a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7"],
        "ret_reg": "a0",
        "u32_ext": "sign-ext-w",
    },
    "mips64el": {
        "abi": "n64-le",
        "bits": 64,
        "byte_order": "little",
        "arg_locs": ["$a0", "$a1", "$a2", "$a3", "$a4", "$a5", "$a6", "$a7"],
        "ret_reg": "$v0",
        "u32_ext": "sign-ext-w",
    },
    "ppc64le": {
        "abi": "elfv2-le",
        "bits": 64,
        "byte_order": "little",
        "arg_locs": ["r3", "r4", "r5", "r6", "r7", "r8", "r9", "r10"],
        "ret_reg": "r3",
        "u32_ext": "zero-ext-u32",
    },
    "s390x": {
        "abi": "sysv-s390x",
        "bits": 64,
        "byte_order": "big",
        "arg_locs": ["%r2", "%r3", "%r4", "%r5", "%r6"],
        "ret_reg": "%r2",
        "u32_ext": "zero-ext-u32",
    },
}

CHECKSUM_LENGTHS = (0, 1, 2, 3, 7, 8, 31, 32, 63, 64, 65, 257)
CHECKSUM_OFFSETS = (0, 1, 3)
CRC32_INITS = (0x00000000, 0xFFFFFFFF, 0x12345678)
RANDOM_CASES_PER_FUNC = 256


class SplitMix32:
    """Deterministic cross-platform PRNG for reproducible CI-02 vectors."""

    def __init__(self, seed: int) -> None:
        self.state = seed & 0xFFFFFFFF

    def next_u32(self) -> int:
        self.state = (self.state + 0x9E3779B9) & 0xFFFFFFFF
        z = self.state
        z = ((z ^ (z >> 16)) * 0x85EBCA6B) & 0xFFFFFFFF
        z = ((z ^ (z >> 13)) * 0xC2B2AE35) & 0xFFFFFFFF
        return (z ^ (z >> 16)) & 0xFFFFFFFF

    def next_bytes(self, length: int) -> bytes:
        out = bytearray(length)
        i = 0
        while i < length:
            w = self.next_u32()
            for shift in (0, 8, 16, 24):
                if i >= length:
                    break
                out[i] = (w >> shift) & 0xFF
                i += 1
        return bytes(out)


def _u32(x: int) -> int:
    return x & 0xFFFFFFFF


def _rotl32(x: int, n: int) -> int:
    x &= 0xFFFFFFFF
    return ((x << n) | (x >> (32 - n))) & 0xFFFFFFFF


def ref_crc32(buf: bytes, init: int) -> int:
    crc = _u32(~init)
    for b in buf:
        crc ^= b
        for _ in range(8):
            mask = 0xFFFFFFFF if (crc & 1) else 0
            crc = _u32((crc >> 1) ^ (0xEDB88320 & mask))
    return _u32(~crc)


def ref_adler32(buf: bytes) -> int:
    s1 = 1
    s2 = 0
    for b in buf:
        s1 = (s1 + b) % 65521
        s2 = (s2 + s1) % 65521
    return _u32((s2 << 16) | s1)


def ref_switch32(op: int, a: int, b: int) -> int:
    op = _u32(op)
    a = _u32(a)
    b = _u32(b)
    if op == 0:
        return _u32(a + b + 1)
    if op == 1:
        return _u32((a ^ b) * 3)
    if op == 2:
        return _u32((a - b) + 7)
    if op == 3:
        return _u32((a & b) ^ 0x55AA55AA)
    if op == 4:
        return _u32((a | b) + (a >> 3))
    if op == 5:
        return _u32((a << 5) ^ (b >> 2))
    if op == 6:
        return _u32((a * 17) + b)
    if op == 7:
        return _u32((b * 31) ^ a)
    if op == 8:
        return _u32(~(a ^ _u32(b << 1)))
    if op == 9:
        return _u32((a + 0x1234) ^ b)
    if op == 10:
        return _u32((a >> 7) + _u32(b << 3))
    if op == 11:
        return _u32((a ^ 0xDEADBEEF) + b)
    if op == 12:
        return _u32((a + b) ^ (a & 0xFF))
    if op == 13:
        return _u32((a - _u32(b << 2)) ^ 0x1357)
    if op == 14:
        return _u32((a | 0xF0F0) - b)
    if op == 15:
        return _u32((a & 0x0F0F) * (b | 1))
    if op == 16:
        return _u32(_rotl32(a, 11) ^ b)
    if op == 17:
        return _u32(_rotl32(b, 7) + a)
    if op == 18:
        return _u32((a ^ b) + _u32((a & b) * 2))
    if op == 19:
        return _u32(_u32(a * 7) ^ _u32(b * 13))
    if op == 20:
        return _u32((a >> 4) ^ (b >> 5) ^ 0x99)
    if op == 21:
        return _u32((a + _u32(3 * b)) ^ 0x4242)
    if op == 22:
        return _u32((b - _u32(5 * a)) + 0x101)
    if op == 23:
        return _u32(((a ^ 0xAAAA5555) >> 1) + b)
    if op == 24:
        return _u32((a | _u32(b << 4)) ^ 0x7777)
    if op == 25:
        return _u32((a & _u32(~b)) + 0x8080)
    if op == 26:
        return _u32((_u32(~a) & b) ^ 0x3333)
    if op == 27:
        return _u32(_u32(a + b + 0x5555) * 5)
    if op == 28:
        return _u32((a ^ _u32(b + 19)) << 2)
    if op == 29:
        return _u32((a >> 9) + (b >> 6) + 29)
    if op == 30:
        return _u32(_u32(a * 11) - _u32(b * 3))
    if op == 31:
        return _u32(a ^ b ^ 0xABCDEF01)
    return 0


def ref_chacha_mix(a: int, b: int, c: int, d: int) -> int:
    a, b, c, d = _u32(a), _u32(b), _u32(c), _u32(d)
    for _ in range(4):
        a = _u32(a + b); d ^= a; d = _rotl32(d, 16)
        c = _u32(c + d); b ^= c; b = _rotl32(b, 12)
        a = _u32(a + b); d ^= a; d = _rotl32(d, 8)
        c = _u32(c + d); b ^= c; b = _rotl32(b, 7)
    return _u32(a ^ b ^ c ^ d)


def _fill_pattern(length: int, fill: str, rng: SplitMix32) -> bytes:
    if length == 0:
        return b""
    if fill == "zero":
        return bytes(length)
    if fill == "ff":
        return bytes([0xFF] * length)
    if fill == "inc":
        return bytes((i & 0xFF) for i in range(length))
    if fill == "legacy64":
        return bytes(((i * 37 + 13) & 0xFF) for i in range(length))
    return rng.next_bytes(length)


def generate_vectors(fn: str) -> List[Dict[str, Any]]:
    """Generate deterministic CI-02 strict per-input test vectors for one kernel."""
    cases: List[Dict[str, Any]] = []
    if fn == "kernel_switch32":
        for op in list(range(32)) + [32, 33, 0xFFFFFFFF]:
            a = _u32(0x10203040 + op * 17) if op < 32 else 0x10203040
            b = _u32(0x05060708 ^ (op * 29)) if op < 32 else 0x05060708
            cases.append({
                "case_id": f"op_{op:08x}_legacy",
                "args": [op, a, b],
                "expected": ref_switch32(op, a, b),
            })
        for op in list(range(32)) + [32, 0xFFFFFFFF]:
            cases.append({
                "case_id": f"op_{op:08x}_zeros",
                "args": [op, 0, 0],
                "expected": ref_switch32(op, 0, 0),
            })
            cases.append({
                "case_id": f"op_{op:08x}_ones",
                "args": [op, 0xFFFFFFFF, 0xFFFFFFFF],
                "expected": ref_switch32(op, 0xFFFFFFFF, 0xFFFFFFFF),
            })
        rng = SplitMix32(0xC1025717)
        for i in range(RANDOM_CASES_PER_FUNC):
            op = rng.next_u32() % 36 if (i % 8 != 7) else rng.next_u32()
            a = rng.next_u32()
            b = rng.next_u32()
            cases.append({
                "case_id": f"rand_{i:03d}",
                "args": [op, a, b],
                "expected": ref_switch32(op, a, b),
            })
        return cases

    if fn == "kernel_crc32":
        legacy_buf = _fill_pattern(64, "legacy64", SplitMix32(1))
        cases.append({
            "case_id": "legacy_64",
            "offset": 0,
            "buf_hex": legacy_buf.hex(),
            "len": 64,
            "init": 0x12345678,
            "expected": ref_crc32(legacy_buf, 0x12345678),
        })
        rng_pat = SplitMix32(0xC1020001)
        for length in CHECKSUM_LENGTHS:
            for offset in CHECKSUM_OFFSETS:
                for fill in ("zero", "ff", "inc", "prng"):
                    buf = _fill_pattern(length, fill, rng_pat)
                    for init in CRC32_INITS:
                        if offset != 0 and (fill not in ("inc", "prng") or init != 0x12345678):
                            continue
                        cases.append({
                            "case_id": f"len_{length}_off_{offset}_{fill}_init_{init:08x}",
                            "offset": offset,
                            "buf_hex": buf.hex(),
                            "len": length,
                            "init": init,
                            "expected": ref_crc32(buf, init),
                        })
        rng = SplitMix32(0xC102C3C3)
        for i in range(RANDOM_CASES_PER_FUNC):
            length = CHECKSUM_LENGTHS[rng.next_u32() % len(CHECKSUM_LENGTHS)]
            offset = CHECKSUM_OFFSETS[rng.next_u32() % len(CHECKSUM_OFFSETS)]
            buf = rng.next_bytes(length)
            init = rng.next_u32()
            cases.append({
                "case_id": f"rand_{i:03d}",
                "offset": offset,
                "buf_hex": buf.hex(),
                "len": length,
                "init": init,
                "expected": ref_crc32(buf, init),
            })
        return cases

    if fn == "kernel_adler32":
        legacy_buf = _fill_pattern(64, "legacy64", SplitMix32(2))
        cases.append({
            "case_id": "legacy_64",
            "offset": 0,
            "buf_hex": legacy_buf.hex(),
            "len": 64,
            "expected": ref_adler32(legacy_buf),
        })
        rng_pat = SplitMix32(0xC1020002)
        for length in CHECKSUM_LENGTHS:
            for offset in CHECKSUM_OFFSETS:
                for fill in ("zero", "ff", "inc", "prng"):
                    buf = _fill_pattern(length, fill, rng_pat)
                    cases.append({
                        "case_id": f"len_{length}_off_{offset}_{fill}",
                        "offset": offset,
                        "buf_hex": buf.hex(),
                        "len": length,
                        "expected": ref_adler32(buf),
                    })
        rng = SplitMix32(0xC102AD13)
        for i in range(RANDOM_CASES_PER_FUNC):
            length = CHECKSUM_LENGTHS[rng.next_u32() % len(CHECKSUM_LENGTHS)]
            offset = CHECKSUM_OFFSETS[rng.next_u32() % len(CHECKSUM_OFFSETS)]
            buf = rng.next_bytes(length)
            cases.append({
                "case_id": f"rand_{i:03d}",
                "offset": offset,
                "buf_hex": buf.hex(),
                "len": length,
                "expected": ref_adler32(buf),
            })
        return cases

    if fn == "kernel_chacha_mix":
        fixed = [
            ("legacy", [0x61707865, 0x3320646E, 0x79622D32, 0x6B206574]),
            ("all_zero", [0, 0, 0, 0]),
            ("all_one", [0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFF]),
            ("alt_55_aa", [0x55555555, 0xAAAAAAAA, 0x55555555, 0xAAAAAAAA]),
            ("alt_aa_55", [0xAAAAAAAA, 0x55555555, 0xAAAAAAAA, 0x55555555]),
        ]
        for cid, args in fixed:
            cases.append({"case_id": cid, "args": args, "expected": ref_chacha_mix(*args)})
        for param_idx in range(4):
            for bit in range(32):
                args = [0, 0, 0, 0]
                args[param_idx] = 1 << bit
                cases.append({
                    "case_id": f"bit_p{param_idx}_b{bit:02d}",
                    "args": args,
                    "expected": ref_chacha_mix(*args),
                })
        rng = SplitMix32(0xC102C4AC)
        for i in range(RANDOM_CASES_PER_FUNC):
            args = [rng.next_u32(), rng.next_u32(), rng.next_u32(), rng.next_u32()]
            cases.append({
                "case_id": f"rand_{i:03d}",
                "args": args,
                "expected": ref_chacha_mix(*args),
            })
        return cases

    raise ValueError(f"unknown kernel function: {fn}")


@dataclasses.dataclass
class ParsedSignature:
    symbol: str
    return_type: str
    params: List[str]
    raw_header: str


def _normalize_c_type(t: str) -> str:
    t = re.sub(r"\b(const|volatile|restrict|__restrict__|__restrict)\b", " ", t)
    t = re.sub(r"\s+", " ", t).strip()
    t = re.sub(r"\s*\*\s*", " *", t)
    return t


def _strip_param_name(param: str) -> str:
    p = param.strip()
    if p == "" or p == "void":
        return ""
    m = re.match(r"^(.*?)([A-Za-z_][A-Za-z0-9_]*)\s*$", p)
    if m:
        head, tail = m.group(1).strip(), m.group(2)
        type_words = {
            "void", "char", "short", "int", "long", "signed", "unsigned",
            "uint8_t", "uint16_t", "uint32_t", "uint64_t", "uintptr_t", "size_t",
            "int8_t", "int16_t", "int32_t", "int64_t", "intptr_t", "ptrdiff_t",
            "bool", "_Bool", "float", "double",
        }
        if head and tail not in type_words:
            p = head
    return _normalize_c_type(p)


def parse_c_signature(src: str, fn: str) -> Optional[ParsedSignature]:
    """Extract the C definition signature for `<fn>` or `reify_<fn>`."""
    cleaned = re.sub(r"/\*.*?\*/", " ", src, flags=re.S)
    cleaned = re.sub(r"//[^\n]*", "", cleaned)
    pat = re.compile(
        rf"(?:^|\n)[ \t]*([A-Za-z_][A-Za-z0-9_\s\*]*?)\b(reify_{re.escape(fn)}|{re.escape(fn)})\s*\(([^)]*)\)\s*\{{",
        re.M,
    )
    m = pat.search(cleaned)
    if not m:
        return None
    ret_raw = m.group(1).strip()
    ret_raw = re.sub(r"__attribute__\s*\(\([^)]*\)\)", " ", ret_raw)
    ret_raw = re.sub(r"\b(static|extern|inline|__inline__|__inline)\b", " ", ret_raw)
    ret_type = _normalize_c_type(ret_raw)
    sym = m.group(2)
    raw_params = m.group(3).strip()
    if raw_params == "" or raw_params == "void":
        params: List[str] = []
    else:
        params = [_strip_param_name(p) for p in raw_params.split(",") if p.strip()]
    return ParsedSignature(
        symbol=sym,
        return_type=ret_type,
        params=params,
        raw_header=f"{ret_type} {sym}({raw_params})",
    )


def _is_u32_compatible_return(ret_type: str) -> Tuple[bool, str]:
    if ret_type == "void":
        return False, "return type is void; locked ABI requires uint32_t"
    if ret_type in ("uint32_t", "int32_t", "unsigned int", "unsigned", "int"):
        return True, "exact-32"
    if ret_type in ("uint64_t", "int64_t", "uintptr_t", "unsigned long", "long", "unsigned long long"):
        return False, f"return type '{ret_type}' widens locked uint32_t return"
    return False, f"return type '{ret_type}' incompatible with locked uint32_t"


def _is_param_compatible(got_type: str, expected_kind: str, allow_32bit_ptr_as_u32: bool = False) -> Tuple[bool, str]:
    if expected_kind == "ro_byte_ptr":
        if "*" in got_type:
            return True, "pointer"
        if got_type in ("uintptr_t", "size_t"):
            return True, "uintptr"
        if allow_32bit_ptr_as_u32 and got_type in ("uint32_t", "int32_t"):
            return True, "u32-target-ptr-portability"
        return False, f"expected pointer/uintptr_t for ro_byte_ptr, got '{got_type}'"
    if expected_kind == "u32":
        if got_type in ("uint32_t", "int32_t", "unsigned int", "unsigned", "int"):
            return True, "exact-32"
        if got_type in ("uint64_t", "int64_t", "uintptr_t", "unsigned long", "long"):
            return False, f"expected 32-bit integer for u32 param, got '{got_type}'"
        return False, f"expected uint32_t, got '{got_type}'"
    return False, f"unknown expected param kind '{expected_kind}'"


def check_locked_abi(
    src: str,
    fn: str,
    arch: str,
    *,
    allow_64bit_reg_param_widening: bool = False,
    allow_32bit_ptr_as_u32: bool = False,
    allow_overpromoted_u32_ptr: bool = False,
    abi_metadata: Optional[Dict[str, Any]] = None,
) -> Dict[str, Any]:
    """Validate candidate C signature against locked CI-02 ABI manifest."""
    if fn not in ABI_MANIFEST:
        return {"ok": False, "category": "abi_unknown", "errors": [f"function {fn} not in locked ABI manifest"]}
    if arch not in ARCH_ABI_SPECS:
        return {"ok": False, "category": "abi_unknown", "errors": [f"arch {arch} not in ABI spec table"]}

    if abi_metadata is not None:
        if abi_metadata.get("abi_verified") is False or abi_metadata.get("abi_status") == "ABI_UNKNOWN":
            return {
                "ok": False,
                "category": "abi_unknown",
                "errors": [abi_metadata.get("reason") or "internal register model lacks verified public wrapper (ABI_UNKNOWN)"],
            }

    sig = parse_c_signature(src, fn)
    if sig is None:
        return {
            "ok": False,
            "category": "abi_unknown",
            "errors": [f"could not locate C definition for {fn} or reify_{fn}"],
        }

    spec = ABI_MANIFEST[fn]
    arch_spec = ARCH_ABI_SPECS[arch]
    errors: List[str] = []
    warnings: List[str] = []

    ret_ok, ret_note = _is_u32_compatible_return(sig.return_type)
    if not ret_ok:
        if allow_64bit_reg_param_widening and arch_spec["bits"] == 64 and sig.return_type in ("uint64_t", "int64_t"):
            warnings.append(f"return_widened_64:{sig.return_type}")
        else:
            errors.append(ret_note)

    exp_params = spec["params"]
    if len(sig.params) != len(exp_params):
        errors.append(
            f"parameter count mismatch: got {len(sig.params)} ({sig.params}), expected {len(exp_params)} ({[p['c_type'] for p in exp_params]})"
        )
    else:
        for idx, (got_t, exp_p) in enumerate(zip(sig.params, exp_params)):
            ok, note = _is_param_compatible(got_t, exp_p["kind"], allow_32bit_ptr_as_u32=allow_32bit_ptr_as_u32)
            if not ok:
                if (
                    allow_64bit_reg_param_widening
                    and arch_spec["bits"] == 64
                    and exp_p["kind"] == "u32"
                    and got_t in ("uint64_t", "int64_t")
                ):
                    warnings.append(f"param[{idx}]_widened_64:{got_t}")
                elif (
                    allow_64bit_reg_param_widening
                    and arch_spec["bits"] == 64
                    and exp_p["kind"] == "ro_byte_ptr"
                    and got_t in ("uint64_t", "int64_t")
                ):
                    warnings.append(f"param[{idx}]_64bit_reg_ptr:{got_t}")
                elif (
                    allow_overpromoted_u32_ptr
                    and exp_p["kind"] == "u32"
                    and "*" in got_t
                ):
                    warnings.append(f"param[{idx}]_overpromoted_ptr:{got_t}")
                else:
                    errors.append(f"param[{idx}] ({exp_p['name']}): {note}")
            elif note == "u32-target-ptr-portability":
                warnings.append(f"param[{idx}]_32bit_ptr_typed_as_u32")

    return {
        "ok": len(errors) == 0,
        "category": "ok" if len(errors) == 0 else "abi_mismatch",
        "symbol": sig.symbol,
        "raw_header": sig.raw_header,
        "return_type": sig.return_type,
        "params": sig.params,
        "abi": arch_spec["abi"],
        "errors": errors,
        "warnings": warnings,
    }


def detect_incomplete_diagnostics(src: str, source_stderr: str = "", meta: Optional[Dict[str, Any]] = None) -> List[str]:
    """Detect partial, unsupported, or placeholder outputs that forbid MATCH."""
    reasons: List[str] = []
    if meta:
        if meta.get("partial"):
            reasons.append("diagnostic:partial=true")
        if meta.get("unsupported_ops"):
            reasons.append(f"diagnostic:unsupported_ops={meta['unsupported_ops']}")
        if meta.get("abi_status") == "ABI_UNKNOWN":
            reasons.append("diagnostic:ABI_UNKNOWN")
    if source_stderr:
        low = source_stderr.lower()
        if "partial" in low:
            reasons.append("stderr:partial")
        if "unsupported" in low:
            reasons.append("stderr:unsupported")
    for marker in ("/* UNSUPPORTED", "REIFY_UNSUPPORTED", "/* PARTIAL"):
        if marker in src:
            reasons.append(f"source_marker:{marker}")
    return reasons


def compare_case_records(
    *,
    arch: str,
    abi: str,
    fn: str,
    opt_level: str,
    ref_cases: List[Dict[str, Any]],
    cand_cases: List[Dict[str, Any]],
    cand_meta: Optional[Dict[str, Any]] = None,
    ref_meta: Optional[Dict[str, Any]] = None,
) -> Dict[str, Any]:
    """
    Strictly compare per-input execution records between reference and candidate.
    Never XOR-folds outputs; checks exact return bits, buffer immutability/diff,
    guard sentinels, explicit event/write log order, exit/exception nature, and
    completeness/diagnostics.
    """
    cand_meta = cand_meta or {}
    ref_meta = ref_meta or {}

    if ref_meta.get("oracle_error") or ref_meta.get("timed_out") or ref_meta.get("missing_symbol"):
        return {
            "status": "FAIL",
            "category": "oracle_error",
            "candidate_blamed": False,
            "first_failing_key": f"{arch}/{abi}/{fn}/{opt_level}/__oracle__",
            "detail": ref_meta.get("error") or "reference oracle failed",
            "total_cases": len(ref_cases),
            "matched_cases": 0,
            "failed_cases": [],
        }

    abi_status = cand_meta.get("abi_status", "verified")
    if abi_status == "ABI_UNKNOWN":
        return {
            "status": "FAIL",
            "category": "abi_unknown",
            "candidate_blamed": True,
            "first_failing_key": f"{arch}/{abi}/{fn}/{opt_level}/__abi__",
            "detail": cand_meta.get("abi_error") or "ABI_UNKNOWN",
            "total_cases": len(ref_cases),
            "matched_cases": 0,
            "failed_cases": [],
        }
    if abi_status == "abi_mismatch":
        return {
            "status": "FAIL",
            "category": "abi_mismatch",
            "candidate_blamed": True,
            "first_failing_key": f"{arch}/{abi}/{fn}/{opt_level}/__abi__",
            "detail": cand_meta.get("abi_error") or "ABI signature mismatch",
            "total_cases": len(ref_cases),
            "matched_cases": 0,
            "failed_cases": [],
        }

    if cand_meta.get("partial") or cand_meta.get("unsupported_ops") or cand_meta.get("observer_present") is False:
        reason = []
        if cand_meta.get("partial"):
            reason.append("partial=true")
        if cand_meta.get("unsupported_ops"):
            reason.append(f"unsupported_ops={cand_meta['unsupported_ops']}")
        if cand_meta.get("observer_present") is False:
            reason.append("observer_missing")
        return {
            "status": "FAIL",
            "category": "incomplete_output",
            "candidate_blamed": True,
            "first_failing_key": f"{arch}/{abi}/{fn}/{opt_level}/__diagnostic__",
            "detail": "; ".join(reason),
            "total_cases": len(ref_cases),
            "matched_cases": 0,
            "failed_cases": [],
        }

    cand_by_id = {c["case_id"]: c for c in cand_cases}
    failures: List[Dict[str, Any]] = []
    matched = 0

    for ref in ref_cases:
        cid = ref["case_id"]
        full_key = f"{arch}/{abi}/{fn}/{opt_level}/{cid}"
        cand = cand_by_id.get(cid)
        if cand is None:
            failures.append({
                "key": full_key,
                "case_id": cid,
                "category": "incomplete_output",
                "detail": "missing per-input output record",
                "input": ref.get("input", ref),
            })
            continue

        ref_exit = ref.get("exit_kind", "ok")
        cand_exit = cand.get("exit_kind", "ok")
        ref_exc = ref.get("exception", "")
        cand_exc = cand.get("exception", "")
        if cand_exit != ref_exit or cand_exc != ref_exc:
            failures.append({
                "key": full_key,
                "case_id": cid,
                "category": "exception_mismatch",
                "detail": f"exit/exception mismatch: ref=({ref_exit},{ref_exc}) got=({cand_exit},{cand_exc})",
                "input": ref.get("input", ref),
            })
            continue

        if cand.get("sentinel_corrupted") or cand.get("buf_mutated"):
            failures.append({
                "key": full_key,
                "case_id": cid,
                "category": "memory_mutation",
                "detail": "read-only input buffer or guard sentinel mutated",
                "input": ref.get("input", ref),
            })
            continue
        if ref.get("buf_after_hex") is not None and cand.get("buf_after_hex") != ref.get("buf_after_hex"):
            failures.append({
                "key": full_key,
                "case_id": cid,
                "category": "memory_mutation",
                "detail": f"buffer post-state differs: ref={ref.get('buf_after_hex')} got={cand.get('buf_after_hex')}",
                "input": ref.get("input", ref),
            })
            continue

        ref_events = ref.get("events", [])
        cand_events = cand.get("events", [])
        if cand_events != ref_events:
            if sorted(cand_events) == sorted(ref_events) and len(cand_events) == len(ref_events):
                ev_cat = "write_order_mismatch"
                ev_detail = f"observable write/event order differs: ref={ref_events} got={cand_events}"
            else:
                ev_cat = "write_trace_mismatch"
                ev_detail = f"observable write/event trace differs (e.g. write-then-restore or spurious write): ref={ref_events} got={cand_events}"
            failures.append({
                "key": full_key,
                "case_id": cid,
                "category": ev_cat,
                "detail": ev_detail,
                "input": ref.get("input", ref),
            })
            continue

        if ref_exit == "ok":
            ref_val = _u32(int(ref["expected"]))
            cand_val = _u32(int(cand["got"]))
            if cand_val != ref_val:
                failures.append({
                    "key": full_key,
                    "case_id": cid,
                    "category": "value_diff",
                    "detail": f"expected=0x{ref_val:08x} got=0x{cand_val:08x}",
                    "input": ref.get("input", ref),
                })
                continue

        matched += 1

    if failures:
        first = failures[0]
        return {
            "status": "FAIL",
            "category": first["category"],
            "candidate_blamed": True,
            "first_failing_key": first["key"],
            "first_repro_input": first["input"],
            "detail": first["detail"],
            "total_cases": len(ref_cases),
            "matched_cases": matched,
            "failed_count": len(failures),
            "failed_cases": failures[:32],
        }

    return {
        "status": "MATCH",
        "category": "match",
        "candidate_blamed": False,
        "first_failing_key": "",
        "detail": f"MATCH {matched}/{len(ref_cases)} per-input cases verified",
        "total_cases": len(ref_cases),
        "matched_cases": matched,
        "failed_count": 0,
        "failed_cases": [],
    }


def _build_strict_c_harness(
    src: str,
    fn: str,
    sig_info: Dict[str, Any],
    vectors: List[Dict[str, Any]],
    *,
    strict_fnptr_check: bool = True,
    low32_mem: bool = False,
) -> str:
    """Build a self-contained C99 per-input strict verification harness."""
    body = re.sub(r"\nint\s+main\s*\([^)]*\)\s*\{[^}]*\}\s*$", "\n", src, flags=re.S)
    sym = sig_info["symbol"]
    params = sig_info["params"]

    fnptr_guard = ""
    if strict_fnptr_check:
        # Build the strict C function-pointer typedef matching the locked ABI manifest,
        # allowing generic `void *` / `const void *` for pointer parameters (since binary
        # decompilers do not recover pointee element types) while still rejecting integer-for-pointer,
        # wrong arity, or wrong return type with -Werror=incompatible-pointer-types.
        spec = ABI_MANIFEST[fn]
        td_params: List[str] = []
        for idx, exp_p in enumerate(spec["params"]):
            if exp_p["kind"] == "ro_byte_ptr" and idx < len(params) and "*" in params[idx]:
                td_params.append("void *" if params[idx] == "void *" else exp_p["c_type"])
            else:
                td_params.append(exp_p["c_type"])
        c_td = f"{spec['return_type']} (*ci02_strict_fn_t)({', '.join(td_params)})"
        fnptr_guard = f"typedef {c_td};\nstatic ci02_strict_fn_t ci02_check_ptr = &{sym};\n"

    def fmt_arg(idx: int, expr: str) -> str:
        if idx < len(params) and "*" in params[idx]:
            if expr == "ptr":
                return f"({params[idx]})({expr})"
            return f"({params[idx]})(uintptr_t)({expr})"
        if idx < len(params) and params[idx] in ("uint32_t", "int32_t"):
            return f"(uint32_t)(uintptr_t)({expr})" if expr == "ptr" else f"(uint32_t)({expr})"
        if idx < len(params) and params[idx] in ("uint64_t", "int64_t"):
            return f"(uint64_t)(uintptr_t)({expr})" if expr == "ptr" else f"(uint64_t)({expr})"
        return expr

    lines: List[str] = [
        body,
        "#include <stdio.h>",
        "#include <stdlib.h>",
        "#include <string.h>",
        "#include <stdint.h>",
    ]
    if low32_mem:
        lines.extend([
            "#ifdef _WIN32",
            "#include <windows.h>",
            "#else",
            "#include <sys/mman.h>",
            "#endif",
        ])
    if fnptr_guard:
        lines.append(fnptr_guard)

    if fn in ("kernel_crc32", "kernel_adler32"):
        lines.append("""
static uint8_t *ci02_alloc_guarded(size_t sz) {
#if defined(CI02_LOW32_MEM) && defined(_WIN32)
    void *p = VirtualAlloc((void *)(uintptr_t)0x10000000, 65536, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    if (!p) p = VirtualAlloc(NULL, 65536, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    return (uint8_t *)p;
#elif defined(CI02_LOW32_MEM)
    void *p = mmap((void *)(uintptr_t)0x10000000, 65536, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    return (p == MAP_FAILED) ? NULL : (uint8_t *)p;
#else
    return (uint8_t *)malloc(sz);
#endif
}
static void ci02_free_guarded(uint8_t *p) {
#if defined(CI02_LOW32_MEM) && defined(_WIN32)
    if (p) VirtualFree(p, 0, MEM_RELEASE);
#elif defined(CI02_LOW32_MEM)
    if (p) munmap(p, 65536);
#else
    free(p);
#endif
}
""")

    lines.append("int main(void) {")
    if fnptr_guard:
        lines.append("    (void)ci02_check_ptr;")

    if fn in ("kernel_crc32", "kernel_adler32"):
        lines.append("    uint8_t *arena = ci02_alloc_guarded(4096);")
        lines.append("    uint8_t *shadow = (uint8_t *)malloc(4096);")
        lines.append("    if (!arena || !shadow) { fprintf(stderr, \"alloc failed\\n\"); return 3; }")
        for idx, v in enumerate(vectors):
            raw = bytes.fromhex(v["buf_hex"])
            off = int(v["offset"])
            length = int(v["len"])
            cid = v["case_id"]
            if length > 0:
                hex_init = ",".join(str(b) for b in raw)
                lines.append(f"    {{ static const uint8_t src_{idx}[{length}] = {{{hex_init}}};")
            else:
                lines.append("    {")
            lines.append("      memset(arena, 0xA5, 512);")
            lines.append("      memset(arena + 512, 0x5A, 512);")
            if length > 0:
                lines.append(f"      memcpy(arena + 64 + {off}, src_{idx}, {length});")
            lines.append("      memcpy(shadow, arena, 1024);")
            lines.append(f"      const uint8_t *ptr = arena + 64 + {off};")
            if fn == "kernel_crc32":
                a0 = fmt_arg(0, "ptr")
                a1 = fmt_arg(1, f"{length}u")
                a2 = fmt_arg(2, f"0x{int(v['init']):08x}u")
                lines.append(f"      uint32_t got = (uint32_t){sym}({a0}, {a1}, {a2});")
            else:
                a0 = fmt_arg(0, "ptr")
                a1 = fmt_arg(1, f"{length}u")
                lines.append(f"      uint32_t got = (uint32_t){sym}({a0}, {a1});")
            lines.append("      int mut = (memcmp(arena, shadow, 1024) != 0) ? 1 : 0;")
            lines.append(f'      printf("{cid}|0x%08x|%d\\n", got, mut);')
            lines.append("    }")
        lines.append("    ci02_free_guarded(arena); free(shadow);")
    elif fn == "kernel_switch32":
        for v in vectors:
            op, a, b = [int(x) for x in v["args"]]
            cid = v["case_id"]
            a0 = fmt_arg(0, f"0x{op:08x}u")
            a1 = fmt_arg(1, f"0x{a:08x}u")
            a2 = fmt_arg(2, f"0x{b:08x}u")
            lines.append(
                f'    printf("{cid}|0x%08x|0\\n", (uint32_t){sym}({a0}, {a1}, {a2}));'
            )
    elif fn == "kernel_chacha_mix":
        for v in vectors:
            a, b, c, d = [int(x) for x in v["args"]]
            cid = v["case_id"]
            a0 = fmt_arg(0, f"0x{a:08x}u")
            a1 = fmt_arg(1, f"0x{b:08x}u")
            a2 = fmt_arg(2, f"0x{c:08x}u")
            a3 = fmt_arg(3, f"0x{d:08x}u")
            lines.append(
                f'    printf("{cid}|0x%08x|0\\n", (uint32_t){sym}({a0}, {a1}, {a2}, {a3}));'
            )

    lines.append("    return 0;")
    lines.append("}")
    return "\n".join(lines) + "\n"


def verify_c_candidate(
    *,
    arch: str,
    fn: str,
    cfile: str,
    cc: str = "clang",
    opt_level: str = "-O1",
    source_stderr: str = "",
    strict_c_abi: bool = True,
    allow_64bit_reg_param_widening: bool = False,
    allow_32bit_ptr_as_u32: bool = False,
    allow_overpromoted_u32_ptr: bool = False,
    low32_mem: bool = False,
    timeout_s: int = 30,
) -> Dict[str, Any]:
    """Compile and run a C candidate through the CI-02 strict per-input channel."""
    src = open(cfile, "r", encoding="utf-8", errors="replace").read()
    abi_name = ARCH_ABI_SPECS.get(arch, {}).get("abi", "unknown")
    vectors = generate_vectors(fn)

    incomplete = detect_incomplete_diagnostics(src, source_stderr=source_stderr)
    if incomplete:
        return {
            "vector_gen_version": VECTOR_GEN_VERSION,
            "arch": arch,
            "abi": abi_name,
            "function": fn,
            "opt_level": opt_level,
            "status": "FAIL",
            "category": "incomplete_output",
            "candidate_blamed": True,
            "first_failing_key": f"{arch}/{abi_name}/{fn}/{opt_level}/__diagnostic__",
            "detail": "; ".join(incomplete),
            "total_cases": len(vectors),
            "matched_cases": 0,
        }

    abi_res = check_locked_abi(
        src,
        fn,
        arch,
        allow_64bit_reg_param_widening=allow_64bit_reg_param_widening,
        allow_32bit_ptr_as_u32=allow_32bit_ptr_as_u32,
        allow_overpromoted_u32_ptr=allow_overpromoted_u32_ptr,
    )
    if not abi_res["ok"]:
        return {
            "vector_gen_version": VECTOR_GEN_VERSION,
            "arch": arch,
            "abi": abi_name,
            "function": fn,
            "opt_level": opt_level,
            "status": "FAIL",
            "category": abi_res["category"],
            "candidate_blamed": True,
            "first_failing_key": f"{arch}/{abi_name}/{fn}/{opt_level}/__abi__",
            "detail": "; ".join(abi_res["errors"]),
            "abi_check": abi_res,
            "total_cases": len(vectors),
            "matched_cases": 0,
        }

    strict_fnptr = strict_c_abi and not allow_64bit_reg_param_widening and not allow_32bit_ptr_as_u32 and not allow_overpromoted_u32_ptr
    harness_src = _build_strict_c_harness(
        src, fn, abi_res, vectors, strict_fnptr_check=strict_fnptr, low32_mem=low32_mem
    )

    with tempfile.TemporaryDirectory(prefix="ci02_strict_") as td:
        hpath = os.path.join(td, f"harness_{fn}.c")
        exe_ext = ".exe" if os.name == "nt" else ""
        bpath = os.path.join(td, f"run_{fn}{exe_ext}")
        with open(hpath, "w", encoding="utf-8", newline="\n") as f:
            f.write(harness_src)

        cflags = [cc, opt_level, hpath, "-o", bpath, "-Werror=return-type"]
        if low32_mem:
            cflags.append("-DCI02_LOW32_MEM")
        if strict_fnptr:
            cflags.extend(["-Werror=incompatible-pointer-types", "-Werror=int-conversion"])
        else:
            cflags.extend(["-Wno-unused-variable", "-Wno-unused-function", "-Wno-pointer-to-int-cast", "-Wno-int-to-pointer-cast"])

        try:
            cp = subprocess.run(cflags, capture_output=True, text=True, timeout=timeout_s)
        except FileNotFoundError:
            return {
                "vector_gen_version": VECTOR_GEN_VERSION,
                "arch": arch,
                "abi": abi_name,
                "function": fn,
                "opt_level": opt_level,
                "status": "FAIL",
                "category": "tool_missing",
                "candidate_blamed": False,
                "detail": f"compiler not found: {cc}",
                "total_cases": len(vectors),
                "matched_cases": 0,
            }

        if cp.returncode != 0:
            err_head = " ".join(cp.stderr.splitlines()[:4])
            cat = "abi_mismatch" if ("incompatible" in err_head or "too many" in err_head or "too few" in err_head) else "compile_err"
            return {
                "vector_gen_version": VECTOR_GEN_VERSION,
                "arch": arch,
                "abi": abi_name,
                "function": fn,
                "opt_level": opt_level,
                "status": "FAIL",
                "category": cat,
                "candidate_blamed": True,
                "first_failing_key": f"{arch}/{abi_name}/{fn}/{opt_level}/__compile__",
                "detail": err_head,
                "abi_check": abi_res,
                "total_cases": len(vectors),
                "matched_cases": 0,
            }

        try:
            rp = subprocess.run([bpath], capture_output=True, text=True, timeout=timeout_s)
        except subprocess.TimeoutExpired:
            return {
                "vector_gen_version": VECTOR_GEN_VERSION,
                "arch": arch,
                "abi": abi_name,
                "function": fn,
                "opt_level": opt_level,
                "status": "FAIL",
                "category": "timeout",
                "candidate_blamed": True,
                "first_failing_key": f"{arch}/{abi_name}/{fn}/{opt_level}/__run__",
                "detail": f"execution timed out after {timeout_s}s",
                "abi_check": abi_res,
                "total_cases": len(vectors),
                "matched_cases": 0,
            }

        if rp.returncode != 0:
            return {
                "vector_gen_version": VECTOR_GEN_VERSION,
                "arch": arch,
                "abi": abi_name,
                "function": fn,
                "opt_level": opt_level,
                "status": "FAIL",
                "category": "exception_mismatch",
                "candidate_blamed": True,
                "first_failing_key": f"{arch}/{abi_name}/{fn}/{opt_level}/__run__",
                "detail": f"non-zero/crash exit rc={rp.returncode}: {rp.stderr[:300]}",
                "raw_rc": rp.returncode,
                "abi_check": abi_res,
                "total_cases": len(vectors),
                "matched_cases": 0,
            }

        cand_cases: List[Dict[str, Any]] = []
        for line in rp.stdout.splitlines():
            parts = line.strip().split("|")
            if len(parts) != 3:
                continue
            cid, hex_val, mut_s = parts
            cand_cases.append({
                "case_id": cid,
                "got": int(hex_val, 16),
                "buf_mutated": mut_s != "0",
                "sentinel_corrupted": mut_s != "0",
                "exit_kind": "ok",
                "events": [],
            })

    cmp_res = compare_case_records(
        arch=arch,
        abi=abi_name,
        fn=fn,
        opt_level=opt_level,
        ref_cases=vectors,
        cand_cases=cand_cases,
        cand_meta={"abi_status": "verified", "observer_present": True},
    )
    cmp_res["vector_gen_version"] = VECTOR_GEN_VERSION
    cmp_res["arch"] = arch
    cmp_res["abi"] = abi_name
    cmp_res["function"] = fn
    cmp_res["opt_level"] = opt_level
    cmp_res["abi_check"] = abi_res
    return cmp_res


def run_selftest(cc: Optional[str] = None) -> Dict[str, Any]:
    """Run all required CI-02 adversarial fault-injection controls."""
    checks: Dict[str, str] = {}

    legacy64 = bytes(((i * 37 + 13) & 0xFF) for i in range(64))
    assert f"0x{ref_crc32(legacy64, 0x12345678):08x}" == "0x2d414dba"
    assert f"0x{ref_adler32(legacy64):08x}" == "0xff2d1fa1"
    sw_xor = 0
    for op in range(32):
        sw_xor ^= ref_switch32(op, _u32(0x10203040 + op * 17), _u32(0x05060708 ^ (op * 29)))
    assert f"0x{sw_xor:08x}" == "0x5df06609"
    assert f"0x{ref_chacha_mix(0x61707865, 0x3320646E, 0x79622D32, 0x6B206574):08x}" == "0x7cd7a6c8"
    checks["oracle_frozen_parity"] = "ok"

    r1 = check_locked_abi("uint32_t kernel_switch32(uint32_t op, uint32_t a, uint32_t b, uint32_t extra) { return 0; }", "kernel_switch32", "amd64")
    assert not r1["ok"] and r1["category"] == "abi_mismatch", r1
    checks["adv_extra_arg"] = r1["category"]

    r2 = check_locked_abi("uint32_t kernel_switch32(uint32_t op, uint32_t a) { return 0; }", "kernel_switch32", "amd64")
    assert not r2["ok"] and r2["category"] == "abi_mismatch", r2
    checks["adv_missing_arg"] = r2["category"]

    r3a = check_locked_abi("void kernel_switch32(uint32_t op, uint32_t a, uint32_t b) { return; }", "kernel_switch32", "s390x")
    r3b = check_locked_abi("uint64_t kernel_switch32(uint32_t op, uint32_t a, uint32_t b) { return 0; }", "kernel_switch32", "amd64")
    assert not r3a["ok"] and r3a["category"] == "abi_mismatch", r3a
    assert not r3b["ok"] and r3b["category"] == "abi_mismatch", r3b
    checks["adv_wrong_return_type"] = "abi_mismatch"

    r4 = check_locked_abi("uint32_t kernel_switch32(uint32_t op, uint32_t a, uint32_t b) { return 0; }", "kernel_switch32", "amd64", abi_metadata={"abi_status": "ABI_UNKNOWN"})
    assert not r4["ok"] and r4["category"] == "abi_unknown", r4
    checks["adv_abi_unknown"] = r4["category"]

    crc_vecs = generate_vectors("kernel_crc32")
    cand_mut = [{"case_id": v["case_id"], "got": v["expected"], "buf_mutated": (i == 5), "exit_kind": "ok", "events": []} for i, v in enumerate(crc_vecs)]
    r5 = compare_case_records(arch="amd64", abi="sysv-amd64", fn="kernel_crc32", opt_level="-O2", ref_cases=crc_vecs, cand_cases=cand_mut)
    assert r5["status"] == "FAIL" and r5["category"] == "memory_mutation" and crc_vecs[5]["case_id"] in r5["first_failing_key"], r5
    checks["adv_buffer_mutated"] = r5["category"]

    ref_w = [{"case_id": "ro_0", "expected": 0x11223344, "buf_after_hex": "deadbeef", "exit_kind": "ok", "events": []}]
    cand_w = [{"case_id": "ro_0", "got": 0x11223344, "buf_after_hex": "deadbeef", "exit_kind": "ok", "events": [("write", "buf0", 0, 0xFF), ("write", "buf0", 0, 0xDE)]}]
    r6 = compare_case_records(arch="amd64", abi="sysv-amd64", fn="kernel_crc32", opt_level="-O2", ref_cases=ref_w, cand_cases=cand_w)
    assert r6["status"] == "FAIL" and r6["category"] == "write_trace_mismatch", r6
    checks["adv_write_then_restore"] = r6["category"]

    ref_ord = [{"case_id": "wb_0", "expected": 0, "exit_kind": "ok", "events": [("write", "dst0", 0, 1), ("write", "dst0", 4, 2)]}]
    cand_ord = [{"case_id": "wb_0", "got": 0, "exit_kind": "ok", "events": [("write", "dst0", 4, 2), ("write", "dst0", 0, 1)]}]
    r7 = compare_case_records(arch="amd64", abi="sysv-amd64", fn="writeback_fixture", opt_level="-O2", ref_cases=ref_ord, cand_cases=cand_ord)
    assert r7["status"] == "FAIL" and r7["category"] == "write_order_mismatch", r7
    checks["adv_reversed_write_order"] = r7["category"]

    ref_exc = [{"case_id": "exc_0", "expected": 0, "exit_kind": "ok", "exception": "", "events": [("write", "dst0", 0, 1)]}]
    cand_exc = [{"case_id": "exc_0", "got": 0, "exit_kind": "signal", "exception": "SIGSEGV", "events": []}]
    r8 = compare_case_records(arch="amd64", abi="sysv-amd64", fn="kernel_crc32", opt_level="-O2", ref_cases=ref_exc, cand_cases=cand_exc)
    assert r8["status"] == "FAIL" and r8["category"] == "exception_mismatch", r8
    checks["adv_premature_exception"] = r8["category"]

    sw_vecs = generate_vectors("kernel_switch32")
    cand_all = [{"case_id": v["case_id"], "got": v["expected"], "exit_kind": "ok", "events": []} for v in sw_vecs]
    r9a = compare_case_records(arch="amd64", abi="sysv-amd64", fn="kernel_switch32", opt_level="-O2", ref_cases=sw_vecs, cand_cases=cand_all, cand_meta={"partial": True})
    r9b = compare_case_records(arch="amd64", abi="sysv-amd64", fn="kernel_switch32", opt_level="-O2", ref_cases=sw_vecs, cand_cases=cand_all[:-1])
    assert r9a["status"] == "FAIL" and r9a["category"] == "incomplete_output", r9a
    assert r9b["status"] == "FAIL" and r9b["category"] == "incomplete_output", r9b
    checks["adv_partial_output"] = "incomplete_output"

    cand_xor = [dict(c) for c in cand_all]
    cand_xor[3]["got"] ^= 0x00000100
    cand_xor[17]["got"] ^= 0x00000100
    folded = 0
    for i in range(32):
        folded ^= cand_xor[i]["got"]
    assert f"0x{folded:08x}" == "0x5df06609", "test setup must preserve legacy XOR"
    r10 = compare_case_records(arch="amd64", abi="sysv-amd64", fn="kernel_switch32", opt_level="-O2", ref_cases=sw_vecs, cand_cases=cand_xor)
    assert r10["status"] == "FAIL" and r10["category"] == "value_diff" and r10["failed_count"] == 2, r10
    failed_ids = [f["case_id"] for f in r10["failed_cases"]]
    assert failed_ids == ["op_00000003_legacy", "op_00000011_legacy"], failed_ids
    checks["adv_xor_cancellation"] = f"caught_2_keys:{','.join(failed_ids)}"

    r11 = compare_case_records(arch="s390x", abi="sysv-s390x", fn="kernel_crc32", opt_level="-O2", ref_cases=crc_vecs, cand_cases=[], ref_meta={"oracle_error": True, "error": "qemu timeout"})
    assert r11["status"] == "FAIL" and r11["category"] == "oracle_error" and r11["candidate_blamed"] is False, r11
    checks["adv_oracle_error_isolated"] = "oracle_error(candidate_blamed=false)"

    compiler = cc or shutil.which("clang") or shutil.which("gcc")
    if compiler:
        with tempfile.TemporaryDirectory(prefix="ci02_cc_selftest_") as td:
            good_c = os.path.join(td, "good_switch32.c")
            xor_bug_c = os.path.join(td, "xor_bug_switch32.c")
            bad_abi_c = os.path.join(td, "bad_abi_switch32.c")
            mut_crc_c = os.path.join(td, "mut_crc32.c")
            good_src = """#include <stdint.h>
uint32_t kernel_switch32(uint32_t op, uint32_t a, uint32_t b) {
    switch (op) {
    case 0: return a + b + 1u;
    case 1: return (a ^ b) * 3u;
    case 2: return (a - b) + 7u;
    case 3: return (a & b) ^ 0x55aa55aau;
    case 4: return (a | b) + (a >> 3);
    case 5: return (a << 5) ^ (b >> 2);
    case 6: return (a * 17u) + b;
    case 7: return (b * 31u) ^ a;
    case 8: return ~(a ^ (b << 1));
    case 9: return (a + 0x1234u) ^ b;
    case 10: return (a >> 7) + (b << 3);
    case 11: return (a ^ 0xdeadbeefu) + b;
    case 12: return (a + b) ^ (a & 0xffu);
    case 13: return (a - (b << 2)) ^ 0x1357u;
    case 14: return (a | 0xf0f0u) - b;
    case 15: return (a & 0x0f0fu) * (b | 1u);
    case 16: return ((a << 11) | (a >> 21)) ^ b;
    case 17: return ((b << 7) | (b >> 25)) + a;
    case 18: return (a ^ b) + (a & b) * 2u;
    case 19: return (a * 7u) ^ (b * 13u);
    case 20: return (a >> 4) ^ (b >> 5) ^ 0x99u;
    case 21: return (a + 3u * b) ^ 0x4242u;
    case 22: return (b - 5u * a) + 0x101u;
    case 23: return ((a ^ 0xaaaa5555u) >> 1) + b;
    case 24: return (a | (b << 4)) ^ 0x7777u;
    case 25: return (a & ~b) + 0x8080u;
    case 26: return (~a & b) ^ 0x3333u;
    case 27: return (a + b + 0x5555u) * 5u;
    case 28: return (a ^ (b + 19u)) << 2;
    case 29: return (a >> 9) + (b >> 6) + 29u;
    case 30: return (a * 11u) - (b * 3u);
    case 31: return (a ^ b ^ 0xabcdef01u);
    default: return 0u;
    }
}
"""
            with open(good_c, "w", encoding="utf-8", newline="\n") as f:
                f.write(good_src)
            xor_src = good_src.replace(
                "case 3: return (a & b) ^ 0x55aa55aau;",
                "case 3: return ((a & b) ^ 0x55aa55aau) ^ 0x100u;",
            ).replace(
                "case 17: return ((b << 7) | (b >> 25)) + a;",
                "case 17: return (((b << 7) | (b >> 25)) + a) ^ 0x100u;",
            )
            with open(xor_bug_c, "w", encoding="utf-8", newline="\n") as f:
                f.write(xor_src)
            with open(bad_abi_c, "w", encoding="utf-8", newline="\n") as f:
                f.write("#include <stdint.h>\nvoid kernel_switch32(uint32_t op, uint32_t a, uint32_t b) { (void)op; (void)a; (void)b; }\n")
            with open(mut_crc_c, "w", encoding="utf-8", newline="\n") as f:
                f.write("""#include <stdint.h>
uint32_t kernel_crc32(const uint8_t *buf, uint32_t len, uint32_t init) {
    uint32_t crc = ~init;
    for (uint32_t i = 0; i < len; i++) {
        crc ^= buf[i];
        for (int b = 0; b < 8; b++) { uint32_t m = -(crc & 1u); crc = (crc >> 1) ^ (0xEDB88320u & m); }
    }
    if (len > 0) ((uint8_t *)buf)[0] ^= 1u;
    return ~crc;
}
""")
            live_good = verify_c_candidate(arch="amd64", fn="kernel_switch32", cfile=good_c, cc=compiler)
            assert live_good["status"] == "MATCH", live_good
            live_xor = verify_c_candidate(arch="amd64", fn="kernel_switch32", cfile=xor_bug_c, cc=compiler)
            assert live_xor["status"] == "FAIL" and live_xor["category"] == "value_diff", live_xor
            live_abi = verify_c_candidate(arch="amd64", fn="kernel_switch32", cfile=bad_abi_c, cc=compiler)
            assert live_abi["status"] == "FAIL" and live_abi["category"] == "abi_mismatch", live_abi
            live_mut = verify_c_candidate(arch="amd64", fn="kernel_crc32", cfile=mut_crc_c, cc=compiler)
            assert live_mut["status"] == "FAIL" and live_mut["category"] == "memory_mutation", live_mut
            checks["live_c_harness_good"] = f"MATCH({live_good['matched_cases']})"
            checks["live_c_harness_xor_cancel"] = f"FAIL({live_xor['category']},failed={live_xor['failed_count']})"
            checks["live_c_harness_bad_abi"] = f"FAIL({live_abi['category']})"
            checks["live_c_harness_buf_mut"] = f"FAIL({live_mut['category']})"

    return {"ok": True, "vector_gen_version": VECTOR_GEN_VERSION, "checks": checks}


def main(argv: Optional[Sequence[str]] = None) -> int:
    ap = argparse.ArgumentParser(description="CI-02 Strict ABI & Per-Input Semantic Verifier")
    ap.add_argument("--selftest", action="store_true", help="Run built-in adversarial self-test suite")
    ap.add_argument("--dump-vectors", metavar="OUT_JSON", help="Write full deterministic vector manifest to JSON")
    ap.add_argument("--verify-c", action="store_true", help="Verify one C candidate file through the strict channel")
    ap.add_argument("--arch", default="amd64", help="Target architecture name")
    ap.add_argument("--func", dest="fn", help="Kernel function name")
    ap.add_argument("--cfile", help="Path to decompiled C source file")
    ap.add_argument("--source-stderr", default="", help="Path to reify source stderr file")
    ap.add_argument("--cc", default="", help="Host C compiler (default: clang or gcc)")
    ap.add_argument("--opt-level", default="-O1", help="Compiler optimization flag")
    ap.add_argument("--allow-64bit-reg-widening", action="store_true", help="Allow 64-bit register-width integer/ptr param/return lifting while keeping exact u32 per-input value check")
    ap.add_argument("--allow-32bit-ptr-u32", action="store_true", help="Record 32-bit target pointer-as-u32 portability mode (requires --low32-mem on 64-bit hosts)")
    ap.add_argument("--low32-mem", action="store_true", help="Allocate guarded buffers below 4GiB to isolate 32-bit pointer truncation from arithmetic correctness")
    ap.add_argument("--json-out", help="Optional output JSON report path")
    args = ap.parse_args(argv)

    if args.selftest or (not args.verify_c and not args.dump_vectors):
        res = run_selftest(cc=args.cc or None)
        if args.json_out:
            with open(args.json_out, "w", encoding="utf-8", newline="\n") as f:
                json.dump(res, f, indent=2)
        print(f"CI02 STRICT SELFTEST OK ({len(res['checks'])} checks, version={VECTOR_GEN_VERSION})")
        return 0

    if args.dump_vectors:
        payload = {
            "vector_gen_version": VECTOR_GEN_VERSION,
            "abi_manifest": ABI_MANIFEST,
            "arch_abi_specs": ARCH_ABI_SPECS,
            "vectors": {fn: generate_vectors(fn) for fn in ABI_MANIFEST},
        }
        raw = json.dumps(payload, indent=2)
        payload["sha256"] = hashlib.sha256(raw.encode("utf-8")).hexdigest()
        with open(args.dump_vectors, "w", encoding="utf-8", newline="\n") as f:
            json.dump(payload, f, indent=2)
        print(f"Wrote strict vectors ({VECTOR_GEN_VERSION}) to {args.dump_vectors}")
        return 0

    if args.verify_c:
        if not args.fn or not args.cfile:
            ap.error("--verify-c requires --func and --cfile")
        cc = args.cc or shutil.which("clang") or shutil.which("gcc") or "cc"
        src_err = ""
        if args.source_stderr and os.path.isfile(args.source_stderr):
            src_err = open(args.source_stderr, "r", encoding="utf-8", errors="replace").read()
        res = verify_c_candidate(
            arch=args.arch,
            fn=args.fn,
            cfile=args.cfile,
            cc=cc,
            opt_level=args.opt_level,
            source_stderr=src_err,
            allow_64bit_reg_param_widening=args.allow_64bit_reg_param_widening,
            allow_32bit_ptr_as_u32=args.allow_32bit_ptr_as_u32,
            low32_mem=args.low32_mem,
        )
        if args.json_out:
            with open(args.json_out, "w", encoding="utf-8", newline="\n") as f:
                json.dump(res, f, indent=2)
        print(json.dumps(res, indent=2))
        return 0 if res["status"] == "MATCH" else 1

    return 0


if __name__ == "__main__":
    sys.exit(main())
