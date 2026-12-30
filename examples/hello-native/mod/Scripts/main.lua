-- Entry point. The host runs this file once when the server starts, and again
-- on `mtmod reload`.
local config = mtmod_context.config

local function log(text)
    print("[hello-native] " .. text .. "\n") -- goes to UE4SS.log
end

-- `greet` is the function exported by the DLL, see src/hello.cpp.
-- Not in pcall: the host raises here when a reload would need a server restart.
local greet, problem = package.loadlib(mtmod_context.native_path, "hello_greet")
if not greet then
    log("cannot load the DLL, so no greeting: " .. tostring(problem))
    return
end

-- A DLL function may only be called from a timer or a hook.
LoopInGameThreadWithDelay(config.interval_seconds * 1000, function()
    local text, reason = greet(config.name)
    log(text or ("no greeting: " .. (reason or "the DLL cannot talk to this UE4SS")))
end)
