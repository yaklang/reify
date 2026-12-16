# Changelog

## Unreleased

## v0.4.0 - 2026-12-16

### Added

- **Bare-metal firmware loading (`raw`, `ihex`, `srec` + Cortex-M)**: Added Raw Binary, Intel HEX, and Motorola S-Record loaders with unified CLI/MCP flags (`--loader`, `--arch`, `--bits`, `--endian`, `--base-addr`), checksum/overlap/overflow/truncation validation, and ARM Cortex-M vector-table / Thumb-mode boundary recovery (`internal/cli/firmware_test.go`).
- **Full `.NET CIL` method-body decompilation & L2 recompile proof (`internal/backend/dotnet/cil_decompile.go`)**: Added ECMA-335 Tiny/Fat IL method body decoding, evaluation-stack SSA IR, generics (`MethodSpec`/`TypeSpec`/`GenericParam` with `MVAR` substitution), checked overflow (`add.ovf`/`sub.ovf`), structured `try`/`catch`/`finally` lowering, and C# source emission verified end-to-end via `.NET` SDK compile → decompile → recompile & execute (`TestCILRealDotNetCompileDecompileRecompileL2`).
- **P0 VM / kernel targets (`eBPF`, `sBPF`, `WebAssembly Core`)**: Added isolated RFC 9669 `eBPF` vs Solana `sBPF` ELF dialect decoders/lifters and `WebAssembly Core 1.0` binary loader + operand-stack / structured control-flow lifter with CLI/MCP parity and L2 Clang verification (`internal/cli/p0_targets_test.go`).
- **P1 & P2 embedded & VLIW DSP architectures (+9 targets, 13 → 24 registered architecture parsers, 6 → 10 format loaders)**: Added `Xtensa` (ESP8266/ESP32/S2/S3), `TriCore` (TC1.6/TC1.8), `sw_64`, `C-SKY V2`, `V850`/`RH850`, `ARCv2`, `PowerPC VLE` (`SHF_PPC_VLE` / `--arch ppc-vle`), `Hexagon` (QDSP6 VLIW parallel read-before-write packets), and `TMS320C6x` (TI VLIW DSP `p-bit` execute packets & dual `A`/`B` register files) with CLI/MCP parity and deterministic SHA-256 verification (`internal/cli/p1_p2_targets_test.go`), plus an updated 5-layer capability matrix in `docs/SUPPORT.md`.
- **Advanced native semantic & EH recovery (`G16`–`G20`, `yaklang/yaklang#5718`)**: Added reachable-CFG instruction boundary recovery (overlapping/obfuscated x86), cold-split `.text.unlikely` CFG merging, `setjmp`/`longjmp` control-flow preservation, C++ Itanium EH (LSDA + landing pads + RAII destructor ordering), opaque predicate folding, and contiguous stack-store `memset`/`memcpy` coalescing.

### Changed

