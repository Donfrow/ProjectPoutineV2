"use strict";

const chatText = globalThis.PoutineUI?.translator("chat") || (s => s);

const form = document.getElementById("chat-form");
const messageInput = form.elements.text;
const send = form.querySelector("button[type=submit]");
const refresh = document.getElementById("chat-refresh");
const status = document.getElementById("chat-status");
const messages = document.getElementById("chat-messages");
const pendingStorage = "poutine-v2.chat-start";
const states = new Map([
  ["pending", chatText("Waiting for an agent.")],
  ["queued", chatText("Waiting for an agent.")],
  ["offered", chatText("Waiting for an agent.")],
  ["active", chatText("An agent is available in this conversation.")],
  ["wrap_up", chatText("This conversation has ended.")],
  ["completed", chatText("This conversation has ended.")],
  ["abandoned", chatText("You left the queue.")],
  ["failed", chatText("This conversation could not be routed.")],
]);
const changes = {
  leave: {
    button: document.getElementById("chat-leave"),
    label: chatText("Leave queue"), retry: chatText("Retry leaving queue"), busy: chatText("Leaving queue."),
    uncertain: chatText("Leaving the queue may have succeeded. Retry to confirm."),
    from: ["pending", "queued", "offered"], to: ["abandoned"],
  },
  end: {
    button: document.getElementById("chat-end"),
    label: chatText("End chat"), retry: chatText("Retry ending chat"), busy: chatText("Ending chat."),
    uncertain: chatText("Ending the chat may have succeeded. Retry to confirm."),
    from: ["active"], to: ["wrap_up", "completed"],
  },
};
const timeFormat = new Intl.DateTimeFormat(globalThis.PoutineUI?.locale, { hour: "numeric", minute: "2-digit" });
const fragment = new URLSearchParams(location.hash.slice(1));
const offeredInvite = fragment.get("invite") || "";
if (fragment.has("invite")) history.replaceState(null, "", location.pathname);

let pending = loadAttempt();
if (offeredInvite && pending?.inviteToken !== offeredInvite) {
  pending = null;
  saveAttempt();
}
let invite = offeredInvite || pending?.inviteToken || "";
let view = null;
let stale = false;
let messageKey = "";
let busy = false;
let polling = false;
let generation = 0;
let changeAttempt = null;

function saveAttempt() {
  try {
    if (pending?.inviteToken) sessionStorage.setItem(pendingStorage, JSON.stringify(pending));
    else sessionStorage.removeItem(pendingStorage);
  } catch {
    // Keep the current attempt in memory if tab storage is unavailable.
  }
}

function loadAttempt() {
  try {
    const data = JSON.parse(sessionStorage.getItem(pendingStorage));
    if (typeof data?.inviteToken === "string" && typeof data.proof === "string" &&
        typeof data.messageId === "string" && typeof data.text === "string") return data;
  } catch {
    // A tab without stored credentials can use an invitation.
  }
  return null;
}

