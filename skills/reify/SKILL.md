---
name: reify
description: Inspect native binaries (ELF/PE/Mach-O/COFF/ar) and Java bytecode (.class/.jar/.war) through the reify CLI or MCP server. Covers every current command: detect, structs, lift, disasm, functions, symbols, sections, xref, explain, extract, constants, strings, relocs, dynamic, dump, addr2line, source and java. Use it to answer format/architecture questions, find functions and strings, trace references with xref, merge one address with explain, read assembly or pseudo-C, and recover layouts. Prefer reify for this work, but you may use other system tools when they are a better fit. The goal is to test whether reify can complete the job; it is not a restriction on the agent. Requires the reify binary on PATH.
allowed-tools: Bash(reify:*) Read
---

# reify

`reify` returns structured facts about a native binary or Java archive. All
commands use one JSON envelope. Native parsing comes from yaklang reify; Java
comes from javajive.

## Runtime check

```bash
reify version
```

If `reify` is missing, stop and ask the user to install it. Do not build or
download it yourself.

## Start here

```bash
FILE=/bin/ls
JAR=/path/to/app.jar

reify detect "$FILE" --detail summary --json
```

Use `--json` when a program consumes the result. Read text first when a human
reads assembly or pseudo-C. `disasm`, `source` and `explain` default to text;
the other commands default to compact JSON. `--json` always forces the JSON
envelope.

Prefer reify, but stay free to use other tools. If another tool is clearer or
reify lacks a capability, use it. Do not re-parse a format when reify already
answers the question.

## Complete command surface

Every example below is copyable. Run `reify <command> --help` for the full flag
list.

### Inventory and metadata

```bash
# detect: format, arch, language, runtime, section and symbol counts
reify detect "$FILE" --detail summary --json

# sections: map executable, writable and file-backed ranges
reify sections "$FILE" --exec --format table

# symbols: static and dynamic symbols, imports, demangled names
reify symbols "$FILE" --max-symbols -1 --json

# functions: recovered boundaries from symbols, .eh_frame, PLT, scan and calls
reify functions "$FILE" --limit -1 --json

# dynamic: DT_NEEDED libraries and dynamic symbols
reify dynamic "$FILE" --json

# relocs: loader relocations and their target values
reify relocs "$FILE" --limit 20 --json

# dump: raw section or address range as hex and ASCII
reify dump "$FILE" --section .rodata --max-bytes 64 --format text

# addr2line: DWARF file and line for one address
reify addr2line "$FILE" --addr 0x3040 --json
```

### Search facts

```bash
# strings: printable runs with address, file offset, section and encoding
reify strings "$FILE" --min-len 8 --limit 20 --json

# constants: exact or substring search using the extract type vocabulary
reify constants "$FILE" --value 'Basic realm' --kind string_c --substring --json

# extract: decode one typed value at a virtual address or file offset
reify extract "$FILE" --addr 0x3040 --kind u32 --json

# xref: every reference kind, all sources by default
reify xref "$FILE" --addr 0x3040 --json --progress=false

# explain: function + section + symbols + xrefs + assembly in one load
reify explain "$FILE" --addr 0x3040 --json
```

### Read code and layouts

```bash
# disasm: default text; --json for the envelope
reify disasm "$FILE" --func main --format text

# disasm a raw range when the boundary is heuristic
reify disasm "$FILE" --address 0x3040 --size 0x80 --format text

# source: default text pseudo-C for one function
reify source "$FILE" --func main --detail body

# source with data blobs outside the C file
reify source "$FILE" --func main --data external --save /tmp/source.json

# lift: asm, lowir, ssair, source or all
reify lift "$FILE" --func main --mode ssair --json

# structs: aggregate and stack recovery from SSA memory facts
reify structs "$FILE" --min-fields 2 --max-structs 20 --json

# java: class list or one decompiled class
reify java "$JAR" --max-classes 20 --json
reify java "$JAR" --class com.example.App --source --json
```

### Server and identity

```bash
reify mcp
reify version
reify --help
```

## Output contract

### Common flags

