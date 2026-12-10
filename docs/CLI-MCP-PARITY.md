# CLI / MCP 等价清单

日期：2026-12-10。

## 数量

| 集合 | 数量 | 说明 |
| --- | --- | --- |
| CLI 命令 | 28 | 24 个数据命令组（含 `project` 子命令组）+ 仅 CLI 的 `batch` + `mcp`、`version`、`help` |
| MCP 工具 | 31 | 25 个单命令工具 + 6 个 `project` 工具；`batch` 与 `project clear` 不暴露 |
| 数据命令差异 | 0 | `command.MCP()`、实际 `tools/list` 与 CLI 数据命令集合相等 |

本轮新增 `entry`、`calls`、`verify`、`table` 四个数据命令，并为已有命令增加
参数：`sections --program-headers`、`symbols --include/--debuglink/--debug-file`、
`functions --view fde/--count`、`disasm --all/--range/--resolve-targets/--out`、
`constants/strings --with-refs`、`addr2line --debug-file/--inline`。
第 4 轮还增加 `--jq-lines`、`--summary`、`--fields`（全局）、`disasm --range/
--annotate-only/--func-file/--format tsv`、`dump --clamp`、`table --at/
--deref-string`、`strings --match/--address-range`、`xref --from-strings/
--with-values`。这些是 CLI/JSON 输出层；`imports` 与 `debuglink` 同时暴露为
MCP 工具，两个表面共用同一 service 路径。

第 7 轮只改 CLI 投影与两个后端细节：`--jq-lines EXPR` 的表达式放在输入
路径前后都能解析，不再变成第二个输入；`disasm --lines A-B` 按 1 基行号切
text 输出，text 模式 `--offset/--limit` 同样按行分页，`--json` 用同一窗口
分页 `instructions[]`；`extracts[]` 新增 `value` 镜像任意 kind 的取值；
`--annotate-only` 只保留带请求注释的行，不混入未注释指令。MCP 工具集与
命令集不变，MCP 侧仍用 `limit/offset` 分页 `instructions[]`。

第 8 轮补齐自描述缺口：`detect` 新增 `stripped`（原文件无 `SHT_SYMTAB`；
只有 `.dynsym` 也判为已 strip）与 `interpreter`（`PT_INTERP` 的解释器
路径，静态链接为空字符串，两者都只在 ELF 上出现）；`calls` 的 `--help`、
MCP 描述与 SKILL 列出全部 `calls[]` 字段名，且 `site_offset` 改为调用
指令的真实文件偏移；`--summary` 在 JSON 保留完整嵌套 `stats` 与首尾
样本，text 模式依次打印样本和全部 `stats.*` 行（含 `stats.boundaries.*`）；
`--jq keys` 在包括 `strings` 在内的所有命令返回信封顶层键。MCP 工具集与
命令集不变。

第 9 轮统一输入与地址写法：`dump`、`disasm`、`detect` 同时接受位置参数和
`--file PATH`，两者同时出现必须指向同一路径；所有接受地址的命令同时接受
`--addr` 与 `--address`（含 `extract`、`xref`、`explain`），两个不同值
返回 rc=2。未知 flag 从“警告后继续”改为 rc=2 用法错误，并保留拼写建议。
`dump` 缺 `--section` 或 `--addr`/`--address` 时返回用法错误；`--size`
不能与 `--section` 组合。`disasm --funcs A,B` 一次加载并合并多个函数，
每条指令带 `function`/`function_name`，text 每个块前写
`; function NAME (0xADDR)`；MCP 对应参数为 `functions`。`sections[]` 新增
`size`，等于 `memory_size`（ELF `sh_size`），`.bss` 上仍非零。MCP 工具集
与命令集不变。

第 10 轮补齐地址与批量契约：所有 JSON 的地址默认仍是数字，新增全局
`--hex` 把 `address`、`file_offset`、`section_offset`、`vaddr`、`offset`
和指针字段输出为 `0x…` 字符串，大小、长度、计数和 flags 保持数字；
`--jq` 新增 `hex` 函数，`hex(.address)` 与 `.address | hex` 等价，uint64
高半区不经 float64。`sections[]` 新增 `address`/`file_offset` 别名，
`strings[].size` 镜像 `length`，`constants[].value` 镜像 `preview`，
`extracts[].value` 镜像类型化取值；逐命令字段表见
`docs/ADDRESS-FIELDS.md`。`dump --format text --json` 改为 rc=2 用法错误，
`dump.section` 在只给地址时按节回填。新增 `reify batch --file PATH`：
一个进程执行多条命令，`results[].report` 是单命令信封，`--hex` 下传，
`--fail-fast` 把后续请求标为 skipped；退出码 0 全部成功、2 输入格式错误、
5 任一请求失败。

