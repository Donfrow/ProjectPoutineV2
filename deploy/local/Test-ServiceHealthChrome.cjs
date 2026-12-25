"use strict";
// OPC-6, TOP-2. Real System Admin assets and Chrome keyboard input against
// synthetic, loopback-only APIs. Test-TaskRouter covers the PostgreSQL path.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const http = require("node:http");
const {spawn} = require("node:child_process");
const {setTimeout: pause} = require("node:timers/promises");
const web = path.resolve(__dirname, "../../cmd/platform/web");
const cache = path.resolve(__dirname, "../../.cache");
const id = n => "00000000-0000-4000-8000-" + String(n).padStart(12, "0");
const tenants = ["First tenant", "Second tenant"].map((name, i) => ({
  id:id(i+1), slug:"test"+i, name, active:i===0, channels:["voice"], quality:true, revision:1, limits:{}
}));
const sessions = new Set(["owner","auditor","tenants"]);
const security = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; media-src 'self' blob:; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'";

async function until(read, stage) {
  for (let i=0; i<100; i++) {
    const value=await read();
    if (value) return value;
    await pause(50);
  }
  throw Error("Timed out waiting for "+stage);
}
async function main() {
  let host, child, socket, stale=false, delayed=false, inspected=0, revoked=false, release;
  const commands=[];
  const receipts=new Map();
  const server=http.createServer(async (req,res) => {
    if (req.headers.host!==host || req.method==="POST" && req.headers.origin!=="http://"+host) return res.writeHead(403).end();
    const send=(out,code=200,type="application/json")=>{
      res.writeHead(code,{"Content-Type":type,"Cache-Control":"no-store","Content-Security-Policy":security});
      res.end(type==="application/json"?JSON.stringify(out):out);
    };
    try {
      const p=req.url;
      if (p==="/") return send(fs.readFileSync(path.join(web,"console.html")),200,"text/html; charset=utf-8");
      if (/^\/assets\/[a-z]+[.](js|css)$/.test(p)) return send(fs.readFileSync(path.join(web,p.slice(8))),200,
        p.endsWith(".css")?"text/css":"text/javascript; charset=utf-8");
      let body="";
      for await (const b of req) {
        body+=b;
        if (body.length>2048) return res.destroy();
      }
      const data=body && JSON.parse(body);
      if (p==="/api/system/login" && sessions.has(data.username)) {
        res.setHeader("Set-Cookie","fixture="+data.username+"; HttpOnly; SameSite=Strict; Path=/");
        return send({username:data.username,role:data.username});
      }
      const role=req.headers.cookie?.split("=")[1];
      if (!sessions.has(role)) return send({},401);
      if (p==="/api/system/logout") {
        res.setHeader("Set-Cookie","fixture=; Max-Age=0; Path=/");
        return send({});
      }
      if (p==="/api/console/summary") return send({tenants:2,active:1,accounts:3,checkedAt:new Date()});
      if (p==="/api/tenants" || p==="/api/console/tenants") return send({tenants,serviceHealth:role!=="tenants",channels:["voice"],catalogue:[]});
      const tenant=tenants.find(t=>p==="/api/console/tenants/"+t.id+"/health");
      if (!tenant || req.method!=="POST") return send({},404);
      inspected++;
      if (role==="tenants" || revoked) return send({},403);
      const now=new Date(), service="report-exports";
      const instances=[0,1].map(i=>({
        service, podName:"report-exports-abcdefgh-"+i, podUid:id(11+i), bootId:id(21+i), pid:321+i,
        ready:!(stale && i===1), stale:stale && i===1, supervised:true, controlV2:true,
        canRestart:role==="owner" && tenant.active && !stale,canTerminate:role==="owner" && tenant.active && !stale,
        startedAt:new Date(+now-60000),lastSeen:stale && i===1?new Date(+now-30000):now
      }));
      const events=[
        {kind:"started",service,at:now,podUid:id(11),bootId:id(21),actor:tenant.slug,raw:"sensitive fixture"},
        {kind:"invalid",service,at:now,actor:"sensitive fixture"}
      ];
      let receipt=receipts.get(tenant.id);
      if (data.action==="restart" || data.action==="terminate") {
        commands.push({role,tenantId:tenant.id,...data});
        receipt={requestId:data.requestId,status:"requested",at:now,service,podUid:data.podUid,bootId:data.bootId,
          operation:data.action,reason:data.reason,canCancel:true};
        receipts.set(tenant.id,receipt);
      } else if (receipt?.canCancel && data.action==="cancel-"+receipt.operation && data.requestId===receipt.requestId) {
        commands.push({role,tenantId:tenant.id,...data});
        receipt.status="cancelled";
        receipt.canCancel=false;
      } else if (data.action!=="inspect") return send({},422);
      if (delayed && tenant.active) await new Promise(resolve=>{release=resolve});
      send({tenantId:tenant.id,active:tenant.active,quality:true,channels:["voice"],observedAt:now,events,receipt,
        pending:receipt?.canCancel ? [receipt] : [],
        services:[
          {id:"platform-tenant",name:"Tenant gateway",scope:"shared",status:"ready",summary:"Database ready.",
           instances:[{service:"platform-tenant",podName:"platform-tenant-gateway",podUid:id(30),bootId:id(31),pid:100,
             startedAt:now,lastSeen:now,ready:true,controlV2:true,profiles:[service]}]},
          {id:"workflow",name:"Workflow validator",scope:"shared",status:"unknown",summary:"No report.",instances:[]},
          {id:service,name:"Report exports",scope:"shared",status:stale?"degraded":"ready",summary:"Shared downloads.",instances}
        ]});
    } catch { send({},500); }
  });
  fs.mkdirSync(cache,{recursive:true});
  const dir=fs.mkdtempSync(path.join(cache,"c8-health-"));
  try {
    await new Promise((resolve,reject)=>{server.once("error",reject);server.listen(0,"127.0.0.1",resolve)});
    host="127.0.0.1:"+server.address().port;
    const chrome=process.env.CHROME_BIN || (process.platform==="win32"?"C:/Program Files/Google/Chrome/Application/chrome.exe":"google-chrome");
    child=spawn(chrome,[
      "--headless=new","--no-first-run","--disable-background-networking","--disable-sync","--no-proxy-server",
      "--disable-extensions","--disable-component-update","--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1",
      "--remote-debugging-port=0","--remote-debugging-address=127.0.0.1","--user-data-dir="+dir,"about:blank"
    ],{stdio:"ignore",windowsHide:true});
    let startupError;
    child.on("error",e=>startupError=e);
    const local="127.0.0.1:"+await until(()=>{
      if (startupError) throw startupError;
      const f=path.join(dir,"DevToolsActivePort");
      return fs.existsSync(f) && Number(fs.readFileSync(f,"utf8").split("\n")[0]);
    },"isolated browser");
    const url=new URL(await until(async()=>{
      const targets=await (await fetch("http://"+local+"/json/list",{redirect:"error"})).json();
      return targets.find(t=>t.type==="page" && t.url==="about:blank")?.webSocketDebuggerUrl;
    },"temporary tab"));
    assert.equal(url.host,local);
    socket=new WebSocket(url);
    await new Promise((resolve,reject)=>{socket.onopen=resolve;socket.onerror=reject});
    let seq=0;
    const send=(method,params={})=>new Promise((resolve,reject)=>{
      const id=++seq, timer=setTimeout(()=>reject(Error(method+" timeout")),3000);
      socket.onmessage=({data})=>{
        const msg=JSON.parse(data);
        if (msg.id!==id) return;
        clearTimeout(timer);
        if (msg.error) reject(Error(msg.error.message)); else resolve(msg.result);
      };
      socket.send(JSON.stringify({id,method,params}));
    });
    const read=async expression=>{
      const data=await send("Runtime.evaluate",{expression,returnByValue:true});
      if (data.exceptionDetails) throw Error(data.exceptionDetails.exception.description);
      return data.result.value;
    };
    const wait=exp=>until(()=>read(exp),exp);
    const key=async(key,windowsVirtualKeyCode)=>{
      for (const type of key==="Enter"?["rawKeyDown","char","keyUp"]:["rawKeyDown","keyUp"]) {
        await send("Input.dispatchKeyEvent",{key,code:key,windowsVirtualKeyCode,type,text:type==="char"?"\r":""});
      }
    };
    const enter=()=>key("Enter",13), tab=()=>key("Tab",9);
    const activate=async selector=>{
      const el="document.querySelector("+JSON.stringify(selector)+")";
      await wait(el+"?.offsetHeight && !"+el+".disabled");
      assert.ok(await read(el+".focus(); document.activeElement==="+el),selector);
      await enter();
    };
    const fit=async width=>{
      assert.equal(await read("innerWidth"),width);
      assert.ok(await read("document.documentElement.scrollWidth<=document.documentElement.clientWidth"),"page overflow");
      assert.deepEqual(await read("[...document.querySelectorAll('#service-health *')].filter(e=>e.clientWidth && e.scrollWidth>e.clientWidth+1).map(e=>e.tagName+' '+e.className)"),[]);
    };
    await send("Page.navigate",{url:"http://"+host+"/"});
    for (const [role,width] of [["owner",390],["auditor",1366],["tenants",390]]) {
      await send("Emulation.setDeviceMetricsOverride",{width,height:844,deviceScaleFactor:1,mobile:false});
      await wait("document.querySelector('#operator-login')?.offsetHeight");
      await read("document.querySelector('#operator-login input').focus()");
      await send("Input.insertText",{text:role});
      await tab();
      await send("Input.insertText",{text:"synthetic"});
      await enter();
      await wait("document.querySelector('#tenant-rows button')?.offsetHeight");
      if (width<901) await activate("#menu-toggle");
      await activate("#navigation [data-section=tenants]");
      const before=inspected;
      await activate("#workspace tbody button");
      if (role==="tenants") {
        await wait("document.querySelector('#workspace .form-stack')?.offsetHeight");
        assert.equal(await read("!!document.querySelector('#service-health')"),false);
        assert.equal(inspected,before);
      } else {
        await wait("document.querySelector('#health-toggle')?.offsetHeight");
        assert.equal(await read("document.activeElement.id"),"service-health");
        await activate("#health-toggle");
        await activate("[data-service=report-exports]");
        assert.ok(await read("document.activeElement.matches('.health-detail h3')"));
        await activate(".health-history summary");
        await wait("document.querySelector('.health-history ol')?.offsetHeight");
        const content=await read("document.querySelector('#service-health').innerText");
        for (const fact of ["Pod UID",id(11),id(21),"321","Shared","test0","Process started"]) assert.ok(content.includes(fact),fact);
        assert.ok(!content.includes("sensitive fixture"));
        await fit(width);
        if (role==="owner") {
          await activate(".health-review");
          assert.ok(await read("document.activeElement.matches('.health-confirm select')"));
          await key("ArrowDown",40);
          await tab();
          const submit="document.querySelector('.health-confirm [type=submit]')";
          assert.equal(await read(submit+".disabled"),true);
          await key(" ",32);
          await wait("!"+submit+".disabled");
          await fit(width);
          stale=true;
          await activate("#health-refresh");
          await wait("document.querySelector('.health-review').disabled && document.querySelector('.health-confirm').hidden");
          assert.equal(commands.length,0);
          stale=false;
          await activate("#health-refresh");
          await activate(".health-review");
          await key("ArrowDown",40);
          await tab();
          await key(" ",32);
          await tab();
          assert.ok(await read("document.activeElement==="+submit));
          await enter();
          await wait("document.querySelector('.health-message').innerText.includes('Restart requested')");
          assert.equal(commands.length,1);
          const {requestId,...sent}=commands[0];
          assert.match(requestId,/^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$/);
          assert.deepEqual(sent,{role,tenantId:id(1),action:"restart",reason:"maintenance",service:"report-exports",podUid:id(11),bootId:id(21),impact:"all-tenants"});
          await activate(".health-withdraw");
          await wait("document.querySelector('.health-message').innerText.includes('Restart cancelled')");
          assert.deepEqual(commands[1],{...commands[0],action:"cancel-restart"});
          await activate(".health-terminate");
          assert.ok(await read("document.querySelector('.health-confirm').innerText.includes('Kubernetes can immediately start a replacement')"));
          assert.ok(await read(submit+".disabled"));
          await key("ArrowDown",40);
          await tab();
          await key(" ",32);
          await tab();
          assert.ok(await read("document.activeElement==="+submit));
          await fit(width);
          await enter();
          await wait("document.querySelector('.health-message').innerText.includes('Termination requested')");
          assert.notEqual(commands[2].requestId,requestId);
          assert.deepEqual(commands[2],{...commands[0],action:"terminate",requestId:commands[2].requestId});
          await activate(".health-withdraw");
          await wait("document.querySelector('.health-message').innerText.includes('Termination cancelled')");
          assert.deepEqual(commands[3],{...commands[2],action:"cancel-terminate"});
          delayed=true;
          await activate("#health-refresh");
          await until(()=>release,"in-flight response");
          await activate("#choose-tenant");
          await activate("#picker-list [data-tenant='"+id(2)+"']");
          await activate("#health-toggle");
          await activate("[data-service=report-exports]");
          await activate(".health-history summary");
          delayed=false;
          release();
          await pause(200);
          const second=await read("document.querySelector('#service-health').innerText");
          assert.ok(second.includes("Suspended") && second.includes("test1"));
          assert.ok(!second.includes("test0") && !second.includes(requestId) && !second.includes(commands[2].requestId));
          assert.ok(await read("document.querySelector('.health-review').disabled"));
        } else {
          assert.ok(await read("[...document.querySelectorAll('.health-review,.health-terminate,.health-withdraw')].every(b=>b.hidden && b.disabled)"));
          revoked=true;
          await activate("#health-refresh");
          await wait("document.querySelector('#service-health').innerText.includes('Service access has changed')");
          assert.ok(await read("document.querySelector('#health-refresh').disabled && !document.querySelector('.health-instance,.health-event')"));
          revoked=false;
        }
      }
      await activate("#signout");
      await wait("document.querySelector('#welcome').offsetHeight");
      assert.ok(await read("!document.querySelector('#service-health') && !sessionStorage.length"));
      console.log("Passed",role,width+"px");
    }
    assert.equal(commands.length,4);
    await send("Browser.close");
  } finally {
    release?.();
    socket?.close();
    server.close();
    server.closeAllConnections();
    if (child?.pid && child.exitCode===null) {
      await pause(250);
      if (child.exitCode===null) { child.kill(); await pause(750); }
    }
    assert.equal(path.dirname(dir),cache);
    assert.ok(path.basename(dir).startsWith("c8-health-"));
    fs.rmSync(dir,{recursive:true,force:true,maxRetries:8,retryDelay:200});
  }
}
main().catch(e=>{console.error(e);process.exitCode=1});
