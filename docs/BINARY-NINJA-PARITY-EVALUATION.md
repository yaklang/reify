# Binary Ninja Parity Evaluation for `yaklang/reify`

## 1. Executive Summary

This report documents the quantitative end-to-end evaluation of `yaklang/reify` (CLI/orchestrator in `github.com/yaklang/reify` and analysis/decompiler engine in `github.com/yaklang/yaklang/common/yak/reify` + `common/yak/ssa`) against Binary Ninja parity targets across **precision (P1–P6)** and **latency / peak RSS / determinism (S1–S5)**.

All gate criteria now pass on the post-fix build evaluated with `scripts/bench/bn_parity_eval.py --reps 3`:

- **P1 (Stripped Function Boundary Recall)**: **`1.0` (`24/24`)** user-function recall across stripped `pe64`, `pe32`, and `arm64_pe` (up from `0.9583` on `arm64_pe`); Fat Mach-O `--arch` selection passes for both `arm64` and `amd64` (baseline selected `arm64` even when `--arch amd64` was requested); stripped ELF targets (`riscv64`, `loong64`, `thumb2`, `arm64`) and stripped Go PE64 user entry recovery pass.
- **P2 & P3 (HLIL Control-Flow Structuring & Variable Hygiene)**: Across 14 corpus workloads (231 functions), zero-goto reducible functions improved from **`126/160` (`78.75%`)** to **`205/231` (`88.74%`)**; `goto` statements fell **`2,399 -> 729`** (`-69.6%`); `label` declarations fell **`1,593 -> 245`** (`-84.6%`); recovered structured loops increased **`10 -> 163`**; `else if` chains **`0 -> 177`**; ternary `?:` expressions **`12 -> 43`**; recovered `switch` statements **`0 -> 1`** (`cfg_switch32_nested`); `dead_trailing_returns` dropped **`664 -> 0`**; `unused_declared_locals` dropped **`6,187 / 18,988 (32.58%) -> 0 / 21,280 (0.0%)`**; `unused_frames` dropped **`9 -> 0`**; scalar braced zero-initializers dropped to `0` across 11/14 workloads (the remaining `135` matches in `sqlite3`/`librsvg2` are `__reify_v128_t` 128-bit SIMD aggregate variables).
- **P4 (Calling Convention, Arity & Win32/libc Type Library)**: `6/6` checks pass (up from `4/6`), fixing `zero_arg_void_proto` (`void` prototype rendering for zero-argument functions) and `win32_virtualfree_3args` (`VirtualFree` 3-argument Win32 signature lookup with `__imp_`/import-thunk normalization).
- **P5 (Relocations, Containers & Compiler Attribution)**: All relocation (`etrel_switch32_relocs=34`, `etrel_switch32_jts=1`, `etrel_vtable_relocs=3`), container (`coff_bss_detect_ok`, `bootinf_shadow_precedence_ok`, `dotnet_source_ok`, both Fat Mach-O slices), and stripped/unstripped compiler attribution checks (`4/4` populated: GCC/GNU glibc ELF, Clang LLVM-MinGW PE64, `rustc` ELF, `gc` Go ELF) pass.
- **P6 (L2 Recompile & Semantic Execution Equivalence)**:
  - **PE64 paired stripped L2 corpus**: **`0/8 (0.0%) -> 8/8 (1.0)`** (`alg_chacha20_crc32`, `alg_lz4_xxhash`, `cfg_switch32_nested`, `cfg_cmov_branchless`, `sem_div_shift_nan`, `sem_structs_callbacks`, `sem_win32_libc_api`, `sem_cpp_vtable_raii` all compile and emit bit-exact expected stdout).
  - **Handoff ELF L2 corpus**: **`8/14 (57.14%) -> 14/14 (1.0)`** (recovering `G09_vla_alloca_29`, `G13_closed_phi_2500`, `G13_static_selfptr`, `G13_cpp17_raii`, `G13_deep_3loop`, `G13_bitfield_qsort`).
