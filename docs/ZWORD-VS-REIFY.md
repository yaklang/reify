# zword vs reify：效率与正确性对比

测量日期：2026-12-10（Asia/Shanghai）。同一台机器、同一批文件、同一组问题。
本文只记录实测，不修改 reify 代码。

## 0. 结论

- 冷启动与内存：zword 全面领先。最轻的首答（`inspect`）中位数 2–21 ms、峰值 RSS 9.5–9.8 MiB；reify 最轻的 `sections` 是 14.5 ms–4.12 s、41–90 MiB。node 上相差 196 倍。
- 全量反编译：5 个完成样本上 zword 领先 18–95 倍（ls 18.2x、curl 52.7x、tmux 95.1x、git 62.0x、ffmpeg 81.2x）。node 上 reify 1700 s 未完成，zword 184 s 完成，至少 9.2x。
- 单函数反编译：中位数两者接近，长尾差距极大。reify 的 `source --func` 在 ls main 上 26 s、curl main 上 491 s、ffmpeg 0x11830 上超过 600 s；tmux 和 ffmpeg 的 main 在 5 s 内直接栈溢出（`fatal error: stack overflow`，rc=2，RSS 1.1 GiB）。同样函数 zword 是 0.06–0.22 s。
- 函数枚举：reify 更快。因为 zword 把 CLI 回复限制在 128 条/页，枚举 72,267 个候选要 565 次进程调用；reify 一次输出 68,804 条。RSS 仍是 zword 更低。
- 字符串全量：5 个 ≤5 MB 样本上 reify 快 1.2–2.5 倍；node 上 zword 快 1.2 倍且 RSS 低 24.8 倍（1,037.6 MiB vs 41.9 MiB）。
- 正确性：20 个 git 函数里两边都只有 7 个能过 `gcc -fsyntax-only`；reify 独有 1 个，zword 独有 1 个，11 个两边都失败。失败原因不同：reify 是 libc 原型冲突和指针算术，zword 是未声明局部变量和 `?` 表达式。
- 边界与 xref：ls/git 函数起点 Jaccard 0.994/0.998；10 个 xref 地址里 6 个命中数完全一致，4 个地址 zword 多 1 条（`_start` 里把函数地址当立即数写入的数据流）。
- 存储：zword 全量反编译后落盘 0.7–186 MB；reify 无 store（0 B），每次调用重新加载镜像。

## 1. 环境与口径

| 项 | 值 |
| --- | --- |
| CPU | AMD Ryzen 9 5950X，16 核 / 32 线程，powersave governor |
| 内核 | 7.3.6-arch1-2 |
| 内存 | 31 GiB |
| 磁盘 | `/mnt/data` SATA ext4；`/mnt/work` NVMe ext4 |
| reify | `/home/wlz/Developer/work/reify/bin/reify`，`reify 0.1.0 commit a15d9674d726c288e98d642d7e353aa48961fed1`，built 2026-12-09T15:43:20Z |
| zword | `/mnt/work/cache/zword-target/release/zword`，`zword 0.2.0 commit a83dfd13db64`，release build |
| gcc | 16.2.1 |
| 采样 | 每指标 3 次取中位；少数高成本用例降为 1 次，逐项标注 |

- 每个测量都是一次新进程。wall 由父进程单调时钟测量；user/sys/峰值 RSS 来自 `wait4(2)` 的 `rusage`。
- RSS 用 1.5 MiB 的 C 启动器 `runmeas` 采集。直接用大 Python 进程 fork 会把父进程页计入 `ru_maxrss`，首轮数据因此作废，已重跑。
- 未清页缓存（无 root）。本文的“冷”指新进程 + 空 store，不指冷页缓存。
- 全量反编译的 reify 数字来自 yaklang 引擎的 `LiftStream`（`harness/decomp-all`），因为 reify CLI 没有批量反编译命令。这是引擎吞吐，不是 CLI 成本；CLI 单函数成本见 §2.4。
- 主机同时有其它 pi/htop 进程，load average 1–8（32 线程）。重复运行稳定（ls 全量 11.94/11.98/12.07 s），未发现系统性漂移。
- 采样文件的 sha256 在 `samples.sha256`，六个文件：ls、curl、tmux、git、ffmpeg、node。

