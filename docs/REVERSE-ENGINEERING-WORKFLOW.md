# 基本逆向思路与证据收敛

本文说明用 reify 从二进制到结论的工作顺序。完整命令面、每个命令的示例、
输出控制和 MCP 工具见
[skills/reify/SKILL.md](../skills/reify/SKILL.md)；CLI/MCP 等价清单见
[CLI-MCP-PARITY.md](CLI-MCP-PARITY.md)。

## 0. 先确认调试信息路径

发布版用 `GOEXPERIMENT=dwarf5` 构建；`scripts/build-matrix.sh` 和 release
workflow 已设置。先读构建标识，再决定是否加载外部调试文件：

```sh
FILE=/usr/bin/git
reify detect "$FILE" --json --jq '{build_id,debuglink,comment,entry}'
reify sections "$FILE" --program-headers --format table
reify symbols "$FILE" --include dynamic,local --debug-file auto --max-symbols -1 --json
```

`build_id`、`debuglink.name`、`debuglink.crc32` 来自 ELF note 和
`.gnu_debuglink`；`--debug-file auto` 依次查
`/usr/lib/debug/.build-id/<xx>/<rest>.debug`、debuginfod 缓存和
`.gnu_debuglink` 同目录/`.debug/`/`/usr/lib/debug/...`。显式文件用
`--debug-file /path/to/debuginfo`。

## 1. 先识别目标

```sh
FILE=/bin/ls
reify detect "$FILE" --detail summary --json
```

看：

- `kind`、`format`、`arch`、`bits`、`os`、`language`、`runtime`
- `entry`、`entry_point`、`elf_header`（`e_entry`、`e_phoff`、`e_shoff` 等）
- `input.sha256`，后续证据都绑定这个 hash
- `stats`、`diagnostics`、`truncated`

`entry` 是 ELF 入口；`runtime=bun` 只说明存在 Bun 段，不说明内嵌脚本入口
位置。内嵌 JS 用第 4 节的段/常量/范围流程，不新增子命令。

## 2. 建立地址空间

```sh
reify sections "$FILE" --format table
reify sections "$FILE" --exec \
  --fields name,vaddr,offset,file_size,memory_size,executable,file_backed \
  --format table
```

看 `.text`、`.rodata`、`.data`、`.bss`、`.got`、`.plt`、`.init_array`、
`.eh_frame`。必须区分 `vaddr` 与 `offset`；`.bss` 的 `file_backed=false`。
需要原始字节时用 `dump`：

```sh
reify dump "$FILE" --section .rodata --max-bytes 64 --format text
```

## 3. 建立符号与函数表

```sh
reify symbols "$FILE" --max-symbols -1 --json
reify functions "$FILE" --limit -1 --json
```

看 `name`、`address`、`size`、`kind`、`source`、`trusted`、`imported`、
`dynamic`。优先级：

1. `symbol`、`eh_frame`、`function_start`
2. `plt`、`init_array`
3. `scan`、`call_target`（候选，必须二次确认）

`stats.boundaries` 给出各来源数量。`truncated` 非空时，不能把当前页当作
完整函数表。

常用筛选：

```sh
reify symbols "$FILE" --filter main --fields address,kind,name,demangled --format table
reify functions "$FILE" --filter main --fields address,size,source,trusted --format table
```

## 3.5 入口链与 main 候选

```sh
reify entry "$FILE" --debug-file auto --json
```

读 `entry_report.entry`、`start_main_call.address`、`start_main_call.call_target_name`、
`main.address`、`main.source`、`main.confidence` 和 `args.rdi`。没有
`__libc_start_main` 调用时，报告 `confidence=partial`，用
`reify disasm "$FILE" --range 0xENTRY:0xENTRY+0x40 --resolve-targets` 继续。

## 4. 找入口、字符串和常量

入口名称通常来自符号表或 `_start`/`main` 等符号；没有符号时不要凭
`detect` 猜入口。

```sh
reify strings "$FILE" --min-len 8 --limit 2000 --json
reify strings "$FILE" --filter 'value contains password' --min-len 4 --json
reify constants "$FILE" --value 'Basic realm' --kind string_c --substring --json
reify extract "$FILE" --addr 0x3040 --kind string_c --json
reify extract "$FILE" --addr 0x3040 --kind bytes --size 32 --context 8 --json
reify extract "$FILE" --range 0x3040:0x3060 --kind bytes --json
reify extract "$FILE" --section .rodata --kind bytes --size 16 --json
reify extract "$FILE" --addresses 0x3040,0x3050 --kind string_c --json
printf '0x3040\n0x3050\n' > /tmp/addrs.txt
reify extract "$FILE" --addrs-file /tmp/addrs.txt --kind string_c --json
reify constants "$FILE" --value 'Basic realm' --substring --around 8 --json
```

