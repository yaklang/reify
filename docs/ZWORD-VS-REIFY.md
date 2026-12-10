# zword vs reify：效率、正确性与分层 IR

测量日期：2026-12-10（Asia/Shanghai）。
reify 快照：`203fa5b2c64face633c5cf910ad71b306ed76532`（built 2026-12-09T23:45:35Z）。
zword 快照：`0.2.0 commit a83dfd13db64`。
本文只记录实测与源码取证，不修改 reify 代码。

## 0. 结论

- 全量反编译：reify 仍慢 20–100 倍。5 个二进制：ls 20.6x、curl 57.3x、tmux 100.3x、git 66.1x、ffmpeg 83.5x。reify 的批量路径本次没有提速。
- 单函数：病态长尾已消失。curl main 从 491 s 降到 0.374 s；ffmpeg 0x11830 从 >600 s 降到 0.382 s；tmux/ffmpeg main 从栈溢出变成 5.04 s / 4.28 s 正常返回。
- 单函数中位数：10 个地址里 reify 赢 4 个（小函数，zword 冷 store 导入更贵），zword 赢 6 个（大函数与 tmux/ffmpeg main）。zword 的最坏值是 290 ms，reify 是 5.04 s。
- 冷启动：zword 领先 8.9–52.4 倍（2.1–2.2 ms vs 18.6–115.3 ms），RSS 低 4–6 倍。
- 分层 IR：用户的前提不成立。zword 的层数更多：graph → IR → SSA → HIR → 伪代码，且 IR/SSA/HIR 都能按 artifact ID 落库回读。reify 是 ASM → LowIR → YakSSA（HIR 指令集）→ C，只有 SSA 有落库路径。我们的优势在 LowIR 的架构中立边界与 13 个 parser，不在层数。
- 证据强度：zword 每层保留源字节或指令来源（IR `bytes`、HIR `Insn.address/size` + origin 表、伪代码逐行 provenance）。reify 的 LowIR 只有 `Address`，没有 size/bytes；SSA 不设 range。这一项 zword 明显更好。
- 正确性：第一轮 20 个 git 函数各 8/20 通过 gcc；本轮未复测。新构建修复了栈溢出，编译失败模式是否变化未确认。

## 1. 环境与口径

| 项 | 值 |
| --- | --- |
| CPU | AMD Ryzen 9 5950X，16 核 / 32 线程，powersave |
| 内核 | 7.3.6-arch1-2 |
| 内存 | 31 GiB |
| reify | `/home/wlz/.local/bin/reify`，commit `203fa5b2c6`，built 2026-12-09T23:45:35Z |
| reify 引擎 | `/home/wlz/Developer/yaklang-workspace/feat-reify-lazy-binary-store`，HEAD `8132234e9c` |
| zword | `/mnt/work/cache/zword-target/release/zword`，`0.2.0 a83dfd13db64` |
| 采样 | 5 个文件：ls、curl、tmux、git、ffmpeg；sha256 见 `samples.sha256` |

- 每个测量是一次新进程。wall 由父进程单调时钟测量；user/sys/峰值 RSS 来自 `wait4` 的 `rusage`。
- RSS 由 1.5 MiB 的 C 启动器 `runmeas` 采集。
- 未清页缓存。“冷”指新进程 + 空 store。
- 本轮规则：冷启动 3 次中位；单函数 3 次中位；全量反编译 reify 每二进制 1 次，zword 3 次中位。
- reify 全量仍用引擎 `LiftStream`（`harness/decomp-all`）。CLI 有 `batch`，但没有“反编译全部函数”的命令；`batch` 也不共享镜像。
- 原始数据：`/mnt/data/scan-outputs/zword-vs-reify-20261210-0830/`。
- 主机同时有其它 pi 进程，load average 2–7（32 线程）。重复运行稳定：ls 全量 12.43/12.55/12.61 s。

## 2. 最新速度表（203fa5b2c6）

### 2.1 冷启动到第一条答案

reify 用最轻的 `sections`，zword 用最轻的 `inspect`。3 次中位。

| 文件 | reify | zword | 倍数 | RSS reify / zword |
|---|---:|---:|---:|---:|
| ls | 18.6 ms | 2.1 ms | 8.9x | 38.1 / 8.9 MiB |
| curl | 24.7 ms | 2.2 ms | 11.2x | 43.5 / 8.2 MiB |
| tmux | 115.3 ms | 2.2 ms | 52.4x | 48.7 / 8.5 MiB |
| git | 78.2 ms | 2.1 ms | 37.2x | 47.1 / 8.6 MiB |
| ffmpeg | 24.7 ms | 2.1 ms | 11.8x | 43.8 / 8.2 MiB |

