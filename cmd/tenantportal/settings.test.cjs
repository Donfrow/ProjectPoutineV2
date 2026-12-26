"use strict";

// Exercise the real shell at a phone width with a private synthetic transport.
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const {pathToFileURL} = require("node:url");
const {execFileSync} = require("node:child_process");

async function exercise() {
  const find = id => document.getElementById(id);
  const check = (ok,reason) => { if (!ok) throw Error(reason); };
  const operatorMode=false, busy=false, adminSections={};
  let session, adminPage, pending, owner=true, blocked=false;
  let adminSection = key => {adminPage=key;find("admin-"+key).hidden=false;};
  let navigation = () => {};
  class RequestError extends Error {}
  const operation = fn => pending=fn();
  function notice(message,error) { if (error) throw Error(message); }
  const calls=[];
  const data = {
    Revision:"12", Actor:"owner", BusinessZone:"America/Toronto",
    Audit:[{At:"2026-01-11T01:00:00Z",Actor:"Owner",Section:"defaults",Revision:"12"}],
    Catalog:{Users:[],Queues:[],Resources:[],Workflows:[{ID:"w1",Name:"Welcome"}]},
    Config:{Defaults:{disposition_timer:80}, Variables:[
      {Name:"vip",Kind:"bool",ID:"v1",Description:"<b>Eligible</b>",Default:false}
    ]},
    VariableKinds:[{Kind:"string",Label:"Text",Scalar:true},{Kind:"int",Label:"Number",Scalar:true},
      {Kind:"bool",Label:"True / false",Scalar:true},{Kind:"queue_ref",Label:"Queue",Scalar:false}],
    VariableUses:{
      vip:[{Name:"Welcome",WorkflowID:"w1",Revision:4,Step:"branch",Field:"condition",Kind:"bool",Active:false,Head:true}],
      retiredInput:[{Name:"Welcome",WorkflowID:"w1",Revision:3,Step:"old",Field:"condition",Kind:"bool",Active:true,Head:false}],
      when:[{Name:"Welcome",WorkflowID:"w1",Revision:4,Step:"time",Field:"checkAtVariable",Kind:"date_time",Head:true}]
    },
    SettingCatalog:[
      {Key:"disposition_timer",Label:"Disposition timer",Kind:"int",Fallback:0,Min:0,Max:86400,Group:"Disposition",Queue:true},
      {Key:"time_zone",Label:"Time zone",Kind:"time_zone",Fallback:"UTC",Group:"Time"},
      {Key:"allow_call_waiting",Label:"Call waiting",Kind:"bool",Fallback:false,Group:"Voice",TenantOnly:true}
    ]
  };
  async function request(path,raw) {
    check(path==="/api/admin/setup","wrong endpoint");
    if (raw) {
      const body=JSON.parse(JSON.stringify(raw));
      check(body.Revision===data.Revision,"stale revision");
      calls.push(body);
      if (body.Section==="variablePreview") return {status:"done",trace:[{nodeId:"branch",kind:"condition",exit:"otherwise"}]};
      if (body.Section==="settingPreview") return {Source:"Workflow",Value:0};
      if (body.Section==="defaults") {
        if (body.Value.Reset) delete data.Config.Defaults[body.Value.Key];
        else data.Config.Defaults[body.Value.Key]=body.Value.Value;
      } else {
        const item=body.Value.Variable;
        if (body.Value.Action==="create") data.Config.Variables.push({...item,ID:"v2"});
      }
      data.Revision=String(Number(data.Revision)+1);
    }
    return {...data,Owner:owner?"owner":"other",VariableUsesUnavailable:blocked,
      Permissions:owner?["defaults","variables","routing"]:[]};
  }
  /* INSERT SHELL */
  session={role:"admin"};
  const width = () => check(innerWidth===390 && document.documentElement.scrollWidth<=390,"viewport overflow");
  async function open(key) {adminSection(key);await pending;width();}
  const active = () => find("admin-"+adminPage);
  const button = label => [...active().querySelectorAll("button")].find(b=>b.textContent===label || b.getAttribute("aria-label")===label);
  const click = async title => {
    const action=button(title);
    check(action && action.offsetWidth && !action.disabled,"cannot click "+title);
    action.click();await pending;
  };
  const control = label => [...active().querySelectorAll("label")].find(l=>l.firstChild.textContent===label)?.control;
  const set=(name,v)=>{
    const c=control(name);
    check(c&&!c.disabled,"cannot set "+name);
    c.value=v;c.dispatchEvent(new Event("input",{bubbles:true}));c.dispatchEvent(new Event("change",{bubbles:true}));
  };
  owner=false;
  await open("defaults");check(!button("Open")&&!active().querySelector("form"),"delegated write");
  owner=true;blocked=true;
  await open("variables");
  check(button("New variable").disabled&&!button("Open")&&!button("Run preview"),"unavailable graph");
  blocked=false;
  await open("variables");check(!active().querySelector("b"),"unsafe markup");
  set("Find a variable or workflow","Welc");
  await click("Open vip");
  check(button("Delete variable").disabled && control("Variable name").readOnly && control("Type").options[0].disabled && active().textContent.includes("branch"),"usage guards");
  await click("Cancel");
  await click("Run preview");
  check(active().textContent.includes("otherwise") && !Object.hasOwn(calls.at(-1).Value.Variables,"vip"),"workflow preview");
  control("vip").click();await click("Run preview");
  check(calls.at(-1).Value.Variables.vip===false,"explicit false");
  check(!control("retiredInput") && button("Open retiredInput"),"preview offered obsolete input");
  control("when").click();
  set("when value","2026-11-01T01:30:00");check(button("Run preview").disabled,"missing UTC offset");
  set("when value","2026-11-01T01:30:00-04:00");await click("Run preview");
  check(calls.at(-1).Value.Variables.when==="2026-11-01T01:30:00-04:00","time offset lost");
  await click("New variable");
  set("Variable name","system_default_test");check(button("Create variable").disabled,"reserved");
  set("Variable name","counter");set("Type","queue_ref");check(!control("Set a default"),"reference default");
  set("Type","int");control("Set a default").click();
  set("Set a default value","0");width();await click("Create variable");
  check(calls.at(-1).Value.Variable.Default===0 && button("Open counter"),"zero lost");
  await open("defaults");set("Find a setting or group","system_default_disposition");
  check(!button("Open Time zone"),"search");
  await click("Open Disposition timer");width();
  control("Workflow").click();set("Workflow value","0");await click("Resolve value");
  check(calls.at(-1).Value.Workflow===0&&active().textContent.includes("Workflow · 0"),"precedence");
  set("Tenant value","90000");check(button("Save default").disabled,"range");
  set("Tenant value","60");await click("Save default");
  check(calls.at(-1).Value.Value===60,"save");
  await click("Open Disposition timer");await click("Reset to built-in");
  check(calls.at(-1).Value.Reset && active().textContent.includes("Built-in · 0"),"reset");
  await click("Open Call waiting");check(!control("Workflow")&&!control("Campaign"),"tenant only");
  await open("setup-audit");check(active().textContent.includes("America/Toronto"),"business clock");
  await open("hours");check(control("Time zone").value==="America/Toronto","schedule default");
}

