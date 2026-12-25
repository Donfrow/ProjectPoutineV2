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
    recovered:"New process ready", cancelled:"Restart cancelled", unconfirmed:"Recovery unconfirmed",
    terminating:"Waiting for the selected process to end", terminated:"Selected process ended"
  };
  const terminationEvents = {requested:"Termination requested", draining:"Draining before termination",
    cancelled:"Termination cancelled", unconfirmed:"Termination unconfirmed"};
  const describe = e => {
    const state = e.status || e.kind;
    return (e.operation === "terminate" && Object.hasOwn(terminationEvents, state) && terminationEvents[state]) ||
      (Object.hasOwn(events, state) ? events[state] : "Check application history");
  };
  const controllable = new Set(["report-exports", "reporting", "admin-history", "queue-position", "live-supervision",
    "workflow-preview", "queue-insights", "delivery-health", "worker-health"]);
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
  const pending = new Map(), updates = new Map();
  let rendered = "", instances = [], historyKey, heartbeatExpiry, denied = false;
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
    const gateways = snapshot.services.find(s => s.id === "platform-tenant")?.instances.filter(p => !p.stopped);
    return !gateways?.length || gateways.some(p => !p.ready || p.controlV2 !== true || lifetime(p) <= 0 ||
      !Array.isArray(p.profiles) || !p.profiles.includes(selected) ||
      JSON.stringify(p.profiles) !== JSON.stringify(gateways[0].profiles));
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
    let operation, cancellable;
    const review = button("Review restart", () => open("restart"), "secondary health-review");
    const terminate = button("Review termination", () => open("terminate"), "secondary health-terminate");
    const withdraw = button("Cancel request", () => {
      const entry = cancellation();
      if (loading || !entry || entry.requestId !== cancellable || withdraw.disabled) return;
      void load({action:"cancel-" + entry.operation, service:selected, requestId:entry.requestId, reason:entry.reason,
        podUid:pod.podUid, bootId:pod.bootId, impact:"all-tenants"});
    }, "secondary health-withdraw");
    const controls = make("div", null, "actions");
    controls.append(review, terminate, withdraw);
    const form = make("form", null, "health-confirm");
    const prompt = make("strong"), warning = hint();
    const reason = make("select"), reasonLabel = make("label", "Reason");
    reason.required = true;
    reason.add(new Option("Choose a reason", ""));
    for (const [value, name] of Object.entries(reasons)) reason.add(new Option(name, value));
    reasonLabel.append(reason);
    const confirm = make("input"), agreement = make("label", null, "queue-option");
    confirm.type = "checkbox";
    confirm.required = true;
    agreement.append(confirm, "I understand this may interrupt service for all tenants.");
    const submit = make("button", "Restart shared instance");
    submit.type = "submit";
    const cancel = button("Back", () => {
      const previous = operation === "terminate" ? terminate : review;
      close();
      previous.focus();
    });
    const buttons = make("div", null, "actions");
    buttons.append(submit, cancel);
    form.append(prompt, warning, reasonLabel, agreement, buttons);
    card.append(top, last, facts, blocked, controls, form);
    replicas.append(card);

    function open(action) {
      if (!permitted(action)) return;
      close();
      operation = action;
      const ending = action === "terminate";
      prompt.textContent = (ending ? "Terminate " : "Restart ") + pod.podName + " for all tenants?";
      warning.textContent = ending ?
        "Only this process will end. It must finish active requests first. Kubernetes can immediately start a replacement. Check the new process before relying on this instance." :
        "This instance will stop taking new requests while it drains. Kubernetes will restart it. Check for a new ready process in application history.";
      submit.textContent = ending ? "Terminate shared instance" : "Restart shared instance";
      form.hidden = false;
      reason.focus();
    }
    function close() {
      form.hidden = true;
      confirm.checked = false;
      reason.value = "";
      submit.disabled = true;
      operation = null;
    }
    function target() {
      if (!current() || !snapshot || !card.isConnected || inspector.hidden || !ui.can("owner") ||
          !controllable.has(selected) || pod.service !== selected || performance.now() - sampled >= 10000 ||
          !uuid.test(pod.bootId) || !uuid.test(pod.podUid)) return;
      return snapshot.services.find(s => s.id === selected)?.instances.find(p =>
        p.service === selected && p.podUid === pod.podUid && p.bootId === pod.bootId &&
        p.supervised && p.controlV2 === true && lifetime(p) > 0);
    }
    function permitted(action) {
      const p = target();
      if (!p?.ready || !globalThis.crypto?.randomUUID || !snapshot.active || snapshot.archived ||
          pending.has(selected) || expiredGateway()) return false;
      if (!(action === "restart" && p.canRestart === true || action === "terminate" && p.canTerminate === true)) return false;
      const service = snapshot.services.find(s => s.id === selected);
      return service.scope === "shared" && !(snapshot.pending || []).some(e => e.service === selected) &&
        service.instances.some(peer => peer.service === selected && peer.ready && peer.controlV2 === true &&
        lifetime(peer) > 0 && peer.podUid !== pod.podUid && peer.podName !== pod.podName && uuid.test(peer.podUid));
    }
    function cancellation() {
      // A draining target has already withdrawn readiness. Its owner can
      // still withdraw the command until the final shutdown grant commits.
      if (!target()) return;
      return [...(snapshot.pending || []), snapshot.receipt].find(e =>
        e?.canCancel === true && ["requested","draining"].includes(e.status) &&
        ["restart","terminate"].includes(e.operation) && e.service === selected &&
        e.podUid === pod.podUid && e.bootId === pod.bootId && uuid.test(e.requestId) && Object.hasOwn(reasons,e.reason));
    }
    function validate() {
      submit.disabled = form.hidden || loading || !confirm.checked || !Object.hasOwn(reasons, reason.value) || !permitted(operation);
      const entry = cancellation();
      withdraw.disabled = loading || !entry || cancellable !== entry.requestId;
    }
    confirm.onchange = reason.onchange = validate;
    form.onsubmit = event => {
      event.preventDefault();
      validate();
      if (submit.disabled || loading) return;
      const command = {action:operation, service:selected, podUid:pod.podUid, bootId:pod.bootId,
        requestId:crypto.randomUUID(), reason:reason.value, impact:"all-tenants"};
      close();
      void load(command);
    };
    close();
    return {close, validate, update(next) {
      const stale = lifetime(next) <= 0;
      status.textContent = next.stopped ? "Stopped" : stale ? "Stale" : next.ready ? "Ready" : "Not ready";
      status.dataset.state = stale ? "stale" : next.ready ? "ready" : "unavailable";
      last.textContent = "Last check-in " + when(next.lastSeen);
      const entry = cancellation();
      cancellable = entry?.requestId;
      withdraw.hidden = !entry;
      if (entry) withdraw.textContent = entry.operation === "terminate" ? "Cancel termination" : "Cancel restart";
      review.disabled = !permitted("restart");
      terminate.disabled = !permitted("terminate");
      review.hidden = terminate.hidden = !ui.can("owner") || !controllable.has(selected) || !!entry;
      blocked.textContent = !ui.can("owner") ? "Only a full administrator can manage an instance." :
        entry ? "Request " + entry.requestId + " can be cancelled until shutdown is granted." :
        !globalThis.crypto?.randomUUID ? "Open System Admin over HTTPS in a supported browser." :
        review.disabled && terminate.disabled ? pending.has(selected) ? "Check the pending request in application history." :
          next.blocked || "A fresh, eligible shared instance and a ready peer are required." : "";
      if (operation && !permitted(operation)) close();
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
    const update = updates.get(selected) || "";
    if (message.textContent !== update) message.textContent = update;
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
        event.append(make("strong", describe(e)), hint(when(e.at)));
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
    if (command) {
      // A draining instance leaves the Ready filter. Keep the submitted
      // service visible for cancellation and progress checks.
      filter = 0;
      pending.set(command.service, command.requestId);
      updates.set(command.service, command.action.startsWith("cancel-") ? "Requesting cancellation…" :
        command.action === "terminate" ? "Requesting shared instance termination…" : "Requesting a shared restart…");
      show();
    } else for (const item of instances) item.validate();
    try {
      const result = await ui.api(path, command || {action:"inspect"});
      if (!matches()) return;
      if (result.tenantId !== tenant.id || !Array.isArray(result.services) || !Array.isArray(result.events) ||
          !Number.isFinite(Date.parse(result.observedAt)) || performance.now() - start >= 10000) throw Error();
      snapshot = result;
      sampled = start;
      accountState(result);
      for (const [id, request] of pending) {
        const receipt = [result.receipt, ...(result.pending || []), ...result.events].find(e =>
          e?.requestId === request && e.service === id);
        if (receipt) {
          updates.set(id, describe(receipt) + " · Request " + request);
          if (["cancelled","recovered","terminated","unconfirmed"].includes(receipt.status || receipt.kind)) pending.delete(id);
        } else {
          updates.set(id, "No receipt yet. Check application history. Request " + request);
        }
      }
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
        pending.clear();
        updates.clear();
        checked.textContent = "Service access has changed. Sign in again to check your role.";
        return;
      }
      if (command) {
        const action = command.action.startsWith("cancel-") ? "Cancellation" :
          command.action === "terminate" ? "Termination" : "Restart";
        if ([400,404,409,422].includes(error.status)) {
          if (!command.action.startsWith("cancel-")) pending.delete(command.service);
          updates.set(command.service, action + " refused. Refresh to check access, readiness and the current process.");
        } else {
          updates.set(command.service, action + " outcome unknown. Check application history. Request " + command.requestId);
        }
        message.textContent = updates.get(command.service);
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