命令：

```sh
reify sections /usr/bin/tmux --json
zword inspect /usr/bin/tmux
```

### 2.2 全量反编译

reify：引擎 `LiftStream`，`ModeSource`，`workers=1`，每二进制 1 次。
zword：`sweep-export --workers 1`，3 次中位。

| 文件 | reify | zword | 倍数 | reify 函数 | zword 行 | RSS reify / zword |
|---|---:|---:|---:|---:|---:|---:|
| ls | 12.55 s | 0.609 s | 20.6x | 340 | 338 | 146.7 / 33.7 MiB |
| curl | 29.47 s | 0.514 s | 57.3x | 171 | 170 | 174.0 / 35.8 MiB |
| tmux | 514.31 s | 5.129 s | 100.3x | 1,659 | 1,656 | 224.2 / 41.9 MiB |
| git | 1,373.71 s | 20.782 s | 66.1x | 5,971 | 5,957 | 230.5 / 54.6 MiB |
| ffmpeg | 100.10 s | 1.199 s | 83.5x | 306 | 304 | 189.7 / 38.3 MiB |

- zword 的 complete/partial：ls 319/19、curl 112/58、tmux 1,563/93、git 5,748/209、ffmpeg 268/36。
- reify 不给每函数状态，只给函数总数。
- 与第一轮（a15d967）相比：git 1,445.8→1,373.7 s，tmux 484.9→514.3 s，ffmpeg 95.9→100.1 s。批量路径基本不变；本轮的单函数修复没有惠及批量。
- 表中 reify 取首跑 1 次；ls/curl/tmux/ffmpeg 实际另有 2 次重复运行，未计入本表。

命令：

```sh
harness/decomp-all-bin -o git.c -workers 1 --timeout 2300s /usr/bin/git
zword sweep-export /usr/bin/git --output git.tsv --store S --workers 1
```

### 2.3 单函数反编译

10 个已知地址，3 次中位。zword 每次用空 store（冷 store）。

| 文件 | 地址 | 大小 | reify | zword | 倍数（reify/zword） | reify RSS | zword RSS |
|---|---|---:|---:|---:|---:|---:|---:|
| ls | 0x3580 main | 8,347 B | 320.8 ms | 98.8 ms | 3.25x | 64.3 MiB | 32.5 MiB |
| ls | 0x18860 | 6,656 B | 43.2 ms | 86.4 ms | 0.50x（reify 快） | 50.4 MiB | 31.3 MiB |
| curl | 0x3040 main | 9,272 B | 374.2 ms | 139.9 ms | 2.67x | 69.8 MiB | 31.9 MiB |
| curl | 0x6d70 | 238 B | 39.1 ms | 51.5 ms | 0.76x（reify 快） | 47.1 MiB | 28.1 MiB |
| tmux | 0x5190 main | 8,622 B | 5,041.4 ms | 226.3 ms | 22.3x | 70.6 MiB | 34.4 MiB |
| tmux | 0x33360 | 5,586 B | 308.5 ms | 220.0 ms | 1.40x | 63.2 MiB | 34.2 MiB |
| git | 0x9f30 main | 115 B | 84.4 ms | 290.0 ms | 0.29x（reify 快） | 50.9 MiB | 36.7 MiB |
| git | 0x7bcc0 | 396 B | 90.5 ms | 281.7 ms | 0.32x（reify 快） | 51.3 MiB | 44.0 MiB |
| ffmpeg | 0x9600 main | 13,445 B | 4,276.4 ms | 168.7 ms | 25.3x | 84.9 MiB | 33.9 MiB |
| ffmpeg | 0x11830 | 7,731 B | 382.4 ms | 107.0 ms | 3.57x | 68.9 MiB | 31.4 MiB |

- reify 赢 4/10，都是小函数（39–90 ms）。zword 每次冷 store 要导入镜像，小函数上这笔固定成本占主导。
- zword 赢 6/10，包括全部大函数和 tmux/ffmpeg 的 main。zword 最坏 290 ms，reify 最坏 5.04 s。
- reify 的 tmux main 与 ffmpeg main 仍是异常点：5.04 s、4.28 s，约为 zword 的 22–25 倍。它们不再是崩溃，但仍是长尾。
- 输出体积不可直接比：reify 的 `--json` 信封包含 source 与元数据，tmux main 603 KB；zword `--text` 50.9 KB。reify 的 `source` 字段是 470 KB（`--code-only` 466 KB）。