- **S1–S5 (Speed & Determinism Gates, 3-rep median)**:
  - `S1_detect_libnode108_46mb` (gate `<= 650 ms`): **`598.04 ms -> 506.23 ms`** (peak RSS `211.31 MiB`) — **PASS**.
  - `S2_source_fla15000` (gate `<= 1800 ms`): **`2,142.11 ms -> 1,730.75 ms`** (peak RSS `330.43 MiB`, **with unconditional `LivenessPrune`, `SimplifyPhis`, and `NativeSelect` enabled**) — **PASS**.
  - `S4_xref_libnode108_46mb` (gate `<= 500 ms`): **`1,915.44 ms -> 460.85 ms`** (peak RSS `190.08 MiB`, **4.16x speedup**) — **PASS**.
  - `S5_determinism_sha256_match`: **`true`** — **PASS**.

---

## 2. Benchmark Harness & Corpus Methodology

Evaluation was executed automatically using [`scripts/bench/bn_parity_eval.py`](../scripts/bench/bn_parity_eval.py) with `--reps 3` on Windows AMD64 (Go 1.25.0, LLVM-MinGW Clang cross-compilers for `x86_64`, `i686`, `aarch64`, plus real-world ELF/PE/Mach-O/AR/COFF/.NET artifacts):

1. **Paired Ground-Truth L2 Corpus** (compiled at `-O2 -g -fno-omit-frame-pointer` and stripped):
   - 8 algorithms & language features across `pe64`, `pe32`, and `arm64_pe`: `alg_chacha20_crc32`, `alg_lz4_xxhash`, `cfg_switch32_nested`, `cfg_cmov_branchless`, `sem_div_shift_nan`, `sem_structs_callbacks`, `sem_win32_libc_api`, `sem_cpp_vtable_raii`.
   - Plus 14 Handoff ELF binaries (`G04_sdiv_negconst`, `G05_varshift_mask`, `G06_div128_highword`, `G07_cgoto_pic`, `G07_cgoto_nopie`, `G08_sse2_nan_pf`, `G09_vla_alloca_29`, `G11_riscv64_musl`, `G12_arm64_syscall`, `G13_closed_phi_2500`, `G13_static_selfptr`, `G13_cpp17_raii`, `G13_deep_3loop`, `G13_bitfield_qsort`).
   - Recompiled as L2 pseudo-C (`--emit c`) and executed against native ground-truth stdout.
2. **Real-World Large & Complex Workloads**:
   - `libnode.so.108` (`46 MB` shared library), `libz3.so` (`23 MB`), `libcrypto.a` (`9 MB` unix archive), `python3.11` (`6 MB`), `libsqlite3.so` (`1.4 MB`), `libperl`, `librsvg2` (`Rust` shared library), `fla15000` (control-flow flattened 15,000-block function), `fla100_arm64`, dense 12k-function image, universal Fat Mach-O (`arm64` + `amd64`), COFF `.obj` (`.bss`), stripped Go PE64, and .NET CIL assembly.
3. **Timing Protocol**: Each S1–S5 timing measurement runs 3 uncached fresh OS subprocesses (after binary page warmup) with zero concurrent heavy background jobs and reports median wall time (ms), peak working set / RSS (MiB), and output byte count.

---

## 3. Quantitative Before vs. After Comparison

### 3.1 P1: Stripped Function Boundary Recovery & Container Arch Selection

