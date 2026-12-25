"use strict";

const {test}=require("node:test");
const assert=require("node:assert/strict");
const {manifests}=require("./CoreServices.cjs");
const {servicePatch,workflowAccess}=require("./ServiceHealth.cjs");
const image=name=>"docker.io/projectpoutine-v2/"+name+"@sha256:"+"e".repeat(64);
const platform=image("platform");

function profile(name="report-exports",redundant=false){
  const dep=manifests(name,platform,redundant).items.at(-1);
  Object.assign(dep.metadata,{uid:"5205dd6d-20f9-4553-bfda-09108e07627c",resourceVersion:"42"});
  return dep;
}
const pod=d=>d.spec.template.spec;
const container=d=>pod(d).containers[0];
function apply(original,patch){
  const copy=structuredClone(original);
  for(const {op,path,value} of patch){
    const steps=path.split("/").slice(1),key=steps.pop();
    const parent=steps.reduce((o,p)=>o[p],copy);
    if(op==="test")assert.deepEqual(parent[key],value);
    else if(op==="add"&&key==="-") parent.push(value);
    else if(op==="add")parent[key]=value;
    else if(op==="remove"&&Array.isArray(parent))parent.splice(Number(key),1);
    else if(op==="remove")delete parent[key];
    else assert.fail("unexpected operation");
  }
  return copy;
}
test("OPC-6 all private services get distinct reporter accounts and exact rollback",()=>{
  for(const name of ["agent-presence","task-initiator","admin-history","live-supervision","reporting",
    "report-exports","interaction-log","queue-position","schedule","worker-pool","media-library",
    "directory","workflow-preview","queue-insights","delivery-health","worker-health"]){
    const d=profile(name);
    container(d).env.push({name:"UNRELATED",value:"private-value"});
    const patch=servicePatch(d,platform,"monitor");
    assert.doesNotMatch(JSON.stringify(patch),/private-value|UNRELATED|CORE_DB|HEALTH_SUPERVISED/);
    const active=apply(d,patch);
    const [uid,nameEnv,login]=container(active).env.slice(-3);
    assert.equal(uid.valueFrom.fieldRef.fieldPath,"metadata.uid");
    assert.equal(nameEnv.valueFrom.fieldRef.fieldPath,"metadata.name");
    assert.deepEqual(login.valueFrom.secretKeyRef,{name:"service-health-"+name,key:"dsn"});
    assert.throws(()=>servicePatch(active,platform,"monitor"));
    assert.deepEqual(apply(active,servicePatch(active,platform,"off")),d);
    if(name!=="report-exports")assert.throws(()=>servicePatch(d,platform,"supervise"));
  }
});
test("OPC-6 supervision is limited to nine approved redundant private profiles",()=>{
  for (const name of ["report-exports","reporting","admin-history","queue-position","live-supervision",
    "workflow-preview","queue-insights","delivery-health","worker-health"]) {
    const d=profile(name,true);
    assert.ok(d.spec.replicas>=2);
    const enabled=apply(d,servicePatch(d,platform,"supervise"));
    assert.equal(container(enabled).readinessProbe.failureThreshold,1);
    assert.deepEqual(container(enabled).env.at(-1),{name:"V2_HEALTH_SUPERVISED",value:"true"});
    assert.deepEqual(apply(enabled,servicePatch(enabled,platform,"off")),d);
  }
  for (const name of ["directory","task-initiator","agent-presence","worker-pool","schedule","interaction-log","media-library"]) {
    const d=profile(name);
    d.spec.replicas=2;
    assert.throws(()=>servicePatch(d,platform,"supervise"));
  }
});
test("the pinned supervised profile requires fail-fast readiness and exact settings",()=>{
  const d=profile(), patch=servicePatch(d,platform,"supervise");
  const active=apply(d,patch);
  assert.equal(container(active).readinessProbe.failureThreshold,1);
  assert.deepEqual(container(active).env.at(-1),{name:"V2_HEALTH_SUPERVISED",value:"true"});
  assert.deepEqual(apply(active,servicePatch(active,platform,"off")),d);
  for(const change of [
    d=>d.spec.replicas=1, d=>d.spec.strategy.rollingUpdate.maxUnavailable=1,
    d=>d.metadata.namespace="other", d=>d.spec.selector.matchLabels={},
    d=>pod(d).automountServiceAccountToken=true,d=>pod(d).restartPolicy="Never",
    d=>pod(d).containers.push({}), d=>pod(d).terminationGracePeriodSeconds=3,
    d=>container(d).args=["unexpected"], d=>container(d).image=image("workflow"),
    d=>container(d).envFrom=[{}], d=>container(d).env.push({name:"V2_POD_NAME",value:"alias"}),
    d=>container(d).securityContext.allowPrivilegeEscalation=true, d=>container(d).lifecycle={},
    d=>container(d).readinessProbe.httpGet.path="/healthz",d=>container(d).readinessProbe.periodSeconds=10,
    d=>container(d).livenessProbe.httpGet.path="/readyz",
  ]){
    const changed=profile();change(changed);
    assert.throws(()=>servicePatch(changed,platform,"supervise"));
  }
  d.metadata.resourceVersion="43";
  assert.throws(()=>apply(d,patch));
  container(active).env.at(-2).valueFrom.secretKeyRef.name="unexpected";
  assert.throws(()=>servicePatch(active,platform,"off"));
});
test("fixed host mappings and additive workflow access stay read only",()=>{
  for(const [name,service,repo,c,flag,key] of [
    ["platform-system","platform-system","platform","platform","PLATFORM_MODE","system"],
    ["platform-tenant","platform-tenant","platform","platform","PLATFORM_MODE","tenant"],
    ["tenant-admin-setup","tenantadmin","tenantadmin","setup"],
    ["task-router","taskrouter","task-router","task-router"],
    ["workflow","workflow","workflow","workflow"],
    ["history-relay","events-relay","events","events","EVENT_MODE","relay"],
    ["history-projector","events-projector","events","events","EVENT_MODE","projector"],
  ]){
    const d=profile();
    d.metadata.name=name;
    const keyName="app.kubernetes.io/name";
    d.spec.template.metadata.labels[keyName]=name;
    d.spec.selector.matchLabels[keyName]=name;
    Object.assign(container(d),{image:image(repo),name:c});
    if(flag)container(d).env=[{name:flag,value:key}];
    else delete container(d).env;
    const enabled=apply(d,servicePatch(d,image(repo),"monitor"));
    assert.equal(container(enabled).env.at(-1).valueFrom.secretKeyRef.name,"service-health-"+service);
    assert.deepEqual(apply(enabled,servicePatch(enabled,image(repo),"off")),d);
    assert.throws(()=>servicePatch(d,image(repo),"supervise"));
    if(flag){
      container(d).env[0].value="unexpected";
      assert.throws(()=>servicePatch(d,image(repo),"monitor"));
    }
  }
  const [out,ingress]=workflowAccess().items;
  assert.equal(out.metadata.namespace,"projectpoutine-v2");
  assert.equal(out.spec.podSelector.matchLabels["app.kubernetes.io/name"],"workflow");
  assert.deepEqual(out.spec.egress[0].to,[{podSelector:ingress.spec.podSelector}]);
  assert.deepEqual(ingress.spec.ingress[0].from,[{podSelector:out.spec.podSelector}]);
  assert.deepEqual(out.spec.egress.flatMap(rule=>rule.ports.map(p=>p.port)),[5432,53,53]);
  assert.equal(ingress.spec.ingress[0].ports[0].port,5432);
});
