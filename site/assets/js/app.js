(() => {
  "use strict";

  const root = document.documentElement;
  const header = document.querySelector("[data-header]");
  const themeToggle = document.querySelector("[data-theme-toggle]");
  const langToggle = document.querySelector("[data-lang-toggle]");
  const navToggle = document.querySelector("[data-nav-toggle]");
  const nav = document.querySelector("#nav-links");
  const toast = document.querySelector("[data-toast]");
  const systemDark = window.matchMedia("(prefers-color-scheme: dark)");

  const copy = {
    en: {
      title: "reify — reverse engineering, as a surface",
      description: "reify is a backend-backed, AI-native reverse-engineering entry point for native binaries and Java bytecode.",
      "nav.workflow": "Workflow",
      "nav.surface": "Surface",
      "nav.backends": "Backends",
      "nav.install": "Install",
      "nav.docs": "Docs",
      "hero.title": '<span class="line">Reverse</span><span class="line">engineering,</span><span class="line title-soft">as a surface.</span>',
      "hero.sub": "Native and Java binaries. One agent-ready contract.",
      "hero.cta1": "Build from source",
      "hero.cta2": "Read the design",
      "hero.note": "Backend-backed. No parser in this repo. Public preview.",
      "workflow.title": "One step at a time.",
      "workflow.sub": "An agent should not ask a binary for everything at once. Detect first, read one unit, then record what it saw.",
      "workflow.s1.title": "Identify",
      "workflow.s1.body": "Hash the target, read the container, list symbols and function boundaries. No code is lifted.",
      "workflow.s2.title": "Choose a unit",
      "workflow.s2.body": "Index returns functions, methods, symbols and recovered types. Pick one unit, not the whole program.",
      "workflow.s3.title": "Lift one layer",
      "workflow.s3.body": "Request asm, LowIR, SSAIR or source for that unit. The cache key follows the binary, the backend and the unit.",
      "workflow.s4.title": "Query or inspect",
      "workflow.s4.body": "Use SyntaxFlow for code search, or read the unit directly. Every result carries a stable identity.",
      "workflow.s5.title": "Record the evidence",
      "workflow.s5.body": "Write the observation, its parent, its coverage and its digest. A single match is a candidate, not a conclusion.",
      "surface.title": "What the surface exposes.",
      "surface.sub": "The same questions work through the CLI and MCP. The command is the contract; the backend is an implementation detail.",
      "surface.thCommand": "Command",
      "surface.thQuestion": "Question",
      "surface.thMcp": "MCP",
      "surface.thStatus": "Status",
      "surface.note": "contract means designed and frozen, not executable in the current checkout. live means available in the binary today. Also live: structs, java, disasm.",
      "status.live": "live",
      "status.contract": "contract",
      "backends.title": "The work happens in the backends.",
      "backends.sub": "reify does not reimplement a parser, a struct-recovery pass, a lifter or a decompiler. It selects one, bounds the request and makes the answer legible.",
      "backends.native": "Native images. Loaders, symbols, disassembly, LowIR, SSA and struct recovery live here.",
      "backends.java": "Java bytecode. Class parsing, method metadata and decompilation live here.",
      "backends.entry": "This repository. Input detection, limits, one JSON envelope, MCP, skill and reproducible evidence.",
      "contract.title": "Built for agents.",
      "contract.sub": "A tool call should return something a model can cite, page through and retry. The envelope is the same over CLI and MCP.",
      "contract.b1": "Targets, units and evidence keep the same identity across calls.",
      "contract.b2": "Timeouts, page sizes, inline byte caps and truncation are reported, never silent.",
      "contract.b3": "Errors carry a stable code and a backend diagnostic, not a bare exit status.",
      "contract.b4": "Timing fields can be cleared for comparison; the evidence digest stays meaningful.",
      "install.title": "Start with the binary you have.",
      "install.sub": "The first public tag is not out yet. Build the current checkout, then point it at a real file.",
      "install.note": "Go 1.25+, cgo and PCRE2 are required. A backend tag is still needed before go install works; see the README.",
      "install.mcpNote": "Transport is stdio. stdout carries JSON-RPC only; logs stay on stderr.",
      "install.skillNote": "One file, 120–160 lines. The tools are the contract; the skill is how an agent chooses among them.",
      "measured.title": "Measured, with limits.",
      "measured.sub": "These are observations from local samples, not a benchmark suite. Large targets can time out, and whole-program recovery is slow.",
      "measured.limits": "No PDB. No APK/DEX. No xref API. No persistent index yet. Unsupported fields say so.",
      "docs.title": "Read the contract.",
      "docs.sub": "The design document is the source of truth for the tool surface, lazy reads, jobs, evidence and migration."
    },
    zh: {
      title: "reify — 把逆向工程变成可查询的表面",
      description: "reify 是后端驱动、面向 AI 的原生二进制与 Java 字节码逆向入口。",
      "nav.workflow": "工作流",
      "nav.surface": "工具面",
      "nav.backends": "后端",
      "nav.install": "安装",
      "nav.docs": "文档",
      "hero.title": '<span class="line">逆向工程，</span><span class="line title-soft">可查询的表面。</span>',
      "hero.sub": "原生二进制与 Java 字节码，共用一套面向代理的契约。",
      "hero.cta1": "从源码构建",
      "hero.cta2": "阅读设计",
      "hero.note": "后端驱动。本仓库不实现解析器。公开预览。",
      "workflow.title": "一次只走一步。",
      "workflow.sub": "代理不该一次向二进制索要全部信息。先 detect，再读一个 unit，最后记录看到什么。",
      "workflow.s1.title": "识别",
      "workflow.s1.body": "计算 hash，读取容器，列出符号与函数边界。不 lift 代码。",
      "workflow.s2.title": "选择 unit",
      "workflow.s2.body": "index 返回函数、方法、符号和恢复出的类型。选一个 unit，不选整个程序。",
      "workflow.s3.title": "解析一层",
      "workflow.s3.body": "为该 unit 请求 asm、LowIR、SSAIR 或源码。缓存键跟随二进制、后端和 unit。",
      "workflow.s4.title": "查询或检查",
      "workflow.s4.body": "用 SyntaxFlow 做代码搜索，或直接读 unit。每个结果带稳定身份。",
      "workflow.s5.title": "记录证据",
      "workflow.s5.body": "写入观察、父证据、覆盖范围和摘要。单条匹配只是候选，不是结论。",
      "surface.title": "工具面暴露什么。",
      "surface.sub": "同一组问题在 CLI 与 MCP 中一致。命令是契约；后端是实现细节。",
      "surface.thCommand": "命令",
      "surface.thQuestion": "问题",
      "surface.thMcp": "MCP",
      "surface.thStatus": "状态",
      "surface.note": "contract 表示已设计并冻结，当前 checkout 还不能执行。live 表示当前二进制可用。另有 structs、java、disasm 可用。",
      "status.live": "可用",
      "status.contract": "契约",
      "backends.title": "能力在后端。",
      "backends.sub": "reify 不重写解析器、结构恢复、lift 或反编译器。它选择后端、限制请求，并让答案可读。",
      "backends.native": "原生镜像。加载器、符号、反汇编、LowIR、SSA 与结构恢复都在这里。",
      "backends.java": "Java 字节码。类解析、方法元数据与反编译都在这里。",
      "backends.entry": "本仓库。输入识别、限制、统一 JSON 信封、MCP、skill 与可复现证据。",
      "contract.title": "为代理而建。",
      "contract.sub": "工具调用应返回模型能引用、翻页和重试的东西。CLI 与 MCP 共用同一信封。",
      "contract.b1": "target、unit 与 evidence 在多次调用间保持同一身份。",
      "contract.b2": "超时、分页、内联字节上限与截断都会回报，不静默。",
      "contract.b3": "错误带稳定 code 和后端诊断，不只是退出码。",
      "contract.b4": "计时字段可清空以做比较；证据摘要仍然有意义。",
      "install.title": "从手头的二进制开始。",
      "install.sub": "首个公开 tag 还没发布。构建当前 checkout，再指向真实文件。",
      "install.note": "需要 Go 1.25+、cgo 与 PCRE2。go install 仍要等后端 tag；见 README。",
      "install.mcpNote": "传输是 stdio。stdout 只走 JSON-RPC；日志留在 stderr。",
      "install.skillNote": "一个文件，120–160 行。工具是契约；skill 负责选择。",
      "measured.title": "有测量，也有边界。",
      "measured.sub": "这些是本地样本观察，不是基准套件。大目标可能超时，全程序恢复很慢。",
      "measured.limits": "没有 PDB。没有 APK/DEX。没有 xref API。还没有持久索引。不可用字段会写明。",
      "docs.title": "阅读契约。",
      "docs.sub": "设计文档是工具面、懒加载、job、证据与迁移的事实源。"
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
        /* storage can be disabled */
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
    if (persist) storage.set("reify-theme", theme);
    if (themeToggle) {
      themeToggle.setAttribute("aria-label", theme === "dark" ? "Switch to light theme" : "Switch to dark theme");
    }
  }

  applyTheme(preferredTheme(), false);

  themeToggle?.addEventListener("click", () => {
    applyTheme(root.dataset.theme === "dark" ? "light" : "dark", true);
  });

  systemDark.addEventListener?.("change", () => {
    if (!storage.get("reify-theme")) applyTheme(preferredTheme(), false);
  });

  function currentLanguage() {
    const saved = storage.get("reify-lang");
    if (saved === "en" || saved === "zh") return saved;
    return navigator.language.toLowerCase().startsWith("zh") ? "zh" : "en";
  }

  function applyLanguage(lang) {
    const dictionary = copy[lang] || copy.en;
    root.lang = lang === "zh" ? "zh-CN" : "en";
    document.title = dictionary.title;
    const meta = document.querySelector('meta[name="description"]');
    if (meta) meta.setAttribute("content", dictionary.description);

    document.querySelectorAll("[data-i18n]").forEach((node) => {
      const key = node.getAttribute("data-i18n");
      if (dictionary[key] !== undefined) node.textContent = dictionary[key];
    });
    document.querySelectorAll("[data-i18n-html]").forEach((node) => {
      const key = node.getAttribute("data-i18n-html");
      if (dictionary[key] !== undefined) node.innerHTML = dictionary[key];
    });

    if (langToggle) {
      langToggle.textContent = lang === "zh" ? "EN" : "中文";
      langToggle.setAttribute("aria-label", lang === "zh" ? "Switch to English" : "切换到中文");
    }
    storage.set("reify-lang", lang);
  }

  applyLanguage(currentLanguage());

  langToggle?.addEventListener("click", () => {
    applyLanguage(root.lang.startsWith("zh") ? "en" : "zh");
  });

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
    if (event.key === "Escape") {
      closeNav();
      navToggle?.focus();
    }
  });

  document.addEventListener("click", (event) => {
    if (!header || !header.classList.contains("is-open")) return;
    if (!header.contains(event.target)) closeNav();
  });

  window.addEventListener("resize", () => {
    if (window.innerWidth > 820) closeNav();
  });

  const tabs = Array.from(document.querySelectorAll("[data-tab]"));
  const panels = Array.from(document.querySelectorAll("[data-panel]"));

  function activateTab(name, focus) {
    tabs.forEach((tab) => {
      const active = tab.dataset.tab === name;
      tab.classList.toggle("is-active", active);
      tab.setAttribute("aria-selected", String(active));
      tab.tabIndex = active ? 0 : -1;
      if (active && focus) tab.focus();
    });
    panels.forEach((panel) => {
      panel.hidden = panel.dataset.panel !== name;
    });
  }

  tabs.forEach((tab, index) => {
    tab.addEventListener("click", () => activateTab(tab.dataset.tab, false));
    tab.addEventListener("keydown", (event) => {
      if (event.key !== "ArrowLeft" && event.key !== "ArrowRight" && event.key !== "Home" && event.key !== "End") return;
      event.preventDefault();
      let next = index;
      if (event.key === "ArrowRight") next = (index + 1) % tabs.length;
      if (event.key === "ArrowLeft") next = (index - 1 + tabs.length) % tabs.length;
      if (event.key === "Home") next = 0;
      if (event.key === "End") next = tabs.length - 1;
      activateTab(tabs[next].dataset.tab, true);
    });
  });

  let toastTimer = 0;
  function showToast(message) {
    if (!toast) return;
    toast.textContent = message;
    toast.classList.add("is-visible");
    window.clearTimeout(toastTimer);
    toastTimer = window.setTimeout(() => toast.classList.remove("is-visible"), 1600);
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
      try {
        await copyText(target.innerText);
        showToast("copied");
      } catch {
        showToast("copy failed");
      }
    });
  });

  document.querySelectorAll('a[href^="#"]').forEach((link) => {
    link.addEventListener("click", () => closeNav());
  });
})();
