> 本页前部记录当前 **`v0.4.0`（2026-12-16）** 实测基线；下方保留 2026-12-07 / 2026-12-09 历史演进记录以供回溯（早于 2026-12-08 的历史输出保留原始 `github.com/wlingze/reify` 路径，当前模块路径为 `github.com/yaklang/reify`）。

# 验证记录

## v0.4.0 实测基线（2026-12-16）

- **版本与依赖**：`reify v0.4.0` · `github.com/yaklang/yaklang v1.4.9-beta9.0.20261215065909-e70c0b5dea47`（PR #5718，24 架构解析器 / 10 容器与固件加载器）· `github.com/yaklang/javajive v1.4.1`（Stage B `-69.2%` 至 `-71.7%` 峰值 RSS 降幅，`379` 产物 / `1.60M` 类 / `72/72` 差分真值，Java 22–24）。
- **本地验证环境**：macOS `darwin/arm64`（Apple Silicon），`go1.25.0 X:dwarf5`，`CGO_ENABLED=1`。
- **全仓单测与构建**：
  - `go vet ./...` — **PASS**
  - `go test -count=1 ./...` — **9/9 测试包全绿**（含 `internal/backend/dotnet` `.NET CIL`、P0 `eBPF`/`sBPF`/`WebAssembly`、P1/P2 9 款嵌入式与 VLIW DSP、固件 Cortex-M 与 CLI/MCP 等价门禁）
  - `GOEXPERIMENT=dwarf5 go build -trimpath -ldflags "-s -w" -o bin/reify ./cmd/reify` — 热构建 **`566 ms`**，产物 `54.1 MiB`（`56,687,602` 字节）
  - `python3 scripts/mcp-smoke.py ./bin/reify` — **PASS**（`serverInfo.version=0.4.0`，`tools/list` 返回 **32 个 MCP 工具**）

### 22 份 v0.4.0 实测样本（已写入 `data/index.json` 与 `data/reports/`）

