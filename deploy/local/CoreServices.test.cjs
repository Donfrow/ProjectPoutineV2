"use strict";

const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const {manifests, gatewayPatch} = require("./CoreServices.cjs");
const {streamPatch} = require("./WorkspaceStreams.cjs");

const image = "docker.io/projectpoutine-v2/platform@sha256:" + "9".repeat(64);
const expected = {
  "task-initiator": ["platform-tenant-db", "routing"],
  "agent-presence": ["platform-tenant-db", "routing"],
  "admin-history": ["core-history-db", "dsn"],
  "live-supervision": ["platform-operations-db", "supervisor"],
  reporting: ["platform-operations-db", "reporting"],
  "report-exports": ["core-report-exports-db","dsn"],
  "interaction-log": ["core-interaction-log-db","dsn"],
  "queue-position": ["platform-tenant-db","routing"],
  schedule: ["core-schedule-db","dsn"],
  "worker-pool": ["core-worker-pool-db","dsn"],
  "media-library": ["core-media-library-db","dsn"],
  "directory": ["core-directory-db","dsn"],
  "workflow-preview": [],
  "queue-insights": ["core-queue-insights-db","dsn"],
  "delivery-health": ["core-delivery-health-db","dsn"],
  "worker-health": ["core-worker-health-db","dsn"],
};
const all = Object.keys(expected).join(",");
const tenant = {"app.kubernetes.io/name":"platform-tenant", "projectpoutine.version":"v2"};
const postgres = {"app.kubernetes.io/name":"postgres", "app.kubernetes.io/component":"foundation-data"};
const port = number => [{protocol:"TCP", port:number}];
const peer = matchLabels => ({podSelector:{matchLabels}});

test("INV-5 release backups and clones omit temporary export data", () => {
  for (const file of ["Release-Callbacks.cjs","Release-VoiceControls.cjs","Rollout-Acceptance.cjs",
    "Rollout-Callback334.cjs","../voice/callback332/test-callback334-clone.cjs"]) {
    const lines = fs.readFileSync(path.resolve(__dirname,file),"utf8").split("\n").filter(line=>line.includes('"pg_dump"'));
    assert.ok(lines.length, file);
    for (const line of lines) {
      for (const table of ["slots","snapshots"]) {
        assert.ok(line.includes('"--exclude-table-data=v2_exports.'+table+'"'), file);
      }
    }
  }
});