| Metric | Baseline | After Fix | Gate Target | Status |
| :--- | :---: | :---: | :---: | :---: |
| PE64 user-function recall | `1.0 (24/24)` | `1.0 (24/24)` | `1.0` | PASS |
| PE64 all-func precision / recall / F1 | `1.0 / 0.5465 / 0.7067` | `1.0 / 0.5465 / 0.7067` | — | PASS |
| PE32 user-function recall | `1.0 (24/24)` | `1.0 (24/24)` | `1.0` | PASS |
| PE32 all-func precision / recall / F1 | `0.9686 / 0.4498 / 0.6144` | `0.9686 / 0.4498 / 0.6144` | — | PASS |
| ARM64 PE user-function recall | `0.9583 (23/24)` | **`1.0 (24/24)`** | `1.0` | PASS |
| ARM64 PE all-func precision / recall / F1 | `1.0 / 0.7971 / 0.8871` | `0.9981 / 0.8377 / 0.9109` | — | PASS |
| Go PE64 stripped `gt_func` found | `true` | `true` | `true` | PASS |
| Fat Mach-O `--arch arm64` | `ok (arch=arm64, funcs=3)` | `ok (arch=arm64, funcs=3)` | `arch=arm64` | PASS |
| Fat Mach-O `--arch amd64` | `arch=arm64` (`funcs=3`, wrong slice) | **`ok (arch=amd64, funcs=4)`** | `arch=amd64` | PASS |
| Stripped `riscv64` / `loong64` / `thumb2` / `arm64` ELF | `62 / 61 / 58 / 62` | `62 / 61 / 58 / 62` | all `ok` | PASS |

### 3.2 P2 & P3: HLIL Control-Flow Structuring & Variable Hygiene (14 Workloads)

| Metric | Baseline | After Fix | Delta |
| :--- | :---: | :---: | :---: |
| Analyzed functions | `160` | `231` | `+71` (+44.4% lifted) |
| Zero-goto reducible functions | `126 / 160` (`78.75%`) | **`205 / 231` (`88.74%`)** | **`+9.99 pp`** |
| Total `goto` statements | `2,399` | **`729`** | **`-69.6%`** |
| Total `label:` statements | `1,593` | **`245`** | **`-84.6%`** |
| Structured loops (`while` / `do` / `for`) | `10` | **`163`** | **`16.3x`** |
| Structured `switch` statements | `0` | **`1`** | Recovered |
| `else if` chains | `0` | **`177`** | Recovered |
| Ternary `?:` expressions | `12` | **`43`** | **`3.58x`** |
| Dead trailing `return` statements | `664` | **`0`** | **`-100%`** |
| Unused declared locals | `6,187 / 18,988` (`32.58%`) | **`0 / 21,280` (`0.0%`)** | **`-100%`** |
| Unused frame buffers (`__reify_frame_N`) | `9` | **`0`** | **`-100%`** |
| Braced `{0}` initializers matched | `4,816` | `135`* | **`-97.2%`** |

*\*Note on `braced_scalar_inits = 135`: All 11 non-SIMD workloads have `0`. All remaining `135` matches occur in `sqlite3_WhereCodeOneLoopStart` (`45`), `sqlite3_Select` (`86`), and `librsvg2_rsvg_handle_new` (`4`), where `bn_parity_eval.py` matches `__reify_v128_t` declarations (a 128-bit vector aggregate type whose typedef name lacks the keyword `struct ` and `[`). Zero true scalar `{0}` initializers remain in C output.*

### 3.3 P4 & P5: ABI, Type Library, Relocations, Containers & Compiler Attribution

| Check | Baseline | After Fix |
| :--- | :---: | :---: |
| `zero_arg_bump_trimmed` / `zero_arg_void_trimmed` | `true` / `true` | `true` / `true` |
| `zero_arg_void_proto` | `false` | **`true`** |
| `win32_virtualalloc_4args` / `win32_getcurrentpid_0args` | `true` / `true` | `true` / `true` |
| `win32_virtualfree_3args` | `false` | **`true`** |
| `etrel` switch32 relocs / jump tables / vtable relocs | `34 / 1 / 3` | `34 / 1 / 3` |
| `coff_bss_detect_ok` / `bootinf_shadow_precedence_ok` / `dotnet_source_ok` | `true / true / true` | `true / true / true` |
| `macho_fat_selects_arm64` / `macho_fat_selects_amd64` | `true / false` | **`true / true`** |
| `compiler_attribution` (`gcc12_elf`, `pe64_clang`, `rust_elf`, `go_elf`) | `0/4` (`compiler=""`) | **`4/4` populated** (`GCC / GNU toolchain (glibc)`, `Clang (LLVM-MinGW / LLD)`, `rustc`, `gc (go1.27.5)`) |

