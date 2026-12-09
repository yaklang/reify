# Changelog

## Unreleased

### Changed

- Module path is `github.com/yaklang/reify`; imports and release ldflags follow.
- Removed the absolute local `replace` directives. Pinned `github.com/yaklang/yaklang`
  to commit `59afbba890e6` (latest tag lacks `core/structrecover`) and
  `github.com/yaklang/javajive` to `v1.3.1`. CI now runs the Go test job without
  backend repository variables.
- README is bilingual and uses the new SVG logo in `assets/logo.svg`.
- Added the lazy loading, background job and cache design in
  `docs/AI-RE-DESIGN.md`.

### Added

- Draft CI and release workflows. CI requires `YAKLANG_REF` and
  `JAVAJIVE_REF` repository variables; release creates a draft release and
  publishes `install.sh` beside the archives.
- The reify skill now has a runtime preflight: `npx skills add` installs
  `skills/reify/SKILL.md` only, so the CLI binary must already be on `PATH`.
  The docs and site state this explicitly; platform binaries are not copied
  into the skill folder.
- Contract examples for `detect`, `index`, `show`, `lift`, `search`, `evidence`
  and `program` in both READMEs.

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
