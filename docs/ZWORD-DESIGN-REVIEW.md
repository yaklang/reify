# zword 设计借鉴与可执行清单

评审对象：zword 0.2.0（Rust，Apache-2.0），`docs/architecture.md`、`docs/agent-workflow.md`、`benchmarks/`。
对照对象：reify 0.1.0（Go facade）+ `yaklang/common/yak/reify`（引擎）。
日期：2026-12-10。本文只评审，不改代码。

## 0. 结论

zword 值得借鉴的不是“Rust 更快”，而是四件事：

1. **持久化产物图**：镜像、函数图、IR/SSA、伪代码、状态都有内容寻址 ID，可断点续跑、可多进程认领、可重启后按 ID 回读。
2. **答案级证据模型**：每个答案带 `status`（complete/partial/unsupported/failed）、`inferred[]`、`partial_reasons`、`evidence`，并明确说“缺行不等于不存在”。
3. **快慢分离**：`sweep-prepare` 只做发现，`sweep-run` 分片深化；单函数 one-call 工具不需要完整 sweep。
4. **有界回复**：单页 128/256 条、固定分页、pinned ID，MCP 多客户端共享一个 store。

reify 的强项是入口层收敛：CLI/MCP 共用 `internal/service`，有等价性测试；zword 的命令面更宽，但 CLI/MCP 的边界没有这类约束。reify 不应为了“对齐”而复制 zword 的全部格式与工具面；应按下面的收益/成本顺序补四个缺口：单函数性能路径、批处理接口、每函数状态、持久化存储。

## 1. 分层对照

zword 文档中的分层：artifact graph → image loaders → code discovery → semantic frontends → decompiler → durable analysis → interfaces。

| 层 | zword | reify 现状 | 差距 |
|---|---|---|---|
| artifact graph | 内容寻址的镜像/函数图/IR/伪代码节点，`binary_id` 与 artifact ID | `schema.Report` 一次性返回；引擎有 `project.Store`（SQLite，`Import/Open/OpenID/Reimport/List`），CLI 不暴露 | **缺接口层**；引擎有存储，产品没有 |
| image loaders | ELF/PE/Mach-O/COFF/ar/firmware/DMG/APFS/dyld cache | ELF/PE/Mach-O/COFF/ar + Java；`loader/` 分包 | 格式面窄，但不是当前瓶颈 |
| code discovery | 独立阶段，记录候选与未探索区间；`sweep-prepare` | `asm2lowir.Discover` 一次完成；`BoundaryStats` 只有计数 | 缺“未探索区间”这一等公民 |
| semantic frontends | x86-64/AArch64/i386/ARM32/ARM64e + CIL/DEX/JVM/WASM | x86-64/AArch64/ARM32 等 + Java（javajive） | 缺 CIL/DEX/WASM；按需求再加 |
| decompiler | IR→SSA→C，逐行字节 provenance | `asm2lowir→lowir2ssa→ssa2source`，有 provenance | 层数相同，单位成本不同 |
| durable analysis | per-function 发现/IR/伪代码/状态落盘、可续跑、可认领 | 只有 `project.Store` 的镜像级保存；没有 per-function 状态与认领 | **最大结构差距** |
| interfaces | CLI + stdio/HTTP MCP，同一引擎，有界回复，pinned 分页 | CLI + stdio MCP，同一 service；无 store、无 pin、无 HTTP | MCP 并发与分页落后 |

一句话：reify 的**解析分层**不比 zword 少；少的是**产物层**（artifact graph + durable analysis）与**答案层**（状态/证据/分页）。

## 2. 性能规则对照

任务列出的六条规则，逐条对照：

