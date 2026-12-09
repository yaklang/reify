# AI 原生逆向设计（reify）

> 状态：设计稿，未实现。基线 `3139006`（2026-12-08）。
> 范围：入口层、统一契约、数据与分发；不实现解析、结构恢复、反编译。
> 参考：`/mnt/work/refs/` 的 11 个只读仓库，commit 见第 13 节。

## 0. 结论

1. **AI 做逆向不是“一次反编译”，而是“有界单步取证 + 证据图 + 复核”。**
   先识别目标和能力，再按 unit 取证，每条结论挂 evidence，最后只提升有独立证据的结论。
2. **工具面要小。** 建议 8 个 canonical MCP 工具，3 个兼容工具。
   REA 当前工具目录 222 个，leanrea 只有 66 行；reify 取两者中间。
3. **统一抽象是 `Target / Unit / Evidence`。**
   `jar/class` 与 `ELF/PE/Mach-O` 在 AI 眼里都是 target；函数、方法、类、结构体、字段都是 unit；
   每次观察都是 evidence。
4. **SyntaxFlow 只做 `search` 原语。**
   CLI `reify search`，MCP `reify_search`；查询语法沿用 yaklang，reify 不新增 DSL。
   原生二进制走 `reify.Lift` 的 SSA；Java 走 Java SSA 适配，当前是能力缺口。
5. **Skill 只适配 MCP，不写工具说明书。**
   `SKILL.md` 目标 120–160 行，硬上限 160 行；一个文件，不建大 references。
6. **品牌先做“文字标 + 几何 mark”。**
   深墨底、白色 R、青色证据点；README 中英双语镜像，目标是 200–240 行，不再写成手册。
7. **迁移到 `yaklang/reify` 的阻塞不是改链接，而是后端依赖。**
   当前 `go.mod` 用绝对路径 `replace`，`go install` 与 GitHub 托管发布都不可用。
   必须先决定 yaklang 后端如何提供可拉取版本。
8. **分层与后台是一等语义。** 首屏只读元数据；读单函数才解析；整程序任务先返回
   `job` handle。CLI 与 MCP 共用同一 handle、状态和缓存键（见第 4 节）。

## 1. 现状盘点

### 1.1 已确认的事实

| 项 | 现状 | 证据 |
| --- | --- | --- |
| 仓库 | `/home/wlz/Developer/work/reify`，分支 `main`，origin `git@github.com:yaklang/reify.git` | `git remote -v` 2026-12-09 |
| 目标仓库 | `yaklang/reify` 已创建；public；默认分支 `main` | GitHub 2026-12-09 |
| HEAD | `3139006`，工作区干净 | `git log` / `git status` |
| module | `github.com/yaklang/reify` | `go.mod` |
| 发布地址 | `yaklang/reify` | README、install.sh、release.yml |
| CLI | `detect/structs/lift/java/disasm` + `mcp/version` | `internal/cli/cli.go` |
| MCP | 5 个工具，stdio JSON-RPC | `internal/mcp/server.go` |
| 统一信封 | `schema_version=1`，`ok/command/backend/input/kind/format/...` | `schema/schema.go` |
| 数据 | 11 条 sample、8 条 build、3 条 unverified | `data/index.json` |
| Skill | 156 行，含较多 CLI 用法 | `skills/reify/SKILL.md` |
| 构建 | 冷构建 150 s；产物 40–43 MB；需要 cgo | `docs/DISTRIBUTION.md`、`VERIFICATION.md` |
| 结构恢复 | `/bin/ls` 约 300 s；git 60 min timeout；protoc 10 min timeout | `data/index.json`、`VERIFICATION.md` |
| 后端 | native → yaklang reify；Java → javajive | `docs/ARCHITECTURE.md` |
| 品牌 | 只有 `assets/architecture.svg`，无 logo | `assets/` |

### 1.2 能力盘点：有什么、缺什么

| 能力 | 现在 | 缺口 | 本设计动作 |
| --- | --- | --- | --- |
| 目标识别 | `detect` 给 kind/format/arch/language/symbols/functions | 没有 target_id、capabilities、missing_engine | 增强 `detect`，新增 `capabilities` |
| 统一列表 | `detect.symbols/functions`、`structs.structs`、`java.classes` 三套 | 没有统一 unit 列表 | 新增 `index` |
| 单对象查询 | `--func`、`--struct`、`--class` 分散 | 没有统一 `unit_id` / `show` | 新增 `show`，旧 flag 兼容 |
| 代码 lift | native 有 asm/lowir/ssair/source；Java 只有源码 | 没有统一 `lift --unit` | 扩展 `lift`，Java 映射为 source |
| SyntaxFlow | 上游 yaklang 有 `save`/`audit`；reify 未暴露 | 没有 `search`、没有结构化结果、没有 program 生命周期 | 新增 `search` / `program` |
| 交叉引用 | 上游 SSA 有 call 指令，但没有 xref API | `show.xrefs` 只能是 unavailable | 设计字段，先显式 unavailable |
| 证据 | 只有 `diagnostics`，`--save` 是文件 | 没有 evidence_id、parent、coverage、验证等级 | 新增 `evidence` 与 manifest |
| 分页 | `offset` + `max_*`；`truncated` 是字符串数组 | 没有 `page.next_offset` | 增加 `page`，保留旧字段 |
| 输出预算 | `detail=summary/full`、`--save` | 没有统一字节上限/行上限 | 增加默认上限与 `--max-bytes` |
| Skill | 156 行，重复 CLI 手册 | 不专注 MCP；无证据纪律 | 重写为 120–160 行 |
| 品牌 | 无 logo，README 偏长 | 无 hero、无社会预览 | 设计 logo 与 README 结构 |
| 分发 | 旧 `wlingze` 地址；本地 replace | 不能 `go install`；不能 GitHub 托管发布 | 迁移步骤 + 依赖决策 |
| 已知缺口 | 无 PDB/xref/diff；大二进制 timeout | 不能假装支持 | 在 capabilities/结果中显式列出 |

### 1.3 关键约束

- 后端能力仍在 `yaklang/yaklang` 与 `yaklang/javajive`；reify 只调用公开 API。
- 不改 yaklang 主仓；不复制 `structrecover`/SSA/反编译实现。
- 数据字段是 ssa.to 的输入契约；只做 additive 变更，不重命名已有字段。
- 设计稿不实现新命令；独立仓库已创建，当前只做入口准备。

## 2. 参考项目研究

### 2.1 逐个结论

研究对象均为默认分支浅克隆，时间 2026-12-08；只读。

| 项目 | 它怎么设计 | 可以借鉴 | 哪里不适用 |
| --- | --- | --- | --- |
| **REA**<br>`morluto/rea`<br>`1b3b370` | 一个巨大的 CLI/MCP 分析工作台：222 个工具目录、211 篇 docs；反编译/伪代码、调用路径、交叉引用；每个结果有 canonical Evidence、`evidence_id`、`normalized_result`、`parent_evidence_id`；summary/complete 两级；`inspect_analysis_view` 分页；JSONL、evidence-file、coverage、provider 桥接 | **证据契约**：结果即证据，摘要挂 parent；**两级输出**；**coverage + limitation**；**JSONL/evidence-file** 适合大结果；**call path** 作为一等查询 | 222 个工具目录、Node/TS、Ghidra/IDA/JEB/浏览器桥接、大量 docs 不适合 reify；reify 不做 provider 编排 |
| **REA_Skill**<br>`smartworldarafath/REA_Skill`<br>`ea0d745` | 4,334 个文件、1,272 个 `SKILL.md` 的攻防技能库，不是 REA 工具本身；`AGENTS.md` 先声明 owner 授权，再用 frontmatter/索引路由到 payload/offensive 模块 | **授权/范围前置**；frontmatter + 索引的加载方式；参考库与主流程分离 | 规模完全不可取；内容偏攻防 payload，不是二进制分析工作流；不能把 1,272 个 skill 塞进 reify |
| **reverse-skill**<br>`zhaoxuya520/reverse-skill`<br>`b972ad0` | 3 轴路由（目标类型 / 意图 / 工具链），先路由再执行；`scope-contract` 与 network profile；Evidence→Finding→Path 的 Markdown 契约；`validated` 要求至少 2 条独立证据；tool-index 与路由测试 | **路由先于动作**；**E/F/P 证据链**；**validated 门槛**；**scope/授权**；**工具索引与测试** | 662 个文件、偏渗透/Windows/PowerShell；不是二进制 schema；不能直接复制其安全工具链 |
| **android-reverse-engineering-skill**<br>`0c7cf89` | Phase 0 指纹（框架/混淆/入口），依赖检查，反编译，结构分析，Kotlin metadata 恢复，调用链，API Tier 1 清单 + Tier 2 少量深挖 | **Phase 0 预检**；**两层输出**；**metadata 恢复真实类名**；**调用链从入口到边界** | 只覆盖 APK/DEX/JADX；不是 native；工具依赖重；reify 不应内置 Android 流水线 |
| **replica-skill**<br>`Jakeschincariol/replica-skill`<br>`77c9436` | 黑箱观察 + clean-room 规范 + 行为测试；稳定 `S01/F01` ID；recon 每实体带 evidence/confidence；feature matrix；parity/diff 只报复现过的问题 | **稳定 ID**；**observed/inferred/unknown**；**只报复现结果**；**skip 要有理由** | 目标是 UI/产品克隆，不是二进制；clean-room 法律约束不适用于 reify 的静态分析；不能引入“克隆”叙事 |
| **leanrea**<br>`aicodeking/leanrea`<br>`09ba4aa` | 66 行 skill；按 `file`/magic 路由；先最便宜 inventory；`seen/inferred/unknown`；2–4 次工具调用；缺工具就 fallback；不依赖 MCP | **极小 skill**；**先便宜后昂贵**；**证据措辞**；**调用预算** | 没有稳定 JSON schema、没有 MCP、依赖本机 CLI；不能直接做机器契约 |
| **ctf-skills**<br>`ljagiello/ctf-skills`<br>`dc851bc` | CTF 分领域 skill；quick wins、triage 不截断、失败后 pivot；angr/Qiling/Unicorn/ESIL 符号执行与模拟；给 IDA/Ghidra/JADX MCP 入口 | **不静默截断**；**pivot/停止条件**；**按题型路由** | CTF payload/题库很大；不是通用逆向产品；不能照搬攻击内容 |
| **reverse-skills**<br>`P4nda0s/reverse-skills`<br>`a2baa31` | 配合 IDA-NO-MCP：从 IDA 导出反编译器结果/符号，再由 AI 分析；`rev-symbol` 用字符串/常量/xref 恢复符号；`rev-struct` 从访问模式重构类型；frida/unicorn 插桩与动态 | **“导出物 → AI 分析”边界**；**符号/结构证据**；**动态补静态** | 强绑定 IDA 导出格式；只分析反编译 C；本仓库无 LICENSE，不能复制代码；reify 不应内嵌 IDA 脚本 |
| **hello_js_reverse_skill**<br>`WhiteNightShadow/hello_js_reverse_skill`<br>`0af22df` | 先定义成功等级 S1 能生成 / S2 被接受 / S3 命中目标 / S4 可持续；JS AST/反混淆/运行时分析；按问题路由；受控实验；证据契约；MCP 43 个工具 | **成功等级**；**“200/非空不算成功”**；**受控实验与证据强度**；**结论带范围和强度** | 浏览器/JS/签名专用；43 个工具和大量 references 对 reify 太重 |
| **Open-ReverseLab**<br>`LING71671/open-reverselab`<br>`48fde37` | AI 工作区：MCP 工作台、board/case/tools/kb/reports、native/Android 案例报告；profile（`legacy` 131 / `common` 31 / `pe` 79 / `apk` 67 / `general` 43）；capability matrix 由 registry 生成；`missing_engine` 不返回空；`ai_manifest.json` 记录 hypotheses/next_actions/dead_ends/`CONTINUE|DONE|EXHAUSTED` | **capability matrix + profile**；**missing_engine**；**manifest/断点恢复**；**health/error code** | 桌面应用、红蓝/CTF、131 工具 legacy、知识库都超出 reify；不能把工作区系统搬进来 |
| **js-reverse-automation--skill**<br>`Fausto-404/js-reverse-automation--skill`<br>`d8969b1` | 分阶段自动化；CDP/AST/浏览器运行时/WASM；JSON schema 产物（probe/candidates/evidence_graph/validation）；输出契约；能力边界；`verified=true` 必须有验证证据；50k token/20 次调用预算 | **阶段产物与 schema**；**候选不变量**；**能力边界**；**预算/停止条件** | 浏览器/JSRPC/Burp 专用；50k token 预算太大；不适用于 native 静态分析 |

