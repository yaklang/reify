# 架构

## 定位

reify 是**入口层**，不是解析器。它负责四件事：

1. 识别输入类型（native / Java / 目录 / 未知）。
2. 把请求分派给一个后端。
3. 把后端结果收敛到统一 JSON schema。
4. 通过 CLI、MCP server、skill 三种方式暴露同一套能力。

## 能力归属

| 能力 | 实现方 | 本仓库职责 |
| --- | --- | --- |
| ELF/PE/Mach-O/COFF/ar/MZ/Raw/iHEX/SREC/WASM 加载、24 架构解析、符号、反汇编、LowIR、SSA、结构恢复、伪 C | `github.com/yaklang/yaklang/common/yak/reify` | 调用公开 API，能力协商与参数校验，映射 schema |
| Java `.class`/`.jar`/`.war`/MR-JAR/Fat-JAR/`.jmod`/`.apk`/`.dex` 解析、类枚举与反编译（Java 22–24） | `github.com/yaklang/javajive`（`v1.4.1`） | 归档枚举与预算控制，调用公开 API，映射 schema |
| `.NET` ECMA-335 元数据解析、Tiny/Fat CIL 方法体解码、求值栈 SSA 与 C# 反编译 | `internal/backend/dotnet` | 纯 Go ECMA-335 解析与反编译，通过统一 CLI/MCP schema 输出 |

原生与 JVM 后端算法均保留在上游仓库，本仓库不复制其实现，也不读其私有字段。

上游 `yaklang` 已包含 .NET PE、ECMA-335 元数据、Tiny/Fat CIL 解码与 LowIR 提升。本仓库 `.NET` 命令仍由 `internal/backend/dotnet` 独立实现，因为上游当前不提供跨块求值栈 SSA、异常处理边结构化与 C# 源码输出。两套实现在元数据与 CIL 解码层重叠；收敛前需上游公开带类型元数据与方法体接口。

## 分层

```text
┌────────────────────────────────────────────────────────────────────┐
│ 入口层                                                             │
│                                                                    │
│  cmd/reify ──► internal/cli ──┐                                    │
│  MCP client ─► internal/mcp ──┼──► internal/service                │
│  AI agent ───► skills/reify   │      (detect, dispatch,            │
│                               │       limits, detail, cache, IDs)  │
└───────────────────────────────┼───────────────────────┬────────────┘
                                │                       │
                 ┌──────────────┴──────────────┐        │
                 ▼                             ▼        ▼
     internal/backend/native       internal/backend/java  internal/backend/dotnet
     (10 loaders · 24 arches)      (.class/.jar/.war/dex) (.NET ECMA-335 CIL)
                 │                             │
                 ▼                             ▼
     yaklang common/yak/reify       github.com/yaklang/javajive v1.4.1
     loader → asm2lowir →           classparser → decompiler
     lowir2ssa → structrecover
```

公开 facade 是根包 `github.com/yaklang/reify`。外部调用者只依赖：

```go
report, err := reify.Structs(ctx, "/bin/ls", reify.Options{})
```

`internal/service` 同时被 CLI 和 MCP 调用，因此两条入口的字段、限制、错误码不会漂移。
依赖方向固定为 `internal/cli` / `internal/mcp` → `internal/service` →
`internal/backend/{native,java,dotnet}` → yaklang reify / javajive。CLI 和 MCP 不直接
import 后端，也没有解析或恢复代码。

## 输入分派

| 输入 | 判定 | 后端 |
| --- | --- | --- |
| ELF / PE / Mach-O / COFF / ar / MZ / WASM | 魔数识别（含 eBPF / sBPF / `.wasm`） | yaklang reify |
| Raw Binary / Intel HEX / Motorola S-Record | `--loader raw --arch ...` 或 HEX/SREC 格式识别 | yaklang reify |
| `.NET` PE (ECMA-335) | PE CLR Header (`IMAGE_COR20_HEADER`) + BSJB | `internal/backend/dotnet` |
| `.class` / `.jar` / `.war` / MR-JAR / `.jmod` / `.apk` / `.dex` | `CAFEBABE`（major 45–68）、ZIP 归档含 `.class`/嵌套 JAR 或 `dex\n` 魔数 | javajive (`v1.4.1`) |
| 目录 | 有界探测 `.class` / `.jar` / native 魔数 | javajive 或拒绝 |
| 其他（如 PDB、动态脚本） | - | 拒绝，`unsupported_input` |

