// The DLL of the hello-worker example: a thread that runs between the calls from Lua.
#include "mtmod.hpp"
#include <atomic>
#include <chrono>
#include <thread>

static std::atomic<bool> stopping{false};
static std::atomic<int64_t> counted{0};
// A pointer, because nobody joins the thread if the game crashes or is killed. See mtmod.hpp.
static std::thread *worker;

// Runs on the worker thread: it must not touch Lua or the game.
static void work() {
    while (!stopping) {
        ++counted;
        std::this_thread::sleep_for(std::chrono::milliseconds(10));
    }
}

MTMOD_FUNCTION(worker_start) {
    if (!worker) worker = new std::thread(work);
}

MTMOD_FUNCTION(worker_count) {
    lua.push(counted.load());
}

// Before a hot reload starts the next copy of this DLL, and when the game quits. The worker may not have been started.
MTMOD_SHUTDOWN {
    if (!worker) return;
    stopping = true;
    worker->join();
    delete worker;
    worker = nullptr;
}
