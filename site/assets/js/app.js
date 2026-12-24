(() => {
  "use strict";

  const STORAGE_THEME = "reify-site-theme";
  const STORAGE_LANG = "reify-site-lang";
  const STORAGE_OS = "reify-site-os";
  const OS_VALUES = ["windows", "macos", "linux"];

  const zhDict = {
    "common.copied": "已复制",
    "toast.copied": "已复制到剪贴板",
    "toast.failed": "复制失败，请手动复制",
    "hero.hint.cli.windows": "PowerShell 运行 install.ps1 · 自动校验 sha256 并写入用户 PATH",
    "hero.hint.mcp": "通用 add-mcp · 自动写入 Claude Code / Cursor / Codex（32 工具）",
    "hero.hint.skill": "npx skills 只装 814 行手册 · 二进制需先单独安装",
  };

  const enDict = {
    "a11y.skip": "Skip to main content",
    "a11y.navToggle": "Toggle navigation",
    "a11y.tab.heroCmd": "Choose installation method",
    "a11y.tab.heroStage": "Switch live output preview",
    "a11y.tab.verify": "Verification dimensions",
    "a11y.tab.decompile": "Decompilation layers",
    "a11y.tab.support": "Capabilities and command surface",
    "a11y.tab.quickstart": "Installation and integration methods",
    "a11y.os": "Choose operating system",

    "nav.results": "Results",
    "nav.verification": "Verification",
    "nav.decompile": "Decompilation",
    "nav.capabilities": "Capabilities",
    "nav.install": "Install",
    "nav.docs": "Docs",

    "os.label": "OS",
    "os.note": "Commands follow the selected OS",

    "common.copy": "Copy",
    "common.copied": "Copied",
    "toast.copied": "Copied to clipboard",
    "toast.failed": "Copy failed; please copy manually",

    "hero.kicker": "Single Static Binary · Zero External Deps · Native CLI / MCP / Skill",
    "hero.deck": "Binary Reverse-Engineering & Decompilation Framework for AI Agents",
    "hero.lead":
      "Distributed as a single static binary with zero JDK or external disassembler dependencies. Dispatches directly to <code>yaklang/reify</code> (24 native/firmware/VM/embedded &amp; VLIW DSP architectures, 10 loaders), <code>javajive v1.4.1</code> (pure-Go JVM, Java 22–24), and a full <code>.NET</code> CIL-to-C# decompiler — backed by 8-arch QEMU differential CI and L2 recompilation proofs.",
    "hero.hint.cli": "One-line static binary install · DWARF 5 source build below",
    "hero.hint.cli.windows": "PowerShell runs install.ps1 · verifies SHA-256 and updates user PATH",
    "hero.hint.mcp": "Universal add-mcp · configures Claude Code / Cursor / Codex (32 tools)",
    "hero.hint.skill": "npx skills installs the 814-line cookbook only · install binary first",
    "hero.cta1": "Install Guide",
    "hero.cta2": "Verification ↓",
    "hero.plateFoot": "Every answer carries raw bytes, provenance, and coverage status",

    "fact.f1.k": "Distribution",
    "fact.f1.v": "v0.4.0 Single Binary",
    "fact.f1.s": "zero JDK · DWARF 5 · 6 platform builds · 22 corpus reports",
    "fact.f2.k": "Multi-Backend Coverage",
    "fact.f2.v": "24 Arches · JVM · .NET",
    "fact.f2.s": "10 native/firmware/WASM loaders · JAR / WAR / DEX / CIL",
    "fact.f3.k": "Agent Surfaces",
    "fact.f3.s": "CLI/MCP parity gate · async cancel · 814-line Skill",
    "fact.f4.k": "End-to-End Verification",
    "fact.f4.v": "8-Arch QEMU · L2 Proof",
    "fact.f4.s": "19/19 UBSan+ASan · G01–G20 · .NET / P0 / P1 / P2 L2",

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
    "perf.c1": "<code>detect --detail summary</code> · default <code>4096</code>",
    "perf.t8": "<strong>WASM · Cortex-M iHEX · ET_REL</strong> (P0 + Firmware)",
    "perf.r1": "148,674 symbols, 86,328 functions; direct typed JSON (2.15 MB) eliminates 4× DOM round-trips (<code>G01</code>)",
    "perf.r2": "43,862 / 30,816 functions recovered; accurately identifies <code>language=cpp</code> and <code>language=rust</code>",
    "perf.r3": "11.33 MB emitted C; 4.4× faster than v0.1 (6.35 s) and 57% faster than v0.2 (3.37 s) (G02)",
    "perf.r4": "3,923 functions; 87 structs recovered via bounded scan; darwin/arm64 /bin/ls takes 115 ms",
    "perf.r5": "19,682 / 9,761 functions; detects <code>runtime=bun</code> and scans 20.1 MB for <code>xref</code> with <code>coverage.complete</code>",
    "perf.r6": "3,438 classes in 36 ms; 433,189-class nested Deflate WAR with zero silent truncation; javajive v1.4.1 cuts peak RSS 69%–72%",
    "perf.r7": "71,000 methods: 32 ms summary / 49 ms default / 536 ms full; CIL method-body try/finally C# decompile in 23 ms",
    "perf.r8": "WebAssembly Core pseudo-C, Cortex-M vector table, and <code>switch32.o</code> 34/34 <code>.rela.rodata</code> relocations",

    "ver.kicker": "VERIFICATION · DIFFERENTIAL TESTING · CI PROOF",
    "ver.title": "Verification, Differential Testing & Credibility Proof",
    "ver.lede":
      "A trustworthy decompiler must survive compilation, sanitizer execution, and cross-architecture differential checks. v0.4.0 builds on the 8-arch QEMU differential CI with G01–G20 semantic/perf gates, bare-metal firmware + 12 P0/P1/P2 L0/L1/L2 targets, .NET SDK L2 recompilation, and javajive v1.4.1's 379-artifact oracle suite — all reproducible locally.",
    "ver.k1.l": "8-Arch QEMU + P0/P1/P2",
    "ver.k1.s":
      "Per-PR 8-arch QEMU diff CI plus eBPF/sBPF/WASM and 9 P1/P2 embedded & VLIW DSP targets (including parallel-commit L2 execution checks).",
    "ver.k2.l": "Stripped UBSan+ASan & G04–G20",
    "ver.k2.s":
      "Signed div/mod, 128-bit DIV, computed goto, NaN, VLA, cold-split CFG, <code>setjmp</code>, and C++ Itanium EH verified under <code>clang -O1 -fsanitize=undefined,address</code>.",
    "ver.k3.l": "JVM v1.4.1 & .NET CIL L2",
    "ver.k3.s":
      "<code>javajive v1.4.1</code> verified across 379 artifacts / 1.60M classes / 72 runtime oracles (Java 22–24); <code>.NET</code> CIL passes full .NET SDK compile → decompile → recompile L2 execution.",
    "ver.k4.l": "Corpus · Determinism · SLA",
    "ver.k4.s":
      "22 live v0.4.0 reports in data/index.json; 100% double-run SHA-256 determinism; SIGINT cancel converges in 29.7 ms; MCP ping 0.41 ms.",

    "ver.tab.diff": "01 Cross-Arch Diff, Firmware & Semantics",
    "ver.tab.jvm": "02 JVM v1.4.1, .NET CIL & Loaders",
    "ver.tab.perf": "03 Scale Performance & Daemon SLA",

    "ver.t1.h1": "Test Suite / Dimension",
    "ver.t1.h2": "Coverage & Verification Harness",
    "ver.t1.h3": "Before → v0.4.0 Verified",
    "ver.t1.h4": "CI / Repro Entry",
    "ver.d1.n": "8-Arch QEMU Differential Regression",
    "ver.d1.s":
      "Cross-compiles <code>-O2 -static</code> kernels (CRC32, Adler32, 32-case switch, ChaCha20), executes under QEMU, and diffs against <code>reify</code> lifted output.",
    "ver.d2.n": "G04–G12 Native Semantics, Relocs & Cross-ISA",
    "ver.d2.r": "L2 Equiv PASS",
    "ver.d2.s":
      "Negative signed div/mod, shift masking, 128-bit <code>DIV/IDIV</code>, PIC/No-PIE computed goto, SSE2 NaN, VLA/<code>alloca</code>, <code>ET_REL</code> 34/34 + 3/3, Thumb-2 <code>LSB=1</code>, and cross-ISA Linux syscall shims.",
    "ver.d3.n": "G16–G20 CFG, Exception Handling & Simplification",
    "ver.d3.s":
      "Overlapping x86 decoding, <code>.text.unlikely</code> cold-split CFG merging, <code>setjmp/longjmp</code>, C++ Itanium EH (LSDA + RAII destructors), and contiguous stack-store <code>memset/memcpy</code> coalescing.",
    "ver.d4.n": "Bare-Metal Firmware + P0 / P1 / P2 Expansion",
    "ver.d4.r": "24 Arches PASS",
    "ver.d4.s":
      "<code>raw/ihex/srec</code> + Cortex-M vector tables, <code>eBPF/sBPF/WASM</code>, and 9 embedded/VLIW DSP arches (incl. <code>Hexagon</code> &amp; <code>TMS320C6x</code> parallel read-before-write commit L2 proofs).",
    "ver.d5.n": "19 Stripped C UBSan+ASan & CLI/MCP Parity",
    "ver.d5.s":
      "19 stripped C benchmarks via <code>source --self-contained</code> + <code>clang -O1 -fsanitize=undefined,address</code> SHA-256 parity; byte-identical CLI vs 32 MCP tools.",

    "ver.t2.h1": "Module / Sample Class",
    "ver.t2.h2": "Test Coverage & Contract Assertions",
    "ver.t2.h3": "Before → v0.4.0 Verified",
    "ver.t2.h4": "Regression Test File",
    "ver.j1.n": "javajive v1.4.1 Oracles & Stage B RSS Overhaul",
    "ver.j1.r": "379 Artifacts · 1.60M Cls · 72/72",
    "ver.j1.s":
      "Stage B memory overhaul (<code>TwidereX.jar</code> 1,793→508 MB, <code>smarttube.jar</code> 2,073→638 MB), Java 22–24, same-unit inner-class/Record/Lambda inlining, and <code>crossing_exception_handlers</code> diagnostics.",
    "ver.j2.n": "Deflated WAR Budget & BOOT-INF/classes Precedence",
    "ver.j2.r": "Silent trunc → <span class=\"delta-up\">433,189/433,189 (2.21 s)</span>",
    "ver.j2.s":
      "433,189-class nested Deflate WAR indexed with zero silent truncation, <code>BOOT-INF/classes</code> shadowing <code>BOOT-INF/lib/*.jar</code>, JEP 238 <code>--jdk-version</code>, and lazy Fat-JAR / standalone DEX.",
    "ver.j3.n": ".NET CIL Decompilation & SDK Recompile L2",
    "ver.j3.r": "Metadata only → <span class=\"delta-up\">C# L2 Recompile PASS</span>",
    "ver.j3.s":
      "ECMA-335 Tiny/Fat IL decode, evaluation-stack SSA, generics (<code>MethodSpec</code>/<code>MVAR</code>), <code>add.ovf</code> overflow checks, and <code>try/catch/finally</code> verified end-to-end via real .NET SDK compile → decompile → recompile.",
    "ver.j4.n": "10 Loaders · Build-ID · Mach-O Fat Slicing",
    "ver.j4.r": "10 Loaders GREEN",
    "ver.j4.s":
      "Added <code>raw/ihex/srec/wasm</code> (6→10 loaders), <code>.note.gnu.build-id</code> external debuginfo, Mach-O Universal <code>--arch</code> slice selection, big-endian <code>.eh_frame</code>, PE Rich Header, and COFF huge <code>.bss</code>.",
    "ver.j5.n": ".NET 71k-Method Coded Index Fast Path",
    "ver.j5.r": "32 ms summary / 49 ms default",
    "ver.j5.s":
      "Preallocated 4-byte Coded Index slices and direct typed JSON fast path across 71,000 methods (locked byte-identical by <code>TestWS4DirectJSONParity</code>).",

    "ver.t3.h1": "Hotspot / Runtime Metric",
    "ver.t3.h2": "Workload & v0.4.0 Optimization Mechanism",
    "ver.t3.h3": "Prior Baseline",
    "ver.t3.h4": "v0.4.0 Measured",
    "ver.p1.n": "15k-State Flattened C Lift (G02)",
    "ver.p1.r": "1,339–1,447 ms (4.4× faster)",
    "ver.p1.s":
      "<code>fla-15000 --no-cache</code>: dense local slices replacing <code>map[int64]</code>, O(log N) overlap search, reachable call-graph pruning, and lock-free emitter caches.",
    "ver.p2.n": "46 MiB Mega-Binary Detect Streaming (G01)",
    "ver.p2.s":
      "<code>libnode.so.108</code> (148k symbols / 86k functions): aligned 4096 default cap + direct typed JSON output eliminating 4× <code>map[string]any</code> DOM round-trips.",
    "ver.p3.n": "JVM Mega-JAR Stage B Memory Overhaul",
    "ver.p3.r": "508 / 638 MB (-69.2% to -71.7%)",
    "ver.p3.s":
      "<code>javajive v1.4.1</code>: staged SSA release, heap-weighted <code>JarFS</code> cache, zero-leak <code>frontier.high</code>, and deterministic RPO min-heap worklist.",
    "ver.p4.n": "Bounded Whole-Program Struct Recovery",
    "ver.p4.r": "libsqlite3 1.43 s (87 structs) · ls 115 ms",
    "ver.p4.s":
      "<code>libsqlite3</code> (1.4 MiB PIC) &amp; <code>/bin/ls</code> (darwin/arm64): per-function <code>valByID</code> inference cache and non-mutating path-compressing union-find.",
    "ver.p5.n": "Cancel Convergence SLA & MCP Daemon",
    "ver.p5.b": "Baseline cancel P99 164 ms",
    "ver.p5.s":
      "Decoupled async stdio reader/worker + live <code>notifications/cancelled</code>; <code>G15</code> SIGINT cancel convergence and 100% double-run <code>--deterministic</code> SHA-256 parity.",
    "ver.repro.title": "Reproduce Core Verification Suites Locally",
    "code.v1": "# 1. Full unit & race suite (firmware, .NET CIL, P0–P2, CLI/MCP & direct JSON parity gates)",
    "code.v2": "# 2. Cross-architecture QEMU differential suite (8 arches: amd64 386 arm64 arm riscv64 mips64el ppc64le s390x)",
    "code.v3": "# 3. MCP 32-tool stdio smoke + deterministic double-run SHA-256 verification",
    "ver.repro.noteWin":
      "These scripts rely on bash, python3, and /bin/ls; on Windows, run them inside WSL.",
    "ver.note":
      "Transparency note: all <code>v0.4.0</code> verification records come from public commits and GitHub Actions runs (<code>yaklang#5718</code>, <code>javajive v1.4.1</code>, <code>reify#7</code>) plus 22 committed live JSON reports in <code>data/index.json</code>, with zero hardcoded sample shortcuts. See <a href=\"https://github.com/yaklang/reify/blob/main/CHANGELOG.md\" target=\"_blank\" rel=\"noreferrer\">CHANGELOG.md</a> and <a href=\"https://github.com/yaklang/reify/blob/main/docs/VERIFICATION.md\" target=\"_blank\" rel=\"noreferrer\">docs/VERIFICATION.md</a>.",

    "dec.kicker": "MULTI-LAYER REPRESENTATION & PROVENANCE",
    "dec.title": "Multi-Layer Decompilation & Byte-Level Provenance",
    "dec.lede":
      "Inspect all four native layers through <code>lift --mode asm|lowir|ssair|source</code> (<code>disasm</code> and <code>source</code> are mode shorthands), paired with struct recovery, zero-JDK Java decompilation, full .NET CIL-to-C# output, and <code>--sourcemap</code> / <code>trace</code> byte attribution.",
    "wb.tab.source": "04 Pseudo-C & Trace",
    "wb.tab.structs": "05 Structs",
    "wb.asm.foot":
      "Built-in decoders for 24 architectures (13 core CPUs + eBPF/sBPF/WASM + 9 embedded &amp; VLIW DSPs); supports <code>--annotate calls,imports,strings</code>, <code>--annotate-only</code>, <code>--funcs</code> batching, and <code>--lines</code> paging.",
    "wb.lowir.foot":
      "Architecture-neutral machine semantics (1 ms): explicit ABI registers, frame pointers, flags, and stack canary across all 24 registered parsers.",
    "wb.ssair.foot":
      "YakSSA textual IR powering cross-function struct recovery and C rendering; <code>ssamachine</code> side-tables preserve machine memory facts.",
    "wb.source.note":
      "Scope & limits: includes type-grouped declarations, identity folding, signature convergence, PE MSVC name cleanup, and vtable slot comments (<code>/* indirect [v31+0x70] */</code>). For medium/large or stripped variadic functions, cross-check with <code>disasm</code> / <code>trace</code>. Encrypted regions fail closed with <code>region-not-code</code>.",
    "wb.structs.foot":
      "Supports targeted <code>--func</code> / <code>--addr</code> / <code>--callees</code> recovery; whole-image runs cap at 512 functions / 512 KiB with explicit truncation diagnostics.",
    "wb.java.foot":
      "Pure-Go <code>javajive v1.4.1</code> parsing of <code>.class/.jar/.war/.jmod/.apk/.dex</code> with Java 22–24 support, inner-class/Record/Lambda inlining, JEP 238 <code>--jdk-version</code>, <code>BOOT-INF/classes</code> precedence, and crossing-EH diagnostics.",
    "wb.dotnet.foot":
      "Supports ECMA-335 generics (<code>MethodSpec</code>/<code>TypeSpec</code>/<code>MVAR</code>), checked <code>add.ovf</code> overflow, and <code>try/catch/finally</code>; verified end-to-end via real .NET SDK compile → decompile → recompile execution.",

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
    "sup.tab.env": "Hosts · 24 Arches · 10+ Formats",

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
      "Pure-Go <code>javajive v1.4.1</code> with zero JDK: Java 22–24 bytecode, same-unit inner-class/Record/Lambda inlining, JEP 238 MR-JAR, <code>BOOT-INF/classes</code> precedence &amp; 433k-class nested Deflate WARs, APK/DEX/JMOD (379 artifacts / 1.60M classes / 72 runtime oracles).",
    "lang.java.lim": "Kotlin/Scala emit Java form; heavily obfuscated or crossing exception tables emit <code>crossing_exception_handlers</code> and <code>partial: true</code>.",
    "lang.dotnet.ok":
      "Pure-Go ECMA-335 metadata parsing (71k-method 4-byte Coded Index <code>detect</code> in 32 ms summary / 49 ms default) plus full Tiny/Fat IL method-body decoding, generics, <code>add.ovf</code>, and <code>try/catch/finally</code> C# decompilation (.NET SDK L2 verified).",
    "lang.dotnet.lim": "Compiler-generated <code>async/await</code> and <code>yield</code> state machines remain in lowered IL/goto form; mixed-mode native code uses the native backend.",
    "lang.cpp.ok": "Itanium EH (LSDA + landing pads + RAII destructors, G19), <code>ET_REL</code> vtable relocations, PE MSVC name cleanup, PE Rich Header attribution, and vtable slot comments (<code>46 MiB libnode</code> 354 ms, <code>23 MiB libz3</code> 65 ms).",
    "lang.cpp.lim": "Complex templates and large C++ methods still benefit from cross-checking with <code>disasm</code> + <code>table</code> + <code>search</code>.",
    "lang.gr.ok": "Go pclntab (<code>go1.27</code> 62 ms), Rust demangling, and stripped Rust detection (<code>11 MiB librsvg2</code> 336 ms, accurately tagged <code>language=rust</code>, 30,816 functions).",
    "lang.gr.lim": "End-to-end struct recovery on very large Go/Rust binaries continues to mature; stripped names rely on scan and <code>.eh_frame</code>.",
    "lang.vm.ok": "Strictly isolated RFC 9669 <code>eBPF</code> vs Solana <code>sBPF</code> dialects; parses <code>.wasm</code> Core 1.0 operand stack, <code>br_table</code>, <code>call_indirect</code>, and linear memory into pseudo-C (L2 verified).",
    "lang.vm.lim": "WASM extension proposals (SIMD/GC/threads) and unimplemented opcodes emit structured <code>*-unsupported-opcode</code> diagnostics and degrade.",
    "lang.fw.n": "Bare-Metal Firmware · Embedded & VLIW DSP",
    "lang.fw.ok": "Supports <code>raw/ihex/srec</code> + Cortex-M vector tables (<code>--loader</code>/<code>--arch</code>/<code>--base-addr</code>) and 9 P1/P2 targets (incl. <code>Hexagon</code> &amp; <code>TMS320C6x</code> parallel read-before-write commit semantics) with L0/L1/L2 and CLI/MCP parity.",
    "lang.fw.lim": "Raw binaries require explicit <code>--loader raw --arch</code> flags; floating-point/vector DSP extensions expand alongside real samples.",
    "lang.pk.n": "Packed / High-Entropy Encrypted Images",
    "lang.pk.ok": "<code>detect</code> / <code>verify</code> flag <code>packed=true</code> with per-section entropy; sections, imports, strings, and container headers remain safely inspectable.",
    "lang.pk.lim": "No dynamic unpacking; <code>source</code> fails closed on ciphertext with <code>region-not-code</code> / <code>decode-error</code>.",
    "lang.no.n": "PDB / Scripting Languages",
    "lang.no.ok": "No backend reader yet for Windows PDB files or dynamic scripting languages (PHP / Python / JS).",
    "lang.no.lim": "Explicitly returns <code>unsupported_input</code> (exit code 4) without fabricating output.",

    "env.host.t": "Single-Binary Host Artifacts",
    "env.host.n": "Default builds enable <code>GOEXPERIMENT=dwarf5</code> to read modern external DWARF 5 and Build-ID debuginfo; releases ship all 6 platform archives with <code>sha256sums.txt</code>.",
    "env.arch.t": "Target Architectures (24 Parsers + JVM + .NET)",
    "env.arch.n": "v0.4.0 expands registered architecture parsers from 13 to 24 (plus PPC VLE mode), alongside JVM and .NET CIL; highlighted chips run in 8-arch QEMU diff CI or L2 recompile/execution regression gates.",
    "env.fmt.t": "Container & Firmware Formats (10+ Loaders)",
    "env.fmt.pk": "Packed / Encrypted Images",
    "env.fmt.n": "Native/firmware loaders expanded from 6 to 10; raw firmware strictly validates <code>--loader raw --arch</code> flags, and unsupported formats explicitly return <code>unsupported_input</code>.",

    "in.kicker": "QUICKSTART & DOCUMENTATION",
    "in.title": "Install, Integrate & Engineering Docs",
    "in.lede":
      "Drop in a single static binary and wire it into your terminal, MCP client, or any coding assistant supporting Agent Skills.",
    "qs.tab.cli": "1. CLI Single Binary",
    "qs.tab.mcp": "2. MCP Server (32 Tools)",
    "qs.tab.skill": "3. Agent Skill Cookbook",

    "qs.cli.relTitle": "One-Line Release Install (sha256 verified)",
    "qs.cli.relNote": "Detects linux/darwin and amd64/arm64, verifies sha256sums.txt, and installs to ~/.local/bin.",
    "qs.cli.relNoteWin": "Runs install.ps1, detects amd64/arm64, verifies sha256sums.txt, installs to %LOCALAPPDATA%\\reify\\bin, and updates user PATH.",
    "qs.cli.srcTitle": "Build from Source (DWARF 5) & First Run",
    "qs.cli.srcNote": "Requires Go 1.25+, cgo, and PCRE2; warm build takes ~0.6–5 s and bundles all 24 arch parsers, javajive v1.4.1, and the .NET CIL decompiler.",
    "qs.cli.srcNoteWin": "Requires Go 1.25+ and MinGW-w64 GCC (cgo); the single binary bundles all 24 arch parsers, javajive v1.4.1, and the .NET CIL decompiler.",

    "qs.mcp.cliTitle": "Universal One-Line Setup (Claude Code / Cursor / Codex)",
    "qs.mcp.cliNote": "stdio by default; --listen enables /mcp (JSON/SSE response streams and GET SSE) and /sse + /messages (legacy SSE); non-loopback binds require auth.",
    "qs.mcp.jsonTitle": "Standard mcpServers JSON & Call Examples",
    "qs.mcp.jsonNote": "Use an absolute binary path for source builds; failures return <code>isError: true</code> with structured error codes.",

    "qs.sk.instTitle": "Two-Step Setup: Verify Binary + Install SKILL.md",
    "qs.sk.instNote": "Copies <code>skills/reify/SKILL.md</code> only; does not download the binary automatically.",
    "qs.sk.ruleTitle": "Built-In Agent Discipline (23 Recipes)",
    "qs.sk.ruleNote": "Covers problem-to-command routing, output shaping, and empty-result diagnosis.",

    "code.c1": "# Auto-detect platform and install single binary to ~/.local/bin",
    "code.c1w": "# Run install.ps1: detect architecture, verify sha256, and install to %LOCALAPPDATA%\\reify\\bin",
    "code.c2": "# Override version or target directory via env vars:",
    "code.c2w": "# Override version or target directory via environment variables:",
    "code.c3": "# Verify triage, by-value search, multi-layer lift, and byte trace",
    "code.c3w": "# Verify PE triage and struct recovery (sample target: notepad.exe)",
    "code.m1": "# Automatically write client MCP configuration",
    "code.m2": "# Verify stdio handshake (lists all 32 registered tools)",
    "code.m2w": "# Verify stdio handshake in PowerShell (lists all 32 registered tools)",
    "code.m4": "# HTTP transport: Streamable HTTP (/mcp, JSON/SSE responses + GET SSE) and legacy HTTP+SSE (/sse, /messages)",
    "code.m3": "// tools/call examples (identical contract to CLI)",
    "code.s0": "# 0. Confirm reify is on PATH (install the binary first)",
    "code.s1": "# 1. Install the 814-line cookbook across agents",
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
    "doc.d4.d": "814-line problem-to-command reference and 23 forensic recipes",

    "foot.desc":
      "Deterministic binary reverse-engineering and decompilation framework built for AI agents. Single static binary combining yaklang/reify, javajive v1.4.1, and built-in .NET CIL decompilation. MIT License.",
    "foot.note": "Single static binary · zero external deps · pure static showcase",
  };

  let currentLang = "zh";
  let currentOS = "linux";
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
    document.querySelectorAll("[data-i18n-aria]").forEach((el) => {
      const k = el.getAttribute("data-i18n-aria");
      if (k && !(k in zhDict)) zhDict[k] = el.getAttribute("aria-label") || "";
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
    let key = keyMap[target] || "hero.hint.cli";
    if (target === "hero-cli" && currentOS === "windows") {
      key = "hero.hint.cli.windows";
    }
    hint.setAttribute("data-i18n", key);
    hint.textContent = t(key);
  }

  function normalizeOS(os) {
    return OS_VALUES.includes(os) ? os : "linux";
  }

  function detectOS() {
    const nav = window.navigator || {};
    const raw = [
      nav.userAgentData && nav.userAgentData.platform,
      nav.platform,
      nav.userAgent,
    ]
      .filter(Boolean)
      .join(" ");
    if (/win/i.test(raw)) return "windows";
    if (/mac|iphone|ipad|ipod/i.test(raw)) return "macos";
    if (/linux|android|cros/i.test(raw)) return "linux";
    return "linux";
  }

  function applyOS(os, persist = true) {
    currentOS = normalizeOS(os);
    const family = currentOS === "windows" ? "windows" : "unix";
    document.documentElement.setAttribute("data-os", currentOS);
    document.querySelectorAll("[data-os-target]").forEach((btn) => {
      const active = btn.getAttribute("data-os-target") === currentOS;
      btn.classList.toggle("is-active", active);
      btn.setAttribute("aria-pressed", String(active));
    });
    document.querySelectorAll("[data-os-variant]").forEach((el) => {
      el.hidden = el.getAttribute("data-os-variant") !== family;
    });
    updateHeroHint();
    if (persist) {
      try {
        localStorage.setItem(STORAGE_OS, currentOS);
      } catch (_) {}
    }
  }

  function initOS() {
    const params = new URLSearchParams(window.location.search);
    const queryOS = params.get("os");
    let saved = null;
    try {
      saved = localStorage.getItem(STORAGE_OS);
    } catch (_) {}
    const initial = OS_VALUES.includes(queryOS)
      ? queryOS
      : OS_VALUES.includes(saved)
        ? saved
        : detectOS();
    applyOS(initial, false);
    document.querySelectorAll("[data-os-target]").forEach((btn) => {
      btn.addEventListener("click", () => {
        applyOS(btn.getAttribute("data-os-target"), true);
      });
    });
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
    document.querySelectorAll("[data-i18n-aria]").forEach((el) => {
      const key = el.getAttribute("data-i18n-aria");
      const val = t(key);
      if (val) el.setAttribute("aria-label", val);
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

  function visibleCopyText(target) {
    const clone = target.cloneNode(true);
    clone.querySelectorAll("[hidden]").forEach((el) => el.remove());
    return (clone.textContent || "").trim();
  }

  function initCopyButtons() {
    document.querySelectorAll("[data-copy]").forEach((btn) => {
      btn.addEventListener("click", async () => {
        const id = btn.getAttribute("data-copy");
        const target = id ? document.getElementById(id) : null;
        if (!target) return;
        const text = visibleCopyText(target);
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
    const header = document.querySelector("[data-header]");
    const toggle = document.querySelector("[data-nav-toggle]");
    const nav = document.getElementById("mast-nav");
    if (!header || !toggle || !nav) return;

    function setOpen(open) {
      header.classList.toggle("is-open", open);
      nav.classList.toggle("is-open", open);
      toggle.setAttribute("aria-expanded", String(open));
    }

    toggle.addEventListener("click", () => {
      setOpen(!header.classList.contains("is-open"));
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
    initOS();
    initCopyButtons();
    initMobileNav();
  });
})();
