# 分发与体积

## 结论

- **单文件可运行**：一个 `reify` 二进制，不需要 JDK/JRE、ANTLR 运行时、数据目录、
  共享库或环境变量。
- **不是纯 Go 源码**：构建需要 cgo。原因不是本仓库，而是 yaklang
  `common/utils/memedit` → `github.com/VillanCh/go-pcre2-lite`（内嵌 PCRE2 C 源码）。
  `common/yak/ssa` 还会带进 `go-sqlite3`。
- **Linux 发布产物静态链接**：运行时不需要 libc。动态链接版本需要 glibc。
- **交叉编译需要对应 C 工具链**。纯 Go 的 `GOOS/GOARCH` 交叉编译在这里不成立。

## 单文件里有什么

| 层 | 内容 |
| --- | --- |
| CLI | `cmd/reify` + 标准库 `flag` |
| MCP | 手写 JSON-RPC 2.0，无 SDK |
| 分派 | `internal/detect`、`internal/service` |
| 原生后端 | yaklang `loader`（10 种容器与固件格式）、24 种架构 parser、asm2lowir、lowir2ssa、ssa2source、structrecover |
| Java 后端 | javajive `v1.4.1` `classparser` + decompiler + 归档枚举（支持 Java 22–24、MR-JAR、Fat-JAR、WAR、DEX） |
| `.NET` 后端 | `internal/backend/dotnet` 纯 Go ECMA-335 元数据解析与 CIL-to-C# 方法体反编译器 |
| 数据 | 无外部文件；语言模型、PCRE2、SQLite 都编进二进制 |

不需要：

- JDK / JRE：javajive 是纯 Go 的 JVM 字节码解析器。
- ANTLR 运行时文件：Go 运行时已编译进来；二进制解析路径不使用语法文件。
- `.g4`、规则包、模型文件、配置目录。

## 实测体积

Linux amd64，Go 1.27.4，2026-12-07：

| 产物 | 构建 | 字节 | MiB | sha256 前 12 位 |
| --- | --- | --- | --- | --- |
| linux/amd64 静态 | `-trimpath -ldflags "-s -w -linkmode external -extldflags -static"` | 43,089,704 | 41.1 | `bad2c54cd9bb` |
| linux/amd64 动态 | `-trimpath -ldflags "-s -w"`，冷缓存 | 41,926,704 | 40.0 | `61b8252fdbad` |
| linux/arm64 静态 | 同上，`CC=aarch64-linux-gnu-gcc` | 39,657,064 | 37.8 | `ce6d5cc8bb70` |
| windows/amd64 静态 | 同上，`CC=x86_64-w64-mingw32-gcc` | 42,842,112 | 40.9 | `e9b12b87cd93` |
| darwin/amd64 | 需要 macOS runner | 未构建 | - | - |
| darwin/arm64 | 需要 macOS runner | 未构建 | - | - |
| windows/arm64 | 需要 ARM64 MinGW/LLVM | 未构建 | - | - |

完整数字与 sha256 写入 `data/index.json` 的 `builds`；脚本是
`scripts/build-matrix.sh`。没有测过的平台写 `unverified`，不写估计值。

## 构建耗时

| 场景 | 命令 | 实测 |
| --- | --- | --- |
| 冷构建（空 GOCACHE，8 核） | `go build -trimpath -ldflags "-s -w"` | 150 s；缓存 654 MiB |
| 热构建，linux amd64 静态 | `scripts/build-matrix.sh --targets linux/amd64` | 5.2 s |
| 热构建，linux arm64 静态 | 同上 | 138.3 s（首次 arm64 编译） |
| 热构建，windows/amd64 静态 | 同上 | 135.7 s（首次 MinGW 编译） |
| 热构建，`irify_exclude` | `-tags irify_exclude` | 7.1 s；大小 43,089,704 字节，与默认相同 |
| 冷构建内存峰值 | - | 未测 |

冷构建缓存目录：`/mnt/work/cache/reify-cold-20261207`。热构建复用
`/mnt/work/cache/go-build`。两者都在数据盘。

## 为什么这么大

`go list -deps` 统计（含 stdlib）：

| 根包 | 总包数 | yaklang 非 reify | 第三方 |
| --- | --- | --- | --- |
| `common/yak/reify` | 666 | 75 | 282 |

主要重量：

- yaklang `common/yak/ssa`：IR、ssadb、gorm、sqlite、PCRE2、utls、yakgrpc 类型。
- javajive：比 yaklang 小一个数量级，但仍带完整 JVM 字节码反编译器。
- Go 运行时 + cgo 链接的 libc 部分。

## 构建标签

| 标签 | 作用 | 本仓库状态 |
| --- | --- | --- |
| `irify_exclude` | yaklang 只保留 Yak 语言前端，裁掉其他语言的 SSA builder | 已实测 Linux amd64：7.1 s，43,089,704 字节，与默认完全相同；`detect /bin/ls` 正常。不裁 PCRE2/sqlite 链 |
| `REIFY_TAGS` | `build-matrix.sh` 透传 `-tags` | 已支持 |
| `CGO_ENABLED=0` | 纯 Go | 失败：`go-pcre2-lite` 的 `lib.Compile` 等符号不存在 |

进一步减体积要靠上游把 `common/yak/ssa` 的 “IR + MemFacts” 从 yaklang 的
utils/grpc 依赖里拆出来。这属于上游拆包评估，不在本仓库范围；见
[PLAN.md](PLAN.md) 的“范围边界”。

## 交叉编译

| 目标 | 本机工具链 | 结果 |
| --- | --- | --- |
| linux/amd64 | `gcc` | 已验证 |
| linux/arm64 | `aarch64-linux-gnu-gcc` | 已验证 |
| windows/amd64 | `x86_64-w64-mingw32-gcc` | 已验证 |
| windows/arm64 | LLVM-MinGW `aarch64-w64-mingw32-gcc` | 已验证 |
| darwin/amd64 | 无 osxcross | 未验证（CI 构建） |
| darwin/arm64 | 无 osxcross | 未验证（CI 构建） |

CI 在 `macos-15`（Apple 芯片）上出 darwin/amd64 与 darwin/arm64；
`windows/amd64` 与 `windows/arm64` 在 ubuntu 上用 MinGW 与 LLVM-MinGW 交叉编译。
六个目标都必需，没有 `continue-on-error`。见 `.github/workflows/release.yml`。

## 运行时边界

- 静态 Linux 产物：`file` 显示 `statically linked`；不依赖目标机 libc。
- 动态 Linux 产物：依赖 `libc.so.6`、`libm.so.6`、`libresolv.so.2`。
- macOS / Windows：由对应 runner 原生链接，未在本机验证。
- 不写配置文件；只读输入文件；`--save` 和 MCP 之外不落盘。
- `structs` 需要把整个程序 lift 到 SSA，内存峰值随输入增长；大样本可能触发
  超时或 OOM，数据里记 `timeout`。
