// The DLL of the hello-native example.
//
// UE4SS 4.0.0 has Lua 5.4 built into UE4SS.dll and exports none of the lua_* functions,
// so a DLL has nothing to link to and cannot read arguments or return values. Lua can
// still call a C function that leaves the Lua state alone and returns 0 ("no results").
// The two sides therefore talk through files in the mod's data folder.
#define WIN32_LEAN_AND_MEAN
#include <windows.h>
#include <stdio.h>
#include <string.h>
#include <wchar.h>

namespace {

// The length of `path` without its last part.
size_t parent(const wchar_t *path, size_t length) {
    while (length && path[length - 1] != L'\\' && path[length - 1] != L'/') --length;
    return length ? length - 1 : 0;
}

// Opens `name` in the data folder. The DLL is installed as
// <game>/mtmod/mods/<id>/native/hello.dll, the data folder is <game>/mtmod/data/<id>.
FILE *openData(const wchar_t *name, const wchar_t *mode) {
    HMODULE self = nullptr;
    wchar_t dll[2048], path[2048];
    if (!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS |
                                GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
                            reinterpret_cast<LPCWSTR>(&openData), &self))
        return nullptr;
    DWORD length = GetModuleFileNameW(self, dll, 2048);
    if (!length || length >= 2048) return nullptr;

    size_t mod = parent(dll, parent(dll, length)); // <game>/mtmod/mods/<id>
    size_t mods = parent(dll, mod);                // <game>/mtmod/mods
    size_t mtmod = parent(dll, mods);              // <game>/mtmod
    if (!mtmod) return nullptr;
    int written = swprintf(path, 2048, L"%.*ls\\data\\%.*ls\\%ls", static_cast<int>(mtmod), dll,
                           static_cast<int>(mod - mods - 1), dll + mods + 1, name);
    if (written < 0 || written >= 2048) return nullptr;
    return _wfopen(path, mode);
}

} // namespace

// Reads name.txt and writes greeting.txt. The argument is the lua_State, unused.
extern "C" __declspec(dllexport) int hello_greet(void *) {
    char name[128] = {};
    FILE *file = openData(L"name.txt", L"rb");
    if (!file) return 0;
    size_t length = fread(name, 1, sizeof name - 1, file);
    fclose(file);
    name[length] = 0;

    file = openData(L"greeting.txt", L"wb");
    if (!file) return 0;
    fprintf(file, "Hello, %s, from C++", name);
    fclose(file);
    return 0;
}
