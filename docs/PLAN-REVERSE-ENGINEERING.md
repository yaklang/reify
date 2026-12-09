# 逆向工作流计划：补齐 reify 的 xref / 段表 / 函数边界

- 状态：部分完成；2026-12-09 审计补充见第 0 节与第 6 节，实施记录见第 8、9 节
- 日期：2026-12-09
- 触发任务：用 reify 逆向 `/usr/bin/sunshine`（22.6 MiB）与 `/usr/bin/opencode`（260.8 MiB），分析登录与运行机制
- 产物目录：`/mnt/data/scan-outputs/reify-login-20261209/`
- 结论：reify 的解析与按地址提升可用。交叉引用缺失；段表与函数边界引擎已有，但入口未暴露。这导致一半工作靠 objdump 与自写脚本补
- 当前状态：`xref` 与 `explain` 已实现，本文第 2.4 节的“没有 xref”是当时状态；当前命令面与流程以 [skills/reify/SKILL.md](../skills/reify/SKILL.md) 为准

## 0. 修订摘要（2026-12-09 审计）

本文是上一轮会话的自评草案。审计复跑了两个样本，并读取了引擎源码。
有 9 条判断需要修正。修正后的新增工作见第 6 节。

| 原文判断 | 实测与源码 | 影响 |
|---|---|---|
| G2 `detect` 的 `sections` 恒为空数组 | `schema.Report` 没有 `Sections` 字段；只有 `stats.sections` 计数 | 不是“空数组”，是“字段不存在” |
| G3 stripped 只认 11 个函数，无 `.eh_frame` 恢复 | 引擎已解析 `.eh_frame`。`asm2lowir.Discover(WithAll)`：sunshine 19,682 个边界（18,964 FDE）/681 ms；opencode 9,761 个/405 ms。`detect` 走 `Inspect`，只读符号表 | P1-1 从“实现 FDE”降为“暴露函数表” |
| G6 symbols 截断 500，无分页 | `--max-symbols` 已存在；`-1` 有缺陷，返回 0 条。`fillSymbols` 把 `limit<0` 当 0 | 先修一行，再加分页 |
| G7 地址不校验段权限 | 行为不一致：`0x13b5658` 报 `backend_failed`；`0x115e080` 返回 `ok:true` 和 33 条全零指令 | 需要统一校验，不是只加诊断 |
| G10 无 demangle | 引擎已有 C++ demangle（`core/symbol` 的 `cpp.Demangle`），报告没输出 | 入口补字段即可 |
| G11 无 debuglink / DWARF 合并 | loader 有 DWARF 时会加载；sunshine debug 文件本身没有 `.debug_*` | 需要的是 `dwarf.present=false`，不是合并 |
| P0-1 验收 `opencode --address 0x13ef6fb` | `0x13ef6fb` 是 sunshine 的 `^/api/password$` | 验收用例写错样本 |
| P0-1 在 `internal/backend/native` 做 RIP 扫描 | 与 `docs/PLAN.md` 的范围声明冲突：“不补 xref，上游没有的能力不在本仓库造” | 引擎实现 `core/xref`，本仓库只做入口；或改范围声明 |
| 2.5 第 1 条“未先用 `--detail summary` 看结构” | `summary` 对 `lift` 清空 `source`，看不到结构 | 该条不成立。应使用 `--detail body` 或先看 `stats` |

另外 3 条补充：

- opencode 的 `functions[]` 是 685 条截到 500，`truncated` 里没有 `functions`。
- `--func sub_0x1a4af70` 只出 8 条指令。边界来源 `scan`、长度 0x20；`--address 0x1a4af70 --size 0x400` 出 273 条。
- 无 selector 的 `disasm /usr/bin/sunshine` 在 `0xa2a928` 整体失败。`WithAll` 被一个坏函数打断。

## 1. 本次实测

| 项 | sunshine | opencode |
|---|---|---|
| 大小 | 23,669,320 B | 273,500,336 B |
| 格式 | ELF64 PIE，C++17，stripped | ELF64，Bun v1.4.5 单文件 |
| SHA-256 | `23edad6b…a9e7d` | `b4f4b8ad…7e449` |
| detect 符号 | 3,480 | 1,905 |
| detect 函数 | 11 | 685 |
| detect 耗时 | 21 ms | 22 ms |
| lift 单函数耗时 | 0.1–0.3 s | 0.1 s |
| lift JSON 大小 | 6.8–10.3 MB | 6.5 MB |

> 审计复跑：单函数 lift 0.35–2.2 s；`main 0xd0b00` 1.05 s。0.1–0.3 s 只适用于小函数。

调用量（会话统计）：

| 项 | 数量 |
|---|---|
| reify | 18 次（detect 5 / disasm 3 / lift 10 / structs 0） |
| python3 | 65 次 bash 调用，66 段脚本，786 行 |
| objdump | 2 次，其中全量 4,348,685 行 / 177 MB |
| readelf / nm / strings / xxd | 6 / 11 / 16 / 1 |
| 产物 | 292 MB |
| 工具耗时 | 1,120 s（其中 874 s 是 `du`/`find`） |
| token | 14.3 M |

## 2. 评价

### 2.1 做得好的

1. `detect` 快且稳。22.6 MB 21 ms，261 MB 22 ms。
2. SHA-256、格式、架构、统计一次给全。
3. 按地址提升可用。stripped C++ 也出伪 C，本次 8 个函数全部成功。
4. 恢复 3 个聚合布局：`recovered_1/2/3`。
5. JSON 信封稳定。`ok`、`error.code`、`truncated`、`stats` 齐全。
6. ID 稳定。`fn:0x1ed600` 可直接引用。
7. 261 MB 文件不崩。入口 `0x1a40d00` 反汇编正常。
8. 每条结论都能落到地址，便于复核。

### 2.2 缺少的能力

本节保留会话原文。修正见第 0 节。

| 编号 | 缺口 | 影响 |
|---|---|---|
| G1 | 无交叉引用（xref） | 无法回答“谁引用 `0x13b5658`”，被迫用 objdump |
| G2 | `detect` 的 `sections` 恒为空数组 | 需自写 ELF 头解析做 vaddr↔offset |
| G3 | stripped 只认 11 个函数（dynsym） | 无 `.eh_frame`/`.sframe` 函数恢复 |
| G4 | 无“只输出函数体”模式 | `--detail summary` 丢 `source`；`full` 输出全程序 |
| G5 | 伪 C 不还原字符串 | `__reify_data_1 + 651105` 需自写解析器 |
| G6 | symbols 截断 500，无分页 | `truncated_symbols=2980`，只能用 `nm` 补 |
| G7 | 地址不校验段权限 | `disasm --address 0x115e080` 落在 `.rodata` 仍按指令输出 |
| G8 | 无批量提升 | 8 个函数循环 8 次，每次重解析 22 MB |
| G9 | 语言检测粗 | opencode 标成 `rust`，实际 Bun/JS + Rust；`os=unknown` |
| G10 | 无 demangle / RTTI 索引 | 符号保持 `_ZNSt7__cxx…` 形态 |
| G11 | 无 debuglink / DWARF 合并 | 本次依赖 RTTI 字符串与 FDE 表 |
| G12 | 无内嵌载荷解包 | Bun `.bun` 段需自写 Python 提取 |
| G13 | 诊断无分级 | 19 条 `control transfer … outside the decoded region` 混在结果里 |
| G14 | `lift --help` 报 `usage_error` | 小问题 |

