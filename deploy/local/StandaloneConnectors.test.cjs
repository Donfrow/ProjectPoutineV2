"use strict";
const test=require("node:test");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const path=require("node:path");
const {spawnSync}=require("node:child_process");
const {render}=require("./StandaloneConnectors.cjs");

const base=fs.readFileSync(path.join(__dirname,"platform.yaml"),"utf8").replace(/\r\n/g,"\n");
const split=text=>text.split(/^---\n/m);
const cli=(...flags)=>spawnSync(process.execPath,[path.join(__dirname,"StandaloneConnectors.cjs"),...flags],{encoding:"utf8",windowsHide:true});

test("default opt out and malformed CLI inputs never emit partial YAML",()=>{
  for(const flags of [[],["--enable","--imaps"],["--disable","--imaps","8.8.8.8"],["--enable","--https","1.1.1.1"]]){
    const result=cli(...flags);
    assert.equal(result.status,1);
    assert.equal(result.stdout,"");
  }
});

test("only the tenant pod changes and the existing TLS Service remains the only HTTPS route",()=>{
  const result=cli("--enable");
  assert.equal(result.status,0);
  assert.equal(result.stdout,render(base.replace(/\n/g,"\r\n"),["--enable"]));
  const [policy,pvc,...output]=split(result.stdout);
  const original=split(base);
  assert.equal(output.length,original.length);
  assert.equal(output[0],original[0]);
  assert.match(output[1],/name: V2_LIFECYCLE_ENABLED, value: 'true'/);
  assert.doesNotMatch(output[0],/V2_LIFECYCLE_ENABLED/);
  assert.deepEqual(output.slice(2),original.slice(2));
  assert.match(policy,/^  egress: \[\]$/m);
  assert.match(policy,/platform-tenant, projectpoutine\.version: v2, projectpoutine\.connectors: enabled/);
  assert.match(pvc,/kind: PersistentVolumeClaim\nmetadata:\n  name: platform-connectors-state\n  namespace: projectpoutine-v2/);
  assert.match(pvc,/accessModes: \[ReadWriteOnce\]/);
  assert.doesNotMatch(pvc,/ownerReferences|hostPath/);
  const tenant=output[1];
  for(const required of [
    "replicas: 1","strategy: {type: Recreate, rollingUpdate: null}",
    "projectpoutine.connectors: enabled","runAsNonRoot: true","runAsUser: 65532","fsGroup: 65532",
    "automountServiceAccountToken: false","readOnlyRootFilesystem: true",
    "V2_CONNECTOR_CONFIG, value: /etc/poutine-connectors/connectors.json",
    "V2_CONNECTOR_STATE, value: /var/lib/poutine-connectors",
    "connectors-config, mountPath: /etc/poutine-connectors, readOnly: true",
    "connectors-state, mountPath: /var/lib/poutine-connectors, readOnly: false",
    "secretName: platform-connectors\n            optional: false\n            defaultMode: 288",
    "{key: connectors.json, path: connectors.json}",
    "persistentVolumeClaim: {claimName: platform-connectors-state}",
  ])assert.ok(tenant.includes(required),required);
  assert.equal(tenant.match(/containerPort:/g).length,2);
  assert.doesNotMatch(result.stdout,/kind: Secret|hostPath:|hostNetwork:|NodePort|LoadBalancer/);
  for(const marker of ["resolve-local-digest","resolve-local-ca","resolve-voice-ca"]){
    assert.equal(result.stdout.split(marker).length,base.split(marker).length);
  }
});

test("explicit independent public /32 mail pins, stable order and removal",()=>{
  // Test literals are only parsed and rendered. No DNS or network calls.
  const flags=["--enable","--imaps","8.8.8.8","--smtps","1.1.1.1","--imaps","8.8.4.4"];
  const output=render(base,flags);
  assert.equal(output,render(base,["--enable","--smtps","1.1.1.1","--imaps","8.8.4.4","--imaps","8.8.8.8","--imaps","8.8.8.8"]));
  assert.equal(split(output)[0].split("  egress:\n")[1],[
    "    - to:",
    "        - ipBlock: {cidr: 8.8.4.4/32}",
    "        - ipBlock: {cidr: 8.8.8.8/32}",
    "      ports:",
    "        - {protocol: TCP, port: 993}",
    "    - to:",
    "        - ipBlock: {cidr: 1.1.1.1/32}",
    "      ports:",
    "        - {protocol: TCP, port: 465}",
    ""
  ].join("\n"));
  const [policy,...disabled]=split(render(base,["--disable"]));
  assert.match(policy,/^  egress: \[\]$/m);
  assert.deepEqual(disabled,split(base));
});

test("WhatsApp adds only explicit HTTPS /32 pins and removal revokes them",()=>{
  const [policy]=split(render(base,["--enable","--whatsapp","8.8.8.8","--imaps","1.1.1.1"]));
  assert.match(policy,/cidr: 1\.1\.1\.1\/32}\n      ports:\n        - {protocol: TCP, port: 993}/);
  assert.match(policy,/cidr: 8\.8\.8\.8\/32}\n      ports:\n        - {protocol: TCP, port: 443}/);
  assert.doesNotMatch(split(render(base,["--enable"]))[0],/port: 443|cidr:/);
  assert.throws(()=>render(base,["--disable","--whatsapp","8.8.8.8"]));
});

test("unreviewed templates and nonpublic, malformed or unbounded connector pins refused",()=>{
  for(const value of ["","127.0.0.1","localhost","10.0.0.1","100.64.0.1","169.254.169.254","172.31.1.2",
      "192.168.1.1","192.0.2.1","192.0.0.9","192.88.99.1","198.18.0.1","198.51.100.1","203.0.113.1",
      "224.0.0.1","240.0.0.1","255.255.255.255","0.0.0.0","::1","::ffff:8.8.8.8",
      "008.8.8.8","8.8.8.8/32","8.8.8.8:993","8.8.8.8\n---"]){
    assert.throws(()=>render(base,["--enable","--imaps",value]));
    assert.throws(()=>render(base,["--enable","--whatsapp",value]));
  }
  assert.throws(()=>render(base,["--enable",...Array.from({length:17},(_,i)=>["--smtps","8.8.8."+i]).flat()]));
  assert.throws(()=>render(base.replaceAll("fsGroup: 65532","fsGroup: 0"),["--enable"]));
  assert.throws(()=>render(base.replaceAll("replicas: 1","replicas: 2"),["--enable"]));
  assert.throws(()=>render(render(base,["--enable"]),["--enable"]));
});