### 2.2 横向对比

| 项目 | 工具面 | 路由 | 证据 | 分页/预算 | Skill 规模 | 最值得学 |
| --- | --- | --- | --- | --- | --- | --- |
| REA | 222 工具目录 | provider + workflow | canonical evidence + parent | summary/complete + view | 文档型 | 证据契约 |
| reverse-skill | 多 skill | 3 轴矩阵 | E/F/P + 2 证据 | 有 scope/预算 | 662 文件 | 路由 + 证据门槛 |
| leanrea | 0 MCP / 本机 CLI | file/magic | seen/inferred/unknown | 2–4 calls | 66 行 | 极小 |
| Android | 单 skill + 脚本 | Phase 0 指纹 | API/调用链 | Tier 1/2 | 231 行 README | 预检 + 两层输出 |
| hello_js | 43 MCP tools | 问题路由 | S1–S4 + 证据契约 | 预算明示 | 161 行 | 成功等级 |
| Open-ReverseLab | 131/31/79... | board/profile | manifest + health | profile 裁剪 | 工作区 | capability/missing_engine |
| js-reverse | 单 skill + 脚本 | 阶段 | evidence graph | 50k/20 | 265 行 README | schema + 边界 |
| 其他 | 单 skill/库 | 目标/意图 | 局部 | 局部 | 66–197 行 | 局部方法 |

### 2.3 从参考项目提炼的原则

1. **先路由，后动作。** reverse-skill 把“路由”列为 MUST；Android 先做 Phase 0；leanrea 先 `file`/magic。
2. **先便宜，后昂贵。** leanrea 先 inventory；reify 应先 `detect/index`，不要先 `structs`。
3. **一次只取一个 unit。** REA 的 `analyze_function` 是单函数；reify 当前全程序 `structs` 是最贵的反例。
4. **结果就是证据。** REA 的每个 tool result 有 `evidence_id`；reverse-skill 的 Finding 必须引用 Evidence。
5. **证据要能独立复核。** reverse-skill 的 `validated` 要至少 2 条独立证据；hello_js 明确“200/非空不算成功”。
6. **覆盖范围必须显式。** REA 的 coverage `complete/partial/unknown`；leanrea 的 `unknown` 不是 `absent`。
7. **输出要分层。** Android Tier 1/2；REA summary/complete；CTF 不静默截断。
8. **skill 是路由和纪律，不是工具手册。** leanrea 66 行；REA_Skill 1,272 个 skill 是反面样本。
9. **断点恢复。** Open-ReverseLab 的 `ai_manifest.json` 记录 `next_actions/dead_ends`；AI 不应从头再来。
10. **能力缺失要返回 `missing_engine`。** Open-ReverseLab 明确“不返回空结果”。

### 2.4 反面模式

- 一次性 `lift --mode all` 整个二进制，然后把文本塞进上下文。
- 用 `structs` 探测未知文件；它可能跑 5–60 分钟。
- 用 222 个工具目录让模型自己选；schema 和选择成本会压过分析。
- 把 1,272 个 skill 放进仓库；维护和加载都不可控。
- 只返回“反编译成功”，不返回地址、hash、命令、覆盖范围。
- 把“没有找到”写成“没有”；把“single static hit”写成“validated”。
- 把 skill 写成 CLI 手册；每次工具参数变化都要改 skill。

## 3. AI 如何做逆向：工作流

### 3.0 五个阶段

```text
范围/成功判据
    │
    ▼
1 目标识别 ──► 2 能力发现 ──► 3 单步取证 ──► 4 证据落盘 ──► 5 复核 ──► 报告
   detect          index          show/lift/search   evidence      独立证据     findings/paths
```

### 3.1 目标识别

**做什么**

```bash
reify detect "$TARGET" --json --detail summary
```

读：`target_id`、`kind`、`format`、`arch`、`language`、`stats`、`capabilities[]`、
`diagnostics[]`、`error.code`。

**为什么**

- 同一路径可能是 ELF、PE、Mach-O、jar、class、目录；选错后端的代价是整次分析作废。
- Android Phase 0、leanrea 的 `file`/magic、reverse-skill 的 routing 都证明：先识别再行动。
- `detect` 只读头部和元数据，成本最低；不能让模型先猜。

**门禁**

- `ok=false` 且 `error.code` 属于 `input_not_found/unsupported_input`：停止或换目标。
- `capabilities` 中目标能力是 `missing_engine`：不要继续，先报告缺口。
- 目标 > 512 MiB 时当前不保证 sha256；证据模式必须要求 hash（见 6.6）。

### 3.2 能力发现

**做什么**

```bash
reify capabilities --json
reify index "$TARGET" --kind function --limit 20 --json
reify index "$TARGET" --kind class --limit 20 --json
```

`capabilities` 返回后端版本、支持格式/语言、已知缺口、超时和输出上限。
`index` 返回 `unit[]`：`unit_id/kind/name/qualified_name/address/range/size/parent_id`，
以及 `page`。先用名字、地址、字符串、类名筛选，再取一个 unit。

**为什么**

- 避免“先反编译，再看有什么”；先把可选对象变成可寻址的 unit。
- Open-ReverseLab 的 capability matrix / `missing_engine` 说明：能力缺失必须是数据，不是空白。
- REA 222 工具目录的问题说明：能力发现应是一个小查询，不是让模型读 222 个 schema。

**门禁**

- `units` 为空但 `ok=true`：读 `coverage` 和 `diagnostics`，不要断言“没有函数”。
- `page.has_more=true` 或 `truncated` 非空：用 `page.next_offset` 继续；不要直接下结论。
- 选定 unit 后记录 `unit_id`；后续只用这个 ID。

### 3.3 单步取证

**做什么**

```bash
reify show "$TARGET" --unit "$UNIT" --include layout,xrefs --json
reify lift "$TARGET" --unit "$UNIT" --mode ssair --detail summary --save /tmp/unit.json
reify search "$TARGET" --query 'helper(* as $args) as $call' --limit 20 --json
```

三种取证，按问题选一种：

| 问题 | 工具 | 输出 |
| --- | --- | --- |
| 这个 unit 是什么？ | `show` | 名称、签名、范围、布局、xrefs、证据 |
| 它怎么执行？ | `lift` | asm/lowir/ssair/source 的**一个 unit** |
| 谁调用了什么？ | `search` | SyntaxFlow 匹配、变量绑定、调用点 |

**为什么**

- 一个 unit 的文本通常可控；全程序文本会淹没上下文。
- REA 的 `analyze_function`、reverse-skills 的“从 IDA 导出单函数”都是同一策略。
- 取证必须是“观察”，不是“结论”；结论在复核阶段才产生。

**输出规则**

- 默认 `detail=summary`；需要代码才 `full`，并 `--save`。
- 返回 `evidence_id`；`parent_evidence_id` 指向 `detect`/`lift` 的父证据。
- `truncated/page` 必须回报；不允许模型把截断当成完整。

### 3.4 证据落盘

**做什么**

```bash
reify evidence put --from /tmp/unit.json --parent "$DETECT_EVIDENCE" --dir .reify
reify evidence get "$EVIDENCE_ID" --dir .reify
```

落盘结构建议：

```text
.reify/
├── target.json                 # target_id, sha256, format, backends
├── evidence/
│   ├── ev-<sha256>.json        # 不可变观察
│   └── ...
├── findings.json               # candidate / validated / rejected
├── manifest.json               # 状态、next_actions、dead_ends
└── reports/                    # 最终报告与证据包
```

**Evidence 的字段**

```json
{
  "schema_version": 1,
  "evidence_id": "ev:sha256:<digest>",
  "kind": "observation",
  "target_id": "tgt:sha256:<sha256>",
  "unit_id": "unit:fn:0x401000:main",
  "command": "reify lift ... --mode ssair",
  "query": null,
  "source": {
    "kind": "file",
    "path": "/tmp/unit.json",
    "sha256": "..."
  },
  "result_digest": "sha256:...",
  "coverage": "complete",
  "confidence": "high",
  "parent_evidence_id": "ev:sha256:...",
  "observed_at": "2026-12-08T18:00:00+08:00",
  "repro": {
    "binary": "reify 0.2.0",
    "backend": "yaklang.reify@<commit>",
    "deterministic": true
  }
}
```

规则：

- evidence 文件不可变；重跑产生新 evidence，用 `supersedes` 指向旧 ID。
- `coverage` 只能是 `complete|partial|unknown`；`unknown` 不是“没有”。
- `confidence` 只能是 `high|medium|low`；`high` 必须有独立复核。
- 原始输出、hash、命令、版本四者缺一，证据不完整。

**为什么**

- REA 的 canonical evidence、reverse-skill 的 E/F/P、hello_js 的证据契约都指向同一件事：
  模型可以忘，证据不能丢；报告必须能回到原始观察。
- 文件型证据比数据库轻；不需要新服务，ssa.to 也能直接读。

### 3.5 复核

**做什么**

把 candidate 变成 validated 之前，逐项检查：

| 检查 | 通过条件 | 失败时 |
| --- | --- | --- |
| 结果状态 | `ok=true`，`error` 为空 | 读 `error.code`，不要修文本 |
| 覆盖 | `coverage=complete` 或已分页到结尾 | 保持 `partial/unknown` |
| 截断 | `page.has_more=false` 或已取所需页 | 不把截断当完整 |
| 身份 | target sha256 + unit_id 稳定 | 重新识别/重新索引 |
| 独立证据 | 至少 2 条来源独立（静态+动态、两个后端、两次查询） | 保持 `candidate`，写 residual risk |
| 可复现 | 同命令 + 同版本 + `--deterministic` 可重放 | 记录不可复现原因 |

规则（借用 reverse-skill 与 hello_js）：

- `validated` 需要 **至少 2 条独立 Evidence**；单条 static 结果只能 `candidate`。
- `high` confidence 必须 `validated`；`medium` 是单来源；`low` 是启发式。
- “非空/200/编译通过”不是成功；必须命中目标事实。
- 矛盾证据不要删除；写 `contradicts`，保留两个 ID。

**为什么**

- AI 的最大风险不是“不会分析”，而是“把候选说成结论”。
- 参考项目都把验证等级和证据数量写成硬门槛；reify 必须把门槛放进契约。

### 3.6 报告

最终报告只写三类内容：

1. **已验证**：claim → `evidence_ids` → 复核条件。
2. **候选/未知**：claim → 证据不足的原因 → 下一步。
3. **不支持/缺引擎**：`capability_missing` / `missing_engine` → 需要什么。

不要写：

- 没有 evidence ID 的“事实”。
- “没有找到”代替“未观察”。
- 把 `timeout` 写成“无结构”。
- 把 `truncated` 写成“只有这些”。

### 3.7 一个完整例子

**Native：**

```bash
reify detect ./libsample.so --json --detail summary
reify index ./libsample.so --kind function --name parse_ --limit 20 --json
reify show ./libsample.so --unit unit:fn:0x401000:parse_header --include layout --json
reify lift ./libsample.so --unit unit:fn:0x401000:parse_header --mode ssair --save /tmp/parse.json
reify search ./libsample.so --query 'memcpy(* as $args) as $call' --limit 20 --json
reify evidence put --from /tmp/parse.json --dir .reify
```

**Java：**

```bash
reify detect ./app.jar --json --detail summary
reify index ./app.jar --kind class --limit 20 --json
reify show ./app.jar --unit unit:class:com/example/App --include methods --json
reify lift ./app.jar --unit "unit:method:com/example/App#login(Ljava/lang/String;)V" --mode source --json
reify search ./app.jar --query 'exec(* as $args) as $call' --limit 20 --json
```

