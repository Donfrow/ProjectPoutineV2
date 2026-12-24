"use strict";
// Offline dry-run. No cluster, host trust store, issued credentials or Docker.
const test=require("node:test"),assert=require("node:assert/strict"),crypto=require("node:crypto");
const C=require("./CallbackCredentials.cjs"),R=require("./CallbackRotation.cjs");
const uid=crypto.randomUUID,hash=()=>crypto.randomBytes(32).toString("hex");
const keys={controller:crypto.generateKeyPairSync("ed25519"),native:crypto.generateKeyPairSync("ed25519")};
const pem=k=>k.publicKey.export({type:"spki",format:"pem"});
const trust={controller:pem(keys.controller),native:pem(keys.native),ca:hash(),ingress:hash()};
const now=Date.now(),tenant=uid(),station=uid(),target="sip:123@10.0.0.4:5060\nsip:456@192.168.1.2:5060";
function generation(){
 const runtime=uid(),boot=uid();
 const receipt={id:uid(),scope:C.materialDigest({tenant,station,target,runtime,adapterBoot:boot}),
  expires:new Date(now+86400000).toISOString().replace(/\.\d+Z$/,"Z"),ca:trust.ca,ingress:trust.ingress,
  client:hash(),server:hash(),executor:hash(),adapter:hash(),seals:Array.from({length:6},hash),
  uids:Array.from({length:8},uid),data:Array.from({length:8},hash)};
 return {runtime,boot,core:uid(),signer:"callback-station-native-"+hash().slice(0,12),signerUID:uid(),
  signerPin:hash(),receipt,material:C.materialDigest(receipt)};
}
const prior=generation(),next=generation();
const payload=phase=>({phase,issued:now-1000,expires:now+60000,tenant,station,target,prior,next:phase==="drain"?null:next});
function sign(payload,issuer=keys){
 const out={payload};
 for(const role of ["controller","native"])out[role]=crypto.sign(null,R.message(role,payload),issuer[role].privateKey).toString("base64");
 return out;
}
const row={active:prior.runtime,state:"active",prior:prior.runtime,retiredCore:prior.core,retiredBoot:prior.boot,
 used:60,unexpired:true,targets:target.split("\n").reverse(),stopped:null,resumed:null,next:null,open:true,idle:true,sealed:false};
