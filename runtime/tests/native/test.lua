-- One test for the DLLs of every language: a real example mod is loaded, reloaded and
-- counts on, and a probe uses every function of native/mtmod.h. Runs in lupa's Lua on Linux
-- and macOS and in the Lua of the real UE4SS.dll on Windows; run.py builds the libraries.
local root, scripts, bridge, toolsPath, example = arg.root, arg.scripts, arg.bridge, arg.tools, arg.example
local function same(got, want)
    if got ~= want then
        error("got " .. tostring(got) .. ", want " .. tostring(want), 2)
    end
end

-- Bridges that find another UE4SS refuse before any DLL is used.
for path, want in pairs(arg.broken) do
    local ok, problem = assert(package.loadlib(path, "mtmod_attach"))(toolsPath)
    same(ok, nil)
    for _, text in ipairs(want) do
        assert(problem:find(text, 1, true), problem)
    end
end

local attach = assert(package.loadlib(bridge, "mtmod_attach"))
local function tool(name)
    return assert(package.loadlib(toolsPath, name))
end
assert(package.loadlib(toolsPath, "mtmod_init"))
assert(attach(toolsPath, "", ""))
local threads, sleep = tool("threads"), tool("sleep_ms")

-- The game: timers run when tick() is called.
local timers, counter, output = {}, 0, {}
function LoopInGameThreadWithDelay(_, callback)
    counter = counter + 1
    timers[counter] = callback
    return counter
end
function ExecuteInGameThread(callback)
    local handle
    handle = LoopInGameThreadWithDelay(nil, function()
        timers[handle] = nil
        callback()
    end)
end
function CancelDelayedAction(handle)
    timers[handle] = nil
end
local endPlay
function RegisterEndPlayPreHook(callback)
    assert(not endPlay, "registered twice")
    endPlay = callback