同一个 AI 循环、同一套 `ok/error/page/evidence`；差异只在后端和 unit 的 `range/address`。

### 3.8 失败、降级、停止

| 情况 | 动作 |
| --- | --- |
| `input_not_found` | 停止；检查路径 |
| `unsupported_input` | 停止或换目标；不要猜格式 |
| `capability_missing` | 报告缺什么；不要伪造结果 |
| `timeout` | 缩小 unit/limit，保存已有 evidence，或显式加时 |
| `backend_failed` | 读 diagnostics；最多重试一次 |
| `query_error` | 修 query；不要重试同一条 |
| `evidence_integrity_mismatch` | 重新观察；不要修证据 |
| `truncated` | 用 `page.next_offset`；不要下完整结论 |
| 同一思路失败 2 次 | `dead_ends[]` 记录，换路径或 `EXHAUSTED` |

## 4. 懒加载与后台任务

### 4.1 结论与范围

- **首屏只读元数据，不反汇编。** `detect` 和 `index` 只读容器、符号表、函数边界。
- **读一个 unit 才解析一个 unit。** `show`/`lift` 只解析请求的函数或方法。
- **整程序或重操作一律后台。** 先返回 handle，再由 `job` 查询结果。
- **缓存不另造一套。** 原生二进制复用 yaklang `common/yak/reify/project` 的 SQLite 项目库。
- **Java 独立实现同一语义。** jar/class 用 javajive 枚举类，按类/方法解析；不套原生项目库。

这里的“解析”只指反汇编、LowIR、SSA 构建、伪源码渲染。读符号表和函数边界不算解析。

### 4.2 分层读取：list / show / lift 的解析时机

`list` 是 `index --kind function` 的别名；MCP 只有 `reify_index`，不新增 `reify_list`。

| 入口 | 首次动作 | 真正解析的时机 | 缓存 | 首屏可用 |
| --- | --- | --- | --- | --- |
| `detect` | 读文件头、计算 hash、格式识别 | 永不解析代码 | 只记录 target | 是 |
| `index` / `list` | `project.Import`（只写元数据）或打开已有 project | 永不解析代码 | 基础层 | 是 |
| `show --detail summary` | 读函数边界和 `parsed` 状态 | 永不解析代码 | 读已有层状态 | 是 |
| `show --detail full --layer asm` | 解析一个函数 | 首次 `Assembly`；只反汇编，不建 LowIR | 汇编层 | 否 |
| `show --detail full --layer lowir` | 解析一个函数 | 首次 `LowIR`；一次解析同时写汇编 + LowIR | 两层 | 否 |
| `show --detail full --layer source` | 解析一个函数 | 首次 `Source`；独立于 asm/LowIR | 源码视图（可选） | 否 |
| `lift --unit ... --mode asm` | 解析一个函数 | 首次 `Assembly` | 汇编层 | 否 |
| `lift --unit ... --mode lowir` | 解析一个函数 | 首次 `LowIR` | 汇编 + LowIR | 否 |
| `lift --unit ... --mode source` | 解析一个函数 | 首次 `Source` | 源码视图 | 否 |
| `lift --unit ... --mode ssair` | 解析一个函数 | 每次重新 lift；不落库 | 无持久缓存 | 否 |
| `lift` 不带 unit | 整程序 lift | 先创建 job；后台解析全部函数 | 按函数写层 | 否，返回 handle |
| `structs` | 整程序结构恢复 | 先创建 job；后台 lift + recover | 结果 evidence | 否，返回 handle |
| `java` 不带 `--class` | 枚举 jar/class | 先创建 job；后台逐类反编译 | 按类缓存 | 否，返回 handle |
| `java --class` | 解析一个类 | 首次 `ParseClass` + 按需 `Decompile` | 按类缓存 | 否 |

规则：

1. `index` 返回的每个 unit 带 `parsed`：
   ```json
   {"assembly":false,"lowir":false,"source":false}
   ```
   这是“是否已物化”，不是“是否可分析”。
2. `show --detail summary` 只返回边界、签名、地址/行号、`layers.parsed` 和 `cache`。
   它不返回代码，也不触发解析。
3. `show --detail full` 只允许一个 unit。默认取 LowIR；`--layer` 可显式选
   `asm|lowir|source`。多个 unit 返回 `usage_error`。
4. `lift` 是显式代码请求；`--unit` 缺省时进入后台。整程序 `lift` 不允许在前台执行。
5. `show summary` 的 `cache.hit` 只表示“层已存在”，不表示本次读过层。
6. 解析一个函数失败不回退到“整程序解析”；失败只影响该 unit，错误带 `unit_id`。

### 4.3 handle 的形状、存储与状态

#### ID 生成

- `job_id = "job:" + ULID`，ULID 为 26 字符 Crockford Base32。
- ULID 前 48 bit 是毫秒时间，其余随机；同一毫秒内单调，便于 `job list` 排序。
- `job_id` 不嵌 target hash、路径、函数名；这些放在 `job.target_id` 和 `job.unit_id`。
- `job_id` 是运行实例标识，不是内容 ID。相同命令重复执行会得到新 handle。
- 需要幂等时用 `--idempotency-key <key>`；服务端把它映射到已存在且未过期的
  `job_id`。默认不启用。
- `--deterministic` 不改变 `job_id`；结果摘要不包含 `job_id`、时间戳和 worker pid。

#### 存储

```text
.reify/
├── projects/<sha256>.sqlite        # yaklang 原生项目库
├── jobs/
│   ├── worker.lock                 # flock，串行化重任务
│   └── <job_id>/
│       ├── job.json                # 状态、进度、错误、结果引用
│       ├── result.json             # 成功结果；大结果可只留 ref
│       └── worker.log              # stderr，滚动上限 1 MiB
├── evidence/                       # 统一证据根
└── java/<sha256>/                  # Java 类索引与按类缓存
```

- `job.json` 是唯一事实源。`job list` 扫描目录，不维护中心索引。
- 写入用临时文件 + `rename`；读到旧版本按 `job_schema=1` 兼容。
- 目录权限 `0700`；不写绝对路径到公开输出，只写 `target.input.abs_path`。
- 完成记录默认保留 7 天，字段 `expires_at`；运行中的 job 不过期。
- 过期后 `job status` 返回 `job_expired`；从未存在返回 `job_not_found`。
- `reify job prune` 显式清理过期目录；不自动删除运行中或带未完成 evidence 的 job。

#### handle 形状

```json
{
  "schema_version": 1,
  "ok": true,
  "command": "lift",
  "job": {
    "job_id": "job:01J9Z6Q8Y3W4T5R6M7N8P9Q0RS",
    "state": "running",
    "phase": "analyze",
    "operation": "lift",
    "target_id": "tgt:sha256:...",
    "unit_id": "unit:fn:0x401000:main",
    "progress": {
      "completed": 12,
      "total": 340,
      "unit": "functions",
      "percent": 3.5,
      "indeterminate": false
    },
    "created_at": "2026-12-09T10:00:00+08:00",
    "started_at": "2026-12-09T10:00:00.120+08:00",
    "updated_at": "2026-12-09T10:00:02+08:00",
    "heartbeat_at": "2026-12-09T10:00:02+08:00",
    "deadline_at": "2026-12-09T10:10:00+08:00",
    "expires_at": "2026-12-16T10:00:00+08:00",
    "worker_pid": 18422,
    "cache": {"hit": false, "key": "sha256:..."},
    "result_ref": null,
    "result_evidence_id": null,
    "error": null,
    "retryable": false
  }
}
```

- `ok=true` 只表示“请求被接受”，不表示任务成功；`job.state` 才是任务状态。
- `result_ref` 指向 `.reify/jobs/<id>/result.json`；小于 32 KiB 时可同时内联
  `job.result`，大结果只给引用。
- `result_evidence_id` 是成功结果写出的 evidence；没有写 evidence 时为 `null`。
- `job` 不是 Target/Unit/Evidence 的新实体；它是执行句柄。成功 evidence 的
  `source.producer.job_id` 指向它。
- 字段 `target_id`、`unit_id` 与统一抽象使用同一 ID 规则；不新增第二套 ID。

#### 状态机

```text
queued ──> running ──> succeeded
                  ├──> failed
                  ├──> timeout
                  └──> cancelling ──> cancelled
```

- `state`：`queued|running|cancelling|succeeded|failed|timeout|cancelled`。
- `phase`：`queue|metadata|analyze|render|persist|evidence|done`。
- `progress.total=0` 且 `indeterminate=true` 时，`percent=null`；不要伪造百分比。
- `heartbeat_at` 每 ≤2 秒更新；超过 30 秒未更新，`status` 增加
  `stale=true`，但不自动改写终态。
- 崩溃恢复由显式 `reify job recover <id>` 完成：把 stale 的 running 改成
  `failed`，`error.code=worker_lost`，`retryable=true`。不自动重跑。
- `deadline_at` 由 `--timeout` 计算。软超时用 context 取消；超过
  `deadline_at + 30s` 仍未退出，worker 收到 SIGTERM，再 5 秒后 SIGKILL。
- 超时结果为 `state=timeout`、`error.code=timeout`、`retryable=true`；
  已写出的部分层保留，报告 `coverage=partial`，不返回成功。
- 用户取消写 `cancelling`；worker 在 phase 边界检查取消。无法中断的 CGo 调用
  只能等返回或硬超时；期间状态保持 `cancelling`，不谎报 `cancelled`。

#### worker 执行模型

- `reify ... --background` 创建 `job.json` 后，启动同二进制的隐藏子命令
  `reify worker --job <job_id>`；argv 直接传参，不经过 shell。
- worker 用 `.reify/jobs/worker.lock` 的 `flock` 串行化重任务；默认并行度 1。
- 子进程脱离父进程会话，CLI/MCP 退出后继续运行。
- worker 在每个 phase 和每 N 个 unit 写进度；`job status` 只读文件，不连 socket。
- `job wait` 轮询 `job.json`（默认 200 ms，退避到 2 s），不占用 worker 线程。
- 同一 job 只允许一个 worker：`job.json.worker_pid` + 进程存活检查；重复启动退化为等待。
- 前台 `show` 不拿 `worker.lock`。跨进程同时解析同一函数可能重复计算；
  SQLite 唯一约束和单进程 singleflight 保证结果幂等，不保证只算一次。
- Windows 暂不提供 `flock` 语义；v0.2 在这些平台返回
  `job_backend_unavailable`，要求 `--foreground`。

### 4.4 缓存键与失效

#### 三层键

```text
target_id  = tgt:sha256:<binary-sha256>
project_id = <binary-sha256>                 # yaklang project 库文件名
unit_id    = unit:fn:<addr>:<name>           # native
           | unit:method:<class>#<name><descriptor>  # Java
           | unit:target:<binary-sha256>     # 整程序视图
```

`project_id` 与 `target_id` 的 hash 相同；不需要第二套映射。

逻辑缓存键：

```text
cache_key = sha256(
  "reify-cache-v1\n" +
  target_sha256 + "\n" +
  loader_version + "\n" +
  analyzer_version + "\n" +
  entry_version + "\n" +
  unit_id + "\n" +
  view + "\n" +
  options_hash
)
```

- `loader_version`：基础层版本，来自 `project.LoaderVersion`。
- `analyzer_version`：反汇编/LowIR/源码版本，来自 `project.AnalyzerVersion`。
- `entry_version`：reify 版本 + commit；入口映射变化时单独失效视图。
- `view`：`asm|lowir|source|ssair|structs|java-source`。
- `options_hash`：规范化 JSON 的 sha256；包含 `mode`、`asm_syntax`、`detail`、
  `source_mode`、`max_bytes` 等影响输出的选项。
- `ssair` 不持久化，`cache.hit` 永远为 false；重复查询用 `program save`。
- 查询不存在的 unit 不做负缓存；每次返回 `unit_not_found`。

上游 project 库的实际存储键是：

```text
(binary_id, function_id, analyzer_version, view, options_key)
```

`function_id` 是 project 库的本地行号，不等于 `unit_id`。适配层负责：

