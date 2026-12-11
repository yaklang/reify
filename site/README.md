# reify 静态展示页（`site/`）

本目录是 `github.com/yaklang/reify` 的零构建、零外部 CDN 静态产品展示页，可直接部署到 GitHub Pages、Cloudflare Pages、Netlify 或任意静态文件服务器。

## 页面结构

采用地址边栏分段（`0x0000`–`0x0400`）与浅色纸面 / 深色暗石双主题设计，共 5 个主分区：

- `0x0000` **Hero**：单一静态二进制核心定位、三端一键复制安装条（`CLI` / `MCP` / `Skill`）、4 标签实时输出示例（`disasm` / `source` / `detect` / `java`）与 4 项关键特性条。
- `0x0100` **真实样本与 Agent 逆向实测效果**（`#results`）：`/usr/bin/git`、`SkyrimSE.exe`、`ForzaHorizon4.exe` 三类真实样本的自主 Agent 实测卡片（含证据通道构成条），以及跨体积性能表（`/bin/ls`、`v8.dll`、`sunshine`、`opencode`、`jd-gui.jar` / `tools.jar`）。
- `0x0200` **多层反编译输出与字节级溯源**（`#decompile`）：6 标签真实输出工作台（`ASM` / `LowIR` / `SSAIR` / `伪 C 与溯源` / `结构体` / `Java`），如实标注伪 C 使用边界与密文区 `region-not-code` 熔断机制。
- `0x0300` **支持范围与命令体系**（`#capabilities`）：3 标签矩阵，覆盖 `lift` / `search` / `strings` 职责边界、31 条 CLI 命令与 32 个 MCP 工具映射、语言能力与边界、单文件宿主产物（DWARF 5）、13 CPU + JVM 架构及文件容器格式。
- `0x0400` **三端安装接入与工程文档**（`#install` / `#docs`）：CLI 一键安装与 DWARF 5 源码构建、MCP Server 接入与 `stdio` 握手自检、813 行 Agent Skill 两步安装与执行纪律、机器可读退出码契约与工程文档入口。

## 本地预览

```bash
python3 -m http.server 8080 --directory site
```

打开 `http://127.0.0.1:8080/`（英文版访问 `http://127.0.0.1:8080/?lang=en` 或点击右上角 `EN` / `中文` 按钮）。

## 目录清单

- `index.html` — 语义化 HTML 与内联 SVG 图标集（含中英双语 `data-i18n` / `data-i18n-html` 标注）
- `assets/css/style.css` — 浅/深双主题样式表（零外部字体与 CDN 依赖）
- `assets/js/app.js` — 无损中英双语切换、主题持久化、键盘可访问 Tab、一键复制与 Toast 提示
- `assets/img/logo.svg`、`assets/img/favicon.svg` — 品牌图标与站点 Favicon
