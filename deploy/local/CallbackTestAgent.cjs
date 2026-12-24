"use strict";
// Commission only the approved reusable agent through the tenant API. No phone activation.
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
const S=require("./Release-State.cjs"),assert=require("node:assert/strict");
const tenant="automated-ai-testing",tenantId="52635290-5fac-403d-a9ec-3d0fba9ad897";
async function main(){
 S.guard();
 assert.equal(S.sql("SELECT id FROM v2_identity.tenants WHERE active AND slug='automated-ai-testing'"),tenantId);
 const {admin,agent}=JSON.parse(require("fs").readFileSync(0,"utf8").replace(/^\uFEFF/,""));
 assert.equal(agent.email,"callback.agent@example.invalid");
 const ca=Buffer.from(kube(["get","secret","platform-tls","-o","jsonpath={.data.tls\\.crt}"]),"base64");
 const port=await forward("platform-tenant");
 let cookie="";
 function api(path,input){
  const body=input?JSON.stringify(input):"";
  const headers={Host:"localhost:28443",Origin:"https://localhost:28443","Content-Type":"application/json","Content-Length":Buffer.byteLength(body)};
  if(cookie)headers.Cookie=cookie;
  return new Promise((ok,fail)=>{
   const req=https.request({hostname:"127.0.0.1",port,servername:"localhost",rejectUnauthorized:true,ca,agent:false,
     method:input?"POST":"GET",path:"/api/"+path,headers},res=>{
    let data="";
    res.setEncoding("utf8").on("error",fail).on("data",s=>data+=s).on("end",()=>{
     if(res.statusCode<200||res.statusCode>=300)return fail(Error(path+" "+res.statusCode));
     if(res.headers["set-cookie"])cookie=res.headers["set-cookie"][0].split(";")[0];
     try{ok(data?JSON.parse(data):{})}catch{fail(Error(path))}
    })
   });
   req.on("error",fail).setTimeout(8000,()=>req.destroy(Error("timeout"))).end(body);
  })
 }
 async function session(role,user,fn){
  phase=role+" login";
  const login=await api("login",{tenant,...user});
  try{
   assert.equal(login.tenantId,tenantId);assert.equal(login.role,role);assert.ok(cookie);
   phase=role+" verification";
   return await fn(login);
  }finally{await api("logout",{});cookie=""}
 }
 const ids=await session("admin",admin,async()=>{
  const snapshot=await api("admin");
  phase="agent creation";
  const a=snapshot.agents.find(x=>x.email===agent.email)||await api("admin/agents",{...agent,displayName:"Callback Agent"});
  assert.equal(a.displayName,"Callback Agent");
  phase="queue creation";
  const q=snapshot.queues.find(x=>x.name==="Private Callbacks")||await api("admin/queues",{name:"Private Callbacks"});
  assert.ok(q.id&&a.id);
  return {queueId:q.id,agentId:a.id};
 });
 await session("agent",agent,async login=>{assert.equal(login.userId,ids.agentId); await api("agent")});
 await session("admin",admin,async()=>{await api("admin/members",ids)});
 assert.equal(S.sql("SELECT count(*) FROM v2_routing.queue_members m JOIN v2_identity.users u ON (u.tenant_id,u.id)=(m.tenant_id,m.agent_id) JOIN v2_routing.queues q ON (q.tenant_id,q.id)=(m.tenant_id,m.queue_id) WHERE m.tenant_id='"+tenantId+"' AND u.active AND u.role='agent' AND u.email='callback.agent@example.invalid' AND q.name='Private Callbacks'"),"1");
 return {tenant,...ids,loginVerified:true,membershipVerified:true};
}
main().then(r=>console.log(JSON.stringify(r))).catch(e=>{console.error(phase,e.code||e.message?.match(/^[a-z/]+ [0-9]{3}$/)?.[0]||"refused");process.exitCode=1}).finally(closeAll);
