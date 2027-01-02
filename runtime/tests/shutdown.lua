-- The DLL lifecycle on real shared libraries and threads: examples/hello-worker is loaded,
-- replaced by a library whose shutdown fails at first, and loaded again.
local root, scripts, stubborn, threads, sleep = arg[1], arg[2], arg[3], arg[4], arg[5]
local id = "you.hello-worker"
local timers, counter, refuseTimers = {}, 0, false
local function schedule(_, callback)
    assert(not refuseTimers, "fixture timer registration failed")
    counter = counter + 1
    timers[counter] = callback
    return counter
end
LoopInGameThreadWithDelay = schedule
ExecuteInGameThread = function(callback)
    local handle
    handle = schedule(nil, function()
        timers[handle] = nil
        callback()
    end)
end
CancelDelayedAction = function(handle)
    timers[handle] = nil
end
local output = {}
local realPrint = print
print = function(text)
    output[#output + 1] = text
end

-- Every native call as "<copy> <symbol>", and the functions of every copy.
local calls, copies, numbers = {}, {}, {}
local realLoadlib = package.loadlib
local function loadlib(path, symbol)
    local fn, err, where = realLoadlib(path, symbol)
    if not fn then
        return nil, err, where
    end
    if not numbers[path] then
        copies[#copies + 1] = {}
        numbers[path] = #copies
    end
    local number = numbers[path]
    copies[number][symbol] = fn
    return function(...)
        calls[#calls + 1] = number .. " " .. symbol
        return fn(...)
    end
end
package.loadlib = loadlib
local endPlay
RegisterEndPlayPreHook = function(callback)
    assert(not endPlay, "registered twice")
    endPlay = callback
end
local function ends(reason)
    endPlay({}, { get = function() return reason end })
end
local function called()
    local text = table.concat(calls, ", ")
    calls = {}
    return text
end
local function same(got, want)
    assert(got == want, "got " .. tostring(got) .. ", want " .. tostring(want))
end

local json = assert(loadfile(scripts .. "/json.lua"))()
local Host = assert(loadfile(scripts .. "/host.lua"))()
local host = Host.new(root, json, nil, assert(loadfile(scripts .. "/native-reload.lua"))()(loadlib))
local quiet = threads()
host:activate(host:prepare(id))
assert(loadfile(scripts .. "/dev.lua"))()(host)
local poll = counter

local function tick()
    for handle = 1, counter do
        if handle ~= poll and timers[handle] then
            timers[handle]()
        end
    end
end
local function contents(path)
    local file = assert(io.open(path, "rb"))
    local text = file:read("a")
    file:close()
    return text
end
local function write(path, text)
    local file = assert(io.open(path, "wb"))
    assert(file:write(text))
    assert(file:close())
end
local token = string.rep("c", 32)
local function reload()
    write(
        root .. "/mtmod/control/reload-request.json",
        json.encode({ protocol = Host.PROTOCOL, id = id, token = token, expires = os.time() + 30 })
    )
    timers[poll]()
    return json.decode(contents(root .. "/mtmod/control/reload-" .. token .. ".json"))
end
local function counting(number)
    local count = copies[number].worker_count
    local before = count()
    sleep(0.1)
    return count() > before
end
local function keepsRunning(number, response, reason)
    assert(response.status == "error" and response.message:find(reason, 1, true), response.message)
    assert(host.owners[id].active and counting(number), "the running copy stopped")
    same(threads(), quiet + 1)
end

same(called(), "") -- loading runs nothing of the DLL
tick()
same(called(), "1 worker_start, 1 worker_count")
assert(counting(1))
same(threads(), quiet + 1)

-- New code that fails never reaches the shutdown of the running copy.
local mod = root .. "/mtmod/mods/" .. id
local main = contents(mod .. "/Scripts/main.lua")
write(mod .. "/Scripts/main.lua", main .. "\nerror('broken')")
keepsRunning(1, reload(), "broken")
write(mod .. "/Scripts/main.lua", main)
refuseTimers = true
keepsRunning(1, reload(), "fixture timer")
refuseTimers = false
same(called(), "")

-- A changed DLL: one shutdown of the old copy, then the start of the new one.
local first = host.owners[id]
local firstLibrary = contents(mod .. "/native/worker.dll")
write(mod .. "/native/worker.dll", contents(stubborn))
local response = reload()
assert(response.status == "ok", response.message)
same(threads(), quiet) -- the old worker ended, the new one has not started
same(called(), "1 mtmod_shutdown")
tick()
same(called(), #copies .. " worker_start, " .. #copies .. " worker_count")
assert(not counting(1), "the old worker still runs")
assert(#first.functions == 0 and not first.shutdown, "the host kept functions of the old copy")
same(threads(), quiet + 1)

-- A shutdown that fails or throws refuses the reload; the next one asks again.
local second = #copies
local attempts = assert(realLoadlib(host.owners[id].nativeCopy, "shutdown_attempts"))
keepsRunning(second, reload(), "the running DLL refused to shut down: a job is still running")
keepsRunning(second, reload(), "the running DLL refused to shut down: the socket is stuck")
same(attempts(), 2)
calls = {}
write(mod .. "/native/worker.dll", firstLibrary)
response = reload()
assert(response.status == "ok", response.message)
same(called(), second .. " mtmod_shutdown")
same(attempts(), 3)
same(copies[second].mtmod_shutdown(), true)
same(attempts(), 3) -- after it worked, another call does nothing
tick()
assert(counting(#copies) and not counting(second))
same(threads(), quiet + 1)

-- A reload of Lua alone replaces the DLL's copy too.
local third = #copies
response = reload()
assert(response.status == "ok", response.message)
same(called(), third .. " worker_start, " .. third .. " worker_count, " .. third .. " mtmod_shutdown")
same(threads(), quiet)
assert(output[1]:match("^%[hello%-worker%] the worker counted to %d+\n$"), output[1])

-- An orderly exit: one shutdown, and nothing of the mod runs after it. A map change is none.
tick()
called()
local last = #copies
ends(1)
same(called(), "")
same(threads(), quiet + 1)
ends(4)
same(called(), last .. " mtmod_shutdown")
same(threads(), quiet)
same(output[#output], "[MTModHost] mod you.hello-worker at exit: DLL shut down\n")
ends(4)
tick()
same(called(), "")

-- The same without hot reload, with a DLL that cannot stop: the exit goes on.
write(mod .. "/native/worker.dll", contents(stubborn))
endPlay = nil
local static = Host.new(root, json)
static:activate(static:prepare(id))
tick()
same(threads(), quiet + 1)
ends(4)
assert(output[#output]:find("refused to shut down: a job is still running", 1, true), output[#output])
-- Closing this Lua unloads the library, so its worker has to end first.
for _ = 1, 2 do
    static.owners[id].shutdown()
end
same(threads(), quiet)
realPrint(
    "Native shutdown: real threads; 3 reloads each joined the old worker before the new start, 2 failed shutdowns and 2 broken loads kept it; an orderly exit joined it"
)
