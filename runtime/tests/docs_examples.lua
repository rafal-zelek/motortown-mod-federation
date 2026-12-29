-- Runs one example of docs/lua-api.md under the real host and compares what it
-- prints with the log shown below it. Lines in round brackets are events that
-- this fake game performs. The fakes follow the UE4SS 4.0.0 source: whole-number
-- delays, two hook ids, callback parameters behind get(), refusal of a function
-- that does not exist.
local root, scripts, id, title = arg[1], arg[2], arg[3], arg[4]
local expected = {}
for line in (arg[5] .. "\n"):gmatch("(.-)\n") do
    expected[#expected + 1] = line
end
-- The temporary folder is shown as /server.
local function shown(text)
    return (text:gsub(root:gsub("%p", "%%%0"), "/server"))
end
local FRAME = 20 -- milliseconds
local now, handles, timers, hooks = 0, 0, {}, {}
local log, partial, seen = {}, "", 0

local function fail(message)
    error(title .. ": " .. message .. "\nlog so far:\n" .. table.concat(log, "\n"), 0)
end
print = function(text)
    partial = partial .. shown(text)
    partial = partial:gsub("(.-)\n", function(line)
        log[#log + 1] = line
        return ""
    end)
end
-- Error positions name the installed file, as they would on a server.
loadfile = function(path, mode, env)
    local file, problem = io.open(path, "rb")
    if not file then
        return nil, problem
    end
    local text = file:read("a")
    file:close()
    return load(text, "@" .. shown(path), mode, env)
end

local function schedule(unit, repeats)
    return function(delay, callback)
        assert(math.type(delay) == "integer", "UE4SS takes whole numbers only")
        assert(type(callback) == "function")
        handles = handles + 1
        local wait = unit * delay
        timers[handles] = { run = callback, due = now + wait, wait = repeats and wait }
        return handles
    end
end
LoopInGameThreadWithDelay = schedule(1, true)
ExecuteInGameThreadWithDelay = schedule(1, false)
LoopInGameThreadAfterFrames = schedule(FRAME, true)
ExecuteInGameThreadAfterFrames = schedule(FRAME, false)
EngineTickAvailable = true
ExecuteInGameThread = function(callback)
    schedule(1, false)(0, callback)
end
CancelDelayedAction = function(handle)
    assert(math.type(handle) == "integer")
    local found = timers[handle] ~= nil
    timers[handle] = nil
    return found
end

local PLAYER_LEFT = "/Script/MotorTown.MTCompanySystem:OnPlayerStateRemoved"
RegisterHook = function(path, before, after)
    if path ~= PLAYER_LEFT then
        error("Tried to register a hook with Lua function 'RegisterHook' but no UFunction "
            .. "with the specified name was found.\nFunction Name: " .. path, 0)
    end
    handles = handles + 2
    hooks[#hooks + 1] = { path = path, before = before, after = after, pre = handles - 1, post = handles }
    return handles - 1, handles
end
UnregisterHook = function(path, pre, post)
    for index, hook in ipairs(hooks) do
        if hook.path == path and hook.pre == pre and hook.post == post then
            table.remove(hooks, index)
            return
        end
    end
    error("unknown hook")
end

local function object(name)
    return {
        IsValid = function() return true end,
        GetFullName = function() return name end,
    }
end
local function parameter(value)
    return { get = function() return value end }
end
-- The world appears two seconds after the server starts.
FindFirstOf = function(class)
    if class == "MotorTownGameState" and now >= 2000 then
        return object("<name of the game state>")
    end
end
package.loadlib = function(path, symbol)
    assert(path == root .. "/mtmod/mods/" .. id .. "/native/sample.dll" and symbol == "exported_function")
    return function()
        print("[sample.dll] called\n")
    end
end

local function tick()
    now = now + FRAME
    local due = {}
    for handle, timer in pairs(timers) do
        if timer.due <= now then
            due[#due + 1] = handle
        end
    end
    table.sort(due)
    for _, handle in ipairs(due) do
        local timer = timers[handle]
        if timer then
            timers[handle] = nil
            if timer.wait then
                timer.due = now + timer.wait
                timers[handle] = timer
            end
            local ok, problem = pcall(timer.run)
            if not ok then
                fail("callback error: " .. tostring(problem))
            end
        end
    end
end

local json = assert(loadfile(scripts .. "/json.lua", "t", _G))()
local Host = assert(loadfile(scripts .. "/host.lua", "t", _G))()
local host = Host.new(root, json)

local events = {}
events["(a player leaves)"] = function()
    local system, player = parameter(object("<company system>")), parameter(object("<name of the player object>"))
    for _, name in ipairs({ "before", "after" }) do
        for _, hook in ipairs({ table.unpack(hooks) }) do
            if hook[name] then
                hook[name](system, player)
            end
        end
    end
end
events["(reload)"] = function()
    local old = host.owners[id]
    local token = string.rep("a", 32)
    local request = assert(io.open(root .. "/mtmod/control/reload-request.json", "wb"))
    request:write(json.encode({ protocol = Host.PROTOCOL, id = id, token = token, expires = os.time() + 30 }))
    request:close()
    for _ = 1, 20 do
        tick()
    end
    local reply = assert(io.open(root .. "/mtmod/control/reload-" .. token .. ".json"))
    local response = json.decode(reply:read("a"))
    reply:close()
    if response.status ~= "ok" or host.owners[id] == old then
        fail("reload: " .. tostring(response.message))
    end
end

host:start()
assert(loadfile(scripts .. "/dev.lua", "t", _G))()(host)

local open = expected[#expected] == "..."
if open then
    expected[#expected] = nil
end
for _, line in ipairs(expected) do
    if line:match("^%(.*%)$") then
        if seen < #log then
            fail("unexpected line before " .. line)
        end
        local event = events[line] or fail("unknown event " .. line)
        event()
    else
        local limit = now + 120000
        while seen == #log and now < limit do
            tick()
        end
        seen = seen + 1
        if log[seen] ~= line then
            fail("expected line " .. line)
        end
    end
end
if not open then
    for _ = 1, 500 do
        tick()
    end
    if seen < #log then
        fail("more lines than documented")
    end
end
if partial ~= "" then
    fail("a message without a line end: " .. partial)
end

-- The names the page lists as refused.
for name in arg[6]:gmatch("%S+") do
    local owner = assert(host.owners[id], title .. ": inactive")
    local ok, problem = pcall(owner.env[name])
    if ok or not tostring(problem):find("unsupported unowned API: " .. name, 1, true) then
        fail(name .. " is not refused")
    end
end
