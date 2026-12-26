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
  const french = parent.document.body.hasAttribute("data-recordsfr");
  const stage = step => { parent.document.body.dataset[french ? "recordsfr" : "records"] = step; };
  window.fetch = async (url, options) => {
    if (url === "/api/session") return Response.json({ role: "reporting", tenantId, userId, displayName: "Analyst", tenantName: "QA" });
    if (!url.startsWith("/api/reporting") || options.method !== "GET" ||
        options.headers["X-Report-User"] !== userId || options.headers["X-Report-Tenant"] !== tenantId ||
        url.includes(tenantId) || url.includes(userId)) return Response.error();
    query = new URL(url, "https://fixture.invalid").searchParams;
    if (url.startsWith("/api/reporting?")) {
      return Response.json({ zone: query.get("zone"), asOf: to, from, to, daily: [fact], queues: [{id: queueId, name: french ? "Refresh" : "West",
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
    if (french) {
      stage("localized-search");
      check(document.documentElement.lang === "fr-CA" && button.textContent === "Afficher les détails", "localized");
      edit(fields.view, "visits");
      const rows = () => root.querySelectorAll(".criteria-row");
      press("Ajouter une condition");
      edit(rows()[0].querySelector("input"), "2026-11-01T09:00");
      edit(rows()[0].querySelectorAll("select")[1], ">");
      press("Ajouter une condition ET");
      edit(rows()[1].querySelector("select"), "queueId");
      edit(rows()[1].querySelector(".criteria-values select"), queueId);
      press("Ajouter un sous-groupe");
      edit(rows()[2].querySelector("select"), "agentId");
      edit(rows()[2].querySelector("input"), "bfewster");
      press("Trouver un agent");
      await wait();
      edit(rows()[2].querySelector(".criteria-values select"), agentId);
      press("Ajouter une condition OU");
      edit(rows()[3].querySelector("select"), "channel");
      edit(rows()[3].querySelector(".criteria-values select"), "voice");
      check(root.querySelector(".criteria-preview").textContent.includes(
        'Date et heure > 2026-11-01 09:00:00-05:00 ET File = "Refresh" ET (Agent = "Lee · brfewster (ancien identifiant reconnu)" OU Canal = "Voix")'), "localized-preview");
      form.requestSubmit();
      await wait();
      const tree = JSON.parse(query.get("where"));
      check(tree.all[1].value === queueId && tree.all[2].any[0].value === agentId &&
        tree.all[2].any[1].value === "voice" && root.textContent.includes("Page suivante"), "localized-wire");
      check(document.documentElement.scrollWidth <= innerWidth, "localized-width");
      stage("passed");
      return;
    }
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
      const criteria = JSON.parse(query.get("where"))?.all;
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
    press("Add alternative (OR)");
    const preview = () => root.querySelector(".criteria-preview").textContent;
    const editVoice = () => {
      edit(rows()[3].querySelector("select"), "channel");
      edit(rows()[3].querySelector(".criteria-values select"), "voice");
    };
    editVoice();
    check(preview().includes('(Date and time > 2026-11-01 01:15:00-04:00 AND Queue = "West" AND Agent = "Lee · brfewster (matched former login)") OR Channel = "Voice"') &&
      !preview().includes(agentId) && !preview().includes(queueId), "outer-preview");
    form.requestSubmit();
    await wait();
    const groups = JSON.parse(query.get("where"));
    check(groups.any?.length === 2 && groups.any[0].all[0].op === ">" && groups.any[0].all[1].value === queueId &&
      groups.any[0].all[2].value === agentId && groups.any[1].value === "voice", "combined-search");
    check(document.documentElement.scrollWidth <= innerWidth, "combined-width");
    press("Next page");
    await wait();
    check(query.get("cursor") === "second" && query.get("where") === JSON.stringify(groups), "criteria-cursor");
    press("Remove group");
    check(rows().length === 1 && !root.querySelector("tbody") && document.activeElement === root.querySelector(".criteria-mode"), "remove");
    press("Clear conditions");
    check(rows().length === 0 && !button.disabled, "reset");
    stage("subgroups");
    press("Add condition");
    edit(rows()[0].querySelector("input"), "2026-11-01T01:15");
    edit(rows()[0].querySelector(".criteria-values select"), "2026-11-01T01:15:00-04:00");
    edit(rows()[0].querySelectorAll("select")[1], ">");
    press("Add AND condition");
    edit(rows()[1].querySelector("select"), "queueId");
    edit(rows()[1].querySelector(".criteria-values select"), queueId);
    press("Add subgroup");
    check(button.disabled && document.activeElement === rows()[2].querySelector("select"), "subgroup-focus");
    edit(rows()[2].querySelector("select"), "agentId");
    edit(rows()[2].querySelector("input"), "bfewster");
    press("Find agent");
    await wait();
    edit(rows()[2].querySelector(".criteria-values select"), agentId);
    press("Add OR condition");
    editVoice();
    check(preview().includes('AND Queue = "West" AND (Agent = "Lee · brfewster (matched former login)" OR Channel = "Voice")'), "inner-preview");
    form.requestSubmit();
    await wait();
    const inner = JSON.parse(query.get("where"));
    check(JSON.stringify(inner.all) === JSON.stringify([...groups.any[0].all.slice(0,2), { any:[groups.any[0].all[2], groups.any[1]] }]), "inner-search");
    const nested = root.querySelector("fieldset fieldset");
    edit(nested.querySelector(".criteria-mode"), "all");
    check(!root.querySelector("tbody") && preview().includes('AND Channel = "Voice")'), "changed-join");
    nested.querySelector(".criteria-row > button").click();
    nested.querySelector(".criteria-row > button").click();
    check(button.disabled && preview().includes("(…)"), "empty-subgroup");
    press("Remove group");
    check(!button.disabled && rows().length === 2, "explicit-removal");
    press("Add subgroup");
    press("Add subgroup");
    press("Add subgroup");
    const deepest = root.querySelector("fieldset fieldset fieldset fieldset");
    check([...deepest.querySelectorAll("button")].find(b => b.textContent === "Add subgroup").disabled &&
      document.documentElement.scrollWidth <= innerWidth, "depth-limit");
    press("Clear conditions");
    press("Add condition");
    for (let i = 0; i < 12; i++) {
      if (i) press("Add AND condition");
      edit(rows()[i].querySelector("select"), "disposition");
      edit(rows()[i].querySelector("input"), i ? "é".repeat(60) : 'A OR (B) "C" <b>');
    }
    check(button.disabled && root.textContent.includes("Shorten") && preview().includes(JSON.stringify('A OR (B) "C" <b>')) &&
      !root.querySelector(".criteria-preview b"), "size-and-escaping");
    press("Add AND condition");
    check(rows().length === 12, "leaf-limit");
    press("Clear conditions");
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

const run = require("./workspace.browser.cjs");
run(exercise, "reports.js", "records");
run(exercise, "reports.js", "recordsfr", "fr-CA");
console.log("Passed English and Canadian French reporting, nested searches, login lookup, drilldowns, paging and DST at 390px");
