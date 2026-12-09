# 计划与现状

更新：2026-12-09。架构已按“只做编排”修正，本文记录落地结果和剩余工作。

## 目录结构

```text
reify/
├── cmd/reify/                 CLI 入口，只接信号与流
├── internal/
│   ├── cli/                   参数解析、文本渲染、退出码
│   ├── mcp/                   stdio JSON-RPC server，18 个数据工具
│   ├── service/               识别、分派、limit、detail、错误
│   ├── detect/                魔数、ZIP 中央目录、目录有界探测
│   └── backend/
│       ├── native/            yaklang reify 适配（只调用，恢复算法在后端）
│       └── java/              javajive 适配 + 归档枚举
├── schema/schema.go           公开统一 envelope
├── reify.go                   公开 facade（Detect/Structs/Lift/Disasm/Java）
├── skills/reify/SKILL.md      agent 使用说明
├── docs/                      架构、盘点、AI-native、支持矩阵、分发、发布、验证
├── data/                      index.json、schema.json、reports/
├── scripts/                   collect-binary-data.sh、build-matrix.sh、install.sh
├── testdata/                  Go 测试夹具与期望输出
├── .github/workflows/         release.yml
├── assets/                    架构图/徽章
├── README.md / README.zh-CN.md
└── LICENSE
```

## 命令清单

| 命令 | 输入 | 输出 | 退出码 |
| --- | --- | --- | --- |
| `detect <path>` | 文件或目录 | 格式、架构、语言、符号/函数摘要（`--json`） | 0/2/3/4/5/6 |
| `structs <path>` | native 文件 | `STRUCT SIZE FIELDS MEMBERS HITS CONFIDENCE` 表；JSON 含 `structs`/`stack` | 同上 |
| `lift <path> --mode X` | native 文件 | asm/lowir/ssair/source/all 文本；JSON 分段 | 同上 |
| `source <path> --func F` | native 文件 | 单函数伪 C（`lift --mode source` 别名） | 同上 |
| `symbols <path>` | native 文件 | 符号表与 demangle 名称 | 同上 |
| `disasm <path>` | native 文件 | 汇编 | 同上 |
| `functions <path>` | native 文件 | 函数边界表（symbol/eh_frame/scan） | 同上 |
| `sections <path>` | native 文件 | 段表（vaddr/offset/flags/executable） | 同上 |
| `xref <path> --address A` | native 文件 | 指令、重定位、GOT/PLT、数据指针引用 | 同上 |
| `explain <path> --addr A` | native 文件 | 函数、节、符号、xrefs、反汇编合并 | 同上 |
| `extract <path> --addr A --kind K` | native 文件 | 按类型解码一个值 | 同上 |
| `constants <path> --value V --kind K` | native 文件 | 常量搜索 | 同上 |
| `relocs <path>` | native 文件 | 重定位表 | 同上 |
| `dynamic <path>` | native 文件 | 动态依赖与动态符号 | 同上 |
| `strings <path>` | native 文件 | 字符串池 | 同上 |
| `dump <path>` | native 文件 | 段/范围十六进制与 ASCII | 同上 |
| `addr2line <path> --addr A` | native 文件 | DWARF 文件+行号 | 同上 |
| `java <jar|class|dir>` | Java 输入 | 类/方法表；`--source` 单类源码 | 同上 + `class_not_found` |
| `mcp` | stdio | JSON-RPC | 0/1/2/5 |

公共参数：`--json`、`--detail`、`--save`、`--deterministic`、`--timeout`、
`--fields`、`--filter`、`--format json|table|text`、`--sort`、`--jq`。
native 参数：`--loader`、`--max-symbols`、`--symbols-offset`、`--func`、
`--address`、`--size`、`--asm-syntax`、`--section`、`--callers`、`--callees`、
`--class-scope`、`--class-scope-limit`、`--strict-boundary`、`--data`。
functions：`--filter`、`--limit`、`--offset`。sections：`--name`、`--exec`。
extract：`--addr`、`--kind`、`--size`、`--max-bytes`、`--endian`、
`--file-offset`。结构参数：`--min-fields`、`--max-structs`、`--struct`、`--offset`。
Java 参数：`--class`、`--source`、`--max-classes`、`--offset`、`--verbose`。

## 复用方式

当前 `go.mod`：

```go
module github.com/yaklang/reify
go 1.25.0

require (
    github.com/yaklang/javajive v1.3.1
    github.com/yaklang/yaklang v0.0.0-20261209075842-59afbba890e6
)

replace github.com/mattn/go-sqlite3 => github.com/yaklang/go-sqlite3 v0.0.2
```

