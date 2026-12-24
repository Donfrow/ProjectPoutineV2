"use strict";
// Unbound C8 launcher only. This module never publishes or signs a plan.
const assert=require("node:assert/strict");
const {X509Certificate,createPrivateKey}=require("node:crypto");
const {guard,k,hash}=require("./Release-State.cjs");
const ns="projectpoutine-v2",node="k3d-projectpoutine-v2-dev-server-0";
const image="docker.io/projectpoutine-v2/voice@sha256:dbe3d8312690e73c5a8acc8d9fc777fb4ef34e54ff8de226604cb3dbac5ba236";
const uid=/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const actor="station-enrollment",publisher="station-plan-publisher";
const plan="/station-enrollment-plan",tls="/station-enrollment-tls";
const keys=["ca.crt","tls.crt","tls.key"];
const types={policy:"networkpolicies",secret:"secrets",pod:"pods"};
const labels=name=>({"app.kubernetes.io/name":name,"projectpoutine.version":"v2","projectpoutine.station-enrollment":"launcher"});
const deny=name=>({podSelector:{matchLabels:labels(name)},policyTypes:["Ingress","Egress"]});
function spec(name){
 const mount=(volume,mountPath,readOnly=false,subPath="")=>({name:volume,mountPath,...(readOnly?{readOnly}:{}),...(subPath?{subPath}:{})});
 const container=(name,runAsUser,volumeMounts,command=["/bin/sleep","infinity"])=>({
  name,image,imagePullPolicy:"Never",command,volumeMounts,
  securityContext:{runAsNonRoot:true,runAsUser,runAsGroup:65532,allowPrivilegeEscalation:false,readOnlyRootFilesystem:true,capabilities:{drop:["ALL"]}},
  resources:{requests:{cpu:"10m",memory:"8Mi"},limits:{cpu:"200m",memory:"64Mi"}}
 });
 const prepare="set -eu\numask 027\nmkdir -m 2750 /plan/input /tls/input\nfor f in ca.crt tls.crt tls.key; do cat /input/$f >/tls/input/$f; chmod 0440 /tls/input/$f; done";
 return {
  nodeName:node,restartPolicy:"Never",automountServiceAccountToken:false,enableServiceLinks:false,terminationGracePeriodSeconds:5,
  securityContext:{fsGroup:65532,seccompProfile:{type:"RuntimeDefault"}},
  initContainers:[container("prepare",65532,[mount("identity","/input",true),mount("plan","/plan"),mount("tls","/tls")],["/bin/sh","-ec",prepare])],
  containers:[container(actor,65547,[mount("plan",plan,true,"input"),mount("tls",tls,true,"input")]),
   container(publisher,65532,[mount("plan",plan,false,"input")])],
  volumes:[...["plan","tls"].map(name=>({name,emptyDir:{medium:"Memory",sizeLimit:"1Mi"}})),{name:"identity",secret:{secretName:name,defaultMode:288}}]
 };
}
function scope(r){
 assert.match(r.name,/^station-enrollment-launcher-c7-[a-f0-9]{16}$/);
 for(const key of Object.keys(types))if(r[key]!==undefined)assert.match(r[key],uid);
}
function isolation(name){
 const lab=labels(name);
 const list=type=>JSON.parse(k(["get",type,"-o","json"])).items;
 const matches=selector=>Object.entries(selector||{}).every(([key,value])=>lab[key]===value);
 for(const service of list("services"))if(service.spec.selector)assert.ok(!matches(service.spec.selector),"launcher selected by service");
 for(const policy of list("networkpolicies")){
  const s=policy.spec;
  if(!matches(s.podSelector.matchLabels))continue;
  // Conservatively reject even expression selectors if an allow could apply.
  assert.ok(!s.ingress?.length&&!s.egress?.length,"possible launcher network allowance");
 }
}
function verify(r){
 scope(r);
 const {name}=r;
 for(const key of Object.keys(types))assert.match(r[key],uid);
 const get=type=>JSON.parse(k(["get",type,name,"-o","json"]));
 const policy=get("networkpolicy");
 assert.equal(policy.metadata.uid,r.policy);assert.ok(!policy.metadata.deletionTimestamp);
 assert.deepEqual(policy.spec,deny(name));
 isolation(name);
 const [id,immutable,leaf,ca]=k(["get","secret",name,"-o","jsonpath={.metadata.uid}|{.immutable}|{.data.tls\\.crt}|{.data.ca\\.crt}"]).split("|");
 assert.equal(id,r.secret);assert.equal(immutable,"true");
 const cert=new X509Certificate(Buffer.from(leaf,"base64"));
 assert.equal(hash(cert.raw),r.clientSha256);
 assert.ok(Date.parse(cert.validFrom)<=Date.now()&&Date.now()<Date.parse(cert.validTo));
 assert.equal(hash(Buffer.from(ca,"base64")),r.caSha256);
 const p=get("pod"),s=p.spec,expected=spec(name);
 assert.equal(p.metadata.uid,r.pod);assert.ok(!p.metadata.deletionTimestamp);
 assert.deepEqual(p.metadata.labels,labels(name));
 assert.ok(!s.hostNetwork&&!s.hostIPC&&!s.hostPID&&!s.shareProcessNamespace&&!s.ephemeralContainers?.length);
 for(const key of ["nodeName","restartPolicy","automountServiceAccountToken","enableServiceLinks","securityContext","volumes"])assert.deepEqual(s[key],expected[key]);
 for(const [key,status] of [["initContainers","initContainerStatuses"],["containers","containerStatuses"]]){
  assert.equal(s[key].length,expected[key].length);
  for(const [i,target] of expected[key].entries()){
   const live=s[key][i],state=p.status[status].find(x=>x.name===target.name);
   for(const field of Object.keys(target))assert.deepEqual(live[field],target[field]);
   assert.ok(!live.args&&!live.env&&!live.envFrom&&!live.lifecycle&&!live.ports);
   assert.ok(state&&state.restartCount===0&&state.imageID===image&&(key==="containers"?state.ready:state.state.terminated?.exitCode===0));
  }
 }
 const exec=(who,script)=>k(["exec",name,"-c",who,"--","/bin/sh","-ec",script]);
 const blank='test -z "$(ls -A /station-enrollment-plan)"; test "$(stat -c %u:%g:%a /station-enrollment-plan)" = 65532:65532:2750';
 exec(publisher,'set -eu; test "$(id -u)" = 65532; test ! -e /station-enrollment-tls; '+blank);
 const mounted=exec(actor,'set -eu; test "$(id -u):$(id -g)" = 65547:65532; '+blank+'; cd /station-enrollment-tls; for f in ca.crt tls.crt tls.key; do test -r "$f"; test "$(stat -c %u:%g:%a "$f")" = 65532:65532:440; done; sha256sum tls.crt ca.crt');
 assert.deepEqual(mounted.split(/\r?\n/).map(row=>row.split(" ")[0]),[hash(Buffer.from(leaf,"base64")),r.caSha256]);
 assert.equal(get("pod").metadata.uid,r.pod);
 return true;
}
function install(name,launcher,save){
 assert.match(name,/^callback-station-c7-[a-f0-9]{16}$/);assert.equal(typeof save,"function");
 guard();
 const data=launcher.tls;
 assert.deepEqual(Object.keys(data).sort(),keys);
 const cert=new X509Certificate(Buffer.from(data["tls.crt"],"base64"));
 const ca=new X509Certificate(launcher.issuer);
 assert.ok(ca.ca&&!cert.ca&&cert.checkIssued(ca)&&cert.verify(ca.publicKey));
 assert.equal(cert.subjectAltName,"DNS:callback-station-enrollment.projectpoutine-v2.internal");
 assert.deepEqual(cert.keyUsage,["1.3.6.1.5.5.7.3.2"]);
 assert.ok(cert.checkPrivateKey(createPrivateKey(Buffer.from(data["tls.key"],"base64"))));
 assert.equal(hash(cert.raw),launcher.clientSha256);
 const r={name:"station-enrollment-launcher-c7-"+name.slice(-16),clientSha256:launcher.clientSha256,caSha256:hash(Buffer.from(data["ca.crt"],"base64"))};
 const metadata={name:r.name,namespace:ns,labels:labels(r.name)};
 const create=(key,resource)=>{
  let id;
  try{id=k(["create","-f","-","-o","jsonpath={.metadata.uid}"],JSON.stringify({...resource,metadata}))}
  catch{throw Error("C8 launcher "+key+" creation failed")}
  assert.match(id,uid);r[key]=id;save({...r});
 };
 isolation(r.name);
 create("policy",{apiVersion:"networking.k8s.io/v1",kind:"NetworkPolicy",spec:deny(r.name)});
 create("secret",{apiVersion:"v1",kind:"Secret",type:"Opaque",immutable:true,data});
 create("pod",{apiVersion:"v1",kind:"Pod",spec:spec(r.name)});
 k(["wait","--for=condition=Ready","pod/"+r.name,"--timeout=45s"]);
 verify(r);
 return r;
}
function remove(r){
 if(!r)return;
 scope(r);
 for(const key of ["pod","secret","policy"]){
  const type=types[key];
  const lookup=()=>k(["get",type,r.name,"--ignore-not-found","-o","jsonpath={.metadata.uid}"]);
  const id=lookup();
  if(!id)continue;
  assert.equal(id,r[key],"refusing unrecorded launcher resource");
  const api=key==="policy"?"/apis/networking.k8s.io/v1":"/api/v1";
  k(["delete","--raw",api+"/namespaces/"+ns+"/"+type+"/"+r.name,"-f","-"],JSON.stringify({apiVersion:"v1",kind:"DeleteOptions",preconditions:{uid:id}}));
  if(lookup())k(["wait","--for=delete",type+"/"+r.name,"--timeout=40s"]);
  assert.equal(lookup(),"");
 }
}
module.exports={install,verify,remove};
