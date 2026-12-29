-- File requests are local operator control, processed only on the game thread.
return function(host)
    local directory = host.root .. "/mtmod/control"
    local function read(path)
        local file = io.open(path, "rb")
        if not file then
            return
        end
        local text = file:read("a")
        file:close()
        return text
    end
    local function reply(token, id, status, message)
        local path = directory .. "/reload-" .. token .. ".json"
        local file = assert(io.open(path .. ".tmp", "wb"))
        file:write(host.json.encode({ protocol = host.PROTOCOL, token = token, id = id, status = status, message = message }))
        file:close()
        assert(os.rename(path .. ".tmp", path))
    end
    LoopInGameThreadWithDelay(250, function()
        local text = read(directory .. "/reload-request.json")
        if not text then
            return
        end
        os.remove(directory .. "/reload-request.json")
        local token = text:match('"token"%s*:%s*"([a-f0-9]+)"')
        if not token or #token ~= 32 then
            return
        end
        local requested = ""
        local ok, result = pcall(function()
            local request = host.json.decode(text)
            requested = type(request.id) == "string" and request.id or ""
            assert(
                request.protocol == host.PROTOCOL,
                "runtime protocol mismatch: host requires protocol " .. host.PROTOCOL
            )
            assert(type(request.expires) == "number" and request.expires >= os.time(), "expired reload request")
            local old = host.owners[requested]
            if not old then
                local failure = host.failed[requested]
                error("exact mod id is not active" .. (failure and ": " .. failure or ""))
            end
            -- Preparation holds registrations. The old owner stays active until
            -- candidate code, native export and its cleanup APIs are validated.
            local candidate = host:prepare(requested, old, token)
            old.active = false
            local activated, err = pcall(host.activate, host, candidate)
            if not activated then
                old.active = true
                host.owners[old.name] = old
                error(err)
            end
            host:close(old)
            return "loaded"
        end)
        reply(token, requested, ok and "ok" or "error", tostring(result))
    end)
end
