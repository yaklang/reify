# ELF fixture for report contracts. The tests inspect it; they never execute it.
.text
.globl _start
.type _start,@function
_start:
    lea r6_table(%rip), %rax
    mov r6_shared(%rip), %rax
    ret
.size _start, .-_start
.type r6_second,@function
r6_second:
    mov r6_shared(%rip), %rax
    ret
.size r6_second, .-r6_second

# More than the former detect cap, independent of the installed tmux version.
.altmacro
.macro leaf id
.type leaf_\id,@function
leaf_\id:
    ret
.size leaf_\id, .-leaf_\id
.endm
.set serial,0
.rept 501
    leaf %serial
    .set serial,serial+1
.endr

.section .rodata
r6_label:
    .asciz "report fixture"
.data
.balign 8
.type r6_table,@object
r6_table:
    .quad 0,1
    .quad r6_label,2
    .quad 0,0
    .quad r6_label,3
.size r6_table, .-r6_table
.type r6_shared,@object
r6_shared:
    .quad r6_label
.size r6_shared, .-r6_shared
.type r6_orphan,@object
r6_orphan:
    .quad r6_label
.size r6_orphan, .-r6_orphan
.section .note.GNU-stack,"",@progbits
