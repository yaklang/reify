---
name: reify
description: Inspect native binaries (ELF/PE/Mach-O/COFF/ar) and Java bytecode (.class/.jar/.war) through the reify CLI or MCP server. Covers every current command: detect, structs, lift, disasm, functions, symbols, sections, xref, explain, extract, constants, strings, relocs, dynamic, dump, addr2line, source and java. Use it to answer format/architecture questions, find functions and strings, trace references with xref, merge one address with explain, read assembly or pseudo-C, recover layouts, and verify results with provenance fields. Prefer reify for binary work; file-system operations may use other tools. Adds no format-specific subcommands: use extract/dump/constants on sections and ranges. Requires the reify binary on PATH.
allowed-tools: Bash(reify:*) Bash(jq:*) Read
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

Prefer reify for binary facts, but stay free to use other tools. File-system
operations, report writing and shell joins are not part of reify's contract. Do
not re-parse a format when reify already answers the question.

## Command discipline

Do not add a subcommand for one file format or one analysis trick. First try an
existing command with a new flag. `extract` covers sections, ranges, batches and
context; `dump` covers raw bytes; `constants` and `strings` cover embedded text.
A new command needs a cross-format semantic that no existing command can express,
plus CLI/MCP parity and tests. Bun is the worked example: use `sections`,
`extract`, `dump` and `constants`; there is deliberately no `reify bun`.

## Complete command surface

Every example below is copyable. Run `reify <command> --help` for the full flag
list.

### Inventory and metadata

```bash
# detect: format, arch, language, runtime, entry, ELF header and counts
reify detect "$FILE" --detail summary --json
reify detect "$FILE" --jq '{entry,entry_point,elf_header}' --json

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

# extract: one value, one range, one section or a batch
reify extract "$FILE" --addr 0x3040 --kind u32 --json
reify extract "$FILE" --addr 0x3040 --kind bytes --size 32 --context 8 --json
reify extract "$FILE" --range 0x3040:0x3060 --kind bytes --json
reify extract "$FILE" --section .rodata --kind bytes --size 16 --json
reify extract "$FILE" --addresses 0x3040,0x3050 --kind string_c --json
printf '0x3040\n0x3050\n' > /tmp/addrs.txt
reify extract "$FILE" --addrs-file /tmp/addrs.txt --kind string_c --json

# constants: exact or substring search, with optional context
reify constants "$FILE" --value 'Basic realm' --kind string_c --substring --around 8 --json

# xref: every reference kind, all sources, batch addresses and coverage
reify xref "$FILE" --addr 0x3040 --json --progress=false
reify xref "$FILE" --addresses 0x3040,0x3050 --json --progress=false
reify xref "$FILE" --addrs-file /tmp/addrs.txt --json --progress=false

# explain: function + section + symbols + xrefs + assembly in one load
reify explain "$FILE" --addr 0x3040 --json
```

### Read code and layouts

```bash
# disasm: default text; --json adds instructions[]
reify disasm "$FILE" --func main --format text
reify disasm "$FILE" --func main --json --annotate calls,imports,strings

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

## Bun / Node SEA without a format command

There is intentionally no `reify bun`. Use existing commands:

```sh
# 1. find the embedded shebang and module chunks
reify constants "$FILE" --value '#!/usr/bin/env bun' --substring --limit 20 --json
reify constants "$FILE" --value '/$bunfs/root/chunk-' --substring --limit 20 --json

# 2. read the module source at the hit address (no NUL terminator needed)
reify extract "$FILE" --addr 0xA6F8BCD --kind string_c --max-bytes 20000 --json

# 3. inspect raw bytes by section or range
reify dump "$FILE" --section .bun --max-bytes 256 --format text
reify dump "$FILE" --section .bun --addr 0xA6F8BCD --size 256 --format text

