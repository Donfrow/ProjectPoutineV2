import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("web/app.js", import.meta.url), "utf8");
const reportCode = source.slice(source.indexOf("class RequestError "), source.indexOf("function workflowRequest(")) +
  source.slice(source.indexOf("const dayMillis"), source.indexOf("const qualityPath"));
const path = "/api/reporting/exports";
const tenantId = "11111111-1111-4111-8111-111111111111";
const userId = "22222222-2222-4222-8222-222222222222";
const ticket = { id: "A".repeat(26) };
const csv = () => new Response("fixture", { headers: {
  "content-type": "text/csv; charset=utf-8", "content-disposition": 'attachment; filename="queue-report.csv"',
} });
function workspace() {
  const elements = new Map();
  function find(id) {
    if (!elements.has(id)) elements.set(id, { replaceChildren() {} });
    return elements.get(id);
  }
  const fields = { from: {value: "2026-11-01"}, to: {value: "2026-11-02"}, zone: {value: "UTC"} };
  find("report-form").elements = fields;
  const calls = [], downloads = [], callbacks = [];
  const data = {
    zone: "UTC", from: "2026-11-01T00:00:00Z", to: "2026-11-02T00:00:00Z", asOf: "2026-11-03T00:00:00Z",
    daily: [{date: "2026-11-01", entered: 0, acceptedLegs: 0, completed: 0, abandoned: 0}],
    wait: {}, handling: {}, wrapUp: {}, callbackLifecycle: true,
  };
  const app = {
    appText: source => source,
    reportRequest: 0, session: {role: "reporting", userId, tenantId},
    find, fields, calls, downloads, callbacks, data, button: find("report-export"), status: find("report-status"),
    setRows() {}, resetCallbackLifecycle() {}, refreshCallbackLifecycle(...args) { callbacks.push(args); },
    utcTime: {format: date => date.toISOString()}, notice() {},
    welcome() { app.session = null; app.resetReport(); },
    URLSearchParams, AbortSignal, setTimeout() {}, URL: {createObjectURL: () => "blob:report"},
    document: { createElement: () => ({ click() { downloads.push(this.download); } }) },
    result: () => Response.json(data), issue: () => Response.json(ticket, {status: 201}), claim: csv,
    async fetch(url, options) {
      calls.push({url, options});
      if (url === path) return app.issue();
      return url.startsWith(path + "/") ? app.claim(options) : app.result();
    },
  };
  vm.runInNewContext(reportCode, app);
  return app;
}

test("default UTC uses calendar dates and requests a fresh daily CSV with the displayed account", async () => {
  const app = workspace();
  await app.downloadReport();
  assert.equal(app.calls.length, 0);
  await app.runReport();
  assert.equal(app.calls[0].url, "/api/reporting?from=2026-11-01&to=2026-11-02&zone=UTC");
  assert.equal(app.calls[0].options.method, "GET");
  assert.equal(app.calls[0].options.headers["X-Report-Tenant"], tenantId);
  assert.equal(app.calls[0].options.headers["X-Report-User"], userId);
  assert.equal(app.find("report-daily").hidden, false);
  assert.match(app.find("report-window").textContent, /2026-11-02 exclusive in UTC \(24 elapsed hours\)/);
  await Promise.all([app.downloadReport(), app.downloadReport()]);
  assert.equal(app.calls.length, 3);
  assert.equal(app.calls[1].url, path);
  assert.deepEqual(JSON.parse(app.calls[1].options.body), {
    from: "2026-11-01", to: "2026-11-02", zone: "UTC", daily: true, tenantId, userId,
  });
  assert.equal(app.calls[2].url, path + "/" + ticket.id);
  assert.equal(app.calls[2].options.redirect, "error");
  assert.equal(app.calls[2].options.cache, "no-store");
  assert.ok(app.calls[2].options.signal instanceof AbortSignal);
  assert.deepEqual(app.downloads, ["queue-report.csv"]);
});

test("missing or ambiguous identity and sibling-tab account changes prevent previews and downloads", async () => {
  for (const change of [
    { tenantId: undefined }, { userId: null }, { userId: [userId] }, { tenantId: tenantId + "," + userId },
    { role: "admin" }, { tenantId: "" },
  ]) {
    const app = workspace();
    Object.assign(app.session, change);
    await app.runReport();
    assert.equal(app.session, null);
    assert.equal(app.calls.length, 0);
    assert.equal(app.button.disabled, true);
  }
  for (const status of [401, 403]) {
    const app = workspace();
    app.result = () => Response.json({}, {status});
    await app.runReport();
    assert.equal(app.session, null);
    assert.equal(app.find("report-data").hidden, true);
    assert.equal(app.button.disabled, true);
    assert.equal(app.calls.length, 1);
  }
  const app = workspace();
  await app.runReport();
  app.session.userId = "33333333-3333-4333-8333-333333333333";
  await app.downloadReport();
  assert.equal(app.button.disabled, true);
  assert.equal(app.calls.length, 1);
});

