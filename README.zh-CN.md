<p align="center">
  <img src="assets/logo.svg" width="96" alt="reify logo">
</p>

<h1 align="center">reify</h1>

<p align="center">
  <a href="https://github.com/yaklang/reify/actions/workflows/ci.yml"><img
    src="https://github.com/yaklang/reify/actions/workflows/ci.yml/badge.svg"
    alt="CI status"></a>
  <a href="https://github.com/yaklang/reify/actions/workflows/cross-arch-diff.yml"><img
    src="https://github.com/yaklang/reify/actions/workflows/cross-arch-diff.yml/badge.svg"
    alt="Cross-arch QEMU diff CI"></a>
  <a href="https://reify.yaklang.com"><img
    src="https://img.shields.io/badge/site-reify.yaklang.com-1b4d7e"
    alt="Official Website"></a>
</p>

<p align="center"><a href="README.md">English</a> · <strong>简体中文</strong> · <a href="https://reify.yaklang.com">官网 (reify.yaklang.com)</a></p>

<p align="center"><strong>后端驱动、面向 AI 的二进制逆向与反编译入口（v0.4.0）。</strong></p>

`reify` 是面向 AI Agent 与安全工具的单二进制逆向入口层。原生镜像、裸固件、
eBPF/sBPF、WebAssembly 以及嵌入式/VLIW DSP 目标调用
[yaklang reify](https://github.com/yaklang/yaklang)（**24 个注册架构解析器、10 种容器与固件加载器**），
Java/JVM 归档调用 [javajive](https://github.com/yaklang/javajive)（**v1.4.1，纯 Go 零 JDK**），
`.NET` ECMA-335 程序集走内置 CIL 元数据与方法体反编译后端，统一通过 CLI、MCP 与
Agent Skill 返回确定性 JSON 信封（`schema_version: 1`）。

原生与 JVM 的解析、提升、结构恢复与 Java 反编译由上游后端负责；`reify` 负责输入
分派、请求边界控制、`.NET CIL` 反编译与字节级可复现输出。

当前公开 **31 个 CLI 命令**与 **32 个 MCP 工具**。两者的信封、限制与退出码一致。

## 为什么需要入口层

| 关注点 | 归属 |
| --- | --- |
| ELF / PE / Mach-O / COFF / ar / MZ / Raw / iHEX / SREC / WASM 加载、24 架构解析、反汇编、LowIR、SSA、伪 C | yaklang `common/yak/reify` |
| 结构恢复 | yaklang `common/yak/reify/core/structrecover` |
| Java `.class` / `.jar` / `.war` / MR-JAR / Fat-JAR / `.jmod` / `.apk` / `.dex` 索引与反编译（Java 22–24） | `yaklang/javajive`（`v1.4.1`） |
| `.NET` ECMA-335 元数据、Tiny/Fat CIL 方法体解码、求值栈 SSA 与 C# 反编译 | `internal/backend/dotnet` |
| 后端分派、限额、JSON 信封、持久 SQLite 项目库、MCP、skill、证据 | 本仓库 |

依赖方向固定：

```text
cmd/reify  ->  internal/cli  ->  internal/service  ->  internal/backend/{native,java,dotnet}
MCP server ->  internal/mcp  ->  internal/service
                                      ->  schema
```

## 安装

### 从源码构建

要求 Go 1.25+、C 工具链与 PCRE2（必须启用 cgo）。

```sh
git clone https://github.com/yaklang/reify
cd reify
go build -o bin/reify ./cmd/reify
./bin/reify version
```

`go install github.com/yaklang/reify/cmd/reify@latest` 同样可用，仍需要
cgo 与 PCRE2。

### 发布包

发布流程在 `v*` tag 上构建静态 Linux（`amd64`、`arm64`）、macOS
（`amd64`、`arm64`）与 Windows（`amd64`、`arm64`）产物，生成 draft
GitHub release 并上传 `sha256sums.txt`。Linux 与 macOS 安装：

```sh
curl -fsSL https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.sh | sh
```

Windows 使用 PowerShell 安装：

```powershell
powershell -ExecutionPolicy Bypass -c "irm https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.ps1 | iex"
```

两个脚本都识别系统与 CPU 架构，下载对应产物，校验 `sha256sums.txt`，
安装二进制并运行 `version`。默认目录在 Linux/macOS 为 `~/.local/bin`，
在 Windows 为 `%LOCALAPPDATA%\reify\bin`。Windows 还会写入用户 `PATH`。
可用 `REIFY_VERSION`、`REIFY_INSTALL_DIR`、`REIFY_REPO`、`REIFY_BASE_URL`
覆盖默认值。

### 固定依赖

`go.mod` 固定公开已合入主分支的 `github.com/yaklang/yaklang` 与
`github.com/yaklang/javajive` 版本，不需要本地 checkout：

```text
github.com/yaklang/yaklang    v1.4.9-beta9.0.20261224031824-f291472a9cb5
github.com/yaklang/javajive   v1.4.2
```

另有一条远端替换：`github.com/mattn/go-sqlite3` 指向
`github.com/yaklang/go-sqlite3 v0.0.2`。yaklang 使用启用 FTS5 的 fork，
而依赖内部的 replace 会被忽略，所以主模块必须重复。不要添加本地路径
replace：CI 在干净 checkout 上构建。

## 快速开始

```sh
FILE=/bin/ls
FUNC=$(reify functions "$FILE" --limit 1 --jq '.functions[0].name' --jq-lines)
ADDR=$(reify functions "$FILE" --limit 1 --jq '.functions[0].address' --jq-lines)

# 它是什么？
reify detect "$FILE" --detail summary --json

# 执行从哪里开始？某个地址属于哪个函数？
reify entry "$FILE" --json
reify functions "$FILE" --limit 20 --json
reify functions "$FILE" --check-boundary --json

# 读代码
reify disasm "$FILE" --func "$FUNC" --json
reify source "$FILE" --func "$FUNC" --json
reify lift "$FILE" --func "$FUNC" --mode all --json

# 找数据与引用
reify strings "$FILE" --min-len 8 --limit 20 --json
reify search "$FILE" --value 'Usage' --substring --json
reify xref "$FILE" --addr "$ADDR" --json --progress=false
reify explain "$FILE" --addr "$ADDR" --json
```

`FUNC` 与 `ADDR` 都来自 `functions`，因此示例可在任意镜像上运行。镜像被
strip 时，`functions` 仍会给出 `.eh_frame` 与扫描边界，并带上 `source` 与
`trusted`，能看出哪些是启发式边界；有 `trusted` 条目时优先使用。

## 命令参考

`reify --help` 给出同样的清单与用法。下面按要回答的问题分组。

### 输入与身份

| 命令 | 回答 |
| --- | --- |
| `detect` | 格式、架构、语言、入口、ELF header 与计数 |
| `entry` | 入口桩到 `__libc_start_main` 再到 `main` 的参数与调用点 |
| `version` | 版本、commit、构建时间、Go 版本与平台 |
| `help` | CLI 与单个命令的用法 |

### 地址空间与符号

| 命令 | 回答 |
| --- | --- |
| `sections` | 节名、`vaddr`、offset、大小、flags、可执行与 file-backed 事实 |
| `symbols` | 符号的地址、大小、类型、绑定、库与 demangle 名 |
| `functions` | 从符号、`.eh_frame` 与扫描恢复的边界；`--check-boundary` 报告问题 |
| `relocs` | 加载器重定位 |
| `dynamic` | 动态依赖与动态符号 |
| `imports` | 动态导入，可选 PLT 关联 |
| `debuglink` | `.gnu_debuglink` 名字与 CRC，可选外部调试文件 |

### 反汇编与代码

| 命令 | 回答 |
| --- | --- |
| `disasm` | 单个函数、地址范围、函数清单或整镜像的汇编 |
| `lift` | 单函数的 `--mode asm`、`lowir`、`ssair`、`source` 或 `all` |
| `source` | 单函数伪 C，带行地址、source map 与 `--code-only` |
| `trace` | 伪 C 行或地址回溯到机器字节 |
| `calls` | 单函数的直接调用者与被调用者，带深度与调用点 |
| `structs` | 从 SSA 内存事实恢复的聚合布局 |
| `table` | 固定步长数组按命名字段解码 |

### 数据、字符串与引用

| 命令 | 回答 |
| --- | --- |
| `strings` | 按最小长度、节、编码或地址范围枚举可打印串 |
| `search` | 按值查找任意常量：字符串、字节、整数、浮点或指针 |
| `constants` | `search` 的旧名；参数与 `constants[]` 报告字段相同 |
| `extract` | 在地址、文件偏移、节或范围读取单个值或批量值 |
| `xref` | 指令、重定位、GOT/PLT 与数据指针引用，并给出覆盖率 |
| `explain` | 单个地址的函数、节、符号、xref 与汇编合并视图 |
| `dump` | 节或范围的 hex 与 ASCII |
| `addr2line` | 通过 DWARF 行号表映射地址 |

### 核验

| 命令 | 回答 |
| --- | --- |
| `verify` | 同一地址经虚拟地址与文件偏移两条路径读取，并比对函数边界与行号表 |

### Java

| 命令 | 回答 |
| --- | --- |
| `java` | `.class`/`.jar` 中的类与方法；反编译单个类 |

### 项目库

| 命令 | 回答 |
| --- | --- |
| `project create` | 把二进制元数据导入按 SHA-256 索引的持久 SQLite 库 |
| `project list` | 列出库中的项目 |
| `project stats` | 库大小与每个项目的计数 |
| `project gc` | 回收空间；默认 dry run |
| `project clear` | 按 SHA-256 或路径删除一个二进制 |
| `project analyze` | 按函数物化 LowIR、伪 C 与 SSAIR |
| `project read` | 直接读取已存视图，不再解析二进制 |

`project list` 与 `project stats` 同时汇总普通命令写下的报告缓存，因此同一
个二进制只出现一次，与是否执行过 `create` 无关。

### 批量与服务

| 命令 | 回答 |
| --- | --- |
| `batch` | 一个进程执行多个命令，每个请求一份报告 |
| `mcp` | 通过 stdio、Streamable HTTP 或旧 HTTP+SSE 运行 MCP 服务 |

## 任务配方

下面的地址、节与函数名都是示例；真实值请从 `functions` 或 `sections` 取。

### 读取一个值

```sh
reify extract "$FILE" --addr 0x3040 --kind u32 --json
reify extract "$FILE" --addr 0x3040 --kind bytes --size 32 --context 8 --json
reify extract "$FILE" --range 0x3040:0x3060 --kind bytes --json
reify extract "$FILE" --addr 0x18 --kind u64 --file-offset --json
reify extract "$FILE" --section .rodata --kind bytes --size 16 --json
reify extract "$FILE" --addresses 0x3040,0x3050 --kind string_c --json
printf '0x3040\n0x3050\n' > /tmp/addrs.txt
reify extract "$FILE" --addrs-file /tmp/addrs.txt --kind string_c --json
```

类型：`string_c`、`string_fixed`、`bytes`、`u8`/`u16`/`u32`/`u64`、
`i8`/`i16`/`i32`/`i64`、`f32`、`f64`、`ptr`。

### 枚举字符串与常量

```sh
reify strings "$FILE" --min-len 8 --section .rodata --limit 20 --json
reify strings "$FILE" --used-by main --with-refs --json
reify strings "$FILE" --filter 'value contains Authorization' --fields address,section,value --format table
reify search "$FILE" --value 'Basic realm' --kind string_c --substring --around 8 --json
reify search "$FILE" --value '^Usage:' --regex --json
reify search "$FILE" --value 0x1000 --kind u32 --json
reify constants "$FILE" --value 'credential' --substring --with-refs --json
```

### 反汇编、lift 与伪 C

```sh
FUNC=$(reify functions "$FILE" --limit 1 --jq '.functions[0].name' --jq-lines)
SECOND=$(reify functions "$FILE" --limit 2 --jq '.functions[1].name' --jq-lines)
ADDR=$(reify functions "$FILE" --limit 1 --jq '.functions[0].address' --jq-lines)
RANGE=$(printf '0x%x:0x%x' "$ADDR" "$((ADDR + 0x20))")

reify disasm "$FILE" --func "$FUNC"
reify disasm "$FILE" --func "$FUNC" --annotate calls,imports,strings --json
reify disasm "$FILE" --funcs "$FUNC,$SECOND" --json
reify disasm "$FILE" --range "$RANGE" --resolve-targets --json
reify disasm "$FILE" --all --lines 1-200 --format text
reify lift "$FILE" --func "$FUNC" --mode source --json
reify source "$FILE" --func "$FUNC" --code-only --line-addresses --json
reify trace "$FILE" --addr "$ADDR" --json
DATA=$(reify sections "$FILE" --name .data --jq '.sections[0].vaddr' --jq-lines)
reify table "$FILE" --addr "$DATA" --stride 32 --count 8 \
  --field name:ptr@0 --field value:u64@8 --json
```

`lift` 只解析 `--func` 指定的函数体。`--callees`、`--callers` 与
`--class-scope` 只把元数据加到 `related_functions`，不会解析另一个函数体。
`--mode` 取 `asm`、`lowir`、`ssair`、`source` 或 `all`。`trace --func NAME
--line N` 映射一条伪 C 行；请选源码中渲染为代码的行。

### 查找引用

```sh
ADDR=$(reify functions "$FILE" --limit 1 --jq '.functions[0].address' --jq-lines)
NEXT=$(reify functions "$FILE" --limit 2 --jq '.functions[1].address' --jq-lines)

reify xref "$FILE" --addr "$ADDR" --json --progress=false
reify xref "$FILE" --addresses "$ADDR,$NEXT" --json --progress=false
printf '%s\n%s\n' "$ADDR" "$NEXT" > /tmp/addrs.txt
reify xref "$FILE" --addrs-file /tmp/addrs.txt --json --progress=false
reify xref "$FILE" --from-strings 'Usage' --with-values --json
reify explain "$FILE" --addr "$ADDR" --json
reify verify "$FILE" --addr "$ADDR" --debug-file auto --json
```

`--from-strings` 接受镜像中存在的任意值；`'Usage'` 只是示例。

按函数统计引用数量时，保持一次扫描：

```sh
reify xref "$FILE" --addresses 0x3040,0x3050 --json --progress=false \
  --jq '.xrefs | group_by(.function_name) | map({name:.[0].function_name, n:length})'
```

### Java、.NET CIL、WebAssembly 与裸固件

```sh
# Java / MR-JAR / Fat-JAR / WAR / Java 22-24（纯 Go 零 JDK）
JAR=/path/to/app.jar
reify java "$JAR" --json
reify java "$JAR" --jdk-version 21 --class com.example.App --source --json

# .NET ECMA-335 CIL 元数据与 C# 方法体反编译
reify detect app.exe --detail summary --json
reify source app.exe --func 'Namespace.Program::Main' --json

# WebAssembly Core 1.0 与 eBPF / sBPF
reify source module.wasm --func add1 --json
reify disasm prog.bpf.o --json

# 裸固件加载（Raw Binary / Intel HEX / Motorola S-Record / Cortex-M）
reify detect firmware.bin --loader raw --arch cortex-m --bits 32 --endian little --base-addr 0x08000000 --json
reify detect firmware.hex --arch cortex-m --json
reify disasm firmware.srec --arch cortex-m --func Reset_Handler --json

# 自包含伪 C 导出（自动打包传递可达内部被调函数）
reify source "$FILE" --self-contained --no-cache
```

### 持久项目

```sh
STORE=/tmp/reify-store
reify project create "$FILE" --store "$STORE" --json
reify project list --store "$STORE" --json
reify project analyze <id> --all --store "$STORE" --json
reify project read <id> --func main --mode source --store "$STORE" --json
reify project stats --store "$STORE" --json
reify project gc --max-size 2GB --older-than 7d --store "$STORE" --json
reify project clear --binary "$FILE" --store "$STORE" --json
```

`--store` 默认是 `$YAKIT_HOME/reify-projects` 或
`~/yakit-projects/reify-projects`。

### 批量

```sh
reify batch --file requests.json --json
echo '["sections", "/bin/ls"]' | reify batch
```

请求可以是 JSON 数组、每行一个请求（JSONL）或 `{"requests": [...]}`。每个
请求是 `{"id": "...", "args": [...]}` 或裸 args 数组。`results[i].report`
与单命令信封完全一致；全部成功时退出码为 0，输入格式错误为 2，任一请求
失败为 5。`--fail-fast` 把后续请求标为 skipped。

### MCP 与版本

```sh
reify mcp
reify mcp --listen 127.0.0.1:7331
reify version
reify --help
```

## 输出信封

成功的 JSON 响应包含 `schema_version: 1`、`ok: true`、`command`、`input`、
`stats`、`truncated`、`diagnostics` 与命令专属字段。失败时形状不变，只是
`ok: false` 并带 `error.code`。列表默认完整；被 limit、`--summary` 或节
截断时，都会写进 `truncated`，并在 `stats.*_total` 与 `stats.*_returned`
之间体现。

`stats` 是扁平结构，只有 `stats.boundaries.*` 与 `stats.clipped` 例外。
两个入口测量的是同一份 JSON 值：列表被 limit、`--summary` 或节截断时，
`clipped` 为 true。位置参数路径与 `--file PATH` 可互换；接受地址的地方
`--addr` 与 `--address` 同义。拼错的 flag 是用法错误（rc=2），并给出建议，
不会降级为警告。

| 关注点 | 参数 | 行为 |
| --- | --- | --- |
| 信封 | `--json` | 统一 JSON 信封 |
| 选择 | `--fields A,B` | 只保留列表记录与信封中的这些字段 |
| 过滤 | `--filter K=V` | 运算符 `=`、`!=`、`>=`、`<=`、`>`、`<`、`contains`、`~`、`!~`；`key!=value` 与 `key=!value` 为排除 |
| 排序 | `--sort FIELD[:asc\|desc]` | 分页前排序 |
| 分页 | `--limit N`、`--offset N` | 默认 200（`0` 仍为 200）；`-1` 表示全部；`detect` 默认上限 `4096`（`--limit -1` 输出全部）；`symbols` 默认全部 |
| 切片 | `--lines A-B` | `disasm` 的 1 基闭区间；`A-` 到最后一行 |
| 概览 | `--summary` | 保留计数与大列表的首尾样本 |
| 细节 | `--detail summary\|body\|full` | 与对应 CLI 命令默认一致：`structs` 为 `summary`，其余为 `full` |
| 地址 | `--hex` | 结构化输出中的地址与偏移以 `0x` 字符串显示 |
| 查询 | `--jq EXPR`、`--jq-lines [EXPR]` | `--jq` 作用于完整信封；`keys` 列出顶层字段；`--jq-lines` 每行一个原始结果 |
| 证据 | `--save`、`--deterministic` | 写入按内容寻址的报告缓存；`--deterministic` 去掉计时 |
| 时间 | `--timeout DURATION` | 单次调用超时，默认 10m；`detect` 60s，`java` 5m |

退出码：`0` 成功，`1` 内部错误，`2` 用法错误，`3` 输入不存在，`4` 不支持的
输入，`5` 后端失败，`6` 超时。

后端：原生/固件/eBPF/sBPF/WebAssembly/嵌入式与 VLIW DSP
（`ELF`/`PE`/`Mach-O`/`COFF`/`ar`/`MZ`/`raw`/`ihex`/`srec`/`wasm`，**24 个注册架构解析器**）
走 yaklang `common/yak/reify`；`.class`/`.jar`/`.war`/`MR-JAR`/`.jmod`/`.apk`/`.dex`
走 `github.com/yaklang/javajive`（`v1.4.1`）；`.NET` ECMA-335 元数据与 CIL-to-C# 反编译走
`internal/backend/dotnet`。

## 执行准则

先把 reify 的输出控制用好，再把 JSON 交给另一个解析器。用 `--filter`、
`--fields`、`--sort` 与 `--format` 选择行、列与顺序；用 `--jq` 生成派生
形状。JSON 只作为证据保存（`--save --deterministic`），不要当作
`grep`/`awk` 的中间文件。

| 错误做法 | 正确做法 | 原因 |
| --- | --- | --- |
| 保存 `sections --json`，再用 `jq`/`awk` 选可执行节 | `reify sections "$FILE" --exec --fields name,vaddr,offset --format table` | 一个进程、无临时文件，直接使用加载器的可执行事实。 |
| 分别保存 `disasm`、`functions`、`relocs`、`symbols` 再 awk 关联名字 | `reify disasm "$FILE" --func main --annotate calls,imports,strings --format text` | 边界与重定位槽只解析一次；target/bytes 保持一致。 |
| 对每个函数循环 `reify disasm --func` | `reify disasm "$FILE" --funcs sub_0x1d7470,sub_0x1d6e80 --json` | 一次加载镜像、一份合并报告，每行都带 `function`/`function_name`。 |
| 对每个地址循环 `reify extract --addr` | `reify extract "$FILE" --addrs-file /tmp/addrs.txt --kind string_c --context 8 --json`（也可用 `--addresses`、`--section`、`--range`） | 一次加载镜像，`extracts[]` 有序，共享 hash/节映射。 |
| 用 shell 循环执行不同命令 | `reify batch --file /tmp/requests.json` | 一个进程；`results[].report` 是单命令信封，并带每个请求的 `exit_code`。 |
| 保存 `xref --json`，再用 awk/grep/uniq 统计 | `reify xref "$FILE" --addresses 0x3040,0x3050 --fields from_address,function_name --format table` | 所有目标一次扫描；`--fields` 裁剪行；`coverage` 证明答案。 |
| 先 `strings --json` 再 grep，再逐个 extract | `reify constants "$FILE" --value 'Authorization' --substring --around 8 --json` 或 `reify strings "$FILE" --filter 'value contains Authorization' --fields address,section,value --format table` | 类型化节搜索直接给出地址、偏移与上下文；没有 JSON 转义或二进制误报。 |

## 基本逆向思路

按下面的顺序推进；问题已经足够窄时可以直接跳到对应命令。

1. `detect` 建立格式、架构、语言、运行时与计数。
2. `sections` 建立 `vaddr`/`offset`、可执行范围与 file-backed 范围。
3. `symbols` 与 `functions` 建立名字与边界；先信 `trusted`。
4. `strings`、`search` 与 `extract` 定位字符串、常量与单个值。
5. `xref` 找指令、重定位、GOT/PLT 与数据指针引用；`explain` 合并所在
   函数、节、符号与汇编。
6. `disasm`、`lift` 与 `source` 用能回答问题的表示读代码；`trace` 把源码
   行映射回机器字节。
7. 报告前用 `verify` 通过多条独立路径抽样一个地址。

## MCP

`reify mcp` 提供 32 个 JSON-RPC 工具。默认传输为 stdio；
`reify mcp --listen 127.0.0.1:7331` 在同一监听端口上提供两种 HTTP 传输：

- **Streamable HTTP**（MCP 2025-06-18 / 2025-03-26）：`/mcp`。
  `POST /mcp` 需要 `Content-Type: application/json`，且 `Accept` 同时列出
  `application/json` 与 `text/event-stream`。`initialize` 返回
  `Mcp-Session-Id`；后续请求携带该头与 `MCP-Protocol-Version`。请求默认
  返回 JSON。若 `Accept` 把 `text/event-stream` 的权重排在
  `application/json` 之前，服务端返回 SSE 响应流：工作中发送 keepalive
  注释，完成后发送一条携带 JSON-RPC 响应的 `message` 事件并关闭流。通知与
  客户端响应返回 `202 Accepted`，`DELETE /mcp` 结束会话。带
  `Accept: text/event-stream` 的 `GET /mcp` 打开会话级 SSE 流，接收服务器
  主动消息与 keepalive；当前工具面不产生服务器主动通知。
- **旧 HTTP+SSE**（MCP 2024-11-05）：`/sse` 与 `/messages`。
  `GET /sse` 先发送 `endpoint` 事件，给出 `/messages?sessionId=...`；
  `POST` 该地址返回 `202 Accepted`，结果通过 SSE `message` 事件发送。

非回环 `--listen` 地址需要 `--auth-token` 或 `REIFY_MCP_AUTH_TOKEN`
（Bearer）。所有 HTTP 请求校验 `Origin`；只接受回环来源。明文 HTTP 仅用于
本机或本机 TLS 反向代理。两种 HTTP 传输与 stdio 共用同一套 32 工具会话核心。

工具集对应 CLI 的数据面，
项目库拆成 `reify_project_create`、`reify_project_list`、
`reify_project_stats`、`reify_project_gc`、`reify_project_analyze` 与
`reify_project_read`。`batch` 只在 CLI 提供。

- `reify_constants` 是 `reify_search` 的旧名。
- `--detail` 与对应 CLI 命令默认一致（`structs` 为 `summary`，其余为 `full`），
  相同参数下 MCP 与 CLI 返回同一信封。
- 每个工具都返回与 CLI 相同的信封，包括 `stats`、`truncated` 与适用的
  `coverage`。

`scripts/mcp-smoke.py ./bin/reify` 通过 stdio 覆盖 `initialize`、
`tools/list`、`detect`、`structs` 与 Java。`go test ./internal/mcp` 另覆盖
两种 HTTP 传输、会话生命周期、Origin 与 Bearer 鉴权、请求限制和取消。

## Skill

`skills/reify/SKILL.md` 是面向代理的问题到命令手册：入口恢复、字符串与
引用、调用图、符号化、数据读取、批量地址、节转储、边界置信度、空结果
诊断、大文件、外部 debuginfo 与 DWARF 行号查找。

把 `skills/reify` 复制到代理的 skill 目录，或让代理指向本仓库并保证
`reify` 可解析。缺少 `reify` 时 skill 的 preflight 会停止。不要在 skill
目录放平台二进制：发布矩阵覆盖所有平台，skill 保持单个可评审文件。

## 数据与复现

`data/index.json` 记录样本、哈希、命令、耗时与状态（`data/schema.json` 是
schema）。`data/reports/` 下的报告是提交进仓库的 JSON；大二进制从不提交。
见 [data/README.md](data/README.md) 与 `scripts/collect-binary-data.sh`。

```sh
python3 -m json.tool data/index.json >/dev/null
# 重新采集一个样本（输出在 /mnt/data，不进仓库）
scripts/collect-binary-data.sh --out /mnt/data/scan-outputs/reify-data
```

## v0.4.0 实测指标基线

下表数据均在 `reify v0.4.0`（`--no-cache`、`go1.25.0 X:dwarf5`）上实测产出，完整 JSON
报告与 SHA-256 哈希提交在 `data/index.json` 与 `data/reports/`：

| 样本负载 | 命令 | `v0.4.0` 实测 | 关键特征与提升 |
| --- | --- | --- | --- |
| `libnode.so.108`（46 MiB C++ ELF64） | `detect --detail summary` / 默认 `4096` | `354 ms` / `538 ms` | `148,674` 符号、`86,328` 函数；直出 JSON（`2.15 MB`）消除 4 次 DOM 往返（`G01`） |
| `libz3`（23 MiB C++ ELF64） | `detect --detail summary` | `65 ms` | 恢复 `43,862` 个函数 |
| `librsvg2`（11 MiB Rust ELF64） | `detect --detail summary` | `336 ms` | `30,816` 个函数，准确识别 `language=rust` |
| `15,000` 状态平坦化（`fla-15000`） | `source --no-cache` | `1.34–1.45 s` | 产出 `11.33 MB` 伪 C；较 v0.1（`6.35 s`）提速 **4.4×**，较 v0.2（`3.37 s`）降耗 **57%**（`G02`） |
| `libsqlite3`（1.4 MiB PIC ELF64） | `detect` / `structs --max-structs 20` | `83 ms` / `1.43 s` | `3,923` 函数；有界扫描恢复 `87` 个结构体 |
| `71,000` 方法 `.NET` DLL | `detect --detail summary` / 默认 / `--limit -1` | `32 ms` / `49 ms` / `536 ms` | 4-byte Coded Index 快路径；完整 CIL 方法体 C# 反编译经 `.NET` SDK L2 重编译验证 |
| `libreoffice-uno.jar`（2.2 MiB JAR） | `java --max-classes 50` | `36 ms` | `3,438` 类，纯 Go `javajive v1.4.1`（Stage B 峰值 RSS 降幅 `69%–72%`，`379` 产物 / `1.60M` 类 / `72` 差分真值） |
| Deflate 嵌套 WAR（`G03`） | `java` + `BOOT-INF/classes` 遮蔽优先 | `2.21 s` | `433,189 / 433,189` 类零静默截断索引 |
| `ET_REL` `switch32.o` / `vtable.o` | `relocs --limit -1` | `24 ms` | 恢复 `34/34` `.rela.rodata` + 跳转表与 `3/3` 虚表重定位（`G10`） |
| `WASM` / Cortex-M `iHEX` / `.NET CIL` | `source` / `detect` | `23–24 ms` | 覆盖固件、P0、P1/P2 目标的 CLI/MCP 等价与 L2 编译执行闭环 |

## 验证

- `go test -count=1 ./...`
- `go vet ./...`
- `gofmt -l` 必须为空
- `GOEXPERIMENT=dwarf5 go build -trimpath -o bin/reify ./cmd/reify`
- `scripts/mcp-smoke.py ./bin/reify` 通过 stdio 覆盖 initialize、`tools/list`（32 工具）、
  detect、imports、debuglink、reachability 与边界检查
- `scripts/cross-arch-diff.sh` 覆盖 8 种 Linux CPU 架构 QEMU 差分（`amd64`、`386`、`arm64`、`arm`、`riscv64`、`mips64el`、`ppc64le`、`s390x`）
- `data/schema.json` 校验 `data/index.json`（22 份 `v0.4.0` 实测样本报告）

实测基线与已知失败见 [VERIFICATION.md](docs/VERIFICATION.md)。超时记录为
`status=timeout`，绝不报告为成功。

## 限制

- 暂无 Windows PDB 读取器；动态脚本语言（PHP/Python/JS/TS）显式返回 `unsupported_input`。
- `.NET CIL` 已支持 ECMA-335 元数据、Tiny/Fat 方法体解码、泛型、溢出检查与 `try`/`catch`/`finally` C# 反编译；编译器生成的 `async`/`await` 与 `yield` 状态机仍以底层 IL/goto 形态呈现，混合模式本机代码走 native 后端。
- Android `APK` / `DEX` 支持容器/魔数识别与索引；完整 Dalvik 方法体反编译仍在 `javajive` 持续演进中。
- WebAssembly Core 1.0、eBPF/sBPF 及 P1/P2 嵌入式与 VLIW DSP 架构对未实现扩展操作码输出结构化 `*-unsupported-opcode` 诊断并降级为 `OpTrap`。
- `xref` 覆盖直接指令、重定位、GOT/PLT 与数据指针引用；尚无全量调用图或二进制 diff，不可用字段均带原因。
- `structs` 默认执行有界扫描（`512` 函数 / `512 KiB`）并透明标记 `partial: true`；大镜像建议使用 `--func` / `--addr` / `--callees` 定向恢复。
- 目标落在选定边界子集之外时，`branch-target-outside-region` 的 owner 标签为部分结果。
- Bun/Node SEA/Deno 使用 `sections` + `search` + `extract` + `dump`；没有 `bun` 子命令，内嵌模块表为启发式结果。
- 大目标可能超过单次调用超时；调大 `--timeout` 或分页请求。

## 文档

- [ARCHITECTURE.md](docs/ARCHITECTURE.md) — 包边界与数据流
- [CLI-MCP-PARITY.md](docs/CLI-MCP-PARITY.md) — 命令与工具映射
- [SUPPORT.md](docs/SUPPORT.md) — 格式、架构与能力矩阵
- [REVERSE-ENGINEERING-WORKFLOW.md](docs/REVERSE-ENGINEERING-WORKFLOW.md) — 基本流程、抽样检查、证据等级、误报检查
- [ADDRESS-FIELDS.md](docs/ADDRESS-FIELDS.md) — `vaddr`、`offset` 与 `file_offset` 语义
- [AI-NATIVE.md](docs/AI-NATIVE.md) — 面向代理的工作流
- [VERIFICATION.md](docs/VERIFICATION.md) — 实测基线与已知失败
- [DOGFOOD-AUDIT.md](docs/DOGFOOD-AUDIT.md) — 真实二进制审计
- [PLAN.md](docs/PLAN.md) — 范围与切片
- [RELEASE.md](docs/RELEASE.md) — 发布流程
- [site/index.html](site/index.html) — 静态项目页

## 相关链接

- 官网 — https://reify.yaklang.com
- ssa.to — https://ssa.to
- yaklang — https://github.com/yaklang/yaklang
- javajive — https://github.com/yaklang/javajive（官网：https://javajive.yaklang.com）
- Releases — https://github.com/yaklang/reify/releases

## License

MIT，见 [LICENSE](LICENSE)。后端保留自己的许可证：yaklang（MIT），
javajive（见其 `LICENSE`）。
