#!/usr/bin/env bash
# Cross-architecture differential decompilation harness using qemu-user.
#
# Usage:
#   bash scripts/cross-arch-diff.sh [path/to/reify] [arch1 arch2 ...]
#
# Environment variables:
#   HOST_CC              Host C compiler for compiling decompiled C99 (default: gcc)
#   PYTHON_BIN           Python 3 interpreter (default: python3)
#   STRICT_DIFF          Fail on any non-match kernel outcome (default: 1).
#                        Silent NOTE->PASS fallback is removed.
#   STRICT_PER_INPUT     Set to 1 to also run the independent CI-02 strict ABI
#                        and per-input semantic channel (scripts/cross_arch_strict.py)
#                        saving per-kernel strict reports without altering legacy baselines.
#   COLLECT_ONLY         Set to 1 ONLY in dedicated CI collection jobs that feed
#                        structured result.json into scripts/cross_arch_gate.py.
#                        Never prints [PASS] when any kernel fails; still fails
#                        immediately on missing tools, ELF/detect mismatch,
#                        symbol ambiguity, oracle error, or invalid jump-table fixtures.
#   ALLOW_MISSING_TOOLS  Set to 1 only for local partial-toolchain runs (default: 0).
#   ARTIFACT_DIR         Directory to persist raw inputs, ELFs, oracle outputs,
#                        reify JSONs, logs, and per-arch result.json.
#   RUN_ID               CI run identifier (default: $GITHUB_RUN_ID or "local").
#   JOB_ID               Optional numeric CI job identifier.
#   JOB_NAME             Optional CI job display name.
#   JOB_URL              Optional CI job evidence URL.
#   TIMEOUT_BUILD        Seconds for target cross-compilation (default: 60).
#   TIMEOUT_ORACLE       Seconds for native/QEMU oracle execution (default: 20).
#   TIMEOUT_REIFY        Seconds for each reify subcommand (default: 60).
#   TIMEOUT_HOST_CC      Seconds for host C compilation (default: 30).
#   TIMEOUT_HOST_RUN     Seconds for compiled decompiled-C harness (default: 5).
#
# Supported arches:
#   amd64 386 arm64 arm riscv64 mips64el ppc64le s390x
set -euo pipefail

REIFY_BIN="${1:-./bin/reify}"
if [ ! -x "$REIFY_BIN" ]; then
  echo "error: reify binary not executable: $REIFY_BIN" >&2
  exit 2
fi
shift || true

if [ "$#" -gt 0 ]; then
  ARCHES=("$@")
else
  ARCHES=(amd64 386 arm64 arm riscv64 mips64el ppc64le s390x)
fi

HOST_CC="${HOST_CC:-gcc}"
PYTHON_BIN="${PYTHON_BIN:-python3}"
if ! command -v "$PYTHON_BIN" >/dev/null 2>&1; then
  echo "error: required Python 3 interpreter not found: $PYTHON_BIN" >&2
  exit 2
fi

STRICT_DIFF="${STRICT_DIFF:-1}"
STRICT_PER_INPUT="${STRICT_PER_INPUT:-0}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
COLLECT_ONLY="${COLLECT_ONLY:-0}"
ALLOW_MISSING_TOOLS="${ALLOW_MISSING_TOOLS:-0}"
ARTIFACT_DIR="${ARTIFACT_DIR:-}"
RUN_ID="${RUN_ID:-${GITHUB_RUN_ID:-local}}"
JOB_ID="${JOB_ID:-}"
JOB_NAME="${JOB_NAME:-}"
JOB_URL="${JOB_URL:-}"

TIMEOUT_BUILD="${TIMEOUT_BUILD:-60}"
TIMEOUT_ORACLE="${TIMEOUT_ORACLE:-20}"
TIMEOUT_REIFY="${TIMEOUT_REIFY:-60}"
TIMEOUT_HOST_CC="${TIMEOUT_HOST_CC:-30}"
TIMEOUT_HOST_RUN="${TIMEOUT_HOST_RUN:-5}"

WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/reify-xarch-diff.XXXXXX")"
trap 'rm -rf "$WORKDIR"' EXIT

if [ -n "$ARTIFACT_DIR" ]; then
  mkdir -p "$ARTIFACT_DIR"
  OUT_ROOT="$ARTIFACT_DIR"
else
  OUT_ROOT="$WORKDIR/artifacts"
  mkdir -p "$OUT_ROOT"
fi

# Helper: execute a command with bounded wall-clock timeout and full process-group
# termination (SIGTERM -> SIGKILL) so child emulators/compilers cannot leak.
cat > "$WORKDIR/run_bounded.py" <<'PY'
import json
import os
import signal
import subprocess
import sys
import time


def signal_name(sig: int) -> str:
    try:
        return signal.Signals(sig).name
    except ValueError:
        return f"SIG{sig}"


def terminate_group(proc: subprocess.Popen) -> None:
    if os.name == "posix":
        try:
            pgid = os.getpgid(proc.pid)
        except OSError:
            pgid = None
        if pgid is not None:
            for sig in (signal.SIGTERM, signal.SIGKILL):
                try:
                    os.killpg(pgid, sig)
                except ProcessLookupError:
                    return
                except OSError:
                    pass
                try:
                    proc.wait(timeout=0.5)
                    return
                except subprocess.TimeoutExpired:
                    continue
    try:
        proc.terminate()
        proc.wait(timeout=0.5)
    except Exception:
        try:
            proc.kill()
            proc.wait(timeout=1.0)
        except Exception:
            pass


def main() -> int:
    if len(sys.argv) < 6:
        sys.stderr.write("usage: run_bounded.py <timeout_sec> <stdout_path> <stderr_path> <meta_json> -- <cmd...>\n")
        return 2
    timeout_s = float(sys.argv[1])
    stdout_path = sys.argv[2]
    stderr_path = sys.argv[3]
    meta_path = sys.argv[4]
    if sys.argv[5] != "--" or len(sys.argv) < 7:
        sys.stderr.write("run_bounded.py: missing '-- <cmd...>'\n")
        return 2
    cmd = sys.argv[6:]

    started = time.monotonic()
    timed_out = False
    raw_rc = 0
    sig_num = None
    sig_str = ""
    spawn_error = ""

    with open(stdout_path, "wb") as out_f, open(stderr_path, "wb") as err_f:
        popen_kwargs = dict(stdout=out_f, stderr=err_f)
        if os.name == "posix":
            popen_kwargs["start_new_session"] = True
        try:
            proc = subprocess.Popen(cmd, **popen_kwargs)
        except FileNotFoundError as exc:
            elapsed_ms = int((time.monotonic() - started) * 1000)
            spawn_error = str(exc)
            err_f.write((spawn_error + "\n").encode("utf-8", errors="replace"))
            meta = {
                "cmd": cmd,
                "raw_rc": 127,
                "signal": None,
                "signal_name": "",
                "timed_out": False,
                "tool_missing": True,
                "rc_139_recorded": False,
                "rc_139_note": "",
                "elapsed_ms": elapsed_ms,
                "spawn_error": spawn_error,
            }
            with open(meta_path, "w", encoding="utf-8") as mf:
                json.dump(meta, mf, indent=2)
            return 127

        try:
            rc = proc.wait(timeout=timeout_s)
        except subprocess.TimeoutExpired:
            timed_out = True
            terminate_group(proc)
            rc = 124

    elapsed_ms = int((time.monotonic() - started) * 1000)
    if timed_out:
        raw_rc = 124
    elif rc < 0:
        sig_num = -rc
        sig_str = signal_name(sig_num)
        raw_rc = 128 + sig_num
    elif rc > 128 and rc < 192:
        raw_rc = rc
        sig_num = rc - 128
        sig_str = signal_name(sig_num)
    else:
        raw_rc = rc

    rc_139 = (raw_rc == 139)
    meta = {
        "cmd": cmd,
        "raw_rc": raw_rc,
        "signal": sig_num,
        "signal_name": sig_str,
        "timed_out": timed_out,
        "tool_missing": False,
        "rc_139_recorded": rc_139,
        "rc_139_note": (
            "rc=139 (SIGSEGV/128+11) recorded separately; raw exit code alone does not prove root cause"
            if rc_139
            else ""
        ),
        "elapsed_ms": elapsed_ms,
        "spawn_error": spawn_error,
    }
    with open(meta_path, "w", encoding="utf-8") as mf:
        json.dump(meta, mf, indent=2)
    return raw_rc


if __name__ == "__main__":
    sys.exit(main())
PY

# Helper: inspect ELF header directly, verify detect/functions/jump-tables,
# and assemble structured per-arch JSON reports.
cat > "$WORKDIR/xarch_helper.py" <<'PY'
from __future__ import annotations
import hashlib
import json
import os
import re
import struct
import sys

