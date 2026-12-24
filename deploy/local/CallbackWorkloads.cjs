"use strict";
// Read-only renderer. The caller owns approval, image import, application,
// credential receipts, traffic fencing, rollout monitoring and rollback.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const S=require("./Release-State.cjs"),C=require("./CallbackCredentials.cjs");
const ns="projectpoutine-v2";
const labels=name=>({"app.kubernetes.io/name":name,"projectpoutine.version":"v2"});
const matchLabels=name=>({matchLabels:labels(name)});
const pod=name=>({podSelector:matchLabels(name)});
const metadata=name=>({name,namespace:ns,labels:{"projectpoutine.version":"v2"}});
const postgres={podSelector:{matchLabels:{"app.kubernetes.io/name":"postgres","app.kubernetes.io/component":"foundation-data"}}};
const port=(port,protocol="TCP")=>({port,protocol});
const net=(name,selector,policy)=>({apiVersion:"networking.k8s.io/v1",kind:"NetworkPolicy",metadata:metadata(name),
 spec:{...selector,policyTypes:Object.keys(policy).map(k=>k==="ingress"?"Ingress":"Egress"),...policy}});
const guard="callback-station-native-a16590e0d0a2",esl="voice-switch-esl";
function switchKeys(successor,runtime){
 require("./CallbackRotation.cjs").signerObject(successor??{runtime,signer:guard,signerUID:"d5849a03-9e88-4f03-83c5-c88f719501d7"});
 for(const [secret,uid,key] of [[esl,"4ab93be1-7a14-435b-8acd-279e89c1b304","password"]]){
  const [id,immutable,...keys]=S.k(["get","secret",secret,"-o","go-template={{.metadata.uid}}|{{.immutable}}{{range $k,$v := .data}}|{{$k}}{{end}}"]).split("|");
  assert.ok(id===uid&&keys.includes(key)&&(secret===esl||immutable==="true"));
 }
}
function source(d,name,uid,pin){
 assert.ok(d.apiVersion==="apps/v1"&&d.kind==="Deployment"&&d.metadata.name===name&&d.metadata.namespace===ns&&d.metadata.uid===uid&&!d.metadata.deletionTimestamp);
 assert.ok(d.spec.replicas===1&&d.spec.strategy.type==="Recreate");
 assert.deepEqual(d.spec.selector,{matchLabels:{"app.kubernetes.io/name":name}});
 assert.equal(S.hash(JSON.stringify(d.spec.template)),pin);
 return structuredClone(d);
}
function workerDocuments(){
 const yaml=fs.readFileSync(path.join(__dirname,"callback-service.yaml"),"utf8").replaceAll("\r\n","\n");
 assert.equal(S.hash(yaml),"1e1da118f35edc1b21f8dfed8f29aaa102763805f7acde756aa1c607b5069cea");
 const docs=yaml.split(/^---\n/m).map(doc=>JSON.parse(S.k(["create","--dry-run=client","--validate=false","-f","-","-o","json"],doc)));
 assert.deepEqual(docs.map(o=>o.metadata.name),["callback-service","callback-service-egress","callback-service-database-access"]);
 assert.ok(docs.every(o=>o.metadata.namespace===ns));
 assert.ok(docs[0].spec.replicas===0&&docs[0].spec.template.spec.volumes.every(v=>(v.secret??v.configMap).defaultMode===0o440));
 return docs;
}
function routes(profile,rtpMin,rtpMax){
 C.checkScope(profile);
 assert.equal(profile.tenant,"52635290-5fac-403d-a9ec-3d0fba9ad897");
 assert.ok(Number.isInteger(rtpMin)&&Number.isInteger(rtpMax)&&rtpMin>=1024&&rtpMax<=65535&&rtpMin<=rtpMax&&rtpMax-rtpMin<512);
 const hosts=[...new Set(profile.target.split("\n").map(t=>t.split("@")[1].split(":")[0]))].sort();
 const rtp=port(rtpMin,"UDP");
 if(rtpMax!==rtpMin)rtp.endPort=rtpMax;
 return {to:hosts.map(ip=>({ipBlock:{cidr:ip+"/32"}})),ports:[port(5060,"UDP"),rtp]};
}
const mount=(name,mountPath="/"+name,readOnly=true)=>({name,mountPath,readOnly});
const isolated=uid=>({runAsNonRoot:true,runAsUser:uid,runAsGroup:65532,allowPrivilegeEscalation:false,readOnlyRootFilesystem:true,capabilities:{drop:["ALL"]}});
const keys=fields=>fields.map(key=>({key,path:key}));
const secret=(name,fields)=>({name,secret:{secretName:name,defaultMode:0o440,items:keys(fields)}});
const projection=(name,fields,signer)=>({name,projected:{defaultMode:0o440,sources:[
 {secret:{name,items:keys(fields)}},
 {secret:{name:esl,items:[{key:"password",path:"esl.password"}]}},
 {secret:{name:signer,items:[{key:"station-qa-key",path:"guard.key"}]}}
]}});
const from=(secret,name,key)=>({name,valueFrom:{secretKeyRef:{name:secret,key}}});
const endpoint=name=>[from(name,"V2_CALLBACK_WORKER_INGRESS","ingress"),from(name,"V2_CALLBACK_WORKER_SERVER_SHA256","server.sha256")];
const actor=(name,image,command,uid,volumeMounts,env=[])=>({name,image,imagePullPolicy:"Never",command,volumeMounts,env,
 securityContext:isolated(uid),resources:{requests:{cpu:"20m",memory:"24Mi"},limits:{cpu:"500m",memory:"128Mi"}}});