const partial={...row,state:"draining",stopped:now-500};
const sealed={...partial,sealed:true,open:false};
const staged={...sealed,next:next.runtime,core:next.core,boot:next.boot};
const complete={...staged,resumed:now,active:next.runtime,state:"active",open:true,sealed:false,issuance:next.receipt.id,material:next.material};
const seen=g=>[...g.receipt.uids,g.signerUID];
const dry=(phase,x)=>R.plan(sign(payload(phase)),trust,x,seen(phase==="drain"?prior:next),now);
test("recovery uses committed state and exact issuance, never a local success marker",()=>{
 for(const [phase,x,step,replay] of [["drain",row,"drain",false],["drain",partial,"seal",false],
  ["drain",sealed,"stage",true],["stage",sealed,"stage",false],["stage",staged,"activate",true],
  ["activate",staged,"activate",false],["activate",complete,"complete",true]]){
  assert.deepEqual(dry(phase,x),{step,replay});
 }
 assert.throws(()=>dry("stage",partial));
 assert.throws(()=>dry("activate",sealed));
 assert.throws(()=>dry("activate",{...complete,material:hash()}));
 assert.throws(()=>dry("activate",{...staged,core:prior.core}));
 assert.throws(()=>dry("drain",complete));
});
test("unsigned, self-approved, substituted, expired or wrong-phase inputs cannot pass dry-run",()=>{
 const p=payload("stage"),e=sign(p),fake=crypto.generateKeyPairSync("ed25519");
 for(const bad of [{...e,native:"yes"},{...e,controller:e.native},sign(p,{...keys,controller:fake}),
  sign(p,{...keys,native:fake}),{...e,payload:{...p,phase:"activate"}},{...e,keys:trust}]){
  assert.throws(()=>R.plan(bad,trust,sealed,seen(next),now));
 }
 assert.throws(()=>R.verify(sign(p,{native:fake,controller:fake}),{...trust,native:pem(fake),controller:pem(fake)},now));
 assert.throws(()=>R.verify(e,trust,p.expires));
 assert.throws(()=>R.verify(e,trust,p.issued-1));
 assert.throws(()=>R.verify(sign({...p,expires:now+180000}),trust,now));
});
test("private route set, distinct generation, signed pin, TLS, object identity and custody fences",()=>{
 const p=payload("stage");
 for(const x of [{idle:false},{unexpired:false},{used:59},{retiredBoot:uid()},{targets:[row.targets[0]]}]){
  assert.throws(()=>dry("stage",{...sealed,...x}));
 }
 for(const x of [{core:prior.core},{signerPin:prior.signerPin},{signerUID:prior.signerUID},{signer:""},
  {receipt:{...next.receipt,client:hash()}},{material:hash()}]){
  assert.throws(()=>R.verify(sign({...p,next:{...next,...x}}),trust,now));
 }
 assert.throws(()=>R.verify(sign({...p,target:"sip:120@8.8.8.8:5060"}),trust,now));
 assert.throws(()=>R.verify(sign(p),{...trust,ca:hash()},now));
 assert.throws(()=>R.plan(sign(p),trust,sealed,seen(next).reverse(),now));
});
test("C27 drain and C16 seal are atomic, stage cannot open logins, activation needs verifier custody",()=>{
 const drain=R.transition(payload("drain"),"drain",trust);
 assert.match(drain,/rotate_callback_boot/);
 assert.equal(drain.match(/NOLOGIN PASSWORD NULL/g).length,6);
 assert.match(R.transition(payload("drain"),"seal",trust),/replayed/);
 assert.doesNotMatch(R.transition(payload("stage"),"stage",trust),/ALTER ROLE/);
 assert.throws(()=>R.transition(payload("activate"),"activate",trust));
 assert.throws(()=>R.transition(payload("activate"),"activate",trust,Array(6).fill("invalid")));
 assert.match(R.observation(payload("activate")),/pg_stat_activity/);
});
test("render requires a separate fresh dual approval for the exact completed generation",()=>{
 const e=sign(payload("render"));
 const profile={tenant,station,target,runtime:next.runtime,adapterBoot:next.boot};
 const render=(x=e,p=profile,r=complete,objects=seen(next))=>R.rendering(x,trust,p,r,objects,now);
 assert.deepEqual(render(),next);
 assert.throws(()=>R.plan(e,trust,complete,seen(next),now));
 assert.throws(()=>render(sign(payload("activate"))));
 assert.throws(()=>render(e,profile,staged));
 for(const changed of [{station:uid()},{runtime:prior.runtime},{adapterBoot:prior.boot},{tenant:uid()},{target:target.split("\n")[0]}])
  assert.throws(()=>render(e,{...profile,...changed}));
 for(const changed of [{issuance:uid()},{core:uid()},{boot:uid()},{material:hash()}])
  assert.throws(()=>render(e,profile,{...complete,...changed}));
 assert.throws(()=>render(e,profile,complete,seen(prior)));
});
test("immutable signer metadata includes exact runtime and all native input names",()=>{
 const files="station-bridge-key|station-connected-media-key|station-physical-end-key|station-qa-key|station-qa-runtime|station-recipient-admission-key|station-recipient-receipt-signing-seed";
 const raw=next.signerUID+"|true|||"+Buffer.from(next.runtime).toString("base64")+"|"+files;
 assert.equal(R.signerMetadata(next,raw),next.signerUID);
 for(const g of [{runtime:prior.runtime},{signerUID:uid()}])assert.throws(()=>R.signerMetadata({...next,...g},raw));
 for(const bad of [raw.replace("true","false"),raw.replace("|||","|deleted||"),raw.replace("|station-qa-key",""),raw+"|extra"])
  assert.throws(()=>R.signerMetadata(next,bad));
});
test("successor projection reuses pinned baseline and replaces exactly four signer mounts",{
 skip:process.env.V2_RENDER_TEST!=="1"
},t=>{
 const S=require("./Release-State.cjs"),{render}=require("./CallbackWorkloads.cjs");
 S.guard();
 const read=n=>JSON.parse(S.k(["get","deployment",n,"-o","json"]));
 const image=n=>"docker.io/projectpoutine-v2/"+n+"@sha256:"+"a".repeat(64);
 const profile={tenant:"52635290-5fac-403d-a9ec-3d0fba9ad897",station,target,runtime:next.runtime,adapterBoot:next.boot};
 const scoped=(g)=>{
  const receipt={...g.receipt,scope:C.materialDigest({...profile,runtime:g.runtime,adapterBoot:g.boot})};
  return {...g,receipt,material:C.materialDigest(receipt)};
 };
 const g=scoped(next),rotation=sign({...payload("render"),tenant:profile.tenant,prior:scoped(prior),next:g});
 // Simulate only the independently commissioned successor records. Baseline
 // templates and XML come from the read-only installed fixture.
 t.mock.method(R,"activeSigner",(e,p)=>R.rendering(e,trust,p,{...complete,material:g.material},seen(g),Date.now()));
 t.mock.method(R,"signerObject",x=>assert.deepEqual(x,g));
 const args={rotation,profile,connectedV2:true,binding:uid(),tenant:read("platform-tenant"),voice:read("voice-switch"),
  workerImage:image("callback-service"),tenantImage:image("platform"),mediaImage:image("callback-media"),
  nativeImage:image("callback-native"),rtpMin:30000,rtpMax:30007};
 const original=structuredClone(args);
 const p=render(args).voice.spec.template.spec;
 assert.deepEqual(args,original);
 assert.equal(p.volumes.find(v=>v.name==="callback-station-native").secret.secretName,g.signer);
 for(const name of ["callback-native","callback-witness","callback-private-executor"]){
  const sources=p.volumes.find(v=>v.name===name).projected.sources;
  assert.deepEqual(sources[2].secret,{name:g.signer,items:[{key:"station-qa-key",path:"guard.key"}]});
 }
 const script=p.containers.find(c=>c.name==="voice-switch").readinessProbe.exec.command[2];
 assert.ok(script.includes(g.runtime)&&script.includes(g.core));
 assert.throws(()=>render({...args,rotation:sign(payload("activate"))}));
 assert.throws(()=>render({...args,connectedV2:false}));
 args.voice.spec.template.spec.volumes.find(v=>v.name==="callback-station-native").secret.secretName=g.signer;
 assert.throws(()=>render(args));
});
