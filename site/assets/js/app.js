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
    "nav.verification": "Verification",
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
      "Distributed as a single static binary with zero JDK or external disassembler dependencies. Dispatches directly to <code>yaklang/reify</code> (13 CPU architectures), <code>javajive</code> (pure-Go JVM), and a <code>.NET</code> ECMA-335 backend — backed by 8-arch QEMU differential CI and UBSan/ASan end-to-end verification.",
    "hero.hint.cli": "One-line static binary install · DWARF 5 source build below",
    "hero.hint.mcp": "Universal add-mcp · configures Claude Code / Cursor / Codex (32 tools)",
    "hero.hint.skill": "npx skills installs the 813-line cookbook only · install binary first",
    "hero.cta1": "Full CLI / MCP / Skill Setup",
    "hero.cta2": "Verification & Test Proof ↓",
    "hero.plateFoot": "Every answer carries raw bytes, provenance, and coverage status",

    "fact.f1.k": "Distribution",
    "fact.f1.v": "v0.2.0 Single Binary",
    "fact.f1.s": "~43 MiB · zero JDK · DWARF 5 · 6 platform builds",
    "fact.f2.k": "Multi-Backend Coverage",
    "fact.f2.s": "ELF / PE / Mach-O / COFF / MZ · JAR / WAR / MR-JAR / APK",
    "fact.f3.k": "Agent Surfaces",
    "fact.f3.s": "CLI/MCP parity gate · async cancel · 813-line Skill",
    "fact.f4.k": "End-to-End Verification",
    "fact.f4.v": "66/66 CI · 8-Arch QEMU",
    "fact.f4.s": "UBSan+ASan 19/19 · JVM 8/8 · 100% deterministic",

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
    "perf.r6": "70,000+ method 4-byte Coded Index assembly; direct typed JSON fast path cuts latency by 35.5%",
    "perf.r7": "15,000-state flattened CFF function; csource render CPU cut by 65.0% (3.66 s → 1.28 s)",

    "ver.kicker": "VERIFICATION · DIFFERENTIAL TESTING · CI PROOF",
    "ver.title": "Verification, Differential Testing & Credibility Proof",
    "ver.lede":
      "A trustworthy decompiler must survive compilation, sanitizer execution, and cross-architecture differential checks. v0.2.0 ships 66 automated CI gates across all three repos, an 8-arch QEMU differential suite, UBSan/ASan recompilation proofs, and pprof baselines — all reproducible locally.",
    "ver.k1.l": "8-Arch QEMU Diff CI",
    "ver.k1.s":
      "amd64 / 386 / arm64 / arm / riscv64 / mips64el / ppc64le / s390x: every PR cross-compiles -O2 kernels and diffs QEMU outputs.",
    "ver.k2.l": "Stripped Native UBSan+ASan",
    "ver.k2.s":
      "Stripped binaries lifted via <code>source --self-contained</code> run cleanly under <code>clang -O1 -fsanitize=undefined,address</code> with exact SHA-256 I/O parity.",
    "ver.k3.l": "JVM Recompile & Diagnostics",
    "ver.k3.s":
      "Nestmate, Lambda+<code>$SwitchMap$</code>, and Sealed+Record inline recompilation pass 3/3 in javac; crossing exception tables emit <code>crossing_exception_handlers</code> 100%.",
    "ver.k4.l": "Cross-Repo CI · Determinism · SLA",
    "ver.k4.s":
      "javajive 5/5 · yaklang 51/51 · reify 10/10 green; 100% double-run SHA-256 determinism; CLI 100 ms cancel net P99 ~16.9 ms; MCP ping 0.41 ms.",

    "ver.tab.diff": "01 Cross-Arch Diff & Semantic Regression",
    "ver.tab.jvm": "02 JVM, .NET & Multi-Container Tests",
    "ver.tab.perf": "03 pprof Hotspots & Daemon SLA",

    "ver.t1.h1": "Test Suite / Dimension",
    "ver.t1.h2": "Coverage & Verification Harness",
    "ver.t1.h3": "Before → Verified Result",
    "ver.t1.h4": "CI / Repro Entry",
    "ver.d1.n": "8-Arch QEMU Differential Regression",
    "ver.d1.s":
      "Cross-compiles <code>-O2 -static</code> kernels (CRC32, Adler32, 32-case switch, ChaCha20), executes under QEMU, and diffs against <code>reify</code> lifted output.",
    "ver.d2.n": "15-Target Cross-Platform Struct Recovery",
    "ver.d2.s":
      "ELF / PE / Mach-O × x86_64 / i386 / arm64 / armv7 / riscv64 / mips / mipsel / ppc64 / ppc64le / s390x / loong64 struct layouts validated with <code>clang -fsyntax-only</code>.",
    "ver.d3.n": "Stripped Native Pseudo-C + UBSan/ASan",
    "ver.d3.s":
      "19 stripped C benchmarks (narrow stack slots, parallel swap, 24-case jump table, fnptr callbacks, varargs, ChaCha20, JSON, LZ4, XXHash64, 1,000-state CFF) lifted with <code>source --self-contained</code> and checked under <code>clang -O1 -fsanitize=undefined,address</code>.",
    "ver.d4.n": "Jump-Table Recovery & CFG Materialization",
    "ver.d4.s":
      "Multi-arch LowIR jump tables materialized into SSA switch branches while filtering non-indexed IAT/PLT thunks (<code>k05_jumptable24</code> &amp; <code>k05_pe32</code>).",
    "ver.d5.n": "CLI/MCP Parity & Race-Detector Gate",
    "ver.d5.s":
      "27 CLI vs MCP byte-identical JSON parity checks (including <code>disasm</code> paging and <code>output_bytes</code>) plus <code>go test -race</code> across all three repos.",

    "ver.t2.h1": "Module / Sample Class",
    "ver.t2.h2": "Test Coverage & Contract Assertions",
    "ver.t2.h3": "Before → Verified Result",
    "ver.t2.h4": "Regression Test File",
    "ver.j1.n": "JVM Inner Class / Record / Lambda Inlining",
    "ver.j1.s":
      "Resolves binary <code>$</code> via <code>InnerClasses</code> / <code>NestMembers</code> to source <code>.</code> (keeping valid <code>$local</code> identifiers), folds <code>$SwitchMap$</code>, and inlines same-unit member classes.",
    "ver.j2.n": "Crossing Exception-Table Diagnostics",
    "ver.j2.s":
      "Detects strictly crossing ranges <code>a.Start &lt; b.Start &lt; a.End &lt; b.End</code>, emits structured <code>crossing_exception_handlers</code>, degraded source comments, and <code>partial: true</code>.",
    "ver.j3.n": "MR-JAR / Fat-JAR / WAR & Ambiguity Guard",
    "ver.j3.s":
      "JEP 238 <code>META-INF/versions/&lt;N&gt;</code> (<code>--jdk-version</code>), streaming in-memory <code>BOOT-INF/lib</code> &amp; <code>WEB-INF/lib</code> indexing, explicit ambiguous simple-name errors, and hard size caps.",
    "ver.j4.n": "Cross-Arch Stripped Loaders & Attribution",
    "ver.j4.s":
      "Big-endian <code>.eh_frame</code>/build-id, <code>.ARM.exidx</code>, ELFv1 <code>.opd</code>, Mach-O 2-pass <code>__TEXT</code>, DOS16 MZ (<code>[None]→[None,39]</code>), COFF huge <code>.bss</code> (3/3), PE Rich Header (<code>GCC MinGW-W64</code>), and stripped Rust.",
    "ver.j5.n": ".NET ECMA-335 70k+ Method Speedup",
    "ver.j5.s":
      "Preallocated 4-byte Coded Index slices, zero-<code>fmt</code> token formatting, and direct typed JSON output locked byte-identical by <code>TestWS4DirectJSONParity</code>.",

    "ver.t3.h1": "Hotspot / Runtime Metric",
    "ver.t3.h2": "Workload & Optimization Mechanism",
    "ver.t3.h3": "Before",
    "ver.t3.h4": "After / Measured",
    "ver.p1.n": "15k-State Flattened C Render",
    "ver.p1.s":
      "<code>fla_cmptree_15000</code>: lock-free emitter caches, O(1) <code>nameToID</code> eliminating O(N²) <code>declaredType</code>, <code>WithSkipSourceMap</code>, and singleton <code>*CType</code>.",
    "ver.p2.n": "15k-State Heap Allocation Drop",
    "ver.p2.s":
      "<code>buildSourceMap</code> + <code>markSource</code> (132.6 MB → 0 MB) and single-map negative-depth <code>recoveredID</code> (62.6 MB → &lt; 5.5 MB).",
    "ver.p3.n": "Whole-Program Struct Recovery & Inference",
    "ver.p3.s":
      "<code>sqlite3_mega structs</code>: per-function <code>valByID</code> inference cache and non-mutating iterative path-compressing union-find.",
    "ver.p4.n": "CLI 100 ms Cancel Convergence",
    "ver.p4.s":
      "<code>sqlite3_mega --no-cache --timeout 100ms</code> (20 trials, 100% <code>rc=6</code>) with <code>ctx.Err()</code> checkpoints across scan, SSA, and render.",
    "ver.p5.n": "MCP 300-Call Soak & True Cancellation",
    "ver.p5.s":
      "Decoupled async stdio reader/worker, canonical numeric JSON-RPC IDs, live <code>notifications/cancelled</code>, and 6/6 double-run <code>--deterministic</code> SHA-256 match.",
    "ver.repro.title": "Reproduce Core Verification Suites Locally",
    "code.v1": "# 1. Full unit & race suite (including CLI/MCP parity and direct JSON parity gates)",
    "code.v2": "# 2. Cross-architecture QEMU differential suite (8 arches: amd64 386 arm64 arm riscv64 mips64el ppc64le s390x)",
    "code.v3": "# 3. MCP 32-tool stdio smoke + deterministic double-run SHA-256 verification",
    "ver.note":
      "Transparency note: all 66/66 CI gates and 8-arch QEMU differential checks come from public GitHub Actions runs (<code>javajive#46</code>, <code>yaklang#5715</code>, <code>reify#3</code>); 19/19 native UBSan+ASan, 8/8 JVM, and <code>pprof</code> metrics come from deterministic corpus benchmarks with zero hardcoded sample shortcuts. See <a href=\"https://github.com/yaklang/reify/blob/main/CHANGELOG.md\" target=\"_blank\" rel=\"noreferrer\">CHANGELOG.md</a> and <a href=\"https://github.com/yaklang/reify/blob/main/docs/VERIFICATION.md\" target=\"_blank\" rel=\"noreferrer\">docs/VERIFICATION.md</a>.",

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
      "Pure-Go parsing of <code>.class/.jar/.war/.jmod/.apk/.dex</code> with inner-class/Record/Lambda inlining, JEP 238 <code>--jdk-version</code>, Spring Boot/WAR nested JARs, and <code>crossing_exception_handlers</code> diagnostics.",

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
    "lang.java.ok":
      "Pure-Go <code>javajive</code> v1.4+ with zero JDK: same-unit inner-class/Record/Lambda inlining, JEP 238 MR-JAR, <code>BOOT-INF/lib</code> &amp; <code>WEB-INF/lib</code> nested archives, APK/DEX/JMOD, and crossing-EH diagnostics.",
    "lang.java.lim": "Kotlin/Scala emit Java form; heavily obfuscated or preview bytecode above Java 21 degrades or fails closed explicitly.",
    "lang.dotnet.ok":
      "Pure-Go CLI/.NET metadata table parsing (including 70k+ method 4-byte Coded Index assemblies, 502 ms on <code>detect --json</code>) and type/method symbol listing.",
    "lang.dotnet.lim": "Covers metadata triage and symbol enumeration; CIL-to-C# source decompilation is not yet implemented.",
    "lang.cpp.ok": "PE MSVC name cleanup, PE Rich Header / COFF / Mach-O compiler attribution, vtable slot comments <code>/* indirect [v31+0x70] */</code>, and indirect tail-call edges.",
    "lang.cpp.lim": "No full RTTI/exception semantics yet; large C++ methods rely primarily on <code>disasm</code> + <code>table</code> + <code>search</code>.",
    "lang.gr.ok": "Go pclntab, Rust demangling, and stripped Rust detection (runtime imports + bounded .rodata markers) without PE false positives.",
    "lang.gr.lim": "Large-binary end-to-end struct recovery is evolving; stripped Rust function names fall back to scan.",
    "lang.pk.n": "Packed / High-Entropy Encrypted Images",
    "lang.pk.ok": "<code>detect</code> / <code>verify</code> flag <code>packed=true</code> with per-section entropy; sections, imports, strings, and container headers remain safely inspectable.",
    "lang.pk.lim": "No dynamic unpacking; <code>source</code> fails closed on ciphertext with <code>region-not-code</code> / <code>decode-error</code>.",
    "lang.no.ok": "No backend reader yet for Windows PDB files or dynamic scripting languages (PHP / Python / JS).",
    "lang.no.lim": "Explicitly returns <code>unsupported_input</code> (exit code 4) without fabricating output.",

    "env.host.t": "Single-Binary Host Artifacts",
    "env.host.n": "Default builds enable <code>GOEXPERIMENT=dwarf5</code> to read modern external DWARF 5 debuginfo.",
    "env.arch.t": "Target Architectures (13 CPU + JVM + .NET)",
    "env.arch.n": "Highlighted architectures run in per-PR 8-arch QEMU differential CI or JVM/.NET regression gates; the remaining 5 carry dedicated decoders, boundary recovery, and upstream cross-platform tests.",
    "env.fmt.t": "Container Formats",
    "env.fmt.pk": "Packed / Encrypted Images",
    "env.fmt.n": "PE uses native section flags with lazy zero-fill for large COFF <code>.bss</code> sections; unsupported formats explicitly return <code>unsupported_input</code>.",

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
