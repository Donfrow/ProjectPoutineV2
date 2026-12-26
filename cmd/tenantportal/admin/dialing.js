"use strict";

function renderDialing(root, ui) {
  const tr = globalThis.PoutineUI?.translator("admin") || (s => s);
  const {Catalog, Config, Actor, Owner} = ui.data;
  const editable = !!Owner && Owner === Actor && ui.can("dialing");
  const plans = Config.Dialing?.Plans || [];
  const memberships = Config.Dialing?.Memberships || [];
  const groups = (Config.People?.Groups || []).map(g => [g.Name, g.Name]);
  const agents = (Catalog.Users || []).filter(u => u.Role === "agent")
    .map(u => [u.ID, u.Name ? u.Name + " · " + u.Email : u.Email]);
  const names = new Map(agents);
  const roster = new Map(memberships.map(g => [g.Name, g.Members || []]));
  const save = (Plans, Memberships) => ui.run(() => ui.save("dialing", {Plans, Memberships}));

  function make(parent, tag, text, cls) {
    const node = document.createElement(tag);
    if (text != null) node.textContent = text;
    if (cls) node.className = cls;
    parent.append(node);
    return node;
  }
  function button(parent, label, action) {
    const node = make(parent, "button", label, action ? "secondary" : "");
    node.type = action ? "button" : "submit";
    if (action) node.onclick = action;
    return node;
  }
  function field(form, label, key, value, type = "input") {
    const node = make(make(form, "label", label), type);
    node.name = key;
    node.value = value || "";
    return node;
  }
  function choices(form, label, key, items, selected, empty) {
    const box = make(form, "fieldset", null, "queue-grants");
    make(box, "legend", label);
    if (!items.length) make(box, "p", empty, "hint");
    for (const [id, title] of items) {
      const line = make(box, "label", null, "queue-option");
      const input = make(line, "input");
      input.type = "checkbox";
      input.name = key;
      input.value = id;
      input.checked = selected?.includes(id) || false;
      make(line, "span", title);
    }
  }
  function live(form) {
    const output = make(form, "p", "", "hint");
    output.setAttribute("role", "status");
    return output;
  }
  const cols = make(root, "div", null, editable ? "columns" : "stack");
  const left = make(cols, "div", null, "stack");
  const list = make(left, "section", null, "panel stack");
  make(list, "h2", tr("Saved dial plans"));
  make(list, "p", tr("Any match from an agent’s own plans or groups allows the number. Without a matching plan the server denies the call."), "hint");
  if (!editable) make(list, "p", tr("Only the settings owner can change dial plans and memberships."), "hint");
  if (!plans.length) make(list, "p", tr("No dial plans yet."), "empty");
  const side = editable ? make(cols, "div", null, "stack") : null;
  for (const p of plans) {
    const detail = make(list, "details");
    make(detail, "summary", p.Name + " · " + p.Patterns.length + tr(" patterns"));
    make(detail, "p", p.Patterns.join(", "));
    make(detail, "p", tr("Direct agents · ") + (p.Users?.map(id => names.get(id)).join(", ") || tr("None")));
    make(detail, "p", tr("Groups · ") + (p.Groups?.join(", ") || tr("None")));
    if (p.Tags?.length) make(detail, "p", tr("Tags · ") + p.Tags.join(", "));
    if (editable) button(detail, tr("Edit plan"), () => editPlan(p, true)).setAttribute("aria-label", tr("Edit plan ") + p.Name);
  }
  if (editable) button(list, tr("New plan"), () => editPlan(null, true));

  const membership = make(left, "section", null, "panel stack");
  make(membership, "h2", tr("Group membership"));
  make(membership, "p", tr("Agent membership grants the group’s dial plans only. It gives no access to admin settings."), "hint");
  if (!groups.length) make(membership, "p", tr("Create a permission group first."), "empty");
  for (const [name] of groups) {
    const detail = make(membership, "details");
    make(detail, "summary", name);
    make(detail, "p", (roster.get(name) || []).map(id => names.get(id)).join(", ") || tr("No agents"));
    if (editable) button(detail, tr("Edit members"), () => editMembers(name)).setAttribute("aria-label", tr("Edit members of ") + name);
  }
  button(membership, tr("View permission groups"), () => ui.open("groups"));

  function editMembers(group) {
    side.replaceChildren();
    const form = make(side, "form", null, "panel form-stack");
    const title = make(form, "h2", tr("Agents in ") + group);
    title.tabIndex = -1;
    const assigned = plans.filter(p => p.Groups?.includes(group)).map(p => p.Name);
    make(form, "p", tr("Inherited plans · ") + (assigned.join(", ") || tr("None")));
    choices(form, tr("Agents"), "Members", agents, roster.get(group), tr("Create an agent first."));
    button(form, tr("Save membership")).disabled = !agents.length;
    button(form, tr("Cancel"), () => editPlan(null, true));
    form.onsubmit = event => {
      event.preventDefault();
      if (!agents.length) return;
      const Members = new FormData(form).getAll("Members");
      const next = memberships.filter(g => g.Name !== group);
      if (Members.length) next.push({Name:group, Members});
      save(plans, next);
    };
    title.focus();
  }
  function editPlan(current, focus = false) {
    side.replaceChildren();
    const form = make(side, "form", null, "panel form-stack");
    make(form, "h2", current ? tr("Edit plan") : tr("New plan"));
    const assigned = !!(current?.Users?.length || current?.Groups?.length);
    const name = field(form, tr("Plan name"), "Name", current?.Name);
    name.maxLength = 80;
    name.readOnly = assigned;
    if (assigned) make(form, "p", tr("Clear all user and group assignments and save before renaming or deleting this plan."), "hint");
    const patterns = field(form, tr("Patterns, one per line"), "Patterns", current?.Patterns.join("\n"), "textarea");
    patterns.rows = 5;
    patterns.spellcheck = false;
    make(form, "p", tr("Enter up to 100 unique patterns, each 1 to 32 characters. X matches one digit. A leading + must also be entered by the agent. For example, 2XXX matches 2045."), "hint");
    const tags = field(form, tr("Tags, one per line (optional)"), "Tags", current?.Tags?.join("\n"), "textarea");
    choices(form, tr("Direct agents"), "Users", agents, current?.Users, tr("Create an agent to assign this plan directly."));
    choices(form, tr("Permission groups"), "Groups", groups, current?.Groups, tr("Create a permission group first."));
    const issue = live(form);
    const actions = make(form, "div", null, "actions");
    const submit = button(actions, tr("Save plan"));
    const lines = input => input.value.split("\n").map(v => v.trim()).filter(Boolean);
    function read() {
      const Name = name.value.trim();
      const Patterns = [...new Set(lines(patterns))];
      const Tags = lines(tags);
      let problem = "";
      if (!Name || [...Name].length > 80 || /\p{Cc}/u.test(Name) ||
        plans.some(p => p !== current && p.Name.toLowerCase() === Name.toLowerCase()))
        problem = tr("Enter a unique name of 1 to 80 characters.");
      else if (!Patterns.length || Patterns.length > 100 ||
        Patterns.some(s => s.length > 32 || !/^\+?[0-9X]+$/.test(s)))
        problem = tr("Enter 1 to 100 valid patterns using digits, X and an optional leading +.");
      else if (Tags.some(t => [...t].length > 80 || /\p{Cc}/u.test(t)) ||
        new Set(Tags.map(t => t.toLowerCase())).size !== Tags.length)
        problem = tr("Use unique tags of 1 to 80 characters.");
      submit.disabled = !!problem;
      issue.textContent = problem;
      if (problem) return;
      const data = new FormData(form);
      return {Name, Patterns, Tags, Users:data.getAll("Users"), Groups:data.getAll("Groups")};
    }
    form.oninput = read;
    read();
    form.onsubmit = event => {
      event.preventDefault();
      const value = read();
      if (value) save(current ? plans.map(p => p === current ? value : p) : [...plans, value], memberships);
    };
    if (current) {
      button(actions, tr("Cancel"), () => editPlan(null, true));
      button(actions, tr("Delete plan"), () => {
        if (!assigned && window.confirm(tr("Delete the unassigned plan ") + current.Name + "?"))
          save(plans.filter(p => p !== current), memberships);
      }).disabled = assigned;
    }
    if (focus) name.focus();
  }
  if (editable) editPlan();

  const check = make(root, "form", null, "panel form-stack");
  make(check, "h2", tr("Check a number"));
  make(check, "p", tr("Tests the saved dial policy against the entered number before adding a country code. This never places a call."), "hint");
  const agent = field(check, tr("Agent"), "userId", "", "select");
  for (const [id, label] of agents) make(agent, "option", label).value = id;
  const digits = field(check, tr("Entered number"), "digits", "");
  digits.type = "tel";
  digits.autocomplete = "off";
  const submit = button(check, tr("Check number"));
  const result = live(check);
  let sequence = 0;
  check.oninput = () => {
    sequence++;
    result.textContent = !agent.value ? tr("Create an agent first.") :
      digits.value.length > 32 || !/^\+?[0-9]+$/.test(digits.value) ? tr("Use 1 to 32 characters with digits and an optional leading +.") : "";
    submit.disabled = !!result.textContent;
  };
  check.oninput();
  check.onsubmit = event => {
    event.preventDefault();
    check.oninput();
    if (submit.disabled) return;
    const ticket = sequence;
    ui.run(async () => {
      const answer = await ui.checkDial(agent.value, digits.value);
      if (ticket !== sequence || !answer) return;
      result.textContent = answer.allowed === true ? tr("Allowed by the saved dial plans.") : tr("Denied by the saved dial plans.");
    });
  };
}
