# Read-only CLI fixture: known instruction count, strings and two import styles.
.section .rodata
message:
    .asciz "alpha_reify_marker_tail"
    .asciz "beta_reify_marker_tail"

.text
.globl long_rows
.type long_rows,@function
long_rows:
    .rept 371
    nop
    .endr
    ret
.size long_rows, .-long_rows

.globl main
.type main,@function
main:
    sub $8, %rsp
    call long_rows
    lea message(%rip), %rdi
    call puts@PLT
    lea message(%rip), %rdi
    call *strlen@GOTPCREL(%rip)
    xor %eax, %eax
    add $8, %rsp
    ret
.size main, .-main
.section .note.GNU-stack,"",@progbits
