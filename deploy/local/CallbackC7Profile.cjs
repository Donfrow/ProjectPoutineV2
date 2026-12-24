"use strict";
// Unbound bootstrap only. Never inherit a historical activation or delivery profile.
const assert=require("node:assert/strict");
const {randomUUID,randomBytes,createHash,X509Certificate,createPrivateKey}=require("node:crypto");
const roles={
 V2_CALLBACK_ENROLLMENT_DB:"v2_callback_enrollment_executor_local",
 V2_CALLBACK_BROWSER_BINDING_DB:"v2_callback_browser_link_control",
 V2_CALLBACK_BROWSER_ACTIVATION_DB:"v2_callback_browser_link_runtime",
 V2_CALLBACK_STATION_ACTIVATION_CLAIM_DB:"v2_callback_station_service_executor",
 V2_CALLBACK_STATION_ACTIVATION_WITNESS_DB:"v2_callback_station_witness"
};
const prefix="/callback-station-profile-tls";
const digest=bytes=>createHash("sha256").update(bytes).digest("hex");
function neutral(template){
 const {containers,volumes}=template.spec;
 assert.equal(containers.length,1);
 const c=containers[0];
 assert.equal(c.name,"platform");assert.ok(!c.envFrom);
 assert.equal(new Set(c.env.map(x=>x.name)).size,c.env.length);
 assert.deepEqual(c.env.filter(x=>/^(V2_CALLBACK_|VOICE_CALLBACK_)/.test(x.name)),[{name:"V2_CALLBACK_ALERTS",value:"true"}]);
 assert.ok(!c.volumeMounts.some(m=>m.mountPath===prefix||m.mountPath.startsWith(prefix+"/")));
 assert.ok(!volumes.some(v=>v.name.startsWith("callback-station-")));
 const annotations=Object.fromEntries(Object.entries(template.metadata.annotations||{}).filter(([k])=>k.startsWith("projectpoutine.station-")));
 assert.deepEqual(annotations,{"projectpoutine.station-completed-no-answer-standby":"333dec1611","projectpoutine.station-replacement":"333dec1611"});
}
function profile(base,launcher,workers,release,server){
 neutral(base);
 assert.equal(launcher.serverSha256,server);
 assert.equal(workers.serverSha256,server);
 const pins=new Set(),keys=new Set();
 for(const [pem,actors] of [[launcher.issuer,[launcher]],[workers.browserIssuer,[workers.browserAdapter]],[workers.stationIssuer,[workers.claim,workers.witness]]]){
   const root=new X509Certificate(pem);
   assert.ok(root.ca);
   keys.add(digest(root.publicKey.export({format:"der",type:"spki"})));
   for(const actor of actors){
     const cert=new X509Certificate(Buffer.from(actor.tls["tls.crt"],"base64"));
     assert.ok(!cert.ca&&cert.checkIssued(root)&&cert.verify(root.publicKey));
     assert.ok(Date.parse(cert.validFrom)<=Date.now()&&Date.parse(cert.validTo)>Date.now());
     assert.equal(digest(cert.raw),actor.clientSha256);
     assert.ok(cert.checkPrivateKey(createPrivateKey(Buffer.from(actor.tls["tls.key"],"base64"))));
     pins.add(actor.clientSha256);
   }
 }
 assert.equal(keys.size,3);assert.equal(pins.size,4);
 for(const k of ["wrapper","preparation","promotion"])assert.match(release[k],/^[a-f0-9]{64}$/);
 const name="callback-station-c7-"+randomBytes(8).toString("hex");
 const template=structuredClone(base),c=template.spec.containers[0];
 delete template.metadata.annotations["projectpoutine.station-completed-no-answer-standby"];
 template.metadata.annotations["projectpoutine.station-replacement"]=name;
 const fields={
  VOICE_CALLBACK_BROWSER_PENDING_ENABLED:"true",
  V2_CALLBACK_ENROLLMENT_PROFILE:"installed-local",
  V2_CALLBACK_ENROLLMENT_TENANT:randomUUID(),
  V2_CALLBACK_ENROLLMENT_GENERATION:randomUUID(),
  V2_CALLBACK_ENROLLMENT_PROMOTION_PATHS:"true",
  V2_CALLBACK_ENROLLMENT_CLIENT_CA:prefix+"/enrollment.crt",
  V2_CALLBACK_ENROLLMENT_LEAF_SHA256:launcher.clientSha256,
  V2_CALLBACK_ENROLLMENT_WRAPPER_SHA256:release.wrapper,
  V2_CALLBACK_ENROLLMENT_PREPARATION_SHA256:release.preparation,
  V2_CALLBACK_ENROLLMENT_PROMOTION_SHA256:release.promotion,
  V2_CALLBACK_BROWSER_BINDING_PROFILE:"installed-local",
  V2_CALLBACK_BROWSER_ACTIVATION_PROFILE:"installed-local",
  V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME:randomUUID(),
  V2_CALLBACK_BROWSER_ACTIVATION_CLIENT_CA:prefix+"/browser.crt",
  V2_CALLBACK_BROWSER_ACTIVATION_LEAF_SHA256:workers.browserAdapter.clientSha256,
  V2_CALLBACK_STATION_ACTIVATION_PROFILE:"installed-local",
  V2_CALLBACK_STATION_ACTIVATION_CLIENT_CA:prefix+"/station.crt",
  V2_CALLBACK_STATION_ACTIVATION_CLAIM_LEAF_SHA256:workers.claim.clientSha256,
  V2_CALLBACK_STATION_ACTIVATION_WITNESS_LEAF_SHA256:workers.witness.clientSha256
 };
 for(const [key,value] of Object.entries(fields))c.env.push({name:key,value});
 for(const key of Object.keys(roles))c.env.push({name:key,valueFrom:{secretKeyRef:{name,key}}});
 c.volumeMounts.push({name,mountPath:prefix,readOnly:true});
 template.spec.volumes.push({name,configMap:{name,defaultMode:420}});
 const files={[prefix+"/enrollment.crt"]:launcher.issuer,[prefix+"/browser.crt"]:workers.browserIssuer,[prefix+"/station.crt"]:workers.stationIssuer};
 return {name,template,files,fields};
}
module.exports={roles,neutral,profile};
