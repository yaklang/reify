# 支持矩阵

## 能力归属

本仓库不实现解析器、结构恢复、SSA、伪 C 或 Java 反编译。下表所有能力的算法
都在后端；`reify` 只负责识别输入、调用公开 API、裁剪输出和映射 schema。

| 能力 | 实现方 | 本仓库职责 |
| --- | --- | --- |
| native 加载、符号、反汇编、LowIR、SSA、结构恢复、伪 C | `github.com/yaklang/yaklang/common/yak/reify` | 调用公开 API；不复制实现 |
| Java `.class` 解析、类/方法枚举、反编译 | `github.com/yaklang/javajive` | 枚举归档、调用公开 API、映射 schema |

"已验证"只表示本仓库的调用路径在样本上跑通，不表示本仓库实现了该能力。恢复
准确性和语言支持深度属于后端，问题应报到 yaklang reify / javajive。

## 状态定义

- **已验证**：本仓库调用后端，在 2026-12-07 的 Linux amd64 环境实际跑过，并有命令/输出。
- **部分**：后端有实现或上游测试，但本仓库只验证了其中一部分；限制写在备注。
- **仅解析**：后端能读容器/字节码，但不能恢复语义或反编译。
- **未验证**：后端代码路径存在，本仓库没有跑过。
- **不支持**：后端没有实现，调用会返回 `unsupported_input` 或直接失败。

不要让“未验证”当成“支持”。复现命令写在每节末尾。

## 语言

| 语言 | 状态 | 依据 | 已知限制 |
| --- | --- | --- | --- |
| C | 已验证 | 通过 `reify structs /bin/ls` 调用后端，得到 27 个结构、340 个函数；上游 `test/native_recover_test.go`、`test/struct_recover_test.go` | 无调试信息时字段名是 `field_<offset>`；类型靠内存事实推断；5 MiB 以上可能超过 10 分钟；4.97 MiB 的 git 60 分钟未完成 |
| C++ | 部分 | 后端有 C++ 结构恢复路径；上游 `test/native_recover_test.go` 的 `TestRecoveredCppMainCompiles`；经本仓库调用时，9.2 MiB `protoc` 在 10 分钟超时，只完成 detect | 不做 Itanium demangle、vtable/RTTI、异常表语义；`std::` 类型只按内存布局看；大样本结构恢复未跑通 |
| Rust | 部分 | 上游 `loader/language/rust` 单测、`test/language_test.go` 的 `TestRustBinaryIdentifyDemangleAndLift` | 依赖符号/编码名；strip 后只能靠扫描；本仓库未跑真实 Rust 样本 |
| Go | 部分 | `reify detect` 对 Go 二进制识别 `language=go`；上游 `test/language_test.go` 的 Go 识别/lift/泛型测试 | 后端结构恢复对 Go 的 slice/string/interface 有 flavor，但未在本仓库验证大样本 |
| Java | 已验证 | `reify java ~/Target/jar/jd-gui-1.6.6.jar` 列出 1606 个类；`--class ... --source` 输出源码 | 依赖 javajive 的反编译质量；混淆/高版本字节码可能退化 |
| Kotlin | 部分 | 编译产物是 JVM `.class`，javajive 能解析/反编译字节码 | Kotlin 元数据、协程、顶层函数会被还原成 Java 形态，不保证可编译回 Kotlin |
| Scala | 部分 | 同上，JVM 字节码 | Scala 特有结构（trait、case class、隐式）不保证还原 |
| PHP | 不支持 | yaklang reify 未暴露 PHP 入口；本仓库不实现语言前端 | 需要后端提供 PHP SSA 入口 |
| Python | 不支持 | yaklang reify 未暴露 Python 入口；本仓库不实现语言前端 | 需要后端提供 Python SSA 入口 |
| JavaScript | 不支持 | yaklang reify 未暴露 JS 入口；本仓库不实现语言前端 | 需要后端提供 JS/TS SSA 入口 |
| TypeScript | 不支持 | 同上 | 同上 |
| C# / CIL | 不支持 | yaklang reify 没有 CIL 读取器；本仓库不实现 | 不读 `.dll`/`.exe` 的 IL |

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
| ELF64 | 已验证 | `/bin/ls`、`/usr/bin/git` detect；`/bin/ls` structs | 只验证 Linux amd64 |
| ELF32 | 未验证 | loader/parser 存在；上游 `loader/fileformat/elf/elf_symbols_test.go` | 本仓库无 32 位真实样本 |
| PE / PE32+ | 未验证 | 上游 `loader/fileformat/pe/pe_test.go` 覆盖导出表/DWARF | 本仓库无 Windows 样本；不验证 PDB |
| Mach-O | 未验证 | 上游 `loader/fileformat/macho/macho_test.go`、`symbols_test.go` | 本仓库无 macOS 样本 |
| Mach-O fat | 未验证 | `loader/fileformat/macho` 多架构选择；上游测试 | 本仓库未跑 fat 样本 |
| COFF 对象 | 未验证 | 上游 `loader/fileformat/coff/coff_test.go`、`TestCOFFObjectDebugInfo` | 只作为对象文件，不链接 |
| ar 归档 | 未验证 | 上游 `loader/fileformat/unixar/unixar_test.go` | 本仓库不遍历成员 |
| deb | 未验证 | deb 是 ar 容器，但内层 `data.tar.*` 未解 | 不保证可用 |
| jar / war / zip | 已验证 | `jd-gui-1.6.6.jar` 1606 类；`tools.jar` 见 data | 跳过 `module-info.class` 和 `META-INF/versions/` |
| .class | 已验证 | `reify java` 单类路径 | 需合法 `CAFEBABE` + major 45–100 |
| CIL / .NET | 不支持 | 无读取器 | - |
| APK / DEX | 不支持 | 检测到 `.dex` 且无 `.class` 时拒绝 | - |
| raw / firmware | 部分 | MZ/COM 有 loader；raw 无格式 | raw 需要用户给格式和架构，当前没有入口 |
| 16 位 x86 | 未验证 | `loader/arch/x86_16`、`test/x86_16_run_test.go` | 本仓库未跑 |
| 静态库 `.a` | 部分 | ar loader 能读；`detect` 只报容器 | 不逐个 member 分析 |
| 动态库 `.so` / `.dylib` | 部分 | `/mnt/data/tools/jdk-21.0.13+9/lib/server/libjvm.so` detect 成功 | 结构恢复未跑 |
| 分离调试符号 | 部分 | DWARF 只从镜像内 section 读 | 不自动找同名 `.debug` 文件 |
| 加壳 / 混淆 | 不支持 | 无脱壳/反混淆 | 未知格式会返回 `unsupported_input` |

