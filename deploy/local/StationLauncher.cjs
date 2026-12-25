"use strict";
// The only supported transition is from the terminal December 24 failure
// to an empty dormant launcher using the same immutable credential and pins.
const assert=require("node:assert/strict");
const {digest}=require("./StationGeneration.cjs");
const {names}=require("./FreeSwitchTopology.cjs");
const namespace="projectpoutine-v2", node="k3d-projectpoutine-v2-dev-server-0";
const prefix="docker.io/projectpoutine-v2/voice@sha256:";
const publisher=prefix+"fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec";
const actor=prefix+"eb991593f926b46f7ac9d18975d4c259587dc94ce4b392a7ab83720bfe2ee626";
const generation="projectpoutine.local/launcher-successor";
const prepare=`set -eu
umask 027
mkdir -m 2750 /plan/input /tls/input
for leaf in ca.crt tls.crt tls.key; do
  cat "/input/$leaf" >"/tls/input/$leaf"
  chmod 0440 "/tls/input/$leaf"
done`;
function template(r,recoveryID){
 const labels={"app.kubernetes.io/name":r.name,"projectpoutine.callback-replacement":r.scope,
   "projectpoutine.callback-tenant":r.tenant,"projectpoutine.station-enrollment":"launcher","projectpoutine.version":"v2"};
 const metadata={namespace,name:r.name,labels};
 if(recoveryID)metadata.annotations={[generation]:recoveryID};
 const run=(name,image,user,volumeMounts,command=["/bin/sleep","infinity"])=>({
   name,image,imagePullPolicy:"Never",command,volumeMounts,terminationMessagePolicy:"File",
   terminationMessagePath:"/dev/termination-log",
   resources:{limits:{cpu:"200m",memory:"64Mi"},requests:{cpu:"10m",memory:"8Mi"}},
   securityContext:{allowPrivilegeEscalation:false,capabilities:{drop:["ALL"]},readOnlyRootFilesystem:true,
     runAsGroup:65532,runAsNonRoot:true,runAsUser:user}
 });
 const plan={name:"plan",mountPath:"/station-enrollment-plan",subPath:"input"};
 const data=name=>({name,emptyDir:{medium:"Memory",sizeLimit:"1Mi"}});
 return {apiVersion:"v1",kind:"Pod",metadata,spec:{
  nodeName:node,dnsPolicy:"ClusterFirst",restartPolicy:"Never",schedulerName:"default-scheduler",
  terminationGracePeriodSeconds:5,automountServiceAccountToken:false,enableServiceLinks:false,
  securityContext:{fsGroup:65532,seccompProfile:{type:"RuntimeDefault"}},
  initContainers:[run("prepare",publisher,65532,[{name:"launcher-identity",mountPath:"/input",readOnly:true},
    {name:"plan",mountPath:"/plan"},{name:"tls",mountPath:"/tls"}],["/bin/sh","-ec",prepare])],
  containers:[run("station-enrollment",actor,65547,[{...plan,readOnly:true},
    {name:"tls",mountPath:"/station-enrollment-tls",subPath:"input",readOnly:true}]),
    run("station-plan-publisher",publisher,65532,[plan])],
  volumes:[data("plan"),data("tls"),{name:"launcher-identity",secret:{secretName:r.name,defaultMode:288}}]
 }};
}
function admitted(r,id){
 const body=template(r,id);
 Object.assign(body.spec,{priority:0,preemptionPolicy:"PreemptLowerPriority",
  serviceAccount:"default",serviceAccountName:"default",tolerations:["not-ready","unreachable"].map(key=>({
   key:"node.kubernetes.io/"+key,effect:"NoExecute",operator:"Exists",tolerationSeconds:300
  }))});
 return body;
}
function exact(pod,r,id,name=r.name){
 const expected=admitted(r,id),m=pod.metadata;
 assert.equal(m.namespace,namespace);assert.equal(m.name,name);
 assert.deepEqual(m.labels,expected.metadata.labels);
 assert.deepEqual(m.annotations||{},expected.metadata.annotations||{});
 assert.ok(!m.ownerReferences?.length&&!m.deletionTimestamp&&!m.finalizers?.length);
 assert.deepEqual(pod.spec,expected.spec,"unexpected launcher template");
}
function inspectPod(pod,r,intent,index){
 const prior=intent?.parents[index];
 if(!pod){
  assert.ok(prior,"absent launcher without a fenced intent");
  return "absent";
 }
 const m=pod.metadata,old=m.uid===r.launcherUID;
 assert.ok(old||intent,"foreign station replacement");
 exact(pod,r,old?null:intent.recoveryID);
 assert.match(m.resourceVersion,/^[1-9][0-9]*$/);
 if(old&&prior)assert.equal(m.resourceVersion,prior.resourceVersion,"predecessor changed");
 const s=pod.status;
 assert.equal(s.phase,old?"Failed":"Running");
 assert.equal(s.initContainerStatuses.length,1);
 const init=s.initContainerStatuses[0];
 assert.equal(init.name,"prepare");assert.equal(init.imageID,publisher);
 assert.equal(init.state.terminated.exitCode,0);assert.equal(init.restartCount,0);
 assert.equal(s.containerStatuses.length,2);
 for(const c of pod.spec.containers){
  const state=s.containerStatuses.find(x=>x.name===c.name);
  assert.equal(state.imageID,c.image);assert.equal(state.restartCount,0);
  if(old){
   assert.equal(state.ready,false);
   const t=state.state.terminated;
   assert.equal(t.reason,"Unknown");assert.equal(t.exitCode,255);
   assert.equal(t.finishedAt,"2026-12-24T16:19:13Z");
   assert.match(t.containerID,/^containerd:\/\/[a-f0-9]{64}$/);
  }else assert.ok(state.ready&&state.state.running);
 }
 return old?"terminal":"ready";
}
function select(selector,labels){
 if(!Object.entries(selector.matchLabels??{}).every(([k,v])=>labels[k]===v))return false;
 return (selector.matchExpressions??[]).every(({key,operator,values})=>{
  if(operator==="In")return values.includes(labels[key]);
  if(operator==="NotIn")return !values.includes(labels[key]);
  if(operator==="Exists")return Object.hasOwn(labels,key);
  if(operator==="DoesNotExist")return !Object.hasOwn(labels,key);
  throw Error("unknown network selector");
 });
}
function isolation(source,policies,services,pods=[]){
 const policy=name=>policies.find(p=>p.metadata.name===name).spec;
 assert.deepEqual(policy("default-deny"),{podSelector:{},policyTypes:["Ingress","Egress"]});
 const platform={matchLabels:{"app.kubernetes.io/name":"platform-tenant","projectpoutine.version":"v2"}};
 const ports=[{protocol:"TCP",port:9443}];
 for(const r of source.stations){
  const labels=template(r).metadata.labels,selector={matchLabels:labels};
  const matching=policies.filter(p=>select(p.spec.podSelector,labels)).map(p=>p.metadata.name).sort();
  assert.deepEqual(matching,["default-deny",r.name],"unexpected additive launcher policy");
  assert.ok(!services.some(s=>s.spec.selector&&select({matchLabels:s.spec.selector},labels)),"launcher exposed by service");
  assert.deepEqual(policy(r.name),{podSelector:selector,egress:[{ports,to:[{podSelector:platform}]}],policyTypes:["Ingress","Egress"]});
  assert.deepEqual(policy(r.name+"-ingress"),{podSelector:platform,ingress:[{ports,from:[{podSelector:selector}]}],policyTypes:["Ingress"]});
 }
 const switchLabels=pods.find(p=>p.metadata.labels["app.kubernetes.io/name"]==="voice-switch")?.metadata.labels;
 const sw=policies.filter(p=>select(p.spec.podSelector,switchLabels||{"app.kubernetes.io/name":"voice-switch","projectpoutine.version":"v2"}));
 assert.deepEqual(sw.map(p=>p.metadata.name).sort(),["default-deny","voice-switch","voice-switch-ingress-client"]);
 assert.deepEqual(policy("voice-switch"),{podSelector:{matchLabels:{"app.kubernetes.io/name":"voice-switch","projectpoutine.version":"v2"}},policyTypes:["Ingress","Egress"]});
 assert.deepEqual(policy("voice-switch-ingress-client"),{podSelector:{matchLabels:{"app.kubernetes.io/name":"voice-switch","projectpoutine.version":"v2"}},
  egress:[{ports,to:[{podSelector:platform}]}],policyTypes:["Egress"]});
}
function inventory(pods){
 const rows=[];
 for(const p of pods){
  const m=p.metadata;
  if(names.includes(m.name))continue;
  assert.ok(!m.name.startsWith("station-enrollment-launcher-")&&!m.labels["projectpoutine.station-enrollment"]);
  assert.ok(!m.deletionTimestamp&&p.status.phase==="Running"&&p.status.conditions.some(c=>c.type==="Ready"&&c.status==="True"));
  for(const [group,status] of [["containers","containerStatuses"],["initContainers","initContainerStatuses"]]){
   const specs=p.spec[group]||[],states=p.status[status]||[];
   assert.equal(states.length,specs.length);
   for(const c of specs){
    const s=states.find(item=>item.name===c.name);
    assert.ok(group==="containers"?s.ready&&s.state.running:s.state.terminated.exitCode===0);
    assert.match(c.image,/@sha256:[0-9a-f]{64}$/);
    assert.ok(Number.isSafeInteger(s.restartCount)&&s.restartCount>=0);
    assert.equal(s.imageID.split("@").pop(),c.image.split("@").pop());
    rows.push([m.name,m.uid,c.name,c.image,s.imageID,s.restartCount,s.containerID]);
   }
  }
 }
 return digest(rows.sort((a,b)=>JSON.stringify(a).localeCompare(JSON.stringify(b),"en")));
}
module.exports={namespace,node,publisher,actor,template,admitted,exact,inspectPod,isolation,inventory};
