# 不落中间文件的反编译形态评估

问题：能否只用 reify 自己的 project store / IR 库，按需请求函数结果，
不写任何中间文件？

## 结论

**单进程内可行，跨进程持久化不行。** 当前 `project` 存储是 SQLite 文件，
不是纯内存存储；只要使用现有 `OpenStore`/`Import`，就一定会创建
`<store>/<sha256>.sqlite`（以及 WAL/SHM、暂存库、锁）。要做到「不落中间文件」，
需要新增 **内存 Store**，把 SQLite 放在 `:memory:`，并在同一进程内缓存
解析结果。跨进程复用必须落到某种共享存储（文件、共享内存或常驻 daemon），
这不是「零文件」能绕开的。

## 现在哪些步骤必须落文件

| 步骤 | 实际路径/文件 | 原因 |
| --- | --- | --- |
| 读取输入 | 原二进制 `/usr/bin/...` | loader 通过 `os.Open`/ReaderAt 读取；输入本身不是中间文件 |
| project import | `<store>/<sha256>.sqlite` | `Store.Import` 的持久库；schema 迁移、base 元数据 |
| import 暂存 | `<sha256>.sqlite.building.<pid>.<nanos>` + `.lock` | 原子发布，避免半成品库 |
| SQLite 运行态 | `.sqlite-wal`、`.sqlite-shm` | WAL 模式；只读 checkpoint 后可避免新写入 |
| 临时库 | `<store>/tmp/<pid>-<nanos>-<sha16>.sqlite` | `--ephemeral`；进程结束删除 |
| `save-ssa` | ssadb SQLite + `ssadb_links` | SSAIR 持久化到 ssadb，不在 project 库 |
| `source --save` | 报告 JSON、`<save>.data/*.bin` | 显式导出；不是分析必需 |
| `project stream --output` | 用户指定文件 | 显式流式导出；不是分析必需 |

当前 `reify source` 不带 `--save` 不写文件；`reify xref/constants/sections`
也不写文件。真正的「中间文件」来自 project import 的 SQLite 和 WAL。

## 改成只入库 + 按需查询的改动面

### 方案 A：内存 project store（推荐的最小形态）

- 在 `common/yak/reify/project` 增加 `OpenMemoryStore()`，使用
  `sql.Open("sqlite3", "file:reify?mode=memory&cache=shared")`。
- `Import` 增加 `ImportReader`/`ImportBytes`，避免要求路径；或保留路径但只
  读一次。
- 复用现有表：`units`、`payload_blobs`、`lowir_*`、`functions`、`ssadb_links`。
- 查询 API 已经具备：`Overview`、`Functions`、`Assembly`、`LowIR`、`Source`、
  `Lift`、`FunctionContent`。
- 进程内加一个 `map[projectID]*Project` 缓存；同一函数第二次请求直接命中。
- 不写 `--save` 时不产生任何文件；SQLite 的 `:memory:` 也不落盘。

代价：

- 每次进程启动要 import 一次；node 级别约 6–10 s，RSS 约 237 MiB。
- 进程退出即丢缓存；跨进程重复请求要重新 import。
- 大二进制 + 多函数并发时内存上涨；需要 LRU 或函数级淘汰。
- `:memory:` SQLite 仍是 SQLite，不能用多进程共享；需要 daemon 才能跨进程复用。

### 方案 B：完全绕过 SQLite 的 IR 内存树

- 直接把 `core.Artifact`、`LowIR`、`ssa.Program` 挂在进程内对象上。
- 优点：没有 SQL 开销，单函数查询最快。
- 缺点：要自己实现函数索引、缓存键、失效、并发和 LRU；现有 project 的
  事务/迁移/只读/原子发布都要重做。不建议作为第一步。

## 最小可用形态

1. `reify project import <binary> --memory`：进程内建库，不创建 sqlite 文件。
2. `reify project show <id>`：函数列表，不解析函数体。
3. `reify project lift <id> <func> --mode source`：只解析并缓存该函数。
4. `reify strings` / `reify constants`：直接扫描输入，不写库。
5. 同进程重复请求命中缓存，不重算；进程退出即释放。

## 分阶段验证

### 阶段 1：零写系统调用

```sh
strace -f -e trace=openat,write,pwrite64,fsync \
  reify project import /usr/bin/sunshine --memory
```

期望：除输入二进制只读 open 外，没有创建 `.sqlite`、WAL、SHM、`.building`。
SQLite `:memory:` 可能仍有匿名 mmap/临时页，但不产生路径文件。

### 阶段 2：按需查询

```sh
reify project show <id> --memory --json
reify project lift <id> main --mode source --memory --json
```

期望：`show` 不解析函数体；`lift` 只解析 1 个函数；第二次相同请求耗时明显下降。

### 阶段 3：字符串/常量

```sh
reify strings /usr/bin/sunshine --limit 5 --json
reify constants /usr/bin/sunshine --value 'Basic realm' --substring --json
```

期望：不创建 project 库；结果与现有 CLI 一致。

## 建议

先做方案 A 的 `OpenMemoryStore` + `--memory`，不要先做方案 B。它复用现有
schema 和惰性解析，改动集中在 `project/store.go`、`project/db.go` 和
`project` CLI；风险最低。跨进程复用另开 daemon/共享存储议题，不在本轮。
