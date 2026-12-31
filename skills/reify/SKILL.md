---
name: reify
description: Inspect native binaries (ELF/PE/Mach-O/COFF/ar/MZ/raw firmware), WebAssembly, .NET assemblies (.msil mainline) and Java bytecode (.class/.jar/.war/.jmod/.dex) through the four unified reify MCP tools or the reify CLI. Use when the answer must be structured, reproducible and carry source/confidence/coverage provenance.
allowed-tools: Bash(reify:*) Read
---

# reify

reify answers binary questions with one JSON envelope shared by MCP and CLI.
Every answer carries `ok`, `stats`, `diagnostics`, `truncated`, and evidence
fields such as `source`, `confidence` and `coverage`.

## Routing

1. If `reify_inspect`, `reify_analyze`, `reify_search` or `reify_project` MCP
   tools are available, call them directly with structured parameters.
2. Otherwise run the `reify` CLI. Use `skills/reify/references/cli-cookbook.md`
   for CLI-only output shaping (`--jq`, `--fields`, `--filter`, `--sort`,
   `--format tsv|table`, `batch`) and expanded examples.
3. Both paths call the same Yaklang `common/yak/binary/service` layer, so a
   request and its report shape match on both surfaces.

## MCP tool contract (4 tools)

| Question | MCP tool and parameters | CLI command |
| --- | --- | --- |
| Detect format, architecture, entry, symbols, functions | `reify_inspect` `{path, view:"detect", detail}` | `reify detect FILE --json` |
| Recover entry -> main chain | `reify_inspect` `{path, view:"entry"}` | `reify entry FILE --json` |
| List sections / filter one address | `reify_inspect` `{path, view:"sections", address?, filter?}` | `reify sections FILE --json` |
| List symbols | `reify_inspect` `{path, view:"symbols", max_symbols?, symbols_offset?, include?, kind?}` | `reify symbols FILE --json` |
| Recover function boundaries / check one | `reify_inspect` `{path, view:"functions", check_boundary?, address?}` | `reify functions FILE --json` |
| Imports, relocations, dynamic dependencies | `reify_inspect` `{path, view:"imports"|"relocs"|"dynamic"}` | `reify imports|relocs|dynamic FILE --json` |
| Debuglink and address verification | `reify_inspect` `{path, view:"debuglink"|"verify", address?}` | `reify debuglink|verify FILE --json` |
| Disassemble a function, range or all code | `reify_analyze` `{path, action:"disasm", function|range|address|size|all}` | `reify disasm FILE --func NAME --json` |
| Read pseudo-C | `reify_analyze` `{path, action:"source", function, detail:"body"|"full"}` | `reify source FILE --func NAME --json` |
| Switch representation | `reify_analyze` `{path, action:"lift", mode:"asm"|"lowir"|"ssair"|"source", function}` | `reify lift FILE --mode ssair --func NAME` |
| Recover aggregate layouts | `reify_analyze` `{path, action:"structs", detail:"summary"|"full"}` | `reify structs FILE --json` |
| Explain one address | `reify_analyze` `{path, action:"explain", address}` | `reify explain FILE --addr A --json` |
| Call graph around one function | `reify_analyze` `{path, action:"calls", function, depth?, reverse?}` | `reify calls FILE --func NAME --json` |
| Map address to source line / trace line to bytes | `reify_analyze` `{path, action:"addr2line", address}` / `action:"trace", function, line` | `reify addr2line|trace FILE ...` |
| Java class/jar listing or decompile | `reify_analyze` `{path, action:"java", class?, source?, max_classes?}` | `reify java FILE --json` |
| Find a string/constant by value | `reify_search` `{path, action:"search", value, substring?, regex?, kind?}` | `reify search FILE --value V --json` |
| Enumerate strings / join references | `reify_search` `{path, action:"strings", min_len?, with_refs?}` | `reify strings FILE --json` |
| Find references (xref) | `reify_search` `{path, action:"xref", address|addresses|from_strings, sources?}` | `reify xref FILE --addr A --json` |
| Decode typed data at an address | `reify_search` `{path, action:"extract", address, kind, size?}` | `reify extract FILE --addr A --kind string_c` |
| Decode a fixed-stride table | `reify_search` `{path, action:"table", address, stride, count, fields}` | `reify table FILE --at A --stride 16 --field F` |
| Dump bytes by section or range | `reify_search` `{path, action:"dump", section?|address?|range?, size?}` | `reify dump FILE --section .rodata --json` |
| Durable large-binary project | `reify_project` `{op:"create"|"list"|"stats"|"analyze"|"read"|"gc", ...}` | `reify project create FILE --store DIR` |

`detail` is `summary|body|full`; `reify_inspect` defaults to `summary`,
`reify_search` and `reify_analyze` default to `full` (structs and class-free
Java default to `summary`). `limit` caps the primary list (default 200, `-1`
means all), `offset` skips rows, and `timeout_seconds` accepts 1..600.

## Shared three-step localization

1. **Identify and orient**: inspect detect/entry; read `format`, `arch`,
   `kind`, `entry.address`, `entry.source`, and `language`.
2. **Locate code and data**: filter sections/functions/strings/xrefs by the
   target address, name or value; use xrefs to connect strings and constants to
   functions.
3. **Read and verify**: disassemble/source/lift the owning function, map an
   address with `addr2line`/`verify`, and check `boundary_issues` before trusting
   a function boundary.

