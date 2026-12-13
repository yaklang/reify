#!/usr/bin/env bash
# Cross-architecture differential decompilation harness using qemu-user-static.
#
# Usage:
#   bash scripts/cross-arch-diff.sh [path/to/reify] [arch1 arch2 ...]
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
WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/reify-xarch-diff.XXXXXX")"
trap 'rm -rf "$WORKDIR"' EXIT

# Generate self-contained C99 benchmark kernels (CRC32, Adler32, 32-case switch,
# ChaCha20 quarter-round, and bit-stream RLE encoder).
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
    printf("crc32=0x%08x adler32=0x%08x switch32=0x%08x chacha=0x%08x\n", c, a, s, m);
    return 0;
}
#endif
EOF

arch_toolchain() {
  case "$1" in
    amd64)    echo "gcc -O2 -static|" ;;
    386)      echo "gcc -m32 -O2 -static|" ;;
    arm64)    echo "aarch64-linux-gnu-gcc -O2 -static|qemu-aarch64-static" ;;
    arm)      echo "arm-linux-gnueabihf-gcc -O2 -static|qemu-arm-static" ;;
    riscv64)  echo "riscv64-linux-gnu-gcc -O2 -static|qemu-riscv64-static" ;;
    mips64el) echo "mips64el-linux-gnuabi64-gcc -O2 -static|qemu-mips64el-static" ;;
    ppc64le)  echo "powerpc64le-linux-gnu-gcc -O2 -static|qemu-ppc64le-static" ;;
    s390x)    echo "s390x-linux-gnu-gcc -O2 -static|qemu-s390x-static" ;;
    *)        echo "unsupported arch: $1" >&2; return 1 ;;
  esac
}

tested=0
passed=0
failed=0

for arch in "${ARCHES[@]}"; do
  spec="$(arch_toolchain "$arch")"
  cc_cmd="${spec%%|*}"
  qemu_bin="${spec##*|}"
  cc_bin="${cc_cmd%% *}"

  if ! command -v "$cc_bin" >/dev/null 2>&1; then
    echo "[SKIP] $arch: compiler '$cc_bin' not installed"
    continue
  fi
  if [ -n "$qemu_bin" ] && ! command -v "$qemu_bin" >/dev/null 2>&1; then
    echo "[SKIP] $arch: emulator '$qemu_bin' not installed"
    continue
  fi

  tested=$((tested + 1))
  elf="$WORKDIR/kernels_${arch}.elf"
  # shellcheck disable=SC2086
  $cc_cmd -DBUILD_ORACLE "$WORKDIR/kernels.c" -o "$elf"

  if [ -n "$qemu_bin" ]; then
    oracle="$("$qemu_bin" "$elf")"
  else
    oracle="$("$elf")"
  fi

  # Verify jump-table recovery on kernel_switch32
  jt_count="$("$REIFY_BIN" --json --no-cache disasm "$elf" --func kernel_switch32 --jump-tables | python3 -c 'import json,sys; d=json.load(sys.stdin); print(len(d.get("jump_tables") or []))')"

  # Decompile all 4 kernels to portable C99 and execute differential harness on host
  arch_ok=1
  for fn in kernel_crc32 kernel_adler32 kernel_switch32 kernel_chacha_mix; do
    cfile="$WORKDIR/${arch}_${fn}.c"
    if ! "$REIFY_BIN" --no-cache source "$elf" --func "$fn" --data inline --self-contained > "$cfile" 2>"$WORKDIR/${arch}_${fn}.err"; then
      echo "[FAIL] $arch/$fn: reify source failed: $(head -n 1 "$WORKDIR/${arch}_${fn}.err")"
      arch_ok=0
      continue
    fi
    if ! "$HOST_CC" -x c -fsyntax-only -Wno-everything "$cfile" 2>"$WORKDIR/${arch}_${fn}.ccerr"; then
      echo "[FAIL] $arch/$fn: C syntax check failed: $(head -n 1 "$WORKDIR/${arch}_${fn}.ccerr")"
      arch_ok=0
      continue
    fi
  done

  # Build combined differential runner for this architecture
  if [ "$arch_ok" -eq 1 ]; then
    # Resolve the emitted C function symbol name (reify prefixes non-colliding
    # symbols as reify_<name>).
    sym_of() {
      local f="$1" base="$2"
      if grep -Eq "\breify_${base}\s*\(" "$f"; then
        echo "reify_${base}"
      else
        echo "${base}"
      fi
    }
    fn_crc="$(sym_of "$WORKDIR/${arch}_kernel_crc32.c" kernel_crc32)"
    fn_adl="$(sym_of "$WORKDIR/${arch}_kernel_adler32.c" kernel_adler32)"
    fn_sw="$(sym_of "$WORKDIR/${arch}_kernel_switch32.c" kernel_switch32)"
    fn_ch="$(sym_of "$WORKDIR/${arch}_kernel_chacha_mix.c" kernel_chacha_mix)"

    # Strip duplicate boilerplate headers when combining into one TU via #include,
    # or compile each decompiled kernel as its own object file and link them!
    cc_objs=()
    link_ok=1
    for fn in kernel_crc32 kernel_adler32 kernel_switch32 kernel_chacha_mix; do
      if ! "$HOST_CC" -O1 -Wno-everything -c "$WORKDIR/${arch}_${fn}.c" -o "$WORKDIR/${arch}_${fn}.o" 2>"$WORKDIR/${arch}_${fn}.oerr"; then
        echo "[FAIL] $arch/$fn: host compile failed: $(head -n 2 "$WORKDIR/${arch}_${fn}.oerr")"
        link_ok=0
        break
      fi
      cc_objs+=("$WORKDIR/${arch}_${fn}.o")
    done

    runner="$WORKDIR/run_${arch}.c"
    cat > "$runner" <<EOF
