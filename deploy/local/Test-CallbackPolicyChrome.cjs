"use strict";
// Role-specific browser checks with synthetic responses. The Go integration tests cover authorization.
const fs = require("node:fs");
const path = require("node:path");
const {execFileSync} = require("node:child_process");
const {pathToFileURL} = require("node:url");
const dir = fs.mkdtempSync(path.join(require("node:os").tmpdir(),"ppv2-policy-"));
const web = path.resolve(__dirname,"../../cmd/platform/web");
function exercise(role) {
  const live=role==="connected";
  if(live)role="agent";
  const deadline=new Date(Date.now()+25000).toISOString();
  let pending;
  const field=id=>document.getElementById(id);
  const queue="00000000-0000-4000-8000-000000000001";
  const agent="00000000-0000-4000-8000-000000000002";
  const now=new Date().toISOString();
  const directory={queues:[{id:queue,name:"English"}],agents:[{id:agent,displayName:"A",email:"a@example.test"}]};
  let saved,submitted,alertRule,fail=false;
  window.fetch=async (url,req={})=>{
    if(url==="/api/session")return Response.json({role,displayName:"Fixture",tenantName:"Local"});
    if(url==="/api/admin")return Response.json(directory);
    if(url==="/api/admin/workflows")return Response.json({workflows:[{id:agent,role:"callbackAlert",channel:"digital",active:2,name:"Reminder"}]});
    if(url==="/api/admin/callback-alerts"){
      if(req.method==="POST"){
        alertRule=JSON.parse(req.body);
        return Response.json({...alertRule,version:1});
      }
      return Response.json({bindings:[{binding:agent,queue}],rules:[]});
    }
    if(live&&url.endsWith("/callback/browser/poll"))return Response.json({...JSON.parse(req.body),deadline,state:"pending"});
    if(url.endsWith("/callback/reservation"))return Response.json({reservation:live?{
      state:"connected",platformFault:true,attemptId:queue,interactionId:agent,deadline,
      browser:{active:true,revision:3,endSupported:true,requestId:agent},
      callLater:{policyRevision:7,delayMinutes:15,attemptNumber:1,maxAttempts:3,reasons:[{id:queue,name:"Requested"}]}
    }:null});
    if(url==="/api/admin/callback-policy"){
      if(req.method==="PUT"){
        saved=JSON.parse(req.body);
        return Response.json({...saved,revision:1});
      }
      return Response.json({revision:0});
    }
    if(url==="/api/supervisor")return Response.json({asOf:now,queues:directory.queues});
    if(url.endsWith("/callback-pauses"))return fail ? Response.json({},{status:403}) :
      Response.json({pauses:[{queueId:queue,interactionId:agent,reasonLabel:"Requested",note:"<b>Private</b>",dueAt:now,deferredAt:now}]});
    if(url==="/api/agent"&&live&&!submitted)return Response.json({available:false,callbackReserved:true});
    if(url==="/api/agent")return Response.json(submitted?{available:true}:{available:false,callbackReserved:true,callbackWrap:{
      state:"callback_wrap_up",interactionId:agent,attemptId:queue,queueId:queue,revision:4,dispositions:[],
      callLater:{delayMinutes:15,attemptNumber:1,maxAttempts:3,reasons:[{id:queue,name:"Requested"}],allowFreeText:true,allowNote:true,allowCustomTime:true}}});
    if(url.endsWith("/call-later")){
      if(live&&!pending){
        pending=JSON.parse(req.body);
        return Response.json({outcome:"pending",interactionId:agent,requestId:pending.requestId},{status:202});
      }
      submitted=JSON.parse(req.body);
      if(live)return Response.json({outcome:"replayed",interactionId:agent,revision:6,deferredAt:now,dueAt:new Date(Date.now()+900000).toISOString()});
      return Response.json({outcome:"stored",interactionId:agent,revision:5,deferredAt:now,dueAt:new Date(Date.now()+600000).toISOString()});
    }
    return Response.error();
  };
  const check=(ok,reason)=>{if(!ok)throw Error(reason);};
  const wait=()=>new Promise(resolve=>setTimeout(resolve,100));
  window.addEventListener("load",async()=>{
    try{
      await wait();
      for(let retry=0;retry<8&&(
        (live&&field("callback-choices").hidden)||
        (!live&&role!=="admin"&&field(role+"-pauses").hidden)||
        (role==="admin"&&!document.querySelector('[data-section="callbacks"]'))
      );retry++)await wait();
      if(live){
        const panel=field("callback-choices"), send=field("callback-live-later");
        check(!field("callback-fault-banner").hidden&&!panel.hidden&&!panel.open&&!send.hidden,"live disclosure");
        panel.open=true;
        send.click();
        check(!pending&&field("notice").textContent==="Choose a callback reason.","required selection");
        await wait();
        field("callback-why").value=queue;
        send.click();await wait();
        check(pending?.wrapRevision===4&&pending.reasonId===queue&&pending.policyRevision===7&&field("callback-inputs").disabled,"pending");
        await new Promise(resolve=>setTimeout(resolve,1200));
        check(submitted?.requestId===pending.requestId&&panel.hidden&&!field("callback-note").value,"live settlement");
      }else if(role==="admin"){
        document.querySelector('[data-section="callbacks"]').click();
        await wait();
        const editor=field("callback-policy-editor");
        for(let n=0;n<8&&!editor.querySelector("button");n++)await wait();
        const add=label=>[...editor.querySelectorAll("button")].find(el=>el.textContent===label).click();
        for(const [label,value] of [["Add reason","Requested"],["Add reason","Busy"],["Add reason list","Standard"]]){
          add(label);
          const input=document.activeElement;
          check(input.tagName==="INPUT","name focus");
          input.value=value;
          input.dispatchEvent(new Event("input"));
        }
        for(const panel of editor.querySelectorAll("details"))panel.open=true;
        await wait();
        const list=editor.querySelectorAll("details")[2];
        list.querySelector("input[type=checkbox]").click();
        list.querySelector("input[type=checkbox]:not(:checked)").click();
        add("Down");
        for(const panel of [...editor.querySelectorAll("details")].slice(3))
          panel.querySelector("input[type=checkbox]").click();
        check(document.documentElement.scrollWidth<=390,"admin width");
        field("callback-policy-form").requestSubmit();
        await wait();
        check(saved?.lists[0].reasonIds[0]===saved.reasons[1].id && saved.queues[0].listIds[0]===saved.lists[0].id &&
          saved.freeTextAgents[0]===agent && field("callback-policy-status").textContent.includes("Revision 1"),"policy save");
        const form=field("callback-alert-form"), f=form.elements;
        f.workflowId.value=agent;
        f.opens.value="2030-01-01T09:00";
        f.closes.value="2030-01-01T17:00";
        f.enabled.checked=true;
        f.weekly.click();
        f.weeklyZone.value="America/Toronto";
        field("callback-weekly-add").click();
        form.requestSubmit();await wait();
        check(!alertRule&&field("notice").textContent.includes("overlap"),"weekly overlap");
        field("callback-weekly-list").lastElementChild.querySelector("button").click();
        const row=field("callback-weekly-list").firstElementChild;
        row.elements[1].value="22:00";
        row.elements[2].value="02:00";
        row.elements[3].click();
        f.weeklyHolidays.value="2030-01-04,2030-01-07";
        f.standard.click();
        f.workflowThreshold.value="7";
        f.campaignThreshold.value="3";
        f.workflowVariable.value="reminder";
        form.requestSubmit(); await wait();
        check(alertRule?.revision===2&&alertRule.binding===agent&&alertRule.version===0&&alertRule.enabled&&
          alertRule.weekly?.zone==="America/Toronto"&&alertRule.weekly.intervals[0].day===1&&alertRule.weekly.intervals[0].overnight&&alertRule.weekly.holidays.length===2&&alertRule.standard&&alertRule.workflowThreshold===7&&alertRule.campaignThreshold===3&&alertRule.workflowVariable==="reminder"&&
          alertRule.trigger==="position"&&field("callback-alert-version").textContent.includes("Version 1"),"alert save");
      }else{
        const panel=field(role+"-pauses");
        check(!panel.hidden,"pauses hidden");
        panel.open=true; await wait();
        check(panel.textContent.includes("<b>Private</b>")&&!panel.querySelector("b"),"note");
        panel.open=false; await wait();
        check(!panel.textContent.includes("Private"),"clear note");
        fail=true; panel.open=true; await wait();
        check(panel.textContent.includes("unavailable"),"revocation");
        if(role==="agent"){
          const send=document.querySelector('[data-action="call-later"]');
          send.click();
          check(!submitted&&document.activeElement===field("callback-why"),"required reason");
          await wait();
          field("callback-why").value="custom";
          field("callback-why").dispatchEvent(new Event("change"));
          field("callback-other").value="Try again";
          field("callback-note").value="Private";
          const target=new Date(Date.now()+600000);
          field("callback-at").value=new Date(target.getTime()-60000*target.getTimezoneOffset()).toISOString().slice(0,16);
          field("callback-at").dispatchEvent(new Event("input"));
          check(send.textContent.includes("chosen"),"custom label");
          send.click(); await wait();
          check(submitted?.freeText==="Try again"&&submitted.note==="Private"&&submitted.delayMinutes===10&&
            field("callback-choices").hidden&&!field("callback-note").value,"custom choice");
        }
      }
      check(innerWidth===390&&document.documentElement.scrollWidth<=innerWidth,"layout "+document.documentElement.scrollWidth);
      parent.document.body.dataset[live?"connected":role]="passed";
    }catch(e){parent.document.body.dataset[live?"connected":role]=e.message;}
  });
}
try {

 for(const role of ["admin","agent","supervisor","connected"]){
   const html=fs.readFileSync(path.join(web,"index.html"),"utf8")
    .replace('<link rel="stylesheet" href="/assets/app.css">',()=>"<style>"+fs.readFileSync(path.join(web,"app.css"),"utf8")+"</style>")
    .replace('<script src="/assets/app.js" defer></script>',()=>"<script>("+exercise.toString()+")('"+role+"')</script>")
    .replace("</body>",()=>"<script>"+fs.readFileSync(path.join(web,"app.js"),"utf8")+"</script></body>");
   const frames='<iframe width="390" height="844" srcdoc="'+html.replaceAll("&","&amp;").replaceAll('"',"&quot;")+'"></iframe>';
 const file=path.join(dir,role+".html");
 fs.writeFileSync(file,"<body>"+frames+"</body>");
 const out=execFileSync("C:/Program Files/Google/Chrome/Application/chrome.exe",["--headless=new","--disable-background-networking","--disable-sync","--no-first-run",
 "--user-data-dir="+path.join(dir,role),"--virtual-time-budget=4200","--dump-dom",pathToFileURL(file).href],
 {windowsHide:true,encoding:"utf8",timeout:20000,maxBuffer:6<<20});
 if(!out.includes('data-'+role+'="passed"'))throw Error(out.slice(0,220));
 }
 console.log("Passed synthetic 390px Chrome callback policy, reason order, custom choice, safe note rendering and revocation.");
} finally {fs.rmSync(dir,{recursive:true,force:true,maxRetries:5});}
