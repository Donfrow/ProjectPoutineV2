"use strict";
const coreText = globalThis.PoutineUI?.translator("tools") || (s => s);

// Release the previous account's controls and ignore any late replies.
let coreToolsRevision = 0;
const insightExpiry = new Set();
function clearCoreTools() {
  coreToolsRevision++;
  for (const timer of insightExpiry) clearTimeout(timer);
  insightExpiry.clear();
  const root = find("core-tools");
  if (root) {
    root.hidden = true;
    root.replaceChildren();
  }
}

function toolElement(parent, tag, text) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  parent.append(node);
  return node;
}

async function openCoreTools() {
  clearCoreTools();
  const account = session, revision = coreToolsRevision, root = find("core-tools");
  const current = () => account === session && account?.role === "admin" &&
    revision === coreToolsRevision && adminPage === "history";
  if (!current()) return;
  try {
    const scoped = async (...args) => {
      if (!current()) throw new Error(coreText("Session changed"));
      try {
        const result = await request(...args);
        if (!current()) throw new Error(coreText("Session changed"));
        return result;
      } catch (error) {
        if (error.status === 401 && current()) {
          welcome(true);
          notice(coreText("Your access has ended. Sign in again."), true);
        }
        throw error;
      }
    };
    const enabled = await scoped("/api/admin/services");
    if (!current()) return;
    const tasks = [];
    const panel = title => {
      root.hidden = false;
      const section = toolElement(root, "section");
      section.className = "panel";
      toolElement(section, "h2", title);
      return section;
    };
    if (enabled["interaction-log"]) mountTimeline(panel(coreText("Interaction log")), current, scoped);
    for (const [mode, spec] of Object.entries(insightPanels)) {
      if (enabled[mode]) tasks.push(mountInsight(panel(spec.title), mode, spec, current, scoped));
    }
    if (enabled.campaigns) tasks.push(mountCampaigns(panel(coreText("Campaigns")), scoped, current));
    if (enabled.priority) tasks.push(mountPriority(panel(coreText("Queue routing")), scoped, current));
    if (enabled.rehearsals) tasks.push(mountRehearsals(panel(coreText("IVR rehearsals")), scoped, current));
    if (enabled.schedule) tasks.push(mountSchedules(panel(coreText("Business hours")), scoped, current));
    if (enabled["worker-pool"]) tasks.push(mountJobs(panel(coreText("Wrap-up jobs")), current, scoped));
    if (enabled["media-library"]) tasks.push(mountMediaLibrary(panel(coreText("Media library")), scoped, current));
    await Promise.all(tasks);
  } catch {
    if (!current()) return;
    root.hidden = false;
    toolElement(root, "p", coreText("Service controls could not be loaded. Refresh to try again.")).setAttribute("role", "status");
  }
}

// ACD-6, EVT-3, BWP-1. Keep the endpoints independent. An unavailable
// projection must never make a different stage look empty or healthy.
const insightPanels = {
  "queue-insights": {
    title:coreText("Queue workload"),
    description:coreText("Tenant totals across open work. Each agent counts once toward the digital limit. Exclusive work blocks additional assignments. Presence and skills also affect routing."),
    bound:coreText("Up to 2,000 oldest open interactions and 2,000 distinct enabled members, plus agents assigned to those interactions."),
    counts:{
      queuesWithWork:coreText("Queues with open work"),pending:coreText("Pending"),oldestPendingSeconds:coreText("Oldest pending wait"),
      callbacksWaiting:coreText("Callbacks waiting"),offered:coreText("Offered"),connecting:coreText("Connecting or reserved"),active:coreText("Active"),
      wrapUp:coreText("In wrap-up"),occupiedSlots:coreText("Occupied slots"),exclusiveAssignments:coreText("Exclusive assignments"),
      digitalCeiling:coreText("Configured digital slot limit")
    }
  },
  "delivery-health": {
    title:coreText("Intake and history"),
    description:coreText("Router handoffs include all ages. Publication and projection checks cover events from the past hour. A missing acknowledgement can still be in transit."),
    bound:coreText("Up to 2,000 oldest pending handoffs, 2,000 newest receipt events and 2,000 newest routing events."),
    counts:{
      pendingIntake:coreText("Pending handoffs"),oldestHandoffSeconds:coreText("Oldest pending handoff"),eventsChecked:coreText("Events checked"),
      awaitingPublication:coreText("Missing relay acknowledgement"),awaitingProjection:coreText("Acknowledged but not projected")
    }
  },
  "worker-health": {
    title:coreText("Wrap-up backlog"),
    description:coreText("Jobs due now include queued jobs and retries. Expired leases need worker recovery. Use Wrap-up jobs to review failures."),
    bound:coreText("Up to 2,000 unfinished jobs in due-time order."),
    counts:{queued:coreText("Queued"),retry:coreText("Waiting for retry"),dueNow:coreText("Due now"),leased:coreText("Active leases"),expiredLeases:coreText("Expired leases"),failed:coreText("Failed")}
  }
};

