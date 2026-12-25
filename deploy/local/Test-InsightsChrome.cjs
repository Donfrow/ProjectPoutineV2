"use strict";
// ACD-6, EVT-3, BWP-1. Load the real tenant Admin workspace with a
// synthetic signed-in session, independent of installed resources.
const fs=require("node:fs"), path=require("node:path"), http=require("node:http");
const {spawn}=require("node:child_process");
const assert=require("node:assert/strict");
const web=path.resolve(__dirname,"../../cmd/platform/web");
const cache=path.resolve(__dirname,"../../.cache");

async function journey() {
  const by=id=>document.getElementById(id);
  const report=message=>fetch("/qa",{method:"POST",body:message});
  const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms));
  const check=(value,label)=>{if(!value) throw Error(label)};
  async function wait(ready,label,ms=5000) {
    const end=performance.now()+ms;
    while (!ready()) {
      check(performance.now()<end,label);
      await pause(60);
    }
  }
  try {
    const tab=name=>by("navigation").querySelector('[data-section="'+name+'"]');
    const tools=by("core-tools");
    await wait(()=>tab("history")&&!by("admin-refresh").disabled,"admin session");
    tab("history").click();
    await wait(()=>tools.innerText.includes("Active leases")&&tools.innerText.includes("unavailable"),"three independent panels");
    const [queues,delivery,jobs]=tools.querySelectorAll("section");
    check(queues.innerText.includes("Partial counts")&&queues.innerText.includes("Pending · 7"),"bounded queue snapshot");
    check(delivery.innerText.includes("unavailable")&&delivery.querySelector("ul").children.length===0,"unavailable stage shows no counts");
    check(jobs.innerText.includes("Queued · 19")&&!tools.innerText.includes("fixture-private"),"redacted jobs and errors");
    const refresh=delivery.querySelector("button");
    refresh.focus();
    check(document.activeElement===refresh,"keyboard focus");
    refresh.click();
    check(refresh.disabled,"prevent overlapping refreshes");
    await wait(()=>delivery.innerText.includes("Acknowledged but not projected · 8"),"stage recovery");
    check(innerWidth<=520&&document.documentElement.scrollWidth<=innerWidth,"narrow page layout");
    check([...tools.querySelectorAll("section,button,ul")].every(e=>e.scrollWidth<=e.clientWidth+1),"panel layout");
    await wait(()=>[queues,delivery,jobs].every(panel=>panel.innerText.includes("Snapshot expired")&&!panel.querySelector("li")),"30s expiry",33000);
    refresh.click();
    await wait(()=>delivery.innerText.includes("Acknowledged but not projected · 8"),"manual renewal");
    tab("agents").click();
    check(tools.hidden&&!tools.childElementCount,"navigation clears sensitive state");
    tab("history").click();
    await wait(()=>!by("welcome").hidden&&by("admin").hidden,"session revocation");
    check(tools.hidden&&!tools.childElementCount,"revocation clears all panels");
    await report("passed");
  } catch (error) {
    await report("Failed at "+error.message);
  }
}

async function main() {
  let host, browser, timer, complete, reads=0, opens=0;
  const result=new Promise(resolve=>complete=resolve);
  const server=http.createServer((req,res)=>{
    if(req.headers.host!==host) return res.writeHead(403).end();
    const send=(payload,type="application/json",code=200)=>{
      res.writeHead(code,{"Content-Type":type,"Cache-Control":"no-store",
        "Content-Security-Policy":"default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; media-src 'self' blob:; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"});
      res.end(type==="application/json"?JSON.stringify(payload):payload);
    };
    const route=req.url;
    if(req.method==="POST"&&route==="/qa"&&req.headers.origin==="http://"+host) {
      let message="";
      req.on("data",data=>{if(message.length<256) message+=data.toString().slice(0,256)});
      return req.on("end",()=>{send({});complete(message)});
    }
    if(req.method!=="GET") return send({},"application/json",405);
    if(route==="/") return send(fs.readFileSync(path.join(web,"index.html"),"utf8").replace("</head>",'<script src="/qa.js" defer></script></head>'),"text/html; charset=utf-8");
    if(route==="/qa.js") return send("("+journey+")()","application/javascript; charset=utf-8");
    if(/^\/assets\/[a-z-]+\.(js|css)$/.test(route)&&fs.existsSync(path.join(web,route.slice(8))))
      return send(fs.readFileSync(path.join(web,route.slice(8))),route.endsWith(".js")?"application/javascript; charset=utf-8":"text/css");
    if(route==="/api/session") return send({tenantId:"synthetic",tenantSlug:"demo",userId:"example",displayName:"Example",role:"admin"});
    if(route==="/api/admin") return send({agents:[],queues:[],interactions:[]});
    if(route==="/api/admin/services") {
      opens++;
      return send({"queue-insights":true,"delivery-health":true,"worker-health":true});
    }
    if(route==="/api/admin/history") return send({events:[]});
    const base={observedAt:new Date(),truncated:false};
    if(route==="/api/admin/queue-insights") return send({...base,truncated:true,queuesWithWork:2,pending:7,
      oldestPendingSeconds:70,callbacksWaiting:0,offered:3,connecting:1,active:12,wrapUp:1,
      occupiedSlots:14,exclusiveAssignments:3,digitalCeiling:24});
    if(route==="/api/admin/delivery-health") {
      if(++reads===1) return send({error:"fixture-private"},"application/json",503);
      return send({...base,pendingIntake:0,oldestHandoffSeconds:null,eventsChecked:100,awaitingPublication:4,awaitingProjection:8});
    }
    if(route==="/api/admin/worker-health") {
      if(opens>1) return send({},"application/json",401);
      return send({...base,queued:19,retry:1,dueNow:2,leased:2,expiredLeases:1,failed:1,payload:"fixture-private"});
    }
    return send({},"application/json",404);
  });
  fs.mkdirSync(cache,{recursive:true});
  const dir=fs.mkdtempSync(path.join(cache,"c9-insights-"));
  try {
    await new Promise((resolve,reject)=>{server.once("error",reject);server.listen(0,"127.0.0.1",resolve)});
    // The application reserves a literal loopback IP for System Admin.
    host="localhost:"+server.address().port;
    const chrome=process.env.CHROME_BIN||(process.platform==="win32"?"C:/Program Files/Google/Chrome/Application/chrome.exe":"google-chrome");
    browser=spawn(chrome,["--headless=new","--no-first-run","--window-size=420,844","--disable-sync",
      "--disable-background-networking","--no-proxy-server","--disable-extensions","--disable-component-update",
      "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost","--user-data-dir="+dir,"http://"+host+"/"],
      {windowsHide:true,stdio:"ignore"});
    browser.on("error",error=>complete(error.message));
    timer=setTimeout(()=>complete("Browser timeout"),48000);
    assert.equal(await result,"passed");
    assert.equal(opens,2);
    assert.equal(reads,4);
    console.log("Passed tenant Admin diagnostics, recovery, 30s expiry and revocation");
  } finally {
    clearTimeout(timer);
    if(browser?.pid&&browser.exitCode===null) await new Promise(resolve=>{
      browser.once("exit",resolve);
      browser.kill();
      setTimeout(resolve,1500).unref();
    });
    server.close();
    server.closeAllConnections();
    assert.equal(path.dirname(dir),cache);
    assert.ok(path.basename(dir).startsWith("c9-insights-"));
    fs.rmSync(dir,{recursive:true,force:true,maxRetries:8,retryDelay:200});
  }
}
main().catch(error=>{console.error(error.message);process.exitCode=1});
