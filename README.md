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
one stable JSON envelope over the CLI, an MCP server, and an agent skill.

This repository does **not** implement a parser, struct-recovery pass, lifter,
or decompiler. Those capabilities belong to the backends; reify selects the
right one, bounds the request, and makes the result reproducible.

The surface is 31 CLI commands and 32 MCP tools. Both share the same envelope,
the same limits, and the same exit codes.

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

### Build from source

Requirements: Go 1.25+, a C toolchain, and PCRE2 support (cgo is required).

```sh
git clone https://github.com/yaklang/reify
cd reify
go build -o bin/reify ./cmd/reify
./bin/reify version
```

`go install github.com/yaklang/reify/cmd/reify@latest` works as well. It still
requires cgo and PCRE2.

### Release archives

The release workflow builds static Linux (`amd64`, `arm64`), macOS (`amd64`,
`arm64`) and Windows (`amd64`, `arm64`) archives on `v*` tags, publishes a
draft GitHub release, and uploads `sha256sums.txt`. Install with:

```sh
curl -fsSL https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.sh | sh
```

The script selects `linux`/`darwin` and `amd64`/`arm64`, downloads the archive,
checks `sha256sums.txt`, and installs to `~/.local/bin`. Override with
`REIFY_VERSION`, `REIFY_INSTALL_DIR`, `REIFY_REPO`, or `REIFY_BASE_URL`. On
Windows, download the matching `.zip` release, extract `reify.exe`, and put it
on `PATH`; the shell installer covers Linux and macOS only.

### Pinned dependencies

`go.mod` pins public `github.com/yaklang/yaklang` and
`github.com/yaklang/javajive` versions and needs no local checkout:

```text
github.com/yaklang/yaklang    v1.4.9-beta9.0.20261211064010-34af7e4dee6d
github.com/yaklang/javajive   v1.3.1
```

One remote replacement maps `github.com/mattn/go-sqlite3` to
`github.com/yaklang/go-sqlite3 v0.0.2`, because yaklang uses the FTS5-enabled
fork and a replace inside a dependency is ignored. Do not add local path
replaces: CI builds on a clean checkout.

## Quick start

```sh
FILE=/bin/ls
FUNC=$(reify functions "$FILE" --limit 1 --jq '.functions[0].name' --jq-lines)
ADDR=$(reify functions "$FILE" --limit 1 --jq '.functions[0].address' --jq-lines)

# What is it?
reify detect "$FILE" --detail summary --json

# Where does execution start, and which function owns an address?
reify entry "$FILE" --json
reify functions "$FILE" --limit 20 --json
reify functions "$FILE" --check-boundary --json

# Read code
reify disasm "$FILE" --func "$FUNC" --json
reify source "$FILE" --func "$FUNC" --json
reify lift "$FILE" --func "$FUNC" --mode all --json

# Find data and references
reify strings "$FILE" --min-len 8 --limit 20 --json
reify search "$FILE" --value 'Usage' --substring --json
reify xref "$FILE" --addr "$ADDR" --json --progress=false
reify explain "$FILE" --addr "$ADDR" --json
```

`FUNC` and `ADDR` come from `functions`, so the examples run on any image.
When the image is stripped, `functions` still reports `.eh_frame` and scanned
boundaries, with `source` and `trusted` so a heuristic boundary is visible;
prefer a `trusted` entry when one exists.

## Command reference

Run `reify --help` for the same list with usage text. Commands are grouped here
by the question they answer.

### Input and identity

| Command | Answers |
| --- | --- |
| `detect` | Format, architecture, language, entry, ELF header, counts |
| `entry` | Entry to `__libc_start_main` to `main` arguments and call site |
| `version` | Binary version, commit, build time, Go version, platform |
| `help` | Usage for the CLI and for one command |

### Address space and symbols