### 2.3 为什么需要额外处理结果

本节保留会话原文。修正见第 0 节。

| 额外处理 | 根因 |
|---|---|
| 截取函数体（花括号匹配） | 每次 lift 返回全程序 `source`，6.8–10.3 MB |
| 解析 `__reify_data_*` 数组 | 伪 C 用数据偏移引用字符串 |
| 解析 ELF 段表 | `sections` 为空，需自己算 vaddr↔offset |
| 解析 `.eh_frame_hdr` | 函数边界缺失，reify 只给 11 个 |
| `nm` 补符号 | symbols 截断 500 |
| 不用 `--detail summary` | summary 丢 `source`，无法读代码 |

### 2.4 为什么额外使用 objdump

1. reify 没有 xref。调用图只有上游 `--callers/--callees` 的有限层展开，本 CLI 未暴露。skill 的 “No call graph or xref yet” 过于绝对。
2. 找“谁引用登录字符串”，只能扫 RIP 相对位移。objdump 的 `# 13b5658 <…>` 注释一次给全。
3. 路由表 `0x206520` 的 50 条路由→处理函数，同样靠该注释。
4. 4,348,685 行一次生成，grep 秒级。
5. 代价：292 MB 产物，多轮 grep。

### 2.5 本次执行的失误

1. 未先用 `--detail summary` 看结构，直接跑 full。
2. 未跑 `reify structs`。成本高，但可后台跑。
3. 未核实 sunshine debug 文件就下结论。已核实：该文件无 `.debug_*` 段，只有 dynsym。
4. opencode 的 `disasm 0x115e080` 选错地址。应先用段权限校验。
5. 未把 652 个 JS 模块拆成独立文件，只做 568 段拼接。

## 3. 计划

优先级：P0 先做，直接消除最痛的四处人工处理。

### P0-1 `reify xref`

- 动机：G1。
- 契约：

```bash
reify xref <path> --address 0x13b5658 [--size 0] [--json] [--detail summary|full]
```

- JSON：`xrefs[] {from, function, instruction, kind, confidence}`；`stats.xrefs_total`。
- 语义：列出所有直接引用目标地址的指令；`function` 为 FDE 归属函数起点。
- 实现：`internal/backend/native` 先做 RIP 相对位移扫描（`lea`/`mov` 32 位 disp），标注 `kind: "rip_relative"`、`confidence: "heuristic"`。若 yaklang reify 后续提供 xref API，直接替换。
- 验收：
  - `reify xref /usr/bin/sunshine --address 0x13b5658 --json` 返回 `from=0x1ed8ac`、`function=0x1ed600`。
  - `reify xref /usr/bin/opencode --address 0x13ef6fb --json` 返回 `from=0x207950`、`function=0x206520`。

> 审计修正（2026-12-09）：`0x13ef6fb` 是 sunshine 的 `^/api/password$`，不是 opencode。删除该行或换 opencode 样本。扫描器建议放引擎 `core/xref`，见 S1-5。

- 性能：20 MB `.text` 扫描 ≤ 2 s。

> 审计补充（2026-12-09）：2 s 未验证。按 `objdump -d` 全量 4.35M 行约 7 s 估算，轻量解码扫描先按 15 s 设上限。见 S1-5。

### P0-2 `reify strings`

- 动机：G2、G5。
- 契约：

```bash
reify strings <path> [--min-len 4] [--section .rodata] [--json]
```

- JSON：`strings[] {value, address, section, encoding}`；`stats.strings_total`。
- 验收：sunshine 命中 `Basic realm="Sunshine Gamestream Host", charset="UTF-8"` @ `0x13b5658`。
- 性能：22 MB 输入 ≤ 1 s。

> 审计补充（2026-12-09）：需要 `--at`（按地址取一个字符串）和 `--grep`（按内容找地址），见 S1-6。只做枚举不解决本次问题。

### P0-3 `reify sections`

- 动机：G2。
- 契约：`reify sections <path> --json`。
- JSON：`sections[] {name, type, vaddr, offset, size, flags}`；同时修复 `detect.sections` 为空。
- 验收：sunshine 返回 38 段，opencode 返回 37 段；`.text` 带 `X` 标志。

> 审计修正（2026-12-09）：不是“修复空数组”。`schema.Report` 没有 `Sections` 字段，只有 `stats.sections` 计数。要新增结构，见 S0-6。`executable` 用 `Hints.ExecSections` 判定，不要猜 section flags。

### P0-4 `lift --detail body`

- 动机：G4、G5。
- 契约：新增 `body` 详情级；只输出选中函数体。`__reify_data_*` 改写到 `--save` 同目录的 `.bin` 旁路文件，JSON 里只留 `{name, path, size}`。
- 验收：单函数 JSON ≤ 200 KB；伪 C 中字符串引用渲染为字面量，形如 `"Basic realm=…"`。
- 兼容：`summary` 与 `full` 行为不变。

> 审计修正（2026-12-09）：数据外置只能降体积，不能把 `__reify_data_1 + 643619` 变成字符串。要字符串字面量，必须改引擎 `emit_ssa.go` 的 `integerExpression`，见 6.3 第 1 条。外置默认 `inline`，显式 `--data external`，见 S1-8。

### P1-1 函数恢复（stripped）

- 动机：G3。
- 方案：解析 `.eh_frame_hdr` 二分表与 `.sframe`，生成函数区间；与 dynsym 合并。
- 验收：sunshine 函数数从 11 提升到 ≥ 18,000（FDE 18,964）。
- 注意：FDE 区间可能包含冷热分裂函数；同一区间只保留一个。

> 审计修正（2026-12-09）：引擎已解析 `.eh_frame`。实测 `Discover(WithAll)` 给 sunshine 19,682 个边界（18,964 FDE）/681 ms。不要重写解析器。只需暴露 `Discover` 并新增 `functions` 命令，见 S1-1。`.sframe` 留到 ARM64/RISC-V 需求。

### P1-2 symbols 分页

- 动机：G6。
- 契约：`--symbols-offset`、`--symbols-limit`；默认仍 500。
- 验收：sunshine 3,480 个符号可分 7 页取完；`truncated_symbols` 与分页一致。

> 审计修正（2026-12-09）：`--max-symbols` 已存在，但 `-1` 有缺陷，返回 0 条。先修 `fillSymbols` 的 `limit<0`，再做分页，见 S0-2。

### P1-3 地址段校验

- 动机：G7。
- 方案：`disasm`/`lift --address` 落在非可执行段时，返回 `diagnostics[]` 一条，`error.code=usage_error`，不输出指令。
- 验收：`reify disasm /usr/bin/opencode --address 0x115e080 --size 160` 返回诊断，不返回汇编。

> 审计修正（2026-12-09）：实测 `0x115e080` 返回 `ok:true` 和 33 条全零指令；`0x13b5658` 返回 `backend_failed`。行为不一致。需要统一拒绝，见 S0-4。

### P1-4 批量提升

- 动机：G8。
- 契约：`--address` 可重复；一次解析、多次提升。
- 验收：sunshine 8 个地址一次调用完成，总耗时 ≤ 8 次独立调用的 80%（省去重复加载与边界发现）。

### P2-1 demangle 与 RTTI 索引

- 动机：G10。
- 方案：`symbols[].mangled` 已有字段；补 `demangled`。RTTI 字符串单独成节，按 `_ZTS…` 建索引。
- 验收：`_ZNSt7__cxx1112basic_stringIcSt11char_traitsIcESaIcEE9_M_createERmm` 渲染为可读签名。

