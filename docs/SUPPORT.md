# 支持矩阵

## 能力归属

本仓库不实现解析器、结构恢复、SSA、伪 C 或 Java 反编译。下表所有能力的算法
都在后端；`reify` 只负责识别输入、调用公开 API、裁剪输出和映射 schema。

| 能力 | 实现方 | 本仓库职责 |
| --- | --- | --- |
| native / 固件 / eBPF / sBPF / WebAssembly / P1&P2 嵌入式与 VLIW DSP 加载、符号、反汇编、LowIR、SSA、结构恢复、伪 C | `github.com/yaklang/yaklang/common/yak/reify` | 输入识别、能力协商、CLI/MCP 参数校验与统一 JSON 输出 |
| Java `.class` / `.jar` / `.war` / `.dex` 解析、类/方法枚举、反编译 | `github.com/yaklang/javajive` | 归档枚举、调用公开 API、映射 schema |
| `.NET` / CIL 元数据读取、方法体解码、求值栈 SSA 与 C# 反编译 | `internal/backend/dotnet` | ECMA-335 元数据与方法体反编译，通过统一 CLI/MCP schema 输出 |

"已验证"只表示本仓库的调用路径在样本上跑通，不表示本仓库实现了该能力。恢复
准确性和语言支持深度属于后端，问题应报到 yaklang reify / javajive。

## 状态定义

- **已验证**：本仓库调用后端，在 CI 与实测环境（`v0.4.0`，2026-12-16，Linux amd64 / macOS arm64）实际跑通，并有命令、单测与 `data/index.json` 报告。
- **部分**：后端有实现或上游测试，但本仓库只验证了其中一部分；限制写在备注。
- **仅解析**：后端能读容器/字节码，但不能恢复语义或反编译。
- **未验证**：后端代码路径存在，本仓库没有跑过。
- **不支持**：后端没有实现，调用会返回 `unsupported_input` 或直接失败。

不要让“未验证”当成“支持”。复现命令写在每节末尾。

## 语言

| 语言 | 状态 | 依据 | 已知限制 |
| --- | --- | --- | --- |
| C | 已验证 | 8 架构 QEMU 差分 CI、19/19 剥离 C UBSan+ASan 闭环、`libsqlite3` 有界恢复 87 个结构（1.43 s）、`fla-15000` 15,000 状态平坦化 C 提升 1.34–1.45 s、`darwin/arm64` `/bin/ls` 8 个结构（115 ms） | 无调试信息时字段名是 `field_<offset>`；全镜像 `structs` 默认有界（512 函数 / 512 KiB，超限时标记 `partial: true`），中大型函数建议配合 `disasm`/`trace` |
| C++ | 已验证 | `libnode.so.108`（46 MiB，354 ms summary）、`libz3`（23 MiB，65 ms）、`ET_REL` `vtable.o` 3/3 重定位、Itanium EH（LSDA / landing pads / RAII 析构，G19）、PE MSVC 名净化与虚表槽位注释 | 复杂 RTTI 继承层级与大型模板方法仍建议结合 `disasm` + `table` + `search` 核对 |
| Rust | 已验证 | `librsvg2`（11 MiB，336 ms，`language=rust`，30,816 函数）、剥离 Rust 特征检测与上游 `TestRustBinaryIdentifyDemangleAndLift` | 剥离符号后函数名仍依赖特征扫描与 `.eh_frame` |
| Go | 已验证 | `go1.27` 剥离样本（1.5 MiB，62 ms，`language=go`，1,803 函数）、Go pclntab 符号恢复与上游泛型/接口单测 | 超大 Go 二进制端到端结构体恢复持续优化中 |
| Java | 已验证 | `javajive v1.4.1`（379 实测产物 / 1.60M 类 / 72 差分真值，Stage B 峰值 RSS 降幅 69%–72%）；`libreoffice-uno.jar` 3,438 类（36 ms）、`commons-lang3.jar` 362 类（32 ms）、Java 22（major 66）源码反编译（108 ms）、433,189 类嵌套 Deflate WAR 与 `BOOT-INF/classes` 遮蔽优先（G03） | 支持至 Java 22–24 字节码；重度混淆字节码与交叉异常表显式输出 `crossing_exception_handlers` 诊断并标记 `partial: true` |
| Kotlin | 部分 | 编译产物是 JVM `.class`，javajive 能解析/反编译字节码 | Kotlin 元数据、协程、顶层函数会被还原成 Java 形态，不保证可编译回 Kotlin |
| Scala | 部分 | 同上，JVM 字节码 | Scala 特有结构（trait、case class、隐式）不保证还原 |
| PHP | 不支持 | yaklang reify 未暴露 PHP 入口；本仓库不实现语言前端 | 需要后端提供 PHP SSA 入口 |
| Python | 不支持 | yaklang reify 未暴露 Python 入口；本仓库不实现语言前端 | 需要后端提供 Python SSA 入口 |
| JavaScript | 不支持 | yaklang reify 未暴露 JS 入口；本仓库不实现语言前端 | 需要后端提供 JS/TS SSA 入口 |
| TypeScript | 不支持 | 同上 | 同上 |
| C# / CIL (.NET) | 已验证 | `internal/backend/dotnet/cil_test.go`：`TestCILMethodBodyDecodeGenericsOverflowAndTryFinally` 与真实 `.NET` SDK 端到端重编译测试 `TestCILRealDotNetCompileDecompileRecompileL2`（编译→反编译→重编译运行输出及 `OverflowException`/`finally` 副作用一致） | 高级编译器状态机（`async`/`await`、`yield`）、动态 `calli` 和非托管指针仍以底层 IL/goto 形态呈现 |
| eBPF / sBPF | 已验证 | `yaklang` `loader/arch/bpf/bpf_test.go` + `internal/cli/p0_targets_test.go`：复用 ELF，独立区分 `bpf`（RFC 9669）与 `sbpf`（Solana BPF）方言及调用约定，覆盖 `lddw`、分支、栈、调用、重定位及伪 C 编译执行验证（L2） | BPF CO-RE BTF 重定位与内核 verifier 辅助类型尚未恢复；sBPF v2 PQR 扩展指令按未实现操作码降级为诊断 |
| WebAssembly Core | 已验证 | `yaklang` `loader/arch/wasm/wasm_test.go` + `internal/cli/p0_targets_test.go`：解析 `.wasm` 模块、操作数栈与结构化控制流，覆盖循环、`br_table`、`call_indirect`、线性内存与 `unreachable` 陷阱，伪 C 编译执行验证（L2） | SIMD (`0xFD`)、多线程原子扩展、GC/异常处理提案指令输出 `wasm-unsupported-opcode` 诊断并降级 |