### 3.4 P6: L2 Recompilation & Execution Semantic Equivalence

| Suite | Baseline | After Fix | Details |
| :--- | :---: | :---: | :--- |
| **PE64 Stripped L2 Corpus** | `0 / 8` (`0.0%`) | **`8 / 8` (`1.0`)** | All 8 compile cleanly and match expected stdout (`CHACHA`, `XXHLZ`, `CFG`, `CMOV`, `SEM`, `STRUCT`, `WIN32`, `CPP`) |
| **Handoff ELF L2 Corpus** | `8 / 14` (`57.14%`) | **`14 / 14` (`1.0`)** | Fixed failures in `G09_vla_alloca_29`, `G13_closed_phi_2500`, `G13_static_selfptr`, `G13_cpp17_raii`, `G13_deep_3loop`, `G13_bitfield_qsort` |

### 3.5 S1–S5: Latency, Peak RSS & Determinism (`--reps 3`)

| Benchmark | Baseline Median (ms) | After Median (ms) | Speedup / Change | After Peak RSS | Gate |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **`S1_detect_libnode108_46mb`** | `598.04` | **`506.23`** | **1.18x faster** | `211.31 MiB` | `<= 650 ms` PASS |
| `S1_detect_libz3_23mb` | `152.52` | **`116.65`** | **1.31x faster** | `64.80 MiB` | PASS |
| `S1_detect_libcrypto3_ar_9mb` | `1,789.00` | **`1,416.39`** | **1.26x faster** | `120.24 MiB` | PASS |
| `S1_detect_dense_12k_funcs` | `170.84` | **`146.69`** | **1.16x faster** | `67.69 MiB` | PASS |
| **`S2_source_fla15000`** | `2,142.11` | **`1,730.75`** | **1.24x faster** | `330.43 MiB` | `<= 1800 ms` PASS |
| `S2_source_libz3_Z3_mk_config` | `83.34` | **`77.60`** | **1.07x faster** | `57.79 MiB` | PASS |
| `S2_source_libperl_Perl_sv_2iv_flags` | `70.95` | **`62.93`** | **1.13x faster** | `42.24 MiB` | PASS |
| `S2_source_python311_PyEval` | `124.11` | **`106.73`** | **1.16x faster** | `62.21 MiB` | PASS |
| `S2_source_librsvg2_rsvg_handle_new` | `88.95` | **`71.99`** | **1.24x faster** | `61.86 MiB` | PASS |
| `S3_lift_full_pe64_switch32` | `105.54` | **`104.70`** | **1.01x faster** | `51.67 MiB` | PASS |
| `S3_project_create_sqlite3` | `184.29` | `191.20` | `+6.91 ms` (1-rep I/O) | `43.51 MiB` | PASS |
| `S3_project_analyze_sqlite3_64` | `920.26` | `983.00` | `+62.74 ms` (1-rep I/O) | `60.35 MiB` | PASS |
| **`S4_xref_libnode108_46mb`** | `1,915.44` | **`460.85`** | **4.16x faster** | `190.08 MiB` | `<= 500 ms` PASS |
| `S4_xref_libz3_23mb` | `1,192.06` | **`188.70`** | **6.32x faster** | `81.59 MiB` | PASS |
| `S4_xref_python311_6mb` | `366.53` | **`191.99`** | **1.91x faster** | `47.13 MiB` | PASS |
| `S5_structs_libsqlite3_1.4mb` | `2,205.57` | **`1,854.31`** | **1.19x faster** | `313.94 MiB` | PASS |
| **`S5_determinism_sha256_match`** | `true` | **`true`** | Deterministic | — | PASS |

---

## 4. Root-Cause Fixes & Optimizations Applied