1. 用 `ResolveFunction` 把 `unit_id` 解析为本地 `Function`；
2. 校验该行属于当前 `binary_id`；
3. 用逻辑 `cache_key` 对外报告，用本地键读写 SQLite。

名称变化会产生新的 `unit_id` 和新的逻辑键；旧 artifact 保留到项目库清理。
地址 0 的可重定位对象可能多个函数共享地址，`unit_id` 需要加序号；
v0.2 把这种情况标为 `coverage=partial`，不伪造唯一 ID。

#### 失效

| 事件 | 动作 | 对外字段 |
| --- | --- | --- |
| 二进制内容变化 | 新 sha256 → 新 project；旧 project 保留到 TTL/ prune | `target_id` 变化 |
| loader 版本变化 | `project.alignVersions` 重建基础层；清派生层 | `cache.invalidated=true` |
| analyzer 版本变化 | 清 asm/LowIR/source 派生行 | `cache.invalidated=true` |
| reify 入口版本变化 | 只失效 `source/structs/java` 视图，不删 asm/LowIR | `cache.entry_version` |
| 函数 ID 变化 | 新逻辑键；旧行保留 | `cache.key` 变化 |
| project schema 更高 | 不自动删除；返回 `cache_version_mismatch` | `retryable=false` |
| 源文件大小变化 | `ErrSourceUnavailable` → `input_changed` + `reimport_required` | `retryable=false` |
| 源文件同大小漂移 | 上游不检测；诊断 `source_drift_unverified` | `coverage=partial` |
| 层行损坏 | 删除该层并重建一次；失败返回 `cache_corrupt` | `retryable=true` |

- 缓存对象随 `show/lift` 返回：
  ```json
  {"cache":{"hit":true,"layer":"lowir","key":"sha256:...",
            "loader_version":"reify-project-loader-2",
            "analyzer_version":"reify-project-analyzer-2",
            "entry_version":"0.2.0+abc1234",
            "built_at":"2026-12-09T09:59:00+08:00",
            "parse_millis":38,"invalidated":false}}
  ```
- `cache.hit=true` 只说明层已存在；`parse_millis` 来自首次物化。
- `--refresh` 只失效当前 `unit_id + layer`，不动整个 project。
- 项目库默认上限 2 GiB；`reify job prune` 只清 job 记录，缓存淘汰计划放在
  `reify cache` 子命令，v0.2 不默认自动删除 project。
  运行中的 job 不参与 prune；evidence 不参与缓存淘汰。
- `program` 不自动清理旧 program；清理必须显式 `program drop`。

### 4.5 首屏性能目标

“首屏”指 `detect` 返回 target，加上 `index` 第一页 unit；不含 `show` 代码。
下列是设计目标，未在 reify 入口实测；后端数字来自
`docs/reify-binary-project-store.md` 的 2026-11-30 测量。

| 场景 | p50 | p95 | 备注 |
| --- | --- | --- | --- |
| `detect` ≤64 MiB | 40 ms | 200 ms | 含 sha256；不解析 |
| `detect` ≤256 MiB | 120 ms | 800 ms | 超出走后台 |
| `index /bin/ls` 首页 | 100 ms | 500 ms | 后端 import 9–269 ms |
| `index` 15.2 MiB Go、16k 函数 | 700 ms | 1.5 s | 后端 import 624–951 ms |
| `index` 1,606 类 jar | 300 ms | 1 s | 类头枚举，不反编译 |
| `show --detail summary` | 10 ms | 100 ms | 只读边界 |
| `show full` 普通函数 | 200 ms | 1 s | 后端 52 ms 起 |
| `show full` GC 密集函数 | 600 ms | 1.5 s | 后端 359–410 ms CLI |
| `show` 缓存命中 | 5 ms | 50 ms | 后端 11–25 ms CLI |
| `lift` 单函数 source | 300 ms | 1 s | 后端 114 ms |
| `lift` 单函数 ssair | 300 ms | 1.5 s | 每次重算 |
| 后台 job 受理 | 10 ms | 50 ms | 写 job.json + spawn |
| 首个进度事件 | 100 ms | 500 ms | worker 启动 |
| 首屏总计 ≤64 MiB | 500 ms | 2 s | detect + index 首页 |

约束：

- `index` 首次遇到未导入的二进制时，元数据 import 也算首屏预算；超过 2 秒
  自动转后台，返回 handle，而不是让请求超时。
- 首次 `show full` 包含“解析 + 落库 + fsync”。慢盘上可能超过 1 秒；
  报告 `cache.parse_millis` 和 `cache.persist_millis`，不把慢盘写成解析慢。
- 首屏内存目标：入口进程 p95 ≤ 256 MiB；后台 worker 单独计量，不把
  `structs` 的峰值算进首屏。
- 目标测量方法：安静机器、冷缓存、20 次、CLI 墙钟；同时记录
  `/proc/pressure/io`。达不到就降级为后台，不改目标数字。

### 4.6 CLI 与 MCP 暴露

#### CLI

```bash
# 首屏：不解析代码
reify index /bin/ls --kind function --limit 50 --json
reify show /bin/ls --unit unit:fn:0x401000:main --detail summary --json

# 读一个函数：只解析这个函数
reify show /bin/ls --unit unit:fn:0x401000:main \
  --detail full --layer lowir --json
reify lift /bin/ls --unit unit:fn:0x401000:main --mode ssair --json

# 整程序：先返回 handle
reify structs /bin/ls --background --json
reify lift /bin/ls --mode ssair --background --json

# 控制面
reify job status job:01J... --json
reify job wait   job:01J... --timeout 10m --json
reify job result job:01J... --json
reify job cancel job:01J...
reify job list --state running --json
reify job recover job:01J...
```

- 通用 flag：`--background`、`--foreground`、`--wait`、`--timeout`、
  `--idempotency-key`、`--job-dir`、`--project-dir`、`--refresh`。
- `reify job prune` 清理过期 job；project 缓存淘汰不在 v0.2 自动执行。
- `--background` 与 `--wait` 互斥；`--wait` 是 `job wait` 的快捷方式。
- 不带 `--json` 时，受理只打印一行 `job:... queued` 和 next 命令。
- `reify job wait` 超时但 job 仍在运行：`ok=true`、`wait.timed_out=true`、
  `job.state=running`；不是错误。
- `reify job result` 在非终态：`ok=false`、`error.code=job_not_terminal`。
- `reify job result` 在 failed/timeout/cancelled：`ok=false`，`error` 取
  `job.error`，同时保留 `job` 对象。

#### MCP

新增一个控制面工具，不增加分析工具数量：

```json
{"name":"reify_job","arguments":{
  "action":"status|wait|result|cancel|list|recover",
  "job_id":"job:01J...",
  "wait_seconds":10,
  "state":"running",
  "detail":"summary"
}}
```

- `action=wait` 的 `wait_seconds` 上限 30；超过就返回当前 handle，
  `wait.timed_out=true`。MCP 不阻塞数分钟。
- 所有分析工具新增可选 `background` 和 `wait_seconds`：
  - `reify_index`：默认 `background=false`；元数据 import 超过预算才后台。
  - `reify_show`：单 unit 默认 `background=false`；`summary` 不解析。
  - `reify_lift`：有 `unit_id` 默认 false；无 `unit_id` 默认 true。
  - `reify_structs`：默认 true；`wait_seconds>0` 时最多等 30 秒。
  - `reify_java`：`class` 指定默认 false；整包默认 true。
  - `reify_search`：默认 false；`--program` 大查询可显式 true。
- 工具返回沿用同一 `schema.Report`；`job` 字段可选。没有 job 的前台结果不带
  `job`，不是 `job:null`。
- MCP `progressToken`（`_meta.progressToken`）存在时，worker 可发
  `notifications/progress`；不支持时客户端仍可轮询 `reify_job status`。
- `isError` 只在协议/参数/受理失败时为 true；已受理但任务失败时返回
  `ok=false` + `job.error`，让 agent 能读到 job 状态。

#### 与统一抽象、ID 规则保持一致

```text
job.target_id = target_id
job.unit_id   = unit_id（整程序为 unit:target:<sha256>）
result.units[].unit_id = 同一个 unit_id
evidence.target_id / unit_id = 同一组 ID
job_id = job:<ULID>（只属于执行层，不进 Target/Unit/Evidence 命名空间）
```

- 后台 `structs` 结果里的 `unit:struct`、`unit:field` 仍按第 6.5 节规则生成。
- `job` 成功写 evidence 时，`evidence.source.producer.job_id` 记录 handle；
  evidence 的 `target_id`/`unit_id` 不复制 job ID。
- `show` 前后台返回同一 `unit` 形状；差别只有 `job` 和 `cache`。
- CLI 与 MCP 都调用 `internal/service`；job 逻辑不得在两边各写一份。

### 4.7 与 yaklang `feat/reify/lazy-binary-project-store` 对接

**入口契约优先。** 第 4.2–4.6 节先冻结 `list/show/lift` 的解析时机、`job` 形状、
缓存键和 CLI/MCP 字段；懒加载分支按这些契约调整实现，不反向改入口语义。

实际分支名是 `feat/reify/lazy-binary-project-store`，不是
`feat/reify/lazy-binary-store`。以 2026-12-09 的 checkout 为准：

- 分支 HEAD：`67911ee6fa`。
- 当前 reify 的 `go.mod` 指向 `feature-reify-struct-recover`；该 checkout
  还没有 `common/yak/reify/project`。
- 分支比当前 checkout 多 66 个提交；包含内存分析 rebase，不能只 cherry-pick
  `project/` 目录。
- 分支文档：`docs/reify-binary-project-store.md`。
- 分支 CLI：`common/yak/reify/cmd/reify-project`，只用于测量，不是 reify 入口。

#### 直接使用的 Go API

| reify 行为 | yaklang project API | 说明 |
| --- | --- | --- |
| `index` 首次打开 | `project.OpenStore(dir)` → `Store.Import(ctx, path)` | 只写元数据，不解析 |
| `index` 已有 project | `Store.Open(ctx, path)` / `Store.OpenID(ctx, sha)` | 按路径或 sha256 |
| `index --kind function` | `Project.Functions(FunctionQuery)` | keyset 分页；返回 `Parsed` |
| `index --kind symbol` | `Project.Symbols(SymbolQuery)` | 不解析 |
| `show summary` | `Project.ResolveFunction(ref)` | 不解析 |
| `show --layer asm` | `Project.Assembly(ref)` | 首次只反汇编 |
| `show --layer lowir` | `Project.LowIR(ref)` / `FunctionDetail(ref)` | 首次同时写 asm + LowIR |
| `lift --mode source` | `Project.Source(ref)` | 可选缓存；`WithForceRefresh` |
| `lift --mode ssair` | `Project.SSAIR(ref)` | 每次重算，不落库 |
| `index` 缓存状态 | `Function.Parsed`、`Stats` | 不触发解析 |
| 版本信息 | `AnalyzerVersion`、`LoaderVersion`、`SchemaVersion` | 填入 `cache` |
| 错误 | `ErrProjectNotFound`、`ErrNoFunction`、`ErrSourceUnavailable`、`ErrUnsupportedSchema`、`*QueryError` | 映射到统一错误码 |

#### 不能直接使用的部分

- **`structs` / 整程序结构恢复**：project 库只做按函数 lift 与 LowIR；
  结构恢复仍走现有 native backend 和 `reify.Lift`，由 job 包住。
- **`search` / SyntaxFlow**：project 库不实现 SSA program 和 SyntaxFlow。
  仍需 `ssaapi` + `program`；后台 search 只复用 job/handle，不复用 project 缓存。
- **Java**：project 库是原生二进制项目库；jar/class 用 javajive 的类枚举、
  `ParseClass`、`Decompile`，缓存键换成 `jar sha256 + javajive 版本 + class/method`。
- **后台任务**：分支没有 job、handle、worker、进度。第 4.3 节是 reify 新增层，
  不改 `project` 的 SQLite schema。
- **跨进程单次解析**：分支的 singleflight 只在进程内；reify worker 串行化重任务，
  但前台 `show` 仍可能和 worker 重复解析同一函数。文档必须如实写这个限制。

#### 错误映射

