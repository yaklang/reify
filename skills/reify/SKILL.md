---
name: reify
description: Inspect native binaries (ELF/PE/Mach-O/COFF/ar/MZ), bare-metal firmware (Raw/Intel HEX/Motorola S-Record), WebAssembly, eBPF/sBPF, .NET CIL assemblies, and Java bytecode (.class/.jar/.war/MR-JAR/DEX) through the reify CLI or MCP server. This is a problem-to-command cookbook for entry recovery, strings and references, call graphs, symbolization, data reads, batch addresses, section dumps, boundary confidence, empty-result diagnosis, large files, external debuginfo and DWARF line lookup. Use it when the answer must be structured, reproducible and carry provenance.
allowed-tools: Bash(reify:*) Read
---

# reify cookbook

`reify` answers binary questions with one JSON envelope. Every answer carries
`source`, `confidence` and, where relevant, `coverage`. This guide is organized
by the question an analyst asks. Each section gives a command, the fields to
read and the next command when the first answer is incomplete.

Use reify for binary facts. Shell commands remain useful for file-system work,
report assembly and joins across unrelated data. Never pipe reify output into
`jq`, `grep`, `sed` or `awk`; the Output shaping section maps every such
pipeline to a reify flag.

## Start here: problem -> command

Several entries can reach the same capability. `lift`, `disasm` and `source`
share the representation backend: `lift` selects a mode, `disasm` fixes asm,
`source` fixes pseudo-C. `search` is the only by-value entry and covers
strings, bytes, integers, floats and pointers. `strings` is the only
enumeration entry: it lists printable runs and joins references. Pick the entry
that matches the question.

| 想做什么 | 用哪条命令 |
| --- | --- |
| 找入口 / main | `reify entry <file>` |
| 找某字符串被谁引用 | `reify strings <file> --with-refs` |
| 按值找字符串 / 常量 | `reify search <file> --value VALUE [--substring\|--regex]` |
| 反汇编一个函数 | `reify disasm <file> --func NAME` |
| 看伪 C | `reify source <file> --func NAME` |
| 切换表示 | `reify lift <file> --mode asm\|lowir\|ssair\|source --func NAME` |
| 确认函数边界 | `reify functions <file> --check-boundary [--addr A]` |
| 看结构体布局 | `reify structs <file>` |
| 看调用图 | `reify calls <file> --func NAME --depth N` |
| 某地址属于哪个函数 | `reify functions <file> --addr A`，或 `reify explain <file> --addr A` |
| 枚举全部字符串 | `reify strings <file> --min-len N` |
| 一个地址看全部 | `reify explain <file> --addr A` |

`disasm`, `source` and `lift` return the same report shape for their common
fields; each entry sets its own mode default. `constants` is the legacy name of
`search` and returns the same `constants[]` records. Use `strings` to enumerate
printable runs and join their references; use `search` whenever a known value
must be located, including a string value.

## Output shaping (输出整形)

One rule: shape output with reify flags, not with a second process. Do not start
`jq`, `grep`, `sed` or `awk`; every JSON reshaping task below has a built-in
flag.

- `--addr` and `--address` are synonyms wherever an address is accepted. The
  input may be the positional path or `--file PATH`. A misspelled flag is a
  usage error (rc=2), never a warning.
- `--hex` prints `address`, `file_offset`, `section_offset`, `vaddr`, `offset`
  and pointer fields as `0x…` strings. Sizes, lengths, counts and flags stay
  numbers. The default is a JSON number.
- `--jq 'hex(.address)'` and `--jq '.address | hex'` format one value; `hex`
  accepts a negative integer and returns `-0x…`.
- `--jq EXPR` runs jq inside reify after filter, fields, sort and limit.
- `--jq-lines` prints each jq result on its own line. It also splits top-level
  commas into separate expressions, so `.xrefs|length, .coverage` answers both.
- `--lines A-B` prints disasm body lines A-B (1-based, inclusive); `A-` and
  `-B` leave one end open. `--offset/--limit` page the same lines for text and
  page `instructions[]` for JSON.
- `--fields A,B` keeps only these list-record fields and top-level keys.
- `--filter K=V` keeps matching records. `K!=V` and `K=!V` exclude an exact
  match; `contains`, `~` and `!~` match text.
- `--sort FIELD[:asc|desc]` orders the primary list before paging.
- `--summary` keeps counts and first/last samples instead of the full list.
  Section samples always keep `.text`, `.rodata`, `.data` and `.bun`, and
  `stats.sections_omitted` gives the omitted count. With `--format text` it
  prints those samples and then every `stats.*` line, nested
  `stats.boundaries.*` included.
