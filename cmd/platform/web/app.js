"use strict";

// GUI-3. Only translate authored labels at their definitions. API values and tenant text stay intact.
const appText = globalThis.PoutineUI?.translator("app") || (source => source);

const find = (id) => document.getElementById(id);
const operatorMode = location.hostname === "127.0.0.1";
const pages = ["welcome", "system", "system-users", "system-password", "admin", "agent", "supervisor", "reporting", "quality"];
const adminSections = {
  agents: [appText("Agents"), appText("Set up the people who handle interactions.")],
  queues: [appText("Queues"), appText("Create queues and assign the agents who serve them.")],
  callbacks: [appText("Callbacks"), appText("Choose why and when agents can schedule another attempt. Refresh discards unsaved edits.")],
  interactions: [appText("Interactions"), appText("Queue synthetic interactions and review their current state.")],
  "local-sms": [appText("Local SMS"), appText("Map signed local SMS fixtures to a queue.")],
  dispositions: [appText("Dispositions"), appText("Create optional completion codes for tenant agents.")],
  operations: [appText("Operations"), appText("Manage Supervisor, Reporting and Quality accounts and queue access.")],
  workflows: [appText("Workflows"), appText("Author, preview and publish a local workflow revision.")],
  history: [appText("History"), appText("Review the latest 50 events. “Task received” confirms intake. Queue wait starts at “Interaction queued”. New events may take a moment to appear.")],
};
const stateLabels = {
  pending: appText("Waiting"),
  offered: appText("Offered"),
  connecting: appText("Connecting"),
  active: appText("In progress"),
  wrap_up: appText("Wrap-up"),
  completed: appText("Completed"),
  abandoned: appText("Abandoned"),
  voice_timed_out: appText("Call timed out"),
  interrupted: appText("Call interrupted or unclassified"),
  transferred: appText("Transferred"),
};
const eventLabels = new Map([
  ["task.received", appText("Task received")],
  ["interaction.enqueued", appText("Interaction queued")],
  ["offer.created", appText("Offer made")],
  ["offer.accepted", appText("Offer accepted")],
  ["offer.declined", appText("Offer declined")],
  ["offer.expired", appText("Offer expired")],
  ["interaction.wrap_up", appText("Wrap-up started")],
  ["interaction.completed", appText("Interaction completed")],
  ["interaction.abandoned", appText("Interaction abandoned")],
  ["interaction.voice_timed_out", appText("Voice call timed out")],
  ["interaction.interrupted", appText("Voice observation interrupted")],
  ["interaction.voice_end_unknown", appText("Voice call ended with an unclassified cause")],
  ["interaction.voice_connect_requested", appText("Agent requested a voice connection")],
  ["interaction.voice_bridged", appText("Voice call connected")],
  ["interaction.voice_connect_failed", appText("Voice connection failed")],
  ["interaction.voice_wrap_unconfirmed", appText("Voice wrap-up started after loss of call status")],
  ["interaction.voice_end_requested", appText("Agent requested to end the call")],
  ["interaction.voice_transferred", appText("Call transferred to another queue")],
  ["interaction.voice_transfer_arrived", appText("Transferred call entered the queue")],
]);
const historyTime = new Intl.DateTimeFormat(globalThis.PoutineUI?.locale, {
  year: "numeric", month: "short", day: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit", timeZoneName: "short",
});
const utcTime = new Intl.DateTimeFormat(globalThis.PoutineUI?.locale, {
  year: "numeric", month: "short", day: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit", timeZone: "UTC", timeZoneName: "short",
});
const roleLabels = { admin: appText("Admin"), agent: appText("Agent"), supervisor: appText("Supervisor"), reporting: appText("Reporting"), quality: appText("Quality") };
// A bookmark narrows which authenticated session this page may display.
// Tenant identity and role always come from the session response.
function readTenantBookmark(search) {
  const params = new URLSearchParams(search);
  if (!params.has("tenant") && !params.has("workspace")) return null;
  const tenant = params.get("tenant") || "";
  const role = params.get("workspace");
  if (params.getAll("tenant").length !== 1 || !/^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$/.test(tenant) ||
      params.getAll("workspace").length > 1 || (role !== null && !Object.hasOwn(roleLabels, role))) {
    return { invalid: true };
  }
  return { tenant, role };
}
const tenantBookmark = operatorMode ? null : readTenantBookmark(location.search);

let operatorAccount = null;
let session = null;
let positionRead = 0;
function resetPosition() {
  positionRead++;
  find("position-result").textContent = "";
  find("position-task").value = "";
}
let agentSnapshot = null;
let agentFresh = false;
let agentActionKey = "";
let callbackReservation = null;
let callbackReserveAttempt = null;
let callbackCancelAttempt = null;
let callbackBrowserAttempt = null;
let callbackBrowserExpiry = null;
let completionAttempt = null;
let callLaterAttempt = null;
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
const voiceEndUncertainMessage = appText("Could not confirm the end call request. Retry the same request.");
const voiceHoldUncertainMessage = appText("Could not confirm the hold request. Retry the same request.");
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
let agentEmail = null;
let agentVoicemail = null;
let smsBindings = [];
let smsQueues = [];
let operations = null;
let voicemailGrants = null;
let recordingGrants = null;
let playbackRead = 0;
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

async function request(path, body, token, timeout, method) {
  let headers;
  if (path === "/api/admin/setup" || path === "/api/admin/setup/preview") {
    if (session?.role !== "admin" || !session.tenantId || !session.userId) {
      throw new RequestError(401, appText("Sign in as a tenant administrator again."));
    }
    headers = reportHeaders(session);
  }
  return requestJSON(path, { body, token, timeout, method, headers });
}

