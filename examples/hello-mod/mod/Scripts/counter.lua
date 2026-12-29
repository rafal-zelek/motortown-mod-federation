-- A module. main.lua gets this table from require("counter").
local counter = {}

-- Adds 1 to the number stored in a file. Returns the new number, or nil and
-- the reason when the file cannot be written.
function counter.increment(path)
    local value = 0
    local file = io.open(path, "r")
    if file then
        value = file:read("n") or 0
        file:close()
    end

    local problem
    file, problem = io.open(path, "w")
    if not file then
        return nil, problem
    end
    file:write(value + 1)
    file:close()
    return value + 1
end

return counter
