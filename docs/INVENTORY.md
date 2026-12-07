# 盘点：yaklang reify 与 javajive

盘点对象（只读）：

- yaklang: `/home/wlz/Developer/yaklang-workspace/feature-reify-struct-recover`
  HEAD `7badc08ccf`（2026-12-07），`common/yak/reify` 约 3.0 MiB、264 个 Go 文件。
- javajive: `/home/wlz/Developer/work/javajive` HEAD `8bb00142`（2026-09-20），
  版本 `0.4.0`。

选择该 yaklang worktree 的原因：`core/structrecover` 和“结构恢复并入 lift”只在这里，
主 worktree `test-codescan-scan-hotspot-baseline` 还没有这些提交。

本仓库只接入口：下表的 loader、SSA、结构恢复、反编译都由 yaklang reify 或
javajive 实现；`reify` 不复制算法。

## 能力矩阵

| 能力 | 包与关键入口 | yaklang CLI | 本仓库入口 | 可独立程度 |
| --- | --- | --- | --- | --- |
| 二进制加载 | `loader.Default`、`loader/catalog.go`、`loader/fileformat/{elf,pe,macho,coff,unixar,mz}`、`core.NewByteReader`、`core.CheckFormat` | `loaders`、`check`、`inspect` | `detect` | 高。`loader` 只依赖 reify core + 7 个 `golang.org/x/arch` 包 |
| ELF | `loader/fileformat/elf.Loader.Load` | `inspect` | `detect` | 高 |
| PE / PE32+ | `loader/fileformat/pe.Loader.Load`、`parsePEExports` | `inspect` | `detect` | 高 |
| Mach-O / fat | `loader/fileformat/macho.Loader.Load` | `inspect` | `detect` | 高 |
| COFF 对象 | `loader/fileformat/coff.Loader.Load` | `inspect` | `detect` | 高 |
| ar 归档 | `loader/fileformat/unixar` | `inspect` | `detect` | 高 |
| MZ / COM | `loader/fileformat/mz` | `inspect` | `detect` | 高 |
| 符号表 | `core.Image.Symbols`、`loader/fileformat/*` 的符号读取 | `inspect --json` | `detect.symbols` | 高 |
| DWARF | `core.DwarfFromSections`、各 loader 调用 `file.DWARF()`；结果放在 `Artifact.DWARF` | 无专门命令 | 未暴露 | 中。能加载，但结构恢复不读 DWARF，只有内部字段 |
| PDB / CodeView | 无实现 | 无 | 无 | 不支持 |
| `.eh_frame` | `loader/arch/internal/ehframe.Entries`，用于函数边界提示 | 隐式 | `lift` 隐式 | 中。只在边界发现里用 |
| 导出表 | PE `parsePEExports`；ELF 动态符号 | `inspect` | `detect.symbols` | 高 |
| strip 后启发式 | `loader/language/golang`（pclntab）、`loader/language/rust`（demangle）、`loader/arch/*/boundaries.go` | `inspect`、`lift` | `detect`、`lift` | 中高。Go/Rust 好，C 靠扫描 |
| 函数边界 | `reify.Lift` → `asm2lowir.Parse` → `loader/arch/*/boundaries.go` | `lift` | `lift`、`disasm` | 高，依赖 reify |
| 反汇编 | `core/asm2lowir.Disassemble` | `lift --mode asm` | `disasm` | 高 |
| LowIR | `core/asm2lowir.Parse`、`core/lowirtext.Format` | `lift --mode lowir` | `lift --mode lowir` | 高 |
| SSA | `core/lowir2ssa.Convert`、`reify.Lift` | `lift --mode ssair` | `lift --mode ssair` | 中。依赖 `common/yak/ssa` |
| 伪 C | `core/ssa2source.Render`、`csource` | `lift --mode source` | `lift --mode source` | 中 |
| 结构体恢复 | `core/structrecover.RecoverDetailed`、`HeuristicNamer`、`RenderC` | **已并入 `lift`**，无独立 `structs` 命令；`--no-structs` 可关 | `structs` | 中。公开 API 可调，粘合在 `cmd/reify/structreport.go` 的 `package main` |
| 栈布局 | `core/structrecover.buildStack`、`StackVar` | `lift --json` 的 `stack` | `structs.stack` | 中 |
| 跨函数结构证据 | `structrecover` 的参数/调用/全局合并 | 隐式 | `structs` | 中 |
| PASS 注册 | `core/lowir2ssa/pass.Register/All/Apply`（10 个）；`core/ssa2source/pass.Register`（7 个） | `--lowir-pass`、`--ssa-pass` | 未暴露 | 中。注册表可 import，但没有列表命令 |
| 字符串 | `core.Artifact.StringAt`、`loader/language` 的字符串模型 | `strings --at` | 未暴露 | 高 |
| 重定位 / GOT | `core.Image.Relocations`、`Artifact.Hints` | `inspect --json` | `detect` 部分 | 高 |
| 保存到 ssadb | `reify.Save`、`ssa.ProgramCache` | `save` | 未暴露 | 中 |
| 调用图 / xref | 无独立实现；SSA 里有 call 指令 | 无 | 上游未实现 | 低 |
| 差异对比 | 无 | 无 | 上游未实现 | 无 |

