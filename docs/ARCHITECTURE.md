# 架构

## 定位

独立 `reify` 仓库现在是**入口薄层**，不再持有解析器或后端实现。它负责：

1. 提供全部 31 个 CLI 子命令和输出投影（`internal/projection`）。
2. 通过 `internal/mcp` 暴露统一的 4 个 MCP 工具（3 种传输）。
3. 保留 `schema/` 类型别名兼容层，使导入路径 `github.com/yaklang/reify/schema` 不变。
4. 通过 `skills/reify` 提供渐进式 Skill 文档。

真正的识别、编排、后端与持久化实现在 Yaklang 共享层：

```text
github.com/yaklang/yaklang/common/yak/binary/
├── schema/    # 统一 JSON 信封与整形函数（仅标准库）
├── detect/    # 多格式魔数识别（仅 schema + 标准库）
└── service/   # 统一编排、Java、project、4 工具核心契约
```

`service` 只依赖 `binary/schema`、`binary/detect`、`common/yak/reify`
（含 `core/...` 与 `project`）、`github.com/yaklang/javajive` 和标准库。
`schema`/`detect`/`service` 均不 import `common/yak/ssaapi` 或 `common/ai`。

## 能力归属

| 能力 | 实现方 | 本仓库职责 |
| --- | --- | --- |
| ELF/PE/Mach-O/COFF/ar/MZ/raw/iHEX/SREC/WASM 加载、符号、反汇编、LowIR、SSA、伪 C、结构恢复、跳表、xref、trace | `common/yak/reify` + `common/yak/binary/service/native*.go` | CLI/MCP 参数校验并调用 `service` |
| 4 工具统一契约 `InspectParams`/`AnalyzeParams`/`SearchParams`/`ProjectParams` 与 `Run*` | `common/yak/binary/service/tools.go` | MCP `server.go` 解码参数并委托 `Run*`；AI 工具调用同一组 `Run*` |
| 多格式输入识别 | `common/yak/binary/detect` | 经 `service` 间接使用 |
| `.NET` PE 识别与 MSIL 分析 | `detect` 识别 `KindDotNet`/`pe-dotnet`；`common/yak/reify` 的 PE loader + `loader/arch/msil` + `loader/language/dotnet` | 无独立 CIL 反编译器；统一走 `service` |
| Java `.class`/`.jar`/`.war`/MR-JAR/`.jmod`/`.apk`/`.dex`/目录 | `service/java.go` 使用 `javajive v1.4.2` | CLI/MCP 经 `service` 调用 |
| 持久 project、分析结果复用 | `common/yak/reify/project` SQLite + `service/project*.go` | CLI/MCP 经 `service.Project*` 调用 |
| 输出整形 filter/sort/paging/summary/hex/jq/format | `service/tools.go` 统一 paging/summary；CLI `internal/projection` 处理 CLI-only 整形 | 保留 31 命令与 CLI 输出格式 |
| 协议传输与认证 | — | `internal/mcp`：stdio NDJSON + Content-Length、Streamable HTTP `/mcp`、legacy HTTP+SSE `/sse` + `/messages` |

## 依赖与仓库结构

- `go.mod` 将 `github.com/yaklang/yaklang` 固定到提交 `686113fb5b1169162755e015b031da4f2dee4446` 对应的伪版本 `v1.4.10-beta1.0.20261231092720-686113fb5b11`；Yaklang 合入 `main` 后可更新到合并提交。
- `schema/` 仅保留 `compat.go` / `compat_test.go`，以 Go 类型别名和薄包装重导出 Yaklang `common/yak/binary/schema` 的公开符号。
- 旧的 `internal/detect/`、`internal/backend/`（`native/`、`java/`、`dotnet/`）、`internal/service/` 已删除。
- 不再保留 1828 行 JSON 报告文件缓存（`reify-report-cache-v2`）。`--no-cache`/`--refresh`/`--cache-status` 仍被 CLI 与统一工具参数解析；持久复用由 SQLite project 与进程内 artifact cache 承担。
- `reify.go` 根包的版本与构建信息仍供 CLI/MCP 使用。

## MCP 4 工具

`internal/mcp/server.go` 的 `tools/list` 只暴露：

- `reify_inspect`：`view = detect|entry|sections|symbols|functions|imports|relocs|dynamic|debuglink|verify`
- `reify_analyze`：`action = disasm|source|lift|structs|explain|calls|trace|addr2line|java`
- `reify_search`：`action = search|strings|xref|extract|table|dump`
- `reify_project`：`op = create|list|stats|analyze|read|gc`

每个工具的 JSON Schema 由 `service` 参数结构体反射生成，与 Yaklang
`reifytools` 共用同一契约。业务失败（`input_not_found`、`unsupported_input`、
`class_not_found`、`timeout` 等）保留完整 `structuredContent`，并设置 MCP
`isError: true`；参数解析/校验失败返回 JSON-RPC `-32602`。CLI 与 MCP 的
31→4 命令映射及分页/详情规则见 `docs/CLI-MCP-PARITY.md`。

## 数据流

```text
CLI 命令 ──> internal/cli ──> common/yak/binary/service ──> common/yak/reify / javajive / project
MCP 工具 ──> internal/mcp ──> service.RunInspect/RunAnalyze/RunSearch/RunProject ──> 同上
```

两条路径返回同一个 `schema.Report` JSON 信封。`service` 负责
`detail`（`summary|body|full`）、主列表分页、summary 与 hex 整形；CLI 额外应用
`--jq`、`--fields`、`--filter`、`--sort`、`--format tsv|table`、`--save` 等
展示层能力。`batch` 在同一进程内顺序执行 CLI 命令并复用进程内 artifact cache。
