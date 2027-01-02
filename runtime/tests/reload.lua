-- Reload of one mod through the operator request file: isolation between
-- generations, ownership, rollback, native refusal and request validation.
local root, scripts = arg[1], arg[2]
local timers, hooks = {}, {}
local counter = 0
LoopInGameThreadWithDelay = function(_, callback)
    counter = counter + 1
    timers[counter] = callback
    return counter
end
CancelDelayedAction = function(handle)
    timers[handle] = nil
end
RegisterHook = function(path, pre)
    counter = counter + 1
    hooks[counter] = { path, pre }
    return counter, counter
end
UnregisterHook = function(_, pre)
    hooks[pre] = nil
end
local samples = 0
package.loadlib = function(path, symbol)
    if symbol == "mtmod_shutdown" then
        return nil, "no such export", "init"
    end
    assert(path:match("/native/sample.dll$") and symbol == "fixture_sample")
    return function()
        samples = samples + 1
    end
end
local function count(values)
    local n = 0
    for _ in pairs(values) do
        n = n + 1
    end
    return n
end
local function write(path, text, mode)
    local file = assert(io.open(path, mode or "wb"))
    assert(file:write(text))
    assert(file:close())
end

local json = assert(loadfile(scripts .. "/json.lua"))()
assert(json.decode('{"s":"\\ud83d\\ude80","b":false}').s == "🚀")
assert(not pcall(json.decode, '{"x":1,"x":2}'))
local Host = assert(loadfile(scripts .. "/host.lua"))()
local host = Host.new(root, json)
assert(not pcall(host.start, host), "missing authoritative runtime index was accepted")

local id = "fixture.reload"
local old = host:prepare(id)
-- Before activation timers are held and the registered hook stays silent.
assert(next(timers) == nil and count(hooks) == 1, "staged timers escaped")
host:activate(old)
assert(count(timers) == 2 and count(hooks) == 1, "registrations missing or doubled")
for _, fn in pairs(timers) do
    fn()
end
assert(samples == 1)
local oldTimers = {}
for handle in pairs(timers) do
    oldTimers[#oldTimers + 1] = handle
end

assert(loadfile(scripts .. "/dev.lua"))()(host)
local poll = timers[counter]
local token = string.rep("a", 32)
local function send(request)
    write(root .. "/mtmod/control/reload-request.json", request)
    poll()
    local file = assert(io.open(root .. "/mtmod/control/reload-" .. token .. ".json"))
    local response = json.decode(file:read("a"))
    file:close()
    return response
end
local function reload(fields)
    local request = { protocol = Host.PROTOCOL, id = id, token = token, expires = os.time() + 30 }
    for key, value in pairs(fields or {}) do
        request[key] = value
    end
    return send(json.encode(request))
end

local response = reload()
assert(response.status == "ok", response.message)
local owner = host.owners[id]
assert(owner ~= old and owner.active and not old.active)
assert(owner.env.state ~= old.env.state, "require cache was shared")
for _, handle in ipairs(oldTimers) do
    assert(timers[handle] == nil, "old callback owner not released")
end
-- The poller, two timers and one hook.
assert(count(timers) == 3 and count(hooks) == 1, "reload leaked registrations")

local function unchanged(what)
    assert(host.owners[id] == owner and owner.active, what .. " disturbed the active mod")
    assert(count(timers) == 3 and count(hooks) == 1, what .. " changed registrations")
end
-- Without the hot-reload native loader a changed library needs a restart.
local nativePath = root .. "/mtmod/mods/" .. id .. "/native/sample.dll"
write(nativePath, "changed", "ab")
response = reload()
assert(response.status == "error" and response.message:find("restart required", 1, true))
unchanged("native refusal")
write(nativePath, owner.native[nativePath])

-- An activation failure after the first timer and the hook were registered
-- must leave exactly the prior owner alive.
local normalTimer = LoopInGameThreadWithDelay
for _ = 1, 2 do
    local calls = 0
    LoopInGameThreadWithDelay = function(delay, callback)
        calls = calls + 1
        assert(calls ~= 2, "fixture timer registration failed")
        return normalTimer(delay, callback)
    end
    response = reload()
    assert(response.status == "error" and response.message:find("fixture timer", 1, true))
    unchanged("activation failure")
end
LoopInGameThreadWithDelay = normalTimer

for _, fields in ipairs({
    { protocol = Host.PROTOCOL + 1 },
    { id = id .. "-other" },
    { expires = os.time() - 30 },
}) do
    assert(reload(fields).status == "error")
    unchanged("invalid request")
end
assert(send('{"token":"' .. token .. '",broken').status == "error")
unchanged("malformed request")

host:close(owner)
assert(count(timers) == 1 and next(hooks) == nil, "unload left registrations")
print("Reload: isolated require, staged ownership, rollback, native refusal and request validation passed")
