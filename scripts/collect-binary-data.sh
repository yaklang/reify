#!/usr/bin/env bash
# Collect one reproducible reify analysis record.
#
# Usage:
#   scripts/collect-binary-data.sh [options] <command> <path> [flags...]
#
# Examples:
#   scripts/collect-binary-data.sh detect /bin/ls
#   scripts/collect-binary-data.sh structs /bin/ls --timeout 20m
#   scripts/collect-binary-data.sh --record data/index.json \
#       structs /bin/ls
#   scripts/collect-binary-data.sh java ~/Target/jar/tools.jar --max-classes 50
#
# The script writes <id>.json (full report), <id>.record.json (index record)
# and <id>.stderr.log under --out. With --record it merges the record into the
# index and copies the report under <index-dir>/reports/.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
REIFY_BIN=${REIFY_BIN:-"$ROOT/bin/reify"}
TIMEOUT=${REIFY_TIMEOUT:-30m}
OUT=${REIFY_DATA_OUT:-"/mnt/data/scan-outputs/reify-data-$(date +%Y%m%d)"}
RECORD=""
ID=""
SAMPLE=""
NOTE=""

usage() {
	sed -n '2,20p' "$0"
	exit 2
}

while [[ $# -gt 0 ]]; do
	case "$1" in
		--id) ID=${2:?}; shift 2 ;;
		--sample) SAMPLE=${2:?}; shift 2 ;;
		--out) OUT=${2:?}; shift 2 ;;
		--record) RECORD=${2:?}; shift 2 ;;
		--timeout) TIMEOUT=${2:?}; shift 2 ;;
		--note) NOTE=${2:?}; shift 2 ;;
		-h|--help) usage ;;
		--*) echo "unknown option: $1" >&2; usage ;;
		*) break ;;
	esac
done

if [[ $# -lt 2 ]]; then
	usage
fi

COMMAND=$1
shift
ARGS=("$@")

# The path is the first positional argument that exists. An explicit --sample
# wins, because a flag value may also be an existing path.
if [[ -z "$SAMPLE" ]]; then
	for arg in "${ARGS[@]}"; do
		if [[ "$arg" != -* && -e "$arg" ]]; then
			SAMPLE=$arg
			break
		fi
	done
fi
if [[ -z "$SAMPLE" || ! -e "$SAMPLE" ]]; then
	echo "cannot determine the sample path; pass --sample PATH" >&2
	exit 2
fi

if [[ ! -x "$REIFY_BIN" ]]; then
	echo "reify binary not found or not executable: $REIFY_BIN" >&2
	echo "build it first: go build -trimpath -ldflags '-s -w' -o bin/reify ./cmd/reify" >&2
	exit 2
fi

mkdir -p "$OUT"
SHA256=$(sha256sum "$SAMPLE" | awk '{print $1}')
SIZE=$(stat -c '%s' "$SAMPLE")
BASE=$(basename "$SAMPLE" | tr -c 'A-Za-z0-9._-' '-')
if [[ -z "$ID" ]]; then
	ID="${COMMAND}-${BASE}-${SHA256:0:8}"
fi

TOOL_JSON=$("$REIFY_BIN" version --json)
VERSION=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["version"])' <<<"$TOOL_JSON")
COMMIT=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["commit"])' <<<"$TOOL_JSON")
BUILT=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["build_time"])' <<<"$TOOL_JSON")

REPORT="$OUT/$ID.json"
LOG="$OUT/$ID.stderr.log"
RECORD_FILE="$OUT/$ID.record.json"

HAS_TIMEOUT=0
for arg in "$@"; do
	if [[ "$arg" == "--timeout" ]]; then
		HAS_TIMEOUT=1
	fi
done
EXTRA=()
if [[ $HAS_TIMEOUT -eq 0 ]]; then
	EXTRA=(--timeout "$TIMEOUT")
fi
COMMANDLINE=$(printf '%q ' "reify" "$COMMAND" "$@" "${EXTRA[@]}" "--json")
COMMANDLINE=${COMMANDLINE% }
START_NS=$(date +%s%N)
set +e
timeout "$TIMEOUT" "$REIFY_BIN" "$COMMAND" "$@" "${EXTRA[@]}" --json >"$REPORT" 2>"$LOG"
EXIT_CODE=$?
set -e
END_NS=$(date +%s%N)
ELAPSED_MS=$(( (END_NS - START_NS) / 1000000 ))

