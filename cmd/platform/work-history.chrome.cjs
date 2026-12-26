"use strict";
// ACD-26, REP-2. Synthetic responses isolate the shipped page from the
// network. TestCoreServices checks authenticated reads against PostgreSQL.
function exercise() {
  const account = { role: "agent", tenantName: "Demo", displayName: "Devon",
    tenantId: "11111111-1111-4111-8111-111111111111", userId: "22222222-2222-4222-8222-222222222222" };
  const boss = { ...account, role: "supervisor", userId: "55555555-5555-4555-8555-555555555555" };
  const qid = "33333333-3333-4333-8333-333333333333";
  const asOf = "2026-11-01T07:00:00Z";
  const item = {
    queue: "Harbour", taskId: "44444444-4444-4444-8444-444444444444", kind: "voice", channel: "voice",
    state: "completed", enqueuedAt: "2026-11-01T05:00:00Z", acceptedAt: "2026-11-01T06:00:00Z",
    receipt: true, disposition: "<b>Resolved</b>", endedAt: asOf
  };
  const snapshot = { asOf, queues: [{ id: qid, name: item.queue, offered: 1 }],
    agents: [{id: account.userId, displayName: "Devon", occupied: 1, queueIds: [qid]}] };
  let hold, resume, status, query;
  window.fetch = async (url, options) => {
    if (url === "/api/session") return Response.json(account);
    if (url === "/api/agent") return Response.json({ available: false });
    if (url === "/api/supervisor") return Response.json(snapshot);
    const mine = url.startsWith("/api/agent/history?");
    if ((!mine && !url.startsWith("/api/supervisor/work?")) || options.method !== "GET" ||
        options.headers["X-Report-Tenant"] !== account.tenantId ||
        options.headers["X-Report-User"] !== (mine ? account : boss).userId) return Response.error();
    query = new URL(url, "https://fixture.invalid").searchParams;
    if (status) return Response.json({}, {status});
    if (hold) await new Promise(resolve => { resume = resolve; });
    if (mine) return Response.json(query.get("cursor") === "next"
      ? {asOf, rows: [{...item, state: "transferred", receipt: false}]}
      : {asOf, rows: [item], nextCursor: "next"});
    if (query.get("queueId") === qid) return Response.json({asOf, total: 1,
      rows: [{...item, agent: "Devon", state: "offered", offerExpiresAt: "2026-11-01T07:01:00Z"}]});
    if (query.get("agentId") === account.userId) return Response.json({asOf, total: 1,
      rows: [{...item, state: "wrap_up"}]});
    return Response.error();
  };
  window.addEventListener("load", async () => {
    const check = (condition, step) => {
      if (!condition) {
        parent.document.body.dataset.work = step;
        throw Error(step);
      }
    };
    const wait = () => new Promise(resolve => setTimeout(resolve, 50));
    const edit = (field, value, event = "input") => {
      field.value = value;
      field.dispatchEvent(new Event(event, {bubbles: true}));
    };
    await wait();
    const root = document.getElementById("agent-history");
    check(!root.hidden && innerWidth === 390, "agent mount");
    const form = root.querySelector("form");
    const fields = form.elements;
    const history = document.getElementById("handled-rows");
    edit(fields.from, "2026-09-01");
    edit(fields.through, "2026-11-01");
    check(form.querySelector("button").disabled, "31-day limit");
    edit(fields.from, "2026-11-01");
    edit(fields.channel, "voice");
    edit(fields.queue, "Harb");
    edit(fields.disposition, "Resolved");
    fields.channel.focus();
    check(document.activeElement === fields.channel, "keyboard");
    form.requestSubmit();
    await wait();
    check(query?.get("from") === "2026-11-01" && query.get("to") === "2026-11-02" &&
      query.get("queue") === "Harb" && query.get("channel") === "voice" &&
      query.get("disposition") === "Resolved" && query.has("zone"), "agent filters");
    check(history.textContent.includes("<b>Resolved</b>") && !history.querySelector("b"), "agent text");
    history.querySelector("summary").click();
    check(history.querySelector("details").open && history.textContent.includes(item.taskId) &&
      document.documentElement.scrollWidth <= innerWidth, "agent detail width");
    root.querySelector(".actions").lastChild.click();
    await wait();
    check(history.textContent.includes("Transferred") && !history.textContent.includes("Resolved"), "older");
    root.querySelector(".actions").firstChild.click();
    await wait();
    check(history.textContent.includes("Resolved"), "newer");
    hold = true;
    form.requestSubmit();
    edit(fields.disposition, "Changed");
    resume();
    hold = false;
    await wait();
    check(!history.textContent, "late history");
    welcome();
    check(!root.textContent && root.hidden, "sign out");
    await openTenant(boss, false);
    const live = document.getElementById("supervisor-work");
    check(!live.hidden, "supervisor mount");
    const target = name => live.querySelector('[name="' + name + '"]');
    edit(target("queueId"), qid, "change");
    edit(target("state"), "offered", "change");
    await wait();
    const waiting = document.getElementById("live-queueId");
    check(query.get("state") === "offered" && waiting.textContent.includes("Offered") &&
      waiting.textContent.includes("Devon"), "waiting offers");
    edit(target("agentId"), account.userId, "change");
    await wait();
    const assignments = document.getElementById("live-agentId");
    check(assignments.textContent.includes("Wrap-up") && assignments.textContent.includes("Harbour") &&
      document.documentElement.scrollWidth <= innerWidth, "workload width");
    target("agentId").focus();
    renderSupervisor(snapshot);
    await wait();
    check(document.activeElement === target("agentId"), "agent focus after polling");
    status = 503;
    renderSupervisor(snapshot);
    await wait();
    check(!waiting.textContent && !assignments.textContent && live.textContent.includes("retry"), "failure");
    status = 0;
    hold = true;
    edit(target("queueId"), qid, "change");
    renderSupervisor({asOf, queues: [{id: "other", name: "Other"}], agents: []});
    resume();
    await wait();
    check(!live.textContent.includes("Devon") && !live.textContent.includes(item.taskId), "scope change");
    renderSupervisor(snapshot);
    edit(target("queueId"), qid, "change");
    renderSupervisor({asOf, queues: [], agents: []});
    check(live.hidden && !live.textContent, "revocation");
    renderSupervisor(snapshot);
    resume();
    await wait();
    check(!live.textContent.includes(item.taskId), "reopened board with stale reply");
    parent.document.body.dataset.work = "passed";
  });
}

require("./workspace.browser.cjs")(exercise, "work-history.js", "work");
console.log("Passed Agent and Supervisor at 390px, paging, viewer binding, late reads and scope revocation");