ARCH_SPECS = {
    "amd64":    {"bits": 64, "byte_order": "little", "elf_class": "ELFCLASS64", "elf_data": "ELFDATA2LSB", "elf_machine": "EM_X86_64",  "detect_aliases": ["amd64", "x86_64"]},
    "arm64":    {"bits": 64, "byte_order": "little", "elf_class": "ELFCLASS64", "elf_data": "ELFDATA2LSB", "elf_machine": "EM_AARCH64", "detect_aliases": ["arm64", "aarch64"]},
    "386":      {"bits": 32, "byte_order": "little", "elf_class": "ELFCLASS32", "elf_data": "ELFDATA2LSB", "elf_machine": "EM_386",     "detect_aliases": ["386", "i386", "x86"]},
    "arm":      {"bits": 32, "byte_order": "little", "elf_class": "ELFCLASS32", "elf_data": "ELFDATA2LSB", "elf_machine": "EM_ARM",     "detect_aliases": ["arm", "arm32"]},
    "riscv64":  {"bits": 64, "byte_order": "little", "elf_class": "ELFCLASS64", "elf_data": "ELFDATA2LSB", "elf_machine": "EM_RISCV",   "detect_aliases": ["riscv64"]},
    "mips64el": {"bits": 64, "byte_order": "little", "elf_class": "ELFCLASS64", "elf_data": "ELFDATA2LSB", "elf_machine": "EM_MIPS",    "detect_aliases": ["mips64el", "mips64"]},
    "ppc64le":  {"bits": 64, "byte_order": "little", "elf_class": "ELFCLASS64", "elf_data": "ELFDATA2LSB", "elf_machine": "EM_PPC64",   "detect_aliases": ["ppc64le", "ppc64"]},
    "s390x":    {"bits": 64, "byte_order": "big",    "elf_class": "ELFCLASS64", "elf_data": "ELFDATA2MSB", "elf_machine": "EM_S390",    "detect_aliases": ["s390x"]},
}

ELF_MACHINES = {
    3: "EM_386",
    8: "EM_MIPS",
    21: "EM_PPC64",
    22: "EM_S390",
    40: "EM_ARM",
    62: "EM_X86_64",
    183: "EM_AARCH64",
    243: "EM_RISCV",
}

KERNELS = ["kernel_crc32", "kernel_adler32", "kernel_switch32", "kernel_chacha_mix"]


def sha256_file(path: str) -> str:
    if not path or not os.path.isfile(path):
        return ""
    h = hashlib.sha256()
    with open(path, "rb") as f:
        while True:
            chunk = f.read(65536)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()


def read_text_capped(path: str, limit: int = 8192) -> str:
    if not path or not os.path.isfile(path):
        return ""
    with open(path, "r", encoding="utf-8", errors="replace") as f:
        return f.read(limit)


def parse_elf_header(path: str) -> dict:
    with open(path, "rb") as f:
        hdr = f.read(64)
    if len(hdr) < 20 or hdr[:4] != b"\x7fELF":
        return {"valid": False, "error": "not an ELF file"}
    ei_class = hdr[4]
    ei_data = hdr[5]
    elf_class = {1: "ELFCLASS32", 2: "ELFCLASS64"}.get(ei_class, f"UNKNOWN({ei_class})")
    bits = {1: 32, 2: 64}.get(ei_class, 0)
    elf_data = {1: "ELFDATA2LSB", 2: "ELFDATA2MSB"}.get(ei_data, f"UNKNOWN({ei_data})")
    byte_order = {1: "little", 2: "big"}.get(ei_data, "unknown")
    endian_prefix = "<" if ei_data == 1 else ">"
    e_type, e_machine = struct.unpack(endian_prefix + "HH", hdr[16:20])
    machine_name = ELF_MACHINES.get(e_machine, f"EM_UNKNOWN({e_machine})")
    return {
        "valid": True,
        "bits": bits,
        "byte_order": byte_order,
        "elf_class": elf_class,
        "elf_data": elf_data,
        "elf_machine": machine_name,
        "e_machine_raw": e_machine,
        "e_type_raw": e_type,
    }


def verify_elf_and_detect(arch: str, elf_path: str, detect_json_path: str) -> dict:
    spec = ARCH_SPECS[arch]
    errors = []
    file_hdr = parse_elf_header(elf_path)
    if not file_hdr.get("valid"):
        errors.append(f"raw ELF parse failed: {file_hdr.get('error')}")
    else:
        for field in ("bits", "byte_order", "elf_class", "elf_data", "elf_machine"):
            if file_hdr.get(field) != spec[field]:
                errors.append(f"ELF file {field}={file_hdr.get(field)} != expected {spec[field]}")

    reify_detect = {}
    try:
        d = json.loads(read_text_capped(detect_json_path, 2_000_000))
    except Exception as exc:
        errors.append(f"detect JSON invalid: {exc}")
        d = {}

    eh = d.get("elf_header") or {}
    reify_detect = {
        "ok": bool(d.get("ok")),
        "arch": str(d.get("arch") or ""),
        "bits": d.get("bits"),
        "byte_order": str(d.get("byte_order") or ""),
        "elf_class": str(eh.get("class") or ""),
        "elf_data": str(eh.get("data") or ""),
        "elf_machine": str(eh.get("machine") or ""),
        "format": str(d.get("format") or ""),
    }
    if not reify_detect["ok"]:
        errors.append("reify detect reported ok=false")
    if reify_detect["arch"] not in spec["detect_aliases"]:
        errors.append(
            f"reify detect arch={reify_detect['arch']!r} not in canonical aliases {spec['detect_aliases']}"
        )
    if reify_detect["bits"] != spec["bits"]:
        errors.append(f"reify detect bits={reify_detect['bits']} != expected {spec['bits']}")
    if reify_detect["byte_order"] != spec["byte_order"]:
        errors.append(
            f"reify detect byte_order={reify_detect['byte_order']!r} != expected {spec['byte_order']!r}"
        )
    if reify_detect["elf_class"] != spec["elf_class"]:
        errors.append(
            f"reify detect elf_header.class={reify_detect['elf_class']!r} != expected {spec['elf_class']!r}"
        )
    if reify_detect["elf_data"] != spec["elf_data"]:
        errors.append(
            f"reify detect elf_header.data={reify_detect['elf_data']!r} != expected {spec['elf_data']!r}"
        )
    if reify_detect["elf_machine"] != spec["elf_machine"]:
        errors.append(
            f"reify detect elf_header.machine={reify_detect['elf_machine']!r} != expected {spec['elf_machine']!r}"
        )

    return {
        "path": os.path.basename(elf_path),
        "size": os.path.getsize(elf_path) if os.path.isfile(elf_path) else 0,
        "sha256": sha256_file(elf_path),
        "header_parsed_from_file": file_hdr,
        "reify_detect": reify_detect,
        "arch_verified": len(errors) == 0,
        "verification_errors": errors,
    }


def verify_symbols(functions_json_path: str, required_names: list[str]) -> dict:
    errors = []
    resolved = {}
    try:
        d = json.loads(read_text_capped(functions_json_path, 4_000_000))
    except Exception as exc:
        return {"unique_verified": False, "resolved": {}, "errors": [f"functions JSON invalid: {exc}"]}

    if not d.get("ok"):
        errors.append("reify functions reported ok=false")

    funcs = d.get("functions") or []
    by_name = {}
    for f in funcs:
        name = f.get("name")
        if name in required_names:
            by_name.setdefault(name, []).append(f)

    seen_addrs = {}
    for name in required_names:
        matches = by_name.get(name, [])
        if len(matches) != 1:
            errors.append(f"symbol {name} expected exactly 1 entry, got {len(matches)}")
            resolved[name] = {"count": len(matches), "address": 0, "size": 0, "source": ""}
            continue
        rec = matches[0]
        addr = int(rec.get("address") or 0)
        size = int(rec.get("size") or 0)
        if addr == 0:
            errors.append(f"symbol {name} resolved to zero address")
        if addr in seen_addrs:
            errors.append(f"symbol {name} shares address 0x{addr:x} with {seen_addrs[addr]}")
        else:
            seen_addrs[addr] = name
        resolved[name] = {
            "count": 1,
            "address": addr,
            "address_hex": f"0x{addr:x}",
            "size": size,
            "source": str(rec.get("source") or ""),
        }

    return {
        "unique_verified": len(errors) == 0,
        "resolved": resolved,
        "errors": errors,
    }


def is_indirect_branch_insn(arch: str, text: str) -> bool:
    t = " ".join(text.strip().lower().split())
    if not t:
        return False
    if arch in ("amd64", "386"):
        if re.match(r"^jmp\b", t):
            if re.search(r"\[|\*|^(?:jmp\s+(?:(?:qword|dword)\s+)?ptr\s+)?(?:r[a-z0-9]{1,2}|e[a-z]{2})$", t):
                return True
        return False
    if arch == "arm64":
        return bool(re.match(r"^br\s+x\d+$", t))
    if arch == "arm":
        if re.match(r"^(tbb|tbh)\b", t):
            return True
        if re.match(r"^(ldr|add)\s+pc\b", t):
            return True
        if re.match(r"^bx\s+r\d+\b", t) and not re.match(r"^bx\s+(lr|r14)\b", t):
            return True
        return False
    if arch == "riscv64":
        if re.match(r"^ret\b", t):
            return False
        if re.match(r"^jr\s+(?!ra\b|x1\b)\w+", t):
            return True
        if re.match(r"^jalr\s+(zero|x0)\s*,\s*(?!ra\b|x1\b|0\(ra\)|0\(x1\))", t):
            return True
        return False
    if arch == "mips64el":
        if re.match(r"^jr\s+(?!\$?ra\b|\$31\b)", t):
            return True
        return False
    if arch == "ppc64le":
        return bool(re.match(r"^bctr\b", t))
    if arch == "s390x":
        return bool(re.match(r"^br\s+%?r(?!14\b)\d+\b", t))
    return False


