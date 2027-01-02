// mtmod.hpp: lets the DLL of a mod take arguments from Lua and return values to it.
//
//     #include "mtmod.hpp"
//
//     MTMOD_FUNCTION(add) {
//         int64_t a = lua.integer(1), b = lua.integer(2);
//         if (lua.failed()) return;     // Lua gets nil and "argument 1: expected an integer"
//         lua.push(a + b);
//     }
//
//     local add = assert(package.loadlib(mtmod_context.native_path, "add"))
//     local sum, problem = add(40, 2)   -- in a timer or a hook
//
// Copy this file and mtmod.h next to your source. They need C++17 and nothing else; the
// work is done by Federation's own mtmod.dll, so a new UE4SS needs no new build of your DLL.
//
// Rules:
// - Use `lua` only inside the function, on the thread that called it. A worker thread
//   leaves its results in the DLL, and Lua fetches them from a timer.
// - Do not keep a Lua function for later. Call it before your function returns.
// - Do not hold objects with a destructor across push() or call(): if Lua runs out of
//   memory, it leaves the function without running destructors.
//
// A DLL that keeps a thread, a socket, a hook or a game pointer between calls also says how
// to let go of it. Without that, a hot reload leaves the old copy of the DLL running:
//
//     MTMOD_SHUTDOWN {
//         stopping = true;
//         worker->join();
//     }
//
// The host calls it on the game thread before a reload first calls the new copy of the DLL.
// Returning means that nothing of this copy runs any more. If it cannot stop,
// `lua.fail("why")` or a C++ exception refuses the reload, and this copy stays in use: fail
// before you stop anything. It is also called once when the game quits in an orderly way,
// but not after a crash or a kill, so keep a std::thread behind a pointer: the destructor of
// one that was not joined would end in a crash.
#pragma once
#include "mtmod.h"
#include <string.h>
#ifdef __cpp_exceptions
#include <exception>
#endif

// Defines a function that Lua can load with package.loadlib. Its body gets `lua`.
#define MTMOD_FUNCTION(name)                                                                 \
    static void name##_body(mtmod::Call &lua);                                               \
    extern "C" MTMOD_EXPORT int name(void *state) { return mtmod::detail::run(state, name##_body); } \
    static void name##_body([[maybe_unused]] mtmod::Call &lua)

// Defines what the DLL does before a hot reload replaces it or the game quits; at most once
// in a DLL. Once it has worked, another call does nothing. Its body gets `lua` only for
// lua.fail().
#define MTMOD_SHUTDOWN                                                                       \
    static void mtmod_shutdown_body(mtmod::Call &lua);                                       \
    extern "C" MTMOD_EXPORT int mtmod_shutdown(void *state) {                                \
        static bool done = false;                                                            \
        return mtmod::detail::run(state, [](mtmod::Call &lua) {                              \
            if (!done) mtmod_shutdown_body(lua);                                             \
            done = !lua.failed();                                                            \
        });                                                                                  \
    }                                                                                        \
    static void mtmod_shutdown_body([[maybe_unused]] mtmod::Call &lua)

namespace mtmod {

inline const mtmod_api *api = nullptr;

// The folder of the mod and the one for its data, once Lua has loaded the first function.
inline const char *modRoot() { return api->mod_root; }
inline const char *dataRoot() { return api->data_root; }

// Bytes with a length; may contain zero bytes.
struct Text {
    const char *data = "";
    size_t size = 0;
    Text() = default;
    Text(const char *text) : data(text), size(strlen(text)) {}
    Text(const char *bytes, size_t length) : data(bytes), size(length) {}
};

// One call from Lua. The first problem ends up in Lua as `nil, message`.
class Call {
  public:
    static constexpr int Result = 0; // where call() leaves the callback's result

    explicit Call(mtmod_call *call) : self(call) {}

    // How many arguments Lua passed.
    int count() const { return api->count(self); }
    // False for nil and for an argument that was not passed.
    bool has(int index) const { return !api->get(self, index, MTMOD_KIND_NIL, nullptr); }

    // The argument, counted from 1, or `Result`. A wrong type gives an empty value and
    // makes failed() true. The bytes of a text stay valid until your function returns, those
    // of `Result` until the next call().
    Text text(int index) {
        mtmod_value value = get(index, MTMOD_KIND_TEXT);
        return value.text ? Text(value.text, value.size) : Text();
    }
    int64_t integer(int index) { return get(index, MTMOD_KIND_INTEGER).integer; }
    double number(int index) { return get(index, MTMOD_KIND_NUMBER).number; }
    bool boolean(int index) { return get(index, MTMOD_KIND_BOOLEAN).boolean != 0; }

    // Adds a return value; Lua gets them in this order, at most 8.
    template <class Value> void push(Value value) {
        mtmod_value converted = convert(value);
        api->push(self, &converted);
    }
    void pushNil() { push(nullptr); }

    // Calls the Lua function in the given argument, with at most 4 values, and waits for it.
    // True if it worked: read its first return value with text(lua.Result) and so on. If it
    // raised an error, failed() is true and Lua gets the message.
    template <class... Values> bool call(int function, Values... values) {
        const mtmod_value converted[] = {convert(values)..., {}};
        return api->call(self, function, converted, sizeof...(Values)) != 0;
    }

    // Makes the call return `nil, message` to Lua, whatever was pushed. The first one counts.
    void fail(Text message) { api->fail(self, message.data, message.size); }
    bool failed() const { return api->failed(self) != 0; }

  private:
    mtmod_value get(int index, int kind) {
        mtmod_value value{};
        api->get(self, index, kind, &value);
        return value;
    }
    static mtmod_value convert(Text value) { return {MTMOD_KIND_TEXT, 0, 0, 0, value.data, value.size}; }
    static mtmod_value convert(const char *value) { return convert(Text(value)); }
    static mtmod_value convert(int64_t value) { return {MTMOD_KIND_INTEGER, 0, value, 0, nullptr, 0}; }
    static mtmod_value convert(int value) { return convert(static_cast<int64_t>(value)); }
    static mtmod_value convert(double value) { return {MTMOD_KIND_NUMBER, 0, 0, value, nullptr, 0}; }
    static mtmod_value convert(bool value) { return {MTMOD_KIND_BOOLEAN, value, 0, 0, nullptr, 0}; }
    static mtmod_value convert(decltype(nullptr)) { return {}; }

    mtmod_call *self;
};

namespace detail {

// Runs the body. An exception becomes a failure; compilers can have them turned off.
inline int run(void *state, void (*body)(Call &)) {
    if (!api) return 0; // the host is older than mtmod.dll
    return api->run(state, [](mtmod_call *call, void *data) {
        Call lua(call);
        auto run = reinterpret_cast<void (*)(Call &)>(data);
#ifdef __cpp_exceptions
        try {
            run(lua);
        } catch (const std::exception &problem) {
            lua.fail(problem.what());
        } catch (...) {
            lua.fail("an unknown C++ exception");
        }
#else
        run(lua);
#endif
    }, reinterpret_cast<void *>(body));
}

} // namespace detail
} // namespace mtmod

// The host calls it when Lua loads the first function of the DLL.
extern "C" MTMOD_EXPORT inline const char *mtmod_init(const mtmod_api *api) {
    if (api->contract < MTMOD_CONTRACT) return "the DLL was built for a newer Federation, update it with mtpm";
    mtmod::api = api;
    return nullptr;
}
