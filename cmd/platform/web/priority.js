"use strict";

// CAP-1/2. Both the editor and Agent snapshot use this closed set. A missing
// map on an older gateway must never turn into a write of default limits.
const digitalChannels = Object.entries({
  chat: "Chat", sms: "SMS", email: "Email", whatsapp: "WhatsApp", customapi: "Custom API", synthetic: "Synthetic"
});

function validChannelLimits(limits) {
  return !!limits && Object.keys(limits).length === digitalChannels.length && digitalChannels.every(([key]) => {
    const limit = limits[key];
    return typeof limit?.ready === "boolean" && Number.isInteger(limit.max) && limit.max >= 1 && limit.max <= 4 &&
      Object.keys(limit).length === 2;
  });
}

function priorityIssue(policy, change) {
  const skill = /^[a-z][a-z0-9_-]{0,31}$/;
  const integer = (value, max) => Number.isInteger(value) && value >= 0 && value <= max;
  const member = change.member;
  if ((change.requiredSkill && !skill.test(change.requiredSkill)) ||
      (member && (member.skills.some(s => !skill.test(s)) || member.skills.length > 8 ||
        member.skills.length !== new Set(member.skills).size))) {
    return "Use up to eight unique skill names per member. Start with a lowercase letter and use lowercase letters, digits, underscores or hyphens, up to 32 characters.";
  }
  if (!integer(change.overflowSeconds, 86400)) return "Enter a whole number of seconds from 0 to 86400.";
  if (member && !integer(member.dispatchPriority, 9)) return "Enter a whole priority number from 0 to 9.";
  if (member && (!integer(member.digitalMax, 4) || member.digitalMax < 1 || !Number.isSafeInteger(member.capacityRevision) || member.capacityRevision < 1)) {
    return "Choose one to four simultaneous digital tasks. Reload if the capacity version is missing.";
  }
  if (member) {
    const loaded = policy.members.find(m => m.agentId === member.agentId);
    if (!loaded || (loaded.channelLimits !== undefined && !validChannelLimits(loaded.channelLimits))) {
      return "Channel settings are incomplete. Reload routing before editing this member.";
    }
    if (loaded.channelLimits !== undefined && !validChannelLimits(member.channelLimits)) {
      return "Choose a limit from one to four for every digital channel.";
    }
  }
  for (const [id, age] of Object.entries(policy.offeredSeconds)) {
    const agent = member?.agentId === id ? member : policy.members.find(m => m.agentId === id);
    if (!agent?.slotEnabled || (change.requiredSkill && !agent.skills.includes(change.requiredSkill)) ||
        (agent.reserveAgent && age < change.overflowSeconds)) {
      return "This would invalidate a pending offer. Keep the agent eligible or wait until the offer is resolved and reload.";
    }
  }
  return "";
}

