"use strict";
// Installed V2 inventory. No login, tenant content, service mutations or flag values.
const {execFileSync,spawn} = require("node:child_process");
const {resolve} = require("node:path");
const https = require("node:https");
const tls = require("node:tls");
const {createHash} = require("node:crypto");
const context = "k3d-projectpoutine-v2-dev", ns = "projectpoutine-v2";
const base = ["--kubeconfig",resolve(__dirname,"../../bin/projectpoutine-v2/kubeconfig.yaml"),"--context",context,"-n",ns];
const kube = (args,input) => execFileSync("kubectl",[...base,"--request-timeout=15s",...args],
  {input,windowsHide:true,stdio:["pipe","pipe","pipe"],timeout:25000,encoding:"utf8"}).trim();
const tunnels = new Map();
let phase = "context";
function forward(service) {
  const child = spawn("kubectl",[...base,"port-forward","--address","127.0.0.1","service/"+service,":8443"],
    {windowsHide:true,stdio:["ignore","pipe","ignore"]});
  tunnels.set(child,new Promise(done=>child.once("close",done)));
  return new Promise((done,fail)=>{
    const timer = setTimeout(fail,15000);
    const stop = ()=>{clearTimeout(timer);fail()};
    child.once("error",stop).once("close",stop);
    let out = "";
    child.stdout.on("data",chunk=>{
      out += chunk;
      const match = out.match(/Forwarding from 127\.0\.0\.1:(\d+) ->/);
      if(match){clearTimeout(timer);done(Number(match[1]))}
    });
  });
}
function closeAll(){
  for(const child of tunnels.keys()) if(child.exitCode===null && !child.killed) child.kill();
}
process.on("exit",closeAll);
for(const signal of ["SIGINT","SIGTERM"]) process.once(signal,()=>process.exit(1));
function check(port,origin,ca,path,method="GET") {
  const {host,hostname} = new URL(origin);
  const headers = {Host:host};
  if(method==="POST") Object.assign(headers,{Origin:origin,"Content-Type":"application/json","Content-Length":0});
  return new Promise((done,fail)=>{
    const req = https.request({hostname:"127.0.0.1",port,path,headers,method,agent:false,
      ca,rejectUnauthorized:true,servername:hostname==="localhost"?hostname:"",
      checkServerIdentity:(_,cert)=>tls.checkServerIdentity(hostname,cert)},res=>{
        let js="";
        res.setEncoding("utf8").on("error",fail).on("data",chunk=>{
          if(path==="/assets/app.js" && res.statusCode===200){
            js+=chunk;
            if(js.length>4000000) req.destroy(new Error());
          }
        }).on("end",()=>done({status:res.statusCode,js}));
      });
    req.on("error",fail).setTimeout(8000,()=>req.destroy(new Error())).end();
  });
}
// Positive matches identify client code or catalog entries only. Server-only
// fixtures have no reliable UI marker and remain explicitly unassessed.
const markers = {
  "3.36":"callback_booking_previewed","3.37":"/api/agent/position","3.38":"callbackAlert",
  "3.44":"form.elements.zone.value","3.45":"/api/agent/sms/","3.47":"/api/agent/email/",
  "3.55":"/api/agent/tools","3.57":"Reminder shown."
};
const objects = ["v2_identity.position_online","v2_voice.position_due","v2_workflow.alert_rules",
  "v2_voice.callback_requests.booked_for","v2_voice.callback_requests.booking_admitted_at",
  "v2_sms.receipts.thread_root","v2_sms.conflicting_stops","v2_sms.reply_safety",
  "v2_voice.voicemail_assets","v2_history.count_callback_lifecycle","v2_sms.bindings","v2_sms.receipts",
  "v2_identity.lifecycle_deny","v2_identity.lifecycle_events","v2_identity.lifecycle_step",
  "v2_directory.books","v2_directory.data_rows","v2_directory.contacts",
  "v2_voice.monitor_audit","v2_voice.voicemail_returns","v2_voice.recording_grants","v2_voice.media_attempts.survey_result"];
