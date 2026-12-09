# reify dogfood 自评审计

- 审计对象：`reify-dogfood-20261209-212450` 的测试报告与执行会话。
- 被测二进制：`sunshine` 23,669,320 字节、`opencode` 273,500,336 字节。
- 被测 reify：`0.1.0`，commit `86caa8d2ee32184f2f0c62ed20fcf50e5ea5d9a3`。
- 审计产物：`/mnt/data/scan-outputs/reify-audit-20261209/`。
- 原报告：`/mnt/data/scan-outputs/reify-dogfood-20261209-212450/REPORT.md`。
- 原会话：`/home/wlz/.pi/agent/sessions/--home-wlz-Developer-work-reify--/2026-12-09T13-24-29-106Z_01a25afa-1731-7439-a626-0f4444f3ad2d.jsonl`。
- 核对范围：报告「好在哪」3 条 + 「差在哪」10 条，共 13 条。任务文字点名的差项只有 7 条，剩余 3 条一并核对。

## 结论

13 条中：

- 9 条成立。
- 1 条部分成立。
- 3 条不成立。

最需要修正的自评：

1. 「伪 C 不渲染字符串，105,379 行全是 `__reify_data_0`」不成立。当前产物有 81 行字符串字面量，`Basic realm=...` 在 `source-fn-1ed600.c:68796`。仍成立的是输出过大，根因是内联数据数组。
2. 「`sections` 对 Bun 输出不可信」不成立。报告把 `offset` 读成 `file_size`，又用虚拟地址末端对比文件大小；节表本身通过文件范围检查。
3. 「`--max-symbols -1` 返回 0 条」不成立。当前 `-1` 返回 1,905 条，与 `100000` 相同。

另外有两个报告未列的新问题：

- `disasm --format text` 输出函数列表，不输出反汇编。
- `source --format text` 输出节表，不输出伪 C。

## 1. 核对表

| # | 原报告条目 | 判定 | 复现与证据 |
| --- | --- | --- | --- |
| G1 | 函数边界恢复可用；sunshine 19,682，opencode 9,761；`.eh_frame=18,964` | 成立 | `functions` 返回 19,682 / 9,761；sunshine `.eh_frame=18,964`；`main=0xd0b00 size=12,376`。opencode 无 `.eh_frame`，有 4,064 条 scan 边界，可信度需逐条看。 |
| G2 | 合并前的独立常量入口能穿 GOT/重定位；旧 `xref` 对该字符串为 0 | 部分成立 | 旧入口返回 1 条，但 `ref_type=rip_relative`，不是 GOT。当前 `xref` 也返回同一条，报告「直接 xref 为 0」已不成立。 |
| G3 | `extract` 能读 Bun 内嵌 JS | 成立 | `opencode --addr 173624685 --kind string_c --max-bytes 10240` 返回 10,235 字节，开头是 `d("auth",...`。限制是地址必须先知道，没有 Bun 自动定位。 |
| B1 | 未知 flag 直接 panic | 成立 | `sections ... --json --bogus` rc=2，stderr 是 Go 栈；`commands.go:839` 调 `emit(..., nil, ...)`，`commands.go:879` 解引用 nil。 |
| B2 | `disasm` 非 JSON 模式输出原始 JSON | 成立 | 默认输出 1 行 124,687 字节 JSON。新增反例：`--format text` 输出 200 条 `address=... functions`，不是汇编。 |
| B3 | `disasm` 不解析符号名 | 成立 | 输出仍是 `call 0x6848850`、`lea rdi, ptr [rbp+...]`；无 `sub_0x...`、字符串或 GOT 名。 |
| B4 | 伪 C 不渲染字符串；105,379 行全是 `__reify_data_0` | 不成立 | 当前 `sunshine-main.c` 有 81 行带引号字符串，`unsetenv("GDK_PIXBUF_MODULEDIR")` 在 98,965 行；`Basic realm=...` 在 `source-fn-1ed600.c:68796`。仍有 202 个 `__reify_data_N` 表达式和 404,960 字节内联数组，输出过大成立，字符串全不渲染不成立。 |
| B5 | `source` 与 `disasm` 边界不同；无实际解析范围字段 | 成立 | `disasm` 475 条指令，`source` `instructions=1743`，两边都有 18 条 `branch-target-outside-region`；函数 size 2,401，source 没给 parsed range。 |
| B6 | `detect` 把 opencode 判成 rust，函数计数 685 与 9,761 不一致 | 成立 | `language=rust`、`os=unknown`、`functions_total=685`；`functions` 命令 9,761。 |
| B7 | `strings` 的 limit 静默截断 | 成立 | `--limit 200000` 返回 200,000，`truncated:null`；`--limit -1` 返回 210,460；`stats.strings_total` 始终等于当前页条数。 |
| B8 | 合并前两个入口越界处理不一致；空 `xrefs` 省略键 | 成立 | 越界地址上旧 `xref` rc=0、`ok:true`、无 `xrefs` 键；旧常量入口 rc=2 `E_ADDR_UNMAPPED`；`extract` rc=2，且错误同时出现在 `error` 与 `extract.error`。 |
| B9 | `sections` 对 Bun 输出不可信；`.init` file_size 107,218,028；`.bun` 超出文件 | 不成立 | `.init` 的 `file_size=27`，`107,218,028` 是 `offset`。`.text` vaddr 结束 109,347,945，`.init` 从 109,347,948 开始，隔 3 字节。`.bun` 文件末 109,154,304 + 164,291,759 = 273,446,063，小于文件 273,500,336。 |
| B10 | `--max-symbols -1` 被当成 0，返回 0 条 | 不成立 | `--max-symbols -1` 与 `100000` 都返回 1,905 条，`truncated:null`。 |

