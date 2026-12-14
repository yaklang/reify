# Changelog

## Unreleased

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
