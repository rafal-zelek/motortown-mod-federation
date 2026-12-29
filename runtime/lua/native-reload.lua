-- Opt-in stateless sampler activation. Old DLLs remain loaded until process exit.
-- No FreeLibrary/dlclose, worker cancellation or retained-pointer inference.
return function(root, loadlib)
    local sequence = 0
    return function(owner, previous, path, symbol, descriptor, requestToken)
        local declaration = descriptor.native_reload
        local cooperative = type(declaration) == "table"
            and declaration.contract == "stateless-sampler-v1"
            and type(declaration.symbol) == "string"
            and declaration.symbol:match("^[A-Za-z_][A-Za-z0-9_]*$")
            and symbol == declaration.symbol
        owner.nativeContract = cooperative
        if previous then
            local unchanged = previous.native[path] == owner.native[path]
            assert(
                unchanged or (cooperative and previous.nativeContract),
                "restart required: native binary has no cooperative stateless sampler contract"
            )
        end
        if not cooperative then
            return loadlib(path, symbol)
        end
        sequence = sequence + 1
        local token = requestToken or string.format("%08x%08x", math.random(0, 0x7fffffff), math.random(0, 0x7fffffff))
        assert(token:match("^[a-f0-9]+$"), "invalid native generation token")
        local versionPath = root .. "/mtmod/control/native-" .. owner.name .. "-" .. token .. "-" .. sequence .. ".dll"
        local file = assert(io.open(versionPath, "wb"), "cannot stage native generation")
        assert(file:write(owner.native[path]))
        assert(file:close())
        local fn, err = loadlib(versionPath, symbol)
        if not fn then
            os.remove(versionPath)
            return nil, err
        end
        -- The function is invoked only by owned game-thread callbacks after the
        -- candidate becomes active. Validation never calls a native export.
        owner.nativeGeneration = versionPath
        return fn
    end
end
