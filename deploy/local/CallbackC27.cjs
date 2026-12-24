"use strict";
// Additive release. C26 and C15 remain independently verifiable.
const assert=require("node:assert/strict"),fs=require("node:fs");
const S=require("./Release-State.cjs"),gate=require("./CallbackServiceSchema.cjs");
const op=require("./Install-CallbackService.cjs"),prior=require("./CallbackC26.cjs");
const marker="v2_voice.callback_c27_release";
const expected="a6a93b0968fe4159e9dc226609e194711759f8fd10ec4a5d15715dc3bc5a5893";
function source(){
 const ddl=["hours","capacity"].map(n=>fs.readFileSync("internal/voice/callback_private_"+n+".sql","utf8").replaceAll("\r\n","\n")).join("\n");
 assert.ok(!/^\s*(?:\\|(?:COMMIT|ROLLBACK|BEGIN)\s*;)/im.test(ddl));
 return ddl;
}
const catalog=`(SELECT sha256(convert_to(string_agg(entry,chr(10) ORDER BY entry COLLATE "C"),'UTF8')) FROM (
 SELECT pg_get_functiondef(p.oid)||p.proowner::text||coalesce(p.proacl::text,'') AS entry FROM pg_proc p
 WHERE (pronamespace='v2_workflow'::regnamespace AND proname IN ('validate_alert_weekly','callback_alert_window','guard_alert_window'))
 OR (pronamespace='v2_voice'::regnamespace AND proname='rotate_callback_boot')
 UNION ALL SELECT pg_get_triggerdef(oid)||tgenabled::text FROM pg_trigger WHERE tgrelid='v2_workflow.alert_fires'::regclass AND tgname='guard_alert_window'
 UNION ALL SELECT conname||pg_get_constraintdef(oid)||convalidated::text FROM pg_constraint WHERE conrelid='v2_voice.callback_boot_rotations'::regclass
 OR (conrelid='v2_workflow.alert_hours'::regclass AND conname='weekly_hours_valid')
 UNION ALL SELECT relowner::text||coalesce(relacl::text,'') FROM pg_class WHERE oid='v2_voice.callback_boot_rotations'::regclass
 ) entries)`;
const verify=`DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM ${marker} WHERE version=1 AND sha256='${expected}' AND body=${catalog})
 OR NOT EXISTS(SELECT FROM pg_trigger WHERE tgrelid='v2_workflow.alert_fires'::regclass AND tgname='guard_alert_window' AND tgenabled='O')
 OR NOT EXISTS(SELECT FROM pg_constraint WHERE conrelid='v2_workflow.alert_hours'::regclass AND conname='weekly_hours_valid' AND convalidated)
 OR NOT has_function_privilege('v2_callback_alert','v2_workflow.callback_alert_window(jsonb,timestamptz,timestamptz,timestamptz)','EXECUTE')
 OR EXISTS(SELECT FROM pg_proc p CROSS JOIN LATERAL aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a
  WHERE p.oid='v2_voice.rotate_callback_boot(uuid,uuid,uuid,uuid,uuid,uuid,uuid)'::regprocedure
  AND (p.prosecdef OR p.proowner<>'v2_bootstrap'::regrole OR a.grantee<>p.proowner))
 THEN RAISE EXCEPTION 'C27 catalog mismatch'; END IF;
END $$;`;
function main(action){
 S.guard();
 assert.ok(["status","rehearse","install"].includes(action)&&process.argv.length<=3);
 const ddl=source();
 assert.equal(S.hash(ddl),expected);
 prior.main("status");
 const exists=()=>S.sql("SELECT to_regclass('"+marker+"') IS NOT NULL")==="t";
 const inspect=action==="status",rollback=action!=="install",installed=exists();
 if(inspect)assert.ok(installed);
 const before=inspect?null:gate.snapshot();
 const idle=inspect?"":gate.locked+prior.idle;
 const install=ddl+`
 CREATE TABLE ${marker}(version integer PRIMARY KEY CHECK(version=1),sha256 text NOT NULL,body bytea NOT NULL);
 REVOKE ALL ON ${marker} FROM PUBLIC;
 INSERT INTO ${marker} VALUES(1,'${expected}',${catalog});`;
 op.transaction(idle+op.checkReceipt(gate.approved)+prior.successor()+(installed?"":install)+verify+prior.successor(),rollback);
 assert.equal(exists(),installed||!rollback);
 if(before)assert.deepEqual(gate.snapshot(),before);
 return {action,at:new Date(),installed:exists(),sha256:expected,changed:!installed&&!rollback};
}
module.exports={source,main,verify};
if(require.main===module)try{console.log(JSON.stringify(main(process.argv[2]||"status")))}
catch(e){console.error("C27 refused",e.stack?.match(/\w+\.cjs:\d+/g),e.stderr?.slice(0,220));process.exitCode=1}