### 1.1 二进制快照说明

bench 开始时 `bin/reify` 是 commit `a15d967` 的构建。2026-12-10 03:32:50，另一个进程把该路径替换成 commit `e752778` 的新构建。03:32 之前的所有测量使用 `a15d967`。正确性批次跨过替换点，最后两个函数的 `--data external` 重试可能使用新二进制。批次按整体记录；替换前后的单独差异未确认。

zword 构建于 2026-12-10 00:31，commit `a83dfd1`（v0.2.0 加发布流程提交）。

## 2. 效率对比

### 2.1 冷启动到第一条答案

问题相同：“这个文件的布局是什么”。reify 用最轻的 `sections`，zword 用最轻的 `inspect`。

| 文件 | reify sections | zword inspect | 倍数（reify/zword） | RSS reify / zword |
|---|---:|---:|---:|---:|
| ls | 14.5 ms | 2 ms | 7.3x | 41.0 / 9.5 MiB |
| curl | 18.6 ms | 2 ms | 9.3x | 49.7 / 9.6 MiB |
| tmux | 107 ms | 19 ms | 5.6x | 53.8 / 9.8 MiB |
| git | 74 ms | 19 ms | 3.9x | 53.4 / 9.6 MiB |
| ffmpeg | 21 ms | 4 ms | 5.2x | 49.6 / 9.5 MiB |
| node | 4,118 ms | 21 ms | 196x | 89.5 / 9.6 MiB |

reify 更深的 `detect`（含符号与函数枚举）中位数：ls 27 ms、curl 29 ms、tmux 163 ms、git 340 ms、ffmpeg 45 ms、node 5,990 ms；RSS 41.5–118.7 MiB。zword `inspect` 不做符号和函数枚举，所以这一行不是同深度比较，列出仅用于说明首次加载成本。

命令：

```sh
reify sections /usr/bin/node --json
zword inspect /usr/bin/node
```

### 2.2 全量函数枚举

| 文件 | reify `functions --limit -1` | 数量 | zword `sweep-prepare` + `sweep-page` | 数量 | 倍数 |
|---|---:|---:|---:|---:|---:|
| ls | 23 ms | 340 | 58 ms | 338 | 0.4x |
| curl | 31 ms | 171 | 50 ms | 170 | 0.6x |
| tmux | 165 ms | 1,659 | 181 ms | 1,656 | 0.9x |
| git | 272 ms | 5,971 | 527 ms | 5,957 | 0.5x |
| ffmpeg | 37 ms | 306 | 60 ms | 304 | 0.6x |
| node | 6,411 ms | 68,804 | 6,020 ms | 72,267 | 1.1x |

RSS：reify 46.6–235.1 MiB；zword 19.6–78.8 MiB。node 上 zword 低 3.0 倍。

zword 的 128 条/页上限让 node 枚举需要 565 次进程调用；这是它在这项指标上不占优的原因。reify 一次输出 68,804 条（19.9 MB JSON）。

```sh
reify functions /usr/bin/git --limit -1 --json
zword sweep-prepare /usr/bin/git --store S
zword sweep-page <binary-id> <sweep-id> --store S --offset 0 --limit 128
```

### 2.3 全量反编译（workers=1）

reify：引擎 `LiftStream`，`ModeSource`，`workers=1`，输出 C 文本。
zword：`sweep-export --workers 1`，输出 TSV（第 3 列是 base64 伪代码）。

| 文件 | reify wall | zword wall | 倍数 | reify 函数 | zword 行 | reify 峰值 RSS | zword 峰值 RSS |
|---|---:|---:|---:|---:|---:|---:|---:|
| ls | 11.98 s | 0.66 s | 18.2x | 340 | 338 | 152.9 MiB | 34.5 MiB |
| curl | 27.40 s | 0.52 s | 52.7x | 171 | 170 | 181.3 MiB | 34.3 MiB |
| tmux | 484.88 s | 5.10 s | 95.1x | 1,659 | 1,656 | 226.9 MiB | 43.4 MiB |
| git | 1,445.84 s | 23.31 s | 62.0x | 5,971 | 5,957 | 234.6 MiB | 56.3 MiB |
| ffmpeg | 95.86 s | 1.18 s | 81.2x | 306 | 304 | 197.8 MiB | 38.8 MiB |
| node | >1,700 s 未完成 | 184.27 s | ≥9.2x | — | 72,267 | 314.8 MiB | 178.5 MiB |

