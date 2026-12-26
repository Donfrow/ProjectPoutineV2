"use strict";
window.consoleSwitchPanel = async function (container, tenantID, ui) {
  const tr = globalThis.PoutineUI?.translator("console") || (s => s);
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
  add("h2", tr("FreeSWITCH verification"));
  add("p", tr("Load these settings into a temporary, isolated switch. It checks the dial plan and directory with loopback trunks. The installed switch, providers and active calls stay unchanged."));
  const status = add("p", tr("Checking configuration…"));
  status.setAttribute("role", "status");
  const revisions = add("p", "");
  const actions = add("div", "");
  actions.className = "actions";
  const refresh = add("button", tr("Refresh status"), actions);
  refresh.className = "secondary";
  refresh.type = "button";
  const queue = add("button", tr("Test configuration"), actions);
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
        status.textContent = tr("Optional switch verification is offline or not installed.");
        revisions.textContent = "";
        queue.hidden = true;
        queue.onclick = null;
        return;
      }
      const messages = {
        idle: tr("No test has run."),
        queued: tr("Waiting for the verification worker."),
        testing: tr("Checking FreeSWITCH reload and readback."),
        superseded: tr("The selected configuration changed. Start a new test."),
        failed: tr("Verification failed. Check the worker and retry."),
        verified: tr("Verified on the temporary switch.")
      };
      status.textContent = data.status === "verified" && data.digest !== data.applied
        ? tr("Changes since the last verification need testing.") : messages[data.status];
      revisions.textContent = tr("Current ") + short(data.digest) + tr(" · Requested ") + short(data.desired)
        + tr(" · Last verified ") + short(data.applied) + (data.verified ? tr(" on ") + new Date(data.verified).toLocaleString(globalThis.PoutineUI?.locale) : "");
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
