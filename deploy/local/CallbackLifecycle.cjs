"use strict";
const fs=require("node:fs"),assert=require("node:assert/strict");
const S=require("./Release-State.cjs"),gate=require("./CallbackServiceSchema.cjs"),op=require("./Install-CallbackService.cjs");
const expected="eea0e0cab9a328908ddfb88540023c88d39f96c41fce238ecb5f5c0b784dcb5f";
const table="v2_voice.callback_private_release";
const catalog=`(SELECT sha256(convert_to(string_agg(pg_get_functiondef(p.oid)||p.proowner::text||coalesce(p.proacl::text,''),chr(10) ORDER BY p.oid),'UTF8'))
 FROM pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace AND (position('private' in proname)>0
 OR proname IN ('guard_callback_custody_join','callback_browser_station_link_current_scope','append_installed_callback_deferral','installed_apply_callback_deferral')))`;
const verify=`DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM ${table} WHERE version=1 AND sha256='${expected}' AND body=${catalog})
 OR (SELECT count(*) FROM pg_trigger WHERE tgrelid='v2_voice.callback_joined_attempts'::regclass
 AND tgname IN ('private_callback_projection','private_deferral') AND tgenabled='O')<>2
 OR NOT has_function_privilege('v2_routing','v2_voice.complete_private_callback(uuid,uuid,uuid,uuid,bigint,bytea,uuid,text)','EXECUTE')
 OR (SELECT count(*) FROM pg_proc p WHERE pronamespace='v2_voice'::regnamespace AND p.prorettype<>'trigger'::regtype
 AND has_function_privilege('v2_callback_native_witness',p.oid,'EXECUTE'))<>2
 OR EXISTS(SELECT FROM pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace AND position('private' in proname)>0 AND has_function_privilege('public',p.oid,'EXECUTE'))
 THEN RAISE EXCEPTION 'private callback catalog mismatch'; END IF;
END $$;`;
function main(action){
 S.guard();
 assert.ok(["status","rehearse","install"].includes(action)&&process.argv.length<=3);
 const source=["station_service_v2","private_lifecycle","private_deferral"].map(n=>fs.readFileSync("internal/voice/callback_"+n+".sql","utf8").replaceAll("\r\n","\n")).join("\n");
 assert.equal(S.hash(source),expected);
 assert.ok(!/^\s*(?:\\|(?:COMMIT|ROLLBACK|BEGIN)\s*;)/im.test(source));
 const exists=()=>S.sql("SELECT to_regclass('"+table+"') IS NOT NULL")==="t";
 const prior=exists(),inspect=action==="status",rollback=action!=="install";
 const before=inspect?null:gate.snapshot();
 if(inspect)assert.ok(prior);
 const install=source+`
 CREATE TABLE ${table}(version integer PRIMARY KEY CHECK(version=1),sha256 text NOT NULL,body bytea NOT NULL);
 REVOKE ALL ON ${table} FROM PUBLIC;
 INSERT INTO ${table} VALUES(1,'${expected}',${catalog});`;
 const idle=`DO $$ BEGIN
 IF EXISTS(SELECT FROM v2_voice.callback_service_stations) OR EXISTS(SELECT FROM v2_voice.callback_service_outbox)
 OR EXISTS(SELECT FROM v2_voice.callback_return_routes)
 OR (SELECT count(*) FROM pg_authid a WHERE rolname IN ('v2_callback_service_worker','v2_callback_service_receiver',
 'v2_callback_service_definer','v2_callback_native_witness','v2_callback_private_lifecycle')
 AND rolpassword IS NULL AND NOT(rolcanlogin OR rolsuper OR rolinherit OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)
 AND NOT EXISTS(SELECT FROM pg_auth_members WHERE a.oid IN (member,roleid)))<>5
 THEN RAISE EXCEPTION 'private callbacks must be sealed'; END IF;
 END $$;`;
 op.transaction((inspect?"":gate.locked)+op.checkReceipt(gate.approved)+
 `DO $$ BEGIN IF NOT EXISTS(SELECT FROM v2_voice.callback_return_release WHERE version=1
 AND sha256='5970e1f80d8801ffddb9b020f0ea053ef64b66796dd423dddf32511c31efb22e'
 AND body=sha256(convert_to(pg_get_functiondef('v2_voice.callback_service_live(uuid,uuid,uuid)'::regprocedure),'UTF8')))
 THEN RAISE EXCEPTION 'return release mismatch'; END IF; END $$;`+
 (prior?"":install)+(prior&&S.sql("SELECT to_regclass('v2_voice.callback_c26_release') IS NOT NULL")==="t"
 ? require("./CallbackC26.cjs").successor() : verify)+(inspect?"":idle),rollback);
 assert.equal(exists(),prior||!rollback);
 if(before)assert.deepEqual(gate.snapshot(),before);
 return {at:new Date(),action,sha256:expected,installed:exists(),changed:!prior&&!rollback,before};
}
module.exports={catalog,verify,expected,main};
if(require.main===module)try{console.log(JSON.stringify(main(process.argv[2]||"status")))}
catch(e){console.error("Callback lifecycle refused",e.stack?.match(/\w+\.cjs:\d+/g),e.stderr?.slice(0,280));process.exitCode=1}

