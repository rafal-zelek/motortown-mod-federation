// What the test needs from the system and Lua lacks.
#include "mtmod.hpp"
#include <chrono>
#include <stdio.h>
#include <stdlib.h>
#include <thread>
#if defined(_WIN32)
#include <windows.h>
#include <tlhelp32.h>
#elif defined(__APPLE__)
#include <mach/mach.h>
#else
#include <dirent.h>
#endif

// How many threads this process has.
MTMOD_FUNCTION(threads) {
    int count = 0;
#if defined(_WIN32)
    HANDLE all = CreateToolhelp32Snapshot(TH32CS_SNAPTHREAD, 0);
    THREADENTRY32 entry{};
    entry.dwSize = sizeof entry;
    for (BOOL more = Thread32First(all, &entry); more; more = Thread32Next(all, &entry))
        count += entry.th32OwnerProcessID == GetCurrentProcessId();
    CloseHandle(all);
#elif defined(__APPLE__)
    thread_act_array_t list;
    mach_msg_type_number_t size = 0;
    task_threads(mach_task_self(), &list, &size);
    count = static_cast<int>(size);
#else
    DIR *tasks = opendir("/proc/self/task");
    while (dirent *task = readdir(tasks)) count += task->d_name[0] != '.';
    closedir(tasks);
#endif
    lua.push(count);
}

MTMOD_FUNCTION(sleep_ms) { std::this_thread::sleep_for(std::chrono::milliseconds(lua.integer(1))); }

// Ends the process without UE4SS's own cleanup.
MTMOD_FUNCTION(finish) {
    int code = static_cast<int>(lua.integer(1));
    fflush(nullptr);
#ifdef _WIN32
    TerminateProcess(GetCurrentProcess(), static_cast<UINT>(code));
#else
    _Exit(code);
#endif
}