function makeProof() {
  const bytes = crypto.getRandomValues(new Uint8Array(32));
  return btoa(String.fromCharCode(...bytes)).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

async function call(path, data) {
  const headers = { Accept: "application/json" };
  if (data !== undefined) headers["Content-Type"] = "application/json";
  let response;
  try {
    response = await fetch(path, {
      method: data === undefined ? "GET" : "POST",
      body: data === undefined ? undefined : JSON.stringify(data),
      headers,
      credentials: "same-origin",
      cache: "no-store",
      redirect: "error",
      signal: AbortSignal.timeout(10000),
    });
  } catch {
    throw Object.assign(new Error(chatText("Could not reach the chat service.")), { status: 0 });
  }
  const result = await response.json().catch(() => null);
  if (!response.ok) {
    const message = typeof result?.error === "string" ? (globalThis.PoutineUI?.error?.(result.error) ?? result.error) : chatText("This chat request could not be completed.");
    throw Object.assign(new Error(message), { status: response.status });
  }
  return result;
}

function renderMessage(message) {
  const item = document.createElement("li");
  item.className = "chat-message";
  item.dataset.own = String(message.author === "visitor");
  const header = document.createElement("header");
  const author = document.createElement("strong");
  author.textContent = message.author === "visitor" ? chatText("You") : message.author === "agent" ? chatText("Agent") : chatText("System");
  header.append(author);
  const instant = new Date(message.createdAt);
  if (!Number.isNaN(instant.getTime())) {
    const time = document.createElement("time");
    time.dateTime = message.createdAt;
    time.textContent = timeFormat.format(instant);
    header.append(time);
  }
  const text = document.createElement("p");
  text.textContent = message.text;
  item.append(header, text);
  return item;
}

function ended() {
  return ["wrap_up", "completed", "abandoned", "failed"].includes(view?.state);
}

function canChange(change, conversation) {
  return Boolean(conversation?.threadId) && change.from.includes(conversation.state);
}

function renderControls() {
  form.hidden = !(invite || (view ? !ended() : pending));
  send.disabled = busy || Boolean(changeAttempt) || (stale && !pending);
  send.textContent = pending ? chatText("Retry same message") : chatText("Send message");
  messageInput.readOnly = busy || Boolean(pending) || Boolean(changeAttempt);
  refresh.hidden = Boolean(invite);
  refresh.disabled = busy;
  for (const [operation, change] of Object.entries(changes)) {
    const hasAttempt = changeAttempt?.operation === operation;
    change.button.hidden = !canChange(change, view) || Boolean(invite);
    change.button.disabled = busy || (stale && !hasAttempt);
    change.button.textContent = hasAttempt ? change.retry : change.label;
  }
}

function applyView(data) {
  if (typeof data?.threadId !== "string" || typeof data.state !== "string") {
    throw Object.assign(new Error(chatText("Could not confirm the conversation state.")), { status: 0 });
  }
  const previousThread = view?.threadId;
  view = data;
  stale = false;
  if (changeAttempt && (data.threadId !== changeAttempt.expectedThreadId || !canChange(changes[changeAttempt.operation], data))) {
    changeAttempt = null;
  }
  const changedThread = previousThread && previousThread !== data.threadId;
  if (changedThread) {
    messages.replaceChildren();
    messages.hidden = true;
    messageKey = "";
  }
  if (ended() || changedThread) {
    pending = null;
    saveAttempt();
    form.reset();
  }
  const records = data?.messages ?? [];
  const key = records.map((message) => message.id).join("/");
  if (key !== messageKey) {
    const followsLatest = messages.scrollHeight - messages.scrollTop - messages.clientHeight < 36;
    if (messageKey && key.startsWith(messageKey + "/")) {
      messages.append(...records.slice(messages.childElementCount).map(renderMessage));
    } else {
      messages.replaceChildren(...records.map(renderMessage));
    }
    messageKey = key;
    messages.hidden = records.length === 0;
    if (followsLatest) messages.scrollTop = messages.scrollHeight;
  }
  if (!pending && !changeAttempt) status.textContent = states.get(data.state) || chatText("Conversation open.");
  renderControls();
}

function requireInvite() {
  view = null;
  pending = null;
  changeAttempt = null;
  saveAttempt();
  messageKey = "";
  messages.replaceChildren();
  messages.hidden = true;
  messageInput.value = "";
  const text = chatText("Open a valid invitation link to start a conversation.");
  if (status.textContent !== text) status.textContent = text;
}

function accessLost(error) {
  return error.status === 401 || error.status === 403 || error.status === 404;
}

async function readChat() {
  if (invite || busy || polling) return;
  const version = generation;
  polling = true;
  try {
    const data = await call("/api/chat");
    if (version === generation) applyView(data);
  } catch (error) {
    if (version !== generation) return;
    if (accessLost(error)) {
      requireInvite();
    } else if (!pending && !changeAttempt) {
      stale = true;
      status.textContent = view
        ? chatText("Messages may be stale. Refresh to try again.")
        : chatText("Could not load the conversation. Refresh to try again.");
    }
  } finally {
    polling = false;
    renderControls();
  }
}

function uncertain(error) {
  return error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500;
}

async function changeConversation(operation) {
  const change = changes[operation];
  if (busy || !canChange(change, view) || (stale && !changeAttempt)) return;
  if (changeAttempt && changeAttempt.operation !== operation) return;
  const expectedThreadId = changeAttempt?.expectedThreadId ?? view.threadId;
  changeAttempt = { operation, expectedThreadId };
  busy = true;
  generation += 1;
  status.textContent = change.busy;
  renderControls();
  try {
    const result = await call("/api/chat/" + operation, { expectedThreadId });
    if (result?.threadId !== expectedThreadId || !change.to.includes(result.state)) {
      throw Object.assign(new Error(chatText("Could not confirm the conversation state.")), { status: 0 });
    }
    applyView(result);
  } catch (error) {
    if (uncertain(error)) {
      status.textContent = change.uncertain;
    } else if (accessLost(error)) {
      requireInvite();
    } else if (error.status === 409) {
      changeAttempt = null;
      try {
        const current = await call("/api/chat");
        applyView(current);
        if (pending && current.state === "active") {
          status.textContent = operation === "leave"
            ? chatText("An agent accepted the chat. You can retry the pending message.")
            : chatText("The chat is still active. You can retry the pending message.");
        }
      } catch (refreshError) {
        if (accessLost(refreshError)) requireInvite();
        else {
          stale = true;
          status.textContent = chatText("The conversation changed. Refresh to check its current state.");
        }
      }
    } else {
      changeAttempt = null;
      status.textContent = error.message;
    }
  } finally {
    busy = false;
    renderControls();
  }
}

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (busy || changeAttempt || (!invite && !view && !pending) || ended()) return;
  const text = messageInput.value.trim();
  if (!pending && !text) {
    status.textContent = chatText("Enter a message before sending.");
    return;
  }
  if (!pending) {
    pending = { messageId: crypto.randomUUID(), text };
    if (invite) Object.assign(pending, { inviteToken: invite, proof: makeProof() });
  }
  saveAttempt();
  busy = true;
  generation += 1;
  status.textContent = chatText("Sending message.");
  renderControls();
  try {
    const data = await call(pending.inviteToken ? "/api/chat/start" : "/api/chat/messages", pending);
    invite = "";
    pending = null;
    saveAttempt();
    form.reset();
    applyView(data);
  } catch (error) {
    if (uncertain(error)) {
      status.textContent = chatText("The message may have been received. Retry the same message to confirm.");
    } else {
      pending = null;
      saveAttempt();
      if ([401, 403, 404, 410].includes(error.status)) invite = "";
      status.textContent = error.message;
    }
  } finally {
    busy = false;
    renderControls();
  }
});

refresh.addEventListener("click", () => void readChat());
for (const [operation, change] of Object.entries(changes)) {
  change.button.addEventListener("click", () => void changeConversation(operation));
}
if (invite) {
  if (pending) messageInput.value = pending.text;
  status.textContent = pending
    ? chatText("Retry your first message to resume the same conversation.")
    : chatText("Send a message to start your conversation.");
  renderControls();
} else {
  void readChat();
}
window.setInterval(() => { if (!document.hidden) void readChat(); }, 3000);
document.addEventListener("visibilitychange", () => { if (!document.hidden) void readChat(); });
