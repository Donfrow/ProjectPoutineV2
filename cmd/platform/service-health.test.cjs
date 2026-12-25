"use strict";
const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

class Field {
  children = [];
  dataset = {};
  attrs = {};
  value = "";
  append(...nodes) {
    for (const node of nodes) {
      if (typeof node !== "string") node.parent = this;
      this.children.push(node);
    }
  }
  replaceChildren(...nodes) {
    for (const node of this.children) if (typeof node !== "string") node.parent = null;
    this.children = [];
    this.append(...nodes);
  }
  remove() { this.parent.children.splice(this.parent.children.indexOf(this),1); this.parent = null; }
  setAttribute(k,v) { this.attrs[k] = String(v); }
  get lastChild() { return this.children.at(-1); }
  get isConnected() { return this.root || this.parent?.isConnected || false; }
  get text() { return [this.textContent,...this.children.map(x=>typeof x==="string"?x:x.text)].join(" "); }
  get rows() { return this.children; }
  insertCell() { const el = new Field(); this.append(el); return el; }
  createTHead() { return this.insertCell(); }
  createTBody() { return this.insertCell(); }
  insertRow() { return this.insertCell(); }
  addEventListener(name, fn) { this["on"+name] = fn; }
  add() {}
  focus() {}
  *nodes() {
    yield this;
    for (const child of this.children) if (typeof child !== "string") yield* child.nodes();
  }
  get(key) {
    return [...this.nodes()].find(e=>e.id===key || e.className===key || e.textContent===key || e.dataset.service===key);
  }
}
const turn = () => new Promise(done => setImmediate(done));
const uid = n => "abcdef01-0000-4000-a000-"+String(n).padStart(12,"0");
const stamp = "2026-12-25T16:00:00Z";
const instance = n => ({
  service:"report-exports",podUid:uid(n),bootId:uid(n+2),podName:"exports-"+n,pid:42,ready:true,
  supervised:true,controlV2:true,canRestart:true,canTerminate:true,stale:false,lastSeen:stamp,startedAt:stamp
});
const view = () => ({
  tenantId:"a",active:true,archived:false,quality:false,channels:["chat"],observedAt:stamp,workClear:true,
  services:[
    {id:"report-exports",name:"Report exports",scope:"shared",summary:"Shared reports.",status:"ready",instances:[instance(1),instance(2)]},
    {id:"platform-tenant",name:"Tenant gateway",scope:"shared",summary:"Gateway.",status:"ready",
      instances:[{...instance(4),service:"platform-tenant",profiles:["report-exports"]}]},
    {id:"workflow",name:"Validator",scope:"shared",summary:"Stale validator.",status:"stale",instances:[]},
    {id:"reporting",name:"Reporting",scope:"embedded",summary:"Embedded.",status:"unknown",instances:[]},
    {id:"interaction-log",name:"Log",scope:"disabled",summary:"Off.",status:"disabled",instances:[]}
  ],
  events:[{kind:"ready",service:"report-exports",podUid:uid(1),bootId:uid(3),at:stamp,payload:"private"}]
});

async function setup(role="owner", enabled=true) {
  const root = new Field(), timers = new Map(), calls = [];
  let dispose;
  root.root = true;
  const page = {
    URL, Option:class {},crypto:{randomUUID:()=>uid(9)},
    performance:{now:()=>page.ms},ms:0,
    setTimeout(fn,ms) {timers.set(fn,ms);return fn;},
    clearTimeout(fn) {timers.delete(fn);},
    document:{
      createElement:tag=>Object.assign(new Field(),{tag}),
      addEventListener(name,fn) {page[name]=fn;},removeEventListener(name) {delete page[name];},
    },
    respond:view, calls, root
  };
  const ui = {
    can:permission=>role==="owner" || role===permission,
    run:fn=>fn(),pin(){},monitorHealth(fn){dispose?.();dispose=fn;},
    async api(url, body) {
      if (!body) return {serviceHealth:enabled,channels:[],catalogue:[],tenants:[
        {id:"a",slug:"acme",name:"Acme",channels:["voice"],quality:true,active:true,limits:{}}
      ]};
      assert.equal(url,"/api/console/tenants/a/health");
      calls.push({...body});
      return page.respond(body);
    }
  };
  vm.runInNewContext(["consolehealth","consoletenants"].map(f=>fs.readFileSync(__dirname+"/web/"+f+".js","utf8")).join("\n"),page);
  await page.renderTenants(root,ui,"a");
  await turn();
  page.get = key => root.get(key);
  page.show = () => {
    if (page.get("health-inspector").hidden) page.get("health-toggle").onclick();
    page.get("report-exports").onclick();
  };
  page.tick = async ms => {
    const [fn] = [...timers].find(([,delay])=>delay===ms);
    timers.delete(fn);
    await fn();
    await turn();
  };
  return page;
}