| project 错误 | reify `error.code` | 可重试 |
| --- | --- | --- |
| `ErrProjectNotFound` / `ErrNoFunction` | `unit_not_found` | 否 |
| `ErrSourceUnavailable` | `input_changed` + `reimport_required` | 否 |
| `ErrUnsupportedSchema` | `cache_version_mismatch` | 否 |
| `*QueryError` | `usage_error` | 否 |
| `context.DeadlineExceeded` | `timeout` | 是 |
| SQLite busy / IO | `cache_busy` / `cache_io_error` | 是 |
| 其他解析错误 | `backend_failed` | 视情况 |

#### 上游限制如何暴露

- 完全 strip：project 只有入口边界；`index` 返回 1 个 function，
  `coverage=partial`，`diagnostics[].code=stripped_boundaries`。
- 函数 >64 KiB：LowIR 截断；`diagnostics[].code=function_truncated`。
- 源文件同大小替换：上游只比大小；`diagnostics[].code=source_drift_unverified`。
- analyzer/loader 升级：上游清整个项目的派生层；`cache.invalidated=true`，
  首个 `show` 会重建，不能宣称“只失效一个函数”。
- 慢盘 fsync：首次 `show` 可能远慢于解析；`cache.persist_millis` 单独报告。

#### 接入步骤

1. 入口先按本节的 `View/ExecMode/job/cache` 契约实现适配层；
   `feat/reify/lazy-binary-project-store` 可并行调整，不阻塞入口。
2. 分支稳定后合入 yaklang 主线；发布前 pin 合并后的 commit/tag。
3. 开发期把 reify 的 `replace` 指向该分支的独立 worktree；不要让
   `feature-reify-struct-recover` 和 lazy 分支共用一个 checkout。
4. 在 `internal/backend/native` 增加 `project` 适配器；只 import
   `github.com/yaklang/yaklang/common/yak/reify/project`，不复制代码。
5. 在 `internal/service` 增加 `ExecMode`（foreground/background）和
   `View`（summary/asm/lowir/source/ssair）；CLI/MCP 只传参。
6. 新增 `internal/jobstore`：job.json、flock、worker 子命令、wait/result/cancel。
7. schema 只加 optional `job/cache/layers`；不升 `schema_version`。
8. 测试：缓存命中、版本失效、超时、worker 崩溃、job 过期、CLI/MCP 同结果。
9. 发布前仍要解决 `go install` 的绝对路径 replace；分支合并不自动解决这一点。

## 5. 统一工具面

### 5.1 Canonical 与兼容

**Canonical（新，建议 v0.2）**

| CLI | MCP | 作用 |
| --- | --- | --- |
| `reify capabilities` | `reify_capabilities` | 后端版本、格式/语言、缺口、预算 |
| `reify detect` | `reify_detect` | target + capability manifest |
| `reify index` | `reify_index` | 统一 unit 列表 |
| `reify show` | `reify_show` | 一个 unit 的详情 |
| `reify lift` | `reify_lift` | 一个 unit 的代码/IR |
| `reify search` | `reify_search` | SyntaxFlow 查询 |
| `reify evidence` | `reify_evidence` | 证据 put/get/verify/export |
| `reify program` | `reify_program` | SSA program 保存/列出/删除 |
| `reify job` | `reify_job` | 控制面：job 状态/等待/结果/取消/恢复（见 4.3、4.6） |
| `reify mcp` | — | stdio server |
| `reify version` | — | 版本 |

**兼容（保留，不删除）**

| CLI | MCP | 映射 |
| --- | --- | --- |
| `reify structs` | `reify_structs` | `show --kind struct` 的全量版 |
| `reify java` | `reify_java` | `index --kind class` + `lift --mode source` |
| `reify disasm` | `reify_disasm` | `lift --mode asm` |

`job` 不是第 9 个分析工具；它是执行控制面。8 个分析工具仍按 unit 取证，
`job` 只负责长任务的生命周期。`list` 是 `index --kind function` 的 CLI 别名，
MCP 不新增 `reify_list`。

命名理由：

- `search` 比 `audit` 更直接；CLI 同时接受 `audit` 作为别名，兼容上游。
- `show` 避免 `inspect` 与 `detect` 混淆。
- `program` 明确是 SSA 生命周期，不把“保存”藏进 `search` 的副作用。
- `job` 与分析命令分开；后台语义不污染 `show/lift` 的同步返回。

### 5.2 CLI 清单

| 命令 | 状态 | 输入 | 输出 | 默认/上限 |
| --- | --- | --- | --- | --- |
| `capabilities` | 新增 | 无 | backends/formats/languages/limits | 无 |
| `detect` | 扩展 | path | target/capabilities/stats | 60 s；summary |
| `index` | 新增 | path, kind, name, address, string, offset, limit | units/page/coverage | 2 min；50/500 |
| `show` | 新增 | path, unit, include, layer, background | unit/xrefs/layout/evidence + cache | 5 min；单 unit；summary 不解析 |
| `lift` | 扩展 | path, unit, mode, address/size, background | text/IR/job + evidence | 10 min；无 unit 默认后台；1 MiB inline |
| `search` | 新增 | path/program, query/rule-file, unit, offset, limit | matches/page/coverage | 10 min；100/1000 |
| `evidence` | 新增 | put/get/verify/export, dir | evidence/finding/path | 文件型 |
| `program` | 新增 | save/list/status/drop, name, replace | program_id/status | 10 min |
| `job` | 新增 | status/wait/result/cancel/list/recover | job/result/error | 控制面；wait 可长 |
| `structs` | 兼容 | path, min-fields, max-structs, struct, offset, background | structs/stack 或 job | 默认后台；10 min |
| `java` | 兼容 | path, class, source, max-classes, offset, background | classes/source 或 job | class 同步；整包默认后台 |
| `disasm` | 兼容 | path, func/address/size | disassembly | 10 min |
| `mcp` | 保留 | stdio | JSON-RPC | — |
| `version` | 保留 | — | version/commit/build_time | — |

公共 flag：`--json`、`--detail summary|full`、`--save`、`--deterministic`、
`--timeout`、`--offset`、`--limit`、`--max-bytes`、`--evidence-dir`、
`--background`、`--foreground`、`--wait`、`--job-dir`、`--project-dir`、`--refresh`、
`--idempotency-key`。

### 5.3 CLI 细节

#### `reify capabilities`

- 输入：无。
- 输出：`backends[]`（name/version/commit）、`formats[]`、`languages[]`、
  `limits`（timeouts、max page、jobs.parallel）、`missing[]`（PDB/xref/diff/Java-SSA 等）。
- 错误：`internal_error`。
- 边界：只读本地版本与编译期能力，不扫描目标，不联网。

#### `reify detect`

- 输入：`<path>`；`--detail`；`--deterministic`；`--timeout`。
- 输出：`target{target_id,input,kind,format,arch,bits,os,byte_order,language}`、
  `capabilities[]`、`stats`、`diagnostics`、`page`（如列 unit 摘要）。
- 错误：`input_not_found`、`unsupported_input`、`backend_failed`、`timeout`。
- 边界：不返回代码；summary 不返回 symbols/functions 列表；默认 60 s。

#### `reify index`

- 输入：`<path>`；`--kind`（function/method/class/struct/field/symbol/import/export）；
  `--name`、`--address`、`--string`（子串）；`--offset`、`--limit`；
  `--detail`；`--timeout`。
- 输出：`target_id`、`units[]`（每项带 `layers.parsed`）、
  `page{offset,limit,returned,total,next_offset,has_more}`、`coverage`、`diagnostics`。
- 错误：`input_not_found`、`unsupported_input`、`backend_failed`、`timeout`。
- 边界：默认 50，最多 500；`--limit 0` 表示最多 500，不表示无限；不返回代码。

#### `reify show`

- 输入：`<path>`；`--unit <unit_id>`；`--include layout,xrefs,fields,strings`；
  `--layer asm|lowir|source`；`--background`；`--detail`；`--timeout`。
- 输出：`unit`（含 `signature/range/address/size/parent_id`、`layers.parsed`）、
  可选 `layout`/`xrefs`/`cache`、`evidence_ids`、`coverage`；后台时 `job`。
- 错误：`unit_not_found`、`unsupported_input`、`backend_failed`、`timeout`。
- 边界：单 unit；`summary` 不解析，`full` 只解析这一个 unit；`xrefs.status=unavailable`
  时给 `reason`，不补假边。解析时机见 4.2。

#### `reify lift`

- 输入：`<path>`；`--unit`（或兼容 `--func`/`--address`+`--size`）；
  `--mode asm|lowir|ssair|source|all`；`--asm-syntax intel|att`；
  `--detail`；`--save`；`--max-bytes`；`--background`；`--timeout`。
- 输出：`unit_id`、`mode`、`text`/`disassembly`/`lowir`/`ssair`/`source`、
  `stats`、`cache`、`evidence_id`、`page`；无 unit 或后台时返回 `job`。
- 错误：`unit_not_found`、`usage_error`（func/address 互斥）、`timeout`、
  `backend_failed`、`limit_exceeded`、`job_not_terminal`。
- 边界：一次一个 unit；默认 summary 不带文本；full 默认 1 MiB，超出写 evidence 文件。
  无 unit 的整程序 lift 一律后台，不在前台阻塞。

#### `reify search`

- 输入：`<path>` 或 `--program <program_id>`；`--query` 或 `--rule-file`；
  `--unit`（后置过滤）；`--language`；`--offset`、`--limit`；
  `--detail`、`--save`、`--evidence-dir`、`--timeout`、`--deterministic`、
  `--background`。
- 输出：`query`、`program_id`、`matches[]`、`page`、`coverage`、`evidence_id`、
  `diagnostics`；后台时 `job`。
- 错误：`query_error`、`program_not_found`、`capability_missing`、
  `timeout`、`backend_failed`。
- 边界：默认 100，最多 1000；query ≤ 64 KiB；不执行任意文件/网络操作；结果超 1 MiB 落盘。

#### `reify evidence`

- 输入：`put|get|verify|export`；`--dir .reify`；`--from <json>`；`--parent <id>`；
  `--id`；`--out`。
- 输出：`evidence_id`、`digest`、`verified`、`path`。
- 错误：`evidence_not_found`、`evidence_integrity_mismatch`、`usage_error`。
- 边界：只写 evidence root；内容寻址；不覆盖已有 ID；export 只读。

#### `reify program`

- 输入：`save|list|status|drop`；`<path>`；`--name <id>`；`--replace`；
  `--db <path>`；`--timeout`。
- 输出：`program_id`、`target_id`、`units_total`、`status`。
- 错误：`program_exists`、`program_not_found`、`timeout`、`backend_failed`。
- 边界：默认拒绝覆盖；数据库路径只能是用户给定或默认目录；不自动清理旧 program；
  清理必须显式 `program drop`。后台任务见 4.3。

### 5.4 MCP 工具清单

| 工具 | 状态 | 最小输入 | 主要输出 | 错误 |
| --- | --- | --- | --- | --- |
| `reify_capabilities` | 新增 | `{}` | backends/formats/languages/limits/missing | `internal_error` |
| `reify_detect` | 扩展 | `path` | target/capabilities/stats | detect 错误 |
| `reify_index` | 新增 | `path` | units/page/coverage | index 错误 |
| `reify_show` | 新增 | `path, unit_id, layer` | unit/layout/xrefs/cache | `unit_not_found` |
| `reify_lift` | 扩展 | `path, unit_id?, mode` | text/IR/job/evidence | lift 错误 |
| `reify_search` | 新增 | `query` + (`path` 或 `program_id`) | matches/page/coverage | `query_error` 等 |
| `reify_evidence` | 新增 | `action` | evidence/digest/verified | evidence 错误 |
| `reify_program` | 新增 | `action` | program_id/status | program 错误 |
| `reify_job` | 新增 | `action` | job/result/error | job 错误 |
| `reify_structs` | 兼容 | `path`（默认后台） | structs/stack 或 job | 现有 |
| `reify_java` | 兼容 | `path, class?`（整包默认后台） | classes/source 或 job | 现有 |
| `reify_disasm` | 兼容 | `path` | disassembly | 现有 |

