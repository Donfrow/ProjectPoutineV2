import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("web/app.js", import.meta.url), "utf8");
function section(start, end) {
  const i = source.indexOf(start), j = source.indexOf(end, i);
  assert.ok(i >= 0 && j > i);
  return source.slice(i, j);
}

function workspace(role = "agent") {
  const events = [];
  const session = { role, tenantId: "tenant", userId: "member", workspaceUpdates: true };
  const scope = {
    appText: source => source,
    URLSearchParams, session, events, document: { hidden: false },
    busy: false, polling: false, agentPollQueued: false, version: 1, voiceTransferPoll: 1,
    supervisorRequest: 0, supervisorPolling: false, callbackReserveAttempt: null, callbackCancelAttempt: null,
    voiceTransferAttempt: null, voiceTransfer: null, agentSnapshotPath: () => "/api/agent",
    markAgentStale: () => events.push("stale"), clearSupervisor: () => events.push("cleared"),
    welcome: () => events.push("signed out"), notice() {}, refreshMonitor() {},
    renderAgent: data => events.push(data.work), renderSupervisor: data => events.push(data.queues[0]),
    resetCallbackLifecycle() {}, find: () => ({ open: false }),
    RequestError: class extends Error {
      constructor(status, message) { super(message); this.status = status; }
    }
  };
  vm.runInNewContext([
    section("function reportHeaders(", "function appliedFilters("),
    section("async function workspaceSnapshot(", "const dayMillis"),
    section("async function loadAgentSnapshot()", "function changeCallbackReservation("),
    section("async function pollAgent(", "\nwelcome();"),
  ].join("\n"), scope);
  return scope;
}

const ticket = { tenantId: "tenant", userId: "member", ticket: "T".repeat(43) };

test("setup snapshots, edits and previews pin the displayed admin account", async () => {
  const app = workspace("admin");
  app.requestJSON = async (_, options) => options;
  vm.runInNewContext(section("async function request(", "async function requestJSON("), app);
  for (const [path, body] of [["/api/admin/setup"], ["/api/admin/setup", {}], ["/api/admin/setup/preview", {}]]) {
    const sent = await app.request(path, body);
    assert.deepEqual({ ...sent.headers }, { "X-Report-Tenant":"tenant", "X-Report-User":"member" });
  }
  app.session = null;
  await assert.rejects(app.request("/api/admin/setup"), err => err.status === 401);
  assert.equal((await app.request("/api/login", {})).headers, undefined);
});

test("Agent tickets and voice pins stay in bounded POST bodies, never the URL", async () => {
  const app = workspace();
  const voiceId = "00112233-4455-6677-8899-aabbccddeeff";
  app.agentSnapshotPath = () => "/api/agent?voiceId=" + voiceId;
  const calls = [];
  app.request = async (path, body, bearer, timeout) => {
    calls.push([path, { ...body }, bearer, timeout]);
    return calls.length === 1 ? ticket : { work: "current" };
  };
  await app.pollAgent();
  assert.deepEqual(calls, [
    ["/api/agent/updates/ticket", { voiceId }, undefined, 2000],
    ["/api/agent/updates/redeem", { voiceId, ticket: ticket.ticket }, undefined, 8000],
  ]);
  assert.deepEqual(app.events, ["current"]);
});

test("only legacy sessions use the unticketed snapshot", async () => {
  for (const role of ["agent", "supervisor"]) {
    const app = workspace(role);
    delete app.session.workspaceUpdates;
    app[role === "agent" ? "request" : "requestJSON"] = async (path, options) => {
      assert.equal(path, "/api/" + role);
      if (role === "agent") assert.equal(options, undefined);
      else {
        assert.equal(options.timeout, 4000);
        assert.equal(options.body, undefined);
        assert.deepEqual({ ...options.headers }, { "X-Report-Tenant": "tenant", "X-Report-User": "member" });
      }
      return { work: "legacy", queues: ["legacy"] };
    };
    await (role === "agent" ? app.pollAgent() : app.pollSupervisor());
    assert.deepEqual(app.events, ["legacy"]);
  }
});

test("failed update never falls back, reconnect mints a fresh ticket and resynchronizes", async () => {
  for (const role of ["agent", "supervisor"]) {
    const app = workspace(role);
    const poll = role === "agent" ? app.pollAgent : app.pollSupervisor;
    const issued = [], redeemed = [];
    app.request = async (path, body) => {
      if (path.endsWith("/ticket")) {
        const next = String(issued.length).repeat(43);
        issued.push(next);
        return { ...ticket, ticket: next };
      }
      assert.equal(path, "/api/" + role + "/updates/redeem");
      redeemed.push(body.ticket);
      if (redeemed.length === 1) throw new app.RequestError(503, "lost response");
      return { work: "current", queues: ["current"] };
    };
    await poll();
    await poll();
    assert.deepEqual(redeemed, issued);
    assert.equal(new Set(issued).size, 2);
    assert.deepEqual(app.events, [role === "agent" ? "stale" : "cleared", "current"]);
  }
});

test("account switch in a sibling tab and revoked credentials deny both workspaces", async () => {
  for (const role of ["agent", "supervisor"]) {
    for (const change of [{ userId: "other" }, { tenantId: "other" }, null]) {
      const app = workspace(role);
      let calls = 0;
      app.request = async () => {
        calls++;
        if (!change) throw new app.RequestError(401, "revoked");
        return { ...ticket, ...change };
      };
      await (role === "agent" ? app.pollAgent() : app.pollSupervisor());
      assert.equal(calls, 1);
      assert.equal(app.events.at(-1), "signed out");
    }
  }
});

test("late Agent replies are ignored after a mutation or sign-in change", async () => {
  for (const stale of [app => app.version++, app => app.session = { ...app.session }, app => app.document.hidden = true]) {
    const app = workspace();
    app.request = async path => {
      if (path.endsWith("/ticket")) return ticket;
      stale(app);
      return { work: "old" };
    };
    await app.pollAgent();
    assert.deepEqual(app.events, []);
  }
});

test("a slow Supervisor refresh cannot replace newer scope or clear it after a delayed failure", async () => {
  for (const fails of [true, false]) {
    const app = workspace("supervisor");
    let release;
    const wait = new Promise(resolve => { release = resolve; });
    let pending;
    const started = new Promise(resolve => { pending = resolve; });
    let first = true;
    app.request = async path => {
      if (path.endsWith("/ticket")) return ticket;
      if (!first) return { queues: ["new"] };
      first = false;
      pending();
      await wait;
      if (fails) throw new app.RequestError(401, "old request");
      return { queues: ["old"] };
    };
    const old = app.refreshSupervisor();
    await started;
    await app.refreshSupervisor();
    release();
    await old;
    assert.deepEqual(app.events, ["new"]);
  }
});
