"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const vm = require("node:vm");

test("ACD-6 policy editor protects pending offers and reloads after a conflict", async () => {
  function toolElement(parent, tag, textContent = "") {
    const node = {
      tag, textContent, children: [], value: "",
      get valueAsNumber() { return this.value === "" ? NaN : Number(this.value); },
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
  const member = {agentId: "a", reserveAgent: false, slotEnabled: true, dispatchPriority: 2, skills: ["en", "fr"], digitalMax: 1, capacityRevision: 3};
  const policy = {requiredSkill: "fr", revision: 5, members: [member], overflowSeconds: 70, offeredSeconds: {a: 50}};
  const writes = [];
  await api.mountPriority(root, async (path, data) => {
    if (path === "/api/admin") return {queues: [{id: "q", name: "Queue"}]};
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
  assert.equal(root.find("button").length, 2);
});
