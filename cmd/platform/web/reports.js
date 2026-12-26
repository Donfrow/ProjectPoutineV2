"use strict";

// HRP-2/3/5. The summary owns the applied dates. Each detail request has
// its own snapshot and must still belong to the same signed-in viewer.
window.reportExplorer = (() => {
  let current;
  const views = {
    queues: ["Queue demand", "Queue entries include transfer arrivals. Pickups and completions follow these entries, even after the interval."],
    agents: ["Agent performance", "Each pickup belongs to the agent who accepted or connected. Later completions and transfers follow that pickup."],
    visits: ["Queue visits", "Search by queue entry time, including transfers. Expand a row to inspect all recorded stages for that visit."],
    pickups: ["Agent pickups", "Search by pickup time, even when the queue entry was before this period. Agent names and login IDs are current."],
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
  const listing = view => ["visits", "receipts", "pickups"].includes(view);
  const node = (tag, text = "", className = "") => {
    const item = document.createElement(tag);
    item.className = className;
    item.textContent = text;
    return item;
  };

  function button(text, fn) {
    const b = node("button", text, "secondary");
    b.type = "button";
    b.addEventListener("click", fn);
    return b;
  }

  function choices(entries) {
    const select = node("select");
    for (const [key, text] of entries) select.append(new Option(text, key));
    return select;
  }

  function label(title, input) {
    const field = node("label", title);
    field.append(input);
    return field;
  }

  // Date filters use the report zone, never the workstation's local offset.
  // Round-trip each candidate so a spring-forward gap cannot move a search.
  function clockField(zone, instant, wrap) {
    const formatter = new Intl.DateTimeFormat("en", { timeZone: zone, timeZoneName: "longOffset" });
    function offset(t) {
      const name = formatter.formatToParts(t).find(p => p.type === "timeZoneName").value;
      return name.slice(3) || "+00:00";
    }
    const input = node("input");
    input.type = "datetime-local";
    input.step = "1";
    const use = node("select");
    function selectHour(wanted = "") {
      use.replaceChildren();
      const wall = input.value.length === 16 ? input.value + ":00" : input.value;
      const noon = Date.parse(wall + "Z");
      if (Number.isFinite(noon) && input.validity.valid) {
        const candidates = new Set([-1, 0, 1].map(day => offset(noon + day * 86400000)));
        for (const candidate of candidates) {
          const value = wall + candidate;
          const time = Date.parse(value);
          if (Number.isFinite(time) && offset(time) === candidate) {
            use.append(new Option("UTC" + candidate, value, false, wanted && time === Date.parse(wanted)));
          }
        }
      }
      if (use.options.length > 1 && !wanted) {
        use.prepend(new Option("Choose occurrence…", "", true, true));
        use.value = "";
      }
      use.parentElement.hidden = use.options.length < 2;
    }
    wrap.append(label("Local time · " + zone, input), label("Repeated hour", use));
    if (instant) {
      const stamp = Date.parse(instant);
      const local = stamp + Date.parse("2000-01-01T00:00:00Z") - Date.parse("2000-01-01T00:00:00" + offset(stamp));
      input.value = new Date(local).toISOString().slice(0, 19);
    }
    selectHour(instant);
    input.addEventListener("input", () => selectHour());
    return () => use.value;
  }

  function agentPicker(wrap, account, active, update, seed) {
    const search = node("input");
    search.type = "search";
    search.autocomplete = "off";
    search.maxLength = 120;
    const picker = choices(seed ? [[seed.value, seed.title]] : []);
    const status = node("p", "Search the current name or login, or enter the complete former login.", "hint");
    status.setAttribute("role", "status");
    let sequence = 0;
    function clear() {
      sequence++;
      picker.replaceChildren();
      picker.disabled = true;
      lookup.disabled = !search.value.trim();
    }
    const lookup = button("Find agent", async () => {
      clear();
      update();
      const id = sequence;
      const same = () => id === sequence && active() && lookup.isConnected;
      lookup.disabled = true;
      status.textContent = "Looking up agents…";
      try {
        const params = new URLSearchParams({ view: "people", search: search.value.trim() });
        const data = await requestJSON("/api/reporting/records?" + params, { headers: reportHeaders(account) });
        if (!same()) return;
        if (!data.rows.length) {
          status.textContent = "No matching agent. Check the spelling or try the current name.";
          return;
        }
        picker.append(new Option("Choose an agent…", ""));
        for (const row of data.rows) {
          const duplicate = data.rows.some(p => p.id !== row.id && p.name === row.name);
          const name = row.name + (row.login ? " · " + row.login : duplicate ? " · " + row.id : "") +
            (row.former ? " (matched former login)" : "");
          picker.append(new Option(name, row.id));
        }
        picker.disabled = false;
        status.textContent = data.truncated ? "Showing 20 matches. Narrow your search." :
          "Choose the account. The current login identifies the same agent across renames.";
        picker.focus();
      } catch (error) {
        if (!same()) return;
        if (error.status === 401 || error.status === 403) {
          welcome(true);
          notice("Reporting access has ended. Sign in again.", true);
        } else status.textContent = "Agent lookup failed. Try again.";
      } finally {
        if (same()) lookup.disabled = false;
      }
    });
    lookup.disabled = true;
    picker.disabled = !seed;
    search.addEventListener("input", () => { clear(); status.textContent = "Select Find agent to update matches."; });
    search.addEventListener("keydown", e => {
      if (e.key === "Enter") { e.preventDefault(); lookup.click(); }
    });
    wrap.append(label("Agent name or login", search), lookup, label("Agent", picker), status);
    return () => picker.value;
  }

  function criteriaBuilder(account, zone, active, update, queues) {
    let view = "";
    const groups = [];
    const box = node("section", "", "criteria stack");
    const list = node("div", "", "stack");
    const add = button("Add condition", () => addGroup());
    const reset = button("Clear conditions", () => { set(view); update(); });
    const controls = node("div", "", "report-filters");
    controls.append(add, reset);
    box.append(node("strong", "Additional conditions"), node("p",
      "Match every condition in a group. Any group can match. The report period and filters above always apply.", "hint"), list, controls);
    const fields = [
      ["date", "Date and time"], ["queueId", "Queue"], ["agentId", "Agent"], ["login", "Exact login · current or former"],
      ["channel", "Channel"], ["outcome", "Outcome"], ["disposition", "Disposition label"],
      ["waitSeconds", "Queue wait · seconds"], ["pickedUpAt", "Pickup time"], ["completedAt", "Completion time"],
    ];
    const operators = ["=", "!=", ">", ">=", "<", "<="];
    const countRules = () => groups.reduce((n, g) => n + g.rules.length, 0);
    function limits() {
      groups.forEach((group, index) => {
        group.title.textContent = (index ? "OR " : "") + "Group " + (index + 1);
        group.more.disabled = countRules() >= 12;
        group.rules.forEach(({ condition }, n) => { condition.firstChild.data = n ? "AND" : "Field"; });
      });
      add.textContent = groups.length ? "Add OR group" : "Add condition";
      add.disabled = groups.length >= 4 || countRules() >= 12;
      reset.hidden = groups.length === 0;
    }
    function addRule(group, seed) {
      const row = node("div", "", "report-filters criteria-row");
      const kinds = view === "receipts" ? [...fields, ["intakeSeconds", "Time to entry · seconds"], ["admittedAt", "Queue entry time"]] : fields;
      const field = choices(kinds);
      const condition = label("Field", field);
      const op = node("select");
      const inputs = node("div", "", "report-filters criteria-values");
      let get;
      function render(initial) {
        inputs.replaceChildren();
        const key = field.value;
        const date = key === "date" || key.endsWith("At");
        const numeric = key.endsWith("Seconds");
        op.replaceChildren();
        const allowed = date || numeric ? operators : ["login", "outcome"].includes(key) ? ["="] : ["=", "!="];
        for (const symbol of allowed) op.append(new Option(symbol, symbol));
        if (initial) op.value = initial.op;
        if (date) get = clockField(zone, initial?.value, inputs);
        else if (key === "agentId") get = agentPicker(inputs, account, active, update, initial);
        else {
          const options = {
            queueId: queues.map(q => [q.id, q.name]), channel: Object.entries(channels),
            outcome: [["completed", "Completed"], ["abandoned", "Abandoned"], ["timeout", "Timed out"], ["transferred", "Transferred out"]],
          }[key];
          // A pickup can be from a queue with no entries in this period.
          if (key === "queueId" && initial && !options.some(([id]) => id === initial.value)) {
            options.unshift([initial.value, initial.title]);
          }
          const input = options ? choices([["", "Choose…"], ...options]) : node("input");
          if (numeric) { input.type = "number"; input.step = "0.000001"; input.min = "0"; input.max = "9999999999"; }
          else if (!options) { input.maxLength = key === "login" ? 64 : 120; input.autocomplete = "off"; }
          if (initial) input.value = initial.value;
          inputs.append(label("Value", input));
          get = () => {
            const value = input.value.trim();
            if (key === "login" && !/^[a-z][a-z0-9._-]{2,63}$/i.test(value)) return "";
            if (numeric && !/^\d{1,10}(\.\d{1,6})?$/.test(value)) return "";
            if (new TextEncoder().encode(value).length > 120) return "";
            return value;
          };
        }
      }
      if (seed) field.value = seed.field;
      render(seed);
      field.addEventListener("input", () => render());
      const rule = { condition, read: () => ({ field: field.value, op: op.value, value: get() }) };
      const remove = button("Remove", () => {
        group.rules.splice(group.rules.indexOf(rule), 1);
        row.remove();
        if (!group.rules.length) {
          groups.splice(groups.indexOf(group), 1);
          group.block.remove();
        }
        limits();
        update();
        add.focus();
      });
      row.append(condition, label("Compare", op), inputs, remove);
      group.rows.append(row);
      group.rules.push(rule);
      limits();
      if (!seed) { update(); field.focus(); }
    }
    function addGroup(seeds = [null]) {
      const block = node("fieldset", "", "stack");
      const title = node("legend");
      const rows = node("div", "", "stack");
      const more = button("Add AND condition", () => addRule(group));
      const group = { block, title, rows, more, rules: [] };
      groups.push(group);
      block.append(title, rows, more);
      list.append(block);
      for (const seed of seeds) addRule(group, seed);
    }
    function set(key, seeds) {
      groups.length = 0;
      list.replaceChildren();
      view = key;
      box.hidden = !listing(key);
      if (seeds) addGroup(seeds);
      limits();
    }
    function read(key) {
      if (view !== key) set(key);
      if (!groups.length) return "";
      const values = groups.map(group => group.rules.map(rule => rule.read()));
      return values.some(group => group.some(rule => !rule.value || !rule.op)) ? null : JSON.stringify(values);
    }
    return { box, read, set };
  }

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
      ["Current login", row.login || "Unavailable"],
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

  function columns(view, time, drill) {
    const queue = ["Queue", row => row.queue || "Unknown"];
    const pickups = ["Pickups", row => count(row.pickups)];
    const completed = ["Completed", row => count(row.completed)];
    const wait = ["Wait", row => elapsed(row.wait)];
    const durations = [wait, ["Handling", row => elapsed(row.handling)], ["Wrap-up", row => elapsed(row.wrapUp)]];
    if (listing(view)) {
      const receipts = view === "receipts";
      return [
        [receipts ? "Received · details" : view === "pickups" ? "Picked up · details" : "Entered · details", row => stages(row, time)],
        view !== "visits" ? ["Queue entry", row => time(row.admittedAt)] : ["Entry", row => row.transfer ? "Transfer" : "Original"],
        receipts ? ["Time to entry", row => duration(row.intakeSeconds)] : ["Queue wait", row => duration(row.waitSeconds)],
        queue, ["Channel", row => channels[row.channel] || "Unknown"],
        ["Latest stage", row => eventLabels.get(row.latestKind) || callbackHistoryLabels.get(row.latestKind) || "Routing event"],
        ["Agent · current login", row => (row.agent || (row.pickedUpAt ? "Unknown" : "Unconfirmed")) + (row.login ? " · " + row.login : "")],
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
    const fields = [["Interval start", row => time(row.start)], ...byView[view]];
    if (view === "queues" || view === "agents") fields.push(["Interactions", row => {
      if (!row.queueId || view === "agents" && !row.agentId) return "Identity unavailable";
      return button(view === "agents" ? "View pickups" : "View visits", () => drill(view, row));
    }]);
    return fields;
  }

  function table(view, rows, time, drill) {
    const wrap = node("div", "", "table-wrap");
    wrap.setAttribute("role", "region");
    wrap.setAttribute("aria-label", views[view][0]);
    wrap.tabIndex = 0;
    const grid = node("table");
    const head = grid.createTHead().insertRow();
    const fields = columns(view, time, drill);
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
    form.append(hint, run);
    root.className = "panel stack";
    root.replaceChildren(node("h2", "Explore this period"), form, status, results, pages);
    root.hidden = false;

    let requestID = 0;
    const active = () => current === change && session === account && account.role === "reporting" &&
      account.tenantId === tenantId && account.userId === userId && appliedFilters(filters);
    const criteria = criteriaBuilder(account, filters.zone, active, change, queues);
    form.insertBefore(criteria.box, run);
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
        [agent, key === "agents"], [channel, key === "agents"], [outcome, key === "visits" || key === "pickups"], [task, listing(key)]]) {
        control.parentElement.hidden = control.disabled = !visible;
      }
      const unconfirmed = key === "receipts" && admission.value === "unconfirmed";
      queue.disabled = unconfirmed;
      if (unconfirmed) queue.value = "";
      hint.textContent = views[key][1] + (unconfirmed ? " Unconfirmed receipts have no known queue." : "");
      const id = task.value.trim().toLowerCase();
      run.disabled = listing(key) && id !== "" && !/^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/.test(id);
      status.textContent = run.disabled ? "Enter a complete task ID with hyphens or clear it to search all tasks." : "";
      const where = criteria.read(key);
      if (where === null) {
        run.disabled = true;
        status.textContent = "Complete or remove each condition. Choose a valid local time and select the occurrence if the hour repeats.";
      } else if (where && new URLSearchParams({ where }).toString().length > 3400) {
        run.disabled = true;
        status.textContent = "Shorten the values or remove a condition to fit this search.";
      }
    }

    function drill(key, row) {
      if (!active()) return;
      const pickups = key === "agents";
      view.value = pickups ? "pickups" : "visits";
      task.value = outcome.value = "";
      const seeds = [
        { field: "date", op: ">=", value: row.start },
        { field: "date", op: "<", value: row.end },
        { field: "queueId", op: "=", value: row.queueId, title: row.queue },
      ];
      queue.value = "";
      if (pickups) {
        seeds.push({ field: "agentId", op: "=", value: row.agentId, title: row.agent });
        if (channel.value) seeds.push({ field: "channel", op: "=", value: channel.value });
      }
      criteria.set(view.value, seeds);
      change();
      status.focus();
      void load([]);
    }

    async function load(cursors) {
      if (!active() || run.disabled) return;
      clear();
      const requested = requestID;
      const same = () => requested === requestID && active();
      const key = view.value;
      const params = new URLSearchParams({ ...filters, view: key });
      const where = criteria.read(key);
      if (where === null) { change(); return; }
      if (where) params.set("where", where);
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
          results.append(table(key, data.rows, time, drill));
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
