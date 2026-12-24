"use strict";
// Never accepts a destination, a DSN or a pre-existing pod.
const {spawnSync,execFileSync}=require("node:child_process");
const {createHash,randomBytes}=require("node:crypto");
const {gzipSync}=require("node:zlib");
const fs=require("node:fs"),os=require("node:os"),path=require("node:path");
const assert=require("node:assert/strict");
const builder=require("./Build-RecoveryKit.cjs");
const namespace="projectpoutine-v2", context="k3d-projectpoutine-v2-dev";
const scope=["--kubeconfig",path.resolve(__dirname,"../../bin/projectpoutine-v2/kubeconfig.yaml"),"--context",context,"-n",namespace,"--request-timeout=150s"];
const image="docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37";
const pod="ppv2-verify-"+randomBytes(6).toString("hex");
const db="ppv2_offer_qa_next";
const sha=b=>createHash("sha256").update(b).digest("hex");
const k=(args,input,retries=2)=>{
  const p=spawnSync("kubectl",[...scope,...args],{windowsHide:true,timeout:170000,input,encoding:"utf8",maxBuffer:8<<20});
  // Retry a failed initial dial only. Never replay an ambiguous command.
  if(retries>0 && !p.stdout && /^error: dial tcp 127\.0\.0\.1:26472: connectex:/.test(p.stderr||"")){
    wait(1000);
    return k(args,input,retries-1);
  }
  if(p.status!==0)throw Error([args[0],p.error?.code,p.stderr?.slice(-1300),p.stdout?.slice(-900)].join(" "));
  return p.stdout.trim();
};
const get=(...args)=>JSON.parse(k(["get",...args,"-o","json"]));
const wait=ms=>Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,ms);
const plan={
 "internal/routing":"CallbackOffersPostgres CallbackNextAlertsPostgres CallbackNextBookingsPostgres CallbackNextPositionPostgres",
 "internal/voice":"CallbackNextBookingVoicePostgres",
 "cmd/callbackalerts":"CallbackNextAlertCLI",
 "internal/sms":"DigitalSMSPostgres",
 "internal/mailbox":"MailboxLoopback CommitAndTLS",
 "internal/whatsapp":"SignedWebhook ReplyAndEarlyReceipts StopAndOwnership ExclusiveWriterAndRouteExpiry ConflictingStopSurvivesExpiry",
 "internal/customapi":"Webhook DurableThrottle CanonicalFields StatusScopeInBothOrders",
 "internal/guardedweb":"PinnedLoopback",
 "internal/protecteddigits":"ProtectedLoopback",
 "internal/interactiontools":"ReportedValues Button FinalLeg SurveyExclusions",
 "internal/recordingevidence":"Owner OwnerTransferAndRevocation AuthorizeExactRecordingAuditIdentity AuthorizeDeniesUnsupportedRolesAndWrongScope AuthorizeTransferPreservesOriginalSegmentScope AuthorizeRechecksSessionConsentAndRetention AuthorizeRequiresAcceptedCurrentAssignmentAndValidIdentity",
 "internal/callmedia":"LoopbackMaskHoldTransferAndOwner MonitorMixRevalidation ConcurrentTerminalFailure MonitorIdentityAndPolicyFences RevokedOwnerLeavesNoPlayback TerminalRechecksLookup IdempotentStopAndInterventionAudit ThreePartyLoopbackRTP",
 "internal/voicemailreturn":"SingleRecipient ExactBridge DispatchLoss",
 "internal/quality":"RecordingReview DisputeAfterPurge",
 "cmd/platform":"CallbackNextBookingAdminHTTP CallbackNextPositionHTTP DigitalSMSHTTP DigitalReportingHTTP MailboxSignedInPostgres ExtendedLifecyclePostgres ExtendedDirectoryHTTP"
};
const volumes=["/tmp","/var/run/postgresql"].map((mountPath,i)=>({mountPath,name:"scratch"+i}));
const labels={"app.kubernetes.io/name":pod,"verification-owner":randomBytes(16).toString("hex")};
const spec={restartPolicy:"Never",activeDeadlineSeconds:900,terminationGracePeriodSeconds:5,
  automountServiceAccountToken:false,enableServiceLinks:false,
  securityContext:{runAsNonRoot:true,runAsUser:999,runAsGroup:999,fsGroup:999,seccompProfile:{type:"RuntimeDefault"}},
  containers:[{name:"verify",image,imagePullPolicy:"Never",command:["sleep","900"],
    securityContext:{allowPrivilegeEscalation:false,readOnlyRootFilesystem:true,capabilities:{drop:["ALL"]}},
    resources:{requests:{cpu:"100m",memory:"128Mi"},limits:{cpu:"2",memory:"1Gi"}},
    env:[{name:"PGHOST",value:"/var/run/postgresql"},{name:"V2_CALLBACK_OFFER_TEST_DSN",value:"host=/var/run/postgresql dbname="+db+" user=postgres sslmode=disable"}],
    volumeMounts:volumes}],
  volumes:volumes.map(({name})=>({name,emptyDir:{medium:"Memory",sizeLimit:"640Mi"}}))
};
function policies(actual){
  const selected=get("networkpolicies").items.filter(({spec:s})=>{
    const selector=s.podSelector;
    assert.ok(!selector.matchExpressions?.length);
    return Object.entries(selector.matchLabels||{}).every(([key,value])=>actual[key]===value);
  });
  assert.equal(selected.length,1);
  const deny=selected[0];
  assert.equal(deny.metadata.name,"default-deny");
  assert.deepEqual(deny.spec.policyTypes.sort(),["Egress","Ingress"]);
  assert.ok(!deny.spec.ingress?.length&&!deny.spec.egress?.length);
}
function preflight(){
  assert.equal(k(["config","view","--minify","-o","jsonpath={.clusters[0].cluster.server}"]),"https://127.0.0.1:26472");
  assert.equal(get("namespace",namespace).metadata.labels["projectpoutine.version"],"v2");
  assert.equal(get("pod","postgres-0").spec.containers[0].image,image);
  policies(labels);
}
const bootstrap="SET client_min_messages=warning; "+["schema_owner","operator","identity","routing","workflow","sms","event_relay","event_projector","ops_reporting","chat","quality","ops_scope","ops_supervisor","directory"].map(role=>"CREATE ROLE v2_"+role+" NOLOGIN;").join("\n")+"\n";
function remove(uid){
  const url="/api/v1/namespaces/"+namespace+"/pods/"+pod;
  if(!k(["get","pod",pod,"--ignore-not-found","-o","name"]))return;
  assert.equal(get("pod",pod).metadata.uid,uid);
  k(["delete","--raw",url,"-f","-"],JSON.stringify({apiVersion:"v1",kind:"DeleteOptions",preconditions:{uid}}));
  for(let i=0;i<30;i++){
    if(!k(["get","pod",pod,"--ignore-not-found","-o","name"]))return;
    wait(500);
  }
  throw Error("Cleanup did not complete: "+pod);
}
function run(dir){
  preflight();
  builder.compileSuite(Object.keys(plan),dir);
  const ddl=builder.schema(false,true);
  let created;
  try{
    created=JSON.parse(k(["create","-f","-","-o","json"],JSON.stringify({apiVersion:"v1",kind:"Pod",metadata:{name:pod,namespace,labels},spec})));
  }catch(e){
    // An API timeout can race a successful creation. Never remove a namesake.
    console.error("Checking interrupted creation",pod);
    const item=k(["get","pod",pod,"--ignore-not-found","-o","json"]);
    if(item){
      const m=JSON.parse(item).metadata;
      if(m.labels?.["verification-owner"]===labels["verification-owner"]) remove(m.uid);
    }
    throw e;
  }
  const uid=created.metadata.uid;
  assert.match(uid,/^[0-9a-f-]{36}$/);
  const record={pod,uid,image,started:new Date().toISOString(),schema:sha(ddl),suites:[]};
  console.log("Created",pod,uid);
  const exec=(args,input)=>k(["exec",...(input===undefined?[]:["-i"]),pod,"-c","verify","--",...args],input);
  try{
    k(["wait","--for=condition=Ready","pod/"+pod,"--timeout=60s"]);
    const live=get("pod",pod);
    assert.equal(live.metadata.uid,uid);
    assert.equal(live.spec.containers.length,1);
    assert.equal(live.status.containerStatuses[0].imageID.split("@").pop(),image.split("@").pop());
    assert.ok(!live.spec.hostNetwork&&!live.spec.hostPID&&!live.spec.hostIPC&&!live.spec.automountServiceAccountToken);
    assert.ok(live.spec.volumes.every(v=>v.emptyDir?.medium==="Memory"));
    policies(live.metadata.labels);
    const pg=get("svc","postgres").spec;
    assert.equal(pg.type,"ClusterIP");
    // The V2 headless service publishes a ready pod address directly.
    const primary=get("pod","postgres-0");
    if(pg.clusterIP==="None")pg.clusterIP=primary.status.podIP;
    assert.match(pg.clusterIP,/^\d+\.\d+\.\d+\.\d+$/);
    assert.equal(pg.ports[0].port,5432);
    assert.ok(get("endpoints","postgres").subsets[0].addresses.some(a=>a.ip===primary.status.podIP && a.targetRef.uid===primary.metadata.uid));
    // TCP handshake only, no authentication packet. The peer is a known ready V2 service.
    const connect="exec 3<>/dev/tcp/"+pg.clusterIP+"/5432";
    const positive=()=>k(["exec","postgres-0","--","timeout","3","bash","-ec",connect]);
    positive();
    record.connection=exec(["bash","-ec",'test "$(id -u)" = 999; test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token; if timeout 3 bash -c "'+connect+'" 2>/tmp/denied; then exit 1; else rc=$?; fi; if test "$rc" = 124; then echo timeout; else grep -Eq "prohibited|unreachable|refused|Permission denied" /tmp/denied; echo denied; fi']);
    positive();
    record.listenerVerified=true;
    console.log("Default-deny policy and rejected V2 service connection verified");
    record.isolation=true;
    exec(["sh","-ec","initdb -D /tmp/pg --auth-local=trust --auth-host=reject --encoding=UTF8 --locale=C >/dev/null; pg_ctl -D /tmp/pg -o \"-c listen_addresses= -k /var/run/postgresql\" -l /tmp/postgres.log -w start; createdb "+db]);
    const sql=text=>exec(["psql","-XqAt","-v","ON_ERROR_STOP=1","-d",db],text);
    assert.equal(sql("SELECT current_setting('listen_addresses')='' AND current_setting('data_directory')='/tmp/pg'"),"t");
    sql("BEGIN;"+bootstrap+ddl+"\nCOMMIT;");
    for(const [pkg,names] of Object.entries(plan)){
      const file=path.basename(pkg), data=fs.readFileSync(path.join(dir,file+".test")),sum=sha(data);
      assert.match(file,/^[a-z]+$/);
      const remote="/tmp/"+file;
      assert.equal(exec(["sh","-ec","gzip -dc >"+remote+"; chmod 700 "+remote+"; sha256sum "+remote],gzipSync(data,{level:1})).split(" ")[0],sum);
      const tests=names.split(" ").map(n=>"Test"+n);
      const log=exec([remote,"-test.timeout=100s","-test.v","-test.run=^("+tests.join("|")+")$"]);
      assert.ok(!log.includes("--- SKIP")&&!log.includes("--- FAIL"));
      for(const name of tests)assert.ok(log.includes("--- PASS: "+name+" ("),name);
      record.suites.push({pkg,sum,tests});
      console.log("PASS",pkg,tests.length);
    }
    const output=execFileSync(process.execPath,[path.join(__dirname,"Test-ReleaseRoles.cjs"),"--canary",pod,uid],{windowsHide:true,timeout:150000,encoding:"utf8",stdio:["ignore","pipe","inherit"]});
    console.log(output);
    record.browser=output.trim().split(/\r?\n/).filter(l=>l.startsWith("PASS "));
    assert.equal(record.browser.filter(l=>l.includes("390px keyboard")).length,6);
    assert.ok(record.browser.some(l=>l.includes("reference save")));
    exec(["pg_ctl","-D","/tmp/pg","-m","fast","-w","stop"]);
    assert.equal(get("pod",pod).status.containerStatuses[0].restartCount,0);
  }finally{
    remove(uid);
    console.log("Removed",pod);
  }
  record.cleaned=true;
  record.finished=new Date().toISOString();
  console.log("CANARY "+JSON.stringify(record));
}
const dir=fs.mkdtempSync(path.join(os.tmpdir(),"v2-verify-"));
try{run(dir)}finally{fs.rmSync(dir,{recursive:true,force:true})}
