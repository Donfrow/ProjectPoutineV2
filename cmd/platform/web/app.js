"use strict";

const find = (id) => document.getElementById(id);
const operatorMode = location.hostname === "127.0.0.1";
const pages = ["welcome", "system", "admin", "agent", "supervisor", "reporting", "quality"];
const adminSections = {
  agents: ["Agents", "Set up the people who handle interactions."],
  queues: ["Queues", "Create queues and assign the agents who serve them."],
  interactions: ["Interactions", "Queue synthetic interactions and review their current state."],
  "local-sms": ["Local SMS", "Map signed local SMS fixtures to a queue."],
  dispositions: ["Dispositions", "Create optional completion codes for tenant agents."],
  operations: ["Operations", "Manage Supervisor and Reporting accounts and queue access."],
  workflows: ["Workflows", "Author, preview and publish a local workflow revision."],
  history: ["History", "Review the latest 50 routing events. New events can take a moment to appear."],
};
const stateLabels = {
  pending: "Waiting",
  offered: "Offered",
  connecting: "Connecting",
  active: "In progress",
  wrap_up: "Wrap-up",
  completed: "Completed",
  abandoned: "Abandoned",
  voice_timed_out: "Call timed out",
  interrupted: "Call interrupted or unclassified",
};
const eventLabels = new Map([
  ["interaction.enqueued", "Interaction queued"],
  ["offer.created", "Offer made"],
  ["offer.accepted", "Offer accepted"],
  ["offer.declined", "Offer declined"],
  ["offer.expired", "Offer expired"],
  ["interaction.wrap_up", "Wrap-up started"],
  ["interaction.completed", "Interaction completed"],
  ["interaction.abandoned", "Interaction abandoned"],
  ["interaction.voice_timed_out", "Voice call timed out"],
  ["interaction.interrupted", "Voice observation interrupted"],
  ["interaction.voice_end_unknown", "Voice call ended with an unclassified cause"],
  ["interaction.voice_connect_requested", "Agent requested a voice connection"],
  ["interaction.voice_bridged", "Voice call connected"],
  ["interaction.voice_connect_failed", "Voice connection failed"],
  ["interaction.voice_wrap_unconfirmed", "Voice wrap-up started after loss of call status"],
  ["interaction.voice_end_requested", "Agent requested to end the call"],
]);
const historyTime = new Intl.DateTimeFormat(undefined, {
  year: "numeric", month: "short", day: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit", timeZoneName: "short",
});
const utcTime = new Intl.DateTimeFormat(undefined, {
  year: "numeric", month: "short", day: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit", timeZone: "UTC", timeZoneName: "short",
});
const roleLabels = { admin: "Admin", agent: "Agent", supervisor: "Supervisor", reporting: "Reporting", quality: "Quality" };

let operatorToken = "";
let session = null;
let agentSnapshot = null;
let agentFresh = false;
let agentActionKey = "";
let completionAttempt = null;
let voiceAnswerAttempt = null;
let voiceEndAttempt = null;
const voiceEndUncertainMessage = "Could not confirm the end call request. Retry the same request.";
let dispositionChoiceRequired = false;
let dispositionDirectory = { codes: [], groups: [], queues: [] };
let dispositionAssignment = null;
let dispositionAssignmentRead = 0;
let busy = false;
let version = 0;
let polling = false;
let agentChat = null;
let agentSMS = null;
let smsBindings = [];
let smsQueues = [];
let operations = null;
let supervisorRequest = 0;
let supervisorPolling = false;
let quality = null;
let adminPage = "agents";
let workflowCatalog = null;
let workflow = null;
let savedGraphText = "";
const pendingWorkflowRuns = new Map();
let workflowRuns = [];
let workflowRunRead = 0;

class RequestError extends Error {
  constructor(status, message, issues) {
    super(message);
    this.status = status;
    this.issues = issues;
  }
}

async function request(path, body, token, timeout = 10000) {
  const headers = { Accept: "application/json" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (token) headers.Authorization = "Bearer " + token;
  let response;
  try {
    response = await fetch(path, {
      method: body === undefined ? "GET" : "POST",
      headers,
      body: typeof body === "string" ? body : JSON.stringify(body),
      credentials: "same-origin",
      cache: "no-store",
      redirect: "error",
      signal: AbortSignal.timeout(timeout),
    });
  } catch {
    throw new RequestError(0, "Could not reach the workspace. Try again.");
  }
  if (response.status === 204) return null;
  const data = await response.json().catch(() => null);
  if (!response.ok) {
    const message = typeof data?.error === "string" ? data.error : "The request could not be completed.";
    throw new RequestError(response.status, message, data?.issues);
  }
  return data;
}

function workflowRequest(path, values, documents) {
  const fields = Object.entries(values).map(([key, value]) => JSON.stringify(key) + ":" + JSON.stringify(value));
  for (const [key, document] of Object.entries(documents)) fields.push(JSON.stringify(key) + ":" + document);
  return request(path, "{" + fields.join(",") + "}");
}

function notice(message = "", error = false) {
  const element = find("notice");
  element.classList.toggle("error", error);
  element.textContent = message;
}

function show(page, moveFocus = false) {
  for (const id of pages) find(id).hidden = id !== page;
  find("signout").hidden = page === "welcome";
  find("account-label").hidden = page === "welcome";
  if (moveFocus) find("main").focus();
}

function navigation(items) {
  const element = find("navigation");
  element.replaceChildren();
  element.hidden = items.length === 0;
  for (const [name, label, onClick] of items) {
    const button = document.createElement("button");
    button.type = "button";
    button.dataset.section = name;
    button.textContent = label;
    if (onClick) button.addEventListener("click", onClick);
    else {
      button.setAttribute("aria-current", "page");
      button.addEventListener("click", () => find("main").focus());
    }
    element.append(button);
  }
}

function welcome(moveFocus = false) {
  operatorToken = "";
  session = null;
  agentSnapshot = null;
  voiceAnswerAttempt = null;
  voiceEndAttempt = null;
  find("work-voice-status").textContent = "";
  find("work-voice-pairing").hidden = true;
  find("work-voice-station-code").textContent = "";
  agentFresh = false;
  agentActionKey = "";
  completionAttempt = null;
  renderAgentDispositions(null, []);
  updateCompletionControls();
  setAgentChatWork(null);
  clearAgentSMS();
  version += 1;
  find("work-actions").replaceChildren();
  find("tenant-rows").replaceChildren();
  find("agent-rows").replaceChildren();
  find("queue-rows").replaceChildren();
  find("interaction-rows").replaceChildren();
  find("disposition-form").reset();
  find("disposition-rows").replaceChildren();
  resetDispositionGroups();
  find("history-rows").replaceChildren();
  find("history-table").hidden = true;
  find("history-status").textContent = "Refresh to load history.";
  operations = null;
  find("operations-people").replaceChildren();
  find("operations-queue-options").replaceChildren();
  find("operations-user-form").reset();
  find("operations-scope-form").reset();
  find("operations-scope-status").textContent = "Choose a supervisor to review queue access.";
  supervisorRequest += 1;
  clearSupervisor("");
  resetReport();
  resetQuality();
  resetWorkflow();
  find("work-subject").textContent = "";
  find("work-deadline").textContent = "";
  for (const id of ["provision", "create-agent", "create-queue", "assign-agent", "create-interaction", "create-chat-invite"]) {
    find(id).reset();
  }
  find("chat-invite").hidden = true;
  find("chat-invite-link").value = "";
  find("chat-invite-expiry").textContent = "";
  smsBindings = [];
  smsQueues = [];
  find("sms-binding-form").reset();
  find("sms-binding-rows").replaceChildren();
  clearSMSSigningKey();
  for (const select of find("admin").querySelectorAll("select")) select.replaceChildren();
  find("tenant-label").textContent = "Local environment";
  find("account-label").textContent = "";
  find("workspace-name").textContent = operatorMode ? "System Admin" : "Tenant workspace";
  find("welcome-title").textContent = operatorMode ? "System Admin sign-in" : "Sign in to your workspace";
  find("welcome-copy").textContent = operatorMode
    ? "Use your operator token to provision and review tenants."
    : "Enter your tenant sign-in name and account credentials.";
  find("operator-login").hidden = !operatorMode;
  find("tenant-login").hidden = operatorMode;
  navigation([]);
  show("welcome", moveFocus);
}

async function operation(action, control) {
  if (busy) return;
  busy = true;
  version += 1;
  clearSMSSigningKey();
  if (control) control.disabled = true;
  updateWorkflowControls();
  updateQualityControls();
  updateAgentSMSControls();
  notice();
  try {
    await action();
  } catch (error) {
    if (error.status === 401 && (session || operatorToken)) {
      welcome(true);
      notice("Your access has ended. Sign in again.", true);
    } else {
      notice(error instanceof RequestError ? error.message : "The workspace could not complete the request.", true);
    }
  } finally {
    busy = false;
    if (control) control.disabled = false;
    updateAgentControls();
    updateAgentChatControls();
    updateAgentSMSControls();
    updateWorkflowControls();
    updateQualityControls();
  }
}

function bindForm(id, action) {
  const form = find(id);
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const data = Object.fromEntries(new FormData(form));
    void operation(() => action(data, form), form.querySelector("button[type=submit]"));
  });
}

function setRows(id, records, columns, emptyText) {
  const target = find(id);
  const fragment = document.createDocumentFragment();
  for (const record of records) {
    const row = document.createElement("tr");
    for (const value of columns(record)) {
      const cell = document.createElement("td");
      if (value instanceof Node) cell.append(value);
      else cell.textContent = value ?? "";
      row.append(cell);
    }
    fragment.append(row);
  }
  if (records.length === 0) {
    const cell = document.createElement("td");
    const row = document.createElement("tr");
    cell.colSpan = target.closest("table").querySelectorAll("th").length;
    cell.className = "empty-cell";
    cell.textContent = emptyText;
    row.append(cell);
    fragment.append(row);
  }
  target.replaceChildren(fragment);
}

function fillSelect(select, records, label, empty) {
  const selected = select.value;
  select.replaceChildren();
  const placeholder = new Option(records.length ? "Choose " + empty : "No options available", "");
  placeholder.disabled = true;
  select.append(placeholder);
  for (const record of records) select.append(new Option(label(record), record.id));
  select.value = records.some((record) => record.id === selected) ? selected : "";
}

function tenantRows(data) {
  setRows("tenant-rows", data?.tenants ?? [], (tenant) => [tenant.name, tenant.slug], "No tenants have been created.");
}

async function refreshOperator() {
  tenantRows(await request("/api/tenants", undefined, operatorToken));
}

function adminSection(section, moveFocus = false) {
  clearSMSSigningKey();
  adminPage = section;
  for (const key of Object.keys(adminSections)) find("admin-" + key).hidden = key !== section;
  for (const button of find("navigation").children) {
    if (button.dataset.section === section) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  }
  const [title, intro] = adminSections[section];
  find("admin-title").textContent = title;
  find("admin-intro").textContent = intro;
  if (moveFocus) find("admin-title").focus();
}

function renderAdmin(data) {
  const agents = data?.agents ?? [];
  const queues = data?.queues ?? [];
  const interactions = data?.interactions ?? [];
  const queueNames = new Map(queues.map((queue) => [queue.id, queue.name]));
  const agentName = (agent) => agent.displayName || agent.email;
  setRows("agent-rows", agents, (agent) => [agentName(agent), agent.email], "No agents have been created.");
  setRows("queue-rows", queues, (queue) => [queue.name], "No queues have been created.");
  setRows("interaction-rows", interactions, (interaction) => {
    const state = document.createElement("span");
    state.className = "state";
    state.dataset.tone = interaction.voiceEndPending ? "amber" : stateTone(interaction.state);
    state.textContent = interaction.voiceEndPending ? "Ending" : stateLabels[interaction.state] || interaction.state;
    const disposition = interaction.disposition;
    const code = disposition ? disposition.label + " · " + disposition.id : "—";
    return [interaction.subject, queueNames.get(interaction.queueId) || "Unavailable", state, code];
  }, "No interactions have been queued.");
  fillSelect(find("assign-agent").elements.queueId, queues, (queue) => queue.name, "a queue");
  fillSelect(find("assign-agent").elements.agentId, agents, (agent) => agentName(agent) + " · " + agent.email, "an agent");
  fillSelect(find("create-interaction").elements.queueId, queues, (queue) => queue.name, "a queue");
  fillSelect(find("create-chat-invite").elements.queueId, queues, (queue) => queue.name, "a queue");
}