test("TOP-2 private profiles bind only their own credentials and declared network paths", () => {
  const base = fs.readFileSync(path.join(__dirname, "platform.yaml"), "utf8");
  assert.doesNotMatch(base, /CORE_|core-tls/);
  const rendered = manifests(all, image);
  assert.equal(rendered.kind, "List");
  assert.equal(rendered.items.length, Object.keys(expected).length*5);
  for (const item of rendered.items) {
    assert.equal(item.metadata.namespace, "projectpoutine-v2");
    assert.equal(item.metadata.labels["projectpoutine.version"], "v2");
  }
  for (const [name,[secret,key]] of Object.entries(expected)) {
    const single = manifests(name, image).items;
    assert.deepEqual(single, rendered.items.filter(item => single.some(x =>
      x.kind === item.kind && x.metadata.name === item.metadata.name)));
    assert.deepEqual(single.map(r=>r.kind), ["NetworkPolicy","NetworkPolicy","NetworkPolicy","Service","Deployment"]);
    const [privateNet, tenantNet, dbNet, service, deployment] = single.map(r=>r.spec);
    assert.equal(deployment.replicas, name==="report-exports"?2:1);
    const pod = deployment.template.spec;
    const labels = deployment.template.metadata.labels;
    assert.equal(single[3].metadata.name, name);
    assert.equal(single[4].metadata.name, name);
    assert.deepEqual(service.selector, labels);
    assert.deepEqual(deployment.selector.matchLabels, labels);
    assert.equal(service.type, "ClusterIP");
    assert.deepEqual(service.ports, [{name:"https", port:8443, targetPort:"https"}]);
    assert.equal(pod.automountServiceAccountToken, false);
    assert.equal(pod.enableServiceLinks, false);
    assert.equal(pod.securityContext.runAsNonRoot, true);
    assert.equal(pod.containers.length, 1);
    const c = pod.containers[0];
    assert.equal(c.image, image);
    assert.equal(c.imagePullPolicy, "Never");
    assert.equal(c.securityContext.readOnlyRootFilesystem, true);
    assert.equal(c.securityContext.allowPrivilegeEscalation, false);
    assert.deepEqual(c.securityContext.capabilities.drop, ["ALL"]);
    assert.deepEqual(c.readinessProbe.httpGet, {scheme:"HTTPS", path:"/readyz", port:"https"});
    assert.deepEqual(c.livenessProbe.httpGet, {scheme:"HTTPS", path:"/healthz", port:"https"});
    assert.deepEqual(c.volumeMounts, [{name:"core-tls", mountPath:"/core-tls", readOnly:true}]);
    assert.deepEqual(pod.volumes, [{name:"core-tls", secret:{secretName:"core-"+name+"-tls", defaultMode:288}}]);
    assert.equal(c.envFrom, undefined);
    assert.deepEqual(c.env, [
      {name:"PLATFORM_MODE",value:name},
      {name:"CORE_TLS_DIR",value:"/core-tls"},
      {name:"CORE_SESSION_DB",valueFrom:{secretKeyRef:{name:"core-session-db",key:"dsn"}}},
      ...(secret ? [{name:"CORE_DB",valueFrom:{secretKeyRef:{name:secret,key}}}] : []),
    ]);
    if (secret && !secret.startsWith("core-")) assert.ok(base.includes("name: "+secret+", key: "+key));
    assert.deepEqual(privateNet.podSelector, peer(labels).podSelector);
    assert.deepEqual(privateNet.policyTypes, ["Ingress","Egress"]);
    assert.deepEqual(privateNet.ingress, [{from:[peer(tenant)], ports:port(8443)}]);
    assert.deepEqual(privateNet.egress, [
      {to:[peer(postgres)], ports:port(5432)},
      {to:[{namespaceSelector:{matchLabels:{"kubernetes.io/metadata.name":"kube-system"}},
        ...peer({"k8s-app":"kube-dns"})}], ports:[{protocol:"UDP",port:53}, ...port(53)]},
    ]);
    assert.deepEqual(tenantNet, {...peer(tenant),policyTypes:["Egress"],egress:[{to:[peer(labels)],ports:port(8443)}]});
    assert.deepEqual(dbNet, {...peer(postgres),policyTypes:["Ingress"],ingress:[{from:[peer(labels)],ports:port(5432)}]});
  }
});

test("explicit profiles and an immutable V2 image are required", () => {
  for (const value of ["", "reporting,", "system", "reporting,reporting", " reporting", "constructor", "__proto__"]) {
    assert.throws(() => manifests(value, image));
  }
  for (const value of ["", "platform:latest", image+"x", image.replace("platform","other")]) {
    assert.throws(() => manifests(all, value));
  }
});

test("C9 reviewed replica pairs and directory credential separation",()=>{
  const eligible = "admin-history,reporting,report-exports,queue-position,live-supervision,workflow-preview,queue-insights,delivery-health,worker-health";
  const pairs = manifests(eligible,image,true).items.filter(d=>d.kind==="Deployment");
  assert.equal(pairs.length,9);
  assert.ok(pairs.every(d=>d.spec.replicas===2));
  for (const name of Object.keys(expected).filter(p=>!eligible.split(",").includes(p))) {
    assert.throws(()=>manifests(name,image,true));
  }
  assert.throws(()=>gatewayPatch(deployment([{name:"DIRECTORY_DB",value:"embedded"}]),"directory",image),/embedded directory/);
});

function deployment(extraEnv = []) {
  return {
    kind:"Deployment",apiVersion:"apps/v1",
    metadata:{name:"platform-tenant",namespace:"projectpoutine-v2",uid:"tenant-uid",resourceVersion:"12"},
    spec:{template:{metadata:{labels:tenant},spec:{
      containers:[{name:"platform",image,env:[
        {name:"PLATFORM_MODE",value:"tenant"},{name:"OTHER",value:"must stay private"},...extraEnv],
        volumeMounts:[{name:"tls",mountPath:"/tls"}]}],
      volumes:[{name:"tls",secret:{secretName:"platform-tenant-tls"}}],
    }}},
  };
}

