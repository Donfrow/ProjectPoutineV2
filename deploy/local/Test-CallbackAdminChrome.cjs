"use strict";
// Local browser only. TestCallbackNextBookingAdminHTTP separately exercises
// authentication, validation, publication and replay against PostgreSQL.
const fs = require("node:fs");
const path = require("node:path");
const {execFileSync} = require("node:child_process");
const {pathToFileURL} = require("node:url");
const cache=path.resolve(__dirname,"../../.cache");
fs.mkdirSync(cache,{recursive:true});
const dir = fs.mkdtempSync(path.join(cache,"ppv2-callback-admin-"));
const web = path.resolve(__dirname,"../../cmd/platform/web");

function exercise(){
  const root="/api/admin/workflows",queue="00000000-0000-4000-8000-000000000001";
  const at="2099-01-01T00:00:00Z";
  let detail, failures=[], actions=[];
  const check=(ok,reason)=>{ if (!ok) throw Error(reason); };
  const field=id=>document.getElementById(id);
  function save(graph){
    graph.revision="r"+(++detail.head);
    detail.revision={number:detail.head,graphText:JSON.stringify(graph)};
    return Response.json(detail);
  }
  window.fetch=async (url,request={})=>{
    try {
      const input=request.body && JSON.parse(request.body);
      if(url==="/api/session")return Response.json({role:"admin",displayName:"Fixture",tenantName:"Local"});
      if(url==="/api/admin")return Response.json({});
      if(url===root+"/catalog")return Response.json({contexts:["voice/standard","digital/callbackAlert"],nodes:[],basicTreatment:[]});
      if(url===root&&!input)return Response.json({workflows:[]});
      if(url===root){
        const {channel,role}=input.graph;
        check(input.name===role,"wrong draft");
        detail={channel,role,id:role,name:role,head:0,active:0};
        actions.push("create");
        return save(input.graph);
      }
      const path=root+"/"+detail.id;
      if(url===path+"/runs"&&!input)return Response.json({runs:[]});
      const booked=detail.channel==="voice";
      if(url===path+"/save"){
        check(input.expectedHead===1&&input.graph.role===detail.role,"save revision");
        actions.push("save");
        return save(input.graph);
      }
      if(url===root+"/preview"){
        check(JSON.stringify(input.graph)===detail.revision.graphText,"preview revision");
        check(booked? input.bookedCallbacks===true : !input.bookedCallbacks&&!input.variables,"preview flags");
        actions.push("preview");
        return Response.json(booked ? {status:"callback_booking_previewed",callbackBookedFor:at}:{status:"alert_validated"});
      }
      if(url===path+(booked?"/publish-voice":"/publish")){
        check(input.expectedHead===2&&input.expectedActive===0,"publish revision");
        check(booked ? input.bookedCallbacks===true&&!input.callbackAlert : input.callbackAlert===true&&!input.bookedCallbacks,"publish flags");
        detail.active=2;
        actions.push("publish");
        return Response.json(detail);
      }
      throw Error("unexpected "+url);
    } catch(e) { failures.push(e.message); throw e; }
  };
  window.addEventListener("load",async ()=>{
    const wait=()=>new Promise(resolve=>setTimeout(resolve,80));
    const click=async id=>{
      const button=field(id);
      button.focus();
      check(document.activeElement===button&&!button.disabled,"focus "+id);
      button.click(); await wait();
      check(!failures.length,failures.join(","));
    };
    try {
      await wait();
      document.querySelector('[data-section="workflows"]').click();
      await wait();
      for (const booked of [true,false]) {
        const role=booked?"standard":"callbackAlert";
        const form=field("create-workflow");
        form.elements.name.value=role;
        form.elements.context.value=booked?"voice/standard":"digital/callbackAlert";
        form.requestSubmit(); await wait();
        const editor=field("workflow-graph"),graph=JSON.parse(editor.value);
        check(graph.role===role,"wrong role");
        if(booked) {
          graph.nodes=[
            {id:"start",kind:"start",exits:{next:"set"}},
            {id:"set",kind:"setVariable",config:{variable:"book",value:at},exits:{next:"menu"}},
            {id:"menu",kind:"menu",config:{digit:"1"},exits:{"digit:1":"book",noInput:"wait",error:"wait"}},
            {id:"book",kind:"callback",config:{queueId:queue,callAtVariable:"book"},exits:{failure:"wait"}},
            {id:"wait",kind:"enqueue",config:{queueId:queue}}
          ];
        } else {
          check(graph.nodes[0].config.scheduleId===""&&graph.nodes[1].config.variable==="alerted","alert starter");
          graph.nodes[0].config.scheduleId="da613f3a-9e0d-440e-9d77-08709e427560";
        }
        editor.value=JSON.stringify(graph);
        editor.dispatchEvent(new Event("input"));
        const publish=booked?"workflow-publish-voice":"workflow-publish";
        check(field(publish).disabled,"dirty publish");
        await click("workflow-save");
        check(field("workflow-preview").textContent===(booked?"Preview":"Validate alert"),"preview label");
        await click("workflow-preview");
        check(field("workflow-result-status").textContent.includes(booked?at:"Alert graph validated"),"preview outcome");
        check(field(publish).textContent===(booked?"Publish booked callbacks":"Publish callback alert"),"publish label");
        await click(publish);
        check(field("workflow-revisions").textContent.includes("Published revision 2"),"published revision");
        check(field(publish).disabled&&field("workflow-run-form").querySelector("button[type=submit]").disabled,"synthetic execution enabled");
        check(innerWidth===390&&document.documentElement.scrollWidth<=innerWidth,"layout "+document.documentElement.scrollWidth);
      }
      check(actions.join(",")==="create,save,preview,publish,create,save,preview,publish","missing action");
      parent.document.body.dataset.admin="passed";
    } catch(e) {parent.document.body.dataset.admin=[...failures,e.message].join(",");}
  });
}
try {
 const html=fs.readFileSync(path.join(web,"index.html"),"utf8")
   .replace(/<script src="[^"]+" defer><\/script>/g,"")
   .replace('<link rel="stylesheet" href="/assets/app.css">',()=>
     '<meta http-equiv="Content-Security-Policy" content="default-src \'none\'; script-src \'unsafe-inline\'; style-src \'unsafe-inline\'">'+
     "<style>"+fs.readFileSync(path.join(web,"app.css"),"utf8")+"</style>")
   .replace("</body>",()=>"<script>("+exercise.toString()+")()</script>"+
     ["core-tools.js","app.js"].map(name=>"<script>"+fs.readFileSync(path.join(web,name),"utf8")+"</script>").join("")+"</body>");
 if(!html.includes("default-src 'none'")||/<script\s+src=|<link\s+rel="stylesheet"/.test(html))throw Error("Expected offline Admin");
 const file=path.join(dir,"test.html");
 fs.writeFileSync(file,'<body><iframe width="390" height="844" srcdoc="'+html.replaceAll("&","&amp;").replaceAll('"',"&quot;")+'"></iframe></body>');
 const out=execFileSync("C:/Program Files/Google/Chrome/Application/chrome.exe",["--headless=new","--disable-background-networking","--disable-sync","--no-first-run",
 "--host-resolver-rules=MAP * ~NOTFOUND","--disable-extensions","--disable-component-update","--no-proxy-server",
 "--user-data-dir="+path.join(dir,"profile"),"--virtual-time-budget=2800","--dump-dom",pathToFileURL(file).href],
 {windowsHide:true,encoding:"utf8",timeout:20000,maxBuffer:2<<20});
 if(!out.includes('<body data-admin="passed">')) throw Error("Admin callback UI failed "+out.slice(0,140));
 console.log("Passed synthetic Admin 390px Chrome creation, save, focus, booked preview, alert validation, publication flags and synthetic execution denial");
} finally {fs.rmSync(dir,{recursive:true,force:true,maxRetries:5});}