- `--jq keys` lists the envelope's top-level field names for every command,
  including `strings`; `keys_unsorted` works the same way.

`--jq` accepts numeric `0x` literals. `strings --jq` also accepts the direct
array scope (`.[] | .value`); only `keys` reads the envelope instead.

Location and value keys are stable across commands. `sections[]` carries both
`vaddr` and `address`, and both `offset` and `file_offset`; `strings[].size`
equals `strings[].length`; `constants[].value` equals `constants[].preview`;
`extracts[].value` mirrors the typed value field. One jq expression therefore
reads any report. The full table is `docs/ADDRESS-FIELDS.md`.

| External jq pipeline | reify built-in |
| --- | --- |
| `reify sections "$FILE" --json \| jq -r '.sections[].name'` | `reify sections "$FILE" --jq '.sections[].name' --jq-lines` |
| `reify sections "$FILE" --json \| jq 'keys'` | `reify sections "$FILE" --jq keys` |
| `for f in a b; do reify disasm "$FILE" --func "$f" --json; done` | `reify disasm "$FILE" --funcs a,b --json` |
| `for a in 1 2 3; do reify sections "$FILE" --addr "$a"; done` | `reify batch --file requests.json` (one process, one report per request) |
| `reify functions "$FILE" --json \| jq -r '.functions[] \| select(.size > 64) \| [.address,.name] \| @tsv'` | `reify functions "$FILE" --filter 'size>64' --fields address,name --format tsv` |
| `reify detect "$FILE" --json \| jq '{format,arch}'` | `reify detect "$FILE" --fields format,arch --json` |
| `reify functions "$FILE" --json \| jq '.functions \| sort_by(.size) \| reverse \| .[0:5]'` | `reify functions "$FILE" --sort size:desc --limit 5 --fields address,name,size --format table` |
| `reify sections "$FILE" --json \| jq -r '.sections[] \| select(.vaddr == 4194304) \| .name'` | `reify sections "$FILE" --jq '.sections[] \| select(.vaddr == 0x400000) \| .name' --jq-lines` |

- `--fields` cuts the top-level envelope too. `schema_version`, `ok`,
  `command`, `stats`, `truncated`, `error` and non-empty `diagnostics` remain,
  so counters and clipping state survive the projection.
- `--jq-lines EXPR` is shorthand for `--jq EXPR --jq-lines`. The expression may
  sit before or after the input path, and `--file PATH` already names the
  input; `--jq-lines=EXPR` is never ambiguous. Top-level commas split separate
  expressions; commas inside strings, arrays, objects and parentheses do not.
  The old `--jq EXPR --jq-lines` spelling stays valid.
- `--sort` runs before `--limit` and `--offset`, so the page holds the first
  rows in the requested order.
- The `0x400000` in the last row is a stand-in; use the address from the
  current answer. The point is that `--jq` accepts the hex form directly.
- A count is `--jq 'length'` or a `stats` field; do not pipe to `wc -l`.

## Three-step localization

```bash
FILE=/usr/bin/sunshine
ENTRY=$(reify detect "$FILE" --json --jq '.entry.address')
reify detect "$FILE" --detail summary --json
reify sections "$FILE" --exec --fields name,vaddr,offset,file_size,size,type_name --format table
reify functions "$FILE" --limit 50 --fields address,name,size,source,trusted,confidence --format table
```

Read `entry.address` and `entry.source` first. `detect` also carries
`stripped` (true when the file has no `SHT_SYMTAB`) and `interpreter`
(the `PT_INTERP` loader path, empty when static), so `file` is not needed.
Then read executable sections.
Then read the recovered function table. When the table has no `main`, use
`ENTRY` as the starting address and continue with `reify explain "$FILE"
--addr "$ENTRY" --json`.

## Cookbook

### 1. Where does execution start, and what is `main`?

**Problem:** "I need the process entry, the `__libc_start_main` call site and the
candidate passed in `rdi`."

**Command:**

```bash
FILE=/usr/bin/sunshine
reify entry "$FILE" --debug-file auto --json
```

**Read:** `entry_report.entry.address`, `entry_report.start_main_call.address`,
`entry_report.start_main_call.call_target_name`, `entry_report.main.address`,
`entry_report.main.source`, `entry_report.args.rdi`.

**Next:** When `main` is a `sub_0x...` name, run
`reify functions "$FILE" --filter sub_0x... --json` and read `source` and
`trusted`. When the entry stub has no import call, run
`reify disasm "$FILE" --range 0xENTRY:0xENTRY+0x40 --resolve-targets --format text`.

### 2. Where is a string, and who references it?

**Problem:** "I know the text, for example `credential`; I need every address,
its section and the functions that reference it."

