"use strict";
// Run before and after the local recovery drill. Compare stdout byte-for-byte.
// Only identifiers, image references and operational state enter the hashes.
const assert = require("node:assert/strict");
const {execFileSync} = require("node:child_process");
const {createHash} = require("node:crypto");
const path = require("node:path");

const context = "k3d-projectpoutine-v2-dev";
const namespace = "projectpoutine-v2";
const config = path.resolve(__dirname, "../../bin/projectpoutine-v2/kubeconfig.yaml");
const run = (cmd, args) => execFileSync(cmd, args, {
  encoding: "utf8", windowsHide: true, timeout: 30000, maxBuffer: 16 << 20,
  stdio: ["ignore", "pipe", "pipe"]
}).trim();
const kube = (...args) => run("kubectl", ["--kubeconfig", config, "--context", context,
  "-n", namespace, "--request-timeout=15s", ...args]);
function inventory(rows) {
  assert.ok(rows.length > 0);
  const lines = rows.map(row => JSON.stringify(row)).sort();
  return {count: rows.length, sha256: createHash("sha256").update(lines.join("\n")).digest("hex")};
}
function snapshot() {
  assert.equal(kube("config","view","--minify","-o","jsonpath={.clusters[0].cluster.server}"),
    "https://127.0.0.1:26472");
  assert.equal(kube("get","namespace",namespace,"-o","jsonpath={.metadata.labels.projectpoutine\\.version}"),"v2");
  const list = kind => JSON.parse(kube("get",kind,"-o","json")).items.map(item => {
    const m = item.metadata;
    assert.ok(m.uid && m.name && !m.deletionTimestamp && m.namespace === namespace);
    return item;
  });
  const controllers = kind => inventory(list(kind).map(({metadata:m,spec:s,status:t}) => {
    assert.ok(s.replicas > 0 && t.observedGeneration === m.generation);
    for (const n of [t.replicas,t.readyReplicas,t.updatedReplicas,t.availableReplicas]) {
      assert.equal(n,s.replicas);
    }
    if (kind === "sts") assert.equal(t.currentRevision,t.updateRevision);
    return [m.name,m.uid,m.generation,s.replicas];
  }));
  const deployments = controllers("deploy"), statefulSets = controllers("sts");
  const pods = list("pods");
  const containers = [];
  let restarts = 0;
  for (const {metadata:m,spec:s,status:t} of pods) {
    assert.ok(t.phase === "Running" && t.conditions.some(c => c.type === "Ready" && c.status === "True"));
    for (const init of [true,false]) {
      const specs = (init ? s.initContainers : s.containers) || [];
      const statuses = (init ? t.initContainerStatuses : t.containerStatuses) || [];
      assert.equal(statuses.length,specs.length);
      for (const c of specs) {
        const state = statuses.find(x => x.name === c.name);
        assert.ok(init ? state.state.terminated?.exitCode === 0 : state.ready && state.state.running);
        assert.match(c.image,/@sha256:[0-9a-f]{64}$/);
        assert.equal(state.imageID.split("@").pop(),c.image.split("@").pop());
        assert.ok(Number.isSafeInteger(state.restartCount) && state.restartCount >= 0);
        restarts += state.restartCount;
        containers.push([m.name,m.uid,c.name,c.image,state.imageID,state.restartCount]);
      }
    }
  }
  const claims = inventory(list("pvc").map(({metadata:m,spec:s,status:t}) => {
    assert.ok(t.phase === "Bound" && s.volumeName && t.capacity.storage);
    return [m.name,m.uid,s.volumeName,s.storageClassName,t.capacity.storage];
  }));
  const docker = run("docker", ["--context","desktop-linux","ps","-a","--no-trunc",
    "--format","{{.Names}} {{.ID}} {{.State}}"]).split(/\r?\n/);
  assert.ok(docker.some(line => line.startsWith(context+"-server-0 ") && line.endsWith(" running")));
  const otherContainers = inventory(docker.filter(line => !line.startsWith(context+"-")));
  const switches = pods.filter(p => p.metadata.labels["app.kubernetes.io/name"] === "voice-switch");
  assert.equal(switches.length,1);
  const voice = (container,...args) => kube("exec",switches[0].metadata.name,"-c",container,"--",...args);
  const observer = command => voice("voice-observer","/opt/freeswitch/bin/voicewatch",command);
  // Health checks the journal and its writer. Observing denotes an active
  // delivery spool, which must be absent on the idle, disabled host.
  observer("health");
  const {enabled,mediaEnabled,pending,observing} = JSON.parse(observer("delivery-status"));
  assert.equal(enabled,false);
  assert.equal(mediaEnabled,false);
  assert.equal(pending,0);
  assert.equal(observing,false);
  assert.equal(voice("voice-switch","/opt/freeswitch/bin/fs_cli","-n","-x","show channels count","voice-switch"),"0 total.");
  const stations=containers.filter(row=>row[0].startsWith("station-enrollment-launcher-"));
  const base=containers.filter(row=>!row[0].startsWith("station-enrollment-launcher-"));
  const topology=stations.length ? {stationBase:inventory(base).sha256,stationActors:inventory(stations).sha256} : {};
  if(stations.length && switches[0].metadata.uid!=="06cbc713-03ac-4388-9f79-44ecc0579977"){
    // Reconstruct the prior inventory independently of the U1 release receipt.
    // Preserve every actor name, restart count and unrelated image.
    const prior="docker.io/projectpoutine-v2/voice@sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74";
    topology.switchUID=switches[0].metadata.uid;
    const {priorPlatformRow,c1Rows,generation58Rows,generation59Rows,requireSetup}=require("./FreeSwitchTopology.cjs");
    const setup=requireSetup((...args)=>JSON.parse(kube("get",...args,"-o","json")));
    assert.deepEqual(base.filter(row=>row[1]===setup[1]),[setup]);
    topology.setupUID=setup[1];
    const predecessor=base.filter(row=>row[1]!==setup[1]);
    topology.setupGeneration1Base=inventory([...predecessor,require("./FreeSwitchTopology.cjs").setup1Row]).sha256;
    topology.generation61Base=inventory(predecessor).sha256;
    topology.generation59Base=inventory(generation59Rows(predecessor)).sha256;
    topology.generation58Base=inventory(generation58Rows(predecessor)).sha256;
    const historical=c1Rows(predecessor);
    topology.c1StationBase=inventory(historical).sha256;
    topology.priorStationBase=inventory(historical.map(row=>{
      if(row[1]!==topology.switchUID)return priorPlatformRow(row);
      const changed=["voice-switch","voice-observer"].includes(row[2]);
      return ["voice-switch-66c8c596-sq987","06cbc713-03ac-4388-9f79-44ecc0579977",row[2],
        changed?prior:row[3],changed?prior:row[4],row[5]];
    })).sha256;
  }
  return {...topology,deployments,statefulSets,readyPods:pods.length,containers:inventory(containers),restarts,
    claims,otherContainers,voice:{healthy:true,enabled,mediaEnabled,observing,pending,channels:0}};
}
try {
  console.log(JSON.stringify(snapshot()));
} catch (err) {
  // Never print child process output or the objects being compared.
  const line = err.stack?.split("\n").find(s => s.includes("Check-RecoveryHost.cjs:"))?.match(/\.cjs:(\d+)/);
  console.error("Recovery host preflight failed at line " + (line?.[1] || "unknown"));
  process.exitCode = 1;
}