命令：

```sh
reify source /usr/bin/tmux --address 0x5190 --size 8622 --json
zword decompile /usr/bin/tmux 0x5190 --text --store S --max-bytes 1048576
```

### 2.4 本次版本修复了什么

| 项 | 第一轮 a15d967 | 本轮 203fa5b |
|---|---:|---:|
| ls main | 26.04 s | 0.321 s（81x 快） |
| curl main | 491.3 s | 0.374 s（1,313x 快） |
| ffmpeg 0x11830 | >600 s 超时 | 0.382 s |
| tmux main | 4.8–5.1 s 后栈溢出 rc=2 | 5.04 s 正常返回 |
| ffmpeg main | 4.4–5.3 s 后栈溢出 rc=2 | 4.28 s 正常返回 |
| git 全量 | 1,445.8 s | 1,373.7 s（批量未变） |

对应提交：`aeddb4d`（复用 decoded counts、聚焦 source 单 batch）、`b8f000e`（大初始化器默认外置）、`8132234`（switch 表基址）。栈溢出对应的 `resolveMember` 递归也已修复。

## 3. 多层 IR 对比

先纠正一个命名：reify 没有 `core/ssair` 包；`--mode ssair` 不是独立 IR 层，它是 YakSSA 程序的文本形式，实现在 `common/yak/ssa/ssairtext`（`ssairtext.FormatProgram/Parse`）。reify 的 “HIR” 是 YakSSA 的指令集（`common/yak/ssa/README.md` 标题即 `# HIR`），不是 SSA 之后的又一层。reify 官方文档写的是“三层表示”：LowIR、YakSSA、source（`common/yak/reify/docs/ssa.md`）。

### 3.1 reify 的层

| 层 | 表示 | 职责 | 边界 | 独立使用 |
|---|---|---|---|---|
| ASM | `core.Disassembly{Text, Instructions}`；facade 从文本列再解析 `schema.Instruction{Address, Bytes, Text}` | 给人看的反汇编；不进入 IR 语义 | `asm2lowir.Disassemble`；文本是唯一载体 | `lift --mode asm`、`disasm` |
| LowIR | `core.LowIR{Target, Frame, Registers, Canary, Functions}`；`Function→Block→Instruction`；`Instruction{Kind, Operands, Results, Targets, Effects, Address}` | 机器级、具体结构；寄存器与内存显式；效果位；统一 opcode | 纯机器语义，不做 SSA；不含 ISA 解码表 | `lift --mode lowir`；`lowirtext.Format/Parse`；公开 Go 包 |
| YakSSA（HIR 指令集） | `ssa.Program`；HIR 指令（BinOp/Call/Phi/If/Loop/Field/...）；寄存器在支配边界插 Phi，内存槽不插 Phi | 高层值关系、跨语言分析生态；`ssamachine` 副表保留被 SSA 折叠的 load/store 与栈帧 | `lowir2ssa.Convert`；只有汇编 call 生成 SSA Call；不推断签名 | `lift --mode ssair`；`ssairtext.FormatProgram/Parse`；`*ssa.Program` 公开 |
| source | C 文本；`ssa2source.Render` → `csource.RenderSSA` | 结构化、变量命名、类型与数据外置 | 只处理可约简 CFG；不产生 goto/phi | `lift --mode source`、`source`；`--code-only`/`--data external` |

关键证据：

- `core/lowir.go:1-8`：LowIR 是具体值，不是接口；所有 parser 产出相同的 Function/Block/Instruction 形状。
- `core/lowir.go:72-82`：`Instruction` 只有 `Address`，没有 size/bytes。
- `docs/lowir.md`：13 个架构 parser；“Instruction.Address 记录对应的机器指令地址”；一个机器指令可产生多个 LowIR 指令。
- `core/lowir2ssa/mergephi.go:13-20`：寄存器在支配边界插 Phi；`docs/ssa.md`：内存槽不插 Phi。
- `core/ssa2source/render.go:1-14`：C 是唯一 source 渲染目标。
- `core/ssamachine/machine.go:1-9`：机器副表，让 SSA 保持机器无关。

### 3.2 zword 的层