基础设施命令 `mcp`、`version`、`help` 不暴露为 MCP 工具；它们不读写镜像，
也不属于数据查询面。`batch` 仅 CLI：它在进程内调用 CLI 入口，MCP 客户端
用 JSON-RPC 批量请求。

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

- `sections`（含 program headers）
- `functions`（含 FDE count）
- `dump`
- `strings`（含 `match_regex`、`with_refs`）
- `constants`（含 `with_refs`）
- `relocs`
- `xref`
- `extract`（批量、context）
- `disasm`（instructions、annotate、range）
- `entry`、`calls`、`verify`、`table` 由 CLI 功能测试覆盖

`extract` 与 `disasm` 的参数映射由各自 handler 调用同一 `service.Options`；
MCP schema 新增字段必须在 CLI 有对应 flag：

| CLI | MCP | 行为 |
| --- | --- | --- |
| `extract --addresses` | `addresses` | 一次加载；`extracts[]` 是规范集合，`extract` 为首条记录 |
| `extract --addr` | `addr` | 单条；结果同样写入 `extracts[]`，并带 `value` 镜像 |
| `extract --addrs-file` | `addrs_file` | 文件地址列表 |
| `extract --section` | `section` | 从节起点读 |
| `extract --context` | `context` | 前后字节窗口 |
| `extract --range` | `range` | START:END 范围 |
| `disasm --annotate` | `annotate` | calls/imports/strings 目标 |
| `disasm --funcs A,B` | `functions` | 一次加载并合并多个函数；每行带 `function`/`function_name` |
| `disasm --addr`、`--address` | `address` | 地址别名；CLI 两种拼写等价 |
| `--file PATH`（dump/disasm/detect） | `path` | 位置参数的命名写法，MCP 始终用 `path` |
| `constants --around` | `around` | 匹配前后字节窗口 |
| `xref --addresses` | `addresses` | 批量覆盖统计 |
| `xref --addrs-file` | `addrs_file` | 批量覆盖统计 |
| `sections --program-headers` | `program_headers` | ELF program header 表 |
| `symbols --include` | `include` | symtab/dynsym 过滤 |
| `symbols --debuglink` | `debuglink` | 自动查找外部调试文件 |
| `symbols --debug-file` | `debug_file` | 显式外部调试文件 |
| `functions --view fde` | `view` | 原始 FDE 列表 |
| `functions --count` | `count` | 只返回计数 |
| `imports --with-plt` | `with_plt` | 额外扫描 PLT 边界；`plt`/`got` 默认已由 loader 连接；`module` 是 `library` 的别名 |
| `debuglink --verify` | `verify` | 校验目标文件与 CRC32 |
| `detect --limit/--offset` | `limit`/`offset` | 默认返回全部函数；`limit` 同时限制符号与函数，`offset` 跳过函数 |
| `table --allow-zero-rows` | `allow_zero_rows` | 默认第一个全零行结束扫描并写 `terminated`/`terminator` |
| `calls --all` | `all` | 返回全量调用边 |
| `calls --reverse` | `reverse` | 反向遍历调用者 |
| `calls --depth N` | `depth` | 多跳深度；0 为全部可达跳 |
| `calls --func @0xADDR` | `function` | 地址焦点；函数内地址收敛到函数起点并写 `focus_contained` |

`calls[]` 字段固定如下；值为未知或不适用时省略该键：

