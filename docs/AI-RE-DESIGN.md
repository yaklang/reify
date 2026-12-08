# AI 原生逆向设计（reify）

> 状态：设计稿，未实现。基线 `3139006`（2026-12-08）。
> 范围：入口层、统一契约、数据与分发；不实现解析、结构恢复、反编译。
> 参考：`/mnt/work/refs/` 的 11 个只读仓库，commit 见第 12 节。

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

## 1. 现状盘点

### 1.1 已确认的事实

| 项 | 现状 | 证据 |
| --- | --- | --- |
| 仓库 | `/home/wlz/Developer/work/reify`，分支 `master`，无 remote | `git remote -v` 为空 |
| 目标仓库 | `yaklang/reify` 当前 404（未创建/未公开）；`wlingze/reify` 也 404 | `curl -I` 2026-12-08 |
| HEAD | `3139006`，工作区干净 | `git log` / `git status` |
| module | `github.com/wlingze/reify` | `go.mod` |
| 发布地址 | `wlingze/reify` | README、install.sh、release.yml |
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
| 分发 | wlingze 地址；本地 replace | 不能 `go install`；不能 GitHub 托管发布 | 迁移步骤 + 依赖决策 |
| 已知缺口 | 无 PDB/xref/diff；大二进制 timeout | 不能假装支持 | 在 capabilities/结果中显式列出 |

### 1.3 关键约束

- 后端能力仍在 `yaklang/yaklang` 与 `yaklang/javajive`；reify 只调用公开 API。
- 不改 yaklang 主仓；不复制 `structrecover`/SSA/反编译实现。
- 数据字段是 ssa.to 的输入契约；只做 additive 变更，不重命名已有字段。
- 本轮只写设计；不创建远端、不 push、不实现新命令。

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
- 目标 > 512 MiB 时当前不保证 sha256；证据模式必须要求 hash（见 5.6）。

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

## 4. 统一工具面

### 4.1 Canonical 与兼容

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
| `reify mcp` | — | stdio server |
| `reify version` | — | 版本 |

**兼容（保留，不删除）**

| CLI | MCP | 映射 |
| --- | --- | --- |
| `reify structs` | `reify_structs` | `show --kind struct` 的全量版 |
| `reify java` | `reify_java` | `index --kind class` + `lift --mode source` |
| `reify disasm` | `reify_disasm` | `lift --mode asm` |

命名理由：

- `search` 比 `audit` 更直接；CLI 同时接受 `audit` 作为别名，兼容上游。
- `show` 避免 `inspect` 与 `detect` 混淆。
- `program` 明确是 SSA 生命周期，不把“保存”藏进 `search` 的副作用。

### 4.2 CLI 清单

| 命令 | 状态 | 输入 | 输出 | 默认/上限 |
| --- | --- | --- | --- | --- |
| `capabilities` | 新增 | 无 | backends/formats/languages/limits | 无 |
| `detect` | 扩展 | path | target/capabilities/stats | 60 s；summary |
| `index` | 新增 | path, kind, name, address, string, offset, limit | units/page/coverage | 2 min；50/500 |
| `show` | 新增 | path, unit, include | unit/xrefs/layout/evidence | 5 min；单 unit |
| `lift` | 扩展 | path, unit, mode, address/size | text/IR + evidence | 10 min；1 MiB inline |
| `search` | 新增 | path/program, query/rule-file, unit, offset, limit | matches/page/coverage | 10 min；100/1000 |
| `evidence` | 新增 | put/get/verify/export, dir | evidence/finding/path | 文件型 |
| `program` | 新增 | save/list/status/drop, name, replace | program_id/status | 10 min |
| `structs` | 兼容 | path, min-fields, max-structs, struct, offset | structs/stack | 10 min |
| `java` | 兼容 | path, class, source, max-classes, offset | classes/source | 5 min |
| `disasm` | 兼容 | path, func/address/size | disassembly | 10 min |
| `mcp` | 保留 | stdio | JSON-RPC | — |
| `version` | 保留 | — | version/commit/build_time | — |

公共 flag：`--json`、`--detail summary|full`、`--save`、`--deterministic`、
`--timeout`、`--offset`、`--limit`、`--max-bytes`、`--evidence-dir`。

### 4.3 CLI 细节

#### `reify capabilities`

- 输入：无。
- 输出：`backends[]`（name/version/commit）、`formats[]`、`languages[]`、
  `limits`（timeouts、max page）、`missing[]`（PDB/xref/diff/Java-SSA 等）。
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
- 输出：`target_id`、`units[]`、`page{offset,limit,returned,total,next_offset,has_more}`、
  `coverage`、`diagnostics`。
