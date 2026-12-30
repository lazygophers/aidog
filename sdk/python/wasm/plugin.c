// ABI 1 shell around the MicroPython runtime: the validators are aidog_sdk.py, compiled to
// bytecode by mpy-cross and linked in as sdk_mpy.
#include <stdint.h>

#include "py/builtin.h"
#include "py/gc.h"
#include "py/lexer.h"
#include "py/persistentcode.h"
#include "py/runtime.h"
#include "sdk_mpy.h"

#define EXPORT(name) __attribute__((export_name(#name))) name
#define CAPACITY 128

static char input[CAPACITY];
static char heap[256 * 1024];

// The host makes a fresh instance for every call, so the heap is never collected.
void gc_collect(void) {
}

void mp_hal_stdout_tx_strn_cooked(const char *str, size_t len) {
    (void)str;
    (void)len;
}

// Nothing to import from: the only module is linked in.
mp_import_stat_t mp_import_stat(const char *path) {
    (void)path;
    return MP_IMPORT_STAT_NO_EXIST;
}

void nlr_jump_fail(void *val) {
    (void)val;
    __builtin_trap();
}

int32_t EXPORT(alloc)(int32_t length) {
    return length < 0 || length > CAPACITY ? 0 : (int32_t)(uintptr_t)input;
}

static int64_t result(const char *text, uint32_t length) {
    return (int64_t)((uint64_t)(uintptr_t)text << 32 | length);
}

static int64_t check(const char *name, int32_t pointer, int32_t length) {
    int32_t at = alloc(length);
    if (at == 0 || at != pointer) {
        return result("false", 5);
    }
    gc_init(heap, heap + sizeof(heap));
    mp_init();
    mp_module_context_t *context = m_new_obj(mp_module_context_t);
    context->module.globals = mp_globals_get();
    mp_compiled_module_t module;
    module.context = context;
    mp_raw_code_load_mem(sdk_mpy, sizeof(sdk_mpy), &module);
    mp_call_function_0(mp_make_function_from_proto_fun(module.rc, context, MP_OBJ_NULL));
    mp_obj_t valid = mp_call_function_2(mp_load_global(qstr_from_str("validate")),
        mp_obj_new_str_from_cstr(name), mp_obj_new_str(input, (size_t)length));
    return mp_obj_is_true(valid) ? result("true", 4) : result("false", 5);
}

int64_t EXPORT(check_luhn)(int32_t pointer, int32_t length) {
    return check("luhn", pointer, length);
}

int64_t EXPORT(check_iban)(int32_t pointer, int32_t length) {
    return check("iban", pointer, length);
}

int64_t EXPORT(check_cn_id)(int32_t pointer, int32_t length) {
    return check("cn_id", pointer, length);
}