## 2. 关键差异

### 2.1 伪 C 字符串：报告结论与产物矛盾

原报告称：

```text
sunshine main 的 105,379 行里，字符串全部是 __reify_data_0 + 7680
```

实际产物：

```text
$ grep -c '"' out/sunshine-main.c
81
$ nl -ba out/sunshine-main.c | sed -n '98965p'
98965    v1005 = (uint64_t)(unsetenv("GDK_PIXBUF_MODULEDIR"));

$ grep -n 'Basic realm' source-fn-1ed600.c
68796: ... "Basic realm=\"Sunshine Gamestream Host\", charset=\"UTF-8\"" ...
```

精确统计：

```text
sunshine main: 105,379 行，9,775,249 字节
引号行: 81
__reify_data_0 引用: 28
全部 __reify_data_N 引用: 202
__reify_data_0[404960] 静态数组: 1 个
```

结论：

- 「不渲染字符串」不成立。
- 「输出不可读」成立，但主因是 404,960 字节内联数组和 1 MiB 级 data blob，不是所有字符串都未解析。
- 仍有一些间接数据引用是 `__reify_data_N + offset`；这些适合改成「字符串注释或外部数据文件」，不应再声称全部字符串未渲染。

### 2.2 sections：报告读错了字段

`out/sections-opencode.json` 的实际值：

```text
.text   vaddr=27528448    offset=25398528   file_size=81819497
.init   vaddr=109347948   offset=107218028  file_size=27
.bun    vaddr=111288320   offset=109154304  file_size=164291759
```

计算：

```text
.text vaddr end = 27528448 + 81819497 = 109347945
.init vaddr     = 109347948              // 晚 3 字节，正常对齐
.init file end  = 107218028 + 27 = 107218055
.bun file end   = 109154304 + 164291759 = 273446063
file size       = 273500336              // .bun 文件范围仍在文件内
```

报告把 `.init` 的 `offset=107218028` 当成 `file_size`，又把 `.bun` 的虚拟地址末端当成文件末端，因此得出「节表不可信」。节表本身没有越界或重叠。可改进的是输出字段名和表头，而不是修改加载器。

### 2.3 独立常量入口的 xref 对比已过期

当前同一个地址：

```text
xref 0x13b5658 -> 1 条，ref_type=rip_relative，fn=sub_0x1ed600
```

