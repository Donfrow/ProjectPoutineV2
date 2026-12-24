"use strict";
// The predecessor receipt remains immutable. Only a verified, idle C15 database
// can record a new digest. Rehearsal uses the same locks, DDL and checks as install.
const fs=require("node:fs"), assert=require("node:assert/strict");
const S=require("./Release-State.cjs"), gate=require("./CallbackServiceSchema.cjs");
const op=require("./Install-CallbackService.cjs"), old=require("./CallbackLifecycle.cjs");
const table="v2_voice.callback_c26_release";
const predecessor="59e3db211c3889374a0a66ce4ab1de933ba44b7050650efde16ab33fe6b1aeb2";
const expected="9a5fd53b52398c8e409700409e7c048e50f291e94131f925249b2a3f176860fb";
function source(){
 const body=["workflow","telecom","pause"].map(name=>
  fs.readFileSync("internal/voice/callback_private_"+name+".sql","utf8").replaceAll("\r\n","\n")).join("\n");
 assert.ok(!/^\s*(?:\\|(?:COMMIT|ROLLBACK|BEGIN)\s*;)/im.test(body));
 return body;
}
const extra=`(SELECT sha256(convert_to(string_agg(line,chr(10) ORDER BY line COLLATE "C"),'UTF8')) FROM (
 SELECT pg_get_functiondef(p.oid)||p.proowner::text||coalesce(p.proacl::text,'') AS line FROM pg_proc p
 WHERE (pronamespace='v2_workflow'::regnamespace AND proname IN ('protect_callback_variables','callback_transition','expire_callback_variables','purge_callback_variables','lock_alert_reference'))
 OR (pronamespace='v2_voice'::regnamespace AND proname IN ('report_sip_result','guard_installed_callback_deferral'))
 UNION ALL SELECT pg_get_viewdef(oid)||relowner::text||coalesce(relacl::text,'')||coalesce(reloptions::text,'') FROM pg_class WHERE oid IN ('v2_workflow.callback_alert_reasons'::regclass,'v2_routing.callback_deferred_events'::regclass)
 UNION ALL SELECT pg_get_triggerdef(oid)||tgenabled::text FROM pg_trigger WHERE tgname IN
 ('protect_callback_variables','callback_transition','callback_cancelled','private_pause_settle','reserve_private_boot_slot')
 UNION ALL SELECT relname||relrowsecurity::text||relforcerowsecurity::text||coalesce(relacl::text,'') FROM pg_class
 WHERE oid IN ('v2_voice.private_sip_results'::regclass,'v2_voice.private_pause_requests'::regclass,
 'v2_voice.private_boot_budget'::regclass,'v2_workflow.callback_variable_policy'::regclass)
 ) items)`;
function successor(){
 assert.equal(S.hash(source()),expected);
 const predicate=`body=decode('${predecessor}','hex') AND EXISTS(SELECT FROM ${table} WHERE version=1
 AND sha256='${expected}' AND body=${old.catalog} AND additional=${extra})`;
 const result=old.verify.replace("body="+old.catalog,()=>predicate);
 assert.notEqual(result,old.verify);
 return result+`DO $$ BEGIN
 IF has_any_column_privilege('v2_callback_alert','v2_routing.callback_pauses','SELECT') OR has_table_privilege('v2_callback_alert','v2_routing.callback_deferred_events','SELECT')
 OR NOT has_function_privilege('v2_callback_service_receiver','v2_voice.report_sip_result(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,text)','EXECUTE')
 OR (SELECT count(*) FROM pg_trigger WHERE tgenabled='O' AND tgname IN
 ('protect_callback_variables','callback_transition','callback_cancelled','private_pause_settle','reserve_private_boot_slot'))<>5
 OR EXISTS(SELECT FROM pg_roles WHERE rolname='v2_callback_variable_lifecycle' AND (rolcanlogin OR rolsuper OR rolbypassrls))
 THEN RAISE EXCEPTION 'C26 release mismatch'; END IF; END $$;`;
}
const idle=`LOCK TABLE v2_voice.callback_service_stations,v2_voice.callback_service_outbox,v2_voice.callback_return_routes IN SHARE MODE;
DO $$ BEGIN
 IF EXISTS(SELECT FROM v2_voice.callback_service_stations) OR EXISTS(SELECT FROM v2_voice.callback_service_outbox)
 OR EXISTS(SELECT FROM v2_voice.callback_return_routes)
 OR (SELECT count(*) FROM pg_authid a WHERE rolname IN ('v2_callback_service_worker','v2_callback_service_receiver',
 'v2_callback_service_definer','v2_callback_native_witness','v2_callback_private_lifecycle')
 AND rolpassword IS NULL AND NOT(rolcanlogin OR rolsuper OR rolinherit OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)
 AND NOT EXISTS(SELECT FROM pg_auth_members WHERE a.oid IN (member,roleid)))<>5
 THEN RAISE EXCEPTION 'station must remain sealed'; END IF; END $$;`;
function main(action){
 S.guard();
 assert.ok(["status","install","rehearse"].includes(action)&&process.argv.length<=3);
 const verify=successor();
 old.main("status");
 const exists=()=>S.sql("SELECT to_regclass('"+table+"') IS NOT NULL")==="t";
 const prior=exists(), rollback=action!=="install", inspect=action==="status";
 if(inspect)assert.ok(prior);
 const before=inspect?null:gate.snapshot();
 const install=old.verify+`DO $$ BEGIN IF NOT EXISTS(SELECT FROM v2_voice.callback_private_release
 WHERE version=1 AND body=decode('${predecessor}','hex')) THEN RAISE EXCEPTION 'wrong predecessor'; END IF; END $$;`
 +source()+`
 CREATE TABLE ${table}(version int PRIMARY KEY CHECK(version=1),sha256 text NOT NULL,body bytea NOT NULL,additional bytea NOT NULL);
 REVOKE ALL ON ${table} FROM PUBLIC;
 INSERT INTO ${table} VALUES(1,'${expected}',${old.catalog},${extra});`;
 op.transaction((inspect?"":gate.locked+idle)+op.checkReceipt(gate.approved)+(prior?"":install)+verify+(inspect?"":idle),rollback);
 assert.equal(exists(),prior||!rollback);
 if(before)assert.deepEqual(gate.snapshot(),before);
 return {action,sha256:expected,installed:exists(),changed:!prior&&!rollback,at:new Date()};
}
module.exports={source,successor,main,idle};
if(require.main===module)try{console.log(JSON.stringify(main(process.argv[2]||"status")))}
catch(e){console.error("C26 refused",e.stack?.match(/\w+\.cjs:\d+/g),e.stderr?.slice(0,280));process.exitCode=1}
