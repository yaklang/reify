# 结构体恢复问题清单

本文件只记录问题，不改实现。结构体恢复另开分支与 PR。

## 从 sunshine source 观察到的问题

1. **标量初始化不合法/不规范。**
   `int64_t slot_2b0 = {0};`、`int32_t slot_188 = {0};` 对标量使用 brace
   initializer；部分编译器接受，部分报错。
2. **recovered struct 没有真实字段语义。**
   `struct recovered_3 { void *field_0; };` 只有偏移名，没有类型、大小、
   对齐和用途；同一布局在不同函数中重复出现。
3. **指针算术丢失类型。**
   大量 `(*(int64_t *)(uintptr_t)(((uint8_t *)(uintptr_t)(frame) + -40)))`
   和 `slot_*` 地址表达式，不能直接映射为字段访问。
4. **栈变量与结构体混用。**
   `slot_2b0`、`recovered_stack_1`、`frame + -40` 三种表示同一栈对象，
   没有稳定 identity。
5. **数组/嵌套结构未恢复。**
   `.data.rel.ro` 的指针表只显示为 `__reify_data_0 + offset`，没有
   `struct X *table[]` 或 `char *` 数组类型。
6. **函数签名不完整。**
   `uint64_t sub_0x...();` 没有参数类型；wrapper 和真实函数重复声明。
7. **主函数规模过大。**
   `reify_main` 约 12,000 行；结构体恢复没有把重复的 frame 访问收敛为
   局部变量或字段。
8. **缺少可编译性检查。**
   当前没有 `cc -fsyntax-only` 门禁；`slot_2b0 = {0}`、未声明类型、
   `void *` 算术等问题不会在生成阶段暴露。

## 建议的独立 PR 切分

- PR 1：标量初始化、重复声明、函数原型、可编译性 smoke test。
- PR 2：栈对象 identity（slot/frame/recovered_stack 合并）。
- PR 3：recovered struct 字段类型与数组恢复。
- PR 4：主函数局部变量收敛与可读性。

验收至少包含：`cc -fsyntax-only`、同一函数的两次生成稳定、字段偏移与
`structs` 命令输出一致。
