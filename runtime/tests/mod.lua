-- Payload-agnostic smoke test: the host loads and activates a real mod, gives it
-- its context and releases everything on reload and unload. The game world is
-- empty, so this says nothing about what the mod does in game.
local root, scripts, id = arg[1], arg[2], arg[3]
local timers, hooks, reports = {}, {}, {}
local counter = 0
local function schedule(repeats)
    return function(_, callback)
        counter = counter + 1
        timers[counter] = { run = callback, repeats = repeats }
        return counter
    end
end
LoopInGameThreadWithDelay = schedule(true)
LoopInGameThreadAfterFrames = schedule(true)
ExecuteInGameThreadWithDelay = schedule(false)
ExecuteInGameThreadAfterFrames = schedule(false)
ExecuteInGameThread = function(callback)
    schedule(false)(nil, callback)
end
CancelDelayedAction = function(handle)
    timers[handle] = nil
end
RegisterHook = function(path)
    counter = counter + 1
    hooks[counter] = path
    return counter, counter
end
UnregisterHook = function(_, pre)
    hooks[pre] = nil
end
FindFirstOf = function() end
FindAllOf = function() end
StaticFindObject = function() end
package.loadlib = function(_, symbol)
    if symbol == "mtmod_shutdown" then
        return nil, "no such export", "init"
    end
    return function() end
end
local realPrint = print
print = function(...)
    reports[#reports + 1] = table.concat({ ... }, " ")
end

-- A few game-thread passes, so that registrations made from callbacks happen.
local function tick(poll)
    local failures = {}
    for _ = 1, 3 do
        local due = {}
        for handle, timer in pairs(timers) do
            if handle ~= poll then
                due[#due + 1] = handle
            end
        end
        table.sort(due)
        for _, handle in ipairs(due) do
            local timer = timers[handle]
            if timer then
                if not timer.repeats then
                    timers[handle] = nil
                end
                local ok, err = pcall(timer.run)
                if not ok then
                    failures[#failures + 1] = tostring(err)
                end
            end
        end
    end
    return failures
end
local function live()
    local n = 0
    for _ in pairs(timers) do
        n = n + 1
    end
    for _ in pairs(hooks) do
        n = n + 1
    end
    return n
end

local json = assert(loadfile(scripts .. "/json.lua"))()
local Host = assert(loadfile(scripts .. "/host.lua"))()
local host = Host.new(root, json)
host:start()
local owner = host.owners[id]
assert(owner and owner.active, "mod is inactive: " .. tostring(host.failed[id]))

local context = owner.env.mtmod_context
local file = assert(io.open(root .. "/mtmod/config/" .. id .. ".json"))
local effective = json.decode(file:read("a"))
file:close()
assert(context.data_root == root .. "/mtmod/data/" .. id)
assert(context.mod_root == root .. "/mtmod/mods/" .. id and context.game_root == root)
assert(json.encode(context.features) == json.encode(effective.features))
assert(json.encode(context.config) == json.encode(effective.config))

local failures = tick()
local registered = live()
assert(
    registered > 0,
    "the mod registered no hook or timer; its output:\n" .. table.concat(reports, "")
)

assert(loadfile(scripts .. "/dev.lua"))()(host)
local poll = counter
local token = string.rep("a", 32)
local request = assert(io.open(root .. "/mtmod/control/reload-request.json", "wb"))
request:write(json.encode({ protocol = Host.PROTOCOL, id = id, token = token, expires = os.time() + 30 }))
request:close()
timers[poll].run()
local reply = assert(io.open(root .. "/mtmod/control/reload-" .. token .. ".json"))
local response = json.decode(reply:read("a"))
reply:close()
assert(response.status == "ok", response.message)
assert(host.owners[id] ~= owner and not owner.active)
tick(poll)
for _, item in ipairs(owner.registrations) do
    assert(not item.live, "the replaced generation kept a registration")
end
host:close(host.owners[id])
timers[poll] = nil
assert(live() == 0, "unload left " .. live() .. " registrations")

for _, message in ipairs(failures) do
    realPrint("note: callback error in the empty test world: " .. message)
end
realPrint(string.format("Mod %s: loaded, %d registrations, reloaded and unloaded cleanly", id, registered))