| 规则 | zword 做法 | reify 现状 | 证据 |
|---|---|---|---|
| immutable snapshots | `zword import` 捕获内容寻址快照，后续按 `binary_id` 读，不依赖原文件 | 每次调用重新打开路径；`input.sha256` 只做标识，不做快照 | `explain` 每次重载；node `sections` 4.12 s |
| bounded range reads | 按页读、按范围读；store 里读 artifact 页 | `core.ByteReader` 有分页缓存与 `Slice`（`core/reader.go`），但 CLI 仍物化整镜像与索引 | `reify sections node` 89.5 MiB |
| compact intervals/bitsets | sweep 区间、覆盖范围、未探索字节用紧凑区间表示 | `Coverage` 只有计数与 `complete/truncated`；无区间集合 | `schema.Coverage` |
| 分离快速发现与深度提升 | `sweep-prepare` 发现候选；`sweep-run` 分片深化；one-call 工具按需准备 | 一次调用完成发现+解析+SSA+渲染；没有“只发现”接口 | `functions` 与 `source` 都重跑发现 |
| 优先级调度 | `--workers`、候选 deadline、跨进程 claim、`preparing` 后后台继续 | 无调度器；`LiftStream` 有 batch/workers，但 CLI 不暴露 | `stream.go` 有 workers；CLI 无 |
| 缓存键含引擎版本 | artifact 带 `analyzer_version`、`ir_schema_version`、`ssa_schema_version`；store 升级前要求复制 | 无缓存键；`reify version` 有 build 信息，但结果不复用 | zword artifact 头 |

补充两条 zword 做对、reify 没做的工程规则：

- **回复有界**：`functions` 128/页、`strings`/`xrefs` 256/页。代价是枚举慢（见对比文档 §2.2），但单次内存可控。
- **one-call 路径不需要完整 sweep**：`find-function`、`decompile`、`callers`、`xrefs` 都可在 2 s 预算内返回，超时就返回 `preparing` 而不是阻塞。

## 3. 证据与置信度模型

zword 的答案结构（`docs/agent-workflow.md`）：

| 字段 | 作用 | reify 对应 |
|---|---|---|
| `status` = complete / partial / not_found / ambiguous / preparing / unsupported / failed | 答案级状态 | `ok` + `diagnostics` + `error.code`；没有统一状态枚举 |
| `partial` / `partial_reasons`（含 `bytes`、`unreached_executable_bytes`） | 说明缺什么、缺多少 | `coverage.complete/truncated/note` |
| `inferred[]` | 哪些键是推断的 | 行级 `confidence`、`trusted`；没有答案级 `inferred[]` |
| `named_by` / `name_inferred_from` | 名字来源 | `Function.source`、`confidence` |
| `evidence`（可选，逐行字节） | 行级 provenance | `instructions[]` 有地址/字节；伪 C 行没有逐行 pin |
| pinned ID（`artifact_id`、`index_id`） | 分页期间结果不变 | `--offset/--limit` 无快照，数据变了结果就变 |

reify 已经有的：`confidence: exact|heuristic`、`trusted`、`source: symbol|eh_frame|scan`、`diagnostics[]`、`coverage{complete,truncated,note}`。
缺的：**答案级状态**、**推断键清单**、**每函数状态**、**pinned 分页**。

对齐建议（不引新概念，只补字段）：

```json
{
  "status": "partial",
  "inferred": ["function.name", "function.size"],
  "partial_reasons": [{"reason": "unreached_executable_bytes", "bytes": 5878}],
  "functions": [
    {"address": "0x3580", "status": "complete", "name": "sub_0x3580", "name_inferred_from": "entry_call"}
  ]
}
```

## 4. durable analysis 对照

| 能力 | zword | reify |
|---|---|---|
| 镜像快照 | `zword import`，`binary_id` | 无（每次读路径） |
| 函数发现结果 | `sweep-prepare` 持久化候选与未探索区间 | 无 |
| per-function IR/SSA | 有，按 artifact ID 保存 | 引擎 `project.SaveSSA` 有；CLI 无 |
| per-function 伪代码 | 有，`read-decompilation` | 无 |
| per-function 状态 | complete/partial/unsupported/failed/pending | 无 |
| 断点续跑 | `sweep-run` 重复调用继续未完成候选 | 无 |
| 多进程共享 | 同一 store，磁盘 claim 不同候选 | 无 |
| 重启后按 ID 回读 | 有，原文件可离线 | 无 |
| 存储体积（实测 node） | 186.2 MB | 0（无 store） |

reify 引擎里已经有 `common/yak/reify/project`：`OpenStore`、`Import`、`OpenID`、`Reimport`、`List`、`SaveSSA`。缺的是：

1. facade/CLI 的 `--store` 与 `--project`；
2. per-function 状态列与“未完成候选”表；
3. 跨进程 claim（SQLite 事务即可，不必引入新数据库）；
4. artifact ID 的稳定命名（内容哈希 + 引擎版本）。