- 错误：`input_not_found`、`unsupported_input`、`backend_failed`、`timeout`。
- 边界：默认 50，最多 500；`--limit 0` 表示最多 500，不表示无限；不返回代码。

#### `reify show`

- 输入：`<path>`；`--unit <unit_id>`；`--include layout,xrefs,fields,strings`；
  `--detail`；`--timeout`。
- 输出：`unit`（含 `signature/range/address/size/parent_id`）、可选 `layout`/`xrefs`、
  `evidence_ids`、`coverage`。
- 错误：`unit_not_found`、`unsupported_input`、`backend_failed`、`timeout`。
- 边界：单 unit；`xrefs.status=unavailable` 时给 `reason`，不补假边。

#### `reify lift`

- 输入：`<path>`；`--unit`（或兼容 `--func`/`--address`+`--size`）；
  `--mode asm|lowir|ssair|source|all`；`--asm-syntax intel|att`；
  `--detail`；`--save`；`--max-bytes`；`--timeout`。
- 输出：`unit_id`、`mode`、`text`/`disassembly`/`lowir`/`ssair`/`source`、
  `stats`、`evidence_id`、`page`（文本截断）。
- 错误：`unit_not_found`、`usage_error`（func/address 互斥）、`timeout`、
  `backend_failed`、`limit_exceeded`。
- 边界：一次一个 unit；默认 summary 不带文本；full 默认 1 MiB，超出写 evidence 文件。

#### `reify search`

- 输入：`<path>` 或 `--program <program_id>`；`--query` 或 `--rule-file`；
  `--unit`（后置过滤）；`--language`；`--offset`、`--limit`；
  `--detail`、`--save`、`--evidence-dir`、`--timeout`、`--deterministic`。
- 输出：`query`、`program_id`、`matches[]`、`page`、`coverage`、`evidence_id`、
  `diagnostics`。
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
- 边界：默认拒绝覆盖；数据库路径只能是用户给定或默认目录；不自动清理。

### 4.4 MCP 工具清单

| 工具 | 状态 | 最小输入 | 主要输出 | 错误 |
| --- | --- | --- | --- | --- |
| `reify_capabilities` | 新增 | `{}` | backends/formats/languages/limits/missing | `internal_error` |
| `reify_detect` | 扩展 | `path` | target/capabilities/stats | detect 错误 |
| `reify_index` | 新增 | `path` | units/page/coverage | index 错误 |
| `reify_show` | 新增 | `path, unit_id` | unit/layout/xrefs | `unit_not_found` |
| `reify_lift` | 扩展 | `path, unit_id, mode` | text/IR/evidence | lift 错误 |
| `reify_search` | 新增 | `query` + (`path` 或 `program_id`) | matches/page/coverage | `query_error` 等 |
| `reify_evidence` | 新增 | `action` | evidence/digest/verified | evidence 错误 |
| `reify_program` | 新增 | `action` | program_id/status | program 错误 |
| `reify_structs` | 兼容 | `path` | structs/stack | 现有 |
| `reify_java` | 兼容 | `path` | classes/source | 现有 |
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

- 输入：`path`、`unit_id`、`include`（`layout|xrefs|fields|strings`）、`detail`、
  `timeout_seconds`。
- 输出：`unit`、`layout?`、`xrefs?`、`evidence_ids`、`coverage`。
- 错误：`unit_not_found`、`unsupported_input`、`timeout`。
- 边界：单 unit；xref 不可用时返回 `status:"unavailable"`。

#### `reify_lift`

- 输入：`path`、`unit_id`、`mode`、`offset`、`limit`、`detail`、`save_path?`、
  `timeout_seconds`、`deterministic`。
- 输出：`unit_id`、`mode`、`text`/`ssair`/`source`、`page`、`evidence_id`。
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
- 边界：默认拒绝覆盖；不做后台清理。

### 4.5 错误码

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
| `backend_failed` | 后端失败 | 5 | 读 diagnostics |
| `internal_error` | 内部错误 | 1 | 上报 |

兼容：`class_not_found` 保留为 `unit_not_found` 的别名，旧客户端仍可匹配。

### 4.6 分页、截断、输出预算

