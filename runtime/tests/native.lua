-- Harmless native libraries export a stateless Lua C function writing a marker.
local root, scripts, nextBinary, badBinary = arg[1], arg[2], arg[3], arg[4]
local timers = {}
local counter = 0
LoopInGameThreadWithDelay = function(_, fn)
    counter = counter + 1
    timers[counter] = fn
    return counter
end
CancelDelayedAction = function(handle)
    timers[handle] = nil
end
local json = assert(loadfile(scripts .. "/json.lua"))()
local Host = assert(loadfile(scripts .. "/host.lua"))()
local native = assert(loadfile(scripts .. "/native-reload.lua"))()(root, package.loadlib)
local host = Host.new(root, json, nil, native)
local id = "fixture.sampler"
local owner = host:prepare(id)
host:activate(owner)
assert(loadfile(scripts .. "/dev.lua"))()(host)
local poll = timers[counter]
local function contents(path)
    local f = assert(io.open(path, "rb"))
    local text = f:read("a")
    f:close()
    return text
end
local function activeTimers()
    local count = 0
    for _ in pairs(timers) do
        count = count + 1
    end
    return count
end
local function sample()
    for handle, fn in pairs(timers) do
        if fn ~= poll then
            fn()
        end
    end
    return contents(root .. "/marker")
end
assert(sample() == "first")
local function request(binary, token)
    local f = assert(io.open(root .. "/mtmod/mods/" .. id .. "/native/sample.dll", "wb"))
    f:write(contents(binary))
    f:close()
    local f = assert(io.open(root .. "/mtmod/control/reload-request.json", "w"))
    f:write(json.encode({ protocol = 1, id = id, token = token, expires = os.time() + 30 }))
    f:close()
    poll()
    return json.decode(contents(root .. "/mtmod/control/reload-" .. token .. ".json"))
end
local token = string.rep("b", 32)
local response = request(nextBinary, token)
assert(response.status == "ok", response.message)
assert(sample() == "second", "new immutable native generation not selected")
assert(activeTimers() == 2, "old timer owner leaked after native swap")
local current = host.owners[id]
for n = 1, 2 do
    local response = request(badBinary, token)
    assert(response.status == "error", "missing native export accepted")
    assert(host.owners[id] == current and current.active, "failed native candidate replaced active owner")
    assert(activeTimers() == 2, "failed candidate leaked worker/timer")
    assert(sample() == "second", "native failure did not preserve old sampler")
end
print(
    "Native stateless contract: real shared libraries, distinct paths, changed export, repeated bad-export fallback passed"
)
