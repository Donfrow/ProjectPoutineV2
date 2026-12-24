"use strict";
// Additive, sealed installation. Connected operation requires a separately
// commissioned generation. Installation never inserts authority rows.
const fs=require("node:fs"),assert=require("node:assert/strict");
const S=require("./Release-State.cjs"),op=require("./Install-CallbackService.cjs");
const gate=require("./CallbackServiceSchema.cjs"),c26=require("./CallbackC26.cjs"),prior=require("./CallbackC27.cjs");
const expected="3e24908c1f4b6f053efee592c93278e520ac95589596ab9a1a853f64d1baecc9";
const marker="v2_voice.callback_c28_release";
const authority="v2_voice.callback_connected_authority_v2";
function source(){
 const ddl=fs.readFileSync("internal/voice/callback_connected_v2.sql","utf8").replaceAll("\r\n","\n");
 assert.ok(!/^\s*(?:\\|(?:COMMIT|ROLLBACK|BEGIN)\s*;)/im.test(ddl));
 return ddl;
}
const names="'station_connected_v2','request_connected_end_v2','read_connected_pause_v2','apply_connected_pause_v2','connected_limit_v2','connected_custody_v2','connected_reconcile_v2'";
const catalog=`(SELECT sha256(convert_to(string_agg(entry,chr(10) ORDER BY entry COLLATE "C"),'UTF8')) FROM (
 SELECT pg_get_functiondef(oid)||proowner::text||coalesce(proacl::text,'') AS entry FROM pg_proc
 WHERE pronamespace='v2_voice'::regnamespace AND proname IN (${names})
 UNION ALL SELECT relowner::text||relrowsecurity::text||coalesce(relacl::text,'') FROM pg_class WHERE oid='${authority}'::regclass
 UNION ALL SELECT attname||atttypid::text||attnotnull::text||coalesce(pg_get_expr(d.adbin,d.adrelid),'')||coalesce(attacl::text,'')
 FROM pg_attribute a LEFT JOIN pg_attrdef d ON (a.attrelid,a.attnum)=(d.adrelid,d.adnum)
 WHERE (attrelid='${authority}'::regclass AND attnum>0 AND NOT attisdropped)
 OR (attrelid='v2_identity.sessions'::regclass AND attname IN ('tenant_id','user_id','token_hash','expires_at'))
 UNION ALL SELECT polname||polroles::text||pg_get_expr(polqual,polrelid) FROM pg_policy
 WHERE polrelid='${authority}'::regclass OR (polrelid='v2_identity.sessions'::regclass AND polname='connected_expiry')
 UNION ALL SELECT pg_get_constraintdef(oid)||convalidated::text FROM pg_constraint WHERE conrelid='${authority}'::regclass
 ) entries)`;
const verify=`DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM ${marker} WHERE version=1 AND sha256='${expected}' AND body=${catalog})
 OR (SELECT count(*) FROM pg_proc p WHERE pronamespace='v2_voice'::regnamespace AND proname IN (${names})
 AND prosecdef AND NOT has_function_privilege('public',p.oid,'EXECUTE'))<>7
 OR EXISTS(SELECT FROM pg_roles r WHERE NOT r.rolsuper AND r.rolname<>'pg_write_all_data' AND has_table_privilege(r.oid,'${authority}','INSERT,UPDATE,DELETE,TRUNCATE'))
 OR NOT EXISTS(SELECT FROM pg_class WHERE oid='${authority}'::regclass AND relrowsecurity)
 THEN RAISE EXCEPTION 'C28 catalog mismatch'; END IF; END $$;`;
function main(action){
 S.guard();
 assert.ok(["status","rehearse","install"].includes(action)&&process.argv.length<=3);
 const ddl=source();assert.equal(S.hash(ddl),expected);
 prior.main("status");
 const exists=()=>S.sql("SELECT to_regclass('"+marker+"') IS NOT NULL")==="t";
 const inspect=action==="status",rollback=action!=="install",installed=exists();
 if(inspect)assert.ok(installed);
 const before=inspect?null:gate.snapshot();
 const idle=inspect?"":gate.locked+c26.idle;
 const install=ddl+`
 CREATE TABLE ${marker}(version integer PRIMARY KEY CHECK(version=1),sha256 text NOT NULL,body bytea NOT NULL);
 REVOKE ALL ON ${marker} FROM PUBLIC;
 INSERT INTO ${marker} VALUES(1,'${expected}',${catalog});`;
 const base=op.checkReceipt(gate.approved)+c26.successor()+prior.verify;
 op.transaction(idle+base+(installed?"":install)+verify+base+(inspect?"":`DO $$ BEGIN IF EXISTS(SELECT FROM ${authority}) THEN RAISE EXCEPTION 'active connected authority'; END IF; END $$;`),rollback);
 assert.equal(exists(),installed||!rollback);
 if(before)assert.deepEqual(gate.snapshot(),before);
 if(exists())require("./CallbackCredentials.cjs").privileges();
 return {action,at:new Date(),installed:exists(),sha256:expected,changed:!installed&&!rollback};
}
module.exports={source,main,verify};
if(require.main===module)try{console.log(JSON.stringify(main(process.argv[2]||"status")))}
catch(e){console.error("C28 refused",e.stack?.match(/\w+\.cjs:\d+/g),e.message?.startsWith("kubectl")?e.message.slice(0,150):"validation failed");process.exitCode=1}
