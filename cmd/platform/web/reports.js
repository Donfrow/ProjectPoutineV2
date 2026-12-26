"use strict";

// HRP-2/3/5. The summary owns the applied dates. Each detail request has
// its own snapshot and must still belong to the same signed-in viewer.
window.reportExplorer = (() => {
  let current;
  const views = {
    queues: ["Queue demand", "Queue entries include transfer arrivals. Pickups and completions follow these entries, even after the interval."],
    agents: ["Agent performance", "Each pickup belongs to the agent who accepted or connected. Later completions and transfers follow that pickup."],
    visits: ["Queue visits", "Search by queue entry time, including transfers. Expand a row to inspect all recorded stages for that visit."],
    receipts: ["Intake receipts", "Search by intake time. Only recorded receipts appear. A missing queue entry may still be on its way."],
    abandonment: ["Abandonment", "The abandonment rate uses abandoned visits and pickups. Timeouts and unclassified visits are separate. Time to loss counts measured waits to abandonment."],
    transfers: ["Transfer outcomes", "Transfers out are grouped by source and destination queue. Loss includes abandonment and timeout at the destination. Wait starts at arrival."],
    reviews: ["Review coverage", "Only review records imported into Reporting are included. Updates are manual. Coverage measures how many of those segments have a submitted evaluation. Scores use submission time and exclude reopened evaluations."],
    dispositions: ["Dispositions", "Completions use the disposition recorded at the time. A missing completion receipt leaves the disposition unknown."],
  };
  const channels = {
    chat: "Chat", sms: "SMS", email: "Email", voice: "Voice", voicemail: "Voicemail",
    synthetic: "Synthetic", whatsapp: "WhatsApp", customapi: "Custom API",
  };
  const number = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 });
  const count = n => Number.isFinite(n) ? number.format(n) : "Unknown";
  const percent = n => Number.isFinite(n) ? count(n) + "%" : "Undefined";
  const elapsed = sample => sample?.measured && Number.isFinite(sample.averageSeconds)
    ? duration(sample.averageSeconds) + " (" + count(sample.measured) + ")" : "Unmeasured";
  const disposition = row => row.receipt ? row.disposition || "None selected" : "Unknown";
  const listing = view => view === "visits" || view === "receipts";
  const node = (tag, text = "", className = "") => {
    const item = document.createElement(tag);
    item.className = className;
    item.textContent = text;
    return item;
  };

  function times(zone) {
    const clock = new Intl.DateTimeFormat(undefined, {
      timeZone: zone, year: "numeric", month: "short", day: "numeric", hour: "numeric",
      minute: "2-digit", second: "2-digit", timeZoneName: "shortOffset",
    });
    return value => value ? clock.format(new Date(value)) : "Unconfirmed";
  }

  function stages(row, time) {
    const details = node("details");
    details.append(node("summary", time(row.at)));
    const lines = [
      ["Task", row.taskId], ["Queue entry", time(row.admittedAt)], ["Recorded offers", count(row.offers)],
      ["Pickup", time(row.pickedUpAt)], ["Queue wait", duration(row.waitSeconds)], ["Agent", row.agent || "Unconfirmed"],
      ["Confirmed wrap-up", time(row.wrapUpAt)], ["Completion", time(row.completedAt)],
      ["Disposition", row.completedAt ? disposition(row) : "Unconfirmed"],
      ["Latest stage", time(row.latestAt)],
    ];
    for (const [label, value] of lines) {
      const line = node("p");
      line.append(node("strong", label + " "), value);
      details.append(line);
    }
    return details;
  }

  function columns(view, time) {
    const queue = ["Queue", row => row.queue || "Unknown"];
    const pickups = ["Pickups", row => count(row.pickups)];
    const completed = ["Completed", row => count(row.completed)];
    const wait = ["Wait", row => elapsed(row.wait)];
    const durations = [wait, ["Handling", row => elapsed(row.handling)], ["Wrap-up", row => elapsed(row.wrapUp)]];
    if (listing(view)) {
      const receipts = view === "receipts";
      return [
        [receipts ? "Received · details" : "Entered · details", row => stages(row, time)],
        receipts ? ["Queue entry", row => time(row.admittedAt)] : ["Entry", row => row.transfer ? "Transfer" : "Original"],
        receipts ? ["Time to entry", row => duration(row.intakeSeconds)] : ["Queue wait", row => duration(row.waitSeconds)],
        queue, ["Channel", row => channels[row.channel] || "Unknown"],
        ["Latest stage", row => eventLabels.get(row.latestKind) || callbackHistoryLabels.get(row.latestKind) || "Routing event"],
        ["Agent", row => row.agent || (row.pickedUpAt ? "Unknown" : "Unconfirmed")],
        ["Disposition", row => row.completedAt ? disposition(row) : "Unconfirmed"],
      ];
    }
    const byView = {
      queues: [queue, ["Visits", row => count(row.visits)], pickups, completed, ...durations],
      agents: [["Agent", row => row.agent || "Unknown"], queue, pickups, completed,
        ["Transferred", row => count(row.transferred)], ...durations],
      abandonment: [queue, ["Visits", row => count(row.visits)], pickups, ["Abandoned", row => count(row.abandoned)],
        ["Abandonment", row => percent(row.abandonedPercent)], ["Time to loss", row => elapsed(row.lossWait)],
        ["Timed out", row => count(row.timedOut)], ["Unclassified", row => count(row.unresolved)]],
      transfers: [["From", queue[1]], ["To", row => row.destination || "Unknown"],
        ["Sent", row => count(row.transferred)], pickups, completed, ["Forwarded", row => count(row.forwarded)],
        ["Lost", row => count(row.lost)], ["Unclassified", row => count(row.unresolved)], wait],
      reviews: [["Segments", row => count(row.segments)], ["Covered", row => count(row.covered)],
        ["Coverage", row => percent(row.coveragePercent)], ["Submitted", row => count(row.submitted)],
        ["Mean score", row => percent(row.average)]],
      dispositions: [queue, ["Disposition", disposition], completed],
    };
    return [["Interval start", row => time(row.start)], ...byView[view]];
  }

  function table(view, rows, time) {
    const wrap = node("div", "", "table-wrap");
    wrap.setAttribute("role", "region");
    wrap.setAttribute("aria-label", views[view][0]);
    wrap.tabIndex = 0;
    const grid = node("table");
    const head = grid.createTHead().insertRow();
    const fields = columns(view, time);
    for (const [name] of fields) {
      const header = node("th", name);
      header.scope = "col";
      head.append(header);
    }
    const body = grid.createTBody();
    for (const row of rows) {
      const tr = body.insertRow();
      for (const [, cell] of fields) tr.insertCell().append(cell(row));
    }
    wrap.append(grid);
    return wrap;
  }

  function reset() {
    current = null;
    const root = find("report-explorer");
    root.replaceChildren();
    root.hidden = true;
  }

  function open(account, filters, queues = []) {
    reset();
    if (!account || account !== session || account.role !== "reporting") return;
    const { tenantId, userId } = account;
    const root = find("report-explorer");
    const form = node("form", "", "report-filters");
    form.method = "post";
    const field = (title, name, choices) => {
      const label = node("label", title);
      const control = node(choices ? "select" : "input");
      control.name = name;
      if (choices) for (const [value, text] of choices) control.append(new Option(text, value));
      label.append(control);
      form.append(label);
      return control;
    };
    const view = field("Explore", "view", Object.entries(views).map(([key, [name]]) => [key, name]));
    const queue = field("Queue", "queueId", [["", "All queues"], ...queues.map(q => [q.id, q.name])]);
    const interval = field("Interval", "interval", [["day", "Daily"], ["hour", "Hourly"], ["15m", "15 minutes"]]);
    const agent = field("Agent name contains", "agent");
    agent.type = "search";
    agent.maxLength = 100;
    agent.autocomplete = "off";
    const channel = field("Channel", "channel", [["", "All channels"], ...Object.entries(channels)]);
    const admission = field("Queue entry", "admission", [["", "All receipts"], ["admitted", "Confirmed"], ["unconfirmed", "Unconfirmed"]]);
    const outcome = field("Outcome", "outcome", [["", "All visits"], ["completed", "Completed"],
      ["abandoned", "Abandoned"], ["timeout", "Timed out"], ["transferred", "Transferred out"]]);
    const task = field("Task ID (optional)", "taskId");
    task.autocomplete = "off";
    task.maxLength = 36;
    task.spellcheck = false;
    const run = node("button", "Show details");
    run.type = "submit";
    const hint = node("p", "", "hint");
    const status = node("p", "", "hint");
    status.setAttribute("role", "status");
    status.tabIndex = -1;
    const results = node("div");
    const pages = node("div", "", "actions");
    form.append(run, hint);
    root.className = "panel stack";
    root.replaceChildren(node("h2", "Explore this period"), form, status, results, pages);
    root.hidden = false;

    let requestID = 0;
    const active = () => current === change && session === account && account.role === "reporting" &&
      account.tenantId === tenantId && account.userId === userId && appliedFilters(filters);
    function clear() {
      requestID++;
      results.replaceChildren();
      pages.replaceChildren();
      run.disabled = false;
    }

    function change() {
      clear();
      const key = view.value;
      for (const [control, visible] of [[interval, !listing(key)], [admission, key === "receipts"],
        [agent, key === "agents"], [channel, key === "agents"], [outcome, key === "visits"], [task, listing(key)]]) {
        control.parentElement.hidden = control.disabled = !visible;
      }
      const unconfirmed = key === "receipts" && admission.value === "unconfirmed";
      queue.disabled = unconfirmed;
      if (unconfirmed) queue.value = "";
      hint.textContent = views[key][1] + (unconfirmed ? " Unconfirmed receipts have no known queue." : "");
      const id = task.value.trim().toLowerCase();
      run.disabled = listing(key) && id !== "" && !/^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/.test(id);
      status.textContent = run.disabled ? "Enter a complete task ID with hyphens or clear it to search all tasks." : "";
    }

    async function load(cursors) {
      if (!active() || run.disabled) return;
      clear();
      const requested = requestID;
      const same = () => requested === requestID && active();
      const key = view.value;
      const params = new URLSearchParams({ ...filters, view: key });
      for (const control of [queue, interval, admission, outcome, task, agent, channel]) {
        const value = control.value.trim();
        if (!control.disabled && value) params.set(control.name, control === task ? value.toLowerCase() : value);
      }
      if (cursors.length) params.set("cursor", cursors.at(-1));
      const path = listing(key) ? "records" : "analysis";
      run.disabled = true;
      status.textContent = "Loading " + views[key][0].toLowerCase() + "…";
      try {
        const data = await requestJSON("/api/reporting/" + path + "?" + params, { headers: reportHeaders(account) });
        if (!same()) return;
        if (data?.view !== key || data.zone !== filters.zone || !Array.isArray(data.rows)) throw new Error();
        const time = times(data.zone);
        const n = data.rows.length;
        const page = listing(key) ? "Page " + (cursors.length + 1) + ". " : "";
        status.textContent = page + (n ? count(n) + (n === 1 ? " row." : " rows.") : "No matching records for this period.") +
          " Snapshot at " + time(data.asOf) + " in " + data.zone + "." +
          (data.latestReceivedAt ? " Last routing update at " + time(data.latestReceivedAt) + "." : "") +
          " Recent events may still be arriving.";
        if (data.truncated) status.textContent += " Only the newest groups are shown. Narrow the dates or choose a queue." +
          (key === "agents" ? " You can also filter by agent or channel." : "");
        if (n) {
          results.append(table(key, data.rows, time));
          if (!listing(key)) {
            const measures = ["queues", "agents"].includes(key)
              ? " Handling runs from pickup to confirmed wrap-up or transfer. Wrap-up runs to completion."
              : "";
            const samples = ["queues", "agents", "abandonment", "transfers"].includes(key)
              ? " Durations are averages with measured counts in parentheses." : "";
            results.append(node("p", "Intervals with activity only. " + (key === "reviews" ? "" : "Callback activity is separate.") +
              samples + measures + " Metric version " + data.metricVersion + ".", "hint"));
          }
        }
        const navigate = (text, target) => {
          const link = node("button", text, "secondary");
          link.type = "button";
          link.addEventListener("click", () => {
            status.focus();
            void load(target);
          });
          pages.append(link);
        };
        if (cursors.length) navigate("Previous page", cursors.slice(0, -1));
        if (data.nextCursor) navigate("Next page", [...cursors, data.nextCursor]);
      } catch (error) {
        if (!same()) return;
        if (error.status === 401 || error.status === 403) {
          welcome(true);
          notice("Reporting access has ended. Sign in again.", true);
          return;
        }
        results.replaceChildren();
        status.textContent = error.status === 422 ? "Check the filters and run the search again." :
          "Details could not load. Choose Show details to try again.";
      } finally {
        if (same()) run.disabled = false;
      }
    }

    current = change;
    form.addEventListener("input", change);
    form.addEventListener("submit", event => { event.preventDefault(); void load([]); });
    change();
  }
  document.addEventListener("visibilitychange", () => {
    if (document.hidden && current) current();
  });
  return { reset, open };
})();
