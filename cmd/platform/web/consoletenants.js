"use strict";

async function renderTenants(root, ui, selectedID) {
  const tr = globalThis.PoutineUI?.translator("console") || (s => s);
  const endpoint = "/api/console/tenants";
  const editable = ui.can("tenants");
  let data = await ui.api(endpoint);
  const make = (tag, text, css) => {
    const el = document.createElement(tag);
    if (text !== undefined) el.textContent = text;
    if (css) el.className = css;
    return el;
  };
  const button = (text, fn, primary = false) => {
    const el = make("button", text, primary ? "" : "secondary");
    el.type = "button";
    el.addEventListener("click", () => ui.run(fn));
    return el;
  };
  const hint = text => make("p", text, "hint");
  const status = t => t.archived ? "Archived" : t.active ? "Active" : "Suspended";
  const portal = (t, role = "") => {
    const url = new URL("https://" + t.slug + "." + (role || "portal") + ".localhost:28445/");
    const a = make("a", role ? tr(role[0].toUpperCase() + role.slice(1)) : tr("Open portal"));
    a.href = url.href;
    a.target = "_blank";
    a.rel = "noopener noreferrer";
    return a;
  };
  const filter = make("input");
  filter.type = "search";
  filter.placeholder = tr("Search by name or login slug");
  filter.setAttribute("aria-label", tr("Search tenants"));
  const state = make("select");
  state.setAttribute("aria-label", tr("Tenant status"));
  for (const value of ["All statuses", "Active", "Suspended", "Archived"]) state.add(new Option(tr(value), value));

  function directory() {
    ui.monitorHealth?.();
    const panel = make("div", undefined, "panel stack");
    const heading = make("div", undefined, "page-heading");
    heading.append(make("h2", tr("Tenant directory")));
    const actions = make("div", undefined, "actions");
    actions.append(button(tr("Refresh"), async () => { data = await ui.api(endpoint); directory(); }));
    if (editable) actions.append(button(tr("Create tenant"), () => ui.createTenant(), true));
    heading.append(actions);
    const filters = make("div", undefined, "columns");
    filters.append(filter, state);
    const wrap = make("div", undefined, "table-wrap");
    wrap.tabIndex = 0;
    const table = make("table");
    const row = table.createTHead().insertRow();
    for (const title of [tr("Tenant"), tr("Login slug"), tr("Status"), tr("Workspace")]) row.append(make("th", title));
    const body = table.createTBody();
    const count = hint("");
    count.setAttribute("aria-live", "polite");
    function update() {
      body.replaceChildren();
      const query = filter.value.trim().toLowerCase();
      for (const t of data.tenants) {
        if (state.selectedIndex > 0 && status(t) !== state.value) continue;
        if (!(t.name + " " + t.slug).toLowerCase().includes(query)) continue;
        const r = body.insertRow();
        r.insertCell().append(button(t.name, () => detail(t)));
        r.insertCell().textContent = t.slug;
        r.insertCell().textContent = tr(status(t));
        r.insertCell().append(t.active ? portal(t) : tr("Unavailable"));
      }
      count.textContent = body.rows.length + tr(" of ") + data.tenants.length + tr(" tenants");
    }
    filter.oninput = state.onchange = update;
    update();
    wrap.append(table);
    panel.append(heading, filters, count, wrap);
    root.replaceChildren(panel);
  }

  function detail(t) {
    ui.monitorHealth?.();
    ui.pin(t);
    const enabled = editable && !t.archived;
    const container = make("div", undefined, "stack");
    const top = make("div", undefined, "actions");
    top.append(button(tr("All tenants"), directory));
    if (t.active) {
      top.append(portal(t));
      for (const role of ["admin", "agent", "supervisor", "reporting", "quality"]) top.append(portal(t, role));
    }
    if (!t.archived) top.append(button(tr("Telephony"), () => ui.open("telephony", t.id)));
    const form = make("form", undefined, "panel form-stack");
    const title = make("h2", t.name);
    title.tabIndex = -1;
    const label = make("label", tr("Tenant name"));
    const name = make("input");
    name.value = t.name;
    name.required = true;
    name.maxLength = 120;
    name.disabled = !enabled;
    label.append(name);
    form.append(title, hint(tr(status(t)) + tr(" · Login slug ") + t.slug + tr(" · Settings revision ") + t.revision), label,
      make("h3", tr("Features and channels")),
      hint(tr("Voice and SMS control configuration changes in this console. Telephony and messaging limits apply when adding records. Other settings are saved for tenant services and are not enforced yet.")));
    function checkbox(text, checked) {
      const item = make("label", undefined, "queue-option");
      const input = make("input");
      input.type = "checkbox";
      input.checked = checked;
      input.disabled = !enabled;
      item.append(input, text);
      form.append(item);
      return input;
    }
    const quality = checkbox(tr("Quality Management"), t.quality !== false);
    const channels = data.channels.map(channel => [channel, checkbox(tr(channel), t.quality === null || t.channels.includes(channel))]);
    form.append(make("h3", tr("Tenant limits")), hint(tr("Leave a field blank to use its catalogue default.")));
    const save = make("button", tr("Save changes"));
    const stationUsage = hint("");
    stationUsage.setAttribute("role", "status");
    form.append(stationUsage);
    const limits = [];
    let previous, group;
    for (const entry of data.catalogue) {
      if (entry.area !== previous) {
        previous = entry.area;
        const section = make("details");
        group = make("div", undefined, "columns");
        section.append(make("summary", tr(entry.area)), group);
        form.append(section);
      }
      const item = make("label", tr(entry.label) + " (" + tr(entry.unit) + ")");
      const input = make("input");
      input.type = "number";
      input.min = entry.min;
      input.max = entry.max;
      input.step = 1;
      input.disabled = !enabled;
      input.value = t.limits[entry.key] ?? "";
      input.placeholder = tr("Default ") + entry.default;
      input.oninvalid = () => { input.closest("details").open = true; };
      if (entry.key === "capacity.station") {
        input.oninput = () => {
          const capacity = input.value === "" ? entry.default : input.valueAsNumber;
          const used = t.stationCount;
          const known = Number.isSafeInteger(used) && used >= 0;
          const valid = known && capacity >= used && input.validity.valid;
          save.disabled = !valid;
          stationUsage.textContent = !known ? tr("Refresh to check station usage before saving.")
            : valid ? used + tr(" of ") + capacity + tr(" agent stations in use with these settings.")
            : tr("Enter a whole number from ") + used + tr(" to ") + entry.max + tr(" for agent stations. Remove unused agent accounts first to lower the limit further.");
        };
        input.oninput();
      }
      item.append(input, make("span", entry.min + tr(" to ") + entry.max, "hint"));
      group.append(item);
      limits.push([entry.key, input]);
    }

    async function change(payload) {
      const result = await ui.api(endpoint + "/" + t.id, {
        ...payload, revision: t.revision, lifecycle: t.lifecycle,
      });
      data = await ui.api(endpoint);
      const fresh = data.tenants.find(item => item.id === t.id);
      if (fresh) detail(fresh);
      else directory();
      ui.notice(payload.action === "purge_sessions" ? tr("Signed out ") + result.removed + tr(" sessions.") : tr("Tenant updated."));
    }
    form.onsubmit = event => {
      event.preventDefault();
      if (!enabled || save.disabled) return;
      ui.run(async () => {
        const value = name.value.trim();
        if (!value || new TextEncoder().encode(value).length > 120) throw new Error(tr("Enter a tenant name of 1 to 120 bytes."));
        await change({
          action: "save", name: value, quality: quality.checked,
          channels: channels.filter(([, input]) => input.checked).map(([channel]) => channel),
          limits: Object.fromEntries(limits.filter(([, input]) => input.value !== "").map(([key, input]) => [key, input.valueAsNumber])),
        });
      });
    };
    if (enabled) form.append(save);
    container.append(top);
    const health = data.serviceHealth && ui.can("auditor") ? make("section", undefined, "panel health-panel") : null;
    if (health) container.append(health);
    container.append(form);
    if (data.operatorServices && ui.can("owner") && t.active && !t.archived) {
      const panel = make("section", undefined, "panel stack");
      const details = make("div", undefined, "stack");
      const refresh = button(tr("Check services"), () => load({action:"inspect"}));
      panel.append(make("h3", tr("Service recovery")), hint(tr("Checks and changes are recorded in system activity.")), refresh, details);
      container.append(panel);
      async function load(payload) {
        if (!panel.isConnected || refresh.disabled) return;
        refresh.disabled = true;
        details.replaceChildren(hint(tr("Checking access and current status…")));
        try {
          const current = await ui.api(endpoint + "/" + t.id + "/services", payload);
          if (!panel.isConnected) return;
          details.replaceChildren(make("h4", tr("Wrap-up jobs")), hint(current.waiting + tr(" waiting or processing · ") + current.failed + tr(" failed")));
          if (current.failed > current.jobs.length) details.append(hint(tr("Showing the oldest 50 failures.")));
          for (const j of current.jobs) {
            const row = make("div", undefined, "actions");
            const retry = button(tr("Retry job"), () => load({action:"retry",target:j.id,expected:j.revision}));
            retry.disabled = !Number.isSafeInteger(j.revision) || j.revision < 1;
            row.append(make("span", j.id + " · " + j.attempts + tr(" attempts · ") + j.reason), retry);
            details.append(row);
          }
          details.append(make("h4", tr("Interaction log permissions")), hint(tr("Choose an Admin by account ID. Only active Admins can receive access.")));
          if (current.admins.length > 100) details.append(hint(tr("Showing 100 accounts with existing grants first.")));
          for (const a of current.admins.slice(0,100)) {
            const row = make("div", undefined, "actions");
            const change = button(a.allowed ? tr("Revoke access") : tr("Grant access"), () =>
              load({action:a.allowed ? "revoke" : "grant",target:a.id}));
            change.disabled = !a.active && !a.allowed;
            row.append(make("span", a.id), change);
            details.append(row);
          }
        } catch (error) {
          details.replaceChildren(hint(tr("Check services again before attempting another change.")));
          throw error;
        } finally {
          refresh.disabled = false;
        }
      }
    }
    if (editable && data.lifecycleEnabled) {
      const lifecycle = make("section", undefined, "panel stack");
      lifecycle.append(make("h3", tr("Tenant status")), hint(t.archived
        ? tr("Restoring keeps this tenant suspended until you reactivate it.")
        : t.active ? (t.workClear ? tr("Suspension blocks new sign-ins.") : tr("Resolve pending intake and finish all work, then refresh before suspending access."))
        : tr("Clear all sessions before reactivating. Each cleanup signs out up to 100 sessions. Archiving keeps all tenant data and reserves the login slug.")));
      const actions = make("div", undefined, "actions");
      const choices = t.archived ? [["restore", tr("Restore")]] : t.active ? [["suspend", tr("Suspend")]] :
        [["purge_sessions", tr("Clear sessions")], ["reactivate", tr("Reactivate")], ["archive", tr("Archive")]];
      for (const [action, text] of choices) {
        const control = button(text, async () => {
          if (window.confirm(text + tr(" for ") + t.name + " (" + t.slug + tr(")? Unsaved changes will be discarded."))) await change({action});
        });
        if (action === "suspend" && !t.workClear) control.disabled = true;
        actions.append(control);
      }
      lifecycle.append(actions);
      container.append(lifecycle);
    }
    root.replaceChildren(container);
    if (health) ui.monitorHealth(mountTenantHealth(health, ui, t));
    (health || title).focus();
  }
  const selected = data.tenants.find(t => t.id === selectedID);
  if (selected) detail(selected);
  else directory();
}
