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
  operations: ["Operations", "Manage Supervisor, Reporting and Quality accounts and queue access."],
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
  transferred: "Transferred",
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
  ["interaction.voice_transferred", "Call transferred to another queue"],
  ["interaction.voice_transfer_arrived", "Transferred call entered the queue"],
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
let callbackReservation = null;
let callbackReserveAttempt = null;
let callbackCancelAttempt = null;
let callbackBrowserAttempt = null;
let callbackBrowserExpiry = null;
let completionAttempt = null;
let voiceAnswerAttempt = null;
let voiceEndAttempt = null;
let voiceHoldAttempt = null;
let browserMute = null;
let voiceTransferAttempt = null;
let voiceTransferChoice = null;
let voiceTransfer = null;
let voiceTransferPoll = null;
let viewedVoiceWork = null;
let agentPollQueued = false;
let browserVoice = null;
let browserVoiceIssue = null;
let browserRecovery = null;
const voiceEndUncertainMessage = "Could not confirm the end call request. Retry the same request.";
const voiceHoldUncertainMessage = "Could not confirm the hold request. Retry the same request.";
const voiceHoldStates = new Set(["active", "holding", "held", "resuming"]);
let dispositionChoiceRequired = false;
let dispositionDirectory = { codes: [], groups: [], queues: [] };
let dispositionAssignment = null;
let dispositionAssignmentRead = 0;
let busy = false;
let version = 0;
let polling = false;
let agentChat = null;
let agentSMS = null;
let agentVoicemail = null;
let smsBindings = [];
let smsQueues = [];
let operations = null;
let voicemailGrants = null;
let supervisorRequest = 0;
let supervisorPolling = false;
let reportRequest = 0;
const callbackLifecycle = {
  supervisor: { request: 0, range: null },
  reporting: { request: 0, range: null },
};
let quality = null;
let qualityVoicemails = [];
let qualityVoicemailReview = null;
let qualityVoicemailRead = 0;
let qualityVoicemailPolling = false;
let adminPage = "agents";
let workflowCatalog = null;
let workflow = null;
let savedGraphText = "";
const pendingWorkflowRuns = new Map();
let workflowRuns = [];
let workflowRunRead = 0;
let workflowVoiceRunRead = 0;
let activeWorkflowSynthetic = null;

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
  for (const role of Object.keys(callbackLifecycle)) {
    if (page !== role) resetCallbackLifecycle(role);
  }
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
  stopBrowserRecovery();
  stopBrowserVoice();
  stopCallbackBrowser();
  clearTimeout(callbackBrowserExpiry);
  callbackBrowserExpiry = null;
  browserVoiceIssue = null;
  operatorToken = "";
  session = null;
  agentSnapshot = null;
  callbackReservation = null;
  callbackReserveAttempt = null;
  callbackCancelAttempt = null;
  voiceAnswerAttempt = null;
  voiceEndAttempt = null;
  voiceHoldAttempt = null;
  browserMute = null;
  voiceTransferAttempt = null;
  voiceTransferChoice = null;
  voiceTransfer = null;
  clearTimeout(voiceTransferPoll);
  voiceTransferPoll = null;
  find("work-voice-transfer").hidden = true;
  find("work-voice-transfer-queue").textContent = "";
  find("work-voice-transfer-result").textContent = "";
  viewedVoiceWork = null;
  agentPollQueued = false;
  find("work-voice-status").textContent = "";
  find("work-voice-mic-status").textContent = "";
  find("work-voice-pairing").hidden = true;
  find("work-voice-station-code").textContent = "";
  agentFresh = false;
  agentActionKey = "";
  completionAttempt = null;
  renderAgentDispositions(null, []);
  updateCompletionControls();
  setAgentChatWork(null);
  clearAgentSMS();
  renderAgentVoicemail(null);
  version += 1;
  find("work-actions").replaceChildren();
  renderAgentCallback();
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
  voicemailGrants = null;
  find("admin-voicemail-grants").reset();
  updateVoicemailGrantControls();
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
    updateVoicemailGrantControls();
    if (agentPollQueued && !polling) {
      agentPollQueued = false;
      void pollAgent();
    }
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
  const grant = find("admin-voicemail-grants");
  fillSelect(grant.elements.reviewerId, people.filter((person) => person.role === "quality"), name, "a reviewer");
  fillSelect(grant.elements.queueId, data.queues ?? [], (queue) => queue.name, "a queue");
  updateVoicemailGrantControls();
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
  voicemailGrants = null;
  updateVoicemailGrantControls();
  try {
    const { grants } = await request("/api/admin/voicemail/quality-queues");
    voicemailGrants = Array.isArray(grants) ? grants : null;
  } catch (error) {
    if (error.status === 401) throw error;
  }
  updateVoicemailGrantControls();
}

function voicemailGrantExists(reviewerId, queueId) {
  return voicemailGrants?.some((grant) => grant.reviewerId === reviewerId && grant.queueId === queueId);
}

function updateVoicemailGrantControls() {
  const form = find("admin-voicemail-grants");
  const reviewer = form.elements.reviewerId.value;
  const queue = form.elements.queueId.value;
  const canEdit = Array.isArray(voicemailGrants) && reviewer && queue && session?.role === "admin";
  const granted = canEdit && voicemailGrantExists(reviewer, queue);
  const button = form.querySelector("button[type=submit]");
  button.disabled = busy || !canEdit;
  button.textContent = granted ? "Revoke access" : "Grant access";
  find("admin-voicemail-grants-status").textContent = voicemailGrants === null && operations
    ? "Voicemail review access is unavailable. Refresh to try again."
    : !canEdit ? "Choose a reviewer and a queue."
    : granted ? "This reviewer can access completed voicemail in the selected queue."
    : "This reviewer has no voicemail access in the selected queue.";
}

function duration(value) {
  if (typeof value !== "number" || !Number.isFinite(value)) return "Unavailable";
  const total = Math.max(0, Math.round(value * 10) / 10);
  const minutes = Math.floor(total / 60);
  const seconds = Math.round((total - minutes * 60) * 10) / 10;
  return (minutes ? minutes + " min " : "") + seconds + " sec";
}

function clearCallbackLifecycleMetrics(panel, message = "") {
  panel.querySelector("[data-callback-metrics]").hidden = true;
  for (const element of panel.querySelectorAll("[data-callback-value], [data-callback-window], [data-callback-freshness]")) {
    element.textContent = "";
  }
  panel.querySelector("[data-callback-status]").textContent = message;
}

function resetCallbackLifecycle(role, keepQueue = false) {
  const state = callbackLifecycle[role];
  state.request += 1;
  state.range = null;
  const panel = find(`${role}-callback-lifecycle`);
  const select = find(`${role}-callback-queue`);
  clearCallbackLifecycleMetrics(panel);
  panel.hidden = true;
  select.disabled = true;
  if (!keepQueue) select.replaceChildren();
}

function currentCallbackLifecycleRead(role, account, requested) {
  return session === account && account?.role === role && !document.hidden && callbackLifecycle[role].request === requested;
}

function renderCallbackLifecycle(panel, data, range) {
  const from = new Date(data?.from);
  const to = new Date(data?.to);
  const asOf = new Date(data?.asOf);
  const values = {
    waiting: data?.current?.waiting,
    deferredNow: data?.current?.deferred,
    deferred: data?.window?.deferred,
    resumed: data?.window?.resumed,
    verifiedPickups: data?.window?.verifiedPickups,
    verifiedCompletions: data?.window?.verifiedCompletions,
  };
  if (typeof data?.queue?.name !== "string" || !data.queue.name || typeof data.asOf !== "string" ||
      !Number.isFinite(asOf.getTime()) || from.getTime() !== Date.parse(range.from) || to.getTime() !== Date.parse(range.to) ||
      Object.values(values).some(value => !Number.isSafeInteger(value) || value < 0)) {
    throw new RequestError(0, "Callback activity is unavailable.");
  }
  const count = new Intl.NumberFormat();
  for (const [field, value] of Object.entries(values)) {
    panel.querySelector(`[data-callback-value="${field}"]`).textContent = count.format(value);
  }
  panel.querySelector("[data-callback-window]").textContent = utcTime.format(from) + " inclusive to " + utcTime.format(to) + " exclusive";
  panel.querySelector("[data-callback-freshness]").textContent = "Snapshot at " + utcTime.format(asOf) + ".";
  panel.querySelector("[data-callback-status]").textContent = "";
  panel.querySelector("[data-callback-metrics]").hidden = false;
}

function callbackLifecycleUnavailable(role, panel, error) {
  if (error.status === 401) {
    welcome(true);
    notice("Your access has ended. Sign in again.", true);
    return;
  }
  const unavailable = error.status === 403 || error.status === 404;
  clearCallbackLifecycleMetrics(panel, unavailable ? "This queue is no longer available." : "Callback activity is unavailable. Refresh to try again.");
  if (unavailable) {
    const select = find(`${role}-callback-queue`);
    select.options[select.selectedIndex]?.remove();
    select.value = "";
    select.disabled = select.options.length <= 1;
  }
}

async function loadCallbackLifecycleQueue(role, account, requested, range, queueId) {
  const panel = find(`${role}-callback-lifecycle`);
  const query = new URLSearchParams({ queueId, ...range });
  try {
    const data = await request(`/api/${role}/callbacks?${query}`, undefined, undefined, 4000);
    if (currentCallbackLifecycleRead(role, account, requested)) renderCallbackLifecycle(panel, data, range);
  } catch (error) {
    if (currentCallbackLifecycleRead(role, account, requested)) callbackLifecycleUnavailable(role, panel, error);
  }
}

async function refreshCallbackLifecycle(role, enabled, range) {
  if (!enabled || session?.role !== role) {
    resetCallbackLifecycle(role);
    return;
  }
  const account = session;
  const state = callbackLifecycle[role];
  const requested = ++state.request;
  const panel = find(`${role}-callback-lifecycle`);
  const select = find(`${role}-callback-queue`);
  state.range = range;
  panel.hidden = false;
  if (select.disabled) panel.querySelector("[data-callback-status]").textContent = "Loading queues.";
  try {
    const { queues } = await request(`/api/${role}/callback-queues`, undefined, undefined, 4000) ?? {};
    if (!currentCallbackLifecycleRead(role, account, requested)) return;
    if (!Array.isArray(queues) || queues.some(queue => typeof queue?.id !== "string" || !queue.id || typeof queue.name !== "string" || !queue.name)) {
      throw new RequestError(0, "Could not load callback queues.");
    }
    const selected = select.value;
    const hadQueues = select.options.length > 1;
    const previous = Array.from(select.options).slice(1);
    if (previous.length !== queues.length || !select.options.length || queues.some((queue, index) =>
      queue.id !== previous[index]?.value || queue.name !== previous[index]?.textContent)) {
      fillSelect(select, queues, queue => queue.name, "a queue");
    }
    if (!selected && !hadQueues && queues.length === 1) select.value = queues[0].id;
    select.disabled = queues.length === 0;
    if (!select.value) {
      clearCallbackLifecycleMetrics(panel, selected ? "This queue is no longer available." :
        queues.length ? "Choose a queue to view callbacks." : "No callback queues are available.");
      return;
    }
    if (select.value !== selected) clearCallbackLifecycleMetrics(panel, "Loading callbacks.");
    await loadCallbackLifecycleQueue(role, account, requested, range, select.value);
  } catch (error) {
    if (!currentCallbackLifecycleRead(role, account, requested)) return;
    select.replaceChildren();
    select.disabled = true;
    callbackLifecycleUnavailable(role, panel, error);
  }
}

function clearSupervisor(message) {
  resetCallbackLifecycle("supervisor");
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
    queue.transferArrivals24h ?? "—", queue.transferOuts24h ?? "—",
    queue.voicemailWaiting ?? "—", queue.voicemailHandling ?? "—",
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
    if (supervisorRequest !== requested || account !== session || document.hidden) return;
    renderSupervisor(data);
    const to = Date.parse(data?.asOf);
    if (data?.callbackLifecycle === true && Number.isFinite(to) && data.queues?.length) {
      await refreshCallbackLifecycle("supervisor", true, { from: new Date(to - dayMillis).toISOString(), to: new Date(to).toISOString() });
    } else {
      resetCallbackLifecycle("supervisor");
    }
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
  reportRequest += 1;
  resetCallbackLifecycle("reporting");
  const instant = new Date();
  const today = Date.UTC(instant.getUTCFullYear(), instant.getUTCMonth(), instant.getUTCDate());
  const form = find("report-form");
  form.elements.from.value = new Date(today - 6 * dayMillis).toISOString().slice(0, 10);
  form.elements.to.value = new Date(today + dayMillis).toISOString().slice(0, 10);
  find("report-data").hidden = true;
  for (const id of ["report-status", "report-entered", "report-completed", "report-abandoned", "report-voice-timeout",
    "report-voice-interrupted", "report-queue-visits", "report-transfer-arrivals", "report-transfer-outs", "report-window", "report-freshness",
    "report-live-voice-pickups", "report-voicemail-entered", "report-voicemail-accepted", "report-voicemail-completed"]) {
    find(id).textContent = "";
  }
  find("report-duration-rows").replaceChildren();
  find("report-queue-rows").replaceChildren();
  find("report-queues-limit").hidden = true;
}