- Upgraded `github.com/yaklang/yaklang` to merged `main` commit `e70c0b5dea47` (`v1.4.9-beta9.0.20261215065909-e70c0b5dea47`, PR #5718) and `github.com/yaklang/javajive` to `v1.4.1` (Stage B `-69.2%` to `-71.7%` peak RSS overhaul, `379` verified artifacts / `1.60M` classes / `72/72` runtime oracles, Java 22–24 classfiles).
- **Bounded `detect` streaming & zero-DOM direct JSON encoding (`G01`)**: Aligned default CLI and MCP `reify_detect` function/relocation cap to `4096` (`--limit -1` for unlimited) and eliminated 4× `Marshal`/`Unmarshal` `map[string]any` round-trips, cutting `46 MB libnode.so.108` `detect` latency to sub-second.
- **SSA & C emitter scalability (`G02`)**: Replaced hot per-function `map[int64]` tables with dense slices, added `O(log N)` binary-search overlap detection and reachable call-graph pruning in `--self-contained`, cutting `fla-15000` full `--no-cache` C lift from `3.37 s` (v0.2.0) to `~1.4–1.5 s`.
- Refreshed `data/index.json`, `data/reports/`, `data/schema.json`, bilingual READMEs, engineering docs, and the `reify.yaklang.com` showcase for `v0.4.0`.

### Fixed

- **x86/x86_64 & cross-ISA semantics (`G04`–`G12`)**: Fixed signed division/modulo with negative constants, hardware shift-count masking (eliminating C11 UB), 128-bit `DIV`/`IDIV` high-word (`RDX`/`EDX`/`DX`/`AH`) semantics, PIE/No-PIE computed-goto dispatch with Phi preservation, SSE2 `UCOMISS`/`UCOMISD` unordered NaN parity, VLA/`alloca` dynamic stack frames, `ET_REL` `.rela.rodata`/vtable/anonymous `STT_SECTION` relocations (`34/34` in `switch32.o`, `3/3` in `vtable.o`), ARM64/ARM PIE `ADRP+LDR` & static musl entry recovery, Thumb-2 `LSB=1` stripping, Mach-O fat `--arch` slice selection, and cross-ISA Linux syscall shims (`arm64`/`riscv`/`loong64`/`arm`/`mips`/`s390x`/`x86`).
- **JVM nested Deflate WAR & `BOOT-INF/classes` precedence (`G03`)**: Preserved nested Deflate decompression budget diagnostics without silent truncation and prioritized `BOOT-INF/classes` over shadowed `BOOT-INF/lib/*.jar` classes.
- Fixed `go.mod` `yaklang` pin to point to the merged `main` commit (`e70c0b5dea47`) instead of the pre-merge PR branch SHA, restoring clean `go test`/`go build` and GitHub Actions CI on `main`.

## v0.3.0 - 2026-12-14

### Added

- **Lazy Fat-JAR / standalone DEX indexing**: Deferred nested archive expansion and added standalone Dalvik `.dex` magic/indexing support (`internal/backend/java`).
- **ELF `.note.gnu.build-id` debug symbol lookup**: Added Build-ID external debug file discovery alongside `.gnu_debuglink` (`internal/backend/native/debugfile.go`).

### Changed

- Upgraded `github.com/yaklang/yaklang` (PR #5717, `a7fafadb0d7e`) and `github.com/yaklang/javajive` (PR #47) with cache-key parity improvements (`internal/service/cache.go`).

### Fixed

- Fixed zero-address JSON serialization parity (`schema/schema.go`), unlimited limit handling in `fillRelocations`, and glibc/darwin CRT shim guards for wide subfield stack accesses.

## v0.2.0 - 2026-12-14

### Added

- **Cross-architecture QEMU differential CI (`scripts/cross-arch-diff.sh`, `.github/workflows/cross-arch-diff.yml`)**: Automated per-PR differential validation across 8 Linux architectures (`amd64`, `386`, `arm64`, `arm`, `riscv64`, `mips64el`, `ppc64le`, `s390x`) covering CRC32, Adler32, 32-case switch jump tables, and ChaCha20 quarter-round kernels.
- **Native self-contained lifting & jump-table CFG materialization**: Automatic `entry_report.main` / `e_entry` root selection and non-static `main` bridge emission for stripped `--self-contained` binaries; LowIR jump-table recovery merged into `disasm --jump-tables` with non-indexed IAT/PLT thunk filtering.
- **JVM enterprise archives & defensive diagnostics (`javajive` v1.4+)**: Same-unit inner-class / Nestmate / Record / Sealed / `$SwitchMap$` enum-switch inlining for clean `javac` recompilation; structured `crossing_exception_handlers` diagnostics with degraded source comments and `partial: true`; JEP 238 Multi-Release JAR indexing with `--jdk-version` override; recursive in-memory `BOOT-INF/lib/*.jar` (Spring Boot) and `WEB-INF/lib/*.jar` (WAR) indexing; APK/DEX/JMOD support.
- **.NET ECMA-335 metadata backend (`internal/backend/dotnet`)**: High-throughput CLI/.NET assembly parsing with sliced symbol construction and direct typed JSON fast path (70k+ method assemblies in ~502 ms, verified byte-identical to the DOM projection path).
- **Cross-architecture stripped boundary recovery & compiler attribution**: Big-endian `.eh_frame` CIE/FDE and ELF build-id/debuglink fixes; `.ARM.exidx`, ELFv1 `.opd`, Mach-O 2-pass `__TEXT`/`__eh_frame`, DOS16 MZ `CS:IP`, RISC-V RVC, ARM/Thumb mixed-mode, PE32/x86_16 boundary recovery; PE Rich Header + COFF/Mach-O compiler attribution; stripped Rust detection.
- **Async cancellable MCP Server & observability**: Non-blocking stdio reader/worker dispatch with canonical numeric JSON-RPC request IDs, true `notifications/cancelled` execution cancellation, sub-millisecond concurrent `ping`, and opt-in `REIFY_CPUPROFILE` / `REIFY_MEMPROFILE` hooks.

### Changed

- Upgraded `github.com/yaklang/yaklang` to merged `main` commit `e804854d04b9` (PR #5715) and `github.com/yaklang/javajive` to merged `main` commit `a7fd6fffc1f5` (PR #46).
- Eliminated `csource` lock contention, O(N^2) `declaredType` scans, and redundant source-map/regex allocations (`fla_cmptree_15000` render CPU reduced by 65.0%), added `WithSkipSourceMap`, per-function type-inference caching, and non-mutating path-compressing union-find in `structrecover`.
- Enforced bounded memory/decompression/response budgets across MCP (`16 MiB` message cap), Java (`16 MiB`/class + `256 MiB` cumulative archive budget), `ArtifactCache` (`512 MiB` weight + idle TTL), `table` / `dump`, and `batch` / `gojq` (`--timeout` cancellation).
- Surfaced explicit `functions_paged` diagnostics and clearer `--limit -1` truncation hints, explicit errors on ambiguous `--class SimpleName` matches, and usage errors on unknown CLI flags.

### Fixed

- Fixed UBSan/ASan traps on lifted stripped C binaries (narrow stack slot aliasing, negative-offset stack frame sizing, null-base constant dereferences, pointer arithmetic, scalar/struct assignment mismatches, and CRT prototype collisions — 19/19 stripped kernels pass `clang -O1 -fsanitize=undefined,address` with exact SHA-256 I/O equivalence).
- Fixed CLI/MCP `disasm` paging and `stats.output_bytes` parity in the direct JSON fast path.
- Fixed nil `flagSet` panics in `urfavecli`, context cancellation propagation in `Structs` and `artifact_cache`, and big-endian ELF metadata reads.

## v0.1.0 - 2026-12-07

### Added

- CLI: `detect`, `structs`, `lift`, `disasm`, `java`, `mcp`, `version`.
- MCP stdio server with `reify_detect`, `reify_structs`, `reify_lift`,
  `reify_java`, `reify_disasm`; every tool returns `structuredContent` and a
  stable `error.code`.
- Unified JSON envelope (`schema_version: 1`) with stable IDs (`sym:`, `fn:`,
  `struct:`, `stack:`, `class:`).
- `--detail=summary|full`, `--save`, `--deterministic`, `--max-*`, `--offset`.
- Native backend: yaklang reify (ELF/PE/Mach-O/COFF/ar/MZ) with struct and stack
  recovery, disassembly, LowIR, SSAIR and pseudo-C.
- Java backend: javajive class listing and single-class decompilation.
- Public facade package `github.com/yaklang/reify`.
- Data schema, sample index, full reports, collection and build-matrix scripts.
- Bilingual README, AI-native design, architecture, inventory, support matrix,
  distribution and release docs.
- Release workflow, install script, build baseline with sha256.

### Known limits

- Build requires cgo (PCRE2 via yaklang `common/utils/memedit`).
- `structs` is whole-program and can take minutes on large binaries.
- No PDB, CIL/.NET, APK/DEX, xref, diff or persistent index.
- Darwin and Windows arm64 builds are not verified locally.