async function requestJSON(path, { body, token, timeout = 10000, method = "POST", headers: extra }) {
  const headers = { Accept: "application/json", ...extra };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (token) headers.Authorization = "Bearer " + token;
  let response;
  try {
    response = await fetch(path, {
      method: body === undefined ? "GET" : method,
      headers,
      body: typeof body === "string" ? body : JSON.stringify(body),
      credentials: "same-origin",
      cache: "no-store",
      redirect: "error",
      signal: AbortSignal.timeout(timeout),
    });
  } catch {
    throw new RequestError(0, appText("Could not reach the workspace. Try again."));
  }
  if (response.status === 204) return null;
  const data = await response.json().catch(() => null);
  if (!response.ok) {
    const message = typeof data?.error === "string" ? (globalThis.PoutineUI?.error?.(data.error) ?? data.error) : appText("The request could not be completed.");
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
  window.qualityFeedback?.clear();
  window.workspaceStream?.stop();
  if (typeof clearCoreTools === "function") clearCoreTools();
  stopBrowserRecovery();
  stopBrowserVoice();
  stopCallbackBrowser();
  clearTimeout(callbackBrowserExpiry);
  callbackBrowserExpiry = null;
  browserVoiceIssue = null;
  operatorAccount = null;
  find("system-user-rows").replaceChildren();
  for (const id of ["operator-login", "provision", "system-create-user", "system-change-password"]) find(id).reset();
  window.agentPhone?.stop();
  session = null;
  window.agentDial?.clear();
  agentLease = null;
  presenceLost = false;
  find("intake-receipts").replaceChildren();
  find("intake-backlog").textContent = "";
  resetPosition();
  agentSnapshot = null;
  showCapacity(null);
  find("assignment-list").hidden = true;
  find("assignment-picker").replaceChildren();
  find("assignment-count").textContent = "";
  syncAssignedTools(null);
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
  find("callback-fault-banner").hidden = true;
  agentActionKey = "";
  completionAttempt = null;
  callLaterAttempt = null;
  resetCallbackPolicy();
  renderCallbackChoices(null);
  clearCallbackPauses("agent");
  renderAgentDispositions(null, []);
  updateCompletionControls();
  updateCallLaterControls();
  setAgentChatWork(null);
  clearAgentSMS();
  clearEmail();
  find("connector-status").replaceChildren();
  renderAgentVoicemail(null);
  version += 1;
  find("work-actions").replaceChildren();
  renderAgentCallback();
  find("tenant-rows").replaceChildren();
  find("agent-rows").replaceChildren();
  updateStationCapacity(null);
  find("queue-rows").replaceChildren();
  find("interaction-rows").replaceChildren();
  find("disposition-form").reset();
  find("disposition-rows").replaceChildren();
  resetDispositionGroups();
  resetHistory();
  operations = null;
  playbackRead++;
  setPlaybackGrants(null);
  find("admin-voicemail-grants").reset();
  find("media-grants").reset();
  find("media-grants-status").textContent = "";
  updateVoicemailGrantControls();
  find("operations-people").replaceChildren();
  find("operations-queue-options").replaceChildren();
  find("operations-user-form").reset();
  find("operations-scope-form").reset();
  find("operations-scope-status").textContent = appText("Choose a supervisor to review queue access.");
  supervisorRequest += 1;
  globalThis.workHistory?.reset();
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
  // Clear tenant-specific choices. The four authored lists are also used
  // after a sign-in on this document and have no remote loader.
  for (const select of find("admin").querySelectorAll("select")) {
    if (select.hasAttribute("data-fixed-options")) select.selectedIndex = 0;
    else select.replaceChildren();
  }
  find("tenant-label").textContent = appText("Local environment");
  find("account-label").textContent = "";
  find("workspace-name").textContent = operatorMode ? appText("System Admin") : appText("Tenant workspace");
  find("welcome-title").textContent = operatorMode ? appText("System Admin sign-in") : appText("Sign in to your workspace");
  find("welcome-copy").textContent = operatorMode
    ? appText("Enter your System Admin username and password.")
    : appText("Enter your tenant sign-in name and account credentials.");
  find("operator-login").hidden = !operatorMode;
  find("tenant-login").hidden = operatorMode;
  if (tenantBookmark) {
    const login = find("tenant-login");
    if (tenantBookmark.invalid) {
      login.hidden = true;
      find("welcome-title").textContent = appText("Invalid workspace link");
      find("welcome-copy").textContent = appText("Check the tenant name and workspace in the link. ");
    } else {
      const input = login.elements.tenant;
      input.defaultValue = input.value = tenantBookmark.tenant;
      input.readOnly = true;
      find("welcome-title").textContent = tenantBookmark.role
        ? appText("Sign in to the {role} workspace").replace("{role}", roleLabels[tenantBookmark.role])
        : appText("Sign in to the workspace");
      find("welcome-copy").textContent = appText("Use your account for ") + tenantBookmark.tenant + ". ";
    }
    const general = document.createElement("a");
    general.href = "/";
    general.textContent = appText("Open general sign-in");
    find("welcome-copy").append(general);
  }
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
  if (session?.role === "admin") updateVoicemailGrantControls();
  updateAgentSMSControls();
  notice();
  try {
    await action();
  } catch (error) {
    if (error.status === 401 && (session || operatorAccount)) {
      welcome(true);
      notice(appText("Your access has ended. Sign in again."), true);
    } else {
      notice(error instanceof RequestError ? error.message : appText("The workspace could not complete the request."), true);
    }
  } finally {
    busy = false;
    if (control) control.disabled = false;
    if (session?.role === "admin") {
      updateIntakeControls();
      find("create-agent").querySelector("button[type=submit]").disabled = !stationCapacity.available;
    }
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
  const placeholder = new Option(records.length ? appText("Choose ") + empty : appText("No options available"), "");
  placeholder.disabled = true;
  select.append(placeholder);
  for (const record of records) select.append(new Option(label(record), record.id));
  select.value = records.some((record) => record.id === selected) ? selected : "";
}

function tenantRows(data) {
  setRows("tenant-rows", data?.tenants ?? [], (tenant) => [tenant.name, tenant.slug], appText("No tenants have been created."));
}

async function refreshOperator() {
  tenantRows(await request("/api/tenants"));
}

async function refreshSystemUsers() {
  const { users } = await request("/api/system/users");
  setRows("system-user-rows", users ?? [], (user) => [
    user.username, user.mustChange ? appText("Change required") : appText("Set"),
  ], appText("No admin users found."));
}

async function systemSection(page, moveFocus = true) {
  const required = operatorAccount.mustChange;
  if (required) page = "system-password";
  const sections = [["system", appText("Tenants")], ["system-users", appText("Admin users")], ["system-password", appText("Change password")]];
  navigation(required ? [] : sections.map(([id, label]) => [
    id, label, id === page ? null : () => void operation(() => systemSection(id)),
  ]));
  for (const id of ["provision", "system-create-user", "system-change-password"]) find(id).reset();
  find("system-password-help").textContent = required
    ? appText("Enter your temporary password as the current password, then choose a new one to continue.")
    : appText("Choose a new password for your System Admin account.");
  show(page, moveFocus);
  if (page === "system") await refreshOperator();
  if (page === "system-users") await refreshSystemUsers();
}

async function openSystem(account, moveFocus) {
  operatorAccount = account;
  find("tenant-label").textContent = appText("Provider console");
  find("account-label").textContent = account.username;
  find("workspace-name").textContent = appText("System Admin");
  await systemSection("system", moveFocus);
}

function adminSection(section, moveFocus = false) {
  clearSMSSigningKey();
  adminPage = section;
  if (section === "history") void openCoreTools();
  else clearCoreTools();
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

function intakeProblem(queueId, externalId, subject) {
  if (!queueId) return appText("Choose a queue first.");
  if (!externalId.trim() || !subject.trim()) return appText("Enter an external ID and subject.");
  if (/^(chat|sms|voice|voicemail|callback|mailbox|whatsapp|customapi|campaign):/i.test(externalId.trim())) {
    return appText("Use an external ID without a reserved channel prefix.");
  }
  const encoder = new TextEncoder();
  if (encoder.encode(externalId.trim()).length > 120 || encoder.encode(subject.trim()).length > 200) {
    return appText("Use at most 120 bytes for the external ID and 200 bytes for the subject.");
  }
  return "";
}

function updateIntakeControls() {
  const form = find("create-interaction");
  const {queueId, externalId, subject} = form.elements;
  const problem = intakeProblem(queueId.value, externalId.value, subject.value);
  find("intake-prerequisites").textContent = problem;
  form.querySelector("button[type=submit]").disabled = busy || Boolean(problem);
}

function agentStationCapacity(data) {
  const used = data?.stationCount;
  const limit = data?.stationLimit;
  if (!Number.isSafeInteger(used) || !Number.isSafeInteger(limit) || used < 0 || limit < 0) {
    return {available:false, message:appText("Refresh to check station capacity before creating an agent.")};
  }
  const message = used + appText(" of ") + limit + appText(" agent stations in use. ");
  return {available: used < limit, message: message + (used < limit
    ? appText("Creating an agent reserves a station. Phone registration is separate.")
    : appText("Ask System Admin to raise the limit or remove an unused agent account first."))};
}

let stationCapacity = agentStationCapacity(null);
function updateStationCapacity(data) {
  stationCapacity = agentStationCapacity(data);
  find("station-usage").textContent = stationCapacity.message;
  find("create-agent").querySelector("button[type=submit]").disabled = busy || !stationCapacity.available;
}

function agentRemoval(agent, enabled) {
  if (!enabled) return appText("Active");
  const action = document.createElement("button");
  action.type = "button";
  action.className = "secondary";
  action.textContent = appText("Remove agent");
  action.setAttribute("aria-label", appText("Remove agent ") + agent.email);
  action.disabled = !agent.removable;
  if (action.disabled) {
    const reason = document.createElement("span");
    reason.append(action, appText(" Finish assigned work and quality follow-ups, reconcile pending calls and ask the operator to drain any transfer route for this agent."));
    return reason;
  }
  action.addEventListener("click", () => {
    if (!window.confirm(appText("Remove ") + agent.email + appText("? This ends access and releases their station. History and the email reservation are retained."))) return;
    void operation(async () => {
      await request("/api/admin/workspaces/" + agent.id + "/remove", {workspace:"agent"});
      await refreshAdmin();
      notice(appText("Agent removed and station released."));
    }, action);
  });
  return action;
}

function renderAdmin(data) {
  find("intake-backlog").textContent = data?.waitingIntake > 0
    ? data.waitingIntake + appText(" awaiting queue admission. Oldest receipt ") + data.oldestIntakeId + appText(". Refresh to check progress.")
    : "";
  const agents = data?.agents ?? [];
  const queues = data?.queues ?? [];
  const interactions = data?.interactions ?? [];
  const queueNames = new Map(queues.map((queue) => [queue.id, queue.name]));
  const agentName = (agent) => agent.displayName || agent.email;
  updateStationCapacity(data);
  setRows("agent-rows", agents, (agent) => [agentName(agent), agent.email, agent.stationId || appText("Unavailable"),
    agentRemoval(agent, data.lifecycleEnabled)], appText("No agents have been created."));
  setRows("queue-rows", queues, (queue) => [queue.name], appText("No queues have been created."));
  setRows("interaction-rows", interactions, (interaction) => {
    const state = document.createElement("span");
    state.className = "state";
    state.dataset.tone = interaction.voiceEndPending ? "amber" : stateTone(interaction.state);
    state.textContent = interaction.voiceEndPending ? appText("Ending") : stateLabels[interaction.state] || interaction.state;
    const disposition = interaction.disposition;
    const code = disposition ? disposition.label + " · " + disposition.id : "—";
    return [interaction.subject, queueNames.get(interaction.queueId) || appText("Unavailable"), state, code];
  }, appText("No interactions have been queued."));
  fillSelect(find("assign-agent").elements.queueId, queues, (queue) => queue.name, appText("a queue"));
  fillSelect(find("assign-agent").elements.agentId, agents, (agent) => agentName(agent) + " · " + agent.email, appText("an agent"));
  fillSelect(find("create-interaction").elements.queueId, queues, (queue) => queue.name, appText("a queue"));
  updateIntakeControls();
  fillSelect(find("create-chat-invite").elements.queueId, queues, (queue) => queue.name, appText("a queue"));
}

let adminRead = 0;
async function refreshAdmin() {
  const account = session;
  const read = ++adminRead;
  const data = await request("/api/admin");
  if (read === adminRead && account === session && account?.role === "admin") renderAdmin(data);
}

async function trackReceipt(account, receipt, row) {
  const current = () => account === session && account?.role === "admin" && row.isConnected;
  if (!current()) return;
  const label = appText("Receipt ") + receipt.id;
  let delay = 2000;
  try {
    if (!document.hidden) {
      const result = await request("/api/admin/intake/" + encodeURIComponent(receipt.id));
      if (!current()) return;
      if (result?.id !== receipt.id || !result.state) throw new Error(appText("Invalid receipt"));
      if (result.state !== "received") {
        row.textContent = label + appText(" queued. Latest state: ") + (stateLabels[result.state] || result.state) + ".";
        await refreshAdmin();
        return;
      }
      row.textContent = label + appText(" received. Waiting for the queue.");
    }
  } catch (error) {
    if (!current()) return;
    if ([401, 403, 404].includes(error.status)) {
      row.textContent = label + appText(" could not be verified. Check your access.");
      return;
    }
    delay = 5000;
    row.textContent = label + appText(" received. Retrying status check.");
  }
  setTimeout(() => void trackReceipt(account, receipt, row), delay);
}

let historyRead = 0;
function resetHistory() {
  historyRead++;
  find("history-rows").replaceChildren();
  const table = find("history-table");
  table.hidden = true;
  table.removeAttribute("aria-busy");
  find("history-status").textContent = appText("Refresh to load history.");
}

async function refreshHistory() {
  const account = session;
  if (account?.role !== "admin") return;
  const read = ++historyRead;
  const current = () => read === historyRead && account === session && account.role === "admin";
  const status = find("history-status");
  const table = find("history-table");
  status.textContent = appText("Loading routing history.");
  table.setAttribute("aria-busy", "true");
  try {
    const data = await request("/api/admin/history");
    if (!current()) return;
    const events = data?.events ?? [];
    setRows("history-rows", events, (event) => {
      const interaction = document.createElement("code");
      interaction.textContent = event.interactionId;
      const timestamp = new Date(event.occurredAt);
      const time = document.createElement("time");
      time.dateTime = event.occurredAt;
      time.textContent = historyTime.format(timestamp);
      const label = event.kind === "interaction.callback_platform_fault_deferred" ? appText("Warning: callback deferred after a platform fault") : event.callbackReason ? appText("Call Later · ") + event.callbackReason + (event.hasNote ? appText(" · Note added") : "") :
        callbackHistoryLabels.get(event.kind) || eventLabels.get(event.kind) || appText("Routing event");
      return [event.variablesFailed ? label + appText(" (Error saving callback variables)") : label, interaction, event.revision, time];
    }, appText("No routing events have arrived yet."));
    table.hidden = events.length === 0;
    status.textContent = events.length === 0
      ? appText("No routing events have arrived yet.")
      : events.length + (events.length === 1 ? appText(" event shown.") : appText(" events shown.")) + appText(" Times use your local time zone.");
  } catch (error) {
    if (!current()) return;
    status.textContent = table.hidden
      ? appText("Could not load routing history. Refresh to try again.")
      : appText("Displayed events may be stale. Refresh to try again.");
    throw error;
  } finally {
    if (current()) table.removeAttribute("aria-busy");
  }
}

const callbackPolicyPath = "/api/admin/callback-policy";
let bookingGeneration = 0;
const bookingQueue = find("booking-queue");
const bookingList = find("booking-list");
const bookingStatus = find("booking-status");
const bookingNext = find("booking-next");
const bookingRefresh = find("booking-refresh");
const bookingsPath = "/api/admin/callback-bookings";
function resetBookings(queues = []) {
  bookingGeneration++;
  bookingList.replaceChildren();
  bookingQueue.replaceChildren(new Option(appText("Select a queue"), ""), ...queues.map(q => new Option(q.name, q.id)));
  bookingQueue.disabled = queues.length === 0;
  bookingRefresh.disabled = true;
  bookingNext.hidden = true;
  bookingStatus.textContent = queues.length ? "" : appText("No queues available.");
}
async function readBookings(after = "") {
  const generation = ++bookingGeneration;
  const account = session;
  const queueId = bookingQueue.value;
  bookingList.replaceChildren();
  bookingStatus.textContent = "";
  bookingNext.hidden = true;
  bookingRefresh.disabled = !queueId;
  if (!queueId || account?.role !== "admin") return;
  const current = () => session === account && generation === bookingGeneration && bookingQueue.value === queueId;
  bookingStatus.textContent = appText("Loading bookings…");
  try {
    const page = await request(bookingsPath + "?queueId=" + encodeURIComponent(queueId) + (after ? "&after=" + encodeURIComponent(after) : ""));
    if (!current()) return;
    const labels = {scheduled: appText("Scheduled"), due: appText("Due"), admitted: appText("Admitted"), cancelled: appText("Cancelled")};
    for (const item of page.items) {
      const row = document.createElement("li");
      row.className = "form-stack";
      const label = document.createElement("span");
      const heading = item.bookedFor.replace("T", " ").replace(/Z$/, " UTC") + " · " + item.requestId.slice(0, 8);
      label.textContent = heading + " · " + labels[item.state];
      row.append(label);
      bookingList.append(row);
      if (item.state !== "scheduled") continue;
      const button = document.createElement("button");
      button.type = "button";
      button.className = "secondary";
      button.textContent = appText("Cancel booking");
      button.setAttribute("aria-label", appText("Cancel booking ") + heading);
      row.append(button);
      button.onclick = async () => {
        if (!current() || !window.confirm(appText("Cancel the booking for ") + heading + appText("? This cannot be undone."))) return;
        button.disabled = true;
        bookingStatus.textContent = appText("Cancelling booking…");
        try {
          await request(bookingsPath + "/cancel", {queueId, requestId: item.requestId, bookedFor: item.bookedFor});
          if (!current()) return;
          label.textContent = heading + appText(" · Cancelled");
          button.remove();
          bookingStatus.textContent = appText("Booking cancelled for ") + heading + ".";
        } catch (error) {
          if (!current()) return;
          bookingStatus.textContent = error.status === 409 ? appText("This booking changed or became due. Refresh bookings.") : appText("Cancellation unconfirmed. Refresh bookings to check its status.");
        }
        bookingStatus.focus();
      };
    }
    bookingStatus.textContent = page.items.length ? appText("Showing ") + page.items.length + appText(" bookings in UTC.") : appText("No bookings in this queue.");
    bookingNext.hidden = !page.more;
    bookingNext.onclick = () => readBookings(page.items.at(-1).requestId);
    if (after) bookingStatus.focus();
  } catch {
    if (current()) bookingStatus.textContent = appText("Could not load bookings. Refresh to try again.");
  }
}
bookingQueue.onchange = () => readBookings();
bookingRefresh.onclick = () => readBookings();
let callbackDraft = null;
function resetCallbackPolicy() {
  resetBookings();
  resetAlertRules();
  callbackDraft = null;
  find("callback-policy-status").textContent = "";
  find("callback-policy-editor").replaceChildren();
  find("callback-policy-fields").disabled = true;
}
async function refreshCallbackPolicy() {
  const account = session;
  resetCallbackPolicy();
  const [policy, directory] = await Promise.all([request(callbackPolicyPath), request("/api/admin")]);
  if (session === account && session?.role === "admin") {
    renderCallbackPolicy(policy, directory);
    resetBookings(directory.queues || []);
    await refreshAlertRules(directory);
  }
}

function renderCallbackPolicy(policy, directory) {
  const editor = find("callback-policy-editor");
  editor.replaceChildren();
  callbackDraft = { policy, directory };
  find("callback-policy-fields").disabled = false;
  find("callback-policy-status").textContent = appText("Revision ") + policy.revision + appText(". Queue and agent permissions must both allow a choice.");
  function element(tag, parent, text, className) {
    const node = document.createElement(tag);
    if (text) node.textContent = text;
    if (className) node.className = className;
    parent.append(node);
    return node;
  }
  function button(parent, label, action) {
    const node = element("button", parent, label, "secondary");
    node.type = "button";
    node.addEventListener("click", action);
    return node;
  }
  function check(parent, label, value, update) {
    const node = element("input", element("label", parent, label, "queue-option"));
    node.parentElement.prepend(node);
    node.type = "checkbox";
    node.checked = value;
    node.onchange = () => update(node.checked);
  }
  function section(parent, label) {
    const details = element("details", parent);
    element("summary", details, label);
    return element("div", details, "", "stack");
  }
  const ordered = [];
  function membership(parent, label, choices, ids) {
    const box = element("fieldset", parent, "", "queue-grants");
    element("legend", box, label);
    const rows = element("div", box);
    function draw() {
      rows.replaceChildren();
      if (!parent.parentElement.open) return;
      const active = choices.filter(item => !item.deleted);
      if (!active.length) rows.textContent = appText("None configured.");
      const move = (from, to) => {
        ids.splice(to, 0, ...ids.splice(from, 1));
        draw();
        rows.children[to]?.querySelector("input")?.focus();
      };
      let dragged = null;
      const byID = new Map(active.map(item => [item.id, item]));
      for (const id of [...ids, ...active.filter(item => !ids.includes(item.id)).map(item => item.id)]) {
        const item = byID.get(id);
        if (!item) continue;
        const row = element("div", rows, "", "actions");
        const index = ids.indexOf(id);
        check(row, item.name || appText("Unnamed"), index >= 0, on => {
          if (on) ids.push(id);
          else ids.splice(index, 1);
          draw();
          rows.children[on ? ids.length - 1 : index]?.querySelector("input")?.focus();
        });
        if (index < 0) continue;
        if (index > 0) button(row, appText("Up"), () => move(index, index - 1));
        if (index + 1 < ids.length) button(row, appText("Down"), () => move(index, index + 1));
        row.draggable = true;
        row.ondragstart = event => { dragged = index; event.dataTransfer.setData("text/plain", id); };
        row.ondragend = () => { dragged = null; };
        row.ondragover = event => { if (dragged !== null) event.preventDefault(); };
        row.ondrop = event => {
          event.preventDefault();
          if (dragged !== null) move(dragged, index);
        };
      }
    }
    ordered.push({ draw, choices, ids });
    parent.parentElement.addEventListener("toggle", draw);
    draw();
  }
  policy.reasons ||= [];
  policy.lists ||= [];
  policy.queues ||= [];
  function registry(items, list) {
    element("h3", editor, list ? appText("Reason lists") : appText("Reasons"));
    const entries = element("div", editor, "", "stack");
    function add(item, fresh) {
      if (item.deleted) return;
      const panel = section(entries, item.name || (list ? appText("New reason list") : appText("New reason")));
      const name = element("input", element("label", panel, list ? appText("Reason list name") : appText("Reason name")));
      name.maxLength = 100;
      name.required = true;
      name.value = item.name;
      name.oninput = () => {
        item.name = name.value.trim();
        panel.previousElementSibling.textContent = item.name || appText("Unnamed");
        for (const group of ordered) if (group.choices === items) group.draw();
      };
      const tags = element("input", element("label", panel, appText("Tags (comma separated)")));
      tags.value = (item.tags || []).join(", ");
      tags.oninput = () => { item.tags = tags.value.split(",").map(s => s.trim()).filter(Boolean); };
      if (list) membership(panel, appText("Reasons in order"), policy.reasons, item.reasonIds ||= []);
      button(panel, list ? appText("Retire reason list") : appText("Retire reason"), () => {
        if (fresh) items.splice(items.indexOf(item), 1);
        else item.deleted = true;
        for (const group of ordered) if (group.choices === items) {
          const index = group.ids.indexOf(item.id);
          if (index >= 0) group.ids.splice(index, 1);
          group.draw();
        }
        panel.parentElement.remove();
      });
      if (fresh) {
        panel.parentElement.open = true;
        name.focus();
      }
    }
    items.forEach(item => add(item, false));
    button(editor, list ? appText("Add reason list") : appText("Add reason"), () => {
      const item = { id: crypto.randomUUID(), name: "", tags: [], deleted: false };
      items.push(item);
      add(item, true);
    });
  }
  registry(policy.reasons, false);
  registry(policy.lists, true);
  element("h3", editor, appText("Queue choices"));
  element("p", editor, appText("List reasons appear before direct reasons. Drag selected rows or use Up and Down to set their order."), "hint");
  const grants = [["allowFreeText","freeTextAgents",appText("Other reason")], ["allowNote","noteAgents",appText("Callback note")],
    ["allowCustomTime","customTimeAgents",appText("Choose time")]];
  for (const queue of directory.queues || []) {
    const panel = section(editor, queue.name);
    let config = policy.queues.find(row => row.queueId === queue.id);
    if (!config) {
      config = { queueId: queue.id, allowFreeText: false, allowNote: false, allowCustomTime: false };
      policy.queues.push(config);
    }
    membership(panel, appText("Reason lists"), policy.lists, config.listIds ||= []);
    membership(panel, appText("Direct reasons"), policy.reasons, config.reasonIds ||= []);
    for (const [key,,label] of grants) check(panel, label, config[key], on => { config[key] = on; });
  }
  element("h3", editor, appText("Agent permissions"));
  for (const agent of directory.agents || []) {
    const panel = section(editor, agent.displayName || agent.email);
    for (const [,key,label] of grants) {
      const ids = policy[key] ||= [];
      check(panel, label, ids.includes(agent.id), on => {
        if (on) ids.push(agent.id);
        else ids.splice(ids.indexOf(agent.id), 1);
      });
    }
  }
}
bindForm("callback-policy-form", async () => {
  if (!callbackDraft || session?.role !== "admin") return;
  const draft = callbackDraft;
  find("callback-policy-fields").disabled = true;
  try {
    const saved = await request(callbackPolicyPath, draft.policy, undefined, 10000, "PUT");
    if (draft !== callbackDraft) return;
    renderCallbackPolicy(saved, draft.directory);
    notice(appText("Callback policy saved."));
  } catch (error) {
    if (draft === callbackDraft) {
      find("callback-policy-fields").disabled = false;
      if (error.status === 409) find("callback-policy-status").textContent = appText("Policy changed. Refresh before reapplying your edits.");
    }
    throw error;
  }
});

const alertRulePath = "/api/admin/callback-alerts";
const alertForm = find("callback-alert-form");
const alertFields = find("callback-alert-fields");
const alertStatus = find("callback-alert-status");
let alertLibrary = null;
function resetAlertRules() {
  alertLibrary = null;
  alertFields.disabled = alertFields.hidden = true;
  alertForm.reset();
  alertForm.elements.binding.replaceChildren();
  alertForm.elements.workflowId.replaceChildren();
  alertStatus.textContent = find("callback-alert-version").textContent = "";
}
async function refreshAlertRules(directory) {
  const account = session;
  resetAlertRules();
  alertStatus.textContent = appText("Loading alert rules.");
  try {
    const data = await request(alertRulePath);
    if (account !== session) return;
    if (!data.bindings?.length) {
      alertStatus.textContent = appText("No callback-enabled voice bindings are available.");
      return;
    }
    const library = await request(workflowPath);
    if (account !== session) return;
    const choices = (library.workflows || []).filter(w => w.channel === "digital" && w.role === "callbackAlert" && w.active > 0);
    if (!choices.length) {
      alertStatus.textContent = appText("Publish a digital callback alert in Workflows to configure rules.");
      return;
    }
    const queues = new Map((directory.queues || []).map(q => [q.id, q.name]));
    const f = alertForm.elements;
    f.trigger.replaceChildren(new Option(appText("Queue position"), "position"), new Option(appText("Estimated wait (minutes)"), "estimated_wait"));
    for (const row of data.bindings) f.binding.append(new Option((queues.get(row.queue) || row.queue) + " · " + row.binding, row.binding));
    fillSelect(f.workflowId, choices, w => w.name + appText(" · revision ") + w.active, appText("a workflow"));
    alertLibrary = { rules: data.rules || [], choices };
    alertFields.hidden = alertFields.disabled = false;
    alertStatus.textContent = appText("Changing the binding or trigger discards unsaved rule edits.");
    selectAlertRule();
  } catch (error) {
    if (error.status === 401) throw error;
    if (account === session) alertStatus.textContent = error.status === 404 ?
      appText("Alert rules are unavailable on this installation.") : appText("Unable to load alert rules. Refresh to retry.");
  }
}
function currentAlertRule() {
  const f = alertForm.elements;
  return alertLibrary.rules.find(r => r.binding === f.binding.value && r.trigger === f.trigger.value);
}
function updateThresholdFields() {
  const f = alertForm.elements;
  for (const key of ["workflowThreshold", "campaignThreshold", "threshold", "variable"]) {
    const input = f[key];
    input.disabled = key.endsWith("Threshold") ? !f.standard.checked : f.standard.checked;
    input.parentElement.hidden = input.disabled;
    if (input.type === "number") input.max = f.trigger.value === "position" ? 10000 : 1440;
  }
}
alertForm.elements.standard.onchange = updateThresholdFields;
const weeklyList = find("callback-weekly-list");
function addWeeklyInterval(interval = { day: 1, start: "09:00", end: "17:00" }) {
  const row = document.createElement("fieldset");
  row.className = "form-stack";
  const day = document.createElement("select");
  for (const [index, name] of [appText("Monday"),appText("Tuesday"),appText("Wednesday"),appText("Thursday"),appText("Friday"),appText("Saturday"),appText("Sunday")].entries())
    day.append(new Option(name, String(index + 1)));
  day.value = String(interval.day);
  const opens = document.createElement("input");
  for (const [text, field] of [[appText("Day"), day], [appText("Opens"), opens], [appText("Closes"), document.createElement("input")]]) {
    const label = document.createElement("label");
    if (field !== day) {
      field.value = field === opens ? interval.start : interval.end;
      field.pattern = field === opens ? "([01][0-9]|2[0-3]):[0-5][0-9]" : "(([01][0-9]|2[0-3]):[0-5][0-9]|24:00)";
      field.title = appText("Enter a time in HH:MM format");
      field.required = true;
    }
    label.append(text, field);
    row.append(label);
  }
  const overnight = document.createElement("input");
  overnight.type = "checkbox";
  overnight.checked = Boolean(interval.overnight);
  const label = document.createElement("label");
  label.className = "queue-option";
  label.append(overnight, appText("Closes the next day"));
  row.append(label);
  const remove = document.createElement("button");
  remove.type = "button";
  remove.textContent = appText("Remove interval");
  remove.onclick = () => {
    row.remove();
    find("callback-weekly-add").disabled = false;
    find("callback-weekly-add").focus();
  };
  row.append(remove);
  weeklyList.append(row);
  find("callback-weekly-add").disabled = weeklyList.children.length >= 56;
  return day;
}
function toggleWeeklyHours() {
  const panel = find("callback-weekly");
  panel.hidden = panel.disabled = !alertForm.elements.weekly.checked;
  if (!panel.hidden && !weeklyList.children.length) addWeeklyInterval();
}
find("callback-weekly-add").onclick = () => addWeeklyInterval().focus();
alertForm.elements.weekly.onchange = toggleWeeklyHours;
function selectAlertRule() {
  const rule = currentAlertRule(), f = alertForm.elements;
  weeklyList.replaceChildren();
  find("callback-weekly-add").disabled = false;
  f.weekly.checked = Boolean(rule?.weekly);
  f.weeklyHolidays.value = (rule?.weekly?.holidays || []).join(", ");
  f.weeklyZone.value = rule?.weekly?.zone || Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  for (const interval of rule?.weekly?.intervals || []) addWeeklyInterval(interval);
  toggleWeeklyHours();
  f.standard.checked = Boolean(rule?.standard);
  f.workflowVariable.value = rule?.workflowVariable || "";
  f.workflowThreshold.value = rule?.workflowThreshold || "";
  f.campaignThreshold.value = rule?.campaignThreshold || "";
  updateThresholdFields();
  f.threshold.value = rule?.threshold ?? 1;
  f.workflowId.value = rule?.workflowId || "";
  f.variable.value = rule?.variable || "";
  f.continueAfterPause.checked = Boolean(rule?.continueAfterPause);
  f.enabled.checked = Boolean(rule?.enabled);
  f.minutesBeforeClose.value = rule?.minutesBeforeClose ?? 0;
  for (const key of ["opens","closes"]) {
    const date = new Date(rule?.[key]);
    f[key].value = rule ? new Date(date.getTime()-date.getTimezoneOffset()*60000).toISOString().slice(0,-1) : "";
  }
  find("callback-alert-version").textContent = rule ?
    appText("Version ") + rule.version + appText(" · Pinned revision ") + rule.revision + appText(" · Incomplete runs ") + (rule.incomplete ?? 0) : appText("New rule");
}
alertForm.elements.binding.onchange = alertForm.elements.trigger.onchange = selectAlertRule;
bindForm("callback-alert-form", async data => {
  if (!alertLibrary || session?.role !== "admin") return;
  const previous = currentAlertRule();
  let weekly;
  if (data.weekly) {
    const holidays = [...new Set(data.weeklyHolidays.split(/[,\n]/).map(s => s.trim()).filter(Boolean))];
    if (holidays.length > 366 || holidays.some(s => !/^\d{4}-\d{2}-\d{2}$/.test(s) ||
        !Number.isFinite(Date.parse(s)) || new Date(s).toISOString().slice(0,10) !== s)) {
      notice(appText("Enter up to 366 valid closed dates in YYYY-MM-DD format."), true);
      return;
    }
    weekly = { zone: data.weeklyZone.trim(), holidays, intervals: Array.from(weeklyList.children, row => {
      const [day, start, end, overnight] = row.elements;
      return { day: Number(day.value), start:start.value, end:end.value, overnight:overnight.checked };
    }) };
    const minute = s => Number(s.slice(0,2))*60 + Number(s.slice(3));
    const spans = weekly.intervals.map(a => [a.day*1440+minute(a.start), (a.day+Number(a.overnight))*1440+minute(a.end)]);
    if (!spans.length || spans.some(([start,end], i) => start >= end || end-start > 1440 ||
        (weekly.intervals[i].overnight && end-start === 1440) ||
        spans.slice(i+1).some(([b,c]) => [-10080,0,10080].some(offset => start < c+offset && end > b+offset)))) {
      notice(appText("Add at least one interval without overlap. For overnight hours, select Closes the next day and use an earlier closing time."), true);
      return;
    }
  }
  const workflow = alertLibrary.choices.find(w => w.id === data.workflowId);
  const opens = new Date(data.opens), closes = new Date(data.closes);
  if (!workflow || !(opens.getTime()+Number(data.minutesBeforeClose)*60000 < closes.getTime())) {
    notice(appText("Choose a published workflow and a closing time after the opening time and margin."), true);
    return;
  }
  const library = alertLibrary;
  alertFields.disabled = true;
  try {
    const saved = await request(alertRulePath, {
      binding:data.binding, trigger:data.trigger, threshold:Number(data.threshold || 1), variable:(data.variable || "").trim(),
      weekly, standard:Boolean(data.standard), workflowVariable:data.workflowVariable.trim(),
      workflowThreshold:Number(data.workflowThreshold || 0), campaignThreshold:Number(data.campaignThreshold || 0),
      minutesBeforeClose:Number(data.minutesBeforeClose), continueAfterPause:Boolean(data.continueAfterPause),
      enabled:Boolean(data.enabled), workflowId:workflow.id, revision:workflow.active,
      version:previous?.version ?? 0, opens:opens.toISOString(), closes:closes.toISOString()
    });
    if (library !== alertLibrary) return;
    if (previous) Object.assign(previous,saved);
    else library.rules.push(saved);
    selectAlertRule();
    notice(appText("Callback alert rule saved."));
  } catch (error) {
    if (error.status === 409) alertStatus.textContent = appText("Rule or binding changed. Refresh before reapplying edits.");
    throw error;
  } finally {
    if (library === alertLibrary) alertFields.disabled = false;
  }
});

function refreshCurrentAdmin() {
  if (adminPage === "callbacks") return refreshCallbackPolicy();
  if (adminPage === "history") {
    void openCoreTools();
    return refreshHistory();
  }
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
  setRows("disposition-rows", codes, (item) => [item.id, item.label], appText("No disposition codes have been created."));
  const labels = new Map(codes.map((item) => [item.id, item.label]));
  setRows("disposition-group-rows", items, (item) => [
    item.name, item.memberIds.map((id) => labels.get(id) || id).join(", "),
  ], appText("No disposition groups have been created."));
  const groupForm = find("disposition-group-form");
  const checked = new Set(new FormData(groupForm).getAll("memberId"));
  setDispositionChecks("disposition-member-options", codes, "memberId", checked, (code) => code.label + " · " + code.id);
  find("disposition-member-status").textContent = codes.length ? "" : appText("Create a code before creating a group.");
  updateDispositionMemberControls();
  const pick = find("disposition-queue-form").elements.queueId;
  fillSelect(pick, queues, (queue) => queue.name, appText("a queue"));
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
  find("disposition-queue-status").textContent = appText("Choose a queue to review its disposition groups.");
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
    ? appText("Queue groups changed. Reload them before saving. Your selections are still visible.")
    : dispositionAssignment.incomplete
      ? appText("Refresh the group catalog before changing this queue.")
      : groupIds.length ? appText("Current queue policy loaded.") : appText("No groups are assigned. The queue offers all codes."));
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
    throw new RequestError(0, appText("Could not confirm the queue's group configuration."));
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
  status.textContent = appText("Loading queue groups.");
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
      notice(appText("Your access has ended. Sign in again."), true);
    } else {
      status.textContent = appText("Could not load queue groups. Reload to try again.");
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
    binding.account, binding.destination, queueNames.get(binding.queueId) || appText("Unavailable"),
    binding.allowReplies ? appText("Enabled") : appText("Disabled"),
  ], appText("No local SMS bindings have been created."));
  fillSelect(find("sms-binding-form").elements.queueId, smsQueues, (queue) => queue.name, appText("a queue"));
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
    appText("No Supervisor or Reporting accounts have been created."));
  const select = find("operations-scope-form").elements.supervisorId;
  fillSelect(select, people.filter((person) => person.role === "supervisor"), name, appText("a supervisor"));
  renderOperationsScope();
  const grant = find("admin-voicemail-grants");
  setPlaybackGrants(null);
  fillSelect(grant.elements.queueId, data.queues ?? [], (queue) => queue.name, appText("a queue"));
  const media = find("media-grants").elements;
  fillSelect(media.queue, data.queues ?? [], (q) => q.name, appText("a queue"));
  media.mode.onchange = () => {
    const role = media.mode.value === "survey" ? "quality" : "supervisor";
    fillSelect(media.user, people.filter(p => p.role === role), name, role === "quality" ? appText("a reviewer") : appText("a supervisor"));
    find("media-grants-status").textContent = "";
  };
  media.mode.onchange();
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
    status.textContent = appText("Choose a supervisor to review queue access.");
    return;
  }
  const queues = operations?.queues ?? [];
  status.textContent = queues.length ? "" : appText("No queues are available.");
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
  const viewer = session;
  const read = ++playbackRead;
  const data = await request("/api/admin/operations");
  if (session !== viewer || read !== playbackRead) return;
  renderOperations(data);
  const list = find("connector-status");
  list.replaceChildren();
  try {
    const state = await request("/api/admin/connectors");
    if (session !== viewer || read !== playbackRead) return;
    for (const [key, label] of [["mail",appText("Email")], ["whatsapp",appText("WhatsApp intake")], ["customApi",appText("Custom API intake")]]) {
      const row = document.createElement("li");
      row.textContent = label + " — " + (state[key] || appText("unavailable"));
      list.append(row);
    }
  } catch (error) {
    if (error.status === 401) throw error;
    if (viewer !== session || read !== playbackRead) return;
    list.textContent = appText("Channel status is unavailable. Refresh to try again.");
  }
  try {
    const snapshot = await loadPlaybackGrants(viewer, read);
    if (!snapshot || session !== viewer || read !== playbackRead) return;
    setPlaybackGrants(snapshot);
  } catch (error) {
    if (viewer !== session || read !== playbackRead) return;
    if (error.status === 401) throw error;
  }
  updateVoicemailGrantControls();
}