| Command | Answers |
| --- | --- |
| `sections` | Section names with `vaddr`, offset, sizes, flags, executable and file-backed facts |
| `symbols` | Symbols with address, size, kind, binding, library and demangled name |
| `functions` | Recovered boundaries from symbols, `.eh_frame` and scanning; `--check-boundary` reports issues |
| `relocs` | Loader relocations |
| `dynamic` | Dynamic dependencies and dynamic symbols |
| `imports` | Dynamic imports with an optional PLT join |
| `debuglink` | `.gnu_debuglink` name and CRC, with optional external debug file |

### Disassembly and code

| Command | Answers |
| --- | --- |
| `disasm` | Assembly for one function, address range, function list or whole image |
| `lift` | `--mode asm`, `lowir`, `ssair`, `source` or `all` for one function |
| `source` | Pseudo-C for one function, with line addresses, source map and `--code-only` |
| `trace` | One pseudo-source line or one address back to machine bytes |
| `calls` | Direct callers and callees around one function, with depth and sites |
| `structs` | Aggregate layouts recovered from SSA memory facts |
| `table` | Fixed-stride array decoded into named fields |

### Data, strings and references

| Command | Answers |
| --- | --- |
| `strings` | Printable runs by minimum length, section, encoding or address range |
| `search` | Any constant by value: string, bytes, integer, float or pointer |
| `constants` | Legacy name of `search`; same flags and `constants[]` report field |
| `extract` | One value or a batch at an address, file offset, section or range |
| `xref` | References from instructions, relocations, GOT/PLT and data pointers, plus coverage |
| `explain` | Function, section, symbols, xrefs and assembly for one address in one call |
| `dump` | A section or range as hex and ASCII |
| `addr2line` | An address through DWARF line information |

### Verification

| Command | Answers |
| --- | --- |
| `verify` | One address read through independent paths, with function-boundary and line-table comparison |

### Java

| Command | Answers |
| --- | --- |
| `java` | Classes and methods in `.class`/`.jar`; decompile one class |

### Project store

| Command | Answers |
| --- | --- |
| `project create` | Import binary metadata into a durable SQLite store keyed by SHA-256 |
| `project list` | List stored projects |
| `project stats` | Store size and per-project counts |
| `project gc` | Reclaim space; dry run by default |
| `project clear` | Remove one binary by SHA-256 or path |
| `project analyze` | Materialise LowIR, pseudo-source and SSAIR per function |
| `project read` | Read a stored view without parsing the binary again |

`project list` and `project stats` also aggregate the report cache written by
ordinary commands, so a binary appears once whether or not `create` ran.

### Batch and server

| Command | Answers |
| --- | --- |
| `batch` | Several commands in one process, one report per request |
| `mcp` | MCP server on stdio |

## Task recipes

Addresses, sections and function names below are examples; take real ones from
`functions` or `sections`.

### Locate and read one value

```sh
reify extract "$FILE" --addr 0x3040 --kind u32 --json
reify extract "$FILE" --addr 0x3040 --kind bytes --size 32 --context 8 --json
reify extract "$FILE" --range 0x3040:0x3060 --kind bytes --json
reify extract "$FILE" --addr 0x18 --kind u64 --file-offset --json
reify extract "$FILE" --section .rodata --kind bytes --size 16 --json
reify extract "$FILE" --addresses 0x3040,0x3050 --kind string_c --json
printf '0x3040\n0x3050\n' > /tmp/addrs.txt
reify extract "$FILE" --addrs-file /tmp/addrs.txt --kind string_c --json
```

Kinds: `string_c`, `string_fixed`, `bytes`, `u8`/`u16`/`u32`/`u64`,
`i8`/`i16`/`i32`/`i64`, `f32`, `f64`, `ptr`.

### Enumerate strings and constants

