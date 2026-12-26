"use strict";

// HRP-2/3/5. The summary owns the applied dates. Each detail request has
// its own snapshot and must still belong to the same signed-in viewer.
window.reportExplorer = (() => {
  const tr = globalThis.PoutineUI?.translator("reports") || (s => s);
  const locale = globalThis.PoutineUI?.locale;
  let current;
  const views = {
    queues: [tr("Queue demand"), tr("Queue entries include transfer arrivals. Pickups and completions follow these entries, even after the interval.")],
    agents: [tr("Agent performance"), tr("Each pickup belongs to the agent who accepted or connected. Later completions and transfers follow that pickup.")],
    visits: [tr("Queue visits"), tr("Search by queue entry time, including transfers. Expand a row to inspect all recorded stages for that visit.")],
    pickups: [tr("Agent pickups"), tr("Search by pickup time, even when the queue entry was before this period. Agent names and login IDs are current.")],
    receipts: [tr("Intake receipts"), tr("Search by intake time. Only recorded receipts appear. A missing queue entry may still be on its way.")],
    abandonment: [tr("Abandonment"), tr("The abandonment rate uses abandoned visits and pickups. Timeouts and unclassified visits are separate. Time to loss counts measured waits to abandonment.")],
    transfers: [tr("Transfer outcomes"), tr("Transfers out are grouped by source and destination queue. Loss includes abandonment and timeout at the destination. Wait starts at arrival.")],
    reviews: [tr("Review coverage"), tr("Only review records imported into Reporting are included. Updates are manual. Coverage measures how many of those segments have a submitted evaluation. Scores use submission time and exclude reopened evaluations.")],
    dispositions: [tr("Dispositions"), tr("Completions use the disposition recorded at the time. A missing completion receipt leaves the disposition unknown.")],
  };
  const channels = {
    chat: tr("Chat"), sms: tr("SMS"), email: tr("Email"), voice: tr("Voice"), voicemail: tr("Voicemail"),
    synthetic: tr("Synthetic"), whatsapp: tr("WhatsApp"), customapi: tr("Custom API"),
  };
  const number = new Intl.NumberFormat(locale, { maximumFractionDigits: 2 });
  const count = n => Number.isFinite(n) ? number.format(n) : tr("Unknown");
  const percent = n => Number.isFinite(n) ? count(n) + (locale === "fr-CA" ? " %" : "%") : tr("Undefined");
  const elapsed = sample => sample?.measured && Number.isFinite(sample.averageSeconds)
    ? duration(sample.averageSeconds) + " (" + count(sample.measured) + ")" : tr("Unmeasured");
  const disposition = row => row.receipt ? row.disposition || tr("None selected") : tr("Unknown");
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
        use.prepend(new Option(tr("Choose occurrence…"), "", true, true));
        use.value = "";
      }
      use.parentElement.hidden = use.options.length < 2;
    }
    wrap.append(label(tr("Local time ·") + " " + zone, input), label(tr("Repeated hour"), use));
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
    const status = node("p", tr("Search the current name or login, or enter the complete former login."), "hint");
    status.setAttribute("role", "status");
    let sequence = 0;
    function clear() {
      sequence++;
      picker.replaceChildren();
      picker.disabled = true;
      lookup.disabled = !search.value.trim();
    }
    const lookup = button(tr("Find agent"), async () => {
      clear();
      update();
      const id = sequence;
      const same = () => id === sequence && active() && lookup.isConnected;
      lookup.disabled = true;
      status.textContent = tr("Looking up agents…");
      try {
        const params = new URLSearchParams({ view: "people", search: search.value.trim() });
        const data = await requestJSON("/api/reporting/records?" + params, { headers: reportHeaders(account) });
        if (!same()) return;
        if (!data.rows.length) {
          status.textContent = tr("No matching agent. Check the spelling or try the current name.");
          return;
        }
        picker.append(new Option(tr("Choose an agent…"), ""));
        for (const row of data.rows) {
          const duplicate = data.rows.some(p => p.id !== row.id && p.name === row.name);
          const name = row.name + (row.login ? " · " + row.login : duplicate ? " · " + row.id : "") +
            (row.former ? " " + tr("(matched former login)") : "");
          picker.append(new Option(name, row.id));
        }
        picker.disabled = false;
        status.textContent = data.truncated ? tr("Showing 20 matches. Narrow your search.") :
          tr("Choose the account. The current login identifies the same agent across renames.");
        picker.focus();
      } catch (error) {
        if (!same()) return;
        if (error.status === 401 || error.status === 403) {
          welcome(true);
          notice(tr("Reporting access has ended. Sign in again."), true);
        } else status.textContent = tr("Agent lookup failed. Try again.");
      } finally {
        if (same()) lookup.disabled = false;
      }
    });
    lookup.disabled = true;
    picker.disabled = !seed;
    search.addEventListener("input", () => { clear(); status.textContent = tr("Select Find agent to update matches."); });
    search.addEventListener("keydown", e => {
      if (e.key === "Enter") { e.preventDefault(); lookup.click(); }
    });
    wrap.append(label(tr("Agent name or login"), search), lookup, label(tr("Agent"), picker), status);
    return () => picker.value;
  }

  function criteriaBuilder(account, zone, active, update, queues) {
    let view = "";
    let root;
    const box = node("section", "", "criteria stack");
    const list = node("div", "", "stack");
    const preview = node("p", "", "criteria-preview");
    preview.setAttribute("role", "status");
    preview.setAttribute("aria-atomic", "true");
    const add = button(tr("Add condition"), () => {
      root = group(null, "all");
      addRule(root);
    });
    // Enclose the current expression without discarding any field, selected
    // agent, offset, or partially entered value.
    const wrap = button("", () => {
      const existing = root;
      root = group(null, opposite(existing));
      existing.parent = root;
      existing.drop.hidden = false;
      root.children.push(existing);
      root.rows.append(existing.block);
      addRule(root);
    });
    const reset = button(tr("Clear conditions"), () => { set(view); update(); add.focus(); });
    const controls = node("div", "", "report-filters");
    controls.append(add, wrap, reset);
    const heading = node("strong", tr("Additional conditions"));
    const help = globalThis.PoutineUI?.helpButton?.("reporting.conditions");
    if (help) heading.append(" ", help);
    box.append(heading, node("p",
      tr("The period and filters above always apply. Choose AND to require every condition or OR to allow any match. Add a subgroup for parentheses."), "hint"),
      list, controls, preview, node("p", tr("Up to 12 conditions, 8 groups and 4 levels."), "hint"));
    const fields = [
      ["date", tr("Date and time")], ["queueId", tr("Queue")], ["agentId", tr("Agent")], ["login", tr("Exact login · current or former")],
      ["channel", tr("Channel")], ["outcome", tr("Outcome")], ["disposition", tr("Disposition label")],
      ["waitSeconds", tr("Queue wait · seconds")], ["pickedUpAt", tr("Pickup time")], ["completedAt", tr("Completion time")],
    ];
    const operators = ["=", "!=", ">", ">=", "<", "<="];
    const opposite = g => g.mode.value === "all" ? "any" : "all";
    function remove(item) {
      const parent = item.parent;
      parent.children.splice(parent.children.indexOf(item), 1);
      item.block.remove();
      // An incomplete group must block the search. Only an explicit
      // Remove group or Clear conditions can drop that entire restriction.
      update();
      parent.mode.focus();
    }

    function addRule(group, seed) {
      const row = node("div", "", "report-filters criteria-row");
      const kinds = view === "receipts" ? [...fields, ["intakeSeconds", tr("Time to entry · seconds")], ["admittedAt", tr("Queue entry time")]] : fields;
      const field = choices(kinds);
      const condition = label(tr("Field"), field);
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
            outcome: [["completed", tr("Completed")], ["abandoned", tr("Abandoned")], ["timeout", tr("Timed out")], ["transferred", tr("Transferred out")]],
          }[key];
          // A pickup can be from a queue with no entries in this period.
          if (key === "queueId" && initial && !options.some(([id]) => id === initial.value)) {
            options.unshift([initial.value, initial.title]);
          }
          const input = options ? choices([["", tr("Choose…")], ...options]) : node("input");
          if (numeric) { input.type = "number"; input.step = "0.000001"; input.min = "0"; input.max = "9999999999"; }
          else if (!options) { input.maxLength = key === "login" ? 64 : 120; input.autocomplete = "off"; }
          if (initial) input.value = initial.value;
          inputs.append(label(tr("Value"), input));
          get = () => {
            const value = input.value.trim();
            if (key === "login" && !/^[a-z][a-z0-9._-]{2,63}$/i.test(value)) return "";
            if (numeric && !input.validity.valid) return "";
            if (numeric && !/^\d{1,10}(\.\d{1,6})?$/.test(value)) return "";
            if (new TextEncoder().encode(value).length > 120) return "";
            return value;
          };
        }
      }
      if (seed) field.value = seed.field;
      render(seed);
      field.addEventListener("input", () => render());
      const rule = {
        block: row, parent: group, condition,
        read() {
          const value = get();
          const option = inputs.querySelector("select")?.selectedOptions[0];
          const key = field.value;
          let display = "…";
          if (value) {
            if (key === "date" || key.endsWith("At")) display = value.replace("T", " ");
            else if (key.endsWith("Seconds")) display = value;
            else display = JSON.stringify(option?.text ?? value);
          }
          return {
            valid: !!(value && op.value),
            text: field.selectedOptions[0].text + " " + op.value + " " + display,
            wire: { field: key, op: op.value, value },
          };
        },
      };
      row.append(condition, label(tr("Compare"), op), inputs, button(tr("Remove"), () => remove(rule)));
      group.rows.append(row);
      group.children.push(rule);
      if (!seed) { update(); field.focus(); }
    }

    function group(parent, match) {
      const block = node("fieldset", "", "stack");
      const title = node("legend");
      const mode = choices([["all", tr("Match all (AND)")], ["any", tr("Match any (OR)")]]);
      mode.className = "criteria-mode";
      mode.value = match;
      const rows = node("div", "", "stack");
      const more = button("", () => addRule(g));
      const nest = button(tr("Add subgroup"), () => addRule(group(g, opposite(g))));
      const drop = button(tr("Remove group"), () => remove(g));
      drop.hidden = !parent;
      const g = { parent, block, title, rows, mode, more, nest, drop, children: [] };
      const actions = node("div", "", "report-filters");
      actions.append(more, nest, drop);
      if (parent) parent.children.push(g);
      block.append(title, label(tr("Group logic"), mode), rows, actions);
      (parent?.rows ?? list).append(block);
      return g;
    }

    function set(key, seeds) {
      root = null;
      list.replaceChildren();
      view = key;
      box.hidden = !listing(key);
      if (seeds) {
        root = group(null, "all");
        for (const seed of seeds) addRule(root, seed);
      }
    }

    function read(key) {
      if (view !== key) set(key);
      add.hidden = !!root;
      wrap.hidden = reset.hidden = preview.hidden = !root;
      if (!root) {
        preview.textContent = "";
        return "";
      }
      // The preview and the server payload come from the same traversal.
      const groups = [];
      let rules = 0;
      let levels = 0;
      function visit(g, path, depth, prefix = "") {
        groups.push({ g, depth });
        levels = Math.max(levels, depth);
        const all = g.mode.value === "all";
        const join = all ? tr("AND") : tr("OR");
        g.title.textContent = prefix + tr("Group") + " " + path;
        g.more.textContent = all ? tr("Add AND condition") : tr("Add OR condition");
        let sub = 0;
        const valid = g.children.length > 0;
        const parts = g.children.map((child, index) => {
          if (child.children) return visit(child, path + "." + (++sub), depth + 1, index ? join + " " : "");
          rules++;
          child.condition.firstChild.data = index ? join : tr("Field");
          return child.read();
        });
        const text = parts.map(part => part.text).join(" " + join + " ") || "…";
        return {
          valid: valid && parts.every(part => part.valid),
          text: depth === 1 ? text : "(" + text + ")",
          wire: { [g.mode.value]: parts.map(part => part.wire) },
        };
      }
      const result = visit(root, "1", 1);
      for (const { g, depth } of groups) {
        g.more.disabled = rules >= 12;
        g.nest.disabled = rules >= 12 || groups.length >= 8 || depth >= 4;
      }
      wrap.disabled = rules >= 12 || groups.length >= 8 || levels >= 4;
      wrap.textContent = opposite(root) === "any" ? tr("Add alternative (OR)") : tr("Add requirement (AND)");
      preview.textContent = tr("Preview") + " · " + result.text;
      return result.valid ? JSON.stringify(result.wire) : null;
    }
    return { box, read, set };
  }

  function times(zone) {
    const clock = new Intl.DateTimeFormat(locale, {
      timeZone: zone, year: "numeric", month: "short", day: "numeric", hour: "numeric",
      minute: "2-digit", second: "2-digit", timeZoneName: "shortOffset",
    });
    return value => value ? clock.format(new Date(value)) : tr("Unconfirmed");
  }

  function stages(row, time) {
    const details = node("details");
    details.append(node("summary", time(row.at)));
    const lines = [
      [tr("Task"), row.taskId], [tr("Queue entry"), time(row.admittedAt)], [tr("Recorded offers"), count(row.offers)],
      [tr("Pickup"), time(row.pickedUpAt)], [tr("Queue wait"), duration(row.waitSeconds)], [tr("Agent"), row.agent || tr("Unconfirmed")],
      [tr("Current login"), row.login || tr("Unavailable")],
      [tr("Confirmed wrap-up"), time(row.wrapUpAt)], [tr("Completion"), time(row.completedAt)],
      [tr("Disposition"), row.completedAt ? disposition(row) : tr("Unconfirmed")],
      [tr("Latest stage"), time(row.latestAt)],
    ];
    for (const [label, value] of lines) {
      const line = node("p");
      line.append(node("strong", label + " "), value);
      details.append(line);
    }
    return details;
  }

  function columns(view, time, drill) {
    const queue = [tr("Queue"), row => row.queue || tr("Unknown")];
    const pickups = [tr("Pickups"), row => count(row.pickups)];
    const completed = [tr("Completed"), row => count(row.completed)];
    const wait = [tr("Wait"), row => elapsed(row.wait)];
    const durations = [wait, [tr("Handling"), row => elapsed(row.handling)], [tr("Wrap-up"), row => elapsed(row.wrapUp)]];
    if (listing(view)) {
      const receipts = view === "receipts";
      return [
        [receipts ? tr("Received · details") : view === "pickups" ? tr("Picked up · details") : tr("Entered · details"), row => stages(row, time)],
        view !== "visits" ? [tr("Queue entry"), row => time(row.admittedAt)] : [tr("Entry"), row => row.transfer ? tr("Transfer") : tr("Original")],
        receipts ? [tr("Time to entry"), row => duration(row.intakeSeconds)] : [tr("Queue wait"), row => duration(row.waitSeconds)],
        queue, [tr("Channel"), row => channels[row.channel] || tr("Unknown")],
        [tr("Latest stage"), row => eventLabels.get(row.latestKind) || callbackHistoryLabels.get(row.latestKind) || tr("Routing event")],
        [tr("Agent · current login"), row => (row.agent || (row.pickedUpAt ? tr("Unknown") : tr("Unconfirmed"))) + (row.login ? " · " + row.login : "")],
        [tr("Disposition"), row => row.completedAt ? disposition(row) : tr("Unconfirmed")],
      ];
    }
    const byView = {
      queues: [queue, [tr("Visits"), row => count(row.visits)], pickups, completed, ...durations],
      agents: [[tr("Agent"), row => row.agent || tr("Unknown")], queue, pickups, completed,
        [tr("Transferred"), row => count(row.transferred)], ...durations],
      abandonment: [queue, [tr("Visits"), row => count(row.visits)], pickups, [tr("Abandoned"), row => count(row.abandoned)],
        [tr("Abandonment"), row => percent(row.abandonedPercent)], [tr("Time to loss"), row => elapsed(row.lossWait)],
        [tr("Timed out"), row => count(row.timedOut)], [tr("Unclassified"), row => count(row.unresolved)]],
      transfers: [[tr("From"), queue[1]], [tr("To"), row => row.destination || tr("Unknown")],
        [tr("Sent"), row => count(row.transferred)], pickups, completed, [tr("Forwarded"), row => count(row.forwarded)],
        [tr("Lost"), row => count(row.lost)], [tr("Unclassified"), row => count(row.unresolved)], wait],
      reviews: [[tr("Segments"), row => count(row.segments)], [tr("Covered"), row => count(row.covered)],
        [tr("Coverage"), row => percent(row.coveragePercent)], [tr("Submitted"), row => count(row.submitted)],
        [tr("Mean score"), row => percent(row.average)]],
      dispositions: [queue, [tr("Disposition"), disposition], completed],
    };
    const fields = [[tr("Interval start"), row => time(row.start)], ...byView[view]];
    if (view === "queues" || view === "agents") fields.push([tr("Interactions"), row => {
      if (!row.queueId || view === "agents" && !row.agentId) return tr("Identity unavailable");
      return button(view === "agents" ? tr("View pickups") : tr("View visits"), () => drill(view, row));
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
      const tableRow = body.insertRow();
      for (const [, cell] of fields) tableRow.insertCell().append(cell(row));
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
    const view = field(tr("Explore"), "view", Object.entries(views).map(([key, [name]]) => [key, name]));
    const queue = field(tr("Queue"), "queueId", [["", tr("All queues")], ...queues.map(q => [q.id, q.name])]);
    const interval = field(tr("Interval"), "interval", [["day", tr("Daily")], ["hour", tr("Hourly")], ["15m", tr("15 minutes")]]);
    const agent = field(tr("Agent name contains"), "agent");
    agent.type = "search";
    agent.maxLength = 100;
    agent.autocomplete = "off";
    const channel = field(tr("Channel"), "channel", [["", tr("All channels")], ...Object.entries(channels)]);
    const admission = field(tr("Queue entry"), "admission", [["", tr("All receipts")], ["admitted", tr("Confirmed")], ["unconfirmed", tr("Unconfirmed")]]);
    const outcome = field(tr("Outcome"), "outcome", [["", tr("All visits")], ["completed", tr("Completed")],
      ["abandoned", tr("Abandoned")], ["timeout", tr("Timed out")], ["transferred", tr("Transferred out")]]);
    const task = field(tr("Task ID (optional)"), "taskId");
    task.autocomplete = "off";
    task.maxLength = 36;
    task.spellcheck = false;
    const run = node("button", tr("Show details"));
    run.type = "submit";
    const hint = node("p", "", "hint");
    const status = node("p", "", "hint");
    status.setAttribute("role", "status");
    status.tabIndex = -1;
    const results = node("div");
    const pages = node("div", "", "actions");
    form.append(hint, run);
    root.className = "panel stack";
    root.replaceChildren(node("h2", tr("Explore this period")), form, status, results, pages);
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

    function parameters(key, where, cursor) {
      const params = new URLSearchParams({ ...filters, view: key });
      if (where) params.set("where", where);
      for (const control of [queue, interval, admission, outcome, task, agent, channel]) {
        const value = control.value.trim();
        if (!control.disabled && value) params.set(control.name, control === task ? value.toLowerCase() : value);
      }
      if (cursor) params.set("cursor", cursor);
      return params.toString();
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
      hint.textContent = views[key][1] + (unconfirmed ? " " + tr("Unconfirmed receipts have no known queue.") : "");
      const id = task.value.trim().toLowerCase();
      run.disabled = listing(key) && id !== "" && !/^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/.test(id);
      status.textContent = run.disabled ? tr("Enter a complete task ID with hyphens or clear it to search all tasks.") : "";
      const where = criteria.read(key);
      if (where === null) {
        run.disabled = true;
        status.textContent = tr("Complete or remove each condition and each empty group. Choose a valid local time and select the occurrence if the hour repeats.");
      } else if (listing(key) && (new URLSearchParams({ where }).toString().length > 3400 ||
          parameters(key, where, "x".repeat(160)).length > 4096)) {
        // Reserve room for the longest possible base64url continuation.
        run.disabled = true;
        status.textContent = tr("Shorten the values or remove a condition to fit this search.");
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
      const where = criteria.read(key);
      if (where === null) { change(); return; }
      const params = parameters(key, where, cursors.at(-1));
      if (params.length > 4096) {
        status.textContent = tr("Shorten the values or remove a condition to fit this search.");
        return;
      }
      const path = listing(key) ? "records" : "analysis";
      run.disabled = true;
      status.textContent = tr("Loading") + " " + views[key][0].toLowerCase() + "…";
      try {
        const data = await requestJSON("/api/reporting/" + path + "?" + params, { headers: reportHeaders(account) });
        if (!same()) return;
        if (data?.view !== key || data.zone !== filters.zone || !Array.isArray(data.rows)) throw new Error();
        const time = times(data.zone);
        const n = data.rows.length;
        const page = listing(key) ? tr("Page") + " " + (cursors.length + 1) + ". " : "";
        status.textContent = page + (n ? count(n) + (n === 1 ? " " + tr("row.") : " " + tr("rows.")) : tr("No matching records for this period.")) +
          " " + tr("Snapshot at") + " " + time(data.asOf) + " " + tr("in") + " " + data.zone + "." +
          (data.latestReceivedAt ? " " + tr("Last routing update at") + " " + time(data.latestReceivedAt) + "." : "") +
          " " + tr("Recent events may still be arriving.");
        if (data.truncated) status.textContent += " " + tr("Only the newest groups are shown. Narrow the dates or choose a queue.") +
          (key === "agents" ? " " + tr("You can also filter by agent or channel.") : "");
        if (n) {
          results.append(table(key, data.rows, time, drill));
          if (!listing(key)) {
            const measures = ["queues", "agents"].includes(key)
              ? " " + tr("Handling runs from pickup to confirmed wrap-up or transfer. Wrap-up runs to completion.")
              : "";
            const samples = ["queues", "agents", "abandonment", "transfers"].includes(key)
              ? " " + tr("Durations are averages with measured counts in parentheses.") : "";
            results.append(node("p", tr("Intervals with activity only.") + " " + (key === "reviews" ? "" : tr("Callback activity is separate.")) +
              samples + measures + " " + tr("Metric version") + " " + data.metricVersion + ".", "hint"));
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
        if (cursors.length) navigate(tr("Previous page"), cursors.slice(0, -1));
        if (data.nextCursor) navigate(tr("Next page"), [...cursors, data.nextCursor]);
      } catch (error) {
        if (!same()) return;
        if (error.status === 401 || error.status === 403) {
          welcome(true);
          notice(tr("Reporting access has ended. Sign in again."), true);
          return;
        }
        results.replaceChildren();
        status.textContent = error.status === 422 ? tr("Check the filters and run the search again.") :
          tr("Details could not load. Choose Show details to try again.");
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