function setPlaybackGrants(snapshot) {
  voicemailGrants = Array.isArray(snapshot?.grants) ? snapshot.grants : null;
  recordingGrants = Array.isArray(snapshot?.recordingGrants) ? snapshot.recordingGrants : null;
  const people = operations?.people?.filter(p => p.role === "quality") ?? [];
  const names = new Map(people.map(p => [p.id, p.displayName || p.email]));
  // Deactivated reviewers disappear from the roster. Preserve only the
  // references an Admin still needs to remove their residual permissions.
  for (const { reviewerId } of [...(voicemailGrants ?? []), ...(recordingGrants ?? [])]) {
    if (!names.has(reviewerId)) names.set(reviewerId, appText("Unavailable reviewer · ") + reviewerId);
  }
  fillSelect(find("admin-voicemail-grants").elements.reviewerId,
    Array.from(names, ([id, label]) => ({id, label})), p => p.label, appText("a reviewer"));
}

// Build the whole view off screen. An incomplete or superseded response
// cannot authorize a grant or hide a revoke action.
async function loadPlaybackGrants(account, read) {
  const path = "/api/admin/voicemail/quality-queues";
  const uuid = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/;
  const valid = id => uuid.test(id) && id !== "00000000-0000-0000-0000-000000000000";
  const all = {grants:[], recordingGrants:[]};
  const invalid = () => new RequestError(0, appText("Playback access is incomplete. Refresh and try again."));
  let cursor = "";
  while (true) {
    const page = await request(path + (cursor ? "?cursor=" + cursor : ""));
    if (session !== account || playbackRead !== read) return null;
    if (!Array.isArray(page?.grants)) throw invalid();
    if (!cursor && page.nextCursor === undefined && page.recordingGrants === undefined) return page;
    if (!Array.isArray(page.recordingGrants)) throw invalid();
    let last = "";
    for (const [kind, field] of ["grants","recordingGrants"].entries()) {
      let prior = cursor;
      for (const grant of page[field]) {
        if (!grant?.reviewerId || !grant.queueId) throw invalid();
        const key = [grant.reviewerId,grant.queueId,kind].join(".");
        if (key <= prior) throw invalid();
        prior = key;
        if (key > last) last = key;
        all[field].push(grant);
      }
    }
    if (page.nextCursor === undefined) return all;
    if (!last || last !== page.nextCursor || last <= cursor) throw invalid();
    const parts = last.split(".");
    if (parts.length !== 3 || !valid(parts[0]) || !valid(parts[1])) throw invalid();
    cursor = last;
  }
}

function playbackSelection(grants) {
  const fields = find("admin-voicemail-grants").elements;
  const reviewerId = fields.reviewerId.value, queueId = fields.queueId.value;
  const available = Array.isArray(grants) && session?.role === "admin";
  const selected = available && !!reviewerId && !!queueId;
  const active = operations?.people?.some(p => p.id === reviewerId && p.role === "quality");
  const granted = selected && grants.some(g => g.reviewerId === reviewerId && g.queueId === queueId);
  const canEdit = selected && (granted || !!active);
  const reason = !available && operations ? appText("Playback access is unavailable. Refresh to try again.")
    : !selected ? appText("Choose a reviewer and a queue.")
    : !active ? appText("This reviewer is unavailable. You can only revoke existing access.")
    : "";
  return { reviewerId, queueId, granted, canEdit, reason };
}

function updateVoicemailGrantControls() {
  const form = find("admin-voicemail-grants");
  const { granted, canEdit, reason } = playbackSelection(voicemailGrants);
  const button = form.querySelector("button[type=submit]");
  button.disabled = busy || !canEdit;
  button.textContent = granted ? appText("Revoke access") : appText("Grant access");
  find("admin-voicemail-grants-status").textContent = reason ||
    (granted ? appText("This reviewer can access completed voicemail in the selected queue.")
    : appText("This reviewer has no voicemail access in the selected queue."));
  window.renderRecordingGrants?.(playbackSelection(recordingGrants));
}

async function changePlaybackAccess(recording, allow) {
  const account = session;
  const { reviewerId, queueId, granted, canEdit } = playbackSelection(recording ? recordingGrants : voicemailGrants);
  if (!canEdit || granted === allow) return;
  const read = ++playbackRead;
  const path = "/api/admin/voicemail/quality-queues";
  try {
    if (recording) await request("/api/admin/recording-grants", { Reviewer: reviewerId, Queue: queueId, Allow: allow });
    else await request(path, { reviewerId, queueId, allow });
    if (session !== account || playbackRead !== read) return;
    const snapshot = await loadPlaybackGrants(account, read);
    if (!snapshot || session !== account || playbackRead !== read) return;
    setPlaybackGrants(snapshot);
    const updated = recording ? recordingGrants : voicemailGrants;
    if (!updated || updated.some(g => g.reviewerId === reviewerId && g.queueId === queueId) !== allow) {
      throw new RequestError(0, appText("Could not confirm playback access. Refresh and check the selected reviewer."));
    }
    notice((recording ? appText("Call playback") : appText("Voicemail review access")) + (allow ? appText(" granted.") : appText(" revoked.")));
  } catch (error) {
    if (session !== account || playbackRead !== read) return;
    setPlaybackGrants(null);
    throw error;
  }
}

function duration(value) {
  if (typeof value !== "number" || !Number.isFinite(value)) return appText("Unavailable");
  const total = Math.max(0, Math.round(value * 10) / 10);
  const minutes = Math.floor(total / 60);
  const seconds = Math.round((total - minutes * 60) * 10) / 10;
  return (minutes ? minutes + appText(" min ") : "") + seconds + appText(" sec");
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
  if (role === "supervisor" && !keepQueue) {
    find("supervisor-callback-period").value = "1";
    find("supervisor-callback-through").value = "";
  }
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
  const distinct = data?.window?.distinctSources;
  if (distinct !== undefined) values.distinctSources = distinct;
  panel.querySelector('[data-callback-value="distinctSources"]').parentElement.hidden = distinct === undefined;
  if (typeof data?.queue?.name !== "string" || !data.queue.name || typeof data.asOf !== "string" ||
      !Number.isFinite(asOf.getTime()) || from.getTime() !== Date.parse(range.from) || to.getTime() !== Date.parse(range.to) ||
      Object.values(values).some(value => !Number.isSafeInteger(value) || value < 0)) {
    throw new RequestError(0, appText("Callback activity is unavailable."));
  }
  const count = new Intl.NumberFormat(globalThis.PoutineUI?.locale);
  for (const [field, value] of Object.entries(values)) {
    panel.querySelector(`[data-callback-value="${field}"]`).textContent = count.format(value);
  }
  panel.querySelector("[data-callback-window]").textContent = utcTime.format(from) + appText(" inclusive to ") + utcTime.format(to) + appText(" exclusive");
  panel.querySelector("[data-callback-freshness]").textContent = appText("Snapshot at ") + utcTime.format(asOf) + appText(". Recent events may still be reaching History.");
  panel.querySelector("[data-callback-status]").textContent = "";
  panel.querySelector("[data-callback-metrics]").hidden = false;
}

function callbackLifecycleUnavailable(role, panel, error) {
  if (error.status === 401) {
    welcome(true);
    notice(appText("Your access has ended. Sign in again."), true);
    return;
  }
  const unavailable = error.status === 403 || error.status === 404;
  clearCallbackLifecycleMetrics(panel, unavailable ? appText("This queue is no longer available.") :
    error.status === 422 ? appText("Too much callback activity. Try a shorter period.") : appText("Callback activity is unavailable. Refresh to try again."));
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
    const data = await requestJSON(`/api/${role}/callbacks?${query}`, { timeout: 4000, headers: reportHeaders(account) });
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
  if (select.disabled) panel.querySelector("[data-callback-status]").textContent = appText("Loading queues.");
  try {
    const { queues } = await requestJSON(`/api/${role}/callback-queues`, { timeout: 4000, headers: reportHeaders(account) }) ?? {};
    if (!currentCallbackLifecycleRead(role, account, requested)) return;
    if (!Array.isArray(queues) || queues.some(queue => typeof queue?.id !== "string" || !queue.id || typeof queue.name !== "string" || !queue.name)) {
      throw new RequestError(0, appText("Could not load callback queues."));
    }
    const selected = select.value;
    const hadQueues = select.options.length > 1;
    const previous = Array.from(select.options).slice(1);
    if (previous.length !== queues.length || !select.options.length || queues.some((queue, index) =>
      queue.id !== previous[index]?.value || queue.name !== previous[index]?.textContent)) {
      fillSelect(select, queues, queue => queue.name, appText("a queue"));
    }
    if (!selected && !hadQueues && queues.length === 1) select.value = queues[0].id;
    select.disabled = queues.length === 0;
    if (!select.value) {
      clearCallbackLifecycleMetrics(panel, selected ? appText("This queue is no longer available.") :
        queues.length ? appText("Choose a queue to view callbacks.") : appText("No callback queues are available."));
      return;
    }
    if (select.value !== selected) clearCallbackLifecycleMetrics(panel, appText("Loading callbacks."));
    await loadCallbackLifecycleQueue(role, account, requested, range, select.value);
  } catch (error) {
    if (!currentCallbackLifecycleRead(role, account, requested)) return;
    select.replaceChildren();
    select.disabled = true;
    callbackLifecycleUnavailable(role, panel, error);
  }
}

function clearSupervisor(message) {
  globalThis.workHistory?.clearSupervisor();
  clearMonitor();
  clearCallbackPauses("supervisor");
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
    clearSupervisor(appText("You have no queues assigned."));
    return;
  }
  const queueNames = new Map(queues.map((queue) => [queue.id, queue.name]));
  const agents = (data?.agents ?? []).filter((agent) => agent.queueIds?.some((id) => queueNames.has(id)));
  setRows("supervisor-queues", queues, (queue) => [
    queue.name, queue.pending, queue.offered, queue.connecting, queue.active, queue.wrapUp,
    queue.pending ? duration(queue.oldestWaitSeconds) : "—",
    queue.transferArrivals24h ?? "—", queue.transferOuts24h ?? "—",
    queue.voicemailWaiting ?? "—", queue.voicemailHandling ?? "—",
  ], appText("You have no queues assigned."));
  setRows("supervisor-agents", agents, (agent) => {
    const state = document.createElement("span");
    state.className = "state";
    state.dataset.tone = agent.available ? "green" : "default";
    state.textContent = agent.available ? appText("Available") : appText("Unavailable");
    return [agent.displayName, state, agent.occupied ?? "—", agent.digitalMax ?? "—",
      agent.queueIds.filter((id) => queueNames.has(id)).map((id) => queueNames.get(id)).join(", ")];
  }, appText("No agents are assigned to these queues."));
  find("supervisor-status").textContent = "";
  find("supervisor-freshness").textContent = appText("Snapshot at ") + historyTime.format(new Date(data.asOf));
  find("supervisor-freshness").hidden = false;
  find("supervisor-data").hidden = false;
  globalThis.workHistory?.supervisor(session, data);
}

let monitorExpiry;
function clearMonitor() {
  clearTimeout(monitorExpiry);
  find("monitor-panel").hidden = true;
  find("monitor-message").textContent = "";
  find("monitor-choices").replaceChildren();
  find("monitor-stop").hidden = true;
  find("monitor-stop").onclick = null;
}

async function refreshMonitor(account, generation, agents) {
  const data = await request("/api/supervisor/media").catch(() => null);
  if (session !== account || generation !== supervisorRequest || document.hidden) return;
  const choices = data?.choices ?? [];
  const stop = find("monitor-stop");
  if (!stop.hidden) return;
  find("monitor-panel").hidden = !choices.length;
  find("monitor-choices").replaceChildren(...choices.map(({agent, attempt, mode}) => {
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = ({listen:appText("Listen"), coach:appText("Coach"), barge:appText("Barge")})[mode] + " · " +
      (agents.find(person => person.id === agent)?.displayName ?? appText("Assigned Agent"));
    button.onclick = () => operation(async () => {
      const code = crypto.randomUUID().replaceAll("-", "");
      await request("/api/supervisor/media", { attempt, mode, code });
      if (session !== account) return;
      find("monitor-choices").replaceChildren();
      find("monitor-panel").hidden = false;
      find("monitor-message").textContent = appText("Enter this code at your local SIP station within 8 seconds. ") + code;
      stop.hidden = false;
      stop.onclick = () => operation(async () => {
        await request("/api/supervisor/media", { attempt, mode:"stop" });
        clearMonitor();
      }, stop);
      monitorExpiry = setTimeout(clearMonitor, 15000);
    }, button);
    return button;
  }));
}

// A failed redemption may already have consumed the ticket. Every retry
// starts with a new ticket and a complete snapshot of the current scope.
async function workspaceSnapshot(account, path, timeout) {
  const base = "/api/" + account.role + "/updates/";
  const voiceId = new URLSearchParams(path.split("?")[1]).get("voiceId");
  const target = voiceId ? { voiceId } : {};
  const minted = await request(base + "ticket", target, undefined, 2000);
  if (account !== session || document.hidden) throw new RequestError(0, appText("Refresh to load current data."));
  if (!/^[A-Za-z0-9_-]{43}$/.test(minted?.ticket ?? "")) {
    throw new RequestError(503, appText("Workspace updates are unavailable. Refresh to try again."));
  }
  if (minted.tenantId !== account.tenantId || minted.userId !== account.userId) {
    throw new RequestError(401, appText("Your account changed. Sign in again."));
  }
  return request(base + "redeem", { ...target, ticket: minted.ticket }, undefined, timeout);
}

async function refreshSupervisor() {
  const requested = ++supervisorRequest;
  const account = session;
  try {
    const data = account?.workspaceUpdates === true
      ? await workspaceSnapshot(account, "/api/supervisor", 4000)
      : await requestJSON("/api/supervisor", { headers: reportHeaders(account), timeout: 4000 });
    if (supervisorRequest !== requested || account !== session || document.hidden) return;
    renderSupervisor(data);
    void refreshMonitor(account, requested, data.agents ?? []);
    if (find("supervisor-pauses").open) void readCallbackPauses("supervisor");
    const to = Date.parse(data?.asOf);
    if (data?.callbackLifecycle === true && Number.isFinite(to) && data.queues?.length) {
      await refreshSupervisorCallbacks(to);
    } else {
      resetCallbackLifecycle("supervisor");
    }
  } catch (error) {
    if (supervisorRequest !== requested || account !== session) return;
    clearSupervisor(appText("Queue activity is unavailable. Retrying automatically. You can also refresh now."));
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
      notice(appText("Your access has ended. Sign in again."), true);
    }
  } finally {
    supervisorPolling = false;
  }
}

const dayMillis = 24 * 60 * 60 * 1000;
let displayedReport = null;

function invalidateReport() {
  globalThis.reportExplorer?.reset();
  reportRequest += 1;
  displayedReport = null;
  find("report-export").disabled = true;
  find("report-data").hidden = true;
  resetCallbackLifecycle("reporting", true);
  find("report-status").textContent = appText("Run the report to apply these dates and time zone.");
}

function resetReport() {
  invalidateReport();
  resetCallbackLifecycle("reporting");
  const instant = new Date();
  const today = Date.UTC(instant.getUTCFullYear(), instant.getUTCMonth(), instant.getUTCDate());
  const form = find("report-form");
  form.elements.zone.value = "UTC";
  form.elements.from.value = new Date(today - 6 * dayMillis).toISOString().slice(0, 10);
  form.elements.to.value = new Date(today + dayMillis).toISOString().slice(0, 10);
  for (const id of ["report-status", "report-legs", "report-daily-zone", "report-entered", "report-completed", "report-abandoned", "report-voice-timeout",
    "report-voice-interrupted", "report-queue-visits", "report-transfer-arrivals", "report-transfer-outs", "report-window", "report-freshness",
    "report-live-voice-pickups", "report-voicemail-entered", "report-voicemail-accepted", "report-voicemail-completed"]) {
    find(id).textContent = "";
  }
  find("report-duration-rows").replaceChildren();
  find("report-daily-rows").replaceChildren();
  find("report-daily").hidden = true;
  find("report-queue-rows").replaceChildren();
  find("report-queues-limit").hidden = true;
}

function renderReport(data, filters) {
  const formatter = new Intl.NumberFormat(globalThis.PoutineUI?.locale);
  find("report-daily").hidden = !data.daily?.length;
  find("report-daily-zone").textContent = data.zone || "";
  setRows("report-daily-rows", data.daily || [], day => [
    day.date, formatter.format(day.entered), formatter.format(day.acceptedLegs),
    formatter.format(day.completed), formatter.format(day.abandoned)
  ], appText("No daily breakdown available."));
  const reviews = data.reviews;
  find("report-legs").textContent = appText("Accepted legs ") + (data.acceptedLegs ?? appText("unavailable")) +
    appText(" · Metric version ") + (data.metricVersion ?? appText("unavailable")) +
    (reviews ? appText(" · Reviewed segments by end time ") + reviews.segments + appText(" · Submitted evaluations ") +
      reviews.submitted + appText(" · Mean score ") + (reviews.average == null ? appText("unavailable") : formatter.format(reviews.average) + "%") : appText(" · Review data unavailable"));
  find("report-entered").textContent = formatter.format(data.entered);
  find("report-completed").textContent = formatter.format(data.completed);
  find("report-abandoned").textContent = Number.isFinite(data.abandoned) ? formatter.format(data.abandoned) : appText("Unavailable");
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
    find(id).textContent = Number.isFinite(value) ? formatter.format(value) : appText("Unavailable");
  }
  const hours = (Date.parse(data.to) - Date.parse(data.from)) / 3600000;
  find("report-window").textContent = filters.from + appText(" inclusive to ") + filters.to + appText(" exclusive in ") +
    filters.zone + " (" + formatter.format(hours) + appText(" elapsed hours). ") +
    utcTime.format(new Date(data.from)) + appText(" to ") + utcTime.format(new Date(data.to)) + ".";
  setRows("report-duration-rows", [
    [appText("Queue wait to pickup"), data.wait],
    [appText("Elapsed handling"), data.handling],
    [appText("Wrap-up"), data.wrapUp],
  ], ([name, metric]) => [name, duration(metric.averageSeconds), formatter.format(metric.measured)], appText("No duration data is available."));
  const measure = (metric) => duration(metric.averageSeconds) + " (" + formatter.format(metric.measured) + ")";
  setRows("report-queue-rows", data.queues ?? [], (queue) => [
    queue.name, formatter.format(queue.visits), formatter.format(queue.transferArrivals), formatter.format(queue.transferOuts),
    formatter.format(queue.pickups), measure(queue.wait), measure(queue.handling), measure(queue.wrapUp),
  ], appText("No queue activity in this window."));
  find("report-queues-limit").hidden = !data.queuesTruncated;
  const latest = data.latestReceivedAt
    ? appText(" Latest event received ") + utcTime.format(new Date(data.latestReceivedAt)) + "."
    : appText(" No routing events have reached reporting.");
  find("report-freshness").textContent = appText("Report run ") + utcTime.format(new Date(data.asOf)) + "." + latest;
  find("report-data").hidden = false;
  globalThis.reportExplorer?.open(session, filters, data.queues ?? []);
}

function reportHeaders(account) {
  return { "X-Report-Tenant": account.tenantId, "X-Report-User": account.userId };
}

function appliedFilters(filters) {
  const fields = find("report-form").elements;
  return filters.from === fields.from.value && filters.to === fields.to.value && filters.zone === fields.zone.value;
}

async function runReport() {
  invalidateReport();
  const requested = reportRequest;
  const account = session;
  const id = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/;
  if (account?.role !== "reporting" || ![account.tenantId, account.userId].every(value => typeof value === "string" && id.test(value))) {
    welcome(true);
    notice(appText("Could not verify the reporting account. Sign in again."), true);
    return;
  }
  // Another tab can replace the shared cookie without changing this workspace.
  const { tenantId, userId } = account;
  const sameAccount = () => account === session && account.tenantId === tenantId && account.userId === userId;
  const fields = find("report-form").elements;
  const filters = { from: fields.from.value, to: fields.to.value, zone: fields.zone.value };
  const days = (Date.parse(filters.to) - Date.parse(filters.from)) / dayMillis;
  const status = find("report-status");
  if (!Number.isInteger(days) || days < 1 || days > 31) {
    status.textContent = appText("Choose an end date after the start date and a range of no more than 31 days.");
    return;
  }
  status.textContent = appText("Loading report.");
  try {
    // Even UTC uses the civil-date API so empty days appear in the table and CSV.
    const data = await requestJSON("/api/reporting?" + new URLSearchParams(filters), {
      headers: reportHeaders(account),
    });
    if (requested !== reportRequest || !sameAccount() || !appliedFilters(filters)) return;
    renderReport(data, filters);
    status.textContent = appText("Report loaded.");
    if (data.queuesTruncated) {
      status.textContent += appText(" CSV unavailable. Choose a shorter range with activity in at most 200 queues.");
    } else if (data.zone !== filters.zone || !data.daily?.length) {
      status.textContent += appText(" Daily data is unavailable. Run the report again before downloading.");
    } else {
      displayedReport = { sameAccount, filters, tenantId, userId };
      find("report-export").disabled = false;
    }
    if (data?.callbackLifecycle === true && Date.parse(data.to) - Date.parse(data.from) > 31 * dayMillis) {
      status.textContent += appText(" For callback details, choose a shorter range of up to 744 elapsed hours.");
      return;
    }
    await refreshCallbackLifecycle("reporting", data?.callbackLifecycle === true, { from: data.from, to: data.to });
  } catch (error) {
    if (requested !== reportRequest || !sameAccount()) return;
    if (error.status === 401 || error.status === 403) {
      welcome(true);
      notice(appText("Reporting access has ended. Sign in again."), true);
      return;
    }
    if (error.status === 422) {
      status.textContent = appText("Check the dates and use a time zone such as UTC or America/New_York.");
      return;
    }
    status.textContent = appText("The report could not load. Run the report to try again.");
    throw error;
  }
}

async function downloadReport() {
  const report = displayedReport;
  const button = find("report-export");
  const status = find("report-status");
  if (!report || button.disabled || session?.role !== "reporting") return;
  const { filters, tenantId, userId } = report;
  const current = () => report === displayedReport && report.sameAccount() && appliedFilters(filters);
  if (!current()) return invalidateReport();
  button.disabled = true;
  status.textContent = appText("Preparing a fresh CSV for the displayed dates.");
  try {
    const ticket = await request("/api/reporting/exports", {
      ...filters, daily: true, tenantId, userId,
    });
    if (!current()) return;
    if (!/^[A-Z2-7]{26}$/.test(ticket?.id ?? "")) throw new Error();
    status.textContent = appText("Downloading the CSV. This one-use link expires in one minute.");
    const response = await fetch("/api/reporting/exports/" + ticket.id, {
      cache: "no-store", credentials: "same-origin", redirect: "error", signal: AbortSignal.timeout(10000),
    });
    if (!current()) return;
    if (response.status !== 200 || response.headers.get("content-type") !== "text/csv; charset=utf-8" ||
        response.headers.get("content-disposition") !== 'attachment; filename="queue-report.csv"') {
      throw new RequestError(response.status, appText("CSV unavailable."));
    }
    const blob = await response.blob();
    if (!current()) return;
    if (!blob.size || blob.size > 256 * 1024) throw new Error();
    const link = document.createElement("a");
    link.href = URL.createObjectURL(blob);
    link.download = "queue-report.csv";
    setTimeout(() => URL.revokeObjectURL(link.href), 30000);
    link.click();
    status.textContent = appText("CSV download started. The file shows the new snapshot time.");
  } catch (error) {
    if (!current()) return;
    if (error.status === 401 || error.status === 403) {
      welcome(true);
      notice(appText("Reporting access has ended. Sign in again."), true);
    } else if (error.status === 422) {
      displayedReport = null;
      status.textContent = appText("CSV too large or incomplete. Run the report for a shorter range.");
    } else if (error.status === 404) {
      status.textContent = appText("The download expired or was replaced. Request a fresh CSV.");
    } else if (error.status === 429) {
      status.textContent = appText("Too many exports are in progress. Wait a minute and request a fresh CSV.");
    } else {
      status.textContent = appText("Download could not be confirmed. Check your downloads before requesting a fresh CSV.");
    }
  } finally {
    if (current()) button.disabled = false;
  }
}

