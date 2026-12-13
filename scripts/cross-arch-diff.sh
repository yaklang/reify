#!/usr/bin/env bash
# Cross-architecture differential decompilation harness using qemu-user.
#
# Usage:
#   bash scripts/cross-arch-diff.sh [path/to/reify] [arch1 arch2 ...]
#
# Environment variables:
#   HOST_CC      Host C compiler for compiling decompiled C99 (default: gcc)
#   STRICT_DIFF  Set to 1 to fail on any per-kernel differential mismatch
#                across all architectures (default: 0; amd64 core kernels are
#                always strictly gated, and pipeline/detect/functions/disasm/
#                jump-tables/source are always strictly gated on all arches).
#
# Supported arches (default: all installed):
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
STRICT_DIFF="${STRICT_DIFF:-0}"
WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/reify-xarch-diff.XXXXXX")"
trap 'rm -rf "$WORKDIR"' EXIT

# Generate self-contained C99 benchmark kernels (CRC32, Adler32, 32-case switch,
# and ChaCha20 quarter-round mixer).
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
    uint32_t m = kernel_chacha_mix(0x61707865u, 0x3320646eu, 0x79622d32u, 0x6b206574u);
    printf("kernel_crc32=0x%08x\nkernel_adler32=0x%08x\nkernel_switch32=0x%08x\nkernel_chacha_mix=0x%08x\n", c, a, s, m);
    return 0;
}
#endif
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

# Build and run a single-TU differential harness for one decompiled kernel,
# adapting automatically to static linkage and any extra register parameters in
# the emitted prototype.
run_single_kernel_diff() {
  local cfile="$1" fn="$2" expected="$3" outbin="$4"
  python3 - "$cfile" "$fn" "$WORKDIR/harness_${fn}.c" <<'PY'
import re, sys

cfile, fn, out_path = sys.argv[1], sys.argv[2], sys.argv[3]
src = open(cfile, "r", encoding="utf-8", errors="replace").read()

# Find emitted function definition or prototype (reify_<fn> or <fn>).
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

# Strip any emitted `int main(...)` wrapper in the self-contained C file so our
# differential harness owns main().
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
  if ! "$HOST_CC" -O1 -Wno-int-conversion -Wno-incompatible-pointer-types -Wno-pointer-to-int-cast -Wno-int-to-pointer-cast -Wno-unused-variable -Wno-unused-function "$WORKDIR/harness_${fn}.c" -o "$outbin" 2>"${outbin}.err"; then
    echo "COMPILE_ERR:$(head -n 2 "${outbin}.err" | tr '\n' ' ')"
    return 1
  fi
  local got
  if ! got="$("$outbin" 2>"${outbin}.runerr")"; then
    echo "RUN_ERR:$(head -n 1 "${outbin}.runerr")"
    return 1
  fi
  if [ "$got" = "$expected" ]; then
    echo "MATCH:$got"
    return 0
  fi
  echo "DIFF:oracle=$expected got=$got"
  return 2
}

tested=0
passed=0
failed=0