def is_conditional_branch_insn(arch: str, text: str) -> bool:
    t = " ".join(text.strip().lower().split())
    if not t:
        return False
    if arch in ("amd64", "386"):
        return bool(re.match(r"^j(a|ae|b|be|e|ne|g|ge|l|le|z|nz|nbe|nb|nae|na)\b", t))
    if arch == "arm64":
        return bool(re.match(r"^(b\.[a-z]+|cbz|cbnz|tbz|tbnz)\b", t))
    if arch == "arm":
        return bool(re.match(r"^b(hi|hs|cs|lo|ls|cc|eq|ne|gt|ge|lt|le)\b", t))
    if arch == "riscv64":
        return bool(re.match(r"^b(eq|ne|lt|ge|ltu|geu|gt|le|gtu|leu|ez|nez)\b", t))
    if arch == "mips64el":
        return bool(re.match(r"^b(eq|ne|ltz|gez|gtz|lez|eqc|nec|l|lt|ge)\w*\b", t))
    if arch == "ppc64le":
        return bool(re.match(r"^b(gt|ge|lt|le|eq|ne|ng|nl|c|dnz)\b", t))
    if arch == "s390x":
        return bool(re.match(r"^(j|jg|b|bc|brc|brcl|cij|clij|clgij|cgij)[a-z]*\b", t))
    return False


def verify_jump_tables(
    arch: str,
    disasm_json_path: str,
    fn_name: str,
    fn_addr: int,
    fn_size: int,
    expect_no_jt: bool,
    default_oracle_ok: bool,
) -> dict:
    errors = []
    try:
        d = json.loads(read_text_capped(disasm_json_path, 4_000_000))
    except Exception as exc:
        return {
            "function": fn_name,
            "has_indirect_jump_in_disasm": False,
            "jump_table_required": False,
            "jump_table_count": 0,
            "resolved_count": 0,
            "targets_unique_count": 0,
            "targets_valid": False,
            "default_branch_present": False,
            "verified": False,
            "errors": [f"disasm JSON invalid: {exc}"],
        }

    if not d.get("ok"):
        errors.append("reify disasm reported ok=false")

    insns = d.get("instructions") or []
    if not insns:
        errors.append(f"disasm produced 0 instructions for {fn_name}")

    min_addr = min((int(i.get("address") or 0) for i in insns), default=0)
    max_addr = max((int(i.get("address") or 0) for i in insns), default=0)
    low_bound = fn_addr if fn_addr > 0 else min_addr
    high_bound = (fn_addr + fn_size) if (fn_addr > 0 and fn_size > 0) else (max_addr + 16)

    indirect_sites = []
    cond_before_indirect = False
    for insn in insns:
        txt = str(insn.get("text") or "")
        addr = int(insn.get("address") or 0)
        if is_indirect_branch_insn(arch, txt):
            indirect_sites.append(addr)
        elif not indirect_sites and is_conditional_branch_insn(arch, txt):
            cond_before_indirect = True

    has_indirect = len(indirect_sites) > 0
    jts = d.get("jump_tables") or []
    resolved_count = 0
    all_targets = set()
    targets_valid = True

    for jt in jts:
        if jt.get("resolved"):
            resolved_count += 1
        tlist = jt.get("targets") or []
        if not tlist:
            targets_valid = False
            errors.append(f"jump table at site 0x{int(jt.get('site') or 0):x} has empty target set")
        for t in tlist:
            t_int = int(t)
            all_targets.add(t_int)
            if t_int < low_bound or t_int >= high_bound:
                targets_valid = False
                errors.append(
                    f"jump table target 0x{t_int:x} outside function bounds [0x{low_bound:x}, 0x{high_bound:x})"
                )

    if expect_no_jt:
        if has_indirect:
            errors.append(f"without-jumptable fixture {fn_name} unexpectedly contains indirect branch")
        if len(jts) != 0:
            errors.append(f"without-jumptable fixture {fn_name} produced false-positive jump_tables={len(jts)}")
        default_ok = default_oracle_ok and any(is_conditional_branch_insn(arch, str(i.get("text") or "")) for i in insns)
        if not default_ok:
            errors.append(f"without-jumptable fixture {fn_name} failed default-branch verification")
        return {
            "function": fn_name,
            "has_indirect_jump_in_disasm": has_indirect,
            "jump_table_required": False,
            "jump_table_count": len(jts),
            "resolved_count": resolved_count,
            "targets_unique_count": len(all_targets),
            "targets_valid": len(jts) == 0,
            "default_branch_present": default_ok,
            "oracle_matches_with_jt": default_oracle_ok,
            "verified": len(errors) == 0,
            "errors": errors,
        }

    # With-jumptable fixture
    jt_required = has_indirect
    default_branch_present = default_oracle_ok and (cond_before_indirect if has_indirect else any(
        is_conditional_branch_insn(arch, str(i.get("text") or "")) for i in insns
    ))
    if not default_branch_present:
        errors.append("default branch bounds check or oracle default verification failed")
    if jt_required:
        if len(jts) == 0:
            errors.append(
                f"real instructions contain indirect branch(es) {[hex(x) for x in indirect_sites]} but jump_tables=0"
            )
        elif resolved_count == 0:
            errors.append("jump table detected but none marked resolved")
        elif len(all_targets) == 0:
            errors.append("jump table detected with 0 unique targets")
    elif len(jts) > 0:
        # Even if compiler did not emit indirect branch, validate any reported table targets.
        if resolved_count == 0 or not targets_valid:
            errors.append("reported jump table is unresolved or has out-of-bounds targets")

    return {
        "function": fn_name,
        "has_indirect_jump_in_disasm": has_indirect,
        "indirect_sites": [f"0x{x:x}" for x in indirect_sites],
        "jump_table_required": jt_required,
        "jump_table_count": len(jts),
        "resolved_count": resolved_count,
        "targets_unique_count": len(all_targets),
        "targets_valid": targets_valid,
        "default_branch_present": default_branch_present,
        "verified": len(errors) == 0,
        "errors": errors,
    }


def main() -> int:
    cmd = sys.argv[1]
    if cmd == "verify-elf":
        arch, elf_path, detect_path, out_path = sys.argv[2:6]
        res = verify_elf_and_detect(arch, elf_path, detect_path)
        with open(out_path, "w", encoding="utf-8") as f:
            json.dump(res, f, indent=2)
        return 0 if res["arch_verified"] else 1
    if cmd == "verify-symbols":
        fn_path, out_path = sys.argv[2:4]
        req = sys.argv[4:]
        res = verify_symbols(fn_path, req)
        with open(out_path, "w", encoding="utf-8") as f:
            json.dump(res, f, indent=2)
        return 0 if res["unique_verified"] else 1
    if cmd == "verify-jt":
        arch, disasm_path, fn_name, fn_addr, fn_size, expect_no_jt, default_ok, out_path = sys.argv[2:10]
        res = verify_jump_tables(
            arch,
            disasm_path,
            fn_name,
            int(fn_addr),
            int(fn_size),
            expect_no_jt == "1",
            default_ok == "1",
        )
        with open(out_path, "w", encoding="utf-8") as f:
            json.dump(res, f, indent=2)
        return 0 if res["verified"] else 1
    if cmd == "sha256":
        print(sha256_file(sys.argv[2]))
        return 0
    sys.stderr.write(f"unknown helper command: {cmd}\n")
    return 2


if __name__ == "__main__":
    sys.exit(main())
PY

# Generate self-contained C99 benchmark kernels (CRC32, Adler32, 32-case switch,
# and ChaCha20 quarter-round mixer). The 4 oracle outputs match the frozen
# historical benchmark vectors; default-branch checks (op=32, 33, 0xffffffff)
# are emitted alongside them.
cat > "$WORKDIR/kernels.c" <<'EOF'
#include <stdint.h>
#include <stddef.h>
#ifdef BUILD_ORACLE
#include <stdio.h>
#endif

__attribute__((noinline))
uint32_t kernel_crc32(const uint8_t *buf, uint32_t len, uint32_t init) {
    uint32_t crc = ~init;
    for (uint32_t i = 0; i < len; i++) {
        crc ^= buf[i];
        for (int b = 0; b < 8; b++) {
            uint32_t mask = -(crc & 1u);
            crc = (crc >> 1) ^ (0xEDB88320u & mask);
        }
    }
    return ~crc;
}

