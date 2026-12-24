"use strict";

function renderPeople(section, root, ui) {
  const { Catalog, Config, Owner, Actor } = ui.data;
  const users = Catalog.Users || [];
  const queues = Catalog.Queues || [];
  const people = Config.People || {};
  const skills = people.Skills || [];
  const groups = people.Groups || [];
  const writable = ui.can(section);
  const names = new Map(users.map(u => [u.ID, u.Name || u.Email]));
  const userName = id => names.get(id) || "Unavailable user";
  const assign = (key, values) => ui.run(() => ui.save(section, { ...people, [key]: values }));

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
  if (!writable) element("p", page, "You have read-only access to these settings.", "hint");

  const group = section === "groups";
  const label = group ? "permission group" : "skill";
  const key = group ? "Groups" : "Skills";
  const records = group ? groups : skills;
  const capabilityLabels = new Map([["people", "Extension assignments"], ["skills", "Skills and queue requirements"], ["routing", "Inbound routes and business hours"]]);
  const queueLabels = new Map(queues.map(q => [q.ID, q.Name]));
  const linksKey = group ? "Permissions" : "Queues";
  const choices = group ? capabilityLabels : queueLabels;
  const candidates = users.filter(u => u.Role === (group ? "admin" : "agent"));
  const cols = element("div", page, undefined, writable ? "columns" : "stack");
  const panel = element("section", cols, undefined, "panel stack");
  element("h2", panel, group ? "Permission groups" : "Skills");
  if (group) {
    element("p", panel, Owner ? "Only the settings owner can edit groups. The owner always retains all permissions." : "No unique settings owner is available. Changes are disabled.", "hint");
    if (Owner) element("p", panel, "Settings owner: " + userName(Owner) + (Actor === Owner ? " (you)" : ""));
    if (Owner) element("p", panel, groups.length
      ? "Admins can edit the settings granted by any of their groups. Other settings are read only."
      : "All tenant admins can currently edit extensions, skills and routes. Creating the first group limits editing to its selected admins and the owner.");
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
  function editor(index = -1, focus = false) {
    side.replaceChildren();
    const current = records[index];
    const form = element("form", side, undefined, "panel form-stack");
    element("h2", form, (current ? "Edit " : "New ") + label);
    const name = element("input", element("label", form, "Name"));
    name.value = current?.Name || "";
    name.required = true;
    name.maxLength = 80;
    options(form, group ? "Tenant admins" : "Agents", "Members", candidates.map(u => [u.ID, userName(u.ID) + " · " + u.Email]),
      current?.Members || [], group ? "No active tenant admins." : "Create agents to assign this skill.");
    options(form, group ? "Settings they can edit" : "Queues requiring this skill", linksKey, [...choices],
      current?.[linksKey] || [], "Create queues before assigning requirements.");
    element("button", form, current ? "Save changes" : "Create " + label).type = "submit";
    form.onsubmit = event => {
      event.preventDefault();
      const data = new FormData(form);
      const item = { Name: name.value.trim(), Members: data.getAll("Members"), [linksKey]: data.getAll(linksKey) };
      const next = records.slice();
      next[current ? index : next.length] = item;
      assign(key, next);
    };
    if (current) {
      const actions = element("div", form, undefined, "actions");
      button(actions, "Cancel", () => editor());
      button(actions, "Delete", () => {
        const warning = group && records.length === 1
          ? " This restores editing of extensions, skills and routes to all tenant admins."
          : group ? " Members lose grants unique to this group." : " This removes the requirement from every linked queue.";
        if (window.confirm("Delete " + current.Name + "?" + warning)) assign(key, records.filter((_, i) => i !== index));
      });
    }
    if (focus) name.focus();
  }
  if (writable) editor();
  if (!group) {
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