**Command:**

```bash
FILE=/usr/bin/git
reify search "$FILE" --value credential --substring --with-refs --limit -1 --json
```

**Read:** `constants[].address`, `constants[].section`, `constants[].section_offset`,
`constants[].preview`, `constants[].refs[].function_name` and
`constants[].refs[].instruction`.

**Next:** When `refs` is empty for one address, run
`reify xref "$FILE" --addr 0xADDR --sources insn,reloc,got,data --json` and read
`coverage.complete`. When the text is a printable run rather than a constant,
run `reify search "$FILE" --value 'pattern' --regex --with-refs --limit -1 --json`
and read `constants[].address`, `constants[].preview` and
`constants[].refs[].function_name`. To enumerate every printable string instead,
use `reify strings "$FILE" --with-refs` and read `strings[].used_by[]`.
`strings` does not search by value: use `reify search --value VALUE` with
`--substring` or `--regex` for that. Enumeration filters are `--min-len`,
`--section`, `--encoding`, `--used-by` and `--with-refs`. An explicitly empty
`--value` is a usage error. `coverage.note` scopes the scan to the selected sections and says
that printable runs are not a symbol table, so names stored elsewhere can be
absent by design. Numeric `0x` literals are accepted in `--jq`.

`--used-by TEXT` resolves the function symbols first and scans only those
ranges. The scan has a 4 MiB budget: a stripped image returns the
`used_by_unavailable` diagnostic instead of scanning the whole image, and a
budget hit sets `stats.clipped` plus `xref_scan_truncated`.

### 3. Who calls this function, and what does it call?

**Problem:** "I need one level of callers and callees with call sites and edge
resolution."

**Command:**

```bash
FILE=/usr/bin/sunshine
reify calls "$FILE" --func main --direction both --depth 1 --sites --limit -1 --json
reify calls "$FILE" --func @0xADDR --depth 2 --reverse --json
reify calls "$FILE" --all --json
```

**Read:** every edge uses the same field names: `calls[].caller` (containing
function), `calls[].caller_name`, `calls[].callee`, `calls[].callee_name`,
`calls[].site`, `calls[].site_offset` (file offset of the call instruction),
`calls[].kind` (`call` or `import`), `calls[].resolved`, `calls[].instruction`,
`calls[].depth`, `calls[].indirect` and `calls[].slot` (GOT/PLT slot). Absent
keys are unknown or not applicable. `--depth 0` walks every reachable hop;
`--reverse` walks callers; `--all` returns the whole decoded graph. `--func 0xADDR`
also accepts a call-site address inside a function: the focus snaps to that
function and `diagnostics[].code` is `focus_contained`.

**Next:** When `callee_name` is `0x...`, run
`reify xref "$FILE" --addr 0xADDR --sources insn --fields from_address,function_name,instruction --format table`.
When an import edge is unresolved, read `reify dynamic "$FILE" --json` for the
library and symbol name, or `reify dynamic "$FILE" --reachability --json` to see
which imports are called and from which function.

### 4. Disassemble one function and resolve every target

`disasm` is the assembly entry: it fixes the mode to asm and keeps the
disassembly-specific flags. `lift --mode asm` reaches the same decoder when the
caller wants to switch representations with one command; `source` is the
pseudo-C entry.

**Problem:** "I need readable assembly where calls, imports, strings and
RIP-relative data targets carry names and addresses."

**Command:**

```bash
FILE=/usr/bin/git
FUNC=sub_0x5172
reify disasm "$FILE" --func "$FUNC" \
  --annotate calls,imports,strings --with-function --resolve-targets \
  --format text
reify disasm "$FILE" --funcs sub_0xADDR,sub_0xADDR --format text
# The address alone is enough: render the function that contains it.
reify disasm "$FILE" --addr 0xADDR --format text
reify disasm "$FILE" --func @0xADDR --format text
```

**Read:** the address and bytes columns, the mnemonic, `target`/`target_address`
in JSON, and the appended `; target=0x...` comment in text. `--funcs` takes a
comma-separated list and renders one report: every instruction has `function`
and `function_name`, and text starts each block with `; function NAME (0xADDR)`. Every instruction is
returned by default; an explicit `--limit` pages `instructions[]` and sets
`stats.returned`, `stats.total` and `truncated:["instructions"]`. In text mode
`--limit` and `--offset` page body lines instead, and `--lines A-B` selects one
absolute 1-based window: `reify disasm "$FILE" --func main --lines 120-160`.

**Annotate only:** `--annotate-only` keeps only instructions that carry a
requested annotation. `--annotate strings --annotate-only` therefore prints
string hits alone, with no unannotated instruction and no assembly text.