#### `reify_capabilities`

- 输入：无（可 `timeout_seconds`，忽略）。
- 输出：`backends[]`、`formats[]`、`languages[]`、`limits{}`、`missing[]`、
  `build{version,commit,platform}`。
- 错误：`internal_error`。
- 边界：只读，毫秒级；不探测目标。

#### `reify_detect`

- 输入：`path`、`detail`（默认 summary）、`deterministic`、`timeout_seconds`。
- 输出：`target`、`capabilities[]`、`stats`、`diagnostics`、`error?`。
- 错误：`input_not_found`、`unsupported_input`、`backend_failed`、`timeout`。
- 边界：默认 60 s；summary 不返回列表；不返回代码。

#### `reify_index`

- 输入：`path`、`kind`、`name`、`address`、`string`、`offset`、`limit`、
  `detail`、`timeout_seconds`。
- 输出：`target_id`、`units[]`、`page`、`coverage`、`diagnostics`。
- 错误：同 CLI index。
- 边界：默认 50，最多 500；不返回代码。

#### `reify_show`

- 输入：`path`、`unit_id`、`include`（`layout|xrefs|fields|strings`）、
  `layer`（`asm|lowir|source`）、`background`、`detail`、`timeout_seconds`。
- 输出：`unit`、`layers.parsed`、`layout?`、`xrefs?`、`cache?`、`evidence_ids`、
  `coverage`；后台时 `job`。
- 错误：`unit_not_found`、`unsupported_input`、`timeout`。
- 边界：单 unit；xref 不可用时返回 `status:"unavailable"`。

#### `reify_lift`

- 输入：`path`、`unit_id?`、`mode`、`offset`、`limit`、`detail`、`save_path?`、
  `background`、`timeout_seconds`、`deterministic`。
- 输出：`unit_id`、`mode`、`text`/`ssair`/`source`、`page`、`cache?`、`evidence_id`；
  无 `unit_id` 或后台时返回 `job`。
- 错误：`unit_not_found`、`backend_failed`、`timeout`、`limit_exceeded`。
- 边界：一次一个 unit；inline ≤ 1 MiB；超限写 evidence 并返回 summary。

#### `reify_search`

- 输入：`path` 或 `program_id`；`query`；`unit_id?`；`language?`；`offset`、`limit`；
  `detail`、`timeout_seconds`、`deterministic`。
- 输出：`query`、`program_id`、`matches[]`、`symbol_table`、`page`、`coverage`、
  `evidence_id`、`diagnostics`。
- 错误：`query_error`、`program_not_found`、`capability_missing`、`timeout`。
- 边界：默认 100，最多 1000；query ≤ 64 KiB；不执行任意文件/网络操作。

#### `reify_evidence`

- 输入：`action`（`put|get|verify|export`）、`dir?`、`from?`、`parent?`、`id?`、`out?`。
- 输出：`evidence_id`、`digest`、`verified`、`path`、`error?`。
- 错误：`evidence_not_found`、`evidence_integrity_mismatch`、`usage_error`。
- 边界：evidence root 内；内容寻址；不覆盖。

#### `reify_program`

- 输入：`action`（`save|list|status|drop`）、`path?`、`name?`、`replace?`、`db?`、
  `timeout_seconds`。
- 输出：`program_id`、`target_id`、`units_total`、`status`。
- 错误：`program_exists`、`program_not_found`、`timeout`。
- 边界：默认拒绝覆盖；不自动清理旧 program；清理必须显式 `drop`。
  后台任务见 4.3。

#### `reify_job`

- 输入：`action`（`status|wait|result|cancel|list|recover|prune`）、`job_id?`、
  `wait_seconds?`（≤30）、`state?`、`detail?`。
- 输出：`job`；`result` 只在 `succeeded` 且请求结果时返回。
- 错误：`job_not_found`、`job_expired`、`job_not_terminal`、`worker_lost`、
  `job_backend_unavailable`。
- 边界：控制面，只读写 `.reify/jobs`；不解析目标，不新增分析工具。
  完整语义见 4.3 和 4.6。

### 5.5 错误码

保留现有 code；新增以下 code。CLI exit code 仍是 0–6；新 code 映射到最近的退出码。

| code | 含义 | exit | 动作 |
| --- | --- | --- | --- |
| `input_not_found` | 输入不存在 | 3 | 停止 |
| `unsupported_input` | 格式/后端不支持 | 4 | 停止/换目标 |
| `unit_not_found` | unit ID 不存在 | 3 | 重新 index |
| `program_not_found` | program 不存在 | 3 | save 或换 path |
| `program_exists` | 同名 program 已存在 | 2 | 加 `--replace` 或换名 |
| `evidence_not_found` | evidence 不存在 | 3 | 重新取证 |
| `evidence_integrity_mismatch` | evidence hash 不符 | 5 | 重新观察 |
| `query_error` | SyntaxFlow 编译/执行错误 | 2 | 修 query |
| `capability_missing` | 后端能力缺失 | 4 | 报告缺口 |
| `limit_exceeded` | 输出/结果超限 | 2 | 分页/落盘 |
| `cancelled` | 调用取消 | 1 | 保留已有 evidence |
| `timeout` | 超时 | 6 | 缩小范围/加时 |
| `input_changed` | 源文件变了，需 reimport | 3 | 重新导入 |
| `job_not_found` | job 不存在 | 3 | 检查 job_id |
| `job_expired` | job 记录过期 | 3 | 重新提交 |
| `job_not_terminal` | job 未结束，不能取结果 | 2 | wait/status |
| `job_backend_unavailable` | 本机不能启动后台 worker | 4 | 用 --foreground |
| `worker_lost` | worker 崩溃/心跳丢失 | 5 | recover 后重试 |
| `cache_version_mismatch` | 项目库 schema/版本不兼容 | 5 | 重建 project |
| `cache_corrupt` | 缓存层损坏 | 5 | 删层重建 |
| `cache_busy` | SQLite 写锁等待超时 | 6 | 重试/串行 |
| `cache_io_error` | 缓存 IO 失败 | 5 | 检查磁盘 |
| `backend_failed` | 后端失败 | 5 | 读 diagnostics |
| `internal_error` | 内部错误 | 1 | 上报 |

兼容：`class_not_found` 保留为 `unit_not_found` 的别名，旧客户端仍可匹配。

### 5.6 分页、截断、输出预算

- `page` 对象：`offset/limit/returned/total/next_offset/has_more`。
- 旧 `truncated[]` 保留；新增 `page`；不删除旧字段。
- 默认 `limit`：index 50、search 100、evidence 100；最大 500/1000。
- `limit=0` 不是无限；它等于默认上限。需要更多用 `offset` 或 `--save`。
- `summary` 目标 ≤ 32 KiB；`full` inline 目标 ≤ 1 MiB；超大结果必须 `--save`/evidence。
- 文本（lift/source）用 `--max-bytes`；超出写文件，不在 stdout 截断后假装完整。
- 所有截断都写 `page`/`truncated`/`diagnostics`；不静默。

## 6. 统一抽象

### 6.1 Target

```json
{
  "target_id": "tgt:sha256:<sha256>",
  "input": {"path": "/bin/ls", "abs_path": "/bin/ls", "size": 166640, "sha256": "..."},
  "kind": "native",
  "format": "elf",
  "arch": "amd64",
  "bits": 64,
  "os": "linux",
  "byte_order": "little",
  "language": "c",
  "capabilities": [
    {"id": "native.detect", "status": "supported"},
    {"id": "native.xref", "status": "unavailable", "reason": "upstream not implemented"}
  ],
  "stats": {"symbols_total": 247, "functions_total": 340, "units_total": 340}
}
```

- `target_id` 由内容 hash 决定；同一 bytes 在任何路径都是同一个 target。
- hash 策略：evidence 模式必须流式 sha256；`--no-hash` 只允许 detect summary，
  此时 `target_id=tgt:size:<size>:mtime:<mtime>`，不能写 evidence。
- `kind` 只表达大类：`native|java|archive|directory|unknown`；`format` 表达容器。
- `capabilities` 是能力清单，不是承诺；`unavailable/missing_engine` 必须给 `reason`。

### 6.2 Unit

```json
{
  "unit_id": "unit:fn:0x401000:parse_header",
  "kind": "function",
  "name": "parse_header",
  "qualified_name": "parse_header",
  "language": "c",
  "range": {"kind": "address", "start": 4198400, "end": 4198560},
  "address": "0x401000",
  "size": 160,
  "signature": "int parse_header(const char *buf, size_t len)",
  "parent_id": "unit:module:libsample.so",
  "xrefs": {"status": "unavailable", "reason": "upstream not implemented"},
  "evidence_ids": ["ev:sha256:..."],
  "confidence": "high",
  "legacy_ids": ["fn:0x401000:parse_header"]
}
```

Java：

```json
{
  "unit_id": "unit:method:com/example/App#login(Ljava/lang/String;)V",
  "kind": "method",
  "name": "login",
  "qualified_name": "com.example.App.login",
  "language": "java",
  "range": {"kind": "source", "file": "App.java", "start_line": 42, "end_line": 58},
  "address": null,
  "size": null,
  "signature": "void login(String)",
  "parent_id": "unit:class:com/example/App",
  "xrefs": {"status": "planned", "reason": "Java xref adapter not implemented"},
  "evidence_ids": [],
  "confidence": "high",
  "legacy_ids": ["class:com/example/App#login"]
}
```

Unit kind：

| kind | native 来源 | Java 来源 | 关键字段 |
| --- | --- | --- | --- |
| `function` | 符号/恢复边界 | — | address, size, signature |
| `method` | — | class + method_info | range, signature, parent |
| `class` | — | class_info | fields, methods, super, interfaces |
| `struct` | `structrecover.Struct` | — | size, fields, confidence |
| `field` | struct field / symbol | field_info | offset/descriptor, parent |
| `symbol` | 导入/导出/调试符号 | — | address, library, imported |
| `module` | 文件/映像 | jar/class 容器 | name, path |
| `import`/`export` | PE/ELF/Mach-O 表 | — | library, name |

### 6.3 符号、函数、交叉引用

- **Symbol** 是名字/地址的事实；**Function** 是代码 unit；**Method** 是 Java 的 code unit。
  一个 symbol 可以指向一个 function；一个 function 可以有多个 symbol 别名。
- **XRef** 统一为有向边：
  ```json
  {"kind":"call","from":"unit:fn:0x401000:main","to":"unit:fn:0x401100:parse",
   "site":{"kind":"address","start":4198464,"end":4198470},
   "evidence_ids":["ev:..."],"status":"available"}
  ```
  `kind`：`call|data|reference|inherit|implement`；`status`：`available|partial|unavailable|planned`。
- 当前没有 xref 实现；`show.xrefs` 返回 `status:"unavailable"` 与 `reason`。
  这是诚实的能力声明，不是空数组。

### 6.4 映射矩阵

| 概念 | ELF / PE / Mach-O | jar / class | 统一字段 |
| --- | --- | --- | --- |
| target | 文件 + image | jar/class + archive | `target_id/format/arch/language` |
| 代码单元 | function / symbol | method | `unit_id/kind/name/signature` |
| 类型单元 | struct / class（恢复） | class | `unit_id/kind/fields` |
| 成员 | field offset / symbol | field descriptor | `unit_id/parent_id/name` |
| 位置 | virtual address / file offset | source file + line | `range.kind=address|source` |
| xref | call/relocation（planned） | method ref/invoke（planned） | `xrefs[]` |
| 代码层 | asm/lowir/ssair/source | source（javajive） | `lift.mode` |
| 搜索 | SSA SyntaxFlow | Java SSA（planned） | `search.matches` |
| 证据 | 命令 + 报告 + hash | 命令 + 报告 + hash | `evidence_id` |

### 6.5 ID 规则

```text
tgt:sha256:<64 hex>
unit:fn:<addr>:<name>
unit:method:<internal>#<name><descriptor>
unit:class:<internal>
unit:struct:<name>
unit:field:<parent>@<offset|name>
unit:sym:<name>@<library>
ev:sha256:<64 hex>
match:<value-uuid>:<variable>
fnd:<target8>:<序号>
path:<target8>:<序号>
job:<26 字符 ULID>
```