| 层 | 表示 | 职责 | 独立使用 |
|---|---|---|---|
| graph | `analysis::FunctionGraph` / `InstructionRecord`，含原始字节与解码记录 | 代码发现与可达图 | `analyze`、`sweep-*` |
| IR | `ir::FunctionIr{schema, entry, status, blocks}`；`InstructionIr{address, size, bytes, status, effects}` | 语义效果、按架构 lifter、字节证据 | `read-semantic-document ir`；`decompile-id` |
| SSA | `ssa::FunctionSsa{schema, entry, status, blocks, definitions, issues}`；`build_ssa(ir)` | IR→SSA 绑定、变量定义、状态 | `read-semantic-document ssa` |
| HIR | `decompile::hir::Function{insns, blocks, values, vars, origins, assumptions, issues}` | 剪枝 SSA、结构化控制流、来源表 | `read-semantic-document hir`；`read-decompilation` |
| 伪代码 | `decompile` 渲染器 + `provenance.rs` 逐行 token | C 文本与逐行 provenance | `read-decompilation` |

关键证据：

- `src/ir.rs:2911-2920`：`InstructionIr` 带 `bytes`（hex）与 `size`。
- `src/ssa.rs:150-159`：`FunctionSsa` 是独立结构；`build_ssa(ir)`。
- `src/decompile/hir.rs:1-8`：HIR 是“pruned SSA form”；每个值记录来自哪些指令、是 derived/assumed/unknown。
- `src/decompile/origin.rs:316-325`：`Basis` = Observed / Derived / Assumed / Unknown。
- `src/decomp_store.rs:390-399`：IR、SSA、HIR 都作为 derived document 落库；`read-semantic-document` 按 artifact ID 分页回读。
- 状态枚举：`AnalysisStatus{Complete, Partial}`；`LiftStatus{Exact, Partial, Opaque}`；`SsaStatus{Complete, Partial, Unsupported, Failed}`；HIR `Status{Complete, Partial, Unsupported, Failed}`。

### 3.3 逐项对比

| 维度 | reify | zword | 判定 |
|---|---|---|---|
| 层数 | ASM + LowIR + YakSSA（HIR 指令集）+ source；3 个表示层 | graph + IR + SSA + HIR + 伪代码；4 个 IR/表示层 | **zword 更多** |
| 机器层边界 | LowIR 具体结构、统一 opcode、显式效果；13 parser | IR 是语义效果层，但 opcode/Value 含架构专有变体（Aarch64*/Arm32*/X86*） | **reify 更干净** |
| 架构中立性（机器层） | 小 opcode 集 + Frame/Registers/Canary 模型；加架构只写 parser | IR 枚举含架构专有 op；加架构要动 IR/HIR 变体 | **reify 更好** |
| 高层 SSA 复用 | YakSSA 与语言/分析生态共用；可被 ssaapi 消费 | SSA/HIR 面向 native，伪代码前端另有一套 | **reify 更通用** |
| 独立 SSA 与 HIR | 没有独立 HIR；结构化在 `ssa2source` | IR→SSA→HIR 三段，HIR 是剪枝 SSA | **zword 更细** |
| 每层独立寻址/落库 | 每层有 CLI 模式与文本；只有 SSA 有 ssadb；LowIR 不落库 | IR/SSA/HIR/伪代码都按 artifact ID 落库、可离线回读 | **zword 更好** |
| 源字节证据 | LowIR 只有 Address；SSA 不设 range；字节只在 ASM 文本 | IR 存 bytes/size；HIR 存 Insn address/size + origin 表；伪代码逐行 token | **zword 明显更好** |
| 部分恢复/状态 | diagnostics、Incomplete、opaque 值；无每层状态枚举 | 每层都有 Complete/Partial/Unsupported/Failed 或 Exact/Partial/Opaque | **zword 更好** |
| 增量/断点续跑 | 无 store、无 claim；每次重算 | per-function 文档 + resume + 多进程 claim | **zword 更好** |
| 内存 SSA | 内存槽是变量，不插 Phi | HIR 的 `MemId` 是值，可 Phi | **zword 更好** |
| 前端扩展 | 13 个 native parser；Java 独立后端 | native + CIL/DEX/JVM/WASM + 固件/Apple | **zword 更宽** |
| 文本往返 | LowIR 与 SSAIR 都能 Parse/Format | IR/SSA/HIR 是 JSON，按 pin 读；文本是伪代码 | **持平**（reify 的正向往返更实用） |
| 诊断 | diagnostics + coverage + incomplete | 每层 issues/assumptions + partial reasons | **zword 更结构** |