test("civil days survive DST while callback details keep a 744 elapsed hour limit", async () => {
  for (const [from, to, start, end, hours] of [
    ["2026-03-08", "2026-03-09", "05", "04", 23],
    ["2026-11-01", "2026-11-02", "04", "05", 25],
    ["2026-10-22", "2026-11-22", "04", "05", 745],
  ]) {
    const app = workspace();
    app.fields.zone.value = app.data.zone = "America/New_York";
    app.fields.from.value = from;
    app.fields.to.value = to;
    app.data.from = from + "T" + start + ":00:00Z";
    app.data.to = to + "T" + end + ":00:00Z";
    await app.runReport();
    assert.equal(app.button.disabled, false);
    assert.ok(app.find("report-window").textContent.includes(hours + " elapsed hours"));
    if (hours > 744) {
      assert.equal(app.callbacks.length, 0);
      assert.match(app.status.textContent, /744 elapsed hours/);
    } else {
      assert.equal(app.callbacks[0][2].from, app.data.from);
      assert.equal(app.callbacks[0][2].to, app.data.to);
    }
  }
});

test("invalid, changed, truncated or incomplete previews cannot produce an export", async () => {
  for (const change of [
    app => { app.fields.to.value = app.fields.from.value; },
    app => { app.data.queuesTruncated = true; },
    app => { app.data.daily = []; },
    app => { app.data.zone = "Europe/London"; },
    app => { app.result = () => Response.json({}, {status: 422}); },
  ]) {
    const app = workspace();
    await app.runReport();
    change(app);
    await app.runReport();
    assert.equal(app.button.disabled, true);
    await app.downloadReport();
    assert.ok(app.calls.every(call => !call.url.startsWith(path)));
  }
  const app = workspace();
  await app.runReport();
  app.fields.zone.value = "Europe/London";
  await app.downloadReport();
  assert.equal(app.button.disabled, true);
  assert.equal(app.calls.length, 1);
});

test("late report, ticket and blob replies cannot replace a newer preview or start stale downloads", async () => {
  for (const stage of ["result", "issue", "blob"]) {
    for (const invalidate of [app => app.invalidateReport(), app => app.welcome(), app => app.runReport()]) {
      const app = workspace();
      const started = Promise.withResolvers(), pending = Promise.withResolvers();
      const hold = () => { started.resolve(); return pending.promise; };
      if (stage === "blob") app.claim = () => Object.assign(csv(), {blob: hold});
      else app[stage] = hold;
      const action = stage === "result" ? app.runReport() : app.runReport().then(() => app.downloadReport());
      await started.promise;
      app.result = () => Response.json(app.data);
      await invalidate(app);
      const status = app.status.textContent, disabled = app.button.disabled;
      pending.resolve(stage === "result" ? Response.json({...app.data, queuesTruncated: true}) :
        stage === "issue" ? Response.json(ticket, {status: 201}) : new Blob(["late"]));
      await action;
      assert.equal(app.status.textContent, status);
      assert.equal(app.button.disabled, disabled);
      assert.equal(app.downloads.length, 0);
      if (stage === "issue") assert.ok(!app.calls.some(call => call.url.startsWith(path + "/")));
    }
  }
});

test("expired access signs out and ambiguous failures require a new explicit export", async () => {
  for (const stage of ["issue", "claim"]) {
    const app = workspace();
    await app.runReport();
    app[stage] = () => Response.json({}, {status: 401});
    await app.downloadReport();
    assert.equal(app.session, null);
    assert.equal(app.button.disabled, true);
    assert.equal(app.downloads.length, 0);
  }
  for (const [stage, fail, message] of [
    ["issue", () => Response.json({}, {status: 429}), /Wait a minute/],
    ["issue", () => Response.json({id: "../bad"}), /could not be confirmed/],
    ["claim", () => Response.json({}, {status: 404}), /expired or was replaced/],
    ["claim", () => Object.assign(csv(), {blob: async () => { throw Error("timeout"); }}), /could not be confirmed/],
  ]) {
    const app = workspace();
    await app.runReport();
    const original = app[stage];
    app[stage] = fail;
    await app.downloadReport();
    assert.match(app.status.textContent, message);
    assert.equal(app.calls.length, stage === "issue" ? 2 : 3);
    assert.equal(app.button.disabled, false);
    app[stage] = original;
    await app.downloadReport();
    assert.equal(app.calls.filter(call => call.url === path).length, 2);
    assert.equal(app.downloads.length, 1);
  }
});
