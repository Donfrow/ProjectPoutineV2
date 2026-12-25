"use strict";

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
      if (!current()) throw new Error("Session changed");
      try {
        const result = await request(...args);
        if (!current()) throw new Error("Session changed");
        return result;
      } catch (error) {
        if (error.status === 401 && current()) {
          welcome(true);
          notice("Your access has ended. Sign in again.", true);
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
    if (enabled["interaction-log"]) mountTimeline(panel("Interaction log"), current, scoped);
    for (const [mode, spec] of Object.entries(insightPanels)) {
      if (enabled[mode]) tasks.push(mountInsight(panel(spec.title), mode, spec, current, scoped));
    }
    if (enabled.campaigns) tasks.push(mountCampaigns(panel("Campaigns"), scoped, current));
    if (enabled.priority) tasks.push(mountPriority(panel("Queue routing"), scoped, current));
    if (enabled.rehearsals) tasks.push(mountRehearsals(panel("IVR rehearsals"), scoped, current));
    if (enabled.schedule) tasks.push(mountSchedules(panel("Business hours"), scoped, current));
    if (enabled["worker-pool"]) tasks.push(mountJobs(panel("Wrap-up jobs"), current, scoped));
    if (enabled["media-library"]) tasks.push(mountMediaLibrary(panel("Media library"), scoped, current));
    await Promise.all(tasks);
  } catch {
    if (!current()) return;
    root.hidden = false;
    toolElement(root, "p", "Service controls could not be loaded. Refresh to try again.").setAttribute("role", "status");
  }
}

// ACD-6, EVT-3, BWP-1. Keep the endpoints independent. An unavailable
// projection must never make a different stage look empty or healthy.
const insightPanels = {
  "queue-insights": {
    title:"Queue workload",
    description:"Tenant totals across open work. Each agent counts once toward the digital limit. Exclusive work blocks additional assignments. Presence and skills also affect routing.",
    bound:"Up to 2,000 oldest open interactions and 2,000 distinct enabled members, plus agents assigned to those interactions.",
    counts:{
      queuesWithWork:"Queues with open work",pending:"Pending",oldestPendingSeconds:"Oldest pending wait",
      callbacksWaiting:"Callbacks waiting",offered:"Offered",connecting:"Connecting or reserved",active:"Active",
      wrapUp:"In wrap-up",occupiedSlots:"Occupied slots",exclusiveAssignments:"Exclusive assignments",
      digitalCeiling:"Configured digital slot limit"
    }
  },
  "delivery-health": {
    title:"Intake and history",
    description:"Router handoffs include all ages. Publication and projection checks cover events from the past hour. A missing acknowledgement can still be in transit.",
    bound:"Up to 2,000 oldest pending handoffs, 2,000 newest receipt events and 2,000 newest routing events.",
    counts:{
      pendingIntake:"Pending handoffs",oldestHandoffSeconds:"Oldest pending handoff",eventsChecked:"Events checked",
      awaitingPublication:"Missing relay acknowledgement",awaitingProjection:"Acknowledged but not projected"
    }
  },
  "worker-health": {
    title:"Wrap-up backlog",
    description:"Jobs due now include queued jobs and retries. Expired leases need worker recovery. Use Wrap-up jobs to review failures.",
    bound:"Up to 2,000 unfinished jobs in due-time order.",
    counts:{queued:"Queued",retry:"Waiting for retry",dueNow:"Due now",leased:"Active leases",expiredLeases:"Expired leases",failed:"Failed"}
  }
};

