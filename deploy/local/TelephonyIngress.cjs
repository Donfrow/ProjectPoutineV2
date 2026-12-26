"use strict";
// Only used inside the disposable --telephony run. Publish the Admin template
// through Workflow, apply the operator's route transaction, then exercise TLS.
const assert = require("node:assert/strict");
const {randomUUID} = require("node:crypto");
const path = require("node:path");
const fs = require("node:fs");
const combined = require("../../cmd/tenantportal/admin/combined.js");

module.exports = function verifyIngress({docker,id,db}) {
  assert.equal(db,"ppv2_offer_qa_next");
  const tenant=randomUUID(), queue=randomUUID(), admin=randomUUID();
  const sql = input => docker(["exec","-i",id,"psql","-XqAt","-U","postgres","-d",db,"-v","ON_ERROR_STOP=1"],input).trim();
  // Restore a pre-station tenant using only the old identity columns.
  // The isolated upgrade rehearsal runs in its own rolled-back transaction.
  const legacy=randomUUID();
  const identity=["schema.sql","consoletenants.sql"].map(f=>fs.readFileSync(path.join(__dirname,"../../internal/identity",f),"utf8")).join("\n");
  const upgraded=sql(`BEGIN;
    SET LOCAL client_min_messages=warning;
    INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES('${legacy}','station-upgrade','Upgrade','x');
    ALTER TABLE v2_identity.users DISABLE TRIGGER station_sync;
    INSERT INTO v2_identity.users(tenant_id,email,role,display_name,salt,password_hash,active)
      SELECT '${legacy}',n::text||'@example.invalid','agent','Legacy','x','x',n>0 FROM generate_series(0,10001) n;
    ALTER TABLE v2_identity.users ENABLE TRIGGER station_sync;
    SET LOCAL ROLE v2_schema_owner;
    ${identity}
    RESET ROLE;
    SELECT station_count,station_limit,c.limits->>'capacity.station',
      (SELECT count(*) FROM v2_identity.agent_stations WHERE tenant_id=t.id)
    FROM v2_identity.tenants t JOIN v2_identity.console_tenants c ON t.id=c.tenant_id WHERE t.id='${legacy}';
    ROLLBACK;`);
  assert.equal(upgraded,"10001|10001|10001|10001","legacy upgrade dropped agents or exceeded occupied seats");
  const run = (name,env=[]) => {
    const dsn="host=/var/run/postgresql dbname="+db+" user=postgres sslmode=disable";
    let log;
    try {
      log=docker(["exec","-u","postgres","-e","V2_VOICE_TEST_DSN="+dsn,...env,id,
        "/tmp/platform","-test.v","-test.timeout=35s","-test.run=^"+name+"$"]);
    } catch (error) {
      console.error(error.stdout);
      throw error;
    }
    console.log(log);
    assert.ok(log.includes("--- PASS: "+name+" (")&&!log.includes("--- SKIP:"));
  };
  const nodes=combined.nodes(queue);
  assert.equal(combined.mixedIssue(nodes,[[queue,"Inbound"]]),"");
  sql(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES('${tenant}','ivr-qa','IVR',sha256('qa'::bytea));
    INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
      VALUES ('${tenant}','${admin}','ivr@example.invalid','IVR','admin',sha256('a'::bytea),sha256('b'::bytea));
    INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES('${tenant}','${queue}','Inbound');`);
  run("TestTelephonyPublication",["-e","V2_IVR_TEMPLATE="+JSON.stringify({channel:"voice",role:"standard",nodes})]);
  const workflow=sql(`SELECT id FROM v2_workflow.workflows WHERE tenant_id='${tenant}' AND active=1`);
  assert.match(workflow,/^[a-f0-9-]{36}$/);
  const source=fs.readFileSync(path.join(__dirname,"Set-VoiceRoute.ps1"),"utf8").replaceAll("\r","");
  const transaction=source.match(/\$routeSql = @'\n(BEGIN;[\s\S]*?\nCOMMIT;)\n'@/);
  assert.ok(transaction,"missing operator route transaction");
  const values={
    V2_TENANT_ID:tenant,V2_QUEUE_ID:queue,V2_WORKFLOW_ID:"'"+workflow+"'::uuid",V2_WORKFLOW_REVISION:"1::bigint",
    V2_MEDIA_ENABLED:"true",V2_HOLD_ENABLED:"false",V2_BROWSER_ENABLED:"false",V2_LOCAL_STATION:"false",
    V2_XFER_AGENT:"NULL::uuid",V2_XFER_QUEUE:"NULL::uuid",V2_IVR_ENABLED:"true",V2_MIXED:"true",
    V2_VM_ENABLED:"true",V2_CB_ENABLED:"true"
  };
  const route=transaction[1].replaceAll("/*MIXED_COLUMN*/",",local_mixed_ivr").replaceAll("/*MIXED_VALUE*/",",true")
    .replace(/\bV2_[A-Z_]+\b/g,key=>{assert.ok(Object.hasOwn(values,key),key);return values[key];});
  const binding=sql(route);
  assert.match(binding,/^[a-f0-9-]{36}$/);
  assert.equal(sql(route),binding,"a repeated deployment must reuse the same binding");
  // Rehearse both outcomes of the full local voice migration with a live pin.
  const migration=fs.readFileSync(path.join(__dirname,"../../internal/voice/schema.sql"),"utf8");
  for(const end of ["ROLLBACK","COMMIT"]) {
    sql("BEGIN; SET LOCAL client_min_messages=warning; SET LOCAL ROLE v2_schema_owner;\n"+migration+"\n"+end+";");
    assert.equal(sql(route),binding,"voice migration changed the active pin");
  }
  run("TestTelephonyIngress");
  assert.equal(sql("SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained"),"0");
  const ids=()=>sql(`SELECT user_id,id FROM v2_identity.agent_stations WHERE tenant_id='${tenant}' ORDER BY user_id`);
  const before=ids();
  assert.equal(before.split("\n").length,2);
  for (const end of ["ROLLBACK","COMMIT","COMMIT"]) {
    sql("BEGIN; SET LOCAL client_min_messages=warning; SET LOCAL ROLE v2_schema_owner;\n"+identity+"\n"+end+";");
    assert.equal(ids(),before,"station identity changed during migration");
    assert.equal(sql(`SELECT station_count FROM v2_identity.tenants WHERE id='${tenant}'`),"2");
  }
  run("TestDialAuthorityPostgres");
  run("TestStationPolicyHTTP");
  run("TestAgentStationsPostgres");
  run("TestStationControlHTTP");
  run("TestTenantVariablesHTTP");
  run("TestDigitalFormulasHTTP");
  // Rehearse rollback and reapplication with an existing extension, setup
  // history and a completed operator release. Never reset observation fences.
  const contracts = ["phone.sql","console_stations.sql"].map(file =>
    fs.readFileSync(path.join(__dirname,"../../internal/identity",file),"utf8")).join("\n");
  const evidence = fs.readFileSync(path.join(__dirname,"station-observation.sql"),"utf8");
  const state = () => sql(`SELECT to_jsonb(r) FROM v2_voice.registration_reports r ORDER BY tenant_id;
    SELECT count(*) FROM v2_identity.console_audit WHERE action LIKE 'station.release.%';
    SELECT count(*) FROM v2_identity.agent_stations;`);
  const previous = state();
  assert.ok(previous.includes('"blocked"'),"missing observation state");
  for (const end of ["ROLLBACK","COMMIT"]) {
    sql("SET client_min_messages=warning; BEGIN; SET LOCAL ROLE v2_schema_owner;\n"+contracts+"\n"+end+";\n"+
      evidence.replace(/COMMIT;\s*$/,end+";"));
    assert.equal(state(),previous,"station migration changed evidence, audit or allocation");
  }
  console.log("Verified station migration rollback and reapplication.");
};