| 样本 ID | 格式 / 架构 / 语言 | 命令 | 实测耗时（`--no-cache`） | 关键结果 |
| --- | --- | --- | ---: | --- |
| `libnode108-detect` | ELF64 / amd64 / C++ (46 MiB) | `detect --detail summary` | `354 ms` | `148,674` 符号、`86,328` 函数；默认 `4096` 上限 `538 ms` / `2.15 MB` JSON（`G01`） |
| `libz3-detect` | ELF64 / amd64 / C++ (23 MiB) | `detect --detail summary` | `65 ms` | `4,954` 符号、`43,862` 函数 |
| `librsvg2-rust-detect` | ELF64 / amd64 / Rust (11 MiB) | `detect --detail summary` | `336 ms` | `4,461` 符号、`30,816` 函数，`language=rust` |
| `libcrypto3-ar-detect` | `archive` / amd64 / C (8.8 MiB) | `detect --detail summary --summary` | `1,497 ms` | `37,899` 符号、`63,874` 函数 |
| `python311-detect` | ELF64 / amd64 / C (6.5 MiB) | `detect --detail summary` | `177 ms` | `3,216` 符号、`10,310` 函数 |
| `libperl536-detect` | ELF64 / amd64 / C (3.7 MiB) | `detect --detail summary` | `106 ms` | `5,797` 符号、`3,413` 函数 |
| `libsqlite3-detect` | ELF64 / amd64 / C (1.4 MiB) | `detect --detail summary` | `83 ms` | `4,326` 符号、`3,923` 函数 |
| `libsqlite3-structs` | ELF64 / amd64 / C (1.4 MiB) | `structs --max-structs 20 --detail summary` | `1,433 ms` | 有界恢复 `87` 个结构体 |
| `fla15000-source` | ELF64 / amd64 / C (15k CFF) | `source --detail summary` | `1,339 ms` | 完整 `11.33 MB` 伪 C 提升 `1.45 s`（较 v0.1 `6.35 s` 提速 **4.4×**，较 v0.2 `3.37 s` 降耗 **57%**，`G02`） |
| `go127-detect` | ELF64 / amd64 / Go (1.5 MiB) | `detect --detail summary` | `62 ms` | `1,803` 符号、`1,803` 函数，`language=go` |
| `etrel-switch32-relocs` | `ET_REL` / amd64 / C | `relocs --limit -1` | `24 ms` | `34/34` `.rela.rodata` 重定位与 32 路跳转表（`G10`） |
| `macho-ls-detect` / `structs` | Mach-O / arm64 / C | `detect` / `structs --max-structs 20` | `25 ms` / `115 ms` | `90` 符号、`130` 函数、`8` 结构体 |
| `macho-fat-arm64-detect` | Mach-O Universal / arm64 | `detect --arch arm64 --detail summary` | `23 ms` | 精确选择 `arm64` 切片（`G11`） |
| `libreoffice-uno-java` | JAR (2.2 MiB, `javajive v1.4.1`) | `java --max-classes 50 --detail summary` | `36 ms` | `3,438` 类，纯 Go 零 JDK |
| `commons-lang3-java` | JAR (582 KB, `javajive v1.4.1`) | `java --max-classes 50 --detail summary` | `32 ms` | `362` 类，纯 Go 零 JDK |
| `java22-class-source` | `.class` (Java 22, major 66) | `java --source` | `108 ms` | Switch FSM 字节码反编译 |
| `dalvik-dex-detect` | Standalone `.dex` | `detect --detail summary` | `22 ms` | 独立 Dalvik DEX 识别 |
| `wasm-core-source` | WebAssembly Core 1.0 `.wasm` | `source --func add1` | `24 ms` | 操作数栈 SSA 提升与伪 C 输出 |
| `firmware-cortexm-ihex-detect` | Intel HEX / ARM Cortex-M | `detect --arch cortex-m --detail summary` | `23 ms` | 向量表初始 SP、复位入口与 Thumb 模式识别 |
| `dotnet-71k-detect` | `.NET` PE (`71,000` methods) | `detect --detail summary` | `32 ms` | 默认 `4096` 上限 `49 ms`，全量 `--limit -1` `536 ms` |
| `dotnet-cil-source` | `.NET` PE (CIL `try`/`finally`) | `source --func ...::Main` | `23 ms` | ECMA-335 方法体解码与 C# 源码反编译 |

### v0.4.0 关键验收门禁（`G01`–`G20` 与 P0/P1/P2）

- **`G01`–`G03`（性能与归档）**：`46 MiB libnode.so.108` 默认 `detect` `538 ms` / `2.15 MB` JSON；`15,000` 状态 `fla-15000` `source --no-cache` `1,447 ms`（`11.33 MB` C）；嵌套 Deflate WAR `433,189 / 433,189` 类 `2,205 ms` 无静默截断且 `BOOT-INF/classes` 遮蔽优先通过。
- **`G04`–`G12`（语义、重定位与跨架构）**：`x86` 128-bit `DIV`/`IDIV` 高半被除数（`27 ms` lift）、PIC & No-PIE 计算跳转 VM（`32 ms` / `29 ms` lift）、SSE2 `UCOMISD` NaN 无序比较（`27 ms` lift）、`ET_REL` `switch32.o` `34/34` + `vtable.o` `3/3`、跨架构 ARM64 PIE / Thumb-2 `LSB=1` / RISC-V64 musl `_start_c` 与 ARM64 Linux syscall 垫片（精确 SHA-256 `c678912d...`）在本地与 Linux CI 均已通过。
- **`G14`–`G15`（JVM、确定性与取消 SLA）**：DEX + Java 22 + `commons-lang3` `408 ms` 通过；双跑 `--deterministic` SHA-256 100% 一致，`SIGINT` 取消收敛实测 `29.7 ms`。
- **`G16`–`G20` 与固件 / P0 / P1 / P2**：覆盖重叠解码、冷热分离 CFG、`setjmp`/`longjmp`、C++ Itanium EH（LSDA/RAII）、栈写合并、`.NET` SDK 端到端重编译（`TestCILRealDotNetCompileDecompileRecompileL2`）以及全部 9 款 P1/P2 嵌入式与 VLIW DSP 架构（L0/L1/L2 与双跑确定性）。