### 3.4 结论：哪几点我们确实更好，哪几点 zword 更好

我们确实更好的 4 点：

1. **LowIR 的边界质量**。它是具体结构、统一 opcode、显式寄存器/内存/效果。`core/lowir.go` 的注释和 `docs/lowir.md` 都明确“所有 parser 产出相同形状”。zword 的 IR 把 AArch64/X86/ARM32 专有 op 放进同一个 `Value`/`Effect` 枚举，边界更模糊。
2. **加架构的扩展点更小**。reify 加一个架构是新增 parser，LowIR 以上不动；13 个 parser 已经验证。zword 加架构要同时扩 IR/HIR 的架构变体。
3. **SSA 层与平台共用**。YakSSA 是跨语言、跨分析工具的 IR；`ssamachine` 把机器事实放在副表，主 SSA 保持机器无关。zword 的 SSA/HIR 是 native 专用。
4. **每层都能单独跑、单独读文本**。`lift --mode asm|lowir|ssair|source`；LowIR 与 SSAIR 都有 Parse/Format；层是公开 Go 包，可被外部代码直接引用。

zword 更好的 5 点：

1. **层数更多，且每层都落库**。IR、SSA、HIR、伪代码都有 artifact ID，`read-semantic-document` 可按 pin 回读。reify 只有 SSA 有 ssadb 路径，LowIR/ASM 不落库。
2. **源字节证据贯穿每层**。IR 的 `InstructionIr.bytes`、HIR 的 `Insn.address/size` + `OriginTable`、伪代码的逐行 token。reify 的 LowIR 只有地址，SSA 不设 range。
3. **部分恢复是状态，不是错误字符串**。zword 每层有 Complete/Partial/Unsupported/Failed 或 Exact/Partial/Opaque；reify 只有 diagnostics 和 Incomplete。
4. **有独立 HIR**。zword 的 SSA 与 HIR 分开：SSA 是 IR→SSA 的绑定，HIR 是剪枝 SSA + 结构化 + origin。reify 把结构化放在渲染器，SSA 之后没有可落库的中间层。
5. **内存是 SSA 的一等值**。zword 的 `MemId` 可 Phi；reify 的内存槽不插 Phi，别名与跨路径内存事实更弱。

持平的 2 点：

- 都把机器层与高层分开；都有架构前端与统一高层表示。
- 都有文本形式与诊断；reify 的文本可正向往返，zword 的文本是渲染结果、靠 pin 保证可重放。

因此，“我们的分层 IR 比 zword 更好”只在 **LowIR 边界、架构扩展点、SSA 通用性、层可独立调用** 这四点上成立；在 **层数、每层落库、字节证据、部分恢复状态、内存 SSA** 上 zword 更好。把“层数多”当作我们的优势是不成立的。

## 4. 正确性（第一轮 a15d967，本轮未复测）

样本：`/usr/bin/git` 的 20 个函数起点。3 个 reify 调用在 180 s 超时，计为失败。

### 4.1 `gcc -fsyntax-only`

口径：zword 加 7 行前置声明，reify 自带头文件；`gcc -fsyntax-only -w -std=gnu89`。

| 结果 | 数量 |
|---|---:|
| 两边都通过 | 7 |
| 仅 reify 通过 | 1 |
| 仅 zword 通过 | 1 |
| 两边都失败 | 11 |
| reify 超时 | 3 |

reify 自身通过 8/20，zword 自身通过 8/20。典型错误：

- reify：`conflicting types for 'strdup'`、`invalid operands to binary - (have 'uint64_t' and 'uint8_t *')`。
- zword：`'rsp' undeclared`、`expected expression before '?' token`。

输出体积（同一 20 函数）：

| 口径 | reify 默认 | reify `--data external` | zword |
|---|---:|---:|---:|
| 中位字节 | 3,333,518 | 11,344 | 2,069 |
| 最大字节 | 3,334,532 | 917,287 | 117,754 |

新构建默认外置大初始化器；本轮 tmux main 的 `--code-only` 是 466 KB，默认 source 556 KB。是否改变 20 函数编译率，未复测。

### 4.2 结构体与边界

| 项 | 结果 |
|---|---|
| reify structs ls | 26 个结构，148 个字段 |
| reify structs git | 0 |
| zword 20 个 git 函数内 | 29 个 `struct s_<addr>_<n>`，115 个字段 |
| 边界 Jaccard ls/git/node | 0.9941 / 0.9977 / 0.9456 |

