# reify

**Backend-backed, AI-native reverse-engineering entry point in one binary.** `reify` is the entry
layer for AI agents: it calls [yaklang reify](https://github.com/yaklang/yaklang)
for native images and [javajive](https://github.com/yaklang/javajive) for Java
bytecode, then returns one stable JSON envelope over CLI, MCP and a skill.

No parser, struct-recovery pass, lifter, or decompiler is implemented in this
repository. Those capabilities belong to the two backends; reify only selects,
calls, caps, and serializes them.

```bash
curl -fsSL -O https://github.com/wlingze/reify/releases/latest/download/reify-linux-amd64.tar.gz
tar -xzf reify-linux-amd64.tar.gz && chmod +x reify-linux-amd64
./reify-linux-amd64 detect /bin/ls --json
```

No JDK, no ANTLR runtime, no data directory, no shared library to install. One
file runs. Build-time cgo is limited to the PCRE2 binding inside yaklang's SSA
dependency; released Linux builds are statically linked. See
[DISTRIBUTION.md](docs/DISTRIBUTION.md) for the exact boundary.

## Why this exists

Existing reverse-engineering CLIs print for humans. Agents need stable field
names, stable IDs, bounded output, and error codes they can branch on. `reify`
keeps parsing and decompilation in the backends and puts an agent-facing
contract on top:

| Agent need | How reify answers | Status |
| --- | --- | --- |
| MCP first-class | 5 tools, `structuredContent`, `isError`, stable codes | implemented |
| Stable handles | `sym:`, `fn:`, `struct:`, `class:`, `stack:` IDs | implemented |
| Index first | `detect` returns format/arch/language/counts, no body | implemented |
| Expand on demand | `--func`, `--address`, `--struct`, `--class` | partial |
| Bounded output | `--max-*`, `--offset`, `--detail=summary|full` | partial |
| Save full result | `--save PATH`; MCP always returns structured content | implemented |
| Deterministic | `--deterministic` clears timing fields | partial |
| Machine errors | stable `error.code` + exit code + diagnostics | implemented |

Read [docs/AI-NATIVE.md](docs/AI-NATIVE.md) for the design and the evidence behind
every status.

## Capabilities

Every capability below is implemented by a backend. reify selects the backend,
calls its public API, caps the output, and maps the result to the shared schema.

| Capability | Backend owner | Command / tool | Adapter status |
| --- | --- | --- | --- |
| Format, arch, language, symbols, functions | yaklang reify | `detect` / `reify_detect` | verified on ELF64 |
| Struct and stack layout | yaklang reify `core/structrecover` | `structs` / `reify_structs` | verified on `/bin/ls` |
| Disassembly | yaklang reify `core/asm2lowir` | `disasm` / `reify_disasm` | verified |
| Lift to LowIR | yaklang reify `core/asm2lowir` | `lift --mode lowir` / `reify_lift` | verified |
| Lift to SSA | yaklang reify `core/lowir2ssa` | `lift --mode ssair` | verified |
| Pseudo C | yaklang reify `core/ssa2source` | `lift --mode source` | verified upstream, wired here |
| Java class/method listing | javajive | `java` / `reify_java` | verified |
| Java source for one class | javajive | `java --class X --source` | verified |
| Function boundaries | yaklang reify | implicit in `lift`/`structs` | verified |
| DWARF / `.eh_frame` / exports | yaklang reify | loaded by backend | partial |
| PDB | none | none | not implemented upstream |
| Call graph / xref | none | none | not implemented upstream |
| Diff | none | none | not implemented upstream |

The full status table, including limits and test evidence, is in
[docs/SUPPORT.md](docs/SUPPORT.md). CLI and MCP both call `internal/service`; only
the adapters import yaklang reify and javajive. Recovery and decompilation
quality is owned by the backends, not by this repository.

## Install

### 1. Install script

```bash
curl -fsSL https://raw.githubusercontent.com/wlingze/reify/main/scripts/install.sh | sh
```

The script picks `linux`/`darwin` and `amd64`/`arm64`, downloads the archive and
`sha256sums.txt`, verifies the hash, and installs to `~/.local/bin`. Override with
`REIFY_VERSION=v0.1.0`, `REIFY_INSTALL_DIR=/usr/local/bin`, or
`REIFY_REPO=owner/repo`.

### 2. Go install from a checkout

```bash
git clone https://github.com/wlingze/reify
cd reify
go install ./cmd/reify
```

The build needs a C compiler because yaklang's SSA packages import the PCRE2
binding. `CGO_ENABLED=1` and `gcc`/`clang` are required.

`go install github.com/wlingze/reify/cmd/reify@latest` is **not available yet**:
the checked-in `go.mod` replaces yaklang with a local checkout that contains
`core/structrecover`, and no published yaklang tag contains that package. Use a
release artifact or a checkout until upstream tags it.

### 3. Manual release artifact

```bash
curl -fsSL -O https://github.com/wlingze/reify/releases/latest/download/reify-linux-amd64.tar.gz
curl -fsSL -O https://github.com/wlingze/reify/releases/latest/download/sha256sums.txt
sha256sum -c sha256sums.txt --ignore-missing
tar -xzf reify-linux-amd64.tar.gz
./reify-linux-amd64 --version
```

`reify --version` prints version, commit, build time, Go version and platform.

## Build from source

```bash
git clone https://github.com/wlingze/reify
cd reify
export GOCACHE=/mnt/work/cache/go-build
export GOMODCACHE=/mnt/work/cache/go-mod
go build -trimpath -ldflags "-s -w" -o bin/reify ./cmd/reify
```

The checked-in `go.mod` points at local yaklang and javajive checkouts. Change
the two `replace` lines to your paths before building. A release build is:

```bash
go build -trimpath -ldflags "-s -w \
  -X github.com/wlingze/reify.Version=0.1.0 \
  -X github.com/wlingze/reify.Commit=$(git rev-parse HEAD) \
  -X github.com/wlingze/reify.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -o bin/reify ./cmd/reify
```

Measured baselines (Linux amd64, 2026-12-07): cold build **150 s**, warm static
build **5.2 s**, Linux static binary **43,089,704 bytes**. Per-platform numbers
and sha256 are in [data/index.json](data/index.json) under `builds`.

## CLI

```bash
reify detect /bin/ls --json
reify structs /bin/ls --json --max-structs 20
reify structs /bin/ls --json --struct struct_4
reify lift /bin/ls --mode ssair --func main --json
reify lift /bin/ls --mode source --func main
reify disasm /bin/ls --func main --json
reify java ~/Target/jar/tools.jar --json --max-classes 20
reify java ~/Target/jar/tools.jar --class com.sun.tools.javac.Main --source
```

Common flags:

| Flag | Meaning |
| --- | --- |
| `--json` | emit the unified JSON envelope |
| `--detail summary|full` | summary drops lists/text; full keeps everything (default full) |
| `--save PATH` | write the full JSON before applying `--detail` |
| `--deterministic` | clear timing fields for byte-identical repeat runs |
| `--timeout 10m` | per-call deadline (detect 60s, java 5m) |
| `--format elf|pe|macho|coff|archive|mz` | force a native loader |

Exit codes: `0` ok, `1` internal, `2` usage, `3` input not found, `4`
unsupported input, `5` backend failure / class not found, `6` timeout.

Struct table columns match the yaklang `lift` output:

```text
STRUCT    SIZE  FIELDS                          MEMBERS  HITS  CONFIDENCE
struct_1  536   0:array(4),128:int(8),...       48       385   1.00
```

## MCP

Start the server on stdio:

```bash
reify mcp
```

Client configuration:

```json
{
  "mcpServers": {
    "reify": {
      "command": "reify",
      "args": ["mcp"]
    }
  }
}
```

| Tool | Parameters |
| --- | --- |
| `reify_detect` | `path`, `detail`, `deterministic`, `timeout_seconds` |
| `reify_structs` | `path`, `min_fields`, `max_structs`, `struct`, `offset`, `detail`, `deterministic`, `timeout_seconds` |
| `reify_lift` | `path`, `mode` (`asm|lowir|ssair|source|all`), `function`, `address`, `size`, `detail`, `deterministic`, `timeout_seconds` |
| `reify_java` | `path`, `class`, `source`, `max_classes`, `offset`, `detail`, `deterministic`, `timeout_seconds` |
| `reify_disasm` | `path`, `function`, `address`, `size`, `detail`, `deterministic`, `timeout_seconds` |

`tools/call` returns both `content[0].text` (the JSON as text) and
`structuredContent` (the object). MCP defaults to `detail=summary`; the CLI
defaults to `full`. The full contract and example responses are in
[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md#mcp-契约).

## Skill

[`skills/reify/SKILL.md`](skills/reify/SKILL.md) teaches an agent when to call
reify, which CLI/MCP entry to use, how to read the schema, and what to do for
each error code. Copy it into your agent's skills directory, or point the agent
at the file.

## Data and reproduction

`data/index.json` is the machine-readable index for ssa.to. It contains:

- samples: path, sha256, size, format, arch, language, reify version, exact
  command, timestamp, status, error code, and a summary (symbols/functions/
  structs/classes/instructions/elapsed).
- builds: platform, arch, Go version, cgo, tags, ldflags, cold/warm, duration,
  size, sha256, status.

`data/schema.json` is the JSON Schema (draft 2020-12). `data/reports/` holds at
least one full report.

Reproduce one record:

```bash
export REIFY_BIN=$PWD/bin/reify
scripts/collect-binary-data.sh --id ls-structs --sample /bin/ls \
  --out /mnt/data/scan-outputs/reify-data \
  --record data/index.json structs /bin/ls
```

Reproduce the build baseline:

```bash
scripts/build-matrix.sh --out /mnt/data/scan-outputs/reify-builds \
  --record data/index.json
```

Large samples are not committed; only the path, sha256 and size are recorded.
The scripts never copy a sample into the repository.

## Verification and benchmarks

Measured on Linux amd64, Go 1.27.4, 2026-12-07:

| Check | Result |
| --- | --- |
| `reify detect /bin/ls --json` | ok, ELF, amd64, C, 247 symbols |
| `reify structs /bin/ls --json` | 27 structs, 337 stack vars, 340 functions, 100,392 instructions, 300.0 s (GOGC=400) |
| `reify structs /usr/bin/git --json --timeout 60m` | timeout at 60 min; recorded as `timeout` in `data/index.json` |
| `reify structs protoc` (9.2 MiB) | timeout at the 10 min service default; `detect` returns 22,665 symbols |
| `reify java jd-gui-1.6.6.jar --json` | 1,606 classes, 200 shown, 0.686 s |
| `reify java ... --class ... --source` | ok, source returned |
| MCP `initialize` + `tools/list` | 5 tools |
| MCP `reify_detect` / `reify_java` | ok, structured content |
| Deterministic detect (two runs) | byte-identical |
| Cold build | 150 s, 654 MiB cache |
| Warm static build | 5.2 s, 43,089,704 bytes |

The full command log and the unresolved cases are in
[docs/VERIFICATION.md](docs/VERIFICATION.md). `/usr/bin/git` and a 9.2 MiB C++
binary are recorded in `data/index.json`; a run that exceeds its deadline is
recorded as `timeout`, not as a success.

## Architecture

```text
CLI / MCP / skill
        │
        ▼
internal/service  (detect, dispatch, limits, detail, IDs)
        │
   ┌────┴─────┐
   ▼          ▼
yaklang    javajive
reify      (JVM bytecode)
```

Details: [ARCHITECTURE.md](docs/ARCHITECTURE.md), inventory of the backends:
[INVENTORY.md](docs/INVENTORY.md), scope and plan:
[PLAN.md](docs/PLAN.md).

## Related

- ssa.to — https://ssa.to
- yaklang — https://github.com/yaklang/yaklang
- javajive — https://github.com/yaklang/javajive
- Releases — https://github.com/wlingze/reify/releases

## License

MIT. See [LICENSE](LICENSE). The backends keep their own licenses: yaklang
(MIT) and javajive (see its `LICENSE`).