async function refreshAdmin() {
  renderAdmin(await request("/api/admin"));
}

async function refreshHistory() {
  const status = find("history-status");
  const table = find("history-table");
  status.textContent = "Loading routing history.";
  table.setAttribute("aria-busy", "true");
  try {
    const data = await request("/api/admin/history");
    const events = data?.events ?? [];
    setRows("history-rows", events, (event) => {
      const interaction = document.createElement("code");
      interaction.textContent = event.interactionId;
      const timestamp = new Date(event.occurredAt);
      const time = document.createElement("time");
      time.dateTime = event.occurredAt;
      time.textContent = historyTime.format(timestamp);
      return [eventLabels.get(event.kind) || "Routing event", interaction, event.revision, time];
    }, "No routing events have arrived yet.");
    table.hidden = events.length === 0;
    status.textContent = events.length === 0
      ? "No routing events have arrived yet."
      : events.length + (events.length === 1 ? " event shown." : " events shown.") + " Times use your local time zone.";
  } catch (error) {
    status.textContent = table.hidden
      ? "Could not load routing history. Refresh to try again."
      : "Displayed events may be stale. Refresh to try again.";
    throw error;
  } finally {
    table.removeAttribute("aria-busy");
  }
}

function refreshCurrentAdmin() {
  if (adminPage === "history") return refreshHistory();
  if (adminPage === "workflows") return refreshWorkflows();
  if (adminPage === "operations") return refreshOperations();
  if (adminPage === "local-sms") return refreshSMS();
  if (adminPage === "dispositions") return refreshDispositions();
  return refreshAdmin();
}

async function refreshDispositions() {
  const [catalog, groups, routing] = await Promise.all([
    request("/api/admin/dispositions"), request("/api/admin/disposition-groups"), request("/api/admin"),
  ]);
  dispositionDirectory = { codes: catalog.dispositions ?? [], groups: groups.groups ?? [], queues: routing.queues ?? [] };
  const { codes, groups: items, queues } = dispositionDirectory;
  setRows("disposition-rows", codes, (item) => [item.id, item.label], "No disposition codes have been created.");
  const labels = new Map(codes.map((item) => [item.id, item.label]));
  setRows("disposition-group-rows", items, (item) => [
    item.name, item.memberIds.map((id) => labels.get(id) || id).join(", "),
  ], "No disposition groups have been created.");
  const groupForm = find("disposition-group-form");
  const checked = new Set(new FormData(groupForm).getAll("memberId"));
  setDispositionChecks("disposition-member-options", codes, "memberId", checked, (code) => code.label + " · " + code.id);
  find("disposition-member-status").textContent = codes.length ? "" : "Create a code before creating a group.";
  updateDispositionMemberControls();
  const pick = find("disposition-queue-form").elements.queueId;
  fillSelect(pick, queues, (queue) => queue.name, "a queue");
  if (dispositionAssignment && pick.value !== dispositionAssignment.queueId) resetDispositionAssignment();
  renderDispositionAssignment();
  if (adminPage === "dispositions" && pick.value && !dispositionAssignment) void loadDispositionAssignment();
}

function setDispositionChecks(containerId, items, fieldName, checked, label) {
  const fragment = document.createDocumentFragment();
  for (const item of items) {
    const row = document.createElement("label");
    row.className = "queue-option";
    const input = document.createElement("input");
    input.type = "checkbox";
    input.name = fieldName;
    input.value = item.id;
    input.checked = checked.has(item.id);
    row.append(input, document.createTextNode(label(item)));
    fragment.append(row);
  }
  find(containerId).replaceChildren(fragment);
}

function updateDispositionMemberControls() {
  const form = find("disposition-group-form");
  form.querySelector("button[type=submit]").disabled = !form.querySelector("[name=memberId]:checked");
}

function resetDispositionGroups() {
  dispositionDirectory = { codes: [], groups: [], queues: [] };
  find("disposition-group-form").reset();
  find("disposition-group-rows").replaceChildren();
  find("disposition-member-options").replaceChildren();
  find("disposition-member-status").textContent = "";
  updateDispositionMemberControls();
  find("disposition-queue-form").reset();
  resetDispositionAssignment();
}

function resetDispositionAssignment() {
  dispositionAssignmentRead += 1;
  dispositionAssignment = null;
  find("disposition-queue-status").textContent = "Choose a queue to review its disposition groups.";
  find("disposition-queue-group-options").replaceChildren();
  updateDispositionAssignmentControls();
}

function renderDispositionAssignment() {
  if (!dispositionAssignment) return;
  const { groupIds, draft } = dispositionAssignment;
  const groups = dispositionDirectory.groups;
  const ids = new Set(groups.map((group) => group.id));
  dispositionAssignment.incomplete = groupIds.some((id) => !ids.has(id));
  setDispositionChecks("disposition-queue-group-options", groups, "groupId", draft, (group) => group.name);
  const status = find("disposition-queue-status");
  status.textContent = dispositionAssignment.message || (dispositionAssignment.conflict
    ? "Queue groups changed. Reload them before saving. Your selections are still visible."
    : dispositionAssignment.incomplete
      ? "Refresh the group catalog before changing this queue."
      : groupIds.length ? "Current queue policy loaded." : "No groups are assigned. The queue offers all codes.");
  updateDispositionAssignmentControls();
}

function updateDispositionAssignmentControls() {
  const form = find("disposition-queue-form");
  const state = dispositionAssignment;
  const saving = Boolean(state?.saving);
  const readOnly = !state || saving || state.conflict || state.incomplete;
  form.elements.queueId.disabled = saving;
  find("disposition-queue-group-fields").disabled = readOnly;
  form.querySelector("button[type=submit]").disabled = readOnly;
  find("disposition-queue-reload").disabled = !form.elements.queueId.value || saving;
}

function dispositionAssignmentPath(id) {
  return "/api/admin/queues/" + encodeURIComponent(id) + "/disposition-groups";
}

function assignmentGroupIds(data) {
  if (!Array.isArray(data?.groupIds) || data.groupIds.some((id) => typeof id !== "string")) {
    throw new RequestError(0, "Could not confirm the queue's group configuration.");
  }
  return [...data.groupIds];
}

async function loadDispositionAssignment() {
  const id = find("disposition-queue-form").elements.queueId.value;
  resetDispositionAssignment();
  if (!id) return;
  const receivedBy = session;
  const sequence = dispositionAssignmentRead;
  const status = find("disposition-queue-status");
  status.textContent = "Loading queue groups.";
  try {
    const data = await request(dispositionAssignmentPath(id));
    if (sequence !== dispositionAssignmentRead || session !== receivedBy || adminPage !== "dispositions") return;
    const groupIds = assignmentGroupIds(data);
    dispositionAssignment = { queueId: id, groupIds, draft: new Set(groupIds) };
    renderDispositionAssignment();
  } catch (error) {
    if (sequence !== dispositionAssignmentRead || session !== receivedBy || adminPage !== "dispositions") return;
    if (error.status === 401) {
      welcome(true);
      notice("Your access has ended. Sign in again.", true);
    } else {
      status.textContent = "Could not load queue groups. Reload to try again.";
    }
  }
}

function clearSMSSigningKey() {
  find("sms-signing-key").value = "";
  find("sms-fixture-path").value = "";
  find("sms-signing-details").hidden = true;
}

function renderSMSBindings() {
  const queueNames = new Map(smsQueues.map((queue) => [queue.id, queue.name]));
  setRows("sms-binding-rows", smsBindings, (binding) => [
    binding.account, binding.destination, queueNames.get(binding.queueId) || "Unavailable",
    binding.allowReplies ? "Enabled" : "Disabled",
  ], "No local SMS bindings have been created.");
  fillSelect(find("sms-binding-form").elements.queueId, smsQueues, (queue) => queue.name, "a queue");
}

async function refreshSMS() {
  const [directory, routing] = await Promise.all([request("/api/admin/sms/bindings"), request("/api/admin")]);
  smsBindings = directory.bindings ?? [];
  smsQueues = routing.queues ?? [];
  renderSMSBindings();
}

function renderOperations(data) {
  operations = data;
  const people = data.people ?? [];
  const name = (person) => person.displayName || person.email;
  setRows("operations-people", people, (person) => [name(person), person.email, roleLabels[person.role] || person.role],
    "No Supervisor or Reporting accounts have been created.");
  const select = find("operations-scope-form").elements.supervisorId;
  fillSelect(select, people.filter((person) => person.role === "supervisor"), name, "a supervisor");
  renderOperationsScope();
}

function renderOperationsScope() {
  const form = find("operations-scope-form");
  const supervisorId = form.elements.supervisorId.value;
  const queueOptions = find("operations-queue-options");
  const status = find("operations-scope-status");
  form.querySelector("button[type=submit]").disabled = !supervisorId;
  queueOptions.replaceChildren();
  if (!supervisorId) {
    status.textContent = "Choose a supervisor to review queue access.";
    return;
  }
  const queues = operations?.queues ?? [];
  status.textContent = queues.length ? "" : "No queues are available.";
  const selected = new Set(operations?.scopes?.find((scope) => scope.supervisorId === supervisorId)?.queueIds ?? []);
  for (const queue of queues) {
    const option = document.createElement("label");
    option.className = "queue-option";
    const checkbox = document.createElement("input");
    checkbox.type = "checkbox";
    checkbox.name = "queueId";
    checkbox.value = queue.id;
    checkbox.checked = selected.has(queue.id);
    option.append(checkbox, document.createTextNode(queue.name));
    queueOptions.append(option);
  }
}

async function refreshOperations() {
  renderOperations(await request("/api/admin/operations"));
}

function duration(value) {
  if (typeof value !== "number" || !Number.isFinite(value)) return "Unavailable";
  const total = Math.max(0, Math.round(value * 10) / 10);
  const minutes = Math.floor(total / 60);
  const seconds = Math.round((total - minutes * 60) * 10) / 10;
  return (minutes ? minutes + " min " : "") + seconds + " sec";
}

function clearSupervisor(message) {
  find("supervisor-queues").replaceChildren();
  find("supervisor-agents").replaceChildren();
  find("supervisor-freshness").textContent = "";
  find("supervisor-freshness").hidden = true;
  find("supervisor-data").hidden = true;
  const status = find("supervisor-status");
  if (status.textContent !== message) status.textContent = message;
}

function renderSupervisor(data) {
  const queues = data?.queues ?? [];
  if (queues.length === 0) {
    clearSupervisor("You have no queues assigned.");
    return;
  }
  const queueNames = new Map(queues.map((queue) => [queue.id, queue.name]));
  const agents = (data?.agents ?? []).filter((agent) => agent.queueIds?.some((id) => queueNames.has(id)));
  setRows("supervisor-queues", queues, (queue) => [
    queue.name, queue.pending, queue.offered, queue.connecting, queue.active, queue.wrapUp,
    queue.pending ? duration(queue.oldestWaitSeconds) : "—",
  ], "You have no queues assigned.");
  setRows("supervisor-agents", agents, (agent) => {
    const state = document.createElement("span");
    state.className = "state";
    state.dataset.tone = agent.available ? "green" : "default";
    state.textContent = agent.available ? "Available" : "Unavailable";
    return [agent.displayName, state, agent.queueIds.filter((id) => queueNames.has(id)).map((id) => queueNames.get(id)).join(", ")];
  }, "No agents are assigned to these queues.");
  find("supervisor-status").textContent = "";
  find("supervisor-freshness").textContent = "Snapshot at " + historyTime.format(new Date(data.asOf));
  find("supervisor-freshness").hidden = false;
  find("supervisor-data").hidden = false;
}

async function refreshSupervisor() {
  const requested = ++supervisorRequest;
  const account = session;
  try {
    const data = await request("/api/supervisor", undefined, undefined, 4000);
    if (supervisorRequest === requested && account === session && !document.hidden) renderSupervisor(data);
  } catch (error) {
    if (supervisorRequest !== requested || account !== session) return;
    clearSupervisor("Queue activity is unavailable. Refresh to try again.");
    throw error;
  }
}

