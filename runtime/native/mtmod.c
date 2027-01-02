/* mtmod.dll: gives the DLLs of mods the plain C functions of native/mtmod.h.
 *
 * UE4SS.dll exports no lua_* function, but it exports the members of its C++ class
 * RC::LuaMadeSimple::Lua, which run UE4SS's own Lua under UE4SS's own lock. This file is the
 * only place that knows their names and layouts. A second copy of Lua is no way out: it does
 * not take that lock (https://github.com/UE4SS-RE/RE-UE4SS/issues/1476).
 */
#include "../../native/mtmod.h"
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <windows.h>

enum { MaxResults = 8, MaxValues = 4 }; /* Lua gives a C function 20 free places. */

/* MSVC's std::string_view. */
typedef struct {
    const char *data;
    size_t size;
} Text;

/* Stands in for RC::LuaMadeSimple::Lua. The members used here read only the first field. */
typedef struct {
    void *state;
    void *rest[63];
} Self;

/* Name here, result, arguments (x64), symbol in UE4SS.dll. */
#define SYMBOLS(X)                                                                           \
    X(getState, void *, (const Self *), "?get_lua_state@Lua@LuaMadeSimple@RC@@QEBAPEAUlua_State@@XZ") \
    X(setNil, void, (const Self *), "?set_nil@Lua@LuaMadeSimple@RC@@QEBAXXZ")                 \
    X(setText, void, (const Self *, const char *, size_t), "?set_string@Lua@LuaMadeSimple@RC@@QEBAXPEBD_K@Z") \
    X(setInteger, void, (const Self *, int64_t), "?set_integer@Lua@LuaMadeSimple@RC@@QEBAX_J@Z") \
    X(setNumber, void, (const Self *, double), "?set_number@Lua@LuaMadeSimple@RC@@QEBAXN@Z")  \
    X(setBool, void, (const Self *, bool), "?set_bool@Lua@LuaMadeSimple@RC@@QEBAX_N@Z")       \
    X(isNil, bool, (const Self *, int), "?is_nil@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")            \
    X(isText, bool, (const Self *, int), "?is_string@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")        \
    X(isInteger, bool, (const Self *, int), "?is_integer@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")    \
    X(isNumber, bool, (const Self *, int), "?is_number@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")      \
    X(isBool, bool, (const Self *, int), "?is_bool@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")          \
    X(isFunction, bool, (const Self *, int), "?is_function@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")  \
    X(takeText, Text *, (const Self *, Text *, int), "?get_string@Lua@LuaMadeSimple@RC@@QEBA?AV?$basic_string_view@DU?$char_traits@D@std@@@std@@H@Z") \
    X(takeInteger, int64_t, (const Self *, int), "?get_integer@Lua@LuaMadeSimple@RC@@QEBA_JH@Z") \
    X(takeNumber, double, (const Self *, int), "?get_number@Lua@LuaMadeSimple@RC@@QEBANH@Z")  \
    X(takeBool, bool, (const Self *, int), "?get_bool@Lua@LuaMadeSimple@RC@@QEBA_NH@Z")       \
    X(top, int, (const Self *), "?get_stack_size@Lua@LuaMadeSimple@RC@@QEBAHXZ")              \
    X(insert, void, (const Self *, int, int), "?insert_value@Lua@LuaMadeSimple@RC@@QEBAXHH@Z") \
    X(remove, void, (const Self *, int), "?discard_value@Lua@LuaMadeSimple@RC@@QEBAXH@Z")     \
    X(pushGlobal, void, (const Self *, const Text *), "?prepare_function_call@Lua@LuaMadeSimple@RC@@QEBAXV?$basic_string_view@DU?$char_traits@D@std@@@std@@@Z") \
    X(call, void, (const Self *, int, int), "?call_function@Lua@LuaMadeSimple@RC@@QEBAXHH@Z")

static struct {
#define X(name, result, arguments, symbol) result(*name) arguments;
    SYMBOLS(X)
#undef X
} ue4ss;

struct mtmod_call {
    Self self;
    int arguments;
    int results;
    int failure;
    size_t size;
    char message[512];
};

/* The stack of a call: the arguments, the result of `call`, the return values. */
static int place(const mtmod_call *call, int index) { return index == 0 ? call->arguments + 1 : index; }
static void copy(const mtmod_call *call, int from) { ue4ss.insert(&call->self, from, -1); }

static void fail(mtmod_call *call, const char *message, size_t size) {
    if (call->failure) return;
    call->failure = 1;
    call->size = size < sizeof call->message ? size : sizeof call->message;
    memcpy(call->message, message, call->size);
}

static int failed(mtmod_call *call) { return call->failure; }
static int count(mtmod_call *call) { return call->arguments; }