| Flag | Meaning |
| --- | --- |
| `--json` | Emit the complete JSON envelope. Overrides `--format`. |
| `--format json\|table\|text` | Select output. `disasm`, `source` and `explain` default to text; other commands default to JSON. |
| `--fields a,b,c` | Project top-level record fields. |
| `--filter EXPR` | Keep records. Operators: `=`, `!=`, `>=`, `<=`, `>`, `<`, `contains`; repeatable. A bare term matches a string field containing it. |
| `--sort field[:asc\|desc]` | Sort the primary list. |
| `--limit N --offset N` | Page the primary list. `0` keeps the command default; `-1` means all where supported. |
| `--jq EXPR` | Apply gojq after filter/fields/sort/paging. A list expression that fails on the envelope is retried on the primary list. |
| `--detail summary\|body\|full` | Drop indexes or rendered payload. `body` keeps text and drops indexes; `summary` also drops text. |
| `--save PATH` | Write the full JSON report before `--detail` is applied. |
| `--deterministic` | Clear timing fields for byte-identical repeat runs. |
| `--loader elf\|pe\|macho\|coff\|archive\|mz` | Force a loader instead of magic detection. |
| `--timeout DURATION` | Per-call deadline, for example `90s`, `10m`. |

Examples:

```bash
reify functions "$FILE" --filter main --fields address,name,size,source --format table
reify strings "$FILE" --filter 'value contains password' --limit 20 --json
reify sections "$FILE" --jq '.sections[] | select(.executable) | .name'
reify symbols "$FILE" --jq 'map(select(.imported)) | length'
```

`--jq` follows the envelope, so use `.sections[]`, `.functions[]`,
`.xrefs[]`, `.extract.string_value`, not a guessed short name. If a list
expression fails on the envelope, the command retries it on the primary list.

### Paging and totals

Do not treat the returned page as the total. Read `stats` and `truncated`.

| Command | Primary list | Total field | Truncation signal |
| --- | --- | --- | --- |
| `functions` | `functions[]` | `stats.functions_total` | `stats.truncated_functions`, `truncated:["functions"]` |
| `symbols` | `symbols[]` | `stats.symbols_total` | `--max-symbols`; check `truncated` |
| `strings` | `strings[]` | `stats.strings_total` | `truncated:["strings"]` |
| `xref` | `xrefs[]` | `stats.xrefs_total` | `--max-refs`; empty is not proof of absence |
| `constants` | `constants[]` | `stats.constants_total` | `--limit`; check returned count |
| `relocs` | `relocations[]` | `stats.relocations_total` | page count |
| `dynamic` | `dynamic.symbols[]` | `stats.dynamic_symbols_total` | page count |
| `dump` | `dump.lines[]` | `dump.size` | `--max-bytes` |
| `sections` | `sections[]` | `stats.sections` | normally complete |
| `structs` | `structs[]`, `stack[]` | `stats.structs_total` | `truncated:["structs"]` |
| `java` | `java.classes[]` | `stats.classes_total` | `--max-classes` |

`--detail summary` can make a list disappear. Use `--detail body` for rendered
text, or `--detail full` for indexes. `--save` writes the full report before
detail is applied.

### Symbolized assembly and pseudo-C

- `disasm` text keeps the address column and replaces call targets with known
  symbols: `call sigemptyset`, `call sub_0x3974c60`.
- Internal boundaries come from symbols and `.eh_frame`. A scan-only boundary
  may be a data blob or a fragment; check `functions[].source` and `trusted`.
- `source` renders strings as literals when the reference is direct. Indirect
  data can still appear as `__reify_data_N`; use `--data external --save` and
  read the blob separately.
- Pseudo-C is reconstructed, not original source. Check `diagnostics` and the
  parsed range before trusting a branch or variable. `branch-target-outside-region`
  and `boundary-extension-capped` are explicit warnings.
- JSON text does not disappear unless detail removes it. `disasm --json` keeps
  `disassembly`; `source --json` keeps `source`; `--detail summary` clears them.

## Basic reverse-engineering flow

Use this order unless the question is already narrow. Stop early when the
question is answered.