### P2-2 多语言标签

- 动机：G9。
- 方案：`language` 改数组或 `languages[]`；识别 Bun、Rust、C++、JS 混合。

> 审计修正（2026-12-09）：不要改 `language` 类型。用加法字段 `languages[]`；`runtime` 单独表示 Bun/Node SEA。见 S0-7。
- 验收：opencode 返回 `["bun", "rust", "c++", "javascript"]`。

### P2-3 内嵌载荷解包

- 动机：G12。
- 方案：独立命令 `reify unpack <path> --section .bun --out DIR`，识别 `\n---- Bun! ----\n` 尾标记与 652 个 `/$bunfs/root/chunk-*.js` 模块，逐模块落盘。
- 验收：opencode 解包出 652 个 `.js` 文件与 1 个 `meta.json`。
- 非目标：不实现 JS 反混淆。

### 3.1 改动位置

| 文件 | 改动 |
|---|---|
| `schema/schema.go` | 新增 `Xref`、`StringLiteral`、`Section` 结构；`Report` 增加 `Xrefs`、`Strings`、`Sections`、`DataFiles` |
| `internal/service/service.go` | 新增 `Xref`、`Strings`、`Sections` 入口；`Lift` 支持 `body` |
| `internal/backend/native/native.go` | 新增适配；RIP 扫描与 FDE 解析 |
| `internal/cli/commands.go` | 新增子命令与参数 |
| `internal/cli/render.go` | 表格渲染 |
| `reify.go` | facade 暴露 |
| `skills/reify/SKILL.md` | 使用说明 |
| `docs/ARCHITECTURE.md` | 能力表补 xref/strings/sections |

> 审计修正（2026-12-09）：FDE 解析已在引擎，`native.go` 不新增解析器。`xref` 是引擎能力，见 S1-5。

### 3.2 测试策略

- 夹具：`testdata/` 放 1 个小 stripped ELF（≤ 1 MB，构建脚本生成），不提交系统二进制。
- 黄金 JSON：`--deterministic` 下逐字节比对。
- 回归：本次两个样本的期望值写入 `testdata/xref_expected.json`，只存地址与函数，不存二进制。
- 负例：非可执行段地址、越界地址、未知段名。

## 4. 风险

1. RIP 扫描是启发式。间接引用、跳表、GOT 间接调用会漏。结果必须带 `confidence`。
2. FDE 区间与真实函数边界可能不一致。冷热分裂函数会产生重复区间。
3. `body` 输出可能仍包含大常量池。需旁路文件。
4. 大文件全量 lift 成本高。P0 只做段级扫描，不做全程序 SSA。

## 5. 非目标

- 不做完整调用图。
- 不做反混淆与加壳还原。
- 不解析 DWARF 变量。
- 不实现 JS 反混淆。

## 6. 补充：审计后新增工作

第 3 节的 P0/P1 保留。本节补充缺口、契约、测试和顺序。编号前缀 `S` 表示 supplement。

### 6.1 新增 P0（入口，1 天内，无引擎改动）

| 编号 | 项 | 动作 | 验收 |
|---|---|---|---|
| S0-1 | `--detail body` | `service.ApplyDetail` 增加 `body`：保留 `Source/Disassembly/LowIR/SSAIR`，去掉 `Symbols/Functions/Structs/Stack`。MCP 的 `lift/disasm` 默认改 `body`；`detect/structs` 仍 `summary`。 | `lift --func sub_0x1ed600 --mode source --detail body --json`：`source` 长度 > 0，JSON < 500 KB |
| S0-2 | `--max-symbols -1` | `fillSymbols`：`limit < 0` 时不截断。补单测。 | 返回 3,480 条，`truncated_symbols` 不出现 |
| S0-3 | 函数截断标记 | `functionSymbols` 截断时 `MarkTruncated("functions")`；`stats.truncated_functions`。 | opencode 685 条，`truncated=['functions','symbols']` |
| S0-4 | 可执行段校验 | `disasm/lift --address` 先查 `Hints.ExecSections`；不在可执行段返回 `usage_error`，消息带段名、vaddr、flags。 | `0x13b5658` 与 `0x115e080` 都返回 `usage_error`，不输出指令 |
| S0-5 | 子命令帮助 | `newFlags` 注册 `-h/--help`；打印该命令的 flags 与示例。 | `reify lift --help` 返回 0 |
| S0-6 | `detect` 段表 | `Report` 增加 `sections[]`；字段 `name,vaddr,offset,file_size,memory_size,flags,executable,writable,file_backed`。`executable` 用 `Hints.ExecSections`。 | sunshine 38 段；opencode 37 段；`.bun` 非可执行 |
| S0-7 | 语言/运行时 | 增加 `language_confidence`、`language_evidence[]`、`runtime`。`language` 保持字符串，新增 `languages[]` 作为加法字段。 | opencode：`language=rust`、`confidence=likely`、`runtime=bun`、`languages=[rust,cpp,javascript]` |
| S0-8 | 暴露上游开关 | `--section`、`--callers`、`--callees`、`--class-scope`、`--class-scope-limit`、`--fast`、`--workers`。 | `lift --func <mangled> --callees --mode source` 一次返回调用树 |

S0-7 的 `languages[]` 是加法字段。不要改 `language` 类型，避免破坏 schema v1。

新增字段全部 `omitempty`，`schema_version` 保持 1。新子命令不改变旧命令的形状。

### 6.2 新增 P1（函数表、字符串、容错、批量）

#### S1-1 `reify functions`（替代 P1-1 的“自己解析 FDE”）

```bash
reify functions <path> [--filter TEXT] [--limit N] [--offset N] [--json]
```

- JSON：`functions[] {address,size,name,source,trusted,mode}`。
- `name` 为空时输出 `sub_0x<addr>`，与 `--func` 的匹配规则一致。
- `source` 取 `core.BoundarySource`：`symbol/eh_frame/function_start/init_array/plt/entry/call_target/scan`。
- `trusted`：`symbol/eh_frame/function_start` 为 true。
- `stats.boundaries`：按来源计数，保留 `duplicates`。
- 实现：`asm2lowir.Discover(artifact, asm2lowir.WithAll())`；不解析指令。
- 验收：sunshine 19,682 条 / ≤ 2 s；opencode 9,761 条 / ≤ 2 s；`--filter main` 能定位 `0x1a4af70`。
- 输出预算：19,682 条 JSON 约 1.5–2 MB，允许；`--limit` 默认 200，`--limit 0` 表示全部。验收 19,682 条时用 `--limit 0`。

#### S1-2 边界置信度与 `--func` 截断

- 引擎：`FunctionBoundary` 增加 `Confidence`（`trusted|hint`）。
- `--func` 命中 `hint` 时，终点取下一个 `trusted` 边界或段尾；写 `diagnostic: boundary-extended`，字段 `original_size`、`extended_size`。
- 新增 `--strict-boundary` 保留旧行为。
- 验收：`disasm /usr/bin/opencode --func sub_0x1a4af70` ≥ 273 条指令；终点不超过下一个 `trusted` 边界。
- 反例：C++ lambda 可能被当作 `hint` 延伸进外层函数。必须输出诊断，允许 `--strict-boundary` 关闭。

#### S1-3 全量解码容错

