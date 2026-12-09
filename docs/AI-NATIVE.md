# 为 AI agent 设计

reify 的首要用户是 AI agent，不是终端里的人。人看的表格只是附带的渲染；agent
读的是同一份 JSON。以下设计都在入口层；解析、结构恢复、lift 和反编译由后端执行。

## 八条设计

| # | 设计 | 状态 | 证据 / 位置 |
| --- | --- | --- | --- |
| 1 | MCP 一等公民：18 个数据工具、结构化内容、稳定错误码 | 已实现 | `internal/mcp/server.go`；`tools/list` 实测返回 18 个工具 |
| 2 | 稳定字段与 ID：symbol/function/struct/class/stack 都有可复用 ID | 已实现 | `schema/schema.go`；`docs/ARCHITECTURE.md` 的 ID 表 |
| 3 | 增量 / 懒加载：先给轻量索引，按需展开 | 部分 | `detect` 给符号/函数；`lift --func`、`structs --struct`、`java --class` 收窄。没有持久索引缓存 |
| 4 | 输出可控：limit、offset、summary/full、落盘 | 部分 | `--max-symbols/--max-structs/--max-classes/--offset/--detail/--save`；无 cursor 分页 |
| 5 | 确定性：同输入同版本同输出 | 部分 | `--deterministic` 清除 timing；detect 双跑逐字节相同，structs 同路径但未双跑 |
| 6 | agent 查询：按函数/地址/结构体/类查 | 部分 | `--func`、`--address/--size`、`--struct`、`--class`、`xref`、`explain`；按类型查字段未实现 |
| 7 | token 友好：默认不塞大段文本 | 已实现 | MCP `detail` 默认 `summary`；CLI `--save` 把完整 JSON 落盘 |
| 8 | 错误可判定：稳定 code + diagnostics，不靠自由文本 | 已实现 | `schema.Error`；退出码表；MCP `isError` + `structuredContent.error.code` |

## 1. MCP 一等公民

- 工具名固定：`reify_detect`、`reify_structs`、`reify_lift`、`reify_source`、
  `reify_java`、`reify_symbols`、`reify_functions`、`reify_sections`、
  `reify_relocs`、`reify_dynamic`、`reify_strings`、`reify_dump`,
  `reify_addr2line`、`reify_constants`、`reify_xref`、`reify_explain`,
  `reify_extract`、`reify_disasm`。
- 每个工具都有 `inputSchema` 和 `outputSchema`。
- `tools/call` 同时返回：
  - `content[0].text`：同一份 JSON 的文本，兼容只读 text 的客户端。
  - `structuredContent`：完整对象，强类型客户端直接读。
- 工具失败时 `isError=true`，但仍给完整报告，agent 可以读 `error.code`、
  `diagnostics` 和已经拿到的部分结果。
- 协议日志只写 stderr，stdout 不混入日志。

## 2. 稳定 ID

agent 拿到结果后可以用 ID 继续追问，不需要重新描述对象：

```text
detect  → fn:0x2590:main
lift    --func fn:0x2590:main     # 目前按名字/地址选，ID 可作为名字的稳定别名
structs → struct:struct_4
structs --struct struct:struct_4
java    → class:org/abego/treelayout/Configuration
java    --class org.abego.treelayout.Configuration
```

ID 由地址、名字或内部类名组成，不含时间、随机数或数组下标以外的状态。同名冲突由
地址区分。

## 3. 先索引，后细节

推荐调用顺序：

1. `reify_detect`：只拿格式、架构、语言、符号数、函数数。MCP 默认 `summary`，
   不带符号数组，通常几 KB。
2. 需要哪个函数，再 `reify_lift` + `function`，不要一次 lift 整个大二进制。
3. 需要结构布局，`reify_structs` + `max_structs`/`struct`。yaklang reify 的恢复
   仍要跑整个程序的 SSA，这一步是当前最贵的操作（`/bin/ls` 约 5 分钟）。
4. Java 先 `max_classes` 列一批，再 `class` + `source=true` 反编译一个类。

当前没有“持久索引 + 按需展开”的缓存：`structs` 每次都会重跑 SSA。状态是部分，
不要按“已有缓存”来规划调用预算。