// Execute the emitted array operations, including optimistic concurrency checks.
function apply(deploy, patch) {
  const copy = structuredClone(deploy);
  for (const {op,path,value} of patch) {
    const parts = path.slice(1).split("/");
    const key = parts.pop();
    const target = parts.reduce((p,k)=>p[k],copy);
    if (op==="test") assert.deepEqual(target[key],value);
    else if (op==="add" && key==="-") target.push(value);
    else if (op==="remove") target.splice(Number(key),1);
    else if (op==="replace") target[key] = value;
    else assert.fail(op);
  }
  return copy;
}

test("GWY-2 tickets precede stream activation, pinned read-only rotation and exact rollback", () => {
  const base = deployment();
  base.spec.template.spec.securityContext = {fsGroup:65532};
  const original = apply(base, gatewayPatch(base, "agent-presence", image));
  const step = (d, m) => apply(d, streamPatch(d, image, m));
  assert.throws(() => step(original,"stream"));
  const tickets = step(original,"tickets");
  const patch = streamPatch(tickets,image,"stream");
  assert.doesNotMatch(JSON.stringify(patch),/private|OTHER|subPath/);
  const changed = structuredClone(tickets);
  changed.metadata.resourceVersion = "13";
  assert.throws(() => apply(changed,patch));
  const active = apply(tickets,patch);
  const pod = active.spec.template.spec;
  assert.deepEqual(pod.containers[0].volumeMounts.at(-1), {
    name:"workspace-stream-signing",mountPath:"/workspace-keys",readOnly:true});
  assert.deepEqual(pod.volumes.at(-1).secret.items,[{key:"current",path:"current"}]);
  assert.throws(() => step(active,"stream"));
  assert.deepEqual(step(step(active,"poll"),"off"),original);
  pod.containers[0].volumeMounts.at(-1).subPath = "current";
  assert.throws(() => step(active,"poll"));
  changed.spec.template.spec.containers[0].volumeMounts.push({name:"other",mountPath:"/workspace-keys/current"});
  assert.throws(() => step(changed,"stream"));
});

test("tenant opt-in supports a subset, concurrent edit fencing, reselection and exact rollback", () => {
  const original = deployment();
  const patch = gatewayPatch(original, "agent-presence,reporting", image);
  assert.ok(!JSON.stringify(patch).includes("must stay private"));
  const concurrent = deployment();
  concurrent.metadata.resourceVersion = "13";
  assert.throws(() => apply(concurrent, patch));
  const active = apply(original,patch);
  const pod = active.spec.template.spec;
  assert.equal(pod.volumes.at(-1).secret.secretName, "core-platform-tenant-tls");
  assert.deepEqual(pod.containers[0].volumeMounts.at(-1), {name:"core-tls",mountPath:"/core-tls",readOnly:true});
  assert.equal(pod.containers[0].env.find(x=>x.name==="CORE_SERVICES").value,"agent-presence,reporting");
  const next = apply(active, gatewayPatch(active,"agent-presence",image));
  assert.equal(next.spec.template.spec.containers[0].env.find(x=>x.name==="CORE_SERVICES").value,"agent-presence");
  assert.deepEqual(apply(next, gatewayPatch(next, null, image)), original);
  assert.throws(() => gatewayPatch(original, null, image));
  pod.volumes.at(-1).secret.secretName = "other-owner";
  assert.throws(() => gatewayPatch(active, null, image));
});

test("refuse incompatible callbacks, foreign workloads and conflicting mounts before rollout", () => {
  for (const name of ["live-supervision","reporting"]) {
    const db = deployment([{name:"CALLBACK_LIFECYCLE_DB",valueFrom:{secretKeyRef:{name:"x",key:"dsn"}}}]);
    assert.throws(() => gatewayPatch(db,name,image));
    assert.doesNotThrow(() => gatewayPatch(db,"task-initiator",image));
  }
  assert.throws(() => gatewayPatch(deployment([{name:"V2_CALLBACK_ALERTS",value:"true"}]),all,image));
  assert.throws(() => gatewayPatch(deployment([{name:"CORE_SERVICES",value:all}]),all,image));
  for (const change of [
    d=>d.metadata.namespace="other", d=>d.metadata.name="platform-system",
    d=>d.spec.template.spec.containers[0].image=image.replaceAll("9","8"),
    d=>d.spec.template.spec.containers[0].volumeMounts[0].mountPath="/core-tls",
    d=>d.spec.template.spec.containers[0].env[0].value="system",
  ]) {
    const original = deployment();
    change(original);
    assert.throws(() => gatewayPatch(original,all,image));
  }
});
