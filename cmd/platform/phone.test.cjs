const assert = require("node:assert/strict");
const { test } = require("node:test");
const vm = require("node:vm");
const fs = require("node:fs");
const path = require("node:path");
const { webcrypto } = require("node:crypto");
const source = fs.readFileSync(path.join(__dirname, "web", "phone.js"), "utf8");

const first = "f313ec36-a143-4b2f-bf58-09b39094a3df";
const next = "58bdc55c-a4e4-4805-bc8b-7128cb222661";
const free = { state: "free", canRelease: true };
function lease(state = "mine", generation = first) {
  return { state, generation, canRelease: true, expiresAt: new Date(Date.now()+45000).toISOString() };
}
const settle = () => new Promise(resolve => setImmediate(resolve));

function tab(...responses) {
  const controls = {}, calls = [], releases = [], timers = new Map();
  const element = () => ({ addEventListener(name, fn) { this[name] = fn; } });
  for (const suffix of ["", "-state", "-use", "-release", "-refresh"]) {
    controls["agent-phone"+suffix] = element();
  }
  const window = element();
  const env = {
    window, document: { getElementById: id => controls[id] },
    session: { role: "agent", tenantId: first, userId: next }, crypto: webcrypto,
    setTimeout(fn, delay) { timers.set(fn, delay); return fn; },
    clearTimeout(fn) { timers.delete(fn); },
    async request(endpoint, body, token, timeout) {
      calls.push({ endpoint, ...body, token, timeout });
      const reply = responses.shift();
      if (reply?.status) throw reply;
      return reply;
    },
    async fetch(endpoint, init) { releases.push({ endpoint, ...init, body: JSON.parse(init.body) }); }
  };
  vm.runInNewContext(source, env);
  return {
    env, window, timers, calls, releases,
    async open() {
      const panel = controls["agent-phone"];
      panel.open = true;
      panel.toggle();
      await settle();
    },
    async click(action) { controls["agent-phone-"+action].click(); await settle(); },
    async tick() {
      const fn = [...timers].sort((a,b) => a[1]-b[1])[0]?.[0];
      assert.ok(fn);
      timers.delete(fn);
      fn();
      await settle();
    },
    get message() { return controls["agent-phone-state"].textContent; },
    get canUse() { return !controls["agent-phone-use"].disabled; },
    get canRelease() { return !controls["agent-phone-release"].disabled; }
  };
}

test("explicit acquire, renewal and release stay within one tab", async () => {
  const t = tab(free, lease(), lease(), free);
  await t.open();
  assert.equal(t.canUse, true);
  assert.equal(t.canRelease, false);
  assert.equal(t.calls.length, 1);
  await t.click("use");
  assert.equal(t.canRelease, true);
  assert.equal(t.canUse, false);
  assert.ok(Math.abs(Math.min(...t.timers.values()) - 5000)<250);
  await t.tick();
  await t.click("release");
  assert.deepEqual(t.calls.map(c => c.action), ["status","acquire","renew","release"]);
  assert.deepEqual(t.calls.map(c => c.generation), [undefined,undefined,first,first]);
  assert.equal(new Set(t.calls.map(c => c.holder)).size, 1);
  for (const c of t.calls) {
    assert.match(c.holder,/^[0-9a-f]{64}$/);
    assert.equal(c.tenantId,first);
    assert.equal(c.userId,next);
    assert.equal(c.endpoint,"/api/agent/phone/lease");
    assert.equal(c.timeout, 4000);
    assert.ok(!t.message.includes(c.holder));
  }
  assert.equal(t.timers.size, 0);
  assert.equal(t.canUse, true);
});

test("busy status never takes over automatically, lost renewal stops", async () => {
  const a = tab(lease());
  const b = tab(lease("busy"), lease("mine",next), { status: 409 }, free);
  await a.open();
  await b.open();
  assert.match(b.message,/Another tab/);
  assert.notEqual(a.calls[0].holder,b.calls[0].holder);
  assert.equal(b.calls.length, 1);
  await b.click("use");
  assert.equal(b.calls[1].action,"takeover");
  assert.equal(b.calls[1].generation,first);
  await b.tick();
  assert.equal(b.calls[2].generation,next);
  assert.equal(b.timers.size,0);
  assert.equal(b.canRelease || b.canUse,false);
  assert.match(b.message,/Refresh/);
  await b.click("refresh");
  assert.equal(b.calls[3].action,"status");
  assert.equal(b.canUse,true);
});

test("blocked work prevents release and takeover, expiry disables actions", async () => {
  for (const status of [lease("busy"),lease(),free]) {
    const t = tab({ ...status, canRelease: false });
    await t.open();
    await t.click("release");
    await t.click("use");
    assert.equal(t.canUse || t.canRelease,false);
    assert.match(t.message,/Finish assigned work/);
    assert.equal(t.calls.length,1);
  }
  const t = tab(lease("busy"));
  await t.open();
  await t.tick();
  assert.equal(t.canUse,false);
  assert.match(t.message,/expired/);
});

test("page hide and sign-out release the exact generation, drop late results and rotate the secret", async () => {
  for (const close of [w => w.pagehide(), w => w.agentPhone.stop()]) {
    let finish;
    const t = tab(lease(),new Promise(resolve => {finish=resolve;}),free);
    await t.open();
    await t.tick();
    close(t.window);
    finish(lease());
    await settle();
    assert.equal(t.timers.size,0);
    assert.equal(t.canRelease,false);
    assert.equal(t.releases.length,1);
    assert.equal(t.releases[0].keepalive,true);
    assert.deepEqual(t.releases[0].body,{action:"release",holder:t.calls[0].holder,generation:first,tenantId:first,userId:next});
    await t.open();
    assert.notEqual(t.calls[2].holder,t.calls[0].holder);
  }
});

test("ignore a late grant and fail closed on malformed or failed checks", async () => {
  let finish;
  const t = tab(free,new Promise(resolve => {finish=resolve;}));
  await t.open();
  await t.click("use");
  t.window.pagehide();
  finish(lease());
  await settle();
  assert.equal(t.canRelease,false);
  assert.equal(t.timers.size,0);
  for (const invalid of [null,{status:403},{status:503},lease("mine","invalid"),{...lease(), expiresAt: "2000-01-01"}]) {
    const tabWithError = tab(invalid);
    await tabWithError.open();
    assert.equal(tabWithError.canUse || tabWithError.canRelease,false);
    assert.equal(tabWithError.timers.size,0);
  }
});
