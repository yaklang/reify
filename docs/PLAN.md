# 计划与现状

更新：2026-12-07。架构已按“只做编排”修正，本文记录落地结果和剩余工作。

## 目录结构

```text
reify/
├── cmd/reify/                 CLI 入口，只接信号与流
├── internal/
│   ├── cli/                   参数解析、文本渲染、退出码
│   ├── mcp/                   stdio JSON-RPC server，5 个工具
│   ├── service/               识别、分派、limit、detail、错误
│   ├── detect/                魔数、ZIP 中央目录、目录有界探测
│   └── backend/
│       ├── native/            yaklang reify 适配 + 结构恢复粘合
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
| `disasm <path>` | native 文件 | 汇编 | 同上 |
| `java <jar|class|dir>` | Java 输入 | 类/方法表；`--source` 单类源码 | 同上 + `class_not_found` |
| `mcp` | stdio | JSON-RPC | 0/1/2/5 |

公共参数：`--json`、`--detail`、`--save`、`--deterministic`、`--timeout`。
native 参数：`--format`、`--max-symbols`、`--func`、`--address`、`--size`、
`--asm-syntax`。结构参数：`--min-fields`、`--max-structs`、`--struct`、`--offset`。
Java 参数：`--class`、`--source`、`--max-classes`、`--offset`、`--verbose`。

## 复用方式

当前 `go.mod`：

```go
module github.com/wlingze/reify
go 1.25.0

require (
    github.com/yaklang/javajive v1.0.0
    github.com/yaklang/yaklang v0.0.0-00010101000000-000000000000
)

replace github.com/yaklang/yaklang => /home/wlz/Developer/yaklang-workspace/feature-reify-struct-recover
replace github.com/yaklang/javajive => /home/wlz/Developer/work/javajive
replace github.com/mattn/go-sqlite3 => github.com/yaklang/go-sqlite3 v0.0.2
```

版本风险：

- yaklang 没有可用于 reify 的 tag；固定 worktree 是唯一可复现的办法。该 worktree
  必须包含 `core/structrecover`（主 worktree 还没有）。
- `replace` 是绝对路径，换机器必须改；CI 要 checkout 两个仓库后生成。
- 依赖模块的 `replace` 会被忽略，所以 sqlite3 的 fork 必须在本模块重复。
- yaklang 只保证 `common/yak/reify` 的公开 API；内部包升级可能改签名。
- 升级后必须重跑 `go test ./...` 和 `data/collect` 的两条端到端。

## 抽包顺序（后续）

1. **已可独立**：`core`、`loader`、`loader/fileformat/*`、`loader/arch/*`、
   `loader/language`、`core/asm2lowir`、`core/lowirtext`、`core/symbol`。
   它们只依赖 stdlib + `golang.org/x/arch`。抽成 `reify-native-loader`。
2. **先拆 SSA 核心**：`common/yak/ssa` 把 IR、MemFacts、ssadb 与 yaklang 的
   utils/grpc/日志拆开。当前 `structrecover` 通过它带进 74 个 yaklang 包。
3. **再迁结构恢复**：`core/structrecover` + `core/lowir2ssa` + `core/ssa2source`。
   这三块共享 `ssa.Program`，必须一起迁。
4. **最后迁 javajive 适配**：javajive 本身已独立，无需拆。

## 与 yaklang CLI 的兼容

- `detect` 对应 `inspect`，但多了 `symbols`/`functions` 摘要。
- `lift --mode *` 的文本输出保持同义；JSON 改成统一 envelope，字段名尽量对齐
  上游（`structs`/`stack`/`diagnostics`/`stats`）。
- `structs` 是新增命令。上游把结构表并进 `lift`，列名和顺序保持一致：
  `STRUCT SIZE FIELDS MEMBERS HITS CONFIDENCE`。
- `disasm` 等价于上游 `lift --mode asm`。
- 上游的 `loaders`、`parsers`、`check`、`strings`、`save`、`audit` 暂未封装；
  需要时再加子命令，不改变现有命令语义。

## 已交付

- CLI 五个子命令 + `mcp` + `version`。
- MCP 五个工具，实测 `initialize`/`tools/list`/`tools/call`。
- 公开 facade 和统一 schema。
- 结构恢复：`/bin/ls` 27 个结构、337 个栈变量。
- Java：jd-gui 1,606 类；单类源码。
- 双语 README、AI-native/支持矩阵/架构/盘点/分发/发布/验证文档。
- 数据 schema、索引、采集脚本、构建矩阵脚本、install 脚本、release workflow。
- Go 测试（见 VERIFICATION）。

## 剩余工作

| 项 | 优先级 | 规模 | 说明 |
| --- | --- | --- | --- |
| 持久索引 + 按需展开 | 高 | M | 先缓存 detect/函数表；`structs` 仍全量恢复 |
| xref / 调用图 | 高 | M | 从 SSA call 指令生成，按函数/地址查询 |
| cursor 分页 | 中 | S | 当前只有 offset+limit |
| DWARF 结构恢复 | 中 | M | 后端目前只加载 DWARF，不消费 |
| PDB / CIL | 低 | L | 需要新后端 |
| 32 位/PE/Mach-O 真实样本 | 高 | S | 只差样本与数据记录 |
| 结构恢复性能 | 高 | M | `/bin/ls` 恢复约 4.5 分钟，GC 占大头 |
| 差分对比 | 低 | M | 两个报告按 ID 对齐 |
| `save` 到 ssadb | 低 | S | 上游已有，加子命令即可 |

## 风险

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| yaklang worktree 漂移 | 输出变化、编译失败 | 固定 commit；数据记录写 commit；升级跑回归 |
| cgo / PCRE2 | 交叉编译和“纯 Go”承诺 | 发布用 native runner；文档明确边界；静态 Linux 产物 |
| 单二进制体积 43–59 MiB | 下载/冷启动 | `-trimpath -s -w`；评估 `irify_exclude` 裁剪；不引额外依赖 |
| 结构恢复耗时/内存 | 大样本超时或 OOM | 默认 10m 超时；数据里记录 timeout；后续做索引/增量 |
| 依赖 74 个 yaklang 包 | 抽包成本高 | 先拆 `common/yak/ssa` 的核心 IR |
| Java 反编译质量 | Kotlin/Scala 语义丢失 | 支持矩阵标“部分”；单类源码可回退到字节码列表 |