- `asm2lowir.Parse` 对单函数 panic/解码错误写诊断并继续；`Result.Incomplete=true`。
- `Report` 增加 `incomplete[] {function,address,error}`。
- 验收：`disasm /usr/bin/sunshine --json` 不再整体 `backend_failed`；坏函数列在 `incomplete`。

#### S1-4 批量提升

- `lift/disasm` 的 `--address` 可重复：`--address 0x1ed600,0x1e8f00,...`；或 `--addresses-file FILE`。
- 一次 `Inspect`/`Discover`，多次 `ParseBatch`。
- 与 S0-8 的 `--callees` 互补：单函数带调用树用 `--callees`；无符号地址列表用多地址。
- 验收：sunshine 8 个地址一次调用完成，总耗时 ≤ 8 次独立调用的 80%（省去重复加载与边界发现）。

#### S1-5 `xref` 的引擎归属与索引

- 引擎新增 `core/xref`：`Scan(artifact, region)` → `[]Ref{From,To,Kind,FuncAddress,FuncName,BoundarySource,Confidence}`。
- `Kind`：`rip_relative_read`、`rip_relative_write`、`absolute`、`call`、`jump`。
- 本仓库只做 `reify xref` 入口，不写扫描器。若必须在入口实现，先改 `docs/PLAN.md` 的范围声明。
- 新增 `--index FILE`：缓存 `sha256 + section + engine version`；失效自动重建。
- 验收：`--to 0x13b5658` 返回 `from=0x1ed8ac`、`function=0x1ed600`；`--to` 可重复。
- 性能：sunshine `.text` 19 MB 轻量解码扫描 ≤ 15 s；命中缓存 ≤ 200 ms。不要用全 SSA 扫描做 P0。
- 限制：间接引用、GOT/PLT、跳表会漏；结果带 `confidence: heuristic`。

#### S1-6 `strings` 增强

原 P0-2 只做枚举。补：

```bash
reify strings <path> --at 0x13b5658
reify strings <path> --grep "Basic realm"
reify strings <path> --section .rodata --min-len 8 --limit 100
```

- `--at` 用 `core.Strings.Decode`：C 是 NUL 结尾；Go/Rust 是 pointer+length 描述符。
- `--grep` 支持子串和 `--regex`；结果带 `address/section/encoding/value`。
- 验收：`--at 0x13b5658` 返回 `Basic realm="Sunshine Gamestream Host", charset="UTF-8"`。
- 验收：`--grep "X-CSRF-Token"` 返回 `0x13ef05b`。

#### S1-7 `sections` 独立命令

- `reify sections <path> --json` 与 `detect.sections` 同字段；`--exec` 只列可执行段；`--name .bun`。
- 验收：opencode `.bun` 返回 `vaddr=0x6a22000, offset=0x6819000, size=0x9cae4af, executable=false`。

#### S1-8 `--data external`

- `--data inline|external`，默认 `inline` 保持兼容。
- `external` 时 blob 写到 `<save>.data/<name>.bin`；JSON 的 `source` 只留 `extern const uint8_t __reify_data_1[]; /* base 0x... size 0x... */`。
- 字段：`data_files[] {name,path,base,size}`。
- 验收：`sun-basic` 报告 < 500 KB；旁路文件 2,125,304 字节；`base + offset` 能换回 vaddr。

#### S1-9 MCP 同步

- 新增 `reify_functions`、`reify_strings`、`reify_sections`、`reify_xref`。
- `detail` 按命令默认：`detect/structs = summary`，`lift/disasm = body`。
- 每个结果带 `size_bytes`；大结果带 `saved_path`，不把 6 MB JSON 塞进 `structuredContent`。
- 验收：5 个旧工具 + 4 个新工具都能 `tools/list`，`tools/call` 返回同字段。

### 6.3 引擎补充（yaklang `common/yak/reify`）

按收益排序：

1. **SSA 字符串字面量**：`core/ssa2source/csource/emit_ssa.go` 的 `integerExpression` 在 `data.ensure` 前调用 `artifact.StringAt(value, 256)`。命中输出 `strconv.Quote`；重复引用用 `static const char __reify_str_N[]`。
   验收：`sun-basic.c` 出现 `"Basic realm=\"Sunshine Gamestream Host\""`；`__reify_data_1 + 643619` 消失。
2. **data blob 注释**：`dataDefinition`/`definition` 写 `/* base 0x... size 0x... section .rodata */`；跨 1 MiB 截断时写 `truncated` 诊断。
   验收：blob 偏移可换回 vaddr；截断有诊断。
3. **边界置信度**：见 S1-2。
4. **整文件容错**：见 S1-3。
5. **`RegionAt` 可执行检查**：新增 `ErrNotExecutable`，带 section 名。`lift/disasm` 映射到 `usage_error`。
6. **诊断分级**：`branch-target-outside-region` 先查目标是不是已知边界；是则 `info`，否则 `warning`。19 条噪声降到 0–3 条。
7. **`os` 推断**：`.note.ABI-tag`、`.interp`、`DT_NEEDED`。opencode 从 `unknown` 变 `linux`。
8. **DWARF 标记**：`Artifact.DWARF` 有值时 `detect.dwarf={present:true,subprograms:N}`；无值 `present:false`。不做变量解析。
9. **伪 C 地址**：每个基本块首行 `/* 0x1ede96 */` 或语句前缀。用于伪 C 与 objdump 对齐。

### 6.4 Skill 补充

1. 修 `--detail summary` 的错误建议。现文档把它写成“token-friendly”，对 `lift` 会得到空 `source`。
2. 补命令：`--func sub_0x<addr>`、`--save`、`--detail body`、`--section`、`--callers/--callees/--class-scope`、`--max-symbols -1`。
3. 加侦察顺序：`detect` → `functions` → `strings --grep` → `xref --to` → `lift --func/--address`。
4. 加输出预算：单次进入上下文 ≤ 200 KB；超过 `--save`。可以优先用 reify，也允许按需使用其它工具交叉验证。
5. 加回退矩阵：只允许 `objdump --start-address/--stop-address` 的限定扫描。
6. 加伪 C 阅读规则：`sub_0xADDR`、`functions[].source`、`__reify_data_N`、`recovered_*`、`slot_*`。
7. 加容器识别：Bun `.bun`、Node SEA、Go buildinfo。Bun 不做 native 深挖。
8. 附脚本：`scripts/bun_extract.py`、`scripts/elf_fde.py`（旧版本兜底）。脚本只在 `functions` 不可用时使用。

### 6.5 测试与验收补充

单测：

- `native`：`limit<0`、`truncated_functions`、exec 校验、boundary extension、data external。
- `service`：`detail=body` 保留 payload；`summary` 保持旧行为。
- `cli`：`--help` 退出 0；非可执行地址退出 2；`--max-symbols -1` 返回全量。
- `mcp`：新工具 schema；`detail` 默认值。

夹具：

- `testdata/xref/` 放 1 个小 stripped ELF（构建脚本生成，≤ 1 MB）。
- 黄金 JSON 用 `--deterministic`。
- 大样本只记录期望值（函数数、地址），不提交二进制。

复跑验收（写进 `VERIFICATION.md`）：

| 项 | 目标 |
|---|---|
| `functions` sunshine | 19,682 |
| `functions` opencode | 9,761 |
| `disasm --func sub_0x1a4af70` | ≥ 273 条 |
| `--max-symbols -1` | 3,480 条 |
| `--detail body` JSON | < 500 KB |
| `xref 0x13b5658` | `from=0x1ed8ac`，`function=0x1ed600` |
| `strings --at 0x13b5658` | `Basic realm=...` |
| `disasm` 无 selector | 不整体失败 |
| `disasm 0x115e080` | `usage_error` |