function patchVoice(p,nativeImage,mediaImage,runtime,binding,successor){
 const sw=require("./CallbackPrivateSwitch.cjs");
 sw.prepare(p,JSON.parse(S.k(["get","cm",sw.baseline,"-o","json"])),runtime,successor);
 const signer=successor?.signer??guard;
 const observer=p.containers.find(c=>c.name==="voice-observer");
 const browser=p.containers.find(c=>c.name==="voice-browser");
 observer.image=nativeImage;
 observer.imagePullPolicy="Never";
 observer.command=["/voicewatch","run"];
 observer.readinessProbe.exec.command=["/voicewatch","health"];
 for(const c of [observer,browser]){
  c.env=c.env.map(v=>v.name==="VOICE_BINDING_GENERATION"?{name:v.name,value:binding}:v);
 }
 observer.env=observer.env.map(v=>v.name==="VOICE_MEDIA_ENABLED"?{name:v.name,value:"true"}:v);
 const adapter="callback-private-adapter",executor="callback-private-executor",handoff="callback-private-handoff",tls="callback-private-tls";
 const switchImage=p.containers.find(c=>c.name==="voice-switch").image;
 assert.match(switchImage,/^docker\.io\/projectpoutine-v2\/voice@sha256:[0-9a-f]{64}$/);
 assert.equal(p.volumes.find(v=>v.name==="callback-station-native").secret.secretName,signer);
 assert.equal(p.volumes.find(v=>v.name==="station-executor-esl-source").secret.secretName,esl);
 const tlsFiles=["tls.crt","tls.key","ca.crt"];
 p.volumes.push(secret(adapter,tlsFiles),
  ...[tls,handoff].map(name=>({name,emptyDir:{medium:"Memory",sizeLimit:"1Mi"}})),
  projection("callback-native",["tenant","station","target","client.sha256","db.password","adapter-boot","tls.crt","tls.key","client-ca.crt","db-ca.crt"],signer),
  projection("callback-witness",["tenant","station","adapter-boot","db.password","db-ca.crt"],signer),
  projection(executor,["tenant","runtime",...tlsFiles],signer));
 if(successor){
  assert.ok(!JSON.stringify(p).includes(guard));
  assert.equal(JSON.stringify(p).split(JSON.stringify(signer)).length,5);
 }
 // Kubernetes Secret symlinks are intentionally rejected by the browser.
 // Copy only its three files into a fresh private tmpfs as the expected UID.
 const init=[
  "umask 077",
  "mkdir /tls/private /handoff/private /handoff/private/control",
  "chmod 2750 /tls/private /handoff/private /handoff/private/control",
  'for k in ca.crt tls.crt tls.key; do test -s "/src/$k"; cat "/src/$k" > "/tls/private/$k"; chmod 0440 "/tls/private/$k"; done'
 ].join("\n");
 p.initContainers.push(actor("callback-private-init",switchImage,["/bin/sh","-ec",init],65532,
  [mount(adapter,"/src"),mount(tls,"/tls",false),mount(handoff,"/handoff",false)]));
 const hand=readOnly=>({...mount(handoff,"/station-handoff",readOnly),subPath:"private"});
 p.containers.push(
  actor("callback-native",nativeImage,["/voicewatch","callback-native"],65560,[mount("callback-native")]),
  actor("callback-witness",nativeImage,["/voicewatch","callback-witness"],65561,[mount("callback-witness")]),
  actor(executor,nativeImage,["/voicewatch","private-executor"],65532,[mount(executor),hand(false)],endpoint(executor)),
  actor(adapter,mediaImage,["/browsermedia","private-station"],65534,[hand(true),{...mount(tls,"/station-browser-adapter-tls"),subPath:"private"}],
   [...endpoint(adapter),from(adapter,"V2_CALLBACK_PRIVATE_TENANT","tenant"),from(adapter,"V2_CALLBACK_PRIVATE_RUNTIME","runtime")]));
}

