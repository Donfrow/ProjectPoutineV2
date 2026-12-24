"use strict";
// Temporary unbound local bootstrap. No authority, runtime, reservation or agent
// is created here. The receipt is sufficient for recovery without DSNs.
const {randomBytes,createHash,createHmac,pbkdf2Sync}=require("node:crypto");
const S=require("./Release-State.cjs");
const roles=Object.freeze({...require("./CallbackC7Profile.cjs").roles});
const eager=[roles.V2_CALLBACK_ENROLLMENT_DB,roles.V2_CALLBACK_BROWSER_BINDING_DB];
const roleList=Object.values(roles).map(r=>"'"+r+"'").join(",");
const suffix="@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable";
const sha=x=>createHash("sha256").update(x).digest("hex");
const random=n=>randomBytes(n).toString("hex");
function requireSafe(ok){
 if(!ok)throw Error("Invalid C8 role scope");
}
function validateTenant(tenant){
 requireSafe(typeof tenant==="string"&&/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(tenant));
}
function hex(v,n=64){
 requireSafe(typeof v==="string"&&v.length===n&&/^[0-9a-f]+$/.test(v));
 return v;
}
// PostgreSQL SCRAM-SHA-256 verifier for random ASCII credentials. The salt
// permits the same verifier to be reproduced after an interrupted commit.
function verifier(password,salt){
 const bytes=Buffer.from(hex(salt,32),"hex");
 const key=pbkdf2Sync(hex(password),bytes,4096,32,"sha256");
 const mac=label=>createHmac("sha256",key).update(label).digest();
 const stored=createHash("sha256").update(mac("Client Key")).digest("base64");
 const server=mac("Server Key").toString("base64");
 key.fill(0);
 return "SCRAM-SHA-256$4096:"+bytes.toString("base64")+"$"+stored+":"+server;
}
function prepare(tenant){
 validateTenant(tenant);
 const receipt={tenant,nonce:random(32),salts:{},verifiers:{},credentials:{}},dsns={};
 for(const [name,role] of Object.entries(roles)){
  const password=random(32);
  dsns[name]="postgres://"+role+":"+password+suffix;
  receipt.credentials[role]=sha(dsns[name]);
  if(eager.includes(role)){
   receipt.salts[role]=random(16);
   receipt.verifiers[role]=sha(verifier(password,receipt.salts[role]));
  }
 }
 return {dsns,receipt};
}
function transaction(mode,r,dsns){
 S.guard();
 validateTenant(r.tenant);
 const id=r.tenant,slug="c8-"+id;
 const marker=sha(["C8",id,hex(r.nonce),...Object.values(roles).map(role=>hex(r.credentials[role])),
  ...eager.map(role=>hex(r.verifiers[role]))].join("|"));
 const ownership=eager.map(role=>`(rolname='${role}' AND rolcanlogin AND rolpassword IS NOT NULL AND
   sha256(convert_to(rolpassword,'UTF8'))=decode('${hex(r.verifiers[role])}','hex'))`).join(" OR ");
 let changes="";
 if(mode==="open"){
  const passwords=new Set();
  for(const [name,role] of Object.entries(roles)){
   const dsn=dsns[name],prefix="postgres://"+role+":";
   requireSafe(typeof dsn==="string"&&dsn.startsWith(prefix)&&dsn.endsWith(suffix)&&sha(dsn)===r.credentials[role]);
   const password=hex(dsn.slice(prefix.length,-suffix.length));
   passwords.add(password);
   if(eager.includes(role)){
    const value=verifier(password,r.salts[role]);
    requireSafe(sha(value)===r.verifiers[role]);
    changes+="ALTER ROLE "+role+" LOGIN PASSWORD '"+value+"';\n";
   }
  }
  requireSafe(passwords.size===5);
 }else if(mode==="close"){
  changes=eager.map(role=>"ALTER ROLE "+role+" NOLOGIN PASSWORD NULL;").join("\n");
 }
 const statements=`
 BEGIN;
 SET LOCAL search_path=pg_catalog;
 SET LOCAL lock_timeout='750ms';
 SET LOCAL statement_timeout='5s';
 SET LOCAL log_min_error_statement='panic';
 SET LOCAL log_statement='none';
 SET LOCAL log_min_duration_statement=-1;
 DO $c8$
 DECLARE
   present boolean;
   is_active boolean;
   sealed boolean;
   owned boolean;
   actors integer;
   live boolean;
 BEGIN
   IF current_database()<>'poutine_v2' OR session_user<>'v2_bootstrap' OR current_user<>session_user
     OR (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
     OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
     THEN RAISE EXCEPTION 'C8 target'; END IF;
   PERFORM pg_advisory_xact_lock(963634);
   PERFORM 1 FROM pg_authid WHERE rolname IN (${roleList}) ORDER BY oid FOR UPDATE;
   SELECT count(*),bool_and(NOT rolcanlogin AND rolpassword IS NULL),
     count(*) FILTER (WHERE ${ownership})=2 AND count(*) FILTER (WHERE NOT rolcanlogin AND rolpassword IS NULL)=3
   INTO actors,sealed,owned FROM pg_authid a WHERE rolname IN (${roleList})
     AND NOT (rolsuper OR rolinherit OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)
     AND NOT EXISTS (SELECT FROM pg_auth_members m WHERE a.oid IN (m.roleid,m.member));
   IF actors<>5 THEN RAISE EXCEPTION 'C8 role drift'; END IF;
   SELECT active INTO is_active FROM v2_identity.tenants WHERE id='${id}' AND slug='${slug}'
     AND name='C8 unbound station' AND provision_digest=decode('${marker}','hex') FOR UPDATE;
   present:=FOUND;
   IF (NOT present AND EXISTS(SELECT FROM v2_identity.tenants WHERE id='${id}' OR slug='${slug}'))
     OR EXISTS(SELECT FROM v2_identity.users WHERE tenant_id='${id}')
     OR EXISTS(SELECT FROM v2_voice.bindings WHERE tenant_id='${id}')
     THEN RAISE EXCEPTION 'C8 tenant drift'; END IF;
   SELECT EXISTS(SELECT FROM pg_stat_activity WHERE usename IN (${roleList})) INTO live;
   IF '${mode}'='close' THEN
     IF live THEN RAISE EXCEPTION 'C8 connections remain'; END IF;
     IF sealed AND (NOT present OR NOT is_active) THEN RETURN; END IF;
     IF NOT (present AND is_active AND owned) THEN RAISE EXCEPTION 'C8 ownership'; END IF;
     ${changes}
     UPDATE v2_identity.tenants SET active=false WHERE id='${id}' AND active;
     IF NOT FOUND THEN RAISE EXCEPTION 'C8 deactivate'; END IF;
     RETURN;
   END IF;
   IF EXISTS(SELECT FROM pg_stat_activity WHERE usename IN (${roleList})
      AND (usename NOT IN ('${eager[0]}','${eager[1]}') OR datname IS DISTINCT FROM 'poutine_v2'))
      OR EXISTS(SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
      OR EXISTS(SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
      OR EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
      OR EXISTS(SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
      OR EXISTS(SELECT FROM v2_voice.calls WHERE state<>'closed')
      OR EXISTS(SELECT FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>now())
      OR EXISTS(SELECT FROM v2_identity.sessions WHERE expires_at>now())
      THEN RAISE EXCEPTION 'C8 not idle'; END IF;
   IF present AND is_active AND owned THEN RETURN; END IF;
   IF '${mode}'<>'open' OR present OR NOT sealed OR live THEN RAISE EXCEPTION 'C8 seal'; END IF;
   INSERT INTO v2_identity.tenants(id,slug,name,provision_digest,active)
     VALUES ('${id}','${slug}','C8 unbound station',decode('${marker}','hex'),true);
   ${changes}
 END;
 $c8$;
 COMMIT;
 SELECT 'c8-ok';
 `;
 try{
  requireSafe(S.k(["exec","-i","postgres-0","--","psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],statements)==="c8-ok");
 }catch{throw Error("C8 "+mode+" refused or interrupted. Recheck the scoped receipt.");}
 return true;
}
module.exports={prepare,open:(r,dsns)=>transaction("open",r,dsns),check:r=>transaction("check",r),close:r=>transaction("close",r)};
