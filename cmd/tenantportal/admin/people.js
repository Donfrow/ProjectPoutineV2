"use strict";

function renderPeople(section, root, ui) {
  const { Catalog, Config, Owner, Actor } = ui.data;
  const users = Catalog.Users || [];
  const queues = Catalog.Queues || [];
  const people = Config.People || {};
  const skills = people.Skills || [];
  const groups = people.Groups || [];
  const group = section === "groups";
  const accounts = Config.Accounts;
  const supportsAccounts = !!accounts && typeof accounts === "object" && !Array.isArray(accounts);
  const owner = supportsAccounts && !!Owner && Owner === Actor;
  const writable = ui.can(section) && (!group || owner);
  const direct = group && owner && ui.can("accounts");
  const assign = (key, values) => ui.run(() => ui.save(section, group ? {Groups: values} : { ...people, [key]: values }));

  function element(tag, parent, text, cls) {
    const node = document.createElement(tag);
    if (text !== undefined) node.textContent = text;
    if (cls) node.className = cls;
    parent.append(node);
    return node;
  }
  function button(parent, text, action) {
    const b = element("button", parent, text, "secondary");
    b.type = "button";
    b.onclick = action;
    return b;
  }
  function table(parent, caption, labels) {
    const frame = element("div", parent, undefined, "table-wrap");
    frame.tabIndex = 0;
    frame.setAttribute("role", "region");
    frame.setAttribute("aria-label", caption);
    const tbl = element("table", frame);
    const head = tbl.createTHead().insertRow();
    for (const label of labels) element("th", head, label).scope = "col";
    const body = tbl.createTBody();
    return values => {
      const row = body.insertRow();
      for (const value of values) row.insertCell().textContent = value;
      return row;
    };
  }
  function options(form, legend, key, choices, checked, empty) {
    const field = element("fieldset", form, undefined, "queue-grants");
    element("legend", field, legend);
    if (!choices.length) element("p", field, empty, "hint");
    for (const [id, title] of choices) {
      const label = element("label", field, undefined, "queue-option");
      const input = element("input", label);
      input.type = "checkbox";
      input.value = id;
      input.name = key;
      input.checked = checked.includes(id);
      element("span", label, title);
    }
    if (checked.some(id => !choices.some(([value]) => value === id))) {
      element("p", field, "Some selections are no longer available. Saving will remove them.", "hint");
    }
  }

  root.replaceChildren();
  const page = element("div", root, undefined, "stack");
  if (!writable && !direct) element("p", page, "You have read-only access to these settings.", "hint");

  const label = group ? "permission group" : "skill";
  const key = group ? "Groups" : "Skills";
  const records = group ? groups : skills;
  const capabilityLabels = new Map([["people", "Extension assignments"], ["skills", "Skills and queue requirements"], ["routing", "Inbound routes and business hours"]]);
  const queueLabels = new Map(queues.map(q => [q.ID, q.Name]));
  const linksKey = group ? "Permissions" : "Queues";
  const choices = group ? capabilityLabels : queueLabels;
  const candidates = users.filter(u => u.Role === (group ? "admin" : "agent"));
  const adminLabel = u => (u.Name ? u.Name + " · " : "") + u.Email + (u.ID === Actor ? " (you)" : "");
  const names = new Map(candidates.map(u => [u.ID, group ? adminLabel(u) : u.Name || u.Email]));
  const userName = id => names.get(id) || "Unavailable user";
  // Advisory mirror of tenantadmin.permissions and the missing-owner override.
  // Only ui.can and the authenticated setup endpoint authorize writes.
  function accessFor(list, grantsByUser = accounts) {
    const access = new Map(candidates.map(u => [u.ID, new Map()]));
    if (!Owner) return access;
    for (const [id, grants] of access) {
      for (const key of capabilityLabels.keys()) {
        if (id === Owner) grants.set(key, ["Settings owner"]);
        else if (supportsAccounts && grantsByUser[id]?.includes(key)) grants.set(key, ["Direct access"]);
        else if (!supportsAccounts && !list.length) grants.set(key, ["Default access"]);
      }
    }
    for (const item of list) {
      for (const id of item.Members || []) {
        const grants = access.get(id);
        if (!grants || id === Owner) continue;
        for (const key of item.Permissions || []) {
          if (!capabilityLabels.has(key)) continue;
          if (!grants.has(key)) grants.set(key, []);
          grants.get(key).push("Group: " + item.Name);
        }
      }
    }
    return access;
  }
  const saved = group && accessFor(groups);
  const cols = element("div", page, undefined, writable || direct ? "columns" : "stack");
  const panel = element("section", cols, undefined, "panel stack");
  element("h2", panel, group ? "Permission groups" : "Skills");
  if (group) {
    element("p", panel, Owner ? "Only the settings owner can edit groups. The owner always retains all permissions." : "No unique settings owner is available. Changes are disabled.", "hint");
    if (Owner) element("p", panel, "Settings owner: " + userName(Owner));
    if (Owner && supportsAccounts) element("p", panel, "Admins can edit settings granted directly or through any of their groups. Changing a group leaves direct access unchanged.");
  } else {
    element("p", panel, "Assign skills to agents and mark which queues require each skill. The preview uses every requirement for a queue. Live matching remains unchanged.", "hint");
    const actions = element("div", panel, undefined, "actions");
    button(actions, "Manage queues", () => ui.open("queues"));
    button(actions, "Manage agents", () => ui.open("agents"));
  }
  if (records.length) {
    const add = table(panel, group ? "Group permissions" : "Assigned skills",
      ["Name", group ? "Admins" : "Agents", group ? "Can edit" : "Required by", ...(writable ? ["Action"] : [])]);
    records.forEach((item, i) => {
      const row = add([item.Name, (item.Members || []).map(userName).join(", ") || "None",
        (item[linksKey] || []).map(id => choices.get(id) || "Unavailable").join(", ") || "None"]);
      if (writable) button(row.insertCell(), "Edit", () => editor(i, true)).setAttribute("aria-label", "Edit " + item.Name);
    });
  } else element("p", panel, group ? "No groups yet." : "No skills yet.", "empty");
  const side = element("div", cols, undefined, "stack");
  function review(form, {next, current, item, account}) {
    const proposed = account ? accessFor(groups, {...accounts, [account.UserID]: account.Permissions}) : accessFor(next);
    form.hidden = true;
    const panel = element("section", side, undefined, "panel stack");
    const heading = element("h2", panel, account ? "Review direct access" : "Review group changes");
    heading.tabIndex = -1;
    if (account) {
      element("p", panel, userName(account.UserID));
      const labels = keys => keys.map(key => capabilityLabels.get(key)).join(", ") || "None";
      element("p", panel, "Current direct access: " + labels(accounts[account.UserID] || []));
      element("p", panel, "New direct access: " + labels(account.Permissions));
    } else if (item) {
      element("p", panel, (current ? "Update " + current.Name + " to " : "Create ") + item.Name);
      element("p", panel, "Admins: " + (item.Members.map(userName).join(", ") || "None"));
      element("p", panel, "Can edit: " + (item.Permissions.map(key => capabilityLabels.get(key)).join(", ") || "None"));
    } else {
      element("p", panel, "Delete " + current.Name);
    }
    if (current && item?.Name !== current.Name) {
      const plans = (Config.Dialing?.Plans || []).filter(p => p.Groups?.includes(current.Name));
      const members = Config.Dialing?.Memberships?.find(g => g.Name === current.Name)?.Members || [];
      if (plans.length || members.length) {
        element("p", panel, "This removes " + members.length + " agent memberships and " + plans.length +
          " dial plan assignments from this group. Direct assignments and other groups stay in effect.");
      }
    }
    element("p", panel, "Based on active admins at the last refresh.", "hint");
    const changes = [];
    for (const u of candidates) {
      const before = saved.get(u.ID), after = proposed.get(u.ID);
      const gains = [], losses = [];
      for (const [key, title] of capabilityLabels) {
        if (before.has(key) !== after.has(key)) (after.has(key) ? gains : losses).push(title);
      }
      if (gains.length || losses.length) changes.push([adminLabel(u), gains.join(", ") || "None", losses.join(", ") || "None"]);
    }
    if (changes.length) {
      const add = table(panel, "Access changes", ["Admin", "Gains", "Losses"]);
      changes.forEach(add);
    } else element("p", panel, "No changes to effective setup access.");
    const actions = element("div", panel, undefined, "actions");
    button(actions, "Back to editor", () => {
      panel.remove();
      form.hidden = false;
      form.querySelector("input").focus();
    });
    button(actions, account ? "Save access" : item ? "Save group" : "Delete group",
      () => account ? ui.run(() => ui.save("accounts", account)) : assign(key, next)).className = "";
    heading.focus();
  }
  function editAccount(user, trigger) {
    side.replaceChildren();
    const form = element("form", side, undefined, "panel form-stack");
    element("h2", form, "Edit direct access");
    element("p", form, adminLabel(user));
    element("p", form, "Clear all selections to remove direct access. Group permissions still apply.", "hint");
    options(form, "Direct access", "Permissions", [...capabilityLabels], accounts[user.ID] || []);
    element("button", form, "Review access").type = "submit";
    form.onsubmit = event => {
      event.preventDefault();
      if (!form.hidden) review(form, {account: {UserID: user.ID, Permissions: new FormData(form).getAll("Permissions")}});
    };
    button(form, "Cancel", () => {
      if (writable) editor();
      else side.replaceChildren();
      trigger.focus();
    });
    form.querySelector("input").focus();
  }
  function editor(index = -1, focus = false) {
    side.replaceChildren();
    const current = records[index];
    const form = element("form", side, undefined, "panel form-stack");
    element("h2", form, (current ? "Edit " : "New ") + label);
    const name = element("input", element("label", form, "Name"));
    name.value = current?.Name || "";
    name.required = true;
    name.maxLength = 80;
    name.oninput = () => name.setCustomValidity("");
    options(form, group ? "Tenant admins" : "Agents", "Members", candidates.map(u => [u.ID, group ? adminLabel(u) : userName(u.ID) + " · " + u.Email]),
      current?.Members || [], group ? "No active tenant admins." : "Create agents to assign this skill.");
    options(form, group ? "Settings they can edit" : "Queues requiring this skill", linksKey, [...choices],
      current?.[linksKey] || [], "Create queues before assigning requirements.");
    element("button", form, group ? "Review changes" : current ? "Save changes" : "Create " + label).type = "submit";
    form.onsubmit = event => {
      event.preventDefault();
      if (form.hidden) return;
      const title = name.value.trim();
      if (!title || /\p{Cc}/u.test(title) || records.some((r,i) => i !== index && r.Name.toLowerCase() === title.toLowerCase())) {
        name.setCustomValidity("Enter a unique " + label + " name without control characters.");
        name.reportValidity();
        return;
      }
      const data = new FormData(form);
      const item = { Name: title, Members: data.getAll("Members"), [linksKey]: data.getAll(linksKey) };
      const next = records.slice();
      next[current ? index : next.length] = item;
      if (group) review(form, {next, current, item});
      else assign(key, next);
    };
    if (current) {
      const actions = element("div", form, undefined, "actions");
      button(actions, "Cancel", () => editor());
      button(actions, group ? "Review deletion" : "Delete", () => {
        const next = records.filter((_, i) => i !== index);
        if (group) review(form, {next, current});
        else if (window.confirm("Delete " + current.Name + "? This removes the requirement from every linked queue.")) assign(key, next);
      });
    }
    if (focus) name.focus();
  }
  if (writable) editor();
  if (group) {
    const access = element("section", page, undefined, "panel stack");
    element("h2", access, "Setup access");
    element("p", access, "Saved edit access by area at the last refresh. Only the settings owner can manage groups and change staff display names.", "hint");
    const add = table(access, "Setup access", ["Admin", ...capabilityLabels.values(), ...(direct ? ["Action"] : [])]);
    for (const u of candidates) {
      const grants = saved.get(u.ID);
      const row = add([adminLabel(u), ...Array.from(capabilityLabels.keys(), key => grants.get(key)?.join(", ") || "Read only")]);
      if (direct) {
        const cell = row.insertCell();
        if (u.ID !== Owner) {
          const trigger = button(cell, "Edit direct access", () => editAccount(u, trigger));
          trigger.setAttribute("aria-label", "Edit direct access for " + adminLabel(u));
        }
      }
    }
  } else {
    const preview = element("section", page, undefined, "panel stack");
    element("h2", preview, "Eligible queue members");
    element("p", preview, "Based on saved skills and queue membership. Availability and workload are excluded.", "hint");
    if (!queues.length) element("p", preview, "No queues yet.", "empty");
    else {
      const add = table(preview, "Queue eligibility preview", ["Queue", "Required skills", "Eligible agents"]);
      for (const q of queues) {
        const required = skills.filter(s => s.Queues?.includes(q.ID));
        const queueMembers = new Set(q.Members || []);
        const eligible = candidates.filter(u => queueMembers.has(u.ID) && required.every(s => s.Members?.includes(u.ID)));
        add([q.Name, required.map(s => s.Name).join(", ") || "None", eligible.map(u => userName(u.ID)).join(", ") || "None"]);
      }
    }
  }
}