async function pollSupervisor() {
  if (document.hidden || busy || supervisorPolling || session?.role !== "supervisor") return;
  supervisorPolling = true;
  try {
    await refreshSupervisor();
  } catch (error) {
    if (error.status === 401) {
      welcome(true);
      notice("Your access has ended. Sign in again.", true);
    }
  } finally {
    supervisorPolling = false;
  }
}

const dayMillis = 24 * 60 * 60 * 1000;

function resetReport() {
  const instant = new Date();
  const today = Date.UTC(instant.getUTCFullYear(), instant.getUTCMonth(), instant.getUTCDate());
  const form = find("report-form");
  form.elements.from.value = new Date(today - 6 * dayMillis).toISOString().slice(0, 10);
  form.elements.to.value = new Date(today + dayMillis).toISOString().slice(0, 10);
  find("report-data").hidden = true;
  for (const id of ["report-status", "report-entered", "report-completed", "report-abandoned", "report-voice-timeout",
    "report-voice-interrupted", "report-window", "report-freshness"]) {
    find(id).textContent = "";
  }
  find("report-duration-rows").replaceChildren();
}

function renderReport(data) {
  const formatter = new Intl.NumberFormat();
  find("report-entered").textContent = formatter.format(data.entered);
  find("report-completed").textContent = formatter.format(data.completed);
  find("report-abandoned").textContent = Number.isFinite(data.abandoned) ? formatter.format(data.abandoned) : "Unavailable";
  find("report-voice-timeout").textContent = formatter.format(data.voiceTimedOut);
  find("report-voice-interrupted").textContent = formatter.format(data.voiceInterrupted);
  find("report-window").textContent =
    utcTime.format(new Date(data.from)) + " inclusive to " + utcTime.format(new Date(data.to)) + " exclusive";
  setRows("report-duration-rows", [
    ["Queue wait to pickup", data.wait],
    ["Elapsed handling", data.handling],
    ["Wrap-up", data.wrapUp],
  ], ([name, metric]) => [name, duration(metric.averageSeconds), formatter.format(metric.measured)], "No duration data is available.");
  const latest = data.latestReceivedAt
    ? " Latest event received " + utcTime.format(new Date(data.latestReceivedAt)) + "."
    : " No routing events have reached reporting.";
  find("report-freshness").textContent = "Report run " + utcTime.format(new Date(data.asOf)) + "." + latest;
  find("report-status").textContent = "Report loaded.";
  find("report-data").hidden = false;
}

async function runReport() {
  const form = find("report-form");
  const fromDay = form.elements.from.value;
  const toDay = form.elements.to.value;
  const from = fromDay + "T00:00:00Z";
  const to = toDay + "T00:00:00Z";
  const days = (Date.parse(to) - Date.parse(from)) / dayMillis;
  if (!Number.isInteger(days) || days < 1 || days > 31) {
    throw new RequestError(422, "Choose an end date after the start date and a range of no more than 31 days.");
  }
  find("report-data").hidden = true;
  find("report-status").textContent = "Loading report.";
  try {
    const query = new URLSearchParams({ from, to });
    const data = await request("/api/reporting?" + query);
    if (fromDay === form.elements.from.value && toDay === form.elements.to.value) renderReport(data);
  } catch (error) {
    find("report-status").textContent = "The report could not load. Run the report to try again.";
    throw error;
  }
}

const qualityPath = "/api/quality";
const questionLimit = 50;
const qualityPages = {
  reviews: ["Chat reviews", "Review completed web chats and record an evaluation."],
  scorecards: ["Scorecards", "Create weighted scorecards and review their saved versions."],
};

function resetQuality() {
  quality = { page: "reviews", items: [], cards: [], evidence: null, card: null, rubric: null };
  for (const id of ["quality-evidence-form", "quality-library-form", "quality-rubric-form"]) {
    find(id).reset();
    find(id).querySelector("select").replaceChildren();
  }
  find("quality-library-status").textContent = "";
  find("quality-review-status").textContent = "";
  clearQualityEvidence();
  editScorecard(null);
  updateQualityControls();
}

function clearQualityEvidence() {
  if (quality) {
    quality.evidence = null;
    quality.rubric = null;
  }
  find("quality-evidence").hidden = true;
  find("quality-interaction").textContent = "";
  find("quality-messages").replaceChildren();
  find("quality-result").hidden = true;
  find("quality-grading").hidden = true;
  find("quality-grade-form").hidden = true;
  find("quality-grade-questions").replaceChildren();
  find("quality-result-answers").replaceChildren();
  for (const id of ["quality-score", "quality-score-details", "quality-result-status", "quality-rubric-title"]) find(id).textContent = "";
}

function showQualityPage(page, focus = false) {
  quality.page = page;
  for (const key of Object.keys(qualityPages)) find("quality-" + key).hidden = key !== page;
  const [title, intro] = qualityPages[page];
  find("quality-title").textContent = title;
  find("quality-intro").textContent = intro;
  for (const button of find("navigation").children) {
    if (button.dataset.section === page) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  }
  if (page !== "reviews") clearQualityEvidence();
  if (focus) find("quality-title").focus();
}

function updateQualityControls() {
  for (const id of ["quality-evidence-form", "quality-rubric-form", "quality-library-form"]) {
    const form = find(id);
    form.querySelector("button[type=submit]").disabled = busy || form.querySelector("select").options.length < 2;
  }
  for (const input of find("quality-editor-form").querySelectorAll("input")) {
    input.readOnly = busy || (input.name === "name" && Boolean(quality?.card));
  }
  for (const row of find("quality-grade-questions").children) row.disabled = busy;
  const editorQuestions = [...find("quality-edit-questions").children];
  find("quality-add-question").disabled = busy || editorQuestions.length >= questionLimit;
  for (const [index, row] of editorQuestions.entries()) {
    row.querySelector("legend").textContent = "Question " + (index + 1);
    row.querySelector("button").disabled = busy || editorQuestions.length === 1;
  }
}

function showCompletedChats(data) {
  quality.items = data.items ?? [];
  const select = find("quality-evidence-form").elements.interactionId;
  fillSelect(select, quality.items.map((item) => ({ ...item, id: item.interactionId })), (item) => {
    const date = historyTime.format(new Date(item.completedAt));
    return date + " · " + item.interactionId + (item.graded ? " · Evaluated" : "");
  }, "a completed chat");
  find("quality-review-status").textContent = quality.items.length ? "" : "No completed chats are available.";
  if (quality.evidence && !quality.items.some((item) => item.interactionId === quality.evidence.interactionId)) clearQualityEvidence();
}

function showQualityCards(data) {
  quality.cards = data.scorecards ?? [];
  const library = find("quality-library-form").elements.scorecardId;
  const rubric = find("quality-rubric-form").elements.scorecardId;
  fillSelect(library, quality.cards, (card) => card.name + " · version " + card.head, "a scorecard");
  if (quality.card && quality.cards.some((card) => card.id === quality.card.id)) library.value = quality.card.id;
  fillSelect(rubric, quality.cards, (card) => card.name, "a scorecard");
  find("quality-library-status").textContent = quality.cards.length ? "" : "No scorecards have been created.";
  find("quality-rubric-status").textContent = quality.cards.length
    ? "Choose the scorecard version to use for this evaluation."
    : "Create a scorecard before submitting an evaluation.";
}

async function refreshQuality() {
  const page = quality.page;
  try {
    if (page === "reviews") {
      find("quality-review-status").textContent = "Loading completed chats.";
      const [reviews, cards] = await Promise.all([request(qualityPath), request(qualityPath + "/scorecards")]);
      showCompletedChats(reviews);
      showQualityCards(cards);
    } else {
      find("quality-library-status").textContent = "Loading scorecards.";
      showQualityCards(await request(qualityPath + "/scorecards"));
    }
  } catch (error) {
    clearQualityEvidence();
    find(page === "reviews" ? "quality-review-status" : "quality-library-status").textContent =
      "Could not load this workspace. Refresh to try again.";
    throw error;
  }
}

function newQualityQuestion(question) {
  const row = document.createElement("fieldset");
  row.className = "quality-question";
  row.dataset.questionId = question?.id || "q-" + crypto.randomUUID();
  const legend = document.createElement("legend");
  const textLabel = document.createElement("label");
  const text = document.createElement("input");
  text.name = "questionText";
  text.required = true;
  text.maxLength = 240;
  text.value = question?.text || "";
  textLabel.append("Question text", text);
  const weightLabel = document.createElement("label");
  const weight = document.createElement("input");
  weight.name = "questionWeight";
  weight.type = "number";
  weight.min = "1";
  weight.max = "100";
  weight.step = "1";
  weight.required = true;
  weight.value = question?.weight ?? 1;
  weightLabel.append("Point weight", weight);
  const remove = document.createElement("button");
  remove.className = "secondary";
  remove.type = "button";
  remove.textContent = "Remove question";
  remove.addEventListener("click", () => {
    const other = row.nextElementSibling || row.previousElementSibling;
    row.remove();
    updateQualityControls();
    other?.querySelector("input").focus();
  });
  row.append(legend, textLabel, weightLabel, remove);
  return row;
}

function editScorecard(card, focus = false) {
  quality.card = card;
  const form = find("quality-editor-form");
  form.elements.name.value = card?.name || "";
  find("quality-editor-title").textContent = card ? "Edit scorecard" : "New scorecard";
  find("quality-save-card").textContent = card ? "Save new version" : "Create scorecard";
  find("quality-edit-questions").replaceChildren(...(card?.revision?.questions ?? [null]).map(newQualityQuestion));
  const versionForm = find("quality-version-form");
  versionForm.hidden = !card;
  versionForm.elements.number.value = card?.head ?? "";
  versionForm.elements.number.max = card?.head ?? "";
  find("quality-version-view").hidden = true;
  find("quality-version-questions").replaceChildren();
  updateQualityControls();
  if (focus) find("quality-editor-title").focus();
}

function scorecardVersionPath(id, version) {
  return qualityPath + "/scorecards/" + encodeURIComponent(id) + "/versions/" + encodeURIComponent(version);
}

function evidencePath(id) {
  return qualityPath + "/evidence/" + encodeURIComponent(id);
}

function showQualityEvaluation(result, version) {
  const card = quality.cards.find((item) => item.id === result.scorecardId);
  const score = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 }).format(result.score);
  find("quality-score").textContent = score + "%";
  find("quality-score-details").textContent = result.earned + " of " + result.possible + " points · " +
    (card?.name || "Scorecard") + " · version " + result.version;
  find("quality-result-status").textContent = "Submitted " + historyTime.format(new Date(result.createdAt)) + ".";
  find("quality-result-answers").replaceChildren(...(version?.questions ?? []).map((question) => {
    const line = document.createElement("li");
    line.textContent = question.text + " · " + (result.answers[question.id] ? "Yes" : "No");
    return line;
  }));
  find("quality-grading").hidden = true;
  find("quality-result").hidden = false;
}

async function openQualityEvidence(interactionId) {
  clearQualityEvidence();
  find("quality-review-status").textContent = "Loading transcript.";
  try {
    const data = await request(evidencePath(interactionId));
    const evaluation = data.evaluation;
    const version = evaluation ? await request(scorecardVersionPath(evaluation.scorecardId, evaluation.version)) : null;
    if (quality.page !== "reviews" || find("quality-evidence-form").elements.interactionId.value !== interactionId) return;
    quality.evidence = data;
    find("quality-interaction").textContent = data.interactionId;
    const transcript = data.messages ?? [];
    find("quality-messages").replaceChildren(...transcript.map(agentChatMessage));
    find("quality-transcript-empty").hidden = transcript.length > 0;
    if (evaluation) showQualityEvaluation(evaluation, version);
    else {
      find("quality-grading").hidden = false;
      find("quality-rubric-form").reset();
      selectQualityRubric();
    }
    find("quality-review-status").textContent = "";
    find("quality-evidence").hidden = false;
    find("quality-transcript-title").focus();
  } catch (error) {
    clearQualityEvidence();
    find("quality-review-status").textContent = "Could not open the selected transcript.";
    throw error;
  }
}