旧常量入口的额外价值是扫描 reloc/GOT/data pointer，但这条命中是 rip-relative，不能用来证明「直接 xref 为 0」。报告应改为：

```text
xref 命中；合并后的 xref 默认合并 reloc/GOT/data pointer 来源。
```

### 2.4 `disasm/source --format text` 是新问题

```text
$ reify disasm /usr/bin/opencode --address 0x1a4af70 --size 0x200 --format text
address=43687664 id=fn:0x29a9ef0:uv_tty_reset_mode name=uv_tty_reset_mode ...
... 共 200 行函数记录

$ reify source /usr/bin/sunshine --func main --detail summary --format text
executable=false file_backed=true file_size=36 flags=2 memory_size=36 name=.note.gnu.build-id ...
... 共 38 行节表
```

原因：`primaryKey` 没有 `disasm` / `source` 分支，文本渲染器落到 `primaryArrays` 的 `functions` 或 `sections`。这比原报告的「输出 JSON」更严重：用户以为拿到了人类可读输出，实际拿到了另一张表。

### 2.5 `--max-symbols -1` 已修复

```text
--max-symbols -1      -> 1,905 symbols, truncated=null
--max-symbols 100000  -> 1,905 symbols, truncated=null
```

报告自己也写了「本次未复现」；这条不应继续列为当前缺陷。

## 3. 执行流程审计

### 3.1 调用次数：报告 180，会话实际 263

报告口径：

```text
CMDS.tsv 93 条 + 80 条 extract 批处理 + 约 7 条单发 = 180
```

逐条会话统计：

| 来源 | 次数 | 说明 |
| --- | ---: | --- |
| `CMDS.tsv` 记录 | 93 | `run.sh` 的 `r` 包装器 |
| 第 1 次 80 地址循环 | 80 | 全部空结果 |
| 第 2 次 80 地址循环 | 80 | 修正 jq key 后成功 |
| 直接单发（未记账） | 10 | 2 + 5 + 1 + 2 |
| 合计 | 263 | 比报告多 83 |

83 的来源：

- 第 1 次 80 次 extract 没被计入。
- 单发从 7 估成 10，差 3。

证据：

- `CMDS.tsv` 93 行；7 行非 0。
- `out/main-lea-addrs.txt` 80 行。
- 会话第 183 行第一次 80 循环；第 184 行输出为空；第 189 行第二次循环；第 190 行输出 80 行。
- 第一次命令用了 `.value // .string`，实际键是 `.extract.string_value`。

### 3.2 失败与浪费

| 问题 | 次数 | 证据 | 成本 |
| --- | ---: | --- | --- |
| 全局 flag 放在子命令前 | 2 | `CMDS.tsv:1-2`，`unknown command "--json"` | 约 0.3 s |
| 未知 flag panic | 1 | `CMDS.tsv:93`，Go 栈 | 0.02 s |
| 错误地址 `0x<十进制>` | 6 | `CMDS.tsv:22,24,26,28,29,30` | 3 次 xref 共 18.6 s |
| 非法 disasm 区域 | 1 | `CMDS.tsv:9`，rc=5 | 0.04 s |
| 第一次 80 地址循环空结果 | 80 | 会话 183-184 | 约 14 s |
| 越界 xref 返回 ok | 4 | `CMDS.tsv:22,24,26` 及后续 | 约 24 s |
| **合计失败/无效调用** | **87+** | 约 33% | 约 57 s |

`CMDS.tsv` 时间分布：

```text
93 次总耗时 118,354 ms
xref       10 次  54,997 ms
xref   8 次  27,869 ms
constants  43 次  17,530 ms
disasm      8 次   4,595 ms
source      2 次   3,642 ms
strings     3 次   3,954 ms
```

再加 160 次 extract 循环，约 27 s。实际 reify 等待时间约 145 s。

### 3.3 流程问题