const qualityPath = "/api/quality";
const questionLimit = 50;
const qualityPages = {
  reviews: [appText("Chat reviews"), appText("Review completed web chats and record an evaluation.")],
  voicemails: [appText("Voicemail reviews"), appText("Listen to completed recordings from the queues you can review.")],
  scorecards: [appText("Scorecards"), appText("Create weighted scorecards and review their saved versions.")],
};

function resetQuality() {
  window.clearCallRecordings?.();
  find("survey-results").replaceChildren();
  find("survey-status").textContent = "";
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
  window.qualityFeedback?.clear();
  if (quality) {
    quality.evidenceRequest = null;
    quality.evidence = null;
    quality.rubric = null;
  }
  find("quality-review-status").textContent = "";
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
    row.querySelector("legend").textContent = appText("Question ") + (index + 1);
    row.querySelector("button").disabled = busy || editorQuestions.length === 1;
  }
}

function showCompletedChats(data) {
  const surveys = data.surveys ?? [];
  find("survey-status").textContent = data.surveyUnavailable ? appText("Survey results unavailable.") :
    surveys.length ? appText("Open reviews first, up to 50 calls.") : appText("No survey results available.");
  find("survey-results").replaceChildren(...surveys.map(row => {
    const li = document.createElement("li");
    const outcomes = {
      "Needs review": appText("Needs review"), Reviewed: appText("Reviewed"), Resolved: appText("Resolved"),
      abandoned: appText("Abandoned"), timeout: appText("Timed out"), failed: appText("Failed"),
    };
    li.textContent = (outcomes[row.outcome] ?? row.outcome) + " · " + historyTime.format(new Date(row.at)) + " · " + row.interaction;
    if (row.outcome === "Needs review") {
      const button = document.createElement("button");
      button.type = "button";
      button.textContent = appText("Mark reviewed");
      button.onclick = () => operation(async () => {
        await request("/api/quality/survey-review", { id: row.interaction });
        await refreshQuality();
      }, button);
      li.append(" ", button);
    }
    return li;
  }));
  quality.items = data.items ?? [];
  const select = find("quality-evidence-form").elements.interactionId;
  fillSelect(select, quality.items.map((item) => ({ ...item, id: item.interactionId })), (item) => {
    const date = historyTime.format(new Date(item.completedAt));
    return (item.openDispute ? appText("Open dispute · ") : "") + date + " · " + item.interactionId + (item.graded ? appText(" · Evaluated") : "");
  }, appText("a completed chat"));
  find("quality-review-status").textContent = quality.items.length ? "" : appText("No completed chats are available.");
  if (quality.evidence && !quality.items.some((item) => item.interactionId === quality.evidence.interactionId)) clearQualityEvidence();
}

function showQualityCards(data) {
  quality.cards = data.scorecards ?? [];
  const library = find("quality-library-form").elements.scorecardId;
  const rubric = find("quality-rubric-form").elements.scorecardId;
  fillSelect(library, quality.cards, (card) => card.name + appText(" · version ") + card.head, appText("a scorecard"));
  if (quality.card && quality.cards.some((card) => card.id === quality.card.id)) library.value = quality.card.id;
  fillSelect(rubric, quality.cards, (card) => card.name, appText("a scorecard"));
  find("quality-library-status").textContent = quality.cards.length ? "" : appText("No scorecards have been created.");
  find("quality-rubric-status").textContent = quality.cards.length
    ? appText("Choose the scorecard version to use for this evaluation.")
    : appText("Create a scorecard before submitting an evaluation.");
}

async function refreshQuality() {
  const page = quality.page;
  if (page === "voicemails") {
    await refreshQualityVoicemails();
    return;
  }
  try {
    if (page === "reviews") {
      find("quality-review-status").textContent = appText("Loading completed chats.");
      const [reviews, cards] = await Promise.all([request(qualityPath), request(qualityPath + "/scorecards")]);
      showCompletedChats(reviews);
      showQualityCards(cards);
    } else {
      find("quality-library-status").textContent = appText("Loading scorecards.");
      showQualityCards(await request(qualityPath + "/scorecards"));
    }
  } catch (error) {
    clearQualityEvidence();
    find(page === "reviews" ? "quality-review-status" : "quality-library-status").textContent =
      appText("Could not load this workspace. Refresh to try again.");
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
  if (!background) status.textContent = appText("Loading completed voicemails.");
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
      historyTime.format(new Date(item.recordedAt)) + " · " + (item.queueName || item.queueId) + " · " + item.id, appText("a completed voicemail"));
    if (qualityVoicemailReview && !items.some((item) => item.id === qualityVoicemailReview.id &&
        item.expiresAt === qualityVoicemailReview.expiresAt && item.queueId === qualityVoicemailReview.queueId)) {
      clearQualityVoicemailReview();
    }
    const message = items.length ? "" : appText("No completed voicemails are available.");
    if (status.textContent !== message) status.textContent = message;
    updateQualityControls();
  } catch (error) {
    if (!currentRead()) return;
    resetQualityVoicemails();
    updateQualityControls();
    status.textContent = appText("Voicemail access could not be confirmed. Refresh to try again.");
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
      notice(appText("Your access has ended. Sign in again."), true);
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
      find("quality-voicemail-status").textContent = appText("This recording has expired.");
      void pollQualityVoicemails();
    }
  }
  expireReview();
  if (qualityVoicemailReview !== review) return;
  const audio = find("quality-voicemail-audio");
  audio.src = "/api/quality/voicemail/" + encodeURIComponent(id) + "/audio";
  find("quality-voicemail-meta").textContent = appText("Recorded ") + historyTime.format(new Date(item.recordedAt)) +
    appText(" · Expires ") + historyTime.format(new Date(item.expiresAt));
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
  textLabel.append(appText("Question text"), text);
  const weightLabel = document.createElement("label");
  const weight = document.createElement("input");
  weight.name = "questionWeight";
  weight.type = "number";
  weight.min = "1";
  weight.max = "100";
  weight.step = "1";
  weight.required = true;
  weight.value = question?.weight ?? 1;
  weightLabel.append(appText("Point weight"), weight);
  const remove = document.createElement("button");
  remove.className = "secondary";
  remove.type = "button";
  remove.textContent = appText("Remove question");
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
  find("quality-editor-title").textContent = card ? appText("Edit scorecard") : appText("New scorecard");
  find("quality-save-card").textContent = card ? appText("Save new version") : appText("Create scorecard");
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
  const score = new Intl.NumberFormat(globalThis.PoutineUI?.locale, { maximumFractionDigits: 2 }).format(result.score);
  find("quality-score").textContent = score + "%";
  find("quality-score-details").textContent = result.earned + appText(" of ") + result.possible + appText(" points · ") +
    (card?.name || appText("Scorecard")) + appText(" · version ") + result.version;
  find("quality-result-status").textContent = appText("Submitted ") + historyTime.format(new Date(result.createdAt)) + ".";
  find("quality-result-answers").replaceChildren(...(version?.questions ?? []).map((question) => {
    const line = document.createElement("li");
    line.textContent = question.text + " · " + (result.answers[question.id] ? appText("Yes") : appText("No"));
    return line;
  }));
  find("quality-grading").hidden = true;
  find("quality-result").hidden = false;
}

async function openQualityEvidence(interactionId) {
  clearQualityEvidence();
  const account = session;
  if (document.hidden || account?.role !== "quality") return;
  const read = quality.evidenceRequest = {};
  const current = () => session === account && !document.hidden && quality?.evidenceRequest === read &&
    quality.page === "reviews" && find("quality-evidence-form").elements.interactionId.value === interactionId;
  find("quality-review-status").textContent = appText("Loading transcript.");
  try {
    const data = await request(evidencePath(interactionId));
    if (!current()) return;
    if (data.interactionId !== interactionId) throw new RequestError(0, appText("Transcript unavailable."));
    const evaluation = data.evaluation;
    const version = evaluation ? await request(scorecardVersionPath(evaluation.scorecardId, evaluation.version)) : null;
    if (!current()) return;
    quality.evidence = data;
    find("quality-interaction").textContent = data.interactionId;
    const transcript = data.messages ?? [];
    find("quality-messages").replaceChildren(...transcript.map(agentChatMessage));
    find("quality-transcript-empty").hidden = transcript.length > 0;
    if (evaluation) showQualityEvaluation(evaluation, version);
    else if (!data.calibrationRequired && !data.reviewUnavailable) {
      find("quality-grading").hidden = false;
      find("quality-rubric-form").reset();
      selectQualityRubric();
    }
    find("quality-review-status").textContent = data.reviewUnavailable ? appText("The handling agent must be active before evaluation.") : "";
    find("quality-evidence").hidden = false;
    if (data.calibrationRequired) find("quality-grading").hidden = true;
    if (evaluation || data.calibrationRequired) void window.qualityFeedback?.review(data.interactionId);
    find("quality-transcript-title").focus();
  } catch (error) {
    if (!current()) return;
    clearQualityEvidence();
    find("quality-review-status").textContent = appText("Could not open the selected transcript.");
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
  legend.textContent = question.text + " · " + question.weight + (question.weight === 1 ? appText(" point") : appText(" points"));
  const options = document.createElement("div");
  options.className = "actions";
  for (const [value, text] of [["yes", appText("Yes")], ["no", appText("No")]]) {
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
  voice: appText("Voice"),
  digital: appText("Digital"),
  standard: appText("Standard"),
  inQueue: appText("In queue"),
  callbackAlert: appText("Callback alert"),
  postInteraction: appText("Post-interaction"),
  survey: appText("Survey"),
  button: appText("Button"),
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
  find("workflow-list-status").textContent = appText("Refresh to load workflows.");
  find("workflow-catalog-status").textContent = appText("Refresh to load the node catalog.");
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
  const alert = workflow?.channel === "digital" && workflow.role === "callbackAlert";
  find("workflow-preview").textContent = alert ? appText("Validate alert") : appText("Preview");
  find("workflow-publish").textContent = alert ? appText("Publish callback alert") : appText("Publish local revision");
  const canPublish = !busy && workflow && !dirty && workflow.head !== workflow.active;
  find("workflow-publish").disabled = !canPublish || workflowHasVoiceEffects(savedGraphText) !== false;
  const voicePublish = find("workflow-publish-voice");
  voicePublish.textContent = workflowHasBooking(savedGraphText) ? appText("Publish booked callbacks") : appText("Publish voice revision");
  voicePublish.hidden = !standardVoice;
  voicePublish.disabled = !standardVoice || !canPublish;
  const run = find("workflow-run-form");
  const pending = workflow && pendingWorkflowRuns.get(workflow.id);
  const runnable = !alert && (Boolean(pending) || Boolean(workflow?.active && activeWorkflowSynthetic === true));
  run.elements.variables.readOnly = busy || Boolean(pending) || !runnable;
  const runButton = run.querySelector("button[type=submit]");
  runButton.disabled = busy || !runnable;
  runButton.textContent = pending ? appText("Retry same run") : appText("Run published revision");
  const pinned = pending?.expectedActive ?? workflow?.active;
  find("workflow-run-pin").textContent = alert ? appText("Set scheduleId on Start to the hours schedule UUID. Only a matching enabled callback rule can run this alert.") :
    !pinned ? appText("Publish a local revision to run it.") :
    runnable ? appText("Synthetic runs use published revision ") + pinned + "." :
    activeWorkflowSynthetic === false ? appText("Published revision ") + pinned + appText(" requires live voice execution.") :
    activeWorkflowSynthetic === "unavailable" ? appText("Could not check the published revision. Reload the saved draft to try again.") :
    appText("Checking the published revision.");
  for (const id of ["open-workflow", "create-workflow", "open-workflow-revision"]) {
    const form = find(id);
    form.querySelector("button[type=submit]").disabled = busy || form.querySelector("select").options.length < 2;
  }
}

function renderWorkflowMenu(records) {
  const select = find("open-workflow").elements.id;
  fillSelect(select, records, (record) => record.name + " · " + contextLabel(record.channel + "/" + record.role), appText("a workflow"));
  if (workflow && records.some((entry) => entry.id === workflow.id)) select.value = workflow.id;
  find("workflow-list-status").textContent = records.length > 0 ? "" : appText("No workflows have been saved.");
}

function renderCatalog(catalog) {
  workflowCatalog = catalog;
  const contexts = catalog.contexts.map((context) => ({ id: context }));
  fillSelect(find("create-workflow").elements.context, contexts, (entry) => contextLabel(entry.id), appText("a workflow context"));
  const filter = find("workflow-catalog-context");
  const previous = filter.value;
  filter.replaceChildren(new Option(appText("All workflow contexts"), ""));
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
    if (node.requiredExits) rules.push(appText("Required exits ") + node.requiredExits.join(", "));
    if (node.optionalExits) rules.push(appText("Optional exits ") + node.optionalExits.join(", "));
    if (node.dynamicExit) rules.push(appText("Named exits use ") + node.dynamicExit + ":…");
    if (node.terminal) rules.push(appText("Terminal outcome"));
    if (node.kind === "schedule" && node.previewAvailable) rules.push(appText("Preview supports weekly hours with an explicit check-at instant"));
    if (node.kind === "enqueue" && node.previewAvailable && (!context || context === "voice/standard")) {
      rules.push(appText("Standard voice preview plans Enqueue with a fixed queueId"));
    }
    if (!context) rules.push(node.contexts.map(contextLabel).join(", "));
    return listEntry(node.name, node.kind, rules.join(". "));
  }));
  find("workflow-catalog-status").textContent = entries.length + appText(" workflow nodes.");
  const showTreatment = !context || context.split("/")[0] === workflowCatalog.basicTreatmentChannel;
  find("workflow-treatment").hidden = !showTreatment;
  find("workflow-treatment-list").replaceChildren(...workflowCatalog.basicTreatment.map((step) => {
    let rules = "";
    if (step.menuOutcomes) rules = appText("Outcomes ") + step.menuOutcomes.join(", ");
    if (step.targetNeeded) rules = appText("Connect to another treatment step.");
    return listEntry(step.name, step.kind, rules);
  }));
}

async function refreshWorkflows() {
  find("workflow-list-status").textContent = appText("Loading workflows.");
  find("workflow-catalog-status").textContent = appText("Loading the node catalog.");
  try {
    const [library, catalog] = await Promise.all([request(workflowPath), request(workflowPath + "/catalog")]);
    renderWorkflowMenu(library?.workflows ?? []);
    renderCatalog(catalog);
  } catch (error) {
    find("workflow-list-status").textContent = appText("Could not refresh workflows. Refresh to try again.");
    find("workflow-catalog-status").textContent = appText("Could not refresh the node catalog.");
    throw error;
  }
}

function selectedWorkflowPath() {
  return workflowPath + "/" + encodeURIComponent(workflow.id);
}

function workflowRevisionTitle(revision) {
  return appText("Revision ") + revision.number;
}

function workflowHasBooking(graphText) {
  try {
    return JSON.parse(graphText).nodes.some((node) => node.kind === "callback" && node.config?.callAtVariable);
  } catch {
    return false;
  }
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
    activeWorkflowSynthetic = data.role === "callbackAlert" ? false : asyncVoice === null ? null : !asyncVoice;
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
  find("workflow-revisions").textContent = appText("Draft ") + data.head + " · " +
    (data.active ? appText("Published revision ") + data.active : appText("No published revision"));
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
      find("workflow-run-status").textContent = appText("A previous run may have been saved. Retry the same run to confirm.");
    }
    void refreshWorkflowRuns().catch(() => {});
  }
  const revisions = data.revisions ?? [data.revision];
  const records = revisions.map((revision) => ({ ...revision, id: String(revision.number) }));
  fillSelect(find("open-workflow-revision").elements.revision, records, workflowRevisionTitle, appText("a revision"));
  if (workflowCatalog?.contexts.includes(context)) {
    find("workflow-catalog-context").value = context;
    showCatalogContext();
  }
  clearWorkflowResult();
  updateWorkflowControls();
  if (focus) find("workflow-name").focus();
}

const workflowRunLabels = new Map([
  ["enqueue_planned", appText("Enqueue planned")],
  ["completed", appText("Completed")],
  ["evaluation_error", appText("Evaluation error")],
  ["runtime_required", appText("Live execution required")],
  ["step_limit", appText("Step limit reached")],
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
  const state = workflowRunLabels.get(run.status) || appText("Finished");
  const time = historyTime.format(new Date(run.createdAt));
  find("workflow-run-result").hidden = false;
  const destination = run.enqueueQueueId ? appText(" · Queue ") + run.enqueueQueueId : "";
  find("workflow-run-result-meta").textContent = state + destination + appText(" · revision ") + run.revision + " · " + time;
  find("workflow-run-result-digest").textContent = appText("Graph digest ") + run.digest;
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
    button.textContent = appText("View trace");
    button.setAttribute("aria-label", appText("View trace for revision ") + run.revision + appText(", run at ") + time);
    button.addEventListener("click", () => showWorkflowRun(run, true));
    return [time, run.revision, workflowRunLabels.get(run.status) || appText("Finished"), button];
  }, appText("No runs have been saved."));
  find("workflow-run-history").hidden = runs.length === 0;
  find("workflow-run-history-status").textContent = runs.length === 0
    ? appText("No runs have been saved.")
    : appText("Showing ") + runs.length + (runs.length === 1 ? appText(" recent run.") : appText(" recent runs."));
}

async function refreshWorkflowRuns() {
  if (!workflow) return;
  const id = workflow.id;
  const requested = ++workflowRunRead;
  find("workflow-run-history-status").textContent = appText("Loading run history.");
  try {
    const data = await request(selectedWorkflowPath() + "/runs");
    if (workflow?.id === id && workflowRunRead === requested) renderWorkflowRuns(data.runs ?? []);
  } catch (error) {
    if (workflow?.id !== id || workflowRunRead !== requested) return;
    find("workflow-run-history-status").textContent = appText("Could not load run history. Refresh runs to try again.");
    find("workflow-run-history").hidden = true;
    throw error;
  }
}

const workflowVoiceLabels = new Map([
  ["running", appText("Waiting for switch")],
  ["enqueued", appText("Enqueued")],
  ["voicemail_ready", appText("Voicemail queued")],
  ["callback_queued", appText("Callback queued")],
  ["declined", appText("Declined")],
  ["disconnected", appText("Disconnected")],
  ["disconnect_requested", appText("Disconnect requested")],
  ["effect_pending", appText("Waiting for switch")],
  ["voice_effect_pending", appText("Waiting for switch")],
  ["interrupted", appText("Interrupted")],
  ["expired", appText("Expired")],
  ["queue_unavailable", appText("Queue unavailable")],
  ["evaluation_error", appText("Evaluation error")],
]);

function resetWorkflowVoiceRuns() {
  workflowVoiceRunRead += 1;
  find("workflow-voice-run-history-status").textContent = appText("Refresh to load pinned call runs.");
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
  status.textContent = appText("Loading live voice runs.");
  try {
    const data = await request(selectedWorkflowPath() + "/voice-runs");
    if (workflow?.id !== id || requested !== workflowVoiceRunRead) return;
    const runs = data.runs ?? [];
    find("workflow-voice-run-result").hidden = true;
    setRows("workflow-voice-run-rows", runs, (run) => {
      const time = historyTime.format(new Date(run.createdAt));
      const outcome = workflowVoiceLabels.get(run.status) || appText("Outcome recorded");
      const button = document.createElement("button");
      button.type = "button";
      button.className = "secondary";
      button.textContent = appText("View trace");
      button.setAttribute("aria-label", appText("View live voice trace for revision ") + run.revision + appText(", started at ") + time);
      button.addEventListener("click", () => {
        if (workflow?.id !== id || requested !== workflowVoiceRunRead) return;
        find("workflow-voice-run-result").hidden = false;
        find("workflow-voice-run-result-meta").textContent = outcome + appText(" · revision ") + run.revision + appText(" · call ") + run.callId;
        find("workflow-voice-run-result-digest").textContent = appText("Graph digest ") + run.digest;
        find("workflow-voice-run-trace").replaceChildren(...workflowTraceLines(run.trace));
        find("workflow-voice-run-result-title").focus();
      });
      return [time, run.revision, outcome, button];
    }, appText("No live voice runs have been saved."));
    find("workflow-voice-run-history").hidden = !runs.length;
    status.textContent = runs.length ? appText("Showing ") + runs.length + (runs.length === 1 ? appText(" recent voice run.") : appText(" recent voice runs.")) :
      appText("No live voice runs have been saved.");
  } catch (error) {
    if (workflow?.id !== id || requested !== workflowVoiceRunRead) return;
    status.textContent = appText("Could not load live voice runs. Refresh to try again.");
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
    parseObject(input, appText("Run variables"));
    pending = {
      input,
      requestId: crypto.randomUUID(),
      expectedActive: workflow.active,
    };
    pendingWorkflowRuns.set(id, pending);
  }
  const { requestId, expectedActive } = pending;
  const status = find("workflow-run-status");
  status.textContent = appText("Running published revision ") + expectedActive + ".";
  try {
    const run = await workflowRequest(selectedWorkflowPath() + "/runs", { requestId, expectedActive }, { variables: pending.input });
    pendingWorkflowRuns.delete(id);
    if (workflow?.id !== id) return;
    find("workflow-run-form").elements.variables.value = "{}";
    showWorkflowRun(run);
    status.textContent = (workflowRunLabels.get(run.status) || appText("Finished")) + appText(". Run saved.");
    const recent = [run, ...workflowRuns.filter((item) => item.requestId !== run.requestId)];
    recent.sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt) || a.requestId.localeCompare(b.requestId));
    renderWorkflowRuns(recent.slice(0, 50));
    void refreshWorkflowRuns().catch(() => {});
  } catch (error) {
    const uncertain = error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500;
    if (!uncertain) pendingWorkflowRuns.delete(id);
    if (workflow?.id === id) {
      status.textContent = uncertain
        ? appText("The run may have been saved. Retry the same run to confirm.")
        : error.status === 409
          ? appText("The run was refused. Reload the saved draft to check the published revision. Your variables are still in the form.")
          : appText("The run could not be saved. Review the variables and try again.");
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
    return location + (globalThis.PoutineUI?.error?.(issue.message) || issue.message || appText("Review this workflow setting."));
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
    throw new RequestError(422, description + appText(" must contain valid JSON."));
  }
  if (!data || typeof data !== "object" || Array.isArray(data)) {
    throw new RequestError(422, description + appText(" must be a JSON object."));
  }
  return data;
}