## 架构扩展分阶段支持矩阵（Issue #6：固件 + P0 / P1 / P2）

下表按 **容器识别 / 反汇编 / 控制流恢复 / 源码输出 / L2 执行等价性** 五层记录各扩展目标的已验证子集与未支持指令降级策略：

| 阶段 | 目标架构 | 容器识别 | 反汇编 | 控制流恢复 | 源码输出 | L2 执行等价性 | 已验证子集与未支持指令降级策略 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 固件 | Raw / Intel HEX / Motorola S-Record + Cortex-M | 已验证 | 已验证 | 已验证 | 已验证 | 已验证 | 稀疏地址区间、校验和/地址溢出/重叠/截断检测；Cortex-M 向量表（SP/复位入口/Thumb/ISR 边界）；CLI/MCP `--loader`/`--arch`/`--bits`/`--endian`/`--base-addr` 对齐；缺失/冲突参数返回 `usage_error` |
| P0 | `.NET CIL` | 已验证 | 已验证 | 已验证 | 已验证 | 已验证（.NET SDK 重编译） | Tiny/Fat 方法体、泛型 `MethodSpec`/`TypeSpec`/`GenericParam`、分支、`checked` 溢出（`add.ovf`/`sub.ovf`）、`try`/`catch`/`finally`；未知操作码输出 `cil-decode` 警告并保留诊断 |
| P0 | `eBPF` / `sBPF` | 已验证 | 已验证 | 已验证 | 已验证 | 已验证（Clang 伪 C） | RFC 9669 eBPF 与 Solana sBPF 严格隔离；覆盖 `lddw`、条件分支、栈帧、内部/外部调用、重定位；eBPF 遇到 `callx (0x8d)` 输出 `ebpf-unsupported-callx` 诊断并降级 `OpTrap` |
| P0 | `WebAssembly Core` | 已验证 | 已验证 | 已验证 | 已验证 | 已验证（Clang 伪 C） | Core 1.0 操作数栈、`block`/`loop`/`if`/`br_table`、`call_indirect`、线性内存与 `unreachable`；扩展提案操作码输出 `wasm-unsupported-opcode` 诊断并降级 |
| P1 | `Xtensa` (ESP8266 / ESP32/S2/S3) | 已验证（ELF + 固件） | 已验证 | 已验证 | 已验证 | 已验证（Clang 伪 C） | 混合 16/24-bit Code Density、寄存器窗口（`entry`/`call4..12`/`retw.n`）、Call0 ABI、`l32r` 文字池寻址；保留/未支持操作码输出 `xtensa-unsupported-opcode` 并降级 `OpTrap` |
| P1 | `TriCore` (TC1.6 / TC1.8) | 已验证（ELF + 固件） | 已验证 | 已验证 | 已验证 | 已验证（Clang 伪 C） | 独立数据（`d0–d15`）与地址（`a0–a15`）寄存器、混合 16/32-bit 指令、上文调用/返回（`call`/`ret`/`ji`）；未支持操作码输出 `tricore-unsupported-opcode` 并降级 |
| P1 | `sw_64` | 已验证（ELF64） | 已验证 | 已验证 | 已验证 | 已验证（Clang 伪 C） | `EM_SW_64 (0x9916)`、`R_SW_64_*` 重定位、带符号/剥离成对样本、`$31` 零寄存器、条件分支与间接调用；未支持操作码输出 `sw64-unsupported-opcode` 并降级 |
| P1 | `C-SKY V2` | 已验证（ELF32） | 已验证 | 已验证 | 已验证 | 已验证（Clang 伪 C） | `EM_CSKY (252)`、`R_CKCORE_*` 重定位、带符号/剥离成对样本、混合 16/32-bit、`c` 条件位分支与 `lrw32` 常量池；未支持操作码输出 `csky-unsupported-opcode` 并降级 |
| P2 | `V850 / RH850` | 已验证（ELF + 固件） | 已验证 | 已验证 | 已验证 | 已验证（Clang 伪 C） | 16/32/48-bit 变长边界（含 48-bit `mov imm32`）、`r0` 零寄存器、PSW 条件分支、`jarl`/`jmp [r31]`；未支持操作码输出 `v850-unsupported-opcode` 并降级 |
| P2 | `ARCv2` | 已验证（ELF + 固件） | 已验证 | 已验证 | 已验证 | 已验证（Clang 伪 C） | 16/32-bit ARCompact + 32-bit LIMM（8 字节指令）、中端序半字解码、`status` 条件分支与 `j_s [blink]`；未支持操作码输出 `arc-unsupported-opcode` 并降级 |
| P2 | `PowerPC VLE` | 已验证（ELF `SHF_PPC_VLE` + 固件） | 已验证 | 已验证 | 已验证 | 已验证（Clang 伪 C） | `SHF_PPC_VLE (0x10000000)` 自动识别 `mode=vle` 与 `--arch ppc-vle`、混合 16/32-bit（`se_*`/`e_*`）、`cr0` 条件分支与 `se_blr`；未支持操作码输出 `ppc-vle-unsupported-opcode` 并降级 |
| P2 | `Hexagon` (QDSP6 VLIW) | 已验证（ELF + 固件） | 已验证 | 已验证 | 已验证 | 已验证（Clang 伪 C） | 1–4 字指令包 `pp` 边界、严格先读后写并行提交（`{ r0 = r1; r1 = r0 }`）、`.new` 谓词/存储转发、`loop0`/`endloop0` 硬件循环；未终止包输出 `hexagon-packet-unterminated` 诊断 |
| P2 | `TMS320C6x` (TI VLIW DSP) | 已验证（ELF + 固件） | 已验证 | 已验证 | 已验证 | 已验证（Clang 伪 C） | `p-bit` 执行包边界、双 `A`/`B` 寄存器文件跨通道并行提交（`MV B4, A4 \|\| MV A4, B4`）、`[reg]`/`[!reg]` 谓词选择、`SPLOOP`/`SPKERNEL` 硬件循环；未终止包输出 `c6x-packet-unterminated` 诊断 |

