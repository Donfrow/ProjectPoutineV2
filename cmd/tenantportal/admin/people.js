"use strict";

function renderPeople(section, root, ui) {
  const tr = globalThis.PoutineUI?.translator("admin") || (s => s);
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
      element("p", field, tr("Some selections are no longer available. Saving will remove them."), "hint");
    }
  }

  root.replaceChildren();
  const page = element("div", root, undefined, "stack");
  if (!writable && !direct) element("p", page, tr("You have read-only access to these settings."), "hint");

  const label = group ? tr("permission group") : tr("skill");
  const key = group ? "Groups" : "Skills";
  const records = group ? groups : skills;
  const capabilityLabels = new Map([["people", tr("Extension assignments")], ["skills", tr("Skills and queue requirements")], ["routing", tr("Inbound routes and business hours")]]);
  const queueLabels = new Map(queues.map(q => [q.ID, q.Name]));
  const linksKey = group ? "Permissions" : "Queues";
  const choices = group ? capabilityLabels : queueLabels;
  const candidates = users.filter(u => u.Role === (group ? "admin" : "agent"));
  const adminLabel = u => (u.Name ? u.Name + " · " : "") + u.Email + (u.ID === Actor ? tr(" (you)") : "");
  const names = new Map(candidates.map(u => [u.ID, group ? adminLabel(u) : u.Name || u.Email]));
  const userName = id => names.get(id) || tr("Unavailable user");
  // Advisory mirror of tenantadmin.permissions and the missing-owner override.
  // Only ui.can and the authenticated setup endpoint authorize writes.
  function accessFor(list, grantsByUser = accounts) {
    const access = new Map(candidates.map(u => [u.ID, new Map()]));
    if (!Owner) return access;
    for (const [id, grants] of access) {
      for (const key of capabilityLabels.keys()) {
        if (id === Owner) grants.set(key, [tr("Settings owner")]);
        else if (supportsAccounts && grantsByUser[id]?.includes(key)) grants.set(key, [tr("Direct access")]);
        else if (!supportsAccounts && !list.length) grants.set(key, [tr("Default access")]);
      }
    }
    for (const item of list) {
      for (const id of item.Members || []) {
        const grants = access.get(id);
        if (!grants || id === Owner) continue;
        for (const key of item.Permissions || []) {
          if (!capabilityLabels.has(key)) continue;
          if (!grants.has(key)) grants.set(key, []);
          grants.get(key).push(tr("Group: ") + item.Name);
        }
      }
    }
    return access;
  }
  const saved = group && accessFor(groups);
  const cols = element("div", page, undefined, writable || direct ? "columns" : "stack");
  const panel = element("section", cols, undefined, "panel stack");
  element("h2", panel, group ? tr("Permission groups") : tr("Skills"));
  if (group) {
    element("p", panel, Owner ? tr("Only the settings owner can edit groups. The owner always retains all permissions.") : tr("No unique settings owner is available. Changes are disabled."), "hint");
    if (Owner) element("p", panel, tr("Settings owner: ") + userName(Owner));
    if (Owner && supportsAccounts) element("p", panel, tr("Admins can edit settings granted directly or through any of their groups. Changing a group leaves direct access unchanged."));
  } else {
    element("p", panel, tr("Assign skills to agents and mark which queues require each skill. The preview uses every requirement for a queue. Live matching remains unchanged."), "hint");
    const actions = element("div", panel, undefined, "actions");
    button(actions, tr("Manage queues"), () => ui.open("queues"));
    button(actions, tr("Manage agents"), () => ui.open("agents"));
  }
  if (records.length) {
    const add = table(panel, group ? tr("Group permissions") : tr("Assigned skills"),
      [tr("Name"), group ? tr("Admins") : tr("Agents"), group ? tr("Can edit") : tr("Required by"), ...(writable ? [tr("Action")] : [])]);
    records.forEach((item, i) => {
      const row = add([item.Name, (item.Members || []).map(userName).join(", ") || tr("None"),
        (item[linksKey] || []).map(id => choices.get(id) || tr("Unavailable")).join(", ") || tr("None")]);
      if (writable) button(row.insertCell(), tr("Edit"), () => editor(i, true)).setAttribute("aria-label", tr("Edit ") + item.Name);
    });
  } else element("p", panel, group ? tr("No groups yet.") : tr("No skills yet."), "empty");
  const side = element("div", cols, undefined, "stack");
  function review(form, {next, current, item, account}) {
    const proposed = account ? accessFor(groups, {...accounts, [account.UserID]: account.Permissions}) : accessFor(next);
    form.hidden = true;
    const panel = element("section", side, undefined, "panel stack");
    const heading = element("h2", panel, account ? tr("Review direct access") : tr("Review group changes"));
    heading.tabIndex = -1;
    if (account) {
      element("p", panel, userName(account.UserID));
      const labels = keys => keys.map(key => capabilityLabels.get(key)).join(", ") || tr("None");
      element("p", panel, tr("Current direct access: ") + labels(accounts[account.UserID] || []));
      element("p", panel, tr("New direct access: ") + labels(account.Permissions));
    } else if (item) {
      element("p", panel, (current ? tr("Update ") + current.Name + tr(" to ") : tr("Create ")) + item.Name);
      element("p", panel, tr("Admins: ") + (item.Members.map(userName).join(", ") || tr("None")));
      element("p", panel, tr("Can edit: ") + (item.Permissions.map(key => capabilityLabels.get(key)).join(", ") || tr("None")));
    } else {
      element("p", panel, tr("Delete ") + current.Name);
    }
    if (current && item?.Name !== current.Name) {
      const plans = (Config.Dialing?.Plans || []).filter(p => p.Groups?.includes(current.Name));
      const members = Config.Dialing?.Memberships?.find(g => g.Name === current.Name)?.Members || [];
      if (plans.length || members.length) {
        element("p", panel, tr("This removes ") + members.length + tr(" agent memberships and ") + plans.length +
          tr(" dial plan assignments from this group. Direct assignments and other groups stay in effect."));
      }
    }
    element("p", panel, tr("Based on active admins at the last refresh."), "hint");
    const changes = [];
    for (const u of candidates) {
      const before = saved.get(u.ID), after = proposed.get(u.ID);
      const gains = [], losses = [];
      for (const [key, title] of capabilityLabels) {
        if (before.has(key) !== after.has(key)) (after.has(key) ? gains : losses).push(title);
      }
      if (gains.length || losses.length) changes.push([adminLabel(u), gains.join(", ") || tr("None"), losses.join(", ") || tr("None")]);
    }
    if (changes.length) {
      const add = table(panel, tr("Access changes"), [tr("Admin"), tr("Gains"), tr("Losses")]);
      changes.forEach(add);
    } else element("p", panel, tr("No changes to effective setup access."));
    const actions = element("div", panel, undefined, "actions");
    button(actions, tr("Back to editor"), () => {
      panel.remove();
      form.hidden = false;
      form.querySelector("input").focus();
    });
    button(actions, account ? tr("Save access") : item ? tr("Save group") : tr("Delete group"),
      () => account ? ui.run(() => ui.save("accounts", account)) : assign(key, next)).className = "";
    heading.focus();
  }
  function editAccount(user, trigger) {
    side.replaceChildren();
    const form = element("form", side, undefined, "panel form-stack");
    element("h2", form, tr("Edit direct access"));
    element("p", form, adminLabel(user));
    element("p", form, tr("Clear all selections to remove direct access. Group permissions still apply."), "hint");
    options(form, tr("Direct access"), "Permissions", [...capabilityLabels], accounts[user.ID] || []);
    element("button", form, tr("Review access")).type = "submit";
    form.onsubmit = event => {
      event.preventDefault();
      if (!form.hidden) review(form, {account: {UserID: user.ID, Permissions: new FormData(form).getAll("Permissions")}});
    };
    button(form, tr("Cancel"), () => {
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
    element("h2", form, (current ? tr("Edit ") : tr("New ")) + label);
    const name = element("input", element("label", form, tr("Name")));
    name.value = current?.Name || "";
    name.required = true;
    name.maxLength = 80;
    name.oninput = () => name.setCustomValidity("");
    options(form, group ? tr("Tenant admins") : tr("Agents"), "Members", candidates.map(u => [u.ID, group ? adminLabel(u) : userName(u.ID) + " · " + u.Email]),
      current?.Members || [], group ? tr("No active tenant admins.") : tr("Create agents to assign this skill."));
    options(form, group ? tr("Settings they can edit") : tr("Queues requiring this skill"), linksKey, [...choices],
      current?.[linksKey] || [], tr("Create queues before assigning requirements."));
    element("button", form, group ? tr("Review changes") : current ? tr("Save changes") : tr("Create ") + label).type = "submit";
    form.onsubmit = event => {
      event.preventDefault();
      if (form.hidden) return;
      const title = name.value.trim();
      if (!title || /\p{Cc}/u.test(title) || records.some((r,i) => i !== index && r.Name.toLowerCase() === title.toLowerCase())) {
        name.setCustomValidity(tr("Enter a unique ") + label + tr(" name without control characters."));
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
      button(actions, tr("Cancel"), () => editor());
      button(actions, group ? tr("Review deletion") : tr("Delete"), () => {
        const next = records.filter((_, i) => i !== index);
        if (group) review(form, {next, current});
        else if (window.confirm(tr("Delete ") + current.Name + tr("? This removes the requirement from every linked queue."))) assign(key, next);
      });
    }
    if (focus) name.focus();
  }
  if (writable) editor();
  if (group) {
    const access = element("section", page, undefined, "panel stack");
    element("h2", access, tr("Setup access"));
    element("p", access, tr("Saved edit access by area at the last refresh. Only the settings owner can manage groups and change staff display names."), "hint");
    const add = table(access, tr("Setup access"), [tr("Admin"), ...capabilityLabels.values(), ...(direct ? [tr("Action")] : [])]);
    for (const u of candidates) {
      const grants = saved.get(u.ID);
      const row = add([adminLabel(u), ...Array.from(capabilityLabels.keys(), key => grants.get(key)?.join(", ") || tr("Read only"))]);
      if (direct) {
        const cell = row.insertCell();
        if (u.ID !== Owner) {
          const trigger = button(cell, tr("Edit direct access"), () => editAccount(u, trigger));
          trigger.setAttribute("aria-label", tr("Edit direct access for ") + adminLabel(u));
        }
      }
    }
  } else {
    const preview = element("section", page, undefined, "panel stack");
    element("h2", preview, tr("Eligible queue members"));
    element("p", preview, tr("Based on saved skills and queue membership. Availability and workload are excluded."), "hint");
    if (!queues.length) element("p", preview, tr("No queues yet."), "empty");
    else {
      const add = table(preview, tr("Queue eligibility preview"), [tr("Queue"), tr("Required skills"), tr("Eligible agents")]);
      for (const q of queues) {
        const required = skills.filter(s => s.Queues?.includes(q.ID));
        const queueMembers = new Set(q.Members || []);
        const eligible = candidates.filter(u => queueMembers.has(u.ID) && required.every(s => s.Members?.includes(u.ID)));
        add([q.Name, required.map(s => s.Name).join(", ") || tr("None"), eligible.map(u => userName(u.ID)).join(", ") || tr("None")]);
      }
    }
  }
}
