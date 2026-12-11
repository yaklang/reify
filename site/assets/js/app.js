(() => {
  "use strict";

  const STORAGE_THEME = "reify-site-theme";
  const STORAGE_LANG = "reify-site-lang";

  const zhDict = {
    "common.copied": "已复制",
    "toast.copied": "已复制到剪贴板",
    "toast.failed": "复制失败，请手动复制",
    "hero.hint.mcp": "通用 add-mcp · 自动写入 Claude Code / Cursor / Codex（32 工具）",
    "hero.hint.skill": "npx skills 只装 813 行手册 · 二进制需先单独安装",
  };

  const enDict = {
    "a11y.skip": "Skip to main content",

    "nav.results": "Results",
    "nav.decompile": "Decompilation",
    "nav.capabilities": "Capabilities",
    "nav.install": "Install",
    "nav.docs": "Docs",

    "common.copy": "Copy",
    "common.copied": "Copied",
    "toast.copied": "Copied to clipboard",
    "toast.failed": "Copy failed; please copy manually",

    "hero.kicker": "Single Static Binary · Zero External Deps · Native CLI / MCP / Skill",
    "hero.deck": "Binary Reverse-Engineering & Decompilation Framework for AI Agents",
    "hero.lead":
      "Distributed as a single static binary with zero JDK or external disassembler dependencies. Dispatches directly to <code>yaklang/reify</code> (13 CPU architectures) and <code>javajive</code> (pure-Go JVM), returning deterministic JSON backed by raw bytes, provenance, and coverage proofs.",
    "hero.hint.cli": "One-line static binary install · DWARF 5 source build below",
    "hero.hint.mcp": "Universal add-mcp · configures Claude Code / Cursor / Codex (32 tools)",
    "hero.hint.skill": "npx skills installs the 813-line cookbook only · install binary first",
    "hero.cta1": "Full CLI / MCP / Skill Setup",
    "hero.cta2": "Agent Field Results ↓",
    "hero.plateFoot": "Every answer carries raw bytes, provenance, and coverage status",

    "fact.f1.k": "Distribution",
    "fact.f1.v": "Single Static Binary",
    "fact.f1.s": "~43 MiB · zero JDK · zero external disassemblers",
    "fact.f2.k": "Native & JVM Coverage",
    "fact.f2.s": "ELF / PE / Mach-O / COFF / ar · .class / .jar",
    "fact.f3.k": "Agent Surfaces",
    "fact.f3.s": "Single shared contract · 813-line Skill cookbook",
    "fact.f4.k": "Bounds & Provenance",
    "fact.f4.v": "Bounded · Fail-Closed",
    "fact.f4.s": "512-func cap · packing entropy · sourcemap / trace",

    "res.kicker": "AGENT FIELD RESULTS & SCALE TELEMETRY",
    "res.title": "Real-World Binaries & Autonomous Agent Results",
    "res.lede":
      "Across stripped system tools, large MSVC C++ engines, and commercially packed PE targets, autonomous AI agents completed full binary analysis using only reify (zero external objdump or readelf) — with honest attribution across evidence channels.",
    "res.leg.c": "Standalone pseudo-C",
    "res.leg.asm": "Disasm / table / xrefs",
    "res.leg.data": "Data plane / imports / headers",

    "res.c1.d":
      "Reconstructed the three-tier credential pipeline (16 protocol fields, emit order, helper action dispatch, and askpass fallback); per-function annotated TSV compressed a 1,903 B main function to 62 lines in 0.6–0.7 s.",
    "res.c1.b1": "Pseudo-C 37% (7/19)",
    "res.c1.b2": "Asm/table 58% · other 5%",

    "res.c2.d":
      "Recovered core quest object <code>TESQuest</code> (vtable, state flags, Alias hash table), condition function tables, and 24 script bindings; large C++ methods relied on <code>disasm</code> + <code>table</code> + <code>search</code>.",
    "res.c2.b1": "Asm/table/search 86% (12/14)",
    "res.c2.b2": "Assisted 14% · Pseudo-C 0%",

    "res.c3.d":
      "Automatically flagged commercial packing and tripped the ciphertext circuit breaker (<code>region-not-code</code>); verified async thread-pool IO imports, <code>PGZP</code> container layout, and 6/6 <code>ChunkMap</code> entry invariants on the data plane.",
    "res.c3.b1": "Data plane 81% (13/16)",
    "res.c3.b2": "Plaintext stubs 19% · Pseudo-C 0%",

    "perf.h1": "Target & Size",
    "perf.h2": "Common Commands",
    "perf.h3": "Measured Latency",
    "perf.h4": "Output Scale & Highlights",
    "perf.r1": "247 symbols, 340 functions; 28 structs recovered end-to-end",
    "perf.r2": "Bounded struct recovery; vtable calls annotated with <code>/* indirect [v31+0x70] */</code>",
    "perf.r3": "19,682 functions (<code>.eh_frame</code> 18,964); <code>xref</code> scanned 20.1 MB with <code>coverage.complete</code>",
    "perf.r4": "Detected <code>runtime=bun</code> & 9,761 functions; extracted embedded <code>.bun</code> bundle bytes",
    "perf.r5": "1,606 / 4,710 classes enumerated, 5–120 ms per-class decompilation, pure Go with zero JDK",

    "dec.kicker": "MULTI-LAYER REPRESENTATION & PROVENANCE",
    "dec.title": "Multi-Layer Decompilation & Byte-Level Provenance",
    "dec.lede":
      "Inspect all four native layers through <code>lift --mode asm|lowir|ssair|source</code> (<code>disasm</code> and <code>source</code> are mode shorthands), paired with struct recovery, zero-JDK Java decompilation, and <code>--sourcemap</code> / <code>trace</code> byte attribution.",
    "wb.tab.source": "04 Pseudo-C & Trace",
    "wb.tab.structs": "05 Structs",
    "wb.asm.foot":
      "Built-in decoders for 13 CPU architectures; supports <code>--annotate calls,imports,strings</code>, <code>--annotate-only</code>, <code>--funcs</code> batching, and <code>--lines</code> paging.",
    "wb.lowir.foot":
      "Architecture-neutral machine semantics (1 ms): explicit ABI registers, frame pointers, flags, and stack canary across all 13 parsers.",
    "wb.ssair.foot":
      "YakSSA textual IR powering cross-function struct recovery and C rendering; <code>ssamachine</code> side-tables preserve machine memory facts.",
    "wb.source.note":
      "Scope & limits: includes type-grouped declarations, identity folding, signature convergence, PE MSVC name cleanup, and vtable slot comments (<code>/* indirect [v31+0x70] */</code>). For medium/large or stripped variadic functions, cross-check with <code>disasm</code> / <code>trace</code>. Encrypted regions fail closed with <code>region-not-code</code>.",
    "wb.structs.foot":
      "Supports targeted <code>--func</code> / <code>--addr</code> / <code>--callees</code> recovery; whole-image runs cap at 512 functions / 512 KiB with explicit truncation diagnostics.",
    "wb.java.foot":
      "Pure-Go parsing of <code>.class/.jar/.war/.zip</code> preserving generics and method signatures with zero JDK installed.",

    "code.sm1": "// source --sourcemap: map emitted lines back to LowIR and raw machine bytes",
    "code.sm2": "// trace --addr 0x341e: exact instruction bytes and owning function",
    "code.st1": "// /bin/ls (676 ms, 28 structs, unified recovered_0xNN / field_0xNN_type naming)",
    "code.st2": "// Large binary (/usr/bin/git, 3.0–3.9 s): transparent partial: true when budget caps",

    "cap.kicker": "CAPABILITIES & COMMAND SURFACE",
    "cap.title": "Supported Targets & Command Surface",
    "cap.lede":
      "31 CLI commands and 32 MCP tools share one service layer and JSON contract, with transparent boundaries for every target class.",
    "sup.tab.cmd": "Commands (31 CLI · 32 MCP)",
    "sup.tab.lang": "Languages & Honest Limits",
    "sup.tab.env": "Hosts · 13 Arches · Formats",

    "cmd.sp.liftTag": "Unified Code Entry",
    "cmd.sp.lift":
      "<code>--mode asm|lowir|ssair|source|all</code> switches across all four layers; <code>disasm</code> and <code>source</code> are mode shorthands.",
    "cmd.sp.searchTag": "Sole By-Value Lookup",
    "cmd.sp.search":
      "Finds any string, bytes, integer, float, or pointer (exact / <code>--substring</code> / <code>--regex</code>); <code>constants</code> is a compatibility alias.",
    "cmd.sp.stringsTag": "Enumeration Only",
    "cmd.sp.strings":
      "Enumerates printable strings with <code>--with-refs</code> / <code>--used-by</code>; all by-value lookups go through <code>search</code>.",

    "cmd.th1": "CLI Commands",
    "cmd.th2": "MCP Tools",
    "cmd.th3": "Core Role & Key Flags",
    "cmd.g1": "Code Representations, Structs & Byte Provenance",
    "cmd.g2": "Search, String Enumeration & Typed Data Reads",
    "cmd.g3": "Triage, Call Graph, Xrefs & Metadata",
    "cmd.g4": "Java, Persistent Store, Batching & Built-In Shaping",
    "cmd.r.code":
      "Four-layer lifting (<code>--mode</code>), annotated disasm (<code>--annotate</code>), pseudo-C (<code>--code-only</code> / <code>--sourcemap</code>), and encrypted-region <code>region-not-code</code> circuit breaker.",
    "cmd.r.ts":
      "<code>trace</code> maps addresses or source lines back to machine bytes; <code>structs</code> supports targeted <code>--func</code> / <code>--addr</code> / <code>--callees</code> and 512-function bounded recovery.",
    "cmd.r.ss":
      "<code>search</code> locates any constant value with <code>--with-refs</code>; <code>strings</code> enumerates printable strings (2 s on 159 MB PE).",
    "cmd.r.data":
      "Single or batched typed reads (with <code>--file-offset</code>), fixed-stride struct tables (<code>--field</code> / <code>--deref-string</code>), and raw hex dumps.",
    "cmd.r.triage":
      "Format/arch/<code>stripped</code>/section-entropy triage, <code>__libc_start_main</code> entry recovery, dual-path verification, and <code>packed=true</code> detection.",
    "cmd.r.graph":
      "Whole-binary or targeted call edges (including <code>tail_call</code> / <code>indirect_tail</code>), multi-source xrefs (with <code>coverage.complete</code>), and single-address aggregation.",
    "cmd.r.meta":
      "Function boundary checks (<code>--check-boundary</code> / <code>--view fde</code>), native ELF/PE section flags, PLT/GOT imports, and external DWARF 5 symbols/lines.",
    "cmd.r.plat":
      "Zero-JDK Java decompilation; sha256-keyed SQLite cache (<code>--store</code>); single-process <code>batch</code>; global built-in <code>--filter</code> / <code>--fields</code> / <code>--jq</code> / <code>--hex</code>.",

    "lang.h1": "Language / Target Class",
    "lang.h2": "Status",
    "lang.h3": "Current Capabilities",
    "lang.h4": "Explicit Limits",
    "st.verified": "Verified",
    "st.supported": "Supported",
    "st.dataplane": "Data Plane Only",
    "st.unsupported": "Unsupported",

    "lang.c.ok": "Full triage, annotated disasm, call graph (with tail calls), struct recovery, pseudo-C, and byte provenance.",
    "lang.c.lim": "Pseudo-C fits small functions and string protocols; cross-check medium/large functions with <code>disasm</code> / <code>trace</code>.",
    "lang.java.ok": "Pure-Go <code>javajive</code> engine with zero JDK; fast paginated class listing and per-class decompilation with generics.",
    "lang.java.lim": "Kotlin/Scala emit Java form; heavily obfuscated or bleeding-edge bytecode may degrade.",
    "lang.cpp.ok": "PE MSVC name cleanup, vtable slot comments <code>/* indirect [v31+0x70] */</code>, and indirect tail-call edges.",
    "lang.cpp.lim": "No full RTTI/exception semantics yet; large C++ methods rely primarily on <code>disasm</code> + <code>table</code> + <code>search</code>.",
    "lang.gr.ok": "Go pclntab and Rust demangling supported; PE no longer misclassifies non-Rust symbols as Rust.",
    "lang.gr.lim": "Large-binary end-to-end struct recovery is evolving; stripped Rust symbols fall back to scan.",
    "lang.pk.n": "Packed / High-Entropy Encrypted Images",
    "lang.pk.ok": "<code>detect</code> / <code>verify</code> flag <code>packed=true</code> with per-section entropy; sections, imports, strings, and container headers remain safely inspectable.",
    "lang.pk.lim": "No dynamic unpacking; <code>source</code> fails closed on ciphertext with <code>region-not-code</code> / <code>decode-error</code>.",
    "lang.no.ok": "No backend reader yet (scripting languages like PHP/Python/JS are also out of scope).",
    "lang.no.lim": "Explicitly returns <code>unsupported_input</code> (exit code 4) without fabricating output.",

    "env.host.t": "Single-Binary Host Artifacts",
    "env.host.n": "Default builds enable <code>GOEXPERIMENT=dwarf5</code> to read modern external DWARF 5 debuginfo.",
    "env.arch.t": "Target Architectures (13 CPU + JVM)",
    "env.arch.n": "amd64 and JVM are end-to-end verified on large real-world binaries; the other 12 architectures carry dedicated decoders and upstream tests.",
    "env.fmt.t": "Container Formats",
    "env.fmt.pk": "Packed / Encrypted Images",
    "env.fmt.n": "PE uses native section flags rather than ELF enums; unsupported formats explicitly return <code>unsupported_input</code>.",

    "in.kicker": "QUICKSTART & DOCUMENTATION",
    "in.title": "Install, Integrate & Engineering Docs",
    "in.lede":
      "Drop in a single static binary and wire it into your terminal, MCP client, or any coding assistant supporting Agent Skills.",
    "qs.tab.cli": "1. CLI Single Binary",
    "qs.tab.mcp": "2. MCP Server (32 Tools)",
    "qs.tab.skill": "3. Agent Skill Cookbook",

    "qs.cli.relTitle": "One-Line Release Install (sha256 verified)",
    "qs.cli.relNote": "Auto-detects linux/darwin + amd64/arm64 and verifies sha256sums.txt; on Windows, extract the release .zip.",
    "qs.cli.srcTitle": "Build from Source (DWARF 5) & First Run",
    "qs.cli.srcNote": "Requires Go 1.25+, cgo, and PCRE2; warm build takes ~5 s, stripped static binary ~43 MiB.",

    "qs.mcp.cliTitle": "Universal One-Line Setup (Claude Code / Cursor / Codex)",
    "qs.mcp.cliNote": "stdout emits pure JSON-RPC 2.0 while logs go to stderr; supports store, refresh, and summary.",
    "qs.mcp.jsonTitle": "Standard mcpServers JSON & Call Examples",
    "qs.mcp.jsonNote": "Use an absolute binary path for source builds; failures return <code>isError: true</code> with structured error codes.",

    "qs.sk.instTitle": "Two-Step Setup: Verify Binary + Install SKILL.md",
    "qs.sk.instNote": "Copies <code>skills/reify/SKILL.md</code> only; does not download the binary automatically.",
    "qs.sk.ruleTitle": "Built-In Agent Discipline (23 Recipes)",
    "qs.sk.ruleNote": "Covers problem-to-command routing, output shaping, and empty-result diagnosis.",

    "code.c1": "# Auto-detect platform and install single binary to ~/.local/bin",
    "code.c2": "# Override version or target directory via env vars:",
    "code.c3": "# Verify triage, by-value search, multi-layer lift, and byte trace",
    "code.m1": "# Automatically write client MCP configuration",
    "code.m2": "# Verify stdio handshake (lists all 32 registered tools)",
    "code.m3": "// tools/call examples (identical contract to CLI)",
    "code.s0": "# 0. Confirm reify is on PATH (install the binary first)",
    "code.s1": "# 1. Install the 813-line cookbook across agents",
    "code.skrules":
      "01. Zero external pipes: use built-in --filter / --fields / --jq / --hex / batch instead of jq / grep / awk\n" +
      "02. Strict routing: search for values, strings for enumeration, lift for 4-layer code (disasm / source shorthands)\n" +
      "03. Bounded & incremental: start with detect / entry / verify; use --store cache and targeted structs on large binaries\n" +
      "04. Verify boundaries: check ok / partial / truncated / coverage / packed, and trace key claims to raw bytes",

    "exit.label": "Exit Code Contract:",

    "doc.d1.t": "CLI / MCP Parity Spec",
    "doc.d1.d": "Command catalog, argument mapping, store cache, and sourcemap contract",
    "doc.d2.t": "Real-Binary Test Log",
    "doc.d2.d": "Reproducible end-to-end commands on sunshine, git, and opencode",
    "doc.d3.t": "Full Support Matrix",
    "doc.d3.d": "Languages, formats, backend ownership, and known limitations",
    "doc.d4.t": "Agent Skill Cookbook",
    "doc.d4.d": "813-line problem-to-command reference and 23 forensic recipes",

    "foot.desc":
      "Deterministic binary reverse-engineering and decompilation framework built for AI agents. Single static binary combining yaklang/reify and javajive. MIT License.",
    "foot.note": "Single static binary · zero external deps · pure static showcase",
  };

  let currentLang = "zh";
  let toastTimer = null;

  function captureDefaultZh() {
    document.querySelectorAll("[data-i18n]").forEach((el) => {
      const k = el.getAttribute("data-i18n");
      if (k && !(k in zhDict)) zhDict[k] = el.textContent;
    });
    document.querySelectorAll("[data-i18n-html]").forEach((el) => {
      const k = el.getAttribute("data-i18n-html");
      if (k && !(k in zhDict)) zhDict[k] = el.innerHTML;
    });
  }

  function t(key) {
    const dict = currentLang === "en" ? enDict : zhDict;
    return dict[key] !== undefined ? dict[key] : zhDict[key] || "";
  }

  function updateHeroHint() {
    const hint = document.querySelector("[data-hero-hint]");
    if (!hint) return;
    const activeTab = document.querySelector('[data-tab-group="hero-cmd"] [role="tab"].is-active');
    const target = activeTab ? activeTab.getAttribute("data-tab-target") : "hero-cli";
    const keyMap = {
      "hero-cli": "hero.hint.cli",
      "hero-mcp": "hero.hint.mcp",
      "hero-skill": "hero.hint.skill",
    };
    const key = keyMap[target] || "hero.hint.cli";
    hint.setAttribute("data-i18n", key);
    hint.textContent = t(key);
  }

  function applyLanguage(lang, persist = true) {
    currentLang = lang === "en" ? "en" : "zh";
    document.documentElement.lang = currentLang === "en" ? "en" : "zh-CN";
    document.title =
      currentLang === "en"
        ? "reify — Binary Reverse-Engineering & Decompilation Framework for AI Agents"
        : "reify — 专为 AI Agent 设计的二进制逆向与反编译框架";

    document.querySelectorAll("[data-i18n]").forEach((el) => {
      const key = el.getAttribute("data-i18n");
      const val = t(key);
      if (val) el.textContent = val;
    });
    document.querySelectorAll("[data-i18n-html]").forEach((el) => {
      const key = el.getAttribute("data-i18n-html");
      const val = t(key);
      if (val) el.innerHTML = val;
    });

    updateHeroHint();

    const langBtn = document.querySelector("[data-lang-toggle]");
    if (langBtn) {
      langBtn.textContent = currentLang === "en" ? "中文" : "EN";
      langBtn.setAttribute(
        "aria-label",
        currentLang === "en" ? "切换到中文" : "Switch to English"
      );
    }

    if (persist) {
      try {
        localStorage.setItem(STORAGE_LANG, currentLang);
      } catch (_) {}
    }
  }

  function applyTheme(theme, persist = true) {
    const next = theme === "dark" ? "dark" : "light";
    document.documentElement.setAttribute("data-theme", next);
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute("content", next === "dark" ? "#111214" : "#fcfbf8");
    const btn = document.querySelector("[data-theme-toggle]");
    if (btn) {
      btn.setAttribute("aria-pressed", String(next === "dark"));
      btn.setAttribute(
        "aria-label",
        next === "dark"
          ? currentLang === "en"
            ? "Switch to light mode"
            : "切换到浅色主题"
          : currentLang === "en"
            ? "Switch to dark mode"
            : "切换到深色主题"
      );
    }
    if (persist) {
      try {
        localStorage.setItem(STORAGE_THEME, next);
      } catch (_) {}
    }
  }

  function initTheme() {
    let saved = null;
    try {
      saved = localStorage.getItem(STORAGE_THEME);
    } catch (_) {}
    if (saved === "light" || saved === "dark") {
      applyTheme(saved, false);
    } else {
      const prefersDark =
        window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches;
      applyTheme(prefersDark ? "dark" : "light", false);
    }
    const btn = document.querySelector("[data-theme-toggle]");
    if (btn) {
      btn.addEventListener("click", () => {
        const cur = document.documentElement.getAttribute("data-theme");
        applyTheme(cur === "dark" ? "light" : "dark", true);
      });
    }
  }

  function initLanguage() {
    captureDefaultZh();
    const params = new URLSearchParams(window.location.search);
    const urlLang = params.get("lang");
    let saved = null;
    try {
      saved = localStorage.getItem(STORAGE_LANG);
    } catch (_) {}
    const initial =
      urlLang === "en" || urlLang === "zh"
        ? urlLang
        : saved === "en" || saved === "zh"
          ? saved
          : "zh";
    applyLanguage(initial, false);

    const btn = document.querySelector("[data-lang-toggle]");
    if (btn) {
      btn.addEventListener("click", () => {
        applyLanguage(currentLang === "en" ? "zh" : "en", true);
      });
    }
  }

  function showToast(msg) {
    const el = document.querySelector("[data-toast]");
    if (!el) return;
    el.textContent = msg;
    el.classList.add("is-visible");
    window.clearTimeout(toastTimer);
    toastTimer = window.setTimeout(() => {
      el.classList.remove("is-visible");
    }, 1800);
  }

  async function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return;
    }
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(ta);
    if (!ok) throw new Error("copy failed");
  }

  function initCopyButtons() {
    document.querySelectorAll("[data-copy]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const id = btn.getAttribute("data-copy");
        const target = id ? document.getElementById(id) : null;
        if (!target) return;
        const text = (target.innerText || target.textContent || "").trim();
        try {
          await copyText(text);
          const label = btn.querySelector("span");
          if (label) {
            const origKey = label.getAttribute("data-i18n") || "common.copy";
            label.textContent = t("common.copied");
            window.setTimeout(() => {
              label.textContent = t(origKey);
            }, 1400);
          }
          showToast(t("toast.copied"));
        } catch (_) {
          showToast(t("toast.failed"));
        }
      });
    });
  }

  function initTabs() {
    document.querySelectorAll("[data-tab-group]").forEach((group) => {
      const groupName = group.getAttribute("data-tab-group");
      const tabs = Array.from(group.querySelectorAll('[role="tab"]'));
      const panels = Array.from(
        document.querySelectorAll(`[data-tab-panel="${groupName}"]`)
      );

      function activate(tab, focusTab = false) {
        const targetId = tab.getAttribute("data-tab-target");
        tabs.forEach((btn) => {
          const active = btn === tab;
          btn.classList.toggle("is-active", active);
          btn.setAttribute("aria-selected", String(active));
          btn.setAttribute("tabindex", active ? "0" : "-1");
        });
        panels.forEach((panel) => {
          const show = panel.getAttribute("data-panel-id") === targetId;
          panel.hidden = !show;
        });
        if (groupName === "hero-cmd") {
          updateHeroHint();
        }
        if (focusTab) tab.focus();
      }

      tabs.forEach((tab, idx) => {
        tab.setAttribute("tabindex", tab.classList.contains("is-active") ? "0" : "-1");
        tab.addEventListener("click", () => activate(tab, false));
        tab.addEventListener("keydown", (e) => {
          if (e.key === "ArrowRight") {
            e.preventDefault();
            activate(tabs[(idx + 1) % tabs.length], true);
          } else if (e.key === "ArrowLeft") {
            e.preventDefault();
            activate(tabs[(idx - 1 + tabs.length) % tabs.length], true);
          } else if (e.key === "Home") {
            e.preventDefault();
            activate(tabs[0], true);
          } else if (e.key === "End") {
            e.preventDefault();
            activate(tabs[tabs.length - 1], true);
          }
        });
      });
    });
  }

  function initMobileNav() {
    const toggle = document.querySelector("[data-nav-toggle]");
    const nav = document.getElementById("mast-nav");
    if (!toggle || !nav) return;

    function setOpen(open) {
      nav.classList.toggle("is-open", open);
      toggle.setAttribute("aria-expanded", String(open));
    }

    toggle.addEventListener("click", () => {
      setOpen(!nav.classList.contains("is-open"));
    });
    nav.querySelectorAll("a").forEach((a) => {
      a.addEventListener("click", () => setOpen(false));
    });
    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape") setOpen(false);
    });
  }

  document.addEventListener("DOMContentLoaded", () => {
    initLanguage();
    initTheme();
    initTabs();
    initCopyButtons();
    initMobileNav();
  });
})();