复现：

```bash
reify detect /path/to/binary --json
reify structs /path/to/binary --json --max-structs 20
reify java /path/to/app.jar --json --max-classes 20
reify java /path/to/app.jar --class a.b.C --source --json
```

## 文件格式

格式识别与读取由 yaklang reify 完成；本仓库只按魔数和容器分派。

| 格式 | 状态 | 依据 | 已知限制 |
| --- | --- | --- | --- |
| ELF64 | 已验证 | `libnode.so.108`（46 MiB）、`libz3`（23 MiB）、`librsvg2`（11 MiB）、`libsqlite3`、`fla-15000` 及 8 架构 QEMU 差分 CI（含 `ET_REL` `.rela.rodata`/虚表重定位） | 大镜像 `structs` 默认有界扫描（512 函数 / 512 KiB） |
| ELF32 | 已验证 | 8 架构 QEMU 差分 CI（`386`、`arm`）与 `thumb2` / `C-SKY V2` / `PowerPC VLE` 回归测试 | 极端定制段布局持续随语料扩展 |
| PE / PE32+ | 已验证 | PE32/PE64 加载、Rich Header 编译器溯源、CRT 入口恢复（MinGW/MSVC/Cygwin/GUI/NT）、`SkyrimSE.exe`/`ForzaHorizon4.exe` 实测与 `.NET` 程序集 | 暂不读取外部 Windows PDB 文件 |
| Mach-O | 已验证 | `darwin/arm64` `/bin/ls` `detect`（25 ms）与 `structs`（115 ms，8 结构）、2-pass `__TEXT`/`__eh_frame` 边界恢复 | 需在对应架构上或通过 `--arch` 选择目标切片 |
| Mach-O fat | 已验证 | `macho-fat-arm64-detect`（`--arch arm64` 切片选择，G11） | 未传 `--arch` 时按默认切片解析 |
| COFF 对象 | 已验证 | COFF 0 基址可重定位对象与大 `.bss` 惰性零填充单测（3/3） | 作为目标文件解析，不执行外部链接 |
| ar 归档 | 已验证 | `libcrypto3-ar-detect`（8.8 MiB，37,899 符号、63,874 函数，1.50 s） | 成员级定向 lift 仍需按需展开 |
| deb | 未验证 | deb 是 ar 容器，但内层 `data.tar.*` 未解 | 不保证可用 |
| jar / war / MR-JAR / jmod / zip | 已验证 | `libreoffice-uno.jar`（3,438 类，36 ms）、`commons-lang3.jar`（362 类，32 ms）、JEP 238 `--jdk-version`、433,189 类嵌套 Deflate WAR 与 `BOOT-INF/classes` 遮蔽优先（G03） | 嵌套解压超过预算时显式返回部分结果与诊断，禁止静默截断 |
| .class | 已验证 | `java22-class-source`（Java 22 major 66，108 ms），支持 Java 22–24 字节码与同单元内部类/Record/Lambda 内联 | 需合法 `CAFEBABE` + major 45–68 |
| CIL / .NET (PE) | 已验证 | `internal/backend/dotnet` 解析 CLR 头、BSJB、`#~`/`#Strings`/`#US`/`#Blob` 及 Tiny/Fat 方法体和 EH 表；71,000 方法 DLL `detect` 32 ms（summary）/ 49 ms（默认）/ 536 ms（全量）；`dotnet-cil-source` C# `try`/`finally` 反编译（23 ms）及 `.NET` SDK L2 重编译闭环 | 仅覆盖 ECMA-335 IL-only 与托管方法体；混合模式本机代码需用 native 后端 |
| APK / DEX | 部分 | `dalvik-dex-detect`（22 ms）识别独立 `.dex` 及含 `.dex` 的 `.apk`，并已接入 `javajive v1.4.1` 索引与 DEX-to-JVM 管线 | 完整 Dalvik 方法体反编译仍在后端演进中 |
| Raw Binary / Intel HEX / Motorola S-Record | 已验证 | `yaklang` `loader/fileformat/{raw,ihex,srec}` + `firmware_test.go` + `firmware-cortexm-ihex-detect`（23 ms）；验证同固件三格式地址映射/入口一致及 Cortex-M 向量表（初始 SP、复位入口、Thumb 状态、中断函数边界） | Raw Binary 必须显式传 `--loader raw --arch ...`；缺失或冲突参数返回 `usage_error` |
| WebAssembly (`.wasm`) | 已验证 | `loader/fileformat/wasm` + `loader/arch/wasm` + `wasm-core-source`（24 ms）：校验魔数、版本、节顺序、LEB128 边界，提升函数体至 LowIR/SSA/伪 C | 仅 WebAssembly Core 1.0；扩展提案操作码降级并输出结构化诊断 |
| P1/P2 嵌入式与 VLIW DSP ELF/固件 (`Xtensa`, `TriCore`, `sw_64`, `C-SKY V2`, `V850/RH850`, `ARCv2`, `PowerPC VLE`, `Hexagon`, `TMS320C6x`) | 已验证 | `yaklang` `loader/arch/p1_p2_embedded_test.go` + `internal/cli/p1_p2_targets_test.go`：支持 ELF 与裸固件/HEX/SREC 加载、反汇编、CFG、伪 C 输出与 L2 编译执行验证（含 VLIW 并行提交语义），CLI/MCP 确定性一致 | 未实现指令输出 `*-unsupported-opcode` 结构化诊断并降级为 `OpTrap`；完整浮点/向量 DSP 扩展指令将随真实样本持续补齐 |
| 16 位 x86 / DOS16 MZ | 已验证 | `loader/arch/x86_16`、DOS16 MZ `CS:IP` 入口与边界恢复回归测试 | 复杂分段重叠场景持续补充 |
| 静态库 `.a` | 已验证 | `libcrypto3-ar-detect`（8.8 MiB，`detect` 1.50 s） | 默认聚合展示，成员级定向分析持续扩展 |
| 动态库 `.so` / `.dylib` | 已验证 | `libnode.so.108`（46 MiB，354 ms）、`libz3`（23 MiB，65 ms）、`librsvg2`（11 MiB，336 ms）、`libsqlite3`（1.4 MiB，`structs` 1.43 s） | 超大共享库 `structs` 默认有界扫描并标记 `partial: true` |
| 分离调试符号 | 已验证 | 支持 `.gnu_debuglink` CRC 校验、`.note.gnu.build-id` 符号查找与 `--debug-file auto`（含 DWARF 5） | 需目标调试文件存在于标准调试路径或由 `--debug-file` 指定 |
| 加壳 / 混淆 | 仅数据面 | `detect`/`verify` 标记 `packed=true` 与分节熵值；密文区 `source` 主动熔断并返回 `region-not-code` | 不做动态脱壳；仅支持节表、导入表、字符串与容器头取证 |

