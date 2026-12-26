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

test("GUI-3 French labels preserve assignment values, subjects and voice retry state", () => {
  const labels = JSON.parse(readFileSync(new URL("./web/i18n/app.json", import.meta.url), "utf8"));
  const fields = {};
  const ui = {
    PoutineUI: { translator: scope => {
      assert.equal(scope, "app");
      return key => labels[key] ?? key;
    } },
    find: id => fields[id] ??= {},
    Option: class { constructor(text, value) { Object.assign(this, { text, value }); } },
    showCapacity() {},
    notice() { fields.notice.textContent = ""; },
  };
  runInNewContext(section("const appText =", "const find =") +
    section("const voiceEndUncertainMessage", "let dispositionChoiceRequired") +
    section("function voiceHoldFor(", "function browserVoiceMuted(") +
    section("function showAssignments(", "function renderAgent(data)"), ui);
  const picker = fields["assignment-picker"] = { options: [], replaceChildren(...items) { this.options = items; } };
  const work = { id: "fixed-id", subject: "Queues", state: "offered" };
  ui.showAssignments({ work, assignments: [{ work }], digitalMax: 2 });
  assert.equal(picker.value, work.id);
  assert.equal(picker.options[0].text, "1. Offre · Queues");
  const message = labels["Could not confirm the hold request. Retry the same request."];
  assert.match(message, /mise en attente/);
  fields.notice = { textContent: message };
  ui.voiceHoldAttempt = { uncertain: true };
  ui.syncVoiceHold({});
  assert.equal(fields.notice.textContent, "");
  assert.equal(ui.voiceHoldAttempt, null);
});

