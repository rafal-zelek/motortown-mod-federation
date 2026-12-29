-- A mod's load, loadfile, dofile and require behave like stock Lua inside its own environment.
local root, scripts = arg[1], arg[2]
local json = assert(loadfile(scripts .. "/json.lua"))()
local Host = assert(loadfile(scripts .. "/host.lua"))()
local env = Host.new(root, json):prepare("fixture.loaders").env
local mod = env.mtmod_context.mod_root
local script = mod .. "/Scripts/value.lua"

local function check(name, run)
    -- Every case executes as mod code, so globals resolve in the mod environment.
    local body = assert(env.load("local script, mod = ...\n" .. run, name))
    local ok, err = pcall(body, script, mod)
    assert(ok, name .. ": " .. tostring(err))
    assert(rawget(env, "answer") == nil, name .. ": leaked into the mod globals")
    assert(rawget(_G, "answer") == nil, name .. ": leaked into the host globals")
end

check("load with env", [[
    local e = {}
    assert(load("answer = 42", "cfg", "t", e))()
    assert(e.answer == 42, "supplied env ignored")
]])
check("load with env and default mode", [[
    local e = {}
    assert(load("answer = 42", nil, nil, e))()
    assert(e.answer == 42, "supplied env ignored")
]])
check("load function chunk with env", [[
    local e, parts = {}, { "answer = ", "42" }
    local n = 0
    assert(load(function() n = n + 1 return parts[n] end, "cfg", "t", e))()
    assert(e.answer == 42, "supplied env ignored")
]])
check("load with explicit nil env", [[
    local fn = assert(load("answer = 42", "cfg", "t", nil))
    assert(not pcall(fn), "explicit nil env replaced")
]])
check("load without env", [[
    assert(load("marker = 1"))()
    assert(marker == 1, "mod env not used")
    marker = nil
]])
check("loadfile with env", [[
    local e = {}
    assert(loadfile(script, "t", e))()
    assert(e.answer == 42, "supplied env ignored")
]])
check("loadfile with explicit nil env", [[
    local fn = assert(loadfile(script, nil, nil))
    assert(not pcall(fn), "explicit nil env replaced")
]])
check("loadfile without env", [[
    assert(loadfile(script))()
    assert(answer == 42, "mod env not used")
    answer = nil
]])
check("loadfile with env stays inside the mod root", [[
    assert(not pcall(loadfile, mod .. "/../escape.lua", "t", {}), "parent path accepted")
    assert(not pcall(loadfile, "/etc/hosts", "t", {}), "outside path accepted")
]])
check("dofile returns every result", [[
    local a, b = dofile(script)
    assert(a == "first" and b == "second", "results dropped")
    answer = nil
]])
check("require passes the module name and file", [[
    local seen = require("named")
    assert(seen.name == "named", "module name dropped")
    assert(seen.path == mod .. "/Scripts/named.lua", "module file dropped")
]])
print("Mod loaders: supplied, nil and default environments, results and require arguments passed")
