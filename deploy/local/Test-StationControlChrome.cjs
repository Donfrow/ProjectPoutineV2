"use strict";
// Exercise the shipped pages with deterministic replies. The --telephony
// deployment independently authenticates each operation against PostgreSQL.
const fs = require("node:fs");
const path = require("node:path");
const {pathToFileURL} = require("node:url");
const {execFileSync} = require("node:child_process");
const web = path.resolve(__dirname,"../../cmd/platform/web");
const cache = path.resolve(__dirname,"../../.cache");

function exercise(role) {
  const tenant = {id:"deb21a59-0991-476b-b36e-b9cd9d51bf02",slug:"phone-qa",name:"Phones",active:true};
  const user = "32cc5579-f378-4edb-a45d-07a0406e9747";
  const station = "74866de9-e23d-45ef-849d-cd5a6c72256b";
  const generation = "3b96ad92-b85e-4d77-bbd0-49a7f3a01e67";
  const roster = "/api/console/tenants/"+tenant.id+"/stations";
  const by = id => document.getElementById(id);
  const check = (v,step) => {if(!v)throw Error(step)};
  const wait = (ms=75) => new Promise(resolve=>setTimeout(resolve,ms));
  const date = seconds => new Date(Date.now()+seconds*1000).toISOString();
  let released=false, confirmed=false, tab;
  window.confirm = msg => (confirmed=msg.includes(station)&&msg.includes(tenant.slug));
  window.fetch = async (url,options={}) => {
    const body=options.body && JSON.parse(options.body);
    if(url==="/api/system/session")return Response.json({username:"qa",role:"telephony"});
    if(url==="/api/console/summary")return Response.json({tenants:1,active:1,accounts:1,checkedAt:date(0)});
    if(url==="/api/tenants"||url==="/api/console/tenants")return Response.json({tenants:[tenant]});
    if(url===roster+"/"+station+"/release"){
      released=confirmed && body.generation===generation && body.reason==="stuck";
      return new Response(null,{status:released?204:409});
    }
    if(url===roster||url===roster+"?q=2200")return Response.json({
      asOf:date(0),next:"",items:[{displayName:"Alex",email:"alex@example.invalid",stationId:station,userId:user,
        extension:"2200",realm:"phones.example.invalid",registration:"registered",observedAt:date(-1),
        registrationExpiresAt:date(0.8),leaseGeneration:released?"":generation,leaseExpiresAt:date(40),canRelease:!released}]
    });
    if(url==="/api/session")return Response.json({role:"agent",userId:user,tenantId:tenant.id,displayName:"Alex",tenantName:tenant.name});
    if(url==="/api/agent")return Response.json({available:false,assignments:[]});
    if(url==="/api/agent/phone/lease"){
      check(body.tenantId===tenant.id && body.userId===user && /^[a-f0-9]{64}$/.test(body.holder),"account and holder");
      if(body.action==="status")tab=body.holder;
      check(tab===body.holder,"tab changed");
      if(body.action==="status"||body.action==="release"){
        released=body.action==="release" && body.generation===generation;
        return Response.json({state:"free",canRelease:true});
      }
      if(body.action==="acquire")return Response.json({state:"mine",generation,expiresAt:date(45),canRelease:true});
    }
    return Response.json({},{status:404});
  };
  addEventListener("load",async()=>{
    try{
      await wait();
      if(role==="agent"){
        const panel=by("agent-phone"),use=by("agent-phone-use"),release=by("agent-phone-release");
        check(panel.offsetWidth>0,"hidden panel");
        panel.querySelector("summary").click();await wait();
        use.focus();check(document.activeElement===use&&!use.disabled&&release.disabled,"acquire focus");
        use.click();await wait();
        check(!release.disabled&&use.disabled&&by("agent-phone-state").textContent.includes("This tab"),"acquire");
        release.click();await wait();
        check(released&&release.disabled&&!use.disabled,"release");
      }else{
        by("menu-toggle").click();
        const stations=document.querySelector('[data-section="stations"]');
        stations.focus();check(document.activeElement===stations,"station navigation");
        stations.click();await wait();
        by("choose-tenant").click();await wait();
        const pin=by("picker-list").querySelector("[data-tenant]");
        pin.click();await wait();
        const search=document.querySelector(".station-search input");
        search.value="2200";search.form.requestSubmit();await wait();
        const row=document.querySelector(".station-roster tbody tr");
        check(row.textContent.includes("Alex")&&row.textContent.includes("2200")&&row.textContent.includes("Registered"),"roster");
        const reason=row.querySelector("select"),release=row.querySelector("button");
        reason.focus();check(document.activeElement===reason&&release.disabled,"reason gate");
        reason.value="stuck";reason.dispatchEvent(new Event("change"));
        release.click();await wait();
        const results=()=>document.querySelector(".station-roster").textContent;
        check(released&&results().includes("No active lease")&&results().includes("Registered"),"audited release");
        await wait(1100);
        check(results().includes("Unknown"),"local evidence expiry");
      }
      check(document.documentElement.scrollWidth<=innerWidth+1,"page overflow "+document.documentElement.scrollWidth);
      parent.document.body.dataset[role]="passed";
    }catch(e){parent.document.body.dataset[role]=e.message}
  });
}