看 `address`、`file_offset`、`section`、`section_offset`、`length`、
`encoding`、`source`、`confidence`。字符串只是定位线索。同一内容可能有多份；
后续 xref 必须使用命中的那个地址。`--addr` + `--size` 是范围；
`--section` 从节起点读；`--file-offset` 读文件偏移，包括 ELF header 的
`e_entry`（此时 `section="<file>"`）。

### Bun / Node SEA 的现有能力流程

不要为单一格式加子命令。用段表、常量和范围取数：

```sh
reify constants "$FILE" --value '#!/usr/bin/env bun' --substring --limit 20 --json
reify constants "$FILE" --value '/$bunfs/root/chunk-' --substring --limit 20 --json
reify extract "$FILE" --addr 0xA6F8BCD --kind string_c --max-bytes 20000 --json
reify dump "$FILE" --section .bun --max-bytes 256 --format text
reify dump "$FILE" --section .bun --addr 0xA6F8BCD --size 256 --format text
```

`extract` 的 `section_offset` 是节内偏移，可用于报告“chunk 内偏移”。
shebang 和 chunk 路径是定位线索，不是完整模块表；没有第二条路径确认时
标 `partial`。

## 5. 用 xref 找引用

```sh
reify xref "$FILE" --addr 0x3040 --json --progress=false
reify xref "$FILE" --addr 0x3040 --sources insn --json --progress=false
reify xref "$FILE" --addr 0x3040 --sources reloc,got,data --json --progress=false
reify explain "$FILE" --addr 0x3040 --json
```

`xref` 是唯一的引用命令，默认扫描：

- 指令中的绝对地址和 RIP 相对地址
- 重定位
- GOT/PLT 槽
- 数据指针

每条命中看 `from_address`、`to`、`function_name`、`instruction`、`bytes`、
`ref_type`、`section`、`confidence`。同时读 `coverage`：

- `complete=true` 且 `xrefs=[]` 才表示“扫描过、没找到直接引用”；
- `complete=false` 表示有源未扫、字节未覆盖、达到 `max_refs` 或地址校验失败；
- `unmatched_targets` 是未命中的目标地址；
- `instruction_scan=false` 时不能声称“指令里没有引用”。

批量地址用 `--addresses` 或 `--addrs-file`，一次加载并给出覆盖统计。
`explain` 一次返回包含函数、包含节、函数内符号、xrefs 和反汇编；JSON 同时
有单数 `function`、`section` 与数组 `functions`、`sections`、`symbols`。

## 6. 读逻辑

```sh
reify explain "$FILE" --addr 0x3040 --json
reify disasm "$FILE" --func main --format text
reify disasm "$FILE" --address 0x3040 --size 0x80 --format text
reify source "$FILE" --func main --detail body
reify source "$FILE" --func main --data external --save /tmp/source.json
reify lift "$FILE" --func main --mode ssair --json
```

先看 xref 所在指令和函数序言，再看调用目标、字符串操作数、比较和分支。
`disasm --json` 的 `instructions[]` 给出 `address`、`file_offset`、`bytes`、
`text`、`target`、`target_kind` 和 `annotations`；`--annotate
calls,imports,strings` 用符号/重定位/字符串填充。伪 C 用来读数据流，不用来
替代汇编证据。`--strict-boundary` 可避免启发式边界被扩展到下一个可信函数
起点；`--data external` 可把大数组移出 C 文件。

## 6.5 原始 FDE、固定步长表和地址核验

```sh
reify functions "$FILE" --view fde --count --json
reify functions "$FILE" --view fde --limit 10 --json
reify table "$FILE" --addr 0xADDR --stride 32 --count 8 \
  --field name:ptr@0 --field value:u32@8 --resolve-relocations --json
reify verify "$FILE" --addr 0xADDR --debug-file auto --json
```

FDE 的 `pc_begin`/`pc_range` 是 `.eh_frame` 原始边界；`functions[]` 还包含
符号、入口、调用目标和扫描边界。`has_fde` 标记两者交集。`table` 按
`--field NAME:TYPE@OFFSET` 解码，支持 u8/i8/u16/i16/u32/i32/u64/i64/ptr/string。
`verify` 的 `address_mapped`、`virtual_file_bytes_equal`、
`function_boundary`、`line_table` 各自独立，`verification.ok` 只有全部通过
才为 true。

问题到命令的完整手册见 `skills/reify/SKILL.md`；每节实测记录见
`docs/SKILL-COOKBOOK-TESTS.md`。

## 7. 从证据收敛出结论

### 什么算证据

一条可用证据至少有：

1. 可复现的命令；
2. 输入 `input.sha256`；
3. reify 版本；
4. 精确地址、符号或节名；
5. 字段值，或指令/字节原文；
6. `error`、`truncated`、`diagnostics` 状态。