## 5. MCP 对照

| 项 | zword | reify |
|---|---|---|
| 传输 | stdio + loopback Streamable HTTP | 仅 stdio |
| 并发客户端 | HTTP 模式共享一个 worker pool；stdio 多进程共享 store | 每客户端一个进程，无共享状态 |
| 相同请求合并 | 有（HTTP 模式） | 无 |
| 分页 | 固定 128/256，pinned ID | `--limit/--offset`，无 pin |
| 后台继续 | 预算耗尽返回 `preparing`，后台继续准备 | 超时直接失败 |
| CLI/MCP 同一定义 | 同一引擎，工具面更宽 | 一个 `command.Spec` 目录 + 等价性测试，**这一项 reify 更强** |
| 路径约束 | `--import-root` 限定可读目录；HTTP 必须 bearer token | 工具参数直接收路径，无根目录约束 |
| 工具数量 | 远宽于 reify（含固件、Apple、PlayStation、调试器） | 24 个数据命令 |

reify 不需要把工具面铺到 zword 的规模；需要的是 HTTP 传输、共享 store、pinned 分页三件事。CLI/MCP 等价性不要退回。另建议补 `--import-root` 一类的路径约束：MCP 客户端不应能读任意路径。

## 6. 可执行清单（按收益/成本排序）

成本按“1 人日 ≈ 1”估算；收益用本次实测数字。

### P0-BUG：`resolveMember` 递归加环检测（最高优先）

- 位置：`yaklang/common/yak/reify/core/ssa2source/csource/emit_ssa.go:2528/2533/2566`。
- 现象：`reify source /usr/bin/tmux --address 0x5190 --size 8622` 在 5 s 后 `fatal error: stack overflow`，rc=2，峰值 RSS 1.09 GiB；`/usr/bin/ffmpeg` 的 main 0x9600 同样复现。当前 e752778 构建仍复现，a15d967 也能复现。
- 改法：`resolveMember` 增加 visited 集合（按 `(value id, depth)` 或 `(struct, offset)`）；限制成员链深度；命中环时返回一个占位成员并记 `diagnostic`。
- 预期：2/6 个 main 从崩溃变为可返回；这是正确性问题，不是性能问题。
- 风险：环检测后输出会少字段；用 `partial` 状态标注而不是报错。
- 成本：0.5–1 人日 + 回归测试（tmux/ffmpeg main）。

### P0：单函数路径改用批处理 compile unit（收益最高，成本中）

- 位置：`yaklang/common/yak/reify/reify.go`（`Lift`）、`source_limits.go:52`、`stream.go`。
- 现状：单函数 `source --func` 与 `LiftStream` 走不同路径。`sourceBudget` 在渲染前对 `parsed.IR.Functions` 逐函数调用 `asm2lowir.DisassembleBatch` 重新计数（`source_limits.go:52`），是一次明确的二次反汇编。
- 证据：ls main 单函数 26.0 s，而 `LiftStream` 反编译全部 340 个函数只用 11.98 s；curl main 491 s vs 全部 171 个函数 27.4 s；ffmpeg 0x11830 >600 s vs 全部 306 个函数 95.9 s；tmux/ffmpeg main 在 5 s 内栈溢出（需要 P0-BUG 先修）。
- 改法：单函数也走 `streamSSAOrSource` 的单 batch 快路径；计数复用 `parsed` 已有的指令数，不再二次 `DisassembleBatch`。先 profile 确认 `source_limits.go` 与 pass-1 各自的占比。
- 预期：病态函数从 26–600 s 降到与批量单函数同一量级（目标 <1 s）；MCP 单函数调用不再触发分钟级等待。
- 风险：单函数可能依赖跨函数摘要；若 `Lift` 与 `LiftStream` 的 pass 集不同，砍掉会改变部分输出。用 `--fast` 语义做开关，并把“二次反汇编”和“pass-1”分开测量后再决定。
- 成本：2–3 人日 + 1 次 profile。

### P1：`--data external` 成为 `source` 的默认或推荐路径（收益高，成本低）

