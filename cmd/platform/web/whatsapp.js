// DCH-11. No recipient or provider settings enter this browser contract.
(() => {
  const tr = globalThis.PoutineUI?.translator("work") || (source => source);
  const attempts = new WeakMap();
  const reasons = {
    "receive-only": tr("Replies are disabled for this WhatsApp account."),
    stopped: tr("The customer opted out. Replies are blocked."),
    expired: tr("The 24-hour reply window closed. Wait for a new customer message."),
    unconfirmed: tr("Delivery is unconfirmed. Wait for a verified receipt before sending again."),
    capacity: tr("The message store is full. Contact an administrator."),
    throttled: tr("Sending is temporarily limited. Availability refreshes automatically."),
  };
  const labels = {
    accepted: tr("Accepted by WhatsApp"), sending: tr("Submitting"), unknown: tr("Delivery unconfirmed"),
    sent: tr("Sent"), delivered: tr("Delivered"), read: tr("Read"), failed: tr("Failed"), conflict: tr("Conflicting receipts"),
  };
  let current;

  function clear() {
    if (!current) return;
    current.text.value = "";
    current.list.replaceChildren();
    current.panel.remove();
    current = null;
  }

  function active(p) {
    return current === p && agentEmail === p.mail && agentFresh && !document.hidden &&
      session === p.mail.account && agentSnapshot?.work?.id === p.mail.id &&
      agentSnapshot.work.revision === p.revision && ["active", "wrap_up"].includes(agentSnapshot.work.state);
  }

  function controls(p) {
    const pending = p.attempts.get(p.mail.id);
    p.text.disabled = !active(p) || !p.allowed || Boolean(pending?.sending);
    p.text.readOnly = Boolean(pending && p.locked);
    p.send.disabled = p.text.disabled || !p.text.value.trim();
    p.send.textContent = pending ? tr("Retry same reply") : tr("Send reply");
  }

  function render(p, view) {
    if (!active(p)) return;
    if (view?.revision !== String(p.revision) || !Array.isArray(view.replies)) return clear();
    const attempt = p.attempts.get(p.mail.id);
    if (attempt && view.replies.some(row => row.requestId === attempt.requestId)) {
      p.attempts.delete(p.mail.id);
      p.locked = false;
      p.text.value = "";
    }
    p.list.replaceChildren(...view.replies.map(row => {
      const line = document.createElement("li");
      line.textContent = (labels[row.status] ?? tr("Unconfirmed")) + " · " + row.text;
      return line;
    }));
    p.allowed = view.canReply === true && view.reason === "";
    p.status.textContent = !p.allowed ? reasons[view.reason] || tr("Replies are unavailable.") :
      p.attempts.has(p.mail.id) ? tr("No receipt found. Retry only the original reply using the same request.") : "";
    controls(p);
  }

  async function submit(p) {
    if (!active(p) || p.send.disabled || !p.allowed || !p.text.value.trim()) return;
    const attempt = p.attempts.get(p.mail.id) || { requestId: crypto.randomUUID() };
    if (attempt.sending) return;
    p.attempts.set(p.mail.id, attempt);
    attempt.sending = p.locked = true;
    p.allowed = false;
    p.generation++;
    p.status.textContent = tr("Submitting reply…");
    controls(p);
    try {
      const view = await request(p.mail.url + "/replies",
        { text: p.text.value, requestId: attempt.requestId, revision: p.revision }, undefined, 8000);
      render(p, view);
    } catch (error) {
      if (!active(p)) return;
      if ([401, 403, 404].includes(error.status)) return clearEmail();
      if ([409, 422, 429].includes(error.status)) {
        p.attempts.delete(p.mail.id);
        p.locked = false;
      }
      p.status.textContent = tr("Checking the reply status before allowing another send.");
    } finally {
      attempt.sending = false;
      if (active(p)) controls(p);
    }
  }

  function create(mail, revision) {
    const make = name => document.createElement(name);
    const panel = make("section"), form = make("form"), list = make("ol"), status = make("p");
    const label = make("label"), text = make("textarea"), send = make("button");
    panel.className = "chat-panel";
    form.className = "form-stack";
    status.className = "hint";
    list.className = "chat-messages";
    list.tabIndex = 0;
    list.setAttribute("aria-label", tr("WhatsApp replies"));
    status.setAttribute("role", "status");
    status.textContent = tr("Checking reply availability…");
    label.textContent = tr("WhatsApp reply");
    text.maxLength = 4096;
    text.required = true;
    text.rows = 3;
    label.append(text);
    send.type = "submit";
    send.className = "primary";
    form.append(label, send);
    panel.append(list, status, form);
    find("agent-email").append(panel);
    if (!attempts.has(session)) attempts.set(session, new Map());
    const p = { mail, revision, panel, list, status, text, send, attempts: attempts.get(session), generation: 0 };
    text.addEventListener("input", () => controls(p));
    form.addEventListener("submit", event => { event.preventDefault(); void submit(p); });
    return p;
  }

  async function refresh(work) {
    if (current && (current.mail !== agentEmail || current.revision !== work.revision)) clear();
    if (!agentEmail || agentEmail.channel !== "whatsapp" || agentEmail.id !== work.id) return;
    find("agent-email-status").textContent = "";
    const p = current ??= create(agentEmail, work.revision);
    controls(p);
    if (!active(p)) return clear();
    if (p.loading || p.attempts.get(p.mail.id)?.sending) return;
    const generation = p.generation;
    p.loading = true;
    try {
      const view = await request(p.mail.url + "/replies", undefined, undefined, 4000);
      if (generation === p.generation) render(p, view);
    } catch {
      if (active(p) && generation === p.generation) {
        clear();
        find("agent-email-status").textContent = tr("Could not verify delivery. Replies are paused.");
      }
    } finally {
      p.loading = false;
    }
  }
  window.whatsAppPanel = { clear, refresh };
})();