fs.mkdirSync(cache,{recursive:true});
const dir=fs.mkdtempSync(path.join(cache,"station-browser-"));
try {
  const read = name => fs.readFileSync(path.join(web,name),"utf8");
  const frames=["system","agent"].map(role=>{
    const scripts=[];
    const html=read(role==="system"?"console.html":"index.html")
      .replace(/<link rel="stylesheet" href="\/assets\/([\w.-]+)">/g,(_,name)=>"<style>"+read(name)+"</style>")
      .replace(/<script (?:defer )?src="\/assets\/([\w.-]+)"(?: defer)?><\/script>/g,(_,name)=>{
        scripts.push("<script>"+read(name)+"</script>");
        return "";
      })
      .replace("<head>",'<head><meta http-equiv="Content-Security-Policy" content="default-src \'none\'; script-src \'unsafe-inline\'; style-src \'unsafe-inline\'">')
      .replace("</body>",()=>"<script>("+exercise+")('"+role+"')</script>"+scripts.join("")+"</body>");
    return '<iframe width="390" height="844" srcdoc="'+html.replaceAll("&","&amp;").replaceAll('"',"&quot;")+'"></iframe>';
  });
  const file=path.join(dir,"test.html");
  fs.writeFileSync(file,"<body>"+frames.join("")+"</body>");
  const chrome=process.env.CHROME_BIN||(process.platform==="win32"?"C:/Program Files/Google/Chrome/Application/chrome.exe":"google-chrome");
  const out=execFileSync(chrome,["--headless=new","--disable-gpu","--disable-background-networking","--disable-sync","--no-first-run",
    "--host-resolver-rules=MAP * ~NOTFOUND","--disable-extensions","--disable-component-update","--no-proxy-server",
    "--user-data-dir="+path.join(dir,"profile"),"--virtual-time-budget=2800","--dump-dom",pathToFileURL(file).href],
    {windowsHide:true,encoding:"utf8",timeout:20000,maxBuffer:6<<20});
  const status=out.match(/<body[^>]*>/)?.[0]??"";
  if(!status.includes('data-system="passed"')||!status.includes('data-agent="passed"'))throw Error("Station UI check failed "+status);
  console.log("Passed 390px Agent and System Admin station controls, focus, reason gate, refresh and expiry.");
} finally {
  if(path.dirname(dir)===cache && fs.realpathSync(dir)===dir && path.basename(dir).startsWith("station-browser-")){
    fs.rmSync(dir,{recursive:true,force:true,maxRetries:8,retryDelay:200});
  }
}