const read = file => fs.readFileSync(path.join(__dirname,file),"utf8");
const body = exercise.toString().replace("/* INSERT SHELL */",()=>read("admin/shell.js"));
const html = `<!doctype html><style>${read("../platform/web/app.css")}${read("admin/shell.css")}</style>
<div class="rail" hidden><nav id="navigation"></nav></div>
<button id="admin-refresh" hidden></button><div id="admin"></div>
<script>${read("admin/settings.js")}
${read("admin/routing.js")}
(${body})().then(()=>parent.document.body.dataset.result="passed",
e=>parent.document.body.dataset.result=e.stack || e.message)</script>`;
const dir=fs.mkdtempSync(path.join(os.tmpdir(),"ppv2-settings-"));
try {
 const file=path.join(dir,"test.html");
 fs.writeFileSync(file,'<body><iframe width="390" height="844" srcdoc="'+html.replaceAll("&","&amp;").replaceAll('"',"&quot;")+'"></iframe></body>');
 const out=execFileSync(process.env.CHROME_PATH || "C:/Program Files/Google/Chrome/Application/chrome.exe",
   ["--headless=new","--disable-background-networking","--disable-sync","--no-first-run",
     "--user-data-dir="+path.join(dir,"profile"),"--virtual-time-budget=2500","--dump-dom",pathToFileURL(file).href],
   {windowsHide:true,encoding:"utf8",timeout:20000,maxBuffer:2<<20});
 if(!out.includes('<body data-result="passed">')) throw Error("Tenant Settings UI failed "+out.slice(0,400));
 console.log("Passed typed variable controls, usage guards, workflow preview, default precedence, reset and time zone in Chrome at 390px");
} finally {
 fs.rmSync(dir,{recursive:true,force:true,maxRetries:5});
}