STATUS=ok
ERROR_CODE=""
case "$EXIT_CODE" in
	0) ;;
	124) STATUS=timeout; ERROR_CODE=timeout ;;
	*) STATUS=failed ;;
esac

export ID SAMPLE SHA256 SIZE COMMAND STATUS ERROR_CODE ELAPSED_MS NOTE
export REPORT LOG COMMANDLINE VERSION COMMIT BUILT RECORD_FILE
python3 - <<'PY'
import json, os, re

def env(name):
    return os.environ.get(name, "")

report = {}
try:
    with open(env("REPORT"), encoding="utf-8") as fh:
        report = json.load(fh)
except Exception:
    pass

stats = report.get("stats") or {}
error = report.get("error") or {}
status = env("STATUS")
error_code = env("ERROR_CODE")
if error.get("code"):
    error_code = error["code"]
if error_code == "timeout":
    status = "timeout"

def integer(value, fallback=0):
    try:
        return int(value)
    except (TypeError, ValueError):
        return fallback

record = {
    "id": env("ID"),
    "path": env("SAMPLE"),
    "sha256": env("SHA256"),
    "size": integer(env("SIZE")),
    "format": report.get("format") or "unknown",
    "arch": report.get("arch") or "unknown",
    "language": report.get("language") or "",
    "command": env("COMMANDLINE"),
    "timestamp": __import__("datetime").datetime.now().astimezone().isoformat(timespec="seconds"),
    "status": status,
    "error_code": error_code,
    "reify": {
        "name": "reify",
        "version": env("VERSION"),
        "commit": env("COMMIT"),
        "build_time": env("BUILT"),
    },
    "summary": {
        "symbols": integer(stats.get("symbols_total"), len(report.get("symbols") or [])),
        "functions": integer(stats.get("functions_total"), len(report.get("functions") or [])),
        "structs": integer(stats.get("structs_total"), len(report.get("structs") or [])),
        "classes": integer(stats.get("classes_total"), 0),
        "instructions": integer(stats.get("instructions")),
        "elapsed_ms": max(integer(env("ELAPSED_MS")), integer(stats.get("elapsed_ms"))),
    },
    "output": env("REPORT"),
    "notes": env("NOTE"),
}
with open(env("RECORD_FILE"), "w", encoding="utf-8") as fh:
    json.dump(record, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
print(f"{record['id']}: {record['status']} format={record['format']} arch={record['arch']} "
      f"structs={record['summary']['structs']} classes={record['summary']['classes']} "
      f"elapsed_ms={record['summary']['elapsed_ms']}")
PY

if [[ -n "$RECORD" ]]; then
	mkdir -p "$(dirname "$RECORD")" "$(dirname "$RECORD")/reports"
	cp "$REPORT" "$(dirname "$RECORD")/reports/$ID.json"
	python3 - "$RECORD" "$RECORD_FILE" "$ID" <<'PY'
import json, os, sys
index_path, record_path, record_id = sys.argv[1:4]
with open(record_path, encoding="utf-8") as fh:
    record = json.load(fh)
record["output"] = os.path.join("data/reports", record_id + ".json")
if os.path.exists(index_path):
    with open(index_path, encoding="utf-8") as fh:
        index = json.load(fh)
else:
    index = {"schema_version": 1, "generated_at": "", "generator": "scripts/collect-binary-data.sh",
             "tool": {}, "samples": [], "builds": []}
index["schema_version"] = 1
index["generator"] = "scripts/collect-binary-data.sh"
index["generated_at"] = record["timestamp"]
index["tool"] = {"name": "reify", "version": record["reify"]["version"],
                 "commit": record["reify"]["commit"], "build_time": record["reify"]["build_time"]}
samples = [item for item in index.get("samples", []) if item.get("id") != record["id"]]
samples.append(record)
index["samples"] = sorted(samples, key=lambda item: item["id"])
index.setdefault("builds", [])
with open(index_path, "w", encoding="utf-8") as fh:
    json.dump(index, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
PY
fi

if [[ "$STATUS" != "ok" ]]; then
	exit 1
fi
