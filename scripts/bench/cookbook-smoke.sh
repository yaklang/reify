#!/usr/bin/env bash
# Run every cookbook section against sunshine and git. Requires jq and a
# dwarf5-enabled reify binary. Outputs one compact JSON line per section.
set -euo pipefail
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
REIFY=${REIFY:-"$ROOT/bin/reify-dwarf5"}
OUT=${OUT:-/mnt/data/scan-outputs/reify-cookbook-20261210}
GIT_DEBUG=${GIT_DEBUG:-"$HOME/.cache/debuginfod_client/fd8a50134975e96e5967ec5b542e75495968f532/debuginfo"}
mkdir -p "$OUT"
j() { jq -c "$@"; }

run_sun() {
  local f=/usr/bin/sunshine
  echo "sunshine detect"; "$REIFY" detect "$f" --detail summary --json --deterministic 2>/dev/null | j '{build_id,debuglink,comment,entry}'
  echo "sunshine entry"; "$REIFY" entry "$f" --json --deterministic 2>/dev/null | j '.entry_report|{entry,start_main_call,main,args}'
  echo "sunshine constants"; "$REIFY" constants "$f" --value 'Basic realm' --substring --with-refs --limit 1 --json --deterministic 2>/dev/null | j '{total:.stats.constants_total,first:.constants[0]}'
  echo "sunshine calls"; "$REIFY" calls "$f" --func main --direction both --depth 1 --sites --limit -1 --json --deterministic 2>/dev/null | j '{ok,n:(.calls|length),first:.calls[0]}'
  echo "sunshine disasm range"; "$REIFY" disasm "$f" --range 0xdf560:0xdf580 --resolve-targets --format text --deterministic 2>/dev/null | head -8
  echo "sunshine extract"; "$REIFY" extract "$f" --addr 0x13b5658 --kind string_c --context 4 --json --deterministic 2>/dev/null | j '.extract|{address,section,section_offset,string_value,context}'
  echo "sunshine batch"; printf '0x13b5658\n0x13b5660\n' > "$OUT/sun.addrs"; "$REIFY" extract "$f" --addrs-file "$OUT/sun.addrs" --kind bytes --size 4 --context 4 --json --deterministic 2>/dev/null | j '{n:(.extracts|length),first:.extracts[0]}'
  echo "sunshine section"; "$REIFY" sections "$f" --program-headers --fields name,type,type_name,entsize,link,info --limit 2 --json --deterministic 2>/dev/null | j '{sections:.sections[0:2],ph:.program_headers[0:1]}'
  echo "sunshine explain"; "$REIFY" explain "$f" --addr 0x1f2240 --json --deterministic 2>/dev/null | j '{function,section:.section|{name,vaddr},symbols:(.symbols|length),coverage}'
  echo "sunshine empty"; "$REIFY" xref "$f" --addr 0x1ed8ac --json --progress=false --deterministic 2>/dev/null | j '{n:(.xrefs|length),coverage}'
  echo "sunshine fde"; "$REIFY" functions "$f" --view fde --count --json --deterministic 2>/dev/null | j '{count,stats}'
  echo "sunshine verify"; "$REIFY" verify "$f" --addr 0x1f2240 --json --deterministic 2>/dev/null | j '.verification'
}

run_git() {
  local f=/usr/bin/git d="$GIT_DEBUG"
  echo "git detect"; "$REIFY" detect "$f" --json --deterministic 2>/dev/null | j '{build_id,debuglink,comment,entry}'
  echo "git entry"; "$REIFY" entry "$f" --json --deterministic 2>/dev/null | j '.entry_report|{entry,start_main_call,main,args}'
  echo "git constants"; "$REIFY" constants "$f" --value credential --substring --with-refs --limit 1 --json --deterministic 2>/dev/null | j '{total:.stats.constants_total,first:.constants[0]}'
  echo "git calls"; "$REIFY" calls "$f" --func sub_0x5172 --direction both --depth 1 --sites --limit -1 --json --deterministic 2>/dev/null | j '{ok,n:(.calls|length),first:.calls[0]}'
  echo "git disasm range"; "$REIFY" disasm "$f" --range 0x9fb0:0x9fd5 --resolve-targets --format text --deterministic 2>/dev/null | tail -4
  echo "git extract"; "$REIFY" extract "$f" --addr 0x3cf618 --kind string_c --context 4 --json --deterministic 2>/dev/null | j '.extract|{address,section,section_offset,string_value,context}'
  echo "git batch"; printf '0x3cf618\n0x3cf620\n' > "$OUT/git.addrs"; "$REIFY" extract "$f" --addrs-file "$OUT/git.addrs" --kind bytes --size 4 --context 4 --json --deterministic 2>/dev/null | j '{n:(.extracts|length),first:.extracts[0]}'
  echo "git section"; "$REIFY" sections "$f" --program-headers --fields name,type,type_name,entsize,link,info --limit 2 --json --deterministic 2>/dev/null | j '{sections:.sections[0:2],ph:.program_headers[0:1]}'
  echo "git explain"; "$REIFY" explain "$f" --addr 0x5a2ef --debug-file "$d" --json --deterministic 2>/dev/null | j '{function,section:.section|{name,vaddr},symbols:(.symbols|length),coverage}'
  echo "git empty"; "$REIFY" xref "$f" --addr 0x9fb0 --json --progress=false --deterministic 2>/dev/null | j '{n:(.xrefs|length),coverage}'
  echo "git fde"; "$REIFY" functions "$f" --view fde --count --json --deterministic 2>/dev/null | j '{count,stats}'
  echo "git symbols"; "$REIFY" symbols "$f" --debug-file "$d" --include local --kind object --filter 'size>0' --max-symbols 2 --json --deterministic 2>/dev/null | j '{stats,symbols}'
  echo "git addr2line"; "$REIFY" addr2line "$f" --debug-file "$d" --addr 0x5a2ef --inline --json --deterministic 2>/dev/null | j '.line'
  echo "git table"; "$REIFY" table "$f" --debug-file "$d" --addr 0x4ad0a0 --stride 32 --count 2 --field name:ptr@0 --field value:u32@8 --resolve-relocations --json --deterministic 2>/dev/null | j '.table|{address,stride,count,resolved_relocations,rows}'
  echo "git verify"; "$REIFY" verify "$f" --addr 0x5a2ef --debug-file "$d" --json --deterministic 2>/dev/null | j '.verification'
}

run_sun > "$OUT/sunshine.txt"
run_git > "$OUT/git.txt"
cat "$OUT/sunshine.txt" "$OUT/git.txt"