### PASS 名称

LowIR（`core/lowir2ssa/pass/pass.go`）：

`remove-canary`、`clean-runtime-cfg`、`fold-constants`、`duplicate-return-blocks`、
`remove-stackframe`、`fold-return-tails`、`split-select`、`drop-unreachable-blocks`、
`reverse-postorder`、`drop-dead-flags`。

SSA（`core/ssa2source/pass/apply.go`）：

`apply-function-define`、`infer-types`、`trim-internal-calls`、`mark-void-returns`、
`refine-return-types`、`simplify-partial-writes`、`redefine-type-value`。

## 依赖重量

以 `go list -deps` 统计（含 stdlib）：

| 包 | 总包数 | yaklang 非 reify 包 | 第三方包 |
| --- | --- | --- | --- |
| `common/yak/reify` | 666 | 75 | 282 |
| `core` | 68 | 0 | 0 |
| `loader` | 125 | 0 | 7（全部是 `golang.org/x/arch/*`） |
| `core/asm2lowir` | 69 | 0 | 0 |
| `core/lowir2ssa` | 612 | 75 | 275 |
| `core/ssa2source` | 613 | 74 | 275 |
| `core/structrecover` | 606 | 74 | 275 |
| `core/symbol` | 2 | 0 | 0 |
| `loader/language` | 87 | 0 | 0 |

结论（只用于评估依赖重量，不是本仓库的迁移计划）：

- 加载、反汇编、LowIR 三层几乎自包含。若上游要拆包，可先看 `core`、`loader`、
  `core/asm2lowir`、`core/symbol`、`loader/language`。
- 结构恢复和 SSA 绑在 `common/yak/ssa`。`ssa` 又带进 `common/yakgrpc/ypb`、
  `common/third_party/utls`、`common/utils/memedit` 等 75 个包。上游拆包必须先拆
  “SSA 核心 IR + MemFacts” 与 utils/grpc，这一步不在本仓库范围。
- `common/utils/memedit` 依赖 `go-pcre2-lite`（内嵌 PCRE2 C 源码），因此构建
  需要 cgo。`irify_exclude` 只裁其他语言前端，不裁这条链。

## javajive 盘点

| 能力 | 入口 | CLI | 备注 |
| --- | --- | --- | --- |
| .class 解析 | `javajive.ParseClass`、`classparser.Parse` | `classinfo` | 纯 Go，无 JDK |
| 单类反编译 | `javajive.Decompile`、`DecompileWithOptions` | `decompile` | 输出 Java 源码 |
| 归档反编译 | `javajive.DecompileArchive`、`classparser/jarwar.AutoDecompile` | `decompile` | jar/war/zip |
| 归档枚举 | `classparser.NewJarFSFromLocal` | 内部 | 本仓库直接用 `archive/zip` 枚举，避免复制 |
| 序列化 | `javajive.ParseSerialized` 等 | `serial` | 本仓库未接 |
| 版本 | `javajive.Version` = `0.4.0` | `version` | - |

javajive 只依赖标准库和 8 个轻量第三方包，独立程度高。

## 本仓库的适配点

1. `internal/backend/native` 调 `reify.Inspect` / `reify.Lift`。
2. 结构恢复结果的后端调用与字段映射，约 40 行：调用公开的
   `structrecover.RecoverDetailed`，再把 `Struct`/`Field`/`StackVar` 映射到 schema。
   恢复算法、启发式命名和跨函数合并都在 yaklang reify。
3. `internal/backend/java` 用 `archive/zip` 枚举 `.class`，再用
   `javajive.ParseClass` + `classparser.AddVerboseAndType` 取名字/描述符/标志。
   `Parse` 只填常量池索引，不调 `AddVerboseAndType` 时成员名是空串。
4. `internal/service` 统一做类型探测、超时、limit、offset、detail、ID 和错误码。

## 未接入 / 未验证

- PDB、CIL/.NET、APK/DEX：后端没有实现，明确不支持。
- DWARF 结构恢复：后端不读，未验证。
- 调用图、xref、diff、增量缓存：未实现。
- Windows / macOS 二进制：代码路径存在，但本机只实测 Linux ELF 与 JVM 归档。
- 32 位、16 位、ARM、RISC-V：loader/parser 有实现和上游测试，本仓库未跑真实样本。