1. **全局 flag 位置不直观。** `--help` 写 `Common flags: --json`，但 `reify --json detect` 直接报 unknown command。两次 detect 都先踩坑。
2. **60 次常量搜索是盲试。** 43 次 `constants`，同一值重复：`opencode` 3 次、`auth` 3 次、`Manage` 2 次、`log` 2 次、`auth.json` 2 次。缺少 `--value-regex`、`--all` 或「在 `.bun` 内列出候选字符串」。
3. **批处理键写错，重跑 80 次。** `extract` 结果在 `.extract.string_value`；第一次用 `.value // .string`，80 行全空。skill 没有给出这条精确路径。
4. **地址换算靠人。** 十进制地址被写成 `0x20901705`，先跑 3 次 6 秒 xref，再跑 3 次旧入口报错。CLI 接受十进制，但帮助没有明确，也没有回显规范十六进制。
5. **反汇编需要三份 JSON join。** 8 次 disasm 后写 80 行 `annotate.awk`，把 functions、relocs、strings 合并；否则 415 个 call 不可读。
6. **伪 C 太大，回到汇编。** main 输出 9.77 MB；auth 函数 6.82 MB，其中两个 1 MiB data blob；实际字符串已渲染，但仍被数据数组淹没。
7. **`--format text` 误导。** disasm/source 的 text 输出不是目标对象；用户会以为命令失败或数据错误。
8. **空结果与截断不可区分。** `xrefs` 空时键消失；`strings` 截断时 `truncated:null`；`extract` 错误嵌在 `extract.error`，与顶层 `error` 重复。
9. **两个入口的地址校验不一致。** 这直接制造了 3 次无效 xref；审计后新需求要求合并成一条路径。
10. **报告统计口径没有区分「可信边界」和「扫描边界」。** opencode 9,761 条中 4,064 条来自 scan；报告把它当作与 `.eh_frame` 同级的可靠边界。

### 3.4 本该一条命令

| 本次做法 | 目标命令 | 省掉 |
| --- | --- | --- |
| `functions` + `disasm` + `relocs` + `strings` + `annotate.awk` | `reify disasm <file> --func NAME --annotate --json` | 3 份 JSON join、80 行 awk |
| `xref` + 常量入口 + `disasm` + `source` + `functions` | `reify explain <file> --addr 0x... --json` | 5 条命令、地址重复加载 |
| 80 次 `extract` 循环 | `reify extract <file> --addresses @addrs.txt --kind string_c --batch --json` | 80 次进程启动、2 次循环 |
| 43 次 `constants` 盲试 | `reify strings <file> --section .bun --min-len 8 --filter 'value~auth'` | 40+ 次查询 |
| `detect` + `functions` + `strings` + `extract` | `reify detect <file> --runtime bun --boundaries` | 运行时识别、边界、JS 范围 |
| 手动 `jq -r .disassembly` | `reify disasm ... --format text` | 管道和格式知识 |
| 手动 `printf '0x%x'` | `reify xref --addr 547...` 统一回显 | 地址换算错误 |
| `xref` 单地址重复 10 次 | `reify xref --addresses a,b,c`（当前已支持逗号） | 重复加载和扫描 |
| `source` 9.77 MB 后 grep | `reify source ... --data external --save out/` | 内联 data blob |
| `sections` 人工核对 | `reify sections ... --format table --check` | 字段误读 |

## 4. 优化项清单

### 4.1 reify（交互层与非功能性）

