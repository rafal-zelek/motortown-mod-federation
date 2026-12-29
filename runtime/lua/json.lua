-- Strict dependency-free JSON reader. No eval/load of configuration data.
local M = {}
function M.decode(text)
    text = text:gsub("^\239\187\191", "")
    local pos = 1
    local function fail()
        error("invalid JSON at byte " .. pos, 0)
    end
    local function ws()
        local _, last = text:find("^[ \t\r\n]*", pos)
        pos = (last or pos - 1) + 1
    end
    local function stringValue()
        if text:sub(pos, pos) ~= '"' then
            fail()
        end
        pos = pos + 1
        local parts = {}
        while pos <= #text do
            local c = text:sub(pos, pos)
            pos = pos + 1
            if c == '"' then
                return table.concat(parts)
            end
            if c == "\\" then
                local e = text:sub(pos, pos)
                pos = pos + 1
                local escapes =
                    { ['"'] = '"', ["\\"] = "\\", ["/"] = "/", b = "\b", f = "\f", n = "\n", r = "\r", t = "\t" }
                if e == "u" then
                    local hex = text:sub(pos, pos + 3)
                    if not hex:match("^%x%x%x%x$") then
                        fail()
                    end
                    pos = pos + 4
                    local cp = tonumber(hex, 16)
                    if cp >= 0xd800 and cp <= 0xdbff then
                        if text:sub(pos, pos + 1) ~= "\\u" then
                            fail()
                        end
                        local low = tonumber(text:sub(pos + 2, pos + 5), 16)
                        if not low or low < 0xdc00 or low > 0xdfff then
                            fail()
                        end
                        cp = 0x10000 + (cp - 0xd800) * 0x400 + (low - 0xdc00)
                        pos = pos + 6
                    elseif cp >= 0xdc00 and cp <= 0xdfff then
                        fail()
                    end
                    parts[#parts + 1] = utf8.char(cp)
                elseif escapes[e] then
                    parts[#parts + 1] = escapes[e]
                else
                    fail()
                end
            elseif c:byte() < 32 then
                fail()
            else
                parts[#parts + 1] = c
            end
        end
        fail()
    end
    local value
    value = function(depth)
        if depth > 64 then
            fail()
        end
        ws()
        local c = text:sub(pos, pos)
        if c == '"' then
            return stringValue()
        end
        if c == "{" or c == "[" then
            local object = c == "{"
            local close = object and "}" or "]"
            local out = {}
            pos = pos + 1
            ws()
            if text:sub(pos, pos) == close then
                pos = pos + 1
                return out
            end
            while true do
                ws()
                local key = object and stringValue() or #out + 1
                if object then
                    ws()
                    if text:sub(pos, pos) ~= ":" then
                        fail()
                    end
                    pos = pos + 1
                end
                if object and out[key] ~= nil then
                    fail()
                end
                out[key] = value(depth + 1)
                ws()
                local sep = text:sub(pos, pos)
                pos = pos + 1
                if sep == close then
                    return out
                end
                if sep ~= "," then
                    fail()
                end
            end
        end
        for token, result in pairs({ ["true"] = true, ["false"] = false, ["null"] = M.null }) do
            if text:sub(pos, pos + #token - 1) == token then
                pos = pos + #token
                return result
            end
        end
        local token = text:match("^-?%d+%.?%d*[eE]?[+-]?%d*", pos)
        if not token or token:match("^-?0%d") then
            fail()
        end
        local mantissa = token
        if token:find("[eE]") then
            mantissa = token:match("^(.-)[eE][+-]?%d+$")
            if not mantissa then
                fail()
            end
        end
        if not mantissa:match("^-?%d+$") and not mantissa:match("^-?%d+%.%d+$") then
            fail()
        end
        local number = tonumber(token)
        if not number or number == math.huge or number == -math.huge then
            fail()
        end
        pos = pos + #token
        return number
    end
    local result = value(0)
    ws()
    if pos <= #text then
        fail()
    end
    return result
end
M.null = {}
function M.encode(value)
    local function quote(s)
        return '"'
            .. s:gsub('[%z\1-\31\\"]', function(c)
                if c == '"' then
                    return '\\"'
                end
                if c == "\\" then
                    return "\\\\"
                end
                return string.format("\\u%04x", c:byte())
            end)
            .. '"'
    end
    if type(value) == "string" then
        return quote(value)
    end
    if type(value) == "boolean" then
        return tostring(value)
    end
    if type(value) == "number" then
        assert(value == value and math.abs(value) < math.huge)
        return tostring(value)
    end
    assert(type(value) == "table", "unsupported JSON value")
    local parts = {}
    for key, item in pairs(value) do
        assert(type(key) == "string")
        parts[#parts + 1] = quote(key) .. ":" .. M.encode(item)
    end
    table.sort(parts)
    return "{" .. table.concat(parts, ",") .. "}"
end
return M
