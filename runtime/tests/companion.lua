-- Run via Lua 5.4/lupa with a fixture game root containing the real built payload.
local root, scripts = arg[1], arg[2]
local originalOpen = io.open
io.open = function(path, mode)
    if path:sub(1, 11) == "Z:/runtime/" then
        path = root .. "/state/" .. path:sub(12)
    end
    return originalOpen(path, mode)
end
local timers, hooks, cancelled = {}, {}, {}
local counter = 0
LoopInGameThreadWithDelay = function(delay, callback)
    counter = counter + 1
    timers[counter] = callback
    return counter
end
CancelDelayedAction = function(handle)
    timers[handle] = nil
    cancelled[handle] = true
end
RegisterHook = function(path, pre, post)
    counter = counter + 1
    hooks[counter] = { path, pre, post }
    return counter, counter
end
UnregisterHook = function(_, pre)
    hooks[pre] = nil
end
FindFirstOf = function()
    return nil
end
package.loadlib = function(path, symbol)
    assert(path:match("/native/production.dll$") and symbol == "mt_production_sample")
    return function() end
end
local json = assert(loadfile(scripts .. "/json.lua"))()
assert(json.decode('{"s":"\\ud83d\\ude80","b":false}').s == "🚀")
assert(not pcall(json.decode, '{"x":1,"x":2}'))
local Host = assert(loadfile(scripts .. "/host.lua"))()
local host = Host.new(root, json)
assert(not pcall(host.start, host), "missing authoritative runtime index was accepted")
local id = "rafal.production-export"
local old = host:prepare(id)
assert(next(timers) == nil and next(hooks) == nil, "staged callbacks escaped")
host:activate(old)
local oldTimers = {}
for handle in pairs(timers) do
    oldTimers[#oldTimers + 1] = handle
end
assert(#oldTimers == 2 and next(hooks), "real companion registrations missing")
for _, fn in pairs(timers) do
    fn()
end
local candidate = host:prepare(id, old)
assert(candidate.env.package.loaded.NativeProduction ~= nil)
assert(candidate.env.package.loaded ~= old.env.package.loaded, "require cache was shared")
old.active = false
host:activate(candidate)
host:close(old)
for _, handle in ipairs(oldTimers) do
    assert(cancelled[handle], "old callback owner not released")
end
assert(host.owners[id] == candidate and candidate.active and not old.active)
-- Actual dev transport consumes an operator request and replaces the owner.
assert(loadfile(scripts .. "/dev.lua"))()(host)
local poll = timers[counter]
local token = string.rep("a", 32)
local f = assert(io.open(root .. "/mtmod/control/reload-request.json", "w"))
f:write(json.encode({ protocol = 1, id = id, token = token, expires = os.time() + 30 }))
f:close()
poll()
local reply = assert(io.open(root .. "/mtmod/control/reload-" .. token .. ".json")):read("a")
assert(json.decode(reply).status == "ok", reply)
assert(host.owners[id] ~= candidate and not candidate.active)
-- A changed DLL is refused before a fresh package.loadlib call.
local owner = host.owners[id]
local file = assert(io.open(root .. "/mtmod/mods/" .. id .. "/native/production.dll", "ab"))
file:write("changed")
file:close()
local f = assert(io.open(root .. "/mtmod/control/reload-request.json", "w"))
f:write(json.encode({ protocol = 1, id = id, token = token, expires = os.time() + 30 }))
f:close()
poll()
local reply = assert(io.open(root .. "/mtmod/control/reload-" .. token .. ".json")):read("a")
assert(reply:find("restart required", 1, true), reply)
assert(host.owners[id] == owner and owner.active, "native refusal disturbed active mod")
-- An activation failure after the first timer and hook were registered must
-- cancel both candidate registrations and leave exactly the prior owner alive.
local function count(tableValue)
    local n = 0
    for _ in pairs(tableValue) do
        n = n + 1
    end
    return n
end
-- Restore source bytes so the next candidate reaches callback activation.
local nativePath = root .. "/mtmod/mods/" .. id .. "/native/production.dll"
local file = assert(io.open(nativePath, "wb"))
file:write(owner.native[nativePath])
file:close()
local normalTimer = LoopInGameThreadWithDelay
for attempt = 1, 2 do
    local calls = 0
    LoopInGameThreadWithDelay = function(delay, callback)
        calls = calls + 1
        if calls == 2 then
            error("fixture timer registration failed")
        end
        return normalTimer(delay, callback)
    end
    local file = assert(io.open(root .. "/mtmod/control/reload-request.json", "w"))
    file:write(json.encode({ protocol = 1, id = id, token = token, expires = os.time() + 30 }))
    file:close()
    poll()
    local response = json.decode(assert(io.open(root .. "/mtmod/control/reload-" .. token .. ".json")):read("a"))
    assert(response.status == "error" and response.message:find("fixture timer", 1, true))
    assert(host.owners[id] == owner and owner.active, "activation failure lost prior owner")
    assert(count(timers) == 3 and count(hooks) == 1, "failed activation leaked timers/hooks")
end
LoopInGameThreadWithDelay = normalTimer
for _, request in ipairs({
    json.encode({ protocol = 2, id = id, token = token, expires = os.time() + 30 }),
    json.encode({ protocol = 1, id = id .. "-other", token = token, expires = os.time() + 30 }),
    json.encode({ protocol = 1, id = id, token = token, expires = os.time() - 30 }),
    '{"token":"' .. token .. '",broken',
}) do
    local file = assert(io.open(root .. "/mtmod/control/reload-request.json", "w"))
    file:write(request)
    file:close()
    poll()
    local response = json.decode(assert(io.open(root .. "/mtmod/control/reload-" .. token .. ".json")):read("a"))
    assert(response.status == "error")
    assert(count(timers) == 3 and count(hooks) == 1, "invalid IPC changed registrations")
end
print(
    "Real Companion payload: isolated require, staged ownership, rollback, native refusal and malformed/protocol/exact-id IPC passed"
)