复现：

```bash
reify detect /path/to/sample --json
reify structs /path/to/sample --json --max-structs 20
reify java /path/to/sample.jar --json --max-classes 50
reify detect /path/to/firmware.hex --arch cortex-m --json
```

## 工程形态

| 形态 | 状态 | 说明 |
| --- | --- | --- |
| 单个可执行文件 | 已验证 | 主路径（ELF/PE/Mach-O/.NET/WASM） |
| 单个动态库/共享对象 | 已验证 | `.so`/`.dylib`/`.dll` 均已验证 `detect` 与有界 `structs` |
| 裸固件镜像 | 已验证 | `raw` / `ihex` / `srec` + Cortex-M 向量表 |
| 多文件工程 | 不支持 | 本仓库一次只接收一个文件或一个目录；目录只用于 Java |
| 静态库归档 | 已验证 | `ar` 容器可解析符号/函数/节表 |
| 多架构二进制 | 已验证 | Mach-O Universal fat 支持 `--arch` 切片选择 |
| 分离调试符号 | 已验证 | 支持 `.gnu_debuglink` 与 `.note.gnu.build-id` 自动查找（DWARF 5） |
| 加壳/混淆 | 仅数据面 | 不做动态脱壳，密文区自动熔断 |
| Android APK / DEX | 部分 | 容器/魔数识别与索引已接入；完整 Dalvik 反编译演进中 |

