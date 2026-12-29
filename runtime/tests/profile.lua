-- Boot the actual installed profile entrypoint, including initial native staging.
local main, profile = arg[1], arg[2]
local timers = {}
local samples = 0
LoopInGameThreadWithDelay = function(_, fn)
    timers[#timers + 1] = fn
    return #timers
end
CancelDelayedAction = function() end
package.loadlib = function(path, symbol)
    assert(symbol == "fixture_sample", "declared generic C symbol not preserved")
    if profile == "dev" then
        assert(path:find("/mtmod/control/native-", 1, true), "first boot did not stage native generation")
        local file = assert(io.open(path, "rb"))
        assert(file:read("a") == "harmless fixture bytes")
        file:close()
    else
        assert(path:match("/native/sample.dll$"), "production unexpectedly used native activation logic")
    end
    return function()
        samples = samples + 1
    end
end
assert(loadfile(main))()
assert(#timers == (profile == "dev" and 2 or 1), "profile timer count differs")
timers[1]()
assert(samples == 1, "first boot sampler did not activate")
print("Installed " .. profile .. " profile first-boot entrypoint and generic native symbol passed")