**Address selector:** `--addr A` without `--size` renders the recovered
function that contains A; add `--size` to narrow the range. `--func` accepts a
symbol name, a bare `0xADDR` or `@0xADDR`.

**Next:** When the function boundary is uncertain, run
`reify explain "$FILE" --addr 0xADDR --json` and read
`function.source`, `function.trusted` and `function.confidence`. When a fixed
address interval is the question, run
`reify disasm "$FILE" --range 0xSTART:0xEND --resolve-targets --format text`.
When the output is large, add `--out /path/to/file.dis` and read the file.

### 5. Read data at an address

**Problem:** "I have an address and need a string, integer or pointer with
surrounding bytes."

**Command:**

```bash
FILE=/usr/bin/sunshine
ADDR=0x13b5658
reify extract "$FILE" --addr "$ADDR" --kind string_c --max-bytes 256 --context 8 --json
```

**Read:** `extracts[0].address`, `extracts[0].file_offset`,
`extracts[0].section`, `extracts[0].section_offset`,
`extracts[0].string_value`, `extracts[0].uint_value`,
`extracts[0].pointer_value`, `extracts[0].raw_bytes` and
`extracts[0].context`. `extracts` is always the array, for one address or many.
`extract` repeats the first record for older callers. `value` mirrors the
decoded value for every kind, so `--jq '.extracts[0].value'` is enough; the
typed field (`uint_value`, `int_value`, `float_value`, `pointer_value` or
`string_value`) stays for exact typing.

**Next:** For a numeric field, repeat with `--kind u64`, `--kind i32` or
`--kind ptr`. For an object named in the symbol table, use
`reify extract "$FILE" --symbol NAME --kind bytes --json`; the address comes
from the symbol and `--size` defaults to the symbol size. For a file offset
rather than a virtual address, add `--file-offset`; read `section` as `<file>`
when the bytes precede the first section. For a raw interval, use
`reify extract "$FILE" --range 0xSTART:0xEND --kind bytes --json`.

### 6. Read many addresses in one call

**Problem:** "I have a list of addresses and need one process, one image load and
one ordered result."

**Command:**

```bash
FILE=/usr/bin/sunshine
printf '0x13b5658\n0x13b5660\n' > /tmp/reify.addrs
reify extract "$FILE" --addrs-file /tmp/reify.addrs \
  --kind bytes --size 4 --context 4 --json
```

**Read:** `extracts[].address`, `extracts[].file_offset`,
`extracts[].section_offset`, `extracts[].raw_bytes` and
`extracts[].context.before/after`.

**Next:** For a short list, use `--addresses 0xADDR,0xADDR`. For references,
use `reify xref "$FILE" --addresses 0xADDR,0xADDR --json` and read
`xrefs[].function_name`, `xrefs[].container` and `coverage.note`. A reference
stored in a data section has no direct caller; `function_name` is filled from a
code reference to the pointer slot or its containing symbol, and `note` names
the slot section when no owner exists. Owner inference costs one instruction
scan and is skipped for an executable image over 64 MiB.

### 7. Inspect a section, its type and its program headers

**Problem:** "I need section type, entry size, link/info fields and the ELF
program-header table."

**Command:**

```bash
FILE=/usr/bin/git
reify sections "$FILE" --program-headers \
  --fields name,type,type_name,entsize,link,info,vaddr,offset,file_size \
  --format table
reify dump "$FILE" --section .rodata --max-bytes 128 --json
```

**Read:** `sections[].type_name`, `sections[].entsize`, `sections[].link`,
`sections[].info`, `sections[].size` (declared size, readelf's Size column;
equals `memory_size` and stays nonzero for `.bss`), `program_headers[].type_name`,
`program_headers[].vaddr`, `dump.dump.lines[].hex` and
`dump.dump.lines[].ascii`.

**Next:** When the section is large, keep `--max-bytes` and use
`reify extract "$FILE" --section .rodata --size 32 --json` for a small window.
When the question is a named symbol, use
`reify symbols "$FILE" --include local --kind object --filter 'size>0' --json`
and read `symbols[].address` and `symbols[].size`.

### 8. Is this address inside a function, and is the boundary trusted?

**Problem:** "I need the owning function, its source and whether the boundary
came from a symbol, `.eh_frame` or a scan."

**Command:**

```bash
FILE=/usr/bin/git
ADDR=0x9fb0
reify explain "$FILE" --addr "$ADDR" --json
```

**Read:** `function.address`, `function.size`, `function.source`,
`function.trusted`, `function.confidence`, `function.extended`,
`section.name` and `instructions[].function_name`.

