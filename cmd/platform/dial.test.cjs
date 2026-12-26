"use strict";
const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

function form() {
  const html = fs.readFileSync(__dirname + "/web/index.html", "utf8");
  const nodes = new Map();
  const element = id => {
    assert.ok(html.includes('id="' + id + '"'));
    if (!nodes.has(id)) nodes.set(id, { addEventListener(name, fn) { this[name] = fn; } });
    return nodes.get(id);
  };
  const ui = {window: {}, session: {role: "agent"}, document: {getElementById: element}};
  vm.runInNewContext(fs.readFileSync(__dirname + "/web/dial.js", "utf8"), ui);
  const input = element("agent-dial-digits");
  return {
    ui, input, result: element("agent-dial-result"), button: element("agent-dial-check"),
    type(value) { input.value = value; input.input(); },
    submit() { return element("agent-dial-form").submit({preventDefault() {}}); }
  };
}

test("DPL-3 agent form sends the exact number only to the preview endpoint", async () => {
  const f = form();
  const calls = [];
  f.ui.request = async (path, body) => { calls.push([path, JSON.stringify(body)]); return {allowed: true}; };
  for (const invalid of ["", "+", " 123", "12#", "12X", "1".repeat(33), "１２３"]) {
    f.type(invalid);
    assert.equal(f.button.disabled, true);
    await f.submit();
  }
  f.type("+12025550123");
  assert.equal(f.button.disabled, false);
  await f.submit();
  assert.deepEqual(calls, [["/api/agent/dial/check", '{"digits":"+12025550123"}']]);
  assert.match(f.result.textContent, /allows/);
  f.ui.request = async () => ({allowed: false});
  await f.submit();
  assert.match(f.result.textContent, /blocked/);
  f.ui.request = async () => ({allowed: "true"});
  await f.submit();
  assert.match(f.result.textContent, /Could not verify/);
});

test("DPL-3 stale results are suppressed on edits and sign out", async () => {
  const f = form();
  let finish;
  f.ui.request = () => new Promise(resolve => { finish = resolve; });
  for (const clear of [false, true]) {
    f.type("123");
    const waiting = f.submit();
    assert.equal(f.button.disabled, true);
    if (clear) f.ui.window.agentDial.clear();
    else f.type("456");
    finish({allowed: true});
    await waiting;
    assert.equal(f.result.textContent, "");
    assert.equal(f.input.value, clear ? "" : "456");
    assert.equal(f.button.disabled, clear);
  }
});
