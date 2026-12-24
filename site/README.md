# reify 静态展示页（`site/`）

本目录是 `github.com/yaklang/reify` 的零构建、零外部 CDN 静态产品展示页，可直接部署到 GitHub Pages、Cloudflare Pages、Netlify 或任意静态文件服务器。

## 页面结构

采用地址边栏分段（`0x0000`–`0x0500`）与浅色纸面 / 深色暗石双主题设计，共 6 个主分区：

- `0x0000` **Hero**：`v0.4.0` 单一静态二进制核心定位、三端一键复制安装条（`CLI` / `MCP` / `Skill`，按 `Windows` / `macOS` / `Linux` 自动切换命令）、5 标签实时输出示例（`disasm` / `source` / `detect` / `java` / `.net`）与 4 项关键特性条。
- `0x0100` **真实样本与 Agent 逆向实测效果**（`#results`）：`/usr/bin/git`、`SkyrimSE.exe`、`ForzaHorizon4.exe` 三类真实样本的自主 Agent 实测卡片（含证据通道构成条），以及 `v0.4.0` 跨体积性能表（含 `46 MiB libnode.so.108`、`23 MiB libz3`、`11 MiB librsvg2` Rust、`15k` 状态平坦化 `fla-15000`、`71k` 方法 `.NET` 与 CIL C# 反编译、`433k` 类 Deflate WAR、WASM 与 Cortex-M 固件）。
- `0x0200` **测试验证、差分评测与可信度证据**（`#verification`）：8 架构 QEMU 差分 CI、`G01`–`G20` 原生语义/重定位/异常表回归、裸固件与 P0/P1/P2 12 类新目标 L0/L1/L2 验证、`.NET` SDK 端到端重编译、`javajive v1.4.1` 379 产物 / 1.60M 类 / 72 真值与 Stage B `-71.7%` RSS 重构及本地一键复现命令。
- `0x0300` **多层反编译输出与字节级溯源**（`#decompile`）：7 标签真实输出工作台（`ASM` / `LowIR` / `SSAIR` / `伪 C 与溯源` / `结构体` / `Java` / `.NET CIL`），如实标注伪 C 使用边界与密文区 `region-not-code` 熔断机制。
- `0x0400` **支持范围与命令体系**（`#capabilities`）：3 标签矩阵，覆盖 `lift` / `search` / `strings` 职责边界、31 条 CLI 命令与 32 个 MCP 工具映射、语言能力（含 `.NET CIL` / `eBPF` / `sBPF` / `WASM` / 裸固件与 P1/P2 嵌入式 DSP）与边界、单文件宿主产物（DWARF 5）、24 注册架构解析器 + JVM + `.NET CIL` 及 10+ 容器/固件格式。
- `0x0500` **三端安装接入与工程文档**（`#install` / `#docs`）：CLI 一键安装（`install.sh` / `install.ps1`）与 DWARF 5 源码构建、MCP Server 接入（stdio 握手与 `--listen` 的 Streamable HTTP JSON/SSE 响应流、GET SSE 及旧 SSE 入口）、814 行 Agent Skill 两步安装与执行纪律、机器可读退出码契约与工程文档入口。

## 本地预览

```bash
python3 -m http.server 8080 --directory site
```

打开 `http://127.0.0.1:8080/`（英文版访问 `http://127.0.0.1:8080/?lang=en` 或点击右上角 `EN` / `中文` 按钮）。

系统默认按浏览器环境识别，也可用 `?os=windows`、`?os=macos` 或 `?os=linux` 预览指定系统；手动切换会保存到 `localStorage`。

## 目录清单

- `index.html` — 语义化 HTML 与内联 SVG 图标集（含中英双语 `data-i18n` / `data-i18n-html` 标注）
- `assets/css/style.css` — 浅/深双主题样式表（零外部字体与 CDN 依赖）
- `assets/js/app.js` — 无损中英双语切换、主题与系统选择持久化、按 Windows / macOS / Linux 切换安装与握手命令、键盘可访问 Tab、一键复制与 Toast 提示
- `assets/img/logo.svg`、`assets/img/favicon.svg` — 品牌图标与站点 Favicon
