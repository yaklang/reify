---
name: reify
description: Inspect native binaries (ELF/PE/Mach-O/COFF/ar) and Java bytecode (.class/.jar/.war) through the reify CLI or MCP server. Use for format/arch/language detection, symbols, functions, sections, xref, constants, string pools, relocations, dynamic dependencies, section dumps, DWARF addr2line, struct/stack recovery, disassembly, lift to LowIR/SSAIR/pseudo-C, and Java class listing or single-class decompilation. Prefer reify for this work, but you may use other system tools when they are a better fit. The goal is to test whether reify can complete the job; it is not a restriction on the agent. Requires the reify binary on PATH.
allowed-tools: Bash(reify:*) Read
---

# reify

`reify` returns structured JSON about a binary or Java archive. Native parsing
comes from yaklang reify; Java comes from javajive. Every command uses one
envelope.

## Runtime check

```bash
reify version
```

If `reify` is missing, stop and ask the user to install it. Do not build or
download it yourself.

## Prefer reify, but stay free to use other tools

Start with reify because it returns one schema for these facts. If another tool
is clearer or reify lacks a capability, use it. Do not spend time re-parsing a
format when reify already answers the question.

| Need | Command |
| --- | --- |
| format, arch, language, entry | `reify detect` |
| symbols, dynamic symbols, demangled names | `reify symbols`, `reify dynamic` |
| function boundaries | `reify functions` |
| sections and permissions | `reify sections` |
| relocations | `reify relocs` |
| who references an address | `reify xref` |
| merged function + section + symbols + xrefs + asm | `reify explain` |
| string or numeric constant | `reify constants` |
| references to a constant address | `reify xref` (same command) |
| printable string pool | `reify strings` |
| raw section or range | `reify dump` |
| source file and line | `reify addr2line` |
| one function body | `reify lift`, `reify disasm`, `reify source` |
| one typed value | `reify extract` |
| struct/stack layout | `reify structs` |

`jq` may post-process JSON when a one-off query is awkward, but every command
already has `--fields`, `--filter`, `--sort` and `--jq`.

## Choose the entry point

1. If an MCP server named `reify` is available, use it. Current tools:
   `reify_detect`, `reify_structs`, `reify_lift`, `reify_source`,
   `reify_java`, `reify_symbols`, `reify_functions`, `reify_sections`,
   `reify_relocs`, `reify_dynamic`, `reify_strings`, `reify_dump`,
   `reify_addr2line`, `reify_constants`, `reify_xref`, `reify_explain`,
   `reify_extract`, `reify_disasm`.
2. Otherwise use the CLI with `--json`.
3. Start with `detect`; never start with `structs` or a whole-binary lift.

## Workflow by task

### 1. Identify the target

```bash
reify detect "$FILE" --json
reify detect "$FILE" --detail summary --max-symbols 0 --json
```

Read `kind`, `format`, `arch`, `bits`, `language`, `stats`, and `error.code`.
`detect` is cheap. `--detail summary` drops symbols and rendered indexes.

### 2. Find the main function or an address

```bash
reify functions "$FILE" --filter main --limit 20 --json
reify functions "$FILE" --limit -1 --fields address,name,size,source --format table
reify symbols "$FILE" --filter main --fields address,kind,name,demangled --format table
```

- `functions[]` has `address`, `size`, `source` (`symbol`, `eh_frame`,
  `function_start`, `init_array`, `plt`, `entry`, `call_target`, `scan`) and
  `trusted`.
- A stripped ELF can report tens of thousands of boundaries. Page with
  `--limit`/`--offset`; `-1` means all.
- `symbols[]` has `address`, `size`, `kind`, `imported`, `dynamic`, `library`,
  and `demangled` for Itanium C++ names.

### 3. Find a string or constant

```bash
reify strings "$FILE" --min-len 8 --section .rodata --limit 20 --json
reify strings "$FILE" --min-len 8 --filter 'value contains password' --json
reify constants "$FILE" --value 'Basic realm' --kind string_c --substring --json
reify constants "$FILE" --value 0x69736142 --kind u32 --json
reify constants "$FILE" --value deadbeef --kind bytes --section .rodata --json
```

`constants` reuses the extract kinds: `string_c`, `string_fixed`, `bytes`,
`u8`/`u16`/`u32`/`u64`, `i8`/`i16`/`i32`/`i64`, `f32`, `f64`, `ptr`,
`cstr_ptr`.

Exact match is the default; `--substring` switches. String encodings:
`utf8`, `ascii`, `utf16le`, `utf16be`. `--case-sensitive` defaults true.

Each match has `address`, `file_offset`, `section`, `kind`, `size`, `preview`,
`raw_hex`, `raw_bytes`, `raw_truncated`, `same_value_group`, and
`same_value_count`.

### 4. Find who references an address