__attribute__((noinline))
uint32_t kernel_adler32(const uint8_t *buf, uint32_t len) {
    uint32_t s1 = 1u, s2 = 0u;
    for (uint32_t i = 0; i < len; i++) {
        s1 = (s1 + buf[i]) % 65521u;
        s2 = (s2 + s1) % 65521u;
    }
    return (s2 << 16) | s1;
}

__attribute__((noinline))
uint32_t kernel_switch32(uint32_t op, uint32_t a, uint32_t b) {
    switch (op) {
    case 0:  return a + b + 1u;
    case 1:  return (a ^ b) * 3u;
    case 2:  return (a - b) + 7u;
    case 3:  return (a & b) ^ 0x55aa55aau;
    case 4:  return (a | b) + (a >> 3);
    case 5:  return (a << 5) ^ (b >> 2);
    case 6:  return (a * 17u) + b;
    case 7:  return (b * 31u) ^ a;
    case 8:  return ~(a ^ (b << 1));
    case 9:  return (a + 0x1234u) ^ b;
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

__attribute__((noinline))
uint32_t kernel_chacha_mix(uint32_t a, uint32_t b, uint32_t c, uint32_t d) {
    for (int r = 0; r < 4; r++) {
        a += b; d ^= a; d = (d << 16) | (d >> 16);
        c += d; b ^= c; b = (b << 12) | (b >> 20);
        a += b; d ^= a; d = (d << 8)  | (d >> 24);
        c += d; b ^= c; b = (b << 7)  | (b >> 25);
    }
    return a ^ b ^ c ^ d;
}

#ifdef BUILD_ORACLE
int main(void) {
    uint8_t data[64];
    for (int i = 0; i < 64; i++) data[i] = (uint8_t)((i * 37 + 13) & 0xff);
    uint32_t c = kernel_crc32(data, 64, 0x12345678u);
    uint32_t a = kernel_adler32(data, 64);
    uint32_t s = 0;
    for (uint32_t op = 0; op < 32; op++) {
        s ^= kernel_switch32(op, 0x10203040u + op * 17u, 0x05060708u ^ (op * 29u));
    }
    uint32_t d32 = kernel_switch32(32u, 0x10203040u, 0x05060708u);
    uint32_t d33 = kernel_switch32(33u, 0x10203040u, 0x05060708u);
    uint32_t dff = kernel_switch32(0xffffffffu, 0x10203040u, 0x05060708u);
    uint32_t m = kernel_chacha_mix(0x61707865u, 0x3320646eu, 0x79622d32u, 0x6b206574u);
    printf("kernel_crc32=0x%08x\nkernel_adler32=0x%08x\nkernel_switch32=0x%08x\nkernel_chacha_mix=0x%08x\n", c, a, s, m);
    printf("default_op_32=0x%08x\ndefault_op_33=0x%08x\ndefault_op_ffffffff=0x%08x\n", d32, d33, dff);
    return 0;
}
#endif
EOF

# Separate without-jumptable fixture (compiled with -fno-jump-tables) to verify
# zero false-positive jump-table detections and default-branch parity.
cat > "$WORKDIR/kernels_no_jt.c" <<'EOF'
#include <stdint.h>
#include <stdio.h>

__attribute__((noinline))
uint32_t kernel_switch32_no_jt(uint32_t op, uint32_t a, uint32_t b) {
    switch (op) {
    case 0:  return a + b + 1u;
    case 1:  return (a ^ b) * 3u;
    case 2:  return (a - b) + 7u;
    case 3:  return (a & b) ^ 0x55aa55aau;
    case 4:  return (a | b) + (a >> 3);
    case 5:  return (a << 5) ^ (b >> 2);
    case 6:  return (a * 17u) + b;
    case 7:  return (b * 31u) ^ a;
    case 8:  return ~(a ^ (b << 1));
    case 9:  return (a + 0x1234u) ^ b;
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

int main(void) {
    uint32_t s = 0;
    for (uint32_t op = 0; op < 32; op++) {
        s ^= kernel_switch32_no_jt(op, 0x10203040u + op * 17u, 0x05060708u ^ (op * 29u));
    }
    uint32_t d32 = kernel_switch32_no_jt(32u, 0x10203040u, 0x05060708u);
    uint32_t d33 = kernel_switch32_no_jt(33u, 0x10203040u, 0x05060708u);
    uint32_t dff = kernel_switch32_no_jt(0xffffffffu, 0x10203040u, 0x05060708u);
    printf("kernel_switch32_no_jt=0x%08x\ndefault_op_32=0x%08x\ndefault_op_33=0x%08x\ndefault_op_ffffffff=0x%08x\n", s, d32, d33, dff);
    return 0;
}
EOF

arch_toolchain() {
  case "$1" in
    amd64)    echo "gcc -O2 -static|" ;;
    386)      echo "gcc -m32 -O2 -static|" ;;
    arm64)    echo "aarch64-linux-gnu-gcc -O2 -static|aarch64" ;;
    arm)      echo "arm-linux-gnueabihf-gcc -O2 -static|arm" ;;
    riscv64)  echo "riscv64-linux-gnu-gcc -O2 -static|riscv64" ;;
    mips64el) echo "mips64el-linux-gnuabi64-gcc -O2 -static|mips64el" ;;
    ppc64le)  echo "powerpc64le-linux-gnu-gcc -O2 -static|ppc64le" ;;
    s390x)    echo "s390x-linux-gnu-gcc -O2 -static|s390x" ;;
    *)        echo "unsupported arch: $1" >&2; return 1 ;;
  esac
}

find_qemu() {
  local qarch="$1"
  if [ -z "$qarch" ]; then
    echo ""
    return 0
  fi
  for cand in "qemu-${qarch}" "qemu-${qarch}-static"; do
    if command -v "$cand" >/dev/null 2>&1; then
      echo "$cand"
      return 0
    fi
  done
  return 1
}

run_bounded() {
  local timeout_s="$1" stdout_path="$2" stderr_path="$3" meta_path="$4"
  shift 4
  "$PYTHON_BIN" "$WORKDIR/run_bounded.py" "$timeout_s" "$stdout_path" "$stderr_path" "$meta_path" -- "$@"
}

GIT_COMMIT="$(git rev-parse HEAD 2>/dev/null || echo unknown)"
GO_VERSION="$(go version 2>/dev/null || echo unknown)"
YAKLANG_VERSION="$(awk '/github.com\/yaklang\/yaklang / {print $2; exit}' go.mod 2>/dev/null || echo unknown)"
REIFY_SHA256="$("$PYTHON_BIN" "$WORKDIR/xarch_helper.py" sha256 "$REIFY_BIN")"
HOST_CC_VERSION="$("$HOST_CC" --version 2>/dev/null | head -n 1 || echo missing)"

