<p align="center">
  <img src="assets/logo.svg" width="96" alt="reify logo">
</p>

<h1 align="center">reify</h1>

<p align="center">
  <a href="https://github.com/yaklang/reify/actions/workflows/ci.yml"><img
    src="https://github.com/yaklang/reify/actions/workflows/ci.yml/badge.svg"
    alt="CI status"></a>
</p>

<p align="center"><strong>后端驱动、面向 AI 的二进制逆向入口。</strong></p>

`reify` 是代理与工具使用的入口层。原生镜像调用
[yaklang reify](https://github.com/yaklang/yaklang)，Java 字节码调用
[javajive](https://github.com/yaklang/javajive)，再通过 CLI、MCP 与 skill
返回同一份稳定的 JSON 信封。

本仓库**不实现**解析器、结构恢复、lift 或反编译器。这些能力属于后端；
reify 只负责选择后端、限制请求范围、保证结果可复现。

> **状态：v0.2 入口准备。** 当前可运行 `detect`、`structs`、`lift`、`source`、
> `java`、`disasm`、`functions`、`symbols`、`sections`、`xref`、`extract`、
> `constants`、`explain`、`relocs`、`dynamic`、`strings`、`imports`、
> `debuglink`、`dump`、`addr2line`、`mcp`、`version`。`capabilities`、`index`、`show`、`search`、
> `evidence`、`program`、`job` 仍是冻结的 v0.2 契约。

> **CI 说明：** 仓库检查与 Go 测试都会运行。`go.mod` 固定公开的
> yaklang 与 javajive 版本，不需要后端仓库变量。

## 为什么需要入口层

| 关注点 | 归属 |
| --- | --- |
| ELF / PE / Mach-O 加载、符号、反汇编、LowIR、SSA | yaklang `common/yak/reify` |
| 结构恢复 | yaklang `common/yak/reify/core/structrecover` |
| Java class 解析与反编译 | `yaklang/javajive` |
| 选择、限制、JSON 信封、MCP、skill、证据 | 本仓库 |

依赖方向固定：

```text
cmd/reify  ->  internal/cli  ->  internal/service  ->  internal/backend/{native,java}
MCP server ->  internal/mcp  ->  internal/service
                                      ->  schema
```

## 安装

目前还没有公开 release。首个 tag 之后使用：

```sh
curl -fsSL https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.sh | sh
```

脚本按 `linux`/`darwin` 与 `amd64`/`arm64` 选择产物，校验
`sha256sums.txt`，默认安装到 `~/.local/bin`。可用 `REIFY_VERSION`、
`REIFY_INSTALL_DIR`、`REIFY_REPO` 覆盖。Windows 请下载对应的 `.zip`，
解压 `reify.exe` 并加入 `PATH`；shell 安装脚本只覆盖 Linux 与 macOS。

### 从源码构建

要求 Go 1.25+、C 工具链与 PCRE2（必须启用 cgo）。

```sh
git clone https://github.com/yaklang/reify
cd reify
go build -o bin/reify ./cmd/reify
./bin/reify version
```

该提交进入默认分支后，`go install github.com/yaklang/reify/cmd/reify@latest`
可用。仍需要 cgo 与 PCRE2。

`go.mod` 固定 `github.com/yaklang/yaklang` 与
`github.com/yaklang/javajive` 的版本。本地开发可以临时加一条
`replace github.com/yaklang/yaklang => /home/wlz/Developer/yaklang-workspace/feat-reify-lazy-binary-store`；
构建前先确认它指向该 worktree。

## 命令

### 当前 checkout 可运行

先设置样本路径。`main` 只是示例；被 strip 时，从 `symbols` 或 `functions`
取真实名字。

```sh
FILE=/bin/ls
JAR=/path/to/app.jar

# 元数据与地址空间（detect 含入口和 ELF header 字段）
reify detect "$FILE" --detail summary --json
reify detect "$FILE" --jq '{entry,entry_point,build_id,debuglink,comment}' --json
reify entry "$FILE" --debug-file auto --json
reify sections "$FILE" --exec --program-headers --format table
reify symbols "$FILE" --include dynamic,local --debug-file auto --max-symbols -1 --json
reify functions "$FILE" --limit 20 --json
reify functions "$FILE" --view fde --count --json
reify dynamic "$FILE" --json
reify relocs "$FILE" --limit 20 --json
reify dump "$FILE" --section .rodata --max-bytes 64 --format text
reify addr2line "$FILE" --addr 0x3040 --json

# 字符串、常量与引用
reify strings "$FILE" --min-len 8 --limit 20 --json
reify constants "$FILE" --value 'Basic realm' --kind string_c --substring --around 8 --json
reify constants "$FILE" --value 'credential' --substring --with-refs --json
reify extract "$FILE" --addr 0x3040 --kind u32 --json
reify extract "$FILE" --addr 0x3040 --kind bytes --size 32 --context 8 --json
reify extract "$FILE" --range 0x3040:0x3060 --kind bytes --json
reify extract "$FILE" --addr 0x18 --kind u64 --file-offset --json
reify extract "$FILE" --section .rodata --kind bytes --size 16 --json
reify extract "$FILE" --addresses 0x3040,0x3050 --kind string_c --json
printf '0x3040\n0x3050\n' > /tmp/addrs.txt
reify extract "$FILE" --addrs-file /tmp/addrs.txt --kind string_c --json
reify xref "$FILE" --addr 0x3040 --json --progress=false
reify strings "$FILE" --match-regex 'credential' --with-refs --json
reify xref "$FILE" --addresses 0x3040,0x3050 --json --progress=false
reify xref "$FILE" --addrs-file /tmp/addrs.txt --json --progress=false
reify explain "$FILE" --addr 0x3040 --json
reify verify "$FILE" --addr 0x3040 --debug-file auto --json
reify calls "$FILE" --func main --direction both --depth 1 --sites --json
reify calls "$FILE" --func @0x3040 --depth 2 --reverse --json
reify calls "$FILE" --all --json
reify dynamic "$FILE" --reachability --limit 20 --json
reify functions "$FILE" --check-boundary --json
reify table "$FILE" --addr 0x4ad0a0 --stride 32 --count 2 --field name:ptr@0 --field value:u32@8 --json

# 代码与布局
reify disasm "$FILE" --func main --format text
reify disasm "$FILE" --func main --json --annotate calls,imports,strings
reify imports "$FILE" --with-plt --json   # 每行带 plt、plt_name、got；module 是 library 的别名
reify debuglink "$FILE" --verify --json
reify disasm "$FILE" --address 0x3040 --size 0x80 --format text
reify disasm "$FILE" --range 0x3040:0x30c0 --resolve-targets --format text
reify disasm "$FILE" --all --out /tmp/all.dis
reify source "$FILE" --func main --detail body
reify source "$FILE" --func main --data external --save /tmp/source.json
reify source "$FILE" --func main --code-only --detail body
reify source "$FILE" --func main --sourcemap --json
reify trace "$FILE" --addr 0x3040 --json
reify trace "$FILE" --func main --line 42 --store /tmp/reify-store --json
reify lift "$FILE" --func main --mode ssair --json
reify structs "$FILE" --min-fields 2 --max-structs 20 --json

# Java
reify java "$JAR" --max-classes 20 --json
reify java "$JAR" --class com.example.App --source --json

# 缓存与持久项目
reify functions "$FILE" --store /tmp/reify-store --cache-status --json
reify project create "$FILE" --store /tmp/reify-store --json
reify project list --store /tmp/reify-store --json
reify project analyze <id> --func main --store /tmp/reify-store --json
reify project read <id> --func main --mode source --store /tmp/reify-store --json
reify project list --store /tmp/reify-store --json
reify project stats --store /tmp/reify-store --json
reify project gc --max-size 2GB --older-than 7d --store /tmp/reify-store --json
reify project clear --binary "$FILE" --store /tmp/reify-store --json

# 服务与身份
reify mcp
reify version
reify --help
```

### 第三轮参数

| 命令 | 新字段或参数 | 用途 |
| --- | --- | --- |
| `detect` | `entry`、`entry_point`、`elf_header` | 入口和 `e_entry`/`e_phoff`/`e_shoff` 等 ELF header 字段 |
| `disasm` | `instructions[]`、`--annotate calls,imports,strings` | 结构化指令和 call/import/string 目标 |
| `xref` | `coverage`、`--addresses`、`--addrs-file` | 扫描覆盖统计和批量目标地址 |
| `extract` | `--addresses`、`--addrs-file`、`--section`、`--context`、`--range`、`--file-offset` | 批量、上下文窗口、按节/范围读取、ELF header 读取 |
| `constants` | `--around N` | 每个匹配前后的上下文窗口 |
| 分页列表 | `stats.returned`、`stats.limit` | 明确的当前页大小；`0` 保持 200，`-1` 表示全部 |

### 第四轮参数

| 命令 | 新字段或参数 | 用途 |
| --- | --- | --- |
| `entry` | `entry_report`、`--debug-file` | 入口桩、`__libc_start_main` 调用点与 `rdi` main 候选 |
| `calls` | `--direction`、`--depth`、`--sites` | 一层调用者/被调用者、调用点与解析状态 |
| `sections` | `--program-headers`、`type_name`、`entsize`、`link`、`info`、`size` | 节与 program header 结构；`size` 为声明大小（readelf 的 Size 列） |
| `symbols` | `--include`、`--debuglink`、`--debug-file`、`source` | 本地/动态符号与外部调试文件 |
| `functions` | `--view fde`、`--count`、`has_fde` | 原始 `.eh_frame` FDE 列表与计数 |
| `disasm` | `--all`、`--range`、`--resolve-targets`、`--out`、`function` | 有界或全量反汇编，目标解析 |
| `strings` | `--match`、`--match-regex`、`--exact`、`--count`、`--used-by`、`--with-refs` | 过滤字符串并带引用 |
| `constants` | `--with-refs`、`--with-xrefs` | 每条常量带直接引用 |
| `addr2line` | `--debug-file`、`--inline` | 外部 DWARF 行号与内联栈 |
| `verify` | `--debug-file` | 地址多路径核验，含行号表 |
| `table` | `--field NAME:TYPE@OFFSET`、`--resolve-relocations` | 固定步长对象表解码 |

### 第五轮参数

| 命令 | 新字段或参数 | 用途 |
| --- | --- | --- |
| `calls` | `--all`、`--reverse`、`--depth N`、`--func @0xADDR` | 全量边表、调用者方向、多跳深度与地址焦点 |
| `dynamic` | `--reachability`、`reachability[]`、`stats.reachability_total` | 哪些导入符号被调用、来自哪里 |
| `functions` | `--check-boundary`、`--addr`、`boundary_issues[]` | 重叠、零长度与重复边界证据 |
| `source`、`lift` | `--code-only` | 把内联数据初始化替换成一行说明 |

### 第六轮参数

| 命令 | 新字段或参数 | 用途 |
| --- | --- | --- |
| `detect` | 默认返回全部函数、`--offset` | 不再静默截到 500；偏移同时跳过函数 |
| `--jq-lines` | `--jq-lines EXPR` | 表达式作为参数，不再被算成第二个输入 |
| `extract` | 始终返回 `extracts[]` | 单条与批量形状一致；`extract` 是首条记录 |
| `table` | `--allow-zero-rows`、`terminated`、`terminator`、`rows_scanned` | 遇全零终止项即停，并给出终止位置 |
| `--fields` | 顶层信封投影 | `detect --fields format,arch` 丢掉其余键 |
| `xref` | 数据命中的 `function_name`、`note`、`coverage.note` | 为存储型指针补容器与函数归属 |
| `verify` | `status`、`checks[].status/required` | 缺 DWARF 记为 `skipped`，不再判整体失败 |

### 第七轮参数

| 命令 | 新字段或参数 | 用途 |
| --- | --- | --- |
| `--jq-lines` | 表达式可放在输入路径前后 | 不再被当成第二个输入；`=` 写法无歧义 |
| `disasm` | `--lines A-B`、text 模式 `--offset/--limit` | 按 1 基行号切文本；JSON 同窗口切 `instructions[]` |
| `extract` | `extracts[].value` | 任意 kind 的取值统一放一个字段，类型字段保留 |
| `disasm --annotate-only` | 只输出注释行 | `--annotate strings --annotate-only` 不混入未注释指令和汇编文本 |

### 第八轮参数

| 命令 | 新字段或参数 | 用途 |
| --- | --- | --- |
| `detect` | `stripped`、`interpreter` | 替代 `file`：无 `SHT_SYMTAB` 为已 strip；`PT_INTERP` 给加载器路径，静态链接为空 |
| `calls` | `--help` 列出全部 `calls[]` 字段；`site_offset` 为文件偏移 | 查字段名不需再探 JSON key；`site_offset` 可直接喂给 `dump`/`extract --file-offset` |
| `--summary` | text 模式打印样本与全部 `stats.*` | 嵌套 `stats.boundaries.*` 直接可见，不必再看输出尾部 |
| `--jq` | `keys` 在任意命令返回信封顶层键 | `strings --jq keys` 不再返回 `[0]` |

### 第九轮参数

| 命令 | 新字段或参数 | 用途 |
| --- | --- | --- |
| `dump`、`disasm`、`detect` | `--file PATH` | 位置参数的文件名写法；两者同时给出时必须指向同一路径 |
| 所有地址参数 | `--addr` 与 `--address` | 任意命令统一可用，含 `extract`、`xref`、`explain`；两个不同值返回 rc=2 |
| 未知 flag | rc=2 用法错误 | 拼错的参数不再只警告后继续跑出误导性空结果 |
| `dump` | 必填目标 | 缺 `--section` 或 `--addr`/`--address` 时报用法错误并打印 usage |
| `disasm` | `--funcs A,B` | 一次加载、合并输出；每条指令带 `function`/`function_name`，text 每块前有 `; function` 头 |
| `sections` | `size` | 声明大小（ELF `sh_size`）；等于 `memory_size`，`.bss` 的 `file_size` 为 0 时仍非零 |

### 第十轮参数

| 命令 | 新字段或参数 | 用途 |
| --- | --- | --- |
| 所有报告 | `--hex` | 把 `address`、`file_offset`、`section_offset`、`vaddr`、`offset` 和指针字段输出为 `0x…` 字符串；大小和计数仍是数字 |
| `--jq` | `hex` 函数 | `hex(.address)` 或 `.address | hex`，uint64 高半区不丢精度 |
| `sections` | `address`、`file_offset` | `vaddr` 和 `offset` 的规范别名 |
| `constants`、`strings` | `value`、`size` | `constants[].value` 镜像 `preview`；`strings[].size` 镜像 `length` |
| `dump` | `--format text --json` 为 rc=2 | text 是十六进制清单；JSON 信封读 `dump.lines` |
| `dump` | `section` 由地址回填 | `.bun` 内的范围不再输出空节名 |
| `batch` | `--file PATH`、`--fail-fast` | 一个进程跑多条命令；`results[].report` 就是单命令信封 |

### 第十二轮参数

| 命令 | 新字段或参数 | 用途 |
| --- | --- | --- |
| `batch` | `--file` 后接 `--jq-lines EXPR` | 独立表达式不再被当成输入路径 |
| `--jq` | `hex()` 接受 `0x` 字符串 | 与 `--hex` 可组合；错误信息给出可用形式 |
| `--jq-lines` | 顶层逗号表达式 | `.xrefs|length, .coverage` 作为两个表达式逐行输出 |
| `disasm` | `--addr A` 省略 `--size`；`--func 0xADDR`/`@0xADDR` | 自动反汇编地址所在函数 |
| `source` | `--help` 列出 `--sourcemap`；`--detail body` 不内联数据 | body 用一行说明替代数据数组；映射参数可发现 |
| `--summary` | 保留关键节与 `stats.sections_omitted` | `.text`、`.rodata`、`.data`、`.bun` 不再被隐藏 |
| `xref` | `--help` 说明 `from`/`to` | 记录没有 `address` 字段 |
| MCP | `summary` 参数 | 与 CLI 相同的样本、关键节与计数 |

### 第十二轮修复

| 命令 | 变化 | 用途 |
| --- | --- | --- |
| `strings --match`、`--match-regex`、`--filter` | 显式空表达式返回 `usage_error` | 选项不会静默吞掉下一个 flag |
| `--filter` | `key!=value` 与 `key=!value` 精确排除 | `!~` 仍是子串排除 |
| `imports` | `imports[].module` | PE 称所属映像为 module，值与 `library` 相同 |
| `strings` | `coverage.note` | printable run 不是符号表；显式 `--section` 只覆盖所选节 |

### 第十一轮参数

| 命令 | 新字段或参数 | 用途 |
| --- | --- | --- |
| 所有数据命令 | `--store DIR` | 缓存根目录；为空时用 `project.DefaultStoreDir()` |
| 所有数据命令 | `--no-cache` | 绕过持久缓存，重新解析 |
| 所有数据命令 | `--refresh` | 重新计算并覆盖缓存 |
| 所有数据命令 | `--cache-status` | 增加 `cache.hit`、`key`、`project_id`、`report_path`、`analyzer_version`、`loader_version` |
| `strings` | `--used-by TEXT` 有界 | 只扫描匹配的函数符号区间；4 MiB 预算，超限设置 `stats.clipped` 与 `xref_scan_truncated`；stripped 镜像返回 `used_by_unavailable` |
| `project` | `create`、`list`、`stats`、`gc`、`clear`、`analyze`、`read` | 持久库；`list`/`stats` 合并显式项目与报告缓存条目；`gc` 支持 `--max-size`、`--older-than`，默认 dry-run，`--dry-run=false` 才删除；`clear --binary <sha256|path>` 删除单个二进制 |
| MCP | `reify_project_create/list/stats/gc/analyze/read` | 与 CLI 共用同一 service 路径，参数含 `store`、`no_cache`、`refresh`、`cache_status`；`clear` 无清理计划，只在 CLI 提供 |

报告缓存位于 `<store>/reports/<sha256>/<key>.json`。缓存键包含 analyzer 与
loader 的构建身份（模块版本、VCS commit、Go 版本）和所有影响结果的参数，
重新编译后不会命中旧分析。首次调用并行计算哈希与命令结果；命中时直接读
缓存信封，不加载二进制。`project analyze` 按函数保存汇编、LowIR 与源码；
`project read` 不再解析二进制。`project list` 与 `project stats` 同时统计只有
报告缓存知道的二进制，无论是否执行过 `create`，每个二进制只出现一行。
`--cache-status` 未命中时 `cache.reason` 给出原因：`no_cache`、
`versions_changed`、`options_changed`、`refresh`、`cache_disabled`。早期写入、
没有版本侧车的报告视为版本不符，一律不命中；`project list` 给这类行标注
`reason: legacy`，`project stats` 用 `legacy_binaries`、`legacy_entries` 与
`legacy_bytes` 单独计数，`project gc` 在 `--max-size` 淘汰时先清理它们。

问题到命令的完整对照与 sunshine/git 实测记录见
[docs/SKILL-COOKBOOK-TESTS.md](docs/SKILL-COOKBOOK-TESTS.md)。

Bun/Node SEA 不开子命令。用 `sections` + `constants` + `extract` + `dump`
处理，详见逆向流程。

### 执行准则

先用 reify 的输出控制，不要把 JSON 存盘后再交给 grep/awk 解析。用
`--filter`、`--fields`、`--sort`、`--format` 选择行、列和顺序；需要派生结构
时用 `--jq`。JSON 只作为证据保存（`--save --deterministic`），不要作为中间
文件再解析。

| 错误做法 | 正确命令 | 为什么更快更准 |
| --- | --- | --- |
| `sections --json` 存盘，再用 `jq`/`awk` 过滤可执行节 | `reify sections "$FILE" --exec --fields name,vaddr,offset --format table` | 一个进程、无临时文件，直接用 loader 的 executable 事实。 |
| 保存 `disasm`、`functions`、`relocs`、`symbols`，再用 awk 拼名字 | `reify disasm "$FILE" --func main --annotate calls,imports,strings --format text` | 边界和重定位槽一次解析，target/bytes 不会错位。 |
| 对每个函数循环 `reify disasm --func` | `reify disasm "$FILE" --funcs sub_0x1d7470,sub_0x1d6e80 --json` | 只加载一次镜像，合并成一份报告，每行带 `function`/`function_name`。 |
| 循环单地址调用 `extract` | `reify extract "$FILE" --addrs-file /tmp/addrs.txt --kind string_c --context 8 --json`（也支持 `--addresses`、`--section`、`--range`） | 镜像只加载一次，`extracts[]` 保持顺序并共享 hash 与节映射。 |
| 不同命令写 shell 循环 | `reify batch --file /tmp/requests.json` | 一个进程完成；`results[].report` 是单命令信封，每项带 `exit_code`。 |
| 保存 `xref --json`，再用 awk/grep/uniq 计数 | `reify xref "$FILE" --addresses 0x3040,0x3050 --fields from_address,function_name --format table` | 一次扫描覆盖全部目标，`--fields` 去噪，`coverage` 证明结果是否完整。 |
| `strings --json` 后 grep，再逐个 extract | `reify constants "$FILE" --value 'Authorization' --substring --around 8 --json`；或 `reify strings "$FILE" --filter 'value contains Authorization' --fields address,section,value --format table` | 类型化搜索直接给出地址、节内偏移和上下文，避免 JSON 转义和二进制误报。 |

需要按函数计数时，保持一次扫描：

```sh
reify xref "$FILE" --addresses 0x3040,0x3050 --json --progress=false \
  --jq '.xrefs | group_by(.function_name) | map({name:.[0].function_name, n:length})'
```

### 基本逆向思路

按这个顺序做；问题已经窄时可以直接跳到对应步骤：

1. `detect` 确认格式、架构、语言、运行时和统计。
2. `sections` 建立 `vaddr`/`offset`、可执行和 file-backed 范围。
3. `symbols` 与 `functions` 建立符号和函数边界；先信 `trusted` 边界。
4. `strings`、`constants`、`extract` 找字符串、常量和一个地址的值。
5. `xref` 找指令、重定位、GOT/PLT、数据指针引用；先读 `coverage`，再看
   `xrefs` 是否为空。`explain` 合并单地址事实。
6. `disasm`、`source`、`lift` 读调用、分支和数据流。
7. 用独立证据交叉检查，再写结论。

完整步骤、抽样校验、证据强度和误判排除见
[REVERSE-ENGINEERING-WORKFLOW.md](docs/REVERSE-ENGINEERING-WORKFLOW.md)。

没有 `reify bun` 子命令。Bun/Node SEA 用现有能力处理：`sections` 找 `.bun`
段，`constants` 找 shebang 和 `/$bunfs/root/chunk-`，`extract` 读模块范围，
`dump` 看原始字节。结果在第二条独立路径确认前只能算 partial。

### 输出控制

所有命令共用同一组参数：

```sh
--json                          # 强制完整 JSON 信封
--hex                           # 地址和偏移输出为 0x 字符串
--format json|table|tsv|text    # disasm/source/explain 默认 text
--fields name,vaddr,size     # 投影列表记录，同时裁剪顶层信封
--filter 'size>=16'             # =、!=、=!、>=、<=、>、<、contains、~、!~，可重复
--filter 'value contains realm' # 裸词匹配顶层字符串字段；~ 是不区分大小写的子串
--sort name[:asc|desc]
--limit N --offset N            # 对主列表分页；支持时 -1 表示全部
--jq '.sections[] | .name'
--jq-lines [EXPR]               # 每行一个原始结果；EXPR 等价于 --jq EXPR（路径前后均可）；顶层逗号分隔多个表达式
--summary
--detail summary|body|full
--save PATH                     # 先写完整报告，再应用 --detail
--deterministic                 # 清除耗时字段，便于逐字节比较
--loader elf|pe|macho|coff|archive|mz
--timeout 90s
```

位置参数与 `--file PATH` 等价；`--addr` 与 `--address` 在所有接受地址的命令
上互为别名。拼错的 flag 是用法错误（rc=2），会给出建议，不再只警告。

顺序：`filter -> fields -> sort -> offset/limit -> jq -> format`。

`disasm`、`source`、`explain` 默认输出可读文本；其他命令默认输出 JSON。
`--json` 始终输出完整信封。text 模式保留地址列，并把已知 call 目标显示为
符号，例如 `call sub_0x3974c60`。`disasm --json` 还输出 `instructions[]`：
`address`、`file_offset`、`bytes`、`text`、`target`、`target_kind` 和
`annotations`；`--annotate calls,imports,strings` 填充 import 与字符串注解。
`disasm` 默认返回全部指令；显式 `--limit` 只分页 `instructions[]`，并写入
`stats.returned`、`stats.total`、`truncated:["instructions"]` 和
`instructions_paged` 诊断。

输出要能自证：函数记录带 `source`、`trusted`、`confidence`；xref 记录用
`from`/`to`（没有 `address` 字段）并带 `confidence`，扫描带 `coverage`；constants/strings/extract 带 `source`、
`confidence`、`file_offset` 和 `section_offset`。抽样命令见
[REVERSE-ENGINEERING-WORKFLOW.md](docs/REVERSE-ENGINEERING-WORKFLOW.md)。

分页时不要只看当前页：

| 命令 | 主列表 | 总数 | 截断提示 |
| --- | --- | --- | --- |
| `functions` | `functions[]` | `stats.functions_total` | `stats.truncated_functions` / `truncated` |
| `symbols` | `symbols[]` | `stats.symbols_total` | `--max-symbols` / `truncated` |
| `strings` | `strings[]` | `stats.strings_total` | `truncated:["strings"]` |
| `xref` | `xrefs[]` | `stats.xrefs_total` | `coverage.complete`、`coverage.truncated`、`unmatched_targets` |
| `constants` | `constants[]` | `stats.constants_total` | `stats.returned`、`stats.limit` |
| `relocs` | `relocations[]` | `stats.relocations_total` | `stats.returned`、`stats.limit`、`truncated` |
| `disasm` | `instructions[]` | `stats.total` | `stats.returned`、`stats.limit`、`truncated:["instructions"]` |
| `detect` | `functions[]`、`symbols[]` | `stats.functions_total`、`stats.symbols_total` | `stats.clipped`、`truncated` |
| `dynamic` | `dynamic.symbols[]` | `stats.dynamic_symbols_total` | 当前页 |
| `dump` | `dump.lines[]` | `dump.size` | `--max-bytes` |

`--limit` 对分页列表默认 200；`0` 保持 200，`-1` 表示全部。`disasm`、`detect`
和 `symbols` 默认全部。`detect` 默认返回全部函数，除非显式指定 `--limit`。
`stats.returned` 与 `stats.limit` 显式给出当前页大小。

```sh
reify sections "$FILE" --filter 'executable=true' --fields name,vaddr --format table
reify functions "$FILE" --filter main --jq '.[] | {name, address}'
reify strings "$FILE" --filter 'value contains password' --limit 20 --json
reify strings "$FILE" --match credential --json
reify strings "$FILE" --match-regex '^Authorization:' --json
reify sections "$FILE" --jq '.[] | select(.vaddr == 0x400000) | .name'
reify xref "$FILE" --addr 0x3040 --sources insn --json --progress=false
```

`--jq` 使用完整信封路径（`.extract.string_value`、`.sections[]`）；表达式在
信封上失败时，会在主列表上重试。`--jq keys` 在任意命令返回信封顶层字段名；
`strings` 只有这一表达式走信封，其余仍用数组直接作用域。`--jq-lines` 按顶层
逗号拆分多个表达式，每个结果一行。`--summary` 保留首尾样本；对 `sections`
还保留 `.text`、`.rodata`、`.data`、`.bun`，并在 `stats.sections_omitted`
给出省略数。text 模式先打印样本，再逐行打印全部 `stats.*`，含嵌套
`stats.boundaries.*`。
`--hex` 只改表示：大小、长度、计数和 flags 仍是数字。`--jq 'hex(.address)'`
和 `--jq '.address | hex'` 在查询内格式化单个值。旧拼写保留规范别名：
`sections[]` 同时有 `vaddr`/`address` 与 `offset`/`file_offset`；`strings[].size`
等于 `length`；`constants[].value` 等于 `preview`；`extracts[].value` 镜像类型化
取值。逐命令字段表见 [docs/ADDRESS-FIELDS.md](docs/ADDRESS-FIELDS.md)。`--fields` 投影列表记录，同时裁剪顶层信封：
只保留请求的键，以及 `schema_version`、`ok`、`command`、`stats`、`truncated`、
`error` 和非空 `diagnostics`。`--jq-lines EXPR` 等价于 `--jq EXPR --jq-lines`；
表达式可放在输入路径前后，`--jq-lines=EXPR` 写法无歧义。`disasm` 文本输出
用 `--lines A-B` 或 `--offset/--limit` 按行分页；`--json` 用同一窗口分页
`instructions[]`。`extract` 在 `value` 里重复任意 kind 的取值。

### v0.2 契约示例

下面是入口层正在实现的准确命令形状。路径与参数来自本机真实样本；
标记为**契约**的命令尚未实现。

```sh
# 1. detect：目标与能力清单；不解析代码
reify detect /bin/ls --json

# 2. index（契约）：只读元数据的 unit 列表
reify index /bin/ls --kind function --limit 20 --json

# 3. show（契约）：单 unit；summary 不解析代码
reify show /bin/ls --unit unit:fn:0x341e:error_at_line --detail summary --json

# 4. lift：单函数；当前二进制用 --func
reify lift /bin/ls --func error_at_line --mode lowir --json

# 5. search（契约）：在 lift 后的 SSA 上执行 SyntaxFlow
reify search /bin/ls --query 'memcpy(* as $args) as $call' --limit 20 --json

# 6. evidence（契约）：内容寻址的观察
reify evidence put --from data/reports/ls-detect.json --dir .reify --json

# 7. program（契约）：保存 SSA program，供重复 search
reify program save /bin/ls --name ls-ssa --json
```

懒加载、后台任务、handle、缓存键与首屏目标的契约在
[AI-RE-DESIGN.md](docs/AI-RE-DESIGN.md#4-懒加载与后台任务)。

## JSON 信封

数据命令默认返回这个 JSON 信封。`disasm`、`source`、`explain` 默认输出文本；
加 `--json` 才输出信封；MCP 始终返回信封。共享结构如下：

```json
{
  "schema_version": 1,
  "ok": true,
  "command": "detect",
  "backend": "yaklang.reify",
  "detail": "summary",
  "input": {"path": "/bin/ls", "sha256": "..."},
  "kind": "native",
  "format": "elf",
  "arch": "amd64",
  "stats": {"symbols_total": 247, "functions_total": 2},
  "diagnostics": [],
  "truncated": []
}
```

稳定 ID 规则见 [AI-RE-DESIGN.md](docs/AI-RE-DESIGN.md#65-id-规则)：
`tgt:sha256:…`、`unit:fn:…`、`unit:method:…`、`ev:sha256:…`，以及执行句柄
`job:<ULID>`。

## MCP

```sh
reify mcp
```

当前有 25 个数据工具：`reify_detect`、`reify_entry`、`reify_calls`、
`reify_structs`、`reify_lift`、`reify_source`、`reify_trace`、`reify_java`、`reify_symbols`、
`reify_functions`、`reify_sections`、`reify_relocs`、`reify_dynamic`、
`reify_imports`、`reify_debuglink`、`reify_strings`、`reify_dump`、
`reify_addr2line`、`reify_constants`、`reify_xref`、`reify_explain`、
`reify_extract`、`reify_disasm`、`reify_verify`、`reify_table`。`reify batch`
仅 CLI：它在进程内运行其它命令，MCP 客户端用 JSON-RPC 批量请求。v0.2
契约新增 `reify_capabilities`、`reify_index`、`reify_show`、`reify_search`、
`reify_evidence`、`reify_program`，以及控制面工具 `reify_job`。

MCP 默认 `detail=summary`；`reify_explain` 省略 `detail` 时保留完整合并结果；`tools/list` 返回 JSON Schema；stdout 只走
JSON-RPC。冒烟测试：

```sh
go build -o bin/reify ./cmd/reify
python3 scripts/mcp-smoke.py ./bin/reify
```

## Skill

代理使用的 skill 在 [skills/reify/SKILL.md](skills/reify/SKILL.md)。它覆盖完整
命令面、每个命令的可复制示例、输出控制与分页、基本逆向流程和证据纪律，是
当前 checkout 的操作指南，不是工具名清单。

先安装二进制，再安装 skill。首个 release 之前，按上面的源码方式构建，
并把 `bin/reify` 加入 `PATH`：

```sh
curl -fsSL https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.sh | sh
npx skills add yaklang/reify --skill reify -g -y
```

`npx skills add` 只复制 `skills/reify/SKILL.md`；它不会安装 `reify` 二进制，
也不会把二进制加入 `PATH`。skill 的 preflight 会在缺失时停止。不要把各平台
二进制放进 skill 目录：发布矩阵按平台提供二进制，skill 保持单文件可审阅。

## 数据与复现

`data/index.json` 记录样本、hash、命令、耗时与状态。`data/reports/` 提交 JSON
报告；大二进制不入库。见 [data/README.md](data/README.md) 与
`scripts/collect-binary-data.sh`。

```sh
python3 -m json.tool data/index.json >/dev/null
# 重新采集一个样本（输出在 /mnt/data，不进仓库）
scripts/collect-binary-data.sh --out /mnt/data/scan-outputs/reify-data
```

## 验证

- `go test -count=1 ./...`
- `go vet ./...`
- `gofmt -l` 必须为空
- `scripts/mcp-smoke.py` 覆盖 initialize、`tools/list`、detect、structs、Java
- `data/schema.json` 校验 `data/index.json`

实测基线与已知失败见 [VERIFICATION.md](docs/VERIFICATION.md)。超时记录为
`status=timeout`，不写成成功。

## 限制

- 没有 PDB、CIL、APK、DEX 后端。
- `xref` 覆盖指令、重定位、GOT/PLT 和数据指针的直接引用；没有完整调用图、
  二进制 diff 或持久索引。不可用字段必须带原因。
- `structs` 是全程序操作，可能很慢；先 `detail=summary`，必要时 `--save`。
- `branch-target-outside-region` 的 owner 注解在目标不在当前边界子集时
  只是部分完成。
- Bun/Node SEA/Deno 用 `sections` + `constants` + `extract` + `dump` 处理；
  没有 `bun` 子命令。内嵌模块表是启发式结果。
- 大目标可能超时；后台 job/handle 的设计见设计文档。
- darwin 与 windows-arm64 构建在产出前保持 `unverified`。

## 文档

- [REVERSE-ENGINEERING-WORKFLOW.md](docs/REVERSE-ENGINEERING-WORKFLOW.md) — 基本流程、抽样校验、证据强度与误判排除
- [WRITE-INTERFACE-ASSESSMENT.md](docs/WRITE-INTERFACE-ASSESSMENT.md) — 写/修改能力评估、风险与最小接口（仅评估）
- [CLI-MCP-PARITY.md](docs/CLI-MCP-PARITY.md) — 命令/工具集合、等价测试与 stdio 记录
- [AI-RE-DESIGN.md](docs/AI-RE-DESIGN.md) — AI 工作流、工具面、懒加载与后台任务、品牌、迁移
- [ARCHITECTURE.md](docs/ARCHITECTURE.md) — 包边界
- [AI-NATIVE.md](docs/AI-NATIVE.md) — 机器接口设计
- [SUPPORT.md](docs/SUPPORT.md) — 支持矩阵与能力归属
- [INVENTORY.md](docs/INVENTORY.md) — 后端能力盘点
- [PLAN.md](docs/PLAN.md) — 范围与切片
- [RELEASE.md](docs/RELEASE.md) — 发布流程
- [site/index.html](site/index.html) — 静态项目页面

## 相关链接

- ssa.to — https://ssa.to
- yaklang — https://github.com/yaklang/yaklang
- javajive — https://github.com/yaklang/javajive
- Releases — https://github.com/yaklang/reify/releases

## License

MIT，见 [LICENSE](LICENSE)。后端保留各自许可证：yaklang（MIT），javajive
见其 `LICENSE`。
