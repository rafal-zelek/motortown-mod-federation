// Lets mtmod.hpp compile on Linux and macOS and talk to the Lua inside lupa. It stands in
// for the few members of UE4SS.dll that the test libraries use.
#pragma once
#include <dlfcn.h>
#include <stddef.h>
#include <stdlib.h>
#include <string.h>

#define __declspec(ignored) __attribute__((visibility("default")))
using HMODULE = void *;

// LUA_LIBRARY is lupa's module, which Python has already loaded.
inline HMODULE GetModuleHandleW(const wchar_t *) { return dlopen(LUA_LIBRARY, RTLD_NOW | RTLD_NOLOAD); }

namespace standin {
template <class F> F lua(const char *name) {
    void *found = dlsym(GetModuleHandleW(nullptr), name);
    if (!found) abort();
    return reinterpret_cast<F>(found);
}
// The first field of UE4SS's Lua object is the lua_State.
inline void *state(const void *self) { return *static_cast<void *const *>(self); }

inline void setNil(const void *self) { lua<void (*)(void *)>("lua_pushnil")(state(self)); }
inline void setText(const void *self, const char *text, size_t size) {
    lua<const char *(*)(void *, const char *, size_t)>("lua_pushlstring")(state(self), text, size);
}
inline void setInteger(const void *self, long long value) {
    lua<void (*)(void *, long long)>("lua_pushinteger")(state(self), value);
}
inline void setBool(const void *self, bool value) { lua<void (*)(void *, int)>("lua_pushboolean")(state(self), value); }
inline int top(const void *self) { return lua<int (*)(void *)>("lua_gettop")(state(self)); }
} // namespace standin

inline void *GetProcAddress(HMODULE, const char *symbol) {
    auto is = [symbol](const char *name) { return strncmp(symbol + 1, name, strlen(name)) == 0; };
    if (is("set_nil@")) return reinterpret_cast<void *>(standin::setNil);
    if (is("set_string@")) return reinterpret_cast<void *>(standin::setText);
    if (is("set_integer@")) return reinterpret_cast<void *>(standin::setInteger);
    if (is("set_bool@")) return reinterpret_cast<void *>(standin::setBool);
    if (is("get_stack_size@")) return reinterpret_cast<void *>(standin::top);
    return reinterpret_cast<void *>(abort);
}
