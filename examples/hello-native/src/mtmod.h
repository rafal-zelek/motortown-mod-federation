/* The contract between Federation and a mod's DLL, in plain C. mtmod.hpp (C++) and rust/
 * are thin wrappers of it; docs/native-mods.md describes it for other languages.
 *
 * The DLL exports:
 *
 *   const char *mtmod_init(const mtmod_api *api)   once, when Lua loads the first function
 *   int NAME(void *lua)                            each function that Lua can call
 *   int mtmod_shutdown(void *lua)                  optional, before a hot reload and at exit
 */
#pragma once
#include <stddef.h>
#include <stdint.h>

/* Grows when fields are added at the end of mtmod_api. Nothing else ever changes. */
#define MTMOD_CONTRACT 1

enum {
    MTMOD_KIND_NIL,
    MTMOD_KIND_TEXT,
    MTMOD_KIND_INTEGER,
    MTMOD_KIND_NUMBER,
    MTMOD_KIND_BOOLEAN,
    MTMOD_KIND_FUNCTION
};

/* `kind` says which of the other fields counts. Text has a length and may hold zero bytes. */
typedef struct {
    int32_t kind;
    int32_t boolean;
    int64_t integer;
    double number;
    const char *text;
    size_t size;
} mtmod_value;

/* One call from Lua. Valid only until the body returns, and only on its thread. */
typedef struct mtmod_call mtmod_call;

typedef struct {
    int32_t contract;
    /* Runs `body` for the exported function that got `lua`. Return what this returns. */
    int (*run)(void *lua, void (*body)(mtmod_call *call, void *data), void *data);
    /* How many arguments Lua passed. */
    int (*count)(mtmod_call *call);
    /* Reads an argument, counted from 1, or with 0 the result of `call`. Returns 1, or
     * fails the call and returns 0 if it has another kind. MTMOD_KIND_NIL only asks whether it
     * is nil or missing. Text stays valid until the body returns, that of a result until
     * the next `call`. */
    int (*get)(mtmod_call *call, int index, int kind, mtmod_value *value);
    /* Adds a return value, at most 8. */
    void (*push)(mtmod_call *call, const mtmod_value *value);
    /* Calls the Lua function in an argument, with at most 4 values. Returns 1 if it worked. */
    int (*call)(mtmod_call *call, int function, const mtmod_value *values, int count);
    /* Makes Lua get `nil, message`, whatever was pushed. The first message counts. */
    void (*fail)(mtmod_call *call, const char *message, size_t size);
    int (*failed)(mtmod_call *call);
    /* The folder of the mod and the one for its data, as in mtmod_context. They stay valid. Do
     * not work them out from the path of the DLL: with hot reload on it runs from a copy. */
    const char *mod_root;
    const char *data_root;
} mtmod_api;

#ifdef _WIN32
#define MTMOD_EXPORT __declspec(dllexport)
#else
#define MTMOD_EXPORT __attribute__((visibility("default"), used))
#endif