---

## 历史基线记录（2026-12-07，v0.1.0）

环境：Linux amd64，32 核，Go 1.27.4-X:nodwarf5，2026-12-07。
构建缓存 `/mnt/work/cache/go-build`、`/mnt/work/cache/go-mod`，临时目录
`/mnt/data/tmp`。产物在 `/mnt/data/scan-outputs/reify-repo-20261207/`。

所有数字来自本机实测。未跑的项目写“未验证”，不写估计值。以下命令都通过
`reify` 入口调用 yaklang reify 或 javajive；本仓库不实现恢复/反编译算法。

## 构建

```bash
export GOCACHE=/mnt/work/cache/go-build
export GOMODCACHE=/mnt/work/cache/go-mod
export TMPDIR=/mnt/data/tmp
go build -trimpath -ldflags "-s -w" -o bin/reify ./cmd/reify
```

| 场景 | 结果 |
| --- | --- |
| 冷构建（空 GOCACHE） | 150 s，缓存 654 MiB，动态 stripped 41,926,704 字节 |
| 热构建 linux/amd64 静态 | 5.2 s，43,089,704 字节 |
| 热构建 linux/arm64 静态 | 138.3 s（首次 arm64 编译），39,657,064 字节 |
| 热构建 windows/amd64 静态 | 135.7 s（首次 MinGW 编译），42,842,112 字节 |
| `-tags irify_exclude` linux/amd64 静态 | 7.1 s，43,089,704 字节，与默认相同 |

逐平台 sha256 在 `data/index.json`。

## 单元与集成测试

```bash
go test -count=1 ./...
```

```text
ok  github.com/wlingze/reify/internal/backend/native  0.200s
ok  github.com/wlingze/reify/internal/cli             0.814s
ok  github.com/wlingze/reify/internal/detect          0.010s
ok  github.com/wlingze/reify/internal/mcp             0.566s
ok  github.com/wlingze/reify/internal/service         0.015s
```

覆盖：

- 魔数分派：ELF、PE、ar、Java class、Mach-O fat、jar、目录、未知。
- 参数交错：`reify structs /bin/ls --json`。
- 未找到 → 退出码 3 + `input_not_found`。
- 不支持 → 退出码 4 + `unsupported_input`。
- `detect` 双跑 `--deterministic` 的 sha/符号数一致。
- 现场用 `javac` 生成 jar，验证类列表、字段/方法名、单类源码（无 JDK 时跳过）。
- 现场用 `cc` 生成 tiny ELF，验证 `structs` 返回非空布局和合法字段（无编译器时跳过）。
- MCP `initialize`、`tools/list`（当前 18 个数据工具，smoke 只调用其中 5 个）、`tools/call reify_detect`、未知工具 `-32602`。

## 原生：/bin/ls

```bash
bin/reify detect /bin/ls --json --detail summary
```

- 247 个符号，2 个非导入函数，28 个节。
- ELF，amd64，64-bit，little-endian，language=c。
- 14 个符号名（`__ctype_toupper_loc`、`getenv`、`cap_to_text` 等）可从 JSON 复现。

```bash
GOGC=400 bin/reify structs /bin/ls --json --timeout 60m
```

| 指标 | 值 |
| --- | --- |
| 结构体 | 27 |
| 栈变量 | 337 |
| 函数 | 340 |
| LowIR 指令 | 100,392 |
| LowIR 值 | 70,460 |
| 总耗时（详细运行） | 306,533 ms |
| 总耗时（deterministic 复跑） | 299,976 ms |
| 其中 lift | 31,895 ms |
| 其中后端结构恢复 | 274,637 ms |

