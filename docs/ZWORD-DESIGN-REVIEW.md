# zword 设计借鉴与可执行清单（第二轮）

评审对象：zword 0.2.0（Rust，Apache-2.0），`docs/architecture.md`、`docs/agent-workflow.md`、`src/{ir,ssa,decompile,decomp_store}.rs`。
对照对象：reify `203fa5b2c6` + `yaklang/common/yak/reify`（HEAD `8132234e9c`）。
日期：2026-12-10。本文只评审，不改代码。

## 0. 结论

zword 值得借鉴的仍是四件事：持久化产物图、答案级证据模型、快慢分离、有界回复。第二轮补一个更重要的结论：

**我们的分层 IR 并不比 zword 多。** reify 是 ASM → LowIR → YakSSA（HIR 指令集）→ C，官方文档称“三层表示”；`ssair` 是 SSA 的文本，不是独立层。zword 是 graph → IR → SSA → HIR → 伪代码，四层都可独立落库、按 artifact ID 回读。我们的优势在 LowIR 的架构中立边界与 13 个 parser，不在层数。

速度方面，本轮快照修复了三个问题：`source` 聚焦路径从分钟级降到 0.32–0.38 s；tmux/ffmpeg main 的 `resolveMember` 栈溢出已修；大初始化器默认外置。但批量反编译仍慢 20–100 倍，这是现在最大的性能缺口。

## 1. 多层 IR 对比

### 1.1 reify 的层

| 层 | 表示 | 职责 | 独立使用 |
|---|---|---|---|
| ASM | `core.Disassembly{Text, Instructions}` | 人读反汇编；不进入语义 | `lift --mode asm`、`disasm` |
| LowIR | `core.LowIR`（Function/Block/Instruction，显式寄存器/内存/效果，`Address`） | 机器级、具体结构、统一 opcode | `lift --mode lowir`；`lowirtext` |
| YakSSA/HIR | `ssa.Program`；寄存器在支配边界插 Phi，内存槽不插 Phi | 高层值关系、平台分析生态 | `lift --mode ssair`；`ssairtext` |
| source | C 文本（`ssa2source` → `csource`） | 结构化、命名、类型、数据外置 | `lift --mode source` |

### 1.2 zword 的层

| 层 | 表示 | 职责 | 独立使用 |
|---|---|---|---|
| graph | `FunctionGraph`/`InstructionRecord`，原始字节 | 代码发现与可达图 | `analyze`、`sweep-*` |
| IR | `FunctionIr`；`InstructionIr{address,size,bytes,status,effects}` | 语义效果、架构 lifter、字节证据 | `read-semantic-document ir` |
| SSA | `FunctionSsa{blocks,definitions,status,issues}` | IR→SSA 绑定 | `read-semantic-document ssa` |
| HIR | `hir::Function{insns,blocks,values,vars,origins,...}` | 剪枝 SSA、结构化、来源表 | `read-semantic-document hir` |
| 伪代码 | 渲染器 + 逐行 provenance token | C 文本与可重放证据 | `read-decompilation` |

### 1.3 逐项判定

| 维度 | 判定 | 依据 |
|---|---|---|
| 层数 | **zword 更多** | reify 3 个表示层；zword graph+IR+SSA+HIR+伪代码 |
| LowIR 边界 | **reify 更好** | 统一 opcode；13 parser 产出相同形状；效果位显式 |
| 架构中立性 | **reify 更好** | LowIR 小 opcode 集 + Frame/Registers/Canary；zword IR 枚举含 Aarch64/X86/ARM32 专有 op |
| SSA 通用性 | **reify 更好** | YakSSA 跨语言；`ssamachine` 副表保持 SSA 机器无关；zword SSA/HIR 是 native 专用 |
| 独立 HIR | **zword 更好** | zword SSA 与 HIR 分开；reify 结构化在 `ssa2source` |
| 每层落库 | **zword 更好** | IR/SSA/HIR/伪代码都有 artifact ID；reify 只有 SSA 有 ssadb |
| 源字节证据 | **zword 明显更好** | IR `bytes`、HIR `Insn.address/size` + origin、伪代码 token；reify LowIR 只有 Address |
| 部分恢复状态 | **zword 更好** | 每层 Complete/Partial/Unsupported/Failed 或 Exact/Partial/Opaque |
| 增量/续跑 | **zword 更好** | per-function 文档、resume、claims |
| 内存 SSA | **zword 更好** | `MemId` 可 Phi；reify 内存槽不插 Phi |
| 前端宽度 | **zword 更宽** | native + CIL/DEX/JVM/WASM + 固件 |
| 文本往返 | **持平** | reify 可正向往返；zword 靠 pin 重放 |
| 诊断 | **zword 更结构** | issues/assumptions/partial reasons |

