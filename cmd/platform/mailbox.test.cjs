"use strict";
const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");

function workspace(request) {
  const app = readFileSync(__dirname + "/web/app.js", "utf8");
  const section = app.slice(app.indexOf("function clearEmail("), app.indexOf("function setAgentSMSWork("));
  const form = {elements:{text:{}}, reset(){this.elements.text.value = "";}};
  const status = {};
  let timeout;
  const fields = {"agent-email-reply-form":form, "agent-email-status":status};
  const node = () => ({append(){}, replaceChildren(){}, setAttribute(){}});
  const scope = {
    appText: source => source,
    window:{},
    find(name){return fields[name] ??= node();},
    crypto:{randomUUID:()=>"req1"}, bindForm(name, action){scope.send = text=>action({text},form);},
    agentEmail:null, agentFresh:true, document:{hidden:false, createElement:node},
    session:{userId:"me",tenantId:"tenant"},
    setTimeout(fn){timeout=fn;}, clearTimeout(){timeout=null;}, request
  };
  vm.runInNewContext(section, scope);
  const refresh = (id = "task") => scope.refreshEmail({id,subject:"Local email",state:"active"});
  return {form, status, refresh, send:scope.send, clear:scope.clearEmail,
    expire:()=>timeout(), switchUser:()=>{scope.session={userId:"other",tenantId:"tenant"};scope.clearEmail();}};
}

test("DCH-10 transient receipt failure clears the display and preserves only the request for this task",async () => {
  const lookups = [];
  let sends = 0;
  const ui = workspace(async (path, body) => {
    if (body) {sends++; throw {status:0};}
    if (!path.includes("/replies/")) return [{}];
    lookups.push(path);
    if (lookups.length === 1) throw {status:503};
    return {messageId:"delivery", status:"sent"};
  });
  await ui.refresh();
  ui.form.elements.text.value = "private";
  await ui.send("private");
  await ui.refresh();
  assert.equal(ui.form.elements.text.value,"");
  await ui.refresh("another");
  await ui.refresh();
  assert.deepEqual(lookups,Array(2).fill("/api/agent/email/task/replies/req1"));
  assert.equal(sends,1);
  assert.equal(ui.status.textContent,"Reply sent.");
});

test("DCH-10 expiry before a slow POST completes recovers through GET without resending",async () => {
  let settle, sends=0;
  const lookups=[];
  const ui = workspace(async (path,body)=>{
    if (body) {
      sends++;
      if (sends > 1) return {status:"unknown"};
      return new Promise(resolve=>{settle=resolve;});
    }
    if (!path.includes("/replies/")) return [{}];
    lookups.push(path);
    return {messageId:"delivery",status:"sent"};
  });
  await ui.refresh();
  ui.form.elements.text.value="private";
  const pending=ui.send("private");
  ui.expire();
  assert.equal(ui.form.elements.text.value,"");
  await ui.refresh();
  await ui.send("another");
  assert.equal(sends,1);
  settle({messageId:"delivery",status:"sent"});
  await pending;
  assert.equal(ui.status.textContent,"");
  await ui.refresh();
  assert.deepEqual(lookups,["/api/agent/email/task/replies/req1"]);
  assert.equal(ui.status.textContent,"Reply sent.");
});

test("DCH-10 lost send acknowledgement uses an assigned read and never sends automatically", async () => {
  const sends = [], lookups = [];
  const ui = workspace(async (path, body) => {
    if (body) { sends.push({...body}); throw {status:0}; }
    if (!path.includes("/replies/")) return [{}];
    lookups.push(path);
    return {messageId:"delivery", status:"sent"};
  });
  await ui.refresh();
  await ui.send("Answer");
  assert.ok(ui.form.hidden);
  await ui.send("Answer");
  await ui.refresh();
  assert.deepEqual(lookups, ["/api/agent/email/task/replies/req1"]);
  assert.deepEqual(sends, [{text:"Answer", requestId:"req1"}]);
  assert.equal(ui.status.textContent, "Reply sent.");
  assert.equal(ui.form.hidden, false);
  assert.equal(ui.form.elements.text.readOnly, false);
});

test("DCH-7 changing sessions drops pending reply identity but an unresolved send still locks the thread", async () => {
  let blocked = false, writes = 0;
  const lookups = [];
  const ui = workspace(async (path, body) => {
    if (body) {
      writes++;
      blocked = true;
      return {messageId:"delivery",status:"unknown"};
    }
    if (path.includes("/replies/")) lookups.push(path);
    return [{pendingDelivery:blocked}];
  });
  await ui.refresh();
  await ui.send("Answer");
  assert.ok(ui.form.hidden);
  ui.switchUser();
  await ui.refresh();
  await ui.send("Another");
  assert.equal(writes, 1);
  assert.match(ui.status.textContent,/unconfirmed/);
  assert.ok(ui.form.hidden);
  blocked = false;
  await ui.refresh();
  assert.equal(ui.status.textContent,"");
  assert.equal(ui.form.hidden,false);
  assert.deepEqual(lookups,[]);
});

test("DCH-10 a late receipt never updates a new agent session",async () => {
  let finish;
  const ui = workspace(async (path, body) => {
    if (body) return {messageId:"delivery",status:"unknown"};
    if (path.includes("/replies/")) return new Promise(resolve=>{finish=resolve;});
    return [{}];
  });
  await ui.refresh();
  await ui.send("Answer");
  const previous = ui.refresh();
  await new Promise(resolve=>setImmediate(resolve));
  ui.switchUser();
  await ui.refresh();
  finish({messageId:"delivery",status:"sent"});
  await previous;
  assert.equal(ui.status.textContent,"");
});