# Build and run a single-TU differential harness for one decompiled kernel,
# emitting a structured JSON record with exact category, stage, raw_rc, signal,
# stderr, and legacy detail string.
run_single_kernel_diff() {
  local arch="$1" cfile="$2" fn="$3" expected="$4" arch_dir="$5" src_meta="$6" src_err="$7" out_json="$8"
  local harness_c="$WORKDIR/harness_${fn}.c"
  local harness_saved="$arch_dir/harness_${fn}.c"
  local outbin="$WORKDIR/run_${arch}_${fn}"
  local compile_out="$arch_dir/${arch}_${fn}.compile.stdout"
  local compile_err="$arch_dir/${arch}_${fn}.compile.stderr"
  local compile_meta="$WORKDIR/${arch}_${fn}.compile.meta.json"
  local run_out="$arch_dir/${arch}_${fn}.run.stdout"
  local run_err="$arch_dir/${arch}_${fn}.run.stderr"
  local run_meta="$WORKDIR/${arch}_${fn}.run.meta.json"
  local harness_err="$arch_dir/${arch}_${fn}.harness.stderr"

  local gen_rc=0
  "$PYTHON_BIN" - "$cfile" "$fn" "$harness_c" 2>"$harness_err" <<'PY' || gen_rc=$?
import re, sys

cfile, fn, out_path = sys.argv[1], sys.argv[2], sys.argv[3]
src = open(cfile, "r", encoding="utf-8", errors="replace").read()

m = re.search(rf'\b(reify_{re.escape(fn)}|{re.escape(fn)})\s*\(([^)]*)\)\s*\{{', src)
if not m:
    sys.stderr.write(f"missing definition for {fn}\n")
    sys.exit(2)
sym = m.group(1)
raw_params = m.group(2).strip()
if raw_params == "" or raw_params == "void":
    param_types = []
else:
    param_types = [p.strip() for p in raw_params.split(",") if p.strip()]

body = re.sub(r'\nint\s+main\s*\([^)]*\)\s*\{[^}]*\}\s*$', '\n', src, flags=re.S)

def cast_arg(idx, expr):
    if idx < len(param_types):
        p = param_types[idx]
        if "*" in p:
            return f"(void *)(uintptr_t)({expr})"
    return f"(uint64_t)({expr})"

def make_call(base_exprs):
    args = []
    n = max(len(param_types), len(base_exprs))
    for i in range(n):
        expr = base_exprs[i] if i < len(base_exprs) else "0"
        if i < len(param_types):
            args.append(cast_arg(i, expr))
    return f"(uint32_t){sym}({', '.join(args)})"

if fn == "kernel_crc32":
    call_code = f'uint32_t res = {make_call(["data", "64u", "0x12345678u"])};'
elif fn == "kernel_adler32":
    call_code = f'uint32_t res = {make_call(["data", "64u"])};'
elif fn == "kernel_switch32":
    inner = make_call(["op", "0x10203040u + op * 17u", "0x05060708u ^ (op * 29u)"])
    call_code = f'uint32_t res = 0; for (uint32_t op = 0; op < 32; op++) res ^= {inner};'
elif fn == "kernel_chacha_mix":
    call_code = f'uint32_t res = {make_call(["0x61707865u", "0x3320646eu", "0x79622d32u", "0x6b206574u"])};'
else:
    sys.exit(3)

harness = body + f"""
#include <stdio.h>
int main(void) {{
    uint8_t data[64];
    for (int i = 0; i < 64; i++) data[i] = (uint8_t)((i * 37 + 13) & 0xff);
    {call_code}
    printf("0x%08x\\n", res);
    return 0;
}}
"""
open(out_path, "w", encoding="utf-8").write(harness)
PY

  if [ "$gen_rc" -ne 0 ]; then
    "$PYTHON_BIN" - "$arch" "$fn" "$expected" "$gen_rc" "$harness_err" "$out_json" <<'PY'
import json, sys
arch, fn, expected, rc, err_p, out_p = sys.argv[1:7]
err = open(err_p, "r", encoding="utf-8", errors="replace").read().strip()
rec = {
    "arch": arch,
    "function": fn,
    "category": "compile_err",
    "stage": "harness_gen",
    "expected": expected,
    "got": "",
    "raw_rc": int(rc),
    "signal": None,
    "signal_name": "",
    "rc_139_recorded": False,
    "rc_139_note": "",
    "timed_out": False,
    "partial": False,
    "stderr": err,
    "detail": f"COMPILE_ERR:{err}",
    "legacy_status": "COMPILE_ERR",
    "elapsed_ms": 0,
}
open(out_p, "w", encoding="utf-8").write(json.dumps(rec, indent=2))
PY
    return 1
  fi
  cp "$harness_c" "$harness_saved"

  local cc_rc=0
  run_bounded "$TIMEOUT_HOST_CC" "$compile_out" "$compile_err" "$compile_meta" \
    "$HOST_CC" -O1 -Wno-int-conversion -Wno-incompatible-pointer-types -Wno-pointer-to-int-cast -Wno-int-to-pointer-cast -Wno-unused-variable -Wno-unused-function "$harness_c" -o "$outbin" || cc_rc=$?

  if [ "$cc_rc" -ne 0 ]; then
    "$PYTHON_BIN" - "$arch" "$fn" "$expected" "$compile_meta" "$compile_err" "$out_json" <<'PY'
import json, sys
arch, fn, expected, meta_p, err_p, out_p = sys.argv[1:7]
meta = json.load(open(meta_p, "r", encoding="utf-8"))
err_full = open(err_p, "r", encoding="utf-8", errors="replace").read()
head2 = " ".join(err_full.splitlines()[:2])
if meta.get("tool_missing"):
    cat, detail, legacy = "tool_missing", f"TOOL_MISSING:{err_full.strip()}", "TOOL_MISSING"
elif meta.get("timed_out"):
    cat, detail, legacy = "timeout", f"COMPILE_TIMEOUT(>{meta.get('elapsed_ms')}ms)", "COMPILE_TIMEOUT"
else:
    cat, detail, legacy = "compile_err", f"COMPILE_ERR:{head2} " if err_full else "COMPILE_ERR:", "COMPILE_ERR"
rec = {
    "arch": arch,
    "function": fn,
    "category": cat,
    "stage": "host_compile",
    "expected": expected,
    "got": "",
    "raw_rc": meta.get("raw_rc"),
    "signal": meta.get("signal"),
    "signal_name": meta.get("signal_name") or "",
    "rc_139_recorded": bool(meta.get("rc_139_recorded")),
    "rc_139_note": meta.get("rc_139_note") or "",
    "timed_out": bool(meta.get("timed_out")),
    "partial": False,
    "stderr": err_full[:4096],
    "detail": detail,
    "legacy_status": legacy,
    "elapsed_ms": int(meta.get("elapsed_ms") or 0),
}
open(out_p, "w", encoding="utf-8").write(json.dumps(rec, indent=2))
PY
    return 1
  fi

  local run_rc=0
  run_bounded "$TIMEOUT_HOST_RUN" "$run_out" "$run_err" "$run_meta" "$outbin" || run_rc=$?

  "$PYTHON_BIN" - "$arch" "$fn" "$expected" "$run_meta" "$run_out" "$run_err" "$src_err" "$out_json" <<'PY'
import json, sys
arch, fn, expected, meta_p, out_f, err_f, src_err_f, out_p = sys.argv[1:9]
meta = json.load(open(meta_p, "r", encoding="utf-8"))
got = open(out_f, "r", encoding="utf-8", errors="replace").read().strip()
err_full = open(err_f, "r", encoding="utf-8", errors="replace").read()
src_err_full = open(src_err_f, "r", encoding="utf-8", errors="replace").read() if src_err_f else ""
first_err = err_full.splitlines()[0] if err_full.splitlines() else ""
partial = ("partial" in src_err_full.lower())
raw_rc = int(meta.get("raw_rc") or 0)
sig = meta.get("signal")
timed_out = bool(meta.get("timed_out"))

if timed_out or raw_rc == 124:
    cat = "timeout"
    stage = "host_run"
    legacy = f"RUN_TIMEOUT(>{meta.get('elapsed_ms')}ms)"
    detail = legacy
    ret = 1
elif sig is not None or raw_rc > 128:
    cat = "signal"
    stage = "host_run"
    legacy = f"RUN_ERR(rc={raw_rc})"
    msg = first_err or (f"terminated by signal {meta.get('signal_name') or sig}")
    detail = f"{legacy}:{msg}"
    ret = 1
elif raw_rc != 0:
    cat = "non_zero"
    stage = "host_run"
    legacy = f"RUN_ERR(rc={raw_rc})"
    detail = f"{legacy}:{first_err}"
    ret = 1
elif not got:
    cat = "empty_output"
    stage = "host_run"
    legacy = "EMPTY_OUTPUT"
    detail = "EMPTY_OUTPUT:harness exited 0 with empty stdout"
    ret = 1
elif got == expected:
    cat = "match"
    stage = "diff_compare"
    legacy = "MATCH"
    detail = f"MATCH:{got}"
    ret = 0
else:
    cat = "diff"
    stage = "diff_compare"
    legacy = "DIFF"
    detail = f"DIFF:oracle={expected} got={got}"
    ret = 2

rec = {
    "arch": arch,
    "function": fn,
    "category": cat,
    "stage": stage,
    "expected": expected,
    "got": got,
    "raw_rc": raw_rc,
    "signal": sig,
    "signal_name": meta.get("signal_name") or "",
    "rc_139_recorded": bool(meta.get("rc_139_recorded")),
    "rc_139_note": meta.get("rc_139_note") or "",
    "timed_out": timed_out,
    "partial": partial,
    "stderr": err_full[:4096],
    "detail": detail,
    "legacy_status": legacy,
    "elapsed_ms": int(meta.get("elapsed_ms") or 0),
}
open(out_p, "w", encoding="utf-8").write(json.dumps(rec, indent=2))
sys.exit(ret)
PY
}

