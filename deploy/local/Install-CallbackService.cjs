"use strict";
// C14 local operator. Installation never opens a login, enables routing,
// enrolls a station or starts a process. Monitoring and drain/revoke do
// not require an idle cluster. All displayed results are aggregate counts.
const fs=require("node:fs"),assert=require("node:assert/strict");
const {isIPv4}=require("node:net");
const S=require("./Release-State.cjs");
const C=require("./Release-CallbackC1.cjs");
const gate=require("./CallbackServiceSchema.cjs");
const migration="internal/voice/callback_service.sql";
const marker="v2_voice.callback_service_release";
const roles=["worker","receiver","definer"].map(s=>"v2_callback_service_"+s);
const roleList=roles.map(x=>"'"+x+"'").join(",");
const routes={
  worker:["intent","poll","reconcile","unknown"],
  receiver:["authorized","consume"]
};
const permissions=`(SELECT count(*) FROM pg_proc WHERE pronamespace='v2_voice'::regnamespace
 AND starts_with(proname,'callback_service_'))=12
 AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='v2_voice.callback_reservations'::regclass
 AND tgname='callback_service_enqueue' AND tgenabled='O' AND tgfoid='v2_voice.callback_service_enqueue()'::regprocedure)
 AND `+Object.entries(routes).map(([kind,names])=>{
  const role="'v2_callback_service_"+kind+"'";
  return `((SELECT array_agg(p.proname::text ORDER BY p.proname)
    FROM pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace
    AND starts_with(p.proname,'callback_service_') AND has_function_privilege(${role},p.oid,'EXECUTE'))
    IS NOT DISTINCT FROM ARRAY[${names.map(n=>"'callback_service_"+n+"'").join(",")}]
    AND NOT has_table_privilege(${role},'v2_voice.callback_service_stations','SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')
    AND NOT has_table_privilege(${role},'v2_voice.callback_service_outbox','SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER'))`;
}).join(" AND ");
let phase="arguments";
function uuid(v){
  assert.equal(typeof v,"string");
  assert.match(v,/^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/);
  assert.notEqual(v,"00000000-0000-0000-0000-000000000000");
  return v;
}
function enrollment(file){
  const f=fs.lstatSync(file);
  assert.ok(f.isFile()&&f.size<=2048);
  const o=JSON.parse(fs.readFileSync(file,"utf8"));
  assert.deepEqual(Object.keys(o).sort(),["binding","expires","queue","runtime","station","target","tenant"]);
  const ids=[o.tenant,o.station,o.binding,o.queue,o.runtime].map(uuid);
  assert.equal(typeof o.target,"string");
  const address=/^sip:[0-9]{2,12}@([0-9.]+):5060$/.exec(o.target)?.[1];
  assert.ok(address&&isIPv4(address)&&/^(10\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.)/.test(address));
  assert.equal(typeof o.expires,"string");
  assert.match(o.expires,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{3})?Z$/);
  const expiry=new Date(o.expires);
  assert.equal(expiry.toISOString(),o.expires.includes(".")?o.expires:o.expires.replace("Z",".000Z"));
  const ttl=expiry.getTime()-Date.now();
  assert.ok(ttl>0&&ttl<=30*86400000);
  return "callback_service_enroll("+[...ids,o.target,o.expires].map(x=>"'"+x+"'").join(",")+")";
}
const catalog=`SELECT to_regclass('${marker}') IS NOT NULL,
 (SELECT count(*) FROM pg_roles WHERE rolname IN (${roleList})),
 (SELECT count(*) FROM pg_class WHERE relnamespace='v2_voice'::regnamespace
  AND relname IN ('callback_service_stations','callback_service_outbox')),
 (SELECT count(*) FROM pg_proc WHERE pronamespace='v2_voice'::regnamespace
  AND starts_with(proname,'callback_service_'))`;
