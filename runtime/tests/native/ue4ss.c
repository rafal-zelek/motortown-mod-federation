/* Runs a Lua file in the Lua of a real UE4SS.dll, without a game:
 * ue4ss.exe UE4SS.dll FILE. The Lua file ends the process. */
#include <stdio.h>
#include <windows.h>

typedef struct {
    const char *data;
    size_t size;
} Text;

int main(int count, char **arguments) {
    static char script[1 << 16];
    HMODULE ue4ss = count == 3 ? LoadLibraryA(arguments[1]) : NULL;
    if (!ue4ss) return fprintf(stderr, "cannot load UE4SS.dll: %lu\n", GetLastError()), 2;
    void *(*newState)(void) = (void *(*)(void))(void *)GetProcAddress(ue4ss, "?new_state@LuaMadeSimple@RC@@YAAEAVLua@12@XZ");
    void (*openLibraries)(void *) = (void (*)(void *))(void *)GetProcAddress(ue4ss, "?open_all_libs@Lua@LuaMadeSimple@RC@@QEBAXXZ");
    void (*execute)(void *, const Text *) = (void (*)(void *, const Text *))(void *)GetProcAddress(
        ue4ss, "?execute_string@Lua@LuaMadeSimple@RC@@QEBAXV?$basic_string_view@DU?$char_traits@D@std@@@std@@@Z");
    if (!newState || !openLibraries || !execute) return fprintf(stderr, "this UE4SS.dll lacks an export\n"), 2;
    FILE *file = fopen(arguments[2], "rb");
    if (!file) return fprintf(stderr, "cannot read %s\n", arguments[2]), 2;
    const Text text = {script, fread(script, 1, sizeof script - 1, file)};
    void *lua = newState();
    openLibraries(lua);
    execute(lua, &text);
    fprintf(stderr, "the Lua file returned\n");
    return 2;
}
