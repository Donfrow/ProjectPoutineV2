"use strict";
// Install the return-identity migration or manage a private extension mapping.
// No caller numbers, SIP addresses, identity keys or credentials in output.
const fs=require("node:fs"),assert=require("node:assert/strict"),{isIPv4}=require("node:net");
const S=require("./Release-State.cjs"),C=require("./Release-CallbackC1.cjs"),gate=require("./CallbackServiceSchema.cjs"),op=require("./Install-CallbackService.cjs");
const digest="5970e1f80d8801ffddb9b020f0ea053ef64b66796dd423dddf32511c31efb22e";
const table="v2_voice.callback_return_release";
const guard=op.checkReceipt(gate.approved);
const checks=`DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM ${table} WHERE version=1 AND sha256='${digest}'
 AND body=sha256(convert_to(pg_get_functiondef('v2_voice.callback_service_live(uuid,uuid,uuid)'::regprocedure),'UTF8')))
 OR (SELECT count(*) FROM pg_proc p WHERE pronamespace='v2_voice'::regnamespace
 AND starts_with(proname,'callback_return_') AND NOT has_function_privilege('public',p.oid,'EXECUTE'))<>4
 OR NOT has_function_privilege('v2_routing','v2_voice.callback_return_ready(uuid,uuid,uuid,uuid)','EXECUTE')
 OR has_table_privilege('v2_routing','v2_voice.callback_return_routes','SELECT,INSERT,UPDATE,DELETE')
 OR NOT EXISTS(SELECT FROM pg_trigger WHERE tgrelid='v2_voice.callback_requests'::regclass AND tgname='callback_return_bind' AND tgenabled='O')
 THEN RAISE EXCEPTION 'return routing catalog mismatch'; END IF;
END $$;`;
function input(obj,action){
 const keys=action==="register"?["binding","identity","queue","target","tenant"]:["binding","queue","route","tenant"];
 assert.deepEqual(Object.keys(obj).sort(),keys);
 for(const k of keys){
  const v=obj[k];assert.equal(typeof v,"string");
  if(k==="target"){
   const host=/^sip:[0-9]{2,12}@([0-9.]+):5060$/.exec(v)?.[1];
   assert.ok(host&&isIPv4(host)&&/^(10\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.)/.test(host));
  }else{
   assert.match(v,/^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$/);
   assert.notEqual(v,"00000000-0000-0000-0000-000000000000");
  }
 }
 return obj;
}
function main([action="status",...args]){
 assert.ok(["rehearse","install","status","register","revoke"].includes(action));
 const operator=["register","revoke"].includes(action);
 assert.equal(args.length,operator?1:0);
 S.guard();
 const source=fs.readFileSync("internal/voice/callback_return.sql","utf8").replaceAll("\r\n","\n");
 assert.equal(S.hash(source),digest);
 const installed=()=>S.sql("SELECT to_regclass('"+table+"') IS NOT NULL")==="t";
 const existed=installed();
 if(action==="install"||action==="rehearse"){
  const before=gate.snapshot();
  const migration=source+`
 CREATE TABLE ${table}(version integer PRIMARY KEY CHECK(version=1),sha256 text NOT NULL,body bytea NOT NULL);
 REVOKE ALL ON ${table} FROM PUBLIC;
 INSERT INTO ${table} VALUES(1,'${digest}',sha256(convert_to(pg_get_functiondef('v2_voice.callback_service_live(uuid,uuid,uuid)'::regprocedure),'UTF8')));`;
  const rollback=action==="rehearse";
  op.transaction(gate.locked+guard+`DO $$ BEGIN
   IF EXISTS(SELECT FROM pg_roles WHERE rolname IN ('v2_callback_service_worker','v2_callback_service_receiver','v2_callback_service_definer') AND rolcanlogin)
    OR EXISTS(SELECT FROM v2_voice.callback_service_outbox)
    OR EXISTS(SELECT FROM v2_voice.callback_service_stations)
    THEN RAISE EXCEPTION 'active service'; END IF; END $$;`+(existed?"":migration)+checks,rollback);
  assert.equal(installed(),existed||!rollback);
  assert.deepEqual(gate.snapshot(),before);
  return {action,digest,installed:installed(),changed:!rollback&&!existed,workloadsUnchanged:true};
 }
 assert.ok(existed);
 if(!operator){
  op.transaction(guard+checks,true);
  const [routes,enabled]=S.sql("SELECT count(*),count(*) FILTER (WHERE revoked_at IS NULL) FROM v2_voice.callback_return_routes").split("|").map(Number);
  return {routes,enabled,digest};
 }
 const f=fs.lstatSync(args[0]);assert.ok(f.isFile()&&f.size<2048);
 const {tenant:t,binding:b,queue:q,identity,target,route}=input(JSON.parse(fs.readFileSync(args[0],"utf8")),action);
 const register=action==="register";
 if(register){C.run("Check-StateRelease");op.verifyEnrollmentHost()}
 const sql=register?`INSERT INTO v2_voice.callback_return_routes(tenant_id,binding,queue_id,identity_id,target)
 SELECT '${t}','${b}','${q}','${identity}','${target}' WHERE EXISTS(
 SELECT FROM v2_voice.callback_service_stations WHERE (tenant_id,binding,queue_id)=('${t}','${b}','${q}') AND state='active' AND expires_at>now())
 RETURNING route_id`:`UPDATE v2_voice.callback_return_routes SET revoked_at=clock_timestamp()
 WHERE (tenant_id,binding,queue_id,route_id)=('${t}','${b}','${q}','${route}') AND revoked_at IS NULL RETURNING route_id`;
 const receipt=op.transaction(guard+checks+`SELECT pg_advisory_xact_lock(hashtextextended('${t}',963634));`+sql+";");
 assert.match(receipt,/^[0-9a-f-]{36}$/);
 return {action,route:receipt};
}
if(require.main===module)try{console.log(JSON.stringify({at:new Date(),...main(process.argv.slice(2))}))}
catch(e){console.error("Private callback routes refused",e.stack?.match(/(?:CallbackRoutes|CallbackServiceSchema|Install-CallbackService)\.cjs:\d+/g));process.exitCode=1}
module.exports={input};