### 1. Identify the target

```bash
reify detect "$FILE" --detail summary --json
```

Read `kind`, `format`, `arch`, `bits`, `os`, `language`, `runtime`,
`input.sha256`, `stats` and `diagnostics`. `runtime=bun` means the image carries
a Bun section; it does not locate the embedded JavaScript entry point.

### 2. Map sections and load regions

```bash
reify sections "$FILE" --format table
reify sections "$FILE" --exec --fields name,vaddr,offset,file_size,memory_size,executable,file_backed --format table
```

Read `.text` (executable, file-backed), `.rodata` (read-only strings and
tables), `.data`, `.bss` (not file-backed), `.got`/`.plt`, `.init_array`,
`.eh_frame`. Keep `vaddr` and `offset` separate. Use `dump` if a section's
contents matter before naming an address.

### 3. Find symbols and function boundaries

```bash
reify symbols "$FILE" --max-symbols -1 --json
reify functions "$FILE" --limit -1 --json
```

Read `name`, `address`, `size`, `kind`, `source`, `trusted`, `imported` and
`dynamic`. Prefer `symbol`, `eh_frame` and `function_start` boundaries.
Treat `scan` and `call_target` boundaries as candidates until a second fact
supports them. Check `stats.boundaries` and `truncated` before claiming a
function list is complete.

Useful selectors:

```bash
reify symbols "$FILE" --filter main --fields address,kind,name,demangled --format table
reify functions "$FILE" --filter main --fields address,size,source,trusted --format table
reify functions "$FILE" --filter start --fields address,size,source --format table
```

### 4. Find the entry, strings and constants

```bash
reify strings "$FILE" --min-len 8 --limit 2000 --json
reify strings "$FILE" --filter 'value contains password' --min-len 4 --json
reify constants "$FILE" --value 'Basic realm' --kind string_c --substring --json
reify extract "$FILE" --addr 0x3040 --kind string_c --json
```

Look for usage text, URLs, file paths, error messages, authentication prompts
and format strings. A string is a locator, not evidence that code uses it.
Use `address`, `file_offset`, `section`, `length` and `encoding`. Prefer
file-backed sections. `constants` is the same search over a typed value;
`extract` decodes exactly one address.

### 5. Find who references an address

```bash
reify xref "$FILE" --addr 0x3040 --json --progress=false
reify xref "$FILE" --addr 0x3040 --sources insn --json --progress=false
reify xref "$FILE" --addr 0x3040 --sources reloc,got,data --json --progress=false
reify explain "$FILE" --addr 0x3040 --json
```

Read `from_address`, `to`, `function_name`, `instruction`, `bytes`,
`ref_type`, `section` and `confidence` for each hit. `xref` is the single
reference command; it scans instruction operands, relocations, GOT/PLT slots
and data pointers by default. `--sources` narrows the scan but does not add a
second command.

`explain` loads the image once and returns the containing function, section,
symbols, xrefs and assembly. Use it before joining five commands by hand.

### 6. Read the logic

```bash
reify explain "$FILE" --addr 0x3040 --json
reify disasm "$FILE" --func main --format text
reify disasm "$FILE" --address 0x3040 --size 0x80 --format text
reify source "$FILE" --func main --detail body
reify source "$FILE" --func main --data external --save /tmp/source.json
reify lift "$FILE" --func main --mode lowir --json
reify lift "$FILE" --func main --mode ssair --json
```

Start with the instruction at the xref and the function prologue. Check call
targets, string operands, comparisons and branches. Then open pseudo-C for the
data flow. Use `--strict-boundary` when a heuristic boundary is suspicious, and
`--address --size` when the function size is wrong. Read `diagnostics` before
writing a conclusion.

### 7. Converge on a conclusion

For each claim, write:

1. the claim and the exact address or symbol;
2. the command, reify version and input `sha256`;
3. the primary evidence (instruction or relocation), quoted field values;
4. one independent cross-check;
5. what remains unknown.

Stop when the claim is supported by two independent facts, or state that it is
unverified. Never fill a gap with a plausible name.

## Evidence discipline

