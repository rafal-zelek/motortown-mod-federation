-- Boot the actual installed entrypoint, including initial native staging.
local main, hotReload = arg[1], arg[2] == "hot-reload"
local timers = {}
local samples = 0
LoopInGameThreadWithDelay = function(_, fn)
    timers[#timers + 1] = fn
    return #timers
end
CancelDelayedAction = function() end
package.loadlib = function(path, symbol)
    if symbol == "mtmod_shutdown" then
        assert(hotReload, "shutdown looked up without hot reload")
        return nil, "no such export", "init"
    end
    assert(symbol == "fixture_sample", "declared generic C symbol not preserved")
    if hotReload then
        assert(path:match("/mtmod/mods/fixture%.startup/native/sample%.mtmod%-%d%.dll$"), "the DLL was not copied beside itself")
        local file = assert(io.open(path, "rb"))
        assert(file:read("a") == "harmless fixture bytes")
        file:close()
    else
        assert(path:match("/native/sample.dll$"), "native activation logic used without hot reload")
    end
    return function()
        samples = samples + 1
    end
end
assert(loadfile(main))()
assert(#timers == (hotReload and 2 or 1), "timer count differs")
timers[1]()
assert(samples == 1, "first boot sampler did not activate")

-- A well-formed reload request: only hot reload may consume and answer it.
local root = assert(main:gsub("\\", "/"):match("^(.*)/MotorTown/Binaries/Win64/ue4ss/"))
local token = string.rep("a", 32)
local requestPath = root .. "/mtmod/control/reload-request.json"
local request = assert(io.open(requestPath, "wb"))
assert(request:write(string.format(
    '{"protocol":1,"id":"fixture.startup","token":"%s","expires":%d}', token, os.time() + 60
)))
assert(request:close())
for index = 1, #timers do
    timers[index]()
end
local pending = io.open(requestPath, "rb")
local reply = io.open(root .. "/mtmod/control/reload-" .. token .. ".json", "rb")
if hotReload then
    assert(not pending and reply, "hot reload did not handle the request")
    assert(reply:read("a"):find('"status":"ok"', 1, true), "reload failed")
    reply:close()
    local before = samples
    timers[#timers]()
    assert(samples == before + 1, "reloaded sampler did not activate")
else
    assert(pending and not reply, "reload request honoured with hot reload off")
    pending:close()
end
print("Installed " .. arg[2] .. " entrypoint: first boot, native symbol and reload request passed")
