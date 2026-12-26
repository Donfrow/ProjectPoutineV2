"use strict";
(() => {
 const tr = globalThis.PoutineUI?.translator("console") || (s => s);
 const $=id=>document.getElementById(id);
 const root=$("workspace");
 const roles={owner:tr("Full administrator"),tenants:tr("Tenant administrator"),telephony:tr("Telephony administrator"),auditor:tr("Read only")};
 const pages={
 dashboard:[tr("Dashboard"),tr("Overview"),tr("Tenant and service status")],
 tenants:[tr("Tenants"),tr("Overview"),tr("Select a tenant to review its settings and lifecycle.")],
 create:[tr("Create tenant"),"",tr("Set up the tenant and its first administrator.")],
 telephony:[tr("Telephony"),tr("Configuration"),""],messaging:[tr("Messaging"),tr("Configuration"),""],
 stations:[tr("Stations"),tr("Configuration"),tr("Review station assignments, switch registration and browser phone control.")],
 calls:[tr("Active calls"),tr("Operations"),tr("Current routed voice interactions, excluding completed calls.")],
 events:[tr("Event stream"),tr("Operations"),tr("Latest 200 routing events. Refreshes every 10 seconds.")],
 failures:[tr("Failed messages"),tr("Operations"),tr("Quarantined history messages. Payloads are withheld.")],
 audit:[tr("Audit log"),tr("Operations"),tr("Latest 200 console changes.")],
 users:[tr("Admin users"),tr("Administration"),tr("Manage platform access across all tenants.")],
 password:[tr("Change password"),tr("Administration"),tr("Use a new password of 12 to 72 bytes.")]
 };
 let account,page,tenant,timer,stopHealth,busy=false;
 function monitorHealth(dispose){
  stopHealth?.();
  stopHealth=dispose;
 }
 function el(tag,text,cls){
  const x=document.createElement(tag);
  if(text!=null)x.textContent=text;
  if(cls)x.className=cls;
  return x;
 }
 function notice(message="",error=false){
  const n=$("notice");n.hidden=!message;n.textContent=message;n.dataset.error=String(error);
  if(message)n.scrollIntoView({block:"nearest"});
 }
 function exit(){
  monitorHealth();
  clearInterval(timer);account=null;page=null;tenant=null;
  scope=null;directory=[];category="";sessionStorage.removeItem(cacheKey);
  $("tenant-picker").close();$("picker-list").replaceChildren();$("scope").replaceChildren();
  $("scope").hidden=$("menu-toggle").hidden=true;$("context-label").textContent=tr("System Admin");
  $("navigation").replaceChildren();root.replaceChildren();$("system").hidden=true;
  $("welcome").hidden=false;$("signout").hidden=true;$("account-label").textContent=tr("Local installation");
  $("operator-login").reset();
 }
 async function api(path,body){
  const caller=account;
  const response=await fetch(path,{method:body===undefined?"GET":"POST",credentials:"same-origin",cache:"no-store",redirect:"error",
    headers:{"Content-Type":"application/json"},body:JSON.stringify(body),signal:AbortSignal.timeout(15000)});
  const data=await response.json().catch(()=>({}));
  if(!response.ok){
   if(response.status===401 && account && caller===account)exit();
   throw Object.assign(Error(globalThis.PoutineUI?.error?.(data.error)||data.error||tr("Unable to load the console. Refresh and try again.")),{status:response.status});
  }
  return data;
 }
 async function run(action){
  if(busy)return;
  busy=true;notice();$("main").setAttribute("aria-busy","true");
  try{await action()}catch(e){notice(e.message,true)}
  finally{busy=false;$("main").removeAttribute("aria-busy")}
 }
 function button(text,fn,primary=false){
  const b=el("button",text,primary?"":"secondary");b.type="button";b.onclick=()=>run(fn);return b
 }
 function bind(form,fn){
  form.onsubmit=e=>{e.preventDefault();const data=Object.fromEntries(new FormData(form));run(()=>fn(data))};
 }
 const can=permission=>account?.role==="owner"||account?.role===permission||permission==="read";
 const labels={provider:tr("VoIP providers"),domain:tr("SIP domains"),trunk:tr("SIP trunks"),did:tr("Phone numbers (DIDs)"),extension:tr("Extensions"),plan:tr("Dial plans"),callerid:tr("Caller ID"),smsprovider:tr("SMS providers"),smsnumber:tr("SMS numbers")};
 const ui={api,notice,can,run,monitorHealth,createTenant:()=>open("create"),open,pin,pick:choose,labels};
 const icons={
  dashboard:"M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z",
  tenants:"M3 21V4l12-2v19M15 8h6v13M1 21h22M7 7h1m3 0h1M7 11h1m3 0h1M7 15h1m3 0h1",
  phone:"M7 3H4a2 2 0 0 0-2 2c.5 9 8 16.5 17 17a2 2 0 0 0 2-2v-4l-5-2-2 2c-3-1.4-5-3.6-6-6l2-2-2-5Z",
  operations:"M2 12h5l3-8 4 16 3-8h5",
  users:"M16 21v-2a5 5 0 0 0-5-5H7a5 5 0 0 0-5 5v2M13 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0M17 4a4 4 0 0 1 0 7M18 14q4 1 4 7",
  password:"M5 10h14v11H5zM8 10V7a4 4 0 0 1 8 0v3M12 14v3",
  down:"m6 9 6 6 6-6", close:"m6 6 12 12M6 18 18 6",signout:"M10 3H4v18h6M8 12h13M16 7l5 5-5 5",
  pin:"M3 10l7-7h9a2 2 0 0 1 2 2v9l-7 7a2 2 0 0 1-3 0l-8-8a2 2 0 0 1 0-3M16 7h.01"
 };
 function icon(name){
  const ns="http://www.w3.org/2000/svg",s=document.createElementNS(ns,"svg"),p=document.createElementNS(ns,"path");
  s.setAttribute("viewBox","0 0 24 24");s.setAttribute("aria-hidden","true");p.setAttribute("d",icons[name]);s.append(p);return s;
 }
 let scope=null,directory=[],category="",expanded=new Set(["phone"]);
 const cacheKey="poutine.console.scope";
 function pin(t){
  scope=t||null;
  if(scope)sessionStorage.setItem(cacheKey,JSON.stringify([account.username,scope.id]));
  else sessionStorage.removeItem(cacheKey);
  const box=$("scope");
  box.hidden=account.mustChange;
  box.replaceChildren();
  if(box.hidden)return;
  const b=button("",choose);b.id="choose-tenant";b.title=scope?tr("Switch tenant"):tr("Select tenant");
  const value=el("span");value.append(el("small",scope?tr("Pinned tenant"):tr("Tenant view")),el("strong",scope?scope.name:tr("All tenants")));
  if(scope)value.append(el("span",scope.slug));
  b.append(icon("pin"),value,icon("down"));box.append(b);
  if(scope){
   const clear=button(tr("Clear pin"),()=>switchTenant(null));clear.id="clear-pin";clear.prepend(icon("close"));box.append(clear);
  }
  $("context-label").textContent=["telephony","messaging","stations"].includes(page)?tr("System Admin / Telephony"):
    scope&&["audit","calls","events"].includes(page)?scope.name+" / "+scope.slug:tr("System Admin");
 }
 async function switchTenant(t){
  monitorHealth();
  $("tenant-picker").close();
  pin(t);
  const target=["telephony","messaging","stations","audit","calls","events","tenants"].includes(page)?page:"telephony";
  await open(target,t?.id,category);
 }
 async function choose(){
  const dlg=$("tenant-picker"),input=$("picker-search"),list=$("picker-list");
  directory=(await api("/api/console/tenants")).tenants;
  function filter(){
   list.replaceChildren();
   const q=input.value.trim().toLowerCase();
   const matches=directory.filter(t=>(t.name+" "+t.slug).toLowerCase().includes(q));
   $("picker-count").textContent=matches.length+tr(" tenants · Selection stays pinned in this tab.");
   if(!q)list.append(button(tr("All tenants"),()=>switchTenant(null)));
   for(const t of matches){
    const b=button("",()=>switchTenant(t));b.dataset.tenant=t.id;
    b.append(el("strong",t.name),el("span",t.slug+(t.active?"":tr(" · inactive"))));
    if(t.id===scope?.id)b.setAttribute("aria-current","true");list.append(b);
   }
  }
  input.value="";input.oninput=filter;filter();dlg.showModal();input.focus();
 }
 $("picker-close").onclick=()=>$("tenant-picker").close();
 $("menu-toggle").onclick=()=>{
  const visible=$("menu-toggle").getAttribute("aria-expanded")==="true";
  $("menu-toggle").setAttribute("aria-expanded",String(!visible));
 };
 $("signout").prepend(icon("signout"));
 function nav(){
  const n=$("navigation"),scroll=n.scrollTop;n.replaceChildren();
  $("menu-toggle").hidden=account.mustChange;
  $("menu-toggle").setAttribute("aria-expanded","false");
  pin(scope);
  if(account.mustChange)return;
  function link(parent,key,label,glyph,kind=""){
   const b=button(label,()=>open(key,undefined,kind));
   b.dataset.section=kind||(key==="users"?"system-users":key);
   if(glyph)b.prepend(icon(glyph));
   if((page===key&&category===kind)||(page==="create"&&key==="tenants"))b.setAttribute("aria-current","page");
   parent.append(b);
  }
  function group(id,label,fn){
   const list=el("div",null,"submenu");list.id="menu-"+id;
   const b=el("button",label,"disclosure");b.type="button";b.prepend(icon(id));b.append(icon("down"));
   b.setAttribute("aria-controls",list.id);
   const update=()=>{list.hidden=!expanded.has(id);b.setAttribute("aria-expanded",String(!list.hidden))};
   b.onclick=()=>{if(expanded.has(id))expanded.delete(id);else expanded.add(id);update()};
   update();n.append(b,list);fn(list);
  }
  link(n,"dashboard",tr("Dashboard"),"dashboard");
  link(n,"tenants",tr("Tenants"),"tenants");
  group("phone",tr("Telephony"),list=>{
   link(list,"telephony",tr("Overview"));
   if(can("telephony"))link(list,"stations",tr("Stations"));
   for(const [key,label] of Object.entries(labels))if(!key.startsWith("sms"))link(list,"telephony",label,null,key);
   link(list,"messaging",tr("Messaging"));
   for(const key of ["smsprovider","smsnumber"])link(list,"messaging",labels[key],null,key);
  });
  group("operations",tr("Operations"),list=>{
   for(const key of ["calls","events","failures","audit"])link(list,key,pages[key][0]);
  });
  n.append(el("small",tr("Account")));
  if(can("accounts"))link(n,"users",tr("Admin users"),"users");
  link(n,"password",tr("Change password"),"password");
  n.scrollTop=scroll;
  const active=n.querySelector('[aria-current="page"]');
  if(active&&active.offsetHeight)active.scrollIntoView({block:"nearest"});
 }
 function table(headers,rows,id){
  const wrap=el("div",null,"table-wrap");wrap.tabIndex=0;
  const t=el("table");const h=t.createTHead().insertRow();
  for(const v of headers)h.append(el("th",v));
  const body=t.createTBody();if(id)body.id=id;
  for(const row of rows){
   const tableRow=body.insertRow();
   for(const v of row)tableRow.insertCell().append(v instanceof Node?v:String(v||"—"));
  }
  wrap.append(t);return wrap;
 }
 async function dashboard(){
  const [s,directory]=await Promise.all([api("/api/console/summary"),api("/api/tenants")]);
  const metrics=el("div",null,"metrics");
  for(const [label,value] of [[tr("Total tenants"),s.tenants],[tr("Active"),s.active],[tr("Suspended"),s.tenants-s.active],[tr("Enabled administrators"),s.accounts]]){
   const tile=el("div",null,"panel");tile.append(el("span",label,"hint"),el("strong",String(value)));metrics.append(tile);
  }
  const actions=el("div",null,"actions");
  if(can("tenants"))actions.append(button(tr("Create tenant"),()=>open("create"),true));
  actions.append(button(tr("All tenants"),()=>open("tenants")),button(tr("Configure telephony"),()=>open("telephony")));
  const health=el("section",null,"panel stack");health.append(el("h2",tr("Service health")),
   table([tr("Service"),tr("Status")],[[tr("System Admin"),tr("Responding")],[tr("Identity database"),tr("Connected")],[tr("Provider connections"),tr("External registration disabled")],["FreeSWITCH",tr("Isolated verification under Telephony")]]),
   el("p",tr("Checked ")+new Date(s.checkedAt).toLocaleString(globalThis.PoutineUI?.locale),"hint"));
  if(can("auditor"))health.append(el("p",tr("Inspect service health, running instances and restart history for a tenant."),"hint"),
   button(tr("Choose a tenant for service health"),()=>open("tenants")));
  const recent=el("section",null,"panel stack");
  recent.append(el("h2",tr("Tenant shortcuts")),el("p",tr("First 100 by login slug. Open Tenants to search all records."),"hint"),
   table([tr("Tenant"),tr("Login slug")],directory.tenants.map(t=>[button(t.name,()=>open("tenants",t.id)),t.slug]),"tenant-rows"));
  root.append(metrics,actions,health,recent);
 }
 function template(id){root.append($(id+"-template").content.cloneNode(true))}
 function provision(){
  template("provision");$("cancel-create").onclick=()=>run(()=>open("tenants"));
  bind($("provision"),async data=>{
   $("provision").elements.password.value="";
   const result=await api("/api/tenants",data);
   await open("tenants",result.id);notice(tr("Tenant created. Review entitlements and select Telephony to set up calling."));
  });
 }
 function password(){
  template("password");
  bind($("system-change-password"),async data=>{
   if(data.confirm!==data.newPassword)throw Error(tr("The new passwords do not match."));
   delete data.confirm;
   account=await api("/api/system/password",data);
   await open("dashboard");notice(tr("Password updated."));
  });
 }
 async function activity(kind){
  const panel=el("div",null,"panel stack");root.append(panel);
  const filter=el("select");filter.setAttribute("aria-label",tr("Filter by tenant"));filter.add(new Option(tr("All tenants"),""));
  if(kind!=="failures"){
   filter.add(new Option(scope?.name||tr("All tenants"),scope?.id||""));
   filter.value=scope?.id||"";
   panel.append(button(scope?tr("Tenant: ")+scope.name:tr("All tenants · Filter"),choose));
  }
  const results=el("div");panel.append(results);
  let sequence=0;
  const load=async()=>{
   const request=++sequence;
   const {entries}=await api("/api/console/activity/"+kind+"?tenant="+encodeURIComponent(filter.value));
   if(request!==sequence||!panel.isConnected)return;
   const headers=kind==="audit"?[tr("Time"),tr("Tenant"),tr("Operator"),tr("Action"),tr("Target")]:kind==="failures"?[tr("Time"),tr("Sequence"),tr("Reason")]:[tr("Time"),tr("Tenant"),tr("Interaction"),kind==="calls"?tr("State"):tr("Event")];
   const lines=entries.map(([at,slug,id,status,target])=>{
    const date=new Date(at).toLocaleString(globalThis.PoutineUI?.locale);
    return kind==="failures"?[date,id,status]:kind==="audit"?[date,slug,id,status,target]:[date,slug,id,status];
   });
   results.replaceChildren(lines.length?table(headers,lines):el("p",tr("No matching records."),"hint"));
  };
  filter.onchange=()=>run(load);
  await load();
  if(kind==="events"||kind==="calls")timer=setInterval(()=>{if(!busy&&!document.hidden)run(load)},10000);
 }
 async function open(key,id,kind=""){
  monitorHealth();
  clearInterval(timer);
  if(account.mustChange)key="password";
  page=key;tenant=id;category=kind;
  $("system").dataset.page = key;
  if(!account.mustChange){
   let selected=id||scope?.id;
   if(!selected){
    try{const [owner,saved]=JSON.parse(sessionStorage.getItem(cacheKey)||"[]");if(owner===account.username)selected=saved}catch{}
   }
   if(selected){
    directory=(await api("/api/console/tenants")).tenants;
    scope=directory.find(t=>t.id===selected)||null;
    if(!scope)sessionStorage.removeItem(cacheKey);
   }
  }
  if(["telephony","messaging","stations"].includes(key))expanded.add("phone");
  if(["calls","events","audit","failures"].includes(key))expanded.add("operations");
  $("welcome").hidden=true;$("system").hidden=false;$("signout").hidden=false;
  $("account-label").textContent=account.username+" · "+roles[account.role];
  $("title").textContent=pages[key][0];$("subtitle").textContent=account.mustChange?tr("Replace your temporary password to continue."):pages[key][2];
  $("system-refresh").parentElement.hidden=["messaging","telephony","stations"].includes(key);
  $("system-refresh").hidden=["password","create"].includes(key);
  root.replaceChildren();nav();$("main").focus();
  const content=el("div",null,"stack");
  if(key==="stations"){root.append(content);return renderStations(content,ui,scope)}
  if(key==="tenants"||key==="telephony"||key==="messaging"){
   root.append(content);
   if(key==="tenants")return renderTenants(content,ui,id);
   return renderTelecom(content,ui,key,scope?.id,category);
  }
  if(key==="dashboard")return dashboard();
  if(key==="create")return provision();
  if(key==="password")return password();
  if(key==="users")return renderConsoleUsers(root,ui,account);
  return activity(key);
 }
 $("system-refresh").onclick=()=>run(()=>open(page,tenant,category));
 $("signout").onclick=()=>run(async()=>{monitorHealth();await api("/api/system/logout",{});exit()});
 bind($("operator-login"),async data=>{
  $("operator-login").elements.password.value="";
  account=await api("/api/system/login",data);
  await open("dashboard");
 });
 run(async()=>{
  try{account=await api("/api/system/session")}catch{exit();return}
  await open("dashboard");
 });
})();