默认（GOGC 未设置）首跑 327,086 ms，结果数量相同。恢复阶段占 90%，GC 是主要开销；
`GOGC=400` 把用户 CPU 从约 11 分钟降到约 5 分 47 秒。

## 原生：tiny C 夹具

`/mnt/data/scan-outputs/reify-repo-20261207/fixtures/tiny.c`：

```c
struct point { int x; int y; long z; };
struct holder { struct point p; char name[16]; };
struct holder g;
```

```bash
gcc -O0 -g -o fixtures/tiny fixtures/tiny.c
bin/reify structs fixtures/tiny --json --deterministic
bin/reify lift fixtures/tiny --mode source --json
```

- `structs`：1 个结构、2 个栈变量、9 个函数、321 条指令。
- `source`：5,462 字节，包含恢复出的 C 声明：

```c
struct point {
    int32_t x;
    int32_t y;
    int64_t z;
};

struct holder {
    struct point p;
    char name[16];
};
```

这验证了后端恢复结果经本仓库 schema 到伪 C 声明的闭环，不依赖大样本。

## Java

```bash
bin/reify java ~/Target/jar/jd-gui-1.6.6.jar --json --max-classes 200
```

- 格式 jar，1,606 个类，显示 200。
- 类名/父类/接口/字段/方法/描述符/访问标志齐全。
- 首次运行 686 ms；热缓存 38 ms。

```bash
bin/reify java ~/Target/jar/jd-gui-1.6.6.jar \
  --class org.abego.treelayout.Configuration --source --json
```

返回源码，开头：

```java
package org.abego.treelayout;

public interface Configuration<TreeNode extends Object> {
	public abstract Configuration$Location getRootLocation();
	...
}
```

```bash
bin/reify java ~/Target/jar/tools.jar --json --max-classes 20
```

- 4,710 个类，显示 20，耗时 213 ms。

## MCP

`scripts/mcp-smoke.py` 覆盖 initialize、`tools/list`、detect、structs、java 和
一个未知工具错误。当前 `tools/list` 返回 18 个数据工具；smoke 只调用其中 5
个，完整集合与 CLI 的等价由
[CLI-MCP-PARITY.md](CLI-MCP-PARITY.md) 的测试约束。一次实跑：

```text
INIT capabilities.tools.listChanged=false, serverInfo.name=reify
TOOLS 18 data tools
DETECT ok=True format=elf arch=amd64 backend=yaklang.reify
STRUCTS ok=True structs=1 stack=2 (tiny ELF fixture)
JAVA ok=True format=jar classes=1606
ERR isError=True code=input_not_found
```

当前 `tools/list` 名字：

```text
reify_detect reify_structs reify_lift reify_source reify_java reify_symbols
reify_functions reify_sections reify_relocs reify_dynamic reify_strings
reify_dump reify_addr2line reify_constants reify_xref reify_explain
reify_extract reify_disasm
```

`summary` 模式下 `detect` 不返回符号数组，`java` 不返回成员数组，符合设计。

## 与 yaklang 现有命令对齐

用同一个 tiny 夹具，对比 yaklang
`bin/yaklang-reify lift --mode ssair /path/tiny` 和本仓库：

| 检查 | 结果 |
| --- | --- |
| 结构表表头与行 | 逐字节相同：`struct_1 17 0:int(4),4:int(4),8:int(8),16:uint(1) 1 6 1.00` |
| SSAIR 文本 | 相同（7,047 字节） |
| 结构数量 / 栈数量 | 1 / 2，相同 |
| `structs[].fields[].kind` | 上游 JSON 是数字枚举（`1`），本仓库是字符串（`"int"`） |
| `lift --json` 的 `structs`/`stack` | 上游默认附带；本仓库拆到 `structs` 命令 |
| `lift` 默认 mode | 两边都是 `asm`（MCP 默认 `ssair`） |
| 独立 `structs` 命令 | 上游已删除；本仓库新增，表列名保持一致 |

