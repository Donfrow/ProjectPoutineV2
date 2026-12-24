"use strict";
// Browser layout and asynchronous state checks with synthetic responses.
// TestCallbackNextPositionHTTP separately verifies the actual session and role gates.
const fs = require("node:fs");
const path = require("node:path");
const {execFileSync} = require("node:child_process");
const {pathToFileURL} = require("node:url");
const dir = fs.mkdtempSync(path.join(require("node:os").tmpdir(),"ppv2-position-"));
const web = path.resolve(__dirname,"../../cmd/platform/web");
function exercise(){
  let queries=0;
  const taskId="00000000-0000-4000-8000-000000000001";
  window.fetch=async (url, request)=>{
    if(url==="/api/session")return Response.json({role:"agent",displayName:"Fixture",tenantName:"Local"});
    if(url==="/api/agent")return Response.json({available:true});
    if(url!=="/api/agent/position" || JSON.parse(request.body).taskId!==taskId) return Response.error();
    const query=++queries;
    if(query===2) await new Promise(resolve=>setTimeout(resolve,100));
    const age = query === 4 ? 31000 : query === 5 ? 29800 : 0;
    return Response.json({State:"pending",Position:query,SnapshotAt:new Date(Date.now()-age).toISOString(),Wait:{Available:query!==3,Seconds:45}});
  };
  window.addEventListener("load",async ()=>{
    const wait=ms=>new Promise(resolve=>setTimeout(resolve,ms));
    await wait(100);
    const form=document.getElementById("queue-position"),input=document.getElementById("position-task");
    const result=()=>document.getElementById("position-result").textContent;
    form.parentElement.open=true;
    input.focus();
    if(document.activeElement!==input||innerWidth!==390||document.documentElement.scrollWidth>innerWidth)return;
    input.value=taskId;
    form.requestSubmit();
    await wait(50);
    if(!result().includes("position 1. Estimated wait 45 seconds"))return;
    form.requestSubmit();
    form.requestSubmit();
    await wait(200);
    if(!result().includes("position 3. Wait estimate unavailable"))return;
    form.requestSubmit();
    await wait(50);
    if(!result().includes("Position unavailable"))return;
    form.requestSubmit();
    await wait(50);
    if(!result().includes("position 5."))return;
    await wait(250);
    if(!result().includes("Estimate expired"))return;
    input.dispatchEvent(new Event("input"));
    if(result()==="") parent.document.body.dataset.position="passed";
  });
}
try {
 const html=fs.readFileSync(path.join(web,"index.html"),"utf8")
   .replace('<link rel="stylesheet" href="/assets/app.css">',()=>"<style>"+fs.readFileSync(path.join(web,"app.css"),"utf8")+"</style>")
   .replace('<script src="/assets/app.js" defer></script>',()=>"<script>("+exercise.toString()+")()</script>")
   .replace("</body>",()=>"<script>"+fs.readFileSync(path.join(web,"app.js"),"utf8")+"</script></body>");
 const file=path.join(dir,"test.html");
 fs.writeFileSync(file,'<body><iframe width="390" height="844" srcdoc="'+html.replaceAll("&","&amp;").replaceAll('"',"&quot;")+'"></iframe></body>');
 const out=execFileSync("C:/Program Files/Google/Chrome/Application/chrome.exe",["--headless=new","--disable-background-networking","--disable-sync","--no-first-run",
 "--user-data-dir="+path.join(dir,"profile"),"--virtual-time-budget=1500","--dump-dom",pathToFileURL(file).href],
 {windowsHide:true,encoding:"utf8",timeout:20000,maxBuffer:2<<20});
 if(!out.includes('<body data-position="passed">')) throw Error("Agent position UI failed");
 console.log("Passed synthetic Agent view at 390px, focus, wait fallback and stale-response suppression");
} finally {fs.rmSync(dir,{recursive:true,force:true,maxRetries:5});}