### What counts as evidence

A usable evidence record has all of these:

- a reproducible command;
- input path and `input.sha256`;
- reify version (`reify version`);
- exact address, symbol or section;
- the field path and value, or the instruction/bytes;
- the command's error, `truncated` and `diagnostics` state.

`--deterministic` removes timing fields. Keep the JSON report and the command
that produced it. A screenshot or a name alone is not evidence.

### Evidence strength

| Level | Evidence | Use |
| --- | --- | --- |
| A | Exact instruction reference: `confidence=exact`, `ref_type=absolute` or `rip_relative`, with `instruction` and owner | Can support a call/use claim |
| B | Relocation, GOT/PLT slot or data pointer to the target | Supports a link or table entry; runtime use still needs code |
| C | Heuristic boundary (`source=scan` or `call_target`) or `confidence=heuristic` | Candidate only |
| D | String or constant present | Locator only; not proof of use |
| E | Pseudo-C or recovered struct without asm/xref support | Reading aid; not proof |

### Checks that prevent false conclusions

- **Address domain.** `--addr` is a virtual address unless `--file-offset` is
  passed to `extract`. Do not compare a file offset with a `vaddr`.
- **File-backed range.** A `.bss` address has no file bytes. Expect
  `E_ADDR_OUT_OF_RANGE`; do not use it as a code address.
- **Function boundary.** `functions[].trusted=false` means the boundary came
  from a heuristic. Check `source`, `size`, `extended` and
  `extension_capped`. Use `--strict-boundary` when the size is too large.
- **Xref confidence.** `confidence=exact` is a direct operand. `heuristic`
  still needs the instruction check. A relocation or GOT slot is not a call.
- **Page size.** `--limit`, `--max-symbols` and `--max-refs` can hide rows.
  Read `stats` and `truncated`; absence after a cap is not absence in the image.
- **Indirect flow.** PLT thunks, GOT slots and data-pointer tables do not
  establish the final callee. Follow the slot and then the target.
- **Shared strings.** The same literal can exist at many addresses. Use the
  address that xref returned, not the first string whose text matches.
- **Overlapping functions.** A scan boundary can sit inside another function
  or in a literal pool. Confirm with a trusted boundary or instruction flow.
- **Pseudo-C.** `sub_0x...`, `recovered_*`, `slot_*` and `__reify_data_N` are
  generated names. A recovered struct is a hypothesis, not source layout.
- **Missing debug info.** `E_NO_DEBUG_INFO` means DWARF is absent. It does not
  mean the function has no name.
- **Runtime markers.** `.bun`, `.sea` or `.deno` sections identify a runtime;
  they do not prove where the embedded script starts.

### False-positive checklist

Reject or downgrade a conclusion when:

- the address is only a string/constant and no xref exists;
- the only hit is a relocation, GOT slot or data pointer;
- the only boundary is `scan` and the bytes look like data;
- the xref target is in `.rodata`, `.data` or `.bss`, not an executable range;
- the same string appears in a shared pool and the xref points elsewhere;
- the function is a PLT thunk or compiler-generated tail call;
- the command returned `ok=false` or an `E_*` code;
- `truncated` is non-empty and the claim depends on the missing rows;
- pseudo-C and assembly disagree; preserve the disagreement.

### Conclusion template

```text
Claim:
  <one sentence, with address>

Evidence:
  reify <version>, sha256=<hash>
  <command>
  <field=value or instruction>

Cross-check:
  <second command and result>

Confidence:
  verified | partial | unverified

Unknown:
  <what the evidence does not prove>
```

Use `verified` only when the primary evidence and an independent cross-check
agree. Use `partial` when one fact is missing. Use `unverified` when the
command failed or was truncated. Do not write “probably”.

## Command notes

### detect

`detect` is cheap. Read `kind`, `format`, `arch`, `bits`, `language`,
`runtime`, `stats`, `diagnostics` and `input.sha256`. It reports symbol-level
function counts, not the full recovered boundary count used by `functions`.
`--detail summary` drops arrays but keeps counts.

### structs