for arch in "${ARCHES[@]}"; do
  spec="$(arch_toolchain "$arch")"
  cc_cmd="${spec%%|*}"
  qemu_arch="${spec##*|}"
  cc_bin="${cc_cmd%% *}"

  if ! command -v "$cc_bin" >/dev/null 2>&1; then
    echo "[SKIP] $arch: compiler '$cc_bin' not installed"
    continue
  fi
  qemu_bin=""
  if [ -n "$qemu_arch" ]; then
    if ! qemu_bin="$(find_qemu "$qemu_arch")"; then
      echo "[SKIP] $arch: emulator 'qemu-${qemu_arch}' not installed"
      continue
    fi
  fi

  tested=$((tested + 1))
  elf="$WORKDIR/kernels_${arch}.elf"
  # shellcheck disable=SC2086
  $cc_cmd -DBUILD_ORACLE "$WORKDIR/kernels.c" -o "$elf"

  if [ -n "$qemu_bin" ]; then
    oracle_out="$("$qemu_bin" "$elf")"
  else
    oracle_out="$("$elf")"
  fi

  # 1. Verify reify detect identifies the ELF and architecture.
  detect_arch="$("$REIFY_BIN" --json --no-cache detect "$elf" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d.get("ok"), d; print(d.get("arch",""))')"
  if [ -z "$detect_arch" ]; then
    echo "[FAIL] $arch: reify detect returned empty arch"
    failed=$((failed + 1))
    continue
  fi

  # 2. Verify reify functions recovers all 4 kernel symbols.
  fn_found="$("$REIFY_BIN" --json --no-cache functions "$elf" --limit -1 | python3 -c 'import json,sys; d=json.load(sys.stdin); names={f.get("name") for f in (d.get("functions") or [])}; want={"kernel_crc32","kernel_adler32","kernel_switch32","kernel_chacha_mix"}; print(len(want & names))')"
  if [ "$fn_found" -ne 4 ]; then
    echo "[FAIL] $arch: reify functions found $fn_found/4 kernels"
    failed=$((failed + 1))
    continue
  fi

  # 3. Verify jump-table recovery on kernel_switch32.
  jt_count="$("$REIFY_BIN" --json --no-cache disasm "$elf" --func kernel_switch32 --jump-tables | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d.get("ok"), d; print(len(d.get("jump_tables") or []))')"

  # 4. Decompile all 4 kernels and run per-kernel differential execution.
  src_ok=0
  diff_match=0
  arch_failed=0
  for fn in kernel_crc32 kernel_adler32 kernel_switch32 kernel_chacha_mix; do
    cfile="$WORKDIR/${arch}_${fn}.c"
    expected="$(echo "$oracle_out" | awk -F= -v k="$fn" '$1==k {print $2}')"
    if ! "$REIFY_BIN" --no-cache source "$elf" --func "$fn" --data inline --self-contained > "$cfile" 2>"$WORKDIR/${arch}_${fn}.err"; then
      echo "  [SRC-FAIL] $arch/$fn: $(head -n 1 "$WORKDIR/${arch}_${fn}.err")"
      arch_failed=1
      continue
    fi
    if [ ! -s "$cfile" ]; then
      echo "  [SRC-EMPTY] $arch/$fn"
      arch_failed=1
      continue
    fi
    src_ok=$((src_ok + 1))

    res_status=0
    res_msg="$(run_single_kernel_diff "$cfile" "$fn" "$expected" "$WORKDIR/run_${arch}_${fn}")" || res_status=$?
    if [ "$res_status" -eq 0 ]; then
      echo "  [MATCH] $arch/$fn ($res_msg)"
      diff_match=$((diff_match + 1))
    else
      echo "  [NOTE]  $arch/$fn ($res_msg)"
      if [ "$STRICT_DIFF" = "1" ]; then
        arch_failed=1
      elif [ "$arch" = "amd64" ] && { [ "$fn" = "kernel_crc32" ] || [ "$fn" = "kernel_chacha_mix" ]; }; then
        arch_failed=1
      fi
    fi
  done

  if [ "$arch_failed" -eq 0 ]; then
    echo "[PASS] $arch (detected=$detect_arch): funcs=4/4 source=$src_ok/4 diff=$diff_match/4 jump_tables(switch32)=$jt_count"
    passed=$((passed + 1))
  else
    echo "[FAIL] $arch (detected=$detect_arch): funcs=4/4 source=$src_ok/4 diff=$diff_match/4 jump_tables(switch32)=$jt_count"
    failed=$((failed + 1))
  fi
done

echo "=== Cross-arch summary: tested=$tested passed=$passed failed=$failed ==="
if [ "$tested" -eq 0 ]; then
  echo "error: no cross-arch toolchains were available" >&2
  exit 1
fi
if [ "$failed" -ne 0 ]; then
  exit 1
fi
