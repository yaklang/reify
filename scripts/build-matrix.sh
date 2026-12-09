#!/usr/bin/env bash
# Build one binary per platform and record size, sha256 and build time.
#
# Usage:
#   scripts/build-matrix.sh [options]
#
# Options:
#   --out DIR        output directory (default /mnt/data/scan-outputs/reify-builds-<date>)
#   --targets LIST   space/comma separated GOOS/GOARCH list
#   --record FILE    merge build records into a data index
#   --cold           use a fresh GOCACHE under the output directory
#   --strict         fail when a target has no C toolchain
#
# The build needs cgo: yaklang's SSA packages import the PCRE2 binding through
# common/utils/memedit. A target without a matching C compiler is recorded as
# unverified instead of silently producing a broken binary.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# DWARF 5 is required to read external debuginfo produced by current
# distributions. The toolchain default is nodwarf5, so pin it here.
export GOEXPERIMENT=${GOEXPERIMENT:-dwarf5}
OUT=${REIFY_BUILD_OUT:-"/mnt/data/scan-outputs/reify-builds-$(date +%Y%m%d)"}
RECORD=""
COLD=0
STRICT=0
TARGETS="linux/amd64 linux/arm64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64"

usage() {
	sed -n '2,18p' "$0"
	exit 2
}

while [[ $# -gt 0 ]]; do
	case "$1" in
		--out) OUT=${2:?}; shift 2 ;;
		--targets) TARGETS=${2:?}; TARGETS=${TARGETS//,/ }; shift 2 ;;
		--record) RECORD=${2:?}; shift 2 ;;
		--cold) COLD=1; shift ;;
		--strict) STRICT=1; shift ;;
		-h|--help) usage ;;
		*) echo "unknown option: $1" >&2; usage ;;
	esac
done

mkdir -p "$OUT"
cd "$ROOT"
VERSION=$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo "0.1.0")
VERSION=${REIFY_VERSION:-$VERSION}
COMMIT=$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo "unknown")
BUILD_TIME=$(date -u +%Y-%m-%dT%H:%M:%SZ)
GO_VERSION=$(go version | awk '{print $3}')

if [[ "$COLD" == "1" ]]; then
	export GOCACHE="$OUT/cache/go-build"
	export GOMODCACHE=${GOMODCACHE:-/mnt/work/cache/go-mod}
	mkdir -p "$GOCACHE"
fi

for target in $TARGETS; do
	GOOS=${target%/*}
	GOARCH=${target#*/}
	id="${GOOS}-${GOARCH}"
	cc=""
	static=""
	case "$GOOS/$GOARCH" in
		linux/amd64) cc=${CC_LINUX_AMD64:-gcc}; static="-linkmode external -extldflags -static" ;;
		linux/arm64) cc=${CC_LINUX_ARM64:-aarch64-linux-gnu-gcc}; static="-linkmode external -extldflags -static" ;;
		windows/amd64) cc=${CC_WINDOWS_AMD64:-x86_64-w64-mingw32-gcc}; static="-linkmode external -extldflags -static" ;;
		windows/arm64) cc=${CC_WINDOWS_ARM64:-aarch64-w64-mingw32-gcc}; static="-linkmode external -extldflags -static" ;;
		darwin/amd64) cc=${CC_DARWIN_AMD64:-clang}; static="" ;;
		darwin/arm64) cc=${CC_DARWIN_ARM64:-clang}; static="" ;;
		*) echo "unsupported target $target" >&2; exit 2 ;;
	esac

	suffix=""
	[[ "$GOOS" == "windows" ]] && suffix=".exe"
	binary="$OUT/reify-$id$suffix"
	status="ok"
	note=""
	duration=0
	size=0
	sha=""

	if ! command -v "$cc" >/dev/null 2>&1; then
		status="unverified"
		note="C compiler not found: $cc"
		if [[ "$STRICT" == "1" ]]; then
			echo "$id: $note" >&2
			exit 1
		fi
	else
		ldflags="-s -w -X github.com/yaklang/reify.Version=$VERSION -X github.com/yaklang/reify.Commit=$COMMIT -X github.com/yaklang/reify.BuildTime=$BUILD_TIME"
		if [[ -n "$static" ]]; then
			ldflags="$ldflags $static"
		fi
		echo "building $id with $cc"
		start=$(date +%s%N)
		set +e
		CGO_ENABLED=1 GOOS=$GOOS GOARCH=$GOARCH CC=$cc \
			go build -trimpath -tags "${REIFY_TAGS:-}" -ldflags "$ldflags" \
			-o "$binary" ./cmd/reify >"$OUT/$id.build.log" 2>&1
		code=$?
		set -e
		end=$(date +%s%N)
		duration=$(( (end - start) / 1000000 ))
		if [[ $code -ne 0 ]]; then
			status="failed"
			note="go build exit $code; see $OUT/$id.build.log"
		else
			size=$(stat -c '%s' "$binary")
			sha=$(sha256sum "$binary" | awk '{print $1}')
		fi
	fi

	export id GOOS GOARCH status note duration size sha VERSION COMMIT BUILD_TIME GO_VERSION binary COLD RECORD_FILE LDFLAGS_VALUE
	RECORD_FILE="$OUT/$id.record.json"
	LDFLAGS_VALUE=${ldflags:--s -w}
	python3 - <<'PY'
import json, os
record = {
    "id": os.environ["id"],
    "platform": os.environ["GOOS"],
    "arch": os.environ["GOARCH"],
    "go_version": os.environ["GO_VERSION"],
    "cgo": True,
    "tags": os.environ.get("REIFY_TAGS", ""),
    "ldflags": os.environ["LDFLAGS_VALUE"],
    "cold": os.environ["COLD"] == "1",
    "duration_ms": int(os.environ["duration"]),
    "size": int(os.environ["size"]),
    "sha256": os.environ["sha"],
    "timestamp": os.environ["BUILD_TIME"],
    "binary": os.environ["binary"],
    "status": os.environ["status"],
    "notes": os.environ["note"],
}
with open(os.environ["RECORD_FILE"], "w", encoding="utf-8") as fh:
    json.dump(record, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
print(f"{record['id']}: {record['status']} size={record['size']} sha256={record['sha256'][:12]} duration_ms={record['duration_ms']}")
PY
done

python3 - "$OUT" "$RECORD" <<'PY'
import datetime, glob, json, os, sys
out, record_path = sys.argv[1], sys.argv[2]
builds = []
for path in sorted(glob.glob(os.path.join(out, "*.record.json"))):
    try:
        with open(path, encoding="utf-8") as fh:
            builds.append(json.load(fh))
    except Exception:
        pass
summary = {
    "schema_version": 1,
    "generated_at": datetime.datetime.now().astimezone().isoformat(timespec="seconds"),
    "builds": builds,
}
with open(os.path.join(out, "builds.json"), "w", encoding="utf-8") as fh:
    json.dump(summary, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
if record_path:
    if os.path.exists(record_path):
        with open(record_path, encoding="utf-8") as fh:
            index = json.load(fh)
    else:
        index = {"schema_version": 1, "generated_at": "", "generator": "scripts/build-matrix.sh",
                 "tool": {}, "samples": [], "builds": []}
    index["builds"] = builds
    index["generated_at"] = summary["generated_at"]
    with open(record_path, "w", encoding="utf-8") as fh:
        json.dump(index, fh, ensure_ascii=False, indent=2)
        fh.write("\n")
PY