# 4. compute section-relative offsets for the report
reify extract "$FILE" --addr 0xA6F8BCD --kind bytes --size 8 --json | jq '.extract | {address,file_offset,section,section_offset}'
```

This is heuristic evidence: the shebang/`/$bunfs/root/chunk-` markers locate
source text, but no parser proves the full module table or bytecode boundaries.
Label it `partial` unless a second path (for example a chunk import and its
string reference) agrees.

## Add a parameter, not a command

Use this rule before changing the surface:

1. Can `extract` read it as a section/range/batch?
2. Can `dump` show it as bytes?
3. Can `constants`/`strings` locate it?
4. Can `disasm --annotate` or `xref` relate it to code?
5. Only then consider a new command, with CLI/MCP parity, tests, SKILL and
   README updates.

Bun, Node SEA, embedded assets and string tables are data problems, not new
subcommands.

## Round-3 parameters and fields

| Command | New field or flag | Read it as |
| --- | --- | --- |
| `detect` | `entry`, `entry_point`, `elf_header.e_entry/e_phoff/e_shoff/...` | ELF header facts and loader entry; `entry` is not the embedded Bun script |
| `disasm` | `instructions[]`, `--annotate calls,imports,strings` | structured address/bytes/text/target/target_kind/annotations |
| `xref` | `coverage`, `--addresses`, `--addrs-file` | requested/mapped/matched targets, scanned bytes/sections, complete/truncated |
| `extract` | `--addresses`, `--addrs-file`, `--section`, `--context`, `--range`, `--file-offset` | batch `extracts[]`, byte context, section/range read, raw header read |
| `constants` | `--around N` | hex/ASCII window before and after each match |
| every paged list | `stats.returned`, `stats.limit` | actual page size; `0` keeps 200, `-1` means all where supported |

Bun/Node SEA has **no subcommand**. Use `sections` to find `.bun`/`.sea`,
`constants` to locate shebang and `/$bunfs/root/chunk-` markers, `extract` to
read the module range, and `dump` for raw bytes. The module table is heuristic
until a second path agrees.

## Execution rules

Use reify's output controls before reaching for a shell parser:
`--fields`, `--filter`, `--sort`, `--offset`/`--limit`, `--jq`, `--format`.
Do not save a JSON envelope and then grep/awk it into a second parser.

1. **Filter in reify.** Select rows, columns and order with `--filter`,
   `--fields`, `--sort` and `--format`. Use `--jq` for a derived shape. Save
   JSON only as evidence, with `--save` and `--deterministic`.
2. **Symbolize in reify.** Use `disasm --annotate calls,imports,strings`; do
   not join `disasm`, `functions`, `relocs` and `symbols` files with awk.
3. **Batch in reify.** Use `extract --addresses`, `--addrs-file`, `--section`
   or `--range`; do not loop one process per address.
4. **Count with xref.** Use `xref --addresses` plus `--fields`/`--jq`; read
   `coverage` before treating an empty result as no reference.
5. **Search typed values in reify.** Use `constants`/`strings` with
   `--filter`, `--fields` and `--around`; do not grep raw JSON.

### Wrong vs correct

| Wrong | Correct | Why correct is faster and more accurate |
| --- | --- | --- |
| `reify sections "$FILE" --json > /tmp/s.json`, then `jq`/`awk` select executables | `reify sections "$FILE" --exec --fields name,vaddr,offset --format table` | One process, no temp file, and the loader's executable fact is used directly; no text-parsing drift. |
| Save `disasm`, `functions`, `relocs`, `symbols`, then awk-join call names | `reify disasm "$FILE" --func main --annotate calls,imports,strings --format text` | The engine resolves boundaries and relocation slots once; `target`, `target_kind` and bytes stay consistent. |
| `while read a; do reify extract "$FILE" --addr "$a" ...; done` | `reify extract "$FILE" --addrs-file /tmp/addrs.txt --kind string_c --context 8 --json` (or `--addresses`, `--section`, `--range`) | The image loads once, `extracts[]` preserves input order, and every row shares one hash and section map. |
| Save `xref --json`, then awk/grep/uniq to count references | `reify xref "$FILE" --addresses 0x3040,0x3050 --fields from_address,function_name --format table` | One scan covers every target, `--fields` removes noise, and `coverage` proves the zero/one/many answer. |
| `strings --json` then grep, then extract each hit one by one | `reify constants "$FILE" --value 'Authorization' --substring --around 8 --json`, or `reify strings "$FILE" --filter 'value contains Authorization' --fields address,section,value --format table` | Typed search is over file-backed sections and returns address, section offset and context; grep over JSON can miss escaping and has no section provenance. |

To count references by function, keep one scan and let reify aggregate:

```sh
reify xref "$FILE" --addresses 0x3040,0x3050 --json --progress=false \
  --jq '.xrefs | group_by(.function_name) | map({name:.[0].function_name, n:length})'
