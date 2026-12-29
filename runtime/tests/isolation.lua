-- One mod that fails to load or start stays inactive without taking the others down.
local root, scripts = arg[1], arg[2]
local timers, hooks, reports = {}, {}, {}
local counter = 0
LoopInGameThreadWithDelay = function(delay, callback)
    assert(delay ~= 13, "fixture timer registration failed")
    counter = counter + 1
    timers[counter] = callback
    return counter
end
CancelDelayedAction = function(handle)
    timers[handle] = nil
end
RegisterHook = function(path)
    assert(path ~= "/Script/Fixture:Refused", "fixture hook refused")
    counter = counter + 1
    hooks[counter] = path
    return counter, counter
end
UnregisterHook = function(_, pre)
    hooks[pre] = nil
end
local realPrint = print
print = function(message)
    reports[#reports + 1] = message
end
local function count(values)
    local n = 0
    for _ in pairs(values) do
        n = n + 1
    end
    return n
end
local function write(path, text)
    local file = assert(io.open(path, "wb"))
    assert(file:write(text))
    assert(file:close())
end
local json = assert(loadfile(scripts .. "/json.lua"))()
local Host = assert(loadfile(scripts .. "/host.lua"))()
local host = Host.new(root, json)
host:start()

local function reported(id)
    local found = {}
    for _, message in ipairs(reports) do
        if message:find("mod " .. id .. " is inactive", 1, true) then
            found[#found + 1] = message
        end
    end
    assert(#found == 1, id .. " reported " .. #found .. " times")
    assert(host.owners[id] == nil, id .. " is active")
    return found[1]
end
assert(reported("bad.load"):find("cannot open fixture data", 1, true))
assert(reported("bad.native"):find("native library outside declared entrypoint", 1, true))
assert(reported("bad.start"):find("fixture timer registration failed", 1, true))
assert(reported("bad.hook"):find("fixture hook refused", 1, true))
assert(reported("dependent.direct"):find("dependency bad.load is not active", 1, true))
assert(reported("dependent.indirect"):find("dependency dependent.direct is not active", 1, true))
assert(#reports == 6, "unexpected report count " .. #reports)
assert(host.owners["good.first"].active and host.owners["good.last"].active)
assert(host.owners["good.dependent"].active, "dependent of a healthy mod is inactive")
-- good.optional handled a refused hook itself, at load and again once active.
local optional = host.owners["good.optional"]
assert(optional.active and optional.env.refusal:find("fixture hook refused", 1, true))
-- Only the four healthy mods hold registrations: one hook and one timer each.
assert(count(timers) == 4 and count(hooks) == 4, "failed mods left registrations")
local registrations = #optional.registrations
assert(not pcall(optional.env.RegisterHook, "/Script/Fixture:Refused", function() end))
assert(#optional.registrations == registrations, "refused hook was recorded")
assert(rawget(_G, "leaked") == nil, "failed mod globals escaped")

for _, id in ipairs({ "good.first", "good.last" }) do
    local context = host.owners[id].env.mtmod_context
    assert(context.data_root == root .. "/mtmod/data/" .. id, context.data_root)
    assert(context.runtime_version == Host.VERSION and context.protocol == Host.PROTOCOL)
    assert(context.runtime_root == nil and context.version == nil)
end
-- good.last has no data directory on disk; it started anyway.
assert(not io.open(root .. "/mtmod/data/good.last/probe", "wb"))
for _, id in ipairs({ "..", "a/b", "a\\b", "Good.first", "good.", "" }) do
    assert(not pcall(host.prepare, host, id), "accepted mod id " .. id)
end

-- A failing hot reload keeps the previous version and every other mod.
assert(loadfile(scripts .. "/dev.lua"))()(host)
local poll = timers[counter]
local token = string.rep("c", 32)
local function reload(id)
    write(
        root .. "/mtmod/control/reload-request.json",
        json.encode({ protocol = Host.PROTOCOL, id = id, token = token, expires = os.time() + 30 })
    )
    poll()
    local file = assert(io.open(root .. "/mtmod/control/reload-" .. token .. ".json"))
    local response = json.decode(file:read("a"))
    file:close()
    return response
end
local before = { host.owners["good.first"], host.owners["good.last"], host.owners["good.dependent"] }
local main = root .. "/mtmod/mods/good.first/Scripts/main.lua"
for _, source in ipairs({
    'error("broken reload")',
    'RegisterHook("/Script/Fixture:Call", function() end) error("broken after a hook")',
    'RegisterHook("/Script/Fixture:Refused", function() end)',
    "LoopInGameThreadWithDelay(13, function() end)",
}) do
    write(main, source)
    assert(reload("good.first").status == "error")
    assert(host.owners["good.first"] == before[1] and before[1].active)
    assert(host.owners["good.last"] == before[2] and before[2].active)
    assert(host.owners["good.dependent"] == before[3] and before[3].active)
    assert(count(timers) == 5 and count(hooks) == 4, "failed reload changed registrations")
end
local response = reload("bad.load")
assert(response.status == "error" and response.message:find("cannot open fixture data", 1, true), response.message)

-- A broken index is not a mod failure: the host stops.
for _, index in ipairs({
    '{"version":2,"mods":[]}',
    '{"version":1,"mods":["good.last","good.last"]}',
    '{"version":1,"mods":["good.last","../x"]}',
}) do
    write(root .. "/mtmod/runtime-index.json", index)
    local fresh = Host.new(root, json)
    assert(not pcall(fresh.start, fresh), "accepted " .. index)
    assert(next(fresh.owners) == nil, "a mod started from a broken index")
end
realPrint("Failure isolation: load, native, start, dependency and reload failures stayed per mod")
