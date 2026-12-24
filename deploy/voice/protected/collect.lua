-- Only the operation id is passed by the trusted parked-leg owner.
local function collect()
  session:setAutoHangup(false)
  local socket, ssl = require("socket"), require("ssl")
  local call, op = session:get_uuid(), argv[1]
  assert(session:ready() and session:getVariable("sensitive_dtmf") == "true")
  assert(call:match("^[a-f0-9%-]+$") and #call == 36)
  assert(#argv == 1 and op:match("^[A-Z2-7]+$") and #op == 26)
  local dir = "/run/protected-digits/"
  local file = assert(io.open(dir.."server.sha256","r"))
  local pin = file:read("*l")
  file:close()
  assert(#pin == 64 and pin:match("^[a-f0-9]+$"))
  local function post(route, body, status)
    local raw = assert(socket.tcp())
    assert(raw:settimeout(1))
    assert(raw:connect("127.0.0.1", 19456))
    local conn = assert(ssl.wrap(raw, {mode="client", protocol="tlsv1_3",
      cafile=dir.."ca.pem", certificate=dir.."client.pem", key=dir.."client.key",
      verify="peer"}))
    conn:settimeout(1)
    assert(conn:dohandshake())
    assert(conn:getpeercertificate():digest("sha256"):lower() == pin)
    local msg = "POST /"..route.."/"..op.." HTTP/1.1\r\nHost: 127.0.0.1:19456\r\n"..
      "Connection: close\r\nX-Call-ID: "..call.."\r\nX-Outcome: ok\r\nContent-Length: "..#body.."\r\n\r\n"..body
    assert(conn:send(msg) == #msg)
    assert(conn:receive("*l") == "HTTP/1.1 "..status)
    local count
    for i=1,16 do
      local line = assert(conn:receive("*l"))
      if line == "" then
        assert(count and count <= 128)
        local reply = count == 0 and "" or assert(conn:receive(count))
        conn:close()
        return reply
      end
      if line:match("^Content%-Length: ") then
        assert(not count)
        count = assert(tonumber(line:match("^Content%-Length: (%d+)$")))
      end
    end
    error("invalid response")
  end
  local prompt = "/voice-runtime/prompts/secure.wav"
  assert(post("claim", "", "200 OK") == call.."\n16\n10000\ntrue\n"..prompt.."\n#\n")
  assert(session:getDigits(17, "", 10, 10, 50) == "")
  local digits = session:read(1, 17, prompt, 10000, "#", 2000)
  assert(session:ready() and #digits <= 16 and digits:match("^[0-9]+$"))
  assert(session:getDigits(17, "", 10, 10, 50) == "")
  assert(post("result", digits, "202 Accepted") == "")
end
if not pcall(collect) then session:hangup() end

