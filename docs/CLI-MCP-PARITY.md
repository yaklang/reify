# CLI / MCP 等价清单

日期：2026-12-09。

## 数量

| 集合 | 数量 | 说明 |
| --- | --- | --- |
| CLI 命令 | 21 | 18 个数据命令 + `mcp`、`version`、`help` |
| MCP 工具 | 18 | 与 18 个数据命令一一对应 |
| 数据命令差异 | 0 | `command.MCP()` 与 `tools()` 名字集合相等 |

基础设施命令 `mcp`、`version`、`help` 不暴露为 MCP 工具；它们不读写镜像，
也不属于数据查询面。

## 定义来源

`internal/command/spec.go` 是唯一命令目录：

- CLI `printUsage` 从 `command.CLI()` 生成。
- MCP 工具目录由 `TestToolCatalogueMatchesCommandSpec` 对照 `command.MCP()`。
- xref 来源解析在 `internal/command/sources.go`，CLI 与 MCP 共用。

MCP 的每个工具仍有 JSON Schema（`internal/mcp/server.go`），因为 JSON Schema
需要参数类型、默认值和描述；CLI 的 flag 注册仍保留类型化定义。两边共用同一
handler 路径（`internal/service`），并有一致性测试约束行为。

## 自动化测试

```sh
GOCACHE=/mnt/work/cache/go-build GOMODCACHE=/mnt/work/cache/go-mod \
GOTMPDIR=/mnt/work/cache/go-tmp TMPDIR=/mnt/work/cache/go-tmp \
go test ./internal/command -run 'TestCLIAndMCPAreEquivalent|TestCommandSetsMatch' -v
```

`TestCLIAndMCPAreEquivalent` 覆盖：

- `sections`
- `dump`
- `strings`
- `constants`
- `xref`

做法：CLI 用 `cli.Run` 取 JSON；MCP 走真实 `tools/call`；两边去掉
`elapsed_ms` 等易变字段后序列化，逐字节比较。五个子测试当前全 PASS。

`TestCommandSetsMatch` 额外验证每个 MCP 数据命令都有可运行的 CLI `--help`。

## 真实 MCP stdio 记录

请求：

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"audit","version":"0"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"reify_xref","arguments":{"path":"/usr/bin/sunshine","addresses":["0x13b5658"],"sources":"insn,reloc,got,data","deterministic":true}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"reify_constants","arguments":{"path":"/usr/bin/sunshine","value":"Basic realm","kind":"string_c","substring":true,"limit":2,"deterministic":true}}}
{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"reify_explain","arguments":{"path":"/bin/ls","address":"0x3040"}}}
```

`tools/list` 返回 18 个工具：

```text
reify_detect reify_structs reify_lift reify_source reify_java reify_symbols
reify_functions reify_sections reify_relocs reify_dynamic reify_strings
reify_dump reify_addr2line reify_constants reify_xref reify_explain reify_extract
reify_disasm
```

`reify_xref` 响应片段：

```json
{"ok":true,"xrefs":[{"from_address":2021548,"ref_type":"rip_relative","function_name":"sub_0x1ed600","instruction":"lea rdx, ptr [rip+0x11c7da5]"}]}
```

`reify_constants` 响应片段：

```json
{"ok":true,"constants":[{"address":20665944,"section":".rodata","preview":"Basic realm=\"Sunshine Gamestream Host\", charset=\"UTF-8\""}]}
```

`reify_explain` 响应片段（`detail` 省略时保留函数、节、符号、xrefs 和反汇编）：

```json
{"ok":true,"command":"explain","functions":[{"name":"sub_0x3040","address":12352,"size":32,"source":"eh_frame","trusted":true}],"sections":[{"name":".text"}],"xrefs":[{"from_address":34043,"ref_type":"absolute","function_name":"sub_0x8430"}],"disassembly":"0x3040 ..."}
```

完整请求与响应：

```text
/mnt/data/scan-outputs/reify-final-20261209/mcp-requests.jsonl
/mnt/data/scan-outputs/reify-final-20261209/mcp-responses.jsonl
```

## 已知边界

- `reify_source` 的 MCP 参数不含 `--data external --save` 的文件写出；MCP
  只返回结构化结果，不写用户目录。
- 基础设施命令没有 MCP 工具。
- `--fields`、`--filter`、`--jq` 等输出控制只在 CLI 侧；MCP 返回完整
  `structuredContent`，由客户端处理。