test("OPC-6 tenant directory gates service reads, reports unknown, disabled and shared readiness separately",async()=>{
  for (const args of [["telephony"],["tenants"],["owner",false]]) {
    const p=await setup(...args);
    assert.equal(p.calls.length,0);
    assert.equal(p.get("service-health"),undefined);
  }
  const p=await setup("auditor");
  assert.deepEqual(p.calls,[{action:"inspect"}]);
  assert.match(p.get("service-health").text,/Quality disabled · Channels chat/);
  p.get("Needs attention (1)").onclick();
  assert.equal(p.get("workflow").hidden,false);
  assert.equal(p.get("report-exports").hidden,true);
  assert.ok(p.get("Unknown (1)") && p.get("Disabled (1)"));
  p.get("All services (5)").onclick();
  p.show();
  assert.match(p.get("health-instance").text,/Process ID 42/);
  assert.ok(p.get("health-event").text.includes(uid(1)));
  assert.doesNotMatch(p.get("health-event").text,/private/);
  assert.equal(p.get("Review restart").hidden,true);
  assert.equal(p.get("Review restart").disabled,true);
  assert.equal(p.get("Review termination").hidden,true);
  assert.equal(p.get("Review termination").disabled,true);
});

function openForm(p) {
  p.show();
  p.get("Review restart").onclick();
  const form=p.get("health-confirm");
  const reason=form.children[2].lastChild, ack=form.children[3].children[0], submit=form.get("Restart shared instance");
  const send=()=>form.onsubmit({preventDefault(){}});
  return {submit,send,reason,ack,form};
}

test("shared restart requires confirmation and binds the exact pod and boot once, then only polls",async()=>{
  const p=await setup();
  const {submit,send,reason,ack}=openForm(p);
  assert.equal(submit.disabled,true);
  send();
  reason.value="recovery";
  reason.onchange();
  assert.equal(submit.disabled,true);
  ack.checked=true;ack.onchange();
  assert.equal(submit.disabled,false);
  p.respond=()=>{throw Error("sensitive provider detail")};
  send();send();await turn();
  assert.deepEqual(p.calls[1],{action:"restart",service:"report-exports",requestId:uid(9),
    podUid:uid(1),bootId:uid(3),reason:"recovery",impact:"all-tenants"});
  assert.equal(p.calls.length,2);
  assert.match(p.root.text,/outcome unknown/);
  assert.doesNotMatch(p.root.text,/sensitive/);
  p.respond=()=>({...view(),events:[{service:"report-exports",kind:"recovered",requestId:uid(9),at:stamp}]});
  await p.tick(6000);
  assert.deepEqual(p.calls[2],{action:"inspect"});
  assert.match(p.root.text,/New process ready/);
});

