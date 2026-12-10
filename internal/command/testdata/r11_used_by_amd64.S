# A _start that references one .rodata string. --used-by _start must attribute
# the reference to _start without scanning the rest of the image.
.text
.globl _start
.type _start,@function
_start:
    lea r11_label(%rip), %rax
    ret
.size _start, .-_start
.section .rodata
r11_label:
    .asciz "used-by-fixture"
.section .note.GNU-stack,"",@progbits