### 4.3 谁在哪些维度更强

| 维度 | 更强 | 依据 |
|---|---|---|
| 冷启动、内存 | zword | 8.9–52.4x，RSS 4–6x |
| 全量反编译 | zword | 20.6–100.3x |
| 单函数最坏值 | zword | 290 ms vs 5.04 s；但 reify 赢 4/10 小函数 |
| 函数枚举 | reify | 5/6 样本更快，无分页进程开销（第一轮） |
| 字符串全量 | 各有胜负 | 第一轮：≤5 MB reify 快，node zword RSS 低 |
| xref | zword | 第一轮：1.2–6.2x，多认立即数地址 |
| 伪 C 可编译率 | 平手 | 各 8/20 |
| 分层 IR 边界 | reify | LowIR 统一 opcode、13 parser |
| 每层落库/证据 | zword | IR/SSA/HIR + bytes/origin |

## 5. 第一轮其余指标（a15d967，未复测）

以下数据来自第一轮 `a15d967`，本轮未重跑。保留是为了完整，不要与 §2 的新数字混用。

- 函数枚举（node）：reify 6.41 s / 68,804；zword 6.02 s / 72,267（565 页）。RSS 235.1 / 78.8 MiB。
- 字符串全量（node）：reify 9.09 s / 1,037.6 MiB；zword 7.34 s / 41.9 MiB。小样本 reify 快 1.2–2.5 倍。
- 单字符串查询（node）：reify 4.24 s；zword 31 ms。
- xref（node main）：reify 15.32 s / 1,084.7 MiB；zword 2.47 s / 135.5 MiB。
- zword store（全量后）：ls 0.71 MB、curl 0.74 MB、tmux 6.15 MB、git 21.9 MB、ffmpeg 1.71 MB、node 186.2 MB；reify 0 B。

## 6. 观察与解释

### 6.1 单函数修复了，批量没修

`aeddb4d` 把聚焦 source 改成单 batch，并复用 decoded counts；`source --address` 从分钟级降到 0.32–0.38 s。批量 `LiftStream` 仍走原来的多 batch 管线：git 1,373.7 s，和第一轮 1,445.8 s 基本一致。全量差距不是进程启动，是引擎 batch 的每函数成本。

### 6.2 tmux/ffmpeg main 仍是长尾

两者都正常返回，但 5.04 s / 4.28 s。它们不是最大的函数（8.6 KB / 13.4 KB），说明成本由控制流或 pass 触发，而不是字节数。下一步应 profile 这两个函数，确认是 fallback、结构化还是 SSA pass。

### 6.3 冷 store 让小函数上 zword 更慢

zword 每次 `decompile` 用空 store，要导入镜像并建索引；小函数上这笔固定成本占主导。git main 115 B：reify 84 ms，zword 290 ms。大函数上 zword 的索引成本被摊薄，5–25 倍领先。

### 6.4 输出体积不可直接比

reify 的 `--json` 信封包含 source、函数元数据、诊断；zword 的 `--text` 只有伪代码。要按同一口径比，需取 reify 的 `.source` 字段并用 zword 的 TSV 第 3 列解码。第一轮的结论仍然成立：reify 内联数据时体积大 25–49%；默认外置后差距缩小。

## 7. 复现

完整数据：

- `/mnt/data/scan-outputs/zword-vs-reify-20261210-0830/`
  - `harness/bench2.py`：冷启动/单函数/全量
  - `harness/runmeas.c`：RSS 启动器
  - `harness/decomp-all/`：reify 引擎批量入口
  - `raw/results.tsv`：全部逐次测量
  - `raw/summary.json`：中位数汇总
  - `samples.sha256`：样本哈希
- 仓库内副本：`tmp/bench/round2/`（`cmds.tsv`、`results.tsv`、`summary.json`、`samples.sha256`）
- 第一轮：`/mnt/data/scan-outputs/zword-vs-reify-20261210-0030/`

## 8. 限制

- 全量 reify 每二进制 1 次，不是 3 次中位；zword 是 3 次。
- reify 全量用引擎 harness，不是 CLI；CLI 没有“反编译全部”命令。
- 单函数输出体积口径不同（JSON 信封 vs text）。
- 正确性、字符串、xref、store 未在本轮复测，仍是 a15d967 数据。
- 测量期间有其它 pi 进程，load 2–7。
- 没有清页缓存。
