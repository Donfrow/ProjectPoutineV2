"use strict";
// HRP-2/3/5. Render the shipped Reporting page in a narrow, offline frame.
// The core service integration test independently verifies the HTTP contracts.

function exercise() {
  const tenantId = "11111111-1111-4111-8111-111111111111";
  const userId = "22222222-2222-4222-8222-222222222222";
  const taskId = "33333333-3333-4333-8333-333333333333";
  const queueId = "44444444-4444-4444-8444-444444444444";
  const agentId = "55555555-5555-4555-8555-555555555555";
  const start = "2026-11-01T05:15:00Z", repeat = "2026-11-01T06:15:00Z";
  const from = "2026-11-01T04:00:00Z", to = "2026-11-02T05:00:00Z";
  const zone = "America/New_York";
  const sample = { measured: 1, averageSeconds: 0 };
  const fact = {
    start, end: repeat, queue: "West", queueId, visits: 2, pickups: 1, completed: 1, agent: "Lee", agentId, login: "brfewster",
    wait: sample, handling: { measured: 0 }, wrapUp: sample, abandonedPercent: 50, timedOut: 0, abandoned: 1,
    destination: "East", segments: 2, covered: 1, coveragePercent: 50, submitted: 1, average: 85,
    receipt: true, disposition: "<b>Handled</b>", latestAt: repeat, latestKind: "interaction.completed",
    at: start, admittedAt: start, channel: "chat", taskId, offers: 1, pickedUpAt: start, completedAt: repeat,
  };
  let query, failure = 0, hold = false, resume;
  const stage = step => { parent.document.body.dataset.records = step; };
  window.fetch = async (url, options) => {
    if (url === "/api/session") return Response.json({ role: "reporting", tenantId, userId, displayName: "Analyst", tenantName: "QA" });
    if (!url.startsWith("/api/reporting") || options.method !== "GET" ||
        options.headers["X-Report-User"] !== userId || options.headers["X-Report-Tenant"] !== tenantId ||
        url.includes(tenantId) || url.includes(userId)) return Response.error();
    query = new URL(url, "https://fixture.invalid").searchParams;
    if (url.startsWith("/api/reporting?")) {
      return Response.json({ zone: query.get("zone"), asOf: to, from, to, daily: [fact], queues: [{id: queueId, name: "West",
        visits: 2, pickups: 1, transferArrivals: 0, transferOuts: 0, wait: sample, handling: sample, wrapUp: sample }],
        entered: 2, completed: 1, wait: sample, handling: sample, wrapUp: sample });
    }
    if (failure) return Response.json({}, {status: failure});
    const view = query.get("view");
    if (view === "people" && query.get("search") === "bfewster") {
      return Response.json({ rows: [{ name: "Lee", id: agentId, login: "brfewster", former: true }] });
    }
    const list = view === "visits" || view === "receipts" || view === "pickups";
    if (!url.startsWith("/api/reporting/" + (list ? "records" : "analysis") + "?") ||
        list === query.has("interval") || query.get("zone") !== zone ||
        query.get("from") !== "2026-11-01" || query.get("to") !== "2026-11-02") return Response.error();
    const data = { view, zone, asOf: to, latestReceivedAt: to, metricVersion: "1.0", rows: [fact] };
    if (view === "queues") data.rows.push({...fact, start: repeat});
    if (view === "agents") data.truncated = true;
    if (view === "dispositions") data.rows.push({...fact, receipt: false}, {...fact, disposition: ""});
    if (view === "visits") {
      if (query.get("cursor") === "second") data.rows = [];
      else data.nextCursor = "second";
    }
    if (view === "receipts") data.rows = [{taskId, at: start, latestKind: "task.received", latestAt: start}];
    if (hold) await new Promise(resolve => { resume = resolve; });
    return Response.json(data);
  };

  window.addEventListener("load", async () => {
    const wait = () => new Promise(resolve => setTimeout(resolve, 50));
    const edit = (input, value) => {
      input.value = value;
      input.dispatchEvent(new Event("input", { bubbles: true }));
    };
    const check = (value, label) => {
      if (!value) { stage("failed-" + label); throw new Error(label); }
    };
    await wait();
    const base = document.getElementById("report-form");
    edit(base.elements.zone, zone);
    base.elements.from.value = "2026-11-01";
    base.elements.to.value = "2026-11-02";
    base.requestSubmit();
    await wait();
    const root = document.getElementById("report-explorer");
    check(!root.hidden && innerWidth === 390, "open");
    const form = root.querySelector("form");
    const fields = form.elements;
    const button = form.querySelector("button[type=submit]");
    const press = text => [...root.querySelectorAll("button")].find(b => b.textContent === text).click();
    const run = async view => {
      edit(fields.view, view);
      form.requestSubmit();
      await wait();
    };
    fields.view.focus();
    check(document.activeElement === fields.view, "keyboard");
    edit(fields.interval, "15m");
    edit(fields.queueId, queueId);
    edit(fields.agent, "Lee");
    edit(fields.channel, "chat");
    for (const [view, sample] of Object.entries({
      queues: "0 sec (1)", agents: "Lee", abandonment: "50%", transfers: "East",
      reviews: "85%", dispositions: "<b>Handled</b>", visits: "Chat", receipts: "Task received",
    })) {
      stage(view);
      await run(view);
      check(view === "agents" ? query.get("agent") === "Lee" && query.get("channel") === "chat" :
        !query.has("agent") && !query.has("channel"), "agent filters");
      check(root.querySelector("tbody")?.textContent.includes(sample), view);
      check(document.documentElement.scrollWidth <= innerWidth, "width-" + view);
      if (view === "agents") check(root.textContent.includes("Narrow the dates"), "truncated");
      if (view === "queues") {
        check(query.get("queueId") === queueId && query.get("interval") === "15m", "filters");
        const rows = root.querySelectorAll("tbody tr");
        check(rows[0].cells[0].textContent !== rows[1].cells[0].textContent, "offset");
        check(root.textContent.includes("Unmeasured"), "absent-duration");
      }
      if (view === "dispositions") {
        check(!root.querySelector("b") && root.textContent.includes("None selected") &&
          root.textContent.includes("Unknown"), "plain-text");
      }
      if (view === "visits") {
        root.querySelector("summary").click();
        check(root.querySelector("details[open]")?.textContent.includes(taskId), "detail");
        root.querySelector(".actions button").click();
        await wait();
        check(query.get("cursor") === "second" && root.textContent.includes("No matching"), "next");
        root.querySelector(".actions button").click();
        await wait();
        check(!query.has("cursor") && root.querySelector("tbody"), "previous");
        edit(fields.taskId, "bad");
        check(button.disabled && !root.querySelector("tbody"), "invalid-task");
        edit(fields.taskId, taskId);
        edit(fields.outcome, "completed");
        await run(view);
        check(query.get("taskId") === taskId && query.get("outcome") === "completed", "task-filter");
      }
    }
    edit(fields.admission, "unconfirmed");
    await run("receipts");
    check(!query.has("queueId") && query.get("admission") === "unconfirmed" &&
      !query.has("outcome") && root.textContent.includes("Unconfirmed"), "unconfirmed-receipt");
    stage("drilldowns");
    for (const [source, target, title] of [["queues", "visits", "View visits"], ["agents", "pickups", "View pickups"]]) {
      await run(source);
      press(title);
      await wait();
      const criteria = JSON.parse(query.get("where"))?.[0];
      check(query.get("view") === target && criteria?.[0].value === "2026-11-01T01:15:00-04:00" &&
        criteria[1].value === "2026-11-01T01:15:00-05:00" && criteria[2].value === queueId &&
        (source === "queues" || criteria[3].value === agentId && criteria[4].value === "chat"), "drill-" + source);
    }
    stage("criteria");
    edit(fields.view, "visits");
    edit(fields.taskId, "");
    edit(fields.outcome, "");
    const rows = () => root.querySelectorAll(".criteria-row");
    press("Add condition");
    check(button.disabled, "empty-condition");
    edit(rows()[0].querySelector("input"), "2026-03-08T02:30");
    check(button.disabled, "spring-gap");
    edit(rows()[0].querySelector("input"), "2026-11-01T01:15");
    check(button.disabled, "ambiguous");
    edit(rows()[0].querySelector(".criteria-values select"), "2026-11-01T01:15:00-04:00");
    edit(rows()[0].querySelectorAll("select")[1], ">");
    press("Add AND condition");
    edit(rows()[1].querySelector("select"), "queueId");
    edit(rows()[1].querySelector(".criteria-values select"), queueId);
    press("Add AND condition");
    edit(rows()[2].querySelector("select"), "agentId");
    edit(rows()[2].querySelector("input"), "bfewster");
    press("Find agent");
    await wait();
    check(root.textContent.includes("brfewster (matched former login)"), "former");
    edit(rows()[2].querySelector(".criteria-values select"), agentId);
    press("Add OR group");
    edit(rows()[3].querySelector("select"), "waitSeconds");
    edit(rows()[3].querySelector("input"), "30");
    form.requestSubmit();
    await wait();
    const groups = JSON.parse(query.get("where"));
    check(groups?.length === 2 && groups[0][0].op === ">" && groups[0][1].value === queueId &&
      groups[0][2].value === agentId && groups[1][0].value === "30", "combined-search");
    check(document.documentElement.scrollWidth <= innerWidth, "combined-width");
    press("Next page");
    await wait();
    check(query.get("cursor") === "second" && query.get("where") === JSON.stringify(groups), "criteria-cursor");
    press("Remove");
    check(rows().length === 3 && !root.querySelector("tbody"), "remove");
    press("Clear conditions");
    check(rows().length === 0 && !button.disabled, "reset");
    failure = 503;
    await run("agents");
    check(!root.querySelector("tbody") && root.textContent.includes("try again") && !button.disabled, "retry");
    failure = 0;
    hold = true;
    await run("agents");
    hold = false;
    await run("queues");
    resume();
    await wait();
    check(!root.querySelector("tbody").textContent.includes("Lee"), "late");
    failure = 403;
    await run("reviews");
    check(root.hidden && !root.textContent && !document.getElementById("welcome").hidden, "revocation");
    stage("passed");
  });
}

require("./workspace.browser.cjs")(exercise, "reports.js", "records");
console.log("Passed reporting, grouped searches, login lookup, drilldowns, paging and DST at 390px");
