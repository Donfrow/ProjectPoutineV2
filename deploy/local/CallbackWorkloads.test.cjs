"use strict";
const {test}=require("node:test"),assert=require("node:assert/strict");
const {randomUUID}=require("node:crypto");
const S=require("./Release-State.cjs"),{render,routes}=require("./CallbackWorkloads.cjs");
const profile={tenant:"52635290-5fac-403d-a9ec-3d0fba9ad897",runtime:"a16590e0-d0a2-412b-bdd0-5fddfa3dda13",adapterBoot:randomUUID(),station:randomUUID(),
 target:"sip:1234@192.168.99.2:5060\nsip:12@10.0.0.4:5060\nsip:123@10.0.0.4:5060"};
test("SIP and bounded RTP are scoped to unique approved private hosts",()=>{
 const rule=routes(profile,30000,30007);
 assert.deepEqual(rule.to,[{ipBlock:{cidr:"10.0.0.4/32"}},{ipBlock:{cidr:"192.168.99.2/32"}}]);
 assert.deepEqual(rule.ports,[{port:5060,protocol:"UDP"},{port:30000,endPort:30007,protocol:"UDP"}]);
 for(const [min,max] of [[10,12],[10001,10000],[30000,65536],[30000,30512],[1024,null]])assert.throws(()=>routes(profile,min,max));
 for(const changed of [{tenant:randomUUID()},{target:"sip:12@8.8.8.8:5060"}])assert.throws(()=>routes({...profile,...changed},30000,30007));
});
test("installed baseline renders offline candidate without changing existing actors",{skip:process.env.V2_RENDER_TEST!=="1"},()=>{
 S.guard();
 const read=name=>JSON.parse(S.k(["get","deployment",name,"-o","json"]));
 const image=repo=>"docker.io/projectpoutine-v2/"+repo+"@sha256:"+"a".repeat(64);
 const args={binding:randomUUID(),tenant:read("platform-tenant"),voice:read("voice-switch"),workerImage:image("callback-service"),tenantImage:image("platform"),
  mediaImage:image("callback-media"),nativeImage:image("callback-native"),profile,rtpMin:30000,rtpMax:30007};
 const before=structuredClone(args);
 const {worker,voice,tenant,policies,service}=render(args);
 assert.deepEqual(args,before);
 assert.equal(worker.spec.replicas,0);
 assert.equal(service.spec.type,"ClusterIP");
 assert.equal(policies.length,4);
 const p=voice.spec.template.spec;
 assert.deepEqual(p.containers.slice(3,27),args.voice.spec.template.spec.containers.slice(3));
 assert.equal(p.containers[1].image,args.nativeImage);
 assert.deepEqual(p.containers[1].readinessProbe.exec.command,["/voicewatch","health"]);
 assert.equal(p.containers[1].env.find(v=>v.name==="VOICE_BINDING_GENERATION").value,args.binding);
 assert.equal(tenant.spec.template.spec.containers[0].env.find(v=>v.name==="V2_PRIVATE_CALLBACK_BINDING").value,args.binding);
 assert.deepEqual(p.initContainers.slice(0,6),args.voice.spec.template.spec.initContainers);
 assert.equal(p.containers.length,31);
 for(const actor of [...p.containers.slice(27),p.initContainers.at(-1),worker.spec.template.spec.containers[0],tenant.spec.template.spec.containers[0]]){
  assert.match(actor.image,/@sha256:[0-9a-f]{64}$/);
  assert.equal(actor.imagePullPolicy,"Never");
  assert.equal(actor.securityContext.allowPrivilegeEscalation,false);
  assert.equal(actor.securityContext.readOnlyRootFilesystem,true);
 }
 assert.equal(p.containers.at(-1).volumeMounts.every(v=>v.readOnly),true);
 for(const obj of [worker,service,...policies,tenant,voice]){
  const result=JSON.parse(S.k(["create","--dry-run=client","--validate=false","-f","-","-o","json"],JSON.stringify(obj)));
  assert.equal(result.metadata.name,obj.metadata.name);
 }
 const option=render({...args,connectedV2:true});
 const opted=c=>c.env?.some(v=>v.name==="V2_CALLBACK_CONNECTED_V2"&&v.value==="true");
 assert.ok(!p.containers.some(opted));
 assert.equal(option.voice.spec.template.spec.containers.filter(opted).length,4);
 assert.ok(opted(option.tenant.spec.template.spec.containers[0]));
 assert.throws(()=>render({...args,connectedV2:"true"}));
 assert.throws(()=>render({...args,workerImage:"callback-service:latest"}));
 assert.throws(()=>render({...args,binding:""}));
 assert.throws(()=>render({...args,profile:{...profile,runtime:randomUUID()}}));
 args.voice.spec.template.spec.containers[0].image="unapproved";
 assert.throws(()=>render(args));
});

