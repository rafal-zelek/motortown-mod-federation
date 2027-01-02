-- Starts the worker thread of the DLL and logs how far it got.
local function log(text)
    print("[hello-worker] " .. text .. "\n") -- goes to UE4SS.log
end

local start = assert(package.loadlib(mtmod_context.native_path, "worker_start"))
local count = assert(package.loadlib(mtmod_context.native_path, "worker_count"))

-- A DLL function may only be called from a timer or a hook, so not right here.
ExecuteInGameThread(function()
    start()
end)
LoopInGameThreadWithDelay(mtmod_context.config.interval_seconds * 1000, function()
    local number, reason = count()
    log(number and "the worker counted to " .. number or "no count: " .. tostring(reason))
end)