版本风险：

- yaklang 最新 tag `v1.4.9-beta10` 还没有 `core/structrecover`；当前固定到
  `feature/reify/struct-recover` 的提交 `59afbba890e6`。等 tag 包含该包后改为 tag。
- javajive 固定到最新 tag `v1.3.1`。
- 依赖模块的 `replace` 会被忽略，所以 sqlite3 的 fork 必须在本模块重复。
- 除 sqlite3 外没有本地 `replace`；`go install` 可以直接解析公开 commit。
- yaklang 只保证 `common/yak/reify` 的公开 API；内部包升级可能改签名。
- 本仓库只调用这些公开 API；不复制、不迁移后端实现。
- 升级后必须重跑 `go test ./...` 和 `data/collect` 的两条端到端。

## 范围边界（不做）

- 不实现 ELF/PE/Mach-O/COFF/ar 解析器、反汇编器、SSA、结构恢复或伪 C。
- 不把 `core/structrecover`、`core/lowir2ssa`、`core/ssa2source` 迁入本仓库。
- 不修恢复准确性、语言支持深度或 Java 反编译质量；这些问题属于后端。
- xref 由 yaklang `core/xref` 实现，本仓库只做入口转发；不补完整调用图、
  PDB、CIL 或 diff；上游没有的能力不在本仓库造。
- 数据提取由 yaklang `reify.Extract` 实现，本仓库只做入口与 MCP schema。
- 本仓库只做入口、schema、数据、安装与分发。

## 与 yaklang CLI 的兼容

- `detect` 对应 `inspect`，但多了 `symbols`/`functions` 摘要。
- `lift --mode *` 的文本输出保持同义；JSON 改成统一 envelope，字段名尽量对齐
  上游（`structs`/`stack`/`diagnostics`/`stats`）。
- `structs` 是新增入口命令。上游把结构恢复并进 `lift`；本仓库只把后端的
  `structs`/`stack` 结果单独暴露，列名和顺序保持一致：
  `STRUCT SIZE FIELDS MEMBERS HITS CONFIDENCE`。
- `disasm` 等价于上游 `lift --mode asm`。
- 上游的 `loaders`、`parsers`、`check`、`strings`、`save`、`audit` 不在本仓库
  封装范围；`strings --at` 的能力由 `extract --kind string_c` 覆盖。

## 已交付

- CLI 18 个数据子命令 + `mcp` + `version` + `help`。
- MCP 18 个数据工具，实测 `initialize`/`tools/list`/`tools/call`。
- 公开 facade 和统一 schema。
- 后端结构恢复入口：`/bin/ls` 27 个结构、337 个栈变量。
- 后端 Java 反编译入口：jd-gui 1,606 类；单类源码。
- 双语 README、AI-native/支持矩阵/架构/盘点/分发/发布/验证文档。
- 数据 schema、索引、采集脚本、构建矩阵脚本、install 脚本、release workflow。
- Go 测试（见 VERIFICATION）。

## 剩余工作（只做入口、数据、文档）

| 项 | 优先级 | 规模 | 说明 |
| --- | --- | --- | --- |
| 样本补全 | 高 | S | PE、Mach-O、ELF32、ar 真实样本；只补数据，不改后端 |
| 发布产物验证 | 高 | S | darwin、windows/arm64 没有本地工具链，保持 `unverified` |
| 文档与 data 一致性 | 中 | S | 新增样本后重跑 schema，更新 README 数字 |
| 大样本超时提示 | 中 | S | 保留 `timeout` 记录；算法优化属于后端 |

## 风险

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| yaklang worktree 漂移 | 输出变化、编译失败 | 固定 commit；数据记录写 commit；升级跑回归 |
| cgo / PCRE2 | 交叉编译和“纯 Go”承诺 | 发布用 native runner；文档明确边界；静态 Linux 产物 |
| 单二进制体积 40–43 MB | 下载/冷启动 | `-trimpath -s -w`；评估 `irify_exclude` 裁剪；不引额外依赖 |
| 结构恢复耗时/内存 | 大样本超时或 OOM | 入口记录 timeout 并写清限制；优化属于后端 |
| 依赖 74 个 yaklang 包 | 体积与升级成本 | 不抽包；固定 commit/tag；只依赖公开 API |
| Java 反编译质量 | Kotlin/Scala 语义丢失 | 支持矩阵标“部分”；质量归 javajive |