| ID | 优先级 | 问题 | 文件 | 改动量 | 验收 |
| --- | --- | --- | --- | --- | --- |
| R1 | P0 | 未知 flag panic | `internal/cli/commands.go:835-839`、`:849-882` | S，约 0.5 h | `reify sections ... --bogus` rc=2，stderr 只有 `usage_error: flag provided but not defined`，无栈 |
| R2 | P0 | `disasm/source --format text` 选错主列表 | `internal/cli/output.go:286-311`、`:459-463` | S，约 1 h | `disasm --format text` 第一行是 `0x...` 汇编；`source --format text` 是 C；`--json` 不变 |
| R3 | P0 | `source` 内联 data blob 太大 | `internal/cli/commands.go:104-160`、`internal/cli/cli.go` | M，约 0.5 d | `source --data external --save DIR` 输出 C 小于 1 MB，data 写独立文件；默认 `--detail summary` 不打印数组 |
| R4 | P0 | 地址校验分裂 | `internal/cli/commands.go:365-375`、`:469-479`、`internal/backend/native/native.go:560-587` | S，约 2 h | 越界统一 `E_ADDR_UNMAPPED`；`.bss` 统一 `E_ADDR_OUT_OF_RANGE`；空 `xrefs` 返回 `[]` |
| R5 | P1 | `extract` 只能单地址 | `internal/cli/commands.go:211-250`、`internal/cli/cli.go` | M，约 0.5 d | `--addresses @file` 一次加载、批量输出；80 地址不启 80 个进程 |
| R6 | P1 | `strings` 截断不可见 | `internal/backend/native/native.go:359-382`、`schema/schema.go:401-423` | S/M，约 2 h | `limit=200` 时 `truncated:["strings"]`，`strings_total=210460`，另给 `strings_shown=200` |
| R7 | P1 | 全局 flag 必须在子命令后 | `internal/cli/cli.go:60-90`、`commands.go` 各 usage | S，约 1 h | `reify --json detect ...` 与 `reify detect ... --json` 等价；帮助写清位置 |
| R8 | P1 | sections 字段名导致误读 | `schema/schema.go:156-166`、`internal/cli/render.go` | S，约 2 h | 表头明确 `vaddr / offset / file_size / memory_size`；`--format table` 不再把 offset 当 file_size |
| R9 | P2 | `detect` 函数计数口径混淆 | `internal/backend/native/native.go:880-891`、`schema/schema.go:401-423` | S，约 2 h | `detect` 输出 `symbol_functions_total=685`；`functions` 输出 `boundary_functions_total=9761`，不再同名 |
| R10 | P2 | 十进制/十六进制地址不统一 | `internal/cli/commands.go:727-750` | S，约 1 h | `--addr 20665944` 与 `--addr 0x13b5658` 等价；结果回显 `address_hex` |
| R11 | P2 | skill/help 没有精确 jq 路径和批量示例 | `skills/reify/SKILL.md`、`README*.md`、`docs/` | S，约 2 h | 文档含 `.extract.string_value`、`--address a,b`、常量→xref 链路 |
| R12 | P2 | `source` 帮助没有 `--data/--save` | `internal/cli/commands.go:104-160`、usage 文本 | S，约 0.5 h | `source --help` 列出 external data 用法 |

### 4.2 yaklang（功能性）

| ID | 优先级 | 问题 | 文件 | 改动量 | 验收 |
| --- | --- | --- | --- | --- | --- |
| Y1 | P0 | 反汇编不解析符号/字符串/GOT | `common/yak/reify/core/asm2lowir/annotate.go`、`loader/arch/internal/x86/disasm.go` | M/L，约 2-3 d | `call 0x...` 变 `call sub_0x...`；`lea` 显示字符串；GOT 槽显示导入名；`--no-annotate` 可关 |
| Y2 | P0 | 间接数据/字符串仍是 `__reify_data_N + off` | `core/ssa2source/csource/emit_ssa.go:1532-1543`、`csource/data.go:58-89` | M/L，约 2 d | 指针指向字符串时输出字面量或 `/* .rodata+off */`；`--data external` 后源码不含大数组 |
| Y3 | P0 | Bun/Node SEA/Deno 识别缺失 | `loader/language/language.go:45`、`loader/language/*`、`core/extract` | L，约 3-4 d | opencode 报 `runtime=bun`，列出 `.bun/.bun_builtins` 范围与 JS 入口；不再只报 rust |
| Y4 | P0 | 没有地址合并查询 | `common/yak/reify/explain.go`（新） | M，约 2 d | `explain --addr` 一次返回函数、调用者/被调用者、xrefs、字符串、反汇编片段 |
| Y5 | P1 | 调用图只有一层且不可导出 | `core/callgraph`（新）、`callees.go:1338-1507` | M，约 2 d | `callgraph --func main --depth 2 --json/csv`，节点和边稳定 |
| Y6 | P1 | 尾块/跳转表归属未解析 | `core/asm2lowir/asm2lowir.go:658`、`:781` | M，约 2 d | `branch-target-outside-region` 带 owner 函数；`source` 与 `disasm` 的 parsed range 一致或显式标扩展 |
| Y7 | P1 | strings 引擎不返回 total/truncated | `common/yak/reify/queries.go:185-187` | S，约 0.5 d | 引擎返回 `Total/Truncated`；CLI 能区分「没找到」与「被 limit 截断」 |
| Y8 | P1 | detect 语言只看符号表 | `loader/language/rust/plugin.go:16-40`、`language.go:76-135` | M，约 1-2 d | 混合运行时给 `runtime` 和 `language_evidence`；不再因任意 Rust 符号把 Bun 判成 rust |
| Y9 | P2 | extract 无批量引擎 API | `common/yak/reify/extract.go:188-210` | S/M，约 1 d | 一次 Inspect 解码 N 个地址；CLI 批量复用 |
| Y10 | P2 | sections 无一致性诊断 | `loader/elf`、`core/image.go` | S/M，约 1 d | 只在越界/重叠时给 diagnostics；opencode 不误报 |

