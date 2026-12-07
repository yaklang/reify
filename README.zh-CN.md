# reify

**单文件、为 AI agent 优化的二进制逆向入口。** `reify` 不重写解析器：原生二进制交给
[yaklang reify](https://github.com/yaklang/yaklang)，Java 字节码交给
[javajive](https://github.com/yaklang/javajive)，自己只做输入识别、分派、统一 JSON
schema 和 CLI/MCP/skill 封装。本仓库不实现解析、结构恢复、lift 或反编译；这些能力属于两个后端。

```bash
curl -fsSL -O https://github.com/wlingze/reify/releases/latest/download/reify-linux-amd64.tar.gz
tar -xzf reify-linux-amd64.tar.gz && chmod +x reify-linux-amd64
./reify-linux-amd64 detect /bin/ls --json
```

不需要 JDK、ANTLR 运行时、数据目录或共享库。下载一个文件即可运行。构建期需要 cgo，
原因仅是 yaklang SSA 依赖里的 PCRE2 绑定；Linux 发布产物是静态链接。边界见
[DISTRIBUTION.md](docs/DISTRIBUTION.md)。

## 定位

市面上的逆向 CLI 主要给人看。agent 需要稳定字段名、稳定 ID、可控输出和可分支的错误码。
`reify` 把解析/反编译留在后端，在上面加一层 agent 契约：

| agent 需求 | reify 的做法 | 状态 |
| --- | --- | --- |
| MCP 一等公民 | 5 个工具、`structuredContent`、`isError`、稳定错误码 | 已实现 |
| 稳定句柄 | `sym:`、`fn:`、`struct:`、`class:`、`stack:` ID | 已实现 |
| 先索引 | `detect` 只给格式/架构/语言/计数，不返回函数体 | 已实现 |
| 按需展开 | `--func`、`--address`、`--struct`、`--class` | 部分 |
| 输出可控 | `--max-*`、`--offset`、`--detail=summary|full` | 部分 |
| 完整结果落盘 | `--save PATH`；MCP 始终返回结构化内容 | 已实现 |
| 确定性 | `--deterministic` 清除 timing 字段 | 部分 |
| 机器可读错误 | 稳定 `error.code` + 退出码 + diagnostics | 已实现 |

每条状态对应的证据和限制见 [docs/AI-NATIVE.md](docs/AI-NATIVE.md)。

## 能力

下表的解析、恢复、lift、反编译全部由后端实现。`reify` 只选择后端、调用公开 API、
裁剪输出，并映射到统一 schema。

| 能力 | 后端实现方 | 命令 / 工具 | 入口状态 |
| --- | --- | --- | --- |
| 格式、架构、语言、符号、函数 | yaklang reify | `detect` / `reify_detect` | ELF64 已验证 |
| 结构体与栈布局 | yaklang reify `core/structrecover` | `structs` / `reify_structs` | `/bin/ls` 已验证 |
| 反汇编 | yaklang reify `core/asm2lowir` | `disasm` / `reify_disasm` | 已验证 |
| lift 到 LowIR | yaklang reify `core/asm2lowir` | `lift --mode lowir` | 已验证 |
| lift 到 SSA | yaklang reify `core/lowir2ssa` | `lift --mode ssair` | 已验证 |
| 伪 C | yaklang reify `core/ssa2source` | `lift --mode source` | 上游已验证，本仓库已接 |
| Java 类/方法列表 | javajive | `java` / `reify_java` | 已验证 |
| Java 单类源码 | javajive | `java --class X --source` | 已验证 |
| 函数边界 | yaklang reify | `lift`/`structs` 内部 | 已验证 |
| DWARF / `.eh_frame` / 导出表 | yaklang reify | 后端加载 | 部分 |
| PDB | 无 | 无 | 上游未实现 |
| 调用图 / xref | 无 | 无 | 上游未实现 |
| 差异对比 | 无 | 无 | 上游未实现 |

完整状态、限制和测试依据见 [docs/SUPPORT.md](docs/SUPPORT.md)。CLI 与 MCP 都只调用
`internal/service`；只有适配器 import yaklang reify 与 javajive。恢复与反编译质量
由后端负责，不由本仓库实现。

## 安装

### 1. 一键脚本

```bash
curl -fsSL https://raw.githubusercontent.com/wlingze/reify/main/scripts/install.sh | sh
```

脚本按 `linux`/`darwin` 与 `amd64`/`arm64` 选产物，下载 `sha256sums.txt` 并校验，
默认装到 `~/.local/bin`。可用 `REIFY_VERSION`、`REIFY_INSTALL_DIR`、`REIFY_REPO`
覆盖。

### 2. 从 checkout 执行 `go install`

```bash
git clone https://github.com/wlingze/reify
cd reify
go install ./cmd/reify
```

需要 C 编译器（`CGO_ENABLED=1` + `gcc`/`clang`），原因同上。

`go install github.com/wlingze/reify/cmd/reify@latest` **目前不可用**：`go.mod`
把 yaklang replace 到包含 `core/structrecover` 的本地 checkout，而上游还没有包含
该包的 tag。先用 release 产物或本地 checkout，等上游打 tag。

### 3. 手动下载 Release

```bash
curl -fsSL -O https://github.com/wlingze/reify/releases/latest/download/reify-linux-amd64.tar.gz
curl -fsSL -O https://github.com/wlingze/reify/releases/latest/download/sha256sums.txt
sha256sum -c sha256sums.txt --ignore-missing
tar -xzf reify-linux-amd64.tar.gz
./reify-linux-amd64 --version
```

`reify --version` 输出版本、commit、构建时间、Go 版本和目标平台。

## 从源码构建

```bash
git clone https://github.com/wlingze/reify
cd reify
export GOCACHE=/mnt/work/cache/go-build
export GOMODCACHE=/mnt/work/cache/go-mod
go build -trimpath -ldflags "-s -w" -o bin/reify ./cmd/reify
```

仓库里的 `go.mod` 指向本地 yaklang / javajive checkout。构建前把两行 `replace`
改成你的路径。发布构建：

```bash
go build -trimpath -ldflags "-s -w \
  -X github.com/wlingze/reify.Version=0.1.0 \
  -X github.com/wlingze/reify.Commit=$(git rev-parse HEAD) \
  -X github.com/wlingze/reify.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -o bin/reify ./cmd/reify
```

实测基线（Linux amd64，2026-12-07）：冷构建 **150 秒**，热静态构建 **5.2 秒**，
Linux 静态产物 **43,089,704 字节**。逐平台大小与 sha256 在
[data/index.json](data/index.json) 的 `builds` 字段。

## CLI

```bash
reify detect /bin/ls --json
reify structs /bin/ls --json --max-structs 20
reify structs /bin/ls --json --struct struct_4
reify lift /bin/ls --mode ssair --func main --json
reify lift /bin/ls --mode source --func main
reify disasm /bin/ls --func main --json
reify java ~/Target/jar/tools.jar --json --max-classes 20
reify java ~/Target/jar/tools.jar --class com.sun.tools.javac.Main --source
```

常用参数：

| 参数 | 含义 |
| --- | --- |
| `--json` | 输出统一 JSON envelope |
| `--detail summary|full` | summary 去掉列表/文本；full 保留全部（默认 full） |
| `--save PATH` | 先写完整 JSON，再按 `--detail` 输出 |
| `--deterministic` | 清除 timing，便于逐字节比较 |
| `--timeout 10m` | 单次超时（detect 默认 60s，java 默认 5m） |
| `--format elf|pe|macho|coff|archive|mz` | 强制 native loader |

退出码：`0` 成功，`1` 内部错误，`2` 用法错误，`3` 输入不存在，`4` 不支持，
`5` 后端失败 / 找不到类，`6` 超时。

结构表列名与 yaklang `lift` 输出一致：

```text
STRUCT    SIZE  FIELDS                          MEMBERS  HITS  CONFIDENCE
struct_1  536   0:array(4),128:int(8),...       48       385   1.00
```

## MCP

```bash
reify mcp
```

客户端配置：

```json
{
  "mcpServers": {
    "reify": {
      "command": "reify",
      "args": ["mcp"]
    }
  }
}
```

| 工具 | 参数 |
| --- | --- |
| `reify_detect` | `path`, `detail`, `deterministic`, `timeout_seconds` |
| `reify_structs` | `path`, `min_fields`, `max_structs`, `struct`, `offset`, `detail`, `deterministic`, `timeout_seconds` |
| `reify_lift` | `path`, `mode` (`asm|lowir|ssair|source|all`), `function`, `address`, `size`, `detail`, `deterministic`, `timeout_seconds` |
| `reify_java` | `path`, `class`, `source`, `max_classes`, `offset`, `detail`, `deterministic`, `timeout_seconds` |
| `reify_disasm` | `path`, `function`, `address`, `size`, `detail`, `deterministic`, `timeout_seconds` |

`tools/call` 同时返回 `content[0].text`（JSON 文本）和 `structuredContent`（对象）。
MCP 默认 `detail=summary`，CLI 默认 `full`。完整契约和响应示例见
[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md#mcp-契约)。

## Skill

[`skills/reify/SKILL.md`](skills/reify/SKILL.md) 教 agent 什么时候用、走 CLI 还是
MCP、怎么读 schema、每种错误码怎么处理。复制到 agent 的 skills 目录，或直接把文件
路径交给 agent。

## 数据与复现

`data/index.json` 是给 ssa.to 用的机器可读索引：

- samples：路径、sha256、大小、格式、架构、语言、reify 版本、原始命令、时间戳、
  状态、错误码、摘要（符号/函数/结构体/类/指令/耗时）。
- builds：平台、架构、Go 版本、cgo、tags、ldflags、冷/热构建、耗时、大小、sha256、
  状态。

`data/schema.json` 是 JSON Schema（draft 2020-12）。`data/reports/` 至少放一条完整
报告。

复现一条记录：

```bash
export REIFY_BIN=$PWD/bin/reify
scripts/collect-binary-data.sh --id ls-structs --sample /bin/ls \
  --out /mnt/data/scan-outputs/reify-data \
  --record data/index.json structs /bin/ls
```

复现构建基线：

```bash
scripts/build-matrix.sh --out /mnt/data/scan-outputs/reify-builds \
  --record data/index.json
```

大样本不入库，只记录路径、sha256 和大小；脚本不会把样本复制进仓库。

## 验证与基准

Linux amd64、Go 1.27.4、2026-12-07 实测：

| 检查 | 结果 |
| --- | --- |
| `reify detect /bin/ls --json` | ok，ELF，amd64，C，247 个符号 |
| `reify structs /bin/ls --json` | 27 结构、337 栈变量、340 函数、100,392 指令、300.0 秒（GOGC=400） |
| `reify structs /usr/bin/git --json --timeout 60m` | 60 分钟超时，在 `data/index.json` 记为 `timeout` |
| `reify structs protoc`（9.2 MiB） | 10 分钟服务默认超时；`detect` 返回 22,665 个符号 |
| `reify java jd-gui-1.6.6.jar --json` | 1,606 类，显示 200，0.686 秒 |
| `reify java ... --class ... --source` | ok，返回源码 |
| MCP `initialize` + `tools/list` | 5 个工具 |
| MCP `reify_detect` / `reify_java` | ok，返回结构化内容 |
| detect 双跑（`--deterministic`） | 逐字节相同 |
| 冷构建 | 150 秒，654 MiB 缓存 |
| 热静态构建 | 5.2 秒，43,089,704 字节 |

完整命令日志与未解决项见 [docs/VERIFICATION.md](docs/VERIFICATION.md)。
`/usr/bin/git` 和 9.2 MiB 的 C++ 二进制记录在 `data/index.json`；超时的运行记为
`timeout`，不记为成功。

## 架构

```text
CLI / MCP / skill
        │
        ▼
internal/service  (识别、分派、限制、detail、ID)
        │
   ┌────┴─────┐
   ▼          ▼
yaklang    javajive
reify      (JVM 字节码)
```

详见 [ARCHITECTURE.md](docs/ARCHITECTURE.md)、后端盘点
[INVENTORY.md](docs/INVENTORY.md)、范围与计划 [PLAN.md](docs/PLAN.md)。

## 相关链接

- ssa.to — https://ssa.to
- yaklang — https://github.com/yaklang/yaklang
- javajive — https://github.com/yaklang/javajive
- Releases — https://github.com/wlingze/reify/releases

## License

MIT，见 [LICENSE](LICENSE)。后端保留各自许可证：yaklang（MIT），javajive 见其
`LICENSE`。
