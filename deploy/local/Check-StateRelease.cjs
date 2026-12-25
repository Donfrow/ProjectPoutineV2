"use strict";
// Verify installed V2 identities, credentials-free health and data fences.
// No sign-in, deployment change or live archive attempt.
const {execFileSync}=require("node:child_process");
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {createHash}=require("node:crypto");
const root=path.resolve(__dirname,"../.."),local="bin/projectpoutine-v2/";
const sha=b=>createHash("sha256").update(b).digest("hex");
const read=file=>fs.readFileSync(path.join(root,local,file));
const json=file=>JSON.parse(read(file));
const run=(cmd,args,input)=>execFileSync(cmd,args,{input,encoding:"utf8",cwd:root,timeout:150000,windowsHide:true,stdio:["pipe","pipe","pipe"]}).trim();
const node=(script,...args)=>JSON.parse(run(process.execPath,[script,...args]));
const scope=["--kubeconfig",local+"kubeconfig.yaml","--context","k3d-projectpoutine-v2-dev","-n","projectpoutine-v2"];
const kube=(args,input)=>run("kubectl",[...scope,...args],input);
let phase="release";
const docker=(...args)=>run("docker",["--context","desktop-linux",...args]);
function neighbors(expected,readDocker=docker){
  const rows=readDocker("ps","-a","--no-trunc","--format","{{.Names}} {{.ID}} {{.State}}")
    .split(/\r?\n/).filter(x=>!x.startsWith("k3d-projectpoutine-v2-dev")&&!x.startsWith("ppv2-")).sort();
  const observed=sha(rows.join("\n"));
  assert.equal(observed,"e0132dc078aa2d01835861e8b4a020590657d564b67e28abdbe518196a6ea4ff");
  const id="2bab1469692b5004285cb651ac589213c7751a1bf08972b951f910f8935cae5f";
  const c15="e73d45fcd66b6060d2a8d85d8d2e754ddb4a207d747b38f57a3d2160d98c30d7";
  const c7="42da8adf406bd46fb2024f51711afedf5d9ed7be8d831f75f28b7f53d0cc4649";
  const c6b="268d084db5eed41879589d56a0ba0a520a7eae2973047055aa5bedcf193e974b";
  const previous="765ba79518c2bed9c91ee6d63047818fc0aa31ff16114d95c727fc84340fca48";
  const row="FastLaneFamily "+id+" running";
  assert.deepEqual(rows.filter(r=>r.startsWith("FastLaneFamily ")),[row]);
  // Hash the verified replacement's private network, unbound ports,
  // privilege settings and sorted mount descriptors. Never read its env.
  const detail=readDocker("inspect","--type","container","--format","{{.Id}} {{.Image}} {{.State.Status}} {{.HostConfig.NetworkMode}} {{.HostConfig.Privileged}} {{.HostConfig.PidMode}} {{.HostConfig.IpcMode}} {{.HostConfig.UTSMode}} {{json .HostConfig.PortBindings}} {{json .NetworkSettings.Ports}} {{json .HostConfig.CapAdd}} {{json .HostConfig.Devices}}{{range $k,$v := .NetworkSettings.Networks}} net:{{$k}}{{end}}{{range .Mounts}}{{println}}{{.Type}} {{.Source}} {{.Destination}} {{.RW}}{{end}}","FastLaneFamily");
  const image="sha256:bd069f18cd44b533a68d146364ceff5713b1a1cd5b5bc80f928813b968bb08ab";
  assert.ok(detail.startsWith(id+" "+image+" running "));
  assert.equal(sha(detail.split(/\r?\n/).sort().join("\n")),"0e06654173b29f7eff0260cdf14185ed57924026cee5cd3e9e68abb6d5f42017");
  // December 23 C28. Reconstruct the previous observation changing only these two identities.
  assert.equal(sha(rows.map(r=>r===row?r.replace(id,c15):r).sort().join("\n")),"3211f257479bc57c91d9a4f4010d906b22264c44f14e3858c7e82abaa4cf1455");
  assert.equal(sha(detail.replace(id,c15).replace(image,"sha256:00e516fbc7c3af0ac301f73dc19cd25a4cde67635a6ec1d4cea252495a97e4ea").split(/\r?\n/).sort().join("\n")),"255a50d004241b92863e4277110c43ea4eaf6442904710c39896166bd385943c");
  assert.equal(sha(rows.map(r=>r===row?r.replace(id,c7):r).sort().join("\n")),
    "df1c726c60225c10b36329dc30a521b6ad88682ccfe74ebae39b89810da202bf");
  assert.equal(sha(rows.map(r=>r===row?r.replace(id,c6b):r).sort().join("\n")),
    "5738346d70692846d00749e68574a72052c1ab7cebb60ad36295421df2398974");
  const historical=sha(rows.map(r=>r===row?r.replace(id,previous):r).sort().join("\n"));
  assert.equal(historical,expected);
  return {observed,historical};
}
// Authorized 2026-12-23 test-tenant reset. Pin both archival eras. A missing
// backup, another reset or an arbitrary empty database cannot pass this gate.
const resetFiles=Object.freeze({
  "release-state-391/storage.json":"26116c0b4ba2efe27535649ec848ebaac8a761c32850a0031182687d922701a3",
  "release-state-391/prepared.json":"bffdca19cf4a9462e39d7c0049c4074cdbd1c8bb9161d50f34bd3d9af57e37bc",
  "acceptance-358/baseline.json":"1c75a88fa1ad1aa44ce606c58ffcb3d46d508e09d7cf2a317f17585215f7ae48",
  "acceptance-358/verified.json":"3b9771a02f73c2655fe37762d890a31f83ba56b601e724473302800c416cb105",
  "acceptance-358/before.dump.dpapi":"0bb1628b1eb8747aaf99de05dcb47faacc13c4d17218a8d7b53d752f2bcba23f",
  "ai-reset-20261223/before.dump.dpapi":"37eae2ce81f5a7e64c929eccaa005c25f02aef60457ee6b65bbea2fd57fdfd18"
});
const priorArchive="83|1ec9c8ddc2bda81406d046bd8bbff6034ae2759164f68a02a53fbc0480c58d0d";
const survivor="52635290-5fac-403d-a9ec-3d0fba9ad897";
function resetProof(snapshot,load=read){
  for(const [file,hash] of Object.entries(resetFiles))assert.equal(sha(load(file)),hash,file);
  const [archive,counts,identity]=snapshot.split(/\r?\n/);
  assert.equal(snapshot.split(/\r?\n/).length,3);
  assert.equal(archive,"0|");
  assert.equal(counts,"0|0|0|0|4|0|0|0");
  assert.equal(identity,"7714077369538420775|16384|1|"+survivor+"|t|1|d1de461a5a6e9093803fdbb0e987149f8fa3019fde928836e168bf95b32aec9b");
  return {archive,counts,reset:{priorArchive,tenant:survivor,encryptedBackup:resetFiles["ai-reset-20261223/before.dump.dpapi"]}};
}
function checkReset(sql){
  const store=json("release-state-391/storage.json");
  assert.equal(store.tenant,"c1ace0d8-6e3c-40c4-9f67-b680e0ae6a1e");
  assert.equal(json("acceptance-358/verified.json").archive,priorArchive);
  assert.equal(json("acceptance-358/baseline.json").archive,priorArchive);
  return resetProof(sql(`SET TRANSACTION ISOLATION LEVEL REPEATABLE READ;
    ${fs.readFileSync(path.join(__dirname,"Require-IntakeDrained.sql"),"utf8")}
    SELECT count(*),encode(sha256(convert_to(string_agg(to_jsonb(i)::text,',' ORDER BY tenant_id,id),'UTF8')),'hex') FROM v2_routing.interactions i WHERE state IN ('offered','active','wrap_up','connecting');
    SELECT
    (SELECT count(*) FROM v2_identity.tenants WHERE id='${store.tenant}'),
    (SELECT count(*) FROM v2_identity.sessions WHERE tenant_id='${store.tenant}'),
    (SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained),
    (SELECT count(*) FROM v2_voice.callback_local_deferral_due),
    (SELECT count(*) FROM v2_history.quarantine),
    (SELECT count(*) FROM v2_routing.outbox o WHERE NOT EXISTS (SELECT FROM v2_history.delivery d WHERE (d.tenant_id,d.event_id)=(o.tenant_id,o.id))),
    (SELECT count(*) FROM v2_sms.reply_intents WHERE status='queued'),
    (SELECT count(*) FROM v2_routing.interactions WHERE tenant_id='${store.tenant}');
    SELECT (SELECT system_identifier FROM pg_control_system()),
      (SELECT oid FROM pg_database WHERE datname=current_database() AND datname='poutine_v2'),
      count(*),min(id::text),bool_and(active),
      (SELECT count(*) FROM v2_identity.users WHERE tenant_id='${survivor}' AND id='b5974469-1571-4bd0-b118-6319c648bcca' AND active AND role='admin'),
      (SELECT encode(sha256(convert_to(string_agg(to_jsonb(q)::text,',' ORDER BY to_jsonb(q)::text),'UTF8')),'hex') FROM v2_history.quarantine q)
    FROM v2_identity.tenants`));
}
function inspect(){
  assert.equal(process.argv.length,2);
  const prepared=json("release-state-391/prepared.json"),store=json("release-state-391/storage.json");
  const joint=node(local+"joint-recovery/JointRecovery.cjs","status");
  assert.equal(sha(read("statebackup/statebackup")),prepared.hashes.statebackup);
  assert.match(store.tenant,/^[a-f0-9-]{36}$/);
  phase="host";
  const host=node(path.join(__dirname,"Check-RecoveryHost.cjs"));
  const callbackRelease=fs.existsSync(path.join(root,local,"release-callbacks/accepted.json"))?
    json("release-callbacks/accepted.json"):null;
  const controls=fs.existsSync(path.join(root,local,"release-voice-controls/accepted.json"))?
    json("release-voice-controls/accepted.json"):null;
  if(controls){
    assert.match(controls.id,/^[a-f0-9]{64}$/);
    const stage=json("release-voice-controls/staged-"+controls.id+".json");
    assert.equal(stage.hashes.platform,controls.id);
    assert.equal(stage.prior,callbackRelease.image);
    assert.equal(stage.image,controls.image);
    assert.equal(stage.others,controls.others);
  }
  const topology=require("./FreeSwitchTopology.cjs");
  const u1File="voice-u1/accepted.json";
  const u1=fs.existsSync(path.join(root,local,u1File))?json(u1File):null;
  const c1File="callback-c1/accepted.json";
  const c1=fs.existsSync(path.join(root,local,c1File))?json(c1File):null;
  if(c1){
    assert.ok(u1);
    assert.equal(c1.voice.mode,"upgrade");
    assert.match(c1.image,/^docker\.io\/projectpoutine-v2\/platform@sha256:[a-f0-9]{64}$/);
  }
  const voice=c1?.voice??(u1 && {...u1,stationBase:"0988bd619fbb14f70d20e82e41d27a43a9244bac3c0638c42bf84844c1b2e177"});
  if(u1){
    phase="voice-u1";
    assert.ok(controls);
    const get=(...args)=>JSON.parse(kube(["get",...args,"-o","json"]));
    const pods=get("pods","-l","app.kubernetes.io/name=voice-switch").items;
    assert.equal(pods.length,1);
    const deployment=get("deploy","voice-switch");
    const rs=get("rs",pods[0].metadata.ownerReferences[0].name);
    assert.equal(u1.stationBase,"ab0fd300c5406821d1353cd6990fa937d0ebd2c2214febc8935c10b7a8d5fc70");
    topology.requireU1(topology.comparisonHost(host,voice),controls,voice,deployment,rs,pods[0]);
    topology.requireSystem(get("deploy","platform-system"),get("pods","-l","app.kubernetes.io/name=platform-system").items,get("rs",topology.currentSystem.rs));
  }
  topology.requireStations(topology.comparisonHost(host,voice),require("./StationGeneration.cjs").current(),Date.now(),!!callbackRelease,voice?.stationBase??controls?.stationBase);
  assert.deepEqual(host.statefulSets,prepared.inv.sts);
  assert.equal(host.claims.count,227);
  assert.deepEqual(host.voice,prepared.inv.voice);
  phase="neighbor inventory";
  const inventory=neighbors(prepared.inv.v1);
  phase="endpoints";
  const {deployments,context,catalogPresence}=node(path.join(__dirname,"Check-InstalledFeatures.cjs"));
  const tenant=deployments["platform-tenant"],system=deployments["platform-system"];
  const workload=JSON.parse(kube(["get","deploy","platform-tenant","-o","json"]));
  assert.equal(workload.spec.strategy.type,"Recreate");
  assert.equal(workload.spec.replicas,1);
  const pod=workload.spec.template.spec;
  assert.ok(pod.volumes.some(v=>v.name==="state"&&v.persistentVolumeClaim?.claimName==="platform-state-391"));
  assert.ok(pod.volumes.some(v=>v.name==="config"&&v.secret?.secretName==="platform-state-391"));
  const app=pod.containers.find(c=>c.name==="platform");
  assert.ok(app.volumeMounts.some(v=>v.name==="state"&&v.mountPath==="/state"));
  assert.ok(app.volumeMounts.some(v=>v.name==="config"&&v.mountPath==="/config"&&v.readOnly));
  assert.ok(app.env.some(v=>v.name==="V2_CONNECTOR_STATE"&&v.value==="/state/data"));
  assert.ok(app.env.some(v=>v.name==="V2_CONNECTOR_CONFIG"&&v.value==="/config/connectors.json"));
  if(callbackRelease){
    assert.equal(callbackRelease.image,json("release-callbacks/candidate.json").image);
    assert.ok(app.env.some(v=>v.name==="V2_CALLBACK_ALERTS"&&v.value==="true"));
  }
  const image=c1?.image||controls?.image||callbackRelease?.image||prepared.image;
  if(controls)assert.equal(tenant.servingPod,c1?c1.pod:controls.pod);
  if(c1){
    assert.equal(app.image,image);
    assert.equal(sha(JSON.stringify(workload.spec.template)),c1.templateHash);
  }
  assert.deepEqual(tenant.runningImages,[image]);
  assert.equal(tenant.health,204);
  assert.equal(system.health,204);
  if(u1)assert.equal(system.servingPod,topology.currentSystem.uid);
  assert.deepEqual(system.runningImages,[u1?topology.currentSystem.image:"docker.io/projectpoutine-v2/platform@sha256:5414fdbac33526ee3160ff6639afc79f9d60c918278e1ae53f92de02cb568dc8"]);
  assert.ok(!system.explicitFeatureNames.some(k=>k.startsWith("V2_CONNECTOR_")));
  assert.equal(tenant.anonymous["POST /api/agent/tools"],401);
  for(const name of ["V2_CONNECTOR_CONFIG","V2_CONNECTOR_STATE"])assert.ok(tenant.explicitFeatureNames.includes(name));
  for(const name of ["v2_sms.receipts.thread_root","v2_directory.books","v2_identity.lifecycle_step"])assert.ok(catalogPresence[name]);
  phase="storage";
  const pvc=JSON.parse(kube(["get","pvc","platform-state-391","-o","json"]));
  assert.equal(pvc.metadata.uid,store.claim);
  assert.equal(pvc.status.phase,"Bound");
  const secret=JSON.parse(kube(["get","secret","platform-state-391","-o","json"]));
  assert.equal(secret.metadata.uid,store.secret);
  assert.ok(secret.immutable);
  const raw=Buffer.from(secret.data["connectors.json"],"base64");
  assert.equal(sha(raw),store.config);
  assert.deepEqual(JSON.parse(raw),{version:1,bindings:[],agentToolsTenants:[store.tenant]});
  phase="cleanup";
  const sql=q=>kube(["exec","-i","postgres-0","--","psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],"BEGIN READ ONLY; SET LOCAL statement_timeout='5s';"+q+";ROLLBACK;");
  const {archive,counts,reset}=checkReset(sql);
  phase="inventory recheck";
  assert.deepEqual(neighbors(prepared.inv.v1),inventory);
  assert.deepEqual(node(path.join(__dirname,"Check-RecoveryHost.cjs")),host);
  return {at:new Date().toISOString(),context,host,inventory,archive,counts,reset,jointRelease:joint.current,
    backup:prepared.hashes.statebackup,image,pod:tenant.servingPod,claim:store.claim,
    health:[system.health,tenant.health],providers:0,hostedApproval:false};
}
if(require.main!==module)module.exports={neighbors,resetProof,checkReset};
else try{console.log(JSON.stringify(inspect()))}
catch(e){console.error("State verification failed during",phase,e.stack?.match(/Check-StateRelease\.cjs:\d+/)?.[0]);process.exitCode=1}