emit_early_failure_result() {
  local arch="$1" arch_dir="$2" category="$3" stage="$4" message="$5" cc_cmd="$6" qemu_bin="$7" raw_rc="$8"
  "$PYTHON_BIN" - "$arch" "$arch_dir" "$category" "$stage" "$message" "$cc_cmd" "$qemu_bin" "$raw_rc" \
    "$RUN_ID" "$JOB_ID" "$JOB_NAME" "$JOB_URL" "$GIT_COMMIT" "$GO_VERSION" "$YAKLANG_VERSION" "$REIFY_BIN" "$REIFY_SHA256" "$HOST_CC" "$HOST_CC_VERSION" <<'PY'
import json, os, sys
(
    arch, arch_dir, category, stage, message, cc_cmd, qemu_bin, raw_rc,
    run_id, job_id, job_name, job_url, git_commit, go_ver, yak_ver, reify_bin, reify_sha, host_cc, host_cc_ver
) = sys.argv[1:20]
expected_map = {
    "kernel_crc32": "0x2d414dba",
    "kernel_adler32": "0xff2d1fa1",
    "kernel_switch32": "0x5df06609",
    "kernel_chacha_mix": "0x7cd7a6c8",
}
legacy = category.upper()
kernels = []
for fn, exp in expected_map.items():
    kernels.append({
        "arch": arch,
        "function": fn,
        "category": category,
        "stage": stage,
        "expected": exp,
        "got": "",
        "raw_rc": int(raw_rc),
        "signal": None,
        "signal_name": "",
        "rc_139_recorded": int(raw_rc) == 139,
        "rc_139_note": "rc=139 recorded separately; raw exit code alone does not prove root cause" if int(raw_rc) == 139 else "",
        "timed_out": category == "timeout",
        "partial": False,
        "stderr": message,
        "detail": f"{legacy}:{message}",
        "legacy_status": legacy,
        "elapsed_ms": 0,
    })
result = {
    "schema_version": 1,
    "run_id": run_id,
    "job_id": job_id,
    "job_name": job_name,
    "job_url": job_url,
    "job_conclusion": "failure",
    "arch": arch,
    "git_commit": git_commit,
    "go_version": go_ver,
    "yaklang_version": yak_ver,
    "reify_bin": {"path": reify_bin, "sha256": reify_sha},
    "toolchain": {
        "target_cc": cc_cmd,
        "target_cc_version": "",
        "target_cflags": "-O2 -static",
        "qemu_bin": qemu_bin,
        "qemu_version": "",
        "host_cc": host_cc,
        "host_cc_version": host_cc_ver,
    },
    "elf": {"arch_verified": False, "verification_errors": [message]},
    "symbols": {"unique_verified": False, "resolved": {}, "errors": [message]},
    "jump_tables": {
        "with_jumptable_fixture": {"verified": False, "errors": [message]},
        "without_jumptable_fixture": {"verified": False, "errors": [message]},
    },
    "oracle": {"status": category, "raw_rc": int(raw_rc), "stderr": message, "values": {}},
    "kernels": kernels,
    "summary": {
        "total": 4,
        "match": 0,
        "by_category": {category: 4},
        "structural_ok": False,
        "all_match": False,
        "status": "FAIL",
    },
}
os.makedirs(arch_dir, exist_ok=True)
with open(os.path.join(arch_dir, "result.json"), "w", encoding="utf-8") as f:
    json.dump(result, f, indent=2)
PY
}

tested=0
matched_arches=0
collected_arches=0
failed=0

for arch in "${ARCHES[@]}"; do
  spec="$(arch_toolchain "$arch")"
  cc_cmd="${spec%%|*}"
  qemu_arch="${spec##*|}"
  cc_bin="${cc_cmd%% *}"
  arch_dir="$OUT_ROOT/$arch"
  mkdir -p "$arch_dir"
  cp "$WORKDIR/kernels.c" "$arch_dir/kernels.c"
  cp "$WORKDIR/kernels_no_jt.c" "$arch_dir/kernels_no_jt.c"

  if ! command -v "$HOST_CC" >/dev/null 2>&1; then
    msg="host compiler '$HOST_CC' not installed"
    echo "[TOOL_MISSING] $arch: $msg"
    emit_early_failure_result "$arch" "$arch_dir" "tool_missing" "toolchain" "$msg" "$cc_cmd" "" 127
    if [ "$ALLOW_MISSING_TOOLS" != "1" ]; then
      failed=$((failed + 1))
    fi
    continue
  fi

  if ! command -v "$cc_bin" >/dev/null 2>&1; then
    msg="cross-compiler '$cc_bin' not installed"
    echo "[TOOL_MISSING] $arch: $msg"
    emit_early_failure_result "$arch" "$arch_dir" "tool_missing" "toolchain" "$msg" "$cc_cmd" "" 127
    if [ "$ALLOW_MISSING_TOOLS" != "1" ]; then
      failed=$((failed + 1))
    fi
    continue
  fi

  qemu_bin=""
  if [ -n "$qemu_arch" ]; then
    if ! qemu_bin="$(find_qemu "$qemu_arch")"; then
      msg="emulator 'qemu-${qemu_arch}' not installed"
      echo "[TOOL_MISSING] $arch: $msg"
      emit_early_failure_result "$arch" "$arch_dir" "tool_missing" "toolchain" "$msg" "$cc_cmd" "qemu-${qemu_arch}" 127
      if [ "$ALLOW_MISSING_TOOLS" != "1" ]; then
        failed=$((failed + 1))
      fi
      continue
    fi
  fi

  tested=$((tested + 1))
  cc_version="$("$cc_bin" --version 2>/dev/null | head -n 1 || echo unknown)"
  qemu_version=""
  if [ -n "$qemu_bin" ]; then
    qemu_version="$("$qemu_bin" --version 2>/dev/null | head -n 1 || echo unknown)"
  fi

  elf="$arch_dir/kernels_${arch}.elf"
  elf_no_jt="$arch_dir/kernels_no_jt_${arch}.elf"

  # 1. Build target ELF fixtures with bounded timeout & process-group cleanup.
  # shellcheck disable=SC2206
  cc_argv=($cc_cmd)
  build_rc=0
  run_bounded "$TIMEOUT_BUILD" "$arch_dir/build_target.stdout" "$arch_dir/build_target.stderr" "$WORKDIR/build_${arch}.meta.json" \
    "${cc_argv[@]}" -DBUILD_ORACLE "$arch_dir/kernels.c" -o "$elf" || build_rc=$?
  if [ "$build_rc" -ne 0 ]; then
    msg="target build failed rc=$build_rc: $(head -n 2 "$arch_dir/build_target.stderr" | tr '\n' ' ')"
    echo "[FAIL] $arch: $msg"
    cat_kind="compile_err"
    [ "$build_rc" -eq 124 ] && cat_kind="timeout"
    emit_early_failure_result "$arch" "$arch_dir" "$cat_kind" "target_build" "$msg" "$cc_cmd" "$qemu_bin" "$build_rc"
    failed=$((failed + 1))
    continue
  fi

  build_nojt_rc=0
  run_bounded "$TIMEOUT_BUILD" "$arch_dir/build_nojt.stdout" "$arch_dir/build_nojt.stderr" "$WORKDIR/build_nojt_${arch}.meta.json" \
    "${cc_argv[@]}" -fno-jump-tables "$arch_dir/kernels_no_jt.c" -o "$elf_no_jt" || build_nojt_rc=$?
  if [ "$build_nojt_rc" -ne 0 ]; then
    msg="no-jumptable fixture build failed rc=$build_nojt_rc: $(head -n 2 "$arch_dir/build_nojt.stderr" | tr '\n' ' ')"
    echo "[FAIL] $arch: $msg"
    cat_kind="compile_err"
    [ "$build_nojt_rc" -eq 124 ] && cat_kind="timeout"
    emit_early_failure_result "$arch" "$arch_dir" "$cat_kind" "target_build" "$msg" "$cc_cmd" "$qemu_bin" "$build_nojt_rc"
    failed=$((failed + 1))
    continue
  fi

  # 2. Execute target oracle (native or qemu-user) with bounded timeout & PG cleanup.
  oracle_rc=0
  if [ -n "$qemu_bin" ]; then
    run_bounded "$TIMEOUT_ORACLE" "$arch_dir/oracle.txt" "$arch_dir/oracle.stderr" "$WORKDIR/oracle_${arch}.meta.json" "$qemu_bin" "$elf" || oracle_rc=$?
  else
    run_bounded "$TIMEOUT_ORACLE" "$arch_dir/oracle.txt" "$arch_dir/oracle.stderr" "$WORKDIR/oracle_${arch}.meta.json" "$elf" || oracle_rc=$?
  fi
  if [ "$oracle_rc" -ne 0 ] || [ ! -s "$arch_dir/oracle.txt" ]; then
    cat_kind="non_zero"
    [ "$oracle_rc" -eq 124 ] && cat_kind="timeout"
    [ "$oracle_rc" -gt 128 ] && cat_kind="signal"
    [ "$oracle_rc" -eq 0 ] && cat_kind="empty_output"
    msg="oracle execution failed ($cat_kind rc=$oracle_rc): $(head -n 2 "$arch_dir/oracle.stderr" | tr '\n' ' ')"
    echo "[FAIL] $arch: $msg"
    emit_early_failure_result "$arch" "$arch_dir" "$cat_kind" "oracle_run" "$msg" "$cc_cmd" "$qemu_bin" "$oracle_rc"
    failed=$((failed + 1))
    continue
  fi

  oracle_nojt_rc=0
  if [ -n "$qemu_bin" ]; then
    run_bounded "$TIMEOUT_ORACLE" "$arch_dir/oracle_no_jt.txt" "$arch_dir/oracle_no_jt.stderr" "$WORKDIR/oracle_nojt_${arch}.meta.json" "$qemu_bin" "$elf_no_jt" || oracle_nojt_rc=$?
  else
    run_bounded "$TIMEOUT_ORACLE" "$arch_dir/oracle_no_jt.txt" "$arch_dir/oracle_no_jt.stderr" "$WORKDIR/oracle_nojt_${arch}.meta.json" "$elf_no_jt" || oracle_nojt_rc=$?
  fi

  oracle_out="$(cat "$arch_dir/oracle.txt")"
  oracle_nojt_out="$(cat "$arch_dir/oracle_no_jt.txt" 2>/dev/null || true)"
  sw_oracle="$(echo "$oracle_out" | awk -F= '$1=="kernel_switch32" {print $2}')"
  sw_nojt_oracle="$(echo "$oracle_nojt_out" | awk -F= '$1=="kernel_switch32_no_jt" {print $2}')"
  def32="$(echo "$oracle_out" | awk -F= '$1=="default_op_32" {print $2}')"
  def33="$(echo "$oracle_out" | awk -F= '$1=="default_op_33" {print $2}')"
  defff="$(echo "$oracle_out" | awk -F= '$1=="default_op_ffffffff" {print $2}')"
  def32_nojt="$(echo "$oracle_nojt_out" | awk -F= '$1=="default_op_32" {print $2}')"
  default_oracle_ok=0
  if [ "$oracle_nojt_rc" -eq 0 ] && [ "$sw_oracle" = "$sw_nojt_oracle" ] && \
     [ "$def32" = "0x00000000" ] && [ "$def33" = "0x00000000" ] && \
     [ "$defff" = "0x00000000" ] && [ "$def32_nojt" = "0x00000000" ]; then
    default_oracle_ok=1
  fi

  # 3. Verify ELF header (bits, endianness, machine) and reify detect canonical alias.
  structural_ok=1
  detect_rc=0
  run_bounded "$TIMEOUT_REIFY" "$arch_dir/detect.json" "$arch_dir/detect.stderr" "$WORKDIR/detect_${arch}.meta.json" \
    "$REIFY_BIN" --json --no-cache detect "$elf" || detect_rc=$?
  if ! "$PYTHON_BIN" "$WORKDIR/xarch_helper.py" verify-elf "$arch" "$elf" "$arch_dir/detect.json" "$WORKDIR/elf_verify_${arch}.json"; then
    structural_ok=0
  fi

  # 4. Verify unique symbol -> function address mapping for all 4 kernels (+ no-jt fixture).
  funcs_rc=0
  run_bounded "$TIMEOUT_REIFY" "$arch_dir/functions.json" "$arch_dir/functions.stderr" "$WORKDIR/funcs_${arch}.meta.json" \
    "$REIFY_BIN" --json --no-cache functions "$elf" --limit -1 || funcs_rc=$?
  if ! "$PYTHON_BIN" "$WORKDIR/xarch_helper.py" verify-symbols "$arch_dir/functions.json" "$WORKDIR/sym_verify_${arch}.json" \
    kernel_crc32 kernel_adler32 kernel_switch32 kernel_chacha_mix; then
    structural_ok=0
  fi

  funcs_nojt_rc=0
  run_bounded "$TIMEOUT_REIFY" "$arch_dir/functions_no_jt.json" "$arch_dir/functions_no_jt.stderr" "$WORKDIR/funcs_nojt_${arch}.meta.json" \
    "$REIFY_BIN" --json --no-cache functions "$elf_no_jt" --limit -1 || funcs_nojt_rc=$?
  "$PYTHON_BIN" "$WORKDIR/xarch_helper.py" verify-symbols "$arch_dir/functions_no_jt.json" "$WORKDIR/sym_nojt_${arch}.json" \
    kernel_switch32_no_jt || structural_ok=0

  sw_addr="$("$PYTHON_BIN" -c 'import json,sys; d=json.load(open(sys.argv[1])); print(d["resolved"].get("kernel_switch32",{}).get("address",0))' "$WORKDIR/sym_verify_${arch}.json")"
  sw_size="$("$PYTHON_BIN" -c 'import json,sys; d=json.load(open(sys.argv[1])); print(d["resolved"].get("kernel_switch32",{}).get("size",0))' "$WORKDIR/sym_verify_${arch}.json")"
  sw_nojt_addr="$("$PYTHON_BIN" -c 'import json,sys; d=json.load(open(sys.argv[1])); print(d["resolved"].get("kernel_switch32_no_jt",{}).get("address",0))' "$WORKDIR/sym_nojt_${arch}.json")"
  sw_nojt_size="$("$PYTHON_BIN" -c 'import json,sys; d=json.load(open(sys.argv[1])); print(d["resolved"].get("kernel_switch32_no_jt",{}).get("size",0))' "$WORKDIR/sym_nojt_${arch}.json")"

  # 5. Separately verify with-jumptable and without-jumptable switch fixtures.
  jt_disasm_rc=0
  run_bounded "$TIMEOUT_REIFY" "$arch_dir/disasm_switch_jt.json" "$arch_dir/disasm_switch_jt.stderr" "$WORKDIR/jt_${arch}.meta.json" \
    "$REIFY_BIN" --json --no-cache disasm "$elf" --func kernel_switch32 --jump-tables || jt_disasm_rc=$?
  jt_with_ok=1
  "$PYTHON_BIN" "$WORKDIR/xarch_helper.py" verify-jt "$arch" "$arch_dir/disasm_switch_jt.json" kernel_switch32 "$sw_addr" "$sw_size" 0 "$default_oracle_ok" "$WORKDIR/jt_with_${arch}.json" || jt_with_ok=0

  jt_nojt_disasm_rc=0
  run_bounded "$TIMEOUT_REIFY" "$arch_dir/disasm_switch_no_jt.json" "$arch_dir/disasm_switch_no_jt.stderr" "$WORKDIR/jt_nojt_${arch}.meta.json" \
    "$REIFY_BIN" --json --no-cache disasm "$elf_no_jt" --func kernel_switch32_no_jt --jump-tables || jt_nojt_disasm_rc=$?
  jt_without_ok=1
  if ! "$PYTHON_BIN" "$WORKDIR/xarch_helper.py" verify-jt "$arch" "$arch_dir/disasm_switch_no_jt.json" kernel_switch32_no_jt "$sw_nojt_addr" "$sw_nojt_size" 1 "$default_oracle_ok" "$WORKDIR/jt_without_${arch}.json"; then
    jt_without_ok=0
    structural_ok=0
  fi

  # 6. Decompile all 4 kernels and run per-kernel differential execution.
  src_ok=0
  diff_match=0
  kernel_failed=0
  kernel_json_files=()

  for fn in kernel_crc32 kernel_adler32 kernel_switch32 kernel_chacha_mix; do
    cfile="$arch_dir/${arch}_${fn}.c"
    src_err="$arch_dir/${arch}_${fn}.source.stderr"
    src_meta="$WORKDIR/${arch}_${fn}.source.meta.json"
    kjson="$WORKDIR/${arch}_${fn}.result.json"
    kernel_json_files+=("$kjson")
    expected="$(echo "$oracle_out" | awk -F= -v k="$fn" '$1==k {print $2}')"

    src_rc=0
    run_bounded "$TIMEOUT_REIFY" "$cfile" "$src_err" "$src_meta" \
      "$REIFY_BIN" --no-cache source "$elf" --func "$fn" --data inline --self-contained || src_rc=$?

    if [ "$src_rc" -ne 0 ] || [ ! -s "$cfile" ]; then
      "$PYTHON_BIN" - "$arch" "$fn" "$expected" "$src_meta" "$src_err" "$cfile" "$kjson" <<'PY'
