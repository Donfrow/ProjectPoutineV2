"use strict";
// Installed V2 acceptance. Only a new, uniquely scoped synthetic tenant is mutated.
const {execFileSync,spawn} = require("node:child_process");
const {resolve} = require("node:path");
const https = require("node:https");
const tls = require("node:tls");
const {randomUUID} = require("node:crypto");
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

const {randomBytes, createHmac} = require("node:crypto");
const fs = require("node:fs");
const journal = resolve(__dirname,"../../bin/acceptance-tenant.json");
const deployState=process.argv[2]==="--deploy-state";
const workspaces=process.argv[2]==="--workspaces";
const callbackC1=process.argv[2]==="--callback-c1";
const voiceControls=process.argv[2]==="--voice-controls"||callbackC1;
const callbacks=process.argv[2]==="--callbacks"||voiceControls;
if(process.argv.length!==(deployState||callbacks||workspaces?3:2))throw Error("Unexpected acceptance arguments");
const slug = "qa-"+randomBytes(10).toString("hex");
const password = randomBytes(32).toString("base64url");
const emails = Object.fromEntries(["admin","agent","supervisor","quality","reporting"].map(r=>[r,r+"@"+slug+".invalid"]));
const cookies={}, users={};
let tenantPort, systemPort, tenantID, operator, ca, interrupted=false;
let revision=0, draining=false, mayHaveWork=false;
const sleep = ms=>new Promise(done=>setTimeout(done,ms));
const requireOK = value=>{if(!value) throw new Error("Check failed")};
const valid = id=>typeof id==="string" && /^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(id);
const hits=[];
function pass(name){hits.push(name);console.log("PASS "+name)}
for(const signal of ["SIGINT","SIGTERM"]) process.on(signal,()=>{interrupted=true});
function record(state){
  fs.writeFileSync(journal,JSON.stringify({slug,id:tenantID||null,state,revision})+"\n",{mode:0o600});
}
async function request(role,path,value,status=200,extra={},workspace=""){
  if(interrupted&&!draining) throw new Error("Interrupted");
  const sys=role==="operator"||role==="anonymousSystem";
  if(workspace)requireOK(workspaces&&!sys&&["admin","reporting","agent","supervisor"].includes(workspace));
  const port=workspace?28445:sys?systemPort:tenantPort;
  const hostname=workspace?slug+"."+workspace+".localhost":sys?"127.0.0.1":"localhost";
  const host=workspace?hostname+":28445":sys?"127.0.0.1:28444":"localhost:28443";
  const post=value!==undefined, raw=post?JSON.stringify(value):"";
  const headers={Host:host,...extra};
  if(post)Object.assign(headers,{Origin:"https://"+host,"Content-Type":"application/json","Content-Length":Buffer.byteLength(raw)});
  if(role==="operator")headers.Authorization="Bearer "+operator;
  if(cookies[role])headers.Cookie=cookies[role];
  return new Promise((done,fail)=>{
    const req=https.request({hostname:"127.0.0.1",port,headers,method:post?(path==="/api/admin/callback-policy"?"PUT":"POST"):"GET",path,
      agent:false,ca:workspace?fs.readFileSync(resolve(__dirname,"../../bin/projectpoutine-v2/portal/tls.crt")):ca,rejectUnauthorized:true,servername:sys?"":hostname,
      checkServerIdentity:(_,cert)=>tls.checkServerIdentity(hostname,cert)},res=>{
      let text="";
      res.setEncoding("utf8").on("error",fail).on("data",chunk=>{
        text+=chunk;if(text.length>2<<20)req.destroy(new Error("Oversize"));
      }).on("end",()=>{
        if(![status].flat().includes(res.statusCode)){
          console.error("Unexpected HTTP",role,path.split("?")[0].replace(/[a-f0-9-]{32,}/g,"<id>"),res.statusCode);
          fail(new Error("HTTP mismatch"));return;
        }
        try{
          const csv=/^text\/csv/.test(res.headers["content-type"]||"");
          done({code:res.statusCode,body:csv?text:text&&/^application\/json/.test(res.headers["content-type"]||"")?JSON.parse(text):null,headers:res.headers});
        }catch{fail(new Error("Invalid response"))}
      });
    });
    req.on("error",fail).setTimeout(14000,()=>req.destroy(new Error("Timeout"))).end(raw);
  });
}
async function api(...args){return (await request(...args)).body}
async function login(role){
  const {body,headers}=await request("guest","/api/login",{tenant:slug,email:emails[role],password});
  const cookie=headers["set-cookie"][0].split("; ");
  requireOK(body.tenantId===tenantID&&body.tenantSlug===slug&&body.email===emails[role]&&body.role===role&&valid(body.userId));
  requireOK(cookie[0].startsWith("__Host-poutinev2="+tenantID+".")&&["Secure","HttpOnly","SameSite=Strict","Path=/"].every(k=>cookie.includes(k)));
  cookies[role]=cookie[0];users[role]=body.userId;
  requireOK((await api(role,"/api/session")).role===role);
}
async function next(){
  for(let i=0;i<60;i++){
    const snap=await api("agent","/api/agent/next",{});
    if(snap.work)return snap.work;
    await sleep(500);
  }
  throw new Error("Missing work");
}
async function step(work,action){
  return (await api("agent","/api/agent/"+action,{id:work.id,revision:work.revision})).work;
}
async function finish(work){
  if(work.state==="offered")work=await step(work,"accept");
  if(work.state==="active")work=await step(work,"wrap");
  requireOK(work.state==="wrap_up");
  requireOK(!await step(work,"complete"));
}
async function replaceTenant(action){
  phase="state "+action;
  if(action==="restart"){
    // Let the current assignment reach history before the restart guard.
    for(let n=0;n<40;n++){
      const backlog=kube(["exec","-i","postgres-0","--","psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],
        `SELECT (SELECT count(*) FROM v2_routing.outbox o WHERE NOT EXISTS
          (SELECT FROM v2_history.delivery d WHERE (d.tenant_id,d.event_id)=(o.tenant_id,o.id)))
          + (SELECT count(*) FROM v2_routing.intake_outbox WHERE delivered_at IS NULL OR
            (history_required AND history_sequence IS NULL))`);
      if(backlog==="0")break;
      requireOK(n<39);
      await sleep(500);
    }
  }
  const command=resolve(__dirname,"Release-State.cjs");
  try{
    execFileSync(process.execPath,[command,action,...(action==="deploy"?[tenantID]:[])],
      {windowsHide:true,timeout:600000,stdio:["ignore","inherit","inherit"]});
  } finally {
    // The service forward pins the original pod. Rebind even on rollback
    // so that cleanup can drain the synthetic interaction.
    tenantPort=await forward("platform-tenant");
  }
  await request("guest","/healthz",undefined,204);
  await request("anonymousSystem","/healthz",undefined,204);
  await request("guest","/api/agent/tools",{},401);
  await request("anonymousSystem","/api/agent/tools",{},404);
}
async function exerciseState(work){
  phase="state ownership";
  const endpoint="/api/agent/tools";
  const base={id:work.id,revision:work.revision};
  const save={...base,action:"save",expected:0,value:"Local reference"};
  const remind={...base,action:"remind",request:randomUUID()};
  const call=(q,status=200)=>api("agent",endpoint,q,status);
  await request("admin",endpoint,save,403);
  await call({...save,revision:work.revision-1},409);
  await call({...save,id:randomUUID()},409);
  const first=await call(save);
  requireOK(first.field.Text===save.value&&first.field.Sequence===1);
  const pressed=await call(remind);
  requireOK(pressed.banners.length===1 && pressed.banners[0].Message);
  await replaceTenant("restart");
  phase="state replay";
  requireOK((await api("agent","/api/session")).userId===users.agent);
  const read=await call({...base,action:"read"});
  requireOK(read.field.Text===save.value && read.field.Sequence===1);
  requireOK(JSON.stringify(read.banners)===JSON.stringify(pressed.banners));
  requireOK(JSON.stringify((await call(remind)).banners)===JSON.stringify(pressed.banners));
  await call({...save,value:"stale update"},409);
  requireOK((await call(save)).field.Sequence===1);
  const clear=await call({...base,action:"clear",expected:1});
  requireOK(clear.field.Cleared&&clear.field.Sequence===2);
  pass("3.91 and 3.92 persisted reference, reminder deadline and revision checks across tenant replacement");
}
async function drain(){
  for(let i=0;i<5;i++){
    const rows=(await api("admin","/api/admin")).interactions.filter(w=>w.state!=="completed");
    if(!rows.length)return;
    requireOK(rows.length<=3);
    await api("agent","/api/agent/availability",{available:true});
    await finish(await next());
  }
  throw new Error("Drain failed");
}
let c1Binding;
async function cleanup(){
  draining=true;
  if(!tenantID)return;
  if(mayHaveWork){
    try{await drain()}catch{console.error("Drain incomplete; checking suspension fence")}
  }
  const path="/api/system/tenants/"+tenantID+"/lifecycle";
  let result=await request("operator",path,{action:"suspend",expected:revision},[200,409]);
  if(result.code===409&&callbackC1&&c1Binding){
    require("./CallbackC1Trial.cjs").seal(c1Binding);
    await request("admin","/api/session",undefined,401);
    await request("guest","/api/login",{tenant:slug,email:emails.admin,password},401);
    pass("C1 suspension refused for retained work, five test identities disabled, sessions purged and login denied");
    return;
  }
  // The only possible extra revision is a lost acknowledgment of workspace removal.
  if(result.code===409&&revision===0){
    result=await request("operator",path,{action:"suspend",expected:1});
  }
  requireOK(result.code===200&&[1,2].includes(result.body.revision));
  revision=result.body.revision;
  record("suspended");
  const purge=await api("operator",path,{action:"purge_sessions",expected:revision});
  requireOK(purge.revision===revision+1&&purge.removed<100);
  revision=purge.revision;
  record("disabled");
  if(cookies.admin)await request("admin","/api/session",undefined,401);
  await request("guest","/api/login",{tenant:slug,email:emails.admin,password},401);
  pass("3.50 suspended synthetic tenant and verified session and login denial");
}
async function directory(agent){
  phase="directory";
  const rows=(role,value,status)=>api(role,"/api/directory/rows",value,status);
  const book=(await rows("admin",{action:"createBook",name:"Acceptance rows"})).id;
  requireOK(valid(book));
  const list={action:"list",book};
  await rows("agent",list,404);
  await rows("admin",{action:"grant",book,person:agent,segment:"Gold",edit:true});
  const row={action:"save",book,segment:"Gold",phone:"+1 (23)-4",note:"Restricted",units:5,active:true};
  await rows("admin",row);
  await rows("admin",{...row,phone:"1234"},409);
  await rows("admin",{...row,phone:"456",segment:"gold"});
  const view=await rows("agent",list);
  requireOK(view.total===1&&view.entries[0].note==null&&view.entries[0].units===5);
  pass("3.52 typed rows, normalization, rule and note masking");
  const contact=(role,value,status)=>api(role,"/api/directory/contacts",value,status);
  const contacts=(await contact("admin",{action:"createBook",name:"Acceptance directory"})).id;
  const data={action:"save",scope:"directory",book:contacts,name:"100% Lab",phone:"+123"};
  await contact("admin",data);
  await contact("admin",{action:"grant",book:contacts,person:agent});
  await contact("agent",data,404);
  requireOK((await contact("agent",{action:"list",book:contacts,scope:"directory",search:"%"})).total===1);
  pass("3.54 directory permissions and scoped search");
}
async function booking(queueId){
  phase="booking";
  const graph={channel:"voice",role:"standard",nodes:[
    {id:"start",kind:"start",exits:{next:"set"}},
    {id:"set",kind:"setVariable",config:{variable:"book",value:"2099-01-01T01:00:00+01:00"},exits:{next:"menu"}},
    {id:"menu",kind:"menu",config:{digit:"1"},exits:{"digit:1":"book",noInput:"wait",error:"wait"}},
    {id:"book",kind:"callback",config:{queueId,callAtVariable:"book"},exits:{failure:"wait"}},
    {id:"wait",kind:"enqueue",config:{queueId}}
  ]};
  const preview=await api("admin","/api/admin/workflows/preview",{bookedCallbacks:true,graph});
  requireOK(JSON.stringify(preview).includes('"callbackBookedFor":"2099-01-01T00:00:00Z"'));
  pass("3.36 signed-in booking UTC preview");
  phase="alert preview";
  const alert={channel:"digital",role:"callbackAlert",nodes:[
    {id:"start",kind:"start",config:{scheduleId:randomUUID()},exits:{next:"mark"}},
    {id:"mark",kind:"setVariable",config:{variable:"alerted",value:true},exits:{next:"finish"}},
    {id:"finish",kind:"disconnect"}
  ]};
  const validated=await api("admin","/api/admin/workflows/preview",{graph:alert});
  requireOK(validated.status==="alert_validated"&&!validated.trace);
  const invalid=structuredClone(alert);
  invalid.nodes[0].config.scheduleId="";
  await request("admin","/api/admin/workflows/preview",{graph:invalid},422);
  pass("3.38 alert validation and invalid schedule refusal, without worker execution");
  return {graph,alert};
}

async function runC1(queueId,{graph,alert}){
  phase="C1 workflow publication";
  const publish=async(name,graph,action,options)=>{
    const base="/api/admin/workflows";
    const draft=await api("admin",base,{name,graph},201);
    requireOK(valid(draft.id)&&draft.head===1);
    const published=await api("admin",base+"/"+draft.id+"/"+action,{expectedHead:1,expectedActive:0,...options});
    requireOK(published.id===draft.id&&published.active===1);
    return draft.id;
  };
  const alertId=await publish("C1 waiting alert",alert,"publish",{callbackAlert:true});
  const due=Math.floor(Date.now()/1000)*1000+135000;
  graph.nodes[1].config.value=new Date(due).toISOString().replace(".000Z","Z");
  const workflowId=await publish("C1 booked voice",graph,"publish-voice",{bookedCallbacks:true});
  pass("3.36 and 3.38 signed-in booked voice and digital alert publication");
  phase="C1 synthetic binding";
  await require("./CallbackC1Trial.cjs").run({tenantID,slug,queueId,workflowId,execute:async({binding,dial,checkAlert})=>{
    c1Binding=binding;
    phase="C1 alert rule";
    const rule=await api("admin","/api/admin/callback-alerts",{
      binding,trigger:"position",threshold:10,variable:"",continueAfterPause:false,minutesBeforeClose:0,
      workflowId:alertId,revision:1,opens:new Date(Date.now()-60000),closes:new Date(Date.now()+3600000),
      enabled:true,version:0
    });
    requireOK(rule.binding===binding&&rule.enabled&&rule.version===1);
    pass("3.38 Admin enabled the position alert on the synthetic binding");
    const base="/api/admin/callback-bookings",list=base+"?queueId="+queueId,cancel=base+"/cancel";
    const denied=async(path,body)=>{
      await request("guest",path,body,401);
      await request("agent",path,body,403);
    };
    const bookings=async()=>{
      const page=await api("admin",list);
      requireOK(!page.more&&page.items.every(b=>valid(b.requestId)&&b.queueId===queueId&&Date.parse(b.bookedFor)===due));
      return page.items;
    };
    phase="C1 booking access";
    await denied(list);
    requireOK((await bookings()).length===0);
    phase="C1 synthetic SIP conversions";
    dial();
    requireOK(!interrupted);
    dial();
    const deadline=Math.min(due,Date.now()+20000);
    let rows=await bookings();
    while(rows.length<2&&Date.now()<deadline){await sleep(500);rows=await bookings()}
    requireOK(rows.length===2&&rows.every(b=>b.state==="scheduled")&&rows[0].requestId!==rows[1].requestId);
    pass("3.36 two SIP conversions visible in the Admin booking list");
    phase="C1 cancellation and replay";
    const input=({requestId,bookedFor})=>({queueId,requestId,bookedFor});
    const first=input(rows[0]),second=input(rows[1]);
    await denied(cancel,first);
    await request("admin",cancel,{...first,bookedFor:new Date(due+1000)},409);
    for(let n=0;n<2;n++)requireOK((await api("admin",cancel,first)).cancelled===true);
    const remaining=async()=>{
      const items=await bookings();
      requireOK(items.length===2&&items[0].requestId===first.requestId&&items[0].state==="cancelled"&&items[1].requestId===second.requestId);
      return items[1].state;
    };
    requireOK(await remaining()==="scheduled");
    pass("3.36 guest and Agent denial, stale time refusal and idempotent Admin cancellation");
    phase="C1 booked admission";
    while(Date.now()<due-1200){
      requireOK(await remaining()==="scheduled");
      await sleep(1500);
    }
    while(Date.now()<due+30000&&await remaining()!=="admitted")await sleep(500);
    requireOK(await remaining()==="admitted");
    await request("admin",cancel,second,409);
    pass("3.36 due admission, cancelled booking excluded and late cancellation denied");
    phase="C1 sandbox alert completion";
    let fired=false;
    while(Date.now()<due+65000&&!(fired=checkAlert()))await sleep(1500);
    requireOK(fired);
    await sleep(6000);
    requireOK(checkAlert());
    pass("3.38 one completed alert and one variable change, no replay or cancelled alert");
    phase="C1 synthetic binding cleanup";
  }});
}

async function sms(queueId){
  phase="signed SMS thread";
  const account="lab-"+slug,destination="lab-destination",sender="lab-customer";
  const {binding,path,signingKey}=await api("admin","/api/admin/sms/bindings",{queueId,account,destination,allowReplies:true},201);
  requireOK(valid(binding.id)&&path==="/api/local/sms/"+binding.id&&/^[a-f0-9]{64}$/.test(signingKey));
  const deliver=(deliveryId,text,status=202)=>{
    const timestamp=String(Math.floor(Date.now()/1000));
    const body={account,destination,sender,deliveryId,text};
    if(text==="STOP")body.control="STOP";
    const sig=createHmac("sha256",Buffer.from(signingKey,"hex"))
      .update("sms-fixture/v1\nPOST\n"+path+"\n"+timestamp+"\n"+JSON.stringify(body)).digest("hex");
    return api("guest",path,body,status,{"X-Poutine-Timestamp":timestamp,"X-Poutine-Signature":sig});
  };
  const first=await deliver("one","First");
  requireOK(valid(first.id)&&first.id===(await deliver("one","First")).id);
  await deliver("one","Changed",409);
  const work=await step(await next(),"accept");
  requireOK(work.state==="active"&&work.subject==="SMS");
  await deliver("two","Second");
  const read="/api/agent/sms/"+work.id;
  const view=await api("agent",read);
  requireOK(view.canReply&&view.messages.length===2&&view.messages.map(m=>m.text).join(",")==="First,Second");
  const reply={requestId:randomUUID(),revision:work.revision,text:"Local reply"};
  const send=()=>api("agent",read+"/replies",reply,202);
  const accepted=await send();
  requireOK(valid(accepted.id)&&(await send()).id===accepted.id);
  for(let i=0;i<50;i++){
    const result=await api("agent",read);
    if(result.replies.length===1&&result.replies[0].id===accepted.id&&result.replies[0].status==="received")break;
    requireOK(i<49);
    await sleep(400);
  }
  await deliver("stop","STOP");
  requireOK(!(await api("agent",read)).canReply);
  await api("agent",read+"/replies",{...reply,requestId:randomUUID()},409);
  await finish(work);
  pass("3.45 signed thread, replay, conflict, local delivery and STOP");
}
async function report(){
  phase="reporting";
  const day=n=>new Date(Date.now()+n*86400000).toISOString().slice(0,10);
  const range={from:day(-1),to:day(1),zone:"UTC"};
  const path="/api/reporting?"+new URLSearchParams(range);
  for(let i=0;i<60;i++){
    const result=await api("reporting",path);
    if(result.metricVersion&&result.entered===2&&result.completed===2&&result.queueVisits===2&&result.acceptedLegs===2)break;
    if(i===59){
      console.error("Cohort counts",result.entered,result.completed,result.queueVisits,result.acceptedLegs);
      throw new Error("Report mismatch");
    }
    await sleep(500);
  }
  const endpoint="/api/reporting/exports";
  const {id}=await api("reporting",endpoint,range,201);
  requireOK(/^[a-zA-Z0-9_-]+$/.test(id));
  await request("agent",endpoint+"/"+id,undefined,403);
  const csv=await request("reporting",endpoint+"/"+id);
  requireOK(typeof csv.body==="string"&&csv.body.startsWith("Metric version,Time zone")&&csv.body.includes("Acceptance queue")&&csv.headers["cache-control"].includes("no-store"));
  await request("reporting",endpoint+"/"+id,undefined,404);
  pass("3.44 two completed interactions, queue visits, accepted legs and single-use CSV");
}
// O2. Only the newly provisioned local synthetic tenant passes this path.
// Sign in through the installed workspaces. Complete a real intake, then
// rename the agent and resolve both names against the same finished work.
async function verifyWorkspaces(queueId){
  const setup="/api/admin/setup";
  const via=async(role,path,body,status=200)=>api(role,path,body,status,{
    "X-Report-Tenant":tenantID,"X-Report-User":users[role]
  },role);
  phase="workspace sign-in";
  for(const role of ["admin","agent","supervisor","reporting"]){
    const signed=await request("guest","/api/login",{tenant:slug,email:emails[role],password},200,{},role);
    requireOK(signed.body.userId===users[role]);
    cookies[role]=signed.headers["set-cookie"][0].split(";")[0];
  }
  phase="workspace configuration";
  let snapshot=await via("admin",setup);
  requireOK(snapshot.CanRename && snapshot.SettingCatalog.length===14 && snapshot.VariableKinds.length===18);
  const update=async(Section,Value,Revision=snapshot.Revision)=>{
    snapshot=await via("admin",setup,{Section,Revision,Value});
  };
  const agent=()=>snapshot.Catalog.Users.find(u=>u.ID===users.agent);
  const rename=LoginID=>update("login",{ID:users.agent,Previous:agent().LoginID||"",LoginID},agent().ProfileRevision);
  await rename("winter.agent");
  await update("variables",{Action:"create",Variable:{Kind:"int",Name:"attempts",Default:0}});
  requireOK(snapshot.Config.Variables[0].Default===0);
  await update("defaults",{Key:"time_zone",Value:"America/Toronto"});
  const effective=await via("admin",setup,{Section:"settingPreview",Revision:snapshot.Revision,Value:{Key:"time_zone"}});
  requireOK(effective.Source==="Tenant" && effective.Value==="America/Toronto");
  await update("defaults",{Key:"time_zone",Reset:true});
  await update("variables",{Action:"delete",ID:snapshot.Config.Variables[0].ID});
  pass("O2 installed setup, typed zero, business zone, reset and removal");
  phase="workspace intake";
  const start=new Date(Date.now()-3600000);
  await via("agent","/api/agent/availability",{available:true});
  mayHaveWork=true;
  const item=await via("admin","/api/admin/interactions",{queueId,externalId:"workspace",subject:"Workspace check"},[201,202]);
  requireOK(valid(item.id)&&valid(item.eventId));
  const work=await next();
  requireOK(work.id===item.id);
  const offered=await via("supervisor","/api/supervisor/work?queueId="+queueId);
  requireOK(offered.rows.length===1&&offered.rows[0].state==="offered");
  await finish(work);
  await via("agent","/api/agent/availability",{available:false});
  mayHaveWork=false;
  phase="workspace rename";
  await rename("winter.renamed");
  const auth=email=>({tenant:slug,email,password});
  await request("guest","/api/login",auth("winter.agent"),401,{},"agent");
  requireOK((await api("guest","/api/login",auth("winter.renamed"),200,{},"agent")).userId===users.agent);
  const dates="from="+start.toISOString().slice(0,10)+"&to="+new Date(Date.now()+86400000).toISOString().slice(0,10)+"&zone=UTC";
  requireOK((await via("agent","/api/agent/history?"+dates)).rows.some(r=>r.taskId===item.id));
  phase="workspace projection";
  const search=(view,login)=>{
    const where=[[{field:"date",op:">",value:start.toISOString()},{field:"queueId",op:"=",value:queueId},
      {field:"login",op:"=",value:login},{field:"outcome",op:"=",value:"completed"}],[{field:"channel",op:"=",value:"voice"}]];
    return via("reporting","/api/reporting/records?"+dates+"&view="+view+"&where="+encodeURIComponent(JSON.stringify(where)));
  };
  for(let n=0;;n++){
    if((await search("visits","winter.agent")).rows.length)break;
    requireOK(n<50);await sleep(500);
  }
  for(const view of ["receipts","visits","pickups"]){
    for(const login of ["winter.agent","winter.renamed"]){
      const result=await search(view,login);
      requireOK(result.rows.length===1&&result.rows[0].taskId===item.id&&
        result.rows[0].agentId===users.agent&&result.rows[0].login==="winter.renamed");
    }
  }
  pass("O2 installed intake, live offer, completion, personal history, login rename and grouped reporting through the portal");
}
async function run(){
  requireOK(kube(["config","view","--minify","-o","jsonpath={.clusters[0].cluster.server}"])==="https://127.0.0.1:26472");
  requireOK(kube(["get","namespace",ns,"-o","jsonpath={.metadata.labels.projectpoutine\\.version}"])==="v2");
  ca=Buffer.from(kube(["get","secret","platform-tls","-o","jsonpath={.data.tls\\.crt}"]),"base64");
  operator=Buffer.from(kube(["get","secret","platform-operator","-o","jsonpath={.data.token}"]),"base64").toString("ascii");
  requireOK(/^[A-Za-z0-9_-]{64}$/.test(operator));
  phase="TLS preflight";
  [tenantPort,systemPort]=await Promise.all([forward("platform-tenant"),forward("platform-system")]);
  await request("guest","/healthz",undefined,204);
  await request("anonymousSystem","/healthz",undefined,204);
  await request("anonymousSystem","/api/tenants",undefined,401);
  await request("operator","/api/tenants");
  await request("anonymousSystem","/api/system/tenants/probe/lifecycle",{},401);
  for(const path of ["/api/admin/workspaces/probe/remove","/api/directory/rows","/api/directory/contacts","/api/reporting/exports","/api/agent/position"]){
    await request("guest",path,{},401);
  }
  phase="tenant creation";
  if(fs.existsSync(journal)){
    const prev=JSON.parse(fs.readFileSync(journal,"utf8"));
    requireOK(prev.state==="disabled");
    fs.copyFileSync(journal,journal+"."+Date.now(),fs.constants.COPYFILE_EXCL);
  }
  record("creating");
  const provision={slug,name:"Deployment acceptance "+slug,email:emails.admin,displayName:"Acceptance Admin",password};
  let result;
  try{result=await api("operator","/api/tenants",provision,201)}
  catch{
    // CreateTenant deduplicates the exact same credential-bound request.
    result=await api("operator","/api/tenants",provision,201);
  }
  requireOK(valid(result.id)&&result.slug===slug&&result.name===provision.name);
  tenantID=result.id;
  record("created");
  if(deployState){
    await replaceTenant("deploy");
    pass("3.89 tenant replacement and protected tools route");
  }
  phase="role sessions";
  await login("admin");
  if(deployState){
    const states=await api("admin","/api/admin/connectors");
    requireOK(Object.keys(states).length===3 && ["mail","whatsapp","customApi"].every(k=>states[k]==="not configured"));
    pass("3.90 disabled account-free connectors and separate System service");
  }
  for(const role of ["agent","reporting","supervisor","quality"]){
    const account={email:emails[role],displayName:"Acceptance "+role,password};
    const person=role==="agent"?await api("admin","/api/admin/agents",account,201):
      await api("admin","/api/admin/operations/users",{...account,role},201);
    await login(role);
    requireOK(users[role]===person.id);
  }
  await request("agent","/api/admin",undefined,403);
  await request("reporting","/api/agent/next",{},403);
  // The workspace fixture provisions no Quality entitlement. The current
  // reader requires the operator's explicit console grant even after login.
  await request("quality","/api/quality",undefined,workspaces?404:200);
  await request("admin","/api/system/tenants/"+tenantID+"/lifecycle",{},404);
  await request("anonymousSystem","/api/system/tenants/"+tenantID+"/lifecycle",{},401,{Cookie:cookies.admin});
  pass("System and five tenant roles, identity and role isolation");
  phase="queue";
  const queueId=(await api("admin","/api/admin/queues",{name:"Acceptance queue"},201)).id;
  requireOK(valid(queueId));
  await api("admin","/api/admin/members",{queueId,agentId:users.agent});
  await api("admin","/api/admin/operations/scopes",{supervisorId:users.supervisor,queueIds:[queueId]});
  if(workspaces)return verifyWorkspaces(queueId);
  if(voiceControls){
    phase="local voice permissions";
    await request("guest","/api/supervisor/media",undefined,401);
    await request("agent","/api/supervisor/media",undefined,403);
    await request("supervisor","/api/admin/media-grants",{},403);
    await request("supervisor","/api/quality/survey-review",{},403);
    await request("quality","/api/agent/recording",{},403);
    await request("quality","/api/agent/voicemail/"+randomUUID()+"/return",undefined,403);
    for(const mode of ["listen","coach","barge"]){
      for(const allow of [true,false]){
        const result=await api("admin","/api/admin/media-grants",{user:users.supervisor,queue:queueId,mode,allow});
        requireOK(result.changed);
      }
    }
    requireOK(!(await api("supervisor","/api/supervisor/media")).choices?.length);
    for(const Allow of [true,false]){
      await request("admin","/api/admin/recording-grants",{Reviewer:users.quality,Queue:queueId,Allow},204);
    }
    requireOK((await api("quality","/api/quality/recordings")).length===0);
    requireOK((await api("quality","/api/quality")).surveys.length===0);
    pass("Installed media grants and revocation, empty scoped results and role denial");
  }
  if(callbacks){
    phase="callback settings";
    const policy="/api/admin/callback-policy",alerts="/api/admin/callback-alerts";
    await request("guest",policy,undefined,401);
    await request("agent",policy,undefined,403);
    await request("supervisor",alerts,undefined,403);
    requireOK((await api("admin",alerts)).rules.length===0);
    requireOK((await api("admin",policy)).revision===0);
    const id=randomUUID(),list=randomUUID();
    const body={revision:0,reasons:[{id,name:"Requested another time",tags:["local"]}],
      lists:[{id:list,name:"Reschedule",reasonIds:[id]}],
      queues:[{queueId,allowCustomTime:true,allowNote:true,listIds:[list],reasonIds:[id]}],
      customTimeAgents:[users.agent],noteAgents:[users.agent],freeTextAgents:[]};
    requireOK((await api("admin",policy,body)).revision===1);
    await request("admin",policy,body,409);
    requireOK((await api("admin",policy)).queues[0].listIds[0]===list);
    for(const role of ["agent","supervisor"])await request(role,"/api/"+role+"/callback-pauses");
    pass("Callback policy, stale update, role isolation, private pause reads and alerts");
  }
  await directory(users.agent);
  const templates=await booking(queueId);
  phase="routing";
  const ready=await api("agent","/api/agent/availability",{available:true});
  requireOK(valid(ready.presence?.generation));
  const pulse=await api("agent","/api/agent/presence",{generation:ready.presence.generation});
  requireOK(pulse.generation===ready.presence.generation);
  mayHaveWork=true;
  const item=await api("admin","/api/admin/interactions",{queueId,externalId:"acceptance",subject:"Acceptance task"},[201,202]);
  requireOK(valid(item.id)&&valid(item.eventId));
  for(let retry=0;;retry++){
    const receipt=await api("admin","/api/admin/intake/"+item.id);
    requireOK(receipt.id===item.id&&receipt.eventId===item.eventId);
    if(receipt.state!=="received")break;
    requireOK(retry<80);
    if(retry%10===9)await api("agent","/api/agent/presence",{generation:pulse.generation});
    await sleep(500);
  }
  const position=await api("agent","/api/agent/position",{taskId:item.id});
  requireOK((position.State==="pending"&&position.Position===1)||position.State==="reserved");
  const offered=await next();
  requireOK(offered.id===item.id&&offered.state==="offered");
  const active=await step(offered,"accept");
  requireOK(active.state==="active");
  if(deployState)await exerciseState(active);
  const board=await api("supervisor","/api/supervisor");
  requireOK(board.queues.length===1&&board.queues[0].id===queueId&&board.queues[0].active===1);
  await finish(active);
  if(deployState)await request("agent","/api/agent/tools",{id:active.id,revision:active.revision,action:"read"},409);
  pass("3.37 queue position, scoped Supervisor, Agent offer through completion");
  await api("agent","/api/agent/availability",{available:true});
  await sms(queueId);
  await drain();
  await api("agent","/api/agent/availability",{available:false});
  mayHaveWork=false;
  await report();
  phase="Chrome";
  {
    const roles=await require("./Accept-Browser.cjs")({tenantPort,systemPort,ca,slug,password,emails,operator,tenantOnly:callbackC1});
    requireOK(new Set(roles).size===(callbackC1?5:6));
    pass(callbackC1?"C1 five tenant roles at 390px":"3.51 six 390px role journeys");
  }
  if(callbackC1)await runC1(queueId,templates);
  phase="workspace revocation";
  await request("admin","/api/admin/workspaces/"+users.quality+"/remove",{workspace:"quality"},204);
  revision=1;
  record("revoked");
  await request("quality","/api/session",undefined,401);
  await request("operator","/api/system/tenants/"+tenantID+"/lifecycle",{action:"suspend",expected:0},409);
  pass("3.50 workspace removal and stale revision refusal");
}
(async()=>{
  try{await run()}catch(err){
    const frames=String(err.stack||"").match(/(?:Accept-(?:Platform|Browser)|CallbackC1Trial|CallbackC1Position|Release-CallbackC1|Release-VoiceU1|Release-State)\.cjs:\d+/g);
    console.error("Acceptance failed during "+phase,(frames||[]).join(" "));
    if(/^Browser acceptance failed during [a-zA-Z -]+$/.test(err.message))console.error(err.message);
    process.exitCode=1
  }
  finally{
    try{await cleanup()}catch{console.error("Check synthetic tenant disposition in bin/acceptance-tenant.json");process.exitCode=1}
    closeAll();
  }
  if(!process.exitCode)console.log("ACCEPTANCE "+JSON.stringify({tenantID,slug,hits}));
})();

