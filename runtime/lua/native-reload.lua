-- Gives every load of a mod its own copy of the DLL, so a new copy starts beside the old
-- one. Nothing is unloaded: code that still points into an old copy, such as a hook or a
-- thread the mod forgot, would crash the game. A leaked image only costs memory.
return function(root, loadlib)
    local sequence = 0
    return function(owner, path, symbol, requestToken)
        if not owner.nativeCopy then
            sequence = sequence + 1
            local token = requestToken
                or string.format("%08x%08x", math.random(0, 0x7fffffff), math.random(0, 0x7fffffff))
            assert(token:match("^[a-f0-9]+$"), "invalid native generation token")
            local copy = root .. "/mtmod/control/native-" .. owner.name .. "-" .. token .. "-" .. sequence .. ".dll"
            local file = assert(io.open(copy, "wb"), "cannot stage native generation")
            assert(file:write(owner.native[path]))
            assert(file:close())
            owner.nativeCopy = copy
        end
        -- All functions of one load come from one copy, so they share its variables.
        local fn, err = loadlib(owner.nativeCopy, symbol)
        if not fn then
            if owner.shutdown == nil then
                os.remove(owner.nativeCopy)
                owner.nativeCopy = nil
            end
            return nil, err
        end
        -- MTMOD_SHUTDOWN of mtmod.hpp exports it. false: the DLL has none.
        if owner.shutdown == nil then
            owner.shutdown = loadlib(owner.nativeCopy, "mtmod_shutdown") or false
        end
        return fn
    end
end