## 4. 输出可控

| 控制 | CLI | MCP | 作用 |
| --- | --- | --- | --- |
| `--detail summary` | 有 | 默认 | 去掉 symbols/functions/stack/文本/成员，保留计数、结构、诊断 |
| `--detail full` | 默认 | 可选 | 保留全部 |
| `--max-symbols N` | 有 | `max_symbols` | 防止符号表撑爆上下文 |
| `--max-structs N` | 有 | `max_structs` | 只取前 N 个结构 |
| `--max-classes N` | 有 | `max_classes` | Java 类上限 |
| `--offset N` | 有 | `offset` | 跳过前 N 个结构/类 |
| `--save PATH` | 有 | 无 | 完整 JSON 落盘，stdout 只给 summary |

被裁掉的段写进 `truncated`，计数仍留在 `stats`。agent 应检查 `truncated`，不要
把“没返回”误判为“没有”。

没有 cursor 分页。需要下一页时用 `offset` + 同样的 `max`，这是当前的部分实现。

## 5. 确定性

```bash
reify detect /bin/ls --json --deterministic > a.json
reify detect /bin/ls --json --deterministic > b.json
cmp a.json b.json    # 已验证：相同
```

`--deterministic` 把 `stats.elapsed_ms`、`stats.lift_ms`、`stats.recover_ms` 清零。
`abs_path`、`sha256`、符号顺序、结构顺序都由输入决定。后端结构恢复的双跑没有
做，因为单次约 5 分钟；入口代码路径与 detect 相同，状态写“部分”。

## 6. 查询接口

| 查询 | 命令 | 状态 |
| --- | --- | --- |
| 按函数名 | `lift --func NAME`、`disasm --func NAME` | 入口已接 |
| 按地址/符号 | `lift --address ADDR --size N` | 入口已接 |
| 按结构体名/ID | `structs --struct NAME` | 入口已接（后端仍全量恢复） |
| 按 Java 类名 | `java --class a.b.C --source` | 入口已接 |
| 反查 xref | `xref --addr`、`explain --addr` | 入口已接；默认四类来源 |
| 按类型查字段 | 无 | 上游未实现 |

## 7. Token 友好

默认路径：

- MCP `summary`：不返回符号表、函数表、SSAIR、源码；结构保留字段形状，Java 只
  保留类名和成员计数。
- CLI `--save`：完整报告写文件，stdout 仍按 `--detail` 裁剪。
- `Diagnostics` 永远保留，agent 不会因为裁剪丢掉失败原因。

不推荐：

- 对 10 MiB 以上二进制直接 `lift --mode all --detail full`。
- 在 MCP 里对未知文件直接 `reify_structs`，先 `reify_detect`。

## 8. 错误与诊断

```json
{
  "ok": false,
  "error": {"code": "unsupported_input", "message": "..."},
  "diagnostics": [
    {"severity": "error", "code": "unsupported_input", "message": "..."}
  ]
}
```

稳定 code：`usage_error`、`input_not_found`、`unsupported_input`、
`backend_failed`、`timeout`、`class_not_found`、`internal_error`。

agent 处理建议：

| code | 动作 |
| --- | --- |
| `input_not_found` | 检查路径，不要重试 |
| `unsupported_input` | 换命令或报告不支持；不要猜格式 |
| `timeout` | 缩小范围（`--func`、`--max-*`）或加大 `timeout_seconds` |
| `backend_failed` | 读 `diagnostics`；可重试一次，仍失败则上报 |
| `class_not_found` | 先不带 `--source` 列类，再选 |
| `usage_error` | 修参数，不要重试 |

## Agent 调用清单

```text
1. reify_detect(path, detail=summary)
2. 如果 kind=java:
     reify_java(path, max_classes=20, detail=summary)
     reify_java(path, class=NAME, source=true, detail=full)
3. 如果 kind=native:
     reify_structs(path, max_structs=20, detail=summary)   # 贵
     reify_lift(path, mode=ssair, function=NAME, detail=full)  # 只取一个函数
4. 任何失败先看 error.code，再看 diagnostics
```
