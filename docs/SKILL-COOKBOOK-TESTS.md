# SKILL cookbook verification

日期：2026-12-10。样本：`/usr/bin/sunshine`、`/usr/bin/git`、
`/usr/bin/opencode`。二进制：`bin/reify-dwarf5`（`GOEXPERIMENT=dwarf5`）。
完整日志：`/mnt/data/scan-outputs/reify-cookbook-20261210/`。
复现脚本：`scripts/bench/cookbook-smoke.sh`。

表中命令均直接执行过。JSON 只保留判断所需的字段。

## 1. 入口与 main

```sh
reify entry /usr/bin/sunshine --json
reify entry /usr/bin/git --debug-file "$GIT_DEBUG" --json
```

sunshine：

```json
{"entry":{"address":914784},"start_main_call":{"address":914815,"call_target_name":"__libc_start_main"},
 "main":{"address":854784,"name":"main","source":"dynsym","confidence":"exact"},"args":{"rdi":"0xd0b00"}}
```

git：

```json
{"entry":{"address":40880},"start_main_call":{"address":40911,"call_target_name":"__libc_start_main"},
 "main":{"address":40752,"name":"main","source":"symbol","confidence":"exact"},"args":{"rdi":"0x9f30"}}
```

`--debug-file` 让 git 的 `main` 从扫描候选变成外部符号，置信度从
`heuristic` 变成 `exact`。

## 2. 字符串与引用

```sh
reify constants /usr/bin/sunshine --value 'Basic realm' --substring --with-refs --limit 1 --json
reify constants /usr/bin/git --value credential --substring --with-refs --limit 1 --json
```

sunshine 首条：`address=20665944`、`section=.rodata`、
`section_offset=415320`、`size=55`，1 条 ref：`from=2021548`、
`function_name=sub_0x1ed600`、`kind=rip_relative_address`。

git 首条：`address=3997815`、`section=.rodata`、
`section_offset=4215`，1 条 ref：`from=4906288`、`kind=absolute`；
`stats.constants_total=55`。

## 3. 调用关系

```sh
reify calls /usr/bin/sunshine --func main --direction both --depth 1 --sites --limit -1 --json
reify calls /usr/bin/git --func sub_0x5172 --direction both --depth 1 --sites --limit -1 --json
```

sunshine：413 条边；首条 `site=854839`、`callee_name=getauxval`、
`kind=import`、`resolved=false`。

git：14 条边；首条 `site=20850`、`callee=37806`、`callee_name=sub_0x93ae`、
`kind=call`、`resolved=true`。

## 4. 反汇编符号化

```sh
reify disasm /usr/bin/git --range 0x9fb0:0x9fd5 --resolve-targets --format text
```

输出末段：

```text
0x9fc8  48 8d 3d 61 ff ff ff      lea rdi, ptr [rip+0xffffff61]  ; target=0x9f30
0x9fcf  ff 15 6b 2f 4a 00         call qword ptr [rip+0x4a2f6b]
Instructions: 12
```

`--format json` 时指令带 `function` 和 `function_name`；
`--resolve-targets` 在 text 行追加 `; target=...`。

## 5. 读数据

```sh
reify extract /usr/bin/sunshine --addr 0x13b5658 --kind string_c --context 4 --json
reify extract /usr/bin/git --addr 0x3cf618 --kind string_c --context 4 --json
```

sunshine：`section=.rodata`、`section_offset=415320`、
`string_value="Basic realm=\"Sunshine Gamestream Host\", charset=\"UTF-8\""`。

git：`section=.rodata`、`section_offset=1560`、
`string_value="usage: %s\n\n"`。

## 6. 批量地址

```sh
printf '0x13b5658\n0x13b5660\n' > /tmp/reify.addrs
reify extract /usr/bin/sunshine --addrs-file /tmp/reify.addrs --kind bytes --size 4 --context 4 --json
```

输出 `extracts` 2 条，顺序与输入一致。首条 `address=20665944`、
`raw_bytes=QmFzaQ==`、`context.before.hex=00000000`、
`context.after.hex=63207265`。

## 7. 节与 program header

```sh
reify sections /usr/bin/git --program-headers --fields name,type,type_name,entsize,link,info --limit 2 --json
```

```json
{"sections":[{"name":".note.gnu.build-id","type":7,"type_name":"SHT_NOTE"},
             {"name":".interp","type":1,"type_name":"SHT_PROGBITS"}],
 "program_headers":[{"type":6,"type_name":"PT_PHDR"}]}
```

git 共 28 节；program header 表首项 `PT_PHDR`。

## 8. 地址归属与边界

```sh
reify explain /usr/bin/git --addr 0x5a2ef --debug-file "$GIT_DEBUG" --json
```

```json
{"function":{"address":368032,"name":"cmd_credential","size":1903,
            "source":"symbol","trusted":true,"confidence":"exact"},
 "section":{"name":".text","vaddr":20544},"symbols":1}
```

sunshine 同命令（`--addr 0x1f2240`）返回 `sub_0x1f2240`，
`source=eh_frame`、`trusted=true`。

## 9. 证据强度与核验

```sh
reify verify /usr/bin/git --addr 0x5a2ef --debug-file "$GIT_DEBUG" --json
```