差异是刻意的：本仓库把后端的结构恢复结果暴露为独立命令，避免每次 `lift` 都付全程序恢复成本；
文本表与 SSAIR 与上游一致，JSON 字段名保持可读字符串。

## 确定性与大样本

```bash
bin/reify detect /bin/ls --json --deterministic > a.json
bin/reify detect /bin/ls --json --deterministic > b.json
cmp a.json b.json   # 相同
```

`/usr/bin/git`（4,968,112 字节，strip 后只有 534 个符号）的 `structs`：

- 默认 10 分钟超时：`error.code=timeout`。
- `--timeout 60m` 重跑：仍然在 60 分钟到点，`error.code=timeout`。
- 记录在 `data/index.json` 的 `git-structs`，`status=timeout`，摘要计数为 0。
- 这是当前最大的限制：后端的 `structs` 路径需要全程序 SSA + 结构恢复，符号少的大二进制会
  先花大量时间在函数边界和 SSA 上。

### /mnt/data 大样本

`/mnt/data/tools/protoc-29.4/bin/protoc`，9,623,664 字节，静态 C++：

| 命令 | 结果 |
| --- | --- |
| `reify detect ...` | ok，ELF amd64，C，22,665 符号，15,891 函数（`protoc-detect`） |
| `reify structs ...` | 10 分钟服务默认超时，`error.code=timeout`；记录 `protoc-structs` |
| `reify structs ... --timeout 15m` | 脚本已改为把 `--timeout` 透传给 CLI；本轮未重跑 |

同目录的 `libjvm.so`（26 MiB）只做了 detect：ok，67,667 符号、54,874 函数。
`/usr/bin/git`（4.97 MiB）60 分钟仍未完成。

结论：`structs` 的当前成本不适合按“任意大二进制”宣传。大样本先用 `detect` 取索引；
需要布局时给足超时，或等增量/缓存实现。

## 待补

- darwin/amd64、darwin/arm64、windows/arm64 没有本地 C 工具链，记为未验证。
- 32 位、PE、Mach-O、ar 真实样本未跑；只有上游测试依据。
- 大二进制的结构恢复性能优化（增量/缓存）未开始。

## 逆向能力补齐（2026-12-09）

样本：`/usr/bin/sunshine`（23,669,320 B）、`/usr/bin/opencode`（273,500,336 B）。
产物：`/mnt/data/scan-outputs/reify-login-20261209/`。构建与测试使用
`GOCACHE=/mnt/work/cache/go-build`、`GOMODCACHE=/mnt/work/cache/go-mod`，
`-p 2`。

### 构建与测试

```bash
cd /home/wlz/Developer/yaklang-workspace/feat-reify-lazy-binary-store
go test -count=1 -p 2 ./common/yak/reify/...
cd /home/wlz/Developer/work/reify
go test -count=1 -p 2 ./...
```

```text
ok  github.com/yaklang/yaklang/common/yak/reify
ok  github.com/yaklang/yaklang/common/yak/reify/core
ok  github.com/yaklang/yaklang/common/yak/reify/core/xref
ok  github.com/yaklang/yaklang/common/yak/reify/core/asm2lowir
ok  github.com/yaklang/yaklang/common/yak/reify/cmd/reify
ok  github.com/yaklang/yaklang/common/yak/reify/test
ok  github.com/yaklang/reify/internal/backend/native
ok  github.com/yaklang/reify/internal/cli
ok  github.com/yaklang/reify/internal/mcp
ok  github.com/yaklang/reify/internal/service
```

### 函数表

