"use strict";
// Dedicated temporary profile. Chrome's logical origins stay fixed while the
// transport connects only to the two caller-owned loopback port forwards.
const {spawn} = require("node:child_process");
const https = require("node:https");
const tls = require("node:tls");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const {setTimeout:sleep} = require("node:timers/promises");
const system = "https://127.0.0.1:28444";
const tenant = "https://localhost:28443";
const roles = ["system","agent","supervisor","reporting","quality","admin"];

function forward(r, origin, port, ca) {
  const u = new URL(r.url);
  const headers = new Headers(r.headers);
  const prefix = origin === system ? "/api/system/" : "/api/";
  if (u.origin !== origin || u.username || u.password || u.hash ||
      (headers.has("origin") && headers.get("origin") !== origin) ||
      (r.method !== "GET" && !(r.method === "POST" &&
        [prefix+"login",prefix+"logout"].includes(u.pathname) && headers.get("origin") === origin))) {
    throw Error("Unexpected browser request");
  }
  const outgoing = {Host:u.host};
  for (const name of ["origin","content-type","accept","cookie"]) {
    if (headers.has(name)) outgoing[name] = headers.get(name);
  }
  const data = Buffer.from(r.postData || "");
  if (r.method === "POST") outgoing["Content-Length"] = data.length;
  return new Promise((resolve,reject) => {
    const req = https.request({
      hostname:"127.0.0.1", port, path:u.pathname+u.search, method:r.method, agent:false,
      ca, rejectUnauthorized:true, servername:origin === tenant ? "localhost" : "",
      checkServerIdentity:(_,cert) => tls.checkServerIdentity(u.hostname,cert), headers:outgoing
    }, res => {
      const chunks = [];
      let length = 0;
      res.on("error",reject).on("data",chunk => {
        length += chunk.length;
        if (length > 4 << 20) res.destroy(new Error("Oversized response"));
        else chunks.push(chunk);
      }).on("end",() => {
        if (!res.complete || (res.statusCode >= 300 && res.statusCode < 400)) return reject(Error("Invalid response"));
        const responseHeaders = [];
        for (let i=0; i<res.rawHeaders.length; i+=2) {
          const name = res.rawHeaders[i];
          if (!/^(connection|keep-alive|transfer-encoding)$/i.test(name)) {
            responseHeaders.push({name,value:res.rawHeaders[i+1]});
          }
        }
        resolve({responseCode:res.statusCode,responseHeaders,body:Buffer.concat(chunks).toString("base64")});
      });
    });
    req.on("error",reject).setTimeout(8000,() => req.destroy(Error("Timeout"))).end(data);
  });
}

