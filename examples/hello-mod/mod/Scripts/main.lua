-- Entry point. The host runs this file once when the server starts, and again
-- on `mtmod reload`.
local counter = require("counter") -- Scripts/counter.lua

local config = mtmod_context.config
local features = mtmod_context.features

local function log(text)
    print("[hello-mod] " .. text .. "\n") -- goes to UE4SS.log
end

log("loaded, message every " .. config.interval_seconds .. " s")

if features.count_starts then
    -- data_root belongs to this mod and survives updates.
    local starts, problem = counter.increment(mtmod_context.data_root .. "/starts.txt")
    if starts then
        log("start number " .. starts)
    else
        log("cannot save the counter: " .. problem) -- never stop the mod for this
    end
end

-- Runs on the game thread, so game objects are safe to use here.
-- The host cancels this timer on reload: there is nothing to clean up.
LoopInGameThreadWithDelay(config.interval_seconds * 1000, function()
    log(config.message)
end)
