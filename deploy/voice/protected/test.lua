argv = {arg[1]}
local done, reads = false, 0
session = {
  setAutoHangup=function(_,v) assert(v == false) end,
  ready=function() return true end,
  get_uuid=function() return arg[2] end,
  getVariable=function(_,k) assert(k=="sensitive_dtmf"); return "true" end,
  getDigits=function() return "" end,
  read=function(_,min,max,prompt,timeout,stop)
    assert(min==1 and max==17 and prompt=="/voice-runtime/prompts/secure.wav" and timeout==10000 and stop=="#")
    reads=reads+1
    return "692784192384"
  end,
  hangup=function() done=true end
}
dofile("/opt/freeswitch/scripts/collect.lua")
if arg[3]=="ok" then assert(not done and reads==1) else assert(done and reads==0) end