function graphInput() {
  const text = find("workflow-graph").value;
  parseObject(text, appText("Workflow graph"));
  return text;
}

function initialGraph(context) {
  const [channel, role] = context.split("/");
  const nodes = [
    { id: "start", kind: "start", exits: { next: "finish" } },
    { id: "finish", kind: "disconnect" },
  ];
  const graph = { revision: "draft", channel, role, nodes };
  if (role === "callbackAlert") {
    nodes[0].config = { scheduleId: "" };
    nodes[0].exits.next = "mark";
    nodes.splice(1, 0, {
      id: "mark", kind: "setVariable", config: { variable: "alerted", value: true }, exits: { next: "finish" },
    });
  }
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
      find("workflow-editor-status").textContent = appText("Your text is preserved. Copy it before reloading the saved draft.");
    }
    if (error.issues?.length) showWorkflowResult(appText("Review these workflow issues."), error.issues);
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
  const assignments = agentSnapshot?.assignments ?? [];
  const pendingReply = Boolean(agentChat?.attempt || agentSMS?.attempt);
  find("assignment-pending").hidden = !pendingReply;
  find("assignment-picker").disabled = disabled || pendingReply || !!completionAttempt || assignments.length < 2;
  find("assignment-next").disabled = disabled || pendingReply || !!completionAttempt || !agentSnapshot?.available ||
    !assignments.length || assignments.length >= agentSnapshot.digitalMax || digitalCapacity(agentSnapshot)?.blocked === true;
  find("toggle-availability").disabled = disabled || Boolean(agentSnapshot?.presenceInUse);
  for (const button of find("work-actions").children) {
    button.disabled = disabled || Boolean(completionAttempt) ||
      (button.dataset.action === "wrap" && pendingReply) ||
      (button.dataset.action === "next" && !agentSnapshot?.available) ||
      (button.dataset.action === "complete" && (dispositionChoiceRequired || callLaterMatches(agentSnapshot?.work))) ||
      (button.dataset.action === "call-later" && Boolean(callLaterAttempt));
  }
  find("work-voice-transfer-confirm").disabled = disabled;
  find("work-voice-transfer-cancel").disabled = busy;
  find("work-disposition").disabled = disabled || Boolean(completionAttempt);
  find("callback-inputs").disabled = disabled || Boolean(completionAttempt || callLaterAttempt);
  updateCompletionControls();
  updateCallLaterControls();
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
    picker.replaceChildren(new Option(appText("No disposition"), ""));
    for (const item of list) picker.append(new Option(item.label + " · " + item.id, item.id));
    if (dispositionChoiceRequired) {
      const prompt = new Option(appText("Choose a disposition or No disposition"), dispositionChoicePlaceholder);
      prompt.disabled = true;
      picker.prepend(prompt);
    }
    picker.value = dispositionChoiceRequired ? dispositionChoicePlaceholder : stillAllowed ? selected : "";
  }
  find("work-disposition-field").hidden = list.length === 0 && !dispositionChoiceRequired;
  const notice = find("work-disposition-notice");
  notice.hidden = !dispositionChoiceRequired;
  const message = dispositionChoiceRequired ? appText("The selected code is no longer allowed. Choose another code or No disposition.") : "";
  if (notice.textContent !== message) notice.textContent = message;
}

function updateCompletionControls() {
  const panel = find("work-completion-pending");
  const status = find("work-completion-status");
  panel.hidden = !completionAttempt;
  const message = !completionAttempt ? "" : completionAttempt.uncertain
    ? appText("Completion may have been saved. Retry to confirm the original choice.")
    : appText("Completing interaction.");
  if (status.textContent !== message) status.textContent = message;
  find("work-completion-retry").disabled = busy || !completionAttempt?.uncertain;
}

function callLaterMatches(work) {
  const payload = callLaterAttempt?.payload;
  return Boolean(payload && work?.id === payload.interactionId && work.callbackAttemptId === payload.attemptId &&
    work.revision === payload.wrapRevision);
}

function updateCallLaterControls() {
  const panel = find("work-call-later-pending");
  const status = find("work-call-later-status");
  panel.hidden = !callLaterAttempt;
  const message = !callLaterAttempt ? "" : callLaterAttempt.pending && !callLaterAttempt.uncertain
    ? appText("Waiting for both sides to disconnect before rescheduling.")
    : callLaterAttempt.uncertain
    ? appText("Call Later may have been saved. Retry to confirm the original request.")
    : appText("Scheduling the callback.");
  if (status.textContent !== message) status.textContent = message;
  find("work-call-later-retry").disabled = busy || !callLaterAttempt?.uncertain;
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
  const message = browserVoiceMuted(work) ? appText("Microphone muted.") : "";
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
  const message = voiceTransfer?.state === "transferred" ? appText("Transferred to ") + voiceTransfer.queueName + "." :
    voiceTransfer?.state === "interrupted" ? appText("The transfer could not be completed.") : "";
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
  const deadline = callbackBrowserAttempt?.connectedUntil ?? reservation?.deadline ?? callbackBrowserAttempt?.deadline;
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
    closeCallbackBrowserMedia(attempt, appText("The callback audio authorization ended."));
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
      throw new Error(appText("The callback audio readiness changed."));
    }
    if (!attempt.readyUntil) {
      const readyRemaining = readiness / 1000 - Date.now();
      if (readyRemaining <= 0) throw new Error(appText("The callback audio readiness expired."));
      attempt.readyUntil = result.readyUntil;
      attempt.readyCutoff = Math.min(attempt.hardCutoff, performance.now() + readyRemaining);
    }
  } else if (attempt.readyUntil) {
    throw new Error(appText("The callback audio readiness is no longer authorized."));
  }
  if (attempt.connectedLeaseId) {
    if (result.connected !== true || result.connectedLeaseId !== attempt.connectedLeaseId || result.connectedUntil !== attempt.connectedUntil) {
      throw new Error(appText("The callback audio connection is no longer authorized."));
    }
  } else if (result.connectedLeaseId !== undefined || result.connectedUntil !== undefined) {
    const until = callbackBrowserClock(result.connectedUntil);
    const extension = result.privateStation === true && result.extendedPrivate === true ? 900000 : 0;
    if (result.connected !== true || !attempt.active || !attempt.readyUntil || !attempt.answer ||
        attempt.peer?.connectionState !== "connected" || !["connected", "completed"].includes(attempt.peer.iceConnectionState) ||
        typeof result.connectedLeaseId !== "string" || !/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(result.connectedLeaseId) ||
        result.connectedLeaseId === "00000000-0000-0000-0000-000000000000" || callbackBrowserMediaRemaining(attempt) <= 0 ||
        !(until > callbackBrowserClock(attempt.readyUntil) && until <= callbackBrowserClock(attempt.deadline) + extension * 1000)) {
      throw new Error(appText("The callback audio connection changed."));
    }
    attempt.connectedLeaseId = result.connectedLeaseId;
    attempt.connectedUntil = result.connectedUntil;
    attempt.connectedCutoff = Math.min(attempt.hardCutoff + extension, performance.now() + until / 1000 - Date.now());
  }
  if (attempt.readyUntil) armCallbackBrowserMediaExpiry(attempt);
}

function callbackBrowserReceipt(result, scope) {
  return result?.state === "pending" && result.attemptId === scope.attemptId &&
    result.interactionId === scope.interactionId && result.requestId === scope.requestId &&
    result.revision === scope.revision && result.deadline === scope.deadline &&
    (Date.parse(result.deadline) > Date.now() || (result.privateStation === true && result.extendedPrivate === true && result.connected === true &&
      scope.connectedLeaseId && result.connectedLeaseId === scope.connectedLeaseId && result.connectedUntil === scope.connectedUntil && callbackBrowserMediaRemaining(scope) > 0));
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
  reserve.textContent = retryingReserve ? appText("Retry reservation") : appText("Reserve callback");
  reserve.disabled = busy || !agentFresh || (!retryingReserve && !(Date.parse(offer?.offerExpiresAt) > Date.now()));
  cancel.textContent = retryingCancel ? appText("Retry cancellation") : appText("Cancel reservation");
  cancel.disabled = busy || !agentFresh;
  connect.hidden = !current || !browser || Boolean(browser.requestId);
  connect.disabled = busy || !agentFresh || Boolean(callbackBrowserAttempt?.inFlight);
  connect.textContent = callbackBrowserAttempt?.payload ? appText("Retry connection") : appText("Connect");
  const physicalEnd = connected && callbackReservation.browser?.endSupported && callbackBrowserAttempt?.active;
  const ending = callbackBrowserAttempt?.endRequested;
  end.hidden = !physicalEnd;
  end.disabled = busy || !agentFresh || Boolean(ending || callbackBrowserAttempt?.endInFlight || callLaterAttempt);
  end.textContent = callbackBrowserAttempt?.endRequest && !ending ? appText("Retry End") : appText("End call");
  const message = connected ? (ending ? appText("Ending the callback.") : appText("Callback connected.")) : retryingCancel ? appText("Check the outcome by retrying the same cancellation.") :
    retryingReserve ? appText("Check the outcome by retrying the same reservation.") :
      browser?.requestId ? appText("Connection requested.") :
        callbackBrowserAttempt?.inFlight ? appText("Preparing the connection request.") :
          callbackBrowserAttempt?.payload ? appText("Retry to confirm the connection request.") :
            reserved ? appText("Your callback reservation is held.") : occupied ? appText("A callback reservation is held.") :
        offer ? appText("Reserve this callback to hold it for your session.") :
        { cancelled: appText("Callback reservation cancelled."), expired: appText("Callback reservation expired."), withdrawn: appText("Callback reservation withdrawn.") }[callbackReservation?.state] ?? "";
  const status = find("agent-callback-status");
  if (status.textContent !== message) status.textContent = message;
  const cutoff = Date.parse(connected ? callbackBrowserAttempt?.connectedUntil : reserved ? callbackReservation.deadline : offer?.offerExpiresAt);
  const deadline = find("agent-callback-deadline");
  deadline.hidden = !current || !Number.isFinite(cutoff);
  if (!deadline.hidden) deadline.textContent = (connected ? appText("Call ends by ") : reserved ? appText("Reservation expires at ") : appText("Offer expires at ")) +
    new Intl.DateTimeFormat(globalThis.PoutineUI?.locale, { timeStyle: "medium" }).format(cutoff);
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
      throw new RequestError(0, appText("Could not confirm the End request."));
    }
    attempt.endRequested = true;
  } catch (error) {
    if (callbackBrowserAttempt === attempt) notice(error.message || appText("Could not confirm the End request."), true);
  } finally {
    attempt.endInFlight = false;
    if (callbackBrowserAttempt === attempt) renderAgentCallback();
  }
}

let assignedTools = null;
function syncAssignedTools(data) {
  const work = data?.tools && data.work;
  if (work && assignedTools?.id === work.id && assignedTools.revision === work.revision) return;
  if (!work && !assignedTools) return;
  clearTimeout(assignedTools?.expiry);
  assignedTools = null;
  find("assigned-tools").hidden = !work;
  find("assigned-reference").value = "";
  find("assigned-banner").textContent = "";
  find("assigned-banner").hidden = true;
  find("assigned-notice").textContent = "";
  if (!work) return;
  assignedTools = { id: work.id, revision: work.revision, expected: 0 };
  void runAssignedTool("read");
}

async function runAssignedTool(action) {
  const state = assignedTools;
  if (!state || state.busy) return;
  state.busy = true;
  const panel = find("assigned-tools"), field = find("assigned-reference");
  const controls = panel.querySelectorAll("button, input");
  const focus = document.activeElement;
  controls.forEach(control => control.disabled = true);
  try {
    const result = await request("/api/agent/tools", {
      id: state.id, revision: state.revision, expected: state.expected, action,
      value: action === "save" ? field.value : undefined,
      request: action === "remind" ? crypto.randomUUID() : undefined,
    });
    if (state !== assignedTools) return;
    if (action !== "remind") {
      field.value = result.field.Text;
      state.expected = result.field.Sequence;
    }
    const banner = result.banners[0];
    clearTimeout(state.expiry);
    find("assigned-banner").hidden = !banner;
    find("assigned-banner").textContent = banner?.Message || "";
    if (banner) state.expiry = setTimeout(() => {
      if (state === assignedTools) find("assigned-banner").hidden = true;
    }, Math.max(0, Date.parse(banner.Expires) - Date.now()));
    find("assigned-notice").textContent = { save: appText("Reference saved."), clear: appText("Reference cleared."), read: "", remind: appText("Reminder shown.") }[action];
    controls.forEach(control => control.disabled = false);
  } catch {
    if (state !== assignedTools) return;
    field.value = "";
    find("assigned-banner").textContent = "";
    find("assigned-notice").textContent = appText("Interaction unavailable. Reload to check the assignment.");
    panel.querySelector('[data-tool="read"]').disabled = false;
  } finally {
    state.busy = false;
    if (state === assignedTools && panel.contains(focus) && document.activeElement === document.body) focus.focus();
  }
}
find("assigned-tools")?.addEventListener("click", event => {
  if (event.target.dataset.tool) void runAssignedTool(event.target.dataset.tool);
});

let agentLease = null;
let presenceLost = false;
let renewingLease = null;

function losePresence() {
  agentLease = null;
  presenceLost = true;
  find("availability-status").textContent = appText("Presence ended. Refreshing before you can set available.");
  find("availability-status").dataset.tone = "amber";
  markAgentStale();
  void pollAgent(true);
}

function syncPresence(data) {
  if (!data.available) {
    if (agentLease && Date.parse(agentLease.expiresAt) <= Date.now()) presenceLost = true;
    agentLease = null;
  } else if (!presenceLost && data.presence) {
    if (agentLease?.generation !== data.presence.generation ||
        Date.parse(data.presence.expiresAt) > Date.parse(agentLease.expiresAt)) {
      agentLease = data.presence;
    }
    if (!(Date.parse(agentLease.expiresAt) > Date.now())) {
      presenceLost = true;
      agentLease = null;
    }
  }
  return presenceLost ? { ...data, available: false } : data;
}

async function renewPresence() {
  const lease = agentLease;
  const account = session;
  if (!lease || document.hidden || account?.role !== "agent" || renewingLease === lease) return;
  if (Date.parse(lease.expiresAt) <= Date.now()) return losePresence();
  renewingLease = lease;
  try {
    const next = await request("/api/agent/presence", { generation: lease.generation }, undefined, 4000);
    if (session !== account || agentLease?.generation !== lease.generation) return;
    if (next?.generation !== lease.generation || !(Date.parse(next.expiresAt) > Date.now())) return losePresence();
    if (Date.parse(next.expiresAt) > Date.parse(agentLease.expiresAt)) agentLease = next;
    find("availability-status").textContent = appText("Available");
    find("availability-status").dataset.tone = "green";
  } catch (error) {
    if (session !== account || agentLease?.generation !== lease.generation) return;
    if ([401, 403, 409].includes(error.status) || Date.parse(agentLease.expiresAt) <= Date.now()) return losePresence();
    find("availability-status").textContent = appText("Reconnecting to presence");
    find("availability-status").dataset.tone = "amber";
  } finally {
    if (renewingLease === lease) renewingLease = null;
  }
}

function selectedAssignment(data, preferred) {
  const items = data.assignments;
  if (!items?.length) return data;
  const selected = items.find(item => item.work.id === preferred) ?? items[0];
  const work = selected.work;
  const tools = !!data.assignmentTools && !work.channel && ["active", "wrap_up"].includes(work.state);
  return { ...data, tools, work, dispositions: selected.dispositions ?? [] };
}

// CAP-1/2. The server counts occupied slots even when the single-assignment
// response omits the picker. Global presence and channel readiness differ.
function digitalCapacity(data) {
  const limits = data?.channelLimits, used = data?.channelOccupied;
  if (limits === undefined && used === undefined) return null;
  const unavailable = {blocked:true, note:appText("Channel limits unavailable. Refresh to check your capacity.")};
  if (typeof validChannelLimits !== "function" || !validChannelLimits(limits) || !used || Object.keys(used).length !== digitalChannels.length ||
      !Number.isInteger(data.digitalMax) || data.digitalMax < 1 || data.digitalMax > 4 ||
      !digitalChannels.every(([key]) => Number.isInteger(used[key]) && used[key] >= 0)) return unavailable;
  const count = Object.values(used).reduce((sum, n) => sum + n, 0);
  if (count > 4) return unavailable;
  const ready = digitalChannels.filter(([key]) => limits[key].ready);
  let note = "";
  if (data.work?.channel || data.callbackReserved || data.callbackOffer) {
    note = appText("Finish the current interaction before taking digital work.");
  } else if (!ready.length) {
    note = appText("All digital channels are paused. Ask your administrator to resume one.");
  } else if (count >= data.digitalMax) {
    note = appText("The shared limit has been reached. Finish work to free a slot.");
  } else if (!ready.some(([key]) => used[key] < limits[key].max)) {
    note = appText("Ready channels are full. Finish work on one of them to free a slot.");
  }
  return {blocked:Boolean(note), note:note || appText("Offers and wrap-up count toward both limits."), count};
}

function showCapacity(data) {
  const status = digitalCapacity(data);
  const total = find("capacity-total"), note = find("capacity-note"), list = find("capacity-counts");
  find("agent-capacity").hidden = !status;
  if (note.textContent !== (status?.note ?? "")) note.textContent = status?.note ?? "";
  if (status?.count === undefined) {
    total.textContent = "";
    list.replaceChildren();
    return;
  }
  total.textContent = status.count + appText(" of ") + data.digitalMax + appText(" assigned across all queues");
  list.replaceChildren(...digitalChannels.map(([key, label]) => {
    const row = document.createElement("li");
    const limit = data.channelLimits[key];
    row.textContent = label + " · " + data.channelOccupied[key] + appText(" of ") + limit.max +
      (limit.ready ? appText(" · Ready") : appText(" · Paused"));
    row.className = limit.ready ? "" : "paused";
    return row;
  }));
}

function showAssignments(data) {
  showCapacity(data);
  const items = data.assignments ?? [];
  const picker = find("assignment-picker");
  find("assignment-list").hidden = !items.length;
  if (!items.length) {
    picker.replaceChildren();
    find("assignment-count").textContent = "";
    return;
  }
  const labels = items.map(({work}, index) => {
    const state = { active: appText("Active"), offered: appText("Offer"), wrap_up: appText("Wrap-up") }[work.state] ?? work.state;
    return (index + 1) + ". " + state + " · " + work.subject;
  });
  if (picker.options.length !== items.length || items.some(({work}, i) =>
      picker.options[i].value !== work.id || picker.options[i].text !== labels[i])) {
    picker.replaceChildren(...items.map(({work}, i) => new Option(labels[i], work.id)));
  }
  picker.value = data.work.id;
  const offers = items.filter(({work}) => work.state === "offered").length;
  const limit = items.length > data.digitalMax ? appText(" Finish current work before taking more.") : "";
  find("assignment-count").textContent = items.length + appText(" assigned · Digital limit ") + data.digitalMax +
    (offers ? " · " + offers + appText(" awaiting a response.") : "") + limit;
  find("assignment-next").hidden = items.length >= data.digitalMax;
}

function renderAgent(data) {
  renderSelectedAgent(data, agentSnapshot?.work?.id);
}