| 字段 | 含义 |
| --- | --- |
| `caller` | 包含调用点的函数起始地址 |
| `caller_name` | 该函数的符号名或恢复名 |
| `callee` | 直接调用目标地址；未解析的槽调用省略 |
| `callee_name` | 目标符号名、导入名或恢复名 |
| `site` | 调用指令地址 |
| `site_offset` | 调用指令的文件偏移；可加 `--file-offset` 传给 `dump`/`extract` |
| `kind` | 直接调用为 `call`，槽调用为 `import` |
| `resolved` | 目标地址已知时为 `true`；仅知导入名的槽调用为 `false` |
| `instruction` | 调用指令文本 |
| `depth` | 相对焦点的跳数；`--all` 时省略 |
| `indirect` | 经内存槽调用时为 `true` |
| `slot` | 该 GOT/PLT 槽地址 |
| `dynamic --reachability` | `reachability` | 导入符号与调用点连接 |
| `functions --check-boundary` | `check_boundary` | 输出 `boundary_issues[]` |
| `functions --addr` | `address` | 只保留该边界起点的 issue |
| `source --code-only` | `code_only` | 去掉内联数据初始化 |
| `constants --with-refs` | `with_refs` | 每条常量带引用 |
| `strings --with-refs` | `with_refs` | 每条字符串带引用 |
| `strings --match` | `match` | 不区分大小写的字面量匹配（正则元字符按字面处理） |
| `strings --match-regex` | `match_regex` | 正则过滤 |
| `disasm --limit/--offset` | `limit`/`offset` | 只分页 `instructions[]`；省略即全部 |
| `disasm --range` | `range` | 固定地址区间 |
| `disasm --all` | `all` | 全可执行节 |
| `disasm --resolve-targets` | `resolve_targets` | text 行追加目标 |
| `addr2line --inline` | `inline` | 内联栈 |

## 共享输出层

`imports` 与 `debuglink` 是第 4 轮输出层新增命令，不改变后端能力；它们同时
注册为 MCP 工具，共用 `service.Imports` 与 `service.Debuglink`。
`disasm --func-file`、`--annotate-only`、`--format tsv/table`、`dump --clamp`
仍是 CLI 投影；`--format tsv/table` 对所有命令可用。`disasm --lines A-B` 与
text 模式的 `--offset/--limit` 只作用于 CLI 文本；JSON 与 MCP 用 `limit/
offset` 分页 `instructions[]`，两者窗口一致。`stats.output_bytes` 与 `stats.clipped` 由
`schema.MeasureOutput` 在同一个 JSON 值上计算；CLI 与 MCP 都调用它，因此两个
表面的数值一致，一致性测试不再忽略这两个字段。

MCP `reify_extract` 的 `required` 只有 `path`，因为地址、节或批量三选一；
handler 在 `service.Extract` 校验实际参数。`reify_xref` 同样允许
`addresses` 或 `addrs_file`。单条和批量都填 `extracts[]`（空数组不为 null），
`extract` 固定为首条记录，便于旧调用方迁移。每条记录的 `value` 镜像解码值，
类型字段（`uint_value`、`int_value`、`float_value`、`pointer_value`、
`string_value`）保留原义；`bytes` 这类无标量值的 kind 不写 `value`。

`verify` 的 `verification.ok` 只覆盖 `required=true` 的检查；缺 DWARF 行号表时
`line_table` 记为 `skipped`，整体 `status=degraded` 而 `ok=true`。每个检查同时
给出 `status`（`ok`/`failed`/`skipped`）与 `required`。`--fields` 是 CLI 投影，
同时裁剪顶层信封；MCP 始终返回完整 `structuredContent`。

`xref` 对数据节中的引用补 `function_name`：先看槽位本身，再看该槽位所属符号
是否有代码引用；仍无归属时在 `xrefs[].note` 写明存储节，并在 `coverage.note`
计数。归属推断会额外扫一次指令；可执行映像超过 64 MiB 时跳过并写明原因。

做法：CLI 用 `cli.Run` 取 JSON；MCP 走真实 `tools/call`；两边用
`--deterministic` 去掉耗时字段后序列化，逐字节比较（含 `imports`、
`debuglink` 与 `stats.output_bytes`/`clipped`）。子测试当前全 PASS。

`TestCommandSetsMatch` 验证每个 MCP 数据命令都有可运行的 CLI `--help`；
`TestCLICommandNamesMatchMCPTools` 读取真实 `tools/list`，排除 `mcp`、
`version`、`help` 后与 CLI 数据命令集合逐个比较。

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

`tools/list` 返回 31 个工具：

```text
reify_detect reify_entry reify_calls reify_verify reify_table reify_structs
reify_lift reify_source reify_java reify_symbols reify_functions reify_sections
reify_relocs reify_dynamic reify_imports reify_debuglink reify_strings reify_dump
reify_addr2line reify_constants reify_xref reify_explain reify_extract reify_disasm
reify_trace
```

`reify_xref` 响应片段：

```json
{"ok":true,"xrefs":[{"from_address":2021548,"ref_type":"rip_relative","function_name":"sub_0x1ed600","instruction":"lea rdx, ptr [rip+0x11c7da5]","confidence":"heuristic"}],"coverage":{"complete":true,"scanned_sections":5,"scanned_bytes":20123507,"instruction_scan":true,"matched_targets":1}}
```

`reify_constants` 响应片段：