### 4.1 Precision, ABI & HLIL Structuring (`yaklang/yaklang` `common/yak/reify`)
- **ARM64 Stripped Callback & Function Boundary Recall (`loader/arch/arm64/boundaries.go`)**: Added `addCodePointerTargets` to scan `ADRP+ADD` / pointer pairs targeting internal unattributed functions (raising stripped `arm64_pe` user-function recall from `23/24` to `24/24`).
- **Universal Mach-O Architecture Override (`loader/fileformat/macho/macho.go`)**: Propagated `core.TargetOverrides` (`--arch amd64` / `arm64` / etc.) into `openMachO` -> `selectFatArch` (`normalizeRequestedMachOCPU`) so fat binaries honor requested slices.
- **Unconditional Full ModeSource Optimization Pipeline (`reify.go`, `stream.go`)**: Enabled `WithLivenessPrune(true)`, `WithSimplifyPhis(true)`, and `WithNativeSelect(true)` unconditionally for `ModeSource`, removing partial large-function bypasses while keeping `fla15000` below `1.8s`.
- **Win64 Float/XMM Call Capture & Zero-Idiom Consistency (`core/lowir2ssa/lowir2ssa.go`)**:
  - Added `analyzeFunctionFloatABI` / `internalWin64FloatMask` / `internalSysVFloatOnly` / `internalSysVMixedFloatMask` and per-block `xmmArguments` bitmask tracking.
  - Added `zeroIdiomDeadReads` in pre-pass `analyzeEntryIntArgs` and `estimateFunctionArity` to mirror `pass.foldZeroIdioms` (`xor edx, edx`, `sub r, r`), eliminating ABI mismatches when a Win64 float callee zeroes an unused scratch register before reading `xmm1` (`sem_div_shift_nan` `2048`).
- **Structured C Control Flow & Noreturn Coverage (`core/ssa2source/csource/structure_c.go`, `core/ssa2source/structure.go`, `jump_table.go`)**: Added structured C loop/conditional/switch/`else if` emission (`cStructurer`), expanded Windows/POSIX noreturn symbol recognition (`ExitProcess`, `__fastfail`, `_assert`, etc.), and eliminated unused local/frame declarations and dead trailing returns.
- **Win32/POSIX Symbol & Thunk Normalization (`core/symbol/funcdefs/{funcdefs.go,win32.go,posix.go}`)**: Added `normalizeSymbolName` for `__imp_`/`_imp__`/`imp.`/`DLL!` prefixes, ELF `@GLIBC_` versions, and stdcall `@N` suffixes, resolving `VirtualFree` (3 args) and zero-argument `void` prototypes.
- **Deterministic LowIR Merge (`callees.go`)**: Cloned instruction slices cleanly during `mergeLowIR` to prevent shared slice aliasing and preserve output determinism.

### 4.2 Speed & Allocation Optimizations (`yaklang/yaklang` `common/yak/reify`, `common/yak/ssa`)
- **Xref Parallelism & Fast x86 Decoder (`core/xref/xref.go`, `loader/arch/internal/x86/xref.go`, `internal/backend/native/native.go`)**: Overlap boundary discovery with parallel chunked xref scanning, avoid full-region buffer copies when `RawSlice()` is available, use lightweight `inspectArtifact(..., lite)` when relocations/GOT are not requested, and speed `x86` vector-prefix decoding (`S4_xref_libnode108_46mb`: `1915 ms -> 460.85 ms`).
- **Dense Indexed LowIR->SSA & Euler Tour Dominance (`core/lowir2ssa/`, `core/lowir2ssa/phi_opt.go`, `core/lowir2ssa/pass/dce.go`, `core/frame.go`)**:
  - Replaced hot per-instruction/per-value map lookups with dense `valSlots []ssa.Value` and `blockSlots []denseBlockState` arrays, `uint32`/`uint8` bitmasks for `arguments`/`xmmArguments` (removing `defer` closure allocations per block), and zero-alloc `asciiLower` / `asciiTrimLower` / `switch`-based `x86Alias`.
  - Added Euler-tour `O(1)` SSA dominance queries (`buildSSABlockEuler`), batched `rewriteMachineRefs` to a single pass, and used dense index arrays in `phi_opt.go` and `pass/dce.go`.