- git 的 reify 行是 1 次运行（24 分钟）；ls/curl/ffmpeg 是 3 次中位；tmux 1 次；node 1 次，1700 s 内部 deadline 到期，rc=1，输出 0 字节（未完成）。
- node 的 zword 行是 1 次运行（184 s），72,267 行中 complete 62,271、partial 9,996。
- zword 的 complete/partial 分布：ls 319/19、curl 112/58、tmux 1,563/93、git 5,748/209、ffmpeg 268/36、node 62,271/9,996。reify 不给每函数状态，只给函数总数。
- workers=8 对照（ffmpeg）：reify 52.17 s、381.2 MiB；zword 0.22 s、78.1 MiB。倍数 237x。reify 的并行只提速 1.8 倍，RSS 翻倍；zword 提速 5.4 倍。

```sh
# reify：CLI 无批量命令，用引擎 harness
harness/decomp-all-bin -o ffmpeg.c -workers 1 --timeout 1800s /usr/bin/ffmpeg
# zword
zword sweep-export /usr/bin/ffmpeg --output ffmpeg.tsv --store S --workers 1
```

### 2.4 单函数反编译

每个文件取 5–11 个函数地址（含 main 与按大小分层的样本）。表中是“每个地址 3 次中位”的再汇总；wall >5 s 的慢例只跑 1 次，按 1 次记录。

| 文件 | reify 中位 | reify p95 | reify 最大 | zword 中位 | zword p95 | zword 最大 | RSS reify/zword |
|---|---:|---:|---:|---:|---:|---:|---:|
| ls | 21 ms | 16.94 s | 26.04 s | 25 ms | 103 ms | 117 ms | 48.3 / 27.9 MiB |
| curl | 43 ms | 319.4 s | 491.3 s | 28 ms | 106 ms | 147 ms | 50.3 / 28.1 MiB |
| tmux | 163 ms | 96.96 s | 146.5 s | 124 ms | 208 ms | 218 ms | 64.2 / 32.5 MiB |
| git | 165 ms | 200 ms | 210 ms | 292 ms | 327 ms | 331 ms | 73.7 / 44.1 MiB |
| ffmpeg | 40 ms | 451.2 s | 600.0 s（超时） | 36 ms | 135 ms | 152 ms | 53.2 / 28.8 MiB |
| node | 5.10 s | 5.47 s | 5.50 s | 1.328 s | 2.375 s | 2.377 s | 230.1 / 148.7 MiB |

关键长尾（同一地址、同一文件）：

| 地址 | reify | zword | 倍数 | reify 输出 | zword 输出 |
|---|---:|---:|---:|---:|---:|
| ls `main` 0x3580 (8,347 B) | 26.04 s | 0.117 s | 223x | 556,503 B | 45,796 B |
| curl `main` 0x3040 (9,272 B) | 491.3 s | 0.147 s | 3,342x | 883,299 B | 104,409 B |
| ffmpeg 0x11830 (7,731 B) | >600 s（3 次全部被杀） | 0.064 s | >9,375x | — | 71,719 B |
| tmux 0x33360 (5,586 B) | 1.38 s | 0.189 s | 7.3x | 2,323,908 B | 51,029 B |
| tmux `main` 0x5190 (8,622 B) | 4.8–5.1 s 后栈溢出 rc=2 | 0.218 s | 崩溃 | — | 50,855 B |
| ffmpeg `main` 0x9600 (13,445 B) | 4.4–5.3 s 后栈溢出 rc=2 | 0.134 s | 崩溃 | — | 137,005 B |

