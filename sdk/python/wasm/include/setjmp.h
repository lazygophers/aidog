// A raise cannot be caught: it ends the call with a trap (see mpconfigport.h).
typedef int jmp_buf[1];
#define setjmp(buf) ((void)(buf), 0)
#define longjmp(buf, value) __builtin_trap()
