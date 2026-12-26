"use strict";
(() => {
  const tr = globalThis.PoutineUI?.translator("work") || (source => source);
  if (operatorMode) return;
  function element(tag, text) {
    const e = document.createElement(tag);
    if (text) e.textContent = text;
    return e;
  }
  function button(text, action) {
    const b = element("button", text);
    b.type = "button";
    b.className = "secondary";
    b.onclick = async () => {
      b.disabled = true;
      try { await action(); } finally { b.disabled = false; }
    };
    return b;
  }
  function panel(id, title) {
    const root = element("section");
    root.className = "panel form-stack";
    const info = element("p");
    info.setAttribute("role","status");
    const actions = element("div");
    actions.className = "actions";
    root.append(element("h3", title), info, actions);
    find(id).after(root);
    return { root, info, actions };
  }
  const admin = panel("admin-voicemail-grants", tr("Connected-call playback"));
  const toggle = element("button");
  toggle.type = "button";
  toggle.className = "secondary";
  admin.actions.append(toggle);
  window.renderRecordingGrants = ({ canEdit, granted, reason }) => {
    toggle.disabled = busy || !canEdit;
    toggle.textContent = granted ? tr("Revoke call playback") : tr("Grant call playback");
    toggle.onclick = () => operation(() => changePlaybackAccess(true, !granted), toggle);
    admin.info.textContent = reason || (granted
      ? tr("The selected reviewer can play completed calls in this queue.")
      : tr("The selected reviewer has no call playback access in this queue."));
  };
  updateVoicemailGrantControls();

  const agent = panel("work-actions", tr("Call recording"));
  agent.root.hidden = true;
  let id, current = 0, key = "", refresh;
  async function update(Action, Revision) {
    clearTimeout(refresh);
    const account = session, sequence = ++current;
    try {
      const r = await request("/api/agent/recording", { ID: id, Action, Revision });
      if (account !== session || sequence !== current) return;
      agent.root.hidden = false;
      const next = [id, r.Mode, r.State, r.Revision, r.Transferring].join("/");
      if (next === key) return;
      key = next;
      agent.actions.replaceChildren();
      const add = (text, action) => agent.actions.append(button(text, () => update(action, r.Revision)));
      if (r.Transferring && r.Mode !== "revoked" && r.State !== "final") {
        agent.info.textContent = tr("Transfer pending. Recording controls are limited. Do not share sensitive information.");
        if (r.Mode !== "off") add(tr("Withdraw consent"), "revoke");
      } else if (r.Mode === "off") {
        agent.info.textContent = tr("Only record a synthetic local call with the caller’s consent.");
        add(tr("Confirm consent and record"), "consent");
      } else if (r.Mode === "revoked") {
        agent.info.textContent = tr("Consent withdrawn. Playback disabled.");
      } else {
        agent.info.textContent = r.State === "failed" ? tr("Recording failed. Do not share sensitive information.")
          : r.State === "final" ? tr("Recording has stopped. The segment was saved.")
          : r.State !== r.Mode ? tr("Waiting for switch confirmation. Do not share sensitive information.")
          : r.Mode === "recording" ? tr("Recording is active.") : tr("Secure Pause confirmed.");
        if (r.State === r.Mode) {
          if (r.Mode === "paused") add(tr("Resume recording"), "resume");
          else add(tr("Secure Pause"), "pause");
        }
        add(tr("Withdraw consent"), "revoke");
      }
    } catch {
      if (sequence === current) {
        key = "";
        agent.actions.replaceChildren();
        agent.info.textContent = tr("Recording status unknown. Do not share sensitive information.");
      }
    } finally {
      if (id && sequence === current && account === session && account?.role === "agent") {
        refresh = setTimeout(() => {
          if (id && account === session && sequence === current) void update("status", 0);
        }, 1200);
      }
    }
  }
  window.renderRecordingControls = work => {
    const next = work?.channel === "voice" && work.state === "active" && !work.voiceEndPending ? work.id : null;
    if (next !== id) {
      clearTimeout(refresh);
      id = next;
      ++current;
      key = "";
      agent.root.hidden = true;
      agent.actions.replaceChildren();
    }
    if (id) void update("status", 0);
  };

  // A restored signed-in tab may already have rendered its active call.
  window.renderRecordingControls(agentSnapshot?.work);
  const quality = panel("quality-reviews", tr("Connected-call recordings"));
  const list = element("div");
  quality.root.append(list);
  window.clearCallRecordings = () => {
    for (const player of list.querySelectorAll("audio")) {
      player.pause();
      player.removeAttribute("src");
      player.load();
    }
    list.replaceChildren();
    quality.info.textContent = "";
  };
  window.addEventListener("pagehide", () => {
    window.clearCallRecordings();
    window.renderRecordingControls(null);
  });
  window.addEventListener("pageshow", event => {
    if (event.persisted) window.renderRecordingControls(agentSnapshot?.work);
  });
  quality.actions.append(button(tr("Load recordings"), async () => {
    const account = session;
    window.clearCallRecordings();
    try {
      const items = await request("/api/quality/recordings");
      if (session !== account) return;
      quality.info.textContent = items.length ? tr("Playback is audited. Recordings expire after 24 hours.") : tr("No recordings available.");
      for (const item of items) {
        const row = element("div");
        const label = new Date(item.At).toLocaleString(globalThis.PoutineUI?.locale) + " · " + item.Interaction;
        const player = element("audio");
        player.controls = true;
        player.preload = "none";
        player.setAttribute("aria-label", tr("Call ") + label);
        player.onerror = () => { if (session === account) quality.info.textContent = tr("Playback unavailable. Refresh access."); };
        player.src = "/api/quality/recordings/" + encodeURIComponent(item.ID);
        row.append(element("p", label), player);
        list.append(row);
      }
    } catch { if (session === account) quality.info.textContent = tr("Could not load recordings."); }
  }));
})();