- reify 的异常不随函数大小单调：ls 0x18860 有 6,656 B，只用 33 ms；ls main 8,347 B 却要 26 s。
- reify 在 tmux main 与 ffmpeg main 上峰值 RSS 1,093/1,104 MiB，随后 `fatal error: stack overflow`。这不是“慢”，是崩溃；详见 §4.7。
- 6 个 `main` 里，reify 正常返回 4 个（ls/curl/git/node），栈溢出 2 个（tmux/ffmpeg）。zword 6 个全部正常。
- zword 在 5 个样本上中位 25–292 ms；node 因每次要打开 56 MB 镜像与 148 MiB 索引，中位 1.33 s。
- git 上 reify 更快（165 ms vs 292 ms），因为 zword 每次冷 store 都要重新导入 4.9 MB 镜像。

```sh
reify source /usr/bin/curl --address 0x3040 --size 9272 --json
zword decompile /usr/bin/curl 0x3040 --text --store S --max-bytes 1048576
```

### 2.5 字符串与引用查询

全量字符串（reify 一次输出；zword 256 条/页）：

| 文件 | reify wall | zword wall | 倍数 | reify 条数 | zword 条数 | RSS reify/zword |
|---|---:|---:|---:|---:|---:|---:|
| ls | 27 ms | 48 ms | 0.6x | 1,202 | 1,161 | 46.6 / 15.4 MiB |
| curl | 35 ms | 73 ms | 0.5x | 1,929 | 1,963 | 51.6 / 15.4 MiB |
| tmux | 214 ms | 283 ms | 0.8x | 9,674 | 9,543 | 73.3 / 17.9 MiB |
| git | 378 ms | 834 ms | 0.5x | 28,964 | 27,789 | 140.6 / 18.6 MiB |
| ffmpeg | 72 ms | 160 ms | 0.4x | 5,568 | 5,144 | 63.3 / 16.0 MiB |
| node | 9,087 ms | 7,340 ms | 1.2x | 368,235 | 232,444 | 1,037.6 / 41.9 MiB |

单字符串查询（每个文件一个 needle）：

| 文件 | needle | reify | zword | 倍数 | 命中 reify/zword |
|---|---|---|---:|---:|---:|
| ls | `coreutils` | 15 ms | 6 ms | 2.5x | 6 / 5 |
| curl | `libcurl` | 19 ms | 6 ms | 3.2x | 13 / 13 |
| tmux | `tmux` | 103 ms | 6 ms | 17.2x | 28 / 22 |
| git | `git` | 91 ms | 8 ms | 11.4x | 1,306 / 1,173 |
| ffmpeg | `ffmpeg` | 23 ms | 6 ms | 3.8x | 21 / 18 |
| node | `node` | 4,235 ms | 31 ms | 136.6x | 12,038 / 9,383 |

reify 统计的是匹配的常量记录，zword 统计的是字符串索引行；统计口径不同，不是同一集合。

### 2.6 xref

对每个文件的 `main` 起始地址查引用：

| 文件 | reify wall | zword wall | 倍数 | reify 命中 | zword 命中 | RSS reify/zword |
|---|---:|---:|---:|---:|---:|---:|
| ls | 41 ms | 33 ms | 1.2x | 0 | 1 | 48.4 / 20.9 MiB |
| curl | 50 ms | 31 ms | 1.6x | 0 | 1 | 48.9 / 21.1 MiB |
| tmux | 341 ms | 84 ms | 4.1x | 0 | 1 | 70.7 / 23.4 MiB |
| git | 919 ms | 267 ms | 3.4x | 0 | 1 | 151.4 / 33.8 MiB |
| ffmpeg | 111 ms | 41 ms | 2.7x | 0 | 1 | 52.5 / 21.1 MiB |
| node | 15,320 ms | 2,471 ms | 6.2x | 0 | 1 | 1,084.7 / 135.5 MiB |

zword 的 1 条命中都是 `_start` 里把函数地址写进寄存器再传给 `__libc_start_main` 的那条数据地址。reify 的 `insn` 源只认直接调用/跳转/lea，不认“立即数等于已映射地址”，所以是 0。