static void put(mtmod_call *call, const mtmod_value *value) {
    switch (value->kind) {
    case MTMOD_KIND_TEXT: ue4ss.setText(&call->self, value->text, value->size); break;
    case MTMOD_KIND_INTEGER: ue4ss.setInteger(&call->self, value->integer); break;
    case MTMOD_KIND_NUMBER: ue4ss.setNumber(&call->self, value->number); break;
    case MTMOD_KIND_BOOLEAN: ue4ss.setBool(&call->self, value->boolean != 0); break;
    default: ue4ss.setNil(&call->self);
    }
}

static void push(mtmod_call *call, const mtmod_value *value) {
    static const char many[] = "the DLL returns too many values";
    if (call->failure) return;
    if (call->results == MaxResults) {
        fail(call, many, sizeof many - 1);
        return;
    }
    put(call, value);
    ++call->results;
}

static int get(mtmod_call *call, int index, int kind, mtmod_value *value) {
    static const char *const expected[] = {"nil", "a string", "an integer", "a number", "a boolean", "a function"};
    const Self *self = &call->self;
    const int at = place(call, index);
    bool matches = index >= 0 && index <= call->arguments;
    if (kind == MTMOD_KIND_NIL) return !matches || ue4ss.isNil(self, at);
    if (call->failure) return 0;
    switch (kind) {
    case MTMOD_KIND_TEXT: matches = matches && ue4ss.isText(self, at); break;
    case MTMOD_KIND_INTEGER: matches = matches && ue4ss.isInteger(self, at); break;
    case MTMOD_KIND_NUMBER: matches = matches && ue4ss.isNumber(self, at); break;
    case MTMOD_KIND_BOOLEAN: matches = matches && ue4ss.isBool(self, at); break;
    case MTMOD_KIND_FUNCTION: matches = matches && ue4ss.isFunction(self, at); break;
    default: matches = false, kind = MTMOD_KIND_NIL;
    }
    if (!matches) {
        char message[80];
        int size = index == 0 ? snprintf(message, sizeof message, "callback result: expected %s", expected[kind])
                              : snprintf(message, sizeof message, "argument %d: expected %s", index, expected[kind]);
        fail(call, message, (size_t)size);
        return 0;
    }
    if (kind == MTMOD_KIND_FUNCTION) return 1;
    memset(value, 0, sizeof *value);
    value->kind = kind;
    if (kind == MTMOD_KIND_TEXT) {
        /* UE4SS measures a text up to its first zero byte, so ask Lua for the length. */
        const Text rawlen = {"rawlen", 6};
        Text text = {"", 0};
        ue4ss.pushGlobal(self, &rawlen);
        copy(call, at);
        ue4ss.call(self, 1, 1);
        value->size = (size_t)ue4ss.takeInteger(self, -1);
        copy(call, at);
        ue4ss.takeText(self, &text, -1);
        value->text = text.data;
        return 1;
    }
    copy(call, at);
    if (kind == MTMOD_KIND_INTEGER) value->integer = ue4ss.takeInteger(self, -1);
    if (kind == MTMOD_KIND_NUMBER) value->number = ue4ss.takeNumber(self, -1);
    if (kind == MTMOD_KIND_BOOLEAN) value->boolean = ue4ss.takeBool(self, -1);
    return 1;
}

static int callLua(mtmod_call *call, int function, const mtmod_value *values, int values_count) {
    static const char many[] = "too many callback arguments", silent[] = "the callback failed without a message";
    const Self *self = &call->self;
    const Text pcall = {"pcall", 5};
    if (!get(call, function, MTMOD_KIND_FUNCTION, NULL)) return 0;
    if (values_count > MaxValues) {
        fail(call, many, sizeof many - 1);
        return 0;
    }
    /* Lua's own pcall catches the error. Without it UE4SS throws a C++ exception through
     * the DLL. */
    ue4ss.pushGlobal(self, &pcall);
    copy(call, place(call, function));
    for (int i = 0; i < values_count; ++i) put(call, &values[i]);
    ue4ss.call(self, 1 + values_count, 2);
    /* On top now: worked, result. Move the result to its place. */
    ue4ss.insert(self, -1, place(call, 0));
    ue4ss.remove(self, place(call, 0) + 1);
    ue4ss.remove(self, -1);
    if (ue4ss.takeBool(self, -1)) return 1;
    mtmod_value message;
    if (ue4ss.isText(self, place(call, 0)) && get(call, 0, MTMOD_KIND_TEXT, &message))
        fail(call, message.text, message.size);
    else
        fail(call, silent, sizeof silent - 1);
    return 0;
}

