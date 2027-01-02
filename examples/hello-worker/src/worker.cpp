// The DLL of the hello-worker example: counts calls, and a thread of its own saves the
// total to a file, so that the game never waits for the disk.
#include "mtmod.hpp"
#include <atomic>
#include <chrono>
#include <stdio.h>
#include <string>
#include <thread>

static std::string path;
static std::atomic<long long> total{0};
static std::atomic<bool> stopping{false};
// A pointer, because nobody joins the thread if the game crashes or is killed. See mtmod.hpp.
static std::thread *worker;

// Runs on the worker thread: it must not touch Lua or the game.
static void save_changes(long long saved) {
    for (;;) {
        bool last = stopping; // read first, so that nothing counted before it is missed
        if (long long now = total; now != saved) {
            if (FILE *file = fopen(path.c_str(), "w")) {
                fprintf(file, "%lld", now);
                fclose(file);
                saved = now;
            }
        }
        if (last) return;
        std::this_thread::sleep_for(std::chrono::milliseconds(50));
    }
}

// counter_start(folder) goes on from the total saved there.
MTMOD_FUNCTION(counter_start) {
    mtmod::Text folder = lua.text(1);
    if (lua.failed() || worker) return;
    path = std::string(folder.data, folder.size) + "/counter.txt";
    if (FILE *file = fopen(path.c_str(), "r")) {
        long long saved = 0;
        if (fscanf(file, "%lld", &saved) == 1) total = saved;
        fclose(file);
    }
    worker = new std::thread(save_changes, total.load());
}

// counter_add() returns the total, this call included.
MTMOD_FUNCTION(counter_add) {
    if (!worker) return lua.fail("counter_start was not called");
    lua.push(static_cast<int64_t>(++total));
}

// Before a hot reload starts the next copy of this DLL, and when the game quits.
MTMOD_SHUTDOWN {
    if (!worker) return;
    stopping = true;
    worker->join(); // it saves the last total first
    delete worker;
    worker = nullptr;
}
