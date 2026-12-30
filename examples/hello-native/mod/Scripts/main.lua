-- Entry point. The host runs this file once when the server starts, and again
-- on `mtmod reload`.
local config = mtmod_context.config
local data = mtmod_context.data_root .. "/"

local function log(text)
    print("[hello-native] " .. text .. "\n") -- goes to UE4SS.log
end

-- Returns the function exported by the DLL, or nil and the reason.
local function load_greet()
    local file, problem = io.open(mtmod_context.native_path, "rb")
    if not file then
        return nil, problem
    end
    file:close()
    -- Not in pcall: the host raises here when a reload would need a server restart.
    return package.loadlib(mtmod_context.native_path, "hello_greet")
end

-- The DLL cannot take arguments or return values: see src/hello.cpp.
local function greet(call, name)
    local file, problem = io.open(data .. "name.txt", "wb")
    if not file then
        return nil, problem
    end
    file:write(name)
    file:close()
    os.remove(data .. "greeting.txt") -- never log an old answer

    call()

    file = io.open(data .. "greeting.txt", "rb")
    if not file then
        return nil, "the DLL wrote no greeting.txt"
    end
    local text = file:read("a")
    file:close()
    return text
end

local call, problem = load_greet()
if not call then
    log("cannot load the DLL, so no greeting: " .. tostring(problem))
    return
end

-- A DLL function may only be called from a timer or a hook.
LoopInGameThreadWithDelay(config.interval_seconds * 1000, function()
    local text, reason = greet(call, config.name)
    log(text or ("no greeting: " .. reason))
end)
