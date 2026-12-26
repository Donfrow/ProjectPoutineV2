"use strict";

// Loaded only at the tenant gateway, after the original workspace script.
(() => {
  if (operatorMode) return;
  const sections = {
    resources: ["Numbers & extensions", "Review the phone numbers, SMS numbers and extensions assigned to this tenant."],
    routing: ["Inbound routing", "Choose where incoming calls and messages go during and outside business hours."],
    hours: ["Hours & holidays", "Set weekly hours and special dates in the time zone used for routing."],
    people: ["People", "Create staff accounts, review queue and skill assignments, and manage extensions."],
    groups: ["Permission groups", "Choose who can change tenant settings."],
    dialing: ["Dial plans", "Set which numbers agents may dial and test the saved rules without placing a call."],
    skills: ["Skills", "Manage agent skills and review queue eligibility."],
    variables: ["Variables", "Declare workflow variables, inspect saved steps and try sample inputs."],
    defaults: ["System defaults", "Choose tenant values and test which settings take priority."],
    "setup-audit": ["Setup history", "Review recent changes to tenant routing, people, groups and skills."]
  };
  const groups = [
    ["Team", "agents", "people", "groups", "skills", "operations"],
    ["Routing", "queues", "resources", "dialing", "routing", "hours", "workflows", "callbacks"],
    ["Interactions", "interactions", "local-sms", "dispositions"],
    ["Settings", "variables", "defaults"],
    ["Activity", "history", "setup-audit"]
  ];
  const admin = find("admin");
  const nav = find("navigation");
  const refresh = find("admin-refresh");
  const rail = nav.closest(".rail");
  const hosts = new Map();
  const endpoint = "/api/admin/setup";
  let generation = 0;

  function element(parent, tag, text, cls) {
    const item = document.createElement(tag);
    if (text != null) item.textContent = text;
    if (cls) item.className = cls;
    parent.append(item);
    return item;
  }

  for (const [key, labels] of Object.entries(sections)) {
    const host = element(admin, "div", null, "stack setup-section");
    host.id = "admin-" + key;
    host.hidden = true;
    hosts.set(key, host);
    adminSections[key] = labels;
  }

  function clearSetup() {
    generation++;
    for (const host of hosts.values()) {
      host.replaceChildren();
      host.hidden = true;
      host.removeAttribute("aria-busy");
    }
  }

  function audit(parent, data) {
    const panel = element(parent, "section", null, "panel stack");
    element(panel, "h2", "Configuration changes");
    let zone = data.BusinessZone || "UTC";
    try { new Intl.DateTimeFormat(undefined, {timeZone:zone}); } catch { zone = "UTC"; }
    element(panel, "p", "Times shown in " + zone, "hint");
    if (!data.Audit?.length) {
      element(panel, "p", "No changes are available to display.", "hint");
      return;
    }
    const wrap = element(panel, "div", null, "table-wrap");
    wrap.tabIndex = 0;
    wrap.setAttribute("role", "region");
    wrap.setAttribute("aria-label", "Setup history");
    const table = element(wrap, "table");
    const head = table.createTHead().insertRow();
    for (const title of ["When", "Changed by", "Section", "Revision"]) {
      element(head, "th", title).scope = "col";
    }
    const body = table.createTBody();
    for (const item of data.Audit) {
      const row = body.insertRow();
      const at = new Date(item.At);
      row.insertCell().textContent = Number.isNaN(at.valueOf()) ? "—" : at.toLocaleString(undefined, {timeZone:zone, timeZoneName:"short"});
      row.insertCell().textContent = item.Actor;
      row.insertCell().textContent = item.Section === "accounts" ? "Direct access" : sections[item.Section]?.[0] || item.Section;
      row.insertCell().textContent = String(item.Revision);
    }
  }

  function openSection(key) {
    if (session?.role !== "admin" || admin.hidden) return;
    const trigger = Array.from(nav.children).find(button => button.dataset.section === key);
    if (trigger) trigger.click();
  }

  async function load(key, snapshot) {
    const host = hosts.get(key);
    if (!host || adminPage !== key || session?.role !== "admin") return;
    const ticket = ++generation;
    const owner = session;
    const current = () => ticket === generation && session === owner && adminPage === key && !admin.hidden;
    host.replaceChildren();
    host.setAttribute("aria-busy", "true");
    element(host, "p", "Loading tenant settings…", "panel hint");
    try {
      const data = snapshot || await request(endpoint);
      if (!current()) return;
      const body = document.createElement("div");
      body.className = "stack";
      // The account operation is complete before directory refresh. Never
      // repeat it automatically if a secondary read fails.
      async function showStaff(id, role, status, updated) {
        if (!current()) return;
        const next = generation + 1;
        try {
          const fresh = updated || await request(endpoint);
          if (!current()) return;
          fresh.FocusID = id;
          const snapshot = await request(role === "agent" ? "/api/admin" : "/api/admin/operations");
          if (!current()) return;
          if (role === "agent") renderAdmin(snapshot);
          else renderOperations(snapshot);
          await load(key, fresh);
          if (generation === next && session === owner && adminPage === key) notice(status);
        } catch (error) {
          if (error.status === 401) throw error;
          if (session === owner && adminPage === key && (current() || generation === next)) {
            host.replaceChildren();
            element(host,"p",status+" Select Refresh to reload the directory.","panel");
            notice(status+" Refresh the directory before making another change.", true);
          }
        }
      }
      const ui = {
        data,
        can: permission => Array.isArray(data.Permissions) && data.Permissions.includes(permission),
        notice: (text, error) => { if (current()) notice(text, error); },
        open: section => { if (current()) openSection(section); },
        run: action => operation(async () => {
          if (!current()) return;
          try {
            await action();
          } catch (error) {
            if (error instanceof RequestError && session === owner && error.status === 401) throw error;
            if (!current()) return;
            if (error instanceof RequestError || !(error instanceof Error)) throw error;
            notice(error.message, true);
          }
        }),
        checkDial: async (userId, digits) => {
          if (!current() || key !== "dialing") return;
          const result = await request("/api/admin/dial/check", {userId, digits});
          if (current()) return result;
        },
        preview: async input => {
          if (!current()) return;
          return request(endpoint + "/preview", { Revision: data.Revision, Value: input });
        },
        trySettings: async value => {
          if (!current() || !["defaults", "variables"].includes(key) || !ui.can(key)) return;
          const section = key === "defaults" ? "settingPreview" : "variablePreview";
          const result = await request(endpoint, {Section:section, Revision:data.Revision, Value:value});
          if (current()) return result;
        },
        create: async ({role,displayName,email,password}) => {
          if (!current() || key !== "people" || !["agent","supervisor","quality","reporting"].includes(role)) return;
          const payload={displayName,email,password};
          if (role !== "agent") payload.role=role;
          const user=await request(role==="agent"?"/api/admin/agents":"/api/admin/operations/users",payload);
          await showStaff(user.id, role, role === "agent" ? "Account created and station reserved. Phone registration is separate." : "Account created. Extension assignment is a separate step.");
        },
        station: async user => {
          if (!current() || key !== "people" || user.Role !== "agent") return;
          const page = await request("/api/admin?agentIds=" + encodeURIComponent(user.ID));
          if (!current()) return;
          const agent = page?.agents?.find(a => a.id === user.ID);
          if (agent?.stationId) return {id:agent.stationId, enabled:page.lifecycleEnabled === true, removable:agent.removable === true};
        },
        retire: async user => {
          if (!current() || key !== "people" || user.Role !== "agent") return;
          await request("/api/admin/workspaces/" + encodeURIComponent(user.ID) + "/remove", {workspace:"agent"});
          await showStaff(null, "agent", "Agent removed and station released.");
        },
        rename: async (user,Name) => {
          if (!current() || key !== "people" || !data.CanRename) return;
          const updated=await request(endpoint,{Section:"profile",Revision:user.ProfileRevision,Value:{ID:user.ID,Previous:user.Name,Name}});
          await showStaff(user.ID,user.Role,"Display name saved.",updated);
        },
        changeLogin: async (user,LoginID) => {
          if (!current() || key !== "people" || !data.CanRename) return;
          const updated=await request(endpoint,{Section:"login",Revision:user.ProfileRevision,Value:{ID:user.ID,Previous:user.LoginID || "",LoginID}});
          await showStaff(user.ID,user.Role,"Login ID saved.",updated);
        },
        save: async (section, value, focusID) => {
          if (!current()) return;
          if (!ui.can(section)) throw Error("You do not have permission to change these settings.");
          const updated = await request(endpoint, { Section: section, Revision: data.Revision, Value: value });
          if (focusID) updated.FocusID=focusID;
          if (current()) {
            const next = generation + 1;
            try {
              await load(key, updated);
              if (generation === next && session === owner && adminPage === key) notice("Changes saved.");
            } catch {
              if (generation === next) notice("Changes saved. Refresh to reload this section.", true);
            }
          }
          return updated;
        }
      };
      const activation = data.ActivationRevision ?? data.Revision;
      if (["groups","dialing","variables","defaults"].includes(key)) {
        element(body,"p","Edit revision " + data.Revision, "hint");
      } else if (key==="people") {
        element(body,"p","Activation revision " + activation + " · For an active lab number, an operator must reactivate routing after an extension assignment changes.","hint");
        if (!data.Owner) element(body,"p","No unique settings owner is available. Profile and assignment changes are disabled.","panel");
      } else if (!["setup-audit","resources"].includes(key)) {
        element(body,"p","Activation revision " + activation + " · If a lab number is active, saving changes here pauses new calls until an operator activates the new revision.","hint");
      }
      if (key === "setup-audit") audit(body, data);
      else if (key === "people") {
        ui.stationCapacity = agentStationCapacity(await request("/api/admin"));
        if (!current()) return;
        renderDirectory(body,ui);
      }
      else if (key === "dialing") renderDialing(body,ui);
      else if (key === "variables" || key === "defaults") renderSettings(key,body,ui);
      else {
        // Editors clear their own root when redrawing. Keep the revision outside it.
        const editor = element(body, "div", null, "stack");
        if (["groups", "skills"].includes(key)) await renderPeople(key, editor, ui);
        else await renderRouting(key, editor, ui);
      }
      if (current()) host.replaceChildren(body);
    } catch (error) {
      if (!current()) return;
      host.replaceChildren();
      element(host, "p", "Unable to load these settings. Select Refresh to try again.", "panel");
      throw error;
    } finally {
      if (current()) host.removeAttribute("aria-busy");
    }
  }

  // Preserve the native admin controls, request handlers and section identifiers.
  // The original selection logic expects buttons to remain direct children of nav.
  const baseSection = adminSection;
  adminSection = function (key, moveFocus) {
    const leaving = hosts.has(adminPage);
    clearSetup();
    if (leaving || hosts.has(key)) notice();
    baseSection(key, moveFocus);
    if (hosts.has(key)) {
      // Upstream may still be completing its initial refresh or a previous save.
      const ticket = generation;
      const start = () => {
        if (ticket !== generation || adminPage !== key || session?.role !== "admin") return;
        if (busy) setTimeout(start, 75);
        else void operation(() => load(key), refresh);
      };
      start();
    }
  };

  const baseNavigation = navigation;
  navigation = function (items) {
    const active = session?.role === "admin" && items.some(([key]) => key === "agents");
    clearSetup();
    rail.classList.toggle("tenant-admin-rail", active);
    baseNavigation(items);
    if (!active) return;
    const buttons = new Map(Array.from(nav.children, b => [b.dataset.section, b]));
    for (const [title, ...keys] of groups) {
      element(nav, "small", title, "setup-nav-label");
      for (const key of keys) {
        if (buttons.has(key)) nav.append(buttons.get(key));
        buttons.delete(key);
      }
    }
    for (const extra of buttons.values()) nav.append(extra);
  };

  // The upstream refresh listener captured its original function at startup.
  refresh.addEventListener("click", event => {
    if (!hosts.has(adminPage) || session?.role !== "admin") return;
    event.stopImmediatePropagation();
    void operation(() => load(adminPage), refresh);
  }, true);

  // A restored session can finish loading before this deferred script executes.
  if (session?.role === "admin" && !admin.hidden) {
    const original = new Map(Array.from(nav.children, b => [b.dataset.section, b]));
    navigation(Object.entries(adminSections).map(([key, [label]]) =>
      [key, label, () => original.has(key) ? original.get(key).click() : adminSection(key, true)]
    ));
    adminSection(adminPage);
  }
})();
