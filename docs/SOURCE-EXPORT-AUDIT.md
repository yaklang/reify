# Source 导出膨胀审计

- 样本：`/usr/bin/sunshine`（23,669,320 字节）。
- 产物：`/mnt/data/scan-outputs/reify-dogfood-20261209-212450/out/`。
- 复现二进制：reify `0.1.0`，commit `86caa8d2ee32184f2f0c62ed20fcf50e5ea5d9a3`。

## 结论

`sunshine-main.c` 的 9.7 MB 不是函数体展开，也不是递归内联。根因是内联数据段：

```text
文件总量                 9,775,249 字节
代码部分（reify_main 及声明） 489,857 字节
数据数组与声明            9,285,392 字节
```

认证函数同理：

```text
sunshine-auth.c          6,820,619 字节
代码部分                    89,420 字节
数据数组与声明           6,731,199 字节
```

单函数 `source` 的合理体量：

- 代码主体：main 约 0.3–0.8 MB，auth 约 0.05–0.2 MB。
- 数据：放到 `.data/` 外部文件，或在 C 里只保留 `extern` 声明。
- 默认文本不应超过约 1 MB；超过时提示 `--data external` 或 `--save`。

## 根因

1. **`source` 把整个数据 section 当数组打印。**
   `ssaData.ensure` 在 `common/yak/reify/core/ssa2source/csource/emit_ssa.go:2289-2325`
   用 section 的 `VirtualAddress`、`MemorySize` 作为 blob 基线，最大
   `maxDataBlob` 为 1 MiB。main 触发：
   - `__reify_data_0[404960]`：`.data.rel.ro`
   - `__reify_data_1[1048576]`：一个 1 MiB 上限的 blob
   - `__reify_data_3[1048576]`
   - `__reify_data_4[28152]`、`data_7[2056]` 等

   这些数组按 16 字节一行打印为 `0x..`，原始 2.53 MB 膨胀成 9.28 MB 文本。

2. **没有按引用范围裁剪。**
   main 只引用少数偏移，`ensure` 仍输出整段。`integerExpression`
   (`emit_ssa.go:1532-1543`) 已能把直接字符串常量渲染成 `"..."`，但不能缩小
   间接数据 blob。

3. **不是函数树展开。**
   main 产物只有 2 个函数定义：`reify_main()` 和 `main()`。
   `stats.lowir_functions=1`；`source --func main` 没有解析 callee 函数体。
   auth 产物也只有 `reify_sub_0x1ed600` 和 wrapper。`source` 的指令数
   1,743 与 `disasm` 的 475 不一致，是另一个边界问题，不是 9.7 MB 的原因。

4. **结构体恢复不足会放大代码，但不是主因。**
   代码里有 `*(int64_t *)(uintptr_t)(frame + -40)`、`slot_* = {0}`、
   `struct recovered_*` 泛型字段。它们让代码难读，但代码部分只有约 0.49 MB。
   结构体问题另见 `docs/STRUCT-RECOVERY-ISSUES.md`。

## 修法

### 短期（不改语义）

1. `source` 默认使用 external data：
   ```sh
   reify lift "$FILE" --mode source --func main --data external --save out/source.json
   ```
   当前实测 C 从 9.78 MB 降到 493,546 字节；数据写入
   `out/source.json.data/__reify_data_*.bin`。
2. 在 `source --help`/skill 中明确 `--data external` 和 `--save`。
3. `--data inline` 时给 `source` 加大小提示；超过 2 MB 在 stderr 提示改用 external。

### 中期（正确的裁剪）

1. 在 `ssaData.ensure` 记录每个 blob 的最小/最大引用偏移。
2. 对没有符号约束的 section，只保留 `[minRef, maxRef+width]`，而不是整段。
3. 如果代码已按旧 base 生成偏移，改用「先扫描引用、再生成 data、最后生成代码」，
   或用可重写的占位符。
4. 对 `.bss` 等无文件字节的段只输出 `extern`，不生成零数组。

### 验收

```sh
reify lift /usr/bin/sunshine --mode source --func main --data external --save /tmp/s.json
wc -c /tmp/s.json.c                 # 期望 < 1 MB
reify lift /usr/bin/sunshine --mode source --func sub_0x1ed600 --data external --save /tmp/a.json
wc -c /tmp/a.json.c                 # 期望 < 300 KB
```

同时确认 C 中不再出现 `__reify_data_N[1048576]` 的内联定义，且
`Basic realm=...`、`GDK_PIXBUF_MODULEDIR` 等字符串仍是字面量。
