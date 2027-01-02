-- Calls the DLL once per interval and logs how many calls there were, over all starts.
local function log(text)
    print("[hello-rust-sqlite] " .. text .. "\n") -- goes to UE4SS.log
end

local start = assert(package.loadlib(mtmod_context.native_path, "counter_start"))
local add = assert(package.loadlib(mtmod_context.native_path, "counter_add"))

-- A DLL function may only be called from a timer or a hook, so not right here.
ExecuteInGameThread(function()
    local _, problem = start(mtmod_context.data_root)
    if problem then
        log("cannot start: " .. problem)
    end
end)
LoopInGameThreadWithDelay(mtmod_context.config.interval_seconds * 1000, function()
    local total, problem = add()
    log(total and "call " .. total or "no total: " .. tostring(problem))
end)