- 名字中的 `:`/`#`/`@` 用 percent-encode；冲突加 `#2`，不改原名。
- `unit_id` 不含时间、随机数和绝对路径；跨机器稳定。
- `unit.layers.parsed`、`cache.hit` 只表示缓存状态，不改变 `unit_id`。
- 旧 ID（`fn:`、`class:`、`struct:`、`stack:`）保留在 `legacy_ids`；选择器继续接受。
- `job_id` 只属于执行层；不出现在 `target_id`、`unit_id`、`evidence_id` 的主体中。
  成功 evidence 用 `source.producer.job_id` 引用它。

### 6.6 Evidence / Finding / Path

Evidence：

```json
{
  "evidence_id": "ev:sha256:<digest>",
  "kind": "observation|inference|execution|comparison",
  "target_id": "tgt:sha256:<sha>",
  "unit_id": "unit:fn:0x401000:main",
  "claim": "main calls memcpy at 0x401020",
  "source": {"kind": "file", "path": ".reify/evidence/ev-...json", "sha256": "..."},
  "command": "reify search ...",
  "query": "memcpy(* as $args) as $call",
  "producer": {"tool": "reify", "job_id": "job:..."},
  "result_digest": "sha256:...",
  "coverage": "complete|partial|unknown",
  "confidence": "high|medium|low",
  "parent_evidence_id": "ev:sha256:...",
  "supersedes": null,
  "contradicts": [],
  "observed_at": "2026-12-08T18:00:00+08:00"
}
```

Finding：

```json
{"finding_id":"fnd:...","title":"...","status":"candidate|validated|rejected",
 "evidence_ids":["ev:..."],"confidence":"high","residual_risk":[]}
```

Path：

```json
{"path_id":"path:...","kind":"callflow|dataflow|execution",
 "steps":[{"from":"unit:...","to":"unit:...","site":{...},"evidence_ids":["ev:..."]}]}
```

规则：

- Finding 至少 1 条 Evidence；`validated` 至少 2 条独立 Evidence。
- Path 每步至少 1 条 Evidence；起点/终点要有 unit ID。
- `rejected` 也要保留证据，不能删。

### 6.7 schema 兼容

- `schema_version` 保持 1；新增字段全部 optional。
- 不重命名/删除：`input/kind/format/symbols/functions/structs/stack/stats/error`。
- 新字段：`target_id/capabilities/units/unit/query/matches/evidence/page/coverage/xrefs`。
- 后台新增 optional：`job/cache/layers`；`job` 只在后台/控制面出现，不是空对象。
- `truncated` 仍为字符串数组；新增 `page`。两者并存。
- `evidence.source.producer.job_id` 是 optional；旧 evidence 不带该字段仍有效。
- 只有无法兼容的破坏才升 `schema_version=2`，并提供一个版本的 dual output + 迁移说明。
- `data/index.json` 的 sample/build 字段不变；只加 optional `target_id`/`evidence_id`。

## 7. SyntaxFlow 代码搜索

### 7.1 定位

SyntaxFlow 是 yaklang 的 SSA 查询语言，不是 SQL，也不是正则。reify 只做三件事：

1. 把 target 变成 SSA program（native 走 `reify.Lift`，Java 走 Java SSA）。
2. 调用 `ssaapi` 的 `SyntaxFlowWithError`。
3. 把结果映射成稳定的 `matches/page/evidence`。

上游已有可复用路径：

- `common/yak/reify/cmd/reify/cli.go` 的 `save`/`audit`；`audit` 支持内存 program 和 `--program`。
- `common/yak/reify/docs/ssa.md` 的“落库与 SyntaxFlow 审计”。
- `common/yak/ssaapi.NewProgram(prog, nil)` 包装内存 SSA；`FromDatabase(name)` 加载已存 program。
- `Program.SyntaxFlowWithError(rule)` 执行查询。
- `common/yak/java/java2ssa` 提供 Java SSA 前端：`CreateBuilder`、
  `WrapWithPreprocessedFS`、`FilterParseAST`；`ssaapi.ParseProjectFromPath` 可把
  `.class`/`.jar`（经 `javaclassparser`）或源码目录编译成 SSA。reify 只做适配。

### 7.2 查询语法

沿用上游语法。已验证的例子：

```text
helper(* as $args) as $call
printf(* as $args) as $call
combine(* as $args) as $call
```

含义：

- `callee(* as $args)`：匹配调用，绑定实参到 `$args`。
- `as $call`：把匹配到的调用点绑定到 `$call`。
- 多个变量可以组合；具体算子、条件、数据流以 yaklang SyntaxFlow 文档为准。
- reify 不新增语法，不把自然语言转成 query；agent 直接给 query。

### 7.3 CLI

```bash
reify search ./libsample.so \
  --query 'memcpy(* as $args) as $call' \
  --limit 20 --detail summary --json

reify search --program demo-ssa \
  --query 'helper(* as $args) as $call' \
  --limit 50 --save /tmp/matches.json
```

- `--path` 与 `--program` 二选一；都给则 `usage_error`。
- `--query` 与 `--rule-file` 二选一；query 上限 64 KiB。
- `--unit` 是后置过滤，不改变查询范围；结果只保留 `unit_id` 匹配项。
- `--language` 默认 `auto`；native 由 lift 推断，Java 由 class 推断。
- `--save` 保存完整结果；stdout 按 `--detail` 裁剪。
- `--evidence-dir` 把结果写成 evidence。

### 7.4 MCP

```json
{
  "name": "reify_search",
  "arguments": {
    "path": "/samples/libsample.so",
    "query": "memcpy(* as $args) as $call",
    "limit": 20,
    "detail": "summary",
    "timeout_seconds": 600
  }
}
```

或：

```json
{"name":"reify_search","arguments":{"program_id":"prog:demo-ssa","query":"helper(* as $args) as $call"}}
```

返回：

```json
{
  "ok": true,
  "command": "search",
  "target_id": "tgt:sha256:...",
  "query": {"text": "memcpy(* as $args) as $call", "program_id": "prog:..."},
  "matches": [
    {
      "match_id": "match:<uuid>:$call",
      "unit_id": "unit:fn:0x401000:main",
      "variable": "$call",
      "value_id": 42,
      "opcode": "Call",
      "code": "memcpy(dst, src, n)",
      "range": {"kind": "address", "start": 4198432, "end": 4198440},
      "callee": {"unit_id": "unit:sym:memcpy@libc.so.6", "name": "memcpy"},
      "arguments": [{"index": 0, "code": "dst"}, {"index": 1, "code": "src"}],
      "evidence_id": "ev:sha256:..."
    }
  ],
  "page": {"offset": 0, "limit": 20, "returned": 1, "total": 1, "next_offset": null, "has_more": false},
  "coverage": "complete",
  "evidence_id": "ev:sha256:...",
  "diagnostics": []
}
```

### 7.5 与证据链

- 每次 `search` 生成一个 evidence；每个 match 有 `match_id` 和 `evidence_id`。
- `parent_evidence_id` 指向 `program`/`lift` evidence；`supersedes` 指向旧查询。
- 复核时至少要有：
  - 一条 static match evidence；
  - 一条独立证据（不同 query、不同 unit、Java + native、或动态观察）。
- `validated` 不能只靠一条 SyntaxFlow 命中；单条只能 `candidate`。
- `coverage=partial/unknown` 时，报告必须写“未覆盖分支”。

### 7.6 原生与 Java 的差异

| 步骤 | Native | Java |
| --- | --- | --- |
| 代码来源 | `reify.Lift` → SSA | `java2ssa`（class/jar/source）→ SSA；`javajive` 仍负责类列表/源码 |
| 查询 | 同一 SyntaxFlow | 同一 SyntaxFlow |
| 位置 | virtual address | source file/line |
| 当前状态 | 上游 `audit` 已可用，reify 未接 | 需 `java2ssa` 适配；未编入时返回 `capability_missing` |
| 证据 | 命令 + SSA program + range | 命令 + source + range |

Java search 的边界：

- 不在 reify 里实现 Java 解析/反编译；`java2ssa` 是 yaklang 的后端能力。
- 如果当前构建未包含 Java SSA，`reify search app.jar` 必须返回
  `capability_missing`，并给 `details.required_backend="yaklang.java2ssa"`。
- 正常路径：`java2ssa` 直接消费 class/jar/源码目录，不要求先写出临时 `.java`；
  `javajive` 的 `ParseClass`/`Decompile` 只服务 `index/show/lift(source)`。
- 不允许用正则/字符串搜索冒充 SyntaxFlow。

### 7.7 限制与安全

- query ≤ 64 KiB；timeout 默认 10 min；max matches 1000；inline ≤ 1 MiB。
- 查询在 SyntaxFlow VM 内运行；不提供文件/网络/进程操作。
- 如果上游 VM 允许危险 builtin，reify 必须 allowlist/拒绝，并在 `capabilities` 标注。
- 查询编译错误返回 `query_error` + `diagnostics`；不返回空 matches 冒充成功。
- 大程序先 `program save`，再 `search --program`，避免每次重 lift。
- `--deterministic` 只清 timing；match 顺序由 value ID/range 排序，保证可复现。

## 8. Skill 边界

### 8.1 结论

- **目标 120–160 行，硬上限 160 行；单个 `skills/reify/SKILL.md`。**
- 只写“何时用、怎么选 MCP 工具、证据纪律、何时停”。
- 不写工具 schema、CLI flag 全表、反编译原理、后端实现细节、格式支持大全。
- 不建 `references/`；MCP `tools/list` 和 `docs/AI-RE-DESIGN.md` 是事实源。
  若未来必须加，最多 2 个文件、总计 ≤ 240 行。

### 8.2 目录

```text
skills/reify/
└── SKILL.md          # 120–160 行
```

不建议：

```text
skills/reify/
├── SKILL.md          # 已经 300+ 行
├── cli.md
├── mcp.md
├── formats.md
├── backends.md
└── examples/...
```

### 8.3 行数预算

| 段 | 行数 |
| --- | --- |
| frontmatter / 触发 | 15 |
| 何时用 / 不用 | 10 |
| 工具选择表（6–8 行） | 20 |
| 五步工作流 | 45 |
| 证据与复核规则 | 20 |
| 停止/降级条件 | 15 |
| 输出模板 | 15 |
| 反模式 | 10 |
| 链接 | 5 |
| **合计** | **155** |

### 8.4 必须写 / 禁止写

**必须写**

- `detect` 先行；`index` 选 unit；`show/lift/search` 单步；`evidence` 落盘。
- `unit_id` / `evidence_id` 的用法。
- `summary` 默认；超限用 `page`/`--save`，不静默截断。
- `validated` 需要独立证据；`unknown` 不是 `absent`。
- 停止条件：成功、两次失败、缺引擎、超时。
- 输出：claim → evidence IDs → confidence → unknown。

**禁止写**

- 完整 MCP inputSchema/outputSchema。
- 所有 CLI flag 和退出码表（链接 docs）。
- “先 `structs` 全程序”的默认建议。
- 反编译/结构恢复算法解释。
- 222 工具式目录、1,272 skill 式知识库。
- 没有证据的“已验证”。
- 任何 secret、token、私有路径模板。

### 8.5 路由表（skill 内）

| 输入/问题 | 首选 |
| --- | --- |
| 未知文件 | `reify_detect` |
| native，找函数 | `reify_index(kind=function)` → `reify_show` |
| native，看代码 | `reify_lift(unit, mode=ssair)` |
| native，找调用 | `reify_search(query=...)` |
| jar/class，列类 | `reify_index(kind=class)` |
| jar/class，看源码 | `reify_lift(unit, mode=source)` |
| 需要复用 SSA | `reify_program(save)` → `reify_search(program_id)` |
| 需要证据包 | `reify_evidence(put/get/export)` |

### 8.6 输出模板（skill 内）

```text
STATUS: DONE | CONTINUE | EXHAUSTED
TARGET: <target_id>
CLAIMS:
- <claim> [validated|candidate|unknown] evidence=<ids>
UNKNOWNS:
- <what was not observed / covered>
NEXT:
- <one action> or none
```