static int run(void *lua, void (*body)(mtmod_call *, void *), void *data) {
    mtmod_call call = {.self = {.state = lua}};
    call.arguments = ue4ss.top(&call.self);
    ue4ss.setNil(&call.self); /* the place of a callback's result */
    body(&call, data);
    if (!call.failure) return call.results;
    ue4ss.setNil(&call.self);
    ue4ss.setText(&call.self, call.message, call.size);
    return 2;
}

/* What one DLL gets. It lives as long as the DLL: for good. */
static const mtmod_api *describeTo(const mtmod_value *mod, const mtmod_value *data) {
    mtmod_api *api = malloc(sizeof *api + mod->size + 1 + data->size + 1);
    if (!api) return NULL;
    char *folders = memcpy(api + 1, mod->text, mod->size + 1);
    const char *second = memcpy(folders + mod->size + 1, data->text, data->size + 1);
    *api = (mtmod_api){MTMOD_CONTRACT, run, count, get, push, callLua, fail, failed, folders, second};
    return api;
}

/* "4.0.0" from the version resource of the loaded UE4SS.dll. */
static void describe(HMODULE module, char *text, size_t size) {
    HRSRC resource = module ? FindResourceW(module, MAKEINTRESOURCEW(1), (LPCWSTR)RT_VERSION) : NULL;
    HGLOBAL loaded = resource ? LoadResource(module, resource) : NULL;
    const DWORD *words = loaded ? LockResource(loaded) : NULL;
    DWORD length = words ? SizeofResource(module, resource) / sizeof *words : 0;
    snprintf(text, size, module ? "of an unknown version" : "not loaded");
    for (DWORD i = 0; i + 3 < length; ++i) {
        if (words[i] != 0xFEEF04BD) continue; /* VS_FIXEDFILEINFO */
        snprintf(text, size, "%u.%u.%u", HIWORD(words[i + 2]), LOWORD(words[i + 2]), HIWORD(words[i + 3]));
        return;
    }
}

/* What keeps this UE4SS.dll from being used, or an empty text. Looks for everything at once,
 * so that the message names everything. */
static const char *problem(void *lua) {
    static char text[4096];
    static int searched;
    if (!searched) {
        HMODULE module = GetModuleHandleW(L"UE4SS.dll");
        char version[32], missing[3500] = "";
        size_t used = 0;
        describe(module, version, sizeof version);
#define X(name, result, arguments, symbol)                                                   \
    ue4ss.name = module ? (result(*) arguments)(void *)GetProcAddress(module, symbol) : NULL; \
    if (!ue4ss.name) used += (size_t)snprintf(missing + used, sizeof missing - used, "\n  %s", symbol);
        SYMBOLS(X)
#undef X
        if (used)
            snprintf(text, sizeof text, "Federation's mtmod.dll does not support this UE4SS (%s). It lacks:%s", version, missing);
        searched = 1;
        if (!used) {
            const Self self = {.state = lua};
            if (ue4ss.getState(&self) != lua)
                snprintf(text, sizeof text, "Federation's mtmod.dll does not support this UE4SS (%s). Its Lua object has another layout", version);
        }
    }
    return text;
}

static void attach(mtmod_call *call, void *data) {
    mtmod_value path, mod, folder, yes = {.kind = MTMOD_KIND_BOOLEAN, .boolean = 1};
    (void)data;
    if (!get(call, 1, MTMOD_KIND_TEXT, &path) || !get(call, 2, MTMOD_KIND_TEXT, &mod) ||
        !get(call, 3, MTMOD_KIND_TEXT, &folder)) return;
    /* Lua has loaded it under this name. This reference is never given back, so the DLL
     * stays in memory even if Lua closes. */
    HMODULE module = LoadLibraryA(path.text);
    const char *(*init)(const mtmod_api *) =
        module ? (const char *(*)(const mtmod_api *))(void *)GetProcAddress(module, "mtmod_init") : NULL;
    if (!init) {
        static const char none[] = "the DLL exports no mtmod_init";
        fail(call, none, sizeof none - 1);
        return;
    }
    const mtmod_api *api = describeTo(&mod, &folder);
    const char *refusal = api ? init(api) : "out of memory";
    if (refusal) fail(call, refusal, strlen(refusal));
    push(call, &yes);
}

/* For the Lua host: mtmod_attach(path, mod_root, data_root) gives the DLL of a mod the functions above. Returns
 * true, or nil and a message. */
MTMOD_EXPORT int mtmod_attach(void *lua) {
    const char *text = problem(lua);
    if (!*text) return run(lua, attach, NULL);
    /* Without these there is no way to tell Lua why. */
    if (!ue4ss.setNil || !ue4ss.setText) return 0;
    const Self self = {.state = lua};
    ue4ss.setNil(&self);
    ue4ss.setText(&self, text, strlen(text));
    return 2;
}