```bash
reify xref "$FILE" --address 0x13b5658 --json
reify explain "$FILE" --addr 0x13b5658 --json
reify xref "$FILE" --address 0x13b5658 --progress=false --json
reify xref "$FILE" --address 0x32d268 --fields from_address,ref_type,function_name,instruction --format table
```

`xref` scans instructions, relocations, GOT/PLT slots and data pointers by
default. Use `--sources insn,reloc,got,data` to narrow the scan. Fields:

- `from_address` (alias `from`), `to`
- `function_address`, `function_name` (demangled when possible)
- `instruction`, `bytes`, `size`
- `ref_type`: `absolute`, `rip_relative`, `reloc`, `got_plt`, `data_pointer`
- `section`, `confidence`

Progress goes to stderr by default. Long scans print phase, done/total,
function count, refs and elapsed time. Disable with `--progress=false`.

### 5. Read one function

```bash
reify lift "$FILE" --func main --mode lowir --json
reify lift "$FILE" --func main --mode source --detail body --json
reify source "$FILE" --func main --detail body --json
reify source "$FILE" --func main --data external --save report.json
reify disasm "$FILE" --func main --json
reify disasm "$FILE" --address 0x401000 --size 48 --json
```

- `--func` parses **one** function. `--callees`, `--callers` and
  `--class-scope` add `related_functions[]` metadata only; they do not parse
  another body.
- `--func` and `--address` are mutually exclusive; `--address` needs `--size`.
- Modes: `asm`, `lowir`, `ssair`, `source`, `all`.
- Heuristic boundaries are extended to the next trusted start, capped at 4 KiB.
  `--strict-boundary` keeps the scanned size.
- `source` is reconstructed pseudo-C, not original source. `--data external
  --save report.json` writes `<save>.data/*.bin` and leaves `extern` declarations.

### 6. Read one value

```bash
reify extract "$FILE" --addr 0x13b5658 --kind string_c --json
reify extract "$FILE" --addr 0x13b5658 --kind u32 --endian big --json
reify extract "$FILE" --addr 0x1620440 --kind cstr_ptr --json
reify extract "$FILE" --addr 0x1030 --kind ptr --file-offset --json
```

`extract.extract` carries `address`, `file_offset`, `kind`, `size`, `section`,
`source`, `encoding`, `raw_bytes`, `string_value`, `uint_value`, `int_value`,
`float_value`, `pointer_value`, `resolved_address`, `truncated`, `error`.

### 7. Read sections, relocations and dynamic surface

```bash
reify sections "$FILE" --fields name,vaddr,offset,file_size,executable --format table
reify sections "$FILE" --exec --json
reify relocs "$FILE" --fields address,type,symbol,value,section --format table
reify dynamic "$FILE" --json
reify dump "$FILE" --section .rodata --format text
reify dump "$FILE" --addr 0x13b5658 --size 32 --format text
reify addr2line "$FILE" --addr 0x4b63e0 --json
```

- `sections[]`: `name`, `vaddr`, `offset`, `file_size`, `memory_size`, `flags`,
  `executable`, `writable`, `file_backed`.
- `relocs[]`: `address`, `file_offset`, `type` (`R_X86_64_*`/`R_AARCH64_*`),
  `symbol`, `value`, `section`.
- `dynamic.dynamic.libraries` is `DT_NEEDED`; `dynamic.dynamic.symbols` is the
  dynamic symbol list.
- `dump.lines[]` is 16-byte `address`, `hex`, `ascii`.
- `line.found=false` with `E_NO_DEBUG_INFO` means the input has no DWARF; do not
  invent a file or line.

### 8. Layout recovery

```bash
reify structs "$FILE" --json --max-structs 20
reify structs "$FILE" --struct struct_4 --json
```

`structs[]` has `id`, `name`, `size`, `fields[]` (`offset`, `size`, `kind`,
`name`, `hits`), `members`, `hits`, `confidence`. `stack[]` holds
frame-relative aggregates. This is expensive: it lifts the whole program to SSA.
Save the report and avoid repeated runs.

### 9. Java

```bash
reify java "$JAR" --json --max-classes 20
reify java "$JAR" --class a.b.C --source --json
reify java "$CLASS_FILE" --json
```

`java.classes[]` has `id`, `name`, `super`, `access_flags`, `fields[]`,
`methods[]`, `field_count`, `method_count`. `--source` needs one class.

## Output control

Every command accepts:

```sh
--fields name,vaddr,size
--filter 'size>=16'             # =, !=, >=, <=, contains; repeatable
--filter 'value contains realm'
--sort size:desc
--limit N --offset N
--jq EXPR
--format json|table|text        # text is the default for disasm/source
--loader elf|pe|macho|coff|archive|mz
```

Order: `filter -> fields -> sort -> offset/limit -> jq -> format`.

Three `--jq` examples:

```bash
reify sections "$FILE" --jq '.sections[] | .name'
reify sections "$FILE" --jq 'map(select(.file_size > 4096)) | length'
reify constants "$FILE" --value 'Basic realm' --kind string_c --substring \
  --jq '[.[] | {address, kind}]'
```

The jq engine is gojq. A list expression that fails on the report object is
retried on the command's primary list, so both `.[] | .name` and
`.sections[] | .name` work. A syntax error exits 2 and prints the byte offset.

## Field reference

- `functions[]`: `address`, `size`, `source`, `trusted`, `mode`, `extended`,
  `extension_capped`, `original_size`.
- `xrefs[]`: `from_address`, `from`, `to`, `ref_type`, `kind`, `instruction`,
  `bytes`, `size`, `section`, `function`, `function_name`, `confidence`.
- `extract.extract`: typed value plus `error.code`; address errors keep the
  result populated.
- `stats`: totals (`symbols_total`, `functions_total`, `xrefs_total`,
  `constants_total`, `relocations_total`, `strings_total`,
  `dynamic_symbols_total`) and timing.
- IDs are stable handles: `sym:`, `fn:`, `struct:`, `stack:`, `class:`.

## Error codes

| Code | Meaning | Action |
| --- | --- | --- |
| `input_not_found` | Path missing | Check path; do not retry. |
| `unsupported_input` | Wrong backend/format | Read `kind`/`format`; do not guess. |
| `usage_error` | Bad flags | Fix flags; do not retry unchanged. |
| `timeout` | Deadline exceeded | Narrow (`--func`, `--max-*`) or raise `--timeout`. |
| `backend_failed` | Parser failed | Read `diagnostics[].message`; retry once only if transient. |
| `class_not_found` | Java class missing | List classes first. |
| `E_ADDR_UNMAPPED` | Address in no section | Check the address base (PIE vs file offset). |
| `E_ADDR_OUT_OF_RANGE` | Section has no file bytes | Use `.bss`/zero-fill limits; pick a file-backed address. |
| `E_TRUNCATED` | Short read | Result is partial; `truncated=true`. |
| `E_SIZE_REQUIRED` | `string_fixed`/`bytes` needs size | Add `--size`. |
| `E_UNKNOWN_KIND` | Unknown extract kind | Use a listed kind. |
| `E_VALUE_REQUIRED` | Constant search missing value | Add `--value`. |
| `E_VALUE_INVALID` | Numeric parse failed | Check base/format. |
| `E_SECTION_NOT_FOUND` | `--section` missing | List sections first. |
| `E_ENCODING_UNKNOWN` | Bad encoding | Use `utf8`, `ascii`, `utf16le`, `utf16be`. |
| `E_NO_DEBUG_INFO` | No DWARF | Report as unsupported; do not fabricate. |
| `E_NO_LINE_INFO` | Address not in line table | Try a code address. |

Exit codes: 0 ok, 1 internal, 2 usage, 3 input not found, 4 unsupported,
5 backend/class, 6 timeout.

## MCP calls

```json
{"name":"reify_detect","arguments":{"path":"/bin/ls","detail":"summary"}}
{"name":"reify_functions","arguments":{"path":"/bin/ls","filter":"main","limit":20}}
{"name":"reify_constants","arguments":{"path":"/bin/ls","value":"GNU C Library","kind":"string_c","substring":true}}
{"name":"reify_xref","arguments":{"path":"/bin/ls","addresses":["0x2590"]}}
{"name":"reify_lift","arguments":{"path":"/bin/ls","mode":"ssair","function":"main","detail":"body"}}
{"name":"reify_dump","arguments":{"path":"/bin/ls","section":".rodata","max_bytes":64}}
{"name":"reify_addr2line","arguments":{"path":"/bin/ls","address":"0x4b63e0"}}
```

Every result has `structuredContent` and `content[0].text`. If
`isError=true`, read `structuredContent.error.code` before giving up.

## Budget guidance

- `detect`, `sections`, `symbols`: seconds.
- `functions`: about 1–2 s for a 20 MB binary; tens of thousands of rows.
- `xref`: seconds to ~1 minute; data-pointer scan dominates.
- `lift --func`: one function; milliseconds to seconds.
- `structs`: whole-program SSA; can be minutes or longer. Save and reuse.
- `dump`: cap with `--max-bytes` (default 1 MiB).

## What reify does not do

- No PDB, CIL/.NET, APK/DEX.
- No full call graph. `--callers`/`--callees` report one level; `xref` reports
  direct references, not indirect jumps or GOT-mediated calls.
- No ARM64 ADRP+ADD/LDR constant-ref scan yet.
- No `.relr.dyn` expansion; PE/Mach-O dynamic deps and relocation types are
  partial.
- `addr2line` reads DWARF in the input only; no `.gnu_debuglink` lookup.
- No gdb runtime, diff, persistent index, deobfuscation or unpacking.

Report these as limitations instead of inventing results.