同地址命中数对照（10 个）：

| 地址 | reify | zword |
|---|---:|---:|
| ls 0x15870 | 4 | 4 |
| ls 0x3040 | 1 | 1 |
| ls 0x1ef38 | 17 | 17 |
| ls 0x3580（main） | 0 | 1 |
| ls 0x9850 | 1 | 1 |
| git 0x9f30（main） | 0 | 1 |
| git 0xe87c0 | 0 | 1 |
| git 0x35fbc0 | 88 | 88 |
| git 0x2701a0 | 2 | 2 |
| git 0x304280 | 0 | 1 |

### 2.7 存储占用与输出体积

全量反编译后 zword store 大小（`sweep-export` 的 `--store`）：

| 文件 | zword store | zword TSV | TSV 内解码后伪代码 | reify C 文件 | reify store |
|---|---:|---:|---:|---:|---:|
| ls | 710,713 B | 1,225,719 B | 760,412 B | 661,400 B | 0 |
| curl | 737,533 B | 1,257,896 B | 863,067 B | 1,218,801 B | 0 |
| tmux | 6,146,884 B | 11,448,464 B | 7,783,245 B | 9,700,133 B | 0 |
| git | 21,918,513 B | 40,130,466 B | 27,241,720 B | 40,465,072 B | 0 |
| ffmpeg | 1,712,128 B | 3,352,393 B | 2,368,986 B | 3,252,710 B | 0 |
| node | 186,232,386 B | 356,778,897 B | 233,985,554 B | —（超时） | 0 |

- 输出体积：ls reify 小 13%；curl/tmux/git/ffmpeg reify 大 25–49%，因为 C 文本内联了数据段（见 §4.5）。
- reify 没有 store。每次调用重新打开镜像、重新发现边界；这是首答、xref、单函数指标落后的共同原因。

## 3. 正确性对比

样本：`/usr/bin/git` 的 20 个函数起点（1 个 main、3 个含字符串引用、其余按大小分层）。3 个 reify 调用在 180 s 超时，计为失败。

### 3.1 `gcc -fsyntax-only`

口径：两边都加最小前置声明。zword 需要 7 行（`uint8_t`、`uint128_t`、`__jump_indirect`）；reify 自带头文件，不加。编译参数 `gcc -fsyntax-only -w -std=gnu89`，允许隐式函数声明。

| 结果 | 数量 |
|---|---:|
| 两边都通过 | 7 |
| 仅 reify 通过 | 1（0x2701a0，240 B） |
| 仅 zword 通过 | 1（0x268f70，96 B） |
| 两边都失败 | 11 |
| reify 超时（180 s） | 3（0x102d20、0x459a0、0xba8f0） |

| 地址 | 大小 | reify | reify 外部数据 | zword | reify 错误数 | zword 错误数 |
|---|---:|---|---|---|---:|---:|
| 0x9f30 | 115 B | 通过 | 通过 | 通过 | 0 | 0 |
| 0x102d20 | 22,188 B | 超时 | 失败 | 失败 | — | 6 |
| 0xfeaf0 | 2,147 B | 失败 | 失败 | 失败 | 25 | 14 |
| 0x369aa0 | 1,166 B | 失败 | 失败 | 失败 | 16 | 2 |
| 0x25d200 | 813 B | 失败 | 失败 | 失败 | 42 | 1 |
| 0x17f500 | 589 B | 失败 | 失败 | 失败 | 2 | 1 |
| 0x25c470 | 461 B | 失败 | 失败 | 失败 | 166 | 3 |
| 0x2cd910 | 363 B | 失败 | 失败 | 失败 | 2 | 1 |
| 0x23f2a0 | 292 B | 失败 | 失败 | 失败 | 5 | 2 |
| 0x2701a0 | 240 B | 通过 | 通过 | 失败 | 0 | 7 |
| 0x1f2b60 | 197 B | 失败 | 失败 | 失败 | 1 | 1 |
| 0xe87c0 | 165 B | 通过 | 通过 | 通过 | 0 | 0 |
| 0x35fbc0 | 130 B | 通过 | 通过 | 通过 | 0 | 0 |
| 0x268f70 | 96 B | 失败 | 失败 | 通过 | 1 | 0 |
| 0x304280 | 50 B | 通过 | 通过 | 通过 | 0 | 0 |
| 0x70a1 | 32 B | 通过 | 通过 | 通过 | 0 | 0 |
| 0x2f9e80 | 7 B | 通过 | 通过 | 通过 | 0 | 0 |
| 0x3c71f0 | 5 B | 通过 | 通过 | 通过 | 0 | 0 |
| 0x459a0 | 17,582 B | 超时 | 失败 | 失败 | — | 12 |
| 0xba8f0 | 17,054 B | 超时 | 失败 | 失败 | — | 5 |