### 6.6 依赖顺序与里程碑

1. 第 1 周：S0-1…S0-8（入口），S1-1（functions），S1-7（sections）。无引擎改动。
2. 第 2 周：S1-2/S1-3/S1-5（引擎边界与 xref），S1-4（批量），S1-8（data external）。
3. 第 3 周：S1-6（strings 增强）、S1-9（MCP）、skill 重写、脚本。
4. 第 4 周：Bun/Node SEA 识别与 `unpack`；伪 C 地址、DWARF 标记、RTTI 索引。

依赖关系：

- `xref` 依赖 `functions`（归属函数）和 `sections`（扫描范围）。
- `--data external` 依赖 `--detail body`（只输出函数体）。
- MCP 依赖 CLI 字段稳定。
- skill 依赖 CLI 与 MCP 定稿。

### 6.7 新增风险

| 风险 | 影响 | 缓解 |
|---|---|---|
| 19k 函数 JSON 进上下文 | 1.5–2 MB | `--limit` 默认 200；`--json` 时提示 `--filter` |
| 边界延伸误合并 lambda | 指令数偏大 | `--strict-boundary`；诊断带 `original_size` |
| RIP 扫描漏间接引用 | xref 不完整 | `confidence`；同时输出 call xref |
| `--data external` 破坏单文件可移植 | 下游只读 JSON 会缺数据 | 默认 `inline`；`external` 显式开启 |
| `sections[]` 增大 detect | 每次多 4 KB | 可接受；`--detail summary` 保留 |
| `languages[]` 与 `language` 漂移 | 消费者困惑 | 文档写清：`language` 是主语言，`languages[]` 是全部标签 |

### 6.8 非目标（补充）

- 不做完整调用图；只做 `--callers/--callees` 的一层/有限层展开。
- 不做 JS 反混淆、字节码反编译。
- 不做 DWARF 变量恢复。
- 不做 `.sframe`（AMD64 先用 `.eh_frame`；`.sframe` 留到 ARM64/RISC-V 需求出现）。

### 6.9 改动位置（补充）

| 文件 | 改动 |
|---|---|
| `schema/schema.go` | `Sections []Section`、`Function.Trusted`、`Boundaries *BoundaryStats`、`DataFiles []DataFile`、`LanguageConfidence/Evidence/Runtime`、`Incomplete []Incomplete` |
| `internal/service/service.go` | `ApplyDetail` 加 `body`；新增 `Functions`/`Strings`/`Sections`/`Xref` 入口 |
| `internal/backend/native/native.go` | `fillSymbols` 修 `limit<0`；`functionSymbols` 标记截断；新增 `Discover` 适配、`Strings`、`Sections`、`Xref` |
| `internal/cli/cli.go` | 新 flags：`--section`、`--callers`、`--callees`、`--class-scope`、`--fast`、`--workers`、`--data`、`--at`、`--grep`、`--filter`、`--limit`、`--offset`、`--strict-boundary` |
| `internal/cli/commands.go` | 新子命令 `functions`/`strings`/`sections`/`xref`/`unpack` |
| `internal/cli/render.go` | 新命令的表格 |
| `internal/mcp/server.go` | 新工具与 detail 默认 |
| `reify.go` | facade 新入口 |
| yaklang `core/ssa2source/csource/emit_ssa.go` | `integerExpression` 接 `StringAt` |
| yaklang `core/ssa2source/csource/data.go` | base 注释、截断诊断 |
| yaklang `core/asm2lowir/asm2lowir.go` | `Discover` 置信度、`Parse` 容错 |
| yaklang `core/artifact.go` | `RegionAt` 可执行检查 |
| yaklang `core/xref/`（新） | 扫描器与索引 |

## 7. 附录：本次证据

| 事实 | 地址/字符串 |
|---|---|
| sunshine Basic 解析 | `0x1edf80` |
| sunshine 认证校验 | `0x1f2240` |
| sunshine 401 构造 | `0x1ed600` |
| sunshine CSRF 中间件 | `0x1f2e60` |
| sunshine 路由表 | `0x206520` |
| sunshine `main` | `0xd0b00` |
| sunshine FDE 数 | 18,964 |
| opencode `_start` | `0x1a40d00` |
| opencode `main` | `0x1a4af70` |
| opencode `.bun` 段 | `0x6819000`，长度 `0x9cae4af` |
| opencode 模块数 | 652 |
| opencode OAuth client_id | `Ov23li8tweQw6odWQebz` |

实测边界统计（2026-12-09 复跑，`asm2lowir.Discover(WithAll)`）：

```text
sunshine: 19,682 boundaries / 681 ms
  symbol=11 eh_frame=18,964 init_array=17 plt=190 entry=1 call=383 scan=143 duplicates=27
  trusted 区间覆盖约 15.7 MB / 20.1 MB 可执行段（78.0%，未去重）

opencode: 9,761 boundaries / 405 ms
  symbol=685 eh_frame=0 init_array=12 plt=382 entry=1 call=4,623 scan=4,064 duplicates=6
  trusted 区间覆盖约 181 KB / 81.8 MB 可执行段（0.2%，未去重）
  main boundary: 0x1a4af70 size=0x20 source=scan
```

产物：

- 报告：`/mnt/data/scan-outputs/reify-login-20261209/REPORT.md`
- 反汇编：`sunshine.disasm.txt`（4,348,685 行）
- 伪 C：`sun-*.c`、`sun-main.c`、`opencode-main.c`
- 审计报告：`/mnt/data/scan-outputs/reify-session-audit-20261209/REPORT.md`
- 边界探针：`probe_boundaries.go`（同目录）
- JS 提取：`opencode.bun-text.txt`（22.3 MB）

## 8. 增补：按地址提取数据（2026-12-09 18:35 需求）

### 8.1 需求

逆向时常需要从文件里按地址取一个值：字符串、整数、浮点、指针。该能力必须
落在引擎，reify 仓库只转发 API 与维护 MCP schema。

- 输入：虚拟地址或文件偏移。
- 解码类型：固定枚举，不接受自由字符串。
- 结果：值、来源段、编码、截断标记、稳定错误码。

### 8.2 实现位置

| 层 | 文件 | 内容 |
| --- | --- | --- |
| 引擎 | `common/yak/reify/extract.go` | `ExtractKind`、`ExtractedData`、`Extract`、`ExtractFromArtifact`、错误码、名字表 |
| yaklib | `common/yak/yaklib/reify_extract.go` | `reify.ExtractKind*` 常量、`ExtractKindByName`、`reify.Extract` |
| 注册 | `common/yak/script_engine.go` | `yaklang.Import("reify", yaklib.ReifyExports)` |
| reify schema | `schema/schema.go` | `ExtractedData`、`ExtractError`、`Report.Extract` |
| reify 转发 | `internal/backend/native/native.go` | 打开 artifact 后调用 `reify.ExtractFromArtifact` |
| reify 入口 | `internal/service/service.go`、`internal/cli/commands.go`、`internal/mcp/server.go` | `reify extract`、`reify_extract` |
| 测试 | `common/yak/reify/extract_test.go` | 合成 artifact 覆盖每种 kind、三种地址错误、截断 |

### 8.3 类型枚举

数值是公开契约，CLI、MCP 和 yaklib 共用同一张表。

