"use strict";
// Browser layout and asynchronous state checks with synthetic responses.
// TestDigitalReportingHTTP separately verifies the actual session and role gates.
const fs = require("node:fs");
const path = require("node:path");
const {execFileSync} = require("node:child_process");
const {pathToFileURL} = require("node:url");
const dir = fs.mkdtempSync(path.join(require("node:os").tmpdir(),"ppv2-report-"));
const web = path.resolve(__dirname,"../../cmd/platform/web");
function exercise(){
 let clicked=false, downloaded=false, requested=false, callback;
 const by=id=>document.getElementById(id);
 const metric={averageSeconds:20,measured:2};
 const from="2026-11-01T04:00:00Z",to="2026-11-02T05:00:00Z";
 HTMLAnchorElement.prototype.click=function(){clicked=this.href.startsWith("blob:")&&this.download==="queue-report.csv"};
 window.fetch=async(url,req)=>{
   if(url==="/api/session")return Response.json({role:"reporting",displayName:"Fixture",tenantName:"Local"});
   if(url.startsWith("/api/reporting?")){
     const q=new URL(url,"https://fixture.invalid").searchParams;
     requested=q.get("from")==="2026-11-01"&&q.get("to")==="2026-11-02"&&q.get("zone")==="America/New_York";
     return Response.json({from,to,asOf:to,entered:1,completed:1,acceptedLegs:2,queueVisits:2,wait:metric,handling:metric,wrapUp:metric,
       metricVersion:"3.44.1",reviews:{segments:1,submitted:1,average:90},queues:[],callbackLifecycle:true});
   }
   if(url==="/api/reporting/callback-queues")return Response.json({queues:[{id:"q",name:"Local queue"}]});
   if(url.startsWith("/api/reporting/callbacks?")){callback=new URL(url,"https://fixture.invalid").searchParams;return Response.error()}
   if(url==="/api/reporting/exports"&&JSON.parse(req.body).zone==="America/New_York"&&req.method==="POST") return Response.json({id:"snapshot"});
   if(url==="/api/reporting/exports/snapshot"){downloaded=true;return new Response("test",{headers:{"Content-Type":"text/csv"}})}
   return Response.error();
 };
 window.addEventListener("load",async()=>{
   const wait=()=>new Promise(done=>setTimeout(done,100));
   const stage=x=>parent.document.body.dataset.report=x;
   await wait();
   const form=by("report-form");
   stage("layout-"+innerWidth+"-"+document.documentElement.scrollWidth);
   if(innerWidth!==390||document.documentElement.scrollWidth>innerWidth)return;
   form.elements.zone.focus();
   if(document.activeElement!==form.elements.zone)return;
   form.elements.zone.value="America/New_York";
   form.elements.from.value="2026-11-01";
   form.elements.to.value="2026-11-02";
   form.requestSubmit();
   await wait();
   stage("render-"+by("report-status").textContent);
   if(!requested||by("report-data").hidden||!by("report-legs").textContent.includes("90%"))return;
   const queue=by("reporting-callback-queue");
   queue.value="q";
   queue.dispatchEvent(new Event("change",{bubbles:true}));
   await wait();
   stage("callback");
   if(callback?.get("from")!==from||callback?.get("to")!==to)return;
   const button=by("report-export");
   button.focus();
   if(document.activeElement!==button)return;
   button.click();await wait();
   stage(clicked&&downloaded?"passed":"download");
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
 if(!out.includes('<body data-report="passed">')) throw Error("Report UI failed at "+out.match(/data-report="([^"]*)"/)?.[1]);
 console.log("Passed Reporting at 390px, focus, DST callback boundaries and CSV action");
} finally {fs.rmSync(dir,{recursive:true,force:true,maxRetries:5});}

