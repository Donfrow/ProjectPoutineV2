"use strict";
// Verify the 10 serving pods separately from the five dormant station actors.
// The original digest includes names, UIDs, all init/runtime images and restart counts.
const assert=require("node:assert/strict");
const {createHash}=require("node:crypto");
const names=[7,8,9,10,11].map(n=>"station-enrollment-launcher-333dec16"+String(n).padStart(2,"0"));
const prefix="docker.io/projectpoutine-v2/voice@sha256:";
const publisher=prefix+"fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec";
const actor=prefix+"eb991593f926b46f7ac9d18975d4c259587dc94ce4b392a7ab83720bfe2ee626";
const original="e8339ec208d7f7bcc686f9512abf2f8c3efc81f3d35d07d67d914e86590fb801";
function requireStations(host,receipt,now=Date.now(),callbacks=false,controlsBase){
  const setup=host.setupUID===setupUID;
  if(controlsBase!==undefined)assert.ok(setup);
  assert.equal(host.readyPods,setup?16:15);
  assert.equal(host.containers.count,setup?58:57);
  if(receipt.mode==="Recover"){
    assert.deepEqual(receipt,require("./StationGeneration.cjs").current());
    assert.equal(receipt.voiceUID,host.switchUID);
  }else{
    assert.equal(receipt.mode,"Restore");
    assert.equal(receipt.voiceUID,"06cbc713-03ac-4388-9f79-44ecc0579977");
  }
  assert.deepEqual(receipt.stations.map(x=>x.name),names);
  const rows=new Set();
  let seen=new Set();
  for(const name of names){
    const {launcherUID:uid,expires,scope}=receipt.stations.find(s=>s.name===name);
    assert.equal(scope,name.slice(-10));
    assert.match(uid,/^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/);
    assert.ok(!seen.has(uid)&&Date.parse(expires)>now,"station identity or expiry");
    seen.add(uid);
    for(const [container,image] of [["prepare",publisher],["station-enrollment",actor],["station-plan-publisher",publisher]]){
      rows.add(JSON.stringify([name,uid,container,image,image,0]));
    }
  }
  // Replacing only platform-tenant-6d9644d4c8-c8wlv with
  // platform-tenant-685fb469b-6x5fq. The remaining 41 rows are unchanged.
  if(controlsBase!==undefined)assert.match(controlsBase,/^[a-f0-9]{64}$/);
  assert.equal(host.stationBase,controlsBase??(callbacks?"3c2f1f6de838525c28f173c4ea3eb21c6ebba0748f0c28f173e28850aecc4570":original));
  const digest=createHash("sha256").update([...rows].sort().join("\n")).digest("hex");
  assert.equal(host.stationActors,digest);
}
function requireU1(host,controls,u1,deployment,rs,pod){
  const old=prefix+"3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74";
  const uuid=/^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
  assert.match(controls.stationBase,/^[0-9a-f]{64}$/);
  assert.equal(host.priorStationBase,controls.stationBase);
  assert.equal(host.stationBase,u1.stationBase);
  assert.ok(["upgrade","rollback"].includes(u1.mode));
  assert.match(u1.image,/^docker\.io\/projectpoutine-v2\/voice@sha256:[a-f0-9]{64}$/);
  assert.equal(u1.image===old,u1.mode==="rollback");
  assert.match(u1.config,/^[a-z0-9][a-z0-9.-]{0,252}$/);
  assert.match(u1.pod,uuid);
  assert.match(u1.rs,uuid);
  assert.notEqual(u1.pod,"06cbc713-03ac-4388-9f79-44ecc0579977");
  assert.equal(host.switchUID,u1.pod);
  assert.equal(pod.metadata.uid,u1.pod);
  assert.equal(rs.metadata.uid,u1.rs);
  assert.equal(deployment.metadata.uid,"4a0a8333-d8c8-4ca5-8475-36fb6679e559");
  for(const [child,parent] of [[pod,rs],[rs,deployment]]){
    assert.ok(!child.metadata.deletionTimestamp);
    assert.equal(child.metadata.ownerReferences.length,1);
    const owner=child.metadata.ownerReferences[0];
    assert.ok(owner.controller && owner.uid===parent.metadata.uid && owner.name===parent.metadata.name);
  }
  assert.equal(createHash("sha256").update(JSON.stringify(deployment.spec.template)).digest("hex"),u1.templateHash);
  for(const spec of [deployment.spec.template.spec,pod.spec]){
    assert.equal(spec.containers.length,27);
    assert.equal(spec.initContainers.length,6);
    assert.equal(spec.volumes.find(v=>v.name==="config")?.configMap?.name,u1.config);
    for(const name of ["voice-switch","voice-observer"])assert.ok(spec.containers.some(c=>c.name===name));
    for(const c of [...spec.containers,...spec.initContainers]){
      assert.equal(c.image,["voice-switch","voice-observer"].includes(c.name)?u1.image:old);
    }
  }
}
const platform="docker.io/projectpoutine-v2/platform@sha256:";
const system56={
  name:"platform-system-76d665df54-hp6hj",uid:"60917e74-bcf3-4945-8a8f-3800fa9e9775",
  image:platform+"11af6da516c85c9050476b7c4f89243633327273d7d193748a35cea9bab3fed6"
};
const system58=Object.freeze({
 name:"platform-system-6774dc5f47-7fffz",uid:"48464e3d-55cf-412c-9084-a6b8c66302c7",
 image:platform+"7e20d2652520c498a9e2a3d81047b7bbdbd4bbb94803005ad4020cc0fc91923e",
 rs:"platform-system-6774dc5f47",rsUID:"f4ac4b77-755b-4b7c-a9ef-ced6ea0d3f50"
});
const system59=Object.freeze({
 name:"platform-system-7cbbc896c8-lbctl",uid:"138196fd-ba1a-4c7d-8e86-971ba3b3b0e5",
 image:platform+"8d4a7ed26ea996b36a63fe77aae77a78c10ce8fdbe2f039593ec0634974db390",
 rs:"platform-system-7cbbc896c8",rsUID:"6f722aaa-718c-43a4-b6f9-7a02f8a54642"
});
const currentSystem=Object.freeze({
 name:"platform-system-6f6489ff46-242xs",uid:"f800f35d-f5a7-43c4-9e65-e5ff3b75abe0",
 image:platform+"d87b60efa0a27c17c4eb6c80768a55bb6b745b616933a691632c5137f485286d",
 rs:"platform-system-6f6489ff46",rsUID:"8b076d67-2cf1-4bd3-85dd-33199a67dcff"
});
function projectSystem(rows,target){
 const matches=rows.filter(r=>r[0].startsWith("platform-system-"));
 assert.equal(matches.length,1);
 const s=currentSystem;
 assert.deepEqual(matches[0],[s.name,s.uid,"platform",s.image,s.image,0]);
 return rows.map(r=>r!==matches[0]?r:[target.name,target.uid,r[2],target.image,target.image,r[5]]);
}
const c1Rows=rows=>projectSystem(rows,system56);
const generation58Rows=rows=>projectSystem(rows,system58);
const generation59Rows=rows=>projectSystem(rows,system59);
function comparisonHost(host,voice){
 if(voice?.stationBase==="4c12cd32cd9004a12d124f575243f413c9f0c36568f0c4c7849c2b75788ade8e"){
   assert.equal(host.stationBase,"5ae02fbcfc443727a4fd5da5e34b4b8ab9a3a3eb40db22ef2b9a1a20e3931693");
   assert.equal(host.setupUID,setupUID);
   assert.equal(host.setupGeneration1Base,voice.stationBase);
   return {...host,stationBase:host.setupGeneration1Base};
 }
 if(voice?.stationBase!=="beb3868f792bfaf3e7843832e814ed07a073d5a66eeae58d0ecb51c7d2cfaf13")return host;
 assert.equal(host.stationBase,"c40d11d31276862d43420000dd4e1f526677b30442deb6155240512bc6986e1c");
 assert.equal(host.generation61Base,"206365832dd827fc90aa553521f90b92faf272ba2cf6037e99a60d4fbd0f7743");
 assert.equal(host.generation59Base,"b2623edcb7493fd16b7067cd48e1f1453753bc5f28360eb7b8876bc22f127481");
 assert.equal(host.generation58Base,"88a33e4baa2accb91074a3c7822b3106eca7f92f3207767800ebc65086dd1ce3");
 assert.equal(host.c1StationBase,voice.stationBase);
 return {...host,stationBase:host.c1StationBase};
}
// Keep the observed stationBase intact. Only the historical comparison
// projects the two platform rows back to their commissioned predecessors.
function priorPlatformRow(row){
  const [name,uid,container,image,imageID,restarts]=row;
  if(container!=="platform")return row;
  if(name===system56.name){
    assert.equal(uid,system56.uid);
    assert.equal(image,system56.image);
    assert.equal(imageID,system56.image);
    const old=platform+"5414fdbac33526ee3160ff6639afc79f9d60c918278e1ae53f92de02cb568dc8";
    return ["platform-system-74fcfd48d-rg4hv","2d109d83-4aa6-4500-a74c-dac78d3147ee",container,old,old,restarts];
  }
  if(/^platform-tenant-[a-z0-9]+-[a-z0-9]+$/.test(name)){
    assert.equal(image,imageID);
    assert.match(image,/^docker\.io\/projectpoutine-v2\/platform@sha256:[a-f0-9]{64}$/);
    const old=platform+"faaf1891acafcb2c872525b3eb7a3d840ec54c06693e258c2ad0253c2ac05954";
    return ["platform-tenant-65877fb4c9-5qdwl","92b08335-665c-4f9b-82c6-ebd9580a0cbe",container,old,old,restarts];
  }
  return row;
}
function requireSystem(d,pods,rs){
  assert.equal(d.metadata.uid,"08f60891-6424-46ef-ad8e-4c5bdfed6920");
  assert.equal(d.metadata.generation,61);
  assert.equal(d.status.observedGeneration,61);
  assert.equal(d.metadata.name,"platform-system");
  assert.equal(rs.metadata.name,currentSystem.rs);
  assert.equal(rs.metadata.uid,currentSystem.rsUID);
  assert.equal(pods.length,1);
  for(const [parent,child] of [[d,rs],[rs,pods[0]]]){
    assert.ok(!parent.metadata.deletionTimestamp&&!child.metadata.deletionTimestamp);
    assert.equal(parent.spec.replicas,1);
    assert.equal(parent.status.readyReplicas,1);
    assert.equal(parent.status.replicas,1);
    assert.equal(child.metadata.ownerReferences.length,1);
    const owner=child.metadata.ownerReferences[0];
    assert.ok(owner.controller&&owner.uid===parent.metadata.uid&&owner.name===parent.metadata.name);
  }
  const digest=t=>createHash("sha256").update(JSON.stringify(t)).digest("hex");
  assert.equal(digest(d.spec.template),"9b7c06c4c8002c125d427975e14b609fd3e9193ac7f41e8c676a8d80fe64fab9");
  assert.equal(digest(rs.spec.template),"fd1a31a9b7d7ca08d8a1f46a1ba3ba48567fbaf4c4baa6bbf03eaa66f87f1f62");
  for(const owner of [d,rs]){
    const template=structuredClone(owner.spec.template);
    if(owner===rs)delete template.metadata.labels["pod-template-hash"];
    template.spec.containers.find(c=>c.name==="platform").image=system59.image;
    assert.equal(digest(template),"0a7159b0d241590a110a54ea1e97b549f490f06d6d340ca62ade8f2e0041622e");
  }
  assert.equal(d.spec.template.spec.containers.find(c=>c.name==="platform")?.image,currentSystem.image);
  const status=pods[0].status.containerStatuses;
  assert.equal(status.length,1);
  assert.ok(status[0].ready&&status[0].restartCount===0);
  assert.equal(pods[0].spec.containers.find(c=>c.name==="platform")?.image,currentSystem.image);
  assert.equal(pods[0].metadata.name,currentSystem.name);
  assert.equal(pods[0].metadata.uid,currentSystem.uid);
  assert.equal(pods[0].status.containerStatuses.find(c=>c.name==="platform")?.imageID,currentSystem.image);
}
const setupUID="0f891929-22d9-47b7-bc6c-157a49b78b8c";
const setup1Image="docker.io/projectpoutine-v2/tenantadmin@sha256:3912b85669184acc3e0cb27408fffdbed852dfe2fe68a1dbb22ed34394c19bd4";
const setup1Row=Object.freeze(["tenant-admin-setup-56d585fb54-8p82c","4e99c456-a758-412b-a7e2-8bdfc90e0bf3","setup",setup1Image,setup1Image,0]);
function requireSetup(get){
 const name="tenant-admin-setup", label="app.kubernetes.io/name", namespace="projectpoutine-v2";
 const d=get("deploy",name),rs=get("rs",name+"-866bc4b966");
 const pods=get("pods","-l",label+"="+name).items;
 assert.equal(pods.length,1);
 const p=pods[0],svc=get("service","platform-setup");
 const image="docker.io/projectpoutine-v2/tenantadmin@sha256:36d6de3187d602773f214854644d7408f6f46ce66bdb8778dda684a1e3d09ffc";
 for(const [obj,id,uid,hash] of [
   [d,name,"ad334ee5-6901-4652-8fe6-bd67b198d3e8","352177889f376ef9f355093ce5f42f617aa88f598654b0ae6cebaecf174300f6"],
   [rs,name+"-866bc4b966","f546d983-b9ab-4faf-87f3-a2db57d45195","41592ffc69dabcdf06d30fa7bae69182103012e083ca3b62081e53a0d61779ba"],
   [p,name+"-866bc4b966-w4c2b",setupUID,"00600f7ac755a34a2725eae80fd0a33f59f2f2b7603f004bc5a70d0fb7bc582f"],
   [svc,"platform-setup","6fb3795e-8fcb-49f0-89b8-7c413faeef59","573d123455299c96f91b00e3eb65353f4a3035a8c51f357ede4c2d7c05ed967d"]
 ]){
   assert.equal(obj.metadata.namespace,namespace);
   assert.equal(obj.metadata.name,id);
   assert.equal(obj.metadata.uid,uid);
   assert.ok(!obj.metadata.deletionTimestamp);
   // Includes the complete selector, template, environment references and service exposure.
   assert.equal(createHash("sha256").update(JSON.stringify(obj.spec)).digest("hex"),hash);
   if(obj!==svc){
     assert.equal(obj.metadata.generation,obj===d?3:1);
     assert.equal(obj.status.observedGeneration,obj===d?3:1);
   }
 }
 for(const owner of [d,rs]){
   assert.equal(owner.status.readyReplicas,1);
   assert.equal(owner.status.replicas,1);
   const prior=structuredClone(owner.spec);
   prior.template.spec.containers[0].image=setup1Image;
   if(owner===rs){
     prior.template.metadata.labels["pod-template-hash"]="56d585fb54";
     prior.selector.matchLabels["pod-template-hash"]="56d585fb54";
   }
   assert.equal(createHash("sha256").update(JSON.stringify(prior)).digest("hex"),owner===d?
     "72e636d0a66b60ecb1a881c05cdf74e9f2bbd322e72b16af06d271737f5fb7b6":
     "0d674a5b4d687c1968f21980a4c46a5994f03d68757fa4bfb9cbb7923c42717c");
 }
 assert.equal(p.metadata.labels[label],name);
 assert.equal(p.status.containerStatuses.length,1);
 const c=p.status.containerStatuses[0];
 assert.ok(c.name==="setup"&&c.imageID===image&&c.ready&&c.state.running&&c.restartCount===0);
 const slices=get("endpointslices","-l","kubernetes.io/service-name=platform-setup").items;
 assert.equal(slices.length,1);
 const slice=slices[0];
 for(const [parent,child] of [[d,rs],[rs,p],[svc,slice]]){
   assert.equal(child.metadata.namespace,namespace);
   assert.ok(!child.metadata.deletionTimestamp);
   assert.equal(child.metadata.ownerReferences.length,1);
   const owner=child.metadata.ownerReferences[0];
   assert.ok(owner.controller&&owner.uid===parent.metadata.uid&&owner.name===parent.metadata.name);
 }
 assert.equal(slice.ports.length,1);
 assert.equal(slice.ports[0].port,8443);
 assert.equal(slice.endpoints.length,1);
 const ep=slice.endpoints[0];
 assert.ok(ep.conditions.ready&&ep.targetRef.uid===setupUID&&ep.targetRef.name===p.metadata.name&&ep.targetRef.namespace===namespace);
 assert.deepEqual(ep.addresses,[p.status.podIP]);
 return [p.metadata.name,setupUID,"setup",image,image,0];
}
module.exports={requireStations,requireU1,names,original,priorPlatformRow,requireSystem,currentSystem,c1Rows,generation58Rows,generation59Rows,comparisonHost,requireSetup,setup1Row};
