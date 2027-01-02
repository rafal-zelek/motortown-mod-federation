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
//
// Copy this file next to your source. It needs C++17 for Windows x64 and no other files.
// Made for UE4SS 4.0.0.
//
// Rules:
// - Use `lua` only inside the function, on the thread that called it. A worker thread
//   leaves its results in the DLL, and Lua fetches them from a timer.
// - Do not keep a Lua function for later. Call it before your function returns.
// - Do not hold objects with a destructor across push() or call(): if Lua runs out of
//   memory, it leaves the function without running destructors.
//
// How it works: UE4SS.dll exports no lua_* function, but it exports the members of its C++
// class RC::LuaMadeSimple::Lua. They run UE4SS's own Lua under UE4SS's own lock. Do not
// link a second copy of Lua instead: it does not take that lock and can corrupt the game's
// memory (https://github.com/UE4SS-RE/RE-UE4SS/issues/1476).
#pragma once
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#ifdef __cpp_exceptions
#include <exception>
#endif

// Defines a function that Lua can load with package.loadlib. Its body gets `lua`.
#define MTMOD_FUNCTION(name)                                                                 \
    static void name##_body(mtmod::Call &lua);                                               \
    extern "C" __declspec(dllexport) int name(void *state) {                                 \
        mtmod::Call lua(state);                                                              \
        if (!lua.failed()) name##_body(lua);                                                 \
        return lua.finish();                                                                 \
    }                                                                                        \
    static void name##_body([[maybe_unused]] mtmod::Call &lua)

// Defines what the DLL does before a hot reload replaces it or the game quits; at most once
// in a DLL. Once it has worked, another call does nothing. Its body gets `lua` only for
// lua.fail().
#define MTMOD_SHUTDOWN                                                                       \
    static void mtmod_shutdown_body(mtmod::Call &lua);                                       \
    extern "C" __declspec(dllexport) int mtmod_shutdown(void *state) {                       \
        static bool done = false;                                                            \
        mtmod::Call lua(state);                                                              \
        if (!done && !lua.failed()) mtmod::detail::guarded(mtmod_shutdown_body, lua);        \
        if (!lua.failed()) {                                                                 \
            done = true;                                                                     \
            lua.push(true);                                                                  \
        }                                                                                    \
        return lua.finish();                                                                 \
    }                                                                                        \
    static void mtmod_shutdown_body([[maybe_unused]] mtmod::Call &lua)

