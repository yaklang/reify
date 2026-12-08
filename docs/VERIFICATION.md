> 本页部分记录早于 2026-12-08 的 module 重命名；旧输出保留原始
> `github.com/wlingze/reify` 路径。当前模块路径是 `github.com/yaklang/reify`。

# 验证记录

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
- MCP `initialize`、`tools/list`（5 个工具）、`tools/call reify_detect`、未知工具 `-32602`。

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

见 `scripts/mcp-smoke.py`。一次实跑同时覆盖 detect、structs、java：

```text
INIT capabilities.tools.listChanged=false, serverInfo.name=reify
TOOLS ['reify_detect', 'reify_structs', 'reify_lift', 'reify_java', 'reify_disasm']
DETECT ok=True format=elf arch=amd64 backend=yaklang.reify
STRUCTS ok=True structs=1 stack=2 (tiny ELF fixture)
JAVA ok=True format=jar classes=1606
ERR isError=True code=input_not_found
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
