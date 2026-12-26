// ACD-26, HRP-5. Use the workspace account and its existing refresh cycle.
// Never retain rows across an account, scope or filter change.
window.workHistory = (() => {
  "use strict";

  const types = {
    voice: "Voice", callback: "Callback", voicemail: "Voicemail", chat: "Web chat",
    sms: "SMS", email: "Email", whatsapp: "WhatsApp", customapi: "Custom API", synthetic: "Synthetic"
  };
  const state = value => value === "callback_reserved" ? "Reserved" :
    stateLabels[value.replace(/^callback_/, "")] || "Unknown";
  function make(tag, text = "", cls = "") {
    const node = document.createElement(tag);
    node.className = cls;
    node.textContent = text;
    return node;
  }
  function field(parent, text, name, type, options) {
    const label = make("label", text);
    const control = make(options ? "select" : "input");
    control.name = name;
    if (options) {
      for (const [value, caption] of options) control.add(new Option(caption, value));
    } else {
      control.type = type;
      if (type === "date") control.required = true;
      else control.maxLength = 100;
    }
    label.append(control);
    parent.append(label);
    return control;
  }
  function button(text, click) {
    const node = make("button", text, "secondary");
    node.type = "button";
    node.addEventListener("click", click);
    return node;
  }
  function results(root, name, title, headings) {
    const status = make("p", "", "hint");
    status.setAttribute("role", "status");
    const fresh = make("p", "", "hint");
    const region = make("div", "", "table-wrap");
    region.setAttribute("role", "region");
    region.setAttribute("aria-label", title);
    region.tabIndex = 0;
    const table = make("table");
    const head = table.createTHead().insertRow();
    for (const heading of headings) {
      const th = make("th", heading);
      th.scope = "col";
      head.append(th);
    }
    table.createTBody().id = name;
    region.append(table);
    root.append(status, fresh, region);
    region.hidden = true;
    function clear(text) {
      region.hidden = true;
      find(name).replaceChildren();
      status.textContent = text;
      fresh.textContent = "";
    }
    function render(data, message, columns) {
      setRows(name, data.rows, columns, "");
      region.hidden = !data.rows.length;
      if (status.textContent !== message) status.textContent = message;
      fresh.textContent = "Snapshot at " + historyTime.format(new Date(data.asOf));
    }
    return { clear, render, region };
  }

  let board, personal;
  function clearSupervisor() {
    if (!board) return;
    board.root.hidden = true;
    board.root.replaceChildren();
    board = null;
  }

  function livePanel(owner, agentView) {
    const { root, account } = owner;
    const key = agentView ? "agentId" : "queueId";
    const title = agentView ? "Current assignments" : "Waiting work and offers";
    const pick = agentView ? "Choose an agent" : "Choose a queue";
    const controls = make("div", "", "report-filters");
    const target = field(controls, agentView ? "Agent" : "Queue", key, null, []);
    const filter = agentView ? null : field(controls, "Queue state", "state", null, [
      ["", "Waiting and offered"], ["pending", "Waiting"], ["offered", "Offered"]
    ]);
    const refresh = button("Refresh list", () => load(true));
    controls.append(refresh);
    root.append(make("h2", title), controls);
    const output = results(root, "live-" + key, title, [
      "Work reference", agentView ? "Queue" : "Offered to", "Type", "State", "Since queue entry", "Offer expires"
    ]);
    let version = 0;
    let scope;
    const ready = () => session === account && board === owner && !document.hidden;
    async function load(clear) {
      if (!ready()) return;
      const read = ++version;
      refresh.disabled = !target.value;
      if (filter) filter.disabled = !target.value;
      if (!target.value) return output.clear(target.disabled ? "No matching assignments are visible." : pick + " to view work.");
      if (clear) output.clear("Loading current work…");
      const query = new URLSearchParams({ [key]: target.value });
      if (filter?.value) query.set("state", filter.value);
      try {
        const data = await requestJSON("/api/supervisor/work?" + query, { headers: reportHeaders(account), timeout: 4000 });
        if (!ready() || read !== version) return;
        const total = data.total + (agentView ? " occupied slots in visible queues." : " waiting or offered items matching this view.");
        output.render(data, data.truncated ? total + " Showing the oldest " + data.rows.length + "." : total, item => {
          const age = Date.parse(data.asOf) - Date.parse(item.enqueuedAt);
          return [
            item.taskId, agentView ? item.queue : item.agent || "—",
            item.kind === "standard" ? "Standard" : types[item.kind] || "Unknown",
            state(item.state), age >= 0 ? duration(age / 1000) : "Unknown",
            item.offerExpiresAt ? historyTime.format(new Date(item.offerExpiresAt)) : "—"
          ];
        });
      } catch (error) {
        if (!ready() || read !== version) return;
        if (error.status === 401) return welcome(true);
        output.clear(error.status === 404 || error.status === 403
          ? "Access has changed. Refresh the live queues."
          : "Current work is unavailable. Refresh the list to retry.");
      }
    }
    target.addEventListener("change", () => load(true));
    filter?.addEventListener("change", () => load(true));
    return (choices, nextScope) => {
      if (scope !== nextScope) {
        const previous = target.value;
        target.replaceChildren(new Option(pick, ""));
        for (const choice of choices) target.add(new Option(agentView ? choice.displayName : choice.name, choice.id));
        if (choices.some(choice => choice.id === previous)) target.value = previous;
        target.disabled = !choices.length;
        scope = nextScope;
        void load(true);
      } else if (target.value) {
        void load(false);
      }
    };
  }

  function supervisor(account, data) {
    if (account !== session || account?.role !== "supervisor" || document.hidden) return;
    if (board?.account !== account) {
      clearSupervisor();
      const root = find("supervisor-work");
      board = { account, root };
      board.queues = livePanel(board, false);
      board.agents = livePanel(board, true);
      root.hidden = false;
    }
    const queues = data.queues ?? [];
    const allowed = new Set(queues.map(q => q.id));
    const agents = (data.agents ?? []).filter(a => a.queueIds?.some(id => allowed.has(id)));
    const scope = JSON.stringify([queues.map(q => [q.id, q.name]), agents.map(a => [a.id, a.displayName, a.queueIds])]);
    board.queues(queues, scope);
    board.agents(agents, scope);
  }

  function reset() {
    clearSupervisor();
    if (!personal) return;
    personal.root.hidden = true;
    personal.root.replaceChildren();
    personal = null;
  }

  function inspect(leg) {
    const detail = make("details");
    detail.append(make("summary", "Details"));
    const temporal = [
      ["Queued", leg.enqueuedAt], ["Picked up", leg.acceptedAt],
      ["Confirmed wrap-up", leg.wrapAt], ["Completed or transferred", leg.endedAt]
    ];
    for (const [label, time] of temporal) {
      detail.append(make("p", label + " · " + (time ? historyTime.format(new Date(time)) : "Unavailable")));
    }
    detail.append(make("p", "Work reference · " + leg.taskId));
    return detail;
  }

  function agent(account) {
    reset();
    if (account !== session || account?.role !== "agent") return;
    const root = find("agent-history");
    const title = "My handled work";
    const form = make("form", "", "report-filters");
    form.autocomplete = "off";
    const preset = field(form, "Pickup dates", "period", null, [
      ["1", "Today"], ["yesterday", "Yesterday"], ["7", "Last 7 days"], ["30", "Last 30 days"], ["custom", "Custom"]
    ]);
    const from = field(form, "From", "from", "date");
    const through = field(form, "Through", "through", "date");
    const channel = field(form, "Task type", "channel", null, [["", "All types"], ...Object.entries(types)]);
    const queue = field(form, "Queue name contains", "queue", "search");
    const disposition = field(form, "Disposition contains", "disposition", "search");
    const run = make("button", "Search history");
    run.type = "submit";
    form.append(run);
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    root.replaceChildren(make("h2", title), make("p",
      "Your pickups, including transferred calls. Choose up to 31 days in " + zone + ".", "hint"), form);
    root.hidden = false;
    const output = results(root, "handled-rows", title, ["Picked up", "Queue", "Task type", "State", "Disposition", "Timeline"]);
    const pages = make("div", "", "actions");
    const newer = button("Newer", () => search(offset - 1));
    const older = button("Older", () => search(offset + 1));
    pages.append(newer, older);
    root.append(pages);
    const day = 86400000;
    const date = ms => new Date(ms).toISOString().slice(0, 10);
    function applyPreset() {
      if (preset.value === "custom") return;
      const now = new Date();
      // Calendar arithmetic, independent of the elapsed hours in a local day.
      const today = Date.UTC(now.getFullYear(), now.getMonth(), now.getDate());
      const yesterday = preset.value === "yesterday";
      through.value = date(today - (yesterday ? day : 0));
      from.value = yesterday ? through.value : date(today - (Number(preset.value) - 1) * day);
    }
    let version = 0, offset = 0, cursors = [""];
    function invalidate() {
      version++;
      offset = 0;
      cursors = [""];
      pages.hidden = true;
      const span = through.valueAsNumber - from.valueAsNumber;
      run.disabled = !(span >= 0 && span <= 30 * day) || through.value >= "9999-12-31";
      output.clear(run.disabled ? "Choose a valid date range of 1 to 31 days." : "Search to load your work.");
    }
    personal = { root, account, invalidate };
    applyPreset();
    invalidate();
    form.addEventListener("input", event => {
      if (event.target === preset) applyPreset();
      if (event.target === from || event.target === through) preset.value = "custom";
      invalidate();
    });
    form.addEventListener("submit", event => {
      event.preventDefault();
      applyPreset();
      void search(0);
    });
    async function search(index) {
      if (session !== account || personal?.invalidate !== invalidate || run.disabled || document.hidden ||
          !cursors[index] && index !== 0) return;
      const read = ++version;
      const current = () => session === account && personal?.invalidate === invalidate && !document.hidden && read === version;
      const query = new URLSearchParams({ from: from.value, to: date(through.valueAsNumber + day), zone });
      for (const input of [channel, queue, disposition]) {
        if (input.value.trim()) query.set(input.name, input.value.trim());
      }
      if (cursors[index]) query.set("cursor", cursors[index]);
      run.disabled = true;
      pages.hidden = true;
      output.clear("Loading your work…");
      try {
        const data = await requestJSON("/api/agent/history?" + query, { headers: reportHeaders(account), timeout: 4000 });
        if (!current()) return;
        offset = index;
        cursors.length = offset + 1;
        if (data.nextCursor) cursors.push(data.nextCursor);
        newer.disabled = offset === 0;
        older.disabled = !data.nextCursor;
        pages.hidden = newer.disabled && older.disabled;
        output.render(data, data.rows.length ? "Page " + (offset + 1) + " · Newest pickups first." : "No matching work.", leg => [
          historyTime.format(new Date(leg.acceptedAt)), leg.queue, types[leg.channel] || "Unknown", state(leg.state),
          leg.receipt ? leg.disposition || "None selected" : "Unavailable", inspect(leg)
        ]);
        if (data.rows.length) output.region.focus();
      } catch (error) {
        if (!current()) return;
        if (error.status === 401) return welcome(true);
        output.clear(error.status === 422 ? "Check the dates and filters, then search again." :
          "Could not load your work. Search again to retry.");
      } finally {
        if (current()) run.disabled = false;
      }
    }
  }

  document.addEventListener("visibilitychange", () => {
    if (document.hidden) personal?.invalidate();
  });
  window.addEventListener("pagehide", () => {
    personal?.invalidate();
    clearSupervisor();
  });
  return { reset, agent, supervisor, clearSupervisor };
})();