建议加 `--deterministic`，保存 JSON，不要只保存截图或函数名。

### 抽样校验

同一事实用两条路径取一次，结果一致才写 `verified`：

```sh
# 虚拟地址路径与文件偏移路径
reify extract "$FILE" --addr 0x3040 --kind bytes --size 16 --json
reify extract "$FILE" --addr 0x18 --kind u64 --file-offset --json

# disasm 与 explain 的同一函数/指令
reify disasm "$FILE" --func sub_0x3040 --json | jq '.instructions[0]'
reify explain "$FILE" --addr 0x3040 --json | jq '{function,section,instructions:.instructions[0]}'

# xref 零结果必须带覆盖
reify xref "$FILE" --addr 0x3040 --json --progress=false | jq '{n:(.xrefs|length),coverage}'

# 批量与单地址命中集合一致
reify xref "$FILE" --addresses 0x3040,0x3050 --json --progress=false | jq '[.xrefs[].from]|sort'
```

`file_offset`、`section_offset`、`sections[].vaddr`、`sections[].offset`
必须能互相验算。`section="<file>"` 表示 ELF header 等不属于任何节的范围。

### 确证与推断

| 结果 | 性质 | 依据 |
| --- | --- | --- |
| ELF header、入口、节表、符号表、重定位 | 确证 | 文件头/节表/符号表字段 |
| 按地址读取的字节、字符串、常量 | 确证 | 文件字节和 `file_offset`/`section_offset` |
| 直接 call/jmp 的目标、绝对/RIP 相对引用 | 确证（`confidence=exact`） | 指令操作数和函数边界 |
| 重定位/GOT/数据指针引用 | 链接事实 | 重定位表或指针值；不等于运行时调用 |
| 无符号函数边界、`sub_0x...` 名称 | 推断 | `.eh_frame`/扫描/调用目标；看 `source`、`trusted` |
| xref `confidence=heuristic` | 推断 | 解码/边界不完整；必须回看指令 |
| 伪 C、结构体布局、字段名 | 推断 | SSA/恢复启发式；用 asm/xref/字段访问交叉确认 |
| Bun/Node SEA 模块、chunk、内嵌入口 | 推断 | shebang/chunk 标记和范围取数；无稳定格式解析 |
| RISC-V/ARM64 某些常量引用 | 未实现/未确认 | 见限制；不要补猜 |

确证的结论可以直接引用字段；推断的结论必须写 `partial`，并给出第二条证据或
明确写 `unverified`。

### 证据强度

| 级别 | 证据 | 能证明什么 |
| --- | --- | --- |
| A | `confidence=exact` 的绝对/RIP 相对指令引用，带 `instruction` 和 owner；或 `coverage.complete=true` 的零引用 | 可以支持调用/使用/无引用结论 |
| B | 重定位、GOT/PLT、数据指针指向目标 | 支持链接或表项；运行时使用仍需代码 |
| C | `source=scan`、`call_target` 或 `confidence=heuristic` | 只能作为候选 |
| D | 字符串/常量存在 | 只能作为定位线索 |
| E | 伪 C 或恢复结构体，没有 asm/xref 支撑 | 只能作阅读辅助 |
| F | `coverage.complete=false` 的 xref、被截断的列表、无 `source/confidence` 的结论 | 不能作为结论 |

### 排除误判

- `.bss` 没有文件字节；`E_ADDR_OUT_OF_RANGE` 不是“没有引用”，是地址不可读。
- `trusted=false` 的边界可能落在字面量池或函数中间。
- `confidence=heuristic` 必须回看 `instruction`。
- 重定位、GOT 槽、数据指针不是调用边。
- PLT thunk 不是最终被调函数，继续跟 GOT 或目标地址。
- 字符串存在不等于被使用；必须有地址级引用。
- 同一字符串可能有多份；使用 xref 命中的地址。
- `--limit`、`--max-symbols`、`--max-refs` 可能隐藏结果；先看 `stats` 和
  `truncated`。
- `E_NO_DEBUG_INFO` 只说明没有 DWARF，不说明没有符号或函数。
- 伪 C 的 `sub_0x...`、`recovered_*`、`slot_*`、`__reify_data_N` 都是
  生成名称，不是原始源码布局。

### 结论模板

```text
Claim:
  <一句话，带地址或符号>

Evidence:
  reify <version>, sha256=<hash>
  <command>
  <field=value 或 instruction>

Cross-check:
  <第二条独立命令与结果>

Confidence:
  verified | partial | unverified

Unknown:
  <证据不能证明的部分>
```

只有主证据与独立交叉检查一致时才写 `verified`。缺少一项写 `partial`；
命令失败或被截断写 `unverified`。不要用“可能”“大概”代替状态。