| 命令 | 结果 |
| --- | --- |
| `reify functions /usr/bin/sunshine --limit -1 --json` | 19,682 条 / 1.19 s；`eh_frame=18,964`、`symbol=11`、`scan=143` |
| `reify functions /usr/bin/opencode --limit -1 --json` | 9,761 条 / 1.33 s；`symbol=685`、`call_target=4,623`、`scan=4,064` |
| `reify functions /usr/bin/opencode --limit 2 --json` | 2 条，`truncated=['functions']`，`truncated_functions=9759` |

### 段表

| 命令 | 结果 |
| --- | --- |
| `reify sections /usr/bin/sunshine --json` | 38 段，5 个可执行 |
| `reify sections /usr/bin/opencode --json` | 37 段；`.bun` `vaddr=0x6a22000`、`offset=0x6819000`、`file_size=0x9cae4af`、`executable=false` |

### symbols 与 demangle

| 命令 | 结果 |
| --- | --- |
| `reify detect /usr/bin/sunshine --max-symbols -1 --json` | 3,480 条，无 `truncated_symbols`，1,635 条 `demangled` |
| `reify detect /usr/bin/sunshine --max-symbols 5 --symbols-offset 3478 --json` | 2 条，无截断标记 |
| `reify detect /usr/bin/opencode --detail summary --json` | `truncated=['symbols','functions']`，`truncated_symbols=1405`、`truncated_functions=185` |

### 地址校验

| 命令 | 结果 |
| --- | --- |
| `reify disasm /usr/bin/sunshine --address 0x13b5658 --size 16 --json` | 退出 2，`usage_error`，消息含 `.rodata`、`0x1350000`、`flags=0x2`，`disassembly` 为空 |
| `reify disasm /usr/bin/opencode --address 0x115e080 --size 160 --json` | 退出 2，`usage_error`，消息含 `.rodata`、`0x213000`、`flags=0x32`，`disassembly` 为空 |

### xref

| 命令 | 结果 |
| --- | --- |
| `reify xref /usr/bin/sunshine --addr 0x13b5658 --json --progress=false` | 1 条：`from_address=2021548`、`function_name=sub_0x1ed600`、`ref_type=rip_relative`；约 4.6 s |
| `reify xref /usr/bin/opencode --addr 0x32d268 --json --progress=false` | 1 条：`from_address=78297646`、`function_name=sub_0x3e6e740`、`ref_type=absolute`；约 19.9 s |
| `reify explain /bin/ls --addr 0x3040 --json` | 1 个函数、1 个节、1 条 xref、反汇编 5 条指令 |

### 全量反汇编容错

`reify disasm /usr/bin/sunshine --json`：18.5 s，`ok=true`，
3,636,327 条指令，`incomplete` 3 条（`0xa2a928`、`0xa33ad0`、`0xab5580`）。
旧行为在 `0xa2a928` 整体 `backend_failed`。

### 函数边界

| 命令 | 结果 |
| --- | --- |
| `reify disasm /usr/bin/opencode --func sub_0x1a4af70 --json` | 1,080 条指令；`boundary-extension-capped`：0x20 → 0x1000 字节 |
| 同命令 `--strict-boundary` | 8 条指令 |
| `reify disasm /usr/bin/opencode --address 0x1a4af70 --size 0x400 --json` | 273 条指令 |

### source 单函数与数据外置

```bash
reify lift /usr/bin/sunshine --func main --mode source --detail body \
  --data external --save src-main-ext.json --json
```

结果：`source` 493,546 字节；stdout JSON 511,147 字节；`data_files` 10 个，
写入 `src-main-ext.json.data/*.bin`；源码中是
`extern uint8_t __reify_data_N[]; /* base ... section ... */`。

### extract