namespace mtmod {

// Bytes with a length; may contain zero bytes. The layout of MSVC's std::string_view.
struct Text {
    const char *data = "";
    size_t size = 0;
    Text() = default;
    Text(const char *text) : data(text), size(strlen(text)) {}
    Text(const char *bytes, size_t length) : data(bytes), size(length) {}
};

namespace detail {

// Stands in for RC::LuaMadeSimple::Lua. The members used here read only its first field.
struct Self {
    void *state;
    void *rest[63];
};

template <class F> struct Pointer { using Type = F; };

// Name here, C signature of the member (x64), symbol in UE4SS.dll.
// internal/runtimevendor/native_test.go checks the symbols against the pinned UE4SS.
#define MTMOD_SYMBOLS(X)                                                                     \
    X(setNil, void (*)(const Self *), "?set_nil@Lua@LuaMadeSimple@RC@@QEBAXXZ")               \
    X(setText, void (*)(const Self *, const char *, size_t), "?set_string@Lua@LuaMadeSimple@RC@@QEBAXPEBD_K@Z") \
    X(setInteger, void (*)(const Self *, int64_t), "?set_integer@Lua@LuaMadeSimple@RC@@QEBAX_J@Z") \
    X(setNumber, void (*)(const Self *, double), "?set_number@Lua@LuaMadeSimple@RC@@QEBAXN@Z") \
    X(setBool, void (*)(const Self *, bool), "?set_bool@Lua@LuaMadeSimple@RC@@QEBAX_N@Z")     \
    X(isNil, bool (*)(const Self *, int), "?is_nil@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")          \
    X(isText, bool (*)(const Self *, int), "?is_string@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")      \
    X(isInteger, bool (*)(const Self *, int), "?is_integer@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")  \
    X(isNumber, bool (*)(const Self *, int), "?is_number@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")    \
    X(isBool, bool (*)(const Self *, int), "?is_bool@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")        \
    X(isFunction, bool (*)(const Self *, int), "?is_function@Lua@LuaMadeSimple@RC@@QEBA_NH@Z") \
    X(takeText, Text *(*)(const Self *, Text *, int), "?get_string@Lua@LuaMadeSimple@RC@@QEBA?AV?$basic_string_view@DU?$char_traits@D@std@@@std@@H@Z") \
    X(takeInteger, int64_t (*)(const Self *, int), "?get_integer@Lua@LuaMadeSimple@RC@@QEBA_JH@Z") \
    X(takeNumber, double (*)(const Self *, int), "?get_number@Lua@LuaMadeSimple@RC@@QEBANH@Z") \
    X(takeBool, bool (*)(const Self *, int), "?get_bool@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")     \
    X(top, int (*)(const Self *), "?get_stack_size@Lua@LuaMadeSimple@RC@@QEBAHXZ")            \
    X(insert, void (*)(const Self *, int, int), "?insert_value@Lua@LuaMadeSimple@RC@@QEBAXHH@Z") \
    X(remove, void (*)(const Self *, int), "?discard_value@Lua@LuaMadeSimple@RC@@QEBAXH@Z")   \
    X(pushGlobal, void (*)(const Self *, const Text *), "?prepare_function_call@Lua@LuaMadeSimple@RC@@QEBAXV?$basic_string_view@DU?$char_traits@D@std@@@std@@@Z") \
    X(call, void (*)(const Self *, int, int), "?call_function@Lua@LuaMadeSimple@RC@@QEBAXHH@Z")

struct Exports {
#define X(name, type, symbol) Pointer<type>::Type name;
    MTMOD_SYMBOLS(X)
#undef X
    const char *missing; // the first symbol that UE4SS.dll does not have
    bool searched;
};

inline const Exports &exports() {
    static Exports found{};
    if (!found.searched) {
        HMODULE ue4ss = GetModuleHandleW(L"UE4SS.dll");
#define X(name, type, symbol)                                                                \
    if (ue4ss)                                                                               \
        found.name = reinterpret_cast<Pointer<type>::Type>(                                  \
            reinterpret_cast<void *>(GetProcAddress(ue4ss, symbol)));                        \
    if (!found.name && !found.missing) found.missing = symbol;
        MTMOD_SYMBOLS(X)
#undef X
        found.searched = true;
    }
    return found;
}

} // namespace detail

// One call from Lua. The first problem ends up in Lua as `nil, message`.
class Call {
  public:
    static constexpr int MaxResults = 8;       // Lua gives a C function 20 free places and
    static constexpr int MaxCallArguments = 4; // UE4SS exports no way to ask for more.
    static constexpr int Result = 0;           // where call() leaves the callback's result

    // How many arguments Lua passed.
    int count() const { return arguments; }
    // False for nil and for an argument that was not passed.
    bool has(int index) const { return exists(index) && !ue4ss.isNil(&self, place(index)); }

    // The argument, counted from 1, or `Result`. A wrong type gives an empty value and
    // makes failed() true. The bytes of a text stay valid until your function returns, those
    // of `Result` until the next call().
    Text text(int index) {
        if (!check(index, ue4ss.isText, "a string")) return {};
        // UE4SS measures the text up to its first zero byte, so ask Lua for the length.
        Text rawlen("rawlen"), value;
        ue4ss.pushGlobal(&self, &rawlen);
        copy(place(index));
        ue4ss.call(&self, 1, 1);
        size_t size = static_cast<size_t>(ue4ss.takeInteger(&self, -1));
        copy(place(index));
        ue4ss.takeText(&self, &value, -1);
        return {value.data, size};
    }
    int64_t integer(int index) {
        if (!check(index, ue4ss.isInteger, "an integer")) return 0;
        copy(place(index));
        return ue4ss.takeInteger(&self, -1);
    }
    double number(int index) {
        if (!check(index, ue4ss.isNumber, "a number")) return 0;
        copy(place(index));
        return ue4ss.takeNumber(&self, -1);
    }
    bool boolean(int index) {
        if (!check(index, ue4ss.isBool, "a boolean")) return false;
        copy(place(index));
        return ue4ss.takeBool(&self, -1);
    }

    // Adds a return value; Lua gets them in this order, at most MaxResults.
    void push(Text value) { add(value); }
    void push(const char *value) { add(Text(value)); }
    void push(int64_t value) { add(value); }
    void push(int value) { add(static_cast<int64_t>(value)); }
    void push(double value) { add(value); }
    void push(bool value) { add(value); }
    void pushNil() { add(nullptr); }

