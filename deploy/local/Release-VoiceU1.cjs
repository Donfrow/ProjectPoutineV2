"use strict";
// Dedicated, drained V2 only. Never use the bootstrap manifest on a commissioned switch.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process"),{randomBytes}=require("node:crypto");
const {guard,idle,images,k,hash,cache,sql}=require("./Release-State.cjs");
const dir=path.join(cache,"voice-u1"),ns="projectpoutine-v2",name="voice-switch";
const read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+".json")));
const save=(n,obj)=>fs.writeFileSync(path.join(dir,n+".json"),JSON.stringify(obj,null,2)+"\n",{flag:"wx",flush:true});
const old="docker.io/projectpoutine-v2/voice@sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74";
const img=read("image"),base="voice-station-sip-03fdf6a911",config="voice-u1-a7ea3443714c";
assert.equal(img.image,"docker.io/projectpoutine-v2/voice@sha256:a7ea3443714c83da059edafb2fb0d4a3896d186889639b76fd926f4f01de48e4");
assert.equal(img.prompt,hash(fs.readFileSync("deploy/voice/resolved.PCMU")));
const uid="4a0a8333-d8c8-4ca5-8475-36fb6679e559",initial="06cbc713-03ac-4388-9f79-44ecc0579977";
const original="f9b557b8d2031cfbaecce277a3e39ba7cebd288e247f002ad6a87cd5d2697ebc";
const digest=x=>hash(JSON.stringify(x)),get=(...args)=>JSON.parse(k(["get",...args,"-o","json"]));
const js=(file,...args)=>execFileSync(process.execPath,["deploy/local/"+file+".cjs",...args],{windowsHide:true,timeout:200000,encoding:"utf8",stdio:["ignore","pipe","inherit"]}).trim();
const switchPod=()=>{
 const pods=get("pods","-l","app.kubernetes.io/name=voice-switch").items;
 assert.equal(pods.length,1);return pods[0];
};
function pinned(t){
 const copy=structuredClone(t),s=copy.spec;
 assert.equal(s.containers.length,27);assert.equal(s.initContainers.length,6);
 assert.equal(s.containers[0].name,name);assert.equal(s.containers[1].name,"voice-observer");
 assert.equal(s.volumes[0].name,"config");
 const set=(image,cfg)=>{for(const i of [0,1])s.containers[i].image=image;s.volumes[0].configMap.name=cfg};
 set(old,base);assert.equal(digest(copy),original);
 const before=structuredClone(copy);set(img.image,config);
 assert.ok([original,digest(copy)].includes(digest(t)));
 return {before,after:copy};
}
function deployment(){
 const d=get("deployment",name);
 assert.equal(d.metadata.uid,uid);assert.equal(d.spec.strategy.type,"Recreate");assert.equal(d.spec.replicas,1);
 pinned(d.spec.template);return d;
}
function xml(create=false){
 const cm=get("cm",base),raw=cm.data["freeswitch.xml"];
 assert.equal(cm.immutable,true);assert.equal(hash(raw),"f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de");
 const survey=fs.readFileSync("deploy/voice/voice.yaml","utf8").replaceAll("\r","").match(/<context name="poutine-survey">[\s\S]*?<\/context>/)[0];
 assert.ok(raw.endsWith("</section></document>")&&!raw.includes("9358"));
 const data={"freeswitch.xml":raw.replace(/<\/section><\/document>$/,()=>survey+"</section></document>")};
 if(create&&!k(["get","cm",config,"--ignore-not-found","-o","name"]))
   k(["create","-f","-"],JSON.stringify({apiVersion:"v1",kind:"ConfigMap",metadata:{name:config,labels:{"projectpoutine.version":"v2"}},immutable:true,data}));
 const live=get("cm",config);assert.equal(live.immutable,true);assert.equal(digest(live.data),digest(data));return digest(data);
}
function smoke(p,image,expected=img){
 const id=p.metadata.uid,n=p.metadata.name;
 const run=(c,...a)=>k(["exec",n,"-c",c,"--",...a]);
 if(image!==old){
   assert.equal(run(name,"sha256sum","/opt/freeswitch/resolved.PCMU").split(" ")[0],img.prompt);
   assert.equal(run("voice-observer","sha256sum","/opt/freeswitch/bin/voicewatch").split(" ")[0],expected.voicewatch);
 }
 const result=js("Test-VoiceU1",n,id,image);
 assert.equal(get("pod",n).metadata.uid,id);console.log(result);return result;
}
function canary(t,drill=false,fixture=null,expected=img){
 const id="voice-u1-"+randomBytes(6).toString("hex"),labels={"projectpoutine.version":"v2","voice-u1":id},metadata={name:id,labels};
 const s=structuredClone(t.spec),[sw,obs]=s.containers,image=sw.image;
 const shared={name:"ephemeral",mountPath:"/private-u1",readOnly:true};
 const prefix='export ESL_PASSWORD="$(cat /private-u1/auth)"\n';
 sw.args=[prefix+sw.args[0].split("# Sourced by")[0]+sw.args[0].slice(sw.args[0].lastIndexOf("unset ESL_PASSWORD"))];
 assert.ok(!sw.args[0].includes("station_sources"));
 sw.env=sw.env.filter(x=>x.name!=="ESL_PASSWORD");sw.volumeMounts=[...sw.volumeMounts.slice(0,3),shared];
 obs.env=[];obs.command=["/bin/sh","-ec",prefix+"exec /opt/freeswitch/bin/voicewatch run"];obs.volumeMounts=[...obs.volumeMounts.filter(m=>["capture","observations"].includes(m.name)),shared];
 const spec={restartPolicy:"Never",automountServiceAccountToken:false,enableServiceLinks:false,activeDeadlineSeconds:180,terminationGracePeriodSeconds:5,
  securityContext:s.securityContext,containers:[sw,obs],volumes:[...s.volumes.slice(0,3),{name:"observations",emptyDir:{medium:"Memory",sizeLimit:"4Mi"}},{name:"ephemeral",emptyDir:{medium:"Memory",sizeLimit:"1Mi"}}],
  initContainers:[{name:"prepare",image,imagePullPolicy:"Never",securityContext:sw.securityContext,resources:sw.resources,
   command:["/bin/sh","-ec","umask 027; od -An -N32 -tx1 /dev/urandom | tr -d ' \\n' > /private-u1/auth; test $(wc -c </private-u1/auth) = 64"],
   volumeMounts:[{...shared,readOnly:false}]}]};
 if(fixture)fixture.prepare(sw);
 assert.doesNotMatch(JSON.stringify(spec),/secretKeyRef|persistentVolumeClaim|hostPath|ingress-identity/);
 if(drill){
   // Only the isolated switch exits. Kubernetes keeps the observer and tmpfs journal.
   spec.restartPolicy="Always";
   const binary="exec /opt/freeswitch/bin/freeswitch";
   assert.ok(sw.args[0].includes(binary));
   sw.args[0]=sw.args[0].replace(binary,'if test -e "$HOME/first"; then sleep 18; else touch "$HOME/first"; set -- timeout -k 4 22; fi\nexec "$@" /opt/freeswitch/bin/freeswitch');
 }
 const make=v=>JSON.parse(k(["create","-f","-","-o","json"],JSON.stringify(v))).metadata.uid;
 const remove=(url,owner)=>k(["delete","--raw",url+"/namespaces/"+ns+(url==="/api/v1"?"/pods/":"/networkpolicies/")+id,"-f","-"],JSON.stringify({apiVersion:"v1",kind:"DeleteOptions",preconditions:{uid:owner}}));
 const policy=make({apiVersion:"networking.k8s.io/v1",kind:"NetworkPolicy",metadata,spec:{podSelector:{matchLabels:labels},policyTypes:["Ingress","Egress"]}});
 let pod;
 try{
   pod=make({apiVersion:"v1",kind:"Pod",metadata,spec});
   k(["wait","--for=condition=Ready","pod/"+id,"--timeout=70s"]);
   const p=get("pod",id);assert.equal(p.metadata.uid,pod);
   assert.ok(p.status.containerStatuses.every(x=>x.ready&&x.imageID===image&&!x.restartCount));
   if(drill){
     const observer=p.status.containerStatuses.find(c=>c.name==="voice-observer").containerID;
     const snapshot=()=>JSON.parse(k(["exec",id,"-c","voice-observer","--","/opt/freeswitch/bin/voicewatch","snapshot"]));
     const before=snapshot();assert.equal(before.connection,"listening");
     k(["wait","--for=condition=Ready=false","pod/"+id,"--timeout=55s"]);
     const loss=snapshot();assert.equal(loss.connection,"disconnected");
     k(["wait","--for=condition=Ready","pod/"+id,"--timeout=65s"]);
     const after=get("pod",id),j=snapshot();
     assert.equal(after.metadata.uid,pod);
     assert.equal(after.status.containerStatuses.find(c=>c.name==="voice-observer").containerID,observer);
     assert.equal(after.status.containerStatuses.find(c=>c.name===name).restartCount,1);
     assert.equal(j.connection,"listening");assert.notEqual(j.authenticatedAt,before.authenticatedAt);
     assert.equal(digest(j.observations),digest(before.observations));
   }
   const result=smoke(p,image,expected);
   return {image,pod,policy,drill,result,fixture:fixture?.verify(p)};
 }finally{
   if(pod){remove("/api/v1",pod);k(["wait","--for=delete","pod/"+id,"--timeout=45s"])}
   remove("/apis/networking.k8s.io/v1",policy);
 }
}
const mode=require.main===module?process.argv[2]:null;
if(require.main===module){guard();images(old);images(img.image);}
if(mode==="drill"){
 const d=deployment();assert.equal(read("canary").target,digest(d.spec.template));
 const receipt=read("accepted");assert.equal(receipt.pod,ready().metadata.uid);
 const result=canary(d.spec.template,true);
 assert.equal(receipt.pod,ready().metadata.uid);
 save("drill-"+result.pod,{...result,at:new Date(),switchRestarts:1,observerContinuity:true,disconnected:true});
}
if(mode==="canary"){
 const d=deployment(),{before,after}=pinned(d.spec.template);
 assert.equal(switchPod().metadata.uid,initial);
 const data=xml(true);
 const candidate=canary(after),recovery=canary(before);
 save("canary",{candidate,recovery,data,target:digest(after),at:new Date()});
}
function fence(p){
 assert.equal(p.metadata.deletionTimestamp,undefined);
 assert.equal(get("cm","voice-route-config").metadata.uid,"9e7e9c29-619f-48f3-a621-f4222c0ca1d2");
 assert.deepEqual(get("cm","voice-route-config").data,{ingressAddress:"10.43.44.85"});
 assert.equal(k(["get","service",name,"--ignore-not-found","-o","name"]),"");
 assert.deepEqual(get("networkpolicy",name).spec,{podSelector:{matchLabels:{"app.kubernetes.io/name":name,"projectpoutine.version":"v2"}},policyTypes:["Ingress","Egress"]});
 assert.equal(sql("SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained"),"0");
 const exec=(container,...cmd)=>k(["exec",p.metadata.name,"-c",container,"--",...cmd]);
 const observer=cmd=>exec("voice-observer","/opt/freeswitch/bin/voicewatch",cmd);
 observer("health");
 const status=JSON.parse(observer("delivery-status"));
 for(const key of ["enabled","mediaEnabled","observing"])assert.equal(status[key],false);
 assert.equal(status.pending,0);
 const j=JSON.parse(observer("snapshot"));assert.equal(j.connection,"listening");assert.equal(j.saturated,false);
 assert.equal(exec("voice-observer","find","/voice-capture","-type","f","-print","-quit"),"");
 assert.equal(exec(name,"/opt/freeswitch/bin/fs_cli","-n","-x","show channels count","voice-switch"),"0 total.");
 assert.equal(switchPod().metadata.uid,p.metadata.uid);
 return digest(j.observations??[]);
}
function patchSwitch(d,target,dry){
 const ops=["uid","resourceVersion"].map(x=>({op:"test",path:"/metadata/"+x,value:d.metadata[x]}));
 const s=target.spec,t=d.spec.template.spec;
 for(const [field,from,to] of [["containers/0/image",t.containers[0].image,s.containers[0].image],["containers/1/image",t.containers[1].image,s.containers[1].image],["volumes/0/configMap/name",t.volumes[0].configMap.name,s.volumes[0].configMap.name]]){
   const path="/spec/template/spec/"+field;ops.push({op:"test",path,value:from},{op:"replace",path,value:to});
 }
 const next=JSON.parse(k(["patch","deploy",name,"--type=json","-p",JSON.stringify(ops),"-o","json",...(dry?["--dry-run=server"]:[])]));
 assert.equal(digest(next.spec.template),digest(target));
}
function ready(){
 k(["rollout","status","deployment/"+name,"--timeout=120s"]);
 const p=switchPod(),r=get("rs",p.metadata.ownerReferences[0].name);
 assert.equal(r.metadata.ownerReferences[0].uid,uid);assert.equal(r.metadata.uid,p.metadata.ownerReferences[0].uid);
 assert.equal(p.status.containerStatuses.length,27);assert.equal(p.status.initContainerStatuses.length,6);
 assert.ok(p.status.containerStatuses.every(x=>x.ready&&!x.restartCount));
 assert.ok(p.status.initContainerStatuses.every(x=>x.state.terminated?.exitCode===0&&!x.restartCount));
 return p;
}
function accept(target,prior,journal,action){
 const p=ready(),d=deployment(),templateHash=digest(target);
 assert.equal(digest(d.spec.template),templateHash);assert.notEqual(p.metadata.uid,prior);
 assert.equal(fence(p),journal);
 const image=target.spec.containers[0].image;
 const result=JSON.parse(smoke(p,image));
 assert.equal(result.journal,journal);
 const trust=JSON.parse(js("Check-VoiceU1Trust"));assert.equal(trust.inactiveStationCertificates.expired,0);
 const host=JSON.parse(js("Check-RecoveryHost"));
 const receipt={mode:action,image,config:target.spec.volumes[0].configMap.name,templateHash,pod:p.metadata.uid,rs:p.metadata.ownerReferences[0].uid,
    stationBase:host.stationBase,prior,journal,at:new Date(),result,trust};
 const controls=read("../release-voice-controls/accepted");
 require("./FreeSwitchTopology.cjs").requireStations(host,JSON.parse(fs.readFileSync(path.join(cache,"fs-v1-stations.json"),"utf8").replace(/^\uFEFF/,"")),Date.now(),true,host.stationBase);
 assert.equal(host.claims.sha256,"df7a5ca9888ef1c30d046180828137c53e4dc205c951e0e601b7c9843f74414d");
 require("./FreeSwitchTopology.cjs").requireU1(host,controls,receipt,d,get("rs",p.metadata.ownerReferences[0].name),p);
 assert.equal(fence(p),journal);
 const file=path.join(dir,"accepted.json");
 if(fs.existsSync(file))save("prior-"+read("accepted").pod,read("accepted"));
 save("checked-"+receipt.pod,receipt);save("publish-"+receipt.pod,receipt);
 fs.renameSync(path.join(dir,"publish-"+receipt.pod+".json"),file);
 console.log(JSON.stringify({action,pod:receipt.pod,image,journal}));
}
if(["upgrade","rollback"].includes(mode)){
 const d=deployment(),{before,after}=pinned(d.spec.template),c=read("canary");
 assert.equal(c.data,xml());assert.equal(c.target,digest(after));
 assert.equal(c.candidate.image,img.image);assert.equal(c.recovery.image,old);
 const upgrade=mode==="upgrade",target=upgrade?after:before;
 const previous=fs.existsSync(path.join(dir,"accepted.json"))?read("accepted"):null;
 const p=ready(),prior=p.metadata.uid;
 assert.equal(prior,previous?.pod??initial);
 assert.equal(digest(d.spec.template),digest(upgrade?before:after));
 if(!previous){
   assert.equal(d.metadata.generation,258);
   assert.equal(p.metadata.ownerReferences[0].uid,"a6b5f748-ed2a-4a46-aac3-5753d6f6a79a");
 }
 const report=JSON.parse(js("Check-StateRelease"));
 assert.equal(report.providers,0);assert.equal(report.host.readyPods,15);
 const inv=idle(),trust=JSON.parse(js("Check-VoiceU1Trust"));
 assert.equal(trust.inactiveStationCertificates.expired,0);
 patchSwitch(d,target,true);
 const journal=fence(p);
 const backup="pre-"+prior;
 if(!fs.existsSync(path.join(dir,backup+".json")))save(backup,{template:d.spec.template,report,trust,inv,journal,prior,at:new Date()});
 assert.equal(digest(read(backup).template),digest(d.spec.template));assert.equal(read(backup).journal,journal);
 console.log("Fenced, rollback captured and dry run passed",prior);
 patchSwitch(d,target,false);
 try{accept(target,prior,journal,mode)}
 catch(err){
   if(upgrade){
     const active=deployment();
     assert.equal(digest(active.spec.template),digest(after));
     assert.equal(active.metadata.generation,d.metadata.generation+1);
     recover(active,before,prior,journal);
   }
   throw err;
 }
}
if(mode==="verify"){
 const receipt=read("accepted"),p=ready(),report=JSON.parse(js("Check-StateRelease"));
 assert.equal(receipt.pod,p.metadata.uid);assert.equal(receipt.journal,fence(p));
 assert.equal(read("canary").data,xml());assert.equal(report.providers,0);
 const trust=JSON.parse(js("Check-VoiceU1Trust"));assert.equal(trust.inactiveStationCertificates.expired,0);
 console.log(JSON.stringify({receipt,report,trust}));
}
function recover(active,before,prior,journal){
 const pods=get("pods","-l","app.kubernetes.io/name=voice-switch").items;
 assert.ok(pods.length<=1);
 const current=pods[0];
 assert.deepEqual(get("cm","voice-route-config").data,{ingressAddress:"10.43.44.85"});
 assert.equal(sql("SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained"),"0");
 if(current){
   const owner=get("rs",current.metadata.ownerReferences[0].name);
   assert.equal(owner.metadata.ownerReferences[0].uid,uid);
   assert.equal(owner.metadata.uid,current.metadata.ownerReferences[0].uid);
   if(current.status.containerStatuses?.find(x=>x.name===name)?.ready){
     assert.equal(k(["exec",current.metadata.name,"-c",name,"--","/opt/freeswitch/bin/fs_cli","-n","-x","show channels count","voice-switch"]),"0 total.");
   }
 }
 patchSwitch(active,before,true);patchSwitch(active,before,false);
 accept(before,current?.metadata.uid??prior,journal,"rollback");
}
if(mode==="recover"){
 const prior=fs.existsSync(path.join(dir,"accepted.json"))?read("accepted").pod:initial;
 const backup=read("pre-"+prior),active=deployment();
 assert.equal(digest(backup.template),original);
 assert.equal(digest(active.spec.template),read("canary").target);
 assert.notEqual(switchPodIfPresent(),prior);
 recover(active,backup.template,prior,backup.journal);
}
function switchPodIfPresent(){return get("pods","-l","app.kubernetes.io/name=voice-switch").items[0]?.metadata.uid}
if(require.main===module)assert.ok(["canary","upgrade","rollback","verify","recover","drill"].includes(mode));
else module.exports={canary,fence,patchSwitch,ready,smoke,xml};