function selectQualityRubric() {
  invalidateQualityRubric();
  const form = find("quality-rubric-form");
  const card = quality.cards.find((item) => item.id === form.elements.scorecardId.value);
  form.elements.version.value = card?.head ?? "";
  form.elements.version.max = card?.head ?? "";
}

function invalidateQualityRubric() {
  quality.rubric = null;
  find("quality-grade-form").hidden = true;
  find("quality-grade-questions").replaceChildren();
}

function gradeQuestion(question) {
  const field = document.createElement("fieldset");
  field.className = "quality-question";
  const legend = document.createElement("legend");
  legend.textContent = question.text + " · " + question.weight + (question.weight === 1 ? " point" : " points");
  const options = document.createElement("div");
  options.className = "actions";
  for (const [value, text] of [["yes", "Yes"], ["no", "No"]]) {
    const label = document.createElement("label");
    label.className = "queue-option";
    const radio = document.createElement("input");
    radio.type = "radio";
    radio.name = question.id;
    radio.required = true;
    radio.value = value;
    label.append(radio, text);
    options.append(label);
  }
  field.append(legend, options);
  return field;
}

const workflowPath = "/api/admin/workflows";
const contextLabel = (context) => context.split("/").map((value) => ({
  voice: "Voice",
  digital: "Digital",
  standard: "Standard",
  inQueue: "In queue",
  callbackAlert: "Callback alert",
  postInteraction: "Post-interaction",
  survey: "Survey",
  button: "Button",
}[value] ?? value)).join(" · ");

function resetWorkflow() {
  workflowCatalog = null;
  workflow = null;
  savedGraphText = "";
  pendingWorkflowRuns.clear();
  resetWorkflowRunPanel();
  for (const id of ["open-workflow", "create-workflow", "open-workflow-revision"]) {
    find(id).reset();
    find(id).querySelector("select").replaceChildren();
  }
  find("workflow-catalog-context").replaceChildren();
  find("workflow-catalog-context-label").hidden = true;
  find("workflow-treatment-list").replaceChildren();
  find("workflow-node-list").replaceChildren();
  find("workflow-treatment").hidden = true;
  find("workflow-detail").hidden = true;
  find("workflow-graph").value = "";
  find("workflow-variables").value = "{}";
  find("workflow-revision-graph").textContent = "";
  find("workflow-revision-detail").hidden = true;
  find("workflow-list-status").textContent = "Refresh to load workflows.";
  find("workflow-catalog-status").textContent = "Refresh to load the node catalog.";
  clearWorkflowResult();
  updateWorkflowControls();
}

function graphIsDirty() {
  return workflow !== null && find("workflow-graph").value !== savedGraphText;
}

function updateWorkflowControls() {
  const dirty = graphIsDirty();
  find("workflow-graph").readOnly = busy;
  find("workflow-variables").readOnly = busy;
  find("workflow-save").disabled = busy || !dirty;
  find("workflow-publish").disabled = busy || !workflow || dirty || workflow.head === workflow.active;
  const run = find("workflow-run-form");
  const pending = workflow && pendingWorkflowRuns.get(workflow.id);
  run.elements.variables.readOnly = busy || Boolean(pending);
  const runButton = run.querySelector("button[type=submit]");
  runButton.disabled = busy || !(workflow?.active || pending);
  runButton.textContent = pending ? "Retry same run" : "Run published revision";
  const pinned = pending?.expectedActive ?? workflow?.active;
  find("workflow-run-pin").textContent = pinned ? "Synthetic runs use published revision " + pinned + "." : "Publish a local revision to run it.";
  for (const id of ["open-workflow", "create-workflow", "open-workflow-revision"]) {
    const form = find(id);
    form.querySelector("button[type=submit]").disabled = busy || form.querySelector("select").options.length < 2;
  }
}

function renderWorkflowMenu(records) {
  const select = find("open-workflow").elements.id;
  fillSelect(select, records, (record) => record.name + " · " + contextLabel(record.channel + "/" + record.role), "a workflow");
  if (workflow && records.some((entry) => entry.id === workflow.id)) select.value = workflow.id;
  find("workflow-list-status").textContent = records.length > 0 ? "" : "No workflows have been saved.";
}

function renderCatalog(catalog) {
  workflowCatalog = catalog;
  const contexts = catalog.contexts.map((context) => ({ id: context }));
  fillSelect(find("create-workflow").elements.context, contexts, (entry) => contextLabel(entry.id), "a workflow context");
  const filter = find("workflow-catalog-context");
  const previous = filter.value;
  filter.replaceChildren(new Option("All workflow contexts", ""));
  for (const context of catalog.contexts) filter.append(new Option(contextLabel(context), context));
  if (catalog.contexts.includes(previous)) filter.value = previous;
  find("workflow-catalog-context-label").hidden = false;
  showCatalogContext();
}

function listEntry(name, kind, description) {
  const entry = document.createElement("li");
  const title = document.createElement("strong");
  title.textContent = name;
  const code = document.createElement("code");
  code.textContent = kind;
  entry.append(title, " · ", code);
  if (description) {
    const detail = document.createElement("p");
    detail.className = "hint";
    detail.textContent = description;
    entry.append(detail);
  }
  return entry;
}

function showCatalogContext() {
  if (!workflowCatalog) return;
  const context = find("workflow-catalog-context").value;
  const entries = workflowCatalog.nodes.filter((node) => !context || node.contexts.includes(context));
  find("workflow-node-list").replaceChildren(...entries.map((node) => {
    const rules = [];
    if (node.requiredExits) rules.push("Required exits " + node.requiredExits.join(", "));
    if (node.optionalExits) rules.push("Optional exits " + node.optionalExits.join(", "));
    if (node.dynamicExit) rules.push("Named exits use " + node.dynamicExit + ":…");
    if (node.terminal) rules.push("Terminal outcome");
    if (node.kind === "schedule" && node.previewAvailable) rules.push("Preview supports weekly hours with an explicit check-at instant");
    if (!context) rules.push(node.contexts.map(contextLabel).join(", "));
    return listEntry(node.name, node.kind, rules.join(". "));
  }));
  find("workflow-catalog-status").textContent = entries.length + " workflow nodes.";
  const showTreatment = !context || context.split("/")[0] === workflowCatalog.basicTreatmentChannel;
  find("workflow-treatment").hidden = !showTreatment;
  find("workflow-treatment-list").replaceChildren(...workflowCatalog.basicTreatment.map((step) => {
    let rules = "";
    if (step.menuOutcomes) rules = "Outcomes " + step.menuOutcomes.join(", ");
    if (step.targetNeeded) rules = "Connect to another treatment step.";
    return listEntry(step.name, step.kind, rules);
  }));
}

async function refreshWorkflows() {
  find("workflow-list-status").textContent = "Loading workflows.";
  find("workflow-catalog-status").textContent = "Loading the node catalog.";
  try {
    const [library, catalog] = await Promise.all([request(workflowPath), request(workflowPath + "/catalog")]);
    renderWorkflowMenu(library?.workflows ?? []);
    renderCatalog(catalog);
  } catch (error) {
    find("workflow-list-status").textContent = "Could not refresh workflows. Refresh to try again.";
    find("workflow-catalog-status").textContent = "Could not refresh the node catalog.";
    throw error;
  }
}

function selectedWorkflowPath() {
  return workflowPath + "/" + encodeURIComponent(workflow.id);
}

function workflowRevisionTitle(revision) {
  return "Revision " + revision.number;
}

function displayWorkflow(data, focus = false) {
  const changed = workflow?.id !== data.id;
  workflow = data;
  savedGraphText = data.revision.graphText;
  find("workflow-detail").hidden = false;
  find("workflow-name").textContent = data.name;
  const context = data.channel + "/" + data.role;
  find("workflow-context").textContent = contextLabel(context);
  find("workflow-revisions").textContent = "Draft " + data.head + " · " +
    (data.active ? "Published revision " + data.active : "No published revision");
  find("workflow-editor-status").textContent = "";
  find("workflow-graph").value = savedGraphText;
  if (changed) {
    find("workflow-variables").value = "{}";
    find("workflow-revision-detail").hidden = true;
    find("workflow-revision-graph").textContent = "";
    resetWorkflowRunPanel();
    const pending = pendingWorkflowRuns.get(data.id);
    if (pending) {
      find("workflow-run-form").elements.variables.value = pending.input;
      find("workflow-run-status").textContent = "A previous run may have been saved. Retry the same run to confirm.";
    }
    void refreshWorkflowRuns().catch(() => {});
  }
  const revisions = data.revisions ?? [data.revision];
  const records = revisions.map((revision) => ({ ...revision, id: String(revision.number) }));
  fillSelect(find("open-workflow-revision").elements.revision, records, workflowRevisionTitle, "a revision");
  if (workflowCatalog?.contexts.includes(context)) {
    find("workflow-catalog-context").value = context;
    showCatalogContext();
  }
  clearWorkflowResult();
  updateWorkflowControls();
  if (focus) find("workflow-name").focus();
}

const workflowRunLabels = new Map([
  ["completed", "Completed"],
  ["evaluation_error", "Evaluation error"],
  ["runtime_required", "Live execution required"],
  ["step_limit", "Step limit reached"],
]);

function resetWorkflowRunPanel() {
  workflowRunRead += 1;
  workflowRuns = [];
  find("workflow-run-form").elements.variables.value = "{}";
  find("workflow-run-status").textContent = "";
  find("workflow-run-history-status").textContent = "";
  find("workflow-run-history").hidden = true;
  find("workflow-run-rows").replaceChildren();
  find("workflow-run-result").hidden = true;
  find("workflow-run-result-meta").textContent = "";
  find("workflow-run-result-digest").textContent = "";
  find("workflow-run-trace").replaceChildren();
}

function showWorkflowRun(run, focus = false) {
  const state = workflowRunLabels.get(run.status) || "Finished";
  const time = historyTime.format(new Date(run.createdAt));
  find("workflow-run-result").hidden = false;
  find("workflow-run-result-meta").textContent = state + " · revision " + run.revision + " · " + time;
  find("workflow-run-result-digest").textContent = "Graph digest " + run.digest;
  find("workflow-run-trace").replaceChildren(...resultLines(run.trace, (visit) => {
    const kind = workflowCatalog?.nodes.find((node) => node.kind === visit.kind)?.name || visit.kind;
    return kind + " · " + visit.nodeId + (visit.exit ? " → " + visit.exit : "");
  }));
  if (focus) find("workflow-run-result-title").focus();
}

function renderWorkflowRuns(runs) {
  workflowRuns = runs;
  setRows("workflow-run-rows", runs, (run) => {
    const time = historyTime.format(new Date(run.createdAt));
    const button = document.createElement("button");
    button.type = "button";
    button.className = "secondary";
    button.textContent = "View trace";
    button.setAttribute("aria-label", "View trace for revision " + run.revision + ", run at " + time);
    button.addEventListener("click", () => showWorkflowRun(run, true));
    return [time, run.revision, workflowRunLabels.get(run.status) || "Finished", button];
  }, "No runs have been saved.");
  find("workflow-run-history").hidden = runs.length === 0;
  find("workflow-run-history-status").textContent = runs.length === 0
    ? "No runs have been saved."
    : "Showing " + runs.length + (runs.length === 1 ? " recent run." : " recent runs.");
}

async function refreshWorkflowRuns() {
  if (!workflow) return;
  const id = workflow.id;
  const requested = ++workflowRunRead;
  find("workflow-run-history-status").textContent = "Loading run history.";
  try {
    const data = await request(selectedWorkflowPath() + "/runs");
    if (workflow?.id === id && workflowRunRead === requested) renderWorkflowRuns(data.runs ?? []);
  } catch (error) {
    if (workflow?.id !== id || workflowRunRead !== requested) return;
    find("workflow-run-history-status").textContent = "Could not load run history. Refresh runs to try again.";
    find("workflow-run-history").hidden = true;
    throw error;
  }
}