async function mountPriority(root, request, current) {
  const add = toolElement;
  const field = (container, name, tag) => add(add(container, "label", name), tag);
  const queue = field(root, "Queue", "select");
  const reload = add(root, "button", "Reload routing");
  reload.type = "button";
  const status = add(root, "p");
  status.setAttribute("role", "status");
  const editor = add(root, "div");
  editor.className = "form-stack routing-editor";
  let names, busy = false;
  function lock(value) {
    busy = queue.disabled = reload.disabled = value;
  }
  const path = () => "/api/admin/priority/" + encodeURIComponent(queue.value);
  async function load() {
    if (!current() || busy) return;
    lock(true);
    editor.replaceChildren();
    status.textContent = "Loading routing settings…";
    try {
      const directory = await request("/api/admin");
      if (!current()) return;
      names = new Map((directory.agents ?? []).map(a => [a.id, a.displayName + " · " + a.email]));
      const selected = queue.value;
      queue.replaceChildren();
      for (const q of directory.queues ?? []) add(queue, "option", q.name).value = q.id;
      if (!queue.value) {
        status.textContent = "Create a queue to configure routing.";
        return;
      }
      if (directory.queues.some(q => q.id === selected)) queue.value = selected;
      const data = await request(path());
      if (!current()) return;
      // The Admin directory's first page may omit members of this queue.
      const missing = data.members.map(m => m.agentId).filter(id => !names.has(id));
      for (let i = 0; i < missing.length; i += 100) {
        const batch = missing.slice(i, i + 100);
        const page = await request("/api/admin?agentIds=" + batch.map(encodeURIComponent).join(","));
        if (!current()) return;
        for (const a of page.agents) names.set(a.id, a.displayName + " · " + a.email);
      }
      render(data, "", missing.some(id => !names.has(id))
        ? "Some members are unavailable. Reload routing to refresh the member list." : "");
    } catch (error) {
      if (current()) status.textContent = error.status === 403 ? "Ask the settings owner for routing permission." : "Routing settings unavailable. Reload to try again.";
    } finally {
      lock(false);
    }
  }
  function render(data, selected, note) {
    editor.replaceChildren();
    status.textContent = note;
    const input = (label, type, max) => {
      const node = field(editor, label, "input");
      node.type = type;
      if (type === "number") {
        node.min = 0;
        node.max = max;
        node.step = 1;
      } else if (max) node.maxLength = max;
      return node;
    };
    const required = input("Required skill (optional)", "text", 32);
    required.value = data.requiredSkill;
    const delay = input("Wait before reserve agents can receive a task (seconds)", "number", 86400);
    delay.value = data.overflowSeconds;
    const member = field(editor, "Queue member", "select");
    add(member, "option", "Queue settings only").value = "";
    for (const m of data.members) {
      const option = add(member, "option", names.get(m.agentId) || "Agent name unavailable");
      option.value = m.agentId;
      option.disabled = !names.has(m.agentId);
    }
    member.value = selected;
    const skills = input("Member skills (comma separated)", "text", 270);
    const slot = input("Enable this member’s slot", "checkbox");
    const reserve = input("Reserve agent", "checkbox");
    const rank = input("Dispatch priority (0 first, 9 last)", "number", 9);
    add(editor, "p", "Primary agents go first, followed by reserves. Equal priorities go to the longest idle agent.").className = "hint";
    const capacity = input("Simultaneous digital tasks across all queues", "number", 4);
    capacity.min = 1;
    add(editor, "p", "This shared limit applies across all digital channels. Voice, voicemail and callbacks require an empty workspace.").className = "hint";
    const channels = add(editor, "div");
    add(channels, "h3", "Digital channels");
    add(channels, "p", "Clear Ready to pause new offers in every queue. Each channel also follows the shared limit. Pausing or lowering a limit keeps current offers and assignments. These settings control routing only.").className = "hint";
    const grid = add(channels, "div");
    grid.className = "channel-limits";
    const controls = digitalChannels.map(([key, label]) => {
      const row = add(grid, "fieldset");
      add(row, "legend", label);
      const ready = field(row, "Ready", "input");
      ready.type = "checkbox";
      const max = field(row, "Limit", "select");
      for (let n = 1; n <= 4; n++) add(max, "option", String(n)).value = String(n);
      ready.addEventListener("input", validate);
      max.addEventListener("input", validate);
      return {key, ready, max, row};
    });
    const footer = add(editor, "div");
    footer.className = "workflow-actions";
    const help = add(footer, "p");
    help.setAttribute("role", "status");
    const actions = add(footer, "div");
    actions.className = "actions";
    const save = add(actions, "button", "Save routing");
    const cancel = add(actions, "button", "Cancel");
    save.type = cancel.type = "button";
    cancel.className = "secondary";
    cancel.addEventListener("click", () => {
      if (current() && !busy) render(data, member.value, "Unsaved changes cleared.");
    });
    const selectedMember = () => data.members.find(item => item.agentId === member.value);
    function payload() {
      const change = {revision: data.revision, requiredSkill: required.value.trim(), overflowSeconds: delay.valueAsNumber};
      if (member.value) change.member = {
        agentId: member.value, slotEnabled: slot.checked, reserveAgent: reserve.checked,
        digitalMax: capacity.valueAsNumber, capacityRevision: selectedMember()?.capacityRevision,
        dispatchPriority: rank.valueAsNumber,
        skills: skills.value.trim() ? skills.value.split(",").map(s => s.trim()) : []
      };
      if (change.member && selectedMember()?.channelLimits !== undefined) {
        change.member.channelLimits = Object.fromEntries(controls.map(({key, ready, max}) =>
          [key, {ready:ready.checked, max:Number(max.value)}]));
      }
      return change;
    }
    function validate() {
      const change = payload();
      const initial = selectedMember()?.channelLimits;
      for (const {key, row} of controls) {
        const next = change.member?.channelLimits?.[key];
        row.setAttribute("data-changed", Boolean(next && (next.max !== initial?.[key]?.max || next.ready !== initial?.[key]?.ready)));
      }
      help.textContent = priorityIssue(data, change);
      save.disabled = Boolean(help.textContent);
    }
    function pick() {
      const m = selectedMember();
      for (const node of [slot, reserve, rank, skills, capacity]) node.disabled = !m;
      channels.hidden = !validChannelLimits(m?.channelLimits);
      for (const {key, ready, max} of controls) {
        ready.disabled = max.disabled = channels.hidden;
        ready.checked = !channels.hidden && m.channelLimits[key].ready;
        max.value = channels.hidden ? "" : String(m.channelLimits[key].max);
      }
      capacity.value = m?.digitalMax ?? "";
      slot.checked = Boolean(m?.slotEnabled);
      reserve.checked = Boolean(m?.reserveAgent);
      rank.value = m?.dispatchPriority ?? "";
      skills.value = m?.skills.join(", ") ?? "";
      validate();
    }
    member.addEventListener("change", pick);
    for (const node of [required, delay, slot, reserve, rank, skills, capacity]) node.addEventListener("input", validate);
    pick();
    if (note) member.focus();
    save.addEventListener("click", async () => {
      if (!current() || busy || save.disabled || priorityIssue(data, payload())) return;
      const change = payload();
      lock(true);
      editor.replaceChildren();
      status.textContent = "Saving routing settings…";
      try {
        const result = await request(path(), change);
        if (current()) render(result, change.member?.agentId ?? "", "Routing settings saved.");
      } catch (error) {
        if (current()) status.textContent = error.status === 409
          ? "Settings or offers changed. Reload to review the latest policy."
          : "Could not confirm the change. Reload to check the saved settings.";
      } finally {
        lock(false);
        if (current() && !editor.children.length) reload.focus();
      }
    });
  }
  queue.addEventListener("change", load);
  reload.addEventListener("click", load);
  await load();
}