### 4.3 不建议做的改动

- 不要按原报告修改 `sections` 解析：opencode 的节表没有越界；先修字段展示和校验诊断。
- 不要把 `--max-symbols -1` 当未修 bug；当前已返回全部 1,905 条。
- 不要为「字符串全部未渲染」重写 C 生成器；先统计剩余 `__reify_data_N`，只处理指向字符串/符号的引用。
- 不要默认输出全部 strings；`210,460` 条会淹没终端，保留分页并修 `truncated` 标记。

## 5. 建议顺序

1. **第 1 天：reify P0 交互修复。** R1 panic、R2 text 渲染、R4 地址校验、R7 全局 flag。
2. **第 2 天：数据可读性。** R3 source external data、R6 strings total/truncated、R8 sections 表头。
3. **第 3-5 天：yaklang 核心能力。** Y1 反汇编注解、Y2 间接字符串、Y4 explain、Y3 Bun 识别。
4. **第 6-7 天：证据链。** Y5 callgraph、Y6 tail block、Y7 strings、Y8 detect。
5. **最后：** 更新 skill/README/MCP，重跑本审计的 13 条，保留真实输出。

## 6. 复现命令

```bash
REIFY=/home/wlz/Developer/work/reify/bin/reify
AUD=/mnt/data/scan-outputs/reify-audit-20261209

$REIFY --version

$REIFY functions /usr/bin/sunshine --limit -1 --json
$REIFY functions /usr/bin/opencode --limit -1 --json

$REIFY xref /usr/bin/sunshine --address 0x13b5658 --json
$REIFY extract /usr/bin/opencode --addr 173624685 --kind string_c --max-bytes 10240 --json

$REIFY sections /usr/bin/sunshine --json --bogus
$REIFY disasm /usr/bin/opencode --address 0x1a4af70 --size 0x200
$REIFY disasm /usr/bin/opencode --address 0x1a4af70 --size 0x200 --format text
$REIFY source /usr/bin/sunshine --func main --detail body --json
$REIFY source /usr/bin/sunshine --func sub_0x1ed600 --detail body --json

$REIFY detect /usr/bin/opencode --json
$REIFY strings /usr/bin/sunshine --limit 200 --json
$REIFY strings /usr/bin/sunshine --limit 200000 --json
$REIFY strings /usr/bin/sunshine --limit -1 --json

$REIFY xref /usr/bin/sunshine --address 0x20901705 --json
$REIFY extract /usr/bin/sunshine --addr 0x20901705 --kind u8 --json

$REIFY symbols /usr/bin/opencode --json --max-symbols -1
```

## 7. 产物索引