async function submitWorkflowRun(input) {
  if (!workflow) return;
  const id = workflow.id;
  let pending = pendingWorkflowRuns.get(id);
  if (!pending) {
    if (!workflow.active) return;
    parseObject(input, "Run variables");
    pending = {
      input,
      requestId: crypto.randomUUID(),
      expectedActive: workflow.active,
    };
    pendingWorkflowRuns.set(id, pending);
  }
  const { requestId, expectedActive } = pending;
  const status = find("workflow-run-status");
  status.textContent = "Running published revision " + expectedActive + ".";
  try {
    const run = await workflowRequest(selectedWorkflowPath() + "/runs", { requestId, expectedActive }, { variables: pending.input });
    pendingWorkflowRuns.delete(id);
    if (workflow?.id !== id) return;
    find("workflow-run-form").elements.variables.value = "{}";
    showWorkflowRun(run);
    status.textContent = (workflowRunLabels.get(run.status) || "Finished") + ". Run saved.";
    const recent = [run, ...workflowRuns.filter((item) => item.requestId !== run.requestId)];
    recent.sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt) || a.requestId.localeCompare(b.requestId));
    renderWorkflowRuns(recent.slice(0, 50));
    void refreshWorkflowRuns().catch(() => {});
  } catch (error) {
    const uncertain = error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500;
    if (!uncertain) pendingWorkflowRuns.delete(id);
    if (workflow?.id === id) {
      status.textContent = uncertain
        ? "The run may have been saved. Retry the same run to confirm."
        : error.status === 409
          ? "The run was refused. Reload the saved draft to check the published revision. Your variables are still in the form."
          : "The run could not be saved. Review the variables and try again.";
    }
    throw error;
  }
}

function clearWorkflowResult() {
  find("workflow-result").hidden = true;
  find("workflow-result-status").textContent = "";
  find("workflow-issues").replaceChildren();
  find("workflow-trace").replaceChildren();
}

function resultLines(items, toText) {
  return (items ?? []).map((item) => {
    const line = document.createElement("li");
    line.textContent = toText(item);
    return line;
  });
}

function showWorkflowResult(message, issues, trace) {
  find("workflow-result").hidden = false;
  find("workflow-result-status").textContent = message;
  find("workflow-issues").replaceChildren(...resultLines(issues, (issue) => {
    const location = issue.nodeId ? issue.nodeId + " · " : "";
    return location + (issue.message || "Review this workflow setting.");
  }));
  find("workflow-trace").replaceChildren(...resultLines(trace, (visit) => {
    const kind = workflowCatalog?.nodes.find((node) => node.kind === visit.kind)?.name || visit.kind;
    return kind + " · " + visit.nodeId + (visit.exit ? " → " + visit.exit : "");
  }));
}

function parseObject(text, description) {
  let data;
  try {
    data = JSON.parse(text);
  } catch {
    throw new RequestError(422, description + " must contain valid JSON.");
  }
  if (!data || typeof data !== "object" || Array.isArray(data)) {
    throw new RequestError(422, description + " must be a JSON object.");
  }
  return data;
}

function graphInput() {
  const text = find("workflow-graph").value;
  parseObject(text, "Workflow graph");
  return text;
}

function initialGraph(context) {
  const [channel, role] = context.split("/");
  const nodes = [
    { id: "start", kind: "start", exits: { next: "finish" } },
    { id: "finish", kind: "disconnect" },
  ];
  const graph = { revision: "draft", channel, role, nodes };
  if (role === "inQueue") {
    graph.loopBackNodeId = "repeat";
    nodes[0].exits.next = "repeat";
    nodes.splice(1, 0, {
      id: "repeat",
      kind: "condition",
      exits: { "branch:loop": "repeat", otherwise: "finish" },
      config: { branches: [{ exit: "branch:loop", literal: false }] },
    });
  }
  return graph;
}

async function workflowAction(action) {
  try {
    await action();
  } catch (error) {
    if (error.status === 409) {
      find("workflow-editor-status").textContent = "Your text is preserved. Copy it before reloading the saved draft.";
    }
    if (error.issues?.length) showWorkflowResult("Review these workflow issues.", error.issues);
    throw error;
  }
}

function stateTone(state) {
  if (state === "active" || state === "completed") return "green";
  if (state === "offered" || state === "connecting" || state === "wrap_up") return "amber";
  return "default";
}

function updateAgentControls() {
  if (!session || session.role !== "agent") return;
  const disabled = !agentFresh || busy;
  find("toggle-availability").disabled = disabled;
  for (const button of find("work-actions").children) {
    button.disabled = disabled || Boolean(completionAttempt) ||
      (button.dataset.action === "next" && !agentSnapshot?.available) ||
      (button.dataset.action === "complete" && dispositionChoiceRequired);
  }
  find("work-disposition").disabled = disabled || Boolean(completionAttempt);
  updateCompletionControls();
}

const dispositionChoicePlaceholder = "!choose";

function renderAgentDispositions(work, choices) {
  const picker = find("work-disposition");
  const list = work?.state === "wrap_up" ? choices : [];
  const scope = work?.state === "wrap_up" ? work.id + "/" + work.revision : "";
  const key = JSON.stringify(list);
  const isCurrent = picker.dataset.scope === scope;
  if (!isCurrent || picker.dataset.options !== key) {
    const selected = isCurrent ? picker.value : "";
    if (!isCurrent) dispositionChoiceRequired = false;
    const stillAllowed = list.some((item) => item.id === selected);
    if (scope && selected && selected !== dispositionChoicePlaceholder && !stillAllowed) {
      dispositionChoiceRequired = true;
    }
    picker.dataset.scope = scope;
    picker.dataset.options = key;
    picker.replaceChildren(new Option("No disposition", ""));
    for (const item of list) picker.append(new Option(item.label + " · " + item.id, item.id));
    if (dispositionChoiceRequired) {
      const prompt = new Option("Choose a disposition or No disposition", dispositionChoicePlaceholder);
      prompt.disabled = true;
      picker.prepend(prompt);
    }
    picker.value = dispositionChoiceRequired ? dispositionChoicePlaceholder : stillAllowed ? selected : "";
  }
  find("work-disposition-field").hidden = list.length === 0 && !dispositionChoiceRequired;
  const notice = find("work-disposition-notice");
  notice.hidden = !dispositionChoiceRequired;
  const message = dispositionChoiceRequired ? "The selected code is no longer allowed. Choose another code or No disposition." : "";
  if (notice.textContent !== message) notice.textContent = message;
}

function updateCompletionControls() {
  const panel = find("work-completion-pending");
  const status = find("work-completion-status");
  panel.hidden = !completionAttempt;
  const message = !completionAttempt ? "" : completionAttempt.uncertain
    ? "Completion may have been saved. Retry to confirm the original choice."
    : "Completing interaction.";
  if (status.textContent !== message) status.textContent = message;
  find("work-completion-retry").disabled = busy || !completionAttempt?.uncertain;
}

function renderAgent(data) {
  const previousWork = agentSnapshot?.work;
  agentSnapshot = data;
  agentFresh = true;
  const availability = find("availability-status");
  availability.textContent = data.available ? "Available" : "Unavailable";
  availability.dataset.tone = data.available ? "green" : "default";
  find("toggle-availability").textContent = data.available ? "Set unavailable" : "Set available";
  const now = new Intl.DateTimeFormat(undefined, { timeStyle: "medium" }).format(new Date());
  find("agent-freshness").textContent = "Updated at " + now;
  const work = data.work;
  find("work-state").hidden = !work;
  find("work-detail").hidden = !work;
  find("work-empty").hidden = Boolean(work);
  if (!work) find("work-empty").textContent = "There is no assigned interaction.";
  renderAgentVoice(work, previousWork);
  if (work) {
    find("work-subject").textContent = work.channel === "voice" && work.state === "offered" ? "Local voice offer" : work.subject;
    const connectedVoice = work.channel === "voice" && work.state === "active";
    find("work-state").textContent = work.voiceEndPending ? "Ending"
      : connectedVoice ? "Connected" : stateLabels[work.state] || work.state;
    find("work-state").dataset.tone = work.voiceEndPending ? "amber" : stateTone(work.state);
    const expiry = work.state === "connecting" ? work.voiceConnectDeadline : work.offerExpiresAt || work.expiresAt;
    const date = expiry && new Date(expiry);
    const deadline = find("work-deadline");
    deadline.hidden = (work.state !== "offered" && work.state !== "connecting") || !date || Number.isNaN(date.getTime());
    if (!deadline.hidden) {
      const label = work.state === "connecting" ? "Connect by " : "Offer expires at ";
      deadline.textContent = label + new Intl.DateTimeFormat(undefined, { timeStyle: "medium" }).format(date);
    }
  }
  renderAgentDispositions(work, data.dispositions ?? []);
  renderWorkActions(work);
  setAgentChatWork(work);
  setAgentSMSWork(work);
  updateAgentControls();
}

function renderAgentVoice(work, previousWork) {
  if (voiceAnswerAttempt && (voiceAnswerAttempt.account !== session || voiceAnswerAttempt.payload.id !== work?.id ||
      (work.state !== "connecting" && (work.state !== "offered" || voiceAnswerAttempt.payload.revision !== work.revision)))) {
    voiceAnswerAttempt = null;
  }
  if (voiceEndAttempt && (voiceEndAttempt.account !== session || voiceEndAttempt.payload.id !== work?.id ||
      work.state !== "active" || work.voiceEndPending || voiceEndAttempt.payload.revision !== work.revision)) {
    if (voiceEndAttempt.uncertain && find("notice").textContent === voiceEndUncertainMessage) notice();
    voiceEndAttempt = null;
  }
  const stationCode = work?.state === "connecting" && voiceAnswerAttempt?.confirmed ? voiceAnswerAttempt.payload.stationCode : "";
  const codeElement = find("work-voice-station-code");
  const codeHadFocus = document.activeElement === codeElement;
  if (codeElement.textContent !== stationCode) codeElement.textContent = stationCode;
  find("work-voice-pairing").hidden = !stationCode;
  if (!stationCode && codeHadFocus) find("work-title").focus();

  const status = find("work-voice-status");
  let message = status.textContent;
  if (work?.channel === "voice") {
    const offered = work.voiceCanAnswer ? "Answer the offer to use the local SIP station." : "Audio is unavailable in this fixture.";
    let connecting = "Use the station code from the tab that answered the offer.";
    if (stationCode) connecting = "Answer at the local SIP station using this code.";
    else if (voiceAnswerAttempt?.uncertain) connecting = "Confirm your answer to retrieve this tab’s station code.";
    let active = "Connected to the caller at the local SIP station.";
    if (work.voiceEndPending) active = "Waiting for the switch to confirm the call has ended.";
    else if (voiceEndAttempt?.uncertain) active = "End call status is uncertain. Retry the same request.";
    message = {
      offered: voiceAnswerAttempt?.uncertain ? "Answer status is uncertain. Retry the same answer." : offered,
      connecting,
      active,
      wrap_up: "Complete wrap-up to take new work.",
    }[work.state] ?? "";
  } else if (previousWork?.channel === "voice" && previousWork.state !== "wrap_up") {
    message = previousWork.state === "offered" ? "The local voice offer is no longer available." : "The local voice call is no longer available.";
  } else if (work || previousWork?.state === "wrap_up") {
    message = "";
  }
  if (status.textContent !== message) status.textContent = message;
}

function renderWorkActions(work) {
  const key = work ? [work.id, work.state, work.revision, Boolean(voiceAnswerAttempt?.uncertain), Boolean(voiceEndAttempt?.uncertain)].join("/") : "empty";
  if (agentActionKey === key) return;
  agentActionKey = key;
  const actions = find("work-actions");
  const hadFocus = actions.contains(document.activeElement);
  actions.replaceChildren();
  const buttons = work ? {
    offered: work.channel === "voice"
      ? (work.voiceCanAnswer ? [["answer-voice", voiceAnswerAttempt?.uncertain ? "Retry answer" : "Answer call"]] : [])
      : [["accept", "Accept"], ["decline", "Decline"]],
    connecting: voiceAnswerAttempt?.uncertain ? [["answer-voice", "Retry answer"]] : [],
    active: work.channel === "voice"
      ? (work.voiceEndPending ? [] : [["end-voice", voiceEndAttempt?.uncertain ? "Retry end call" : "End call"]])
      : [["wrap", "Start wrap-up"]],
    wrap_up: [["complete", "Complete interaction"]],
  }[work.state] ?? [] : [["next", "Get next interaction"]];
  for (const [action, label] of buttons) {
    const button = document.createElement("button");
    button.type = "button";
    button.dataset.action = action;
    button.textContent = label;
    if (action === "decline") button.className = "secondary";
    button.addEventListener("click", () => {
      const input = work ? { id: work.id, revision: work.revision } : {};
      if (action === "answer-voice") void answerVoice(input, button);
      else if (action === "end-voice") void endVoice(input, button);
      else void changeAgent(action, input, button);
    });
    actions.append(button);
  }
  if (hadFocus) find("work-title").focus();
}