结论：我们更好的 4 点是 LowIR 边界、架构扩展点、SSA 通用性、层可独立调用；zword 更好的 5 点是层数、每层落库、字节证据、部分恢复状态、内存 SSA。把“层数多”当作优势不成立。

## 2. 性能规则对照（更新）

| 规则 | zword | reify 现状 | 新证据 |
|---|---|---|---|
| immutable snapshots | `import` 内容寻址，按 `binary_id` 读 | 每次按路径重开；`sha256` 只做标识 | 冷启动仍 18.6–115.3 ms |
| bounded range reads | 按页读；store 读 artifact 页 | `ByteReader` 有分页缓存；CLI 仍物化整镜像与索引 | `sections` 38–49 MiB vs 8–9 MiB |
| compact intervals/bitsets | sweep 区间/未探索字节 | Coverage 只有计数 | 未变 |
| 快慢分离 | `sweep-prepare` / `sweep-run` | 一次调用完成发现+解析+SSA+渲染 | 全量仍是单命令管线 |
| 优先级调度 | workers、deadline、claim、后台 preparing | `LiftStream` 有 workers；CLI 不暴露 | 批量 workers=1；无 deadline |
| 缓存键含引擎版本 | artifact 带 analyzer/schema 版本 | 无缓存键 | 未变 |

本轮变化：

- **聚焦 source 快路径已做**：`aeddb4d` 复用 decoded counts、聚焦 source 单 batch。ls main 26.0→0.321 s，curl main 491→0.374 s，ffmpeg 0x11830 >600→0.382 s。
- **栈溢出已修**：tmux/ffmpeg main 从 rc=2 变成 rc=0（5.04 s / 4.28 s）。
- **大初始化器默认外置**：`b8f000e`；输出体积下降，但 20 函数编译率未复测。
- **批量路径未变**：git 1,373.7 s，zword 20.78 s（66x）；tmux 514.3 s vs 5.13 s（100x）。表中 reify 全量取首跑 1 次。

## 3. 证据与置信度模型

| 字段 | zword | reify | 差距 |
|---|---|---|---|
| 答案状态 | complete/partial/not_found/ambiguous/preparing/unsupported/failed | `ok` + diagnostics + error.code | 缺统一枚举 |
| 每层状态 | Analysis Complete/Partial；Lift Exact/Partial/Opaque；SSA/HIR Complete/Partial/Unsupported/Failed | 无 | 缺每层状态 |
| 推断清单 | `inferred[]` | 行级 confidence/trusted | 缺答案级清单 |
| 缺失原因 | `partial_reasons`（bytes/reason） | coverage.complete/truncated/note | 缺数量与区间 |
| 字节证据 | IR bytes、HIR Insn、伪代码 token | ASM 文本；LowIR/SSA 无 | 明显落后 |
| pinned 分页 | artifact/index ID | offset/limit | 数据变化会漂移 |

建议新增字段（不引新概念）：

```json
{
  "status": "partial",
  "inferred": ["function.name"],
  "partial_reasons": [{"reason": "unreached_executable_bytes", "bytes": 5878}],
  "functions": [{"address": "0x3580", "status": "complete", "name_inferred_from": "entry_call"}]
}
```

