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
   `reify_disasm`, `reify_functions`, `reify_sections`, `reify_xref`,
   `reify_extract`.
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

### Recon order

1. `detect` — format, symbols, sections count.
2. `functions` — recovered boundaries, including `.eh_frame` on stripped ELF.
3. `sections` — vaddr to file offset, executable permission.
4. `xref` — who references a string or a function.
5. `lift --func` or `disasm --func` — one function.
6. `extract` — decode a typed value at one address.
7. `constants` — search a string or numeric constant across sections.
8. `constrefs` — references to a constant address (same xref output).
9. `relocs`, `dynamic`, `strings`, `dump`, `addr2line` — the objdump/readelf/strings surface.

```bash
reify functions "$FILE" --filter main --json
reify functions "$FILE" --limit 0 --json          # every boundary
reify sections "$FILE" --exec --json
reify xref "$FILE" --address 0x13b5658 --json
reify extract "$FILE" --addr 0x13b5658 --kind string_c --json
reify constants "$FILE" --value 'Basic realm' --kind string_c --substring --json
reify constrefs "$FILE" --address 0x13b5658 --progress=false --json
reify relocs "$FILE" --limit 5 --json
reify dynamic "$FILE" --json
reify strings "$FILE" --min-len 8 --limit 20 --json
reify dump "$FILE" --section .rodata --json
reify addr2line "$FILE" --addr 0x4b63e0 --json
```

Every command accepts `--fields a,b`, `--filter key=value` (repeatable),
`--sort field[:desc]`, `--limit/--offset`, `--jq EXPR` and
`--format json|table|text`. `--loader` selects the native loader; `--format`
selects output. `--jq` uses the real gojq engine.

- `functions[]` carries `address`, `size`, `source` (`symbol`, `eh_frame`,
  `function_start`, `init_array`, `plt`, `entry`, `call_target`, `scan`) and
  `trusted`. A stripped ELF can report tens of thousands; use `--filter`,
  `--limit` (default 200, `0`/`-1` means all) and `--offset`.
- `sections[]` fields: `name`, `vaddr`, `offset`, `file_size`, `memory_size`,
  `flags`, `executable`, `writable`, `file_backed`. Use `executable` instead of
  guessing from flags.
- `xrefs[]` fields: `from_address` (alias `from`), `to`, `ref_type`, `kind`,
  `instruction`, `bytes`, `section`, `function`, `function_name`, `confidence`. `confidence=exact` only for direct call/jump;
  RIP-relative data references are `heuristic`.
- `extract.extract` (JSON key `extract`) has `address`, `file_offset`, `kind`,
  `size`, `section`, `source`, `encoding`, `raw_bytes`, `string_value`,
  `uint_value`, `int_value`, `float_value`, `pointer_value`,
  `resolved_address`, `truncated`, `error`. Address errors use `E_ADDR_UNMAPPED`,
  `E_ADDR_OUT_OF_RANGE`, `E_TRUNCATED`, `E_SIZE_REQUIRED`, `E_UNKNOWN_KIND`.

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
- Use `detect`/`functions` first to get names/addresses. `functions[].id` is
  `fn:0x...:name`.
- A `--func sub_0x...` hit can come from a scan hint. By default its range is
  extended to the next trusted boundary, capped at 4 KiB, and a
  `boundary-extension-capped` diagnostic is written. Use `--strict-boundary` to
  keep the scanned size, or `--address --size` for an explicit range.
- `--section NAME` selects one executable section.
- `--callers`, `--callees`, `--class-scope`, `--class-scope-limit` widen a
  function lift.
- `source` is pseudo-C reconstructed from SSA, not original source. Data
  sections are inlined by default; `--data external --save report.json` writes
  `<save>.data/*.bin` and leaves `extern uint8_t ...` declarations.
- `--detail body` keeps rendered text and drops indexes. Use it for `lift` and
  `disasm`; `summary` drops the text too.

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
- MCP defaults: `detect`/`structs` use `summary`; `lift`/`disasm` use `body`;
  `functions`/`sections`/`xref`/`extract` use `full`.
- `--detail body` keeps `disassembly`/`lowir`/`ssair`/`source` and drops
  `symbols`, `functions`, `structs`, `stack`, `sections`.
- `--detail summary` also drops rendered text. Do not use it when you need the
  pseudo-C body.
- `--max-symbols -1` removes the symbol cap; `--symbols-offset` pages.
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
{"name":"reify_functions","arguments":{"path":"/bin/ls","filter":"main","limit":20}}
{"name":"reify_sections","arguments":{"path":"/bin/ls","exec":true}}
{"name":"reify_xref","arguments":{"path":"/bin/ls","addresses":["0x2590"]}}
{"name":"reify_extract","arguments":{"path":"/bin/ls","address":"0x2590","kind":"string_c"}}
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
- No full call graph; `--callers`/`--callees` expand one level only. `xref`
  reports direct references, not indirect jumps or GOT-mediated calls.
- No diff.
- No persistent index/cache yet; `structs` always re-lifts.
- No deobfuscation or unpacking.

Report these as limitations instead of inventing results.
