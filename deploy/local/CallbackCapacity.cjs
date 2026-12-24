"use strict";
// Read-only capacity observation. Never infer authorization from an unused slot.
const assert=require("node:assert/strict");
const query=`SELECT json_build_object(
 'configured',s.station_id IS NOT NULL,'state',s.state,
 'valid',s.expires_at>clock_timestamp() AND r.drained_at IS NULL AND r.retired_at IS NULL,
 'used',coalesce(b.used,0),
 'rotationInstalled',to_regclass('v2_voice.callback_boot_rotations') IS NOT NULL,
 'unknown',EXISTS(SELECT FROM v2_voice.callback_service_outbox WHERE state='unknown'),
 'occupied',EXISTS(SELECT FROM v2_voice.callback_service_outbox WHERE state NOT IN ('settled','cancelled'))
 OR EXISTS(SELECT FROM v2_voice.callback_reservations WHERE state IN ('connected','reserved'))
 OR EXISTS(SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
 OR EXISTS(SELECT FROM v2_voice.callback_joined_attempts WHERE finalized_at IS NULL)
 OR EXISTS(SELECT FROM v2_voice.calls WHERE state<>'closed'))
 FROM (VALUES(1)) a(id)
 LEFT JOIN v2_voice.callback_service_stations s ON s.state<>'revoked'
 LEFT JOIN v2_voice.callback_station_runtimes r USING(tenant_id,runtime_id)
 LEFT JOIN v2_voice.private_boot_budget b USING(switch_core)`;
function capacity(row){
 const {configured,state,valid,used,rotationInstalled,unknown,occupied}=row;
 for(const v of [configured,unknown,occupied,rotationInstalled])assert.equal(typeof v,"boolean");
 assert.ok(Number.isSafeInteger(used)&&used>=0);
 assert.ok(configured?["active","draining"].includes(state)&&typeof valid==="boolean":state===null&&used===0);
 const status=unknown?"quarantine":!configured?"uncommissioned":state==="draining"?"draining":
  !valid?"inactive":used>=63?"full":used>=60?"rotate":"available";
 return {status,used,remaining:configured&&valid&&state==="active"?Math.max(0,63-used):0,
  occupied,rotationInstalled,checkDrain:rotationInstalled&&!occupied&&!unknown&&["rotate","full"].includes(status)};
}
if(require.main===module)try{
 const S=require("./Release-State.cjs");
 S.guard();
 const c=capacity(JSON.parse(S.sql(query)));
 console.log(JSON.stringify(c));
 process.exitCode=c.status==="available"?0:c.status==="quarantine"?2:1;
}catch{console.error("Capacity observation failed");process.exitCode=3}
module.exports={query,capacity};
