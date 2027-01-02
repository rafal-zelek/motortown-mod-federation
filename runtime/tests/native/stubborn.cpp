// The worker of examples/hello-worker with a shutdown that fails, then throws, then works.
#include "mtmod.hpp"
#include <atomic>
#include <stdexcept>
#include <thread>

static std::atomic<bool> stopping{false};
static std::atomic<int64_t> counted{0};
static std::thread *worker;
static int attempts;

MTMOD_FUNCTION(worker_start) {
    worker = new std::thread([] {
        while (!stopping) {
            ++counted;
            std::this_thread::yield();
        }
    });
}
MTMOD_FUNCTION(worker_count) { lua.push(counted.load()); }
MTMOD_FUNCTION(shutdown_attempts) { lua.push(attempts); }

MTMOD_SHUTDOWN {
    ++attempts;
    if (attempts == 1) return lua.fail("a job is still running");
    if (attempts == 2) throw std::runtime_error("the socket is stuck");
    stopping = true;
    worker->join();
}