test("OPC-6 termination binds the selected boot, resets restart consent and permits targeted cancellation during drain",async()=>{
  const p=await setup();
  const {reason,ack,form,send,submit}=openForm(p);
  reason.value="maintenance";
  ack.checked=true;
  ack.onchange();
  assert.equal(submit.disabled,false);
  p.get("Review termination").onclick();
  assert.ok(!form.hidden && submit.disabled && !ack.checked && !reason.value);
  assert.match(form.text,/Kubernetes can immediately start a replacement/);
  assert.equal(submit.textContent,"Terminate shared instance");
  const cmd={action:"terminate",service:"report-exports",requestId:uid(9),podUid:uid(1),bootId:uid(3),
    reason:"diagnostics",impact:"all-tenants"};
  const receipt={...cmd,operation:"terminate",status:"draining",canCancel:true};
  const draining=()=>{
    const v=view();
    Object.assign(v.services[0].instances[0],{ready:false,canRestart:false,canTerminate:false});
    v.services[0].status="degraded";
    v.pending=[receipt];
    v.receipt={service:"reporting",requestId:uid(10),status:"requested"};
    return v;
  };
  p.respond=draining;
  reason.value="diagnostics";
  ack.checked=true;
  ack.onchange();
  send();send();await turn();
  assert.deepEqual(p.calls[1],cmd);
  assert.match(p.root.text,/Draining before termination/);
  const cancel=p.get("Cancel termination");
  assert.equal(cancel.disabled,false);
  p.respond=()=>({...view(),receipt:{...receipt,status:"cancelled",canCancel:false}});
  cancel.onclick();cancel.onclick();await turn();
  assert.equal(p.calls.length,3);
  assert.deepEqual(p.calls[2],{...cmd,action:"cancel-terminate"});
  assert.match(p.root.text,/Termination cancelled/);
  assert.ok(cancel.disabled && cancel.hidden);
  cancel.onclick();await turn();
  assert.equal(p.calls.length,3);
});

test("cancellation gates exact request identity, state, access, freshness and receipt",async()=>{
  const good={service:"report-exports",requestId:uid(9),podUid:uid(1),bootId:uid(3),reason:"recovery",
    operation:"restart",status:"requested",canCancel:true};
  for(const change of [{canCancel:false},{operation:"stop"},{service:"reporting"},{status:"restarting"},
    {podUid:uid(4)},{bootId:uid(5)},{reason:"unsafe"},{requestId:"malformed"}]) {
    const p=await setup();
    p.show();
    p.respond=()=>({...view(),pending:[{...good,...change}]});
    await p.tick(6000);
    const cancel=p.get("secondary health-withdraw");
    assert.ok(cancel.hidden && cancel.disabled);
    cancel.onclick();
    assert.ok(p.calls.every(c=>c.action==="inspect"));
  }
  for(const role of ["auditor","owner"]){
    const p=await setup(role);
    p.show();
    p.respond=()=>({...view(),pending:[good]});
    await p.tick(6000);
    const cancel=p.get("secondary health-withdraw");
    assert.equal(cancel.disabled,role==="auditor");
    p.ms=11000;
    cancel.onclick();
    assert.ok(p.calls.every(c=>c.action==="inspect"));
  }
});

test("the nine supervised services have separate restart and termination permissions",async()=>{
  for(const id of ["report-exports","reporting","admin-history","queue-position","live-supervision",
    "workflow-preview","queue-insights","delivery-health","worker-health","directory","worker-pool"]) {
    const p=await setup();
    p.respond=()=>{
      const v=view();
      v.services=v.services.slice(0,2);
      v.services[1].instances[0].profiles=[id];
      v.services[0].id=id;
      v.services[0].instances.forEach(row=>Object.assign(row,{service:id,canRestart:false}));
      return v;
    };
    await p.tick(6000);
    p.get("health-toggle").onclick();
    const allowed=!["directory","worker-pool"].includes(id);
    assert.equal(p.get("Review termination").disabled,!allowed,id);
    assert.equal(p.get("Review restart").disabled,true,id);
    p.get("Review termination").onclick();
    assert.equal(p.get("health-confirm").hidden,!allowed,id);
  }
});