function renderSelectedAgent(data, preferred) {
  data = selectedAssignment(data, preferred);
  const physicalWrap = data.callbackWrap;
  if (!data.work && data.callbackReserved && physicalWrap?.state === "callback_wrap_up" &&
      typeof physicalWrap.attemptId === "string" && typeof physicalWrap.interactionId === "string" &&
      Number.isSafeInteger(physicalWrap.revision) && Array.isArray(physicalWrap.dispositions)) {
    const options = physicalWrap.callLater;
    const callLaterDelay = Number.isSafeInteger(options?.delayMinutes) && options.delayMinutes >= 1 && options.delayMinutes <= 10080 &&
      Number.isSafeInteger(options.attemptNumber) && options.attemptNumber >= 1 && Number.isSafeInteger(options.maxAttempts) &&
      options.maxAttempts <= 100 && options.attemptNumber < options.maxAttempts ? options.delayMinutes : null;
    data = { ...data, work: { id: physicalWrap.interactionId, queueId: physicalWrap.queueId,
      subject: appText("Callback"), state: "wrap_up", channel: "callback", revision: physicalWrap.revision,
      callbackAttemptId: physicalWrap.attemptId, callLaterDelay, callLater: options }, dispositions: physicalWrap.dispositions };
  }
  const previousWork = agentSnapshot?.work;
  const knownWithdrawal = viewedVoiceWork?.withdrawal;
  if (knownWithdrawal && data.work?.id === knownWithdrawal.interactionId && data.work.revision <= knownWithdrawal.revision) return;
  syncVoiceTransfer(data, previousWork);
  if (voiceTransfer?.state === "transferred" && data.work?.id === voiceTransfer.id) {
    data = { ...data, work: null, dispositions: [] };
  }
  updateViewedVoiceWork(data.work, data.voiceWithdrawal);
  data = syncPresence(data);
  agentSnapshot = data;
  showAssignments(data);
  renderCallbackChoices(data.work || livePauseWork(data));
  find("callback-fault-banner").hidden = data.callbackReservation?.platformFault !== true;
  const notes = find("agent-pauses");
  notes.hidden = !data.callbackReserved && data.work?.channel !== "callback";
  if (notes.hidden || data.work?.id !== previousWork?.id) clearCallbackPauses("agent");
  else if (notes.open) void readCallbackPauses("agent");
  syncAssignedTools(data);
  syncAgentCallback(data);
  agentFresh = true;
  syncVoiceHold(data);
  syncBrowserMute(data.work);
  scheduleVoiceStatusPoll();
  const availability = find("availability-status");
  availability.textContent = data.presenceInUse ? appText("Available in another session. Set unavailable there or wait for it to disconnect.")
    : presenceLost ? appText("Presence ended. Set available to receive offers.") : data.available ? appText("Available") : appText("Unavailable");
  availability.dataset.tone = data.available ? "green" : "default";
  find("toggle-availability").textContent = data.available ? appText("Set unavailable") : appText("Set available");
  const now = new Intl.DateTimeFormat(globalThis.PoutineUI?.locale, { timeStyle: "medium" }).format(new Date());
  find("agent-freshness").textContent = appText("Updated at ") + now;
  const work = data.work;
  find("work-state").hidden = !work;
  find("work-detail").hidden = !work;
  find("work-empty").hidden = Boolean(work);
  if (!work) find("work-empty").textContent = appText("There is no assigned interaction.");
  renderAgentVoice(work, previousWork);
  if (work) {
    find("work-subject").textContent = work.channel === "voice" && work.state === "offered" ? appText("Local voice offer") : work.subject;
    renderAgentWorkState(work);
  }
  renderAgentDispositions(work, data.dispositions ?? []);
  renderWorkActions(work);
  renderAgentVoicemail(work);
  setAgentChatWork(work);
  setAgentSMSWork(work);
  refreshEmail(work);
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
  if (transferring) badge.textContent = appText("Transferring");
  else if (work.voiceEndPending) badge.textContent = appText("Ending");
  else if (holdState === "holding") badge.textContent = appText("Holding");
  else if (holdState === "held") badge.textContent = appText("Held");
  else if (holdState === "resuming") badge.textContent = appText("Resuming");
  else if (reconnecting) badge.textContent = appText("Reconnecting audio");
  else if (browserCall && !audible) badge.textContent = appText("Audio disconnected");
  else if (work.channel === "voice" && work.state === "active") badge.textContent = appText("Connected");
  else badge.textContent = stateLabels[work.state] || work.state;
  badge.dataset.tone = transferring || work.voiceEndPending || (holdState && holdState !== "active") ||
    (browserCall && !audible) ? "amber" : stateTone(work.state);

  let expiry, label;
  if (work.state === "offered") {
    expiry = work.offerExpiresAt || work.expiresAt;
    label = appText("Offer expires at ");
  } else if (work.state === "connecting" && !voiceConnectingExpired(work)) {
    expiry = voiceConnectingDeadline(work);
    label = appText("Connect by ");
  } else if (browserCall && !audible && !work.voiceEndPending && !voiceEndAttempt && !voiceHoldBlocksRecovery(work)) {
    expiry = browserVoice?.setupDeadline || browserRecovery?.deadline;
    label = appText("Reconnect by ");
  }
  const date = Date.parse(expiry);
  const deadline = find("work-deadline");
  deadline.hidden = !Number.isFinite(date);
  if (!deadline.hidden) deadline.textContent = label + new Intl.DateTimeFormat(globalThis.PoutineUI?.locale, { timeStyle: "medium" }).format(date);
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
    const offered = work.voiceCanAnswer ? appText("Answer the offer to use the local SIP station.") : appText("Audio is unavailable in this fixture.");
    let connecting = appText("Use the station code from the tab that answered the offer.");
    if (stationCode) connecting = appText("Answer at the local SIP station using this code.");
    else if (voiceAnswerAttempt?.uncertain) connecting = appText("Confirm your answer to retrieve this tab’s station code.");
    let active = appText("Connected to the caller at the local SIP station.");
    if (voiceTransferPending(work)) active = appText("Waiting for the switch to confirm the transfer.");
    else if (voiceTransferAttempt?.id === work.id && voiceTransferAttempt.uncertain) active = appText("Transfer status is uncertain. Retry the same request.");
    else if (work.voiceEndPending) active = appText("Waiting for the switch to confirm the call has ended.");
    else if (voiceEndAttempt?.uncertain) active = appText("End call status is uncertain. Retry the same request.");
    else if (voiceHoldAttempt?.uncertain) active = voiceHoldUncertainMessage;
    else if (holdState === "holding") active = appText("Waiting for the switch to confirm hold.");
    else if (holdState === "held") {
      active = work.voiceMediaMode === "browser" && !browserVoiceConnected(browserVoice)
        ? appText("The caller is on hold. Browser audio is unavailable. You can end the call here.")
        : appText("The caller is on hold.");
    }
    else if (holdState === "resuming") active = appText("Waiting for the switch to confirm resume.");
    message = {
      offered: voiceAnswerAttempt?.uncertain ? appText("Answer status is uncertain. Retry the same answer.") : offered,
      connecting,
      active,
      wrap_up: appText("Complete wrap-up to take new work."),
    }[work.state] ?? "";
    if (connectExpired) message = appText("Waiting for the switch to confirm the call outcome.");
    else if (work.voiceMediaMode === "browser" && !voiceTransferPending(work) && !voiceTransferAttempt?.uncertain &&
        !voiceHoldAttempt?.uncertain && (holdState === "active" || !holdState)) {
      message = browserVoiceMessage(work, message);
    }
  } else if (!work && viewedVoiceWork?.withdrawal) {
    switch (viewedVoiceWork.withdrawal.reason) {
      case "caller_ended": message = appText("The caller ended the call before it connected."); break;
      case "timed_out": message = appText("The voice call timed out before connection."); break;
      default: message = appText("The local voice call is no longer available.");
    }
  } else if (previousWork?.channel === "voice" && previousWork.state !== "wrap_up") {
    message = previousWork.state === "offered" ? appText("The local voice offer is no longer available.") : appText("The local voice call is no longer available.");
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
  const holdAction = retryHold ? (voiceHoldAttempt.payload.held ? appText("Retry hold") : appText("Retry resume")) :
    holdState === "held" ? appText("Resume call") : holdState === "active" ? appText("Hold call") : "";
  const canHold = work?.state === "active" && holdState && !work.voiceEndPending && !voiceEndAttempt &&
    !transferring && !retryTransfer && !voiceTransferChoice && holdAction;
  const canMute = canMuteBrowserVoice(work);
  const muted = browserVoiceMuted(work);
  const canTransfer = agentSnapshot?.voiceCanTransfer && !voiceEndAttempt && !work?.voiceEndPending &&
    !voiceTransferChoice && !retryHold && (!holdState || holdState === "active");
  const key = work ? [work.id, work.state, work.revision, work.callbackAttemptId, work.callLaterDelay, Boolean(voiceAnswerAttempt?.uncertain), Boolean(voiceEndAttempt?.uncertain),
    media?.phase, Boolean(media?.playbackBlocked), browserRecovery?.deadline, connectExpired, transferring, retryTransfer, canTransfer,
    holdState, canHold, canMute, muted, work.voiceSurvey].join("/") : "empty";
  if (agentActionKey === key) return;
  agentActionKey = key;
  const actions = find("work-actions");
  window.renderRecordingControls?.(work);
  const focusedAction = actions.contains(document.activeElement) ? document.activeElement.dataset.action : "";
  actions.replaceChildren();
  const buttons = work ? {
    offered: work.channel === "voice"
      ? (work.voiceCanAnswer ? [["answer-voice", voiceAnswerAttempt?.uncertain ? appText("Retry answer") : appText("Answer call")]] : [])
      : [["accept", appText("Accept")], ["decline", appText("Decline")]],
    connecting: !connectExpired && voiceAnswerAttempt?.uncertain ? [["answer-voice", appText("Retry answer")]] : [],
    active: work.channel === "voice"
      ? (work.voiceEndPending || transferring || retryTransfer ? [] : [["end-voice", voiceEndAttempt?.uncertain ? appText("Retry end call") : appText("End call")]])
      : [["wrap", appText("Start wrap-up")]],
    wrap_up: [["complete", appText("Complete interaction")]],
  }[work.state] ?? [] : [["next", appText("Get next interaction")]];
  if (work?.state === "wrap_up" && work.callbackAttemptId && work.callLaterDelay) {
    buttons.push(["call-later", appText("Call later (") + work.callLaterDelay +
      (work.callLaterDelay === 1 ? appText(" minute)") : appText(" minutes)"))]);
  }
  if (browserMode && (work.state === "offered" || work.state === "connecting")) {
    buttons.length = 0;
    if (!connectExpired && (media?.phase === "uncertain" || (work.state === "offered" && !media))) {
      buttons.push(["answer-browser-voice", media ? appText("Retry answer") : appText("Answer call")]);
    }
  }
  if (work?.state === "active" && work.channel === "voice" && !work.voiceEndPending && !transferring && !voiceEndAttempt) {
    if (retryTransfer) buttons.unshift(["retry-voice-transfer", appText("Retry transfer")]);
    else if (canTransfer) buttons.unshift(["choose-voice-transfer", appText("Transfer to queue")]);
  }
  if (canHold) buttons.unshift(["hold-voice", holdAction]);
  if (work?.voiceSurvey && !voiceEndAttempt && buttons.some(([action]) => action === "end-voice")) {
    buttons.push(["survey-voice", appText("End with caller consent and start survey")]);
  }
  if (canMute) buttons.unshift(["toggle-voice-mute", muted ? appText("Unmute microphone") : appText("Mute microphone")]);
  if (browserMode && work.state === "active" && !work.voiceEndPending && !voiceEndAttempt && !transferring && !retryTransfer &&
      !voiceHoldBlocksRecovery(work) &&
      ((media?.recovery && media.phase === "uncertain") || (!media && browserRecovery?.deadline))) {
    buttons.unshift(["reconnect-browser-voice", media ? appText("Retry reconnect") : appText("Reconnect audio")]);
  }
  if (media?.playbackBlocked && !work.voiceEndPending && !connectExpired) buttons.push(["enable-browser-playback", appText("Enable audio playback")]);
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
      else if (action === "survey-voice" && window.confirm(appText("Has the caller agreed to stay for the resolution survey?"))) {
        void endVoice({ ...input, surveyConsent: true }, button);
      }
      else if (action === "hold-voice") void setVoiceHeld(input, button);
      else if (action === "toggle-voice-mute") toggleBrowserMicrophone(input);
      else if (action === "choose-voice-transfer") void chooseVoiceTransfer(input, button);
      else if (action === "retry-voice-transfer") void submitVoiceTransfer(button);
      else if (action === "complete") void completeInteraction(work, button);
      else if (action === "call-later") void callLater(work, button);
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
  if (browserVoice?.playbackBlocked) return appText("Enable audio playback to hear the caller.");
  const reconnecting = browserVoice?.recovery;
  switch (browserVoice?.phase) {
    case "permission": return reconnecting ? appText("Allow microphone access to reconnect audio.") : appText("Allow microphone access to answer the call.");
    case "preparing": return appText("Preparing browser audio.");
    case "submitting": return reconnecting ? appText("Reconnecting browser audio.") : appText("Submitting the browser answer.");
    case "uncertain": return reconnecting ? appText("Reconnect status is uncertain. Retry the same request.") : appText("Answer status is uncertain. Retry the same answer.");
  }
  if (work.state === "offered" && !browserVoice) return appText("Answer the offer to use your microphone and browser audio.");
  if (work.state === "active") {
    if (browserVoiceConnected(browserVoice)) return appText("Connected to the caller in your browser.");
    if (reconnecting) return appText("Reconnecting browser audio.");
    if (browserRecovery?.deadline) return appText("Browser audio disconnected. Reconnect to continue this call.");
    return appText("Browser audio is unavailable in this tab. You can end the call here.");
  }
  if (work.state === "connecting" || browserVoice) return browserVoice
    ? appText("Connecting browser audio.")
    : appText("The tab that answered is connecting browser audio.");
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
      notice(appText("Your access has ended. Sign in again."), true);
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
      browserVoiceLost(media, appText("Browser audio playback failed."));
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
    browserVoiceLost(media, appText("The browser audio connection failed."));
  } else if (state === "disconnected") {
    media.disconnectTimer = setTimeout(() => browserVoiceLost(media, appText("The browser audio connection was lost.")), 1800);
  }
  if (browserVoice === media) refreshBrowserVoiceControls();
}

function safeBrowserAnswer(sdp, privateStation = false) {
  if (typeof sdp !== "string" || !sdp || sdp.length > 12000) return false;
  const lines = sdp.split(/\r?\n/);
  const candidates = lines.filter(line => line.startsWith("a=candidate:"));
  const media = lines.filter(line => line.startsWith("m="));
  return media.length === 1 && /^m=audio \d+ UDP\/TLS\/RTP\/SAVPF 0$/.test(media[0]) &&
    candidates.length === 1 && (privateStation === true ?
      /^a=candidate:\S+ 1 tcp \d+ 127\.0\.0\.1 28573 typ host tcptype passive(?:\s|$)/i :
      /^a=candidate:\S+ 1 tcp \d+ 127\.0\.0\.1 28572 typ host tcptype passive(?:\s|$)/i).test(candidates[0]);
}

function ambiguousBrowserVoiceError(error) {
  return error instanceof RequestError && (error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500);
}

function expireBrowserRecovery(media) {
  if (browserVoice !== media || media.attached) return;
  const message = appText("The browser audio recovery deadline passed.");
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
    if (!result || typeof result !== "object" || Array.isArray(result)) throw new Error(appText("Invalid browser audio session response."));
    if (result.sdp !== undefined) {
      if (!safeBrowserAnswer(result.sdp) || (media.answer && media.answer !== result.sdp)) {
        throw new Error(appText("Invalid browser audio answer."));
      }
      if (!media.answer) {
        await media.peer.setRemoteDescription({ type: "answer", sdp: result.sdp });
        if (browserVoice !== media) return;
        media.answer = result.sdp;
      }
    }
    if (media.recovery && result.attached === true && !media.attached) {
      if (!media.answer) throw new Error(appText("Browser audio was attached without a negotiated answer."));
      media.attached = true;
      clearTimeout(media.offerTimer);
      refreshBrowserVoiceControls();
      void playBrowserVoice(media);
    }
    media.lastRenewal = performance.now();
  } catch (error) {
    if (browserVoice !== media) return;
    if (!ambiguousBrowserVoiceError(error) || performance.now() - media.lastRenewal >= 3500) {
      browserVoiceLost(media, appText("The browser audio session is unavailable."));
      if (error.status === 401) {
        welcome(true);
        notice(appText("Your access has ended. Sign in again."), true);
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
      throw new RequestError(0, appText("Browser audio request could not be confirmed."));
    }
    if (setupDeadline <= Date.now()) {
      browserVoiceLost(media, appText("The browser audio connection deadline passed."));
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
    browserVoiceLost(media, media.recovery ? appText("Browser audio is no longer available for reconnection.") : appText("This offer is no longer available for browser audio."));
    if (error.status === 401) {
      welcome(true);
      notice(appText("Your access has ended. Sign in again."), true);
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
    recovery ? appText("The browser audio recovery deadline passed.") : appText("The voice offer is no longer available.")), remaining);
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
    if (!track || track.readyState !== "live") throw new Error(appText("Microphone audio is unavailable."));
    track.enabled = !browserVoiceMuted(current);
    track.addEventListener("ended", () => browserVoiceLost(media, appText("Microphone access ended.")), { once: true });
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
    if (!pcmu?.length) throw new Error(appText("This browser cannot prepare PCMU audio."));
    const transceiver = peer.addTransceiver(track, { direction: "sendrecv", streams: [stream] });
    transceiver.setCodecPreferences(pcmu);
    await peer.setLocalDescription(await peer.createOffer());
    if (browserVoice !== media) return;
    if (!agentFresh || !ownsBrowserVoiceWork(media, agentSnapshot?.work)) {
      browserVoiceLost(media, recovery ? appText("Audio reconnection is no longer available.") : appText("The voice offer is no longer available."));
      return;
    }
    const sdp = peer.localDescription.sdp.split(/\r?\n/)
      .filter(line => !line.startsWith("a=candidate:") && !line.startsWith("a=end-of-candidates")).join("\r\n");
    media.payload = { ...work, requestId: crypto.randomUUID(), sdp };
    void submitBrowserVoice(media);
  } catch (error) {
    const messages = {
      NotAllowedError: appText("Microphone access was denied. Allow access in your site settings and try again."),
      NotFoundError: appText("No microphone was found."),
      NotReadableError: appText("The microphone could not be opened."),
    };
    browserVoiceLost(media, messages[error.name] || appText("Browser audio could not be prepared."));
  }
}

function markAgentStale() {
  clearCallbackPauses("agent");
  syncAssignedTools(null);
  agentFresh = false;
  find("callback-fault-banner").hidden = true;
  maskAgentSMS();
  clearEmail();
  renderAgentVoicemail(agentSnapshot?.work);
  find("agent-freshness").textContent = appText("Data may be stale. Refresh to recover.");
  updateAgentControls();
  updateAgentChatControls();
}

function canPlayAgentVoicemail(work) {
  return session?.role === "agent" && agentFresh && !document.hidden && work?.channel === "voicemail" &&
    (work.state === "active" || work.state === "wrap_up");
}

let voicemailReturn = null;
async function requestVoicemailReturn() {
  const work = agentSnapshot?.work;
  if (!canPlayAgentVoicemail(work) || work.state !== "active" || voicemailReturn || busy) return;
  const attempt = {id: work.id, account: session, revision: work.revision};
  voicemailReturn = attempt;
  const code = crypto.randomUUID().replaceAll("-", "");
  const path = "/api/agent/voicemail/" + encodeURIComponent(work.id) + "/return";
  const status = find("agent-voicemail-return-status");
  find("agent-voicemail-return").hidden = true;
  status.textContent = appText("Requesting a local return call…");
  const labels = {
    requested: appText("Waiting for the local switch."),
    dialing: appText("Calling the recipient. Prepare the local station."),
    waiting: appText("Recipient answered. Join at station 7004 with code ") + code,
    joining: appText("Confirming the station connection."),
    connected: appText("Pickup confirmed. Hang up at the station when finished."),
    no_answer: appText("No answer. This archive cannot be dialed again."),
    drained: appText("The call ended without confirmed pickup."),
    unknown: appText("Outcome unconfirmed. Do not redial.")
  };
  for (let i = 0; i < 60 && voicemailReturn === attempt; i++) {
    try {
      const result = await request(path, i ? undefined : {revision: work.revision, stationCode: code});
      if (voicemailReturn !== attempt) return;
      status.textContent = labels[result.state] || labels.unknown;
      if (!["requested","dialing","waiting","joining","unknown"].includes(result.state)) return;
    } catch {
      if (voicemailReturn === attempt) status.textContent = appText("Return unavailable or unconfirmed. Check the local switch before continuing.");
      return;
    }
    await new Promise(resolve => setTimeout(resolve, 350));
  }
  if (voicemailReturn === attempt) status.textContent = labels.unknown;
}
find("agent-voicemail-return").addEventListener("click", requestVoicemailReturn);

function renderAgentVoicemail(work) {
  const eligible = canPlayAgentVoicemail(work);
  if (!eligible || work.state !== "active" || voicemailReturn?.account !== session ||
      voicemailReturn?.id !== work.id || voicemailReturn?.revision !== work.revision) {
    voicemailReturn = null;
    find("agent-voicemail-return-status").textContent = "";
  }
  find("agent-voicemail-return").hidden = !eligible || work.state !== "active" || Boolean(voicemailReturn);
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

function clearEmail() {
  window.whatsAppPanel?.clear();
  clearTimeout(agentEmail?.expiry);
  if (agentEmail) {
    agentEmail.draft = "";
    agentEmail.key = "";
  }
  agentEmail = null;
  find("agent-email").hidden = true;
  find("agent-email-messages").replaceChildren();
  find("agent-email-status").textContent = "";
  find("agent-email-reply-form").reset();
  find("agent-email-reply-form").elements.text.readOnly = false;
}

// The display can expire before a POST returns. Keep only the opaque request
// ID and in-flight flag per signed-in account and task, never the reply text.
const emailAttempts = new WeakMap();

function releaseEmailAttempt(mail) {
  mail.attempts.delete(mail.id);
  mail.pending = null;
  mail.draft = "";
}

function showEmailDelivery(mail, result) {
  const form = find("agent-email-reply-form");
  const status = find("agent-email-status");
  mail.blocked = !result?.messageId || !["sent", "failed"].includes(result.status);
  form.hidden = mail.blocked || mail.receiveOnly;
  if (mail.blocked) {
    status.textContent = appText("Delivery unconfirmed. Replies are paused until the receipt is verified.");
    return;
  }
  releaseEmailAttempt(mail);
  form.elements.text.readOnly = false;
  if (result.status === "sent") {
    form.reset();
    status.textContent = appText("Reply sent.");
  } else status.textContent = form.elements.text.value ? appText("Reply declined. Your draft is still here.") : appText("Previous reply declined.");
}

async function refreshEmail(work) {
  const channel = work?.subject === "Local WhatsApp" ? "whatsapp" :
    work?.subject === "Local Custom API" ? "customApi" : "";
  if ((!channel && work?.subject !== "Local email") || !["active", "wrap_up"].includes(work.state) ||
      !agentFresh || !session || document.hidden) {
    if (agentEmail) clearEmail();
    return;
  }
  if (agentEmail?.id !== work.id || agentEmail.account !== session || agentEmail.channel !== channel) {
    clearEmail();
    const prefix = channel ? "/api/agent/connectors/" + channel + "/" : "/api/agent/email/";
    if (!emailAttempts.has(session)) emailAttempts.set(session, new Map());
    const attempts = emailAttempts.get(session);
    agentEmail = { id: work.id, channel, url: prefix + encodeURIComponent(work.id), generation: 0,
      account: session, attempts, pending: channel ? null : attempts.get(work.id), blocked: true };
    const title = channel === "whatsapp" ? appText("WhatsApp messages") : channel ? appText("Custom API messages") : appText("Email conversation");
    find("agent-email-title").textContent = title;
    find("agent-email-messages").setAttribute("aria-label", title);
    find("agent-email-reply-form").hidden = Boolean(channel);
  }
  const mail = agentEmail;
  if (mail.loading || mail.pending?.sending) return;
  const generation = mail.generation;
  mail.loading = true;
  try {
    const rows = await request(mail.url, undefined, undefined, 4000);
    if (agentEmail !== mail || session !== mail.account || generation !== mail.generation) return;
    if (!rows.length) return clearEmail();
    const form = find("agent-email-reply-form");
    const status = find("agent-email-status");
    mail.receiveOnly = Boolean(channel || rows[0]?.receiveOnly);
    const wasBlocked = mail.blocked;
    mail.blocked = Boolean(rows[0]?.pendingDelivery);
    form.hidden = mail.receiveOnly || mail.blocked || Boolean(mail.pending);
    if (mail.blocked) {
      status.textContent = appText("Delivery unconfirmed. Replies are paused until the receipt is verified.");
    } else if (mail.pending) {
      // Recover a lost acknowledgement using a read, never an automatic send.
      mail.blocked = true;
      try {
        const saved = await request(mail.url + "/replies/" + encodeURIComponent(mail.pending.requestId), undefined, undefined, 3000);
        if (agentEmail !== mail || session !== mail.account) return;
        showEmailDelivery(mail, saved);
      } catch (error) {
        if (agentEmail !== mail || session !== mail.account) return;
        if (error.status !== 404 || mail.receiveOnly) throw error;
        mail.blocked = form.hidden = false;
        status.textContent = mail.draft ? appText("No receipt found. Retry the same reply to check delivery.") :
          appText("No receipt found. Re-enter the original reply to retry with the same request ID.");
      }
    } else if (mail.receiveOnly) {
      status.textContent = channel === "whatsapp" && window.whatsAppPanel ? "" : appText("Incoming messages only.");
    } else if (!mail.key || wasBlocked) {
      status.textContent = rows[0].lastReplyStatus === "sent" ? appText("Previous reply sent.") :
        rows[0].lastReplyStatus === "failed" ? appText("Previous reply declined.") : "";
    }
    const key = JSON.stringify(rows);
    if (mail.key !== key) {
      const messages = rows.map(row => {
        const item = document.createElement("li");
        if (channel) {
          item.textContent = row;
          return item;
        }
        const header = document.createElement("strong");
        header.textContent = row.Subject + " · " + row.From;
        const body = document.createElement("p");
        body.textContent = row.Text;
        item.append(header, body);
        return item;
      });
      find("agent-email-messages").replaceChildren(...messages);
      mail.key = key;
    }
    find("agent-email").hidden = false;
    if (channel === "whatsapp") void window.whatsAppPanel?.refresh(work);
    clearTimeout(mail.expiry);
    mail.expiry = setTimeout(() => { if (mail === agentEmail) clearEmail(); }, 9000);
  } catch {
    if (mail === agentEmail && generation === mail.generation) clearEmail();
  } finally {
    mail.loading = false;
  }
}

bindForm("agent-email-reply-form", async ({ text }, form) => {
  const mail = agentEmail;
  if (!mail || mail.account !== session || mail.channel || mail.receiveOnly || mail.blocked || mail.pending?.sending || !agentFresh || document.hidden || !text.trim()) return;
  const status = find("agent-email-status");
  if (mail.draft && mail.draft !== text) {
    status.textContent = appText("Check the previous reply before changing its text.");
    return;
  }
  const attempt = mail.pending ??= { requestId: crypto.randomUUID() };
  mail.attempts.set(mail.id, attempt);
  mail.draft = text;
  mail.generation++;
  attempt.sending = true;
  form.elements.text.readOnly = true;
  try {
    const result = await request(mail.url + "/replies", {text, requestId: attempt.requestId});
    if (agentEmail !== mail || session !== mail.account) return;
    showEmailDelivery(mail, result);
  } catch (error) {
    if (agentEmail !== mail || session !== mail.account) return;
    if ([401, 403, 404].includes(error.status)) return clearEmail();
    if (error.status === 422) releaseEmailAttempt(mail);
    if (error.status !== 422) mail.blocked = form.hidden = true;
    status.textContent = error.message || appText("Unable to confirm delivery.");
  } finally {
    attempt.sending = false;
    if (mail === agentEmail) form.elements.text.readOnly = Boolean(mail.pending);
  }
});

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
  button.textContent = agentSMS?.attempt ? appText("Retry same local reply") : appText("Send local reply");
}

