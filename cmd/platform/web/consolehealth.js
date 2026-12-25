"use strict";

// OPC-6. Runtime readiness is shared. Tenant configuration and tenant-specific
// operational events are always read with the selected tenant's session gate.
function mountTenantHealth(panel, ui, tenant) {
  const path = "/api/console/tenants/" + encodeURIComponent(tenant.id) + "/health";
  const make = (tag, text, style) => {
    const el = document.createElement(tag);
    if (style) el.className = style;
    if (text != null) el.textContent = text;
    return el;
  };
  const button = (text, fn, style = "secondary") => {
    const el = make("button", text, style);
    el.type = "button";
    el.onclick = fn;
    return el;
  };
  const hint = text => make("p", text, "hint");
  const states = {ready:"Ready", degraded:"Degraded", stale:"Stale", unavailable:"Unavailable", disabled:"Disabled", unknown:"Unknown"};
  const scopes = {shared:"Shared", embedded:"Embedded", disabled:"Disabled", unknown:"Unknown placement"};
  const events = {
    started:"Process started", ready:"Ready", unready:"Readiness lost", stopped:"Stopped", stale:"Heartbeat expired",
    requested:"Restart requested", draining:"Draining requests", restarting:"Waiting for a new process",
    recovered:"New process ready", cancelled:"Restart cancelled", unconfirmed:"Recovery unconfirmed"
  };
  const reasons = {maintenance:"Maintenance", diagnostics:"Diagnostics", recovery:"Recovery"};
  const date = new Intl.DateTimeFormat(undefined, {dateStyle:"medium", timeStyle:"medium"});
  const when = time => Number.isFinite(Date.parse(time)) ? date.format(new Date(time)) : "Unknown";
  const uuid = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
  const trouble = s => ["degraded", "unavailable", "stale"].includes(s.status);
  const categories = [
    ["All services", () => true], ["Ready", s => s.status === "ready"], ["Needs attention", trouble],
    ["Unknown", s => s.status === "unknown"], ["Disabled", s => s.status === "disabled"]
  ];
  let snapshot, selected, filter = 0, epoch = 0, poll, expiry, sampled, disposed = false, loading = false;
  let pending, rendered = "", instances = [], historyKey, heartbeatExpiry, denied = false;
  const current = () => !disposed && !denied && panel.isConnected && !document.hidden;
  const heading = make("div", null, "page-heading"), title = make("div"), actions = make("div", null, "actions");
  const checked = hint("Checking services…"), eligibility = hint(), counts = make("div", null, "health-counts");
  const message = make("p", "", "health-message");
  message.setAttribute("role", "status");
  const refresh = button("Refresh health", () => load());
  const toggle = button("View services", () => { expand(inspector.hidden); show(); });
  const inspector = make("div", null, "health-inspector");
  const list = make("div", null, "health-list");
  const detail = make("div", null, "health-detail");
  const label = make("h3"), summary = hint(), replicas = make("div", null, "health-replicas");
  const history = make("details", null, "health-history"), timeline = make("ol");
  const historyTitle = make("summary", "Application history");
  timeline.tabIndex = 0;
  timeline.setAttribute("aria-label", "Service activity, newest first");
  history.append(historyTitle, timeline);
  panel.id = "service-health";
  panel.tabIndex = -1;
  panel.setAttribute("aria-labelledby", "health-title");
  const h = make("h2", "Service health");
  h.id = "health-title";
  title.append(h, checked);
  toggle.id = "health-toggle";
  refresh.id = "health-refresh";
  inspector.id = "health-inspector";
  toggle.setAttribute("aria-controls", inspector.id);
  actions.append(refresh, toggle);
  heading.append(title, actions);
  list.setAttribute("role", "group");
  list.setAttribute("aria-label", "Services");
  label.tabIndex = -1;
  detail.append(label, summary, replicas, history);
  inspector.append(list, detail);
  panel.append(heading, eligibility, counts, message, inspector);
  const filters = categories.map((_, index) => {
    const control = button("", () => {
      filter = index;
      expand(true);
      show();
    });
    counts.append(control);
    return control;
  });
  const rows = new Map();
  const accountState = source => {
    const state = source.archived ? "Archived" : source.active ? "Active" : "Suspended";
    const quality = source.quality == null ? "not set" : source.quality ? "enabled" : "disabled";
    const channels = source.channels?.length ? source.channels.join(", ") : "none listed";
    const work = typeof source.workClear !== "boolean" ? "" : source.workClear ?
      " · No open routing work" : " · Intake or routing work pending";
    eligibility.textContent = tenant.name + " · " + state + " · Quality " + quality + " · Channels " + channels + work;
  };

  function expand(open) {
    inspector.hidden = !open;
    toggle.textContent = open ? "Hide services" : "View services";
    toggle.setAttribute("aria-expanded", String(open));
    if (!open) for (const item of instances) item.close();
  }

  // Use the server observation clock for heartbeat age and include request
  // latency. Recheck both pods at submit even when a timer ran late.
  function lifetime(pod) {
    const age = Date.parse(snapshot.observedAt) - Date.parse(pod.lastSeen);
    return pod.stale || pod.stopped || !(age >= 0) ? 0 : 15000 - age - (performance.now() - sampled);
  }

  function expiredGateway() {
    return snapshot.services.find(s => s.id === "platform-tenant")?.instances.some(p => !p.stopped && lifetime(p) <= 0);
  }

  // A report can expire before the next poll. Keep the filters and service
  // badges consistent with the individual instances through that interval.
  function observed(service) {
    if (!["ready","degraded","unavailable"].includes(service.status)) return service;
    const active = service.instances.filter(p => !p.stopped);
    const live = active.filter(p => lifetime(p) > 0);
    if (live.length === active.length) return service;
    const status = !live.length ? "stale" : live.some(p => p.ready) ? "degraded" : "unavailable";
    return {...service, status};
  }

  function instance(pod) {
    const card = make("div", null, "health-instance");
    const top = make("div", null, "health-line"), status = make("span", "", "health-status");
    top.append(make("strong", pod.podName), status);
    const last = hint(), facts = make("dl");
    for (const [key, value] of [["Pod UID",pod.podUid],["Process ID",pod.pid],["Boot ID",pod.bootId],["Started",when(pod.startedAt)]]) {
      facts.append(make("dt",key),make("dd",value ?? "Unknown"));
    }
    const blocked = hint();
    const review = button("Review restart", () => {
      if (review.disabled || !permitted()) return;
      close();
      form.hidden = false;
      reason.focus();
    }, "secondary health-review");
    const form = make("form", null, "health-confirm");
    const reason = make("select"), reasonLabel = make("label", "Restart reason");
    reason.required = true;
    reason.add(new Option("Choose a reason", ""));
    for (const [value, name] of Object.entries(reasons)) reason.add(new Option(name, value));
    reasonLabel.append(reason);
    const confirm = make("input"), agreement = make("label", null, "queue-option");
    confirm.type = "checkbox";
    confirm.required = true;
    agreement.append(confirm, "I understand this can affect report downloads for all tenants.");
    const submit = make("button", "Restart shared instance");
    submit.type = "submit";
    const cancel = button("Cancel", () => { close(); review.focus(); });
    const buttons = make("div", null, "actions");
    buttons.append(submit, cancel);
    form.append(make("strong", "Restart " + pod.podName + " for all tenants?"),
      hint("The instance will stop taking new requests while it drains. A restart may interrupt downloads."),
      reasonLabel, agreement, buttons);
    card.append(top, last, facts, blocked, review, form);
    replicas.append(card);

    function close() {
      form.hidden = true;
      confirm.checked = false;
      reason.value = "";
      submit.disabled = true;
    }
    function permitted() {
      if (!current() || !snapshot || !card.isConnected || inspector.hidden || !ui.can("owner") || !globalThis.crypto?.randomUUID ||
          !snapshot.active || snapshot.archived || pending || selected !== "report-exports" || expiredGateway() || performance.now() - sampled >= 10000 ||
          !uuid.test(pod.bootId) || !uuid.test(pod.podUid)) return false;
      const service = snapshot.services.find(s => s.id === selected);
      const fresh = p => p.service === selected && p.ready && lifetime(p) > 0;
      return service?.scope === "shared" && service.instances.some(p => p.podUid === pod.podUid &&
        p.bootId === pod.bootId && p.supervised && p.canRestart === true && fresh(p)) &&
        service.instances.some(p => p.podUid !== pod.podUid && p.podName !== pod.podName && uuid.test(p.podUid) && fresh(p));
    }
    function validate() {
      submit.disabled = form.hidden || loading || !confirm.checked || !Object.hasOwn(reasons, reason.value) || !permitted();
    }
    confirm.onchange = reason.onchange = validate;
    form.onsubmit = event => {
      event.preventDefault();
      validate();
      if (submit.disabled || loading) return;
      pending = crypto.randomUUID();
      const command = {action:"restart", service:selected, podUid:pod.podUid, bootId:pod.bootId,
        requestId:pending, reason:reason.value, impact:"all-tenants"};
      close();
      message.textContent = "Requesting a shared restart…";
      void load(command);
    };
    close();
    return {close, validate, update(next) {
      const stale = lifetime(next) <= 0;
      status.textContent = next.stopped ? "Stopped" : stale ? "Stale" : next.ready ? "Ready" : "Not ready";
      status.dataset.state = stale ? "stale" : next.ready ? "ready" : "unavailable";
      last.textContent = "Last check-in " + when(next.lastSeen);
      review.disabled = !permitted();
      review.hidden = !ui.can("owner");
      blocked.textContent = review.hidden ? "Only a full administrator can request a restart." :
        !globalThis.crypto?.randomUUID ? "Open System Admin over HTTPS in a supported browser." :
        review.disabled ? pending ? "Check the pending restart in application history." :
          next.blocked || "A fresh, eligible shared instance and a ready peer are required." : "";
      if (review.disabled) close();
      validate();
    }};
  }

  function show() {
    if (!snapshot) return;
    const services = snapshot.services.map(observed);
    categories.forEach(([name, accepts], index) => {
      const count = services.filter(accepts).length;
      filters[index].textContent = name + " (" + count + ")";
      filters[index].setAttribute("aria-pressed", String(filter === index));
    });
    const visible = services.filter(categories[filter][1]);
    const service = visible.find(s => s.id === selected) || visible.find(trouble) || visible[0];
    selected = service?.id;
    for (const [id, row] of rows) if (!services.some(s => s.id === id)) { row.remove(); rows.delete(id); }
    for (const item of services) {
      if (!rows.has(item.id)) {
        const row = button("", () => {
          selected = item.id;
          show();
          label.focus();
        });
        row.dataset.service = item.id;
        row.append(make("span",item.name),make("span","","health-status"));
        rows.set(item.id,row);
        list.append(row);
      }
      const row = rows.get(item.id);
      row.hidden = !visible.includes(item);
      row.setAttribute("aria-pressed", String(item.id === selected));
      row.lastChild.dataset.state = item.status;
      row.lastChild.textContent = states[item.status] || "Unknown";
    }
    label.textContent = service?.name || "No matching services";
    summary.textContent = service ? (scopes[service.scope] || "Unknown placement") + " · " + service.summary : "Select another filter.";
    const pods = service?.instances ?? [];
    const key = JSON.stringify([selected,pods.map(p => [p.podUid,p.bootId])]);
    if (rendered !== key) {
      rendered = key;
      replicas.replaceChildren();
      instances = pods.map(instance);
    }
    clearTimeout(heartbeatExpiry);
    const next = Math.min(...services.flatMap(s => s.instances.map(lifetime)).filter(ms => ms > 0));
    if (next < 10000) heartbeatExpiry = setTimeout(show, Math.ceil(next));
    pods.forEach((pod, index) => instances[index].update(pod));
    history.hidden = !service;
    const entries = snapshot.events.filter(e => e.service === selected && Object.hasOwn(events,e.kind));
    const newKey = JSON.stringify(entries);
    if (newKey !== historyKey) {
      historyKey = newKey;
      historyTitle.textContent = "Application history (" + entries.length + ")";
      timeline.replaceChildren(...entries.map(e => {
        const event = make("li", null, "health-event");
        event.append(make("strong", events[e.kind]), hint(when(e.at)));
        if (e.actor || e.reason) event.append(hint([e.actor, reasons[e.reason]].filter(Boolean).join(" · ")));
        if (e.podUid) event.append(hint("Pod " + e.podUid));
        if (e.bootId) event.append(hint("Boot " + e.bootId));
        if (e.requestId) event.append(hint("Request " + e.requestId));
        return event;
      }));
      if (!entries.length) timeline.append(make("li", "No recent events for this service."));
    }
  }

  function clear() {
    clearTimeout(expiry);
    clearTimeout(heartbeatExpiry);
    snapshot = null;
    rendered = historyKey = "";
    instances = [];
    rows.clear();
    list.replaceChildren();
    replicas.replaceChildren();
    timeline.replaceChildren();
    summary.textContent = label.textContent = "";
    counts.hidden = toggle.hidden = inspector.hidden = true;
    accountState(tenant);
  }

  async function load(command) {
    if (!current() || loading) return;
    const generation = ++epoch, start = performance.now();
    const matches = () => current() && generation === epoch;
    loading = refresh.disabled = true;
    clearTimeout(poll);
    if (command) show();
    else for (const item of instances) item.validate();
    try {
      const result = await ui.api(path, command || {action:"inspect"});
      if (!matches()) return;
      if (result.tenantId !== tenant.id || !Array.isArray(result.services) || !Array.isArray(result.events) ||
          !Number.isFinite(Date.parse(result.observedAt)) || performance.now() - start >= 10000) throw Error();
      snapshot = result;
      sampled = start;
      accountState(result);
      const receipt = [result.receipt, ...result.events].find(e => pending && e?.requestId === pending);
      if (receipt) {
        const status = receipt.status || receipt.kind;
        message.textContent = (events[status] || "Check application history") + " · Request " + pending;
        if (["cancelled","recovered","unconfirmed"].includes(status)) pending = null;
      } else if (pending) message.textContent = "No restart receipt yet. Check application history. Request " + pending;
      checked.textContent = "Checked " + when(result.observedAt) + " · Refreshes automatically";
      const opening = toggle.hidden;
      toggle.hidden = counts.hidden = false;
      if (opening) expand(false);
      show();
      clearTimeout(expiry);
      expiry = setTimeout(() => {
        if (!current()) return;
        clear();
        checked.textContent = "Health data expired. Refresh to check again.";
      }, 10000 - (performance.now() - start));
    } catch (error) {
      if (!matches()) return;
      clear();
      checked.textContent = "Health unavailable. Check the service monitor and refresh.";
      if ([401,403].includes(error.status)) {
        denied = refresh.disabled = true;
        message.textContent = "";
        pending = null;
        checked.textContent = "Service access has changed. Sign in again to check your role.";
        return;
      }
      if (command) {
        if ([400,404,409,422].includes(error.status)) {
          pending = null;
          message.textContent = "Restart refused. Refresh to check access, readiness and the current process.";
        } else message.textContent = "Restart outcome unknown. Check application history. Request " + pending;
      }
    } finally {
      if (matches()) {
        loading = refresh.disabled = false;
        for (const item of instances) item.validate();
        poll = setTimeout(() => load(), 6000);
      }
    }
  }

  function visibility() {
    if (denied) return;
    ++epoch;
    clearTimeout(poll);
    clear();
    loading = refresh.disabled = false;
    if (document.hidden) {
      checked.textContent = "Health checks paused.";
      message.textContent = "";
    } else void load();
  }
  document.addEventListener("visibilitychange", visibility);
  clear();
  void load();
  return () => {
    disposed = true;
    ++epoch;
    clearTimeout(poll);
    document.removeEventListener("visibilitychange", visibility);
    clear();
    panel.replaceChildren();
  };
}