function transaction(body,rehearse=false){
  return S.k(["exec","-i","postgres-0","--","psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],
    `BEGIN;
SET LOCAL lock_timeout='2s';
SET LOCAL statement_timeout='15s';
SET LOCAL synchronous_commit=on;
DO $$ BEGIN
 IF current_database()<>'poutine_v2' OR current_user<>'v2_bootstrap'
 OR (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
 OR NOT pg_try_advisory_xact_lock(hashtextextended('v2.callback_service.install',0))
 THEN RAISE EXCEPTION 'C14 target unavailable'; END IF;
END $$;
${body}
${rehearse?"ROLLBACK":"COMMIT"};`);
}
function checkReceipt(sha){
  return `DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM ${marker} WHERE version=1 AND sha256='${sha}')
 OR NOT EXISTS(SELECT FROM pg_class WHERE oid='${marker}'::regclass AND relowner='v2_bootstrap'::regrole)
 THEN RAISE EXCEPTION 'C14 receipt mismatch'; END IF;
END $$;`;
}
function install(source,sha,rehearse=false){
  assert.ok(!/^\s*(?:\\|(?:COMMIT|ROLLBACK|BEGIN)\s*;)/im.test(source));
  transaction(gate.locked+gate.prior+`DO $$ BEGIN
 IF EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
 OR EXISTS (SELECT FROM pg_roles WHERE rolname IN (${roleList}))
 THEN RAISE EXCEPTION 'C14 requires idle routes and new roles'; END IF;
END $$;
${source}
RESET ROLE;
CREATE TABLE ${marker} (version integer PRIMARY KEY CHECK(version=1),sha256 text NOT NULL CHECK(sha256 ~ '^[0-9a-f]{64}$'));
REVOKE ALL ON ${marker} FROM PUBLIC;
INSERT INTO ${marker} VALUES(1,'${sha}');
${checkReceipt(sha)}
DO $$ BEGIN
 IF (SELECT count(*) FROM pg_roles WHERE rolname IN (${roleList})
  AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))<>3
 OR EXISTS(SELECT FROM v2_voice.callback_service_stations)
 OR EXISTS(SELECT FROM v2_voice.callback_service_outbox)
 OR NOT (${permissions})
 THEN RAISE EXCEPTION 'C14 expected inactive installation'; END IF;
END $$;`+gate.inactive(roleList,permissions),rehearse);
}
function verifyEnrollmentHost(){
  // Enrollment requires an active runtime. The migration's idle-only
  // inventory cannot be used for that operation.
  const topology=require("./FreeSwitchTopology.cjs");
  const get=(...args)=>JSON.parse(S.k(["get",...args,"-o","json"]));
  const pods=name=>get("pods","-l","app.kubernetes.io/name="+name).items;
  topology.requireSetup(get);
  topology.requireSystem(get("deploy","platform-system"),pods("platform-system"),get("rs",topology.currentSystem.rs));
  const receipt=C.current();
  for(const [name,expected] of [["platform-tenant",receipt],["voice-switch",receipt.voice]]){
    const d=get("deploy",name),list=pods(name);
    assert.equal(list.length,1);
    assert.equal(list[0].metadata.uid,expected.pod);
    assert.ok(!list[0].metadata.deletionTimestamp);
    assert.equal(S.hash(JSON.stringify(d.spec.template)),expected.templateHash);
    assert.equal(d.status.observedGeneration,d.metadata.generation);
    assert.ok(list[0].status.conditions.some(c=>c.type==="Ready"&&c.status==="True"));
  }
}
function main([action="status",...args]){
  assert.ok(["preflight","status","install","schema-rehearse","schema-install","enroll","drain","revoke"].includes(action));
  assert.equal(args.length,action==="enroll"?1:["drain","revoke"].includes(action)?2:0);
  const fn=action==="enroll"?enrollment(args[0]):args.length?
    `callback_service_state('${uuid(args[0])}','${uuid(args[1])}','${action}')`:null;
  phase="local V2 identity";
  S.guard();
  if(["preflight","install"].includes(action)){
    phase="release, trust and idle guards";
    C.checkPrereqs();
    S.idle();
  }
  phase="migration source";
  const source=fs.readFileSync(migration,"utf8").replaceAll("\r\n","\n");
  for(const name of ["enroll","state","recipient","enqueue","live","gate",...Object.values(routes).flat()]){
    assert.ok(source.includes("CREATE FUNCTION v2_voice.callback_service_"+name+"("));
  }
  const sha=S.hash(source);
  const schemaOnly=action==="schema-rehearse"||action==="schema-install";
  if(schemaOnly||action==="install"||action==="enroll")assert.equal(sha,gate.approved);
  phase="inactive V2 inventory";
  const before=schemaOnly?gate.snapshot():null;
  phase="catalog";
  const absent=S.sql(catalog)==="f|0|0|0";
  if(absent&&action!=="install"&&!schemaOnly){
    assert.ok(!fn);
    return {action,installed:false,sha};
  }
  if(absent){
    phase="migration";
    install(source,sha,action==="schema-rehearse");
    if(action==="schema-rehearse"){
      assert.equal(S.sql(catalog),"f|0|0|0");
      assert.deepEqual(gate.snapshot(),before);
      return {action,installed:false,rollback:true,sha,before};
    }
  }
  if(schemaOnly||action==="install"){
    phase="inactive postflight";
    transaction(gate.locked+checkReceipt(sha)+gate.inactive(roleList,permissions));
    if(schemaOnly)assert.deepEqual(gate.snapshot(),before);
  }
  phase="release verification";
  assert.equal(S.sql("SELECT sha256 FROM "+marker+" WHERE version=1 AND "+permissions),sha);
  if(fn){
    phase=action;
    if(action==="enroll"){
      C.run("Check-StateRelease");
      verifyEnrollmentHost();
    }
    assert.equal(transaction(checkReceipt(sha)+"\nSELECT v2_voice."+fn+";"),"t");
  }
  phase="aggregate status";
  const [stations,active,outbox,unknown,loginRoles]=S.sql(`SELECT count(*),count(*) FILTER(WHERE state='active'),
 (SELECT count(*) FROM v2_voice.callback_service_outbox),
 (SELECT count(*) FROM v2_voice.callback_service_outbox WHERE state='unknown'),
 (SELECT count(*) FROM pg_roles WHERE rolname IN (${roleList}) AND rolcanlogin)
 FROM v2_voice.callback_service_stations`).split("|").map(Number);
  return {action,installed:true,sha,stations,active,outbox,unknown,loginRoles,...(schemaOnly?{before,changed:absent,applicationApproved:false}:{})};
}
if(require.main===module){
  try{console.log(JSON.stringify(main(process.argv.slice(2))))}
  catch(e){console.error("C14 failed during "+phase+" at "+(e.stack?.match(/Install-CallbackService\.cjs:\d+/)?.[0]||"guard"));process.exitCode=1}
}
module.exports={enrollment,transaction,checkReceipt,verifyEnrollmentHost};