function renderReport(data) {
  const formatter = new Intl.NumberFormat();
  find("report-entered").textContent = formatter.format(data.entered);
  find("report-completed").textContent = formatter.format(data.completed);
  find("report-abandoned").textContent = Number.isFinite(data.abandoned) ? formatter.format(data.abandoned) : "Unavailable";
  find("report-voice-timeout").textContent = formatter.format(data.voiceTimedOut);
  find("report-voice-interrupted").textContent = formatter.format(data.voiceInterrupted);
  for (const [id, value] of [
    ["report-queue-visits", data.queueVisits],
    ["report-transfer-arrivals", data.transferArrivals],
    ["report-transfer-outs", data.transferOuts],
    ["report-live-voice-pickups", data.liveVoicePickups],
    ["report-voicemail-entered", data.voicemailEntered],
    ["report-voicemail-accepted", data.voicemailAccepted],
    ["report-voicemail-completed", data.voicemailCompleted],
  ]) {
    find(id).textContent = Number.isFinite(value) ? formatter.format(value) : "Unavailable";
  }
  find("report-window").textContent =
    utcTime.format(new Date(data.from)) + " inclusive to " + utcTime.format(new Date(data.to)) + " exclusive";
  setRows("report-duration-rows", [
    ["Queue wait to pickup", data.wait],
    ["Elapsed handling", data.handling],
    ["Wrap-up", data.wrapUp],
  ], ([name, metric]) => [name, duration(metric.averageSeconds), formatter.format(metric.measured)], "No duration data is available.");
  const measure = (metric) => duration(metric.averageSeconds) + " (" + formatter.format(metric.measured) + ")";
  setRows("report-queue-rows", data.queues ?? [], (queue) => [
    queue.name, formatter.format(queue.visits), formatter.format(queue.transferArrivals), formatter.format(queue.transferOuts),
    formatter.format(queue.pickups), measure(queue.wait), measure(queue.handling), measure(queue.wrapUp),
  ], "No queue activity in this window.");
  find("report-queues-limit").hidden = !data.queuesTruncated;
  const latest = data.latestReceivedAt
    ? " Latest event received " + utcTime.format(new Date(data.latestReceivedAt)) + "."
    : " No routing events have reached reporting.";
  find("report-freshness").textContent = "Report run " + utcTime.format(new Date(data.asOf)) + "." + latest;
  find("report-status").textContent = "Report loaded.";
  find("report-data").hidden = false;
}

async function runReport() {
  const requested = ++reportRequest;
  const account = session;
  resetCallbackLifecycle("reporting", true);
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
    if (requested !== reportRequest || account !== session || fromDay !== form.elements.from.value || toDay !== form.elements.to.value) return;
    renderReport(data);
    await refreshCallbackLifecycle("reporting", data?.callbackLifecycle === true, { from, to });
  } catch (error) {
    if (requested !== reportRequest || account !== session) return;
    find("report-status").textContent = "The report could not load. Run the report to try again.";
    throw error;
  }
}

const qualityPath = "/api/quality";
const questionLimit = 50;
const qualityPages = {
  reviews: ["Chat reviews", "Review completed web chats and record an evaluation."],
  voicemails: ["Voicemail reviews", "Listen to completed recordings from the queues you can review."],
  scorecards: ["Scorecards", "Create weighted scorecards and review their saved versions."],
};

function resetQuality() {
  quality = { page: "reviews", items: [], cards: [], evidence: null, card: null, rubric: null };
  resetQualityVoicemails();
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
  if (page !== "voicemails") resetQualityVoicemails();
  if (focus) find("quality-title").focus();
}

