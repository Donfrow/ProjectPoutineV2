"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const vm = require("node:vm");

function editor() {
  function toolElement(parent, tag, textContent = "") {
    const node = {
      tag, textContent, children: [], value: "",
      get valueAsNumber() { return this.value === "" ? NaN : Number(this.value); },
      focus() {},
      setAttribute() {},
      addEventListener(name, f) { this[name] = f; },
      replaceChildren() { this.children = []; },
      find(tag) { return [...(this.tag === tag ? [this] : []), ...this.children.flatMap(n => n.find(tag))]; }
    };
    if (tag === "option" && !parent.children.length) {
      Object.defineProperty(node, "value", {set(value) { parent.value = value; }});
    }
    parent.children.push(node);
    return node;
  }
  const root = toolElement({children: []}, "section");
  const api = {toolElement};
  vm.runInNewContext(readFileSync(__dirname + "/web/priority.js", "utf8"), api);
  return {root, api};
}

test("CAP-1 resolves names beyond the first Admin page without displaying identifiers", async () => {
  const {root, api} = editor();
  const people = Array.from({length:103}, (_, n) => ({
    id:"00000000-0000-4000-8000-"+String(n).padStart(12, "0"), displayName:"Person "+n, email:n+"@example.test"
  }));
  const batches = [];
  await api.mountPriority(root, async path => {
    if (path === "/api/admin") return {queues:[{id:"q", name:"Support"}], agents:[people[0]]};
    if (path === "/api/admin/priority/q") return {
      members:people.map(p => ({agentId:p.id})), offeredSeconds:{}, overflowSeconds:0
    };
    const ids = path.split("?agentIds=")[1].split(",");
    batches.push(ids.length);
    return {agents:people.filter(p => ids.includes(p.id) && p !== people[102])};
  }, () => true);
  assert.deepEqual(batches, [100,2]);
  const options = root.find("select")[1].children;
  assert.match(options[102].textContent, /Person 101/);
  assert.equal(options[102].disabled, false);
  assert.equal(options[103].disabled, true);
  assert.doesNotMatch(options[103].textContent, /00000000/);
});

test("ACD-6 policy editor protects pending offers and reloads after a conflict", async () => {
  const {root, api} = editor();
  const member = {agentId: "a", reserveAgent: false, slotEnabled: true, dispatchPriority: 2, skills: ["en", "fr"], digitalMax: 1, capacityRevision: 3};
  const policy = {requiredSkill: "fr", revision: 5, members: [member], overflowSeconds: 70, offeredSeconds: {a: 50}};
  const writes = [];
  await api.mountPriority(root, async (path, data) => {
    if (path === "/api/admin") return {queues: [{id: "q", name: "Queue"}], agents: [{id: "a", displayName: "Ali", email: "a@example.test"}]};
    assert.equal(path, "/api/admin/priority/q");
    if (!data) return policy;
    writes.push(data);
    throw {status: 409};
  }, () => true);
  const [required, wait, skills, slot, reserve, rank, capacity] = root.find("input");
  const pick = root.find("select")[1];
  const [reload, save] = root.find("button");
  assert.equal(slot.disabled, true);
  assert.equal(capacity.disabled, true);
  required.value = "es";
  required.input();
  assert.equal(save.disabled, true);
  await save.click();
  assert.equal(writes.length, 0);
  required.value = "fr";
  pick.value = "a";
  pick.change();
  assert.equal(save.disabled, false);
  assert.equal(capacity.disabled, false);
  for (const value of ["", 0, 1.5, 5]) {
    capacity.value = value;
    capacity.input();
    assert.equal(save.disabled, true);
    await save.click();
    assert.equal(writes.length, 0);
  }
  capacity.value = 3;
  capacity.input();
  assert.equal(save.disabled, false);
  slot.checked = false;
  slot.input();
  assert.equal(save.disabled, true);
  slot.checked = true;
  reserve.checked = true;
  reserve.input();
  assert.equal(save.disabled, true);
  wait.value = 50;
  wait.input();
  assert.equal(save.disabled, false);
  rank.value = "";
  rank.input();
  assert.equal(save.disabled, true);
  rank.value = 9;
  skills.value = "fr,fr";
  skills.input();
  assert.equal(save.disabled, true);
  skills.value = "fr";
  skills.input();
  assert.equal(save.disabled, false);
  await save.click();
  assert.deepEqual(JSON.parse(JSON.stringify(writes)), [
    {revision: 5, requiredSkill: "fr", overflowSeconds: 50,
      member: {...member, reserveAgent: true, skills: ["fr"], dispatchPriority: 9, digitalMax: 3}}
  ]);
  assert.deepEqual(root.find("button"), [reload]);
  assert.match(root.find("p")[0].textContent, /Reload/);
  await reload.click();
  assert.equal(root.find("button").length, 3);
});

