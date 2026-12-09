# 基本逆向思路与证据收敛

本文说明用 reify 从二进制到结论的工作顺序。完整命令面、每个命令的示例、
输出控制和 MCP 工具见
[skills/reify/SKILL.md](../skills/reify/SKILL.md)；CLI/MCP 等价清单见
[CLI-MCP-PARITY.md](CLI-MCP-PARITY.md)。

## 1. 先识别目标

```sh
FILE=/bin/ls
reify detect "$FILE" --detail summary --json
```

看：

- `kind`、`format`、`arch`、`bits`、`os`、`language`、`runtime`
- `input.sha256`，后续证据都绑定这个 hash
- `stats`、`diagnostics`、`truncated`

`runtime=bun` 只说明存在 Bun 段，不说明内嵌脚本入口位置。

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

## 4. 找入口、字符串和常量

入口名称通常来自符号表或 `_start`/`main` 等符号；没有符号时不要凭
`detect` 猜入口。

```sh
reify strings "$FILE" --min-len 8 --limit 2000 --json
reify strings "$FILE" --filter 'value contains password' --min-len 4 --json
reify constants "$FILE" --value 'Basic realm' --kind string_c --substring --json
reify extract "$FILE" --addr 0x3040 --kind string_c --json
```

看 `address`、`file_offset`、`section`、`length`、`encoding`。字符串只是
定位线索。同一内容可能有多份；后续 xref 必须使用命中的那个地址。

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
`ref_type`、`section`、`confidence`。

`explain` 一次返回包含函数、包含节、函数内符号、xrefs 和反汇编，优先用它
减少重复加载。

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
伪 C 用来读数据流，不用来替代汇编证据。`--strict-boundary` 可避免启发式
边界被扩展到下一个可信函数起点；`--data external` 可把大数组移出 C 文件。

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

### 证据强度

| 级别 | 证据 | 能证明什么 |
| --- | --- | --- |
| A | `confidence=exact` 的绝对/RIP 相对指令引用，带 `instruction` 和 owner | 可以支持调用/使用结论 |
| B | 重定位、GOT/PLT、数据指针指向目标 | 支持链接或表项；运行时使用仍需代码 |
| C | `source=scan`、`call_target` 或 `confidence=heuristic` | 只能作为候选 |
| D | 字符串/常量存在 | 只能作为定位线索 |
| E | 伪 C 或恢复结构体，没有 asm/xref 支撑 | 只能作阅读辅助 |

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