- 位置：`reify/internal/service/service.go`（`Lift`/`Source` 选项）、`schema`。
- 证据：git main 默认 C 3,334,532 B；`--data external` 5,974 B（558 倍）。20 函数中位 3,333,518 B → 11,344 B（294 倍）。默认内联还引入 `uint8_t *` 与 `uint64_t` 的指针算术错误。
- 改法：新增 `--code-only`（等价 `--data external` + 不写 data 文件），或把 `source` 默认改为 external、`--data inline` 保留旧行为。MCP 工具加同样参数。
- 预期：输出体积降 2 个数量级；编译失败率不恶化（本次 8/20 不变），但可读性提升。
- 风险：默认行为变更影响现有消费者。用显式参数 + 一个版本周期的弃用提示。
- 成本：0.5 人日。

### P2：MCP/进程内镜像缓存（收益高，成本中）

- 位置：`reify/internal/mcp/server.go`、`internal/service`。
- 证据：`reify sections node` 4.12 s、89.5 MiB；同一进程第二次调用仍重载。zword one-call 在 node 上 1.3 s（含 56 MB 镜像与索引），reify 单函数 5.1 s。
- 改法：`Server` 持有 `map[cacheKey]*image`，键 = `abs_path + size + mtime + sha256(前 64 KiB) + engine build`；LRU 上限按 RSS 配置；`Close` 释放。
- 预期：MCP 连续查询同一镜像，首答之后的布局/符号/字符串查询从秒级降到毫秒级；node 上每次省 4 s 与 80 MiB 重复分配。
- 风险：文件被替换导致陈旧；内存上限；并发安全。键里带 mtime+size+engine version，命中前 `stat` 校验。
- 成本：2 人日。

### P3：批量反编译 CLI（收益中，成本低）

- 位置：`reify/internal/cli`、`internal/command/spec.go`、`internal/service`。
- 现状：CLI 无批量；本次用 `harness/decomp-all` 直接调 `LiftStream`。
- 改法：`reify decompile <file> --all --mode source --out FILE [--workers N] [--data external]`，内部调 `LiftStream`，输出流式写文件。
- 预期：去掉 N 次进程启动与 N 次镜像加载。node 68,804 个函数，每次启动约 20 ms，仅启动就约 23 分钟；批量化后这部分归零。注意：引擎本身仍比 zword 慢 18–95 倍，这个改动是“可用性”，不是“追平”。
- 风险：输出格式与现有 `source` 不一致；需要定义批量 C 的分隔与头部。
- 成本：1 人日。

### P4：每函数状态与 inferred 标注（收益中高，成本低）

- 位置：`reify/schema/schema.go`（`Function`、`Report`）、`internal/service`。
- 改法：加 `Function.Status`（complete/partial/unsupported/failed/pending）、`Report.Status`、`Report.Inferred[]`、`Report.PartialReasons[]`；`source`/`functions` 填充。状态来源：边界 confidence、SSA 是否降级、渲染是否截断、是否超时。
- 预期：agent 能区分“没有这个函数”和“没分析到”；对齐 zword 的答案模型；不改变现有字段。
- 风险：schema 版本升级；状态判定口径要与现有 `diagnostics` 去重。
- 成本：1–2 人日。

### P5：xref 增加“立即数等于已映射地址”源（收益中，成本低）

- 位置：`yaklang/common/yak/reify` 的 xref 扫描 + `reify/internal/backend/native` 的来源映射。
- 证据：10 个地址中 4 个 zword 多 1 条（ls `0x3580`、git `0x9f30`、`0xe87c0`、`0x304280`）；其余 6 个完全一致（4/4、17/17、88/88、2/2、1/1、1/1）。
- 改法：新增 source `imm`（或并入 `data`），只匹配“立即数等于已映射地址且该地址是函数/字符串起点”的情况，带 `confidence: inferred`。
- 预期：main 类地址不再漏；不引入海量误报（限制到已映射起点）。
- 风险：立即数巧合导致误报；用 confidence + limit 控制。
- 成本：0.5–1 人日。

### P6：entry → main 推断（收益中，成本低）

