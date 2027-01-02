-- One isolated environment and one callback owner per declared domain mod.
local Host = {}
Host.__index = Host
-- The runtime contract mods and mtmod reload see. The Go side reads both values
-- from these lines, so they are declared nowhere else.
Host.VERSION = "1.3.0"
Host.PROTOCOL = 1
local function read(path)
    local f = assert(io.open(path, "rb"), "cannot read " .. path)
    local data = f:read("a")
    f:close()
    return data
end
local function relative(path)
    return type(path) == "string"
        and #path > 0
        and not path:find("\\", 1, true)
        and not path:find(":", 1, true)
        and path:sub(1, 1) ~= "/"
        and not path:match("^%.")
        and not path:find("/%.%.")
end
local function id(value)
    return type(value) == "string" and value:match("^[a-z0-9][a-z0-9._%-]*$")
        and not value:find("..", 1, true)
        and value:sub(-1) ~= "."
end
-- The mod's target is one name or a list. Without one it is for the dedicated server.
local function supports(declared, target)
    if type(declared) ~= "table" then
        return (declared or "dedicated") == target
    end
    for _, name in ipairs(declared) do
        if name == target then
            return true
        end
    end
    return false
end
-- `bridge` is the path of mtmod.dll, which gives DLLs the functions of native/mtmod.h.
function Host.new(root, json, api, nativeLoader, bridge)
    local host = { root = root, json = json, api = api or _G, owners = {}, order = {}, failed = {}, nativeLoader = nativeLoader, bridge = bridge }
    -- start() replaces it with the target of the installation.
    host.target = "dedicated"
    return setmetatable(host, Host)
end
-- Connects a loaded DLL that asks for it with the export mtmod_init. mtmod.dll is loaded
-- with the first one. Returns nil, or why the DLL cannot be used.
function Host:connect(path, context)
    local loadlib = self.api.package.loadlib
    if not loadlib(path, "mtmod_init") then
        return nil
    end
    local attach, err = loadlib(self.bridge, "mtmod_attach")
    if not attach then
        return "cannot load Federation's mtmod.dll: " .. tostring(err)
    end
    local ok, problem = attach(path, context.mod_root, context.data_root)
    return not ok and (problem or "Federation's mtmod.dll does not support this UE4SS") or nil
