# Changelog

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
- Public facade package `github.com/wlingze/reify`.
- Data schema, sample index, full reports, collection and build-matrix scripts.
- Bilingual README, AI-native design, architecture, inventory, support matrix,
  distribution and release docs.
- Release workflow, install script, build baseline with sha256.

### Known limits

- Build requires cgo (PCRE2 via yaklang `common/utils/memedit`).
- `structs` is whole-program and can take minutes on large binaries.
- No PDB, CIL/.NET, APK/DEX, xref, diff or persistent index.
- Darwin and Windows arm64 builds are not verified locally.
