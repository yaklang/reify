# CLI 与 MCP 等价性

CLI 和 MCP 都必须调用 Yaklang `common/yak/binary/service` 的同一实现
（`RunInspect`/`RunAnalyze`/`RunSearch`/`RunProject` 或对应 `service.*` 函数），
不得在 `internal/cli` 或 `internal/mcp` 复制业务逻辑。两者返回同一个
`schema.Report` 信封：`schema_version`、`ok`、`command`、`kind`、`format`、
`error`、`diagnostics`、`stats`、`truncated`、`input` 与各命令载荷。

## 统一 4 工具契约

| MCP 工具 | 参数 | 覆盖的 CLI 命令 |
| --- | --- | --- |
| `reify_inspect` | `view`、`detail`、`address`、`filter`、`limit`、`offset`、`hex`、`summary` 等 | `detect`、`entry`、`sections`、`symbols`、`functions`、`imports`、`relocs`、`dynamic`、`debuglink`、`verify` |
| `reify_analyze` | `action`、`function`、`address`、`size`、`range`、`all`、`mode`、`detail` 等 | `disasm`、`source`、`lift`、`structs`、`explain`、`calls`、`trace`、`addr2line`、`java` |
| `reify_search` | `action`、`value`、`address`、`range`、`kind`、`limit`、`offset` 等 | `search`/`constants`、`strings`、`xref`、`extract`、`table`、`dump` |
| `reify_project` | `op`、`store`、`path`、`project_id`/`id`、`function`、`mode`、`all`、`max_functions`、`dry_run` 等 | `project create/list/stats/analyze/read/gc/clear` |

`internal/mcp/server.go` 的 `tools/list` 由 `service` 参数结构体反射生成
JSON Schema（Draft 2020-12）。`internal/command/spec.go` 的 `MCPTools()`
保存同一份契约供测试核对。旧的 32 个 per-command MCP 工具已移除；旧测试
通过翻译层映射到 4 工具后继续验证 CLI/MCP 字节级等价。

## 参数与默认值

- `detail`：`summary`、`body`、`full`。`reify_inspect` 默认 `summary`；
  `reify_search` 与多数 `reify_analyze` 默认 `full`；`structs` 及未指定
  `class` 的 Java 默认 `summary`。
- `limit`/`offset`：分页主列表。默认值按命令确定（`detect`/`symbols`/
  `disasm`/`calls` 为 `-1` 全部，其他为 `200`）；`limit=0` 在列表命令中表示
  200，`-1` 表示不截断；`table` 在显式 `count` 且未给 `limit` 时不分页。
  `stats.limit`/`returned`/`total`/`truncated_*` 与页面一致。
- `disasm`：`function` 与 `address`/`size`/`range`/`all` 互斥；`range` 与
  `address`/`size` 互斥；支持 `function` 逗号列表或 `functions`；默认
  `asm_syntax=intel`，`all` 映射到 `Options.All`。
- `sections`：`address` 过滤仅保留覆盖该地址的节并更新 `stats.sections`；
  `filter`/`section_name` 与 `exec`/`exec_only` 同样在服务层应用。
- `inspect` 分页：`detect` 与 `symbols` 对齐 CLI 的 `--max-symbols`/
  `--limit`/`--offset` 组合；显式 `max_symbols=0` 取 200，省略时 `detect`
  取 500、`symbols` 不设上限；`--max-symbols -1` 表示全部。
- `table`：`count` 是行数，`fields` 是字段规格；显式 `limit` 才启用通用
  分页上限。
- `java`：`class`/`class_name`、`source`、`max_classes`、`jdk_version`、
  `offset` 与 CLI 默认一致；类分页在服务层执行。
- `project`：`project_id` 与 `id` 同义；`analyze` 支持 `function` 或
  `all`，`max_functions` 限制目标数，`force`/`refresh` 强制重算；
  `gc` 默认 dry-run，`--dry-run=false`/`dry_run:false` 才删除。
- 兼容参数：`no_cache`、`refresh`、`cache_status`、`summary`、`hex` 保留在
  统一工具参数中。CLI 侧 `--no-cache`/`--refresh`/`--cache-status` 仅解析；
  不再存在 JSON 报告文件缓存。持久数据只来自 SQLite project 与进程内
  artifact cache。

## 输出整形与错误语义

- 服务层统一 paging 主列表（`symbols`、`functions`、`sections`、`strings`、
  `constants`、`xrefs`、`relocations`、`dynamic.symbols`、`imports`、
  `calls`、`table.rows`、`dump.lines`、`instructions` 等）并更新
  `stats.returned/total/limit/truncated_*`。`disasm` 的 `instructions[]`
  由 `PageInstructions` 分页；CLI `--lines` 只影响文本/投影窗口。
- `detail=summary` 通过 `ApplyDetail` 清空列表与正文并登记 `truncated[]`；
  `summary=true` 通过 `schema.Summarize` 保留首尾样本与关键节并写
  `stats.sections_omitted`。两者都在 `MeasureOutput` 前执行，因此
  `stats.output_bytes`/`stats.clipped` 在 CLI 与 MCP 一致。
- `hex=true`/`--hex` 在分页后转换地址字段为 `0x...` 字符串。
- 业务失败（`input_not_found`、`unsupported_input`、`class_not_found`、
  `timeout`、`E_ADDR_UNMAPPED`、`sourcemap_unavailable` 等）返回完整
  reports：`ok:false`、`error.code`、`diagnostics`、`stats`。CLI 按错误码
  退出；MCP 保留 `structuredContent` 并设置 `isError:true`。
- 参数校验/解析失败（缺失 `path`、非法地址、互斥参数、非法 `detail` 等）
  返回 Go error；MCP 映射为 JSON-RPC `-32602` 且不生成报告。
- `project clear` 仅在 CLI 暴露；MCP `reify_project` 覆盖 `create`、`list`、
  `stats`、`analyze`、`read`、`gc`。

## CLI-only 投影

`--jq`、`--jq-lines`、`--fields`、`--filter`、`--sort`、`--format tsv|table|text`、
`--save`、`--out`、`--func-file`、`batch` 由 `internal/cli` 与
`internal/projection` 处理，不改变服务层事实。`internal/cli/legacy_mcp_test.go`
与 `internal/command/legacy_mcp_test.go` 将旧 per-command 测试调用翻译到 4 工具，
用于逐字节比较 CLI 与 MCP 输出。
