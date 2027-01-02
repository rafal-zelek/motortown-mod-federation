-- Entrypoint installed with hot_reload = true: polls local reload requests.
local source = debug.getinfo(1, "S").source:gsub("^@", ""):gsub("\\", "/")
local scripts = assert(source:match("^(.*)/[^/]+$"))
local root = scripts
for _ = 1, 7 do
    root = assert(root:match("^(.*)/[^/]+$"))
end
local json = assert(loadfile(scripts .. "/json.lua"))()
local Host = assert(loadfile(scripts .. "/host.lua"))()
local nativeLoader = assert(loadfile(scripts .. "/native-reload.lua"))()(package.loadlib)
local host = Host.new(root, json, nil, nativeLoader, scripts .. "/mtmod.dll")
host:start()
assert(loadfile(scripts .. "/dev.lua"))()(host)