**Next:** When `trusted` is false, run
`reify functions "$FILE" --view fde --limit 20 --json` and compare
`fdes[].pc_begin` with `function.address`. When the address is outside a
recovered function, run `reify disasm "$FILE" --address "$ADDR" --size 0x40 --json`
and read `instructions[].function_name`.

### 9. How strong is this conclusion?

**Problem:** "I need to distinguish a symbol-backed fact from a heuristic scan."

**Command:**

```bash
FILE=/usr/bin/sunshine
reify explain "$FILE" --addr 0x1f2240 --json
```

**Read:** `function.source` (`symbol`, `eh_frame`, `entry`, `call_target`,
`scan`), `function.confidence` (`exact` or `heuristic`), `symbols[].source`
(`symtab`, `dynsym`, `debuglink`, `relocation`, `plt`), and
`coverage.complete`.

**Next:** Run `reify verify "$FILE" --addr 0xADDR --json` and read
`verification.checks[]`; each check compares two independent paths. When a
debug file is available, add `--debug-file auto` so symbol and line checks use
the external file.

### 10. The result is empty: is the fact absent or the search incomplete?

**Problem:** "`xref` or `strings` returned an empty list; I need to know
whether the address was scanned."

**Command:**

```bash
FILE=/usr/bin/git
reify xref "$FILE" --addr 0x9fb0 --json
reify search "$FILE" --value credential --substring --limit 1 --json
```

**Read:** `coverage.complete`, `coverage.instruction_scan`,
`coverage.scanned_bytes`, `coverage.exec_bytes`,
`coverage.unmatched_targets`, `coverage.truncated`, `coverage.note`,
`count` and `count_only`.

**Next:** When `complete` is false, narrow the source set with
`reify xref "$FILE" --addr 0xADDR --sources insn --json` and compare
`scanned_bytes` with `exec_bytes`. When `unmatched_targets` is non-empty, run
`reify sections "$FILE" --exec --format table` and confirm the address maps to
an executable section.

### 11. Work with a large binary

**Problem:** "The file is hundreds of megabytes; I need a bounded first pass and
a way to keep the full text on disk."

**Command:**

```bash
FILE=/usr/bin/opencode
reify detect "$FILE" --detail summary --json
reify sections "$FILE" --exec --fields name,vaddr,offset,file_size --format table
reify functions "$FILE" --limit 20 --json
reify disasm "$FILE" --func sub_0x1a40d00 --annotate calls --format text \
  --out /tmp/opencode-function.dis
```

**Read:** `stats.functions_total`, `stats.truncated_functions`,
`stats.sections`, `coverage.scanned_bytes` and the section bounds. `detect`
caps returned functions and relocations at `4096` by default so mega-binaries
stay fast and bounded; pass `--limit -1` when you explicitly need the full list.
Read the written file when the full text is the deliverable.

**Next:** Use `reify disasm "$FILE" --range 0xSTART:0xEND --out /tmp/slice.dis`
for a bounded slice. Use `reify table "$FILE" --addr 0xADDR --stride 32 --count N
--field name:ptr@0 --field value:u32@8 --resolve-relocations --json` for a
pointer table.

### 12. Use local symbols and external debuginfo

**Problem:** "The binary is stripped; the local symbols and sizes live in a
`.gnu_debuglink` or Build ID debug file."

**Command:**

```bash
FILE=/usr/bin/git
reify symbols "$FILE" --include dynamic,local --debug-file auto \
  --fields name,address,size,kind,source --max-symbols -1 --json
```

**Read:** `symbols[].name`, `symbols[].address`, `symbols[].size`,
`symbols[].kind` and `symbols[].source` (`symtab`, `dynsym`, `debuglink`).

**Next:** When auto discovery finds nothing, pass an explicit path with
`--debug-file /path/to/debuginfo`. When the file names a sibling, use
`--debuglink auto`. For an object table, add
`--include local --kind object --filter 'size>0' --json` and read `size`.

### 13. Recover build identity and ELF comments

**Problem:** "I need the Build ID, `.gnu_debuglink` name/CRC and compiler
comment in one answer."

**Command:**

```bash
FILE=/usr/bin/git
reify detect "$FILE" --json --jq '{build_id,debuglink,comment,entry}'
```

**Read:** `build_id`, `debuglink.name`, `debuglink.crc32`, `comment` and
`entry.address`.

**Next:** Use the Build ID with
`reify symbols "$FILE" --debug-file auto --include local --json`. When the
debug file is outside the standard paths, pass it explicitly with
`--debug-file /path/to/debuginfo`.

### 14. Count raw `.eh_frame` FDEs and explain a symbol-count difference

**Problem:** "The function table and the raw FDE table disagree; I need the raw
FDE list and count."