- `page` 对象：`offset/limit/returned/total/next_offset/has_more`。
- 旧 `truncated[]` 保留；新增 `page`；不删除旧字段。
- 默认 `limit`：index 50、search 100、evidence 100；最大 500/1000。
- `limit=0` 不是无限；它等于默认上限。需要更多用 `offset` 或 `--save`。
- `summary` 目标 ≤ 32 KiB；`full` inline 目标 ≤ 1 MiB；超大结果必须 `--save`/evidence。
- 文本（lift/source）用 `--max-bytes`；超出写文件，不在 stdout 截断后假装完整。
- 所有截断都写 `page`/`truncated`/`diagnostics`；不静默。

## 5. 统一抽象

### 5.1 Target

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

### 5.2 Unit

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

### 5.3 符号、函数、交叉引用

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

### 5.4 映射矩阵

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

### 5.5 ID 规则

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
```

- 名字中的 `:`/`#`/`@` 用 percent-encode；冲突加 `#2`，不改原名。
- `unit_id` 不含时间、随机数和绝对路径；跨机器稳定。
- 旧 ID（`fn:`、`class:`、`struct:`、`stack:`）保留在 `legacy_ids`；选择器继续接受。

### 5.6 Evidence / Finding / Path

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

### 5.7 schema 兼容

- `schema_version` 保持 1；新增字段全部 optional。
- 不重命名/删除：`input/kind/format/symbols/functions/structs/stack/stats/error`。
- 新字段：`target_id/capabilities/units/unit/query/matches/evidence/page/coverage/xrefs`。
- `truncated` 仍为字符串数组；新增 `page`。两者并存。
- 只有无法兼容的破坏才升 `schema_version=2`，并提供一个版本的 dual output + 迁移说明。
- `data/index.json` 的 sample/build 字段不变；只加 optional `target_id`/`evidence_id`。

## 6. SyntaxFlow 代码搜索

### 6.1 定位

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

### 6.2 查询语法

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

### 6.3 CLI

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

### 6.4 MCP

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

### 6.5 与证据链

- 每次 `search` 生成一个 evidence；每个 match 有 `match_id` 和 `evidence_id`。
- `parent_evidence_id` 指向 `program`/`lift` evidence；`supersedes` 指向旧查询。
- 复核时至少要有：
  - 一条 static match evidence；
  - 一条独立证据（不同 query、不同 unit、Java + native、或动态观察）。
- `validated` 不能只靠一条 SyntaxFlow 命中；单条只能 `candidate`。
- `coverage=partial/unknown` 时，报告必须写“未覆盖分支”。

### 6.6 原生与 Java 的差异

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

### 6.7 限制与安全

- query ≤ 64 KiB；timeout 默认 10 min；max matches 1000；inline ≤ 1 MiB。
- 查询在 SyntaxFlow VM 内运行；不提供文件/网络/进程操作。
- 如果上游 VM 允许危险 builtin，reify 必须 allowlist/拒绝，并在 `capabilities` 标注。
- 查询编译错误返回 `query_error` + `diagnostics`；不返回空 matches 冒充成功。
- 大程序先 `program save`，再 `search --program`，避免每次重 lift。
- `--deterministic` 只清 timing；match 顺序由 value ID/range 排序，保证可复现。

## 7. Skill 边界

### 7.1 结论

- **目标 120–160 行，硬上限 160 行；单个 `skills/reify/SKILL.md`。**
- 只写“何时用、怎么选 MCP 工具、证据纪律、何时停”。
- 不写工具 schema、CLI flag 全表、反编译原理、后端实现细节、格式支持大全。
- 不建 `references/`；MCP `tools/list` 和 `docs/AI-RE-DESIGN.md` 是事实源。
  若未来必须加，最多 2 个文件、总计 ≤ 240 行。

### 7.2 目录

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

### 7.3 行数预算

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

### 7.4 必须写 / 禁止写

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

### 7.5 路由表（skill 内）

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

### 7.6 输出模板（skill 内）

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

## 8. 品牌与 README

### 8.1 Logo 方案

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

### 8.2 README 结构（EN / ZH 镜像）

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

### 8.3 文案要点

- 标题：`reify`；副标题：`Evidence-first reverse engineering for AI agents.`
- 中文：`为 AI agent 而生的证据优先逆向入口。`
- 第一句必须说“入口层，不实现解析/恢复/反编译”。
- 不写“支持一切格式”；写“已验证 / 部分 / 未验证”，链接 SUPPORT。
- 不在 README 放完整 MCP schema；链接 `docs/ARCHITECTURE.md` / `docs/AI-RE-DESIGN.md`。

## 9. 迁移到 `yaklang/reify`