function markAgentStale() {
  agentFresh = false;
  maskAgentSMS();
  find("agent-freshness").textContent = "Data may be stale. Refresh to recover.";
  updateAgentControls();
  updateAgentChatControls();
}

function maskAgentSMS() {
  if (agentSMS) {
    window.clearTimeout(agentSMS.expires);
    agentSMS.generation += 1;
    agentSMS.available = false;
    agentSMS.replies = [];
    agentSMS.replyKey = "";
  }
  find("agent-sms").hidden = true;
  find("agent-sms-sender").textContent = "";
  find("agent-sms-text").textContent = "";
  find("agent-sms-history").hidden = true;
  find("agent-sms-replies").replaceChildren();
  find("agent-sms-status").textContent = "";
  find("agent-sms-reply-form").elements.text.value = "";
  updateAgentSMSControls();
}

function clearAgentSMS() {
  maskAgentSMS();
  agentSMS = null;
}

function setAgentSMSWork(work) {
  if (!work || work.state !== "active" || work.channel === "voice") {
    clearAgentSMS();
    return;
  }
  if (agentSMS?.id !== work.id) {
    clearAgentSMS();
    agentSMS = {
      id: work.id, revision: work.revision, loading: false, expires: 0, generation: 0,
      available: false, canReply: false, draft: "", attempt: null, status: "", replies: [], replyKey: "",
    };
  }
  agentSMS.revision = work.revision;
  if (!agentFresh || document.hidden) {
    maskAgentSMS();
    return;
  }
  void refreshAgentSMS(agentSMS);
}

function updateAgentSMSControls() {
  const form = find("agent-sms-reply-form");
  const button = form.querySelector("button[type=submit]");
  form.hidden = !agentSMS?.available || !agentSMS.canReply;
  form.elements.text.readOnly = busy || Boolean(agentSMS?.attempt);
  button.disabled = busy || !agentSMS?.available || !agentFresh;
  button.textContent = agentSMS?.attempt ? "Retry same local reply" : "Send local reply";
}

const smsReplyLabels = new Map([
  ["queued", "Queued for local fixture"],
  ["received", "Received by local fixture"],
  ["blocked", "Blocked"],
]);

function showAgentSMSReplies(current, replies) {
  current.replies = replies;
  const key = replies.map((reply) => reply.id + ":" + reply.status).join("/");
  if (key === current.replyKey) return;
  current.replyKey = key;
  find("agent-sms-history").hidden = replies.length === 0;
  find("agent-sms-replies").replaceChildren(...replies.map((reply) => {
    const row = document.createElement("li");
    row.className = "chat-message";
    row.dataset.own = "true";
    const state = document.createElement("span");
    state.className = "state";
    state.dataset.tone = reply.status === "received" ? "green" : reply.status === "blocked" ? "amber" : "default";
    state.textContent = smsReplyLabels.get(reply.status) || "Status unavailable";
    const text = document.createElement("p");
    text.textContent = reply.text;
    row.append(state, text);
    return row;
  }));
}

function showAgentSMSStatus(current) {
  const status = find("agent-sms-status");
  const message = current.status || (current.canReply ? "" : "Replies are unavailable for this interaction.");
  if (status.textContent !== message) status.textContent = message;
}

function confirmAgentSMSReply(current, reply) {
  current.attempt = null;
  current.draft = "";
  current.status = "";
  find("agent-sms-reply-form").elements.text.value = "";
  if (current.available) find("agent-sms-status").textContent = (smsReplyLabels.get(reply.status) || "Reply recorded") + ".";
  updateAgentSMSControls();
}

async function refreshAgentSMS(current) {
  if (current.loading) return;
  current.loading = true;
  const generation = current.generation;
  try {
    const sms = await request("/api/agent/sms/" + encodeURIComponent(current.id), undefined, undefined, 4000);
    if (agentSMS !== current || current.generation !== generation || !agentFresh || document.hidden) return;
    current.available = true;
    current.canReply = sms.canReply === true;
    find("agent-sms-sender").textContent = sms.sender;
    find("agent-sms-text").textContent = sms.text;
    find("agent-sms-reply-form").elements.text.value = current.draft;
    find("agent-sms").hidden = false;
    const replies = sms.replies ?? [];
    showAgentSMSReplies(current, replies);
    const attempt = current.attempt;
    const settled = attempt && replies.find((reply) =>
      reply.requestId === attempt.requestId && reply.revision === attempt.revision && reply.text === attempt.text);
    if (settled) confirmAgentSMSReply(current, settled);
    else showAgentSMSStatus(current);
    updateAgentSMSControls();
    window.clearTimeout(current.expires);
    current.expires = window.setTimeout(() => { if (current === agentSMS) maskAgentSMS(); }, 9000);
  } catch (error) {
    if (current === agentSMS && current.generation === generation) {
      if (error.status === 401 || error.status === 403 || error.status === 404) clearAgentSMS();
      else maskAgentSMS();
    }
  } finally {
    current.loading = false;
  }
}

function setAgentChatWork(work) {
  const id = work?.state === "active" && work.channel !== "voice" ? work.id : null;
  if (id !== agentChat?.id) {
    agentChat = id ? { id, view: null, attempt: null, loading: false, generation: 0, key: "", stale: false } : null;
    find("agent-chat").hidden = true;
    find("agent-chat-messages").replaceChildren();
    find("agent-chat-form").reset();
    find("agent-chat-status").textContent = "";
  }
  if (agentChat) void refreshAgentChat(agentChat);
  updateAgentChatControls();
}

function chatAgentPath(chat) {
  return "/api/agent/chat/" + encodeURIComponent(chat.id);
}

function updateAgentChatControls() {
  if (!agentChat?.view) return;
  const form = find("agent-chat-form");
  form.elements.text.readOnly = busy || Boolean(agentChat.attempt);
  const button = form.querySelector("button[type=submit]");
  button.textContent = agentChat.attempt ? "Retry same reply" : "Send reply";
  button.disabled = busy || ((!agentFresh || agentChat.stale) && !agentChat.attempt);
}

function showAgentChat(chat, data) {
  if (chat !== agentChat) return;
  chat.view = data;
  chat.stale = false;
  find("agent-chat").hidden = false;
  if (!chat.attempt) find("agent-chat-status").textContent = "";
  const messages = data?.messages ?? [];
  const key = messages.map((message) => message.id).join("/");
  if (chat.key !== key) {
    const list = find("agent-chat-messages");
    const followsLatest = list.scrollHeight - list.scrollTop - list.clientHeight < 36;
    if (chat.key && key.startsWith(chat.key + "/")) {
      list.append(...messages.slice(list.childElementCount).map(agentChatMessage));
    } else {
      list.replaceChildren(...messages.map(agentChatMessage));
    }
    chat.key = key;
    if (followsLatest) list.scrollTop = list.scrollHeight;
  }
  updateAgentChatControls();
}

function agentChatMessage(message) {
  const entry = document.createElement("li");
  entry.className = "chat-message";
  entry.dataset.own = String(message.author === "agent");
  const header = document.createElement("header");
  const author = document.createElement("strong");
  author.textContent = message.author === "agent" ? "Agent" : message.author === "system" ? "System" : "Visitor";
  header.append(author);
  const date = new Date(message.createdAt);
  if (!Number.isNaN(date.getTime())) {
    const time = document.createElement("time");
    time.dateTime = message.createdAt;
    time.textContent = historyTime.format(date);
    header.append(time);
  }
  const body = document.createElement("p");
  body.textContent = message.text;
  entry.append(header, body);
  return entry;
}

async function refreshAgentChat(chat) {
  if (chat.loading) return;
  chat.loading = true;
  const generation = chat.generation;
  try {
    const view = await request(chatAgentPath(chat));
    if (chat.generation === generation) showAgentChat(chat, view);
  } catch (error) {
    if (chat !== agentChat || chat.generation !== generation) return;
    if (error.status === 401 || error.status === 403 || error.status === 404) {
      chat.view = null;
      chat.key = "";
      chat.attempt = null;
      find("agent-chat").hidden = true;
      find("agent-chat-messages").replaceChildren();
      find("agent-chat-form").reset();
    } else if (chat.view) {
      chat.stale = true;
      if (!chat.attempt) find("agent-chat-status").textContent = "Chat may be stale. Refresh to check for messages.";
    }
  } finally {
    chat.loading = false;
    updateAgentChatControls();
  }
}

async function refreshAgent() {
  try {
    renderAgent(await request("/api/agent"));
  } catch (error) {
    markAgentStale();
    throw error;
  }
}

function answerVoice(work, control) {
  const answerHadFocus = document.activeElement === control;
  return operation(async () => {
    const current = agentSnapshot?.work;
    if (!agentFresh || !current?.voiceCanAnswer || current.id !== work.id || current.revision !== work.revision) return;
    const retrying = voiceAnswerAttempt?.uncertain && voiceAnswerAttempt.payload.id === current.id;
    if (current.state !== "offered" && !(current.state === "connecting" && retrying)) return;
    if (!voiceAnswerAttempt) {
      const stationCode = Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) => byte.toString(16).padStart(2, "0")).join("");
      voiceAnswerAttempt = { account: session, payload: { ...work, stationCode }, uncertain: false, confirmed: false };
    }
    try {
      const snapshot = await request("/api/agent/voice/answer", voiceAnswerAttempt.payload);
      if (typeof snapshot?.available !== "boolean" || !Object.hasOwn(snapshot, "work")) {
        throw new RequestError(0, "Could not confirm the answer.");
      }
      voiceAnswerAttempt.uncertain = false;
      voiceAnswerAttempt.confirmed = true;
      renderAgent(snapshot);
      if (answerHadFocus && document.activeElement === document.body) {
        const target = find("work-voice-pairing").hidden ? find("work-title") : find("work-voice-station-code");
        target.focus();
      }
    } catch (error) {
      const uncertain = error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500;
      if (uncertain) {
        voiceAnswerAttempt.uncertain = true;
        renderAgentVoice(current, current);
        renderWorkActions(current);
        if (answerHadFocus && document.activeElement === document.body) find("work-title").focus();
        throw new RequestError(error.status, "Could not confirm the answer. Retry to keep the same station code.");
      }
      voiceAnswerAttempt = null;
      if (error.status === 404 || error.status === 409) await refreshAgent().catch(() => {});
      throw error;
    }
  }, control);
}

function endVoice(work, control) {
  const endHadFocus = document.activeElement === control;
  return operation(async () => {
    const current = agentSnapshot?.work;
    if (!agentFresh || current?.channel !== "voice" || current.state !== "active" || current.voiceEndPending ||
        current.id !== work.id || current.revision !== work.revision) return;
    if (!voiceEndAttempt) {
      const payload = { ...work, requestId: crypto.randomUUID() };
      voiceEndAttempt = { account: session, payload, uncertain: false };
    }
    const attempt = voiceEndAttempt;
    try {
      const snapshot = await request("/api/agent/voice/end", attempt.payload);
      if (typeof snapshot?.available !== "boolean" || !Object.hasOwn(snapshot, "work")) {
        throw new RequestError(0, "Could not confirm the end call request.");
      }
      voiceEndAttempt = null;
      renderAgent(snapshot);
    } catch (error) {
      const uncertain = error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500;
      if (uncertain) {
        attempt.uncertain = true;
        renderAgentVoice(current, current);
        renderWorkActions(current);
        throw new RequestError(error.status, voiceEndUncertainMessage);
      }
      voiceEndAttempt = null;
      if (error.status === 404 || error.status === 409) await refreshAgent().catch(() => {});
      throw error;
    } finally {
      if (endHadFocus && document.activeElement === document.body) find("work-title").focus();
    }
  }, control);
}