- 位置：`internal/service`（`detect`/`entry`）、`yaklang/common/yak/reify` 的入口分析。
- 证据：zword 在 6/6 样本上给出 `main`（`name_inferred_from: first argument of the entry point's call to __libc_start_main`）；reify `source --func main` 在 ls 上直接报 `symbol "main" does not exist`；快照 a15d967 的退出码为 0（已在新构建修正为 5）。
- 改法：复用 `entry` 命令的 `__libc_start_main` 参数分析，把第一个参数命名为 `main`，`confidence: inferred`、`source: entry_call`；`functions` 与 `source --func main` 都能命中。
- 预期：stripped ELF/PE 上可按 `main` 查询；与 zword 的名字模型对齐。
- 风险：非 glibc 启动序列误判；只在 `__libc_start_main` 调用形状匹配时启用。
- 成本：1 人日（若 `entry` 已实现，主要是接线）。

### P7：大列表流式输出/分页（收益中，成本中）

- 位置：`internal/cli/render.go`、`schema/output.go`、`internal/mcp`。
- 证据：`reify strings node --limit -1 --json` 峰值 1,037.6 MiB、输出 108 MB；zword 分页 41.9 MiB。`xref node` 1,084.7 MiB。
- 改法：JSON 数组增量编码（`json.Encoder` 逐条写），或 `--page-size` + `next_offset`；MCP 默认分页。
- 预期：node 字符串/ xref 的 RSS 从 1 GB 降到 100 MB 量级；避免 OOM。
- 风险：输出不再是单个 JSON 对象；需要 `--stream` 或 `--pages` 开关。
- 成本：2 人日。

### P8：durable store + sweep/resume + claims（收益高，成本高）

- 位置：`reify/internal/service` + `internal/cli` + `yaklang/common/yak/reify/project`。
- 现状：引擎已有 `OpenStore/Import/OpenID/Reimport/List/SaveSSA`；CLI 没有 `--store`；没有 per-function 状态、候选表、claim。
- 改法：
  1. `reify --store DIR import <file>` → `binary_id`；
  2. `sweep-prepare` 写候选与未探索区间；
  3. `sweep-run --all/--max N --workers N` 写 per-function 状态与伪代码；
  4. SQLite 事务 claim（`UPDATE ... WHERE status='pending'`）支持多进程；
  5. `read-decompilation <binary_id> <addr>` 按 artifact ID 回读。
- 预期：node 级任务可断点续跑；多 agent 共享；重启后不重算。zword 的 store 实测 0.7–186 MB，可作为容量基线。
- 风险：SQLite WAL 并发与体积（参见 `ssa-db-schema-migration`、`yaklang-wal-thrash` 的历史问题）；不要一次做全量 schema，先做 per-function 状态与伪代码两张表。
- 成本：1–2 周（分两期）。

### P9：MCP HTTP + pinned 分页（收益中，成本中高）

- 位置：`internal/mcp`。
- 改法：加 loopback Streamable HTTP + bearer token；共享 `--store`；`--import-root` 限定可读目录；分页返回 `next_offset` + `snapshot_id`/`artifact_id`，后续页校验 snapshot；预算耗尽返回 `preparing` 并在后台继续。
- 预期：多客户端共享一个进程与缓存；分页期间结果稳定。
- 风险：并发、生命周期、鉴权（loopback only）。
- 成本：1 周。依赖 P8 的 store。

### P10：紧凑区间/覆盖位图（收益低，成本低中）

- 位置：`yaklang/common/yak/reify/core/boundary.go`、`schema.Coverage`。
- 改法：用 `[]uint64` 位图或 `[start,end)` 区间表示已扫描/未探索字节；输出汇总 + 可选明细。
- 预期：覆盖率回答从“计数”升级为“可查询区间”；为 sweep 做准备。
- 风险：小；主要是格式设计。
- 成本：2 人日。

### P11：按需加载 section/索引（收益中，成本高）

- 位置：`yaklang/common/yak/reify/loader`、`core/artifact.go`。
- 证据：`reify sections node` 4.12 s、89.5 MiB；zword inspect 21 ms、9.6 MiB。
- 改法：把 artifact 拆成 header/sections 与 symbols/functions/xref 索引；`sections`/`extract`/`constants` 不建函数索引。
- 预期：布局类首答从秒级降到百毫秒级；RSS 降一个量级。
- 风险：加载器契约改动面大；`core/reader.go` 已有 page cache 与 Slice，可复用。
- 成本：1–2 周。