`CAFEBABE` 同时是 Java class 和 Mach-O fat 的魔数。判定顺序：先看 Java 的
minor/major（major 45–100），否则看 fat header 的架构数（1–64）。

## 统一 schema

所有命令返回一个对象。字段名稳定，版本号在 `schema_version`。

```json
{
  "schema_version": 1,
  "ok": true,
  "command": "structs",
  "backend": "yaklang.reify",
  "detail": "summary",
  "input": {
    "path": "/bin/ls",
    "abs_path": "/bin/ls",
    "size": 166640,
    "sha256": "8dbd8e..."
  },
  "kind": "native",
  "format": "elf",
  "arch": "amd64",
  "bits": 64,
  "os": "unknown",
  "byte_order": "little",
  "language": "c",
  "symbols": [],
  "functions": [],
  "structs": [],
  "stack": [],
  "sections": [],
  "xrefs": [],
  "incomplete": [],
  "data_files": [],
  "disassembly": "",
  "lowir": "",
  "ssair": "",
  "source": "",
  "java": null,
  "diagnostics": [],
  "stats": {
    "symbols_total": 247,
    "functions_total": 340,
    "structs_total": 27,
    "instructions": 100392,
    "elapsed_ms": 306533
  },
  "truncated": ["symbols", "functions"],
  "error": null
}
```

约定：

- `ok=false` 时 `error` 必填，`error.code` 是稳定字符串。
- `truncated` 列出被 `--detail=summary` 或 limit 裁掉的段。
- 计数放 `stats`，即使对应数组被裁掉也保留。
- `functions[]` 的 `source` 是发现通道，`trusted` 只对
  `symbol`/`eh_frame`/`function_start` 为真。
- `sections[].executable` 由 loader 的可执行区间判定，不靠格式 flag 猜测。
- `xrefs[]` 的 `ref_type` 是 `absolute`、`rip_relative`、`reloc`、
  `got_plt` 或 `data_pointer`；`confidence` 是 `exact` 或 `heuristic`。
  两者独立，不能按 `ref_type` 推断置信度。
- `extract` 是单个类型化解码结果；地址错误码在 `extract.error.code`。
- 空数组用 `[]`，不省略必需字段；可选段用 `omitempty`。

### 稳定 ID

| 类型 | 格式 | 用途 |
| --- | --- | --- |
| symbol | `sym:0x<addr>:<name>` 或 `sym:<name>` | 后续按符号追问 |
| function | `fn:0x<addr>:<name>` | 后续 `lift --func` |
| struct | `struct:<name>` | 后续 `structs --struct` |
| stack var | `stack:<func_id>:<offset>` | 定位栈槽 |
| Java class | `class:<internal/name>` | 后续 `java --class` |

ID 由输入本身推导，不含时间或随机数。

## 退出码

| 退出码 | 含义 | `error.code` |
| --- | --- | --- |
| 0 | 成功 | - |
| 1 | 内部错误 | `internal_error` |
| 2 | 用法错误 | `usage_error` |
| 3 | 输入不存在 | `input_not_found` |
| 4 | 输入类型不支持 | `unsupported_input` |
| 5 | 后端失败 / 找不到类 | `backend_failed` / `class_not_found` |
| 6 | 超时 | `timeout` |

`--json` 模式下错误也写 stdout，stderr 保留一行可读信息。脚本应读退出码和
`error.code`，不要解析错误文本。

## MCP 契约

传输：

- **stdio（默认）**：换行分隔的 JSON-RPC 2.0；同时接受 `Content-Length` 帧。
  stdout 只写协议消息；日志写 stderr。