import json, os, sys
arch, fn, expected, meta_p, err_p, cfile, out_p = sys.argv[1:8]
meta = json.load(open(meta_p, "r", encoding="utf-8"))
err = open(err_p, "r", encoding="utf-8", errors="replace").read()
first = err.splitlines()[0] if err.splitlines() else ""
raw_rc = int(meta.get("raw_rc") or 0)
if meta.get("timed_out") or raw_rc == 124:
    cat, legacy, detail = "timeout", "SOURCE_TIMEOUT", f"SOURCE_TIMEOUT:{first}"
elif meta.get("signal") is not None or raw_rc > 128:
    cat, legacy, detail = "signal", f"SOURCE_ERR(rc={raw_rc})", f"SOURCE_ERR(rc={raw_rc}):{first}"
elif raw_rc == 0 and (not os.path.isfile(cfile) or os.path.getsize(cfile) == 0):
    cat, legacy, detail = "empty_output", "SRC_EMPTY", "SRC_EMPTY:reify source exited 0 with empty output"
else:
    cat, legacy, detail = "source_err", f"SOURCE_ERR(rc={raw_rc})", f"SOURCE_ERR(rc={raw_rc}):{first}"
rec = {
    "arch": arch,
    "function": fn,
    "category": cat,
    "stage": "source",
    "expected": expected,
    "got": "",
    "raw_rc": raw_rc,
    "signal": meta.get("signal"),
    "signal_name": meta.get("signal_name") or "",
    "rc_139_recorded": bool(meta.get("rc_139_recorded")),
    "rc_139_note": meta.get("rc_139_note") or "",
    "timed_out": bool(meta.get("timed_out")),
    "partial": False,
    "stderr": err[:4096],
    "detail": detail,
    "legacy_status": legacy,
    "elapsed_ms": int(meta.get("elapsed_ms") or 0),
}
open(out_p, "w", encoding="utf-8").write(json.dumps(rec, indent=2))
PY
      echo "  [FAIL:source] $arch/$fn (rc=$src_rc $(head -n 1 "$src_err"))"
      kernel_failed=1
      continue
    fi
    src_ok=$((src_ok + 1))

    res_status=0
    run_single_kernel_diff "$arch" "$cfile" "$fn" "$expected" "$arch_dir" "$src_meta" "$src_err" "$kjson" || res_status=$?
    k_cat="$("$PYTHON_BIN" -c 'import json,sys; print(json.load(open(sys.argv[1]))["category"])' "$kjson")"
    k_detail="$("$PYTHON_BIN" -c 'import json,sys; print(json.load(open(sys.argv[1]))["detail"])' "$kjson")"
    k_rc="$("$PYTHON_BIN" -c 'import json,sys; print(json.load(open(sys.argv[1]))["raw_rc"])' "$kjson")"

    if [ "$res_status" -eq 0 ] && [ "$k_cat" = "match" ]; then
      echo "  [MATCH] $arch/$fn ($k_detail)"
      diff_match=$((diff_match + 1))
    else
      echo "  [FAIL:$k_cat] $arch/$fn (rc=$k_rc $k_detail)"
      kernel_failed=1
    fi

    if [ "$STRICT_PER_INPUT" = "1" ] && [ -f "$SCRIPT_DIR/cross_arch_strict.py" ]; then
      strict_json="$arch_dir/${arch}_${fn}.strict.json"
      strict_rc=0
      "$PYTHON_BIN" "$SCRIPT_DIR/cross_arch_strict.py" --verify-c \
        --arch "$arch" --func "$fn" --cfile "$cfile" --source-stderr "$src_err" \
        --cc "$HOST_CC" --json-out "$strict_json" >/dev/null 2>&1 || strict_rc=$?
      if [ "$strict_rc" -ne 0 ]; then
        echo "  [STRICT_FAIL] $arch/$fn (see $strict_json)"
      fi
    fi
  done

  # 7. Assemble complete structured per-arch result.json.
  "$PYTHON_BIN" - "$arch" "$arch_dir" "$structural_ok" "$COLLECT_ONLY" "$STRICT_DIFF" \
    "$WORKDIR/elf_verify_${arch}.json" "$WORKDIR/sym_verify_${arch}.json" \
    "$WORKDIR/jt_with_${arch}.json" "$WORKDIR/jt_without_${arch}.json" \
    "$WORKDIR/oracle_${arch}.meta.json" "$arch_dir/oracle.txt" "$arch_dir/oracle.stderr" \
    "$RUN_ID" "$JOB_ID" "$JOB_NAME" "$JOB_URL" "$GIT_COMMIT" "$GO_VERSION" "$YAKLANG_VERSION" \
    "$REIFY_BIN" "$REIFY_SHA256" "$cc_cmd" "$cc_version" "$qemu_bin" "$qemu_version" "$HOST_CC" "$HOST_CC_VERSION" \
    "${kernel_json_files[@]}" <<'PY'
