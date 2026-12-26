"use strict";

async function renderConsoleUsers(root, ui, account) {
  const tr = globalThis.PoutineUI?.translator("console") || (s => s);
  const { users } = await ui.api("/api/system/users");
  const roles = {
    owner: tr("Full administrator"),
    tenants: tr("Tenant administrator"),
    telephony: tr("Telephony administrator"),
    auditor: tr("Read only")
  };

  function add(parent, tag, text, cls) {
    const element = document.createElement(tag);
    if (text) element.textContent = text;
    if (cls) element.className = cls;
    parent.append(element);
    return element;
  }

  function button(parent, label, action) {
    const b = add(parent, "button", label, "secondary");
    b.type = "button";
    b.onclick = action;
    return b;
  }

  function field(parent, label, name, value = "", type = "text") {
    const wrapper = add(parent, "label", label);
    const input = add(wrapper, "input");
    input.name = name;
    input.type = type;
    input.value = value;
    input.required = true;
    input.autocomplete = type === "password" ? "new-password" : "off";
    return input;
  }

  function accessRole(parent, current) {
    const select = add(add(parent, "label", tr("Access")), "select");
    select.name = "role";
    for (const [value, label] of Object.entries(roles)) select.add(new Option(label, value));
    select.value = current;
    return select;
  }

  function submit(form, label, onSave) {
    const actions = add(form, "div", "", "actions");
    const save = add(actions, "button", label);
    save.type = "submit";
    form.method = "post";
    form.onsubmit = event => {
      event.preventDefault();
      ui.run(async () => {
        save.disabled = true;
        try {
          await onSave(Object.fromEntries(new FormData(form)));
        } finally {
          save.disabled = false;
        }
      });
    };
    return actions;
  }

  async function save(path, body, message) {
    await ui.api(path, body);
    await ui.open("users");
    ui.notice(message);
  }

  function profileFields(form, user = {}) {
    const names = add(form, "div", "", "columns");
    const first = field(names, tr("First name"), "firstName", user.firstName);
    field(names, tr("Last name"), "lastName", user.lastName);
    field(form, tr("Email"), "email", user.email, "email").maxLength = 254;
    return first;
  }

  function normalize(data) {
    for (const key of ["firstName", "lastName"]) {
      data[key] = data[key].trim();
      if (!data[key] || Array.from(data[key]).length > 80 || /\p{Cc}/u.test(data[key])) {
        throw Error(tr("Enter a first and last name of 1 to 80 characters each."));
      }
    }
    data.email = data.email.trim().toLowerCase();
    if (!/^[!-~]+@[^\s@]+\.[^\s@]+$/.test(data.email) || /[^\x21-\x7e]/.test(data.email)) {
      throw Error(tr("Enter a valid email address, such as alex@example.com."));
    }
  }

  const directory = add(root, "section", "", "panel stack");
  const header = add(directory, "div", "", "page-heading");
  add(header, "h2", tr("Administrator directory"));
  button(header, tr("New admin user"), () => username.focus());
  const filter = field(directory, tr("Search administrators"), "search", "", "search");
  filter.required = false;
  filter.placeholder = tr("Username, name or email");
  const summary = add(directory, "p", "", "hint");
  summary.setAttribute("role", "status");
  const wrap = add(directory, "div", "", "table-wrap");
  wrap.tabIndex = 0;
  wrap.setAttribute("role", "region");
  wrap.setAttribute("aria-label", tr("Administrator directory"));
  const table = add(wrap, "table");
  const head = table.createTHead().insertRow();
  for (const title of [tr("Account"), tr("Profile"), tr("Access"), tr("Status"), tr("Actions")]) {
    add(head, "th", title).scope = "col";
  }
  const rows = table.createTBody();
  rows.id = "system-user-rows";
  const editor = add(root, "div", "", "stack");
  editor.hidden = true;

  function edit(user, trigger, access) {
    editor.replaceChildren();
    editor.hidden = false;
    const form = add(editor, "form", "", "panel form-stack");
    form.id = access ? "system-edit-access" : "system-edit-profile";
    add(form, "h2", (access ? tr("Edit access for ") : tr("Edit profile for ")) + user.username);
    const identity = { username: user.username, version: user.version };
    let focus, actions;
    if (access) {
      focus = accessRole(form, user.role);
      const state = add(add(form, "label", tr("Account status")), "select");
      state.name = "enabled";
      state.add(new Option(tr("Enabled"), "true"));
      state.add(new Option(tr("Disabled"), "false"));
      state.value = String(user.enabled);
      add(form, "p", tr("Changing access ends this administrator’s active sessions."), "hint");
      actions = submit(form, tr("Save access"), async data => {
        const enabled = data.enabled === "true";
        if (enabled === user.enabled && data.role === user.role) throw Error(tr("No access changes to save."));
        if (!confirm(tr("Update access for ") + user.username + tr(" and end their active sessions?"))) return;
        await save("/api/console/access", { ...identity, role: data.role, enabled }, tr("Access updated."));
      });
    } else {
      add(form, "p", tr("The sign-in username stays the same."), "hint");
      focus = profileFields(form, user);
      actions = submit(form, tr("Save profile"), async data => {
        normalize(data);
        await save("/api/system/profile", { ...identity, ...data }, tr("Profile updated."));
      });
    }
    button(actions, tr("Cancel"), () => {
      editor.replaceChildren();
      editor.hidden = true;
      if (trigger.closest("tr").hidden) filter.focus();
      else trigger.focus();
    });
    focus.focus();
  }

  for (const user of users) {
    const row = rows.insertRow();
    const self = user.username === account.username;
    const login = row.insertCell();
    add(login, "strong", user.username);
    if (self) add(login, "div", tr("You"), "hint");
    const profile = row.insertCell();
    const name = [user.firstName, user.lastName].filter(Boolean).join(" ");
    add(profile, "div", name || tr("Name missing"));
    add(profile, "div", user.email || tr("Email missing"), "hint");
    row.insertCell().textContent = roles[user.role];
    const status = row.insertCell();
    add(status, "div", user.enabled ? tr("Enabled") : tr("Disabled"));
    if (user.mustChange) add(status, "div", tr("Temporary password"), "hint");
    const actions = add(row.insertCell(), "div", "", "actions");
    for (const access of self ? [false] : [false, true]) {
      const label = access ? tr("Edit access") : tr("Edit profile");
      const action = button(actions, label, () => edit(user, action, access));
      action.setAttribute("aria-label", label + tr(" for ") + user.username);
    }
  }

  filter.oninput = () => {
    const term = filter.value.trim().toLowerCase();
    let count = 0;
    users.forEach((user, index) => {
      const matches = [user.username, user.firstName, user.lastName, user.email,
        [user.firstName, user.lastName].join(" ")].some(value => value?.toLowerCase().includes(term));
      rows.rows[index].hidden = !matches;
      if (matches) count++;
    });
    summary.textContent = count ? count + tr(" of ") + users.length + tr(" accounts") : tr("No matching administrators.");
  };
  filter.oninput();

  const create = add(root, "form", "", "panel form-stack");
  create.id = "system-create-user";
  add(create, "h2", tr("New admin user"));
  const credentials = add(create, "div", "", "columns");
  const username = field(credentials, tr("Username"), "username");
  username.minLength = 3;
  username.maxLength = 64;
  username.autocapitalize = "none";
  username.spellcheck = false;
  accessRole(credentials, "auditor");
  add(create, "p", tr("Usernames are permanent. Use 3–64 letters, numbers, periods, underscores or hyphens. Start with a letter or number."), "hint");
  profileFields(create);
  const password = field(create, tr("Temporary password"), "password", "", "password");
  add(create, "p", tr("Use 12–72 bytes. New administrators change this password on first sign-in. All roles can read the console across tenants. Only full administrators manage accounts."), "hint");
  submit(create, tr("Create admin user"), async data => {
    data.username = data.username.trim().toLowerCase();
    if (!/^[a-z0-9][a-z0-9._-]{2,63}$/.test(data.username)) throw Error(tr("Check the username format."));
    normalize(data);
    const encoder = new TextEncoder();
    if (encoder.encode(data.password.trim()).length < 12 || encoder.encode(data.password).length > 72) {
      throw Error(tr("Use a temporary password of 12 to 72 bytes."));
    }
    password.value = "";
    await save("/api/system/users", data, tr("Account created. Share the temporary password privately."));
  });
}
