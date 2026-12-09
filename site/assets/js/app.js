(() => {
  "use strict";

  const root = document.documentElement;
  const header = document.querySelector("[data-header]");
  const themeToggle = document.querySelector("[data-theme-toggle]");
  const langToggle = document.querySelector("[data-lang-toggle]");
  const navToggle = document.querySelector("[data-nav-toggle]");
  const nav = document.querySelector("#nav-links");
  const toast = document.querySelector("[data-toast]");
  const heroHint = document.querySelector("[data-hero-hint]");
  const systemDark = window.matchMedia("(prefers-color-scheme: dark)");

  let currentLang = "zh";
  let activeHeroCmd = "hero-cli";

  const copy = {
    zh: {
      title: "reify — 专为 AI Agent 设计的反编译框架",
      description: "专门为 AI Agent 设计的反编译框架。单一静态二进制，快速安装使用，原生配套 CLI、MCP 与 Skill，支持原生二进制与 Java 字节码结构化反编译。",
      "a11y.skip": "跳到正文",
      "common.copy": "复制",
      "common.copied": "已复制",
      "toast.copied": "已复制到剪贴板",
      "toast.failed": "复制失败，请手动选中复制",
      "nav.quickstart": "快速安装",
      "nav.focus": "框架重点",
      "nav.decompile": "反编译输出",
      "nav.support": "支持矩阵",
      "nav.workflow": "使用方法",
      "nav.cta": "安装 CLI / MCP",
      "hero.status": "单一静态二进制 · 快速安装 · 配套 CLI / MCP / Skill",
      "hero.title": "AI Agent 反编译框架",
      "hero.lead": "专为 AI Agent 打造。<strong>单一静态二进制</strong>，零依赖快速安装，通过 <strong>CLI / MCP / Skill</strong> 输出原生与 Java 的稳定 JSON。",
      "hero.hint.cli": "发布版一键安装 · 下方提供源码直编",
      "hero.hint.mcp": "通用 add-mcp · 自动写入 Claude Code / Cursor / Codex",
      "hero.hint.skill": "npx skills 只装指令 · 先安装 reify 二进制",
      "hero.cta1": "三端快速安装指南",
      "hero.cta2": "查看真实反编译输出",
      "stage.targets": "实测样本",
      "stage.schema": "信封协议",
      "stage.entries": "配套入口",
      "stage.footerRight": "CLI 与 MCP 共享同一 JSON 契约",
      "fact.l1": "部署形态",
      "fact.v1": "单一静态二进制 · 零外部依赖",
      "fact.l2": "原生反编译",
      "fact.v2": "ASM → LowIR → SSAIR → 伪 C",
      "fact.l3": "Java 反编译",
      "fact.v3": "纯 Go 引擎 · 1,606 类 38 ms",
      "fact.l4": "Agent 接入",
      "fact.v4": "CLI · 5 个 MCP 工具 · Skill",
      "qs.title": "快速安装与接入：CLI · MCP · Skill",
      "qs.sub": "单一二进制即可运行，不依赖 JDK 或外部反汇编工具。复制命令即可接入终端与任意 AI Agent。",
      "qs.badge.cli": "单一二进制",
      "qs.badge.mcp": "通用一键接入",
      "qs.badge.skill": "npx skills 通用",
      "qs.card.cli": "单个约 41 MiB 静态二进制，脚本一键安装或 5 秒热编译，直接输出结构化 JSON。",
      "qs.card.mcp": "通过 npx add-mcp 自动写入 Claude Code / Cursor / Codex 配置，内置 stdio JSON-RPC 与 summary 预算保护。",
      "qs.card.skill": "npx skills add 只安装技能；reify 二进制单独安装，preflight 会检查 PATH。",
      "qs.tab.cli": "1. CLI 安装与首跑",
      "qs.tab.mcp": "2. MCP 快速接入",
      "qs.tab.skill": "3. Agent Skill 安装",
      "qs.cli.releaseTitle": "发布版一键安装（自动校验 sha256）",
      "qs.cli.releaseNote": "自动识别 linux/darwin 与 amd64/arm64，并对照 sha256sums.txt 校验归档完整性。",
      "qs.cli.sourceTitle": "源码即刻构建与首跑验证",
      "qs.cli.sourceNote": "源码构建需 Go 1.25+、cgo 与 PCRE2；热构建约 5.2 秒。后端打 tag 后将支持 go install。",
      "qs.mcp.configTitle": "标准 mcpServers JSON（手动配置通用格式）",
      "qs.mcp.configNote": "源码构建请把 command 写为二进制绝对路径。stdout 仅输出纯净 JSON-RPC，默认 detail=summary。",
      "qs.mcp.cliTitle": "通用一行接入（自动识别多客户端）",
      "qs.mcp.cliNote": "add-mcp 会自动适配各客户端的 JSON / TOML / YAML 配置格式；也可用 -a cursor 指定单一客户端。",
      "qs.skill.installTitle": "两步安装：reify 二进制 + npx skill",
      "qs.skill.installNote": "npx skills 只复制 skills/reify/SKILL.md（160 行单文件），不会安装 reify 二进制；先按 CLI 面板安装，或在首个 release 前从源码构建。",
      "qs.skill.r0t": "先检查 reify 在 PATH",
      "qs.skill.r0b": "缺失时停止，不自动下载二进制；先安装 release 或本地构建。",
      "qs.skill.rulesTitle": "Skill 内置的 Agent 执行纪律",
      "qs.skill.r1t": "优先路由 MCP，其次 CLI --json",
      "qs.skill.r1b": "替代零散的 objdump / readelf / javap，保证每次调用都返回稳定 schema。",
      "qs.skill.r2t": "先 detect，再按单函数 / 单类提取",
      "qs.skill.r2b": "禁止直接对未知大文件执行全程序 structs 或全量 lift。",
      "qs.skill.r3t": "按 ok / error.code / truncated[] 严格分支",
      "qs.skill.r3b": "不把截断当“为空”，不编造未支持格式，大报告用 --save 落盘。",
      "focus.title": "框架重点与架构边界",
      "focus.sub": "复用 yaklang/reify 与 javajive 后端引擎，不重复造轮子；专注做好有界单步输出、稳定 ID 与 AI 协议层。",
      "arch.callerLabel": "01 · 调用方（用户与 AI Agent）",
      "arch.callerTag": "统一入口",
      "arch.callerDesc": "终端脚本与 Claude Code / Cursor / Codex 发起单步查询，直接消费结构化 JSON。",
      "arch.edge1": "调用 / JSON",
      "arch.edge2": "按格式调度",
      "arch.edge3": "解析与提升",
      "arch.enLabel": "02 · reify 框架层（本仓库核心）",
      "arch.enCore": "编排 · 限额 · Schema v1",
      "arch.enTag": "核心重点",
      "arch.enDesc": "统一魔数识别与后端分派，控制超时与 Token 预算，输出稳定 ID 与确定性 JSON 信封。",
      "arch.p1": "魔数路由",
      "arch.p2": "summary / --save",
      "arch.p3": "稳定 ID",
      "arch.p4": "退出码 0–6",
      "arch.beLabel": "03 · 反编译后端（直接复用）",
      "arch.beNative": "加载 · 符号 · 反汇编 · LowIR · SSA · 结构体恢复 · 伪 C",
      "arch.beJava": "纯 Go .class 解析 · 类枚举 · 单类源码反编译",
      "arch.inLabel": "04 · 目标二进制与字节码",
      "arch.inNative": "原生二进制",
      "arch.inJava": "Java 字节码",
      "focus.p1.k": "预算可控",
      "focus.p1.title": "有界单步，保护上下文",
      "focus.p1.body": "默认 detail=summary 裁剪大数组，配合 --max-* / --offset 分页与 --save 落盘，避免一次性输出撑爆 Agent 上下文。",
      "focus.p2.k": "协议统一",
      "focus.p2.title": "统一 JSON 与稳定 ID",
      "focus.p2.body": "CLI 与 MCP 返回同一份 schema_version=1 结构，符号、函数、结构体、栈变量与类均带稳定前缀 ID（sym:/fn:/struct:/class:）。",
      "focus.p3.k": "可复现性",
      "focus.p3.title": "确定性与明确错误码",
      "focus.p3.body": "--deterministic 清空耗时字段便于逐字节比对；错误统一返回 error.code、diagnostics[] 与 0–6 退出码，从不静默失败。",
      "focus.p4.k": "正交设计",
      "focus.p4.title": "极简工具面，拒绝膨胀",
      "focus.p4.body": "CLI 与 MCP 共用 internal/service 调用后端，无需重型 GUI 桥接，保持最小且正交的工具集合供模型精准调用。",
      "dec.title": "反编译水平与真实输出",
      "dec.sub": "直接展示 ./bin/reify 在 /bin/ls、tiny.c 与 jd-gui.jar 上的真实输出，同步标注实测耗时与已知限制。",
      "wb.asm.title": "原生反汇编（disasm / lift --mode asm）",
      "wb.asm.desc": "按函数名或地址区间精确解码机器指令与字节，内置 13 种 CPU 解码器。",
      "wb.lowir.title": "LowIR 显式语义提升（10 个优化 Pass）",
      "wb.lowir.desc": "显式建模 ABI 寄存器、帧指针、标志位与栈金丝雀（fs:0x28），经 remove-canary、fold-constants、remove-stackframe 等 10 个 Pass 净化。",
      "wb.ssair.title": "SSAIR 静态单赋值 IR（MCP 默认模式）",
      "wb.ssair.desc": "将栈操作与条件标志消除为显式类型 SSA 值与控制流图，是结构体恢复与 SyntaxFlow 检索的统一基座。",
      "wb.source.title": "伪 C 还原（SSA → Source，7 个 Pass）",
      "wb.source.desc": "经 infer-types、refine-return-types 等 7 个 Pass 生成类 C 代码。剥离符号时保留帧偏移与转型；带类型信息时可还原完整结构体声明。",
      "wb.structs.title": "跨函数结构体与栈布局恢复（实测 /bin/ls）",
      "wb.structs.desc": "从 100,392 条 LowIR 指令中恢复 27 个结构体、337 个栈变量与 340 个函数，识别嵌套 struct stat、指针深度、数组步长与置信度。",
      "wb.java.title": "Java 字节码解析与单类反编译（javajive）",
      "wb.java.desc": "纯 Go 实现，零 JDK 依赖。分页枚举 .class/.jar/.war/.zip，保留泛型与方法签名，单类反编译 5–120 ms。",
      "bench.b1k": "快速画像 (detect)",
      "bench.b1d": "/bin/ls (100 ms / 247 符号)、protoc 9.2 MiB (118 ms / 22,665 符号)、libjvm.so 26 MiB (761 ms / 67,667 符号)。",
      "bench.b2k": "单函数反编译 (lift)",
      "bench.b2d": "按单函数提取 asm、lowir、ssair 或 pseudo-C，无需整包反编译，适合 Agent 快速迭代。",
      "bench.b3k": "Java 反编译 (java)",
      "bench.b3d": "jd-gui.jar 1,606 类热枚举 38 ms、单类源码 5–120 ms；tools.jar 4,710 类枚举 213 ms，零 JDK。",
      "bench.b4k": "性能边界 (structs 与缺口)",
      "bench.b4v": "全程序恢复耗时",
      "bench.b4d": "/bin/ls 全程序 structs 约 5 分钟；5 MiB git 与 9.2 MiB protoc 触发超时。暂不支持 APK/DEX、CIL、PDB、xref。",
      "sup.title": "平台、架构与格式支持矩阵",
      "sup.sub": "深绿表示已完成端到端验证，浅绿表示 yaklang / javajive 后端已支持（持续补充更多实测样本），红灰表示当前不支持。",
      "sup.tab.env": "构建产物 · 架构 · 格式",
      "sup.tab.lang": "语言反编译深度",
      "sup.tab.cmd": "CLI & MCP 命令契约",
      "legend.verified": "支持且已实测验证",
      "legend.supported": "后端支持，持续补充验证",
      "legend.unsupported": "暂无后端实现",
      "sup.host.title": "宿主构建产物",
      "sup.host.note": "linux/amd64 已完成静态构建（41.1 MiB）与端到端实跑；linux/arm64 与 windows/amd64 静态交叉编译已验证；macOS 与 windows/arm64 由 CI 矩阵支持，持续补齐实机验证。",
      "sup.arch.title": "目标架构（yaklang + JVM）",
      "sup.arch.note": "yaklang 后端完整支持 13 种原生 CPU 架构与 JVM 字节码；当前 amd64 与 JVM 已端到端验证，其余架构正持续补充真实样本验证。",
      "sup.fmt.title": "文件容器格式",
      "sup.fmt.note": "ELF32、PE、Mach-O、COFF、ar 在 yaklang 均已有 loader 与上游单测支持；APK/DEX 与 CIL/PDB 确实暂无后端，调用会显式返回 unsupported_input。",
      "st.verified": "已验证",
      "st.supported": "支持",
      "st.unsupported": "不支持",
      "st.contract": "v0.2 契约",
      "lang.th1": "语言",
      "lang.th2": "状态",
      "lang.th3": "支持范围与验证情况",
      "lang.th4": "已知边界",
      "lang.c.ok": "/bin/ls 与 tiny.c 跑通 detect、lift（asm/lowir/ssair/source）与 structs（27 结构、340 函数）。",
      "lang.c.lim": "无调试符号时字段按 field_<offset> 命名；5 MiB 以上全程序 structs 易超时。",
      "lang.java.ok": "jd-gui-1.6.6.jar（1,606 类）与 tools.jar（4,710 类）枚举 + 单类源码反编译实测通过。",
      "lang.java.lim": "依赖 javajive 还原质量；重度混淆或极高版本字节码可能退化。",
      "lang.gorust.ok": "yaklang 上游支持 Go pclntab/泛型与 Rust demangle/lift；入口层已验证 Go detect（16,197 函数，60 ms）。",
      "lang.gorust.lim": "大样本端到端结构恢复仍在持续补充验证。",
      "lang.cpp.ok": "yaklang 具备 C++ 恢复单测；入口层已验证 9.2 MiB protoc detect（22,665 符号）。",
      "lang.cpp.lim": "暂不做 Itanium demangle、vtable/RTTI 或异常表语义；大文件 structs 易超时。",
      "lang.jvm.ok": "编译产物为 JVM .class 字节码，可由 javajive 直接解析与反编译。",
      "lang.jvm.lim": "Kotlin 协程/元数据与 Scala trait 还原为 Java 形态。",
      "lang.no.ok": "后端无对应语言前端或 CIL 读取器。",
      "lang.no.lim": "显式返回 unsupported_input，不伪造结果。",
      "cmd.th1": "CLI 命令",
      "cmd.th2": "MCP 工具",
      "cmd.th3": "用途",
      "cmd.th4": "状态",
      "cmd.detect": "识别格式、架构、语言、符号与函数总量（零代码提升，毫秒级）。",
      "cmd.lift": "按单函数或地址范围提升至 asm / lowir / ssair / source / all。",
      "cmd.disasm": "快速输出反汇编文本（lift --mode asm 快捷方式）。",
      "cmd.structs": "基于 SSA 内存事实恢复原生结构体与栈布局，返回字段偏移与置信度。",
      "cmd.java": "分页枚举 .class/.jar/.war 类与方法，或反编译指定单类源码。",
      "cmd.mcp": "启动标准 stdio JSON-RPC MCP 服务或输出版本信息。",
      "cmd.v02": "v0.2 冻结契约：统一 unit 索引、SyntaxFlow SSA 代码检索、证据链与异步任务句柄。",
      "wf.title": "标准使用方法",
      "wf.sub": "先 detect 画像，再按单函数或单类精准反编译，大报告落盘，避免一次性撑爆上下文。",
      "wf.s1.t": "先 detect 快速画像",
      "wf.s1.d": "获取 kind、format、arch、language、符号与函数总量，不触发重型代码提升。",
      "wf.s2.t": "按单函数或单类反编译",
      "wf.s2.d": "原生目标传 --func 或 --address/--size；Java 先列类再传 --class 与 --source 提取单类源码。",
      "wf.s3.t": "大报告落盘，控制预算",
      "wf.s3.d": "用 --detail summary 裁剪标准输出，同时用 --save 保存完整 JSON；跑 structs 时设好 --max-structs 与 --timeout。",
      "wf.s4.t": "确定性复现 + AI 自动化",
      "wf.s4.d": "加 --deterministic 清空耗时字段用于回归比对；直接挂接 reify mcp + SKILL.md 驱动 Agent 循环取证。",
      "wf.envTitle": "MCP 调用示例（与 CLI 共用契约）",
      "wf.exitTitle": "机器可读退出码与错误码",
      "wf.e0": "成功 (ok)",
      "wf.e2": "参数错误 (usage_error)",
      "wf.e3": "路径不存在 (input_not_found)",
      "wf.e4": "格式不支持 (unsupported_input)",
      "wf.e5": "后端失败 (backend_failed)",
      "wf.e6": "执行超时 (timeout)",
      "docs.d1t": "AI 原生逆向设计",
      "docs.d1d": "v0.2 契约、懒加载、后台任务与证据图规范",
      "docs.d2t": "完整支持矩阵",
      "docs.d2d": "语言、格式、能力归属与复现命令清单",
      "docs.d3t": "实测验证记录",
      "docs.d3d": "构建耗时、/bin/ls 与大样本实测数据",
      "docs.d4t": "Agent Skill 源文件",
      "docs.d4d": "160 行即插即用路由与证据纪律定义",
      "footer.desc": "专为 AI Agent 设计的反编译框架。单一二进制，配套 CLI、MCP 与 Skill。",
      "footer.license": "MIT License · 后端引擎 yaklang reify 与 javajive 保留各自许可证。",
      "footer.c1": "导航",
      "footer.c2": "仓库文档",
      "footer.c3": "上游与生态",
      "footer.state": "schema_version 1 · single static binary",
      "code.c1": "# 首个公开 release tag 发布后即可直装到 ~/.local/bin",
      "code.c2": "# 支持环境变量定制版本与路径：",
      "code.c3": "# 立即测试原生二进制与 Java JAR",
      "code.m1": "# 通用 CLI：自动写入 Claude Code / Cursor / Codex / VS Code",
      "code.m2": "# 或使用客户端原生命令",
      "code.m3": "# 本地全链路冒烟测试（5 个工具：detect / structs / lift / java / disasm）",
      "code.s0": "# 0. 先确认 reify 在 PATH（首个 release 前从源码构建）",
      "code.s1": "# 跨 Agent 通用安装（Claude Code / Cursor / Codex / Copilot / OpenCode）",
      "code.s2": "# 全局静默安装或指定单一 Agent",
      "code.p1": "/* 1. 夹具 fixtures/tiny 还原出的 C 结构体声明 */",
      "code.p2": "/* 2. 剥离版 /bin/ls error_at_line 伪 C（3 ms） */",
      "code.st": "// 摘自 data/reports/ls-structs.json（剥离 ELF64 /bin/ls 实测结果）",
      "code.mc1": "// 1. 廉价探测（默认 summary）",
      "code.mc2": "// 2. 单函数提取 SSAIR 或伪 C",
      "code.mc3": "// 3. Java 单类反编译"
    },
    en: {
      title: "reify — A decompilation framework built for AI agents",
      description: "A decompilation framework designed for AI agents. Single static binary, fast install, native CLI, MCP server, and Agent Skill for native and Java binaries.",
      "a11y.skip": "Skip to content",
      "common.copy": "Copy",
      "common.copied": "Copied",
      "toast.copied": "Copied to clipboard",
      "toast.failed": "Copy failed — select manually",
      "nav.quickstart": "Install",
      "nav.focus": "Focus",
      "nav.decompile": "Decompiler",
      "nav.support": "Support",
      "nav.workflow": "Usage",
      "nav.cta": "Install CLI / MCP",
      "hero.status": "Single static binary · Fast install · Built-in CLI / MCP / Skill",
      "hero.title": "AI Agent Decompiler",
      "hero.lead": "Built for AI agents. <strong>One static binary</strong>, zero dependencies—output stable JSON for native &amp; Java via <strong>CLI, MCP &amp; Skill</strong>.",
      "hero.hint.cli": "One-line release install · Source build below",
      "hero.hint.mcp": "Universal add-mcp · Auto-configures Claude Code, Cursor & Codex",
      "hero.hint.skill": "npx skills installs instructions only · install reify first",
      "hero.cta1": "Quickstart for CLI, MCP & Skill",
      "hero.cta2": "Inspect real decompiler output",
      "stage.targets": "Measured samples",
      "stage.schema": "Envelope",
      "stage.entries": "Entry points",
      "stage.footerRight": "CLI and MCP share one JSON contract",
      "fact.l1": "Deployment",
      "fact.v1": "Single static binary · Zero runtime deps",
      "fact.l2": "Native decompilation",
      "fact.v2": "ASM → LowIR → SSAIR → Pseudo-C",
      "fact.l3": "Java decompilation",
      "fact.v3": "Pure Go · 1,606 classes in 38 ms",
      "fact.l4": "Agent entry",
      "fact.v4": "CLI · 5 MCP tools · Agent Skill",
      "qs.title": "Fast install and setup: CLI, MCP & Skill",
      "qs.sub": "Runs from a single binary with no JDK or external disassembler. Copy a command to connect terminals or any AI agent.",
      "qs.badge.cli": "Single binary",
      "qs.badge.mcp": "Universal add-mcp",
      "qs.badge.skill": "npx skills ready",
      "qs.card.cli": "One ~41 MiB static binary—install via one-line script or 5 s warm build, outputting clean JSON directly.",
      "qs.card.mcp": "Auto-configure Claude Code, Cursor, and Codex via npx add-mcp—built-in stdio JSON-RPC with summary budget control.",
      "qs.card.skill": "npx skills add installs the skill only. The reify binary is separate; the preflight checks PATH.",
      "qs.tab.cli": "1. CLI Install & First Run",
      "qs.tab.mcp": "2. MCP Client Setup",
      "qs.tab.skill": "3. Agent Skill Install",
      "qs.cli.releaseTitle": "One-line release installer (verifies sha256)",
      "qs.cli.releaseNote": "Auto-detects linux/darwin and amd64/arm64, verifies sha256sums.txt, and installs to ~/.local/bin.",
      "qs.cli.sourceTitle": "Build from source & verify immediately",
      "qs.cli.sourceNote": "Requires Go 1.25+, cgo, and PCRE2; warm build takes ~5.2 s. Remote go install follows backend tags.",
      "qs.mcp.configTitle": "Standard mcpServers JSON (manual setup)",
      "qs.mcp.configNote": "Use the absolute binary path if built from source. stdout carries pure JSON-RPC only, defaulting to detail=summary.",
      "qs.mcp.cliTitle": "Universal one-line install (auto-detects clients)",
      "qs.mcp.cliNote": "add-mcp writes each client's native JSON / TOML / YAML config automatically; pass -a cursor to target a single client.",
      "qs.skill.installTitle": "Two-step install: reify binary + npx skill",
      "qs.skill.installNote": "npx skills copies only skills/reify/SKILL.md (160 lines). It does not install the reify binary; use the CLI panel or build from source before the first release.",
      "qs.skill.r0t": "Check reify on PATH first",
      "qs.skill.r0b": "Stop if missing; do not download binaries. Install a release or build locally.",
      "qs.skill.rulesTitle": "Built-in agent discipline in SKILL.md",
      "qs.skill.r1t": "Route to MCP first, then CLI --json",
      "qs.skill.r1b": "Replaces ad-hoc objdump, readelf, and javap calls with one stable schema.",
      "qs.skill.r2t": "Detect first, then lift one function or class",
      "qs.skill.r2b": "Prevents blind whole-binary structs or full lift runs on large unknown targets.",
      "qs.skill.r3t": "Branch strictly on ok, error.code & truncated[]",
      "qs.skill.r3b": "Never treat truncated arrays as empty or invent unsupported formats; use --save for large output.",
      "focus.title": "Framework focus & architecture",
      "focus.sub": "Reuses yaklang/reify and javajive backends without forks—focusing on bounded steps, stable IDs, and an AI-ready protocol.",
      "arch.callerLabel": "01 · Callers (Users & Agents)",
      "arch.callerTag": "Entry",
      "arch.callerDesc": "Terminal scripts, Claude Code, Cursor & Codex run bounded steps and consume JSON.",
      "arch.edge1": "Call / JSON",
      "arch.edge2": "Dispatch",
      "arch.edge3": "Parse & Lift",
      "arch.enLabel": "02 · reify Framework (This Repo)",
      "arch.enCore": "Orchestration · Limits · Schema v1",
      "arch.enTag": "Core Focus",
      "arch.enDesc": "Magic dispatch, deadlines & token budgets, stable IDs, and one deterministic JSON envelope.",
      "arch.p1": "Magic Dispatch",
      "arch.p2": "summary / --save",
      "arch.p3": "Stable IDs",
      "arch.p4": "Exit 0–6",
      "arch.beLabel": "03 · Backends (Reused)",
      "arch.beNative": "Loaders · symbols · disasm · LowIR · SSA · struct recovery · pseudo-C",
      "arch.beJava": "Pure-Go .class parser · archive listing · single-class decompiler",
      "arch.inLabel": "04 · Target Binaries & JARs",
      "arch.inNative": "Native binaries",
      "arch.inJava": "Java bytecode",
      "focus.p1.k": "Token Budget",
      "focus.p1.title": "Bounded steps protect context",
      "focus.p1.body": "detail=summary trims large arrays by default, paired with --max-* / --offset pagination and --save disk offload.",
      "focus.p2.k": "One Contract",
      "focus.p2.title": "Unified JSON & stable IDs",
      "focus.p2.body": "CLI and MCP emit identical schema_version=1 envelopes with stable prefixed IDs (sym:, fn:, struct:, class:).",
      "focus.p3.k": "Deterministic",
      "focus.p3.title": "Reproducible & explicit errors",
      "focus.p3.body": "--deterministic clears timing fields for byte-identical diffs; failures return error.code, diagnostics[], and exit codes 0–6.",
      "focus.p4.k": "Orthogonal",
      "focus.p4.title": "Minimal surface, zero bloat",
      "focus.p4.body": "CLI and MCP share internal/service directly—no GUI bridge and no 200-tool sprawl, keeping LLM tool selection sharp.",
      "dec.title": "Decompilation depth & real output",
      "dec.sub": "Real outputs from ./bin/reify on /bin/ls, tiny.c, and jd-gui.jar, paired with measured timings and known limits.",
      "wb.asm.title": "Native disassembly (disasm / lift --mode asm)",
      "wb.asm.desc": "Decodes machine instructions and raw bytes by function or address range across 13 CPU architecture decoders.",
      "wb.lowir.title": "Explicit LowIR lifting (10 optimization passes)",
      "wb.lowir.desc": "Models ABI registers, frame pointers, flags, and stack canaries (fs:0x28), refined by 10 passes including remove-canary, fold-constants, and remove-stackframe.",
      "wb.ssair.title": "Typed SSAIR (default MCP lift mode)",
      "wb.ssair.desc": "Eliminates stack ops and flags into typed SSA values and basic-block CFG, powering struct recovery and SyntaxFlow search.",
      "wb.source.title": "Pseudo-C reconstruction (SSA → Source, 7 passes)",
      "wb.source.desc": "Runs 7 SSA-to-source passes (infer-types, refine-return-types, etc.). Stripped binaries keep frame offsets; typed binaries recover clean C struct declarations.",
      "wb.structs.title": "Cross-function struct & stack recovery (/bin/ls)",
      "wb.structs.desc": "Recovers 27 structs, 337 stack vars, and 340 functions from 100,392 LowIR instructions—including nested struct stat, pointer depth, array stride, and confidence.",
      "wb.java.title": "Java bytecode parsing & decompilation (javajive)",
      "wb.java.desc": "Pure Go with zero JDK. Paginates .class/.jar/.war/.zip archives with full generics and signatures, decompiling single classes in 5–120 ms.",
      "bench.b1k": "Fast triage (detect)",
      "bench.b1d": "/bin/ls (100 ms / 247 syms), 9.2 MiB protoc (118 ms / 22,665 syms), 26 MiB libjvm.so (761 ms / 67,667 syms).",
      "bench.b2k": "Single-function lift",
      "bench.b2d": "Lifts one function to asm, lowir, ssair, or pseudo-C without whole-binary overhead—built for iterative agent loops.",
      "bench.b3k": "Java decompilation",
      "bench.b3d": "jd-gui.jar (1,606 classes) lists in 38 ms warm, decompiles in 5–120 ms; tools.jar (4,710 classes) in 213 ms, zero JDK.",
      "bench.b4k": "Performance limits",
      "bench.b4v": "Whole-program cost",
      "bench.b4d": "Whole-program structs on /bin/ls takes ~5 min; 5 MiB git & 9.2 MiB protoc time out. No APK/DEX, CIL, PDB, or xref yet.",
      "sup.title": "Platform, architecture & format support",
      "sup.sub": "Deep green marks verified paths, green marks yaklang / javajive supported paths expanding verification, and muted red marks unsupported formats.",
      "sup.tab.env": "Builds · Arches · Formats",
      "sup.tab.lang": "Language Depth",
      "sup.tab.cmd": "CLI & MCP Surface",
      "legend.verified": "Supported & verified",
      "legend.supported": "Backend supported, expanding tests",
      "legend.unsupported": "No backend yet",
      "sup.host.title": "Host binary builds",
      "sup.host.note": "linux/amd64 static binary (41.1 MiB) is built and verified end-to-end; linux/arm64 and windows/amd64 static cross-builds are verified; macOS and windows/arm64 are supported via CI matrix.",
      "sup.arch.title": "Target architectures (yaklang + JVM)",
      "sup.arch.note": "yaklang supports 13 native CPU architectures alongside arch-neutral JVM bytecode; amd64 and JVM are end-to-end verified while additional arch samples are being expanded.",
      "sup.fmt.title": "Container formats",
      "sup.fmt.note": "ELF32, PE, Mach-O, COFF, and ar are supported by yaklang loaders and upstream tests; APK/DEX and CIL/PDB have no backend and explicitly return unsupported_input.",
      "st.verified": "verified",
      "st.supported": "supported",
      "st.unsupported": "unsupported",
      "st.contract": "v0.2 contract",
      "lang.th1": "Language",
      "lang.th2": "Status",
      "lang.th3": "Support scope & verification",
      "lang.th4": "Known limits",
      "lang.c.ok": "Verified on /bin/ls & tiny.c across detect, lift (asm/lowir/ssair/source), and structs (27 structs, 340 functions).",
      "lang.c.lim": "Stripped fields use field_<offset>; whole-program structs often times out above 5 MiB.",
      "lang.java.ok": "Verified on jd-gui-1.6.6.jar (1,606 classes) and tools.jar (4,710 classes) with single-class source decompilation.",
      "lang.java.lim": "Quality depends on javajive; heavily obfuscated or very new bytecode may degrade.",
      "lang.gorust.ok": "yaklang supports Go pclntab/generics and Rust demangle/lift; Go detect verified (16,197 functions in 60 ms).",
      "lang.gorust.lim": "Large end-to-end struct recovery samples are still expanding.",
      "lang.cpp.ok": "yaklang includes C++ recovery tests; 9.2 MiB protoc detect verified (22,665 symbols).",
      "lang.cpp.lim": "No Itanium demangle, vtable/RTTI, or exception table semantics; large structs time out.",
      "lang.jvm.ok": "Compiled JVM .class bytecode is parsed and decompiled directly by javajive.",
      "lang.jvm.lim": "Kotlin coroutines/metadata and Scala traits decompile into Java form.",
      "lang.no.ok": "No backend frontend or CIL reader is implemented.",
      "lang.no.lim": "Returns explicit unsupported_input instead of fabricated output.",
      "cmd.th1": "CLI command",
      "cmd.th2": "MCP tool",
      "cmd.th3": "Purpose",
      "cmd.th4": "Status",
      "cmd.detect": "Identify format, arch, language, symbol counts, and function counts in milliseconds.",
      "cmd.lift": "Lift one function or address range to asm, lowir, ssair, source, or all.",
      "cmd.disasm": "Render disassembly quickly (shorthand for lift --mode asm).",
      "cmd.structs": "Recover native struct and stack layouts from SSA memory facts with offsets and confidence.",
      "cmd.java": "List classes/methods in .class/.jar/.war with pagination, or decompile one class to source.",
      "cmd.mcp": "Start stdio JSON-RPC MCP server or print version metadata.",
      "cmd.v02": "Frozen v0.2 contract: unified unit index, SyntaxFlow SSA search, evidence graph, and async job handles.",
      "wf.title": "How to use reify",
      "wf.sub": "Run detect first, lift one function or class at a time, save large payloads to disk, and keep context tight.",
      "wf.s1.t": "1. Triage fast with detect",
      "wf.s1.d": "Get kind, format, arch, language, and symbol/function counts with zero code lifting.",
      "wf.s2.t": "2. Lift one function or class",
      "wf.s2.d": "Pass --func or --address/--size for native code; paginate classes then pass --class --source for Java.",
      "wf.s3.t": "3. Offload large payloads with --save",
      "wf.s3.d": "Trim stdout via --detail summary while writing full JSON to disk via --save; bound structs with --max-structs and --timeout.",
      "wf.s4.t": "4. Reproduce & automate with AI",
      "wf.s4.d": "Use --deterministic for byte-identical comparisons; attach reify mcp + SKILL.md for disciplined agent loops.",
      "wf.envTitle": "MCP tool calls (same contract as CLI)",
      "wf.exitTitle": "Machine-readable exit & error codes",
      "wf.e0": "Success (ok)",
      "wf.e2": "Invalid flags (usage_error)",
      "wf.e3": "Missing path (input_not_found)",
      "wf.e4": "Unsupported format (unsupported_input)",
      "wf.e5": "Backend error (backend_failed)",
      "wf.e6": "Deadline reached (timeout)",
      "docs.d1t": "AI-native RE design",
      "docs.d1d": "v0.2 contract, lazy loading, background jobs, and evidence graph",
      "docs.d2t": "Full support matrix",
      "docs.d2d": "Languages, formats, backend ownership, and repro commands",
      "docs.d3t": "Verification baseline",
      "docs.d3d": "Build timings, /bin/ls runs, and measured large-binary limits",
      "docs.d4t": "Agent Skill source",
      "docs.d4d": "160-line drop-in routing and evidence discipline file",
      "footer.desc": "A decompilation framework built for AI agents. Single static binary with CLI, MCP, and Skill.",
      "footer.license": "MIT License · Backends yaklang reify and javajive keep their own licenses.",
      "footer.c1": "Sections",
      "footer.c2": "Repository",
      "footer.c3": "Backends & Ecosystem",
      "footer.state": "schema_version 1 · single static binary",
      "code.c1": "# Ready after the first public release tag (installs to ~/.local/bin)",
      "code.c2": "# Override version or target dir via env:",
      "code.c3": "# Verify immediately on a native binary and a Java JAR",
      "code.m1": "# Universal CLI: auto-writes Claude Code, Cursor, Codex & VS Code configs",
      "code.m2": "# Or use native client commands directly",
      "code.m3": "# Local smoke test (5 live tools: detect / structs / lift / java / disasm)",
      "code.s0": "# 0. Check reify on PATH (build from source before the first release)",
      "code.s1": "# Universal cross-agent install (Claude Code / Cursor / Codex / Copilot / OpenCode)",
      "code.s2": "# Global non-interactive install or target one agent",
      "code.p1": "/* 1. C struct declarations recovered from fixtures/tiny */",
      "code.p2": "/* 2. Pseudo-C lifted from stripped /bin/ls error_at_line (3 ms) */",
      "code.st": "// Excerpt from data/reports/ls-structs.json (stripped ELF64 /bin/ls)",
      "code.mc1": "// 1. Cheap triage (defaults to summary)",
      "code.mc2": "// 2. Lift one function to SSAIR or pseudo-C",
      "code.mc3": "// 3. Decompile one Java class"
    }
  };

  const storage = {
    get(key) {
      try {
        return localStorage.getItem(key);
      } catch {
        return null;
      }
    },
    set(key, value) {
      try {
        localStorage.setItem(key, value);
      } catch {
        /* ignore storage errors */
      }
    }
  };

  function preferredTheme() {
    const saved = storage.get("reify-theme");
    if (saved === "light" || saved === "dark") return saved;
    return systemDark.matches ? "dark" : "light";
  }

  function applyTheme(theme, persist) {
    root.dataset.theme = theme;
    const themeMeta = document.querySelector('meta[name="theme-color"]');
    if (themeMeta) {
      themeMeta.setAttribute("content", theme === "dark" ? "#070d15" : "#f5f8f9");
    }
    if (persist) storage.set("reify-theme", theme);
    if (themeToggle) {
      themeToggle.setAttribute("aria-label", theme === "dark" ? "Switch to light theme" : "Switch to dark theme");
    }
  }

  function resolveInitialLang() {
    const params = new URLSearchParams(window.location.search);
    const q = params.get("lang");
    if (q === "en" || q === "zh") return q;
    const saved = storage.get("reify-lang");
    if (saved === "en" || saved === "zh") return saved;
    return "zh";
  }

  function updateHeroHint() {
    if (!heroHint) return;
    const keyMap = {
      "hero-cli": "hero.hint.cli",
      "hero-mcp": "hero.hint.mcp",
      "hero-skill": "hero.hint.skill"
    };
    const key = keyMap[activeHeroCmd] || "hero.hint.cli";
    const dict = copy[currentLang] || copy.zh;
    if (dict[key]) heroHint.textContent = dict[key];
  }

  function applyLanguage(lang, persist) {
    currentLang = lang === "en" ? "en" : "zh";
    const dict = copy[currentLang];
    root.lang = currentLang === "zh" ? "zh-CN" : "en";
    document.title = dict.title;
    const meta = document.querySelector('meta[name="description"]');
    if (meta) meta.setAttribute("content", dict.description);

    document.querySelectorAll("[data-i18n]").forEach((el) => {
      const key = el.getAttribute("data-i18n");
      if (dict[key] !== undefined) el.textContent = dict[key];
    });

    document.querySelectorAll("[data-i18n-html]").forEach((el) => {
      const key = el.getAttribute("data-i18n-html");
      if (dict[key] !== undefined) el.innerHTML = dict[key];
    });

    updateHeroHint();

    if (langToggle) {
      langToggle.textContent = currentLang === "zh" ? "EN" : "中文";
      langToggle.setAttribute("aria-label", currentLang === "zh" ? "Switch to English" : "切换到中文");
    }

    if (persist) storage.set("reify-lang", currentLang);
  }

  // Generic accessible tab groups
  function activateTabInGroup(groupName, targetId, focusTab) {
    const groupEl = document.querySelector(`[data-tab-group="${groupName}"]`);
    if (!groupEl) return;
    const tabs = Array.from(groupEl.querySelectorAll("[data-tab-target]"));
    const panels = Array.from(document.querySelectorAll(`[data-tab-panel="${groupName}"]`));

    tabs.forEach((tab) => {
      const active = tab.dataset.tabTarget === targetId;
      tab.classList.toggle("is-active", active);
      tab.setAttribute("aria-selected", String(active));
      tab.tabIndex = active ? 0 : -1;
      if (active && focusTab) tab.focus();
    });

    panels.forEach((panel) => {
      panel.hidden = panel.dataset.panelId !== targetId;
    });

    if (groupName === "hero-cmd") {
      activeHeroCmd = targetId;
      updateHeroHint();
    }

    if (groupName === "hero-stage") {
      document.querySelectorAll("[data-stage-link]").forEach((btn) => {
        btn.classList.toggle("is-active", btn.dataset.stageLink === targetId);
      });
    }
  }

  document.querySelectorAll("[data-tab-group]").forEach((groupEl) => {
    const groupName = groupEl.dataset.tabGroup;
    const tabs = Array.from(groupEl.querySelectorAll("[data-tab-target]"));
    tabs.forEach((tab, index) => {
      tab.addEventListener("click", () => activateTabInGroup(groupName, tab.dataset.tabTarget, false));
      tab.addEventListener("keydown", (event) => {
        if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
        event.preventDefault();
        let next = index;
        if (event.key === "ArrowRight") next = (index + 1) % tabs.length;
        if (event.key === "ArrowLeft") next = (index - 1 + tabs.length) % tabs.length;
        if (event.key === "Home") next = 0;
        if (event.key === "End") next = tabs.length - 1;
        activateTabInGroup(groupName, tabs[next].dataset.tabTarget, true);
      });
    });
  });

  document.querySelectorAll("[data-stage-link]").forEach((btn) => {
    btn.addEventListener("click", () => {
      activateTabInGroup("hero-stage", btn.dataset.stageLink, false);
    });
  });

  document.querySelectorAll("[data-qs-jump]").forEach((card) => {
    card.addEventListener("click", () => {
      activateTabInGroup("quickstart", card.dataset.qsJump, false);
      const box = document.querySelector(".setup-box");
      if (box) box.scrollIntoView({ behavior: "smooth", block: "nearest" });
    });
  });

  // Mobile nav
  function closeNav() {
    if (!header) return;
    header.classList.remove("is-open");
    navToggle?.setAttribute("aria-expanded", "false");
  }

  navToggle?.addEventListener("click", () => {
    if (!header) return;
    const open = !header.classList.contains("is-open");
    header.classList.toggle("is-open", open);
    navToggle.setAttribute("aria-expanded", String(open));
  });

  nav?.addEventListener("click", (event) => {
    if (event.target.closest("a")) closeNav();
  });

  document.addEventListener("keydown", (event) => {
    if (event.key === "Escape") closeNav();
  });

  document.addEventListener("click", (event) => {
    if (!header || !header.classList.contains("is-open")) return;
    if (!header.contains(event.target)) closeNav();
  });

  window.addEventListener("resize", () => {
    if (window.innerWidth > 820) closeNav();
  });

  // Clipboard & toast
  let toastTimer = 0;
  function showToast(msg) {
    if (!toast) return;
    toast.textContent = msg;
    toast.classList.add("is-visible");
    window.clearTimeout(toastTimer);
    toastTimer = window.setTimeout(() => toast.classList.remove("is-visible"), 1800);
  }

  async function copyText(text) {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return;
    }
    const area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    document.execCommand("copy");
    area.remove();
  }

  document.querySelectorAll("[data-copy]").forEach((button) => {
    button.addEventListener("click", async () => {
      const target = document.getElementById(button.dataset.copy);
      if (!target) return;
      const dict = copy[currentLang] || copy.zh;
      try {
        await copyText(target.innerText.trim());
        showToast(dict["toast.copied"]);
        const label = button.querySelector("span");
        if (label) {
          const orig = dict["common.copy"];
          label.textContent = dict["common.copied"];
          window.setTimeout(() => {
            label.textContent = (copy[currentLang] || copy.zh)["common.copy"] || orig;
          }, 1400);
        }
      } catch {
        showToast(dict["toast.failed"]);
      }
    });
  });

  applyTheme(preferredTheme(), false);
  applyLanguage(resolveInitialLang(), false);

  themeToggle?.addEventListener("click", () => {
    applyTheme(root.dataset.theme === "dark" ? "light" : "dark", true);
  });

  systemDark.addEventListener?.("change", () => {
    if (!storage.get("reify-theme")) applyTheme(preferredTheme(), false);
  });

  langToggle?.addEventListener("click", () => {
    applyLanguage(currentLang === "zh" ? "en" : "zh", true);
  });
})();