```sh
reify strings "$FILE" --min-len 8 --section .rodata --limit 20 --json
reify strings "$FILE" --used-by main --with-refs --json
reify strings "$FILE" --filter 'value contains Authorization' --fields address,section,value --format table
reify search "$FILE" --value 'Basic realm' --kind string_c --substring --around 8 --json
reify search "$FILE" --value '^Usage:' --regex --json
reify search "$FILE" --value 0x1000 --kind u32 --json
reify constants "$FILE" --value 'credential' --substring --with-refs --json
```

### Disassemble, lift and read pseudo-C

```sh
FUNC=$(reify functions "$FILE" --limit 1 --jq '.functions[0].name' --jq-lines)
SECOND=$(reify functions "$FILE" --limit 2 --jq '.functions[1].name' --jq-lines)
ADDR=$(reify functions "$FILE" --limit 1 --jq '.functions[0].address' --jq-lines)

RANGE=$(printf '0x%x:0x%x' "$ADDR" "$((ADDR + 0x20))")

reify disasm "$FILE" --func "$FUNC"
reify disasm "$FILE" --func "$FUNC" --annotate calls,imports,strings --json
reify disasm "$FILE" --funcs "$FUNC,$SECOND" --json
reify disasm "$FILE" --range "$RANGE" --resolve-targets --json
reify disasm "$FILE" --all --lines 1-200 --format text
reify lift "$FILE" --func "$FUNC" --mode source --json
reify source "$FILE" --func "$FUNC" --code-only --line-addresses --json
reify trace "$FILE" --addr "$ADDR" --json
DATA=$(reify sections "$FILE" --name .data --jq '.sections[0].vaddr' --jq-lines)
reify table "$FILE" --addr "$DATA" --stride 32 --count 8 \
  --field name:ptr@0 --field value:u64@8 --json
```

`lift` parses only `--func`. `--callees`, `--callers` and `--class-scope` add
metadata to `related_functions` without parsing another body. `--mode` accepts
`asm`, `lowir`, `ssair`, `source` or `all`. `trace --func NAME --line N` maps
one pseudo-source line; use a line the source renders as code.

### Find references

```sh
ADDR=$(reify functions "$FILE" --limit 1 --jq '.functions[0].address' --jq-lines)
NEXT=$(reify functions "$FILE" --limit 2 --jq '.functions[1].address' --jq-lines)

reify xref "$FILE" --addr "$ADDR" --json --progress=false
reify xref "$FILE" --addresses "$ADDR,$NEXT" --json --progress=false
printf '%s\n%s\n' "$ADDR" "$NEXT" > /tmp/addrs.txt
reify xref "$FILE" --addrs-file /tmp/addrs.txt --json --progress=false
reify xref "$FILE" --from-strings 'Usage' --with-values --json
reify explain "$FILE" --addr "$ADDR" --json
reify verify "$FILE" --addr "$ADDR" --debug-file auto --json
```

`--from-strings` takes any value the image contains; `'Usage'` is an example.

To count references by function, keep one scan:

```sh
reify xref "$FILE" --addresses 0x3040,0x3050 --json --progress=false \
  --jq '.xrefs | group_by(.function_name) | map({name:.[0].function_name, n:length})'
```

### Java

```sh
JAR=/path/to/app.jar
reify java "$JAR" --json
reify java "$JAR" --class com.example.App --json
reify java "$JAR" --class com.example.App --source --json
```

### Durable projects

```sh
STORE=/tmp/reify-store
reify project create "$FILE" --store "$STORE" --json
reify project list --store "$STORE" --json
reify project analyze <id> --all --store "$STORE" --json
reify project read <id> --func main --mode source --store "$STORE" --json
reify project stats --store "$STORE" --json
reify project gc --max-size 2GB --older-than 7d --store "$STORE" --json
reify project clear --binary "$FILE" --store "$STORE" --json
```

`--store` defaults to `$YAKIT_HOME/reify-projects` or
`~/yakit-projects/reify-projects`.

### Batch