```

The same rule applies to MCP: pass `addresses`, `section`, `range`, `context`,
`annotate` and `around` in the request instead of post-processing a large JSON
result in the client.

## Output contract

### Common flags

| Flag | Meaning |
| --- | --- |
| `--json` | Emit the complete JSON envelope. Overrides `--format`. |
| `--format json\|table\|text` | Select output. `disasm`, `source` and `explain` default to text; other commands default to JSON. |
| `--fields a,b,c` | Project top-level record fields. |
| `--filter EXPR` | Keep records. Operators: `=`, `!=`, `>=`, `<=`, `>`, `<`, `contains`; repeatable. A bare term matches a string field containing it. |
| `--sort field[:asc\|desc]` | Sort the primary list. |
| `--limit N --offset N` | Page the primary list. Default 200 for paginated lists; `0` keeps 200; `-1` means all. `detect` and `symbols` default to all. Read `stats.returned` and `stats.limit`. |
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
| `xref` | `xrefs[]` | `stats.xrefs_total` | `coverage.complete`, `coverage.truncated`, `unmatched_targets` |
| `constants` | `constants[]` | `stats.constants_total` | `stats.returned`, `stats.limit`; check returned count |
| `relocs` | `relocations[]` | `stats.relocations_total` | `stats.returned`, `stats.limit`, `truncated:["relocations"]` |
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
- `disasm --json` adds `instructions[]`: `address`, `file_offset`, `bytes`,
  `text`, `target`, `target_address`, `target_kind` and `annotations`.
  `--annotate calls,imports,strings` resolves direct calls, relocation-backed
  imports and string targets. A `target_kind=import` with a
  `relocation:` annotation is exact for the slot; it is not proof the call runs.
- Internal boundaries come from symbols and `.eh_frame`. A scan-only boundary
  may be a data blob or a fragment; check `functions[].source`, `trusted` and
  `confidence`.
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

Read `kind`, `format`, `arch`, `bits`, `os`, `language`, `runtime`, `entry`,
`entry_point`, `elf_header`, `input.sha256`, `stats` and `diagnostics`.
`runtime=bun` means the image carries a Bun section; `entry` is the ELF entry,
not the embedded JavaScript module. Locate the JS module with the section and
constant workflow below.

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
`ref_type`, `section` and `confidence` for each hit. Read `coverage` too:
`complete=true` with an empty `xrefs[]` means the selected sources were scanned
and found no direct reference. `complete=false` means a source was skipped,
bytes were not covered, `max_refs` was reached, or an address failed validation.
`instruction_scan=false` means you cannot claim "no instruction reference".
`unmatched_targets` lists addresses with no hit. Batch with `--addresses` or
`--addrs-file`; the image loads once and coverage covers every target.

`explain` loads the image once and returns the containing function, section,
symbols, xrefs and assembly. JSON carries singular `function` and `section`
beside the arrays, plus `instructions[]`. Use it before joining five commands
by hand.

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
| A | Exact instruction reference: `confidence=exact`, `ref_type=absolute` or `rip_relative`, with `instruction` and owner; or a complete xref scan with zero hits | Can support a call/use/no-use claim |
| B | Relocation, GOT/PLT slot or data pointer to the target | Supports a link or table entry; runtime use still needs code |
| C | Heuristic boundary (`source=scan` or `call_target`) or `confidence=heuristic` | Candidate only |
| D | String or constant present | Locator only; not proof of use |
| E | Pseudo-C or recovered struct without asm/xref support | Reading aid; not proof |
| F | `coverage.complete=false`, a truncated list, or a conclusion without `source`/`confidence` | Not usable as a conclusion |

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
  they do not prove where the embedded script starts. Use the Bun workflow:
  `constants` for the shebang/chunk markers, then `extract`/`dump` by section
  or range. Label the module table `partial` unless a second path agrees.

### Sampling checks

Take the same fact by two paths; only then call it verified.

```sh
# The same bytes by virtual address and file offset.
reify extract "$FILE" --addr 0x3040 --kind bytes --size 16 --json
reify extract "$FILE" --addr 0x3040 --kind bytes --size 16 --file-offset --json