| 名称 | 数值 | 需要 size | 说明 |
| --- | --- | --- | --- |
| `string_c` | 1 | 否 | NUL 结尾，`max_bytes` 默认 256 |
| `string_fixed` | 2 | 是 | 定长字符串 |
| `bytes` | 3 | 是 | 原始字节 |
| `u8` | 4 | 否 | 无符号 8 位 |
| `u16` | 5 | 否 | 无符号 16 位 |
| `u32` | 6 | 否 | 无符号 32 位 |
| `u64` | 7 | 否 | 无符号 64 位 |
| `i8` | 8 | 否 | 有符号 8 位 |
| `i16` | 9 | 否 | 有符号 16 位 |
| `i32` | 10 | 否 | 有符号 32 位 |
| `i64` | 11 | 否 | 有符号 64 位 |
| `f32` | 12 | 否 | IEEE 754 单精度 |
| `f64` | 13 | 否 | IEEE 754 双精度 |
| `ptr` | 14 | 否 | 按目标位宽读指针值，不解引用 |
| `cstr_ptr` | 15 | 否 | 先读 `char *`，再解引用读 C 字符串 |

数值类型默认用目标文件字节序，`--endian little|big` 可覆盖。

### 8.4 结果与错误

`ExtractedData` 字段：`address`、`file_offset`、`kind`、`size`、`truncated`、
`section`、`source`、`encoding`、`raw_bytes`、`string_value`、`uint_value`、
`int_value`、`float_value`、`pointer_value`、`resolved_address`、`error`。

错误码：

| code | 含义 | 进程退出码 |
| --- | --- | --- |
| `E_ADDR_UNMAPPED` | 地址不在任何段 | 2 |
| `E_ADDR_OUT_OF_RANGE` | 地址在段内但没有文件字节，或文件偏移无段 | 2 |
| `E_TRUNCATED` | 可读字节少于请求；返回已读部分 | 0（警告） |
| `E_SIZE_REQUIRED` | `string_fixed`/`bytes` 缺少 `--size` | 2 |
| `E_UNKNOWN_KIND` | 未知 kind | 2 |
| `E_READ_FAILED` | 读取失败 | 5 |

`E_TRUNCATED` 不把报告标为失败：值可用，`truncated=true`，同时写一条
`warning` 诊断。地址类错误保留 `extract` 结果，便于调用方读到地址、段名和
原始错误。

### 8.5 命令与 MCP

```bash
reify extract <file> --addr 0x13b5658 --kind string_c
reify extract <file> --addr 0x1620440 --kind cstr_ptr
reify extract <file> --addr 0x1020 --kind u32 --endian big
reify extract <file> --addr 0x14ca6e0 --kind bytes --size 256
reify extract <file> --addr 0x1020 --kind u32 --file-offset
```

MCP 工具 `reify_extract` 参数：`path`、`address`、`kind`、`size`、
`max_bytes`、`endian`、`file_offset`、`timeout_seconds`、`detail`。

### 8.6 验收

产物目录 `/mnt/data/scan-outputs/reify-login-20261209/`。

| 用例 | 结果 |
| --- | --- |
| `extract /usr/bin/sunshine --addr 0x13b5658 --kind string_c` | `Basic realm="Sunshine Gamestream Host", charset="UTF-8"` |
| `extract /usr/bin/sunshine --addr 0x13b5658 --kind u32` | 0x69736142（小端） |
| `extract /usr/bin/sunshine --addr 0x13b5658 --kind f64` | 4.701016506801724e+180 |
| `extract /usr/bin/sunshine --addr 0x1620440 --kind cstr_ptr` | `0x13a9390` → `/usr/src/debug/sunshine/...` |
| `extract /usr/bin/sunshine --addr 0xdeadbeef00 --kind u8` | `E_ADDR_UNMAPPED`，退出 2 |
| `extract /usr/bin/sunshine --addr 0x1691e40 --kind u8` | `E_ADDR_OUT_OF_RANGE`，退出 2 |
| `extract /usr/bin/sunshine --addr 0x14ca6e0 --kind bytes --size 0x100` | `E_TRUNCATED`，`truncated=true` |

### 8.7 与建议规格的差异

- 默认 `kind` 取 `string_c`，因为最常见用途是读字符串。
- `max_bytes` 默认 256，避免一次读取大段 `.rodata`。
- `E_TRUNCATED` 作为非致命结果：返回部分数据并置 `truncated`，不丢弃值。
- `source` 取段类别（`text`/`rodata`/`data`/`section`），不是调用方传入的
  语义标签。
- `cstr_ptr` 额外输出 `pointer_value` 与 `resolved_address`，便于复核指针链。

## 9. 本轮实现状态（2026-12-09）

| 项 | 状态 | 实测 |
| --- | --- | --- |
| rebase 链 | 已完成 | yaklang `feat/reify/lazy-binary-project-store` 基于 `fix/reify/pass_demangle`（`78fae3bc5b`），`cli.go` 冲突两侧保留 |
| `core/xref` | 已完成 | sunshine `0x13b5658` → `from=2021548`、`function=sub_0x1ed600`、`ref_type=rip_relative`；opencode `0x32d268` → `from=78297646`、`function=sub_0x3e6e740` |
| 段表 | 已完成 | sunshine 38 段；opencode 37 段；`.bun` `executable=false` |
| 函数表 | 已完成 | sunshine 19,682 条 / 1.25 s；opencode 9,761 条 / 0.87 s |
| `--max-symbols -1` | 已完成 | sunshine 3,480 条，无 `truncated_symbols` |
| symbols 分页 | 已完成 | `--symbols-offset 3478 --max-symbols 5` 返回 2 条 |
| 地址段校验 | 已完成 | `0x13b5658`、`0x115e080` 都返回 `usage_error`，不输出指令 |
| demangle | 已完成 | `symbols[].demangled`；sunshine 1,635 条 |
| functions 截断标记 | 已完成 | opencode `truncated=['symbols','functions']`，`truncated_functions=185` |
| `--func` 边界 | 已完成 | opencode `sub_0x1a4af70` 默认 1,080 条，`--strict-boundary` 8 条，`--address --size 0x400` 273 条 |
| source 单函数 | 已完成 | `--detail body`；`--data external --save` 后 JSON 511,147 字节 |
| 无 selector 全量 disasm | 已完成 | sunshine 3,636,327 条指令，`incomplete=3`，不再整体失败 |
| `extract` | 已完成 | 见第 8 节 |

### 9.1 与计划的差异

- `--func` 命中 hint 边界时，默认只延伸到「下一个 trusted 边界 / 段尾」，
  但增加 4 KiB 上限并写 `boundary-extension-capped`。opencode 没有
  `.eh_frame`，到下一 trusted 边界有 16 MB；不加上限会把一个函数渲染成
  21,856 条指令。`--strict-boundary` 保留旧行为，显式区间用
  `--address --size`。
- `functions --limit`：默认 200，`0` 或 `-1` 表示全部。计划写的默认 200
  已采用；`0` 表示全部沿用计划语义。
- `xref` 是解码扫描，不是 SSA 扫描。opencode 82 MB 可执行段约 23 s；计划
  的 15 s 上限只适用于 20 MB 级样本。
- `--data external` 需要 `--save`，因为数据文件写在 `<save>.data/`；没有
  `--save` 时返回 `usage_error`。

## 10. 增补：常量搜索与常量引用（2026-12-09 19:50 需求）

