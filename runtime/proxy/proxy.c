/*
 * version.dll proxy: starts UE4SS in the Motor Town dedicated server.
 *
 * The server imports VERSION.dll, so Windows and Wine load this file from the
 * game folder. It passes every call on to the system version.dll and loads
 * ue4ss\UE4SS.dll. No C runtime; the only import is KERNEL32.
 *
 * SPDX-License-Identifier: MIT
 */
#define WIN32_LEAN_AND_MEAN
#define UNICODE
#include <windows.h>

/* Same names and order as proxy.def. */
#define EXPORTS(X) \
    X(0, GetFileVersionInfoA) \
    X(1, GetFileVersionInfoByHandle) \
    X(2, GetFileVersionInfoExA) \
    X(3, GetFileVersionInfoExW) \
    X(4, GetFileVersionInfoSizeA) \
    X(5, GetFileVersionInfoSizeExA) \
    X(6, GetFileVersionInfoSizeExW) \
    X(7, GetFileVersionInfoSizeW) \
    X(8, GetFileVersionInfoW) \
    X(9, VerFindFileA) \
    X(10, VerFindFileW) \
    X(11, VerInstallFileA) \
    X(12, VerInstallFileW) \
    X(13, VerLanguageNameA) \
    X(14, VerLanguageNameW) \
    X(15, VerQueryValueA) \
    X(16, VerQueryValueW)

/* Each export jumps to the system function and leaves all arguments alone. */
#define STUB(index, name) \
    __asm__(".text\n.globl proxy_" #name "\nproxy_" #name ":\n\tjmpq *procs+8*" #index "(%rip)\n");
EXPORTS(STUB)

#define NAME(index, name) #name,
static const char *const names[] = {EXPORTS(NAME)};
#define COUNT (sizeof(names) / sizeof(names[0]))
FARPROC procs[COUNT];

/* Every function of version.dll reports failure as 0. */
static INT_PTR WINAPI unavailable(void) {
    SetLastError(ERROR_PROC_NOT_FOUND);
    return 0;
}

#define PATH_SIZE 32768
static WCHAR path[PATH_SIZE];

/* Writes name after the directory held in path[0..length). */
static BOOL join(DWORD length, const WCHAR *name) {
    do {
        if (length >= PATH_SIZE) {
            path[0] = 0;
            return FALSE;
        }
        path[length++] = *name;
    } while (*name++);
    return TRUE;
}

static DWORD append(char *line, DWORD length, const char *text) {
    while (*text) line[length++] = *text++;
    return length;
}

static void report(DWORD directory, const char *dll, DWORD error) {
    char line[128], digits[11];
    DWORD length = append(line, 0, "cannot load "), written, i = sizeof(digits) - 1;
    HANDLE file;

    digits[i] = 0;
    do digits[--i] = (char)('0' + error % 10);
    while (error /= 10);
    length = append(line, length, dll);
    length = append(line, length, " (GetLastError ");
    length = append(line, length, digits + i);
    length = append(line, length, ")\r\n");
    if (!join(directory, L"mtmod-loader.log")) return;
    file = CreateFileW(path, FILE_APPEND_DATA, FILE_SHARE_READ, NULL, OPEN_ALWAYS, FILE_ATTRIBUTE_NORMAL, NULL);
    if (file == INVALID_HANDLE_VALUE) return;
    WriteFile(file, line, length, &written, NULL);
    CloseHandle(file);
}

BOOL WINAPI DllMain(HINSTANCE self, DWORD reason, LPVOID reserved) {
    HMODULE system = NULL;
    DWORD directory, length, error = 0, i;

    (void)reserved;
    if (reason != DLL_PROCESS_ATTACH) return TRUE;
    DisableThreadLibraryCalls(self);

    /* The full path keeps this from finding itself again. */
    length = GetSystemDirectoryW(path, PATH_SIZE);
    if (length && length < PATH_SIZE && join(length, L"\\version.dll")) system = LoadLibraryW(path);
    if (!system) error = GetLastError();
    for (i = 0; i < COUNT; i++) {
        procs[i] = system ? GetProcAddress(system, names[i]) : NULL;
        if (!procs[i]) procs[i] = (FARPROC)unavailable;
    }

    directory = GetModuleFileNameW(self, path, PATH_SIZE);
    if (!directory || directory >= PATH_SIZE) return TRUE;
    while (directory && path[directory - 1] != '\\') directory--;

    /* The log describes this start only. */
    if (join(directory, L"mtmod-loader.log")) DeleteFileW(path);
    if (!system) report(directory, "the system version.dll", error);
    if (!join(directory, L"ue4ss\\UE4SS.dll")) SetLastError(ERROR_FILENAME_EXCED_RANGE);
    else if (LoadLibraryW(path)) return TRUE;
    report(directory, "ue4ss\\UE4SS.dll", GetLastError());
    return TRUE;
}