// Evaluate only the new polling code, without booting an authenticated browser.
function workspace(request) {
  const state = {
    appText: source => source,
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
  runInNewContext(section("class RequestError", "async function request(") +
    section("function changeAgent(", "function completeInteraction(") +
    section("let agentLease =", "function renderAgent(data)") +
    section("let adminRead =", "async function refreshHistory()"), state);
  return state;
}

const lease = (generation, ms = 30000) => ({
  available: true, presence: { generation, expiresAt: new Date(Date.now() + ms).toISOString() },
});

test("admin intake rejects missing queues, reserved IDs and oversized UTF-8 values", () => {
  const ui = {TextEncoder, appText: source => source};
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

for (const status of [0, 502, 503, "truncated"]) {
  test("reconciles availability before further actions after " + status, async () => {
    const ui = workspace(async () => {
      if (status === "truncated") return null;
      throw {status};
    });
    ui.syncPresence(lease("previous"));
    await assert.rejects(ui.changeAgent("availability", {available:false}), /confirm availability/);
    assert.equal(ui.stale, true);
    assert.equal(ui.polls, 1);
    let renewals = 0;
    ui.request = async () => { renewals++; };
    await ui.renewPresence();
    assert.equal(renewals, 0);
    assert.equal(ui.syncPresence(lease("confirmed")).available, true);
  });
  test("keeps the intake form for an identical retry after " + status, async () => {
    let submit;
    const ui = {
      appText: source => source,
      session: {role:"admin"},
      bindForm: (_, action) => { submit = action; },
      request: async () => {
        if (status === "truncated") return null;
        throw {status};
      },
    };
    runInNewContext(section("class RequestError", "async function request(") +
      section('bindForm("create-interaction"', 'bindForm("disposition-form"'), ui);
    await assert.rejects(submit({externalId:"retry"}, {reset: () => assert.fail("lost retry values")}), /same external ID/);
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

function historyWorkspace(request) {
  const rows = [];
  const table = {
    hidden: true,
    setAttribute(name, value) { this[name] = value; },
    removeAttribute(name) { delete this[name]; },
  };
  const status = {};
  const elements = { "history-table": table, "history-status": status, "history-rows": { replaceChildren() { rows.length = 0; } } };
  const ui = {
    appText: source => source,
    session: { role: "admin" }, request, rows, table, status,
    find: id => elements[id],
    document: { createElement: () => ({}) },
    callbackHistoryLabels: new Map(),
    setRows(id, records, columns) {
      assert.equal(id, "history-rows");
      rows.splice(0, rows.length, ...records.map(columns));
    },
  };
  runInNewContext(section("const eventLabels =", "const utcTime =") +
    section("let adminRead =", "const callbackPolicyPath ="), ui);
  return ui;
}

const receipt = { kind: "task.received", interactionId: "abc", revision: 0, occurredAt: "2026-12-25T12:00:00Z" };

test("INT-4 Admin History distinguishes receipt from queue admission", async () => {
  const events = [receipt];
  const ui = historyWorkspace(async path => {
    assert.equal(path, "/api/admin/history");
    return { events };
  });
  const { rows, table, status } = ui;
  await ui.refreshHistory();
  assert.equal(table.hidden, false);
  assert.equal(rows.length, 1);
  assert.equal(rows[0][0], "Task received");
  assert.equal(rows[0][1].textContent, receipt.interactionId);
  assert.equal(rows[0][2], 0);
  assert.equal(rows[0][3].dateTime, receipt.occurredAt);
  assert.match(status.textContent, /1 event shown.*local time zone/);

  events.unshift({ ...receipt, kind: "interaction.enqueued", revision: 1, occurredAt: "2026-12-25T12:01:00Z" });
  await ui.refreshHistory();
  assert.deepEqual(rows.map(row => [row[0], row[2]]), [["Interaction queued", 1], ["Task received", 0]]);
  ui.request = async () => { throw new Error("offline"); };
  await assert.rejects(ui.refreshHistory(), /offline/);
  assert.match(status.textContent, /stale/);
  assert.equal(table.hidden, false);
});

for (const result of ["success", "failure"]) {
  const settle = delayed => result === "success" ? delayed.resolve({ events: [receipt] }) : delayed.reject({ status: 401 });

  test("Admin History ignores late " + result + " after account replacement", async () => {
    const delayed = Promise.withResolvers();
    const ui = historyWorkspace(() => delayed.promise);
    const pending = ui.refreshHistory();
    ui.session = { role: "admin" };
    ui.status.textContent = "New account";
    settle(delayed);
    await pending;
    assert.equal(ui.rows.length, 0);
    assert.equal(ui.table.hidden, true);
    assert.equal(ui.status.textContent, "New account");
  });

  test("Admin History ignores older " + result + " during a newer refresh", async () => {
    const delayed = Promise.withResolvers();
    const newer = Promise.withResolvers();
    const ui = historyWorkspace(() => delayed.promise);
    const first = ui.refreshHistory();
    ui.request = () => newer.promise;
    const second = ui.refreshHistory();
    settle(delayed);
    await first;
    assert.equal(ui.rows.length, 0);
    assert.equal(ui.table["aria-busy"], "true");
    assert.match(ui.status.textContent, /Loading/);
    newer.resolve({ events: [{ ...receipt, interactionId: "new" }] });
    await second;
    assert.equal(ui.rows[0][1].textContent, "new");
    assert.equal(ui.table["aria-busy"], undefined);
  });
}

test("sign-out clears Admin History and its busy state even with a pending read", async () => {
  const ui = historyWorkspace(async () => ({ events: [receipt] }));
  await ui.refreshHistory();
  const delayed = Promise.withResolvers();
  ui.request = () => delayed.promise;
  const pending = ui.refreshHistory();
  ui.session = null;
  ui.resetHistory();
  assert.equal(ui.table["aria-busy"], undefined);
  delayed.resolve({ events: [receipt] });
  await pending;
  assert.equal(ui.rows.length, 0);
  assert.equal(ui.table.hidden, true);
  assert.match(ui.status.textContent, /Refresh to load/);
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