### 10.1 范围

- 搜索：在文件字节中按值找字符串、字节串和数值。
- 引用：拿到地址后查引用，直接复用 `core/xref`，不另写扫描器。
- 类型直接复用第 8 节的 `ExtractKind`，数值为 1–15，不新增第二套类型。

### 10.2 常量搜索

`reify constants <file> --value VALUE [--kind KIND] [--min-len N]
[--max-len N] [--section NAME ...] [--encoding utf8|ascii|utf16le|utf16be]
[--case-sensitive=false] [--substring] [--limit N] [--offset N]
[--max-raw-bytes N] [--max-preview N]`

语义：

- 默认按完整值匹配，`--substring` 才做子串匹配。
- `string_c` 完整匹配要求值后紧跟 NUL；子串匹配从命中位置到 NUL。
- `--case-sensitive` 默认 true；只对 utf8/ascii 生效。
- 数值按目标字节序编码；`--endian little|big` 可覆盖。
- `bytes` 的 `--value` 先按十六进制解析（`0xdeadbeef`、`de ad be ef`），
  解析失败按原始文本处理。
- `--section` 可重复；未知段返回 `E_SECTION_NOT_FOUND`。
- `--limit` 默认 200；`-1` 返回全部；`total` 始终是过滤后的总数。
- `same_value_group` 是 `kind:sha1(value)[:8]`；`same_value_count` 是该组
  命中数。初版一次只搜一个值，所以所有命中同组。

返回字段：`address`、`file_offset`、`section`、`kind`、`size`、`preview`、
`raw_hex`、`raw_bytes`、`raw_truncated`、`same_value_group`、
`same_value_count`。原始字节默认最多 64 字节。

错误码沿用 extract，并新增：

| code | 含义 | 退出码 |
| --- | --- | --- |
| `E_VALUE_REQUIRED` | 缺少 `--value` | 2 |
| `E_VALUE_INVALID` | 数值或浮点解析失败 | 2 |
| `E_SECTION_NOT_FOUND` | `--section` 名字不存在 | 2 |
| `E_ENCODING_UNKNOWN` | 未知编码 | 2 |
| `E_LIMIT_INVALID` | 非法 limit | 2 |

### 10.3 常量引用

`reify xref <file> --address 0xADDR [--max-refs N]`

实现方式是参数转换：调用与 `reify xref` 相同的 `core/xref.Scan`，只把
`IncludeRelocations`、`IncludeDataPointers`、`IncludeGOT` 打开，并校验目标
地址。输出结构与 xref 完全一致：

- `from_address`（兼容字段 `from`）、`to`
- `function_address`、`function_name`（有符号时 demangle）
- `instruction`、`bytes`、`size`
- `ref_type`：`absolute`、`rip_relative`、`reloc`、`got_plt`、`data_pointer`
- `section`、`confidence`

来源：

- x86-64 RIP-relative LEA/MOV：解码器直接给出目标。
- 绝对立即数：只保留能映射到段的地址。
- `.rela.dyn`/`.rela.plt`：读镜像重定位表，`reloc.Value` 等于目标。
- GOT/PLT：`BoundaryHints.GOTRelocs` 槽位值等于目标。
- 数据指针：可写、有文件字节的段，按指针宽度扫描。
- 同一 `from` 去重，优先保留 reloc/GOT 来源。

ARM64：本轮未实现 ADRP+ADD/LDR 扫描。ARM64 只会有通用立即数匹配，
不能把结果当作完整引用集合。

### 10.4 验收

| 用例 | 结果 |
| --- | --- |
| sunshine 搜 `Basic realm="Sunshine Gamestream Host", charset="UTF-8"` | 1 条，`0x13b5658`，`.rodata`，size 55 |
| sunshine 搜 u32 `0x69736142` | 4 条：`0x1380e30`、`0x13b5658`、`0x13eefbc`、`0x1ee036` |
| sunshine xref `0x13b5658` | 1 条：`0x1ed8ac`，`rip_relative`，函数 `sub_0x1ed600` |
| opencode 搜 `opencode-ai`（substring） | 5 条，约 0.98 s；首条 `0x11f12ac`，`.rodata` |
| opencode xref `0x32d268` | 1 条：`0x4aaba2e`，`absolute`，`mov edi, 0x32d268`，约 41 s |
| 未知 kind | 退出 2，`E_UNKNOWN_KIND` |
| `xref 0xdeadbeef00` | 退出 2，`E_ADDR_UNMAPPED` |
| `xref 0x1691e40`（.bss） | 退出 2，`E_ADDR_OUT_OF_RANGE` |

## 11. 单函数解析语义与引用进度（2026-12-09 19:58 需求）

### 11.1 单函数语义

`--func REF` 只解码 REF 指向的一个函数。函数边界发现可以读符号表和
`.eh_frame`，但不会解析第二个函数体。

本轮修正：

- `--callees` 不再调用 `expandCallees` 解析被调用方。改为从已解析 IR 的
  call 操作数收集名字和地址，写入 `related_functions`。
- `--callers` 不再调用 `expandCallers` 解析调用方。只扫描 E8 相对调用和
  虚调用槽，输出名字、地址；不解析函数体。
- `--class-scope` 不再调用 `expandClassScope` 解析类方法。只用 RTTI 基类
  和符号表列出方法，写入 `related_functions`；RTTI 缺失时只列本类符号。
- `--detail`、`--data`、`--strict-boundary`、`--no-structs` 只影响输出或
  边界大小，不改变解析集合。

`related_functions[]` 字段：`address`、`name`、`relation`
（`caller`/`callee`/`class_method`）。这些函数体没有解析。

验收：

| 命令 | `stats.lowir_functions` | `related_functions` |
| --- | --- | --- |
| `lift sunshine --func main --mode lowir` | 1 | 0 |
| 加 `--callees --callers` | 1 | 48 |
| 加 `--class-scope` | 1 | 0（main 不是类方法） |
| 加 `--strict-boundary` | 1 | 0 |

`--func main` 单函数约 49 ms；加 `--callees --callers` 约 123 ms；加
`--class-scope` 约 393 ms。全量 `functions` 是 19,682 个边界。

### 11.2 引用类分析进度

`core/xref.Scan` 增加 `Progress` 回调，节流规则：

- 距上次输出至少 2 秒，或完成度增加至少 5%。
- 阶段名：`boundaries`、`exec`、`relocations`、`got_plt`、
  `data_pointers`、`done`。
- 每条包含阶段、已处理/总数、引用数、已用时间。

CLI `xref`、`xref` 默认把进度写到 stderr（`--progress=false` 关闭）。
结束时引擎给出 `stats.boundaries`（函数边界总数）、`stats.xrefs_total`、
`stats.elapsed_ms`；CLI 文本输出最后一行是 `Xrefs: N`。

sunshine xref 实测片段：

```text
[xref] boundaries 1/1 (100.0%) functions=19682 refs=0 elapsed=1.5s
[xref] exec 4067523/20123507 (20.2%) functions=19682 refs=0 elapsed=3.5s
[xref] exec 10490051/20123507 (52.1%) functions=19682 refs=0 elapsed=6.1s
[xref] relocations 2068/2068 (100.0%) functions=19682 refs=1 elapsed=9.6s
[xref] done 1/1 (100.0%) functions=19682 refs=1 elapsed=9.6s
```

opencode xref 约 41 秒，`data_pointers` 阶段扫描 20,550,999 个指针槽。