典型错误：

- reify：`conflicting types for 'strdup'`、`invalid operands to binary - (have 'uint64_t' and 'uint8_t *')`、`aggregate value used where an integer was expected`。
- zword：`'rsp' undeclared`、`'g_4bdc08' undeclared`、`expected expression before '?' token`。

输出体积（同一 20 函数）：

| 口径 | reify 默认（内联数据） | reify `--data external` | zword |
|---|---:|---:|---:|
| 中位字节数 | 3,333,518 | 11,344 | 2,069 |
| 最大字节数 | 3,334,532 | 917,287 | 117,754 |

reify 默认把整个数据段内联进每个函数的 C，中位 3.33 MB；`--data external` 降到 11.3 KB（294 倍）；reify 自身编译通过数仍为 8/20。

### 3.2 结构体恢复

| 工具 | 口径 | 结果 |
|---|---|---|
| reify | `reify structs /usr/bin/ls --json` | 26 个结构，148 个字段 |
| reify | `reify structs /usr/bin/git --json` | 0 个结构 |
| zword | 20 个 git 函数的伪 C 中 `struct s_<addr>_<n>` | 29 个结构，115 个字段，字段偏移由 `pad_N` 显式给出 |

zword 的结构是“函数内推断 + 显式填充”，每个函数单独生成；reify 的 `structs` 是跨函数 SSA 事实聚合，ls 有结果、git 没有。两者不是同一集合，不能只看数量。可比的点：zword 在 20 个函数里给出了 29 个带偏移的结构；reify 对 git 一个都没给，对 ls 给了 26 个。

### 3.3 函数边界

| 文件 | reify | zword | 共同起点 | reify 独有 | zword 独有 | Jaccard |
|---|---:|---:|---:|---:|---:|---:|
| ls | 340 | 338 | 338 | 2 | 0 | 0.9941 |
| git | 5,971 | 5,957 | 5,957 | 14 | 0 | 0.9977 |
| node | 68,804 | 72,267 | 68,564 | 240 | 3,703 | 0.9456 |

ls/git 上 zword 的起点是 reify 的子集；差异是 reify 多了 2/14 个扫描边界。node 上 zword 多 3,703 个（5.1%），reify 少 240 个，Jaccard 0.946。

### 3.4 谁在哪些维度更强

| 维度 | 更强 | 依据 |
|---|---|---|
| 冷启动、内存 | zword | 首答 196x、首答 RSS 4.3–9.4x；strings 最高 24.8x |
| 全量反编译吞吐 | zword | 18–95x；node 完成 vs 超时 |
| 单函数最坏延迟 | zword | reify 26–600 s，且 2/6 main 栈溢出；zword <0.34 s |
| 函数枚举 | reify | 5/6 样本更快，无分页进程开销 |
| 字符串全量 | reify（≤5 MB）/ zword（56 MB） | 0.4–0.8x；node 1.2x 且 RSS 24.8x |
| 单字符串查询 | zword | 2.5–136.6x |
| xref 查询 | zword | 1.2–6.2x，且多认立即数地址 |
| 函数边界覆盖 | 平手（ls/git）；zword（node） | Jaccard 0.994/0.998/0.946 |
| 结构体恢复 | 各有胜负 | ls reify 26/148；git zword 29/115，reify 0 |
| 伪 C 可编译率 | 平手 | 各 8/20；失败原因不同 |
| 输出体积 | 平手 | ls reify 小 13%；其余 reify 大 25–49%；外部数据后 reify 更小 |
| 持久化与断点续跑 | zword | 0.7–186 MB store，可按 artifact ID 回读 |
| CLI/MCP 同一定义 | reify | 一个 service 路径，等价性测试约束 |