async function mountInsight(root, mode, spec, current, request) {
  toolElement(root, "p", spec.description);
  const status = toolElement(root, "p");
  status.setAttribute("role", "status");
  const list = toolElement(root, "ul");
  const refresh = toolElement(root, "button", coreText("Refresh") + " " + spec.title.toLowerCase());
  refresh.type = "button";
  let timer;
  function expire() {
    insightExpiry.delete(timer);
    if (!current()) return;
    list.replaceChildren();
    status.textContent = coreText("Snapshot expired. Refresh for current counts.");
  }
  async function load() {
    if (refresh.disabled || !current()) return;
    refresh.disabled = true;
    if (insightExpiry.delete(timer)) clearTimeout(timer);
    list.replaceChildren();
    status.textContent = coreText("Checking…");
    const start = performance.now();
    try {
      const data = await request("/api/admin/" + mode);
      if (!current()) return;
      const lifetime = 30000 - (performance.now() - start);
      if (lifetime <= 0) return expire();
      if (!Number.isFinite(Date.parse(data.observedAt)) || typeof data.truncated !== "boolean") throw Error();
      for (const [key, label] of Object.entries(spec.counts)) {
        const seconds = key.endsWith("Seconds"), value = data[key];
        if (seconds && value === null) continue;
        if (!Number.isSafeInteger(value) || value < 0) throw Error();
        toolElement(list, "li", label + " · " + value.toLocaleString(globalThis.PoutineUI?.locale) + (seconds ? " s" : ""));
      }
      status.textContent = coreText("Checked") + " " + new Date(data.observedAt).toLocaleString(globalThis.PoutineUI?.locale) +
        (data.truncated ? " " + coreText("· Partial counts.") + " " + spec.bound : "");
      timer = setTimeout(expire, lifetime);
      insightExpiry.add(timer);
    } catch {
      if (!current()) return;
      list.replaceChildren();
      status.textContent = spec.title + " " + coreText("unavailable. Refresh to try again.");
    } finally {
      if (current()) refresh.disabled = false;
    }
  }
  refresh.addEventListener("click", load);
  await load();
}

function mountTimeline(root, current, request) {
  const form = toolElement(root, "form");
  const input = toolElement(toolElement(form, "label", coreText("Interaction or task ID")), "input");
  input.required = true;
  input.maxLength = 36;
  const search = toolElement(form, "button", coreText("View timeline"));
  search.type = "submit";
  const filter = toolElement(toolElement(root, "label", coreText("Warnings and errors only")), "input");
  filter.type = "checkbox";
  const status = toolElement(root, "p");
  status.setAttribute("role", "status");
  const list = toolElement(root, "ol");
  const levels = new Map([["info", coreText("Information")], ["warning", coreText("Warning")], ["error", coreText("Error")]]);
  let entries = [], lookup = 0, pending = false;
  function render() {
    list.replaceChildren();
    for (const item of entries) {
      if (filter.checked && item.level === "info") continue;
      const when = new Date(item.occurredAt).toLocaleString(globalThis.PoutineUI?.locale);
      toolElement(list, "li", when + " · " + (levels.get(item.level) ?? item.level) + " · " + item.message);
    }
  }
  function reset() {
    lookup++;
    entries = [];
    render();
    pending = false;
    search.disabled = !/^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(input.value || "");
    status.textContent = search.disabled ? coreText("Enter a complete ID from Routing activity.") : "";
  }
  input.addEventListener("input", reset);
  filter.addEventListener("change", render);
  reset();
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (!current() || pending || search.disabled) return;
    const id = ++lookup;
    search.disabled = pending = true;
    entries = [];
    render();
    status.textContent = coreText("Checking access and loading the timeline…");
    try {
      const data = await request("/api/admin/interaction-log/" + input.value);
      if (!current() || id !== lookup) return;
      entries = data.entries;
      render();
      status.textContent = data.truncated ? coreText("Showing a partial timeline.") : coreText("Timeline loaded.");
    } catch (error) {
      if (!current() || id !== lookup) return;
      status.textContent = error.status === 403 ? coreText("You need permission to view interaction logs.") :
        error.status === 404 ? coreText("This interaction is unavailable.") : coreText("Timeline unavailable. Refresh to check your access.");
    } finally {
      if (current() && id === lookup) search.disabled = pending = false;
    }
  });
}

async function mountJobs(root, current, request) {
  const states = new Map([["queued", coreText("Queued")], ["retry", coreText("Waiting for retry")],
    ["processing", coreText("In progress")], ["done", coreText("Completed")], ["failed", coreText("Failed")]]);
  const status = toolElement(root, "p", coreText("Loading jobs…"));
  status.setAttribute("role", "status");
  const list = toolElement(root, "ul");
  let busy = false;
  async function load() {
    list.replaceChildren();
    const result = await request("/api/admin/jobs");
    if (!current()) return;
    status.textContent = result.truncated ? coreText("Showing the latest jobs. Only failed jobs can be retried.") :
      result.jobs.length ? coreText("Only failed jobs can be retried.") : coreText("No wrap-up jobs.");
    for (const job of result.jobs) {
      const row = toolElement(list, "li", [job.interactionId, states.get(job.state) ?? job.state,
        job.attempts + " " + coreText("attempts"), job.reason].filter(Boolean).join(" · "));
      if (job.state !== "failed") continue;
      const retry = toolElement(row, "button", coreText("Retry"));
      retry.type = "button";
      retry.addEventListener("click", async () => {
        if (!current() || busy) return;
        busy = true;
        list.replaceChildren();
        status.textContent = coreText("Requesting retry…");
        try {
          await request("/api/admin/jobs/" + job.id + "/retry", {revision: job.revision});
          if (current()) await load();
        } catch {
          if (current()) status.textContent = coreText("Retry unconfirmed. Refresh jobs before trying again.");
        } finally {
          busy = false;
        }
      });
    }
  }
  await load();
}
