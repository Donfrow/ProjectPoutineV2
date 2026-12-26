"use strict";

async function renderStations(root,ui,tenant){
 function el(tag,text,cls){
  const x=document.createElement(tag);
  if(text!=null)x.textContent=text;
  if(cls)x.className=cls;
  return x;
 }
 function button(text,action){
  const b=el("button",text,"secondary");
  b.type="button";
  b.onclick=()=>ui.run(action);
  return b;
 }
 function options(items){
  const select=el("select");
  for(const [value,label] of items){
   const option=el("option",label);
   option.value=value;
   select.append(option);
  }
  return select;
 }
 function field(label,input){
  const name=el("label",label);
  name.append(input);
  return name;
 }
 if(!ui.can("telephony")){
  root.append(el("p","Telephony administrator access required."));
  return;
 }
 const panel=el("section",null,"panel stack");
 root.append(panel);
 if(!tenant){
  panel.append(el("h2","Stations"),el("p","Pin a tenant to view its stations."),button("Choose tenant",ui.pick));
  return;
 }

 const path="/api/console/tenants/"+encodeURIComponent(tenant.id)+"/stations";
 const form=el("form",null,"station-search");
 const search=el("input");
 search.type="search";search.maxLength=120;search.autocomplete="off";
 search.placeholder="Name, email, station ID or extension";
 const filter=options([["","All states"],["registered","Registered"],["unregistered","Unregistered"],["unknown","Unknown"]]);
 const submit=el("button","Search");
 submit.type="submit";
 const previous=button("Previous",()=>load(history.slice(0,-1)));
 const next=button("Next",()=>load([...history,cursor]));
 const summary=el("p","","hint");
 summary.setAttribute("role","status");
 const results=el("div");
 const nav=el("div",null,"actions");
 nav.append(previous,next);
 let history=[""],cursor="",query="",state="",timer,sequence=0,disposed=false;
 form.onsubmit=e=>{
  e.preventDefault();
  return ui.run(()=>{
   query=search.value.trim();state=filter.value;
   return load([""]);
  });
 };
 form.append(field("Find a station",search),field("SIP registration",filter),submit,button("Refresh",()=>load(history)));
 panel.append(el("h2","Stations · "+tenant.name+" ("+tenant.slug+")"),
  el("p","The assigned user comes from the tenant directory. SIP registration shows the switch’s last observation of the extension. It cannot identify the person at the device.","hint"),
  el("p","Browser control is a separate lease. Releasing it lets another browser claim the phone and leaves the SIP registration unchanged.","hint"),
  form,summary,results,nav);
 ui.monitorHealth(()=>{
  disposed=true;
  clearInterval(timer);
  root.replaceChildren();
 });
 const current=id=>!disposed&&root.isConnected&&id===sequence;
 const date=value=>new Date(value).toLocaleString();

 function appendRow(body,row,id,clock,ticks){
  const tr=el("tr"),owner=el("td"),extension=el("td"),sip=el("td"),control=el("td");
  tr.append(owner,extension,sip,control);
  body.append(tr);
  owner.append(el("strong",row.displayName||row.email||"No verified assignment"));
  if(row.email&&row.displayName)owner.append(el("span",row.email));
  if(row.stationId)owner.append(el("code",row.stationId));
  else owner.append(el("span","No logical station","hint"));
  extension.append(el("strong",row.extension||"No linked extension"));
  if(row.realm)extension.append(el("span",row.realm));
  const status=el("strong");
  sip.append(status);
  if(row.observedAt)sip.append(el("span","Observed "+date(row.observedAt),"hint"));
  const deadline=Date.parse(row.registrationExpiresAt);
  const registration=()=>{
   const fresh=deadline>clock()&&row.observedAt;
   const proof=fresh&&["registered","unregistered"].includes(row.registration)?row.registration:"unknown";
   if(status.dataset.state===proof)return;
   status.dataset.state=proof;
   status.textContent=proof==="registered"?"Registered":proof==="unregistered"?"Unregistered":
    row.observedAt&&!fresh?"Unknown · evidence expired":"Unknown";
  };
  registration();
  ticks.push(registration);

  const until=Date.parse(row.leaseExpiresAt);
  if(!row.leaseGeneration||!row.stationId){
   control.append(el("span","No active lease","hint"));
   return;
  }
  const lease=el("strong","Held until "+date(row.leaseExpiresAt));
  const reason=options([["","Choose a reason"],["stuck","Stuck browser"],["security","Security concern"]]);
  const target=(row.displayName||row.email||"station")+" ("+row.stationId+")";
  reason.setAttribute("aria-label","Reason for releasing "+target);
  let pending=false;
  const allowed=()=>!pending&&current(id)&&row.canRelease===true&&clock()<until;
  const ready=()=>allowed()&&["stuck","security"].includes(reason.value);
  const release=button("Release lease",async()=>{
   if(!ready())return;
   if(!window.confirm("Release browser control for "+target+" in "+tenant.name+" ("+tenant.slug+")? This action is audited and leaves SIP registration unchanged."))return;
   if(!ready()){update();return}
   pending=true;
   update();
   let error;
   try{
    await ui.api(path+"/"+encodeURIComponent(row.stationId)+"/release",{generation:row.leaseGeneration,reason:reason.value});
   }catch(e){error=e}
   if(!current(id))return;
   if(error?.status===403){
    clearInterval(timer);sequence++;results.replaceChildren();
    previous.disabled=next.disabled=true;
    summary.textContent="Telephony administrator access required.";
    return;
   }
   await load(history);
   if(!disposed&&root.isConnected)ui.notice(error?.message||"Browser lease released.",!!error);
  });
  release.setAttribute("aria-label","Release lease for "+target);
  function update(){
   if(!(clock()<until))lease.textContent="Lease expired · refresh to check";
   reason.disabled=!allowed();
   release.disabled=!ready();
  }
  reason.onchange=update;
  control.append(lease,reason,release);
  if(!row.canRelease)control.append(el("span","Release blocked. Verify tenant status and wait for assigned work and pending calls to clear.","hint"));
  update();ticks.push(update);
 }

 async function load(stack){
  if(disposed||!root.isConnected)return;
  const id=++sequence;
  clearInterval(timer);
  previous.disabled=next.disabled=true;
  results.replaceChildren();
  summary.textContent="Checking stations…";
  const params=new URLSearchParams();
  if(query)params.set("q",query);
  if(state)params.set("registration",state);
  if(stack.at(-1))params.set("after",stack.at(-1));
  const start=Date.now();
  let data;
  try{data=await ui.api(path+(params.size?"?"+params:""))}
  catch(e){
   if(!current(id))return;
   summary.textContent="Stations unavailable. Refresh to try again.";
   throw e;
  }
  if(!current(id))return;
  history=stack;cursor=data.next;
  previous.disabled=history.length===1;
  next.disabled=!cursor;
  summary.textContent="Page "+history.length+" · "+data.items.length+" shown · Checked "+date(data.asOf);
  if(!data.items.length){results.append(el("p","No matching stations.","hint"));return}

  // Include request time in elapsed time. Expire conservatively even on a
  // slow connection or a client whose clock differs from the server.
  const server=Date.parse(data.asOf);
  let now=server;
  const clock=()=>now=Math.max(now,server+Date.now()-start);
  const wrap=el("div",null,"table-wrap"),table=el("table",null,"station-roster");
  wrap.tabIndex=0;wrap.setAttribute("role","region");wrap.setAttribute("aria-label","Stations for "+tenant.name);
  const head=el("thead"),labels=el("tr"),body=el("tbody");
  for(const title of ["Assigned user and station","Extension","SIP registration","Browser control"]){
   const th=el("th",title);th.scope="col";labels.append(th);
  }
  head.append(labels);table.append(head,body);wrap.append(table);results.append(wrap);
  const ticks=[];
  for(const row of data.items)appendRow(body,row,id,clock,ticks);
  timer=setInterval(()=>{
   if(!current(id)){clearInterval(timer);return}
   for(const tick of ticks)tick();
  },1000);
 }
 await load(history);
}
