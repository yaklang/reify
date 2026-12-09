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
> `constants`、`explain`、`relocs`、`dynamic`、`strings`、`dump`、
> `addr2line`、`mcp`、`version`。`capabilities`、`index`、`show`、`search`、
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

```sh
reify detect /bin/ls --json
reify structs /bin/ls --json
reify lift /bin/ls --func error_at_line --mode lowir --json
reify java app.jar --class com.example.App --source --json
reify disasm /bin/ls --func error_at_line --json
reify functions /bin/ls --filter main --json
reify sections /bin/ls --exec --json
reify xref /bin/ls --address 0x2590 --json
reify explain /bin/ls --addr 0x3040 --json
reify extract /bin/ls --addr 0x2590 --kind string_c --json
reify symbols /bin/ls --max-symbols -1 --json
reify source /bin/ls --func main --json
reify constants /bin/ls --value 'GNU C Library' --kind string_c --substring --json
reify xref /bin/ls --address 0x1f0000 --progress=false --json
reify relocs /bin/ls --limit 5 --json
reify dynamic /bin/ls --json
reify strings /bin/ls --min-len 8 --limit 5 --json
reify dump /bin/ls --section .rodata --json
reify sections /bin/ls --fields name,vaddr,executable --format table
reify mcp
reify version
```

### 输出控制

所有命令共用同一组参数：

```sh
--fields name,vaddr,size
--filter 'size>=16'            # =、!=、>=、<=、contains，可重复
--sort name[:asc|desc]
--limit N --offset N
--jq '.sections[] | .name'
--format json|table|text        # disasm/source 默认 text
--loader elf|pe|macho|coff|archive|mz
```

顺序：`filter -> fields -> sort -> offset/limit -> jq -> format`。

```sh
reify sections /bin/ls --filter 'executable=true' --fields name,vaddr --format table
reify functions /bin/ls --filter main --jq '.[] | {name, address}'
reify constants /bin/ls --value 'GNU C Library' --kind string_c --substring \
  --jq 'map(select(.size > 10)) | length'
```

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

CLI 与 MCP 共用同一信封：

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

当前工具：`reify_detect`、`reify_structs`、`reify_lift`、`reify_source`、
`reify_java`、`reify_symbols`、`reify_functions`、`reify_sections`、
`reify_relocs`、`reify_dynamic`、`reify_strings`、`reify_dump`、
`reify_addr2line`、`reify_constants`、`reify_xref`、`reify_explain`、
`reify_extract`、`reify_disasm`。v0.2
契约新增 `reify_capabilities`、`reify_index`、`reify_show`、`reify_search`、
`reify_evidence`、`reify_program`，以及控制面工具 `reify_job`。

MCP 默认 `detail=summary`；`tools/list` 返回 JSON Schema；stdout 只走
JSON-RPC。冒烟测试：

```sh
go build -o bin/reify ./cmd/reify
python3 scripts/mcp-smoke.py ./bin/reify
```

## Skill

代理使用的 skill 在 [skills/reify/SKILL.md](skills/reify/SKILL.md)。它只负责
路由到 MCP 工具并约束证据，不重复 CLI 手册。目标长度 120–160 行。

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
- 后端目前没有交叉引用 API、调用图、二进制 diff 或持久索引；不可用字段
  必须带原因。
- `structs` 是全程序操作，可能很慢；先 `detail=summary`，必要时 `--save`。
- 大目标可能超时；后台 job/handle 的设计见设计文档。
- darwin 与 windows-arm64 构建在产出前保持 `unverified`。

## 文档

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