```text
/mnt/data/scan-outputs/reify-audit-20261209/
  functions-sunshine.json
  functions-opencode.json
  xref-sunshine.json
  extract-opencode-auth.json
  source-sunshine-main.json
  source-sunshine-main.c
  source-fn-1ed600.c
  detect-opencode.json
  strings-sunshine-200.json
  strings-sunshine-200000.json
  strings-sunshine-all.json
  sections-opencode.json
  symbols-opencode--1.json
  panic.err
  disasm-default.out
  disasm-text.out
  source-text.out
```

## 8. 后续需求影响

审计后新增需求：独立常量引用入口已并入 `xref`，默认扫描全部来源。本文件中的 `xref` 均为当前命令；该需求改变了本审计中的命令面：

- B8 的「两个入口不一致」会在合并后消失。
- G2 的「独立入口独有」不再成立，`xref` 默认就是全套来源。
- 本文件的旧命令仅用于复现审计时状态；实施合并后，README/skill/docs 必须只写 `xref`。

## 9. 实施状态（2026-12-09 晚）

| 项 | 状态 | 证据 |
| --- | --- | --- |
| R1 未知 flag panic | 已完成 | `reify sections /bin/ls --bogus` rc=0，stderr warning；未知子命令 rc=2 |
| R2 text 选错主列表 | 已完成 | `disasm` 默认 text 首行 `0x... push rbp`；`source` 默认 text 以 `#include` 开头 |
| R3 source 内联数据 | 部分完成 | `--data external --save` 把 main C 降到 493,546 字节；默认内联仍 9.3 MiB，并给 warning |
| R4 地址校验 | 已完成 | xref 越界 rc=2 E_ADDR_UNMAPPED；`.bss` rc=2 E_ADDR_OUT_OF_RANGE；空 `xrefs` 为 `[]` |
| R5 extract 批量 | 未开始 | 仍在优化清单 |
| R6 strings truncated | 已完成 | `--limit 2` 时 `truncated:["strings"]`、`strings_total=210460` |
| R7 全局 flag 前置 | 已完成 | `reify --json detect /usr/bin/sunshine` rc=0 |
| R8 sections 表头 | 部分完成 | 字段名未全改，审计证据已明确 |
| R9 detect 计数口径 | 部分完成 | 新增 `runtime`；`functions_total` 仍为符号口径 |
| R10 地址基数 | 已完成 | `--addr`/`--address` 接受十进制和十六进制；错误回显统一 |
| R11 skill/help | 已完成 | README、SKILL、help 已同步 xref/source/strings |
| R12 source help | 已完成 | `source --help` 列出 `--data external --save` |
| Y1 反汇编符号化 | 部分完成 | text 模式内部 call 显示 `sub_0x3974c60`；JSON 仅在需要时带 `call_targets` |
| Y2 间接字符串 | 部分完成 | 直接字面量已渲染；大 blob 仍需 external data |
| Y3 Bun/Node SEA | 部分完成 | opencode 输出 `runtime=bun`；Node SEA/Deno 仅按段名识别，未解析内嵌脚本入口 |
| Y4 地址合并查询 | 已完成 | `reify explain <file> --addr 0x...` 一次返回函数、节、符号、xrefs 和反汇编；CLI/MCP 均可用 |
| Y5 调用图导出 | 未开始 | 仍在优化清单 |
| Y6 跳转表归属 | 部分完成 | 引擎有 `annotateBranchOwners` 单测；真实 `disasm --func` 的目标不在当前边界子集时仍不带 owner |
| Y7 strings 引擎 total | 部分完成 | CLI 层已补 total/truncated，引擎层未改 |
| Y8 detect 语言证据 | 部分完成 | runtime 已输出，`language_evidence` 未加 |
| Y9 extract 批量引擎 | 未开始 | 仍在优化清单 |
| Y10 sections 诊断 | 未开始 | 仍在优化清单 |

详细分析见：

- `docs/SOURCE-EXPORT-AUDIT.md`：C 导出 9.7 MB 的根因与 external data 修法。
- `docs/STORAGE-ONLY-DECOMPILATION.md`：只入库、按需查询的可行性。
- `docs/STRUCT-RECOVERY-ISSUES.md`：结构体恢复问题清单，另开分支与 PR。