# The same function through disasm and explain.
reify disasm "$FILE" --func sub_0x3040 --json | jq '.instructions[0]'
reify explain "$FILE" --addr 0x3040 --json | jq '{function,section,instructions:.instructions[0]}'

# A zero xref is meaningful only with complete coverage.
reify xref "$FILE" --addr 0x3040 --json --progress=false | jq '{n:(.xrefs|length),coverage}'

# Batch and single-target scans must agree on the hit set.
reify xref "$FILE" --addresses 0x3040,0x3050 --json --progress=false | jq '[.xrefs[].from]|sort'
reify xref "$FILE" --addr 0x3040 --json --progress=false | jq '.xrefs[].from'
```

`extract.section_offset` is the offset inside its section. `file_offset` is the
offset inside the file. Both must reconcile with `sections[].vaddr` and
`sections[].offset`. `section="<file>"` marks a range outside every section,
such as an ELF header read with `--file-offset`.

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
`runtime`, `entry`, `entry_point`, `elf_header`, `stats`, `diagnostics` and
`input.sha256`. `elf_header` carries `e_entry`, `e_phoff`, `e_shoff`, `e_flags`,
`e_phentsize`, `e_phnum` and related fields. It reports symbol-level function
counts, not the full recovered boundary count used by `functions`.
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

`xref` is unified. All sources are on by default. `--addresses` and
`--addrs-file` load one image for a batch. Every answer has `coverage`; use it
before calling zero hits a negative result. Hits carry
`ref_type=absolute|rip_relative|reloc|got_plt|data_pointer` and
`confidence=exact|heuristic`. Progress goes to stderr; use `--progress=false`
for agent output. `explain` is the merged query for one address; it returns
`function`, `section`, `functions`, `sections`, `symbols`, `xrefs`,
`instructions` and `disassembly`.

### strings, constants, extract

`strings` scans printable runs; `constants` searches one typed value using the
same kind vocabulary; `extract` decodes an address, range, section or batch.
String encodings are `utf8`, `ascii`, `utf16le`, `utf16be`. Use `--substring`
only when an exact match is not useful. Read `raw_hex`, `raw_truncated`,
`same_value_group`, `same_value_count`, `source`, `confidence`, `section_offset`
and `file_offset` before deduplicating.

`constants --around N` adds a hex/ASCII context window to each match.
`extract` forms:

```sh
reify extract "$FILE" --addr 0x3040 --kind u32 --json
reify extract "$FILE" --addr 0x3040 --kind bytes --size 32 --context 8 --json
reify extract "$FILE" --range 0x3040:0x3060 --kind bytes --json
reify extract "$FILE" --section .rodata --kind bytes --size 16 --json
reify extract "$FILE" --addresses 0x3040,0x3050 --kind string_c --json
reify extract "$FILE" --addrs-file /tmp/addrs.txt --kind string_c --json
reify extract "$FILE" --addr 0x18 --kind u64 --file-offset --json   # ELF header
```

A batch answer keeps the first value in `extract` and every value in
`extracts[]`. `section="<file>"` marks the raw header range when `--file-offset`
points outside every section.

`xref` is the single entry point for constant references. Do not add a second
reference command.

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
{"name":"reify_xref","arguments":{"path":"/bin/ls","addresses":["0x3040","0x3050"],"sources":"insn"}}
{"name":"reify_extract","arguments":{"path":"/bin/ls","addresses":["0x3040"],"context":8,"kind":"bytes","size":16}}
{"name":"reify_disasm","arguments":{"path":"/bin/ls","function":"main","annotate":"calls,imports,strings"}}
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
- Bun/Node SEA/Deno detection is section-name based. Use the section/constant/
  extract workflow; the embedded module table and entry are heuristic, not a
  stable format parser.
- No gdb runtime, binary diff, persistent index, deobfuscation or unpacking.

Report these as limitations instead of inventing results.

Write or modify support is not implemented. See `docs/WRITE-INTERFACE-ASSESSMENT.md` in the reify repository for the
evaluated boundary and the proposed opt-in file-copy patch shape.