`structs` lifts the whole program to SSA. It is the most expensive command.
Start with `--max-structs`, `--min-fields` and `--detail summary`. `structs[]`
has `id`, `name`, `size`, `fields[]`, `members`, `hits`, `confidence`;
`stack[]` has frame-relative aggregates. Treat recovered layouts as hypotheses
until a field access or signature confirms them.

### lift, disasm, source

`lift` selects the deepest layer: `asm`, `lowir`, `ssair`, `source` or `all`.
With `--func`, only that body is parsed. `--callees`, `--callers` and
`--class-scope` add metadata to `related_functions`; they do not parse another
body. `disasm` is `lift --mode asm` with a text default. `source` is
`lift --mode source` with a text default and `--data inline|external`.
`--data external` requires `--save`.

### xref and explain

`xref` is unified. All sources are on by default. Hits carry
`ref_type=absolute|rip_relative|reloc|got_plt|data_pointer` and
`confidence=exact|heuristic`. Progress goes to stderr; use `--progress=false`
for agent output. `explain` is the merged query for one address; it returns
`functions`, `sections`, `symbols`, `xrefs` and `disassembly`.

### strings, constants, extract

`strings` scans printable runs; `constants` searches one typed value using the
same kind vocabulary; `extract` decodes one address. String encodings are
`utf8`, `ascii`, `utf16le`, `utf16be`. Use `--substring` only when an exact
match is not useful. Read `raw_hex`, `raw_truncated`, `same_value_group` and
`same_value_count` before deduplicating.

### java

`java` lists classes and methods for `.class`, `.jar`, `.war`, `.zip` or a
directory. `--class` plus `--source` decompiles one class. `--max-classes` and
`--offset` page the class list.

## MCP

The MCP server exposes 18 data tools:

```text
reify_detect reify_structs reify_lift reify_source reify_java reify_symbols
reify_functions reify_sections reify_relocs reify_dynamic reify_strings
reify_dump reify_addr2line reify_constants reify_xref reify_explain
reify_extract reify_disasm
```

Examples:

```json
{"name":"reify_detect","arguments":{"path":"/bin/ls","detail":"summary"}}
{"name":"reify_functions","arguments":{"path":"/bin/ls","filter":"main","limit":20}}
{"name":"reify_xref","arguments":{"path":"/bin/ls","addresses":["0x3040"],"sources":"insn"}}
{"name":"reify_explain","arguments":{"path":"/bin/ls","address":"0x3040"}}
{"name":"reify_source","arguments":{"path":"/bin/ls","function":"main","detail":"body"}}
```

Every result has `structuredContent` and `content[0].text`. If `isError=true`,
read `structuredContent.error.code` before giving up. MCP defaults to
`detail=summary`; `reify_explain` keeps the full merged result when `detail` is
omitted. Set `detail=body` or `detail=full` when you need indexes or rendered
text. MCP has no file side effect for `--save`/`--data external`.

## Budget guidance

- `detect`, `sections`, `symbols`: seconds.
- `functions`: about 1–2 s for a 20 MB binary; tens of thousands of rows.
- `xref`: seconds to about 1 minute; data-pointer scan dominates.
- `lift --func`: one function; milliseconds to seconds.
- `structs`: whole-program SSA; can be minutes. Save and reuse.
- `dump`: cap with `--max-bytes` (default 1 MiB).
- `disasm` with no selector can be large; prefer `--func` or `--address`.

## What reify does not do

- No PDB, CIL/.NET, APK/DEX.
- No full call graph. `--callers`/`--callees` report one level; `xref` reports
  direct references, not every indirect jump or dynamic dispatch.
- No ARM64 ADRP+ADD/LDR constant-reference scan yet.
- No `.relr.dyn` expansion; PE/Mach-O dynamic deps and relocation types are
  partial.
- `addr2line` reads DWARF in the input only; no `.gnu_debuglink` lookup.
- Bun/Node SEA/Deno detection is section-name based; the embedded script entry
  point is not resolved.
- No gdb runtime, binary diff, persistent index, deobfuscation or unpacking.

Report these as limitations instead of inventing results.