- **Streamable HTTP**：`reify mcp --listen 127.0.0.1:7331` 在 `/mcp` 提供
  MCP 2025-06-18 / 2025-03-26 传输。
  - `POST /mcp`：必须带 `Content-Type: application/json` 与同时列出
    `application/json`、`text/event-stream` 的 `Accept`。默认返回 JSON；当
    `text/event-stream` 的 q 值高于 `application/json` 时返回 SSE 流（先写
    `: connected`，运行中发送 `: keepalive` 注释，完成后发送一条 `message`
    事件并关闭）。通知与客户端响应返回 `202 Accepted`；畸形 JSON 返回
    `400`，超限返回 `413`。
  - `initialize` 返回 `Mcp-Session-Id`；后续请求必须携带该头和
    `MCP-Protocol-Version`（`2024-11-05`、`2025-03-26`、`2025-06-18` 之一，
    缺失按 `2025-03-26` 兼容）。未知或过期会话返回 `404`。
  - `GET /mcp`：必须带 `Accept: text/event-stream`、`Mcp-Session-Id` 与
    （若有）`MCP-Protocol-Version`；返回会话级 SSE 流。连接后先发送
    `: connected`，默认每 `15s` 发送 `: keepalive`，并转发服务器主动的
    `message` 事件；当前工具面不产生主动通知。断开会话不影响会话本身。
  - `DELETE /mcp` 终止会话并返回 `204`。
- **旧 HTTP+SSE**：MCP 2024-11-05 兼容路径
  - `GET /sse` 建立 SSE 流，首事件 `endpoint` 给出
    `/messages?sessionId=<id>`。
  - `POST /messages?sessionId=<id>` 接受单条 JSON-RPC 消息并返回
    `202 Accepted`；请求结果通过 `message` 事件发送。

所有 HTTP 端点共用同一监听器与 `internal/mcp` 会话分发核心。

### HTTP 安全与限制

- 默认示例绑定 `127.0.0.1`；非回环监听必须设置 `--auth-token` 或
  `REIFY_MCP_AUTH_TOKEN`，请求需带 `Authorization: Bearer <token>`。
- 存在 `Origin` 时只接受回环来源，否则返回 `403`。
- 请求体上限 `16 MiB`；单服务启动上限 `128` 个并发会话；Streamable HTTP
  空闲会话默认 `30m` 过期；全服务工具并发上限 `16`。
- 服务不终止 TLS；远程部署应放在本机 TLS 反向代理之后。

### initialize

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{
  "protocolVersion":"2025-06-18",
  "capabilities":{},
  "clientInfo":{"name":"agent","version":"1"}
}}
```

响应：

```json
{"jsonrpc":"2.0","id":1,"result":{
  "protocolVersion":"2025-06-18",
  "capabilities":{"tools":{"listChanged":false}},
  "serverInfo":{"name":"reify","version":"0.4.0"},
  "instructions":"..."
}}
```

### tools/list

当前 **32 个 MCP 工具**（26 个单命令数据工具 + 6 个 `reify_project_*` 持久库工具）。除 `reify_explain` 需要 `path` 和 `address`、项目库管理类工具按需接收 `store`/`id` 外，其余分析工具的 `inputSchema.required` 只要求 `path`。完整工具目录与参数映射见 [CLI-MCP-PARITY.md](CLI-MCP-PARITY.md)（由 `internal/command/spec.go` 与 `TestToolCatalogueMatchesCommandSpec` 强约束）。

| 工具 | 参数 | 后端 |
| --- | --- | --- |
| `reify_detect` | `path`, `detail`, `deterministic`, `timeout_seconds` | 自动分派 |
| `reify_structs` | `path`, `min_fields`, `max_structs`, `struct`, `offset`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_lift` | `path`, `mode`, `function`, `address`, `size`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_source` | `path`, `function`, `address`, `size`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_java` | `path`, `class`, `source`, `max_classes`, `offset`, `detail`, `deterministic`, `timeout_seconds` | javajive |
| `reify_symbols` | `path`, `max_symbols`, `symbols_offset`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_functions` | `path`, `filter`, `limit`, `offset`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_sections` | `path`, `name`, `exec`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_relocs` | `path`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_dynamic` | `path`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_strings` | `path`, `min_len`, `sections`, `encoding`, `limit`, `offset`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_dump` | `path`, `section`, `address`, `size`, `max_bytes`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_addr2line` | `path`, `address`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_constants` | `path`, `kind`, `value`, `min_len`, `max_len`, `sections`, `encoding`, `case_insensitive`, `substring`, `limit`, `offset`, `max_raw_bytes`, `max_preview`, `endian`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_xref` | `path`, `addresses`, `sources`, `max_refs`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_explain` | `path`, `address`, `timeout_seconds`, `detail` | yaklang reify |
| `reify_extract` | `path`, `address`, `kind`, `size`, `max_bytes`, `endian`, `file_offset`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |
| `reify_disasm` | `path`, `function`, `address`, `size`, `detail`, `deterministic`, `timeout_seconds` | yaklang reify |