## 4. durable analysis 对照

| 能力 | zword | reify |
|---|---|---|
| 镜像快照 | `import`，`binary_id` | 无 |
| 每层文档 | IR/SSA/HIR/伪代码按 artifact ID | 只有 SSA（ssadb）；LowIR/ASM 不入库 |
| 每函数状态 | 有 | 无 |
| 断点续跑 | `sweep-run` | 无 |
| 多进程共享 | 同一 store + 磁盘 claim | 无 |
| 重启回读 | 有，原文件可离线 | 无 |
| 存储体积（node） | 186.2 MB | 0 |

引擎里已有 `common/yak/reify/project`（`OpenStore/Import/OpenID/Reimport/List/SaveSSA`）。缺的是 facade 的 `--store`、per-function 状态表、claim、artifact ID 命名。

## 5. MCP 对照

| 项 | zword | reify |
|---|---|---|
| 传输 | stdio + loopback HTTP + bearer token | 仅 stdio |
| 并发 | HTTP 共享 worker pool；stdio 共享 store | 每客户端一进程，无共享 |
| 路径约束 | `--import-root` 限定可读目录 | 工具参数直接收路径 |
| 分页 | 固定 128/256 + pinned ID | offset/limit，无 pin |
| 后台继续 | 预算耗尽返回 `preparing` | 超时失败 |
| CLI/MCP 同一定义 | 同一引擎 | 一个 `command.Spec` + 等价性测试（我们更强） |

reify 需要的是 HTTP、共享 store、pinned 分页、`--import-root`；不需要扩到 100+ 工具。

## 6. 可执行清单（按收益/成本重排）

### 已完成 / 已修复（本快照）

- `resolveMember` 递归环检测：tmux/ffmpeg main 不再栈溢出（rc=0）。
- 聚焦 source 单 batch：ls main 0.321 s、curl main 0.374 s、ffmpeg 0x11830 0.382 s。
- 大初始化器默认外置：`--code-only` 可用，输出体积下降。
- `batch` 命令：一次进程跑最多 1000 个命令请求（不共享镜像，不是全函数批量）。

### A1：批量反编译吞吐（最高优先，成本中高）

- 位置：`yaklang/common/yak/reify/stream.go`（`LiftStream`）、`decompile-all` 批量入口。
- 证据：git 1,373.7 s vs zword 20.78 s（66x）；tmux 514.3 s vs 5.13 s（100x）；ffmpeg 100.1 s vs 1.20 s（83.5x）。
- 现状：聚焦路径已快，但 `LiftStream` 的多 batch 路径未变。批量差距不是进程启动，是每函数 SSA/渲染成本。
- 改法：先 profile git/tmux 的 batch（CPU + alloc），确认是 pass-1、SSA 构建还是渲染；再决定是否把聚焦路径的“复用 decoded counts / 单 batch”推广到 `LiftStream`。
- 预期：把 20–100x 降到 10x 以内；这是当前最大的收益项。
- 风险：批量与聚焦的 pass 集不同，输出会变。
- 成本：3–5 人日（含 profile）。

### A2：tmux/ffmpeg main 的 5 s 长尾（高优先，成本低中）

- 位置：同 A1；先 profile 这两个具体函数。
- 证据：tmux main 5.04 s、ffmpeg main 4.28 s；zword 226/169 ms。两者不是最大函数（8.6/13.4 KB）。
- 改法：按 profile 结果处理；若是结构化或某个 pass 的二次扫描，单独修。
- 预期：降到 <1 s。
- 风险：低。
- 成本：1–2 人日。

### A3：源字节证据贯穿 LowIR/SSA（高价值，成本中）