async function mountInsight(root, mode, spec, current, request) {
  toolElement(root, "p", spec.description);
  const status = toolElement(root, "p");
  status.setAttribute("role", "status");
  const list = toolElement(root, "ul");
  const refresh = toolElement(root, "button", "Refresh " + spec.title.toLowerCase());
  refresh.type = "button";
  let timer;
  function expire() {
    insightExpiry.delete(timer);
    if (!current()) return;
    list.replaceChildren();
    status.textContent = "Snapshot expired. Refresh for current counts.";
  }
  async function load() {
    if (refresh.disabled || !current()) return;
    refresh.disabled = true;
    if (insightExpiry.delete(timer)) clearTimeout(timer);
    list.replaceChildren();
    status.textContent = "Checking…";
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
        toolElement(list, "li", label + " · " + value.toLocaleString() + (seconds ? " s" : ""));
      }
      status.textContent = "Checked " + new Date(data.observedAt).toLocaleString() +
        (data.truncated ? " · Partial counts. " + spec.bound : "");
      timer = setTimeout(expire, lifetime);
      insightExpiry.add(timer);
    } catch {
      if (!current()) return;
      list.replaceChildren();
      status.textContent = spec.title + " unavailable. Refresh to try again.";
    } finally {
      if (current()) refresh.disabled = false;
    }
  }
  refresh.addEventListener("click", load);
  await load();
}

function mountTimeline(root, current, request) {
  const form = toolElement(root, "form");
  const input = toolElement(toolElement(form, "label", "Interaction or task ID"), "input");
  input.required = true;
  input.maxLength = 36;
  const search = toolElement(form, "button", "View timeline");
  search.type = "submit";
  const filter = toolElement(toolElement(root, "label", "Warnings and errors only"), "input");
  filter.type = "checkbox";
  const status = toolElement(root, "p");
  status.setAttribute("role", "status");
  const list = toolElement(root, "ol");
  let entries = [], lookup = 0, pending = false;
  function render() {
    list.replaceChildren();
    for (const item of entries) {
      if (filter.checked && item.level === "info") continue;
      const when = new Date(item.occurredAt).toLocaleString();
      toolElement(list, "li", when + " · " + item.level + " · " + item.message);
    }
  }
  function reset() {
    lookup++;
    entries = [];
    render();
    pending = false;
    search.disabled = !/^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(input.value || "");
    status.textContent = search.disabled ? "Enter a complete ID from Routing activity." : "";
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
    status.textContent = "Checking access and loading the timeline…";
    try {
      const data = await request("/api/admin/interaction-log/" + input.value);
      if (!current() || id !== lookup) return;
      entries = data.entries;
      render();
      status.textContent = data.truncated ? "Showing a partial timeline." : "Timeline loaded.";
    } catch (error) {
      if (!current() || id !== lookup) return;
      status.textContent = error.status === 403 ? "You need permission to view interaction logs." :
        error.status === 404 ? "This interaction is unavailable." : "Timeline unavailable. Refresh to check your access.";
    } finally {
      if (current() && id === lookup) search.disabled = pending = false;
    }
  });
}

async function mountJobs(root, current, request) {
  const status = toolElement(root, "p", "Loading jobs…");
  status.setAttribute("role", "status");
  const list = toolElement(root, "ul");
  let busy = false;
  async function load() {
    list.replaceChildren();
    const result = await request("/api/admin/jobs");
    if (!current()) return;
    status.textContent = result.truncated ? "Showing the latest jobs. Only failed jobs can be retried." :
      result.jobs.length ? "Only failed jobs can be retried." : "No wrap-up jobs.";
    for (const job of result.jobs) {
      const row = toolElement(list, "li", [job.interactionId, job.state, job.attempts + " attempts", job.reason].filter(Boolean).join(" · "));
      if (job.state !== "failed") continue;
      const retry = toolElement(row, "button", "Retry");
      retry.type = "button";
      retry.addEventListener("click", async () => {
        if (!current() || busy) return;
        busy = true;
        list.replaceChildren();
        status.textContent = "Requesting retry…";
        try {
          await request("/api/admin/jobs/" + job.id + "/retry", {revision: job.revision});
          if (current()) await load();
        } catch {
          if (current()) status.textContent = "Retry unconfirmed. Refresh jobs before trying again.";
        } finally {
          busy = false;
        }
      });
    }
  }
  await load();
}
