-- The host runs only the mods of its own target and tells each mod which one it is.
local root, scripts = arg[1], arg[2]
local mods = table.pack(table.unpack(arg, 3))
local loaded = {}
LoopInGameThreadWithDelay = function()
    return 1
end
CancelDelayedAction = function() end
package.loadlib = function(path, symbol)
    if symbol == "mtmod_shutdown" then
        return nil, "no such export", "init"
    end
    loaded[#loaded + 1] = path
    return function() end
end
local realPrint = print
print = function() end
local json = assert(loadfile(scripts .. "/json.lua"))()
local Host = assert(loadfile(scripts .. "/host.lua"))()

local function start(target)
    local index = assert(io.open(root .. "/mtmod/runtime-index.json", "wb"))
    local setting = target and '"target":"' .. target .. '",' or ""
    index:write('{"version":1,' .. setting .. '"mods":["' .. table.concat(mods, '","') .. '"]}')
    index:close()
    local host = Host.new(root, json)
    host:start()
    return host
end
local function active(host, names)
    local expected = {}
    for _, name in ipairs(names) do
        assert(host.owners[name], name .. " is inactive: " .. tostring(host.failed[name]))
        expected[name] = true
    end
    for name in pairs(host.owners) do
        assert(expected[name], name .. " is active")
    end
end

local client = start("client")
active(client, { "for.client", "for.both" })
assert(client.failed["for.dedicated"]:find("the mod is not for target client", 1, true))
assert(client.failed["for.unstated"]:find("the mod is not for target client", 1, true))
assert(client.failed["undeclared.dll"]:find("native entrypoint is undeclared", 1, true))
local context = client.owners["for.client"].env.mtmod_context
assert(context.target == "client")
assert(context.native_path == root .. "/mtmod/mods/for.client/native/client.dll", context.native_path)
assert(#loaded == 1 and loaded[1] == context.native_path, "another DLL was loaded")
assert(context.data_root == root .. "/mtmod/data/for.client")
assert(client.owners["for.both"].env.mtmod_context.native_path == nil)

-- An index from before there were targets belongs to a dedicated server.
for _, host in ipairs({ start("dedicated"), start(nil) }) do
    active(host, { "for.both", "for.dedicated", "for.unstated" })
    assert(host.owners["for.both"].env.mtmod_context.target == "dedicated")
    assert(host.failed["for.client"]:find("the mod is not for target dedicated", 1, true))
end
assert(not pcall(start, "editor"), "accepted an unknown target")
realPrint("Targets: client, dedicated and older installations start only their own mods")