const smsReplyLabels = new Map([
  ["queued", appText("Queued for local fixture")],
  ["unknown", appText("Checking receipt. No resend needed.")],
  ["received", appText("Received by local fixture")],
  ["blocked", appText("Blocked")],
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
    state.textContent = smsReplyLabels.get(reply.status) || appText("Status unavailable");
    const text = document.createElement("p");
    text.textContent = reply.text;
    row.append(state, text);
    return row;
  }));
}

function showAgentSMSStatus(current) {
  const status = find("agent-sms-status");
  const message = current.status || (current.canReply ? "" : appText("Replies are unavailable for this interaction."));
  if (status.textContent !== message) status.textContent = message;
}

function confirmAgentSMSReply(current, reply) {
  current.attempt = null;
  current.draft = "";
  current.status = "";
  find("agent-sms-reply-form").elements.text.value = "";
  if (current.available) find("agent-sms-status").textContent = (smsReplyLabels.get(reply.status) || appText("Reply recorded")) + ".";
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
    const inbound = sms.messages?.map(message => message.text) || [sms.text];
    if (sms.earlier) inbound.unshift(appText("Showing the latest 50 incoming messages."));
    find("agent-sms-text").replaceChildren(...inbound.map(text => {
      const line = document.createElement("span");
      line.style.display = "block";
      line.textContent = text;
      return line;
    }));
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
  button.textContent = agentChat.attempt ? appText("Retry same reply") : appText("Send reply");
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
  author.textContent = message.author === "agent" ? appText("Agent") : message.author === "system" ? appText("System") : appText("Visitor");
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
      if (!chat.attempt) find("agent-chat-status").textContent = appText("Chat may be stale. Refresh to check for messages.");
    }
  } finally {
    chat.loading = false;
    updateAgentChatControls();
  }
}