```json
{"ok":true,"verification":{"ok":true,"checks":[
 {"name":"address_mapped","ok":true,"detail":"section=.text"},
 {"name":"virtual_file_bytes_equal","ok":true,"detail":"virtual=488d... file=488d..."},
 {"name":"function_boundary","ok":true,"detail":"function=cmd_credential"},
 {"name":"line_table","ok":true,"detail":"file=/usr/src/debug/git/git/config.c line=2001 function=cmd_credential"}]}}
```

sunshine 无行号表时 `function_boundary` 为 true，`line_table` 为 false；
`verification.ok=false` 表示行号证据缺失，不是函数边界失败。

## 10. 空结果判断

```sh
reify xref /usr/bin/git --addr 0x9fb0 --json --progress=false
```

```json
{"xrefs":[],"coverage":{"complete":true,"scanned_bytes":3972587,"exec_bytes":3972587,
 "matched_targets":0,"unmatched_targets":["0x9fb0"],
 "note":"all selected sources were scanned; no direct reference was found"}}
```

`complete=true` 加 `xrefs=[]` 表示选定来源已全部扫描，没有直接引用。
`complete=false` 时才需要换来源或缩小地址。

## 11. 大文件

```sh
reify detect /usr/bin/opencode --detail summary --json
reify sections /usr/bin/opencode --exec --fields name,vaddr,offset,file_size --format table
reify functions /usr/bin/opencode --limit 3 --json
```

```json
{"format":"elf","arch":"amd64","runtime":"bun","entry":{"address":27528448},
 "build_id":"b5188e4f53b53f3a346614bd78ba53f2ff234402","size":273500336}
```

`.text` 的 `file_size=81819497`、`vaddr=27528448`。
`functions_total=9761`，`stats.truncated_functions=9758`，首批 3 条
以 `sub_0x1a40d00` 开头。大文件先取节边界和函数首页，再用
`--range`/`--out` 切块。

## 12. 本地符号与外部调试文件

```sh
reify symbols /usr/bin/git --debug-file "$GIT_DEBUG" --include local \
  --kind object --filter 'size>0' --max-symbols 2 --json
```

```json
{"stats":{"symbols_total":2547,"returned":2},
 "symbols":[{"name":"__abi_tag","address":4867176,"size":32,"source":"debuglink"},
            {"name":"ignore_add_errors","address":4971652,"size":4,"source":"debuglink"}]}
```

`--debuglink auto` 同样可找到 Build ID 或 `.gnu_debuglink` 对应的文件。

## 13. 构建标识

```sh
reify detect /usr/bin/git --json --jq '{build_id,debuglink,comment}'
```

```json
{"build_id":"fd8a50134975e96e5967ec5b542e75495968f532",
 "debuglink":{"name":"git.debug","crc32":3683676503},
 "comment":"GCC: (GNU) 16.2.1 20260810\u0000rustc version 1.99.1 ..."}
```

sunshine 的 Build ID 为 `8d695cd9138a8ae9f2bafac7693071660fced04f`，
`.gnu_debuglink` 为 `sunshine.debug`。

## 14. FDE 计数

```sh
reify functions /usr/bin/sunshine --view fde --count --json
reify functions /usr/bin/git --view fde --count --json
reify functions /usr/bin/git --view fde --limit 3 --json
```

sunshine：`count=18964`、`stats.fde_total=18964`、`functions_total=19682`。
git：`count=5952`、`functions_total=5971`。`--limit 3` 返回 3 条 FDE，
`pc_begin` 可直接与 `functions[].address` 对齐。

## 15. 行号与内联栈

```sh
reify addr2line /usr/bin/git --debug-file "$GIT_DEBUG" --addr 0x5a2ef --inline --json
```

```json
{"address":369391,"file":"/usr/src/debug/git/git/config.c","line":2001,
 "function":"cmd_credential",
 "inline_stack":[{"file":"/usr/src/debug/git/git/config.c","function":"cmd_credential","line":2001}]}
```

## 16. 固定步长表

```sh
reify table /usr/bin/git --debug-file "$GIT_DEBUG" --addr 0x4ad0a0 --stride 32 --count 2 \
  --field name:ptr@0 --field value:u32@8 --resolve-relocations --json
```

```json
{"table":{"address":4903072,"stride":32,"count":2,"rows":[
 {"name":472446402569,"value":3996089},{"name":0,"value":3997094}]}}
```

行字段按 `--field` 顺序输出；指针字段在 `--resolve-relocations` 下解析
重定位。没有命中的地址返回 `E_ADDR_UNMAPPED`。

## 17. 构建与测试

```sh
export GOCACHE=/mnt/work/cache/go-build GOMODCACHE=/mnt/work/cache/go-mod
export GOTMPDIR=/mnt/work/cache/go-tmp TMPDIR=/mnt/work/cache/go-tmp
export GOEXPERIMENT=dwarf5
go build -o bin/reify-dwarf5 ./cmd/reify
go test ./...
```

`go test ./...`：native、cli、command、detect、mcp、service 全部通过。
MCP `tools/list` 返回 22 个工具；`reify_entry`、`reify_strings`
（`with_refs`）、`reify_verify` 的 stdio 调用见
`/mnt/data/scan-outputs/reify-cookbook-20261210/mcp.jsonl`。