    // Calls the Lua function in the given argument and waits for it. True if it worked:
    // read its first return value with text(lua.Result) and so on. If it raised an error,
    // failed() is true and Lua gets the message.
    template <class... Values> bool call(int function, Values... values) {
        static_assert(sizeof...(Values) <= MaxCallArguments, "too many callback arguments");
        if (!check(function, ue4ss.isFunction, "a function")) return false;
        // Lua's own pcall catches the error. Without it UE4SS throws a C++ exception
        // through this DLL.
        Text pcall("pcall");
        ue4ss.pushGlobal(&self, &pcall);
        copy(place(function));
        (put(values), ...);
        ue4ss.call(&self, 1 + static_cast<int>(sizeof...(Values)), 2);
        // On top now: worked, result. Move the result to its place.
        ue4ss.insert(&self, -1, place(Result));
        ue4ss.remove(&self, place(Result) + 1);
        ue4ss.remove(&self, -1);
        bool worked = ue4ss.takeBool(&self, -1);
        if (!worked) {
            Text message = ue4ss.isText(&self, place(Result)) ? text(Result) : Text("the callback failed without a message");
            fail(message);
        }
        return worked;
    }

    // Makes the call return `nil, message` to Lua, whatever was pushed. The first one counts.
    void fail(Text message) {
        if (failure) return;
        failure = true;
        problemSize = message.size < sizeof problem ? message.size : sizeof problem;
        memcpy(problem, message.data, problemSize);
    }
    bool failed() const { return failure; }

    // For MTMOD_FUNCTION.
    explicit Call(void *state) : self{state, {}}, ue4ss(detail::exports()) {
        if (ue4ss.missing) {
            char message[sizeof problem];
            int size = snprintf(message, sizeof message, "this UE4SS.dll is not supported by the DLL, it lacks %s", ue4ss.missing);
            fail({message, size < static_cast<int>(sizeof message) ? static_cast<size_t>(size) : sizeof message - 1});
            return;
        }
        arguments = ue4ss.top(&self);
        ue4ss.setNil(&self); // the place of `Result`, below the return values
    }
    Call(const Call &) = delete;
    Call &operator=(const Call &) = delete;
    int finish() {
        if (!failure) return results;
        // Without these two there is no way to tell Lua anything: it gets no values.
        if (!ue4ss.setNil || !ue4ss.setText) return 0;
        ue4ss.setNil(&self);
        ue4ss.setText(&self, problem, problemSize);
        return 2;
    }

  private:
    int place(int index) const { return index == Result ? arguments + 1 : index; }
    bool exists(int index) const { return index >= 0 && index <= arguments; }
    void copy(int from) { ue4ss.insert(&self, from, -1); }

    bool check(int index, bool (*is)(const detail::Self *, int), const char *expected) {
        if (failure) return false;
        if (exists(index) && is(&self, place(index))) return true;
        char message[80];
        int size = index == Result
            ? snprintf(message, sizeof message, "callback result: expected %s", expected)
            : snprintf(message, sizeof message, "argument %d: expected %s", index, expected);
        fail({message, static_cast<size_t>(size)});
        return false;
    }

    template <class Value> void add(Value value) {
        if (failure) return;
        if (results == MaxResults) return fail("the DLL returns too many values");
        put(value);
        ++results;
    }
    void put(Text value) { ue4ss.setText(&self, value.data, value.size); }
    void put(const char *value) { put(Text(value)); }
    void put(int64_t value) { ue4ss.setInteger(&self, value); }
    void put(int value) { ue4ss.setInteger(&self, value); }
    void put(double value) { ue4ss.setNumber(&self, value); }
    void put(bool value) { ue4ss.setBool(&self, value); }
    void put(decltype(nullptr)) { ue4ss.setNil(&self); }

    detail::Self self;
    const detail::Exports &ue4ss;
    int arguments = 0;
    int results = 0;
    bool failure = false;
    size_t problemSize = 0;
    char problem[256];
};

namespace detail {

// Runs the body. An exception becomes a failure; compilers can have them turned off.
inline void guarded(void (*body)(Call &), Call &lua) {
#ifdef __cpp_exceptions
    try {
        body(lua);
    } catch (const std::exception &problem) {
        lua.fail(problem.what());
    } catch (...) {
        lua.fail("an unknown C++ exception");
    }
#else
    body(lua);
#endif
}

} // namespace detail

} // namespace mtmod
