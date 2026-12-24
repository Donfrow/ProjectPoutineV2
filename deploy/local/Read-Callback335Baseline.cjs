"use strict";
// Local qualification only. Compare two complete snapshots byte-for-byte.
const assert = require("node:assert/strict");
const {execFileSync} = require("node:child_process");
const {createHash} = require("node:crypto");
const path = require("node:path");
const run = (cmd,args,input) => execFileSync(cmd,args,{
  input,encoding:"utf8",windowsHide:true,timeout:30000,maxBuffer:16<<20
}).trim();
const kube = (args,input) => run("kubectl",[
  "--kubeconfig",path.resolve(__dirname,"../../bin/projectpoutine-v2/kubeconfig.yaml"),
  "--context","k3d-projectpoutine-v2-dev","-n","projectpoutine-v2","--request-timeout=15s",...args
],input);
assert.equal(kube(["config","view","--minify","-o","jsonpath={.clusters[0].cluster.server}"]),
  "https://127.0.0.1:26472");
assert.equal(kube(["get","namespace","projectpoutine-v2","-o","jsonpath={.metadata.labels.projectpoutine\\.version}"]),"v2");
const v1 = run("docker",["--context","desktop-linux","ps","-a","--no-trunc",
  "--format","{{.Names}} {{.ID}} {{.State}}"]).split(/\r?\n/)
  .filter(line=>/^(pf-|ccaas-|freeswitch-local |configmap-sync-local )/.test(line)).sort();
assert.equal(v1.length,14);
for(const line of v1) assert.match(line,/^\S+ [a-f0-9]{64} exited$/);

const resources = "deployment,statefulset,pod,pvc,service,configmap,secret,networkpolicy,serviceaccount,role,rolebinding";
const inventory = kube(["get",resources,"--no-headers","-o",
  "custom-columns=KIND:.kind,NAME:.metadata.name,UID:.metadata.uid"])
  .split(/\r?\n/).map(line=>line.trim().replace(/\s+/g," ")).sort();
const protectedInventory = {count:inventory.length,sha256:createHash("sha256").update(inventory.join("\n")).digest("hex")};
const pods = JSON.parse(kube(["get","pods","-o","json"])).items.map(({metadata,spec,status})=>{
  const {name,uid} = metadata;
  assert.ok(!metadata.deletionTimestamp && status.phase==="Running" &&
    status.conditions.some(c=>c.type==="Ready" && c.status==="True"),name);
  const containers = {};
  for(const init of [true,false]){
    const statuses = init ? status.initContainerStatuses : status.containerStatuses;
    for(const c of (init ? spec.initContainers || [] : spec.containers)){
      const s = statuses.find(x=>x.name===c.name);
      assert.ok(init ? s.state.terminated?.exitCode===0 : s.ready && s.state.running,name+"/"+c.name);
      assert.match(c.image,/@sha256:[0-9a-f]{64}$/);
      assert.equal(s.imageID.split("@").pop(),c.image.split("@").pop(),name+"/"+c.name);
      containers[c.name]={image:c.image,imageID:s.imageID,restarts:s.restartCount};
    }
  }
  return {name,uid,ready:true,containers};
}).sort((a,b)=>a.name.localeCompare(b.name));
assert.equal(pods.length,15);
for(const prefix of ["platform-tenant","platform-system","workflow","voice-switch","postgres","redis",
  "jetstream","history-projector","history-relay","callback-deferral","station-enrollment-launcher"]){
  assert.equal(pods.filter(p=>p.name.startsWith(prefix+"-")).length,prefix==="station-enrollment-launcher"?5:1,prefix);
}

// Role sets from Close-Callback333NoAnswerRoute and Get-CallbackStationReceiverRoleScope.
const actors = ["browser_link_runtime","station_service_executor","station_witness","park_witness",
  "recipient_eligibility","physical_custody_witness","physical_custody_transfer",
  "no_answer_station_report","no_answer_recipient_report","no_answer_apply"];
const receivers = ["enrollment_executor_local","browser_link_control","physical_bridge_grant_runtime_local",
  "pickup_native_witness_local","pickup_station_media_local","pickup_recipient_media_local",
  "pickup_physical_runtime_local","physical_park_proof_runtime_local","connected_broker_local",
  "physical_end_worker_local","physical_terminal_report_runtime_local","physical_terminal_wrap_runtime_local"];
const sealed = roles => "(SELECT count(*) FROM pg_authid r WHERE NOT rolcanlogin AND rolpassword IS NULL "+
  "AND NOT EXISTS (SELECT FROM pg_stat_activity a WHERE a.usesysid=r.oid) AND rolname IN ("+
  roles.map(role=>"'v2_callback_"+role+"'").join(",")+"))";
const database = JSON.parse(kube(["exec","-i","postgres-0","--","psql","-XqAtw","-U","v2_bootstrap",
  "-d","poutine_v2","-v","ON_ERROR_STOP=1"],`
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout='4s';
SET LOCAL lock_timeout='250ms';
SET LOCAL jit=off;
SELECT json_build_object(
  'system',(SELECT system_identifier::text FROM pg_control_system()),
  'activeBindings',(SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained),
  'sessions',(SELECT count(*) FROM v2_identity.sessions WHERE expires_at>now()),
  'due',(SELECT count(*) FROM v2_voice.callback_local_deferral_due),
  'quarantine',(SELECT count(*) FROM v2_history.quarantine),
  'undelivered',(SELECT count(*) FROM v2_routing.outbox o LEFT JOIN v2_history.delivery d
    ON (d.tenant_id,d.event_id)=(o.tenant_id,o.id) WHERE d.event_id IS NULL),
  'sealedActors',${sealed(actors)},'sealedReceivers',${sealed(receivers)});
ROLLBACK;`));
assert.deepEqual(database,{system:"7714077369538420775",activeBindings:0,sessions:0,due:0,
  quarantine:4,undelivered:0,sealedActors:10,sealedReceivers:12});
const voicePod = pods.find(p=>p.name.startsWith("voice-switch-")).name;
const voice = (container,...args)=>kube(["exec",voicePod,"-c",container,"--",...args]);
const observer = command=>voice("voice-observer","/opt/freeswitch/bin/voicewatch",command);
observer("health");
const {pending,observing} = JSON.parse(observer("delivery-status"));
assert.equal(pending,0);
assert.equal(observing,true);
assert.match(voice("voice-switch","/opt/freeswitch/bin/fs_cli","-n","-x","show channels count","voice-switch"),/^0 total\.$/);
console.log(JSON.stringify({v1,protectedInventory,pods,database,voice:{healthy:true,pending,observing,channels:0}},null,2));
