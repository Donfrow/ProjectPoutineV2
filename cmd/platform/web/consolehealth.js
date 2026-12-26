"use strict";

// OPC-6. Runtime readiness is shared. Tenant configuration and tenant-specific
// operational events are always read with the selected tenant's session gate.
function mountTenantHealth(panel, ui, tenant) {
  const tr = globalThis.PoutineUI?.translator("console") || (s => s);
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
  const states = {ready:tr("Ready"), degraded:tr("Degraded"), stale:tr("Stale"), unavailable:tr("Unavailable"), disabled:tr("Disabled"), unknown:tr("Unknown")};
  const scopes = {shared:tr("Shared"), embedded:tr("Embedded"), disabled:tr("Disabled"), unknown:tr("Unknown placement")};
  const events = {
    started:tr("Process started"), ready:tr("Ready"), unready:tr("Readiness lost"), stopped:tr("Stopped"), stale:tr("Heartbeat expired"),
    requested:tr("Restart requested"), draining:tr("Draining requests"), restarting:tr("Waiting for a new process"),
    recovered:tr("New process ready"), cancelled:tr("Restart cancelled"), unconfirmed:tr("Recovery unconfirmed"),
    terminating:tr("Waiting for the selected process to end"), terminated:tr("Selected process ended")
  };
  const terminationEvents = {requested:tr("Termination requested"), draining:tr("Draining before termination"),
    cancelled:tr("Termination cancelled"), unconfirmed:tr("Termination unconfirmed")};
  const describe = e => {
    const state = e.status || e.kind;
    return (e.operation === "terminate" && Object.hasOwn(terminationEvents, state) && terminationEvents[state]) ||
      (Object.hasOwn(events, state) ? events[state] : tr("Check application history"));
  };
  const controllable = new Set(["report-exports", "reporting", "admin-history", "queue-position", "live-supervision",
    "workflow-preview", "queue-insights", "delivery-health", "worker-health"]);
  const reasons = {maintenance:tr("Maintenance"), diagnostics:tr("Diagnostics"), recovery:tr("Recovery")};
  const date = new Intl.DateTimeFormat(globalThis.PoutineUI?.locale, {dateStyle:"medium", timeStyle:"medium"});
  const when = time => Number.isFinite(Date.parse(time)) ? date.format(new Date(time)) : tr("Unknown");
  const uuid = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
  const trouble = s => ["degraded", "unavailable", "stale"].includes(s.status);
  const categories = [
    [tr("All services"), () => true], [tr("Ready"), s => s.status === "ready"], [tr("Needs attention"), trouble],
    [tr("Unknown"), s => s.status === "unknown"], [tr("Disabled"), s => s.status === "disabled"]
  ];
  let snapshot, selected, filter = 0, epoch = 0, poll, expiry, sampled, disposed = false, loading = false;
  const pending = new Map(), updates = new Map();
  let rendered = "", instances = [], historyKey, heartbeatExpiry, denied = false;
  const current = () => !disposed && !denied && panel.isConnected && !document.hidden;
  const heading = make("div", null, "page-heading"), title = make("div"), actions = make("div", null, "actions");
  const checked = hint(tr("Checking services…")), eligibility = hint(), counts = make("div", null, "health-counts");
  const message = make("p", "", "health-message");
  message.setAttribute("role", "status");
  const refresh = button(tr("Refresh health"), () => load());
  const toggle = button(tr("View services"), () => { expand(inspector.hidden); show(); });
  const inspector = make("div", null, "health-inspector");
  const list = make("div", null, "health-list");
  const detail = make("div", null, "health-detail");
  const label = make("h3"), summary = hint(), replicas = make("div", null, "health-replicas");
  const history = make("details", null, "health-history"), timeline = make("ol");
  const historyTitle = make("summary", tr("Application history"));
  timeline.tabIndex = 0;
  timeline.setAttribute("aria-label", tr("Service activity, newest first"));
  history.append(historyTitle, timeline);
  panel.id = "service-health";
  panel.tabIndex = -1;
  panel.setAttribute("aria-labelledby", "health-title");
  const h = make("h2", tr("Service health"));
  h.id = "health-title";
  title.append(h, checked);
  toggle.id = "health-toggle";
  refresh.id = "health-refresh";
  inspector.id = "health-inspector";
  toggle.setAttribute("aria-controls", inspector.id);
  actions.append(refresh, toggle);
  heading.append(title, actions);
  list.setAttribute("role", "group");
  list.setAttribute("aria-label", tr("Services"));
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
    const state = source.archived ? tr("Archived") : source.active ? tr("Active") : tr("Suspended");
    const quality = source.quality == null ? tr("not set") : source.quality ? tr("enabled") : tr("disabled");
    const channels = source.channels?.length ? source.channels.map(c => tr(c)).join(", ") : tr("none listed");
    const work = typeof source.workClear !== "boolean" ? "" : source.workClear ?
      tr(" · No open routing work") : tr(" · Intake or routing work pending");
    eligibility.textContent = tenant.name + " · " + state + tr(" · Quality ") + quality + tr(" · Channels ") + channels + work;
  };

  function expand(open) {
    inspector.hidden = !open;
    toggle.textContent = open ? tr("Hide services") : tr("View services");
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
    for (const [key, value] of [[tr("Pod UID"),pod.podUid],[tr("Process ID"),pod.pid],[tr("Boot ID"),pod.bootId],[tr("Started"),when(pod.startedAt)]]) {
      facts.append(make("dt",key),make("dd",value ?? tr("Unknown")));
    }
    const blocked = hint();
    let operation, cancellable;
    const review = button(tr("Review restart"), () => open("restart"), "secondary health-review");
    const terminate = button(tr("Review termination"), () => open("terminate"), "secondary health-terminate");
    const withdraw = button(tr("Cancel request"), () => {
      const entry = cancellation();
      if (loading || !entry || entry.requestId !== cancellable || withdraw.disabled) return;
      void load({action:"cancel-" + entry.operation, service:selected, requestId:entry.requestId, reason:entry.reason,
        podUid:pod.podUid, bootId:pod.bootId, impact:"all-tenants"});
    }, "secondary health-withdraw");
    const controls = make("div", null, "actions");
    controls.append(review, terminate, withdraw);
    const form = make("form", null, "health-confirm");
    const prompt = make("strong"), warning = hint();
    const reason = make("select"), reasonLabel = make("label", tr("Reason"));
    reason.required = true;
    reason.add(new Option(tr("Choose a reason"), ""));
    for (const [value, name] of Object.entries(reasons)) reason.add(new Option(name, value));
    reasonLabel.append(reason);
    const confirm = make("input"), agreement = make("label", null, "queue-option");
    confirm.type = "checkbox";
    confirm.required = true;
    agreement.append(confirm, tr("I understand this may interrupt service for all tenants."));
    const submit = make("button", tr("Restart shared instance"));
    submit.type = "submit";
    const cancel = button(tr("Back"), () => {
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
      prompt.textContent = (ending ? tr("Terminate ") : tr("Restart ")) + pod.podName + tr(" for all tenants?");
      warning.textContent = ending ?
        tr("Only this process will end. It must finish active requests first. Kubernetes can immediately start a replacement. Check the new process before relying on this instance.") :
        tr("This instance will stop taking new requests while it drains. Kubernetes will restart it. Check for a new ready process in application history.");
      submit.textContent = ending ? tr("Terminate shared instance") : tr("Restart shared instance");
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
      status.textContent = next.stopped ? tr("Stopped") : stale ? tr("Stale") : next.ready ? tr("Ready") : tr("Not ready");
      status.dataset.state = stale ? "stale" : next.ready ? "ready" : "unavailable";
      last.textContent = tr("Last check-in ") + when(next.lastSeen);
      const entry = cancellation();
      cancellable = entry?.requestId;
      withdraw.hidden = !entry;
      if (entry) withdraw.textContent = entry.operation === "terminate" ? tr("Cancel termination") : tr("Cancel restart");
      review.disabled = !permitted("restart");
      terminate.disabled = !permitted("terminate");
      review.hidden = terminate.hidden = !ui.can("owner") || !controllable.has(selected) || !!entry;
      blocked.textContent = !ui.can("owner") ? tr("Only a full administrator can manage an instance.") :
        entry ? tr("Request ") + entry.requestId + tr(" can be cancelled until shutdown is granted.") :
        !globalThis.crypto?.randomUUID ? tr("Open System Admin over HTTPS in a supported browser.") :
        review.disabled && terminate.disabled ? pending.has(selected) ? tr("Check the pending request in application history.") :
          tr(next.blocked) || tr("A fresh, eligible shared instance and a ready peer are required.") : "";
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
        row.append(make("span",tr(item.name)),make("span","","health-status"));
        rows.set(item.id,row);
        list.append(row);
      }
      const row = rows.get(item.id);
      row.hidden = !visible.includes(item);
      row.setAttribute("aria-pressed", String(item.id === selected));
      row.lastChild.dataset.state = item.status;
      row.lastChild.textContent = states[item.status] || tr("Unknown");
    }
    label.textContent = tr(service?.name) || tr("No matching services");
    // The server appends individual probe findings to the service description.
    summary.textContent = service ? (scopes[service.scope] || tr("Unknown placement")) + " · " +
      service.summary.split(/(?<=\.) /).map(sentence => tr(sentence)).join(" ") : tr("Select another filter.");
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
      historyTitle.textContent = tr("Application history (") + entries.length + ")";
      timeline.replaceChildren(...entries.map(e => {
        const event = make("li", null, "health-event");
        event.append(make("strong", describe(e)), hint(when(e.at)));
        if (e.actor || e.reason) event.append(hint([e.actor, reasons[e.reason]].filter(Boolean).join(" · ")));
        if (e.podUid) event.append(hint(tr("Pod ") + e.podUid));
        if (e.bootId) event.append(hint(tr("Boot ") + e.bootId));
        if (e.requestId) event.append(hint(tr("Request ") + e.requestId));
        return event;
      }));
      if (!entries.length) timeline.append(make("li", tr("No recent events for this service.")));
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
      updates.set(command.service, command.action.startsWith("cancel-") ? tr("Requesting cancellation…") :
        command.action === "terminate" ? tr("Requesting shared instance termination…") : tr("Requesting a shared restart…"));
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
          updates.set(id, describe(receipt) + tr(" · Request ") + request);
          if (["cancelled","recovered","terminated","unconfirmed"].includes(receipt.status || receipt.kind)) pending.delete(id);
        } else {
          updates.set(id, tr("No receipt yet. Check application history. Request ") + request);
        }
      }
      checked.textContent = tr("Checked ") + when(result.observedAt) + tr(" · Refreshes automatically");
      const opening = toggle.hidden;
      toggle.hidden = counts.hidden = false;
      if (opening) expand(false);
      show();
      clearTimeout(expiry);
      expiry = setTimeout(() => {
        if (!current()) return;
        clear();
        checked.textContent = tr("Health data expired. Refresh to check again.");
      }, 10000 - (performance.now() - start));
    } catch (error) {
      if (!matches()) return;
      clear();
      checked.textContent = tr("Health unavailable. Check the service monitor and refresh.");
      if ([401,403].includes(error.status)) {
        denied = refresh.disabled = true;
        message.textContent = "";
        pending.clear();
        updates.clear();
        checked.textContent = tr("Service access has changed. Sign in again to check your role.");
        return;
      }
      if (command) {
        const action = command.action.startsWith("cancel-") ? tr("Cancellation") :
          command.action === "terminate" ? tr("Termination") : tr("Restart");
        if ([400,404,409,422].includes(error.status)) {
          if (!command.action.startsWith("cancel-")) pending.delete(command.service);
          updates.set(command.service, action + tr(" refused. Refresh to check access, readiness and the current process."));
        } else {
          updates.set(command.service, action + tr(" outcome unknown. Check application history. Request ") + command.requestId);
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
      checked.textContent = tr("Health checks paused.");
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
