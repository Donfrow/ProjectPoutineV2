"use strict";
// Test-CallbackNext --extended uses a disposable Docker fixture. The canary
// uses the same intercepted requests over an isolated, UID-checked pod exec.
const {spawn,execFileSync}=require("node:child_process");
const assert=require("node:assert/strict");
const fs=require("node:fs"),path=require("node:path");
const {setTimeout:sleep}=require("node:timers/promises");
const id=process.argv[2], db="ppv2_offer_qa_next";
const canary=id==="--canary";
if(!canary)assert.match(id,/^[a-f0-9]{64}$/);
const docker=["--context","desktop-linux"];
const run=(args,input)=>execFileSync("docker",[...docker,...args],{input,windowsHide:true,encoding:"utf8",timeout:30000}).trim();
if(!canary)assert.match(run(["inspect","--format","{{.Name}} {{.HostConfig.NetworkMode}} {{.HostConfig.AutoRemove}}",id]),/^\/ppv2-next-[a-f0-9-]{36} none true$/);
const exec=["exec","-i","-u","postgres",id];
const sql=(name,query)=>run([...exec,"psql","-XqAt","-v","ON_ERROR_STOP=1","-d",name],query);
const tenant="https://localhost:28443",system="https://127.0.0.1:28444";
const namespace="projectpoutine-v2";
const kube=["--kubeconfig",path.resolve(__dirname,"../../bin/projectpoutine-v2/kubeconfig.yaml"),
 "--context","k3d-projectpoutine-v2-dev","-n",namespace];
