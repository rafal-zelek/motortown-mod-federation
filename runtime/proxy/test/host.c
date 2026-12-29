/* Stands for the game server: imports the same three VERSION.dll functions. */
#include <stdio.h>
#include <windows.h>

int main(void) {
    static char data[65536];
    WCHAR own[MAX_PATH], loaded[MAX_PATH];
    VS_FIXEDFILEINFO *info = NULL;
    UINT length = 0;
    DWORD size = GetFileVersionInfoSizeW(L"kernel32.dll", NULL);

    if (!size || size > sizeof(data)) return printf("GetFileVersionInfoSizeW: %lu\n", size), 1;
    if (!GetFileVersionInfoW(L"kernel32.dll", 0, size, data)) return printf("GetFileVersionInfoW failed\n"), 2;
    if (!VerQueryValueW(data, L"\\", (void **)&info, &length) || info->dwSignature != 0xfeef04bd)
        return printf("VerQueryValueW failed\n"), 3;
    /* The first version.dll in the process must be the one beside this program. */
    GetModuleFileNameW(NULL, own, MAX_PATH);
    GetModuleFileNameW(GetModuleHandleW(L"version.dll"), loaded, MAX_PATH);
    *wcsrchr(own, L'\\') = 0;
    *wcsrchr(loaded, L'\\') = 0;
    if (_wcsicmp(own, loaded)) return printf("the system version.dll was loaded, not the proxy\n"), 4;
    return 0;
}