end
function Host:prepare(name, previous)
    assert(id(name), "invalid mod id")
    local root = self.root .. "/mtmod/mods/" .. name
    local descriptor = self.json.decode(read(root .. "/mtmod-runtime.json"))
    assert(descriptor.id == name, "invalid runtime descriptor")
    assert(supports(descriptor.target, self.target), "the mod is not for target " .. self.target)
    assert(type(descriptor.entrypoints) == "table" and relative(descriptor.entrypoints.lua), "invalid Lua entrypoint")
    local effective = self.json.decode(read(self.root .. "/mtmod/config/" .. name .. ".json"))
    assert(type(effective.features) == "table" and type(effective.config) == "table", "invalid effective config")
    local owner = { active = false, registrations = {}, native = {}, functions = {}, name = name, root = root }
    local env = {}
    setmetatable(env, { __index = self.api })
    env._G = env
    -- Keep ordinary library mutations within this mod's environment as well.
    for _, name in ipairs({ "io", "os", "string", "table", "math", "utf8", "debug" }) do
        local copy = {}
        for key, value in pairs(self.api[name] or {}) do
            copy[key] = value
        end
        env[name] = copy
    end
    -- Like stock Lua, an environment the caller passes is used even when it is
    -- nil. Without one, chunks run in the mod environment.
    local function chunkEnv(...)
        if select("#", ...) > 0 then
            return (...)
        end
        return env
    end
    env.load = function(chunk, name, mode, ...)
        return load(chunk, name, mode or "t", chunkEnv(...))
    end
    env.loadfile = function(path, mode, ...)
        assert(type(path) == "string" and path:sub(1, #root + 1) == root .. "/", "loadfile outside mod root")
        assert(relative(path:sub(#root + 2)), "invalid mod file path")
        return loadfile(path, mode or "t", chunkEnv(...))
    end
    env.dofile = function(path)
        return assert(env.loadfile(path))()
    end
    env.mtmod_context = {
        features = effective.features,
        config = effective.config,
        mod_root = root,
        game_root = self.root,
        -- "client" or "dedicated".
        target = self.target,
        -- The declared DLL, the only one package.loadlib accepts; nil without one.
        native_path = relative(descriptor.entrypoints.native) and root .. "/" .. descriptor.entrypoints.native or nil,
        -- Created by mtpm and owned by the operator. Plain Lua cannot create
        -- directories, so a missing one surfaces as the mod's own IO error.
        data_root = self.root .. "/mtmod/data/" .. name,
        runtime_version = Host.VERSION,
        protocol = Host.PROTOCOL,
    }
    local packageCopy = {}
    for k, v in pairs(self.api.package) do
        packageCopy[k] = v
    end
    packageCopy.loaded = {}
    packageCopy.preload = {}
    packageCopy.path = root .. "/Scripts/?.lua"
    env.package = packageCopy
    env.require = function(module)
        assert(type(module) == "string" and module:match("^[%w_]+$"), "invalid isolated module name")
        if packageCopy.loaded[module] ~= nil then
            return packageCopy.loaded[module]
        end
        assert(not owner.loading or not owner.loading[module], "cyclic isolated require")
        owner.loading = owner.loading or {}
        owner.loading[module] = true
        local path = root .. "/Scripts/" .. module .. ".lua"
        local chunk = assert(loadfile(path, "t", env))
        -- Stock require passes the module name and file to the chunk.
        local result = chunk(module, path)
        owner.loading[module] = nil
        packageCopy.loaded[module] = result == nil and true or result
        return packageCopy.loaded[module]
    end
    packageCopy.loadlib = function(path, symbol)
        assert(relative(descriptor.entrypoints.native), "native entrypoint is undeclared")
        local expected = root .. "/" .. descriptor.entrypoints.native
        assert(path == expected, "native library outside declared entrypoint")
        owner.native[path] = read(path)
        local fn, err
        if self.nativeLoader then
            fn, err = self.nativeLoader(owner, path, symbol)
        else
            if previous then
                assert(previous.native[path] == owner.native[path], "restart required: native entrypoint changed")
            end
            fn, err = self.api.package.loadlib(path, symbol)
        end
        if not fn then
            return nil, err
        end
        if not owner.connected then
            local problem = self:connect(owner.nativeCopy or path, env.mtmod_context)
            if problem then
                return nil, problem
            end
            owner.connected = true
        end
        -- See native/mtmod.h. false: the DLL has no shutdown.
        if owner.shutdown == nil then
            owner.shutdown = self.api.package.loadlib(owner.nativeCopy or path, "mtmod_shutdown") or false
        end
        -- close() drops the function, also when something still holds this wrapper.
        local slot = #owner.functions + 1
        owner.functions[slot] = fn
        return function(...)
            assert(owner.active, "native invocation requires an active callback owner")
            return owner.functions[slot](...)
        end
    end
    -- These APIs cannot be owned safely by this host. Fail explicitly rather
    -- than leaving cross-generation registrations behind.
    for _, key in ipairs({
        "LoopAsync",
        "ExecuteAsync",
        "RegisterKeyBind",
        "RegisterConsoleCommandHandler",
        "RegisterLoadMapPostHook",
        "RegisterBeginPlayPostHook",
        "NotifyOnNewObject",
        "RestartMod",
        "RestartCurrentMod",
        "UninstallMod",
        "UninstallCurrentMod",
        "ClearAllDelayedActions",
    }) do
        env[key] = function()
            error("unsupported unowned API: " .. key)
        end
    end
    -- A registration started here raises inside the mod's own call, so its pcall
    -- can handle a refusal and nothing is recorded for it.
    local function stage(start, stop, immediately)
        local item = { start = start, stop = stop }
        if owner.active or immediately then
            item.live = item.start()
        end
        owner.registrations[#owner.registrations + 1] = item
        return #owner.registrations
    end
    local function guarded(fn)
        assert(type(fn) == "function", "expected callback")
        return function(...)
            if owner.active then
                return fn(...)
            end
        end
    end
    env.RegisterHook = function(path, pre, post)
        assert(type(self.api.UnregisterHook) == "function", "hook cleanup API unavailable")
        local prefn = guarded(pre)
        local postfn = post and guarded(post)
        local handle = stage(function()
            if postfn then
                return table.pack(self.api.RegisterHook(path, prefn, postfn))
            end
            return table.pack(self.api.RegisterHook(path, prefn))
        end, function(ids)
            self.api.UnregisterHook(path, table.unpack(ids, 1, ids.n))
        end, true)
        return handle, handle
    end
    env.UnregisterHook = function(_, handle)
        local item = owner.registrations[handle]
        if item and item.live then
            item.stop(item.live)
            item.live = nil
        end
        if item then
            item.disabled = true
        end
    end
    for _, key in ipairs({
        "LoopInGameThreadWithDelay",
        "ExecuteInGameThreadWithDelay",
        "ExecuteInGameThreadAfterFrames",
        "LoopInGameThreadAfterFrames",
    }) do
        env[key] = function(delay, callback)
            assert(type(delay) == "number" and type(callback) == "function", "unsupported timer overload")
            assert(
                type(self.api[key]) == "function" and type(self.api.CancelDelayedAction) == "function",
                "timer ownership API unavailable"
            )
            local fn = guarded(callback)
            return stage(function()
                return self.api[key](delay, fn)
            end, function(handle)
                self.api.CancelDelayedAction(handle)
            end)
        end
    end
    env.ExecuteInGameThread = function(callback)
        local fn = guarded(callback)
        return stage(function()
            return self.api.ExecuteInGameThread(fn)
        end, function() end)
    end
    env.CancelDelayedAction = function(handle)
        local item = owner.registrations[handle]
        if item and item.live then
            item.stop(item.live)
            item.live = nil
        end
        if item then
            item.disabled = true
        end
    end
    owner.env = env
    local chunk = assert(loadfile(root .. "/" .. descriptor.entrypoints.lua, "t", env))
    local ok, err = pcall(chunk)
    if not ok then
        self:close(owner)
        error(err, 0)
    end
    return owner
end
-- Asks the DLL of a running mod to stop what it started. Raises if it did not: then the
-- DLL returned nil and a message.
local function shutdown(owner)
    if not owner.shutdown then
        return
    end
    local ok, result, problem = pcall(owner.shutdown)
    problem = ok and problem or not ok and result
    assert(not problem, "the running DLL refused to shut down: " .. tostring(problem))
end
-- With `previous`, the running load of the same mod, the new one replaces it. The old
-- DLL shuts down after everything that can fail and before the new DLL is first called.
function Host:activate(owner, previous)
    local ok, err = pcall(function()
        for _, item in ipairs(owner.registrations) do
            if not item.disabled and not item.live then
                item.live = item.start()
            end
        end
        if previous then
            shutdown(previous)
        end
    end)
    if not ok then
        self:close(owner)
        error(err, 0)
    end
    owner.active = true
    if not self.owners[owner.name] then
        self.order[#self.order + 1] = owner.name
    end
    self.owners[owner.name] = owner
    if owner.shutdown then
        self:watchExit()
    end
    if previous then
        self:close(previous)
    end
end
function Host:close(owner)
    owner.active = false
    for i = #owner.registrations, 1, -1 do
        local item = owner.registrations[i]
        if item.live then
            pcall(item.stop, item.live)
            item.live = nil
        end
    end
    owner.functions = {}
    owner.shutdown = nil
end
-- The engine ends the play of every actor when it quits in an orderly way, on the game
-- thread and before the process ends. UE4SS reports that with the reason 4,
-- EEndPlayReason::Quit; a map change has another reason. UE4SS has no moment of its own: at
-- process exit it stops no mod, and that would be under the loader lock anyway.
function Host:watchExit()
    if self.watching or type(self.api.RegisterEndPlayPreHook) ~= "function" then
        return
    end
    self.watching = true
    self.api.RegisterEndPlayPreHook(function(_, reason)
        if not self.stopped and reason:get() == 4 then
            self:stop()
        end
    end)
end
-- Shuts every DLL down, dependents first. Nothing of a mod runs after that.
function Host:stop()
    self.stopped = true
    for i = #self.order, 1, -1 do
        local owner = self.owners[self.order[i]]
        owner.active = false
        if owner.shutdown then
            local ok, err = pcall(shutdown, owner)
            self.api.print("[MTModHost] mod " .. owner.name .. " at exit: " .. (ok and "DLL shut down" or tostring(err)) .. "\n")
        end
    end
end
-- A broken index stops the host. A broken mod stays inactive, together with the
-- mods that depend on it, and every other mod still starts.
function Host:start()
    local index = self.json.decode(read(self.root .. "/mtmod/runtime-index.json"))
    assert(index.version == 1 and type(index.mods) == "table", "invalid runtime index")
    local target = index.target or "dedicated"
    assert(target == "client" or target == "dedicated", "invalid runtime target")
    self.target = target
    local dependencies = index.dependencies or {}
    assert(type(dependencies) == "table", "invalid runtime index dependencies")
    local seen = {}
    for _, name in ipairs(index.mods) do
        assert(id(name), "invalid mod id in runtime index")
        assert(not seen[name], "duplicate runtime mod")
        seen[name] = true
    end
    -- The index lists dependencies before their dependents.
    for _, name in ipairs(index.mods) do
        local ok, err = pcall(function()
            for _, dependency in ipairs(dependencies[name] or {}) do
                assert(self.owners[dependency], "dependency " .. tostring(dependency) .. " is not active")
            end
            -- Both a failed load and a failed activation release whatever
            -- the mod had registered.
            self:activate(self:prepare(name))
        end)
        if not ok then
            self.failed[name] = tostring(err)
            self.api.print("[MTModHost] mod " .. name .. " is inactive: " .. self.failed[name] .. "\n")
        end
    end
end

return Host