function validateCanary(){
 const [, , ,pod,uid]=process.argv;
 assert.equal(process.argv.length,5);
 assert.match(pod,/^ppv2-verify-[a-f0-9]{12}$/);
 assert.match(uid,/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/);
 const read=(...args)=>execFileSync("kubectl",[...kube,"--request-timeout=15s",...args],{
  windowsHide:true,encoding:"utf8",timeout:20000,stdio:["ignore","pipe","pipe"]
 }).trim();
 assert.equal(read("config","view","--minify","-o","jsonpath={.clusters[0].cluster.server}"),"https://127.0.0.1:26472");
 assert.equal(read("get","namespace",namespace,"-o","jsonpath={.metadata.labels.projectpoutine\\.version}"),"v2");
 const {metadata:m,spec:s,status:t}=JSON.parse(read("get","pod",pod,"-o","json"));
 assert.ok(m.namespace===namespace && m.name===pod && m.uid===uid && !m.deletionTimestamp);
 assert.ok(!s.hostNetwork && !s.hostPID && !s.hostIPC && !s.shareProcessNamespace && s.automountServiceAccountToken===false);
 assert.ok(s.containers.length===1 && !s.initContainers?.length && !s.ephemeralContainers?.length);
 assert.ok(s.volumes?.length && s.volumes.every(v=>v.emptyDir && Object.keys(v).length===2));
 const c=s.containers[0],sc=c.securityContext || {},status=t.containerStatuses[0];
 assert.equal(sc.runAsUser ?? s.securityContext?.runAsUser,999);
 assert.ok(!sc.privileged && sc.allowPrivilegeEscalation===false && !sc.capabilities?.add?.length);
 assert.ok(!c.envFrom?.length && !c.ports?.length && /^(?:\/(?:usr\/)?bin\/)?sleep$/.test(c.command?.[0]));
 assert.equal(c.env?.length,2);
 assert.ok(c.env.every(e=>!e.valueFrom));
 assert.deepEqual(Object.fromEntries(c.env.map(e=>[e.name,e.value])),{
   PGHOST:"/var/run/postgresql",
   V2_CALLBACK_OFFER_TEST_DSN:"host=/var/run/postgresql dbname=ppv2_offer_qa_next user=postgres sslmode=disable"
 });
 assert.ok(c.volumeMounts?.every(v=>s.volumes.some(volume=>volume.name===v.name) && !v.mountPath.startsWith("/var/run/secrets")));
 assert.match(c.image,/@sha256:[0-9a-f]{64}$/);
 assert.ok(t.phase==="Running" && status.name===c.name && status.ready && status.state.running && status.restartCount===0);
 assert.equal(status.imageID.split("@").pop(),c.image.split("@").pop());
 return [...kube,"--request-timeout=120s","exec","-i",pod,"-c",c.name,"--","env","V2_RELEASE_ROLES=isolated"];
}
async function until(fn,label){
 const end=Date.now()+12000;
 do {const v=await fn();if(v)return v;await sleep(50)}while(Date.now()<end);
 throw Error("Timed out waiting for "+label);
}
async function main(){
 const dir=fs.mkdtempSync(path.join(require("node:os").tmpdir(),"v2-roles-"));
 let browser,sock,worker,error;
 try{
 const bridge=canary?validateCanary():[...docker,"exec","-i","-u","postgres","-e","V2_RELEASE_ROLES=isolated",id];
 worker=spawn(canary?"kubectl":"docker",[...bridge,"/tmp/platform","-test.run=^TestReleaseBridge$","-test.timeout=110s"],{windowsHide:true,stdio:["pipe","pipe",canary?"ignore":"inherit"]});
 if(canary){
   worker.on("error",()=>{error=Error("Canary unavailable")});
   worker.stdin.on("error",()=>{error=Error("Canary disconnected")});
 }
 const lines=require("node:readline").createInterface({input:worker.stdout})[Symbol.asyncIterator]();
 const line=async()=>{const {value,done}=await lines.next();if(done)throw Error("Bridge exited");return value};
 const start=await line();assert.equal(start,"READY");
 let tail=Promise.resolve();
 const request=q=>tail=tail.then(async()=>{
   worker.stdin.write(JSON.stringify(q)+"\n");
   const output=await line();
   if(output.startsWith("--- FAIL")){
     if(canary)throw Error("Canary bridge failed");
     for(let i=0;i<16;i++)console.warn(await line());
     throw Error("Bridge failed at "+q.Path);
   }
   return JSON.parse(output);
 });
 browser=spawn("C:/Program Files/Google/Chrome/Application/chrome.exe",[
  "--headless=new","--no-first-run","--disable-background-networking","--disable-sync","--no-proxy-server",
  "--host-resolver-rules=MAP * ~NOTFOUND","--remote-debugging-port=0","--remote-debugging-address=127.0.0.1",
  "--user-data-dir="+dir,"about:blank"],{windowsHide:true,stdio:"ignore"});
 const f=path.join(dir,"DevToolsActivePort");
 const local="127.0.0.1:"+await until(()=>fs.existsSync(f)&&Number(fs.readFileSync(f,"utf8").split("\n")[0]),"Chrome");
 const url=new URL(await until(async()=>{const pages=await(await fetch("http://"+local+"/json/list")).json();return pages.find(p=>p.type==="page"&&p.url==="about:blank")?.webSocketDebuggerUrl},"tab"));
 assert.equal(url.host,local);
 sock=new WebSocket(url);
 await new Promise((yes,no)=>{sock.onopen=yes;sock.onerror=no});
 let seq=0;
 const waiting=new Map(),success=new Set();
 const send=(method,params={})=>new Promise((yes,no)=>{
   const id=++seq;
   waiting.set(id,{yes,no});
   sock.send(JSON.stringify({id,method,params}));
 });
 async function intercept({requestId,request:r}){
   const u=new URL(r.url);
   if(![tenant,system].includes(u.origin))return send("Fetch.failRequest",{requestId,errorReason:"BlockedByClient"});
   const result=await request({Origin:u.origin,Path:u.pathname+u.search,Method:r.method,Headers:r.headers,Body:r.postData||""});
   const headers=Object.entries(result.Headers).flatMap(([name,vs])=>vs.map(value=>({name,value})));
   if(result.Code===200)success.add(u.pathname);
   if(!canary&&result.Code>=400&&!["/api/session","/api/system/session","/favicon.ico"].includes(u.pathname))console.warn(u.pathname,result.Code);
   await send("Fetch.fulfillRequest",{requestId,responseCode:result.Code,responseHeaders:headers,body:result.Body||""});
 }
 sock.onmessage=({data})=>{
  const m=JSON.parse(data);
  if(m.method==="Fetch.requestPaused")intercept(m.params).catch(e=>{error=e});
  const p=waiting.get(m.id);if(!p)return;waiting.delete(m.id);
  if(m.error)p.no(Error(m.error.message));else p.yes(m.result);
 };
 const read=async expression=>{if(error)throw error;const out=await send("Runtime.evaluate",{expression,returnByValue:true});return out.result.value};
 const key=async(key,windowsVirtualKeyCode)=>{
   for(const type of key==="Enter"?["rawKeyDown","char","keyUp"]:["rawKeyDown","keyUp"])
     await send("Input.dispatchKeyEvent",{key,code:key,windowsVirtualKeyCode,type,text:type==="char"?"\r":""});
 };
 await send("Fetch.enable",{patterns:[{urlPattern:"*"}]});
 await send("Emulation.setDeviceMetricsOverride",{width:390,height:844,deviceScaleFactor:1,mobile:false});
 for(const role of ["system","agent","supervisor","reporting","quality","admin"]){
   const op=role==="system",origin=op?system:tenant;
   if(op||role==="agent")await send("Page.navigate",{url:origin+"/"});
   const form=op?"operator-login":"tenant-login";
   await until(()=>read("document.getElementById('"+form+"')?.getClientRects().length"),role+" login");
   success.clear();
   await read("document.querySelector('#"+form+" input').focus()");
   for(const text of op?["release351","Isolated-system-351"]:["release351",role+"@release.invalid","Isolated-role-351"]){
     await send("Input.insertText",{text});await key("Tab",9);
   }
   assert.equal(await read("document.activeElement.type"),"submit");
   await key("Enter",13);
   const endpoint="/api/"+(op?"tenants":role);
   await until(async()=>{if(error)throw error;return success.has(endpoint)&&await read("document.getElementById('"+role+"')?.getClientRects().length")},role+" workspace");
   assert.ok(await read("document.documentElement.scrollWidth<=innerWidth"),role+" overflow");
   if(op){
     assert.ok(success.has("/api/system/login"));
     const cookie=(await send("Network.getCookies",{urls:[system+"/"]})).cookies.find(c=>c.name==="__Host-poutine-system");
     assert.ok(cookie?.secure&&cookie.httpOnly&&cookie.sameSite==="Strict"&&cookie.path==="/"&&cookie.domain==="127.0.0.1");
     assert.ok(!(await send("Network.getCookies",{urls:[tenant+"/"]})).cookies.some(c=>c.name===cookie.name));
   }
   console.log("PASS 390px keyboard",role,endpoint);
   if(role==="agent"){
     await until(()=>read("document.querySelector('#assigned-reference:enabled')?.getClientRects().length"),"assigned field");
     await read("document.querySelector('#assigned-reference').focus()");
     await send("Input.insertText",{text:"R-351"});
     await key("Tab",9); await key("Enter",13);
     await until(()=>read("document.querySelector('#assigned-notice').textContent==='Reference saved.'"),"reference");
     for(const action of ["read","remind","clear"]){
       await read(`document.querySelector('[data-tool="${action}"]').focus()`);
       await key("Enter",13);
       await until(()=>read(`document.querySelector('#assigned-notice').textContent===${JSON.stringify({read:"",remind:"Reminder shown.",clear:"Reference cleared."}[action])}`),action);
       assert.equal(await read("document.querySelector('#assigned-reference').value"),action==="clear"?"":"R-351");
     }
     assert.ok(await read("document.querySelector('#assigned-banner').getClientRects().length && document.documentElement.scrollWidth<=innerWidth"));
     console.log("PASS signed-in keyboard reference save, reload, reminder and clear");
   }
   if(!op&&role!=="admin"){
     await read("document.querySelector('#signout').focus()");await key("Enter",13);
     await until(()=>read("document.getElementById('tenant-login').getClientRects().length"),role+" logout");
   }
 }
 await send("Browser.close");
 worker.stdin.end('{"Method":"DONE"}\n');
 assert.equal(await line(),"PASS");
 await until(()=>worker.exitCode===0,"bridge stop");
 if(canary)validateCanary();
 else restore();
 }finally{
   sock?.close();
   if(worker&&worker.exitCode===null){worker.stdin.end();worker.kill()}
   if(browser&&browser.exitCode===null){await sleep(250);if(browser.exitCode===null){browser.kill();await sleep(600)}}
   fs.rmSync(dir,{recursive:true,force:true,maxRetries:5});
 }
}
function restore(){
 const restored="ppv2_restore_351";
 const target="FROM v2_identity.users u JOIN v2_identity.tenants t ON t.id=u.tenant_id WHERE t.slug='release351' AND u.role='agent'";
 assert.equal(sql(db,"SELECT count(*) "+target+" AND u.active"),"1");
 // Negative authority is newer than the snapshot. Only the recovery worker
 // sees the removal journal. No message relay or provider process is started.
 const removed=sql(db,"SELECT u.tenant_id,u.id "+target);
 assert.match(removed,/^[a-f0-9-]{36}\|[a-f0-9-]{36}$/);
 const [t,u]=removed.split("|");
 assert.equal(sql(db,`UPDATE v2_routing.interactions SET state='completed',revision=revision+1
 WHERE tenant_id='${t}' AND assigned_agent_id='${u}' AND external_id='agent351' RETURNING state`),"completed");
 const offer=sql(db,`WITH q AS (INSERT INTO v2_routing.queues(tenant_id,name)
 VALUES ('${t}','Recovery') RETURNING id)
 INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,state,assigned_agent_id,offer_expires_at)
 SELECT '${t}',id,'restore351','Recovery witness','offered','${u}',now()+interval '1 hour' FROM q RETURNING id`);
 assert.match(offer,/^[a-f0-9-]{36}$/);
 run([...exec,"pg_dump","-Fc","-f","/tmp/roles.dump",db]);
 const fence=`UPDATE v2_routing.interactions SET state='pending',revision=revision+1,
 assigned_agent_id=NULL,offer_expires_at=NULL WHERE tenant_id='${t}' AND id='${offer}'
 AND state='offered' AND revision=1 AND assigned_agent_id='${u}' RETURNING revision`;
 assert.equal(sql(db,fence),"2");
 assert.equal(sql(db,"BEGIN; SELECT set_config('app.current_tenant','"+t+"',true); SELECT v2_identity.remove_workspace('"+t+"',(SELECT s.token_hash FROM v2_identity.sessions s JOIN v2_identity.users a ON s.user_id=a.id AND s.tenant_id=a.tenant_id WHERE a.role='admin' AND s.tenant_id='"+t+"' LIMIT 1),'"+u+"','agent'); COMMIT;").split("\n").pop(),"t");
 const deny=sql(db,"SELECT tenant_id,user_id FROM v2_identity.lifecycle_deny WHERE tenant_id='"+t+"' AND user_id='"+u+"'");
 assert.equal(deny,removed);
 const start=performance.now();
 run([...exec,"createdb",restored]);
 run([...exec,"pg_restore","--exit-on-error","-d",restored,"/tmp/roles.dump"]);
 assert.equal(sql(restored,"SELECT count(*) "+target+" AND u.active"),"1");
 assert.ok(Number(sql(restored,"SELECT count(*) FROM v2_identity.sessions WHERE tenant_id='"+t+"'"))>0);
 // Release the stale assignment before retiring its station, in the same
 // transaction that restores the deny record and clears old sessions.
 assert.equal(sql(restored,"BEGIN; DELETE FROM v2_identity.sessions; "+fence+"; INSERT INTO v2_identity.lifecycle_deny(tenant_id,user_id) VALUES ('"+t+"','"+u+"') ON CONFLICT DO NOTHING; UPDATE v2_identity.users SET active=false WHERE tenant_id='"+t+"' AND id='"+u+"'; COMMIT;"),"2");
 assert.equal(sql(restored,"SELECT count(*) "+target+" AND u.active"),"0");
 assert.equal(sql(restored,"SELECT count(*) FROM v2_identity.sessions"),"0");
 assert.equal(sql(restored,fence),"");
 if(!canary)assert.equal(sql(restored,"SELECT count(*) FROM v2_identity.agent_stations WHERE tenant_id='"+t+"' AND user_id='"+u+"'"),"0");
 assert.equal(sql(restored,`UPDATE v2_routing.interactions SET state='active',revision=revision+1,
 offer_expires_at=NULL WHERE tenant_id='${t}' AND id='${offer}' AND state='offered'
 AND assigned_agent_id='${u}' AND revision=1 RETURNING revision`),"");
 sql(restored,"DO $$ BEGIN UPDATE v2_identity.users SET active=true WHERE tenant_id='"+t+"' AND id='"+u+"'; RAISE EXCEPTION 'resurrected'; EXCEPTION WHEN raise_exception THEN IF SQLERRM <> 'workspace removed' THEN RAISE; END IF; END $$;");
 console.log("PASS offline logical restore in ms",Math.ceil(performance.now()-start),"sessions cleared, removed grant and stale offer fenced, workers disabled");
}
main().catch(err=>{console.error(canary?"Canary role verification failed":err.message);process.exitCode=1});