复现：

```bash
reify detect /path/to/sample --json
reify java /path/to/sample.jar --json --max-classes 50
```

## 工程形态

| 形态 | 状态 | 说明 |
| --- | --- | --- |
| 单个可执行文件 | 已验证 | 主路径 |
| 单个动态库/共享对象 | 部分 | detect 已验证；structs 未跑 |
| 多文件工程 | 不支持 | 本仓库一次只接收一个文件或一个目录；目录只用于 Java |
| 静态库归档 | 部分 | ar 容器可读，不逐 member 分析 |
| 多架构二进制 | 部分 | Mach-O fat 有 loader；ELF 无多架构 |
| 分离调试符号 | 部分 | 只读镜像内 DWARF |
| 加壳/混淆 | 不支持 | 不做脱壳 |
| Android APK | 不支持 | 无 DEX 后端 |

## 未实现能力与运行限制

- PDB/CodeView、CIL/.NET、APK/DEX：后端没有实现，本仓库不补。
- 完整调用图、diff：上游未实现；`xref` 已提供直接引用，`explain` 合并单地址事实。
- 持久索引：本仓库不做缓存，每次调用都走后端。
- 大二进制结构恢复：`/usr/bin/git` 60 分钟超时，9.2 MiB `protoc` 在
  10 分钟服务默认超时。记录见 `data/index.json`。
- 默认超时可调，但慢的根因在后端全程序 SSA；本仓库不改恢复算法。
- DWARF 只由后端加载，结构恢复不消费；分离调试符号需上游支持。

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