import collections, json, os, sys

(
    arch, arch_dir, structural_ok_s, collect_only_s, strict_diff_s,
    elf_p, sym_p, jt_with_p, jt_without_p,
    oracle_meta_p, oracle_txt_p, oracle_err_p,
    run_id, job_id, job_name, job_url, git_commit, go_ver, yak_ver,
    reify_bin, reify_sha, cc_cmd, cc_ver, qemu_bin, qemu_ver, host_cc, host_cc_ver,
) = sys.argv[1:28]
kfiles = sys.argv[28:]

elf_info = json.load(open(elf_p, "r", encoding="utf-8"))
sym_info = json.load(open(sym_p, "r", encoding="utf-8"))
jt_with = json.load(open(jt_with_p, "r", encoding="utf-8"))
jt_without = json.load(open(jt_without_p, "r", encoding="utf-8"))
oracle_meta = json.load(open(oracle_meta_p, "r", encoding="utf-8"))
oracle_lines = open(oracle_txt_p, "r", encoding="utf-8", errors="replace").read().splitlines()
oracle_vals = {}
default_vals = {}
for line in oracle_lines:
    if "=" in line:
        k, v = line.split("=", 1)
        if k.startswith("default_"):
            default_vals[k] = v.strip()
        else:
            oracle_vals[k] = v.strip()

kernels = [json.load(open(p, "r", encoding="utf-8")) for p in kfiles]
by_cat = dict(collections.Counter(k["category"] for k in kernels))
match_count = by_cat.get("match", 0)
structural_ok = (structural_ok_s == "1")
all_match = structural_ok and (match_count == 4) and bool(jt_with.get("verified"))
collect_only = (collect_only_s == "1")
strict_diff = (strict_diff_s == "1")

if all_match:
    summary_status = "MATCH_ALL"
elif structural_ok and collect_only and not strict_diff:
    summary_status = "INCOMPLETE"
else:
    summary_status = "FAIL"

result = {
    "schema_version": 1,
    "run_id": run_id,
    "job_id": job_id,
    "job_name": job_name,
    "job_url": job_url,
    "job_conclusion": "success" if (structural_ok and (all_match or (collect_only and not strict_diff))) else "failure",
    "arch": arch,
    "git_commit": git_commit,
    "go_version": go_ver,
    "yaklang_version": yak_ver,
    "reify_bin": {"path": reify_bin, "sha256": reify_sha},
    "toolchain": {
        "target_cc": cc_cmd,
        "target_cc_version": cc_ver,
        "target_cflags": "-O2 -static",
        "no_jt_cflags": "-O2 -static -fno-jump-tables",
        "qemu_bin": qemu_bin,
        "qemu_version": qemu_ver,
        "host_cc": host_cc,
        "host_cc_version": host_cc_ver,
        "host_cflags": "-O1",
    },
    "elf": elf_info,
    "symbols": sym_info,
    "jump_tables": {
        "with_jumptable_fixture": jt_with,
        "without_jumptable_fixture": jt_without,
    },
    "oracle": {
        "status": "ok",
        "raw_rc": int(oracle_meta.get("raw_rc") or 0),
        "signal": oracle_meta.get("signal"),
        "elapsed_ms": int(oracle_meta.get("elapsed_ms") or 0),
        "stderr": open(oracle_err_p, "r", encoding="utf-8", errors="replace").read()[:2048],
        "values": oracle_vals,
        "default_branch_values": default_vals,
    },
    "kernels": kernels,
    "summary": {
        "total": len(kernels),
        "match": match_count,
        "by_category": by_cat,
        "structural_ok": structural_ok,
        "all_match": all_match,
        "status": summary_status,
    },
}
with open(os.path.join(arch_dir, "result.json"), "w", encoding="utf-8") as f:
    json.dump(result, f, indent=2)
PY

  detect_arch="$("$PYTHON_BIN" -c 'import json,sys; print(json.load(open(sys.argv[1]))["reify_detect"].get("arch",""))' "$WORKDIR/elf_verify_${arch}.json")"
  jt_count="$("$PYTHON_BIN" -c 'import json,sys; print(json.load(open(sys.argv[1])).get("jump_table_count",0))' "$WORKDIR/jt_with_${arch}.json")"
  no_jt_count="$("$PYTHON_BIN" -c 'import json,sys; print(json.load(open(sys.argv[1])).get("jump_table_count",0))' "$WORKDIR/jt_without_${arch}.json")"

  # In strict mode (default), any kernel failure, structural failure, or with-JT
  # verification failure fails this architecture. In COLLECT_ONLY=1 with
  # STRICT_DIFF=0, structural/ELF/symbol/no-JT failures still fail immediately,
  # while per-kernel diff/compile/signal failures emit [COLLECTED] (never [PASS])
  # for downstream judgment by scripts/cross_arch_gate.py.
  if [ "$structural_ok" -eq 1 ] && [ "$kernel_failed" -eq 0 ] && [ "$jt_with_ok" -eq 1 ]; then
    echo "[MATCH_ALL] $arch (detected=$detect_arch): funcs=4/4 source=$src_ok/4 match=$diff_match/4 jt_with=$jt_count jt_without=$no_jt_count"
    matched_arches=$((matched_arches + 1))
  elif [ "$structural_ok" -eq 1 ] && [ "$COLLECT_ONLY" = "1" ] && [ "$STRICT_DIFF" = "0" ]; then
    echo "[COLLECTED] $arch (detected=$detect_arch): funcs=4/4 source=$src_ok/4 match=$diff_match/4 incomplete=true jt_with=$jt_count jt_without=$no_jt_count"
    collected_arches=$((collected_arches + 1))
  else
    echo "[FAIL] $arch (detected=$detect_arch): structural_ok=$structural_ok jt_with_ok=$jt_with_ok funcs=4/4 source=$src_ok/4 match=$diff_match/4 jt_with=$jt_count jt_without=$no_jt_count"
    failed=$((failed + 1))
  fi
done

echo "=== Cross-arch summary: tested=$tested matched_all=$matched_arches collected_incomplete=$collected_arches failed=$failed ==="
if [ "$tested" -eq 0 ]; then
  echo "error: no cross-arch toolchains were available" >&2
  exit 1
fi
if [ "$failed" -ne 0 ]; then
  exit 1
fi