function updateQualityControls() {
  for (const id of ["quality-evidence-form", "quality-rubric-form", "quality-library-form", "quality-voicemail-form"]) {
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
  if (page === "voicemails") {
    await refreshQualityVoicemails();
    return;
  }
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

function unloadVoicemailAudio(audio) {
  if (!audio.hasAttribute("src")) return;
  audio.pause();
  audio.removeAttribute("src");
  audio.load();
}

function clearQualityVoicemailReview() {
  clearTimeout(qualityVoicemailReview?.timer);
  qualityVoicemailReview = null;
  const audio = find("quality-voicemail-audio");
  const hadFocus = document.activeElement === audio;
  unloadVoicemailAudio(audio);
  find("quality-voicemail-evidence").hidden = true;
  find("quality-voicemail-meta").textContent = "";
  if (hadFocus && !document.hidden && session?.role === "quality" && quality?.page === "voicemails") {
    find("quality-voicemail-form").elements.interactionId.focus();
  }
}

function resetQualityVoicemails() {
  qualityVoicemailRead += 1;
  qualityVoicemails = [];
  clearQualityVoicemailReview();
  find("quality-voicemail-form").reset();
  find("quality-voicemail-form").elements.interactionId.replaceChildren();
  find("quality-voicemail-status").textContent = "";
}

async function refreshQualityVoicemails(background = false) {
  if (session?.role !== "quality" || quality?.page !== "voicemails" || document.hidden) return;
  const account = session;
  const reading = ++qualityVoicemailRead;
  const currentRead = () => reading === qualityVoicemailRead && session === account &&
    quality?.page === "voicemails" && !document.hidden;
  const status = find("quality-voicemail-status");
  if (!background) status.textContent = "Loading completed voicemails.";
  try {
    const data = await request("/api/quality/voicemails", undefined, undefined, 2500);
    if (!currentRead()) return;
    const items = (data.items ?? []).filter((item) => typeof item.id === "string" &&
      Number.isFinite(Date.parse(item.recordedAt)) && Date.parse(item.expiresAt) > Date.now());
    const sameItems = items.length === qualityVoicemails.length && items.every((item, index) => {
      const prior = qualityVoicemails[index];
      return item.id === prior.id && item.queueId === prior.queueId && item.queueName === prior.queueName &&
        item.recordedAt === prior.recordedAt && item.expiresAt === prior.expiresAt;
    });
    qualityVoicemails = items;
    if (!sameItems) fillSelect(find("quality-voicemail-form").elements.interactionId, items, (item) =>
      historyTime.format(new Date(item.recordedAt)) + " · " + (item.queueName || item.queueId) + " · " + item.id, "a completed voicemail");
    if (qualityVoicemailReview && !items.some((item) => item.id === qualityVoicemailReview.id &&
        item.expiresAt === qualityVoicemailReview.expiresAt && item.queueId === qualityVoicemailReview.queueId)) {
      clearQualityVoicemailReview();
    }
    const message = items.length ? "" : "No completed voicemails are available.";
    if (status.textContent !== message) status.textContent = message;
    updateQualityControls();
  } catch (error) {
    if (!currentRead()) return;
    resetQualityVoicemails();
    updateQualityControls();
    status.textContent = "Voicemail access could not be confirmed. Refresh to try again.";
    if (!background || error.status === 401) throw error;
  }
}

async function pollQualityVoicemails() {
  if (busy || qualityVoicemailPolling || document.hidden || session?.role !== "quality" || quality?.page !== "voicemails") return;
  qualityVoicemailPolling = true;
  try {
    await refreshQualityVoicemails(true);
  } catch (error) {
    if (error.status === 401) {
      welcome(true);
      notice("Your access has ended. Sign in again.", true);
    }
  } finally {
    qualityVoicemailPolling = false;
  }
}

function openQualityVoicemail(id) {
  const item = qualityVoicemails.find((candidate) => candidate.id === id);
  if (!item || session?.role !== "quality" || quality?.page !== "voicemails" || document.hidden) return;
  const remaining = Date.parse(item.expiresAt) - Date.now();
  if (!(remaining > 0)) return;
  clearQualityVoicemailReview();
  const review = { id: item.id, queueId: item.queueId, expiresAt: item.expiresAt };
  qualityVoicemailReview = review;
  function expireReview() {
    if (qualityVoicemailReview !== review) return;
    const remaining = Date.parse(review.expiresAt) - Date.now();
    if (remaining > 0) {
      review.timer = setTimeout(expireReview, Math.min(remaining, 2147483647));
    } else {
      clearQualityVoicemailReview();
      find("quality-voicemail-status").textContent = "This recording has expired.";
      void pollQualityVoicemails();
    }
  }
  expireReview();
  if (qualityVoicemailReview !== review) return;
  const audio = find("quality-voicemail-audio");
  audio.src = "/api/quality/voicemail/" + encodeURIComponent(id) + "/audio";
  find("quality-voicemail-meta").textContent = "Recorded " + historyTime.format(new Date(item.recordedAt)) +
    " · Expires " + historyTime.format(new Date(item.expiresAt));
  find("quality-voicemail-evidence").hidden = false;
  audio.focus();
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
  activeWorkflowSynthetic = null;
  resetWorkflowRunPanel();
  resetWorkflowVoiceRuns();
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
  const standardVoice = workflow?.channel === "voice" && workflow.role === "standard";
  const canPublish = !busy && workflow && !dirty && workflow.head !== workflow.active;
  find("workflow-publish").disabled = !canPublish || workflowHasVoiceEffects(savedGraphText) !== false;
  const voicePublish = find("workflow-publish-voice");
  voicePublish.hidden = !standardVoice;
  voicePublish.disabled = !standardVoice || !canPublish;
  const run = find("workflow-run-form");
  const pending = workflow && pendingWorkflowRuns.get(workflow.id);
  const runnable = Boolean(pending) || Boolean(workflow?.active && activeWorkflowSynthetic === true);
  run.elements.variables.readOnly = busy || Boolean(pending) || !runnable;
  const runButton = run.querySelector("button[type=submit]");
  runButton.disabled = busy || !runnable;
  runButton.textContent = pending ? "Retry same run" : "Run published revision";
  const pinned = pending?.expectedActive ?? workflow?.active;
  find("workflow-run-pin").textContent = !pinned ? "Publish a local revision to run it." :
    runnable ? "Synthetic runs use published revision " + pinned + "." :
    activeWorkflowSynthetic === false ? "Published revision " + pinned + " requires live voice execution." :
    activeWorkflowSynthetic === "unavailable" ? "Could not check the published revision. Reload the saved draft to try again." :
    "Checking the published revision.";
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
    if (node.kind === "enqueue" && node.previewAvailable && (!context || context === "voice/standard")) {
      rules.push("Standard voice preview plans Enqueue with a fixed queueId");
    }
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

function workflowHasVoiceEffects(graphText) {
  try {
    return JSON.parse(graphText).nodes.some((node) => node.kind === "audio" || node.kind === "menu");
  } catch {
    return null;
  }
}

async function checkActiveWorkflowGraph(data) {
  try {
    const revision = data.active === data.revision.number ? data.revision :
      await request(workflowPath + "/" + encodeURIComponent(data.id) + "/revisions/" + data.active);
    if (workflow?.id !== data.id || workflow.active !== data.active) return;
    const asyncVoice = workflowHasVoiceEffects(revision.graphText);
    activeWorkflowSynthetic = asyncVoice === null ? null : !asyncVoice;
    updateWorkflowControls();
  } catch {
    if (workflow?.id !== data.id || workflow.active !== data.active) return;
    activeWorkflowSynthetic = "unavailable";
    updateWorkflowControls();
  }
}

function displayWorkflow(data, focus = false) {
  const changed = workflow?.id !== data.id;
  const changedPublication = changed || workflow?.active !== data.active || activeWorkflowSynthetic === null || activeWorkflowSynthetic === "unavailable";
  workflow = data;
  savedGraphText = data.revision.graphText;
  find("workflow-detail").hidden = false;
  find("workflow-name").textContent = data.name;
  const context = data.channel + "/" + data.role;
  if (changedPublication) {
    activeWorkflowSynthetic = null;
    if (data.active) void checkActiveWorkflowGraph(data);
  }
  find("workflow-voice-runs").hidden = context !== "voice/standard";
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
    resetWorkflowVoiceRuns();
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
  ["enqueue_planned", "Enqueue planned"],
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

function workflowTraceLines(trace) {
  return resultLines(trace, (visit) => {
    const kind = workflowCatalog?.nodes.find((node) => node.kind === visit.kind)?.name || visit.kind;
    return kind + " · " + visit.nodeId + (visit.exit ? " → " + visit.exit : "");
  });
}

function showWorkflowRun(run, focus = false) {
  const state = workflowRunLabels.get(run.status) || "Finished";
  const time = historyTime.format(new Date(run.createdAt));
  find("workflow-run-result").hidden = false;
  const destination = run.enqueueQueueId ? " · Queue " + run.enqueueQueueId : "";
  find("workflow-run-result-meta").textContent = state + destination + " · revision " + run.revision + " · " + time;
  find("workflow-run-result-digest").textContent = "Graph digest " + run.digest;
  find("workflow-run-trace").replaceChildren(...workflowTraceLines(run.trace));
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

const workflowVoiceLabels = new Map([
  ["running", "Waiting for switch"],
  ["enqueued", "Enqueued"],
  ["voicemail_ready", "Voicemail queued"],
  ["callback_queued", "Callback queued"],
  ["declined", "Declined"],
  ["disconnected", "Disconnected"],
  ["disconnect_requested", "Disconnect requested"],
  ["effect_pending", "Waiting for switch"],
  ["voice_effect_pending", "Waiting for switch"],
  ["interrupted", "Interrupted"],
  ["expired", "Expired"],
  ["queue_unavailable", "Queue unavailable"],
  ["evaluation_error", "Evaluation error"],
]);

function resetWorkflowVoiceRuns() {
  workflowVoiceRunRead += 1;
  find("workflow-voice-run-history-status").textContent = "Refresh to load pinned call runs.";
  find("workflow-voice-run-history").hidden = true;
  find("workflow-voice-run-rows").replaceChildren();
  find("workflow-voice-run-result").hidden = true;
  find("workflow-voice-run-result-meta").textContent = "";
  find("workflow-voice-run-result-digest").textContent = "";
  find("workflow-voice-run-trace").replaceChildren();
}

async function refreshWorkflowVoiceRuns() {
  if (workflow?.channel !== "voice" || workflow.role !== "standard") return;
  const id = workflow.id;
  const requested = ++workflowVoiceRunRead;
  const status = find("workflow-voice-run-history-status");
  status.textContent = "Loading live voice runs.";
  try {
    const data = await request(selectedWorkflowPath() + "/voice-runs");
    if (workflow?.id !== id || requested !== workflowVoiceRunRead) return;
    const runs = data.runs ?? [];
    find("workflow-voice-run-result").hidden = true;
    setRows("workflow-voice-run-rows", runs, (run) => {
      const time = historyTime.format(new Date(run.createdAt));
      const outcome = workflowVoiceLabels.get(run.status) || "Outcome recorded";
      const button = document.createElement("button");
      button.type = "button";
      button.className = "secondary";
      button.textContent = "View trace";
      button.setAttribute("aria-label", "View live voice trace for revision " + run.revision + ", started at " + time);
      button.addEventListener("click", () => {
        if (workflow?.id !== id || requested !== workflowVoiceRunRead) return;
        find("workflow-voice-run-result").hidden = false;
        find("workflow-voice-run-result-meta").textContent = outcome + " · revision " + run.revision + " · call " + run.callId;
        find("workflow-voice-run-result-digest").textContent = "Graph digest " + run.digest;
        find("workflow-voice-run-trace").replaceChildren(...workflowTraceLines(run.trace));
        find("workflow-voice-run-result-title").focus();
      });
      return [time, run.revision, outcome, button];
    }, "No live voice runs have been saved.");
    find("workflow-voice-run-history").hidden = !runs.length;
    status.textContent = runs.length ? "Showing " + runs.length + " recent voice " + (runs.length === 1 ? "run." : "runs.") :
      "No live voice runs have been saved.";
  } catch (error) {
    if (workflow?.id !== id || requested !== workflowVoiceRunRead) return;
    status.textContent = "Could not load live voice runs. Refresh to try again.";
    find("workflow-voice-run-history").hidden = true;
    find("workflow-voice-run-result").hidden = true;
    throw error;
  }
}

async function submitWorkflowRun(input) {
  if (!workflow) return;
  const id = workflow.id;
  let pending = pendingWorkflowRuns.get(id);
  if (!pending) {
    if (!workflow.active || activeWorkflowSynthetic !== true) return;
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
  find("work-voice-transfer-confirm").disabled = disabled;
  find("work-voice-transfer-cancel").disabled = busy;
  find("work-disposition").disabled = disabled || Boolean(completionAttempt);
  updateCompletionControls();
  renderAgentCallback();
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

function agentSnapshotPath() {
  const view = viewedVoiceWork;
  return view && !view.withdrawal && view.until > performance.now()
    ? "/api/agent?voiceId=" + encodeURIComponent(view.id)
    : "/api/agent";
}

function updateViewedVoiceWork(work, withdrawal) {
  if (work) {
    if (work.channel !== "voice" || (work.state !== "offered" && work.state !== "connecting")) {
      viewedVoiceWork = null;
      return;
    }
    if (viewedVoiceWork?.id === work.id) {
      viewedVoiceWork.revision = Math.max(viewedVoiceWork.revision, work.revision);
      viewedVoiceWork.until = performance.now() + 30000;
    } else {
      viewedVoiceWork = { id: work.id, revision: work.revision, until: performance.now() + 30000, withdrawal: null };
    }
    return;
  }
  const view = viewedVoiceWork;
  if (view && !view.withdrawal && view.until > performance.now() && withdrawal?.interactionId === view.id &&
      Number.isSafeInteger(withdrawal.revision) && withdrawal.revision > view.revision) {
    view.withdrawal = withdrawal;
  }
}

function voiceTransferPending(work) {
  return work?.state === "active" && voiceTransfer?.id === work.id && voiceTransfer.state === "pending";
}

function voiceHoldFor(work, snapshot = agentSnapshot) {
  const hold = snapshot?.voiceHold;
  if (work?.state === "active" && work.channel === "voice" && snapshot?.work?.id === work.id &&
      snapshot.work.revision === work.revision && voiceHoldStates.has(hold?.state)) return hold;
  return null;
}

function voiceHoldBlocksRecovery(work) {
  const hold = voiceHoldFor(work);
  return Boolean(hold && hold.state !== "active");
}

function syncVoiceHold(data) {
  if (!voiceHoldAttempt) return;
  const work = data.work;
  const hold = voiceHoldFor(work, data);
  if (!hold || voiceHoldAttempt.account !== session || voiceHoldAttempt.payload.id !== work.id ||
      voiceHoldAttempt.payload.revision !== work.revision || work.voiceEndPending ||
      hold.requestId === voiceHoldAttempt.payload.requestId ||
      hold.state === (voiceHoldAttempt.payload.held ? "held" : "active") ||
      hold.state === "holding" || hold.state === "resuming") {
    if (voiceHoldAttempt.uncertain && find("notice").textContent === voiceHoldUncertainMessage) notice();
    voiceHoldAttempt = null;
  }
}

function browserVoiceMuted(work) {
  return Boolean(browserMute && browserMute.account === session && browserMute.id === work?.id);
}

function syncBrowserMute(work) {
  if (work?.state !== "active" || work.voiceMediaMode !== "browser" || work.voiceEndPending || !browserVoiceMuted(work)) {
    browserMute = null;
  }
  const status = find("work-voice-mic-status");
  const message = browserVoiceMuted(work) ? "Microphone muted." : "";
  if (status.textContent !== message) status.textContent = message;
}

function voiceTransferResult(result, id) {
  return result?.id === id && typeof result.requestId === "string" &&
    ["pending", "transferred", "interrupted"].includes(result.state) &&
    (result.state !== "transferred" || (typeof result.queueName === "string" && result.queueName.trim() !== ""));
}

function renderVoiceTransferChoice() {
  find("work-voice-transfer").hidden = !voiceTransferChoice;
  find("work-voice-transfer-queue").textContent = voiceTransferChoice?.queue.name ?? "";
}

function syncVoiceTransfer(data, previousWork) {
  const work = data.work;
  const result = data.voiceTransfer;
  const id = voiceTransferAttempt?.id ?? (voiceTransfer?.state === "pending" ? voiceTransfer.id : work?.id);
  if (id && voiceTransferResult(result, id) &&
      (!voiceTransferAttempt || result.requestId === voiceTransferAttempt.payload.requestId) &&
      !(voiceTransfer?.id === id && voiceTransfer.state !== "pending" && result.state === "pending")) {
    voiceTransfer = result;
    voiceTransferAttempt = null;
  } else if (voiceTransfer && voiceTransfer.state !== "pending" && work && work.id !== previousWork?.id &&
      work.id !== voiceTransfer.id) {
    voiceTransfer = null;
  }
  const hold = voiceHoldFor(work, data);
  if (voiceTransferChoice && (voiceTransferChoice.id !== work?.id || voiceTransferChoice.revision !== work.revision ||
      work.state !== "active" || !data.voiceCanTransfer || voiceTransferPending(work) || (hold && hold.state !== "active"))) {
    const panel = find("work-voice-transfer");
    const hadFocus = panel.contains(document.activeElement);
    voiceTransferChoice = null;
    renderVoiceTransferChoice();
    if (hadFocus) find("work-title").focus();
  }
  if (voiceTransferAttempt && work && (work.id !== voiceTransferAttempt.id || work.state !== "active" ||
      work.revision !== voiceTransferAttempt.payload.revision || work.voiceEndPending)) voiceTransferAttempt = null;
  const status = find("work-voice-transfer-result");
  const message = voiceTransfer?.state === "transferred" ? "Transferred to " + voiceTransfer.queueName + "." :
    voiceTransfer?.state === "interrupted" ? "The transfer could not be completed." : "";
  if (status.textContent !== message) status.textContent = message;
}

function scheduleVoiceStatusPoll() {
  clearTimeout(voiceTransferPoll);
  voiceTransferPoll = null;
  const hold = voiceHoldFor(agentSnapshot?.work);
  if (!document.hidden && (voiceTransfer?.state === "pending" || voiceTransferAttempt?.uncertain || voiceHoldAttempt?.uncertain ||
      hold?.state === "holding" || hold?.state === "resuming")) {
    voiceTransferPoll = setTimeout(() => {
      voiceTransferPoll = null;
      void pollAgent(true);
    }, 900);
  }
}

function typedCallbackOffer() {
  const offer = agentSnapshot?.callbackOffer;
  return offer?.channel === "callback" && offer.state === "callback_offered" ? offer : null;
}

function callbackResult(result, allowConnected = false) {
  return typeof result?.attemptId === "string" && typeof result.interactionId === "string" &&
    Number.isFinite(Date.parse(result.deadline)) && (["reserved", "cancelled", "expired", "withdrawn"].includes(result.state) ||
      (allowConnected && result.state === "connected" && result.browser?.active === true));
}

function syncAgentCallback(data) {
  if (Object.hasOwn(data, "callbackReservation")) {
    if (data.callbackReservation || ["reserved", "connected"].includes(callbackReservation?.state)) callbackReservation = data.callbackReservation;
  } else if (!data.callbackReserved && ["reserved", "connected"].includes(callbackReservation?.state)) {
    callbackReservation = null;
  }
  const reservation = callbackBrowserReservation();
  if (callbackBrowserAttempt && (!ownsCallbackBrowser(callbackBrowserAttempt) ||
      (!callbackBrowserAttempt.active && reservation?.browser.requestId))) {
    stopCallbackBrowser();
  }
  clearTimeout(callbackBrowserExpiry);
  const deadline = reservation?.deadline ?? callbackBrowserAttempt?.deadline;
  callbackBrowserExpiry = deadline ? setTimeout(() => {
    callbackBrowserExpiry = null;
    if (callbackBrowserAttempt && !ownsCallbackBrowser(callbackBrowserAttempt)) stopCallbackBrowser();
    renderAgentCallback();
  }, Math.max(0, Date.parse(deadline) - Date.now() + 1)) : null;
}

function callbackBrowserReservation() {
  const entry = callbackReservation;
  return session?.role === "agent" && entry?.state === "reserved" && !callbackCancelAttempt &&
    Number.isSafeInteger(entry.browser?.revision) && entry.browser.revision > 0 &&
    Date.parse(entry.deadline) > Date.now() ? entry : null;
}

function stopCallbackBrowser() {
  const attempt = callbackBrowserAttempt;
  callbackBrowserAttempt = null;
  if (!attempt) return;
  clearTimeout(attempt.poll);
  clearTimeout(attempt.mediaExpiry);
  attempt.stream?.getTracks().forEach(track => track.stop());
  if (attempt.remoteStream && find("agent-callback-audio").srcObject === attempt.remoteStream) {
    find("agent-callback-audio").srcObject = null;
  }
  attempt.peer?.close();
}

function ownsCallbackBrowser(attempt) {
  if (callbackBrowserAttempt !== attempt || session !== attempt.session || callbackCancelAttempt ||
      callbackBrowserMediaRemaining(attempt) <= 0) return false;
  const entry = callbackReservation;
  if ((entry?.state !== "reserved" && !(entry?.state === "connected" && attempt.active && entry.browser?.active)) ||
      entry.attemptId !== attempt.attemptId ||
      entry.interactionId !== attempt.interactionId || entry.deadline !== attempt.deadline) return false;
  // The exact owner Poll remains the media authority after native claim.
  if (attempt.active && attempt.confirmed && !entry.browser) return true;
  return entry.browser?.revision === attempt.revision &&
    (!entry.browser.requestId || entry.browser.requestId === attempt.requestId);
}

function callbackBrowserClock(value) {
  const parts = typeof value === "string" && /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,6}))?Z$/.exec(value);
  if (!parts) return NaN;
  const milliseconds = Date.parse(value);
  if (!Number.isFinite(milliseconds) || new Date(milliseconds).toISOString().slice(0, 19) !== parts[1]) return NaN;
  return milliseconds * 1000 + Number((parts[2] ?? "").padEnd(6, "0").slice(3));
}

function callbackBrowserMediaRemaining(attempt) {
  return Math.min(Date.parse(attempt.connectedUntil ?? attempt.readyUntil ?? attempt.deadline) - Date.now(),
    (attempt.connectedCutoff ?? attempt.readyCutoff ?? attempt.hardCutoff) - performance.now());
}

function armCallbackBrowserMediaExpiry(attempt) {
  clearTimeout(attempt.mediaExpiry);
  const remaining = callbackBrowserMediaRemaining(attempt);
  if (!(remaining > 0)) {
    closeCallbackBrowserMedia(attempt, "The callback audio authorization ended.");
    return;
  }
  attempt.mediaExpiry = setTimeout(() => {
    if (callbackBrowserAttempt === attempt) armCallbackBrowserMediaExpiry(attempt);
  }, Math.ceil(remaining));
}

function applyCallbackBrowserMediaLease(attempt, result) {
  if (result.readyUntil !== undefined) {
    const readiness = callbackBrowserClock(result.readyUntil);
    if (!attempt.answer || !Number.isFinite(readiness) || readiness > callbackBrowserClock(attempt.deadline) ||
        (attempt.readyUntil && attempt.readyUntil !== result.readyUntil)) {
      throw new Error("The callback audio readiness changed.");
    }
    if (!attempt.readyUntil) {
      const readyRemaining = readiness / 1000 - Date.now();
      if (readyRemaining <= 0) throw new Error("The callback audio readiness expired.");
      attempt.readyUntil = result.readyUntil;
      attempt.readyCutoff = Math.min(attempt.hardCutoff, performance.now() + readyRemaining);
    }
  } else if (attempt.readyUntil) {
    throw new Error("The callback audio readiness is no longer authorized.");
  }
  if (attempt.connectedLeaseId) {
    if (result.connected !== true || result.connectedLeaseId !== attempt.connectedLeaseId || result.connectedUntil !== attempt.connectedUntil) {
      throw new Error("The callback audio connection is no longer authorized.");
    }
  } else if (result.connectedLeaseId !== undefined || result.connectedUntil !== undefined) {
    const until = callbackBrowserClock(result.connectedUntil);
    if (result.connected !== true || !attempt.active || !attempt.readyUntil || !attempt.answer ||
        attempt.peer?.connectionState !== "connected" || !["connected", "completed"].includes(attempt.peer.iceConnectionState) ||
        typeof result.connectedLeaseId !== "string" || !/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(result.connectedLeaseId) ||
        result.connectedLeaseId === "00000000-0000-0000-0000-000000000000" || callbackBrowserMediaRemaining(attempt) <= 0 ||
        !(until > callbackBrowserClock(attempt.readyUntil) && until <= callbackBrowserClock(attempt.deadline))) {
      throw new Error("The callback audio connection changed.");
    }
    attempt.connectedLeaseId = result.connectedLeaseId;
    attempt.connectedUntil = result.connectedUntil;
    attempt.connectedCutoff = Math.min(attempt.hardCutoff, performance.now() + until / 1000 - Date.now());
  }
  if (attempt.readyUntil) armCallbackBrowserMediaExpiry(attempt);
}

function callbackBrowserReceipt(result, scope) {
  return result?.state === "pending" && result.attemptId === scope.attemptId &&
    result.interactionId === scope.interactionId && result.requestId === scope.requestId &&
    result.revision === scope.revision && result.deadline === scope.deadline &&
    Date.parse(result.deadline) > Date.now();
}

function renderAgentCallback() {
  const offer = typedCallbackOffer();
  const reserved = callbackReservation?.state === "reserved";
  const retryingReserve = Boolean(callbackReserveAttempt);
  const retryingCancel = Boolean(callbackCancelAttempt);
  const occupied = agentSnapshot?.callbackReserved;
  const connected = callbackReservation?.state === "connected";
  const current = !agentSnapshot?.work && (offer || reserved || occupied || connected || retryingReserve || retryingCancel);
  const panel = find("agent-callback");
  const reserve = find("agent-callback-reserve");
  const connect = find("agent-callback-connect");
  const end = find("agent-callback-end");
  const cancel = find("agent-callback-cancel");
  const browser = callbackBrowserReservation()?.browser;
  const focus = document.activeElement;
  panel.hidden = !current && (Boolean(agentSnapshot?.work) || !callbackReservation);
  find("work-actions").hidden = Boolean(current);
  find("work-empty").hidden = Boolean(current || agentSnapshot?.work);
  reserve.hidden = !current || retryingCancel || (!retryingReserve && (!offer || reserved || occupied));
  cancel.hidden = !current || (!reserved && !retryingCancel);
  reserve.textContent = retryingReserve ? "Retry reservation" : "Reserve callback";
  reserve.disabled = busy || !agentFresh || (!retryingReserve && !(Date.parse(offer?.offerExpiresAt) > Date.now()));
  cancel.textContent = retryingCancel ? "Retry cancellation" : "Cancel reservation";
  cancel.disabled = busy || !agentFresh;
  connect.hidden = !current || !browser || Boolean(browser.requestId);
  connect.disabled = busy || !agentFresh || Boolean(callbackBrowserAttempt?.inFlight);
  connect.textContent = callbackBrowserAttempt?.payload ? "Retry connection" : "Connect";
  const physicalEnd = connected && callbackReservation.browser?.endSupported && callbackBrowserAttempt?.active;
  const ending = callbackBrowserAttempt?.endRequested;
  end.hidden = !physicalEnd;
  end.disabled = busy || !agentFresh || Boolean(ending || callbackBrowserAttempt?.endInFlight);
  end.textContent = callbackBrowserAttempt?.endRequest && !ending ? "Retry End" : "End call";
  const message = connected ? (ending ? "Ending the callback." : "Callback connected.") : retryingCancel ? "Check the outcome by retrying the same cancellation." :
    retryingReserve ? "Check the outcome by retrying the same reservation." :
      browser?.requestId ? "Connection requested." :
        callbackBrowserAttempt?.inFlight ? "Preparing the connection request." :
          callbackBrowserAttempt?.payload ? "Retry to confirm the connection request." :
            reserved ? "Your callback reservation is held." : occupied ? "A callback reservation is held." :
        offer ? "Reserve this callback to hold it for your session." :
        { cancelled: "Callback reservation cancelled.", expired: "Callback reservation expired.", withdrawn: "Callback reservation withdrawn." }[callbackReservation?.state] ?? "";
  const status = find("agent-callback-status");
  if (status.textContent !== message) status.textContent = message;
  const cutoff = Date.parse(reserved ? callbackReservation.deadline : offer?.offerExpiresAt);
  const deadline = find("agent-callback-deadline");
  deadline.hidden = !current || !Number.isFinite(cutoff);
  if (!deadline.hidden) deadline.textContent = (reserved ? "Reservation expires at " : "Offer expires at ") +
    new Intl.DateTimeFormat(undefined, { timeStyle: "medium" }).format(cutoff);
  if ((focus === reserve && reserve.hidden) || (focus === cancel && cancel.hidden) || (focus === connect && connect.hidden) || (focus === end && end.hidden)) {
    ((!reserve.hidden && !reserve.disabled && reserve) || (!connect.hidden && !connect.disabled && connect) ||
      (!cancel.hidden && !cancel.disabled && cancel) || find("work-title")).focus();
  }
}

async function endPhysicalCallback() {
  const attempt = callbackBrowserAttempt;
  if (!attempt?.active || !agentFresh || busy || attempt.endRequested || attempt.endInFlight ||
      callbackReservation?.state !== "connected" || !callbackReservation.browser?.endSupported || !ownsCallbackBrowser(attempt)) return;
  attempt.endRequest ??= {
    attemptId: attempt.attemptId, interactionId: attempt.interactionId,
    pickupRevision: attempt.revision + 1, requestId: crypto.randomUUID(),
  };
  attempt.endInFlight = true;
  renderAgentCallback();
  try {
    const receipt = await request("/api/agent/voice/callback/end", attempt.endRequest);
    if (callbackBrowserAttempt !== attempt) return;
    const stored = receipt?.outcome === "stored" && receipt.state === "end_requested" &&
      receipt.revision === attempt.endRequest.pickupRevision;
    const replayed = receipt?.outcome === "replayed" && Object.keys(receipt).length === 1;
    if (!stored && !replayed) {
      throw new RequestError(0, "Could not confirm the End request.");
    }
    attempt.endRequested = true;
  } catch (error) {
    if (callbackBrowserAttempt === attempt) notice(error.message || "Could not confirm the End request.", true);
  } finally {
    attempt.endInFlight = false;
    if (callbackBrowserAttempt === attempt) renderAgentCallback();
  }
}

function renderAgent(data) {
  const physicalWrap = data.callbackWrap;
  if (!data.work && data.callbackReserved && physicalWrap?.state === "callback_wrap_up" &&
      typeof physicalWrap.attemptId === "string" && typeof physicalWrap.interactionId === "string" &&
      Number.isSafeInteger(physicalWrap.revision) && Array.isArray(physicalWrap.dispositions)) {
    data = { ...data, work: { id: physicalWrap.interactionId, queueId: physicalWrap.queueId,
      subject: "Callback", state: "wrap_up", channel: "callback", revision: physicalWrap.revision,
      callbackAttemptId: physicalWrap.attemptId }, dispositions: physicalWrap.dispositions };
  }
  const previousWork = agentSnapshot?.work;
  const knownWithdrawal = viewedVoiceWork?.withdrawal;
  if (knownWithdrawal && data.work?.id === knownWithdrawal.interactionId && data.work.revision <= knownWithdrawal.revision) return;
  syncVoiceTransfer(data, previousWork);
  if (voiceTransfer?.state === "transferred" && data.work?.id === voiceTransfer.id) {
    data = { ...data, work: null, dispositions: [] };
  }
  updateViewedVoiceWork(data.work, data.voiceWithdrawal);
  agentSnapshot = data;
  syncAgentCallback(data);
  agentFresh = true;
  syncVoiceHold(data);
  syncBrowserMute(data.work);
  scheduleVoiceStatusPoll();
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
    renderAgentWorkState(work);
  }
  renderAgentDispositions(work, data.dispositions ?? []);
  renderWorkActions(work);
  renderAgentVoicemail(work);
  setAgentChatWork(work);
  setAgentSMSWork(work);
  updateAgentControls();
}

function voiceConnectingDeadline(work) {
  return browserVoice?.id === work.id && browserVoice.setupDeadline || work.voiceConnectDeadline;
}

function voiceConnectingExpired(work) {
  return work?.state === "connecting" && Date.parse(voiceConnectingDeadline(work)) <= Date.now();
}

function renderAgentWorkState(work) {
  const browserCall = work.voiceMediaMode === "browser" && work.state === "active";
  const audible = browserCall && browserVoiceConnected(browserVoice);
  const reconnecting = browserCall && browserVoice?.recovery && !audible;
  const badge = find("work-state");
  const transferring = voiceTransferPending(work);
  const holdState = voiceHoldFor(work)?.state;
  if (transferring) badge.textContent = "Transferring";
  else if (work.voiceEndPending) badge.textContent = "Ending";
  else if (holdState === "holding") badge.textContent = "Holding";
  else if (holdState === "held") badge.textContent = "Held";
  else if (holdState === "resuming") badge.textContent = "Resuming";
  else if (reconnecting) badge.textContent = "Reconnecting audio";
  else if (browserCall && !audible) badge.textContent = "Audio disconnected";
  else if (work.channel === "voice" && work.state === "active") badge.textContent = "Connected";
  else badge.textContent = stateLabels[work.state] || work.state;
  badge.dataset.tone = transferring || work.voiceEndPending || (holdState && holdState !== "active") ||
    (browserCall && !audible) ? "amber" : stateTone(work.state);

  let expiry, label;
  if (work.state === "offered") {
    expiry = work.offerExpiresAt || work.expiresAt;
    label = "Offer expires at ";
  } else if (work.state === "connecting" && !voiceConnectingExpired(work)) {
    expiry = voiceConnectingDeadline(work);
    label = "Connect by ";
  } else if (browserCall && !audible && !work.voiceEndPending && !voiceEndAttempt && !voiceHoldBlocksRecovery(work)) {
    expiry = browserVoice?.setupDeadline || browserRecovery?.deadline;
    label = "Reconnect by ";
  }
  const date = Date.parse(expiry);
  const deadline = find("work-deadline");
  deadline.hidden = !Number.isFinite(date);
  if (!deadline.hidden) deadline.textContent = label + new Intl.DateTimeFormat(undefined, { timeStyle: "medium" }).format(date);
}

function renderAgentVoice(work, previousWork) {
  if (browserVoice && !ownsBrowserVoiceWork(browserVoice, work)) stopBrowserVoice();
  if (browserVoiceIssue && browserVoiceIssue.id !== work?.id) browserVoiceIssue = null;
  const connectExpired = voiceConnectingExpired(work);
  if (voiceAnswerAttempt && (connectExpired || voiceAnswerAttempt.account !== session || voiceAnswerAttempt.payload.id !== work?.id ||
      (work.state !== "connecting" && (work.state !== "offered" || voiceAnswerAttempt.payload.revision !== work.revision)))) {
    voiceAnswerAttempt = null;
  }
  if (voiceEndAttempt && (voiceEndAttempt.account !== session || voiceEndAttempt.payload.id !== work?.id ||
      work.state !== "active" || work.voiceEndPending || voiceEndAttempt.payload.revision !== work.revision)) {
    if (voiceEndAttempt.uncertain && find("notice").textContent === voiceEndUncertainMessage) notice();
    voiceEndAttempt = null;
  }
  syncBrowserRecovery(work);
  const stationCode = work?.state === "connecting" && voiceAnswerAttempt?.confirmed ? voiceAnswerAttempt.payload.stationCode : "";
  const codeElement = find("work-voice-station-code");
  const codeHadFocus = document.activeElement === codeElement;
  if (codeElement.textContent !== stationCode) codeElement.textContent = stationCode;
  find("work-voice-pairing").hidden = !stationCode;
  if (!stationCode && codeHadFocus) find("work-title").focus();

  const status = find("work-voice-status");
  const holdState = voiceHoldFor(work)?.state;
  let message = status.textContent;
  if (work?.channel === "voice") {
    const offered = work.voiceCanAnswer ? "Answer the offer to use the local SIP station." : "Audio is unavailable in this fixture.";
    let connecting = "Use the station code from the tab that answered the offer.";
    if (stationCode) connecting = "Answer at the local SIP station using this code.";
    else if (voiceAnswerAttempt?.uncertain) connecting = "Confirm your answer to retrieve this tab’s station code.";
    let active = "Connected to the caller at the local SIP station.";
    if (voiceTransferPending(work)) active = "Waiting for the switch to confirm the transfer.";
    else if (voiceTransferAttempt?.id === work.id && voiceTransferAttempt.uncertain) active = "Transfer status is uncertain. Retry the same request.";
    else if (work.voiceEndPending) active = "Waiting for the switch to confirm the call has ended.";
    else if (voiceEndAttempt?.uncertain) active = "End call status is uncertain. Retry the same request.";
    else if (voiceHoldAttempt?.uncertain) active = voiceHoldUncertainMessage;
    else if (holdState === "holding") active = "Waiting for the switch to confirm hold.";
    else if (holdState === "held") {
      active = work.voiceMediaMode === "browser" && !browserVoiceConnected(browserVoice)
        ? "The caller is on hold. Browser audio is unavailable. You can end the call here."
        : "The caller is on hold.";
    }
    else if (holdState === "resuming") active = "Waiting for the switch to confirm resume.";
    message = {
      offered: voiceAnswerAttempt?.uncertain ? "Answer status is uncertain. Retry the same answer." : offered,
      connecting,
      active,
      wrap_up: "Complete wrap-up to take new work.",
    }[work.state] ?? "";
    if (connectExpired) message = "Waiting for the switch to confirm the call outcome.";
    else if (work.voiceMediaMode === "browser" && !voiceTransferPending(work) && !voiceTransferAttempt?.uncertain &&
        !voiceHoldAttempt?.uncertain && (holdState === "active" || !holdState)) {
      message = browserVoiceMessage(work, message);
    }
  } else if (!work && viewedVoiceWork?.withdrawal) {
    switch (viewedVoiceWork.withdrawal.reason) {
      case "caller_ended": message = "The caller ended the call before it connected."; break;
      case "timed_out": message = "The voice call timed out before connection."; break;
      default: message = "The local voice call is no longer available.";
    }
  } else if (previousWork?.channel === "voice" && previousWork.state !== "wrap_up") {
    message = previousWork.state === "offered" ? "The local voice offer is no longer available." : "The local voice call is no longer available.";
  } else if (work || previousWork?.state === "wrap_up") {
    message = "";
  }
  if (status.textContent !== message) status.textContent = message;
}

function renderWorkActions(work) {
  const browserMode = work?.voiceMediaMode === "browser";
  const media = browserMode ? browserVoice : null;
  const connectExpired = voiceConnectingExpired(work);
  const transferring = voiceTransferPending(work);
  const retryTransfer = voiceTransferAttempt?.id === work?.id && voiceTransferAttempt?.uncertain;
  const holdState = voiceHoldFor(work)?.state;
  const retryHold = Boolean(voiceHoldAttempt?.uncertain);
  const holdAction = retryHold ? (voiceHoldAttempt.payload.held ? "Retry hold" : "Retry resume") :
    holdState === "held" ? "Resume call" : holdState === "active" ? "Hold call" : "";
  const canHold = work?.state === "active" && holdState && !work.voiceEndPending && !voiceEndAttempt &&
    !transferring && !retryTransfer && !voiceTransferChoice && holdAction;
  const canMute = canMuteBrowserVoice(work);
  const muted = browserVoiceMuted(work);
  const canTransfer = agentSnapshot?.voiceCanTransfer && !voiceEndAttempt && !work?.voiceEndPending &&
    !voiceTransferChoice && !retryHold && (!holdState || holdState === "active");
  const key = work ? [work.id, work.state, work.revision, work.callbackAttemptId, Boolean(voiceAnswerAttempt?.uncertain), Boolean(voiceEndAttempt?.uncertain),
    media?.phase, Boolean(media?.playbackBlocked), browserRecovery?.deadline, connectExpired, transferring, retryTransfer, canTransfer,
    holdState, canHold, canMute, muted].join("/") : "empty";
  if (agentActionKey === key) return;
  agentActionKey = key;
  const actions = find("work-actions");
  const focusedAction = actions.contains(document.activeElement) ? document.activeElement.dataset.action : "";
  actions.replaceChildren();
  const buttons = work ? {
    offered: work.channel === "voice"
      ? (work.voiceCanAnswer ? [["answer-voice", voiceAnswerAttempt?.uncertain ? "Retry answer" : "Answer call"]] : [])
      : [["accept", "Accept"], ["decline", "Decline"]],
    connecting: !connectExpired && voiceAnswerAttempt?.uncertain ? [["answer-voice", "Retry answer"]] : [],
    active: work.channel === "voice"
      ? (work.voiceEndPending || transferring || retryTransfer ? [] : [["end-voice", voiceEndAttempt?.uncertain ? "Retry end call" : "End call"]])
      : [["wrap", "Start wrap-up"]],
    wrap_up: [["complete", "Complete interaction"]],
  }[work.state] ?? [] : [["next", "Get next interaction"]];
  if (browserMode && (work.state === "offered" || work.state === "connecting")) {
    buttons.length = 0;
    if (!connectExpired && (media?.phase === "uncertain" || (work.state === "offered" && !media))) {
      buttons.push(["answer-browser-voice", media ? "Retry answer" : "Answer call"]);
    }
  }
  if (work?.state === "active" && work.channel === "voice" && !work.voiceEndPending && !transferring && !voiceEndAttempt) {
    if (retryTransfer) buttons.unshift(["retry-voice-transfer", "Retry transfer"]);
    else if (canTransfer) buttons.unshift(["choose-voice-transfer", "Transfer to queue"]);
  }
  if (canHold) buttons.unshift(["hold-voice", holdAction]);
  if (canMute) buttons.unshift(["toggle-voice-mute", muted ? "Unmute microphone" : "Mute microphone"]);
  if (browserMode && work.state === "active" && !work.voiceEndPending && !voiceEndAttempt && !transferring && !retryTransfer &&
      !voiceHoldBlocksRecovery(work) &&
      ((media?.recovery && media.phase === "uncertain") || (!media && browserRecovery?.deadline))) {
    buttons.unshift(["reconnect-browser-voice", media ? "Retry reconnect" : "Reconnect audio"]);
  }
  if (media?.playbackBlocked && !work.voiceEndPending && !connectExpired) buttons.push(["enable-browser-playback", "Enable audio playback"]);
  for (const [action, label] of buttons) {
    const button = document.createElement("button");
    button.type = "button";
    button.dataset.action = action;
    button.textContent = label;
    if (action === "decline") button.className = "secondary";
    button.addEventListener("click", () => {
      const input = work ? { id: work.id, revision: work.revision } : {};
      if (action === "answer-voice") void answerVoice(input, button);
      else if (action === "answer-browser-voice") void answerBrowserVoice(input, button);
      else if (action === "reconnect-browser-voice") void answerBrowserVoice(input, button, true);
      else if (action === "enable-browser-playback" && browserVoice) void playBrowserVoice(browserVoice);
      else if (action === "end-voice") void endVoice(input, button);
      else if (action === "hold-voice") void setVoiceHeld(input, button);
      else if (action === "toggle-voice-mute") toggleBrowserMicrophone(input);
      else if (action === "choose-voice-transfer") void chooseVoiceTransfer(input, button);
      else if (action === "retry-voice-transfer") void submitVoiceTransfer(button);
      else if (action === "complete") void completeInteraction(work, button);
      else void changeAgent(action, input, button);
    });
    actions.append(button);
  }
  if (focusedAction) {
    const sameControl = [...actions.children].find((button) => button.dataset.action === focusedAction);
    (sameControl ?? find("work-title")).focus();
  }
}

function ownsBrowserVoiceWork(media, work) {
  if (media.account !== session || work?.id !== media.id || work.voiceMediaMode !== "browser") return false;
  if (media.recovery) {
    if (work.state !== "active") return false;
    return media.attached || (!work.voiceEndPending && !voiceEndAttempt && !voiceHoldBlocksRecovery(work) && work.revision === media.revision);
  }
  if (work.state === "offered") return work.revision === media.revision;
  if (work.state === "connecting") return ["submitting", "uncertain", "renewing"].includes(media.phase);
  return work.state === "active" && media.phase === "renewing";
}

function browserVoiceConnected(media) {
  return media?.peer?.connectionState === "connected" && (!media.recovery || media.attached);
}

function canMuteBrowserVoice(work) {
  return Boolean(work?.state === "active" && !work.voiceEndPending && browserVoice &&
    ownsBrowserVoiceWork(browserVoice, work) && browserVoiceConnected(browserVoice) &&
    browserVoice.stream?.getAudioTracks()[0]?.readyState === "live");
}

function toggleBrowserMicrophone(input) {
  const work = agentSnapshot?.work;
  if (!agentFresh || busy || work?.id !== input.id || work.revision !== input.revision || !canMuteBrowserVoice(work)) return;
  const track = browserVoice.stream.getAudioTracks()[0];
  track.enabled = browserVoiceMuted(work);
  browserMute = track.enabled ? null : { id: work.id, account: session };
  syncBrowserMute(work);
  renderWorkActions(work);
  updateAgentControls();
}

function browserVoiceMessage(work, fallback) {
  if (work.state === "wrap_up" || work.voiceEndPending || voiceEndAttempt?.uncertain) return fallback;
  if (browserVoiceIssue?.id === work.id) return browserVoiceIssue.message;
  if (browserVoice?.playbackBlocked) return "Enable audio playback to hear the caller.";
  const reconnecting = browserVoice?.recovery;
  switch (browserVoice?.phase) {
    case "permission": return reconnecting ? "Allow microphone access to reconnect audio." : "Allow microphone access to answer the call.";
    case "preparing": return "Preparing browser audio.";
    case "submitting": return reconnecting ? "Reconnecting browser audio." : "Submitting the browser answer.";
    case "uncertain": return reconnecting ? "Reconnect status is uncertain. Retry the same request." : "Answer status is uncertain. Retry the same answer.";
  }
  if (work.state === "offered" && !browserVoice) return "Answer the offer to use your microphone and browser audio.";
  if (work.state === "active") {
    if (browserVoiceConnected(browserVoice)) return "Connected to the caller in your browser.";
    if (reconnecting) return "Reconnecting browser audio.";
    if (browserRecovery?.deadline) return "Browser audio disconnected. Reconnect to continue this call.";
    return "Browser audio is unavailable in this tab. You can end the call here.";
  }
  if (work.state === "connecting" || browserVoice) return browserVoice
    ? "Connecting browser audio."
    : "The tab that answered is connecting browser audio.";
  return fallback;
}

function refreshBrowserVoiceControls() {
  const work = agentSnapshot?.work;
  if (work?.voiceMediaMode !== "browser" || session?.role !== "agent") return;
  renderAgentVoice(work, work);
  renderAgentWorkState(work);
  renderWorkActions(work);
  updateAgentControls();
}

function stopBrowserRecovery() {
  clearTimeout(browserRecovery?.timer);
  browserRecovery = null;
}

function syncBrowserRecovery(work) {
  if (work?.voiceMediaMode !== "browser" || work.state !== "active" || work.voiceEndPending ||
      session?.role !== "agent" || voiceEndAttempt || voiceTransferPending(work) || voiceTransferAttempt ||
      voiceHoldBlocksRecovery(work) || browserVoice) {
    stopBrowserRecovery();
    return;
  }
  if (browserRecovery?.id === work.id && browserRecovery.revision === work.revision && browserRecovery.account === session) return;
  stopBrowserRecovery();
  const check = { id: work.id, revision: work.revision, account: session, until: performance.now() + 15000 };
  browserRecovery = check;
  void checkBrowserRecovery(check);
}

async function checkBrowserRecovery(check) {
  if (browserRecovery !== check || performance.now() >= check.until) return;
  try {
    const result = await request("/api/agent/voice/browser/recover/status", { id: check.id, revision: check.revision }, undefined, 1400);
    if (browserRecovery !== check) return;
    const remaining = Date.parse(result?.deadline) - Date.now();
    if (remaining > 0) {
      check.deadline = result.deadline;
      check.timer = setTimeout(() => {
        if (browserRecovery !== check) return;
        check.deadline = null;
        refreshBrowserVoiceControls();
      }, remaining);
      refreshBrowserVoiceControls();
      return;
    }
  } catch (error) {
    if (browserRecovery !== check) return;
    if (error.status === 401) {
      welcome(true);
      notice("Your access has ended. Sign in again.", true);
      return;
    }
    if (error.status === 403) return;
  }
  check.timer = setTimeout(() => void checkBrowserRecovery(check), 650);
}

function stopBrowserVoice(message = "") {
  const media = browserVoice;
  if (!media) return;
  browserVoice = null;
  clearTimeout(media.offerTimer);
  clearTimeout(media.pollTimer);
  clearTimeout(media.disconnectTimer);
  if (media.peer) {
    media.peer.onconnectionstatechange = null;
    media.peer.ontrack = null;
    media.peer.close();
  }
  for (const track of media.stream?.getTracks() ?? []) track.stop();
  const audio = find("work-browser-audio");
  audio.pause();
  audio.srcObject = null;
  if (message) browserVoiceIssue = { id: media.id, message };
}

function browserVoiceLost(media, message) {
  if (browserVoice !== media) return;
  stopBrowserVoice(message);
  refreshBrowserVoiceControls();
  void pollAgent(true);
}

async function playBrowserVoice(media) {
  if (browserVoice !== media || !media.remoteStream || (media.recovery && !media.attached)) return;
  const audio = find("work-browser-audio");
  if (audio.srcObject !== media.remoteStream) audio.srcObject = media.remoteStream;
  try {
    await audio.play();
    media.playbackBlocked = false;
  } catch (error) {
    if (browserVoice !== media) return;
    if (error.name !== "NotAllowedError") {
      browserVoiceLost(media, "Browser audio playback failed.");
      return;
    }
    media.playbackBlocked = true;
  }
  if (browserVoice === media) refreshBrowserVoiceControls();
}

function monitorBrowserVoice(media) {
  const state = media.peer.connectionState;
  clearTimeout(media.disconnectTimer);
  if (state === "failed" || state === "closed") {
    browserVoiceLost(media, "The browser audio connection failed.");
  } else if (state === "disconnected") {
    media.disconnectTimer = setTimeout(() => browserVoiceLost(media, "The browser audio connection was lost."), 1800);
  }
  if (browserVoice === media) refreshBrowserVoiceControls();
}

function safeBrowserAnswer(sdp) {
  if (typeof sdp !== "string" || !sdp || sdp.length > 12000) return false;
  const lines = sdp.split(/\r?\n/);
  const candidates = lines.filter(line => line.startsWith("a=candidate:"));
  const media = lines.filter(line => line.startsWith("m="));
  return media.length === 1 && /^m=audio \d+ UDP\/TLS\/RTP\/SAVPF 0$/.test(media[0]) &&
    candidates.length === 1 && /^a=candidate:\S+ 1 tcp \d+ 127\.0\.0\.1 28572 typ host tcptype passive(?:\s|$)/i.test(candidates[0]);
}

function ambiguousBrowserVoiceError(error) {
  return error instanceof RequestError && (error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500);
}

function expireBrowserRecovery(media) {
  if (browserVoice !== media || media.attached) return;
  const message = "The browser audio recovery deadline passed.";
  if (media.answer && media.peer?.connectionState === "connected") {
    // Leave the existing poll running briefly to read an attachment that was
    // already authorized before the server deadline. This cannot start a peer.
    media.offerTimer = setTimeout(() => {
      if (!media.attached) browserVoiceLost(media, message);
    }, 2100);
    return;
  }
  browserVoiceLost(media, message);
}

async function renewBrowserVoice(media) {
  if (browserVoice !== media) return;
  try {
    const result = await request("/api/agent/voice/browser/poll", { requestId: media.payload.requestId }, undefined, 1700);
    if (browserVoice !== media) return;
    if (!result || typeof result !== "object" || Array.isArray(result)) throw new Error("Invalid browser audio session response.");
    if (result.sdp !== undefined) {
      if (!safeBrowserAnswer(result.sdp) || (media.answer && media.answer !== result.sdp)) {
        throw new Error("Invalid browser audio answer.");
      }
      if (!media.answer) {
        await media.peer.setRemoteDescription({ type: "answer", sdp: result.sdp });
        if (browserVoice !== media) return;
        media.answer = result.sdp;
      }
    }
    if (media.recovery && result.attached === true && !media.attached) {
      if (!media.answer) throw new Error("Browser audio was attached without a negotiated answer.");
      media.attached = true;
      clearTimeout(media.offerTimer);
      refreshBrowserVoiceControls();
      void playBrowserVoice(media);
    }
    media.lastRenewal = performance.now();
  } catch (error) {
    if (browserVoice !== media) return;
    if (!ambiguousBrowserVoiceError(error) || performance.now() - media.lastRenewal >= 3500) {
      browserVoiceLost(media, "The browser audio session is unavailable.");
      if (error.status === 401) {
        welcome(true);
        notice("Your access has ended. Sign in again.", true);
      }
      return;
    }
  }
  media.pollTimer = setTimeout(() => void renewBrowserVoice(media), 800);
}

async function submitBrowserVoice(media) {
  media.phase = "submitting";
  refreshBrowserVoiceControls();
  try {
    const endpoint = media.recovery ? "/api/agent/voice/browser/recover" : "/api/agent/voice/browser/start";
    const result = await request(endpoint, media.payload, undefined, 2800);
    if (browserVoice !== media) return;
    const setupDeadline = Date.parse(result?.deadline);
    if (result?.requestId !== media.payload.requestId || !Number.isFinite(setupDeadline)) {
      throw new RequestError(0, "Browser audio request could not be confirmed.");
    }
    if (setupDeadline <= Date.now()) {
      browserVoiceLost(media, "The browser audio connection deadline passed.");
      return;
    }
    clearTimeout(media.offerTimer);
    media.setupDeadline = result.deadline;
    if (media.recovery) {
      media.offerTimer = setTimeout(() => expireBrowserRecovery(media), setupDeadline - Date.now());
    }
    media.phase = "renewing";
    media.lastRenewal = performance.now();
    refreshBrowserVoiceControls();
    void renewBrowserVoice(media);
    void pollAgent();
  } catch (error) {
    if (browserVoice !== media) return;
    if (ambiguousBrowserVoiceError(error)) {
      media.phase = "uncertain";
      refreshBrowserVoiceControls();
      if (!media.recovery) void pollAgent(true);
      return;
    }
    browserVoiceLost(media, media.recovery ? "Browser audio is no longer available for reconnection." : "This offer is no longer available for browser audio.");
    if (error.status === 401) {
      welcome(true);
      notice("Your access has ended. Sign in again.", true);
    }
  }
}

async function answerBrowserVoice(work, control, recovery = false) {
  const current = agentSnapshot?.work;
  if (!agentFresh || busy || current?.id !== work.id || current.revision !== work.revision || current.voiceMediaMode !== "browser" ||
      voiceConnectingExpired(current) || (recovery && voiceHoldBlocksRecovery(current))) return;
  const hadFocus = document.activeElement === control;
  if (browserVoice?.phase === "uncertain" && browserVoice.recovery === recovery && ownsBrowserVoiceWork(browserVoice, current)) {
    void submitBrowserVoice(browserVoice);
    if (hadFocus && document.activeElement === document.body) find("work-title").focus();
    return;
  }
  if (browserVoice || (recovery ? current.state !== "active" || current.voiceEndPending || voiceEndAttempt : current.state !== "offered")) return;
  const expires = recovery ? browserRecovery?.deadline : current.offerExpiresAt;
  const remaining = Date.parse(expires) - Date.now();
  if (!(remaining > 0)) {
    void pollAgent();
    return;
  }
  stopBrowserRecovery();
  const media = { id: work.id, revision: work.revision, account: session, phase: "permission", recovery };
  if (recovery) media.setupDeadline = expires;
  browserVoice = media;
  browserVoiceIssue = null;
  media.offerTimer = setTimeout(() => browserVoiceLost(media,
    recovery ? "The browser audio recovery deadline passed." : "The voice offer is no longer available."), remaining);
  refreshBrowserVoiceControls();
  if (hadFocus && document.activeElement === document.body) find("work-title").focus();
  try {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: true, video: false });
    if (browserVoice !== media) {
      for (const track of stream.getTracks()) track.stop();
      return;
    }
    media.stream = stream;
    media.phase = "preparing";
    const track = stream.getAudioTracks()[0];
    if (!track || track.readyState !== "live") throw new Error("Microphone audio is unavailable.");
    track.enabled = !browserVoiceMuted(current);
    track.addEventListener("ended", () => browserVoiceLost(media, "Microphone access ended."), { once: true });
    const peer = new RTCPeerConnection({ iceServers: [], iceCandidatePoolSize: 0 });
    media.peer = peer;
    peer.onconnectionstatechange = () => monitorBrowserVoice(media);
    peer.ontrack = event => {
      if (browserVoice !== media || event.track.kind !== "audio") return;
      media.remoteStream = new MediaStream([event.track]);
      void playBrowserVoice(media);
    };
    const pcmu = RTCRtpSender.getCapabilities("audio")?.codecs.filter(codec =>
      codec.mimeType.toLowerCase() === "audio/pcmu" && codec.clockRate === 8000 && (codec.channels ?? 1) === 1);
    if (!pcmu?.length) throw new Error("This browser cannot prepare PCMU audio.");
    const transceiver = peer.addTransceiver(track, { direction: "sendrecv", streams: [stream] });
    transceiver.setCodecPreferences(pcmu);
    await peer.setLocalDescription(await peer.createOffer());
    if (browserVoice !== media) return;
    if (!agentFresh || !ownsBrowserVoiceWork(media, agentSnapshot?.work)) {
      browserVoiceLost(media, recovery ? "Audio reconnection is no longer available." : "The voice offer is no longer available.");
      return;
    }
    const sdp = peer.localDescription.sdp.split(/\r?\n/)
      .filter(line => !line.startsWith("a=candidate:") && !line.startsWith("a=end-of-candidates")).join("\r\n");
    media.payload = { ...work, requestId: crypto.randomUUID(), sdp };
    void submitBrowserVoice(media);
  } catch (error) {
    const messages = {
      NotAllowedError: "Microphone access was denied. Allow access in your site settings and try again.",
      NotFoundError: "No microphone was found.",
      NotReadableError: "The microphone could not be opened.",
    };
    browserVoiceLost(media, messages[error.name] || "Browser audio could not be prepared.");
  }
}

function markAgentStale() {
  agentFresh = false;
  maskAgentSMS();
  renderAgentVoicemail(agentSnapshot?.work);
  find("agent-freshness").textContent = "Data may be stale. Refresh to recover.";
  updateAgentControls();
  updateAgentChatControls();
}

function canPlayAgentVoicemail(work) {
  return session?.role === "agent" && agentFresh && !document.hidden && work?.channel === "voicemail" &&
    (work.state === "active" || work.state === "wrap_up");
}

function renderAgentVoicemail(work) {
  const eligible = canPlayAgentVoicemail(work);
  const audio = find("agent-voicemail-audio");
  if (!eligible || (agentVoicemail && (agentVoicemail.account !== session ||
      agentVoicemail.id !== work.id || agentVoicemail.revision !== work.revision))) {
    agentVoicemail = null;
    const hadFocus = document.activeElement === audio;
    unloadVoicemailAudio(audio);
    find("agent-voicemail-status").textContent = "";
    if (hadFocus && !document.hidden && session?.role === "agent") find("work-title").focus();
  }
  find("agent-voicemail").hidden = !eligible;
  audio.hidden = !agentVoicemail;
  find("agent-voicemail-open").hidden = Boolean(agentVoicemail);
}

function openAgentVoicemail() {
  const work = agentSnapshot?.work;
  if (!canPlayAgentVoicemail(work) || busy || agentVoicemail) return;
  agentVoicemail = { account: session, id: work.id, revision: work.revision };
  const audio = find("agent-voicemail-audio");
  audio.src = "/api/agent/voicemail/" + encodeURIComponent(work.id) + "/audio";
  find("agent-voicemail-status").textContent = "";
  renderAgentVoicemail(work);
  audio.focus();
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
  if (!work || work.state !== "active" || work.channel === "voice" || work.channel === "voicemail") {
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
  const id = work?.state === "active" && work.channel !== "voice" && work.channel !== "voicemail" ? work.id : null;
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

async function loadAgentSnapshot() {
  const source = voiceTransferAttempt?.id ?? (voiceTransfer?.state === "pending" ? voiceTransfer.id : null);
  const data = await request(agentSnapshotPath());
  if (source && !data.voiceTransfer) {
    try {
      const result = await request("/api/agent/voice/transfer/status", { id: source }, undefined, 2000);
      if (voiceTransferResult(result, source)) data.voiceTransfer = result;
      if (result?.state === "transferred" && data.work?.id === source) {
        return { ...await request(agentSnapshotPath()), voiceTransfer: result };
      }
    } catch (error) {
      if (error.status === 401) throw error;
    }
  }
  if (data.callbackReserved || callbackReserveAttempt || callbackCancelAttempt) {
    const status = await request("/api/agent/voice/callback/reservation", undefined, undefined, 2000);
    if (!status || (status.reservation !== null && !callbackResult(status.reservation, true))) {
      throw new RequestError(0, "Could not confirm the callback reservation. Refresh to try again.");
    }
    data.callbackReservation = status.reservation;
    const held = status.reservation;
    if (held?.browser?.requestId && Number.isSafeInteger(held.browser.revision)) {
      const scope = {
        attemptId: held.attemptId, interactionId: held.interactionId,
        revision: held.browser.revision, requestId: held.browser.requestId, deadline: held.deadline,
      };
      try {
        const { deadline, ...payload } = scope;
        const pending = await request("/api/agent/voice/callback/browser/poll", payload, undefined, 2000);
        if (!callbackBrowserReceipt(pending, scope)) delete held.browser;
      } catch (error) {
        if (error.status === 401) throw error;
        if (error.status === 403 || error.status === 404 || error.status === 409) delete held.browser;
        else throw error;
      }
    }
  }
  return data;
}

async function refreshAgent() {
  try {
    renderAgent(await loadAgentSnapshot());
  } catch (error) {
    markAgentStale();
    throw error;
  }
}

function changeCallbackReservation(action, control) {
  const hadFocus = document.activeElement === control;
  if (action === "cancel") stopCallbackBrowser();
  return operation(async () => {
    if (!agentFresh || agentSnapshot?.work) return;
    const reserving = action === "reserve";
    const expectedSession = session;
    if (reserving && !callbackReserveAttempt) {
      const offer = typedCallbackOffer();
      if (!offer || agentSnapshot.callbackReserved || !(Date.parse(offer.offerExpiresAt) > Date.now())) return;
      callbackReserveAttempt = {
        payload: { interactionId: offer.id, revision: offer.revision, requestId: crypto.randomUUID() },
      };
    }
    if (!reserving && !callbackCancelAttempt) {
      if (callbackReservation?.state !== "reserved") return;
      callbackCancelAttempt = { payload: { attemptId: callbackReservation.attemptId } };
    }
    const attempt = reserving ? callbackReserveAttempt : callbackCancelAttempt;
    try {
      const result = await request("/api/agent/voice/callback/" + action, attempt.payload);
      if (session !== expectedSession) return;
      if (!callbackResult(result) || (reserving && result.interactionId !== attempt.payload.interactionId) ||
          (!reserving && (result.attemptId !== attempt.payload.attemptId || result.state === "reserved"))) {
        throw new RequestError(0, "Could not confirm the callback request.");
      }
      if (reserving) callbackReserveAttempt = null;
      else callbackCancelAttempt = null;
      callbackReservation = result;
      renderAgent({ ...agentSnapshot, callbackOffer: null, callbackReserved: result.state === "reserved", callbackReservation: result });
      await refreshAgent().catch(() => {});
    } catch (error) {
      if (session !== expectedSession) return;
      const uncertain = error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500;
      if (!uncertain) {
        if (reserving) callbackReserveAttempt = null;
        else callbackCancelAttempt = null;
      }
      if (error.status === 401) throw error;
      await refreshAgent().catch(() => {});
      if (uncertain) throw new RequestError(error.status, "Could not confirm the callback request. Retry the same request.");
      throw error;
    } finally {
      if (hadFocus && control.hidden) {
        const next = find("agent-callback-cancel");
        (next.hidden ? find("work-title") : next).focus();
      }
    }
  }, control);
}

async function prepareCallbackBrowserOffer(attempt) {
  let track;
  if (attempt.active) {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: true, video: false });
    if (!ownsCallbackBrowser(attempt)) {
      stream.getTracks().forEach(item => item.stop());
      throw new RequestError(404, "The callback reservation is unavailable.");
    }
    attempt.stream = stream;
    track = stream.getAudioTracks()[0];
    if (!track || track.readyState !== "live") throw new Error("Microphone audio is unavailable.");
    track.addEventListener("ended", () => closeCallbackBrowserMedia(attempt, "Microphone access ended."), { once: true });
  }
  const peer = new RTCPeerConnection({ iceServers: [], iceCandidatePoolSize: 0 });
  attempt.peer = peer;
  try {
    const pcmu = RTCRtpSender.getCapabilities("audio")?.codecs.filter(codec =>
      codec.mimeType.toLowerCase() === "audio/pcmu" && codec.clockRate === 8000 && (codec.channels ?? 1) === 1);
    if (!pcmu?.length) throw new RequestError(400, "This browser cannot prepare PCMU audio.");
    const transceiver = peer.addTransceiver(track ?? "audio", { direction: "sendrecv", ...(track ? { streams: [attempt.stream] } : {}) });
    transceiver.setCodecPreferences(pcmu);
    const offer = await peer.createOffer();
    if (attempt.active && ownsCallbackBrowser(attempt)) {
      peer.onconnectionstatechange = () => {
        if (["disconnected", "failed"].includes(peer.connectionState)) {
          closeCallbackBrowserMedia(attempt, "The browser audio connection ended.");
        }
      };
      peer.ontrack = event => {
        if (!ownsCallbackBrowser(attempt) || event.track.kind !== "audio") return;
        attempt.remoteStream = new MediaStream([event.track]);
        const audio = find("agent-callback-audio");
        audio.srcObject = attempt.remoteStream;
        void audio.play().catch(() => {});
      };
      await peer.setLocalDescription(offer);
    }
    return (peer.localDescription?.sdp ?? offer.sdp).split(/\r?\n/)
      .filter(line => !line.startsWith("a=candidate:") && !line.startsWith("a=end-of-candidates")).join("\r\n");
  } finally {
    if (!attempt.active && attempt.peer === peer) {
      attempt.peer = null;
      peer.close();
    }
  }
}

function closeCallbackBrowserMedia(attempt, message) {
  if (callbackBrowserAttempt !== attempt) return;
  stopCallbackBrowser();
  if (message) notice(message, true);
  renderAgentCallback();
}

async function pollCallbackBrowserMedia(attempt) {
  if (!ownsCallbackBrowser(attempt) || attempt.polling) return;
  clearTimeout(attempt.poll);
  attempt.polling = true;
  try {
    const { attemptId, interactionId, requestId, revision } = attempt;
    const result = await request("/api/agent/voice/callback/browser/poll", { attemptId, interactionId, requestId, revision }, undefined, 1600);
    if (!ownsCallbackBrowser(attempt)) return;
    if (!callbackBrowserReceipt(result, attempt)) throw new RequestError(404, "The callback audio request is unavailable.");
    attempt.pollRetried = false;
    attempt.confirmed = true;
    if (result.answer !== undefined) {
      if (!safeBrowserAnswer(result.answer) || (attempt.answer && attempt.answer !== result.answer)) {
        throw new Error("The callback audio answer changed.");
      }
      if (!attempt.answer) {
        await attempt.peer.setRemoteDescription({ type: "answer", sdp: result.answer });
        if (!ownsCallbackBrowser(attempt)) return;
        attempt.answer = result.answer;
      }
    } else if (attempt.answer && (result.connected !== true || !result.connectedLeaseId || !result.connectedUntil)) {
      throw new Error("The callback audio answer is no longer authorized.");
    }
    applyCallbackBrowserMediaLease(attempt, result);
    if (!ownsCallbackBrowser(attempt)) return;
    if (result.connected === true && attempt.active && attempt.readyUntil) {
      const entry = callbackReservation;
      if (entry.state !== "connected" || entry.browser?.endSupported !== (result.endSupported === true)) {
        callbackReservation = { ...entry, state: "connected", browser: {
          active: true, revision: attempt.revision, requestId: attempt.requestId, endSupported: result.endSupported === true,
        } };
        renderAgentCallback();
      }
    }
    const delay = result.connectedMedia === true && attempt.readyUntil && !attempt.connectedLeaseId ? 120 : 250;
    attempt.poll = setTimeout(() => void pollCallbackBrowserMedia(attempt), delay);
  } catch (error) {
    if (callbackBrowserAttempt !== attempt) return;
    const retryBeforeAnswer = attempt.confirmed && !attempt.answer && error instanceof RequestError &&
      (error.status === 0 || error.status === 503);
    if ((retryBeforeAnswer || (error.status === 503 && attempt.answer)) && attempt.active && !attempt.pollRetried &&
        callbackBrowserMediaRemaining(attempt) > 75 && ownsCallbackBrowser(attempt)) {
      attempt.pollRetried = true;
      attempt.poll = setTimeout(() => void pollCallbackBrowserMedia(attempt), 75);
      return;
    }
    if (error.status === 401) {
      welcome(true);
      notice("Your access has ended. Sign in again.", true);
      return;
    }
    closeCallbackBrowserMedia(attempt, "The callback audio connection is unavailable.");
    void pollAgent(true);
  } finally {
    attempt.polling = false;
  }
}

async function connectCallbackBrowser() {
  const entry = callbackBrowserReservation();
  if (!entry || entry.browser.requestId || !agentFresh || busy || callbackBrowserAttempt?.inFlight) return;
  if (!callbackBrowserAttempt) {
    callbackBrowserAttempt = {
      session, attemptId: entry.attemptId, interactionId: entry.interactionId, revision: entry.browser.revision,
      deadline: entry.deadline, requestId: crypto.randomUUID(), inFlight: false, payload: null, peer: null,
      active: entry.browser.active === true, confirmed: false,
      hardCutoff: performance.now() + Date.parse(entry.deadline) - Date.now(),
    };
  }
  const attempt = callbackBrowserAttempt;
  attempt.inFlight = true;
  notice();
  renderAgentCallback();
  try {
    if (!attempt.payload) {
      const sdp = await prepareCallbackBrowserOffer(attempt);
      if (!ownsCallbackBrowser(attempt)) return;
      const { attemptId, interactionId, revision, requestId } = attempt;
      attempt.payload = { attemptId, interactionId, revision, requestId, sdp };
    }
    const result = await request("/api/agent/voice/callback/browser/start", attempt.payload, undefined, 4000);
    if (!ownsCallbackBrowser(attempt)) return;
    if (!callbackBrowserReceipt(result, attempt)) throw new RequestError(0, "Could not confirm the connection request.");
    callbackReservation = { ...callbackReservation, browser: { ...callbackReservation.browser, requestId: attempt.requestId } };
    if (attempt.active) {
      attempt.confirmed = true;
      void pollCallbackBrowserMedia(attempt);
    } else stopCallbackBrowser();
    renderAgentCallback();
  } catch (error) {
    if (!ownsCallbackBrowser(attempt)) return;
    const uncertain = attempt.payload && (error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500);
    if (!uncertain) stopCallbackBrowser();
    if (error.status === 401) {
      welcome(true);
      notice("Your access has ended. Sign in again.", true);
      return;
    }
    if (error.status === 404 || error.status === 409) void pollAgent(true);
    if (uncertain && attempt.active) {
      void pollCallbackBrowserMedia(attempt);
    }
    if (!uncertain) notice(error instanceof RequestError ? error.message : "Browser audio could not be prepared.", true);
    renderAgentCallback();
  } finally {
    if (ownsCallbackBrowser(attempt)) {
      attempt.inFlight = false;
      renderAgentCallback();
    }
  }
}

function chooseVoiceTransfer(work, control) {
  const hadFocus = document.activeElement === control;
  return operation(async () => {
    const current = agentSnapshot?.work;
    const hold = voiceHoldFor(current);
    if (!agentFresh || !agentSnapshot.voiceCanTransfer || current?.id !== work.id ||
        current.revision !== work.revision || current.state !== "active" || current.voiceEndPending ||
        voiceTransferPending(current) || voiceEndAttempt || voiceHoldAttempt || (hold && hold.state !== "active")) return;
    try {
      const queue = await request("/api/agent/voice/transfer/targets", work);
      if (typeof queue?.id !== "string" || typeof queue.name !== "string") {
        throw new RequestError(0, "No transfer destination is available.");
      }
      voiceTransferChoice = { ...work, queue };
      voiceTransfer = null;
      syncVoiceTransfer(agentSnapshot, current);
      renderVoiceTransferChoice();
      renderWorkActions(current);
      find("work-voice-transfer-cancel").focus();
    } catch (error) {
      if (error.status === 404 || error.status === 409) await refreshAgent().catch(() => {});
      if (hadFocus && document.activeElement === document.body) find("work-title").focus();
      if (error.status === 404) throw new RequestError(404, "No transfer destination is available.");
      throw error;
    }
  }, control);
}

function closeVoiceTransferChoice(restoreFocus) {
  voiceTransferChoice = null;
  renderVoiceTransferChoice();
  renderWorkActions(agentSnapshot?.work);
  if (restoreFocus) {
    const trigger = find("work-actions").querySelector('[data-action="choose-voice-transfer"]');
    (trigger ?? find("work-title")).focus();
  }
}

function submitVoiceTransfer(control) {
  const hadFocus = document.activeElement === control;
  return operation(async () => {
    const current = agentSnapshot?.work;
    const hold = voiceHoldFor(current);
    const choice = voiceTransferChoice;
    const id = voiceTransferAttempt?.id ?? choice?.id;
    if (!agentFresh || !id || current?.id !== id || current.state !== "active" || current.voiceEndPending ||
        voiceTransferPending(current) || voiceEndAttempt || voiceHoldAttempt || (hold && hold.state !== "active")) return;
    if (!voiceTransferAttempt) {
      if (!agentSnapshot.voiceCanTransfer || current.revision !== choice.revision) return;
      voiceTransferAttempt = {
        id,
        payload: { id, revision: choice.revision, queueId: choice.queue.id, requestId: crypto.randomUUID() },
        uncertain: false,
      };
    }
    const attempt = voiceTransferAttempt;
    closeVoiceTransferChoice(false);
    try {
      const response = await request("/api/agent/voice/transfer", attempt.payload);
      const result = { id, ...response };
      if (!voiceTransferResult(result, id) || result.requestId !== attempt.payload.requestId) {
        throw new RequestError(0, "Could not confirm the transfer request.");
      }
      voiceTransfer = result;
      voiceTransferAttempt = null;
      if (result.state !== "transferred") renderAgent({ ...agentSnapshot, voiceTransfer: result });
      else renderAgent({ ...agentSnapshot, work: null, voiceTransfer: result });
      await refreshAgent().catch(() => {});
    } catch (error) {
      if (voiceTransferAttempt === attempt && (error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500)) {
        attempt.uncertain = true;
        renderAgent({ ...agentSnapshot, voiceTransfer: null });
        await refreshAgent().catch(() => {});
        if (voiceTransferAttempt !== attempt) return;
        throw new RequestError(error.status, "Could not confirm the transfer request. Retry the same request.");
      }
      voiceTransferAttempt = null;
      await refreshAgent().catch(() => {});
      throw error;
    } finally {
      if (hadFocus && (document.activeElement === document.body || control.closest("[hidden]"))) find("work-title").focus();
    }
  }, control);
}

function answerVoice(work, control) {
  const answerHadFocus = document.activeElement === control;
  return operation(async () => {
    const current = agentSnapshot?.work;
    if (!agentFresh || !current?.voiceCanAnswer || current.id !== work.id || current.revision !== work.revision || voiceConnectingExpired(current)) return;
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
        await refreshAgent().catch(() => {});
        if (!voiceAnswerAttempt) return;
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
        voiceTransferPending(current) || voiceTransferAttempt ||
        current.id !== work.id || current.revision !== work.revision) return;
    if (!voiceEndAttempt) {
      const payload = { ...work, requestId: crypto.randomUUID() };
      voiceEndAttempt = { account: session, payload, uncertain: false };
    }
    stopBrowserRecovery();
    if (browserVoice?.recovery && !browserVoice.attached) stopBrowserVoice();
    refreshBrowserVoiceControls();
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

function setVoiceHeld(work, control) {
  const hadFocus = document.activeElement === control;
  return operation(async () => {
    const current = agentSnapshot?.work;
    const hold = voiceHoldFor(current);
    if (!agentFresh || current?.id !== work.id || current.revision !== work.revision ||
        !hold || (hold.state !== "active" && hold.state !== "held") || current.voiceEndPending || voiceEndAttempt ||
        voiceTransferPending(current) || voiceTransferAttempt || voiceTransferChoice) return;
    if (!voiceHoldAttempt) {
      voiceHoldAttempt = {
        account: session,
        payload: { ...work, held: hold.state === "active", requestId: crypto.randomUUID() },
        uncertain: false,
      };
    }
    const attempt = voiceHoldAttempt;
    try {
      const result = await request("/api/agent/voice/hold", attempt.payload, undefined, 2200);
      if (!voiceHoldStates.has(result?.state) || (result.requestId && result.requestId !== attempt.payload.requestId)) {
        throw new RequestError(0, "Could not confirm the hold request.");
      }
      voiceHoldAttempt = null;
      renderAgent({ ...agentSnapshot, voiceHold: result });
      void pollAgent(true);
    } catch (error) {
      if (error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500) {
        attempt.uncertain = true;
        renderAgentVoice(current, current);
        renderWorkActions(current);
        scheduleVoiceStatusPoll();
        void pollAgent(true);
        throw new RequestError(error.status, voiceHoldUncertainMessage);
      }
      voiceHoldAttempt = null;
      if (error.status === 404 || error.status === 409) void pollAgent(true);
      throw error;
    } finally {
      if (hadFocus && document.activeElement === document.body) find("work-title").focus();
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
      if (nextHadFocus && (snapshot.work?.channel === "voice" || snapshot.callbackOffer) &&
          (document.activeElement === document.body || find("work-actions").hidden)) {
        find("work-title").focus();
      }
      if (action === "next" && !snapshot.work && !snapshot.callbackOffer && !snapshot.callbackReserved) {
        notice("There is no eligible interaction waiting.");
      }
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
          current.revision !== work.revision || current.callbackAttemptId !== work.callbackAttemptId) return;
      const dispositionId = find("work-disposition").value;
      const payload = { id: work.id, revision: work.revision, requestId: crypto.randomUUID() };
      if (work.callbackAttemptId) payload.attemptId = work.callbackAttemptId;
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
      const receipt = snapshot.callbackCompletion;
      if (attempt.payload.attemptId && (!["stored", "replayed"].includes(receipt?.outcome) ||
          receipt.interactionId !== attempt.payload.id || receipt.revision !== attempt.payload.revision + 1)) {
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
  stopCallbackBrowser();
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
  reportRequest += 1;
  resetCallbackLifecycle("reporting", true);
  find("report-data").hidden = true;
  find("report-status").textContent = "Run the report to apply these dates.";
});

for (const role of Object.keys(callbackLifecycle)) {
  const select = find(`${role}-callback-queue`);
  select.addEventListener("change", () => {
    const state = callbackLifecycle[role];
    const panel = find(`${role}-callback-lifecycle`);
    if (session?.role !== role || !state.range || !select.value || panel.hidden) return;
    clearCallbackLifecycleMetrics(panel, "Loading callbacks.");
    void loadCallbackLifecycleQueue(role, session, ++state.request, state.range, select.value);
  });
}

find("admin-voicemail-grants").addEventListener("change", updateVoicemailGrantControls);
bindForm("admin-voicemail-grants", async ({ reviewerId, queueId }) => {
  if (session?.role !== "admin" || !Array.isArray(voicemailGrants) || !reviewerId || !queueId) return;
  const allow = !voicemailGrantExists(reviewerId, queueId);
  try {
    const result = await request("/api/admin/voicemail/quality-queues", { reviewerId, queueId, allow });
    const { grants } = result ?? await request("/api/admin/voicemail/quality-queues");
    if (!Array.isArray(grants)) throw new RequestError(0, "Could not confirm the voicemail access change.");
    voicemailGrants = grants;
    notice(allow ? "Voicemail review access granted." : "Voicemail review access revoked.");
  } catch (error) {
    voicemailGrants = null;
    throw error;
  }
});

find("quality-evidence-form").elements.interactionId.addEventListener("change", clearQualityEvidence);
bindForm("quality-evidence-form", async ({ interactionId }) => openQualityEvidence(interactionId));
find("quality-voicemail-form").elements.interactionId.addEventListener("change", clearQualityVoicemailReview);
bindForm("quality-voicemail-form", ({ interactionId }) => openQualityVoicemail(interactionId));
find("quality-voicemail-audio").addEventListener("error", (event) => {
  if (!qualityVoicemailReview || !event.currentTarget.hasAttribute("src")) return;
  clearQualityVoicemailReview();
  find("quality-voicemail-status").textContent = "This recording could not be played. Refresh to check access.";
});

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
find("workflow-voice-run-refresh").addEventListener("click", (event) => {
  void operation(refreshWorkflowVoiceRuns, event.currentTarget);
});

find("workflow-catalog-context").addEventListener("change", showCatalogContext);
find("workflow-graph").addEventListener("input", () => {
  clearWorkflowResult();
  find("workflow-editor-status").textContent = graphIsDirty() ? "Unsaved changes." : "";
  updateWorkflowControls();
});

const previewLabels = new Map([
  ["enqueue_planned", "Enqueue planned."],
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
    const message = result.status === "enqueue_planned" && result.enqueueQueueId
      ? "Would enqueue in queue " + result.enqueueQueueId + "."
      : previewLabels.get(result.status) || "Preview finished.";
    showWorkflowResult(message, result.issues, result.trace);
  }],
  ["workflow-publish", async () => {
    if (graphIsDirty()) return;
    const data = await request(selectedWorkflowPath() + "/publish", { expectedHead: workflow.head, expectedActive: workflow.active ?? 0 });
    displayWorkflow(data);
    notice("Published local revision " + (data.publication?.number ?? data.active) + ".");
  }],
  ["workflow-publish-voice", async () => {
    if (workflow?.channel !== "voice" || workflow.role !== "standard" || graphIsDirty()) return;
    const data = await request(selectedWorkflowPath() + "/publish-voice", { expectedHead: workflow.head, expectedActive: workflow.active ?? 0 });
    displayWorkflow(data);
    notice("Published voice revision " + (data.publication?.number ?? data.active) + ".");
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
  stopBrowserRecovery();
  stopBrowserVoice();
  renderAgentVoicemail(null);
  resetQualityVoicemails();
  if (!operatorMode) await request("/api/logout", {});
  welcome(true);
  notice("Signed out.");
}, find("signout")));

find("agent-voicemail-open").addEventListener("click", openAgentVoicemail);
find("agent-callback-reserve").addEventListener("click", (event) => void changeCallbackReservation("reserve", event.currentTarget));
find("agent-callback-connect").addEventListener("click", () => void connectCallbackBrowser());
find("agent-callback-end").addEventListener("click", () => void endPhysicalCallback());
find("agent-callback-cancel").addEventListener("click", (event) => void changeCallbackReservation("cancel", event.currentTarget));
window.addEventListener("pagehide", stopCallbackBrowser);
find("agent-voicemail-audio").addEventListener("error", (event) => {
  if (!agentVoicemail || !event.currentTarget.hasAttribute("src")) return;
  renderAgentVoicemail(null);
  renderAgentVoicemail(agentSnapshot?.work);
  find("agent-voicemail-status").textContent = "This recording could not be played. Refresh to check access.";
});

find("toggle-availability").addEventListener("click", (event) => {
  if (agentSnapshot && agentFresh) {
    void changeAgent("availability", { available: !agentSnapshot.available }, event.currentTarget);
  }
});

find("work-completion-retry").addEventListener("click", (event) => {
  if (completionAttempt?.uncertain) void completeInteraction(null, event.currentTarget);
});

find("work-voice-transfer-confirm").addEventListener("click", (event) => void submitVoiceTransfer(event.currentTarget));
find("work-voice-transfer-cancel").addEventListener("click", () => closeVoiceTransferChoice(true));

find("work-disposition").addEventListener("change", (event) => {
  if (!dispositionChoiceRequired || completionAttempt || event.currentTarget.value === dispositionChoicePlaceholder) return;
  dispositionChoiceRequired = false;
  const prompt = [...event.currentTarget.options].find((option) => option.value === dispositionChoicePlaceholder);
  prompt?.remove();
  renderAgentDispositions(agentSnapshot?.work, agentSnapshot?.dispositions ?? []);
  updateAgentControls();
});

async function pollAgent(demandFresh = false) {
  if (document.hidden || session?.role !== "agent") return;
  if (busy || polling) {
    if (demandFresh) agentPollQueued = true;
    return;
  }
  const startingVersion = version;
  polling = true;
  try {
    const data = await loadAgentSnapshot();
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
    if (voiceTransferPoll === null) scheduleVoiceStatusPoll();
    if (agentPollQueued && !busy) {
      agentPollQueued = false;
      void pollAgent();
    }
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
  window.setInterval(() => void pollQualityVoicemails(), 5000);
  document.addEventListener("visibilitychange", () => {
    void pollAgent();
    if (document.hidden) maskAgentSMS();
    if (document.hidden) {
      renderAgentVoicemail(null);
      resetQualityVoicemails();
    } else {
      void pollQualityVoicemails();
    }
    if (document.hidden && session?.role === "supervisor") {
      supervisorRequest += 1;
      clearSupervisor("Refresh to load current queue activity.");
    } else {
      void pollSupervisor();
    }
    if (session?.role === "reporting" && callbackLifecycle.reporting.range) {
      if (document.hidden) {
        callbackLifecycle.reporting.request += 1;
        clearCallbackLifecycleMetrics(find("reporting-callback-lifecycle"));
      } else {
        void refreshCallbackLifecycle("reporting", true, callbackLifecycle.reporting.range);
      }
    }
  });
  window.addEventListener("pagehide", () => {
    stopBrowserRecovery();
    stopBrowserVoice();
    renderAgentVoicemail(null);
    resetQualityVoicemails();
    clearSMSSigningKey();
    clearAgentSMS();
  });
}
