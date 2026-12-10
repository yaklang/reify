<p align="center">
  <img src="assets/logo.svg" width="96" alt="reify logo">
</p>

<h1 align="center">reify</h1>

<p align="center">
  <a href="https://github.com/yaklang/reify/actions/workflows/ci.yml"><img
    src="https://github.com/yaklang/reify/actions/workflows/ci.yml/badge.svg"
    alt="CI status"></a>
</p>

<p align="center"><strong>Backend-backed, AI-native reverse-engineering entry point.</strong></p>

`reify` is the entry layer for agents and tools that inspect binaries. It calls
[yaklang reify](https://github.com/yaklang/yaklang) for native images and
[javajive](https://github.com/yaklang/javajive) for Java bytecode, then returns
one stable JSON envelope over CLI, MCP, and a skill.

This repository does **not** implement a parser, struct-recovery pass, lifter,
or decompiler. Those capabilities belong to the backends; reify selects the
right one, bounds the request, and makes the result reproducible.

> **Status: v0.2 entry preparation.** Runnable today: `detect`, `structs`,
> `lift`, `source`, `java`, `disasm`, `functions`, `symbols`, `sections`,
> `xref`, `explain`, `extract`, `constants`, `relocs`, `dynamic`, `strings`,
> `imports`, `debuglink`, `dump`, `addr2line`, `mcp`, and `version`. `capabilities`, `index`, `show`,
> `search`, `evidence`, `program`, and `job` remain the frozen v0.2 contract.

> **CI note:** repository checks and the Go test job run now. `go.mod` pins
> public yaklang and javajive versions; no backend repository variables are
> required.

## Why another layer

| Concern | Owner |
| --- | --- |
| ELF / PE / Mach-O loading, symbols, disassembly, LowIR, SSA | yaklang `common/yak/reify` |
| Struct recovery | yaklang `common/yak/reify/core/structrecover` |
| Java class parsing and decompilation | `yaklang/javajive` |
| Selection, limits, JSON envelope, MCP, skill, evidence | this repository |

The dependency direction is fixed:

```text
cmd/reify  ->  internal/cli  ->  internal/service  ->  internal/backend/{native,java}
MCP server ->  internal/mcp  ->  internal/service
                                      ->  schema
```

## Install

There is no public release yet. After the first tag, the installer will be:

```sh
curl -fsSL https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.sh | sh
```

The script selects `linux`/`darwin` and `amd64`/`arm64`, downloads the archive,
checks `sha256sums.txt`, and installs to `~/.local/bin`. Override with
`REIFY_VERSION`, `REIFY_INSTALL_DIR`, or `REIFY_REPO`. On Windows, download the
matching `.zip` release, extract `reify.exe`, and put it on `PATH`; the shell
installer covers Linux and macOS only.

### Build from source

Requirements: Go 1.25+, a C toolchain, and PCRE2 support (cgo is required).

```sh
git clone https://github.com/yaklang/reify
cd reify
go build -o bin/reify ./cmd/reify
./bin/reify version
```

`go install github.com/yaklang/reify/cmd/reify@latest` works after this commit
is on the default branch. It still requires cgo and PCRE2.

`go.mod` pins `github.com/yaklang/yaklang` and
`github.com/yaklang/javajive` to released versions. Local development may add
one `replace` for `github.com/yaklang/yaklang`; verify it points at
`/home/wlz/Developer/yaklang-workspace/feat-reify-lazy-binary-store` before
building.

## Commands

### Available in this checkout

Set the sample paths first. `main` is only an example; when it is stripped, take
a real name from `symbols` or `functions`.

```sh
FILE=/bin/ls
JAR=/path/to/app.jar

# Metadata and address space (detect includes entry and ELF header fields)
reify detect "$FILE" --detail summary --json
reify detect "$FILE" --jq '{entry,entry_point,build_id,debuglink,comment}' --json
reify entry "$FILE" --debug-file auto --json
reify sections "$FILE" --exec --program-headers --format table
reify symbols "$FILE" --include dynamic,local --debug-file auto --max-symbols -1 --json
reify functions "$FILE" --limit 20 --json
reify functions "$FILE" --view fde --count --json
reify dynamic "$FILE" --json
reify relocs "$FILE" --limit 20 --json
reify dump "$FILE" --section .rodata --max-bytes 64 --format text
reify addr2line "$FILE" --addr 0x3040 --json

# Strings, constants and references
reify strings "$FILE" --min-len 8 --limit 20 --json
reify constants "$FILE" --value 'Basic realm' --kind string_c --substring --around 8 --json
reify constants "$FILE" --value 'credential' --substring --with-refs --json
reify extract "$FILE" --addr 0x3040 --kind u32 --json
reify extract "$FILE" --addr 0x3040 --kind bytes --size 32 --context 8 --json
reify extract "$FILE" --range 0x3040:0x3060 --kind bytes --json
reify extract "$FILE" --addr 0x18 --kind u64 --file-offset --json
reify extract "$FILE" --section .rodata --kind bytes --size 16 --json
reify extract "$FILE" --addresses 0x3040,0x3050 --kind string_c --json
printf '0x3040\n0x3050\n' > /tmp/addrs.txt
reify extract "$FILE" --addrs-file /tmp/addrs.txt --kind string_c --json
reify xref "$FILE" --addr 0x3040 --json --progress=false
reify strings "$FILE" --match-regex 'credential' --with-refs --json
reify xref "$FILE" --addresses 0x3040,0x3050 --json --progress=false
reify xref "$FILE" --addrs-file /tmp/addrs.txt --json --progress=false
reify explain "$FILE" --addr 0x3040 --json
reify verify "$FILE" --addr 0x3040 --debug-file auto --json
reify calls "$FILE" --func main --direction both --depth 1 --sites --json
reify calls "$FILE" --func @0x3040 --depth 2 --reverse --json
reify calls "$FILE" --all --json
reify dynamic "$FILE" --reachability --limit 20 --json
reify functions "$FILE" --check-boundary --json
reify table "$FILE" --addr 0x4ad0a0 --stride 32 --count 2 --field name:ptr@0 --field value:u32@8 --json

# Code and layouts
reify disasm "$FILE" --func main --format text
reify disasm "$FILE" --func main --json --annotate calls,imports,strings
reify disasm "$FILE" --address 0x3040 --size 0x80 --format text
reify disasm "$FILE" --range 0x3040:0x30c0 --resolve-targets --format text
reify disasm "$FILE" --all --out /tmp/all.dis
reify source "$FILE" --func main --detail body
reify source "$FILE" --func main --data external --save /tmp/source.json
reify source "$FILE" --func main --code-only --detail body
reify source "$FILE" --func main --sourcemap --json
reify trace "$FILE" --addr 0x3040 --json
reify trace "$FILE" --func main --line 42 --store /tmp/reify-store --json
reify lift "$FILE" --func main --mode ssair --json
reify structs "$FILE" --min-fields 2 --max-structs 20 --json

# Java
reify java "$JAR" --max-classes 20 --json
reify java "$JAR" --class com.example.App --source --json

# Cache and durable projects
reify functions "$FILE" --store /tmp/reify-store --cache-status --json
reify project create "$FILE" --store /tmp/reify-store --json
reify project list --store /tmp/reify-store --json
reify project analyze <id> --func main --store /tmp/reify-store --json
reify project read <id> --func main --mode source --store /tmp/reify-store --json
reify project list --store /tmp/reify-store --json
reify project stats --store /tmp/reify-store --json
reify project gc --max-size 2GB --older-than 7d --store /tmp/reify-store --json
reify project clear --binary "$FILE" --store /tmp/reify-store --json

# Server and identity
reify mcp
reify version
reify --help
```

### Round-3 parameters

| Command | New field or flag | Use |
| --- | --- | --- |
| `detect` | `entry`, `entry_point`, `elf_header` | `entry` and `e_entry`/`e_phoff`/`e_shoff` header facts |
| `disasm` | `instructions[]`, `--annotate calls,imports,strings` | structured instructions and resolved calls/imports/strings |
| `xref` | `coverage`, `--addresses`, `--addrs-file` | scan coverage plus batch target addresses |
| `extract` | `--addresses`, `--addrs-file`, `--section`, `--context`, `--range`, `--file-offset` | batch, context window, section/range read, ELF header read |
| `constants` | `--around N` | context window around each match |
| paged lists | `stats.returned`, `stats.limit` | explicit page size; `0` keeps 200, `-1` means all |

### Round-4 parameters

| Command | New field or flag | Use |
| --- | --- | --- |
| `entry` | `entry_report`, `--debug-file` | entry stub, `__libc_start_main` site and `rdi` main candidate |
| `calls` | `--direction`, `--depth`, `--sites` | one-level callers/callees with call sites and resolution |
| `sections` | `--program-headers`, `type_name`, `entsize`, `link`, `info`, `size` | section and program-header structure; `size` is the declared size (readelf's Size) |
| `symbols` | `--include`, `--debuglink`, `--debug-file`, `source` | local/dynamic symbols and external debuginfo |
| `functions` | `--view fde`, `--count`, `has_fde` | raw `.eh_frame` FDE list and count |
| `disasm` | `--all`, `--range`, `--resolve-targets`, `--out`, `function` | bounded or full text with resolved targets |
| `strings` | `--match`, `--match-regex`, `--exact`, `--count`, `--used-by`, `--with-refs` | filtered strings with references |
| `constants` | `--with-refs`, `--with-xrefs` | direct references per constant |
| `addr2line` | `--debug-file`, `--inline` | external DWARF lines and inline frames |
| `verify` | `--debug-file` | independent address checks including line table |
| `table` | `--field NAME:TYPE@OFFSET`, `--resolve-relocations`, `--at`, `--deref-string` | fixed-stride object tables and pointer-to-string arrays |
| `imports` | `--with-plt` | dynamic imports with PLT stub and GOT slot addresses; `module` aliases `library` |
| `debuglink` | `--verify` | `.gnu_debuglink` name, CRC and target check |
| `disasm` | `--func-file`, `--annotate-only`, `--format tsv` | batch functions and annotation-only rows |
| `dump` | `--clamp` | stop at the section end instead of failing |

### Round-5 parameters

| Command | New field or flag | Use |
| --- | --- | --- |
| `calls` | `--all`, `--reverse`, `--depth N`, `--func @0xADDR` | whole graph, caller walk, multi-hop depth and address focus |
| `dynamic` | `--reachability`, `reachability[]`, `stats.reachability_total` | which imports are called and from where |
| `functions` | `--check-boundary`, `--addr`, `boundary_issues[]` | overlap, zero size and duplicate boundary evidence |
| `source`, `lift` | `--code-only` | replace inline data initializers with one-line notes |
| `detect` | `relocations[]`, `--verify-debuglink` | relocation list and debuglink verification |
| `strings` | `--match`, `--address-range` | regex and mapped-address filter |
| `xref` | `--from-strings`, `--with-values` | reverse lookup by string value |

### Round-6 parameters

| Command | New field or flag | Use |
| --- | --- | --- |
| `detect` | all functions by default, `--offset` | no silent 500-function cap; offset skips functions too |
| `--jq-lines` | `--jq-lines EXPR` | expression as an argument, not a second input |
| `extract` | `extracts[]` always | one shape for single and batch; `extract` is the first record |
| `table` | `--allow-zero-rows`, `terminated`, `terminator`, `rows_scanned` | stop at an all-zero terminator row and name it |
| `--fields` | top-level envelope projection | `detect --fields format,arch` drops the other keys |
| `xref` | `function_name` on data hits, `note`, `coverage.note` | container and owner attribution for stored pointers |
| `verify` | `status`, `checks[].status/required` | missing DWARF is `skipped`, not a failed verification |

### Round-7 parameters

| Command | New field or flag | Use |
| --- | --- | --- |
| `--jq-lines` | `--jq-lines EXPR` before or after the input | the expression is no longer read as a second input; `=` form is unambiguous |
| `disasm` | `--lines A-B`, text `--offset/--limit` | page rendered text by 1-based body line; JSON pages `instructions[]` the same way |
| `extract` | `extracts[].value` | one field for the decoded value of any kind; typed fields stay |
| `disasm --annotate-only` | annotation rows only | `--annotate strings --annotate-only` drops unannotated instructions and assembly text |

### Round-8 parameters

| Command | New field or flag | Use |
| --- | --- | --- |
| `detect` | `stripped`, `interpreter` | replace `file`: no `SHT_SYMTAB` means stripped; `PT_INTERP` names the loader, empty when static |
| `calls` | full `calls[]` list in `--help`, `site_offset` file offset | field names are discoverable without a JSON key probe; `site_offset` feeds `dump`/`extract --file-offset` |
| `--summary` | text form prints samples and every `stats.*` line | nested `stats.boundaries.*` stay visible; no second command reads the tail |
| `--jq` | `keys` returns envelope keys on every command | `strings --jq keys` no longer returns `[0]` |

### Round-9 parameters

| Command | New field or flag | Use |
| --- | --- | --- |
| `dump`, `disasm`, `detect` | `--file PATH` | named form of the positional input; both forms together must name the same path |
| every address flag | `--addr` and `--address` | one spelling works everywhere, including `extract`, `xref` and `explain`; two different values are rc=2 |
| unknown flags | rc=2 usage error | a misspelled flag no longer warns and produces misleading empty output |
| `dump` | required target | without `--section` or `--addr`/`--address` it is a usage error with usage text |
| `disasm` | `--funcs A,B` | one image load, merged instructions, `function`/`function_name` per row and a `; function` text header per block |
| `sections` | `size` | declared section size (ELF `sh_size`); equals `memory_size` and stays nonzero for `.bss` |

### Round-10 parameters

| Command | New field or flag | Use |
| --- | --- | --- |
| every report | `--hex` | print `address`, `file_offset`, `section_offset`, `vaddr`, `offset` and pointer fields as `0x…`; sizes and counts stay numbers |
| `--jq` | `hex` function | `hex(.address)` or `.address | hex`, including the upper half of uint64 |
| `sections` | `address`, `file_offset` | canonical aliases for `vaddr` and `offset` |
| `constants`, `strings` | `value`, `size` | `constants[].value` mirrors `preview`; `strings[].size` mirrors `length` |
| `dump` | `--format text --json` is rc=2 | the text format is a hex listing; read `dump.lines` from the JSON envelope |
| `dump` | `section` filled from the address | a range inside `.bun` names its section instead of an empty string |
| `batch` | `--file PATH`, `--fail-fast` | run many commands in one process; `results[].report` is the single-command envelope |

### Round-12 parameters

| Command | New field or flag | Use |
| --- | --- | --- |
| `batch` | `--jq-lines EXPR` with `--file` | the separate expression is no longer read as an input path |
| `--jq` | `hex()` accepts `0x` strings | composes with `--hex`; a bad string names the accepted forms |
| `--jq-lines` | top-level comma expressions | `.xrefs|length, .coverage` evaluates as two expressions, one result per line |
| `disasm` | `--addr A` without `--size`; `--func 0xADDR`/`@0xADDR` | render the recovered function that contains the address |
| `source` | `--sourcemap` in `--help`; `--detail body` drops inline data | body renders data as a one-line note; the map flag is discoverable |
| `--summary` | key sections and `stats.sections_omitted` | `.text`, `.rodata`, `.data` and `.bun` are never hidden |
| `xref` | `from`/`to` in `--help` | records never carry `address` |
| MCP | `summary` argument | same samples, key sections and counts as the CLI |

### Round-12 fixes

| Command | Change | Use |
| --- | --- | --- |
| `strings --match`, `--match-regex`, `--filter` | an explicit empty expression is `usage_error` | an option is never silently fed the next flag token |
| `--filter` | `key!=value` and `key=!value` exclude an exact match | `!~` remains the substring exclusion form |
| `imports` | `imports[].module` | PE calls the owning image a module; it equals `imports[].library` |
| `strings` | `coverage.note` | printable runs are not a symbol table; an explicit `--section` scopes coverage |

### Round-11 parameters

| Command | New field or flag | Use |
| --- | --- | --- |
| every data command | `--store DIR` | cache root; empty uses `project.DefaultStoreDir()` |
| every data command | `--no-cache` | bypass the durable cache and parse again |
| every data command | `--refresh` | recompute and overwrite the cached answer |
| every data command | `--cache-status` | add `cache.hit`, `key`, `project_id`, `report_path`, `analyzer_version`, `loader_version` |
| `strings` | `--used-by TEXT` is bounded | scan only the matching function symbol ranges; 4 MiB budget, `stats.clipped` and `xref_scan_truncated`; a stripped image returns `used_by_unavailable` |
| `project` | `create`, `list`, `stats`, `gc`, `clear`, `analyze`, `read` | durable store; `list`/`stats` merge explicit projects with report-cache entries; `gc` takes `--max-size`, `--older-than` and is a dry run unless `--dry-run=false`; `clear --binary <sha256|path>` removes one binary |
| MCP | `reify_project_create/list/stats/gc/analyze/read` | the same service path as the CLI, with `store`, `no_cache`, `refresh` and `cache_status`; `clear` stays CLI-only because it deletes without a plan |

The report cache lives under `<store>/reports/<sha256>/<key>.json`. The key
covers the analyzer and loader build identity (module version, VCS commit and Go
version) and every option that changes the answer, so a rebuild never reuses an
older analysis. The first call hashes the image in parallel with the command; a
hit returns the stored envelope without loading the binary. `project analyze`
stores assembly, LowIR and source per function; `project read` never parses the
binary again. `project list` and `project stats` also count binaries that only
the report cache knows, so every binary appears once whether or not `create`
ran. A miss with `--cache-status` carries `cache.reason`: `no_cache`,
`versions_changed`, `options_changed`, `refresh` or `cache_disabled`. A report
written before the version sidecar existed has no recorded build, so it is
reported as `versions_changed` and is never served. Such rows say
`reason: legacy` in `project list`; `project stats` counts them in
`legacy_binaries`, `legacy_entries` and `legacy_bytes`, and `project gc`
evicts them before recent entries when it applies `--max-size`.

The cookbook maps each question to one command and one field set; see
[docs/SKILL-COOKBOOK-TESTS.md](docs/SKILL-COOKBOOK-TESTS.md) for the
sunshine/git run log.

Bun/Node SEA has no subcommand. Use `sections` + `constants` + `extract` +
`dump`; see the workflow below.

### Execution rules

Use reify's output controls before saving JSON for another parser. Select rows,
columns and order with `--filter`, `--fields`, `--sort` and `--format`; use
`--jq` for derived shapes. Save JSON only as evidence (`--save
--deterministic`), not as an intermediate file for `grep`/`awk`.

| Wrong | Correct | Why |
| --- | --- | --- |
| Save `sections --json`, then `jq`/`awk` select executables | `reify sections "$FILE" --exec --fields name,vaddr,offset --format table` | One process, no temp file, loader's executable fact used directly. |
| Save `disasm`, `functions`, `relocs`, `symbols`, then awk-join names | `reify disasm "$FILE" --func main --annotate calls,imports,strings --format text` | Boundaries and relocation slots are resolved once; target/bytes stay consistent. |
| Loop `reify disasm --func` for each function | `reify disasm "$FILE" --funcs sub_0x1d7470,sub_0x1d6e80 --json` | One image load, one merged report, `function`/`function_name` on every row. |
| Loop `reify extract --addr` for each address | `reify extract "$FILE" --addrs-file /tmp/addrs.txt --kind string_c --context 8 --json` (also `--addresses`, `--section`, `--range`) | One image load, ordered `extracts[]`, shared hash/section map. |
| Shell loop over different commands | `reify batch --file /tmp/requests.json` | One process; `results[].report` is the single-command envelope, with `exit_code` per request. |
| Save `xref --json`, then awk/grep/uniq for counts | `reify xref "$FILE" --addresses 0x3040,0x3050 --fields from_address,function_name --format table` | One scan for all targets; `--fields` trims rows; `coverage` proves the answer. |
| `strings --json` then grep, then extract each hit | `reify constants "$FILE" --value 'Authorization' --substring --around 8 --json` or `reify strings "$FILE" --filter 'value contains Authorization' --fields address,section,value --format table` | Typed section search returns address/offset/context; no JSON escaping or binary false positives. |

To count references by function, keep one scan:

```sh
reify xref "$FILE" --addresses 0x3040,0x3050 --json --progress=false \
  --jq '.xrefs | group_by(.function_name) | map({name:.[0].function_name, n:length})'
```

### Basic reverse-engineering flow

Use this order; jump directly when the question is already narrow.

1. `detect` establishes format, architecture, language, runtime and counts.
2. `sections` establishes `vaddr`/`offset`, executable ranges and file-backed ranges.
3. `symbols` and `functions` establish names and boundaries; trust `trusted` first.
4. `strings`, `constants` and `extract` locate strings, constants and one value.
5. `xref` finds instruction, relocation, GOT/PLT and data-pointer references;
   read `coverage` before calling zero hits a negative result. `explain` merges
   the facts for one address.
6. `disasm`, `source` and `lift` read calls, branches and data flow.
7. Cross-check with independent evidence, then write the conclusion.

The full sequence, sampling checks, evidence levels and false-positive checks
are in [REVERSE-ENGINEERING-WORKFLOW.md](docs/REVERSE-ENGINEERING-WORKFLOW.md).

There is deliberately no `reify bun`. For Bun/Node SEA, find `.bun` with
`sections`, locate the shebang and `/$bunfs/root/chunk-` markers with
`constants`, read the module range with `extract`, and inspect raw bytes with
`dump`. The result is heuristic until a second path agrees.

### Output control

Every command accepts the same flags:

```sh
--json                          # force the complete JSON envelope
--hex                           # print addresses and offsets as 0x strings
--format json|table|tsv|text    # text is the default for disasm/source/explain
--fields name,vaddr,size     # project list records and the top-level envelope
--filter 'size>=16'             # =, !=, >=, <=, >, <, contains, ~, !~; repeatable
--filter 'value contains realm' # bare term matches top-level string fields; ~ is a case-insensitive substring
--sort name[:asc|desc]
--limit N --offset N            # page the primary list; -1 means all when supported
--jq '.sections[] | .name'
--jq-lines [EXPR]               # one raw result per line; EXPR is shorthand for --jq EXPR (either side of the path); top-level commas split expressions
--summary                       # counts plus first/last samples; key sections always stay
--detail summary|body|full
--save PATH                     # write the full report before --detail
--deterministic                 # clear timing fields for repeatable output
--loader elf|pe|macho|coff|archive|mz
--timeout 90s
```

Order: `filter -> sort -> offset/limit -> hex -> fields -> summary -> jq -> format`.
Every JSON answer, on the CLI and on MCP, carries `stats.output_bytes` and
`stats.clipped`; both surfaces measure the same JSON value. `clipped`
is true when a list was reduced by a limit, `--summary` or a section clamp.
The positional path and `--file PATH` are interchangeable; `--addr` and
`--address` are synonyms wherever an address is accepted. A misspelled flag is
a usage error (rc=2) with a suggestion, never a warning.
`--jq` runs on the full envelope; `--jq keys` returns its top-level field
names on every command, including `strings`. `--jq-lines` splits top-level
commas into separate expressions and prints one result per line. `--summary`
keeps the first and last samples of each list. For `sections` it also keeps
`.text`, `.rodata`, `.data` and `.bun`, and reports the omitted count in
`stats.sections_omitted`; with `--format text` it prints the samples and then
every `stats.*` counter, nested `stats.boundaries.*` included.
`--hex` changes representation only: sizes, lengths, counts and flags stay
numbers. `--jq 'hex(.address)'` and `--jq '.address | hex'` format one value
inside the query. Legacy spellings keep a canonical alias: `sections[]`
carries `vaddr` and `address`, `offset` and `file_offset`; `strings[].size`
equals `length`; `constants[].value` equals `preview`; `extracts[].value`
mirrors the typed value. See
[docs/ADDRESS-FIELDS.md](docs/ADDRESS-FIELDS.md) for the per-command table.
`strings --jq` also accepts the direct
strings-array scope (`.[] | .value`). Numeric `0x` literals are accepted in a
jq expression, so an address copied from the answer can be compared directly.

`disasm`, `source` and `explain` default to readable text; the other commands
default to JSON. `--json` always forces the complete envelope. In text mode the
address column is preserved and known call targets are symbolized, for example
`call sub_0x3974c60`. `disasm --json` also carries `instructions[]` with
`address`, `file_offset`, `bytes`, `text`, `target`, `target_kind` and
`annotations`; `--annotate calls,imports,strings` fills import and string
annotations. `disasm` returns every instruction by default. An explicit
`--limit` pages `instructions[]` and sets `stats.returned`, `stats.total`,
`truncated:["instructions"]` and a `instructions_paged` diagnostic.

Self-verification is part of the output contract: function records carry
`source`, `trusted` and `confidence`; xref records use `from`/`to` (there is no
`address` field) and carry `confidence`, and their scan carries `coverage`; constants, strings and extracts carry `source`,
`confidence`, `file_offset` and `section_offset`. See the sampling checks in
[REVERSE-ENGINEERING-WORKFLOW.md](docs/REVERSE-ENGINEERING-WORKFLOW.md).

Do not read the returned page as the total:

| Command | Primary list | Total field | Truncation signal |
| --- | --- | --- | --- |
| `functions` | `functions[]` | `stats.functions_total` | `stats.truncated_functions` / `truncated` |
| `symbols` | `symbols[]` | `stats.symbols_total` | `--max-symbols` / `truncated` |
| `strings` | `strings[]` | `stats.strings_total` | `truncated:["strings"]` |
| `xref` | `xrefs[]` | `stats.xrefs_total` | `coverage.complete`, `coverage.truncated`, `unmatched_targets` |
| `constants` | `constants[]` | `stats.constants_total` | `stats.returned`, `stats.limit` |
| `relocs` | `relocations[]` | `stats.relocations_total` | `stats.returned`, `stats.limit`, `truncated` |
| `disasm` | `instructions[]` | `stats.total` | `stats.returned`, `stats.limit`, `truncated:["instructions"]` |
| `detect` | `functions[]`, `symbols[]` | `stats.functions_total`, `stats.symbols_total` | `stats.clipped`, `truncated` |
| `dynamic` | `dynamic.symbols[]` | `stats.dynamic_symbols_total` | current page |
| `dump` | `dump.lines[]` | `dump.size` | `--max-bytes` |

`--limit` defaults to 200 for paginated lists; `0` keeps 200 and `-1` means all.
`disasm` and `detect` and `symbols` default to all. `detect` returns every
recovered function unless `--limit` is set. `stats.returned` and `stats.limit`
make the page size explicit.

```sh
reify sections "$FILE" --filter 'executable=true' --fields name,vaddr --format table
reify functions "$FILE" --filter main --jq '.[] | {name, address}'
reify strings "$FILE" --filter 'value contains password' --limit 20 --json
reify strings "$FILE" --match credential --json
reify strings "$FILE" --match-regex '^Authorization:' --json
reify sections "$FILE" --jq '.[] | select(.vaddr == 0x400000) | .name'
reify xref "$FILE" --addr 0x3040 --sources insn --json --progress=false
```

`--jq` sees the complete envelope (`.extract.string_value`, `.sections[]`). If a
list expression fails on the envelope, the command retries it on the primary
list. `--fields` projects list records and also cuts the top-level envelope: the
requested keys plus `schema_version`, `ok`, `command`, `stats`, `truncated`,
`error` and non-empty `diagnostics` survive. `--jq-lines EXPR` is shorthand for
`--jq EXPR --jq-lines`; the expression may sit before or after the input path,
and `--jq-lines=EXPR` is never ambiguous. `disasm` pages text output with
`--lines A-B` or `--offset/--limit`; `--json` pages `instructions[]` the same
way. `extract` repeats the decoded value in `value` for every kind.

### v0.2 contract examples

These are the exact command shapes the entry layer is being built against. They
use real paths from this checkout; the commands marked **contract** are not
implemented yet.

```sh
# 1. detect: target and capability manifest; no code parsing
reify detect /bin/ls --json

# 2. index (contract): metadata-only unit list
reify index /bin/ls --kind function --limit 20 --json

# 3. show (contract): one unit; summary does not parse code
reify show /bin/ls --unit unit:fn:0x341e:error_at_line --detail summary --json

# 4. lift: one function; the current binary uses --func
reify lift /bin/ls --func error_at_line --mode lowir --json

# 5. search (contract): SyntaxFlow over the lifted SSA
reify search /bin/ls --query 'memcpy(* as $args) as $call' --limit 20 --json

# 6. evidence (contract): content-addressed observation
reify evidence put --from data/reports/ls-detect.json --dir .reify --json

# 7. program (contract): persist an SSA program for repeated search
reify program save /bin/ls --name ls-ssa --json
```

The design contract for lazy reads, background jobs, handles, cache keys, and
first-screen targets is in [AI-RE-DESIGN.md](docs/AI-RE-DESIGN.md#4-懒加载与后台任务).

## JSON envelope

The data commands return this envelope as JSON by default. `disasm`, `source`
and `explain` print text unless `--json` is set; MCP always returns the
envelope. The shared shape is:

```json
{
  "schema_version": 1,
  "ok": true,
  "command": "detect",
  "backend": "yaklang.reify",
  "detail": "summary",
  "input": {"path": "/bin/ls", "sha256": "..."},
  "kind": "native",
  "format": "elf",
  "arch": "amd64",
  "stats": {"symbols_total": 247, "functions_total": 2},
  "diagnostics": [],
  "truncated": []
}
```

Stable IDs are documented in [AI-RE-DESIGN.md](docs/AI-RE-DESIGN.md#65-id-规则):
`tgt:sha256:…`, `unit:fn:…`, `unit:method:…`, `ev:sha256:…`, and the execution
handle `job:<ULID>`.

## MCP

```sh
reify mcp
```

Current tools: 25 data tools. `reify_detect`, `reify_entry`, `reify_calls`,
`reify_structs`, `reify_lift`, `reify_source`, `reify_trace`, `reify_java`, `reify_symbols`,
`reify_functions`, `reify_sections`, `reify_relocs`, `reify_dynamic`,
`reify_imports`, `reify_debuglink`, `reify_strings`, `reify_dump`,
`reify_addr2line`, `reify_constants`, `reify_xref`, `reify_explain`,
`reify_extract`, `reify_disasm`, `reify_verify`, `reify_table`. `reify batch`
is CLI-only: it runs other commands in-process, while an MCP client batches
requests over JSON-RPC. The v0.2
contract adds `reify_capabilities`, `reify_index`, `reify_show`, `reify_search`,
`reify_evidence`, `reify_program`, and the control-plane tool `reify_job`.

MCP defaults to `detail=summary`; `reify_explain` keeps the full merged result when `detail` is omitted; `tools/list` returns JSON Schemas; stdout
carries JSON-RPC only. The smoke test is:

```sh
go build -o bin/reify ./cmd/reify
python3 scripts/mcp-smoke.py ./bin/reify
```

## Skill

The agent-facing skill is [skills/reify/SKILL.md](skills/reify/SKILL.md). It
covers the complete command surface, one copyable example per command, output
control and pagination, the basic reverse-engineering sequence, and evidence
discipline. It is the operating guide for this checkout, not a pointer list.

Install the binary first, then the skill. Until the first release, build from
source as above and put `bin/reify` on `PATH`. The repository copy is also
installed at `~/.pi/agent/skills/reify/SKILL.md` and
`~/.agents/skills/reify/SKILL.md`:

```sh
curl -fsSL https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.sh | sh
npx skills add yaklang/reify --skill reify -g -y
```

`npx skills add` copies `skills/reify/SKILL.md`; it does not install the
`reify` binary or add it to `PATH`. The skill's preflight stops if `reify` is
missing. Do not put platform binaries in the skill folder: the release matrix
serves all platforms, and the skill stays one reviewable file.

## Data and reproducibility

`data/index.json` records samples, hashes, commands, timings, and status. Reports
under `data/reports/` are committed JSON; large binaries are never committed.
See [data/README.md](data/README.md) and `scripts/collect-binary-data.sh`.

```sh
python3 -m json.tool data/index.json >/dev/null
# regenerate one sample (writes under /mnt/data, not the repo)
scripts/collect-binary-data.sh --out /mnt/data/scan-outputs/reify-data
```

## Verification

- `go test -count=1 ./...`
- `go vet ./...`
- `gofmt -l` must be empty
- `scripts/mcp-smoke.py` exercises initialize, `tools/list`, detect, structs,
  and Java over stdio
- `data/schema.json` validates `data/index.json`

The measured baseline and known failures are in [VERIFICATION.md](docs/VERIFICATION.md).
A timeout is recorded as `status=timeout`; it is never reported as success.

## Limits

- No PDB, CIL, APK, or DEX backend.
- `xref` covers direct instruction, relocation, GOT/PLT and data-pointer
  references. There is no full call graph, binary diff or persistent index;
  unavailable fields carry a reason.
- `structs` is whole-program and can be slow; use `detail=summary` and `--save`.
- `branch-target-outside-region` owner labels are partial when the target is
  outside the selected boundary subset.
- Bun/Node SEA/Deno uses `sections` + `constants` + `extract` + `dump`; there
  is no `bun` subcommand. The embedded module table is heuristic.
- Large targets may time out; the job/handle work is tracked in the design.
- darwin and windows-arm64 builds are marked `unverified` until produced.

## Documentation

- [REVERSE-ENGINEERING-WORKFLOW.md](docs/REVERSE-ENGINEERING-WORKFLOW.md) — basic flow, sampling checks, evidence levels, false-positive checks
- [WRITE-INTERFACE-ASSESSMENT.md](docs/WRITE-INTERFACE-ASSESSMENT.md) — write/modify scope, risks and minimal future interface (assessment only)
- [CLI-MCP-PARITY.md](docs/CLI-MCP-PARITY.md) — command/tool sets, equivalence tests, stdio record
- [AI-RE-DESIGN.md](docs/AI-RE-DESIGN.md) — AI workflow, tool surface, lazy
  loading and jobs, branding, migration
- [ARCHITECTURE.md](docs/ARCHITECTURE.md) — package boundaries
- [AI-NATIVE.md](docs/AI-NATIVE.md) — machine-facing design
- [SUPPORT.md](docs/SUPPORT.md) — support matrix and ownership
- [INVENTORY.md](docs/INVENTORY.md) — backend capability inventory
- [PLAN.md](docs/PLAN.md) — scope and slices
- [RELEASE.md](docs/RELEASE.md) — release process
- [site/index.html](site/index.html) — static project page

## Related

- ssa.to — https://ssa.to
- yaklang — https://github.com/yaklang/yaklang
- javajive — https://github.com/yaklang/javajive
- Releases — https://github.com/yaklang/reify/releases

## License

MIT. See [LICENSE](LICENSE). The backends keep their own licenses: yaklang
(MIT) and javajive (see its `LICENSE`).