function render(input){
 const {workerImage,tenantImage,nativeImage,mediaImage,profile,rtpMin,rtpMax,binding}=input;
 assert.match(binding,/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/);
 assert.ok(binding!=="00000000-0000-0000-0000-000000000000"&&!Object.values(profile).includes(binding));
 const rotated=Object.hasOwn(input,"rotation");
 if(rotated)assert.equal(input.connectedV2,true);
 else assert.equal(profile.runtime,"a16590e0-d0a2-412b-bdd0-5fddfa3dda13");
 for(const [image,repo] of [[workerImage,"callback-service"],[tenantImage,"platform"],[nativeImage,"callback-native"],[mediaImage,"callback-media"]]){
  const prefix="docker.io/projectpoutine-v2/"+repo+"@sha256:";
  assert.ok(typeof image==="string"&&image.startsWith(prefix)&&/^[0-9a-f]{64}$/.test(image.slice(prefix.length)));
 }
 const peers=routes(profile,rtpMin,rtpMax);
 const tenant=source(input.tenant,"platform-tenant","53183434-8527-418d-b7d5-0410d96e5c8b","cbf2e02af96ef9e3c9e12ee37528a196deff0c1665a4c9a3b6a7ba7bfb528065");
 const voice=source(input.voice,"voice-switch","4a0a8333-d8c8-4ca5-8475-36fb6679e559","84ecf07f06c3361b3e2cf662f1638cbc881b9fba7b919c054da28c20e36bf852");
 S.guard();
 const successor=rotated?require("./CallbackRotation.cjs").activeSigner(input.rotation,profile,binding):undefined;
 switchKeys(successor,profile.runtime);
 const [worker,...policies]=workerDocuments();
 worker.spec.template.spec.containers[0].image=workerImage;
 const t=tenant.spec.template.spec,platform=t.containers[0],station="callback-private-station";
 assert.equal(platform.name,"platform");
 platform.image=tenantImage;
 platform.imagePullPolicy="Never";
 platform.env.push({name:"V2_CALLBACK_PRIVATE_STATION",value:"installed-local"},{name:"VOICE_CALLBACK_BROWSER_PENDING_ENABLED",value:"true"},
  {name:"V2_PRIVATE_CALLBACK_BINDING",value:binding},{name:"V2_CALLBACK_CALL_LATER_ENABLED",value:"true"});
 platform.volumeMounts.push(mount(station));
 t.volumes.push(secret(station,["tenant","runtime","adapter.sha256","executor.sha256","adapter-ca.crt","executor-ca.crt",
 "control.password","adapter.password","executor.password","db-ca.crt"]));
 patchVoice(voice.spec.template.spec,nativeImage,mediaImage,profile.runtime,binding,successor);
 const service={apiVersion:"v1",kind:"Service",metadata:metadata("callback-native"),
  spec:{type:"ClusterIP",ports:[{...port(9443),name:"https",targetPort:9443}],selector:labels("voice-switch")}};
 const dns=policies[0].spec.egress[2];
 assert.deepEqual(dns.ports.map(p=>p.port),[53,53]);
 policies.push(net("callback-native-access",pod("voice-switch"),{
  ingress:[{from:[pod("callback-service")],ports:[port(9443)]}],
  egress:[{to:[postgres],ports:[port(5432)]},dns,peers]}),
  net("callback-native-database-access",postgres,{ingress:[{from:[pod("voice-switch")],ports:[port(5432)]}]}));
 if(input.connectedV2!==undefined)assert.equal(typeof input.connectedV2,"boolean");
 if(input.connectedV2){
  for(const name of ["callback-native","callback-witness","callback-private-executor","callback-private-adapter"]){
   const actor=voice.spec.template.spec.containers.find(c=>c.name===name);
   actor.env.push({name:"V2_CALLBACK_CONNECTED_V2",value:"true"});
  }
  platform.env.push({name:"V2_CALLBACK_CONNECTED_V2",value:"true"});
  worker.spec.template.spec.containers[0].env.push({name:"V2_CALLBACK_CONNECTED_V2",value:"true"});
 }
 for(const d of [worker,tenant,voice]){
  const p=d.spec.template.spec;
  assert.equal(p.automountServiceAccountToken,false);
  assert.equal(p.enableServiceLinks,false);
  assert.equal(new Set(p.volumes.map(v=>v.name)).size,p.volumes.length);
  const actors=[...p.containers,...(p.initContainers??[])];
  assert.equal(new Set(actors.map(c=>c.name)).size,actors.length);
  for(const c of actors){
   assert.ok(c.volumeMounts.every(m=>p.volumes.some(v=>v.name===m.name)));
   assert.equal(new Set((c.env??[]).map(v=>v.name)).size,(c.env??[]).length);
  }
 }
 return {tenant,voice,worker,policies,service};
}
module.exports={render,routes};