```sh
reify batch --file requests.json --json
echo '["sections", "/bin/ls"]' | reify batch
```

Requests may be a JSON array, one request per line (JSONL), or
`{"requests": [...]}`. Each request is `{"id": "...", "args": [...]}` or a bare
args array. `results[i].report` is the exact single-command envelope; exit code
is 0 when every request succeeds, 2 for malformed input, 5 when any request
fails. `--fail-fast` marks later requests skipped.

### MCP and version

```sh
reify mcp
reify version
reify --help
```

## Output contract

Successful JSON responses carry `schema_version: 1`, `ok: true`, `command`,
`input`, `stats`, `truncated`, `diagnostics` and the command-specific fields.
Failures keep the same shape with `ok: false` and `error.code`. Lists are
complete unless a limit, `--summary` or a section clamp reduces them; every
reduction is reported in `truncated` and in `stats.*_total` versus
`stats.*_returned`.

`stats` is flat, except `stats.boundaries.*` and `stats.clipped`. Both surfaces
measure the same JSON value: `clipped` is true when a list was reduced by a
limit, `--summary` or a section clamp. The positional path and `--file PATH`
are interchangeable; `--addr` and `--address` are synonyms wherever an address
is accepted. A misspelled flag is a usage error (rc=2) with a suggestion, never
a warning.

| Concern | Flag | Behavior |
| --- | --- | --- |
| Envelope | `--json` | Unified JSON envelope |
| Selection | `--fields A,B` | Keep these fields in list records and the envelope |
| Filtering | `--filter K=V` | Operators `=`, `!=`, `>=`, `<=`, `>`, `<`, `contains`, `~`, `!~`; `key!=value` and `key=!value` exclude |
| Ordering | `--sort FIELD[:asc\|desc]` | Sort before paging |
| Paging | `--limit N`, `--offset N` | Default 200; `0` keeps 200; `-1` means all; `detect` and `symbols` default to all |
| Slicing | `--lines A-B` | 1-based and inclusive for `disasm`; `A-` runs to the last line |
| Shape | `--summary` | Keep counts and first/last samples of large lists |
| Detail | `--detail summary\|body\|full` | CLI default is `full`; MCP default is `summary` |
| Addresses | `--hex` | Addresses and offsets as `0x` strings in structured output |
| Query | `--jq EXPR`, `--jq-lines [EXPR]` | `--jq` runs on the full envelope; `keys` lists top-level fields; `--jq-lines` prints one raw result per line |
| Evidence | `--save`, `--deterministic` | Write a content-addressed report cache entry; `--deterministic` removes timings |
| Time | `--timeout DURATION` | Per-call deadline, default 10m; `detect` 60s, `java` 5m |

Exit codes: `0` ok, `1` internal, `2` usage, `3` input not found, `4`
unsupported input, `5` backend failure, `6` timeout.

Backends: native ELF/PE/Mach-O/COFF/ar through yaklang `common/yak/reify`;
`.class`/`.jar`/`.war`/`.zip` through `github.com/yaklang/javajive`.

## Execution rules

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

## Reverse-engineering flow

Use this order; jump directly when the question is already narrow.

1. `detect` establishes format, architecture, language, runtime and counts.
2. `sections` establishes `vaddr`/`offset`, executable ranges and file-backed ranges.
3. `symbols` and `functions` establish names and boundaries; trust `trusted` first.
4. `strings`, `search` and `extract` locate strings, constants and one value.
5. `xref` finds instruction, relocation, GOT/PLT and data-pointer references;
   `explain` merges the containing function, section, symbols and assembly.
6. `disasm`, `lift` and `source` read code in the representation that answers
   the question; `trace` maps a source line back to machine bytes.
7. `verify` samples one address through independent paths before an answer is
   reported.

## MCP

