import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { runInNewContext } from "node:vm";

const source = readFileSync(new URL("./web/app.js", import.meta.url), "utf8");
function section(start, end) {
  const begin = source.indexOf(start);
  const stop = source.indexOf(end, begin);
  assert.ok(begin >= 0 && stop > begin);
  return source.slice(begin, stop);
}

// Evaluate only the new polling code, without booting an authenticated browser.
function workspace(request) {
  const state = {
    session: { role: "agent" }, document: { hidden: false }, stateLabels: {}, request,
    Date: { now: Date.now, parse: Date.parse },
    operation: fn => fn(),
    updateAgentControls() {},
    renderAgent: data => state.syncPresence(data),
    status: { dataset: {} }, timers: [], stale: false, polls: 0, renders: 0,
    setTimeout: fn => state.timers.push(fn),
    find: () => state.status,
    markAgentStale: () => { state.stale = true; },
    pollAgent: demand => { assert.equal(demand, true); state.polls++; },
    renderAdmin: () => state.renders++,
  };
  runInNewContext(section("function changeAgent(", "function completeInteraction(") +
    section("let agentLease =", "function renderAgent(data)") +
    section("let adminRead =", "async function refreshHistory()"), state);
  return state;
}

const lease = (generation, ms = 30000) => ({
  available: true, presence: { generation, expiresAt: new Date(Date.now() + ms).toISOString() },
});

test("admin intake rejects missing queues, reserved IDs and oversized UTF-8 values", () => {
  const ui = {TextEncoder};
  runInNewContext(section("function intakeProblem(", "function updateIntakeControls("),ui);
  assert.match(ui.intakeProblem("", "abc", "test"), /queue/);
  assert.match(ui.intakeProblem("q", " CHAT:123", "test"), /reserved/);
  assert.match(ui.intakeProblem("q", "abc", "é".repeat(101)), /bytes/);
  assert.equal(ui.intakeProblem("q", "abc", "é".repeat(100)), "");
});

test("heartbeat runs independently when visible and does not invent a lab lease", async () => {
  let calls = 0;
  const ui = workspace(async (path, payload) => {
    assert.equal(path, "/api/agent/presence");
    assert.equal(payload.generation, "owner");
    calls++;
    return lease("owner", 60000).presence;
  });
  ui.syncPresence({ available: true });
  await ui.renewPresence();
  ui.syncPresence(lease("owner"));
  ui.document.hidden = true;
  await ui.renewPresence();
  assert.equal(calls, 0);
  ui.document.hidden = false;
  ui.busy = true;
  await Promise.all([ui.renewPresence(), ui.renewPresence()]);
  assert.equal(calls, 1);
  assert.equal(ui.status.textContent, "Available");
});

for (const status of [401, 409, "expired"]) {
  test("requires a snapshot and explicit availability after " + status, async () => {
    let calls = 0;
    const ui = workspace(async () => { calls++; throw { status }; });
    ui.syncPresence(lease("owner"));
    if (status === "expired") ui.Date.now = () => Date.now() + 60000;
    await ui.renewPresence();
    assert.equal(ui.polls, 1);
    assert.equal(ui.stale, true);
    assert.equal(ui.syncPresence(lease("owner")).available, false);
    await ui.renewPresence();
    assert.equal(calls, status === "expired" ? 0 : 1);
    ui.Date.now = Date.now;
    ui.syncPresence({ available: false });
    const paths = [];
    ui.request = async (path, input) => {
      paths.push(path);
      if (path.endsWith("/availability")) return lease("reacquired");
      assert.equal(input.generation, "reacquired");
      return lease("reacquired").presence;
    };
    await ui.changeAgent("availability", { available: true });
    await ui.renewPresence();
    assert.deepEqual(paths, ["/api/agent/availability", "/api/agent/presence"]);
  });
}

test("late heartbeat rejection cannot revoke a new generation", async () => {
  let reject;
  const ui = workspace(() => new Promise((_, fail) => { reject = fail; }));
  ui.syncPresence(lease("old"));
  const pending = ui.renewPresence();
  ui.syncPresence(lease("new"));
  reject({ status: 409 });
  await pending;
  assert.equal(ui.stale, false);
  assert.equal(ui.polls, 0);
});

test("receipt stays received until a routing state exists", async () => {
  const receipt = { id: "abc", state: "received" };
  const paths = [];
  const ui = workspace(async path => {
    paths.push(path);
    return paths.length === 1 ? receipt : { ...receipt, state: "offered" };
  });
  ui.session = { role: "admin" };
  const row = { isConnected: true };
  await ui.trackReceipt(ui.session, receipt, row);
  assert.match(row.textContent, /received/);
  assert.equal(ui.timers.length, 1);
  await ui.trackReceipt(ui.session, receipt, row);
  assert.match(row.textContent, /queued/);
  assert.deepEqual(paths, ["/api/admin/intake/abc", "/api/admin/intake/abc", "/api/admin"]);
  assert.equal(ui.renders, 1);
});

test("stale admin receipt response is ignored after sign-out", async () => {
  let finish;
  const ui = workspace(() => new Promise(resolve => { finish = resolve; }));
  ui.session = { role: "admin" };
  const row = { isConnected: true };
  const pending = ui.trackReceipt(ui.session, { id: "abc" }, row);
  ui.session = null;
  finish({ id: "abc", state: "pending" });
  await pending;
  assert.equal(row.textContent, undefined);
  assert.equal(ui.renders, 0);
  assert.equal(ui.timers.length, 0);
});
