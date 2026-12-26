"use strict";
const {test}=require("node:test");
const assert=require("node:assert/strict");
const {requireIsolatedCanary}=require("./Release-State.cjs");
const {migration}=require("./WorkspaceUpgrade.cjs");

test("INT-5 C1 upgrade rehearses twice and preserves installed callback authorities",()=>{
  for(const commit of [false,true]){
    const sql=migration(commit);
    assert.equal(sql.match(/^BEGIN;/gm).length,1);
    assert.equal(sql.match(/CREATE TABLE IF NOT EXISTS v2_routing.intake_outbox/g).length,commit?1:2);
    assert.equal(sql.match(/^\s*(?:COMMIT|ROLLBACK);/gm).length,1);
    assert.ok(sql.trimEnd().endsWith(commit?"COMMIT;":"ROLLBACK;"));
    assert.doesNotMatch(sql,/DROP TABLE|DROP TRIGGER IF EXISTS guard_callback|DROP CONSTRAINT IF EXISTS interactions_state_check/i);
    assert.ok(sql.indexOf("CREATE TABLE IF NOT EXISTS v2_identity.login_aliases")<sql.indexOf("CREATE OR REPLACE FUNCTION v2_routing.report_people_v1"));
    assert.match(sql,/EXISTS\(TABLE prior_contract EXCEPT/);
    assert.match(sql,/Wait for pending intake/);
  }
});

test("TOP-2 canary rejects reachable services and requires both deny directions",()=>{
  const labels={name:"candidate"};
  const deny={metadata:{name:"default-deny"},spec:{podSelector:{},policyTypes:["Ingress","Egress"]}};
  const portal={metadata:{name:"gateway"},spec:{podSelector:{matchLabels:{version:"v2"},matchExpressions:[{key:"name",operator:"In",values:["web"]}]}}};
  const services=[{spec:{selector:{name:"web"}}}];
  requireIsolatedCanary(labels,services,[deny,portal]);
  assert.throws(()=>requireIsolatedCanary(labels,services,[portal]));
  assert.throws(()=>requireIsolatedCanary(labels,[{spec:{selector:labels}}],[deny]));
  assert.throws(()=>requireIsolatedCanary({...labels,version:"v2"},services,[deny,portal]));
  for(const change of [{policyTypes:["Ingress"]},{egress:[{}]},{ingress:[{}]}]){
    assert.throws(()=>requireIsolatedCanary(labels,[],[{...deny,spec:{...deny.spec,...change}}]));
  }
});
