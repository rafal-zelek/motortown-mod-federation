/* Lets runtime/native/mtmod.c compile on Linux and macOS and talk to the Lua inside lupa.
 * It stands in for the members of UE4SS.dll, which does not run there. */
#pragma once
#pragma GCC diagnostic ignored "-Wunused-function"
#include <dlfcn.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <string.h>

typedef void *HMODULE, *HRSRC, *HGLOBAL;
typedef uint32_t DWORD;
typedef const wchar_t *LPCWSTR;
#define RT_VERSION 16
#define MAKEINTRESOURCEW(id) ((LPCWSTR)(uintptr_t)(id))
#define HIWORD(value) ((value) >> 16)
#define LOWORD(value) ((value) & 0xffff)
#define FindResourceW(module, name, type) ((void)(name), (void)(type), (HRSRC)0)
#define LoadResource(module, resource) ((HGLOBAL)0)
#define LockResource(loaded) ((const DWORD *)0)
#define SizeofResource(module, resource) 0u

/* LUA_LIBRARY is lupa's module, which Python has already loaded. */
static HMODULE GetModuleHandleW(const wchar_t *name) { return (void)name, dlopen(LUA_LIBRARY, RTLD_NOW | RTLD_NOLOAD); }
static HMODULE LoadLibraryA(const char *path) { return dlopen(path, RTLD_NOW); }

/* LUA(result, name, arguments) is a function of the Lua C API. */
#define LUA(result, name, arguments) ((result(*) arguments)dlsym(GetModuleHandleW(NULL), #name))
#define STATE(self) (*(void *const *)(self)) /* the first field of UE4SS's Lua object */
enum { LuaNil = 0, LuaBoolean = 1, LuaFunction = 6 };

static void *standin_state(const void *self) { return STATE(self); }
static void standin_setNil(const void *self) { LUA(void, lua_pushnil, (void *))(STATE(self)); }
static void standin_setText(const void *self, const char *text, size_t size) {
    LUA(const char *, lua_pushlstring, (void *, const char *, size_t))(STATE(self), text, size);
}
static void standin_setInteger(const void *self, int64_t value) { LUA(void, lua_pushinteger, (void *, long long))(STATE(self), value); }
static void standin_setNumber(const void *self, double value) { LUA(void, lua_pushnumber, (void *, double))(STATE(self), value); }
static void standin_setBool(const void *self, bool value) { LUA(void, lua_pushboolean, (void *, int))(STATE(self), value); }
static int standin_type(const void *self, int index) { return LUA(int, lua_type, (void *, int))(STATE(self), index); }
static bool standin_isNil(const void *self, int index) { return standin_type(self, index) == LuaNil; }
static bool standin_isBool(const void *self, int index) { return standin_type(self, index) == LuaBoolean; }
static bool standin_isFunction(const void *self, int index) { return standin_type(self, index) == LuaFunction; }
static bool standin_isText(const void *self, int index) { return LUA(int, lua_isstring, (void *, int))(STATE(self), index); }
static bool standin_isInteger(const void *self, int index) { return LUA(int, lua_isinteger, (void *, int))(STATE(self), index); }
static bool standin_isNumber(const void *self, int index) { return LUA(int, lua_isnumber, (void *, int))(STATE(self), index); }
static int standin_top(const void *self) { return LUA(int, lua_gettop, (void *))(STATE(self)); }
static void standin_remove(const void *self, int index) {
    LUA(void, lua_rotate, (void *, int, int))(STATE(self), index, -1);
    LUA(void, lua_settop, (void *, int))(STATE(self), -2);
}
static void *standin_takeText(const void *self, void *result, int index) {
    const char *text = LUA(const char *, lua_tolstring, (void *, int, size_t *))(STATE(self), index, NULL);
    struct { const char *data; size_t size; } view = {text, strlen(text)};
    memcpy(result, &view, sizeof view);
    standin_remove(self, index);
    return result;
}
static int64_t standin_takeInteger(const void *self, int index) {
    int64_t value = LUA(long long, lua_tointegerx, (void *, int, int *))(STATE(self), index, NULL);
    return standin_remove(self, index), value;
}
static double standin_takeNumber(const void *self, int index) {
    double value = LUA(double, lua_tonumberx, (void *, int, int *))(STATE(self), index, NULL);
    return standin_remove(self, index), value;
}
static bool standin_takeBool(const void *self, int index) {
    bool value = LUA(int, lua_toboolean, (void *, int))(STATE(self), index);
    return standin_remove(self, index), value;
}
static void standin_insert(const void *self, int from, int to) {
    LUA(void, lua_pushvalue, (void *, int))(STATE(self), from);
    LUA(void, lua_rotate, (void *, int, int))(STATE(self), to, 1);
}
static void standin_pushGlobal(const void *self, const char *const *name) {
    LUA(int, lua_getglobal, (void *, const char *))(STATE(self), *name);
}
static void standin_call(const void *self, int arguments, int results) {
    LUA(void, lua_callk, (void *, int, int, intptr_t, void *))(STATE(self), arguments, results, 0, NULL);
}
#ifdef BROKEN_LAYOUT
#define standin_state standin_elsewhere
static void *standin_elsewhere(const void *self) { return ((void *const *)self)[1]; }
#endif

static void *GetProcAddress(HMODULE module, const char *symbol) {
    static const struct { const char *name; void *function; } members[] = {
        {"get_lua_state", (void *)standin_state}, {"set_nil", (void *)standin_setNil},
        {"set_string", (void *)standin_setText}, {"set_integer", (void *)standin_setInteger},
#ifndef BROKEN_NAMES
        {"set_number", (void *)standin_setNumber}, {"is_bool", (void *)standin_isBool},
#endif
        {"set_bool", (void *)standin_setBool}, {"is_nil", (void *)standin_isNil},
        {"is_string", (void *)standin_isText}, {"is_integer", (void *)standin_isInteger},
        {"is_number", (void *)standin_isNumber}, {"is_function", (void *)standin_isFunction},
        {"get_string", (void *)standin_takeText}, {"get_integer", (void *)standin_takeInteger},
        {"get_number", (void *)standin_takeNumber}, {"get_bool", (void *)standin_takeBool},
        {"get_stack_size", (void *)standin_top}, {"insert_value", (void *)standin_insert},
        {"discard_value", (void *)standin_remove}, {"prepare_function_call", (void *)standin_pushGlobal},
        {"call_function", (void *)standin_call},
    };
    if (symbol[0] != '?') return dlsym(module, symbol);
    for (size_t i = 0; i < sizeof members / sizeof *members; ++i) {
        size_t length = strlen(members[i].name);
        if (strncmp(symbol + 1, members[i].name, length) == 0 && symbol[1 + length] == '@') return members[i].function;
    }
    return NULL;
}
