-- Entrypoint installed with hot_reload = false. No reload poller or module is loaded.
local source = debug.getinfo(1, "S").source:gsub("^@", ""):gsub("\\", "/")
local scripts = assert(source:match("^(.*)/[^/]+$"))
local root = scripts
for _ = 1, 7 do
    root = assert(root:match("^(.*)/[^/]+$"))
end
local json = assert(loadfile(scripts .. "/json.lua"))()
local Host = assert(loadfile(scripts .. "/host.lua"))()
Host.new(root, json, nil, nil, scripts .. "/mtmod.dll"):start()
