# reify vs shell and ELF tools

Status: measured 2026-12-10 on the same host, same files, three runs per case.
Internal benchmark record. The SKILL is an operational cookbook and does not
carry these comparison numbers.

## Method

- Samples: `/usr/bin/sunshine` (23,669,320 bytes) and `/usr/bin/opencode`
  (273,500,336 bytes).
- reify: `./bin/reify` built from this checkout; every invocation loads the
  image again, so cold-start cost is included.
- Runner: `scripts/bench/bench_vs_shell.py`. Each run is a fresh child shell;
  wall time is measured by the parent, peak RSS is `ru_maxrss` of the child
  process tree in MiB. Three runs are reduced by median.
- stdout/stderr go to `/dev/null`; output serialization is therefore included
  in wall time, terminal rendering is not.
- Raw run data: `/mnt/data/scan-outputs/reify-bench-20261210/bench.tsv`.
- Raw equivalence checks: `equivalence.txt` in the same directory.

Reproduce:

```sh
cd /home/wlz/Developer/work/reify
./scripts/bench/bench_vs_shell.py --reps 3
```

## Wall time

| Work | Shell command | Shell median | reify command | reify median | Output |
|---|---:|---:|---|---:|---|
| Find one string, sunshine | `grep -abo -- 'Basic realm' /usr/bin/sunshine` | 0.0075 s | `reify constants ... --value 'Basic realm' --substring --limit -1` | 0.0533 s | Same 1 match |
| Find one string, opencode | `grep -abo -- 'auth.json' /usr/bin/opencode` | 0.0301 s | `reify constants ... --value 'auth.json' --substring --limit -1` | 0.3691 s | Same 4 matches |
| Read 32 bytes, sunshine | `dd if=/usr/bin/sunshine bs=1 skip=20665944 count=32` | 0.0032 s | `reify extract ... --addr 0x13b5658 --kind bytes --size 32` | 0.0374 s | Same SHA-256 |
| Scan all strings, sunshine | `strings -a -t d /usr/bin/sunshine` | 0.1353 s | `reify extract ... --addr 0x13b5658 --kind string_c` | 0.0374 s | Same string at the same offset |
| Read 64 bytes, opencode | `dd if=/usr/bin/opencode bs=1 skip=172948429 count=64` | 0.0030 s | `reify extract ... --addr 0xa6f8bcd --kind bytes --size 64` | 0.1746 s | Same bytes |
| Scan all strings, opencode | `strings -a -t d /usr/bin/opencode` | 1.5472 s | `reify extract ... --addr 0xa6f8bcd --kind string_c` | 0.1746 s | Same string prefix |
| List dynamic symbols | `nm -D --defined-only /usr/bin/sunshine` | 0.0135 s | `reify symbols ... --max-symbols -1` | 0.0632 s | Different sets: 16 defined dynamic vs 3,480 reify symbols |
| List all symbols | `readelf -sW /usr/bin/sunshine` | 0.0370 s | same | 0.0632 s | Different sets: 1,222 readelf rows vs 3,480 reify symbols |
| Disassemble `main` | `objdump -d --start-address=0xd0b00 --stop-address=0xd3b58 /usr/bin/sunshine` | 0.0284 s | `reify disasm ... --func main` | 0.8090 s | Different instruction streams: 2,629 vs 2,536 |
| Find call sites | `objdump -d /usr/bin/sunshine \| grep -F 1f2240` | 3.5360 s | `reify xref ... --addr 0x1f2240 --sources insn` | 3.9307 s | Different counts: 28 text matches vs 26 typed refs |

### What the numbers say

- For a single string lookup, `grep` is faster than a cold reify invocation.
- For a known address and range, `dd` is faster than a cold reify invocation.
- Against a full `strings` scan, `reify extract` is faster: 3.6x on sunshine
  and 8.9x on opencode for the measured addresses.
- For symbol listing, disassembly, and xref, the tested shell tools are faster
  on these samples. reify pays image loading, function-boundary recovery, and
  JSON construction on every invocation.
- reify is not a drop-in speed replacement for shell tools. Its useful
  properties are structured fields, typed references, coverage, and
  reproducibility.

## Peak RSS

| Work | Shell peak | reify peak |
|---|---:|---:|
| String lookup, sunshine | 10.7 MiB | 62.1 MiB |
| String lookup, opencode | 10.7 MiB | 297.6 MiB |
| Read 32 bytes, sunshine | 10.7 MiB | 40.6 MiB |
| Read 64 bytes, opencode | 10.7 MiB | 37.6 MiB |
| Full `strings`, opencode | 10.6 MiB | 37.6 MiB (`extract`) |
| Symbol listing, sunshine | 44.1 MiB (`nm`), 10.7 MiB (`readelf`) | 49.8 MiB |
| Disassemble `main` | 30.9 MiB | 65.1 MiB |
| Call-site search | 30.8 MiB | 375.9 MiB |

The opencode constants run and the sunshine xref run retain the whole image
and symbol/reference indexes. Those are the high-water cases in this set.

## Output equivalence details

| Check | Shell result | reify result | Verdict |
|---|---|---|---|
| `Basic realm` | 1 `grep -abo` match | 1 constant | Same count |
| `auth.json` | 4 `grep -abo` matches | 4 constants | Same count |
| 32 bytes at `0x13b5658` | SHA-256 `dda3a225...cca7` | same SHA-256 | Byte-identical |
| String at `0x13b5658` | `Basic realm="Sunshine Gamestream Host", charset="UTF-8"` | same `string_value`, size 55 | Same value |
| Dynamic symbols | 1,222 `nm -D` rows; 16 defined-only | 3,480 symbols | Not equivalent; reify includes more symbol-table/synthetic entries |
| `main` disassembly | 2,629 instructions in range | 2,536 instructions, no `incomplete` entries | Not byte-identical; boundary/decoder differences |
| Calls to `0x1f2240` | 28 text matches | 26 typed instruction refs | Not equivalent; text grep matches operands and comments |

## Optimization plan

1. **Image cache.** Add a process-resident image cache keyed by absolute path,
   size, and mtime. A CLI invocation still pays one load; the MCP server and a
   future batch mode reuse it.
2. **Load only the requested sections.** `constants` and `extract` need section
   bytes, not the full function and symbol graph. Split artifact loading into
   header/sections and semantic indexes, then load indexes on demand.
3. **Batch queries.** Extend the existing `extract --addresses` and
   `xref --addresses` paths to `constants --values-file` and a batch
   `explain --addrs-file`. One process should answer many addresses.
4. **Stream output.** Encode large instruction/string/reference arrays
   incrementally. Avoid retaining the final JSON document and the source image
   at the same time.
5. **Measure after each change.** Rerun this script with the same samples and
   compare medians and peak RSS. Keep the raw TSV beside the report.

The round-3 acceptance artifacts and the shell command transcript are in
`/mnt/data/scan-outputs/reify-bench-20261210/`.