`reify mcp` serves 32 tools over JSON-RPC on stdio. The tool set mirrors the CLI
data surface and splits the project store into `reify_project_create`,
`reify_project_list`, `reify_project_stats`, `reify_project_gc`,
`reify_project_analyze` and `reify_project_read`. `batch` is CLI-only.

- `reify_constants` is the legacy alias of `reify_search`.
- `--detail` defaults to `summary`, so large arrays stay out of the model
  context unless `full` is requested.
- Every tool returns the same envelope as the CLI, including `stats`,
  `truncated` and `coverage` where applicable.

`scripts/mcp-smoke.py ./bin/reify` exercises `initialize`, `tools/list`,
`detect`, `structs` and Java over stdio.

## Skill

`skills/reify/SKILL.md` is a problem-to-command cookbook for agents: entry
recovery, strings and references, call graphs, symbolization, data reads, batch
addresses, section dumps, boundary confidence, empty-result diagnosis, large
files, external debuginfo and DWARF line lookup.

Install it by copying `skills/reify` into the agent's skill directory, or point
the agent at this repository and make `reify` resolvable. The skill's preflight
stops if `reify` is missing. Do not put platform binaries in the skill folder:
the release matrix serves all platforms, and the skill stays one reviewable
file.

## Data and reproducibility

`data/index.json` records samples, hashes, commands, timings and status
(`data/schema.json` is the schema). Reports under `data/reports/` are committed
JSON; large binaries are never committed. See [data/README.md](data/README.md)
and `scripts/collect-binary-data.sh`.

```sh
python3 -m json.tool data/index.json >/dev/null
# regenerate one sample (writes under /mnt/data, not the repo)
scripts/collect-binary-data.sh --out /mnt/data/scan-outputs/reify-data
```

## Verification

- `go test -count=1 ./...`
- `go vet ./...`
- `gofmt -l` must be empty
- `GOEXPERIMENT=dwarf5 go build -trimpath -o bin/reify ./cmd/reify`
- `scripts/mcp-smoke.py ./bin/reify` exercises initialize, `tools/list`, detect,
  structs and Java over stdio
- `data/schema.json` validates `data/index.json`

The measured baseline and known failures are in
[VERIFICATION.md](docs/VERIFICATION.md). A timeout is recorded as
`status=timeout`; it is never reported as success.

## Limits

- No PDB, CIL, APK or DEX backend.
- `xref` covers direct instruction, relocation, GOT/PLT and data-pointer
  references. There is no full call graph, binary diff or persistent index;
  unavailable fields carry a reason.
- `structs` is whole-program and can be slow; use `--detail summary` and
  `--save`.
- `branch-target-outside-region` owner labels are partial when the target is
  outside the selected boundary subset.
- Bun/Node SEA/Deno uses `sections` + `search` + `extract` + `dump`; there is
  no `bun` subcommand. The embedded module table is heuristic.
- Large targets can exceed the per-call deadline; raise `--timeout` or page
  the request.
- darwin and windows-arm64 builds are marked `unverified` until the release
  workflow produces them.

## Documentation

- [ARCHITECTURE.md](docs/ARCHITECTURE.md) — package boundaries and data flow
- [CLI-MCP-PARITY.md](docs/CLI-MCP-PARITY.md) — command and tool mapping
- [SUPPORT.md](docs/SUPPORT.md) — formats, architectures and capability matrix
- [REVERSE-ENGINEERING-WORKFLOW.md](docs/REVERSE-ENGINEERING-WORKFLOW.md) — basic flow, sampling checks, evidence levels, false-positive checks
- [ADDRESS-FIELDS.md](docs/ADDRESS-FIELDS.md) — `vaddr`, `offset` and `file_offset` semantics
- [AI-NATIVE.md](docs/AI-NATIVE.md) — agent-facing workflow
- [VERIFICATION.md](docs/VERIFICATION.md) — measured baseline and known failures
- [DOGFOOD-AUDIT.md](docs/DOGFOOD-AUDIT.md) — real-binary audit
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
