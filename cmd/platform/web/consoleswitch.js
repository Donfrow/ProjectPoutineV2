"use strict";
window.consoleSwitchPanel = async function (container, tenantID, ui) {
  const path = "/api/system/switch/" + tenantID;
  const panel = document.createElement("section");
  panel.className = "panel stack";
  container.replaceChildren(panel);
  const add = (tag, text, parent = panel) => {
    const el = document.createElement(tag);
    el.textContent = text;
    parent.append(el);
    return el;
  };
  add("h2", "FreeSWITCH verification");
  add("p", "Load these settings into a temporary, isolated switch. It checks the dial plan and directory with loopback trunks. The installed switch, providers and active calls stay unchanged.");
  const status = add("p", "Checking configuration…");
  status.setAttribute("role", "status");
  const revisions = add("p", "");
  const actions = add("div", "");
  actions.className = "actions";
  const refresh = add("button", "Refresh status", actions);
  refresh.className = "secondary";
  refresh.type = "button";
  const queue = add("button", "Test configuration", actions);
  queue.type = "button";
  queue.hidden = true;
  const short = hash => hash ? hash.slice(0,12) : "none";
  let timer;
  async function update(input, retries = 16) {
    clearTimeout(timer);
    refresh.disabled = queue.disabled = true;
    try {
      const data = await ui.api(path, input);
      if (data.status === "offline") {
        status.textContent = "Optional switch verification is offline or not installed.";
        revisions.textContent = "";
        queue.hidden = true;
        queue.onclick = null;
        return;
      }
      const messages = {
        idle: "No test has run.",
        queued: "Waiting for the verification worker.",
        testing: "Checking FreeSWITCH reload and readback.",
        superseded: "The selected configuration changed. Start a new test.",
        failed: "Verification failed. Check the worker and retry.",
        verified: "Verified on the temporary switch."
      };
      status.textContent = data.status === "verified" && data.digest !== data.applied
        ? "Changes since the last verification need testing." : messages[data.status];
      revisions.textContent = "Current " + short(data.digest) + " · Requested " + short(data.desired)
        + " · Last verified " + short(data.applied) + (data.verified ? " on " + new Date(data.verified).toLocaleString() : "");
      queue.hidden = !ui.can("telephony") || !data.available || !data.resources;
      queue.onclick = () => update({digest: data.digest, attempt: data.attempt});
      if (["queued","testing"].includes(data.status) && retries > 0) {
        timer = setTimeout(() => {
          if (panel.isConnected && panel.getClientRects().length) update(undefined, retries - 1);
        }, 3000);
      }
    } catch (err) {
      status.textContent = err.message;
      queue.hidden = true;
    } finally {
      refresh.disabled = queue.disabled = false;
    }
  }
  refresh.onclick = () => update();
  await update();
};