async function inspect(){
  const server = kube(["config","view","--minify","-o","jsonpath={.clusters[0].cluster.server}"]);
  if(server!=="https://127.0.0.1:26472" ||
    kube(["get","namespace",ns,"-o","jsonpath={.metadata.labels.projectpoutine\\.version}"])!=="v2") throw new Error();
  const result={at:new Date().toISOString(),context,server,namespace:ns,deployments:{}};
  phase="public TLS certificate";
  const ca=Buffer.from(kube(["get","secret","platform-tls","-o","jsonpath={.data.tls\\.crt}"]),"base64");
  phase="catalog";
  const found=JSON.parse(kube(["exec","-i","postgres-0","--","psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],`
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout='4s';
WITH inventory AS (
 SELECT n.nspname||'.'||c.relname AS name FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind IN ('r','p')
 UNION SELECT table_schema||'.'||table_name||'.'||column_name FROM information_schema.columns WHERE table_schema IN ('v2_voice','v2_sms')
 UNION SELECT n.nspname||'.'||p.proname FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=p.pronamespace
)
SELECT coalesce(json_agg(name),'[]') FROM inventory WHERE name IN ('${objects.join("','")}');
ROLLBACK;`));
  result.catalogPresence=Object.fromEntries(objects.map(name=>[name,found.includes(name)]));
  for(const [service,origin] of [["platform-system","https://127.0.0.1:28444"],["platform-tenant","https://localhost:28443"]]){
    phase=service+" environment names";
    const names=kube(["get","deployment",service,"-o","jsonpath={.spec.template.spec.containers[*].env[*].name}"]).split(/\s+/);
    const target=result.deployments[service]={origin,explicitFeatureNames:names.filter(n=>/^V2_[A-Z0-9_]+$/.test(n)).sort()};
    target.images=kube(["get","deployment",service,"-o","jsonpath={.spec.template.spec.containers[*].image}"]).split(/\s+/);
    phase=service+" serving pod";
    const get=(...args)=>JSON.parse(kube(["get",...args,"-o","json"]));
    const addresses=get("endpoints",service).subsets.flatMap(s=>s.addresses||[]);
    if(addresses.length!==1 || addresses[0].targetRef.kind!=="Pod")throw new Error();
    const pod=get("pod",addresses[0].targetRef.name);
    const owner=pod.metadata.ownerReferences.find(o=>o.controller);
    if(pod.metadata.uid!==addresses[0].targetRef.uid || owner.kind!=="ReplicaSet" || pod.metadata.deletionTimestamp)throw new Error();
    const rs=get("rs",owner.name);
    const deploy=get("deployment",service);
    if(rs.metadata.uid!==owner.uid || !rs.metadata.ownerReferences.some(o=>o.controller&&o.uid===deploy.metadata.uid) ||
      rs.metadata.annotations["deployment.kubernetes.io/revision"]!==deploy.metadata.annotations["deployment.kubernetes.io/revision"])throw new Error();
    target.servingPod=pod.metadata.uid;
    target.runningImages=pod.status.containerStatuses.map(c=>c.imageID);
    if(target.images.length!==target.runningImages.length || !pod.status.containerStatuses.every(c=>c.ready &&
      target.images.some(image=>image.split("@").pop()===c.imageID.split("@").pop())))throw new Error();
    phase=service+" tunnel";
    const port=await forward(service);
    phase=service+" verified HTTPS";
    target.health=(await check(port,origin,ca,"/healthz")).status;
    if(![200,204].includes(target.health)) throw new Error();
    const tenant=service==="platform-tenant";
    const routes=tenant?["session","admin","supervisor","agent","reporting","quality","admin/workflows/catalog",
      "admin/sms/bindings","agent/email/probe","quality/voicemails","quality/scorecards","agent/voice/callback/reservation",
      "supervisor/media","quality/recordings","agent/voicemail/probe/return"] : ["tenants"];
    const post=tenant?["agent/position","directory/rows","directory/contacts","agent/tools","admin/workflows/preview",
      "reporting/exports","admin/workspaces/probe/remove","agent/email/probe/replies",
      "admin/media-grants","quality/survey-review","agent/recording"]:["system/tenants/probe/lifecycle"];
    target.anonymous={};
    for(const route of [...routes,...post]){
      const method=post.includes(route)?"POST":"GET";
      phase=service+" "+route;
      const status=(await check(port,origin,ca,"/api/"+route,method)).status;
      target.anonymous[method+" /api/"+route]=status;
      const core=["tenants","session","admin","supervisor","agent","reporting","quality"].includes(route);
      if(!(core?[401,403]:[401,403,404,405]).includes(status)) throw new Error();
    }
    if(tenant){
      phase="workspace asset";
      const {js,status}=await check(port,origin,ca,"/assets/app.js");
      if(status!==200 || !js.includes("/api/session")) throw new Error();
      target.jsSHA256=createHash("sha256").update(js).digest("hex");
      target.markers=Object.entries(markers).map(([milestone,text])=>({milestone,text,present:js.includes(text)}));
      target.noDirectMarker=Array.from({length:23},(_,i)=>"3."+(36+i)).filter(id=>!(id in markers));
    }
    const endpoints=get("endpoints",service).subsets.flatMap(s=>s.addresses||[]);
    if(endpoints.length!==1||endpoints[0].targetRef.uid!==target.servingPod)throw new Error();
  }
  return result;
}
(async()=>{
  let result;
  try{result=await inspect()}
  catch{result={failedAt:phase};process.exitCode=1}
  finally{closeAll();await Promise.all(tunnels.values())}
  console.log(JSON.stringify(result,null,2));
})();