## 4. 观察与解释

### 4.1 reify 的单函数路径与批量路径不是同一成本模型

- ls：单函数 `source --func main` 26.0 s；引擎批量反编译全部 340 个函数 11.98 s。
- curl：单函数 main 491.3 s；批量全部 171 个函数 27.40 s。
- ffmpeg：单函数 0x11830 >600 s；批量全部 306 个函数 95.86 s。

批量路径用 `LiftStream` 的 compile unit；单函数路径是另一条 SSA 管线。`sourceBudget` 在渲染前对每个函数再调一次 `DisassembleBatch` 计数（`source_limits.go:52`），是明确的二次成本；pass-1 与它的占比需要 profile 确认。以后者成本回答“一个函数”，是最值得修的性能缺陷。

### 4.2 zword 的分页是双刃剑

- 回复上限：`functions` 128 条/页、`strings`/`xrefs` 256 条/页。
- 好处：单次回复有界，内存低。
- 坏处：全量枚举变成数百次进程调用。node 枚举 565 页，6.02 s，其中大部分是进程与 store 打开成本。

### 4.3 reify 的首答成本来自“整镜像加载 + 索引”

`reify sections /usr/bin/node` 4.12 s、89.5 MiB，只为一个布局答案。zword `inspect` 21 ms、9.6 MiB。reify 的加载器先物化镜像、符号和函数索引，再回答。`docs/BENCH-vs-SHELL.md` 的“Load only the requested sections”仍未落地。

### 4.4 字符串内存

reify `strings /usr/bin/node --limit -1 --json` 构造 108 MB JSON，峰值 1,037.6 MiB；zword 分页输出 232,444 条，峰值 41.9 MiB。reify 需要流式编码或分页。

### 4.5 伪 C 的数据内联

reify 默认把数据段作为 `__reify_data_N` 数组内联到每个函数。git main 的 C 是 3,334,532 B，其中代码只有几百字节；`--data external` 后 5,974 B。内联还引入指针算术错误（`uint8_t *` 与 `uint64_t` 相加），是编译失败的主要原因之一。

### 4.6 xref 模型差异

reify 认：直接调用、跳转、条件分支、relocation、GOT/PLT、数据指针。
zword 额外认：立即数等于已映射地址（`mov reg, 0x3580`）。所以 main 地址上 zword 有 1 条，reify 有 0 条；10 个对照地址里其余 6 个完全一致。

### 4.7 `source` 在 tmux/ffmpeg main 上栈溢出

复现（当前 e752778 构建仍复现）：

```sh
reify source /usr/bin/tmux --address 0x5190 --size 8622
# fatal error: stack overflow
# goroutine 1 ... csource.(*ssaEmitter).resolveMember
#   .../ssa2source/csource/emit_ssa.go:2528 -> :2533 -> :2566 -> ...
# rc=2, 峰值 RSS 约 1.09 GiB
```

`resolveMember` 在成员链上递归，遇到自引用/循环指针类型时没有 visited 集，递归到 Go 的 1 GB 栈上限。同一路径在 a15d967 与 e752778 都能触发；ffmpeg 的 `main` 0x9600 同样复现。这是最高优先级的缺陷，应排在所有性能优化之前。

## 5. 复现

完整脚本与原始数据：

- `/mnt/data/scan-outputs/zword-vs-reify-20261210-0030/`
  - `harness/bench.py`：效率测量
  - `harness/correctness.py`：20 函数编译与边界
  - `harness/runmeas.c`：RSS 启动器
  - `harness/decomp-all/`：reify 引擎批量入口
  - `raw/results.tsv`：全部 519 行原始测量
  - `raw/medians.json`：中位数汇总
  - `raw/correctness/syntax.json`：20 函数逐项结果
  - `raw/correctness/boundaries.json`：边界交集
  - `samples.sha256`：样本哈希

