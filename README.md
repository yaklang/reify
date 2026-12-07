# reify

二进制逆向工具集。本仓库集中存放二进制逆向相关的工具、库与实验，不再散落在 yaklang 仓库里。

## 范围

- 二进制加载与解析：ELF / PE / Mach-O / 归档 / 固件
- 符号恢复：DWARF / PDB / .eh_frame / 导出表，strip 之后的启发式恢复
- 类型与布局恢复：结构体、字段、数组步长、栈帧与调用约定
- 反汇编与 lift：x86/x64、ARM/ARM64，lift 到 LowIR / SSA
- 分析 PASS：解析失败时的可注册兜底 PASS（未知指令、跳转表、函数边界、类型）
- CLI 与可视化：结构体表、伪代码、调用图、差异对比

## 与 yaklang 的关系

yaklang 的 `common/yak/reify` 是现有实现。本仓库用于把逆向工具独立出来：
优先复用 yaklang 的 reify 包（通过 module replace 或后续抽包），把 CLI 与应用层放在这里。

## 布局（草案）

```
cmd/            CLI 入口（reify 命令与子命令）
internal/       各工具的实现
docs/           设计、调研、使用说明
testdata/       样本与期望输出
```

## 开发约定

- 分支命名 `type/scope/function`，例如 `feat/cli/struct-table`
- 改动必须带测试与真实输出；不跑就说明原因
- 不打印 secret；构建缓存放 /mnt/work/cache，产物放 /mnt/data/scan-outputs