test("CAP-1/2 channel settings follow the selected member and survive a pause, conflict or lost reply", async () => {
  const {root, api} = editor();
  const limits = Object.fromEntries(["chat","sms","email","whatsapp","customapi","synthetic"].map(key => [key, {ready: true, max: 4}]));
  const a = {agentId:"a", skills:[], slotEnabled:true, reserveAgent:false, dispatchPriority:0,
    digitalMax:3, capacityRevision:7, channelLimits:limits};
  const b = {...a, agentId:"b", capacityRevision:12, channelLimits:{...limits, chat:{ready:false, max:1}}};
  const policy = {requiredSkill:"", revision:8, overflowSeconds:0, offeredSeconds:{a:12}, members:[a,b]};
  const writes = [];
  await api.mountPriority(root, async (path, data) => {
    if (path === "/api/admin") return {queues:[{id:"q", name:"Queue"}],
      agents: [a,b].map(({agentId:id}) => ({id, displayName:id, email:id+"@example.test"}))};
    assert.equal(path, "/api/admin/priority/q");
    if (!data) return policy;
    writes.push(JSON.parse(JSON.stringify(data)));
    throw {status:503};
  }, () => true);
  const [reload, save, cancel] = root.find("button");
  const [,pick,chat,...rest] = root.find("select");
  const ready = root.find("input")[7];
  assert.equal(rest.length, 5);
  assert.ok(chat.disabled && ready.disabled);
  pick.value = "a";
  pick.change();
  assert.ok(ready.checked && !chat.disabled);
  assert.equal(Number(chat.value), 4);
  for (const value of ["", "0", "1.5", "5"]) {
    chat.value = value;
    chat.input();
    assert.equal(save.disabled, true);
    await save.click();
    assert.equal(writes.length, 0);
  }
  pick.value = "b";
  pick.change();
  assert.equal(ready.checked, false);
  assert.equal(Number(chat.value), 1);
  assert.equal(save.disabled, false);
  ready.checked = true;
  ready.input();
  cancel.click();
  assert.equal(root.find("input")[7].checked, false);
  const member = root.find("select")[1];
  member.value = "a";
  member.change();
  const channel = root.find("select")[2], pause = root.find("input")[7];
  channel.value = "2";
  channel.input();
  pause.checked = false;
  pause.input();
  const submit = root.find("button")[1];
  assert.equal(submit.disabled, false);
  await submit.click();
  assert.deepEqual(writes, [{requiredSkill:"", revision:8, overflowSeconds:0,
    member:{...a, channelLimits:{...limits, chat:{ready:false, max:2}}}}]);
  assert.match(root.find("p")[0].textContent, /Reload/);
  assert.deepEqual(root.find("button"), [reload]);
  for (const bad of [null, {...limits, chat:undefined}, {...limits, chat:{max:1}}, {...limits, other:{ready:true,max:1}}]) {
    a.channelLimits = bad;
    await reload.click();
    const choice = root.find("select")[1];
    choice.value = "a";
    choice.change();
    const blocked = root.find("button")[1];
    assert.equal(blocked.disabled, true);
    await blocked.click();
    assert.equal(writes.length, 1);
  }
});