## Evidence and confidence

- `source` names the evidence path (`symbol`, `fde`, `scan`, `section_scan`,
  `byte_scan`, `stack_slot`, etc.). Trust explicit symbols/fde before scan
  heuristics and confirm with xrefs or disassembly.
- `confidence` (`exact`, `substring`, `high`, `medium`, `low`, `heuristic`)
  qualifies a row; do not promote heuristic rows to exact facts.
- `coverage.complete=false`, `truncated[]` and `stats.clipped=true` mean the
  answer is partial. Read `diagnostics[].code` before retrying.
- Business failures keep the envelope: `ok:false`, `error.code`, `diagnostics`,
  `stats`. Common codes: `input_not_found`, `unsupported_input`,
  `class_not_found`, `sourcemap_unavailable`, `E_ADDR_UNMAPPED`, `usage_error`.
  Invalid parameters return a Go error / JSON-RPC `-32602`.
- On `sourcemap_unavailable`, rerun the source render with `--sourcemap` (CLI)
  or `source` + `sourcemap:true` before tracing a line.

## Large binaries and `reify_project`

1. `reify project create <file> --store <dir>` imports metadata and indexes; it
   does not parse every function.
2. `reify project analyze <project_id> --func NAME --store <dir>` renders and
   persists LowIR, pseudo-source and SSAIR for one function; `--all` walks the
   project and resumes from cached layers. `--force` recomputes.
3. `reify project read <project_id> --func NAME --mode source|ssair --store <dir>`
   reads stored text without reparsing the binary.
4. `reify project list|stats --store <dir>` inspects the store; use
   `project gc --max-size SIZE` and `--dry-run=false` only when asked to evict.
   `project clear --binary <sha256|path>` deletes one binary.

Persistent state is the SQLite project store plus the in-process artifact
cache. There is no JSON report cache: `--no-cache`, `--refresh` and
`--cache-status` remain accepted CLI/MCP compatibility parameters, but analysis
reports are recomputed unless served from `project` or the artifact cache.

## .NET and Java

- `.NET` PE inputs are detected as `kind=dotnet` and handled by the Yaklang
  `msil` parser/loader main line (no separate CIL decompiler backend).
- Java `.class`/`.jar`/`.war`/MR-JAR/.jmod/.apk/.dex inputs use `javajive`
  through the same shared service and return the same envelope fields.

## Quick start: MCP

```json
{"tool":"reify_inspect","arguments":{"path":"/bin/ls","view":"detect","detail":"summary"}}
{"tool":"reify_analyze","arguments":{"path":"/bin/ls","action":"disasm","function":"main","detail":"full"}}
{"tool":"reify_search","arguments":{"path":"/bin/ls","action":"strings","min_len":4,"limit":20}}
{"tool":"reify_project","arguments":{"op":"create","path":"/bin/ls","store":"/tmp/reify-store"}}
```

Read `ok`, `error.code`, `diagnostics`, `stats.clipped`, `truncated` and
`coverage.complete` before reading rows. Use `detail:"summary"` to orient, then
request one focused function or range with `detail:"full"` or `"body"`.

## Quick start: CLI

```sh
reify detect /bin/ls --json --deterministic
reify strings /bin/ls --with-refs --limit 20 --json
reify disasm /bin/ls --func main --json --detail full
reify source /bin/ls --func main --json --detail body
reify search /bin/ls --value GNU --substring --limit 5 --json
reify xref /bin/ls --from-strings GNU --sources data --json
reify project create /bin/ls --store /tmp/reify-store --json
```

For CLI-only shaping (`--jq`, `--fields`, `--filter`, `--sort`, `--format`,
`batch`) and more complete examples, read
`references/cli-cookbook.md`.

## Failure and retry

| Symptom | Meaning | Next action |
| --- | --- | --- |
| `usage_error` / JSON-RPC `-32602` | Bad or mutually exclusive parameters | Fix parameters; do not retry unchanged |
| `input_not_found` | File missing or unreadable | Verify path or retry with `debug_file` |
| `unsupported_input` | Format not supported for this view/action | Inspect `kind`/`format`; use Java/.NET-specific path |
| `class_not_found` | Java class selector missing | List classes first, then decompile one class |
| `E_ADDR_UNMAPPED` | Address outside mapped sections | Read sections and choose a mapped address |
| `sourcemap_unavailable` | Source lacks line map | Render with `sourcemap:true` before trace |
| `truncated[]` / `stats.clipped` | Answer is partial | Narrow filter or page with `limit`/`offset` |
| `timeout` | Backend exceeded deadline | Raise `timeout_seconds` (1..600) or use `project` |

When a value search misses, check `sections`/`encoding` and whether the bytes
are mapped; `coverage` explains scanned sections and bytes. Do not repeat the
same query expecting a different answer without changing a parameter.

## Output contract

- `ok:true` reports carry the full envelope plus command-specific fields.
- `stats` includes `returned`, `total`, `limit`, `output_bytes`, `clipped` and
  command counters (`symbols_total`, `functions_total`, etc).
- `truncated` names cut arrays/text; `diagnostics` carries code and message.
- Use `hex:true` for `0x...` address strings; sizes and counts stay numbers.
- Both MCP and CLI return the same field names so results can be compared
  directly; never scrape human-readable text for machine decisions.
