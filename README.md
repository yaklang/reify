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
> `dump`, `addr2line`, `mcp`, and `version`. `capabilities`, `index`, `show`,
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

```sh
reify detect /bin/ls --json
reify structs /bin/ls --json
reify lift /bin/ls --func error_at_line --mode lowir --json
reify java app.jar --class com.example.App --source --json
reify disasm /bin/ls --func error_at_line --json
reify functions /bin/ls --filter main --json
reify sections /bin/ls --exec --json
reify xref /bin/ls --address 0x2590 --json
reify explain /bin/ls --addr 0x3040 --json
reify extract /bin/ls --addr 0x2590 --kind string_c --json
reify symbols /bin/ls --max-symbols -1 --json
reify source /bin/ls --func main --json
reify constants /bin/ls --value 'GNU C Library' --kind string_c --substring --json
reify xref /bin/ls --address 0x1f0000 --progress=false --json
reify relocs /bin/ls --limit 5 --json
reify dynamic /bin/ls --json
reify strings /bin/ls --min-len 8 --limit 5 --json
reify dump /bin/ls --section .rodata --json
reify sections /bin/ls --fields name,vaddr,executable --format table
reify functions /bin/ls --filter main --format text --jq '.[] | {name, address}'
reify mcp
reify version
```

### Output control

Every command accepts the same flags:

```sh
--fields name,vaddr,size
--filter 'size>=16'            # =, !=, >=, <=, contains; repeatable
--sort name[:asc|desc]
--limit N --offset N
--jq '.sections[] | .name'
--format json|table|text        # text is the default for disasm/source
--loader elf|pe|macho|coff|archive|mz
```

Order: `filter -> fields -> sort -> offset/limit -> jq -> format`.

```sh
reify sections /bin/ls --filter 'executable=true' --fields name,vaddr --format table
reify functions /bin/ls --filter main --jq '.[] | {name, address}'
reify constants /bin/ls --value 'GNU C Library' --kind string_c --substring \
  --jq 'map(select(.size > 10)) | length'
```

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

Every CLI result and every MCP tool result uses the same envelope:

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

Current tools: `reify_detect`, `reify_structs`, `reify_lift`, `reify_source`,
`reify_java`, `reify_symbols`, `reify_functions`, `reify_sections`,
`reify_relocs`, `reify_dynamic`, `reify_strings`, `reify_dump`,
`reify_addr2line`, `reify_constants`, `reify_xref`, `reify_explain`,
`reify_extract`, `reify_disasm`. The v0.2
contract adds `reify_capabilities`, `reify_index`, `reify_show`, `reify_search`,
`reify_evidence`, `reify_program`, and the control-plane tool `reify_job`.

MCP defaults to `detail=summary`; `tools/list` returns JSON Schemas; stdout
carries JSON-RPC only. The smoke test is:

```sh
go build -o bin/reify ./cmd/reify
python3 scripts/mcp-smoke.py ./bin/reify
```

## Skill

The agent-facing skill is [skills/reify/SKILL.md](skills/reify/SKILL.md). It
only routes to MCP tools and states evidence discipline; it is not a second CLI
manual. Target length is 120–160 lines.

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
- No cross-reference API, call graph, binary diff, or persistent index in the
  backend today; unavailable fields carry a reason.
- `structs` is whole-program and can be slow; use `detail=summary` and `--save`.
- Large targets may time out; the job/handle work is tracked in the design.
- darwin and windows-arm64 builds are marked `unverified` until produced.

## Documentation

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
