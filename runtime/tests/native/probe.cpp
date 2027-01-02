// Every feature of mtmod.hpp. native/rust/examples/probe.rs does the same in Rust.
#include "mtmod.hpp"
#include <stdexcept>

static int attempts;

MTMOD_FUNCTION(echo) {
    mtmod::Text text = lua.text(1);
    int64_t integer = lua.integer(2);
    double number = lua.number(3);
    bool boolean = lua.boolean(4);
    if (lua.failed()) return;
    lua.push(text);
    lua.push(integer);
    lua.push(number);
    lua.push(boolean);
    lua.pushNil();
    lua.push(lua.count());
    lua.push(lua.has(5));
}
MTMOD_FUNCTION(apply) {
    if (lua.call(1, mtmod::Text("a\0b", 3), 7, 1.5, true)) lua.push(lua.text(lua.Result));
}
MTMOD_FUNCTION(nine) {
    for (int i = 0; i < 9; ++i) lua.push(i);
}
MTMOD_FUNCTION(folders) {
    lua.push(mtmod::modRoot());
    lua.push(mtmod::dataRoot());
}
MTMOD_FUNCTION(nothing) {}
MTMOD_FUNCTION(refuse) { lua.fail("refused"); }
MTMOD_FUNCTION(raise) { throw std::runtime_error("raised"); }
MTMOD_FUNCTION(shutdown_attempts) { lua.push(attempts); }

MTMOD_SHUTDOWN {
    ++attempts;
    if (attempts == 1) return lua.fail("a job is still running");
    if (attempts == 2) throw std::runtime_error("the socket is stuck");
}
