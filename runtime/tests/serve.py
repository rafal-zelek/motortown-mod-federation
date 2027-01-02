"""Stand-in for the game: run the installed Lua host until standard input closes.

It reads the game folder as the game would and answers `mtmod reload`. The game
world is empty, hooks never fire and a DLL is opened but not executed.
"""
import argparse
from pathlib import Path
import sys
import threading
import time

from lupa.lua54 import LuaRuntime

WORLD = """
local timers, count = {}, 0
local function schedule(repeats)
    return function(delay, callback)
        count = count + 1
        timers[count] = { run = callback, repeats = repeats, delay = delay or 0, due = now() + (delay or 0) }
        return count
    end
end
LoopInGameThreadWithDelay = schedule(true)
LoopInGameThreadAfterFrames = schedule(true)
ExecuteInGameThreadWithDelay = schedule(false)
ExecuteInGameThreadAfterFrames = schedule(false)
ExecuteInGameThread = function(callback) schedule(false)(0, callback) end
CancelDelayedAction = function(handle) timers[handle] = nil end
RegisterHook = function() count = count + 1 return count, count end
UnregisterHook = function() end
FindFirstOf = function() end
FindAllOf = function() end
StaticFindObject = function() end
package.loadlib = function(path, symbol)
    assert(io.open(path, "rb")):close()
    if symbol == "mtmod_shutdown" then return nil, "no such export", "init" end
    return function() return 0 end
end
print = function(...)
    local parts = table.pack(...)
    for i = 1, parts.n do parts[i] = tostring(parts[i]) end
    emit((table.concat(parts, "\\t"):gsub("\\n$", "")))
end
return function()
    local due = {}
    for handle, timer in pairs(timers) do
        if timer.due <= now() then due[#due + 1] = handle end
    end
    table.sort(due)
    for _, handle in ipairs(due) do
        local timer = timers[handle]
        if timer then
            if timer.repeats then timer.due = now() + timer.delay else timers[handle] = nil end
            local ok, err = pcall(timer.run)
            if not ok then print("callback error: " .. tostring(err)) end
        end
    end
end
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path, help="game folder")
    root = parser.parse_args().root.resolve()
    lua = LuaRuntime()
    lua.globals().now = lambda: time.monotonic() * 1000
    lua.globals().emit = lambda text: print(text, flush=True)
    tick = lua.execute(WORLD)
    entry = root / "MotorTown/Binaries/Win64/ue4ss/Mods/MTModHost/Scripts/main.lua"
    lua.eval("function(path) assert(loadfile(path))() end")(entry.as_posix())
    print("host started", flush=True)
    closed = threading.Event()
    threading.Thread(target=lambda: (sys.stdin.read(), closed.set()), daemon=True).start()
    while not closed.wait(0.02):
        tick()


if __name__ == "__main__":
    main()