## 12. 增补：替掉 bash/objdump/python 的工具面（2026-12-09 20:05 需求）

### 12.1 工具清单

历史逆向记录里出现过的外部命令：

| 工具/命令 | 当时的用途 |
| --- | --- |
| `file` | 判断 ELF/PE/Mach-O 和架构 |
| `readelf -h/-S/-l` | 文件头、段表、program header |
| `readelf -d` | 动态依赖、RPATH、SONAME |
| `readelf -s` / `nm` / `nm -D` | 符号表、动态符号 |
| `readelf -r` / `objdump -r` | 重定位表 |
| `objdump -d` | 反汇编 |
| `objdump -s -j SECTION` | 按段取十六进制和 ASCII |
| `strings -t x` | 字符串池和文件偏移 |
| `ldd` | 运行时依赖 |
| `addr2line` | 地址到源码行 |
| `gdb` | 运行时断点、内存和调用栈 |
| `python3` | 解析 JSON、过滤、统计 |
| `jq` | JSON 投影和筛选 |
| `awk`/`sed` | 文本列处理 |
| `xxd` | 十六进制查看 |

### 12.2 覆盖表

| 能力 | reify 现状 | 缺口 |
| --- | --- | --- |
| 格式/架构 | `detect` | 无 |
| 段表 | `sections` | 无 |
| 符号表 | `detect --max-symbols -1`、`symbols[].demangled` | 无 |
| 动态依赖 | `dynamic.dynamic.libraries` | 目前只填 ELF `DT_NEEDED` |
| 动态符号 | `dynamic.dynamic.symbols` | 只保证 ELF 完整；PE/Mach-O 未补齐 |
| 重定位 | `relocs`（地址/类型/符号/值/段） | `.relr.dyn` 未展开；PE/Mach-O 只有基址重定位时未填类型 |
| 反汇编 | `disasm` | 无 |
| 段原始内容 | `dump --section` 或 `--addr/--size` | 无 |
| 字符串池 | `strings`（地址/偏移/长度/编码） | 只做 ASCII/UTF-8/UTF-16；无正则 |
| 地址到源码 | `addr2line` | 只读输入自带 DWARF；不读 `.gnu_debuglink` 外部文件 |
| 运行时调试 | 无 | 不做 gdb；不在范围内 |
| JSON 处理 | `--fields`、`--filter`、`--sort`、`--jq` | 无 |
| 表格/文本 | `--format table|text` | 无 |

### 12.3 新命令

```bash
reify relocs <file>
reify dynamic <file>
reify strings <file> --min-len 8 --section .rodata --encoding utf8
reify dump <file> --section .rodata
reify dump <file> --addr 0x13b5658 --size 32
reify addr2line <file> --addr 0x13b5658
```

`relocs` 来源是 `core.Image.Relocations`。ELF 现在记录重定位类型
（`R_X86_64_*`/`R_AARCH64_*`），并合并 `.rela.dyn` 与 `.rela.plt`。
`.relr.dyn` 是压缩的相对重定位，初版不展开。

`dynamic` 来源是 `Image.DynamicLibraries` 与动态符号。ELF 读
`DT_NEEDED`；`dynamic.symbols` 去重后列出 `imported`/`dynamic` 符号。

`strings` 按段扫描可打印 ASCII（0x20–0x7e 和 tab），或按
`utf16le`/`utf16be` 解码。结果按地址排序，支持 `--limit/--offset`。

`dump` 默认 16 字节一行；`--section` 取整段，`--addr/--size` 取范围；
`--max-bytes` 默认 1 MiB。

`addr2line` 用 `debug/dwarf` 的 `LineReader.SeekPC`。没有 DWARF 时返回
`found=false`、`reason=E_NO_DEBUG_INFO`，不编造文件名和行号。

### 12.4 统一输出控制

所有子命令自动带：

- `--fields a,b,c`：只保留列表记录的这些字段。
- `--filter key=value|key!=value|key>=value|key<=value|key contains value`，
  可重复；没有运算符时按任意字符串字段包含匹配。
- `--sort field[:asc|desc]`。
- `--limit N` / `--offset N`：作用于主列表。
- `--jq EXPR`：在 filter、fields、sort、分页之后执行。
- `--format json|table|text`：默认 `json`（紧凑）；`--json` 仍输出缩进
  信封。
- `--loader elf|pe|...`：原 `--format` 的加载器选择改名为 `--loader`，
  避免与输出格式冲突。

处理顺序固定为：

```text
report -> filter -> fields -> sort -> offset/limit -> jq -> format
```

`--jq` 包装在 yaklang `common/utils/jq`，底层是已有的
`github.com/itchyny/gojq v0.12.8`。`Apply` 支持多结果；`ApplyJSON` 输入输出
都是 JSON 字节。语法错误带字节偏移。

示例：

```bash
reify sections <file> --jq '.[] | .name'
reify sections <file> --jq '.sections[] | .name'
reify constants <file> --value 'Basic realm' --kind string_c --substring \
  --jq 'map(select(.size > 10)) | length'
reify sections <file> --fields name,vaddr,file_size --format table
```

非法表达式：

```text
reify: usage_error: jq: unexpected EOF at offset 2 (token "")
examples: --jq '.sections[] | .name' | --jq 'map(select(.size > 4096))' | --jq '[.[] | {addr, kind}]'
```

### 12.5 验收

| 用例 | reify | 对照工具 |
| --- | --- | --- |
| sunshine `.text` | `vaddr=0x20100`、`file_size=20119203` | `readelf -S`：`0000000000020100`、`0x132fea3` |
| sunshine 重定位 | 2,068 条 | `readelf -r`：`.rela.dyn` 1,878 + `.rela.plt` 190 |
| opencode 重定位 | 441 条 | `readelf -r`：59 + 382 |
| sunshine 动态依赖 | 30 个 | `readelf -d | grep NEEDED`：30 |
| opencode 动态依赖 | 5 个 | `readelf -d | grep NEEDED`：5 |
| sunshine 字符串 `Basic realm` | `file_offset=0x13b5658` | `strings -t x`：`13b5658` |
| sunshine dump `0x13b5658` | `42617369 63207265...` | `objdump -s` 同一行 |
| sunshine addr2line | `E_NO_DEBUG_INFO` | 样本已 strip，无 `.debug_line` |
| opencode addr2line | `E_NO_DEBUG_INFO` | 样本已 strip |
| 本地 debug 二进制 addr2line `0x4b63e0` | `hello.go:3` | Go 自带 DWARF |
| sunshine 字符串池 | 37,351 条（`--min-len 8`） | 无逐条对照，抽样一致 |
| opencode 字符串池 | 2.38 s，前 3 条来自 `.comment` | `strings` 同前缀 |

「优先用 reify」查询示例：

```bash
ADDR=$(reify constants /usr/bin/sunshine --value 'Basic realm' --kind string_c --substring \
  --jq '.[0].address')
reify xref /usr/bin/sunshine --address "$ADDR" --progress=false \
  --fields from_address,ref_type,function_name,instruction --format table
```

初版限制：

- `gdb` 的运行时能力不做。
- `.relr.dyn` 未展开；PE/Mach-O 的动态依赖和重定位类型未补齐。
- `addr2line` 不读 `.gnu_debuglink` 指向的外部 debug 文件。
- `--jq` 输入是整个报告对象；列表表达式失败时会自动重试主列表，因此
  `.[]` 和 `.sections[]` 两种写法都可用。