```json
{"ok":true,"constants":[{"address":20665944,"section":".rodata","preview":"Basic realm=\"Sunshine Gamestream Host\", charset=\"UTF-8\""}]}
```

`reify_explain` 响应片段（`detail` 省略时保留函数、节、符号、xrefs、结构指令和反汇编）：

```json
{"ok":true,"command":"explain","function":{"name":"sub_0x3040","address":12352,"size":32,"source":"eh_frame","trusted":true,"confidence":"exact"},"section":{"name":".text"},"functions":[...],"sections":[...],"symbols":[],"xrefs":[{"from_address":34043,"ref_type":"absolute","function_name":"sub_0x8430"}],"instructions":[{"address":12352,"bytes":"48 8d 0d ...","text":"lea rcx, ptr [rip+...]"}],"disassembly":"0x3040 ..."}
```

完整请求与响应：

```text
/mnt/data/scan-outputs/reify-cookbook-20261210/mcp.jsonl
/mnt/data/scan-outputs/reify-final-20261209/mcp-requests.jsonl
/mnt/data/scan-outputs/reify-final-20261209/mcp-responses.jsonl
```

## 已知边界

- `reify_source` 的 MCP 参数不含 `--data external --save` 的文件写出；MCP
  只返回结构化结果，不写用户目录。
- 基础设施命令与 `batch` 没有 MCP 工具。
- `--fields`、`--filter`、`--jq` 等输出控制只在 CLI 侧；MCP 支持全局
  `hex` 与 `summary`，其余返回完整 `structuredContent`，由客户端处理。

第 11 轮把缓存接到普通命令：`--store`、`--no-cache`、`--refresh`、
`--cache-status` 在 CLI 与 MCP 共用同一 service 路径；MCP 参数名是
`store`、`no_cache`、`refresh`、`cache_status`。`project` 子命令组映射 6 个
MCP 工具（`reify_project_create/list/stats/gc/analyze/read`），
`spec.ToolNames()` 是唯一目录，实际 `tools/list` 为 31。`project clear` 只在
CLI 提供：它不做 dry-run，MCP 仅暴露默认预览的 `gc`。

`project list` 与 `project stats` 按 sha256 合并显式项目库和报告缓存，普通
命令写下的条目也会出现，不触发任何导入。`project gc` 先按 `--older-than`
选过期条目，再按最近使用顺序淘汰到 `--max-size`；默认 dry-run，只有
`--dry-run=false` 才删除。`project clear --binary <sha256|path>` 删除单个
二进制的报告、locator 与项目库。

`--cache-status` 未命中时给出 `cache.reason`：`no_cache`、`versions_changed`、
`options_changed`、`refresh`、`cache_disabled`。没有版本侧车的旧报告没有版本
记录，按版本不符处理，永不命中；`project list` 标注 `reason: legacy`，
`project stats` 用 `legacy_binaries`/`legacy_entries`/`legacy_bytes` 单独计数，
`project gc` 在 `--max-size` 淘汰时优先清理它们。
`strings --used-by` 改为按函数符号区间扫描，并有 4 MiB 预算；stripped 镜像
返回 `used_by_unavailable`，超限设置 `clipped` 与 `xref_scan_truncated`。

第 13 轮修复表面层缺口：`batch --file` 后的 `--jq-lines EXPR` 取下一个
token 作为表达式；`--jq-lines` 按顶层逗号拆分多个表达式。`hex()` 接受
`--hex` 产生的 `0x` 字符串。`disasm --addr A` 省略 `--size` 时反汇编地址
所在函数，`--func` 接受裸 `0x` 与 `@0x`。`source --detail body` 不再内联
数据数组，`--sourcemap` 进入帮助。`--summary` 对 `sections` 保留
`.text`/`.rodata`/`.data`/`.bun` 并写 `stats.sections_omitted`；MCP 新增全局
`summary` 参数。`xref` 帮助说明记录使用 `from`/`to`。

第 12 轮增加字节级可追溯：`source --sourcemap` 把每一行伪代码映射到
LowIR 指令（`id`、`address`、`size`、`file_offset`、`bytes`、`section`）；
`trace --func F --line N` 与 `trace --addr A` 分别按行和按地址回溯原始字节。
MCP 对应 `reify_source` 的 `sourcemap: true` 与 `reify_trace`（31 工具）。
旧缓存缺少 sourcemap 时返回 `sourcemap.available=false` 与
`cache_missing`/`engine_empty` 原因并带诊断，不返回空列表。

