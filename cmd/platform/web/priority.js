"use strict";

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
      if (current()) render(data, "", "");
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
    for (const m of data.members) add(member, "option", names.get(m.agentId) || m.agentId).value = m.agentId;
    member.value = selected;
    const skills = input("Member skills (comma separated)", "text", 270);
    const slot = input("Enable this member’s slot", "checkbox");
    const reserve = input("Reserve agent", "checkbox");
    const rank = input("Dispatch priority (0 first, 9 last)", "number", 9);
    const capacity = input("Simultaneous digital tasks across all queues", "number", 4);
    capacity.min = 1;
    add(editor, "p", "Digital capacity applies to this agent in every queue. Lowering it keeps existing assignments until they end. Voice, voicemail and callbacks require an empty workspace. Eligible primary agents go first, followed by reserves. Equal priorities go to the longest idle agent.").className = "hint";
    const help = add(editor, "p");
    help.setAttribute("role", "status");
    const save = add(editor, "button", "Save routing");
    save.type = "button";
    function payload() {
      const change = {revision: data.revision, requiredSkill: required.value.trim(), overflowSeconds: delay.valueAsNumber};
      if (member.value) change.member = {
        agentId: member.value, slotEnabled: slot.checked, reserveAgent: reserve.checked,
        digitalMax: capacity.valueAsNumber, capacityRevision: data.members.find(item => item.agentId === member.value)?.capacityRevision,
        dispatchPriority: rank.valueAsNumber,
        skills: skills.value.trim() ? skills.value.split(",").map(s => s.trim()) : []
      };
      return change;
    }
    function validate() {
      help.textContent = priorityIssue(data, payload());
      save.disabled = Boolean(help.textContent);
    }
    function pick() {
      const m = data.members.find(item => item.agentId === member.value);
      for (const node of [slot, reserve, rank, skills, capacity]) node.disabled = !m;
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
      }
    });
  }
  queue.addEventListener("change", load);
  reload.addEventListener("click", load);
  await load();
}