async function loadAgentSnapshot() {
  const account = session;
  const snapshot = () => account?.workspaceUpdates === true
    ? workspaceSnapshot(account, agentSnapshotPath(), 8000)
    : request(agentSnapshotPath());
  const source = voiceTransferAttempt?.id ?? (voiceTransfer?.state === "pending" ? voiceTransfer.id : null);
  const data = await snapshot();
  if (account !== session) throw new RequestError(0, appText("Refresh to load current data."));
  if (source && !data.voiceTransfer) {
    try {
      const result = await request("/api/agent/voice/transfer/status", { id: source }, undefined, 2000);
      if (voiceTransferResult(result, source)) data.voiceTransfer = result;
      if (result?.state === "transferred" && data.work?.id === source) {
        return { ...await snapshot(), voiceTransfer: result };
      }
    } catch (error) {
      if (error.status === 401) throw error;
    }
  }
  if (data.callbackReserved || callbackReserveAttempt || callbackCancelAttempt) {
    const status = await request("/api/agent/voice/callback/reservation", undefined, undefined, 2000);
    if (!status || (status.reservation !== null && !callbackResult(status.reservation, true))) {
      throw new RequestError(0, appText("Could not confirm the callback reservation. Refresh to try again."));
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
        // Only the live owner can carry a previously confirmed lease across refresh.
        const active = callbackBrowserAttempt;
        const matching = held.state === "connected" && held.browser.active && active?.active &&
          active.session === session && active.attemptId === scope.attemptId &&
          active.interactionId === scope.interactionId && active.revision === scope.revision &&
          active.requestId === scope.requestId && active.deadline === scope.deadline;
        if (!callbackBrowserReceipt(pending, matching ? active : scope)) delete held.browser;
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
  const account = session;
  try {
    const data = await loadAgentSnapshot();
    if (account === session && (!account?.workspaceUpdates || !document.hidden)) renderAgent(data);
  } catch (error) {
    if (account !== session) return;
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
        throw new RequestError(0, appText("Could not confirm the callback request."));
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
      if (uncertain) throw new RequestError(error.status, appText("Could not confirm the callback request. Retry the same request."));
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
      throw new RequestError(404, appText("The callback reservation is unavailable."));
    }
    attempt.stream = stream;
    track = stream.getAudioTracks()[0];
    if (!track || track.readyState !== "live") throw new Error(appText("Microphone audio is unavailable."));
    track.addEventListener("ended", () => closeCallbackBrowserMedia(attempt, appText("Microphone access ended.")), { once: true });
  }
  const peer = new RTCPeerConnection({ iceServers: [], iceCandidatePoolSize: 0 });
  attempt.peer = peer;
  try {
    const pcmu = RTCRtpSender.getCapabilities("audio")?.codecs.filter(codec =>
      codec.mimeType.toLowerCase() === "audio/pcmu" && codec.clockRate === 8000 && (codec.channels ?? 1) === 1);
    if (!pcmu?.length) throw new RequestError(400, appText("This browser cannot prepare PCMU audio."));
    const transceiver = peer.addTransceiver(track ?? "audio", { direction: "sendrecv", ...(track ? { streams: [attempt.stream] } : {}) });
    transceiver.setCodecPreferences(pcmu);
    const offer = await peer.createOffer();
    if (attempt.active && ownsCallbackBrowser(attempt)) {
      peer.onconnectionstatechange = () => {
        if (["disconnected", "failed"].includes(peer.connectionState)) {
          closeCallbackBrowserMedia(attempt, appText("The browser audio connection ended."));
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
    if (!callbackBrowserReceipt(result, attempt)) throw new RequestError(404, appText("The callback audio request is unavailable."));
    attempt.pollRetried = false;
    attempt.confirmed = true;
    if (result.answer !== undefined) {
      if (!safeBrowserAnswer(result.answer, result.privateStation) || (attempt.answer && attempt.answer !== result.answer)) {
        throw new Error(appText("The callback audio answer changed."));
      }
      if (!attempt.answer) {
        await attempt.peer.setRemoteDescription({ type: "answer", sdp: result.answer });
        if (!ownsCallbackBrowser(attempt)) return;
        attempt.answer = result.answer;
      }
    } else if (attempt.answer && (result.connected !== true || !result.connectedLeaseId || !result.connectedUntil)) {
      throw new Error(appText("The callback audio answer is no longer authorized."));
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
      notice(appText("Your access has ended. Sign in again."), true);
      return;
    }
    closeCallbackBrowserMedia(attempt, appText("The callback audio connection is unavailable."));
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
    if (!callbackBrowserReceipt(result, attempt)) throw new RequestError(0, appText("Could not confirm the connection request."));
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
      notice(appText("Your access has ended. Sign in again."), true);
      return;
    }
    if (error.status === 404 || error.status === 409) void pollAgent(true);
    if (uncertain && attempt.active) {
      void pollCallbackBrowserMedia(attempt);
    }
    if (!uncertain) notice(error instanceof RequestError ? error.message : appText("Browser audio could not be prepared."), true);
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
        throw new RequestError(0, appText("No transfer destination is available."));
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
      if (error.status === 404) throw new RequestError(404, appText("No transfer destination is available."));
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
        throw new RequestError(0, appText("Could not confirm the transfer request."));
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
        throw new RequestError(error.status, appText("Could not confirm the transfer request. Retry the same request."));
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
        throw new RequestError(0, appText("Could not confirm the answer."));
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
        throw new RequestError(error.status, appText("Could not confirm the answer. Retry to keep the same station code."));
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
        throw new RequestError(0, appText("Could not confirm the end call request."));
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
        throw new RequestError(0, appText("Could not confirm the hold request."));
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
      if (action === "availability" && typeof snapshot?.available !== "boolean") {
        throw new RequestError(0, appText("Incomplete availability response."));
      }
      if (action === "availability") presenceLost = false;
      renderAgent(snapshot);
      if (nextHadFocus && (snapshot.work?.channel === "voice" || snapshot.callbackOffer) &&
          (document.activeElement === document.body || find("work-actions").hidden)) {
        find("work-title").focus();
      }
      if (action === "next" && !snapshot.work && !snapshot.callbackOffer && !snapshot.callbackReserved) {
        notice(appText("There is no eligible interaction waiting."));
      }
    } catch (error) {
      if (error.status === 409 || (error.status === 404 && (action === "accept" || action === "decline"))) {
        await refreshAgent().catch(() => {});
      }
      if (action === "availability" && (error.status === 0 || error.status >= 500)) {
        // The server may have acquired or released the lease before the reply was lost.
        agentLease = null;
        presenceLost = false;
        markAgentStale();
        void pollAgent(true);
        throw new RequestError(error.status, appText("Could not confirm availability. Check the refreshed status before trying again."));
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
      if (!agentFresh || dispositionChoiceRequired || !current || callLaterMatches(current) || current.state !== "wrap_up" || current.id !== work?.id ||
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
        throw new RequestError(0, appText("Could not confirm the completion. Retry using the same request."));
      }
      const receipt = snapshot.callbackCompletion;
      if (attempt.payload.attemptId && (!["stored", "replayed"].includes(receipt?.outcome) ||
          receipt.interactionId !== attempt.payload.id || receipt.revision !== attempt.payload.revision + 1)) {
        throw new RequestError(0, appText("Could not confirm the completion. Retry using the same request."));
      }
      completionAttempt = null;
      renderAgent(snapshot);
      notice(appText("Interaction completed."));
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

const pauseRequests = { agent: 0, supervisor: 0 };
const callbackHistoryLabels = new Map([
  ["interaction.callback_cancelled",appText("Callback cancelled")],
  ["interaction.callback_exhausted",appText("Callback attempts exhausted")],
  ["interaction.callback_platform_exhausted",appText("Platform retries exhausted")],
  ["interaction.callback_resumed",appText("Callback resumed")],
  ["interaction.callback_deferred_cancelled",appText("Deferred callback cancelled")]
]);
function clearCallbackPauses(role) {
  pauseRequests[role]++;
  const panel = find(role + "-pauses");
  panel.open = false;
  panel.querySelector("div").replaceChildren();
}
async function readCallbackPauses(role) {
  const panel = find(role + "-pauses"), box = panel.querySelector("div");
  const account = session, sequence = ++pauseRequests[role];
  const current = () => session === account && account?.role === role && !document.hidden &&
    panel.open && !panel.hidden && sequence === pauseRequests[role];
  if (!current()) return;
  try {
    const { pauses } = await request("/api/" + role + "/callback-pauses");
    if (!current()) return;
    const rows = (pauses || []).map(item => {
      const row = document.createElement("article");
      const title = document.createElement("strong");
      title.textContent = item.reasonLabel + appText(" · Due ") + new Date(item.dueAt).toLocaleString(globalThis.PoutineUI?.locale);
      if (item.platformFault) row.classList.add("error");
      const detail = document.createElement("p");
      detail.textContent = appText("Interaction ") + item.interactionId + appText(" · Queue ") + item.queueId +
        appText(" · Deferred ") + new Date(item.deferredAt).toLocaleString(globalThis.PoutineUI?.locale);
      detail.className = "hint";
      row.append(title, detail, item.note || "");
      return row;
    });
    box.replaceChildren(...(rows.length ? rows : [appText("No callback notes or deferrals to show.")]));
  } catch (error) {
    if (!current()) return;
    box.textContent = appText("Callback details unavailable. Close and reopen to retry.");
    if (error.status === 401) welcome(true);
  }
}
for (const role of Object.keys(pauseRequests)) {
  find(role + "-pauses").addEventListener("toggle", event => {
    if (event.target.open) void readCallbackPauses(role);
    else clearCallbackPauses(role);
  });
}

let choiceKey = "";
function livePauseWork(data) {
  const r = data?.callbackReservation;
  const o = r?.callLater;
  if (data?.work || !data?.callbackReserved || r?.state !== "connected" || !r.browser?.endSupported ||
      !r.browser.active || !Number.isSafeInteger(r.browser.revision) || !Number.isSafeInteger(o?.policyRevision) ||
      !Number.isSafeInteger(o.delayMinutes) || o.delayMinutes < 1 || o.delayMinutes > 10080 ||
      !(o.attemptNumber >= 1 && o.attemptNumber < o.maxAttempts && o.maxAttempts <= 100)) return null;
  return { id: r.interactionId, callbackAttemptId: r.attemptId, revision: r.browser.revision + 1,
    state: "callback_active", callLaterDelay: o.delayMinutes, callLater: o };
}
find("callback-live-later").addEventListener("click", event => {
  const work = livePauseWork(agentSnapshot);
  if (work && !callLaterAttempt && !callbackBrowserAttempt?.endRequest) void callLater(work, event.currentTarget);
});
function renderCallbackChoices(work) {
  const options = work?.callLaterDelay && work.callLater;
  const key = options && (Array.isArray(options.reasons) || options.allowNote || options.allowCustomTime || options.allowFreeText)
    ? JSON.stringify([work.id, work.revision, work.callbackAttemptId, options]) : "";
  if (choiceKey === key) return;
  choiceKey = key;
  const panel = find("callback-choices"), reason = find("callback-why");
  panel.hidden = !key;
  const live = work?.state === "callback_active";
  panel.open = !live;
  const submit = find("callback-live-later");
  submit.hidden = !live;
  if (live) submit.textContent = appText("End call and call later (") + options.delayMinutes + appText(" min)");
  find("callback-attempt").textContent = "";
  reason.replaceChildren();
  for (const id of ["callback-note", "callback-at", "callback-other"]) {
    const input = find(id);
    input.value = "";
    input.parentElement.hidden = true;
  }
  if (!key) return;
  find("callback-attempt").textContent = appText("Attempt ") + options.attemptNumber + appText(" of ") + options.maxAttempts;
  if (options.reasons?.length) {
    reason.append(new Option(appText("Choose a reason"), ""));
    for (const item of options.reasons) reason.append(new Option(item.name, item.id));
    if (options.allowFreeText) reason.append(new Option(appText("Other (type your own)"), "custom"));
  } else {
    for (const [code, name] of Object.entries({customer_requested:appText("Customer requested"), no_answer:appText("No answer"), voicemail:appText("Voicemail"), other:appText("Other")}))
      reason.append(new Option(name, code));
  }
  find("callback-note").parentElement.hidden = !options.allowNote;
  find("callback-at").parentElement.hidden = !options.allowCustomTime;
  find("callback-delay").textContent = options.allowCustomTime
    ? appText("Choose a time within seven days or leave blank to use the default delay.") : "";
}
find("callback-why").addEventListener("change", event => {
  const other = find("callback-other");
  other.parentElement.hidden = event.target.value !== "custom";
  if (other.parentElement.hidden) other.value = "";
});
find("callback-at").addEventListener("input", event => {
  const live = livePauseWork(agentSnapshot);
  if (live) {
    find("callback-live-later").textContent = event.target.value ? appText("End call and call at chosen time") :
      appText("End call and call later (") + live.callLaterDelay + appText(" min)");
    return;
  }
  const button = find("work-actions").querySelector('[data-action="call-later"]');
  const minutes = agentSnapshot?.work?.callLaterDelay;
  if (button) button.textContent = event.target.value ? appText("Call at chosen time") :
    appText("Call later (") + minutes + (minutes === 1 ? appText(" minute)") : appText(" minutes)"));
});
function callbackChoice(work) {
  if (!choiceKey) return {};
  const options = work.callLater, result = {};
  if (Number.isSafeInteger(options.policyRevision)) result.policyRevision = options.policyRevision;
  const reason = find("callback-why").value;
  const invalid = (id, message) => {
    find("callback-choices").open = true;
    find(id).focus();
    notice(message, true);
    return null;
  };
  if (!reason) return invalid("callback-why", appText("Choose a callback reason."));
  if (reason === "custom") {
    result.freeText = find("callback-other").value.trim();
    if (!result.freeText) return invalid("callback-other", appText("Enter a callback reason."));
  } else if (options.reasons?.length) result.reasonId = reason;
  else result.reasonCode = reason;
  const note = find("callback-note").value.trim();
  if (note && options.allowNote) result.note = note;
  const at = find("callback-at");
  if (options.allowCustomTime && (at.value || at.validity.badInput)) {
    result.delayMinutes = Math.ceil((Date.parse(at.value) - Date.now()) / 60000);
    if (!(result.delayMinutes >= 1 && result.delayMinutes <= 10080))
      return invalid("callback-at", appText("Choose a future time within seven days."));
  }
  return result;
}

function callLater(work, control) {
  const hadFocus = document.activeElement === control;
  return operation(async () => {
    if (!callLaterAttempt) {
      const current = agentSnapshot?.work || livePauseWork(agentSnapshot);
      if (!agentFresh || completionAttempt || !["wrap_up", "callback_active"].includes(current?.state) || !current.callLaterDelay ||
          current.id !== work?.id || current.revision !== work.revision || current.callbackAttemptId !== work.callbackAttemptId) return;
      const choice = callbackChoice(current);
      if (!choice) return;
      const payload = Object.freeze({ interactionId: current.id, attemptId: current.callbackAttemptId,
        wrapRevision: current.revision, requestId: crypto.randomUUID(), ...choice });
      callLaterAttempt = { account: session, payload, uncertain: false, live: current.state === "callback_active", checks: 0 };
    }
    const attempt = callLaterAttempt;
    if (attempt.account !== session) return;
    attempt.uncertain = false;
    updateAgentControls();
    try {
      const receipt = await request("/api/agent/voice/callback/call-later", attempt.payload);
      if (attempt.account !== session || callLaterAttempt !== attempt) return;
      if (attempt.live && receipt?.outcome === "pending" && receipt.requestId === attempt.payload.requestId &&
          receipt.interactionId === attempt.payload.interactionId) {
        attempt.pending = true;
        if (++attempt.checks >= 12) {
          attempt.uncertain = true;
          attempt.checks = 0;
        } else {
          const check = () => {
            if (attempt !== callLaterAttempt || attempt.account !== session || attempt.uncertain) return;
            if (busy) setTimeout(check, 500);
            else void callLater(null, find("work-call-later-retry"));
          };
          setTimeout(check, 1000);
        }
        return;
      }
      const deferredAt = Date.parse(receipt?.deferredAt);
      const dueAt = Date.parse(receipt?.dueAt);
      if (!["stored", "replayed"].includes(receipt?.outcome) || receipt.interactionId !== attempt.payload.interactionId ||
          receipt.revision !== attempt.payload.wrapRevision + (attempt.live ? 2 : 1) || !Number.isFinite(deferredAt) || !(dueAt > deferredAt)) {
        throw new RequestError(0, appText("Could not confirm Call Later. Retry using the same request."));
      }
      if (attempt.account !== session || callLaterAttempt !== attempt) return;
      if (callLaterMatches(agentSnapshot?.work)) markAgentStale();
      callLaterAttempt = null;
      await refreshAgent().catch(() => {});
      notice(appText("Callback scheduled for ") + new Date(dueAt).toLocaleString(globalThis.PoutineUI?.locale) + ".");
      if (hadFocus) find("work-title").focus();
    } catch (error) {
      if (attempt.account !== session || callLaterAttempt !== attempt) return;
      attempt.uncertain = error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500;
      if (!attempt.uncertain) callLaterAttempt = null;
      if (error.status === 404 || error.status === 409) await refreshAgent().catch(() => {});
      if (error.status === 403) markAgentStale();
      if (hadFocus && attempt.uncertain) {
        // The operation enables the retry control when it releases the busy state.
        requestAnimationFrame(() => find("work-call-later-retry").focus());
      } else if (hadFocus && !control.isConnected) {
        find("work-title").focus();
      }
      throw error;
    }
  }, control);
}

async function openTenant(account, moveFocus) {
  if (!Object.hasOwn(roleLabels, account?.role)) {
    throw new RequestError(403, appText("This account has no workspace available in the local environment."));
  }
  if (tenantBookmark && (tenantBookmark.invalid || account.tenantSlug !== tenantBookmark.tenant ||
      (tenantBookmark.role && account.role !== tenantBookmark.role))) {
    throw new RequestError(403, appText("The signed-in account does not match this link. Use the matching account in a separate browser profile or open general sign-in."));
  }
  stopCallbackBrowser();
  if (session !== account) window.agentPhone?.stop();
  session = account;
  void window.workspaceStream?.connect();
  find("tenant-label").textContent = session.tenantName || session.tenantSlug;
  find("account-label").textContent = session.displayName || session.email;
  find("workspace-name").textContent = roleLabels[session.role] + appText(" Workspace");
  if (session.role === "admin") {
    navigation(Object.entries(adminSections).map(([key, [label]]) => [key, label, () => {
      adminSection(key, true);
      if (key === "callbacks") void operation(refreshCallbackPolicy, find("admin-refresh"));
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
    navigation([["queues", appText("Live queues")]]);
    show("supervisor", moveFocus);
    clearSupervisor(appText("Loading queue activity."));
    await refreshSupervisor();
    return;
  }
  if (session.role === "reporting") {
    navigation([["report", appText("Routing report")]]);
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
  navigation([["work", appText("My work")]]);
  show("agent", moveFocus);
  void window.qualityFeedback?.agent();
  globalThis.workHistory?.agent(session);
  find("availability-status").textContent = appText("Checking");
  find("work-state").hidden = true;
  find("work-detail").hidden = true;
  find("work-empty").hidden = false;
  find("work-empty").textContent = appText("Checking for assigned work.");
  await refreshAgent();
}

bindForm("operator-login", async (data, form) => {
  form.elements.password.value = "";
  const account = await request("/api/system/login", { username: data.username.trim().toLowerCase(), password: data.password });
  form.reset();
  await openSystem(account, true);
});

function validateSystemPassword(password) {
  const size = new TextEncoder().encode(password).length;
  if (size < 12 || size > 72) throw new RequestError(400, appText("Use a password between 12 and 72 bytes."));
}

bindForm("system-create-user", async ({ username, password }, form) => {
  username = username.trim().toLowerCase();
  if (!/^[a-z0-9][a-z0-9._-]{2,63}$/.test(username)) throw new RequestError(400, appText("Check the username format."));
  validateSystemPassword(password);
  form.elements.password.value = "";
  await request("/api/system/users", { username, password });
  form.reset();
  await refreshSystemUsers();
  notice(appText("Admin user ") + username + appText(" created. Share the temporary password privately."));
});

bindForm("system-change-password", async ({ currentPassword, newPassword, confirm }, form) => {
  if (newPassword !== confirm) throw new RequestError(400, appText("The new passwords do not match."));
  if (currentPassword === newPassword) throw new RequestError(400, appText("Choose a different password."));
  validateSystemPassword(newPassword);
  form.reset();
  await openSystem(await request("/api/system/password", { currentPassword, newPassword }), true);
  notice(appText("Password changed."));
});

bindForm("tenant-login", async (data, form) => {
  form.elements.password.value = "";
  if (tenantBookmark?.invalid) return;
  await request("/api/login", { ...data, tenant: tenantBookmark?.tenant ?? data.tenant.trim(), email: data.email.trim() });
  form.reset();
  await openTenant(await request("/api/session"), true);
});

bindForm("provision", async (data, form) => {
  await request("/api/tenants", data);
  form.reset();
  await refreshOperator();
  notice(appText("Tenant and first administrator created."));
});

function bindAdminMutation(id, path, message) {
  bindForm(id, async (data, form) => {
    if (id === "create-agent" && !stationCapacity.available) return;
    await request("/api/admin/" + path, data);
    form.reset();
    await refreshAdmin();
    notice(message);
  });
}

bindAdminMutation("create-agent", "agents", appText("Agent created and station reserved."));
bindAdminMutation("create-queue", "queues", appText("Queue created."));
bindAdminMutation("assign-agent", "members", appText("Agent assigned to the queue."));
find("create-interaction").addEventListener("input", updateIntakeControls);
bindForm("create-interaction", async (data, form) => {
  const account = session;
  let receipt;
  try {
    receipt = await request("/api/admin/interactions", data);
    if (!receipt?.id || !receipt.state) throw new RequestError(0, appText("Incomplete intake receipt."));
  } catch (error) {
    if (error.status === 0 || error.status >= 500) {
      throw new RequestError(error.status, appText("Could not confirm intake. Retry with the same external ID, queue and subject to recover the receipt."));
    }
    throw error;
  }
  if (account !== session || account?.role !== "admin") return;
  form.reset();
  if (receipt.state === "received") {
    const row = document.createElement("p");
    row.textContent = appText("Receipt ") + receipt.id + appText(" received. Waiting for the queue.");
    // Only one live poll per tab. Older receipts remain visible in the
    // tenant's backlog count and can be queried by ID after reconnect.
    find("intake-receipts").replaceChildren(row);
    void trackReceipt(account, receipt, row);
    return;
  }
  await refreshAdmin();
  if (account === session) notice(appText("Interaction queued."));
});

bindForm("disposition-form", async ({ id, label }, form) => {
  await request("/api/admin/dispositions", { id: id.trim(), label: label.trim() });
  form.reset();
  await refreshDispositions();
  notice(appText("Disposition created."));
});

find("disposition-group-form").addEventListener("change", updateDispositionMemberControls);
bindForm("disposition-group-form", async ({ name }, form) => {
  const memberIds = new FormData(form).getAll("memberId");
  if (!memberIds.length) return;
  await request("/api/admin/disposition-groups", { name: name.trim(), memberIds });
  form.reset();
  await refreshDispositions();
  notice(appText("Disposition group created."));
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
  find("disposition-queue-status").textContent = appText("Saving queue groups.");
  updateDispositionAssignmentControls();
  try {
    const data = await request(dispositionAssignmentPath(queueId), { expectedGroupIds, groupIds });
    if (assignment !== dispositionAssignment) return;
    assignment.groupIds = assignmentGroupIds(data);
    assignment.draft = new Set(assignment.groupIds);
    assignment.message = assignment.groupIds.length ? appText("Queue groups saved.") : appText("Queue now offers all codes.");
  } catch (error) {
    if (assignment === dispositionAssignment) {
      if (error.status === 0 || error.status === 408 || error.status >= 500) {
        assignment.conflict = true;
        assignment.message = appText("Could not confirm the save. Reload queue groups before saving again.");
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
  notice(appText("Local SMS binding created."));
});

find("sms-copy-key").addEventListener("click", async () => {
  const input = find("sms-signing-key");
  try {
    await navigator.clipboard.writeText(input.value);
    input.value = "";
    find("sms-key-fields").hidden = true;
    if (!find("sms-signing-details").hidden) find("sms-fixture-path").focus();
    notice(appText("Signing key copied."));
  } catch {
    if (!input.value) return;
    input.focus();
    input.select();
    notice(appText("Signing key selected. Use your browser’s copy command."));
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
      current.status = appText("Enter a reply before sending.");
      showAgentSMSStatus(current);
      return;
    }
    current.attempt = { requestId: crypto.randomUUID(), revision: current.revision, text };
  }
  current.generation += 1;
  current.status = appText("Queuing local reply.");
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
        ? appText("The reply may have been queued. Retry the same local reply to confirm.")
        : appText("The local reply was refused. Your draft is still in the form.");
      if (current.available) showAgentSMSStatus(current);
    }
    throw error;
  }
});

bindForm("operations-user-form", async (data, form) => {
  await request("/api/admin/operations/users", data);
  form.reset();
  await refreshOperations();
  notice(appText("Operations account created."));
});

find("operations-scope-form").elements.supervisorId.addEventListener("change", renderOperationsScope);
bindForm("media-grants", async ({ user, queue, mode, action }) => {
  find("media-grants-status").textContent = "";
  await request("/api/admin/media-grants", { user, queue, mode, allow: action === "grant" });
  find("media-grants-status").textContent = action === "grant" ? appText("Permission granted.") : appText("Permission revoked.");
});
bindForm("operations-scope-form", async ({ supervisorId }, form) => {
  const queueIds = new FormData(form).getAll("queueId");
  await request("/api/admin/operations/scopes", { supervisorId, queueIds });
  await refreshOperations();
  notice(queueIds.length ? appText("Queue access saved.") : appText("Queue access removed."));
});

bindForm("report-form", runReport);
find("report-export").addEventListener("click", downloadReport);
find("report-form").addEventListener("input", invalidateReport);
find("report-form").addEventListener("change", invalidateReport);

function refreshSupervisorCallbacks(to) {
  const period = find("supervisor-callback-period");
  const through = find("supervisor-callback-through");
  callbackLifecycle.supervisor.snapshot = to;
  through.max = new Date(to).toISOString().slice(0, 10);
  if (!through.validity.valid) {
    callbackLifecycle.supervisor.request += 1;
    callbackLifecycle.supervisor.range = null;
    clearCallbackLifecycleMetrics(find("supervisor-callback-lifecycle"), appText("Choose a valid date through today."));
    return;
  }
  if (through.value) to = through.valueAsNumber + dayMillis;
  find("supervisor-callback-range").textContent = through.value ? appText("Selected date range") : period.selectedOptions[0].textContent;
  return refreshCallbackLifecycle("supervisor", true, {
    from: new Date(to - Number(period.value) * dayMillis).toISOString(), to: new Date(to).toISOString(),
  });
}

function changeSupervisorHistory() {
  const panel = find("supervisor-callback-lifecycle");
  if (session?.role !== "supervisor" || !Number.isFinite(callbackLifecycle.supervisor.snapshot) || panel.hidden) return;
  clearCallbackLifecycleMetrics(panel, appText("Loading callbacks."));
  void refreshSupervisorCallbacks(callbackLifecycle.supervisor.snapshot);
}
find("supervisor-callback-period").addEventListener("change", changeSupervisorHistory);
find("supervisor-callback-through").addEventListener("change", changeSupervisorHistory);

for (const role of Object.keys(callbackLifecycle)) {
  const select = find(`${role}-callback-queue`);
  select.addEventListener("change", () => {
    const state = callbackLifecycle[role];
    const panel = find(`${role}-callback-lifecycle`);
    if (session?.role !== role || !state.range || !select.value || panel.hidden) return;
    clearCallbackLifecycleMetrics(panel, appText("Loading callbacks."));
    void loadCallbackLifecycleQueue(role, session, ++state.request, state.range, select.value);
  });
}

find("admin-voicemail-grants").addEventListener("change", updateVoicemailGrantControls);
bindForm("admin-voicemail-grants", () => changePlaybackAccess(false, !playbackSelection(voicemailGrants).granted));

find("quality-evidence-form").elements.interactionId.addEventListener("change", clearQualityEvidence);
bindForm("quality-evidence-form", async ({ interactionId }) => openQualityEvidence(interactionId));
find("quality-voicemail-form").elements.interactionId.addEventListener("change", clearQualityVoicemailReview);
bindForm("quality-voicemail-form", ({ interactionId }) => openQualityVoicemail(interactionId));
find("quality-voicemail-audio").addEventListener("error", (event) => {
  if (!qualityVoicemailReview || !event.currentTarget.hasAttribute("src")) return;
  clearQualityVoicemailReview();
  find("quality-voicemail-status").textContent = appText("This recording could not be played. Refresh to check access.");
});

find("quality-rubric-form").elements.scorecardId.addEventListener("change", selectQualityRubric);
find("quality-rubric-form").elements.version.addEventListener("change", invalidateQualityRubric);
bindForm("quality-rubric-form", async ({ scorecardId, version }) => {
  invalidateQualityRubric();
  const evidence = quality.evidence;
  if (!evidence || document.hidden || evidence.reviewUnavailable || evidence.evaluation || evidence.calibrationRequired) return;
  const card = quality.cards.find((item) => item.id === scorecardId);
  const revision = await request(scorecardVersionPath(scorecardId, version));
  if (document.hidden || evidence !== quality.evidence) return;
  quality.rubric = { scorecardId, revision };
  find("quality-rubric-title").textContent = (card?.name || appText("Scorecard")) + appText(" · version ") + revision.number;
  find("quality-grade-questions").replaceChildren(...revision.questions.map(gradeQuestion));
  find("quality-grade-form").hidden = false;
});

bindForm("quality-grade-form", async (data) => {
  const evidence = quality.evidence;
  const rubric = quality.rubric;
  if (!evidence || !rubric || document.hidden || evidence.reviewUnavailable || evidence.evaluation || evidence.calibrationRequired) return;
  const answers = Object.fromEntries(rubric.revision.questions.map((question) => [question.id, data[question.id] === "yes"]));
  try {
    const result = await request(evidencePath(evidence.interactionId) + "/evaluate", {
      scorecardId: rubric.scorecardId, version: rubric.revision.number, answers,
    });
    if (quality.evidence === evidence && !document.hidden) {
      showQualityEvaluation(result, rubric.revision);
      void window.qualityFeedback?.review(evidence.interactionId);
      showCompletedChats({ items: quality.items.map((item) => item.interactionId === evidence.interactionId
        ? { ...item, graded: true } : item) });
      notice(appText("Evaluation submitted."));
    }
  } catch (error) {
    if (quality.evidence !== evidence || document.hidden) return;
    clearQualityEvidence();
    find("quality-review-status").textContent = appText("Open the transcript again to review the current evaluation.");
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
  notice(edited ? appText("New scorecard version saved.") : appText("Scorecard created."));
});

bindForm("quality-version-form", async ({ number }) => {
  if (!quality.card) return;
  const revision = await request(scorecardVersionPath(quality.card.id, number));
  find("quality-version-title").textContent = appText("Version ") + revision.number + appText(" questions");
  find("quality-version-questions").replaceChildren(...revision.questions.map((question) => {
    const row = document.createElement("li");
    row.textContent = question.text + " · " + question.weight + (question.weight === 1 ? appText(" point") : appText(" points"));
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
  find("chat-invite-expiry").textContent = Number.isNaN(expiry.getTime()) ? "" : appText("Expires ") + historyTime.format(expiry);
  find("chat-invite").hidden = false;
  find("chat-invite-link").focus();
  notice(appText("Single-use invitation created."));
});

find("chat-invite-copy").addEventListener("click", async () => {
  const input = find("chat-invite-link");
  try {
    await navigator.clipboard.writeText(input.value);
    notice(appText("Visitor link copied."));
  } catch {
    input.focus();
    input.select();
    notice(appText("Visitor link selected. Use your browser’s copy command."));
  }
});

bindForm("agent-chat-form", async (data, form) => {
  const chat = agentChat;
  if (!chat?.view || ((!agentFresh || chat.stale) && !chat.attempt)) return;
  const text = data.text.trim();
  if (!chat.attempt && !text) {
    notice(appText("Enter a reply before sending."), true);
    return;
  }
  chat.attempt ??= { messageId: crypto.randomUUID(), text };
  chat.generation += 1;
  updateAgentChatControls();
  const status = find("agent-chat-status");
  status.textContent = appText("Sending reply.");
  try {
    const response = await request(chatAgentPath(chat) + "/messages", chat.attempt);
    if (chat !== agentChat) return;
    chat.attempt = null;
    form.reset();
    showAgentChat(chat, response);
    status.textContent = appText("Reply sent.");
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
    status.textContent = chat.attempt ? appText("The reply may have been received. Retry the same reply to confirm.") : "";
    throw error;
  }
});

bindForm("open-workflow", async (data) => {
  if (graphIsDirty() && !window.confirm(appText("Open the selected workflow and discard the current unsaved edits?"))) return;
  displayWorkflow(await request(workflowPath + "/" + encodeURIComponent(data.id)), true);
});

bindForm("create-workflow", async (data, form) => {
  if (graphIsDirty() && !window.confirm(appText("Create a workflow and discard the current unsaved edits?"))) return;
  const detail = await request(workflowPath, { name: data.name.trim(), graph: initialGraph(data.context) });
  form.reset();
  displayWorkflow(detail, true);
  const select = find("open-workflow").elements.id;
  if (![...select.options].some((option) => option.value === detail.id)) {
    select.append(new Option(detail.name + " · " + contextLabel(detail.channel + "/" + detail.role), detail.id));
  }
  select.value = detail.id;
  find("workflow-list-status").textContent = "";
  notice(appText("Workflow created."));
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
  find("workflow-editor-status").textContent = graphIsDirty() ? appText("Unsaved changes.") : "";
  updateWorkflowControls();
});

const previewLabels = new Map([
  ["enqueue_planned", appText("Enqueue planned.")],
  ["completed", appText("Preview completed.")],
  ["runtime_required", appText("Preview stopped at a node that requires live execution.")],
  ["invalid_graph", appText("The graph has validation issues.")],
  ["invalid_input", appText("The preview input has validation issues.")],
  ["evaluation_error", appText("Preview stopped when a node failed.")],
  ["step_limit", appText("Preview stopped at the step limit.")],
  ["canceled", appText("Preview was stopped before it finished.")],
  ["revision_mismatch", appText("The workflow changed. Review the current draft before previewing again.")],
]);

for (const [id, action] of [
  ["workflow-save", async () => {
    const data = await workflowRequest(selectedWorkflowPath() + "/save", { expectedHead: workflow.head }, { graph: graphInput() });
    displayWorkflow(data);
    notice(appText("Draft saved."));
  }],
  ["workflow-preview", async () => {
    const graph = graphInput();
    if (workflow.role === "callbackAlert") {
      const result = await workflowRequest(workflowPath + "/preview", {}, { graph });
      showWorkflowResult(result.status === "alert_validated" ? appText("Alert graph validated. Execution requires a matching rule and open hours.") :
        appText("Check the alert graph."), result.issues, result.trace);
      return;
    }
    const variables = find("workflow-variables").value;
    parseObject(variables, appText("Preview variables"));
    const booked = workflowHasBooking(graph);
    const result = await workflowRequest(workflowPath + "/preview", booked ? { bookedCallbacks: true } : {}, { graph, variables });
    const message = result.status === "callback_booking_previewed" && result.callbackBookedFor
      ? appText("Would book a callback for ") + result.callbackBookedFor + "."
      : result.status === "enqueue_planned" && result.enqueueQueueId
      ? appText("Would enqueue in queue ") + result.enqueueQueueId + "."
      : previewLabels.get(result.status) || appText("Preview finished.");
    showWorkflowResult(booked ? appText("Simulation with digit 1 and UTC for times without an offset. ") + message : message, result.issues, result.trace);
  }],
  ["workflow-publish", async () => {
    if (graphIsDirty()) return;
    const input = { expectedHead: workflow.head, expectedActive: workflow.active ?? 0 };
    if (workflow.role === "callbackAlert") input.callbackAlert = true;
    const data = await request(selectedWorkflowPath() + "/publish", input);
    displayWorkflow(data);
    notice(appText("Published local revision ") + (data.publication?.number ?? data.active) + ".");
  }],
  ["workflow-publish-voice", async () => {
    if (workflow?.channel !== "voice" || workflow.role !== "standard" || graphIsDirty()) return;
    const input = { expectedHead: workflow.head, expectedActive: workflow.active ?? 0 };
    if (workflowHasBooking(savedGraphText)) input.bookedCallbacks = true;
    const data = await request(selectedWorkflowPath() + "/publish-voice", input);
    displayWorkflow(data);
    notice(appText("Published voice revision ") + (data.publication?.number ?? data.active) + ".");
  }],
  ["workflow-reload", async () => {
    if (graphIsDirty() && !window.confirm(appText("Reload the saved draft and discard the current unsaved edits?"))) return;
    displayWorkflow(await request(selectedWorkflowPath()), true);
    notice(appText("Saved draft loaded."));
  }],
]) {
  const button = find(id);
  button.addEventListener("click", () => void operation(() => workflowAction(action), button));
}

for (const [id, action] of [
  ["system-refresh", refreshOperator],
  ["system-users-refresh", refreshSystemUsers],
  ["admin-refresh", refreshCurrentAdmin],
  ["agent-refresh", refreshAgent],
  ["supervisor-refresh", refreshSupervisor],
  ["quality-refresh", refreshQuality],
]) {
  const button = find(id);
  button.addEventListener("click", () => void operation(action, button));
}

find("position-task").addEventListener("input", () => {
  positionRead++;
  find("position-result").textContent = "";
});
document.addEventListener("visibilitychange", () => { if (document.hidden) resetPosition(); });
find("queue-position").addEventListener("submit", async (event) => {
  event.preventDefault();
  const account = session;
  if (account?.role !== "agent") return;
  const read = ++positionRead;
  const current = () => session === account && read === positionRead && !document.hidden;
  const output = find("position-result");
  output.textContent = appText("Checking position…");
  try {
    const data = await request("/api/agent/position", { taskId: find("position-task").value.trim() }, undefined, 3000);
    if (!current()) return;
    const asOf = Date.parse(data.SnapshotAt);
    const age = Date.now() - asOf;
    if (data.State === "not_ready" || !Number.isFinite(age) || age < 0 || age >= 30000) {
      output.textContent = appText("Position unavailable. Check again.");
      return;
    }
    const states = { reserved: appText("Being offered"), deferred: appText("Deferred"), not_waiting: appText("Not currently in line"),
      no_eligible_agents: appText("No eligible agents online") };
    if (data.State === "pending" && data.Position > 0) {
      const wait = data.Wait?.Available ? appText("Estimated wait ") + data.Wait.Seconds + appText(" seconds") : appText("Wait estimate unavailable");
      output.textContent = appText("Estimated position ") + data.Position + ". " + wait + ".";
    } else {
      output.textContent = (states[data.State] || appText("Position unavailable")) + ".";
    }
    output.textContent += appText(" As of ") + new Date(asOf).toLocaleTimeString(globalThis.PoutineUI?.locale) + ".";
    setTimeout(() => { if (current()) output.textContent = appText("Estimate expired. Check again."); }, 30000 - age);
  } catch {
    if (current()) output.textContent = appText("Position unavailable. Check the interaction ID and your queue access.");
  }
});

find("assignment-picker").addEventListener("change", ({currentTarget}) => {
  if (busy || !agentFresh || completionAttempt || session?.role !== "agent" || currentTarget.disabled) return;
  if (!agentSnapshot?.assignments?.some(item => item.work.id === currentTarget.value)) return;
  version++;
  renderSelectedAgent(agentSnapshot, currentTarget.value);
});
find("assignment-next").addEventListener("click", ({currentTarget}) => {
  if (!currentTarget.disabled && !currentTarget.hidden) void changeAgent("next", {}, currentTarget);
});

find("signout").addEventListener("click", () => void operation(async () => {
  window.workspaceStream?.stop();
  window.agentPhone?.stop();
  if (session?.role === "reporting") invalidateReport();
  stopBrowserRecovery();
  stopBrowserVoice();
  renderAgentVoicemail(null);
  resetQualityVoicemails();
  await request(operatorMode ? "/api/system/logout" : "/api/logout", {});
  welcome(true);
  notice(appText("Signed out."));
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
  find("agent-voicemail-status").textContent = appText("This recording could not be played. Refresh to check access.");
});

find("toggle-availability").addEventListener("click", (event) => {
  if (agentSnapshot && agentFresh) {
    void changeAgent("availability", { available: !agentSnapshot.available }, event.currentTarget);
  }
});

find("work-completion-retry").addEventListener("click", (event) => {
  if (completionAttempt?.uncertain) void completeInteraction(null, event.currentTarget);
});

find("work-call-later-retry").addEventListener("click", (event) => {
  if (callLaterAttempt?.uncertain) void callLater(null, event.currentTarget);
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
  const account = session;
  const current = () => account === session && startingVersion === version && !document.hidden;
  polling = true;
  try {
    const data = await loadAgentSnapshot();
    if (current()) renderAgent(data);
  } catch (error) {
    if (!current()) return;
    if (error.status === 401) {
      welcome(true);
      notice(appText("Your access has ended. Sign in again."), true);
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
if (operatorMode) {
  void operation(async () => {
    try {
      await openSystem(await request("/api/system/session"), false);
    } catch (error) {
      if (error.status !== 401 || operatorAccount) throw error;
    }
  });
} else {
  void operation(async () => {
    try {
      if (!tenantBookmark?.invalid) await openTenant(await request("/api/session"), false);
    } catch (error) {
      if (error.status !== 401 || session) throw error;
    }
  });
  window.setInterval(() => void pollAgent(), 5000);
  window.setInterval(() => void renewPresence(), 5000);
  window.setInterval(() => void pollSupervisor(), 5000);
  window.setInterval(() => void pollQualityVoicemails(), 5000);
  window.addEventListener("online", () => {
    void pollAgent(true);
    void pollSupervisor();
  });
  document.addEventListener("visibilitychange", () => {
    void renewPresence();
    if (document.hidden && session?.role === "agent") version += 1;
    void pollAgent(true);
    if (document.hidden) clearCallbackPauses("agent");
    if (document.hidden) {
      maskAgentSMS();
      clearEmail();
    }
    if (document.hidden) {
      renderAgentVoicemail(null);
      resetQualityVoicemails();
    } else {
      void pollQualityVoicemails();
    }
    if (document.hidden && session?.role === "supervisor") {
      supervisorRequest += 1;
      clearSupervisor(appText("Refresh to load current queue activity."));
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
    clearEmail();
  });
}