**Command:**

```bash
FILE=/usr/bin/git
reify functions "$FILE" --view fde --count --json
reify functions "$FILE" --view fde --limit 10 --json
reify functions "$FILE" --limit 10 --json
reify functions "$FILE" --check-boundary --json
reify functions "$FILE" --check-boundary --addr 0xADDR --json
```

**Read:** `count`, `stats.fde_total`, `fdes[].pc_begin`, `fdes[].pc_range`,
`functions[].has_fde`, `functions[].source`, `stats.boundaries` and
`boundary_issues[].kind`/`conflicts_with`. An overlap means a boundary starts
inside an earlier one; `--addr` keeps only the issue at that start.

**Next:** Match `fdes[].pc_begin` against `functions[].address`; the difference
is the set of symbols and scan-only stubs without an FDE. For one function,
read `reify explain "$FILE" --addr 0xADDR --json`.

### 15. Map an address to a source line and inline stack

**Problem:** "I need `file:line` and the inline frame sequence for an address."

**Command:**

```bash
FILE=/usr/bin/git
DEBUG=$HOME/.cache/debuginfod_client/$(reify detect "$FILE" --json --jq '.build_id')/debuginfo
reify addr2line "$FILE" --debug-file "$DEBUG" --addr 0x5a2ef --inline --json
```

**Read:** `line.file`, `line.line`, `line.function`,
`line.inline_stack[].function`, `line.inline_stack[].file` and
`line.inline_stack[].line`.

**Next:** When `found` is false, run
`reify symbols "$FILE" --debug-file "$DEBUG" --include local --json` and confirm
the address is covered by a function. When the debug file is absent, use
`--debug-file auto` so Build ID and `.gnu_debuglink` discovery run in one call.

### 16. Decode a fixed-stride table

**Problem:** "I have a pointer table; I need rows with named fields and resolved
relocations."

**Command:**

```bash
FILE=/usr/bin/git
reify table "$FILE" --debug-file auto --addr 0x4ad0a0 --stride 32 --count 2 \
  --field name:ptr@0 --field has_arg:u32@8 --field flag:ptr@16 --field value:i32@24 \
  --resolve-relocations --json
```

**Read:** `table.fields[]`, `table.rows[].name`, `table.rows[].value`,
`table.resolved_relocations` and `table.rows[].flag`. The scan stops at the
first all-zero row: `table.terminated`, `table.terminator.row` and
`table.rows_scanned` name it, and `table.count` stays the emitted row count.
Add `--allow-zero-rows` only when zero is a real value inside the array.

**Next:** Use `reify relocs "$FILE" --limit -1 --json` to inspect the relocation
set when a pointer is unresolved. Use
`reify extract "$FILE" --addr 0xADDR --kind bytes --size 64 --json` for the raw
row bytes.

### 17. Verify one address through independent paths

**Problem:** "I need a reproducible check that two ways of reading the same
address agree."

**Command:**

```bash
FILE=/usr/bin/git
reify verify "$FILE" --addr 0x5a2ef --debug-file auto --json
```

**Read:** `verification.ok`, `verification.status` and
`verification.checks[].name/status/required/detail`. `ok` covers only the
required checks. A missing DWARF line table is `status: skipped` with
`required: false`, so the report is `degraded`, not failed.

**Next:** When `virtual_file_bytes_equal` is false, read
`reify sections "$FILE" --format table` and confirm the address maps to the
expected section. When `line_table` is `skipped`, pass an explicit
`--debug-file` if line numbers matter; do not read it as an address mismatch.

### 18. Post-process without jq, awk or a temp file

**Problem:** "The JSON is larger than the answer. I need columns, one value per
line, a count, or only the first and last samples."

**Commands:**

```bash
FILE=/usr/bin/sunshine
# Column projection and TSV for disassembly annotations.
reify disasm "$FILE" --func main --range 0xSTART-0xEND   --annotate calls,strings --format tsv --fields address,text,string,call

# Raw jq results, one per line. strings sees the array directly.
reify search "$FILE" --value credential --substring --jq '.constants[] | .preview' --jq-lines

# Counts plus first/last samples instead of a multi-MB envelope.
reify detect "$FILE" --summary --json

# Whole-envelope jq, including object-default shorthand {label:field=0}.
reify constants "$FILE" --value KEY --json   --jq '.constants[] | {address,s:_section=0,preview}'
```

**Read:** `stats.output_bytes`, `stats.clipped`, `truncated`, and the projected
rows. `--summary` leaves `stats` intact and adds field names to `truncated`.
See Output shaping for the full flag-to-pipeline mapping.

### 19. Decode pointer tables and verify debuglink files