module.exports = async function acceptBrowser({tenantPort,systemPort,ca,slug,password,emails,tenantOnly=false}) {
  const selected=tenantOnly?roles.filter(r=>r!=="system"):roles;
  const {V2_TEST_SYSTEM_USERNAME:username,V2_TEST_SYSTEM_PASSWORD:systemPassword} = process.env;
  if (!tenantOnly && (!username || !systemPassword)) throw Error("Set V2_TEST_SYSTEM_USERNAME and V2_TEST_SYSTEM_PASSWORD for a System Admin test account with a non-temporary password.");
  if (![tenantPort,systemPort].every(p=>Number.isInteger(p) && p>0 && p<=65535) ||
      tenantPort === systemPort || !ca?.length || !slug || !password) throw Error("Browser configuration unavailable");
  const dir = fs.mkdtempSync(path.join(os.tmpdir(),"ppv2-browser-"));
  let chrome, socket, failed = false, phase = "startup", origin = system, anonymous = false;
  const waiting = new Map(), success = new Set();
  const until = async fn => {
    const end = Date.now()+15000;
    do {
      if (failed) throw Error();
      if (await fn()) return;
      await sleep(50);
    } while (Date.now()<end);
    throw Error();
  };
  try {
    const env = {...process.env};
    delete env.V2_TEST_SYSTEM_USERNAME;
    delete env.V2_TEST_SYSTEM_PASSWORD;
    chrome = spawn("C:/Program Files/Google/Chrome/Application/chrome.exe",[
      "--headless=new","--no-first-run","--disable-background-networking","--disable-sync","--no-proxy-server",
      "--host-resolver-rules=MAP * ~NOTFOUND","--remote-debugging-port=0","--remote-debugging-address=127.0.0.1",
      "--user-data-dir="+dir,"about:blank"
    ],{windowsHide:true,stdio:"ignore",env});
    chrome.on("error",()=>{failed=true});
    const file = path.join(dir,"DevToolsActivePort");
    await until(()=>fs.existsSync(file) && Number(fs.readFileSync(file,"utf8").split("\n")[0]));
    const local = "127.0.0.1:"+Number(fs.readFileSync(file,"utf8").split("\n")[0]);
    let url;
    await until(async()=>{
      const res = await fetch("http://"+local+"/json/list",{redirect:"error",signal:AbortSignal.timeout(3000)});
      url = (await res.json()).find(p=>p.type==="page" && p.url==="about:blank")?.webSocketDebuggerUrl;
      return url;
    });
    if (new URL(url).host!==local || new URL(url).protocol!=="ws:") throw Error();
    socket = new WebSocket(url);
    socket.onerror = ()=>{failed=true};
    await until(()=>socket.readyState===WebSocket.OPEN);
    let seq = 0;
    const send = (method,params={}) => new Promise((resolve,reject)=>{
      const id = ++seq;
      const timeout = setTimeout(()=>{waiting.delete(id); reject(Error())},10000);
      waiting.set(id,{resolve,reject,timeout});
      socket.send(JSON.stringify({id,method,params}));
    });
    async function intercept({requestId,request}) {
      const current = origin;
      // Fetch interception can occur before Chrome attaches HttpOnly cookies.
      if(new URL(request.url).origin===current && !new Headers(request.headers).has("cookie")){
        const {cookies}=await send("Network.getCookies",{urls:[request.url]});
        const name=current===system?"__Host-poutine-system":"__Host-poutinev2";
        const c=cookies.find(c=>c.name===name && c.domain===new URL(current).hostname && c.secure && c.httpOnly && c.sameSite==="Strict");
        if(c)request.headers.Cookie=c.name+"="+c.value;
      }
      const result = await forward(request,current,current===system ? systemPort : tenantPort,ca);
      if(result.responseCode!==200)console.log("Browser status",phase,new URL(request.url).pathname.replace(/[^a-z/].*$/,""),result.responseCode);
      await send("Fetch.fulfillRequest",{requestId,...result});
      if(new URL(request.url).pathname===(current===system?"/api/system/session":"/api/session") && result.responseCode===401)anonymous=current;
      if (current===origin && result.responseCode===200) success.add(new URL(request.url).pathname);
    }
    socket.onmessage = ({data})=>{
      const m = JSON.parse(data);
      if (m.method==="Fetch.requestPaused") intercept(m.params).catch(()=>{console.log("Request blocked",phase,m.params.request.method,new URL(m.params.request.url).pathname.replace(/[^a-z/].*$/,""));failed=true});
      const p = waiting.get(m.id);
      if (!p) return;
      waiting.delete(m.id);
      clearTimeout(p.timeout);
      if (m.error) p.reject(Error()); else p.resolve(m.result);
    };
    const read = async expression => (await send("Runtime.evaluate",{expression,returnByValue:true})).result.value;
    async function key(key,windowsVirtualKeyCode) {
      for (const type of key==="Enter" ? ["rawKeyDown","char","keyUp"] : ["rawKeyDown","keyUp"]) {
        await send("Input.dispatchKeyEvent",{key,code:key,windowsVirtualKeyCode,type,text:type==="char"?"\r":""});
      }
    }
    await send("Fetch.enable",{patterns:[{urlPattern:"*"}]});
    await send("Emulation.setDeviceMetricsOverride",{width:390,height:844,deviceScaleFactor:1,mobile:false});
    for (const role of selected) {
      const op = role==="system";
      origin = op ? system : tenant;
      phase = role+" login form";
      if (op || role==="agent") await send("Page.navigate",{url:origin+"/"});
      const form = op ? "operator-login" : "tenant-login";
      const visible = id => read("location.origin==="+JSON.stringify(origin)+" && document.getElementById('"+id+"')?.getClientRects().length");
      const settled=()=>read((op?"!document.querySelector('main[aria-busy=true]')":"!busy")+" && !document.querySelector('#"+form+" button[type=submit]').disabled && !document.querySelector('#signout').disabled");
      await until(async()=>anonymous===origin && await visible(form) && await settled());
      success.clear();
      phase = role+" keyboard sign-in";
      await read("document.querySelector('#"+form+" input').focus()");
      for (const text of op ? [username,systemPassword] : [slug,emails[role],password]) {
        await send("Input.insertText",{text});
        await key("Tab",9);
      }
      if (await read("document.activeElement.type") !== "submit") throw Error();
      phase=role+" submit";
      await key("Enter",13);
      const endpoint = "/api/"+(op?"tenants":role);
      await until(async()=>success.has(endpoint) && (op ? success.has("/api/system/login") : success.has("/api/login") && success.has("/api/session")) && await visible(role) && await settled());
      phase = role+" layout";
      if (!await read("innerWidth===390 && document.documentElement.scrollWidth<=innerWidth")) throw Error();
      phase = role+" signout";
      await read("document.querySelector('#signout').focus()");
      await key("Enter",13);
      await until(()=>success.has(op?"/api/system/logout":"/api/logout") && visible(form));
      console.log("PASS 390px keyboard",role,endpoint,"and signout");
    }
    await send("Browser.close");
    return [...selected];
  } catch {
    // Never propagate a DevTools request, session cookie or backend body.
    throw Error("Browser acceptance failed during "+phase);
  } finally {
    for (const p of waiting.values()) clearTimeout(p.timeout);
    socket?.close();
    if (chrome && chrome.exitCode===null) {
      await sleep(350);
      if (chrome.exitCode===null) {chrome.kill(); await sleep(600)}
    }
    fs.rmSync(dir,{recursive:true,force:true,maxRetries:5});
  }
};