## 7. 不建议照搬

1. **不要把 CLI 列表也限成 128/256 条/页**。zword 因此在 5/6 个样本的函数枚举上比 reify 慢（0.4–0.9x）。分页只用于 MCP/交互式场景；CLI 批量导出保留一次输出。
2. **不要为对齐而加 CIL/DEX/WASM/固件格式**。当前瓶颈是全量反编译与单函数长尾，不是格式覆盖。Java 已有独立后端，先保住。
3. **不要照搬“每函数独立推结构体”**。zword 在 20 个 git 函数里生成 29 个 `struct s_<addr>_<n>`，互不合并；reify 的 `structs` 是全局聚合（ls 26 个/148 字段），但 git 为 0。两种模型都有缺陷；先做跨函数合并与冲突报告，再谈字段数。
4. **不要以 zword README 的“57 MB 峰值”为目标**。本次 node 实测 zword 峰值 178.5 MiB、TSV 356.8 MB；目标应按自己的样本定。
5. **不要把 `preparing` 状态当作超时遮羞布**。zword 的 2 s 预算会在索引未就绪时返回 `preparing`；reify 若引入后台准备，必须让调用方能区分“还没好”和“没有”。

## 8. 验收方法

改完每一项，用同一套 harness 复测，避免“感觉快了”：

在 `/mnt/data/scan-outputs/zword-vs-reify-20261210-0030/` 下运行：

```sh
# 效率：3 次中位，runmeas 取 RSS
python3 harness/bench.py fast
python3 harness/bench.py single2 <bin>
python3 harness/bench.py full <bin> 3 1 1800

# 正确性：20 函数 gcc + 边界 + xref
python3 harness/correctness.py
```

验收门槛建议：

| 改动 | 指标 | 门槛 |
|---|---|---|
| P0 单函数路径 | ls/curl/ffmpeg main 的 wall | 全部 <1 s；p95 <2 s |
| P1 external 默认 | 20 函数 C 中位字节 | <50 KB；编译通过数不降 |
| P2 镜像缓存 | MCP 第二次 `sections`/`functions` | <50 ms（node） |
| P3 批量命令 | node 全量 | 30 分钟内完成并有完成计数；当前引擎 1700 s 未完 |
| P4 状态字段 | 20 函数 | 每个函数有 status；与 gcc 结果不矛盾 |
| P5 xref 立即数 | 10 地址命中 | main 类地址不再为 0；误报增量可解释 |
| P6 main 推断 | 6 个样本 | `source --func main` 全部命中，confidence=inferred |
| P7 流式输出 | node strings RSS | <200 MiB |
| P8 store | node 断点续跑 | 杀进程后重跑，不重算已完成函数 |
| P9 MCP HTTP | 2 客户端并发 | 共享 store，无重复计算，分页稳定 |

## 9. 证据索引

| 结论 | 文件/命令 |
|---|---|
| 单函数栈溢出 | `yaklang/common/yak/reify/core/ssa2source/csource/emit_ssa.go:2528/2533/2566`；`reify source /usr/bin/tmux --address 0x5190 --size 8622` |
| 单函数与批量成本不同 | `docs/ZWORD-VS-REIFY.md` §2.3/§2.4；`raw/results.tsv` |
| `sourceBudget` 二次反汇编 | `yaklang/common/yak/reify/source_limits.go:52` |
| 单 batch 快路径跳过 Pass 1 | `yaklang/common/yak/reify/stream.go:598` |
| 引擎已有 project store | `yaklang/common/yak/reify/project/store.go:75/289` |
| reify MCP 仅 stdio、无缓存 | `reify/internal/mcp/server.go`；`docs/ARCHITECTURE.md:170` |
| Function 字段 | `reify/schema/schema.go:201` |
| zword 状态与证据模型 | `zword/docs/agent-workflow.md` §Brief and full answers、§Pinned pagination and concurrent work |
| zword 分层与性能规则 | `zword/docs/architecture.md` §Layers、§Performance rules |
| zword benchmark 方法 | `zword/benchmarks/harness.md`；`docs/benchmark-results.md` |
| 本次实测原始数据 | `/mnt/data/scan-outputs/zword-vs-reify-20261210-0030/raw/` |