function changeAgent(action, input, control) {
  if (action === "complete") return completeInteraction(input, control);
  const nextHadFocus = action === "next" && control === document.activeElement;
  return operation(async () => {
    if (action === "wrap") clearAgentSMS();
    updateAgentControls();
    try {
      const snapshot = await request("/api/agent/" + action, input);
      renderAgent(snapshot);
      if (nextHadFocus && snapshot.work?.channel === "voice" && document.activeElement === document.body) {
        find("work-title").focus();
      }
      if (action === "next" && !snapshot.work) notice("There is no eligible interaction waiting.");
    } catch (error) {
      if (error.status === 409 || (error.status === 404 && (action === "accept" || action === "decline"))) {
        await refreshAgent().catch(() => {});
      }
      if (error.status === 0) markAgentStale();
      throw error;
    }
  }, control);
}

function completeInteraction(work, control) {
  return operation(async () => {
    if (completionAttempt && completionAttempt.account !== session) {
      completionAttempt = null;
      updateAgentControls();
      return;
    }
    if (!completionAttempt) {
      const current = agentSnapshot?.work;
      if (!agentFresh || dispositionChoiceRequired || !current || current.state !== "wrap_up" || current.id !== work?.id ||
          current.revision !== work.revision) return;
      const dispositionId = find("work-disposition").value;
      const payload = { id: work.id, revision: work.revision, requestId: crypto.randomUUID() };
      if (dispositionId) payload.dispositionId = dispositionId;
      completionAttempt = { account: session, payload: Object.freeze(payload), uncertain: false };
    }
    const attempt = completionAttempt;
    attempt.uncertain = false;
    updateAgentControls();
    try {
      const snapshot = await request("/api/agent/complete", attempt.payload);
      if (typeof snapshot?.available !== "boolean" || !Object.hasOwn(snapshot, "work")) {
        throw new RequestError(0, "Could not confirm the completion. Retry using the same request.");
      }
      completionAttempt = null;
      renderAgent(snapshot);
      notice("Interaction completed.");
    } catch (error) {
      const uncertain = error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500;
      attempt.uncertain = uncertain;
      if (!uncertain) completionAttempt = null;
      if (error.status === 404 || error.status === 409) await refreshAgent().catch(() => {});
      if (error.status === 403) markAgentStale();
      throw error;
    }
  }, control);
}

async function openTenant(account, moveFocus) {
  if (!Object.hasOwn(roleLabels, account?.role)) {
    throw new RequestError(403, "This account has no workspace available in the local environment.");
  }
  session = account;
  find("tenant-label").textContent = session.tenantName || session.tenantSlug;
  find("account-label").textContent = session.displayName || session.email;
  find("workspace-name").textContent = roleLabels[session.role] + " Workspace";
  if (session.role === "admin") {
    navigation(Object.entries(adminSections).map(([key, [label]]) => [key, label, () => {
      adminSection(key, true);
      if (key === "history") void operation(refreshHistory, find("admin-refresh"));
      if (key === "workflows") void operation(refreshWorkflows, find("admin-refresh"));
      if (key === "operations") void operation(refreshOperations, find("admin-refresh"));
      if (key === "local-sms") void operation(refreshSMS, find("admin-refresh"));
      if (key === "dispositions") void operation(refreshDispositions, find("admin-refresh"));
    }]));
    adminSection("agents");
    show("admin", moveFocus);
    await refreshAdmin();
    return;
  }
  if (session.role === "supervisor") {
    navigation([["queues", "Live queues"]]);
    show("supervisor", moveFocus);
    clearSupervisor("Loading queue activity.");
    await refreshSupervisor();
    return;
  }
  if (session.role === "reporting") {
    navigation([["report", "Routing report"]]);
    resetReport();
    show("reporting", moveFocus);
    await runReport();
    return;
  }
  if (session.role === "quality") {
    navigation(Object.entries(qualityPages).map(([key, [label]]) => [key, label, () => {
      showQualityPage(key, true);
      void operation(refreshQuality, find("quality-refresh"));
    }]));
    showQualityPage("reviews");
    show("quality", moveFocus);
    await refreshQuality();
    return;
  }
  navigation([["work", "My work"]]);
  show("agent", moveFocus);
  find("availability-status").textContent = "Checking";
  find("work-state").hidden = true;
  find("work-detail").hidden = true;
  find("work-empty").hidden = false;
  find("work-empty").textContent = "Checking for assigned work.";
  await refreshAgent();
}

bindForm("operator-login", async (data, form) => {
  form.reset();
  const tenants = await request("/api/tenants", undefined, data.token.trim());
  operatorToken = data.token.trim();
  tenantRows(tenants);
  find("tenant-label").textContent = "Provider console";
  find("account-label").textContent = "Platform operator";
  navigation([["tenants", "Tenants"]]);
  show("system", true);
});

bindForm("tenant-login", async (data, form) => {
  form.elements.password.value = "";
  await request("/api/login", { ...data, tenant: data.tenant.trim(), email: data.email.trim() });
  form.reset();
  await openTenant(await request("/api/session"), true);
});

bindForm("provision", async (data, form) => {
  await request("/api/tenants", data, operatorToken);
  form.reset();
  await refreshOperator();
  notice("Tenant and first administrator created.");
});

function bindAdminMutation(id, path, message) {
  bindForm(id, async (data, form) => {
    await request("/api/admin/" + path, data);
    form.reset();
    await refreshAdmin();
    notice(message);
  });
}

bindAdminMutation("create-agent", "agents", "Agent created.");
bindAdminMutation("create-queue", "queues", "Queue created.");
bindAdminMutation("assign-agent", "members", "Agent assigned to the queue.");
bindAdminMutation("create-interaction", "interactions", "Interaction queued.");

bindForm("disposition-form", async ({ id, label }, form) => {
  await request("/api/admin/dispositions", { id: id.trim(), label: label.trim() });
  form.reset();
  await refreshDispositions();
  notice("Disposition created.");
});

find("disposition-group-form").addEventListener("change", updateDispositionMemberControls);
bindForm("disposition-group-form", async ({ name }, form) => {
  const memberIds = new FormData(form).getAll("memberId");
  if (!memberIds.length) return;
  await request("/api/admin/disposition-groups", { name: name.trim(), memberIds });
  form.reset();
  await refreshDispositions();
  notice("Disposition group created.");
});

find("disposition-queue-form").elements.queueId.addEventListener("change", () => void loadDispositionAssignment());
find("disposition-queue-reload").addEventListener("click", () => void loadDispositionAssignment());
find("disposition-queue-group-options").addEventListener("change", () => {
  if (!dispositionAssignment) return;
  const form = find("disposition-queue-form");
  dispositionAssignment.draft = new Set(new FormData(form).getAll("groupId"));
});

bindForm("disposition-queue-form", async ({ queueId }, form) => {
  const assignment = dispositionAssignment;
  if (!assignment || assignment.queueId !== queueId || assignment.conflict || assignment.incomplete) return;
  const groupIds = new FormData(form).getAll("groupId");
  const expectedGroupIds = [...assignment.groupIds];
  assignment.draft = new Set(groupIds);
  assignment.saving = true;
  assignment.message = "";
  find("disposition-queue-status").textContent = "Saving queue groups.";
  updateDispositionAssignmentControls();
  try {
    const data = await request(dispositionAssignmentPath(queueId), { expectedGroupIds, groupIds });
    if (assignment !== dispositionAssignment) return;
    assignment.groupIds = assignmentGroupIds(data);
    assignment.draft = new Set(assignment.groupIds);
    assignment.message = assignment.groupIds.length ? "Queue groups saved." : "Queue now offers all codes.";
  } catch (error) {
    if (assignment === dispositionAssignment) {
      if (error.status === 0 || error.status === 408 || error.status >= 500) {
        assignment.conflict = true;
        assignment.message = "Could not confirm the save. Reload queue groups before saving again.";
      } else if (error.status === 409) {
        assignment.conflict = true;
      }
    }
    throw error;
  } finally {
    if (assignment === dispositionAssignment) {
      assignment.saving = false;
      renderDispositionAssignment();
    }
  }
});

find("sms-binding-form").addEventListener("input", clearSMSSigningKey);
bindForm("sms-binding-form", async (data, form) => {
  const result = await request("/api/admin/sms/bindings", {
    queueId: data.queueId, account: data.account.trim(), destination: data.destination.trim(),
    allowReplies: data.allowReplies === "on",
  });
  smsBindings = [...smsBindings.filter((item) => item.id !== result.binding.id), result.binding];
  form.reset();
  renderSMSBindings();
  if (session?.role !== "admin" || adminPage !== "local-sms") return;
  find("sms-fixture-path").value = result.path;
  find("sms-signing-key").value = result.signingKey;
  find("sms-key-fields").hidden = false;
  find("sms-signing-details").hidden = false;
  find("sms-fixture-path").focus();
  notice("Local SMS binding created.");
});

find("sms-copy-key").addEventListener("click", async () => {
  const input = find("sms-signing-key");
  try {
    await navigator.clipboard.writeText(input.value);
    input.value = "";
    find("sms-key-fields").hidden = true;
    if (!find("sms-signing-details").hidden) find("sms-fixture-path").focus();
    notice("Signing key copied.");
  } catch {
    if (!input.value) return;
    input.focus();
    input.select();
    notice("Signing key selected. Use your browser’s copy command.");
  }
});

find("agent-sms-reply-form").elements.text.addEventListener("input", (event) => {
  if (!agentSMS?.available) return;
  agentSMS.draft = event.currentTarget.value;
  agentSMS.status = "";
  showAgentSMSStatus(agentSMS);
});

bindForm("agent-sms-reply-form", async (data) => {
  const current = agentSMS;
  if (!agentFresh || !current?.available || !current.canReply) return;
  if (!current.attempt) {
    current.draft = data.text;
    const text = current.draft.trim();
    if (!text) {
      current.status = "Enter a reply before sending.";
      showAgentSMSStatus(current);
      return;
    }
    current.attempt = { requestId: crypto.randomUUID(), revision: current.revision, text };
  }
  current.generation += 1;
  current.status = "Queuing local reply.";
  showAgentSMSStatus(current);
  updateAgentSMSControls();
  try {
    const endpoint = "/api/agent/sms/" + encodeURIComponent(current.id) + "/replies";
    const reply = await request(endpoint, current.attempt);
    if (current !== agentSMS) return;
    if (current.available) showAgentSMSReplies(current, [...current.replies.filter((item) => item.requestId !== reply.requestId), reply]);
    confirmAgentSMSReply(current, reply);
  } catch (error) {
    if (current !== agentSMS) return;
    if (error.status === 401 || error.status === 403 || error.status === 404) {
      clearAgentSMS();
    } else {
      const uncertain = error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500;
      if (!uncertain) current.attempt = null;
      current.status = uncertain
        ? "The reply may have been queued. Retry the same local reply to confirm."
        : "The local reply was refused. Your draft is still in the form.";
      if (current.available) showAgentSMSStatus(current);
    }
    throw error;
  }
});

bindForm("operations-user-form", async (data, form) => {
  await request("/api/admin/operations/users", data);
  form.reset();
  await refreshOperations();
  notice("Operations account created.");
});

find("operations-scope-form").elements.supervisorId.addEventListener("change", renderOperationsScope);
bindForm("operations-scope-form", async ({ supervisorId }, form) => {
  const queueIds = new FormData(form).getAll("queueId");
  await request("/api/admin/operations/scopes", { supervisorId, queueIds });
  await refreshOperations();
  notice(queueIds.length ? "Queue access saved." : "Queue access removed.");
});

bindForm("report-form", runReport);
find("report-form").addEventListener("change", () => {
  find("report-data").hidden = true;
  find("report-status").textContent = "Run the report to apply these dates.";
});

find("quality-evidence-form").elements.interactionId.addEventListener("change", clearQualityEvidence);
bindForm("quality-evidence-form", async ({ interactionId }) => openQualityEvidence(interactionId));