### 9.1 目标状态

| 项 | 目标 |
| --- | --- |
| 仓库 | `github.com/yaklang/reify` |
| module | `github.com/yaklang/reify` |
| release | `https://github.com/yaklang/reify/releases` |
| install | `https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.sh` |
| MCP name | `reify`（不变） |
| 版本 | 设计冻结后 `v0.2.0`；稳定后 `v1.0.0` |
| schema | `schema_version=1`，additive；破坏才升 2 |

### 9.2 步骤

1. **创建组织仓库**（需要 yaklang org 权限）：`yaklang/reify`，设置描述、主页、topics、
   logo；暂不 push。
2. **改 module/imports/ldflags**：`github.com/wlingze/reify` →
   `github.com/yaklang/reify`；`release.yml` 的 `-X` 路径同步。
3. **解决后端依赖**（阻塞项）：
   当前 `go.mod` 有绝对路径 `replace`，`go install` 和 GitHub 托管构建不可用。
   可选：
   - **A（推荐）** yaklang 发布含 `common/yak/reify` 与 `core/structrecover` 的 tag；
     reify 用正常 require，无本地 replace。
   - **B** CI checkout yaklang 固定 commit，构建前 `go mod edit -replace`；
     产物可用，但 `go install` 仍不可用，README 必须写明。
   - **C** 临时 fork 并 tag；维护成本高，只在 A 短期不可行时用。
4. **CI**：新增 `test.yml`（Linux amd64、`go test ./...`、schema 校验、MCP smoke）；
   `release.yml` 保留矩阵；增加 `sha256sums.txt`、SBOM、provenance（可选）。
5. **更新文档/链接**：README、install.sh、RELEASE、DISTRIBUTION、目录中的 `wlingze`。
6. **版本**：`v0.2.0`（新增 index/show/search/evidence/program，schema additive）；
   `v1.0.0` 放在 search/evidence 稳定、兼容别名至少一个 minor 后。
7. **验证**：本地构建矩阵、`install.sh` 从 fake release/真实 release 安装、
   `reify --version`、MCP `tools/list`、`reify search` 端到端。
8. **创建 remote + push**：只在用户确认后执行；本轮不做。

### 9.3 发布物

- `reify-{linux,darwin,windows}-{amd64,arm64}.tar.gz|zip`
- `sha256sums.txt`
- `docs/RELEASE_NOTES_TEMPLATE.md`
- 可选：`reify.sbom.spdx.json`、provenance attestation
- 版本/commit/build_time 通过 ldflags 注入；`--version --json` 可读。

### 9.4 风险

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| yaklang 无 tag / 本地 replace | 不能公开 `go install`/CI | 先解决 A；否则明确 B |
| cgo/PCRE2 | 交叉编译与“单文件”承诺 | native runner + 静态 Linux；文档写边界 |
| 40–43 MB 体积 | 下载/冷启动 | `-trimpath -s -w`；不引新依赖 |
| 组织权限/remote 不存在 | 无法发布 | 等用户确认；不 push |
| schema 变更 | ssa.to 消费端 | additive；只加 optional；v2 才破坏 |
| 品牌/README 中英漂移 | 维护成本 | 同一结构、同一数字、同一链接 |

## 10. 实施切片（设计冻结后）

| 切片 | 内容 | 验收 |
| --- | --- | --- |
| S0 | 本设计 + 字段/错误码评审 | 用户确认 3 个决策 |
| S1 | schema additive + `capabilities/detect/index/show` | 同一 jar/ELF 都能列 unit；旧命令不回归 |
| S2 | `lift --unit` + `search/program/evidence` | native 搜索可用；Java 要么可用，要么 `capability_missing` |
| S3 | skill 140 行 + README/logo + 迁移 | skill 行数、链接、安装验证 |
| S4 | `yaklang/reify` 发布 | 依赖方案落地、CI、checksum、install |

不做：PDB、xref 实现、diff、Java 反编译质量、结构恢复算法、独立网页。

## 11. 需要用户拍板的 3 个点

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
不建独立网页、不 push。

## 12. 参考仓库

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

## 13. 研究限制

- 浅克隆默认分支；未逐个运行所有工具，只阅读设计与契约。
- 工具数量/文件数是当前 checkout 的静态计数，不是性能基准。
- 未验证 REA/Open-ReverseLab 在本机可运行；本设计只借结构，不依赖它们。
- 参考仓库的许可证不同；`reverse-skills` 无 LICENSE，只能借概念，不复制代码。