#include <stdint.h>
#include <stdio.h>
extern uint64_t ${fn_crc}(uint64_t, uint64_t, uint64_t);
extern uint64_t ${fn_adl}(uint64_t, uint64_t);
extern uint64_t ${fn_sw}(uint64_t, uint64_t, uint64_t);
extern uint64_t ${fn_ch}(uint64_t, uint64_t, uint64_t, uint64_t);

int main(void) {
    uint8_t data[64];
    for (int i = 0; i < 64; i++) data[i] = (uint8_t)((i * 37 + 13) & 0xff);
    uint32_t c = (uint32_t)${fn_crc}((uint64_t)(uintptr_t)data, 64, 0x12345678u);
    uint32_t a = (uint32_t)${fn_adl}((uint64_t)(uintptr_t)data, 64);
    uint32_t s = 0;
    for (uint32_t op = 0; op < 32; op++) {
        s ^= (uint32_t)${fn_sw}(op, 0x10203040u + op * 17u, 0x05060708u ^ (op * 29u));
    }
    uint32_t m = (uint32_t)${fn_ch}(0x61707865u, 0x3320646eu, 0x79622d32u, 0x6b206574u);
    printf("crc32=0x%08x adler32=0x%08x switch32=0x%08x chacha=0x%08x\n", c, a, s, m);
    return 0;
}
EOF
    if [ "$link_ok" -eq 1 ] && "$HOST_CC" -O1 -Wno-everything "$runner" "${cc_objs[@]}" -o "$WORKDIR/run_${arch}" 2>"$WORKDIR/run_${arch}.err"; then
      got="$("$WORKDIR/run_${arch}")"
      if [ "$got" = "$oracle" ]; then
        echo "[PASS] $arch: diff MATCH ($got) | jump_tables(switch32)=$jt_count"
        passed=$((passed + 1))
      else
        echo "[DIFF] $arch: oracle=($oracle) got=($got) | jump_tables(switch32)=$jt_count"
        failed=$((failed + 1))
      fi
    else
      echo "[FAIL] $arch: harness compile failed: $(head -n 2 "$WORKDIR/run_${arch}.err")"
      failed=$((failed + 1))
    fi
  else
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