find("quality-rubric-form").elements.scorecardId.addEventListener("change", selectQualityRubric);
find("quality-rubric-form").elements.version.addEventListener("change", invalidateQualityRubric);
bindForm("quality-rubric-form", async ({ scorecardId, version }) => {
  invalidateQualityRubric();
  const interactionId = quality.evidence?.interactionId;
  if (!interactionId) return;
  const card = quality.cards.find((item) => item.id === scorecardId);
  const revision = await request(scorecardVersionPath(scorecardId, version));
  if (interactionId !== quality.evidence?.interactionId) return;
  quality.rubric = { scorecardId, revision };
  find("quality-rubric-title").textContent = (card?.name || "Scorecard") + " · version " + revision.number;
  find("quality-grade-questions").replaceChildren(...revision.questions.map(gradeQuestion));
  find("quality-grade-form").hidden = false;
});

bindForm("quality-grade-form", async (data) => {
  const evidence = quality.evidence;
  const rubric = quality.rubric;
  if (!evidence || !rubric) return;
  const answers = Object.fromEntries(rubric.revision.questions.map((question) => [question.id, data[question.id] === "yes"]));
  try {
    const result = await request(evidencePath(evidence.interactionId) + "/evaluate", {
      scorecardId: rubric.scorecardId, version: rubric.revision.number, answers,
    });
    if (quality.evidence === evidence) {
      showQualityEvaluation(result, rubric.revision);
      showCompletedChats({ items: quality.items.map((item) => item.interactionId === evidence.interactionId
        ? { ...item, graded: true } : item) });
    }
    notice("Evaluation submitted.");
  } catch (error) {
    clearQualityEvidence();
    find("quality-review-status").textContent = "Open the transcript again to review the current evaluation.";
    throw error;
  }
});

bindForm("quality-library-form", async ({ scorecardId }) => {
  const card = quality.cards.find((item) => item.id === scorecardId);
  if (card) editScorecard(card, true);
});

find("quality-new").addEventListener("click", () => { if (!busy) editScorecard(null, true); });
find("quality-add-question").addEventListener("click", () => {
  const questions = find("quality-edit-questions");
  if (busy || questions.childElementCount >= questionLimit) return;
  const question = newQualityQuestion(null);
  questions.append(question);
  updateQualityControls();
  question.querySelector("input").focus();
});

bindForm("quality-editor-form", async ({ name }) => {
  const questions = [...find("quality-edit-questions").children].map((row) => ({
    id: row.dataset.questionId,
    text: row.querySelector("[name=questionText]").value.trim(),
    weight: Number(row.querySelector("[name=questionWeight]").value),
  }));
  const edited = quality.card;
  const title = name.trim();
  let id = edited?.id;
  if (edited) {
    await request(qualityPath + "/scorecards/" + encodeURIComponent(edited.id) + "/versions", { expectedHead: edited.head, questions });
  } else {
    const created = await request(qualityPath + "/scorecards", { name: title, questions });
    id = created?.id;
  }
  showQualityCards(await request(qualityPath + "/scorecards"));
  const saved = quality.cards.find((card) => id ? card.id === id : card.name === title);
  if (saved) {
    find("quality-library-form").elements.scorecardId.value = saved.id;
    editScorecard(saved, true);
  }
  notice(edited ? "New scorecard version saved." : "Scorecard created.");
});

bindForm("quality-version-form", async ({ number }) => {
  if (!quality.card) return;
  const revision = await request(scorecardVersionPath(quality.card.id, number));
  find("quality-version-title").textContent = "Version " + revision.number + " questions";
  find("quality-version-questions").replaceChildren(...revision.questions.map((question) => {
    const row = document.createElement("li");
    row.textContent = question.text + " · " + question.weight + (question.weight === 1 ? " point" : " points");
    return row;
  }));
  find("quality-version-view").hidden = false;
});

bindForm("create-chat-invite", async ({ queueId }) => {
  const invitation = await request("/api/admin/chat/invites", { queueId });
  const link = new URL("/chat", location.origin);
  link.hash = "invite=" + encodeURIComponent(invitation.token);
  find("chat-invite-link").value = link.href;
  const expiry = new Date(invitation.expiresAt);
  find("chat-invite-expiry").textContent = Number.isNaN(expiry.getTime()) ? "" : "Expires " + historyTime.format(expiry);
  find("chat-invite").hidden = false;
  find("chat-invite-link").focus();
  notice("Single-use invitation created.");
});

find("chat-invite-copy").addEventListener("click", async () => {
  const input = find("chat-invite-link");
  try {
    await navigator.clipboard.writeText(input.value);
    notice("Visitor link copied.");
  } catch {
    input.focus();
    input.select();
    notice("Visitor link selected. Use your browser’s copy command.");
  }
});

bindForm("agent-chat-form", async (data, form) => {
  const chat = agentChat;
  if (!chat?.view || ((!agentFresh || chat.stale) && !chat.attempt)) return;
  const text = data.text.trim();
  if (!chat.attempt && !text) {
    notice("Enter a reply before sending.", true);
    return;
  }
  chat.attempt ??= { messageId: crypto.randomUUID(), text };
  chat.generation += 1;
  updateAgentChatControls();
  const status = find("agent-chat-status");
  status.textContent = "Sending reply.";
  try {
    const response = await request(chatAgentPath(chat) + "/messages", chat.attempt);
    if (chat !== agentChat) return;
    chat.attempt = null;
    form.reset();
    showAgentChat(chat, response);
    status.textContent = "Reply sent.";
  } catch (error) {
    if (chat !== agentChat) return;
    if (error.status >= 400 && error.status < 500 && error.status !== 408 && error.status !== 429) chat.attempt = null;
    if (error.status === 401 || error.status === 403 || error.status === 404) {
      find("agent-chat").hidden = true;
      chat.view = null;
      chat.key = "";
      find("agent-chat-messages").replaceChildren();
      form.reset();
    }
    status.textContent = chat.attempt ? "The reply may have been received. Retry the same reply to confirm." : "";
    throw error;
  }
});

bindForm("open-workflow", async (data) => {
  if (graphIsDirty() && !window.confirm("Open the selected workflow and discard the current unsaved edits?")) return;
  displayWorkflow(await request(workflowPath + "/" + encodeURIComponent(data.id)), true);
});

bindForm("create-workflow", async (data, form) => {
  if (graphIsDirty() && !window.confirm("Create a workflow and discard the current unsaved edits?")) return;
  const detail = await request(workflowPath, { name: data.name.trim(), graph: initialGraph(data.context) });
  form.reset();
  displayWorkflow(detail, true);
  const select = find("open-workflow").elements.id;
  if (![...select.options].some((option) => option.value === detail.id)) {
    select.append(new Option(detail.name + " · " + contextLabel(detail.channel + "/" + detail.role), detail.id));
  }
  select.value = detail.id;
  find("workflow-list-status").textContent = "";
  notice("Workflow created.");
});

bindForm("open-workflow-revision", async (data) => {
  const revision = await request(selectedWorkflowPath() + "/revisions/" + encodeURIComponent(data.revision));
  const timestamp = new Date(revision.createdAt);
  const recorded = Number.isNaN(timestamp.getTime()) ? "" : " · " + historyTime.format(timestamp);
  find("workflow-revision-meta").textContent = workflowRevisionTitle(revision) + recorded + " · " + revision.digest;
  find("workflow-revision-graph").textContent = revision.graphText;
  find("workflow-revision-detail").hidden = false;
  find("workflow-revision-graph").focus();
});

bindForm("workflow-run-form", ({ variables }) => submitWorkflowRun(variables));
find("workflow-run-refresh").addEventListener("click", (event) => {
  void operation(refreshWorkflowRuns, event.currentTarget);
});

find("workflow-catalog-context").addEventListener("change", showCatalogContext);
find("workflow-graph").addEventListener("input", () => {
  clearWorkflowResult();
  find("workflow-editor-status").textContent = graphIsDirty() ? "Unsaved changes." : "";
  updateWorkflowControls();
});

const previewLabels = new Map([
  ["completed", "Preview completed."],
  ["runtime_required", "Preview stopped at a node that requires live execution."],
  ["invalid_graph", "The graph has validation issues."],
  ["invalid_input", "The preview input has validation issues."],
  ["evaluation_error", "Preview stopped when a node failed."],
  ["step_limit", "Preview stopped at the step limit."],
  ["canceled", "Preview was stopped before it finished."],
  ["revision_mismatch", "The workflow changed. Review the current draft before previewing again."],
]);

for (const [id, action] of [
  ["workflow-save", async () => {
    const data = await workflowRequest(selectedWorkflowPath() + "/save", { expectedHead: workflow.head }, { graph: graphInput() });
    displayWorkflow(data);
    notice("Draft saved.");
  }],
  ["workflow-preview", async () => {
    const graph = graphInput();
    const variables = find("workflow-variables").value;
    parseObject(variables, "Preview variables");
    const result = await workflowRequest(workflowPath + "/preview", {}, { graph, variables });
    const message = previewLabels.get(result.status) || "Preview finished.";
    showWorkflowResult(message, result.issues, result.trace);
  }],
  ["workflow-publish", async () => {
    if (graphIsDirty()) return;
    const data = await request(selectedWorkflowPath() + "/publish", { expectedHead: workflow.head, expectedActive: workflow.active ?? 0 });
    displayWorkflow(data);
    notice("Published local revision " + (data.publication?.number ?? data.active) + ".");
  }],
  ["workflow-reload", async () => {
    if (graphIsDirty() && !window.confirm("Reload the saved draft and discard the current unsaved edits?")) return;
    displayWorkflow(await request(selectedWorkflowPath()), true);
    notice("Saved draft loaded.");
  }],
]) {
  const button = find(id);
  button.addEventListener("click", () => void operation(() => workflowAction(action), button));
}

for (const [id, action] of [
  ["system-refresh", refreshOperator],
  ["admin-refresh", refreshCurrentAdmin],
  ["agent-refresh", refreshAgent],
  ["supervisor-refresh", refreshSupervisor],
  ["quality-refresh", refreshQuality],
]) {
  const button = find(id);
  button.addEventListener("click", () => void operation(action, button));
}

find("signout").addEventListener("click", () => void operation(async () => {
  if (!operatorMode) await request("/api/logout", {});
  welcome(true);
  notice("Signed out.");
}, find("signout")));

find("toggle-availability").addEventListener("click", (event) => {
  if (agentSnapshot && agentFresh) {
    void changeAgent("availability", { available: !agentSnapshot.available }, event.currentTarget);
  }
});

find("work-completion-retry").addEventListener("click", (event) => {
  if (completionAttempt?.uncertain) void completeInteraction(null, event.currentTarget);
});

find("work-disposition").addEventListener("change", (event) => {
  if (!dispositionChoiceRequired || completionAttempt || event.currentTarget.value === dispositionChoicePlaceholder) return;
  dispositionChoiceRequired = false;
  const prompt = [...event.currentTarget.options].find((option) => option.value === dispositionChoicePlaceholder);
  prompt?.remove();
  renderAgentDispositions(agentSnapshot?.work, agentSnapshot?.dispositions ?? []);
  updateAgentControls();
});

async function pollAgent() {
  if (document.hidden || busy || polling || session?.role !== "agent") return;
  const startingVersion = version;
  polling = true;
  try {
    const data = await request("/api/agent");
    if (startingVersion === version) renderAgent(data);
  } catch (error) {
    if (startingVersion !== version) return;
    if (error.status === 401) {
      welcome(true);
      notice("Your access has ended. Sign in again.", true);
    } else {
      markAgentStale();
    }
  } finally {
    polling = false;
  }
}

welcome();
if (!operatorMode) {
  void operation(async () => {
    try {
      await openTenant(await request("/api/session"), false);
    } catch (error) {
      if (error.status !== 401 || session) throw error;
    }
  });
  window.setInterval(() => void pollAgent(), 5000);
  window.setInterval(() => void pollSupervisor(), 5000);
  document.addEventListener("visibilitychange", () => {
    void pollAgent();
    if (document.hidden) maskAgentSMS();
    if (document.hidden && session?.role === "supervisor") {
      supervisorRequest += 1;
      clearSupervisor("Refresh to load current queue activity.");
    } else {
      void pollSupervisor();
    }
  });
  window.addEventListener("pagehide", () => {
    clearSMSSigningKey();
    clearAgentSMS();
  });
}