## 9. 品牌与 README

### 9.1 Logo 方案

**概念**：`R` = reify 的首字母；竖线是二进制，右上角的青色点是“证据节点”；
整体是“把不可见的结构折射成可读形状”。

- 图形：64×64 圆角方底，白色 R 单线，右上角青色节点；无渐变。
- 字标：`reify` 小写，Space Grotesk SemiBold；命令用 IBM Plex Mono。
- 色板：Ink `#0B1220`、Paper `#F8FAFC`、Signal `#22D3EE`、
  Evidence `#F59E0B`、Muted `#64748B`。
- 变体：深底、浅底、单色；16px favicon 只保留 R + 点；不在 mark 内放文字。
- 用法：mark 与 wordmark 间距 ≥ 0.5×mark 宽；不在 mark 上叠加复杂背景。

```svg
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64" role="img" aria-label="reify">
  <rect width="64" height="64" rx="14" fill="#0B1220"/>
  <path d="M18 48V16h11a8 8 0 0 1 0 16H18m11 0 14 16"
        fill="none" stroke="#F8FAFC" stroke-width="6"
        stroke-linecap="square" stroke-linejoin="miter"/>
  <circle cx="47" cy="17" r="4" fill="#22D3EE"/>
</svg>
```

交付时把 wordmark 转曲；README 用 `<img src="assets/logo.svg" width="88" alt="reify">`，
不要用 emoji 代替 logo。

### 9.2 README 结构（EN / ZH 镜像）

目标 200–240 行；当前 294/274，需要压缩。

| 段 | 内容 | 行数 |
| --- | --- | --- |
| Hero | logo、标题、tagline、4 个 badge | 15 |
| Install | 3 行下载/解压/运行；`go install` 状态 | 15 |
| What it is / isn't | 入口层、后端归属、无解析器 | 25 |
| Quick start | detect → index → show → lift → search | 30 |
| Unified model | Target/Unit/Evidence 表 | 20 |
| CLI | canonical 8 + compat 3，短表 | 25 |
| MCP | 8 canonical + 3 compat，短表 | 20 |
| SyntaxFlow | 一条 query + 返回字段 | 20 |
| Evidence | 5 步 + `.reify/` 结构 | 15 |
| Skill | 链接 + 140 行说明 | 8 |
| Support | 链接 SUPPORT，不复制矩阵 | 10 |
| Data | ssa.to + `data/index.json` | 10 |
| Build/release | 一行基线 + 链接 | 10 |
| Related / License | ssa.to、yaklang、javajive | 8 |

Badges：release、Go、MCP、license；不要放未经验证的 build badge。

### 9.3 文案要点

- 标题：`reify`；副标题：`Evidence-first reverse engineering for AI agents.`
- 中文：`为 AI agent 而生的证据优先逆向入口。`
- 第一句必须说“入口层，不实现解析/恢复/反编译”。
- 不写“支持一切格式”；写“已验证 / 部分 / 未验证”，链接 SUPPORT。
- 不在 README 放完整 MCP schema；链接 `docs/ARCHITECTURE.md` / `docs/AI-RE-DESIGN.md`。

## 10. 迁移到 `yaklang/reify`

### 10.1 目标状态

| 项 | 目标 |
| --- | --- |
| 仓库 | `github.com/yaklang/reify` |
| module | `github.com/yaklang/reify` |
| release | `https://github.com/yaklang/reify/releases` |
| install | `https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.sh` |
| MCP name | `reify`（不变） |
| 版本 | 设计冻结后 `v0.2.0`；稳定后 `v1.0.0` |
| schema | `schema_version=1`，additive；破坏才升 2 |

### 10.2 步骤

1. **创建组织仓库**（已完成）：`yaklang/reify`，public，默认分支 `main`；
   已设置描述、主页、topics。
2. **改 module/imports/ldflags**：已从 `github.com/wlingze/reify` 改为
   `github.com/yaklang/reify`；`release.yml` 的 `-X` 路径同步。
3. **解决后端依赖**（阻塞项）：
   当前 `go.mod` 有绝对路径 `replace`，`go install` 和 GitHub 托管构建不可用。
   可选：
   - **A（推荐）** yaklang 发布含 `common/yak/reify` 与 `core/structrecover` 的 tag；
     reify 用正常 require，无本地 replace。
   - **B** CI checkout yaklang 固定 commit，构建前 `go mod edit -replace`；
     产物可用，但 `go install` 仍不可用，README 必须写明。
   - **C** 临时 fork 并 tag；维护成本高，只在 A 短期不可行时用。
4. **CI**：新增 `ci.yml`（Linux amd64、`go test ./...`、JSON 校验、MCP smoke）；
   `release.yml` 保留矩阵；增加 `sha256sums.txt`、SBOM、provenance（可选）。
5. **更新文档/链接**：README、install.sh、RELEASE、DISTRIBUTION；旧
   `wlingze` 路径只保留在历史验证记录中。
6. **版本**：`v0.2.0`（新增 index/show/search/evidence/program，schema additive）；
   `v1.0.0` 放在 search/evidence 稳定、兼容别名至少一个 minor 后。
7. **验证**：本地构建矩阵、`install.sh` 从 fake release/真实 release 安装、
   `reify --version`、MCP `tools/list`、`reify search` 端到端。
8. **创建 remote + push**（已完成）：`origin` 指向 `github.com:yaklang/reify.git`；
   `main` 已推送。未打 tag、未创建 release。

### 10.2.1 当前准备状态

| 项 | 状态 |
| --- | --- |
| module 改为 `github.com/yaklang/reify` | 已完成，测试通过 |
| README 中英双份、logo、契约示例 | 已完成 |
| `.github/workflows/ci.yml` | 草稿已完成；需要 `YAKLANG_REF`/`JAVAJIVE_REF` |
| `.github/workflows/release.yml` | 草稿已完成；draft release + 校验和 |
| 后端可拉取 tag | 未开始（阻塞 `go install`） |
| 创建远端 | 已完成；public，`main` 已推送 |
| tag / release | 未开始；按用户要求暂不打 tag |

### 10.3 发布物

- `reify-{linux,darwin,windows}-{amd64,arm64}.tar.gz|zip`
- `sha256sums.txt`
- `docs/RELEASE_NOTES_TEMPLATE.md`
- 可选：`reify.sbom.spdx.json`、provenance attestation
- 版本/commit/build_time 通过 ldflags 注入；`--version --json` 可读。

### 10.4 风险

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| yaklang 无 tag / 本地 replace | 不能公开 `go install`/CI | 先解决 A；否则明确 B |
| cgo/PCRE2 | 交叉编译与“单文件”承诺 | native runner + 静态 Linux；文档写边界 |
| 40–43 MB 体积 | 下载/冷启动 | `-trimpath -s -w`；不引新依赖 |
| 后端 pin 不可 fetch | CI test 跳过 / release preflight 失败 | 先发布 yaklang tag 或设置可 fetch 的 ref |
| 远端已建但 tag 未打 | 无 release 资产 | 等用户确认后再打 tag |
| schema 变更 | ssa.to 消费端 | additive；只加 optional；v2 才破坏 |
| 品牌/README 中英漂移 | 维护成本 | 同一结构、同一数字、同一链接 |

## 11. 实施切片（设计冻结后）

| 切片 | 内容 | 验收 |
| --- | --- | --- |
| S0 | 本设计 + 字段/错误码评审 | 用户确认 3 个决策 |
| S1 | schema additive + `capabilities/detect/index/show` | 同一 jar/ELF 都能列 unit；旧命令不回归 |
| S2 | `lift --unit` + `search/program/evidence` | native 搜索可用；Java 要么可用，要么 `capability_missing` |
| S3 | skill 140 行 + README/logo + 迁移 | skill 行数、链接、安装验证 |
| S4 | `yaklang/reify` 发布 | 依赖方案落地、CI、checksum、install |

不做：PDB、xref 实现、diff、Java 反编译质量、结构恢复算法、独立网页。

## 12. 需要用户拍板的 3 个点

1. **后端依赖/公开发布路径**
   - A：推动 yaklang 出 tag（推荐；`go install` 可用）。
   - B：CI checkout + 本地 replace（可发布产物，但 `go install` 不可用）。
   - C：临时 fork/tag（快，但维护成本）。
   这决定 `yaklang/reify` 能否真正“下载即用”。

2. **统一命令面**
   - 采用 `index/show/search/evidence/program` canonical，保留 `structs/java/disasm` 兼容；
   - 还是只在现有 5 命令上加 `search`。
   推荐前者；它决定 v0.2 的 API 和 skill 的写法。

3. **证据持久化**
   - 文件型 `.reify/` evidence + `manifest.json`（推荐；可复核、可给 ssa.to）；
   - 还是只返回 JSON、由调用方自己保存。
   这决定 skill 是否能跨轮次恢复，以及 MCP 是否需要 `reify_evidence`。

默认假设（如无异议）：`github.com/yaklang/reify`、`v0.2.0`、schema 1 additive、
不建独立网页；远端已建，未打 tag。

## 13. 参考仓库

浅克隆，2026-12-08；只读，未修改。

| 项目 | commit | License | 关键文件 |
| --- | --- | --- | --- |
| [morluto/rea](https://github.com/morluto/rea) | `1b3b370` | MIT | `docs/reference/mcp-contracts.md`、`docs/getting-started/cli.md`、`AGENTS.md` |
| [smartworldarafath/REA_Skill](https://github.com/smartworldarafath/REA_Skill) | `ea0d745` | MIT | `AGENTS.md`、`skills/*/SKILL.md` |
| [zhaoxuya520/reverse-skill](https://github.com/zhaoxuya520/reverse-skill) | `b972ad0` | MIT | `skills/routing.md`、`skills/ops/evidence-finding-path.md` |
| [SimoneAvogadro/android-reverse-engineering-skill](https://github.com/SimoneAvogadro/android-reverse-engineering-skill) | `0c7cf89` | Apache-2.0 | `plugins/.../SKILL.md` |
| [Jakeschincariol/replica-skill](https://github.com/Jakeschincariol/replica-skill) | `77c9436` | MIT | `replica-recon/SKILL.md`、`replica-test/SKILL.md` |
| [aicodeking/leanrea](https://github.com/aicodeking/leanrea) | `09ba4aa` | MIT | `leanrea/SKILL.md` |
| [ljagiello/ctf-skills](https://github.com/ljagiello/ctf-skills) | `dc851bc` | MIT | `ctf-reverse/SKILL.md` |
| [P4nda0s/reverse-skills](https://github.com/P4nda0s/reverse-skills) | `a2baa31` | 无 LICENSE | `skills/rev-symbol/SKILL.md`、`rev-struct` |
| [WhiteNightShadow/hello_js_reverse_skill](https://github.com/WhiteNightShadow/hello_js_reverse_skill) | `0af22df` | Apache-2.0 | `SKILL.md`、`references/browser-evidence-contract.md` |
| [LING71671/open-reverselab](https://github.com/LING71671/open-reverselab) | `48fde37` | Apache-2.0 | `AI-USAGE.md`、`docs/capability-matrix.md`、`templates/cases/ai_manifest.schema-note.md` |
| [Fausto-404/js-reverse-automation--skill](https://github.com/Fausto-404/js-reverse-automation--skill) | `d8969b1` | Apache-2.0 | `js-reverse-automation/SKILL.md`、`references/output-contract.md` |

本仓库后端：

- yaklang `common/yak/reify`：worktree `feature-reify-struct-recover`，HEAD `7badc08ccf`。
  `common/yak/reify/cmd/reify/cli.go`、`docs/ssa.md`、`test/save_audit_test.go`。
- javajive：`8bb00142`，`ParseClass`/`Decompile`。

## 14. 研究限制

- 浅克隆默认分支；未逐个运行所有工具，只阅读设计与契约。
- 工具数量/文件数是当前 checkout 的静态计数，不是性能基准。
- 未验证 REA/Open-ReverseLab 在本机可运行；本设计只借结构，不依赖它们。
- 参考仓库的许可证不同；`reverse-skills` 无 LICENSE，只能借概念，不复制代码。