`detail` 默认值与对应 CLI 命令一致（`structs` 为 `summary`，其余为 `full`）；`reify_explain` 省略 `detail` 时保留完整合并结果。`deterministic` 清除
`stats` 里的耗时字段。CLI 的 `disasm`、`source`、`explain` 默认 text；
MCP 始终返回 JSON envelope。

### tools/call

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{
  "name":"reify_structs",
  "arguments":{"path":"/bin/ls","min_fields":2,"detail":"summary"}
}}
```

成功响应同时给文本和结构化内容：

```json
{"jsonrpc":"2.0","id":3,"result":{
  "content":[{"type":"text","text":"{... same JSON ...}"}],
  "structuredContent":{
    "schema_version":1,"ok":true,"command":"structs",
    "backend":"yaklang.reify","kind":"native","format":"elf",
    "structs":[{"id":"struct:struct_1","name":"struct_1","size":536,
                "fields":[{"offset":0,"size":4,"kind":"array"}],
                "hits":385,"confidence":1}],
    "diagnostics":[],"error":null
  }
}}
```

工具执行失败时 `isError=true`，`structuredContent` 仍是完整报告：

```json
{"jsonrpc":"2.0","id":4,"result":{
  "content":[{"type":"text","text":"{\"ok\":false,...}"}],
  "isError":true,
  "structuredContent":{"ok":false,"error":{"code":"input_not_found","message":"..."}}
}}
```

协议级错误用 JSON-RPC `error`：

| code | 含义 |
| --- | --- |
| -32700 | JSON 解析失败 |
| -32600 | 请求非法 |
| -32601 | 方法不存在 |
| -32602 | 参数非法 / 工具不存在 |
| -32603 | 服务内部错误 |

### 调用示例

```bash
# 启动 server
reify mcp

# HTTP 传输：Streamable HTTP (/mcp) 与旧 HTTP+SSE (/sse + /messages)
reify mcp --listen 127.0.0.1:7331

# 手工探测 stdio
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"probe","version":"0"}}}' \
  '{"jsonrpc":"2.0","method":"notifications/initialized"}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}' \
  | reify mcp
```

## 依赖与版本

`go.mod` 使用可公开拉取的已合入主分支版本：

```go
require (
    github.com/itchyny/gojq v0.12.8
    github.com/yaklang/javajive v1.4.2
    github.com/yaklang/yaklang v1.4.9-beta9.0.20261224031824-f291472a9cb5
)

replace github.com/mattn/go-sqlite3 => github.com/yaklang/go-sqlite3 v0.0.2
```

`yaklang` 固定到主分支提交 `f291472a9cb5`（2026-12-24，含 .NET 元数据/CIL 解析重构与 wave 5 精度修复）；`javajive` 固定到正式 release tag `v1.4.2`。除 sqlite3 外没有本地 `replace`，没有绝对路径。

风险：

- yaklang 固定的是 commit，不是 tag；升级前要重跑端到端。
- 只引 reify 相关包，但 Go 会编译整条 import 图。`common/yak/ssa` 带进 74 个
  yaklang 包、275 个第三方包；二进制约 40–43 MB（实测）。
- `common/utils/memedit` 依赖 `go-pcre2-lite`，**需要 cgo**。见
  [DISTRIBUTION.md](DISTRIBUTION.md)。

## 兼容策略

| yaklang 命令 | 本仓库命令 | 行为 |
| --- | --- | --- |
| `reify inspect` | `reify detect` | 超集：多了 symbols/functions 摘要 |
| `reify lift --mode ssair` | `reify lift --mode ssair` | 文本模式对齐；JSON 走统一 envelope |
| `reify lift --mode asm` | `reify disasm` | 同义 |
| `reify lift` 的结构体表 | `reify structs` | 列名和顺序对齐：`STRUCT SIZE FIELDS MEMBERS HITS CONFIDENCE` |
| 无 | `reify java` | javajive 新增能力 |

结构体恢复的粘合代码原本在 yaklang `cmd/reify/structreport.go` 的 `package main`，
无法 import。本仓库在 `internal/backend/native` 里用公开 API
`structrecover.RecoverDetailed` + `HeuristicNamer` 重写了约 40 行编排，字段映射
逐项对齐。