end
local realPrint = print
function print(text)
    output[#output + 1] = text
end

-- Every call into the example, as "<copy> <symbol>".
local calls, copies, numbers = {}, 0, {}
local realLoadlib = package.loadlib
local function loadlib(path, symbol)
    local fn, err, where = realLoadlib(path, symbol)
    if not fn or not path:find(example, 1, true) then
        return fn, err, where
    end
    if not numbers[path] then
        copies = copies + 1
        numbers[path] = copies
    end
    return function(...)
        calls[#calls + 1] = numbers[path] .. " " .. symbol
        return fn(...)
    end
end
local function called()
    local text = table.concat(calls, ", ")
    calls = {}
    return text
end

package.loadlib = loadlib
local json = assert(loadfile(scripts .. "/json.lua"))()
local Host = assert(loadfile(scripts .. "/host.lua"))()
local host = Host.new(root, json, nil, assert(loadfile(scripts .. "/native-reload.lua"))()(loadlib), bridge)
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
local reloads = 0
local function reload(id, refusal)
    reloads = reloads + 1
    local token = string.format("%032x", reloads) -- Windows renames no file over another
    local request = { protocol = Host.PROTOCOL, id = id, token = token, expires = os.time() + 30 }
    write(root .. "/mtmod/control/reload-request.json", json.encode(request))
    local before = host.owners[id]
    timers[poll]()
    local response = json.decode(contents(root .. "/mtmod/control/reload-" .. token .. ".json"))
    if refusal then
        assert(response.status == "error" and response.message:find(refusal, 1, true), response.message)
        assert(host.owners[id] == before and before.active, "the running copy was replaced")
    else
        assert(response.status == "ok", response.message)
    end
end
local function says(want)
    tick()
    same(output[#output], "[" .. example .. "] " .. want .. "\n")
end

-- Load, call, reload, call: the count goes on and the old worker thread is gone.
local id = "you." .. example
local quiet = threads()
host:activate(host:prepare(id))
same(called(), "") -- loading calls no function of the mod
same(threads(), quiet)
says("call 1")
says("call 2")
same(threads(), quiet + 1)
same(called(), "1 counter_start, 1 counter_add, 1 counter_add")

local main = root .. "/mtmod/mods/" .. id .. "/Scripts/main.lua"
local good = contents(main)
write(main, good .. "\nerror('broken')")
reload(id, "broken")
write(main, good)
same(called(), "")
says("call 3")
same(called(), "1 counter_add")

local total = 3
for _ = 1, 3 do
    local old = copies
    if old == 2 then
        old = 1 -- copy 2 belonged to the broken Lua file
    end
    reload(id)
    same(threads(), quiet) -- the old worker ended, the new one has not started
    same(called(), old .. " mtmod_shutdown")
    total = total + 1
    says("call " .. total)
    same(called(), copies .. " counter_start, " .. copies .. " counter_add")
    same(threads(), quiet + 1)
end

-- A map change ends no mod, an orderly exit shuts it down once.
local function ends(reason)
    endPlay({}, {
        get = function()
            return reason
        end,
    })
end
ends(1)
same(called(), "")
same(threads(), quiet + 1)
ends(4)
same(called(), copies .. " mtmod_shutdown")
same(threads(), quiet)
same(output[#output], "[MTModHost] mod " .. id .. " at exit: DLL shut down\n")
ends(4)
tick()
same(called(), "")

local used = copies -- the probe adds its own

-- Values, both ways.
local probe = "fixture.probe"
host:activate(host:prepare(probe))
local env = host.owners[probe].env
local function check(got, ...)
    local want = table.pack(...)
    same(got.n, want.n)
    for i = 1, want.n do
        same(got[i], want[i])
        same(math.type(got[i]), math.type(want[i]))
    end
end
check(table.pack(env.echo("z\0ż", -2 ^ 53 // 1 | 0, 0.1, true)), "z\0ż", -2 ^ 53 // 1 | 0, 0.1, true, nil, 4, false)
check(table.pack(env.echo("", math.mininteger, -1 / 0, false, {})), "", math.mininteger, -1 / 0, false, nil, 5, true)
check(table.pack(env.nothing()))
for position, kind in ipairs({ "a string", "an integer", "a number", "a boolean" }) do
    local arguments = { "text", 1, 1.5, true }
    arguments[position] = {}
    check(table.pack(env.echo(table.unpack(arguments))), nil, "argument " .. position .. ": expected " .. kind)
end
check(table.pack(env.echo()), nil, "argument 1: expected a string")
check(table.pack(env.nine()), nil, "the DLL returns too many values")
check(table.pack(env.refuse()), nil, "refused")
check(table.pack(env.raise()), nil, "raised")

-- The DLL learns its folders from the contract.
check(table.pack(env.folders()), root .. "/mtmod/mods/" .. probe, root .. "/mtmod/data/" .. probe)

-- Callbacks.
local seen
check(
    table.pack(env.apply(function(...)
        seen = table.pack(...)
        return "b\0c", "ignored"
    end)),
    "b\0c"
)
check(seen, "a\0b", 7, 1.5, true)
check(table.pack(env.apply(1)), nil, "argument 1: expected a function")
check(table.pack(env.apply(function() end)), nil, "callback result: expected a string")
check(table.pack(env.apply(function()
    error("no luck", 0)
end)), nil, "no luck")
check(table.pack(env.apply(function()
    error({})
end)), nil, "the callback failed without a message")

-- A shutdown that fails or throws refuses the reload; the next one asks again.
local shutdown = assert(package.loadlib(host.owners[probe].nativeCopy, "mtmod_shutdown"))
local attempts = assert(package.loadlib(host.owners[probe].nativeCopy, "shutdown_attempts"))
reload(probe, "the running DLL refused to shut down: a job is still running")
reload(probe, "the running DLL refused to shut down: the socket is stuck")
same(attempts(), 2)
reload(probe)
same(attempts(), 3)
check(table.pack(shutdown()))
same(attempts(), 3) -- after it worked, another call does nothing
same(host.owners[probe].env.shutdown_attempts(), 0)

-- Windows keeps the DLLs of this run, so another start of the host has to step over them.
local native = root .. "/mtmod/mods/" .. id .. "/native/mod.dll"
if package.config:sub(1, 1) == "\\" then
    local owner = { native = { [native] = contents(native) }, functions = {} }
    assert(assert(loadfile(scripts .. "/native-reload.lua"))()(realLoadlib)(owner, native, "counter_add"))
    same(owner.nativeCopy, native:gsub("%.dll$", "") .. ".mtmod-" .. used + 1 .. ".dll")
end

realPrint("Native contract, " .. example .. ": count kept over 3 reloads, old threads gone, also at exit, values, errors and refusals passed")
