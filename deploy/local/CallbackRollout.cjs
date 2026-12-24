"use strict";
// Isolated controller exercise. Pods run a checksum probe in the actual images.
// They have no service credentials, endpoints, host access, or dial commands.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process"),{randomUUID}=require("node:crypto");
const S=require("./Release-State.cjs"),P=require("./CallbackPackage.cjs");
const old=require("../../build_docs_v2/evidence/callback-c27/verification.json");
const docker=(...args)=>execFileSync("docker",["--context","desktop-linux",...args],{windowsHide:true,timeout:150000,encoding:"utf8",maxBuffer:16<<20}).trim();
const node="k3d-projectpoutine-v2-dev-server-0";
const busy="docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec";
const keys=[["worker","workerImage","callbackservice"],["receiver","nativeImage","voicewatch"],["media","mediaImage","browsermedia"],["tenant","tenantImage","platform"],["events","eventsImage","events"]];
function stage(build,refs){
 const existing=new Set(docker("exec",node,"/bin/ctr","-n","k8s.io","images","ls","-q").split(/\r?\n/));
 const missing=[];
 for(const [k,field,bin] of keys){
  const item=build[k],ref=refs[field];
  assert.match(ref,/^docker\.io\/projectpoutine-v2\/[a-z-]+@sha256:[a-f0-9]{64}$/);
  assert.ok(item.tag.startsWith(ref.split("@")[0]+":private-"));
  assert.match(item.hashes[bin],/^[a-f0-9]{64}$/);
  if(existing.has(ref)){S.images(ref);continue}
  const [image]=JSON.parse(docker("image","inspect",item.tag));
  assert.equal(image.Id,item.id);
  assert.ok(image.RepoDigests.some(x=>x.replace(/^docker\.io\//,"")===ref.slice(10)));
  if(existing.has(item.tag))assert.equal(S.images(item.tag),ref.split("@")[1]);
  missing.push(item.tag);
 }
 if(missing.length){
  const archive=path.join(S.cache,"callback-service",randomUUID()+".tar");
  try{
   docker("save","--output",archive,...missing);
   // No remote file, registry, or change to an installed Deployment.
   execFileSync("docker",["--context","desktop-linux","exec","-i",node,"/bin/ctr","-n","k8s.io","images","import","--platform","linux/amd64","-"],
    {input:fs.readFileSync(archive),timeout:180000,windowsHide:true});
  }finally{if(fs.existsSync(archive))fs.unlinkSync(archive)}
  for(const [k,field] of keys){
   const ref=refs[field],tag=build[k].tag;
   if(!missing.includes(tag))continue;
   assert.equal(S.images(tag),ref.split("@")[1]);
   if(!docker("exec",node,"/bin/ctr","-n","k8s.io","images","ls","-q").split(/\r?\n/).includes(ref))
    docker("exec",node,"/bin/ctr","-n","k8s.io","images","tag",tag,ref);
   S.images(ref);
  }
 }
}
const securityContext={runAsNonRoot:true,runAsUser:65532,runAsGroup:65532,allowPrivilegeEscalation:false,
 readOnlyRootFilesystem:true,capabilities:{drop:["ALL"]},seccompProfile:{type:"RuntimeDefault"}};
const resources={requests:{cpu:"5m",memory:"4Mi"},limits:{cpu:"250m",memory:"48Mi"}};
function template(build,refs,phase){
 const check=keys.map(([name,field,bin])=>{
  const hash=build[name].hashes[bin];assert.match(hash,/^[a-f0-9]{64}$/);
  const command=["/probe/busybox","sh","-ec",`test "$(/probe/busybox sha256sum /${bin})" = "${hash}  /${bin}" && exec /probe/busybox sleep 600`];
  const ready=phase==="fault"&&name==="worker"?["/probe/busybox","false"]:["/probe/busybox","true"];
  return {name,image:refs[field],imagePullPolicy:"Never",command,securityContext,resources,
   volumeMounts:[{name:"probe",mountPath:"/probe",readOnly:true},{name:"probe",mountPath:"/lib",subPath:"lib",readOnly:true},{name:"probe",mountPath:"/lib64",subPath:"lib64",readOnly:true}],
   readinessProbe:{exec:{command:ready},periodSeconds:1,failureThreshold:1}};
 });
 return {metadata:{labels:{app:"callback-qualification",phase}},spec:{
  automountServiceAccountToken:false,enableServiceLinks:false,terminationGracePeriodSeconds:1,
  securityContext:{fsGroup:65532,runAsNonRoot:true,runAsUser:65532,seccompProfile:{type:"RuntimeDefault"}},
  initContainers:[{name:"probe",image:busy,imagePullPolicy:"Never",securityContext,resources,
   command:["/bin/sh","-ec","set -eu; cp /bin/busybox /probe/busybox; chmod 0555 /probe/busybox; mkdir /probe/lib /probe/lib64; for dir in lib lib64; do if test -d /$dir; then cp -R /$dir/. /probe/$dir/; fi; done"],
   volumeMounts:[{name:"probe",mountPath:"/probe"}]}],
  containers:check,volumes:[{name:"probe",emptyDir:{sizeLimit:"32Mi"}}]}};
}
const sleep=ms=>Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,ms);
function run(){
 S.guard();S.images(busy);
 const refs=P.images(),build=JSON.parse(fs.readFileSync(path.join(S.cache,"callback-service","build.json")));
 stage(old.images,old.admission.images);stage(build,refs);
 const ns="callback-qa-"+randomUUID(),scope=S.scope.slice(0,-2);
 const k=(args,data)=>execFileSync("kubectl",[...scope,...args],{input:data?JSON.stringify(data):undefined,encoding:"utf8",timeout:35000,windowsHide:true}).trim();
 const local=(...args)=>JSON.parse(k(["-n",ns,...args,"-o","json"]));
 const create=obj=>JSON.parse(k(["-n",ns,"create","-f","-","-o","json"],obj));
 const getNS=()=>JSON.parse(k(["get","ns",ns,"-o","json"]));
 const owner=JSON.parse(k(["create","-f","-","-o","json"],{apiVersion:"v1",kind:"Namespace",metadata:{name:ns,
  labels:{"pod-security.kubernetes.io/enforce":"restricted",purpose:"callback-qualification"}}}));
 const uid=owner.metadata.uid;
 assert.equal(owner.metadata.name,ns);assert.ok(uid);
 const verify=()=>{const n=getNS();assert.equal(n.metadata.uid,uid);assert.ok(!n.metadata.deletionTimestamp)};
 const results=[];
 try{
  verify();
  const policy=create({apiVersion:"networking.k8s.io/v1",kind:"NetworkPolicy",metadata:{name:"isolate",namespace:ns},
   spec:{podSelector:{},policyTypes:["Ingress","Egress"]}});
  const labels={app:"callback-qualification"},name="callback-qualification";
  let deployment;
  for(const phase of ["previous","candidate","fault","previous"]){
   verify();
   assert.equal(local("get","networkpolicy","isolate").metadata.uid,policy.metadata.uid);
   const t=phase==="previous"?template(old.images,old.admission.images,phase):template(build,refs,phase);
   if(!deployment)deployment=create({apiVersion:"apps/v1",kind:"Deployment",metadata:{name,namespace:ns},
    spec:{replicas:1,strategy:{type:"Recreate"},selector:{matchLabels:labels},template:t}});
   else{
    const current=local("get","deployment",name);
    assert.equal(current.metadata.uid,deployment.metadata.uid);
    assert.equal(current.metadata.generation,deployment.metadata.generation);
    assert.deepEqual(current.spec,deployment.spec);
    current.spec.template=t;
    delete current.status;delete current.metadata.managedFields;
    deployment=JSON.parse(k(["-n",ns,"replace","-f","-","-o","json"],current));
   }
   const start=Date.now();
   for(;;){
    const pod=local("get","pods","-l","phase="+phase).items.find(p=>!p.metadata.deletionTimestamp);
    const d=local("get","deploy",name);
    assert.equal(d.metadata.uid,deployment.metadata.uid);assert.equal(d.metadata.generation,deployment.metadata.generation);
    const status=pod?.status.containerStatuses??[];
    if(pod&&status.length===5&&status.every(c=>c.state.running&&c.restartCount===0&&c.ready===(phase!=="fault"||c.name!=="worker"))&&
      d.status.observedGeneration===d.metadata.generation&&(d.status.readyReplicas??0)===(phase==="fault"?0:1)){
     assert.equal(pod.spec.automountServiceAccountToken,false);
     assert.equal(pod.spec.volumes.length,1);assert.ok(pod.spec.volumes[0].emptyDir);
     for(const c of status)assert.equal(c.imageID,t.spec.containers.find(v=>v.name===c.name).image);
     assert.ok(!results.some(x=>x.pod===pod.metadata.uid));
     results.push({phase,generation:d.metadata.generation,pod:pod.metadata.uid,ready:phase!=="fault"});break;
    }
    if(Date.now()-start>60000)throw Error("controller timeout "+phase+" "+JSON.stringify(status.map(c=>[c.name,c.ready,c.state.waiting?.reason,c.restartCount])));
    sleep(1000);
   }
  }
 }finally{
  verify();
  k(["delete","--raw","/api/v1/namespaces/"+ns,"-f","-"],{apiVersion:"v1",kind:"DeleteOptions",preconditions:{uid}});
  for(let i=0;i<45&&k(["get","ns",ns,"--ignore-not-found","-o","name"]);i++)sleep(1000);
  assert.equal(k(["get","ns",ns,"--ignore-not-found","-o","name"]),"");
 }
 return {at:new Date(),mode:"isolated binary and controller qualification",results,namespaceRemoved:true};
}
module.exports={template};
if(require.main===module)try{console.log(JSON.stringify(run()))}catch(e){console.error(e.message.slice(0,390),e.stack?.match(/\w+\.cjs:\d+/g));process.exitCode=1}

