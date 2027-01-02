-- A DLL that reads a file beside itself, with hot reload on: its first load and a reload.
local root, scripts = arg[1], arg[2]
local timers = {}
LoopInGameThreadWithDelay = function(_, fn)
    timers[#timers + 1] = fn
    return #timers
end
CancelDelayedAction = function(handle)
    timers[handle] = false
end
local function read(path)
    local file = io.open(path, "rb")
    if not file then
        return nil
    end
    local text = file:read("a")
    file:close()
    return text
end
local function write(path, text)
    local file = assert(io.open(path, "wb"))
    assert(file:write(text))
    assert(file:close())
end
local id = "fixture.beside"
local native = root .. "/mtmod/mods/" .. id .. "/native/"
-- Files of earlier runs of the game. Number 2 is a folder from run.py: it stands for a file
-- in use, which only Windows refuses to delete.
write(native .. "sample.mtmod-1.dll", "stale")
write(native .. "sample.mtmod-3.dll", "stale")

local json = assert(loadfile(scripts .. "/json.lua"))()
local Host = assert(loadfile(scripts .. "/host.lua"))()
local host = Host.new(root, json, nil, assert(loadfile(scripts .. "/native-reload.lua"))()(package.loadlib))
local function sees(text)
    write(native .. "patterns.txt", text)
    for _, timer in ipairs(timers) do
        if timer then
            timer()
        end
    end
    local seen = read(root .. "/seen")
    assert(seen == text, "the DLL read " .. tostring(seen) .. " instead of " .. text)
end
host:activate(host:prepare(id))
sees("first")
assert(not read(native .. "sample.mtmod-1.dll"), "a stale copy stayed")
assert(read(native .. "sample.mtmod-3.dll") == read(native .. "sample.dll"), "a stale copy was not replaced")
local old = host.owners[id]
host:activate(host:prepare(id, old), old)
sees("second")
assert(read(native .. "sample.mtmod-4.dll"), "the reload made no copy of its own")
print("Files beside a DLL: found after the first load and a reload, copies of earlier runs replaced")