- **Single-Pass Emitter & Buffer Reuse (`core/ssa2source/csource/emit_ssa.go`, `structure_c.go`, `model.go`, `ssa/ssa_predefined.go`)**:
  - Replaced reflection-based `!utils.IsNil(typ)` in hot `ssa.(*anValue).GetType()`/`lookupTypeById()` paths with direct `typ != nil` checks.
  - Added `lookupPredIndex`, dense `recoveredDense`, shared SSA value/instruction lookup slots, cached primitive `*CType` singletons, and `bytes.Buffer` statement formatting reuse in `cStructurer.stmtTmp`.
  - Added dense `addrFlags`/`insSizeAt` decoding fast path in `loader/arch/internal/x86/decode.go` for `total <= 16 MiB`.

### 4.3 CLI, Schema, Compiler Attribution & Harness (`yaklang/reify`)
- **Compiler Attribution (`internal/backend/native/debugfile.go`, `schema/schema.go`)**: Added `Report.Compiler` with stripped ELF GNU/glibc detection, PE linker version heuristics (`Clang (LLVM-MinGW / LLD)` vs GNU ld vs MSVC), Go runtime `gc` attribution, and `.rodata`/`.text` signature scanning for Rust/C toolchains.
- **Standalone Dependency Hygiene (`internal/cli/cli.go`, `go.mod`)**: Updated `github.com/yaklang/urfavecli` import for clean builds against pinned `yaklang/yaklang` without `replace` directives.

---

## 5. Observed HLIL Samples from Post-Fix Evaluation

### 5.1 Fixed Win64 XMM Argument Capture (`sem_div_shift_nan_pe64_stripped.exe`, `l2_a58d707dd3.c`)

`reify_sub_0x140001500` receives `(double p0, double p1)` (`xmm0`, `xmm1`) even after `xor edx, edx` and `xor r8d, r8d` in its entry block, and both call sites now pass the live `xmm1` / `0.0` arguments (`SEM=423283:789abcde01111111:257:2048`):

```c
    v54 = (double)((*(double *)(uintptr_t)(__reify_data_0 + 144)));  /* table 0x140003090 .rdata */
    v57 = (uint64_t)(reify_sub_0x140001500((double)(v52), (double)(v54)));
    { double __reify_lv = 0; memcpy((void *)&__reify_lv, (const void *)&(slot_28), 8); v58 = (double)(__reify_lv); }
    v60 = (uint64_t)(reify_sub_0x140001500((double)(v58), (double)(0.0)));
```

### 5.2 Structured Switch Statement (`cfg_switch32_nested_pe64_stripped.exe`, `l2_5606154d23.c`)

```c
    switch ((uint64_t)((uint64_t)((((uint64_t)((uint32_t)(p0))) & ((uint64_t)(0x1fULL)))))) {
    case 0ULL:
        ...
        return (uint64_t)(v1136);
    case 1ULL:
        ...
        return (uint64_t)(v1153);
}
```

### 5.3 Ternary `?:`, `else if`, and `while (1)` Recovery (`cfg_cmov_branchless_pe64_stripped.exe`, `l2_8f4e291644.c`)

```c
    v330 = (uint64_t)(((v329) ? ((uint64_t)(v317)) : ((uint64_t)(v319))));
    return (uint64_t)(v330);
```

```c
    if (v465) {
        ...
        return (uint64_t)(v481);
    } else if (((uint32_t)(p1) != 0x2ULL)) {
        v435 = (uint64_t)(v449);
        goto L_b20_9;
    } else {
        if (0) {
            v437 = (struct recovered_0x8 *)((uint64_t)(uintptr_t)(__reify_data_0 + 1320));  /* table 0x140003528 .rdata */
            while (1) {
```
