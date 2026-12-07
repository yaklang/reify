# data

Machine-readable, reproducible analysis records for ssa.to.

| File | Purpose |
| --- | --- |
| `schema.json` | JSON Schema (draft 2020-12) for `index.json` |
| `index.json` | samples + build baselines; stable field names |
| `reports/` | full JSON reports referenced by `samples[].output` |

## Sample record

Required fields per sample:

- `id` — stable slug
- `path` — original sample path (large samples are not committed)
- `sha256`, `size`
- `format`, `arch`, `language`
- `command` — exact command line, including `--json`
- `timestamp` — RFC 3339 with offset
- `status` — `ok`, `failed`, `timeout`, `skipped`, `unverified`
- `error_code` — empty on success
- `reify` — name/version/commit/build_time
- `summary` — symbols, functions, structs, classes, instructions, elapsed_ms
- `output` — path to the full report
- `notes` — optional

## Build record

Required fields per build:

- `id`, `platform`, `arch`, `go_version`
- `cgo`, `tags`, `ldflags`
- `cold`, `duration_ms`, `size`, `sha256`
- `timestamp`, `binary`, `status`, `notes`

`status=unverified` means the target had no C toolchain; it is not an estimate.
`sha256` may be empty only for `unverified`/`failed` records.

## Reproduce

```bash
export REIFY_BIN=$PWD/bin/reify
scripts/collect-binary-data.sh --id ls-structs --sample /bin/ls \
  --out /mnt/data/scan-outputs/reify-data \
  --record data/index.json structs /bin/ls

scripts/build-matrix.sh --out /mnt/data/scan-outputs/reify-builds \
  --record data/index.json
```

Validate:

```bash
python3 - <<'PY'
import json, jsonschema
jsonschema.validate(json.load(open("data/index.json")), json.load(open("data/schema.json")))
print("valid")
PY
```

## Stability

Field names are part of the public contract. Adding an optional field is a minor
change; renaming or removing one bumps `schema_version`. `id` values do not
contain timestamps or random data.