test("restart refuses expired, inactive, disabled, stale, singleton or changed targets",async()=>{
  for(const mutate of [
    (v,rows)=>{rows.pop();},(v,rows)=>{rows[1].podUid=rows[0].podUid;},
    (v,rows)=>{rows[0].canRestart=false;rows[0].blocked="Wait for cooldown";},
    (v,rows)=>{rows[1].stale=true;},(v,rows)=>{rows[0].supervised=false;},
    (v,rows)=>{delete rows[0].controlV2;},(v,rows)=>{rows[1].controlV2=false;},
    v=>{v.services[1].instances=[];},v=>{v.services[1].instances[0].controlV2=false;},
    v=>{v.services[1].instances[0].profiles=["reporting"];},
    (v)=>{v.active=false;},(v)=>{v.services[0].scope="embedded";}
  ]) {
    const p=await setup();
    p.respond=()=>{const v=view();mutate(v,v.services[0].instances);return v;};
    await p.tick(6000);
    p.show();
    assert.equal(p.get("Review restart").disabled,true);
  }
  for(const mode of ["expired","replacement","stale"]) {
    const p=await setup();
    const {send,ack,reason}=openForm(p);
    ack.checked=true;reason.value="maintenance";reason.onchange();
    if(mode==="expired")await p.tick(10000);
    if(mode==="replacement") {
      p.respond=()=>{const v=view();v.services[0].instances[0].bootId=uid(42);return v;};
      await p.tick(6000);
    }
    if(mode==="stale")p.ms=16000;
    send();
    assert.equal(p.calls.some(c=>c.action==="restart"),false);
  }
});

test("wrong tenant, hidden tab and detached views never show stale identity or accept a late response",async()=>{
  for (const state of ["wrong","hidden","left"]) {
    const p=await setup();
    p.show();
    let resolve;
    p.respond=()=>new Promise(done=>{resolve=done});
    const refresh=p.get("health-refresh").onclick();
    if(state==="hidden"){p.document.hidden=true;p.visibilitychange();}
    if(state==="left"){
      p.get("All tenants").onclick();
      assert.equal(p.visibilitychange,undefined);
    }
    resolve({...view(),tenantId:state==="wrong"?"b":"a"});
    await refresh;
    assert.doesNotMatch(p.root.text,/exports-1/);
  }
});

test("an expired gateway invalidates shared restart eligibility between refreshes",async()=>{
  const p=await setup();
  p.respond=()=>{
    const v=view();
    Object.assign(v.services[1],{status:"ready",instances:[
      {...instance(4),service:"platform-tenant",profiles:["report-exports"],lastSeen:"2026-12-25T15:59:46Z"}
    ]});
    return v;
  };
  await p.tick(6000);
  const {form}=openForm(p);
  assert.equal(form.hidden,false);
  p.ms=1000;
  await p.tick(1000);
  assert.equal(p.get("platform-tenant").lastChild.textContent,"Stale");
  assert.equal(form.hidden,true);
});

test("expired peer heartbeat closes the confirmation while the tab stays open",async()=>{
  const p=await setup();
  p.respond=()=>{const v=view();v.services[0].instances[1].lastSeen="2026-12-25T15:59:46Z";return v;};
  await p.tick(6000);
  const {ack,reason,submit,form}=openForm(p);
  ack.checked=true;reason.value="diagnostics";reason.onchange();
  assert.equal(submit.disabled,false);
  p.ms=1000;
  await p.tick(1000);
  assert.equal(p.get("report-exports").lastChild.textContent,"Degraded");
  assert.ok(p.get("Needs attention (2)"));
  assert.equal(p.get("Review restart").disabled,true);
  assert.equal(form.hidden,true);
  assert.equal(submit.disabled,true);
});

test("missing monitoring data keeps tenant settings visible and access denial stops polling",async()=>{
  const p=await setup();
  p.show();
  p.respond=()=>{throw Object.assign(Error("private"),{status:503});};
  await p.tick(6000);
  assert.match(p.get("service-health").text,/Health unavailable/);
  assert.match(p.get("service-health").text,/Acme · Active · Quality enabled · Channels voice/);
  assert.doesNotMatch(p.get("service-health").text,/exports-1|private/);
  assert.ok(p.get("Save changes"));
  p.respond=()=>{throw Object.assign(Error("private"),{status:403});};
  await p.tick(6000);
  assert.match(p.get("service-health").text,/Service access has changed/);
  assert.equal(p.get("health-refresh").disabled,true);
  p.visibilitychange();
  await p.get("health-refresh").onclick();
  assert.equal(p.calls.length,3);
});