**Problem:** "The table holds `char *` values, not integers. The debug file name
and CRC must be checked."

**Commands:**

```bash
reify table "$FILE" --at 0xADDR --stride 8 --count 8 --field 's:ptr:cstr@0'
reify table "$FILE" --at 0xADDR --stride 8 --count 8 --deref-string
reify table "$FILE" --at 0xADDR --stride 8 --count 8 --deref-string --allow-zero-rows
reify imports "$FILE" --with-plt --json
reify debuglink "$FILE" --verify --json
```

**Read:** `table.rows[].s`, `table.truncated`, `table.requested_count`,
`imports[].plt`, `imports[].got`, `debuglink.found`, `debuglink.crc32_match`.
`imports[].module` is the PE name for `imports[].library`; both hold the same
value.
The loader joins `plt` and `got` by default; `--with-plt` only widens the search
to recovered PLT boundaries.

**Next:** For a table that overruns a section, `--count` stops at the usable
rows and sets `truncated: ["table_rows"]`; do not retry with a smaller count
before reading `table.available_bytes`.

### 20. Decompile one function without data noise

**Problem:** "The pseudo-C is dominated by inline data arrays; I only want the
code."

**Command:**

```bash
reify source "$FILE" --func main --detail body
reify source "$FILE" --func main --detail full --json
```

**Read:** `source`, `truncated`, `stats.instructions`. `--detail body` already
drops inline data: every initializer becomes a one-line `data omitted` note, so
function bodies stay visible. `--code-only` produces the same note at `--detail
full`. For byte-level provenance add `--sourcemap`; see §23.

**Next:** When the data bytes are still needed, rerun with `--detail full`
without `--code-only`, or use `--data external --save PATH` to keep them out of
the C file.

### 21. Run several queries without a shell loop

**Problem:** "I need ten addresses, three sections and two string searches. A
shell loop starts ten processes and glues JSON by hand."

**Commands:**

```bash
cat > /tmp/requests.json <<'JSON'
[
  {"id": "sec", "args": ["sections", "/bin/ls", "--name", ".text", "--hex"]},
  ["search", "/bin/ls", "--value", "GNU", "--substring", "--hex"],
  {"args": ["disasm", "/bin/ls", "--funcs", "main,_start"]}
]
JSON
reify batch --file /tmp/requests.json --jq '.results[] | {id, ok, exit_code}'
reify batch --file /tmp/requests.json --jq-lines '.results[].id'
```

**Read:** `results[i].report` is the exact envelope the single command
produces. `stats.batch_ok`, `stats.batch_failed` and `stats.batch_skipped`
count the run. Exit code is 0 when every request succeeds, 2 for malformed
input and 5 when any request fails; `--fail-fast` marks later requests
skipped. `--hex` at the batch level is added to every request. With `--file`,
`--jq` and `--jq-lines` take the next token as the expression, not as a path.

### 22. Cache results and keep a durable project

**Problem:** "The binary is large, and the next command parses it again."

**Commands:**

```bash
reify functions "$FILE" --store /tmp/reify-store --cache-status --json
reify disasm "$FILE" --func main --store /tmp/reify-store --json
reify project create "$FILE" --store /tmp/reify-store --json
reify project analyze <id> --func main --store /tmp/reify-store --json
reify project read <id> --func main --mode source --store /tmp/reify-store --json
reify project read <id> --func main --mode ssair --store /tmp/reify-store --json
reify project list --store /tmp/reify-store --json
reify project stats --store /tmp/reify-store --json
reify project gc --max-size 2GB --older-than 7d --store /tmp/reify-store --json
reify project clear --binary "$FILE" --store /tmp/reify-store --json
```

**Read:** with `--cache-status`, `cache.hit` says whether the envelope came
from the store, `cache.project_id` is the binary sha256 and `cache.report_path`
is the JSON file. `--no-cache` bypasses the store; `--refresh` recomputes and
overwrites. The key includes the analyzer and loader build identity (module
version, VCS commit and Go version) and every option that changes the answer,
so a rebuild never reuses an older analysis. A miss with `--cache-status` says
why in `cache.reason`: `no_cache`, `versions_changed`, `options_changed`,
`refresh` or `cache_disabled`. A report with no version sidecar has no recorded
build, so it reports `versions_changed` and is never reused.