- 位置：`core/lowir.go`（`Instruction` 加 size/bytes 或 offset）、`core/asm2lowir`（填充）、`core/lowir2ssa`（给 SSA 指令设 range）、`schema`（输出）。
- 证据：zword `InstructionIr.bytes`、HIR `Insn.address/size`；reify LowIR 只有 `Address`，SSA 不设 range，字节只在 ASM 文本里，facade 还要从文本列反解析（`internal/backend/native/instructions.go:26`）。
- 改法：LowIR 指令加 `Size` 与 `Bytes`（或 `FileOffset` + 长度，按需读取）；`lowir2ssa` 用 `ssa.SetRange` 关联；source 行可反查指令。
- 预期：`disasm`/`lift`/`source` 不再依赖文本解析；错误定位与证据链可用；为 per-function 落库做准备。
- 风险：LowIR JSON 变大；用 offset+size 而不是内联 bytes 控制体积。
- 成本：2–4 人日。

### A4：每层落库与状态（高价值，成本高）

- 位置：`internal/service` + `internal/cli` + `yaklang/common/yak/reify/project`。
- 改法：`--store` 导入；per-function 保存 LowIR（或压缩块）、SSA、source、状态；`read-layer` 按 ID 回读；先做 SSA+source 两表，再加 LowIR。
- 预期：断点续跑、离线回读、多 agent 共享；对齐 zword 的 IR/SSA/HIR 文档模型。
- 风险：SQLite/WAL 体积与并发（历史 WAL 问题）；分两期。
- 成本：1–2 周。

### A5：独立结构化层或持久化结构（中高价值，成本高）

- 位置：`core/ssa2source` 与 `ssamachine`。
- 现状：reify 没有独立 HIR；结构化在渲染器里做。zword 的 HIR 是剪枝 SSA + 结构化 + origin。
- 改法：要么把 `ssa2source` 的结构化结果抽成可序列化的 `StructuredFunction`，要么只持久化 SSA + provenance。先做后者，成本低。
- 预期：source 之前的中间结果可检查/可重放；不改变 C 输出。
- 风险：新增一层会扩大维护面；不要为对齐而造层。
- 成本：3–5 人日（轻量方案）。

### A6：内存 SSA（中价值，成本高）

- 位置：`core/lowir2ssa`（内存槽）。
- 证据：`docs/ssa.md` 明确“内存槽不插 Phi”；zword `MemId` 可 Phi。
- 改法：对可证明的帧内槽做 MemorySSA/Phi；跨函数别名不做。
- 预期：跨路径内存事实更准，结构恢复更好。
- 风险：误报与复杂度；只对帧内槽启用。
- 成本：1–2 周。

### A7：进程内镜像缓存（中价值，成本中）

- 位置：`internal/mcp`、`internal/service`。
- 证据：冷启动 18.6–115.3 ms、38–49 MiB；MCP 连续查询同一镜像每次重载。
- 改法：键 = path+size+mtime+sha256(前 64 KiB)+engine build；LRU；`stat` 校验。
- 预期：MCP 首答之后毫秒级；sections/functions/strings 重复查询省 4–100 ms 与 40 MiB。
- 风险：陈旧、内存上限。
- 成本：2 人日。

### A8：xref 立即数地址源（中价值，成本低）

- 位置：`yaklang/common/yak/reify` xref + `internal/backend/native`。
- 证据：第一轮 10 个地址里 4 个 zword 多 1 条（main 的 `_start` 写入等）。
- 改法：新增 source `imm`，只匹配立即数等于已映射起点。
- 预期：main 类地址不再漏。
- 风险：巧合误报；confidence + limit。
- 成本：0.5–1 人日。

### A9：entry→main 推断（中价值，成本低）

- 位置：`internal/service`（`entry`）。
- 证据：本轮 `reify source /usr/bin/ls --func main` 仍 `backend_failed`（rc=5）；zword 6/6 给出 `main`（`name_inferred_from: __libc_start_main`）。
- 改法：复用 `entry` 的 `__libc_start_main` 参数分析，命名 `main`，`confidence: inferred`。
- 成本：1 人日。

### A10：大列表流式输出（中价值，成本中）