| 命令 | 结果 |
| --- | --- |
| `reify extract /usr/bin/sunshine --addr 0x13b5658 --kind string_c --json` | `Basic realm="Sunshine Gamestream Host", charset="UTF-8"`，`section=.rodata` |
| 同地址 `--kind u32` | `uint_value=1769169218`（0x69736142） |
| 同地址 `--kind f64` | `float_value=4.701016506801724e+180` |
| `--addr 0x1620440 --kind cstr_ptr` | `pointer_value=0x13a9390`，`string_value=/usr/src/debug/sunshine/...` |
| `--addr 0xdeadbeef00 --kind u8` | 退出 2，`extract.error.code=E_ADDR_UNMAPPED` |
| `--addr 0x1691e40 --kind u8` | 退出 2，`extract.error.code=E_ADDR_OUT_OF_RANGE`，段 `.bss` |
| `--addr 0x14ca6e0 --kind bytes --size 0x100` | `truncated=true`，`E_TRUNCATED`，读到 4 字节 |

### MCP

当前 `tools/list` 返回 18 个数据工具；较早的 9 工具记录已过期。当前集合见
[CLI-MCP-PARITY.md](CLI-MCP-PARITY.md)。`reify_extract` 返回同一 `extract`
结构；`reify_sections`、`reify_functions` 与 `reify_explain` 实测 `ok=true`。

## 2026-12-09 第三轮交互与覆盖验证

样本：`/usr/bin/sunshine`（23,669,320 B）、`/usr/bin/opencode`
（273,500,336 B）、`/bin/ls`。构建缓存 `/mnt/work/cache`，临时目录
`/mnt/work/cache/go-tmp`；原始 JSON 在
`/mnt/data/scan-outputs/reify-round3-20261209/`。

| 能力 | 命令 | 实测 |
| --- | --- | --- |
| 入口/ELF header | `reify detect /usr/bin/sunshine --detail summary --json` | `entry.address=0xdf560`、`elf_header.e_entry` 与 `entry` 相等，`e_phoff=64`、`e_shoff=23666824` |
| 结构化反汇编 | `reify disasm /bin/ls --func sub_0x3040 --json --annotate calls,imports,strings` | `instructions[]=5`；import 目标 `__assert_fail`，`target_kind=import` |
| xref 覆盖 | `reify xref /usr/bin/sunshine --addresses 0x13b5658,0x1ed8ac --json --progress=false` | 1 条 hit；`coverage.complete=true`、`scanned_bytes=20123507`、`unmatched_targets=["0x1ed8ac"]` |
| extract 批量/上下文 | `reify extract /usr/bin/sunshine --addresses 0x13b5658,0x13b5660 --kind bytes --size 4 --context 4 --json` | `extracts[]=2`，首条前后各 4 字节 |
| extract 节/范围 | `reify extract /usr/bin/opencode --section .bun --kind bytes --size 8 --json` | 起始虚拟地址 `0x6a22000`，`section=.bun`，`file_offset=109154304` |
| extract 文件头 | `reify extract /usr/bin/sunshine --addr 0x18 --kind u64 --file-offset --json` | `section="<file>"`，`uint_value=914784`，`source=file_header` |
| constants 上下文 | `reify constants /usr/bin/sunshine --value 'Basic ' --substring --limit 1 --around 4 --json` | 匹配带 `context.before/after`、`source=section_scan`、`confidence=substring` |
| explain | `reify explain /usr/bin/sunshine --addr 0x1ed8ac --json` | `function=sub_0x1ed600`、`section=.text`、`symbols=[]`、`instructions=475`、`coverage.complete=true` |
| 默认 limit | `reify relocs /usr/bin/sunshine --json` | `relocations_total=2068`、`returned=200`、`limit=200`、`truncated=["relocations"]` |
| 未知 flag | `reify strings /bin/ls --min-length 4 --limit 2 --json` | rc=0，stderr 指出版本无效果、值被忽略、建议 `--min-len` |

`go test ./...`、`go vet ./...` 全 PASS；CLI/MCP 等价测试覆盖
`functions/relocs/extract/disasm` 后仍逐字节一致。MCP `tools/list` 仍为
18 个工具。
