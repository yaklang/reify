# reify CLI cookbook

This reference holds CLI-only output shaping and detailed CLI examples. The
shared four-tool contract and evidence rules live in `../SKILL.md`.

## Output shaping

Shape output with reify flags; do not pipe reify JSON into `jq`, `grep`, `sed`
or `awk`.

- `--addr` and `--address` are synonyms. The input is positional or `--file PATH`.
- `--hex` prints address-like fields as `0x...` strings; counts stay numbers.
- `--jq EXPR` runs jq inside reify after filter, fields, sort and limit.
- `--jq-lines` prints one jq result per line and splits top-level commas.
- `--fields A,B` keeps selected list-record fields and top-level keys.
- `--filter K=V` keeps matching rows; `K!=V` excludes exact matches; `contains`,
  `~` and `!~` match text.
- `--sort FIELD[:asc|desc]` sorts the primary list before paging.
- `--summary` keeps counts and first/last samples. Section samples keep `.text`,
  `.rodata`, `.data` and `.bun`, and `stats.sections_omitted` reports omissions.
- `--lines A-B` selects disassembly body lines (1-based inclusive). JSON and MCP
  page `instructions[]` with `--limit/--offset`.

| External pipeline | Built-in CLI |
| --- | --- |
| `reify sections F --json \| jq -r '.sections[].name'` | `reify sections F --jq '.sections[].name' --jq-lines` |
| `reify sections F --json \| jq keys` | `reify sections F --jq keys` |
| `for f in a b; do reify disasm F --func $f; done` | `reify disasm F --funcs a,b --json` |
| `for a in 1 2 3; do reify sections F --addr $a; done` | `reify batch --file requests.json` |
| `reify functions F --json \| jq -r '.functions[] \| select(.size > 64) \| [.address,.name] \| @tsv'` | `reify functions F --filter 'size>64' --fields address,name --format tsv` |
| `reify detect F --json \| jq '{format,arch}'` | `reify detect F --fields format,arch --json` |
| `reify functions F --json \| jq '.functions \| sort_by(.size) \| reverse \| .[0:5]'` | `reify functions F --sort size:desc --limit 5 --fields address,name,size --format table` |

`--fields` cuts the top-level envelope too, but `schema_version`, `ok`,
`command`, `stats`, `truncated`, `error` and non-empty `diagnostics` survive.
`--sort` runs before paging, so the page holds the first rows in that order.
`--jq` accepts `0x...` literals and `hex(...)`; `strings --jq` also accepts the
direct array scope (`.[] | .value`), while `keys` reads the envelope.

## Common CLI flows

```bash
FILE=/bin/ls
# 1. Orientation
reify detect "$FILE" --json --deterministic
reify entry "$FILE" --json --deterministic
reify sections "$FILE" --exec --fields name,vaddr,offset,size,type_name --format table

# 2. Strings and references
reify search "$FILE" --value GNU --substring --limit 5 --json
reify strings "$FILE" --with-refs --limit 20 --json
reify xref "$FILE" --from-strings GNU --sources data --json

# 3. Code and data
reify disasm "$FILE" --func main --annotate calls,imports,strings --json
reify source "$FILE" --func main --detail body --json
reify table "$FILE" --at 0xADDR --stride 8 --count 8 --field 's:ptr:cstr@0' --deref-string
reify extract "$FILE" --addr 0xADDR --kind string_c --json
reify dump "$FILE" --section .rodata --max-bytes 128 --json

# 4. Verification and tracing
reify verify "$FILE" --addr 0xADDR --json
reify explain "$FILE" --addr 0xADDR --json
reify source "$FILE" --func main --sourcemap --json
reify trace "$FILE" --func main --line 42 --json
reify addr2line "$FILE" --addr 0xADDR --json
```

## Batch requests

```bash
cat > requests.json <<'JSON'
[
  {"id": "sec", "args": ["sections", "/bin/ls", "--name", ".text", "--hex"]},
  ["search", "/bin/ls", "--value", "GNU", "--substring", "--hex"],
  {"args": ["disasm", "/bin/ls", "--funcs", "main,_start"]}
]
JSON
reify batch --file requests.json --jq '.results[] | {id, ok, exit_code}'
reify batch --file requests.json --jq-lines '.results[].id'
```

`results[i].report` is the same envelope the single command emits. Exit code is
0 when all succeed, 2 for malformed input and 5 when any request fails;
`--fail-fast` marks later requests skipped. `--hex` at batch level applies to
every request.

## Durable projects (large binaries)

```bash
STORE=/tmp/reify-store
reify project create "$FILE" --store "$STORE" --json
reify project list --store "$STORE" --json
reify project stats --store "$STORE" --json
reify project analyze <project_id> --func main --store "$STORE" --json
reify project analyze <project_id> --all --store "$STORE" --json
reify project read <project_id> --func main --mode source --store "$STORE" --json
reify project read <project_id> --func main --mode ssair --store "$STORE" --json
reify project gc --max-size 2GB --older-than 7d --store "$STORE" --json
reify project clear --binary "$FILE" --store "$STORE" --json
```

`project analyze` is resumable (`cached` counts layer hits; `--force`
re-renders). `project read` never reparses the binary. `project gc` is a dry run
unless `--dry-run=false`; `removed[].reason` is `max_size`, `expired` or
`selected`.

There is no JSON report cache in the CLI. `--store`, `--no-cache`, `--refresh`
and `--cache-status` are accepted for compatibility, but persistent reuse comes
from the SQLite project store and the in-process artifact cache; analysis
commands do not create report-cache files under `--store`.

## CLI vs MCP mapping

MCP exposes four unified tools (`reify_inspect`, `reify_analyze`,
`reify_search`, `reify_project`) whose parameters map to the CLI commands shown
in `../SKILL.md`. CLI-only behavior includes `batch`, `--format tsv|table|text`,
`--jq`, `--fields`, `--filter`, `--sort`, `--save`, `--out`, and `--func-file`.
Both surfaces share the same report schema, stats, detail levels, paging rules
and error codes.
