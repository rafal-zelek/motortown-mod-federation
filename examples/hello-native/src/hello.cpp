// The DLL of the hello-native example. mtmod.hpp explains what a DLL and Lua can exchange.
#include "mtmod.hpp"
#include <stdio.h>

// greet(name) returns the greeting.
MTMOD_FUNCTION(hello_greet) {
    mtmod::Text name = lua.text(1);
    if (lua.failed()) return; // Lua gets nil and the reason

    char greeting[256];
    int size = snprintf(greeting, sizeof greeting, "Hello, %.*s, from C++",
                        static_cast<int>(name.size < 200 ? name.size : 200), name.data);
    lua.push(mtmod::Text(greeting, static_cast<size_t>(size)));
}
