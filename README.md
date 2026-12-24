<p align="center">
  <img src="assets/logo.svg" width="96" alt="reify logo">
</p>

<h1 align="center">reify</h1>

<p align="center">
  <a href="https://github.com/yaklang/reify/actions/workflows/ci.yml"><img
    src="https://github.com/yaklang/reify/actions/workflows/ci.yml/badge.svg"
    alt="CI status"></a>
  <a href="https://github.com/yaklang/reify/actions/workflows/cross-arch-diff.yml"><img
    src="https://github.com/yaklang/reify/actions/workflows/cross-arch-diff.yml/badge.svg"
    alt="Cross-arch QEMU diff CI"></a>
  <a href="https://reify.yaklang.com"><img
    src="https://img.shields.io/badge/site-reify.yaklang.com-1b4d7e"
    alt="Official Website"></a>
</p>

<p align="center"><strong>English</strong> · <a href="README.zh-CN.md">简体中文</a> · <a href="https://reify.yaklang.com">Website (reify.yaklang.com)</a></p>

<p align="center"><strong>Backend-backed, AI-native reverse-engineering entry point (v0.4.0).</strong></p>

`reify` is the single-binary entry layer for agents and tools that inspect binaries. It dispatches
native, firmware, eBPF/sBPF, WebAssembly, and embedded/DSP images to
[yaklang reify](https://github.com/yaklang/yaklang) (**24 registered architecture parsers, 10 container/firmware loaders**),
Java/JVM archives to [javajive](https://github.com/yaklang/javajive) (**v1.4.1, pure Go, zero JDK**), and
`.NET` ECMA-335 assemblies to its built-in CIL metadata & method-body decompiler, then returns
one deterministic JSON envelope (`schema_version: 1`) over the CLI, an MCP server, and an agent skill.

Native/JVM parsing, lifting, struct recovery, and Java decompilation live in their upstream
backends; `reify` selects the right backend, bounds every request, adds `.NET CIL` decompilation,
and makes every answer byte-traceable and reproducible.

The surface is **31 CLI commands** and **32 MCP tools**. Both share the same envelope,
the same limits, and the same exit codes.

## Why another layer

| Concern | Owner |
| --- | --- |
| ELF / PE / Mach-O / COFF / ar / MZ / Raw / iHEX / SREC / WASM loading, 24 arch parsers, disassembly, LowIR, SSA, pseudo-C | yaklang `common/yak/reify` |
| Struct recovery | yaklang `common/yak/reify/core/structrecover` |
| Java `.class` / `.jar` / `.war` / MR-JAR / Fat-JAR / `.jmod` / `.apk` / `.dex` indexing & decompilation (Java 22–24) | `yaklang/javajive` (`v1.4.1`) |
| `.NET` ECMA-335 metadata, Tiny/Fat CIL decoding, evaluation-stack SSA & C# decompilation | `internal/backend/dotnet` |
| Selection, limits, JSON envelope, durable SQLite project store, MCP, skill, evidence | this repository |

The dependency direction is fixed:

```text
cmd/reify  ->  internal/cli  ->  internal/service  ->  internal/backend/{native,java,dotnet}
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
draft GitHub release, and uploads `sha256sums.txt`. Install on Linux or macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.sh | sh
```

Install on Windows with PowerShell:

```powershell
powershell -ExecutionPolicy Bypass -c "irm https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.ps1 | iex"
```

Both scripts detect the OS and CPU architecture, download the matching
archive, verify `sha256sums.txt`, install the binary, and run `version`.
Defaults are `~/.local/bin` on Linux/macOS and `%LOCALAPPDATA%\reify\bin` on
Windows. Windows also adds the install directory to the user `PATH`. Override
with `REIFY_VERSION`, `REIFY_INSTALL_DIR`, `REIFY_REPO`, or `REIFY_BASE_URL`.

### Pinned dependencies

`go.mod` pins public merged `github.com/yaklang/yaklang` and
`github.com/yaklang/javajive` versions and needs no local checkout:

```text
github.com/yaklang/yaklang    v1.4.9-beta9.0.20261224031824-f291472a9cb5
github.com/yaklang/javajive   v1.4.2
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
| `mcp` | MCP server over stdio, Streamable HTTP or legacy HTTP+SSE |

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

### Java, .NET CIL, WebAssembly and bare-metal firmware

```sh
# Java / MR-JAR / Fat-JAR / WAR / Java 22-24 (pure Go, zero JDK)
JAR=/path/to/app.jar
reify java "$JAR" --json
reify java "$JAR" --jdk-version 21 --class com.example.App --source --json

# .NET ECMA-335 CIL metadata + C# method-body decompilation
reify detect app.exe --detail summary --json
reify source app.exe --func 'Namespace.Program::Main' --json

# WebAssembly Core 1.0 & eBPF / sBPF
reify source module.wasm --func add1 --json
reify disasm prog.bpf.o --json

# Bare-metal firmware (Raw Binary, Intel HEX, Motorola S-Record, Cortex-M)
reify detect firmware.bin --loader raw --arch cortex-m --bits 32 --endian little --base-addr 0x08000000 --json
reify detect firmware.hex --arch cortex-m --json
reify disasm firmware.srec --arch cortex-m --func Reset_Handler --json

# Self-contained C export (bundles transitive reachable callees)
reify source "$FILE" --self-contained --no-cache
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
reify mcp --listen 127.0.0.1:7331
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
| Paging | `--limit N`, `--offset N` | Default 200 (`0` keeps 200); `-1` means all; `detect` defaults to `4096` functions/relocations (`--limit -1` for all); `symbols` defaults to all |
| Slicing | `--lines A-B` | 1-based and inclusive for `disasm`; `A-` runs to the last line |
| Shape | `--summary` | Keep counts and first/last samples of large lists |
| Detail | `--detail summary\|body\|full` | Defaults match the CLI per command: `structs` uses `summary`, other tools use `full` |
| Addresses | `--hex` | Addresses and offsets as `0x` strings in structured output |
| Query | `--jq EXPR`, `--jq-lines [EXPR]` | `--jq` runs on the full envelope; `keys` lists top-level fields; `--jq-lines` prints one raw result per line |
| Evidence | `--save`, `--deterministic` | Write a content-addressed report cache entry; `--deterministic` removes timings |
| Time | `--timeout DURATION` | Per-call deadline, default 10m; `detect` 60s, `java` 5m |

Exit codes: `0` ok, `1` internal, `2` usage, `3` input not found, `4`
unsupported input, `5` backend failure, `6` timeout.

Backends: native/firmware/eBPF/sBPF/WebAssembly/embedded & VLIW DSP
(`ELF`/`PE`/`Mach-O`/`COFF`/`ar`/`MZ`/`raw`/`ihex`/`srec`/`wasm`, **24 architecture parsers**)
through yaklang `common/yak/reify`; `.class`/`.jar`/`.war`/`MR-JAR`/`.jmod`/`.apk`/`.dex`
through `github.com/yaklang/javajive` (`v1.4.1`); `.NET` ECMA-335 metadata & CIL-to-C#
decompilation through `internal/backend/dotnet`.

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

`reify mcp` serves 32 tools over JSON-RPC. stdio is the default transport;
`reify mcp --listen 127.0.0.1:7331` exposes two HTTP transports on one
listener:

- **Streamable HTTP** (MCP 2025-06-18 / 2025-03-26) at `/mcp`.
  `POST /mcp` requires `Content-Type: application/json` and an `Accept`
  header listing both `application/json` and `text/event-stream`.
  `initialize` returns an `Mcp-Session-Id`; later requests send it with
  `MCP-Protocol-Version`. Requests return JSON by default. An `Accept`
  header that ranks `text/event-stream` above `application/json` selects an
  SSE response stream: the server sends keepalive comments while work runs,
  then one `message` event carrying the JSON-RPC response and closes the
  stream. Notifications and client responses return `202 Accepted`, and
  `DELETE /mcp` ends the session. `GET /mcp` with `Accept: text/event-stream`
  opens the session SSE stream for server-initiated messages and keepalives;
  the current tool surface emits no server-initiated notifications.
- **Legacy HTTP+SSE** (MCP 2024-11-05) at `/sse` and `/messages`.
  `GET /sse` emits an `endpoint` event with `/messages?sessionId=...`;
  `POST` to that endpoint returns `202 Accepted`, and responses stream as
  SSE `message` events.

Non-loopback `--listen` addresses require `--auth-token` or
`REIFY_MCP_AUTH_TOKEN` (Bearer). Origin headers are validated; only
loopback origins are accepted. Plain HTTP is intended for localhost or a
local TLS reverse proxy. All three transports share the same 32-tool session
core.

The tool set mirrors the CLI
data surface and splits the project store into `reify_project_create`,
`reify_project_list`, `reify_project_stats`, `reify_project_gc`,
`reify_project_analyze` and `reify_project_read`. `batch` is CLI-only.

- `reify_constants` is the legacy alias of `reify_search`.
- `--detail` defaults match the corresponding CLI command (`summary` for
  `structs`, `full` otherwise), so an MCP call and its CLI equivalent return
  the same envelope for the same arguments.
- Every tool returns the same envelope as the CLI, including `stats`,
  `truncated` and `coverage` where applicable.

`scripts/mcp-smoke.py ./bin/reify` exercises `initialize`, `tools/list`,
`detect`, `structs` and Java over stdio. `go test ./internal/mcp` also covers
both HTTP transports, session lifecycle, Origin and bearer-token checks,
request limits, and cancellation.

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

## Measured v0.4.0 baseline

All numbers below are measured directly on `reify v0.4.0` (`--no-cache`, `go1.25.0 X:dwarf5`;
full JSON reports and SHA-256 hashes are committed in `data/index.json` and `data/reports/`):

| Workload | Command | Measured (`v0.4.0`) | Highlights |
| --- | --- | --- | --- |
| `libnode.so.108` (46 MiB C++ ELF64) | `detect --detail summary` / default `4096` | `354 ms` / `538 ms` | `148,674` symbols, `86,328` functions; direct JSON (`2.15 MB`) eliminates 4× DOM round-trips (`G01`) |
| `libz3` (23 MiB C++ ELF64) | `detect --detail summary` | `65 ms` | `43,862` functions recovered |
| `librsvg2` (11 MiB Rust ELF64) | `detect --detail summary` | `336 ms` | `30,816` functions, `language=rust` |
| `15,000`-state CFF (`fla-15000`) | `source --no-cache` | `1.34–1.45 s` | `11.33 MB` C output; **4.4× faster** than v0.1 (`6.35 s`) and **-57%** vs v0.2 (`3.37 s`) (`G02`) |
| `libsqlite3` (1.4 MiB PIC ELF64) | `detect` / `structs --max-structs 20` | `83 ms` / `1.43 s` | `3,923` functions; `87` structs recovered with bounded scan |
| `71,000`-method `.NET` DLL | `detect --detail summary` / default / `--limit -1` | `32 ms` / `49 ms` / `536 ms` | 4-byte Coded Index fast path; full CIL method-body C# decompile verified via `.NET` SDK L2 test |
| `libreoffice-uno.jar` (2.2 MiB JAR) | `java --max-classes 50` | `36 ms` | `3,438` classes via pure-Go `javajive v1.4.1` (`-69%` to `-72%` peak RSS, `379` artifacts / `1.60M` classes / `72` oracles) |
| Deflated Spring Boot WAR (`G03`) | `java` + `BOOT-INF/classes` shadow | `2.21 s` | `433,189 / 433,189` classes indexed accurately with zero silent truncation |
| `ET_REL` `switch32.o` / `vtable.o` | `relocs --limit -1` | `24 ms` | `34/34` `.rela.rodata` + jump table and `3/3` vtable relocations (`G10`) |
| `WASM` / Cortex-M `iHEX` / `.NET CIL` | `source` / `detect` | `23–24 ms` | End-to-end CLI & MCP parity + L2 equivalence tests across P0/P1/P2 targets |

## Verification

- `go test -count=1 ./...`
- `go vet ./...`
- `gofmt -l` must be empty
- `GOEXPERIMENT=dwarf5 go build -trimpath -o bin/reify ./cmd/reify`
- `scripts/mcp-smoke.py ./bin/reify` exercises initialize, `tools/list` (32 tools), detect,
  imports, debuglink, reachability, and boundary checks over stdio
- `scripts/cross-arch-diff.sh` validates 8 Linux CPU architectures under QEMU (`amd64`, `386`, `arm64`, `arm`, `riscv64`, `mips64el`, `ppc64le`, `s390x`)
- `data/schema.json` validates `data/index.json` (22 live `v0.4.0` sample reports)

The measured baseline and known failures are in
[VERIFICATION.md](docs/VERIFICATION.md). A timeout is recorded as
`status=timeout`; it is never reported as success.

## Limits

- No Windows PDB reader yet; dynamic scripting languages (PHP/Python/JS/TS) return `unsupported_input`.
- `.NET CIL` supports ECMA-335 metadata, Tiny/Fat method bodies, generics, checked overflow, and `try`/`catch`/`finally` C# decompilation; compiler-generated `async`/`await` and `yield` state machines remain in lowered IL/goto form, and mixed-mode native code uses the native backend.
- Android `APK` / `DEX` supports container/magic detection and indexing; full Dalvik method-body lifting continues to evolve in upstream `javajive`.
- WebAssembly Core 1.0, eBPF/sBPF, and P1/P2 embedded & VLIW DSP targets degrade unimplemented extension opcodes with structured `*-unsupported-opcode` diagnostics (`OpTrap`).
- `xref` covers direct instruction, relocation, GOT/PLT and data-pointer
  references. There is no full call graph or binary diff yet; unavailable fields carry a reason.
- `structs` defaults to a bounded scan (`512` functions / `512 KiB`) with explicit `partial: true` diagnostics; use `--func` / `--addr` / `--callees` for targeted recovery.
- `branch-target-outside-region` owner labels are partial when the target is
  outside the selected boundary subset.
- Bun/Node SEA/Deno uses `sections` + `search` + `extract` + `dump`; there is
  no `bun` subcommand. The embedded module table is heuristic.
- Large targets can exceed the per-call deadline; raise `--timeout` or page
  the request.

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

- Official website — https://reify.yaklang.com
- ssa.to — https://ssa.to
- yaklang — https://github.com/yaklang/yaklang
- javajive — https://github.com/yaklang/javajive (https://javajive.yaklang.com)
- Releases — https://github.com/yaklang/reify/releases

## License

MIT. See [LICENSE](LICENSE). The backends keep their own licenses: yaklang
(MIT) and javajive (see its `LICENSE`).