仓库内副本：`tmp/bench/`（`cmds.tsv`、`results.tsv`、`medians.json`、`syntax.json`、`boundaries.json`）。



## 附录 A. 输出片段

`zword find-function /usr/bin/ls main`（15 ms）：

```json
{"binary_id":"8dbd8e61...","match":"exact","matches":[{"address":"0x3580",
 "confidence":"unwind_table","decompilable":true,"kind":"function","name":"main",
 "name_confidence":"inferred","name_inferred_from":"first argument of the entry point's call to __libc_start_main"}],
 "status":"partial","total":1}
```

`reify functions /usr/bin/ls --limit 3 --json`（23 ms）：

```json
{"functions":[{"address":12288,"confidence":"heuristic","id":"fn:0x3000:sub_0x3000","name":"sub_0x3000","size":27,"source":"scan","trusted":false},
 {"address":12352,"confidence":"exact","id":"fn:0x3040:sub_0x3040","name":"sub_0x3040","size":32,"source":"eh_frame","trusted":true}],
 "stats":{"functions_returned":2,"functions_total":340,"clipped":true,"elapsed_ms":5}}
```

`reify xref /usr/bin/ls --addr 0x3580 --json`（41 ms）：

```json
{"ok":true,"xrefs":[],"coverage":{"complete":true,"matched_targets":0,
 "unmatched_targets":["0x3580"],"note":"all selected sources were scanned; no direct reference was found"}}
```

`zword xrefs /usr/bin/ls 0x3580 --budget-ms 600000 --detail full`（33 ms）：

```json
{"status":"partial","subject":"0x3580","total":1,"by_kind":{"data_address":1},
 "references":[{"function":{"address":"0x5620"},"kind":"data_address","size":7,"source":"0x5638","target":"0x3580"}],
 "reference_index":{"index_id":"9356b547...","references":2434,"functions_scanned":338,"status":"partial"}}
```

`zword sweep-export /usr/bin/ffmpeg --workers 1` 的 TSV 行（第 3 列 base64 已截断）：

```text
0x3000	complete	Ly8gYXNzdW1lczogc3lzdl9hbWQ2NCBhdCAxIGNhbGwgd2l0aCBpbmZlcnJlZCBhcmd1bWVudHMK...	{"sweep_status":"complete",...}
```

`gcc -fsyntax-only` 失败片段：

```text
reify: error: invalid operands to binary - (have 'uint64_t' and 'uint8_t *')
reify: error: conflicting types for 'strdup'; have 'uint64_t(void *)'
zword: error: 'rsp' undeclared (first use in this function)
zword: error: expected expression before '?' token
```

## 附录 B. 原始文件索引

| 路径 | 内容 |
|---|---|
| `raw/results.tsv` | 519 行逐次测量 |
| `raw/medians.json` | 汇总中位数与单函数统计 |
| `raw/correctness/syntax.json` | 20 函数编译结果 |
| `raw/correctness/boundaries.json` | 边界交集 |
| `raw/reify-full/*.c` | reify 批量输出（最大 git 40.5 MB） |
| `raw/zword-full/*.tsv` | zword 批量输出（最大 node 356.8 MB） |
| `raw/store/*`、`raw/zword-full/*.store` | zword store |
| `harness/bench.py`、`harness/correctness.py`、`harness/runmeas.c` | 测量脚本 |
| `harness/decomp-all/` | reify 引擎批量入口 |

## 6. 限制

- 3 次中位只覆盖小样本；git/tmux 全量、node 全量是 1 次。
- node 的 reify 全量没有完成，只能给下界。
- 没有清页缓存；“冷”只表示新进程和空 store。
- 测量期间主机有其它 pi/htop 负载（1–8 runnable / 32 线程）。
- reify 二进制在 03:32:50 被并发构建替换；见 §1.1。
- 正确性样本只有 20 个函数、1 个二进制；编译失败分类是人工归纳，不是自动归类。
- `reify source` 在 tmux/ffmpeg 的 main 上栈溢出；这两个函数没有可比较的输出体积，表中按“崩溃”处理。