## 未实现能力与运行限制

- Windows PDB/CodeView 符号文件与动态脚本语言（PHP/Python/JS/TS）暂不支持，返回 `unsupported_input`。
- Android APK/DEX 完整 Dalvik 方法体反编译仍在后端演进中（`.NET CIL` 已通过 `internal/backend/dotnet` 支持元数据读取、方法体反编译与 C# 重编译验证）。
- 完整全程序调用图、二进制 diff：上游未实现；`calls` 与 `xref` 已提供直接/间接调用与多源交叉引用，`explain` 合并单地址事实。
- 持久缓存与项目库：已内置按内容寻址的报告缓存、`ArtifactCache`（512 MiB 上限）与 `project` SQLite 持久库（`--store`）；需冷跑时使用 `--no-cache`。
- 大二进制结构恢复：`structs` 默认采用有界预算（512 函数 / 512 KiB）并透明标记 `partial: true`；定向分析请配合 `--func` / `--addr` / `--callees`。

## 测试证据

本仓库：

- `go test ./...`：见 [VERIFICATION.md](VERIFICATION.md)。
- `data/index.json`：真实样本的 sha256、命令、时间、摘要。
- `data/reports/`：至少一条完整 JSON 报告。

上游（只读引用）：

- `common/yak/reify/loader/fileformat/*/`：格式 loader 测试。
- `common/yak/reify/test/native_recover_test.go`：C/C++/Rust/Go 恢复与 C 编译验证。
- `common/yak/reify/test/struct_recover_test.go`、`cross_function_test.go`：结构/跨函数。
- `common/yak/reify/test/stripped_boundaries_test.go`：strip 后函数边界。
- `common/yak/reify/test/platform_recover_test.go`：跨平台布局、COFF 调试信息。
- `common/yak/reify/loader/language/{golang,rust,c}`：语言识别、pclntab、demangle。
- `common/yak/reify/loader/arch/x86_16`：16 位解码。