`project list` and `project stats` merge the explicit project databases with the
report cache, so a binary appears once whether or not `project create` ran:
`report_entries`, `report_bytes`, `commands`, `last_used_at` and
`analyzer_versions`/`loader_versions` describe its cache; `database_bytes`
describes the project database. Legacy entries have no recorded version: their
row carries `reason: legacy`, and `project stats` counts them in
`legacy_binaries`, `legacy_entries` and `legacy_bytes`. `project stats` without
an id reports the store totals plus one row per analyzer/loader version group
(legacy entries group under `unknown`). `project gc` selects by `--older-than`
first, then evicts legacy binaries before recent ones until `--max-size` holds
(`removed[].reason` is `legacy` or `max_size`); it is a dry run unless
`--dry-run=false`. `project clear
--binary <sha256|path>` deletes one binary's reports, locators and database.
`project analyze` is resumable (`cached` counts layer hits, `--force`
re-renders); `project read` never parses the binary.

### 23. Trace a source line or an address back to bytes

**Problem:** "The source says line 42 writes a field. Which machine bytes
write it?"

**Commands:**

```bash
reify source "$FILE" --func main --sourcemap --refresh --store /tmp/reify-store --json
reify trace "$FILE" --func main --line 42 --store /tmp/reify-store --json
reify trace "$FILE" --addr 0x3040 --json
```

**Read:** `sourcemap.lines[]` carries `line`, `text` and `instructions[]`;
each instruction has `id` (stable LowIR ordinal), `address`, `size`,
`file_offset`, `bytes` (space-separated lowercase hex) and `section`. The engine
maps every emitted line, including syntax-only lines with an empty instruction
set. `trace --func --line` returns the same instruction set for one line plus
`source_text` and the function boundary; instruction `id` values are the engine
ordinals and match the sourcemap. `trace --addr` returns one instruction with
its bytes, file offset, owning function and section, and its `instruction_id`
is the address-derived key `insn_0x<address>` because the engine ordinal needs
the function render.

`trace --func --line` reuses the cached source render; pass `--refresh` to
re-render. A source report cached before the sourcemap layer returns
`sourcemap.available=false` with `reason=cache_missing` and a
`sourcemap_unavailable` diagnostic; run `reify source --refresh --sourcemap` to
rebuild it. An engine that returns no map reports `reason=engine_empty`. A line
that emitted no machine instructions (a comment, declaration or brace) returns
`sourcemap_unavailable` with exit 4 instead of an empty instruction list. The
field is never silently empty.

## MCP

The MCP server exposes the same data commands. Start it with:

```bash
reify mcp
```

Call a tool with the JSON-RPC `tools/call` method. The data tools are
`reify_detect`, `reify_entry`, `reify_calls`, `reify_structs`, `reify_lift`,
`reify_disasm`, `reify_functions`, `reify_symbols`, `reify_sections`,
`reify_xref`, `reify_explain`, `reify_extract`, `reify_constants`,
`reify_strings`, `reify_relocs`, `reify_dynamic`, `reify_dump`,
`reify_addr2line`, `reify_verify`, `reify_table`, `reify_source`,
`reify_trace`, `reify_java`, `reify_imports`, `reify_debuglink`, `reify_project_create`,
`reify_project_list`, `reify_project_stats`, `reify_project_gc`,
`reify_project_analyze` and `reify_project_read`. The CLI and MCP fill the same
`stats` fields, including `output_bytes` and `clipped`. `project clear` is
CLI-only because it deletes without a dry run.
MCP tools accept `store`, `no_cache`, `refresh` and `cache_status`.

Example:

```json
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"reify_entry","arguments":{"path":"/usr/bin/sunshine"}}}
```

## Output contract

- `ok` says whether the command completed.
- `source` names the evidence channel.
- `confidence` is `exact` for metadata-backed facts and `heuristic` for scan or
  boundary inference.
- `coverage.complete` says whether every selected source was scanned.
- `stats.returned` and `stats.limit` make paging explicit.
- `--fields` projects list records and the top-level envelope; requested keys
  plus the machine envelope survive.
- `--jq-lines EXPR` is shorthand for `--jq EXPR --jq-lines`; the expression may
  sit before or after the input path, `--file` already names the input, and
  `--jq-lines=EXPR` is always safe. Top-level commas split expressions.
- `xref` records use `from`/`to` (aliases `from_address`/`to_address`); there
  is no `address` field.
- `truncated` lists the arrays that were capped.
- Address fields keep one spelling per concept; commands with a legacy spelling
  also emit the canonical alias. See `docs/ADDRESS-FIELDS.md`.
- `--hex` changes representation only; it never rounds a uint64 through a
  float.
- `batch` items embed the single-command envelope, so one jq path works for a
  batch and for a single call.
- `--cache-status` adds the cache decision; the default envelope is identical
  on a hit and a miss.

## Build note

Release builds use `GOEXPERIMENT=dwarf5`; `scripts/build-matrix.sh` sets it and
the release workflow exports it. This keeps DWARF 5 line tables readable.
