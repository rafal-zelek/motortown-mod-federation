-- Gives every load of a mod its own copy of the DLL, so a new copy starts beside the old
-- one. Nothing is unloaded: code that still points into an old copy, such as a hook or a
-- thread the mod forgot, would crash the game. A leaked image only costs memory.
--
-- The copy is <name>.mtmod-<number>.dll in the folder of the DLL, because a DLL may look
-- for its files beside itself. mtpm knows that name and ignores the file.
return function(loadlib)
    local numbers = {}
    -- The first number whose file is not in use. Deletes what an earlier run of the game
    -- left: a failed load keeps its file, so the numbers have no gap.
    local function firstFree(stem)
        local number, busy = 1, 0
        while true do
            local copy = stem .. number .. ".dll"
            if not os.remove(copy) then
                local file = io.open(copy, "rb")
                if not file then
                    return busy + 1
                end
                file:close()
                busy = number
            end
            number = number + 1
        end
    end
    return function(owner, path, symbol)
        if not owner.nativeCopy then
            local stem = path:gsub("%.[^./]*$", "") .. ".mtmod-"
            local number = numbers[path] or firstFree(stem)
            -- Never the same name twice in one run: Linux would return the old copy.
            numbers[path] = number + 1
            local copy = stem .. number .. ".dll"
            local file, err = io.open(copy, "wb")
            assert(file, "cannot copy the DLL for hot reload: " .. tostring(err))
            assert(file:write(owner.native[path]))
            assert(file:close())
            owner.nativeCopy = copy
        end
        -- All functions of one load come from one copy, so they share its variables.
        local fn, err = loadlib(owner.nativeCopy, symbol)
        if not fn then
            if owner.shutdown == nil then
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