- 证据：第一轮 node strings 峰值 1,037.6 MiB、108 MB JSON；zword 41.9 MiB。
- 改法：JSON 增量编码或 `--page-size`；MCP 默认分页。
- 成本：2 人日。

### A11：MCP HTTP + pinned 分页 + import-root（中价值，成本中高）

- 位置：`internal/mcp`。
- 改法：loopback HTTP + bearer token；共享 `--store`；`--import-root`；分页返回 snapshot/artifact ID；`preparing` 后台继续。
- 成本：1 周；依赖 A4。

### A12：紧凑区间/覆盖位图（低价值，成本低中）

- 位置：`core/boundary.go`、`schema.Coverage`。
- 改法：区间/位图表示已扫描/未探索；输出汇总 + 可选明细。
- 成本：2 人日。

## 7. 不建议照搬

1. **不要为了层数而加层。** zword 的 HIR 有明确职责（剪枝 SSA + 结构化 + origin）；如果只复制结构、不复制 provenance 与落库，收益为负。
2. **不要把 CLI 列表限成 128/256。** zword 因此在 5/6 个枚举样本上更慢。
3. **不要先扩 CIL/DEX/WASM/固件。** 当前瓶颈是批量吞吐与证据链，不是格式覆盖。
4. **不要照搬每函数独立推结构体。** zword 在 20 个 git 函数里生成 29 个互不合并的 struct；reify 的 structs 是全局聚合但 git 为 0。两种都要先解决跨函数合并。
5. **不要以 zword README 的 57 MB 峰值为目标。** 第一轮 node 实测 178.5 MiB、TSV 356.8 MB；按自己的样本定目标。

## 8. 验收方法

在 `/mnt/data/scan-outputs/zword-vs-reify-20261210-0830/` 下：

```sh
python3 harness/bench2.py cold
python3 harness/bench2.py single
python3 harness/bench2.py full <bin> 1   # reify 侧 1 次；zword 内部仍 3 次
```

门槛：

| 改动 | 指标 | 门槛 |
|---|---|---|
| A1 批量 | git 全量 | <100 s（当前 1,373.7 s） |
| A2 长尾 | tmux/ffmpeg main | <1 s（当前 5.04/4.28 s） |
| A3 证据 | LowIR/SSA | 每条指令有 address+size；source 行可反查 |
| A4 落库 | 重启回读 | 杀进程后按 ID 回读，不重算 |
| A5 结构化 | 持久化 | source 前中间结果可读 |
| A6 内存 SSA | 20 函数 | 结构恢复字段数提升且无误报回归 |
| A7 缓存 | MCP 第二次 sections | <50 ms |
| A8 xref | 10 地址 | main 类地址不再为 0 |
| A9 main | 5 样本 | `source --func main` 命中 |
| A10 流式 | node strings RSS | <200 MiB |

## 9. 证据索引

| 结论 | 文件/命令 |
|---|---|
| LowIR 具体结构与 Address-only | `common/yak/reify/core/lowir.go:72-82`；`docs/lowir.md` |
| 13 parser / 统一形状 | `common/yak/reify/docs/architecture.md`、`docs/lowir.md` |
| 寄存器 Phi、内存不 Phi | `core/lowir2ssa/mergephi.go:13-20`；`docs/ssa.md` |
| C 唯一渲染目标 | `core/ssa2source/render.go:1-14` |
| 机器副表 | `core/ssamachine/machine.go:1-9` |
| zword IR 带 bytes | `project/zword/src/ir.rs:2911-2920` |
| zword SSA/HIR 分层 | `src/ssa.rs:150-159`；`src/decompile/hir.rs:1-8,978` |
| zword 每层落库 | `src/decomp_store.rs:390-399`；`zword read-semantic-document` |
| zword 来源模型 | `src/decompile/origin.rs:316-325` |
| 本轮速度原始数据 | `/mnt/data/scan-outputs/zword-vs-reify-20261210-0830/raw/` |
