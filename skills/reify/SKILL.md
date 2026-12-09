---
name: reify
description: Inspect native binaries (ELF/PE/Mach-O/COFF/ar) and Java bytecode (.class/.jar/.war) through the reify CLI or MCP server. Use for format/arch/language detection, symbol and function indexes, struct/stack layout recovery, disassembly, lift to LowIR/SSAIR/pseudo-C, and Java class listing or single-class decompilation. Prefer this over ad-hoc objdump/readelf when the answer must be structured JSON for an agent. Requires the reify binary on PATH.
allowed-tools: Bash(reify:*) Read
---

# reify

Use `reify` when you need a **structured** answer about a binary or a Java
archive. It is an orchestrator: native parsing comes from yaklang reify, Java
from javajive. Every command returns the same JSON envelope.

## Runtime check
Run `reify version` first. If missing, stop and ask the user to install the
release binary or put a local build on `PATH`; do not build or download.

## Choose the entry point

1. If an MCP server named `reify` is available, use it. Tool names:
   `reify_detect`, `reify_structs`, `reify_lift`, `reify_java`,
   `reify_disasm`.
2. Otherwise run the CLI with `--json`.
3. Do not call `objdump`, `readelf`, `javap`, or `jd-cli` first; reify already
   wraps the relevant parsers and returns stable fields.

## Start here

```bash
reify detect "$FILE" --json
```

Read:

- `kind`: `native`, `java`, `unknown`.
- `format`: `elf`, `pe`, `macho`, `coff`, `archive`, `mz`, `jar`, `class`,
  `directory`.
- `arch`, `bits`, `language`.
- `stats.symbols_total`, `stats.functions_total`.
- `error.code` if `ok=false`.

`detect` is cheap. Do not start with `structs` or a full `lift`.

## Native binaries

### Layouts

```bash
reify structs "$FILE" --json --max-structs 20
```

- Expensive: lifts the whole program to SSA. `/bin/ls` took about 5 minutes on a
  32-core machine. Pass `--timeout 20m` or more for large files, or narrow with
  `--max-structs` (output only; recovery still runs whole-program).
- JSON: `structs[]` with `id`, `name`, `size`, `fields[]` (`offset`, `size`,
  `kind`, `name`, `hits`), `members`, `hits`, `confidence`; `stack[]` for
  frame-relative aggregates.
- Select one: `--struct struct_4` or `--struct struct:struct_4`.
- Table columns match yaklang: `STRUCT SIZE FIELDS MEMBERS HITS CONFIDENCE`.
- If `structs` is empty, read `diagnostics`; the binary may be stripped or use
  indirect access only. Do not assume "no structs" means "no code".

### One function, not the whole binary

```bash
reify lift "$FILE" --mode ssair --func NAME --json
reify lift "$FILE" --mode source --func NAME --json
reify disasm "$FILE" --func NAME --json
reify disasm "$FILE" --address 0x2590 --size 48 --json
```

- Modes: `asm`, `lowir`, `ssair`, `source`, `all`. Default for CLI is `asm`;
  MCP default is `ssair`.
- `--func` and `--address` are mutually exclusive; `--address` requires
  `--size`.
- Use `detect` first to get names/addresses. `functions[].id` is `fn:0x...:name`.
- `source` is pseudo-C reconstructed from SSA, not original source.

### Save large output

```bash
reify lift "$FILE" --mode all --func NAME --detail summary --save /mnt/data/tmp/lift.json
```

`--save` writes the full report before `--detail` trims stdout. Use it when the
result is large; then read the file with your file tools.

## Java

```bash
reify java "$JAR" --json --max-classes 20
reify java "$JAR" --class a.b.C --source --json
reify java "$CLASS_FILE" --json
```

- `java.classes[]` has `id` (`class:<internal/name>`), `name`, `super`,
  `access_flags`, `fields[]`, `methods[]`, `field_count`, `method_count`.
- `--source` needs exactly one selected class. Without `--class`, pass
  `--max-classes 1` only if you really want the first class.
- `--offset` pages through classes together with `--max-classes`.
- Nested jars and `META-INF/versions/` entries are skipped.

## Output rules

- Always branch on `ok` and `error.code`, never on error text.
- `truncated[]` lists sections removed by `summary` or limits. `stats` keeps the
  counts. Do not treat a truncated array as empty.
- IDs are stable handles: `sym:`, `fn:`, `struct:`, `stack:`, `class:`.
- `--detail summary` is the token-friendly choice. MCP defaults to it. It drops
  `symbols`, `functions`, `stack`, rendered text and Java members; it keeps
  formats, counts, struct layouts, diagnostics and errors.
- `--deterministic` clears timing fields so two runs can be compared byte for
  byte. Without it, `stats.elapsed_ms` varies.

## Error handling

| `error.code` | What to do |
| --- | --- |
| `input_not_found` | Check the path. Do not retry. |
| `unsupported_input` | Wrong backend or format. Read `kind`/`format`; do not guess. |
| `timeout` | Narrow the request (`--func`, `--max-*`) or raise `--timeout`/`timeout_seconds`. |
| `backend_failed` | Read `diagnostics[].message`. Retry once only if transient. |
| `class_not_found` | List classes without `--source`, then select one. |
| `usage_error` | Fix flags. Do not retry unchanged. |

Exit codes: 0 ok, 1 internal, 2 usage, 3 input not found, 4 unsupported, 5
backend/class, 6 timeout.

## MCP calls

If your client exposes tools, call them directly with JSON arguments:

```json
{"name":"reify_detect","arguments":{"path":"/bin/ls","detail":"summary"}}
{"name":"reify_structs","arguments":{"path":"/bin/ls","max_structs":5,"detail":"summary","timeout_seconds":900}}
{"name":"reify_lift","arguments":{"path":"/bin/ls","mode":"ssair","function":"main","detail":"full"}}
{"name":"reify_java","arguments":{"path":"/app.jar","class":"a.b.C","source":true,"detail":"full"}}
```

Every result has `structuredContent` (the object) and `content[0].text` (the
same JSON). If `isError=true`, `structuredContent.error.code` is still present;
read it before giving up.

## Budget guidance

- `detect`: seconds, a few KB with `summary`.
- `structs`: minutes for a 100 KB binary; can be 30+ minutes for multi-MB
  binaries. Prefer `max_structs`, and never run it repeatedly for the same file
  without saving the report.
- `lift --mode all` on a whole binary: large. Prefer `--func` + `--save`.
- `java`: fast for class listing; `--source` decompiles one class.

## What reify does not do

- No PDB, CIL/.NET, APK/DEX.
- No call graph or xref yet.
- No diff.
- No persistent index/cache yet; `structs` always re-lifts.
- No deobfuscation or unpacking.

Report these as limitations instead of inventing results.
