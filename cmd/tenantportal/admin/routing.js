"use strict";

function renderRouting(section, root, ui) {
  const tr = globalThis.PoutineUI?.translator("admin") || (s => s);
  const catalog = ui.data.Catalog;
  const people = ui.data.Config.People || {};
  const source = ui.data.Config.Routing || {};
  const routes = source.Routes || [];
  const canEdit = ui.can("routing");
  const resources = catalog.Resources || [];
  const numbers = resources.filter(r => ["did", "smsnumber"].includes(r.Kind));
  const names = new Map((catalog.Users || []).map(user => [user.ID, user.Name || user.Email]));
  const extensions = resources.filter(r => r.Kind === "extension");
  const workflows = (catalog.Workflows || []).filter(w => w.Role === "standard" && w.Revision);
  const numberLabel = r => (r.Kind === "did" ? tr("Voice") : tr("SMS")) + " · " + r.Number + " · " + r.Name;
  const targetLabel = target => {
    if (!target?.Kind) return tr("Unassigned");
    if (target.Kind === "queue") {
      const q = (catalog.Queues || []).find(q => q.ID === target.ID);
      return q ? tr("Queue · ") + q.Name : tr("Unavailable queue");
    }
    if (target.Kind === "workflow") {
      const wf = workflows.find(w => w.ID === target.ID && w.Revision === target.Revision);
      return wf ? tr("Workflow · ") + wf.Name + " · v" + wf.Revision : tr("Review workflow revision");
    }
    const ext = extensions.find(e => e.ID === target.ID && e.Revision === target.Revision);
    return ext ? tr("Extension · ") + ext.Number + " · " + ext.Name : tr("Review extension");
  };
  const add = (parent, tag, text, css) => {
    const node = document.createElement(tag);
    if (text !== undefined) node.textContent = text;
    if (css) node.className = css;
    parent.append(node);
    return node;
  };
  const button = (parent, title, action, primary = false) => {
    const b = add(parent, "button", title, primary ? "" : "secondary");
    b.type = "button";
    b.addEventListener("click", action);
    return b;
  };
  const field = (parent, label, value = "", type = "text") => {
    const input = add(add(parent, "label", label), "input");
    input.type = type;
    input.value = value;
    return input;
  };
  const select = (parent, label, choices, value) => {
    const box = add(add(parent, "label", label), "select");
    for (const [key, name] of choices) box.add(new Option(name, key));
    if (value !== undefined) box.value = value;
    return box;
  };
  const table = (parent, columns) => {
    const wrap = add(parent, "div", undefined, "table-wrap");
    wrap.tabIndex = 0;
    const t = add(wrap, "table");
    const row = t.createTHead().insertRow();
    for (const key of columns) add(row, "th", key).scope = "col";
    return t.createTBody();
  };
  const panel = title => {
    const box = add(root, "section", undefined, "panel stack");
    add(box, "h2", title);
    return box;
  };
  function previewBox(box, current, draft) {
    const card = add(box, "div", undefined, "stack");
    add(card, "h3", tr("Test this configuration"));
    add(card, "p", tr("Leave the time blank for now. A test does not place calls, run workflows or assign work."), "hint");
    const at = field(card, tr("Time with UTC offset"));
    at.placeholder = "2026-07-01T14:00:00Z";
    const result = add(card, "div", undefined, "stack");
    result.setAttribute("role", "status");
    const test = button(card, tr("Preview"), () => ui.run(async () => {
      result.replaceChildren();
      const input = {ResourceID: current(), At: at.value.trim(), Routing: draft()};
      const out = await ui.preview(input);
      if (JSON.stringify(input) !== JSON.stringify({ResourceID: current(), At: at.value.trim(), Routing: draft()})) return;
      const holiday = "Holiday · ";
      const reason = out.Reason?.startsWith(holiday)
        ? tr("Holiday") + " · " + out.Reason.slice(holiday.length) : tr(out.Reason);
      add(result, "strong", (out.Open ? tr("Open") : tr("Closed")) + " · " + reason);
      add(result, "span", out.LocalTime);
      if (input.ResourceID) add(result, "span", targetLabel(out.Target));
      if (out.Target?.Kind === "queue") {
        const agents = (out.Eligible || []).map(id => names.get(id) || tr("Unknown agent"));
        add(result, "span", agents.length ? tr("Members matching all queue skills · ") + agents.join(", ") : tr("No members match all queue skills."));
        add(result, "p", tr("Availability and workload are excluded."), "hint");
      }
    }));
    card.insertBefore(test, result);
    box.addEventListener("input", () => result.replaceChildren());
  }

  root.replaceChildren();
  if (section === "resources") {
    const list = panel(tr("Assigned numbers"));
    add(list, "p", tr("System Admin provisions these numbers. Choose their destinations in Inbound routing."), "hint");
    if (numbers.length) {
      const body = table(list, [tr("Channel"), tr("Number"), tr("Name"), tr("Open"), tr("Closed")]);
      for (const r of numbers) {
        const route = routes.find(v => v.ResourceID === r.ID);
        const row = body.insertRow();
        const stale = route && route.Revision !== r.Revision;
        for (const text of [r.Kind === "did" ? tr("Voice") : tr("SMS"), r.Number, r.Name,
          stale ? tr("Review number") : targetLabel(route?.Open), stale ? tr("Review number") : targetLabel(route?.Closed)]) row.insertCell().textContent = text;
      }
    } else add(list, "p", tr("No voice or SMS numbers are assigned."));
    if (canEdit) button(list, tr("Inbound routing"), () => ui.open("routing"));
    const phones = panel(tr("Extensions"));
    if (!extensions.length) add(phones, "p", tr("No extensions are assigned."));
    else {
      const body = table(phones, [tr("Extension"), tr("Name"), tr("Domain"), tr("Assigned user")]);
      for (const ext of extensions) {
        const owner = (people.Extensions || []).find(link => link.ExtensionID === ext.ID);
        const row = body.insertRow();
        for (const value of [ext.Number, ext.Name, ext.Domain, names.get(owner?.UserID) || tr("Unassigned")]) row.insertCell().textContent = value;
      }
    }
    if (ui.can("people")) button(phones, tr("Users and extensions"), () => ui.open("people"));
    return;
  }

  if (section === "routing") {
    const box = panel(tr("Inbound routing"));
    add(box, "p", tr("Save and preview your routes here. An operator must activate one voice number on the lab switch. It supports one queue and one published IVR for that queue. SMS, extensions and skill filtering are preview only."), "hint");
    const options = numbers.map(r => [r.ID, numberLabel(r)]);
    for (const route of routes) {
      if (!numbers.some(n => n.ID === route.ResourceID)) options.push([route.ResourceID, tr("Removed number · ") + route.ResourceID]);
    }
    if (!options.length) {
      add(box, "p", tr("Ask System Admin to provision a voice or SMS number for this tenant."));
      return;
    }
    const selector = select(box, tr("Assigned number"), options);
    const editor = add(box, "div", undefined, "stack");
    // A single publication may invalidate many pins. Let an operator remove
    // multiple obsolete bindings in one validated revision without losing others.
    if (canEdit && routes.length > 1) {
      const review = add(box, "details");
      add(review, "summary", tr("Review and unassign multiple routes"));
      add(review, "p", tr("When several destinations change, remove obsolete routes together before assigning replacements."), "hint");
      const controls = routes.map(route => {
        const number = numbers.find(n => n.ID === route.ResourceID);
        const label = add(review, "label", undefined, "queue-option");
        const input = add(label, "input");
        input.type = "checkbox";
        const summary = number ? numberLabel(number) : tr("Removed number · ") + route.ResourceID;
        label.append(summary + " · " + targetLabel(route.Open) + " / " + targetLabel(route.Closed));
        return input;
      });
      button(review, tr("Unassign selected routes"), () => {
        const Routes = routes.filter((_,index) => !controls[index].checked);
        const count = routes.length - Routes.length;
        if (!count) return ui.notice(tr("Select at least one route."), true);
        if (window.confirm(tr("Remove both destinations for ") + count + tr(" selected numbers?"))) {
          ui.run(() => ui.save("routing", {...source, Routes}));
        }
      });
    }
    function edit() {
      editor.replaceChildren();
      const id = selector.value;
      const number = numbers.find(n => n.ID === id);
      const route = routes.find(v => v.ResourceID === id);
      const other = routes.filter(v => v.ResourceID !== id);
      if (route && canEdit) button(editor, tr("Unassign route"), () => {
        if (window.confirm(tr("Remove both destinations for this number?"))) ui.run(() => ui.save("routing", {...source, Routes: other}));
      });
      if (!number) return;
      if (number.Kind === "did") {
        const details = add(editor,"details");
        add(details,"summary",tr("Operator activation details"));
        add(details,"p",tr("DID ID · ")+number.ID+tr(" · Activation revision ")+(ui.data.ActivationRevision ?? ui.data.Revision));
        for (const target of [route?.Open, route?.Closed]) {
          if (target?.Kind) add(details,"p",targetLabel(target)+" · "+target.ID);
        }
      }
      if (route && number.Revision !== route.Revision) add(editor, "p", tr("This number changed in System Admin. Check the number and destinations before saving again."));
      add(editor, "p", source.Zone ? tr("Business hours · ") + source.Zone : tr("Always open until business hours are configured."), "hint");
      const targets = [{}];
      for (const q of catalog.Queues || []) targets.push({Kind:"queue", ID:q.ID, Revision:""});
      if (number.Kind === "did") {
        for (const e of extensions) targets.push({Kind:"extension", ID:e.ID, Revision:e.Revision});
      }
      for (const w of workflows) {
        if (w.Channel === (number.Kind === "did" ? "voice" : "digital")) targets.push({Kind:"workflow", ID:w.ID, Revision:w.Revision});
      }
      const pair = add(editor, "div", undefined, "columns");
      const choose = (label, dst) => {
        const options = targets.map((d,i) => [String(i), targetLabel(d)]);
        const index = !dst?.Kind ? 0 : targets.findIndex(d => d.Kind === dst.Kind && d.ID === dst.ID && d.Revision === dst.Revision);
        if (index < 0) options.unshift(["-1", tr("Review unavailable destination")]);
        const control = select(pair, label, options, String(index));
        control.disabled = !canEdit;
        return () => {
          const target = targets[Number(control.value)];
          if (!target) throw new Error(tr("Replace unavailable destinations before saving."));
          return target;
        };
      };
      const open = choose(tr("When open"), route?.Open), closed = choose(tr("When closed"), route?.Closed);
      const draft = () => {
        const Open = open(), Closed = closed();
        const Routes = [...other];
        if (Open.Kind || Closed.Kind) Routes.push({ResourceID:id, Revision:number.Revision, Open, Closed});
        return {...source, Routes};
      };
      add(editor, "p", tr("Only published workflows for the selected channel are listed. Publishing a new revision requires you to confirm the new destination."), "hint");
      if (canEdit) {
        const actions = add(editor, "div", undefined, "actions");
        button(actions, tr("Save route"), () => ui.run(() => {
          const data = draft();
          if (data.Routes.length === other.length) throw new Error(tr("Choose a destination or use Unassign route."));
          return ui.save("routing", data);
        }), true);
        button(actions, tr("Business hours"), () => ui.open("hours"));
        previewBox(editor, () => id, draft);
      }
    }
    selector.onchange = edit;
    edit();
    return;
  }

  const box = panel(tr("Business hours"));
  add(box, "p", tr("Weekly windows use local time. Equal times mean 24 hours. An end before the start continues into the next day. Enter 24:00 for midnight at the end of a day."), "hint");
  const options = [...new Set(["UTC", source.Zone, ui.data.BusinessZone, Intl.DateTimeFormat().resolvedOptions().timeZone, ...(Intl.supportedValuesOf?.("timeZone") || [])].filter(Boolean))];
  const zone = select(box, tr("Time zone"), options.map(z => [z,z]), source.Zone || ui.data.BusinessZone || options[1] || "UTC");
  if (!source.Zone && ui.data.BusinessZone) add(box,"p",tr("New schedules start in the tenant time zone. Saving fixes the selected zone for this schedule."),"hint");
  zone.disabled = !canEdit;
  const weekly = add(box,"div",undefined,"stack");
  const holiday = add(box,"div",undefined,"stack");
  const days = [tr("Sunday"),tr("Monday"),tr("Tuesday"),tr("Wednesday"),tr("Thursday"),tr("Friday"),tr("Saturday")];
  const windows = new Map(), dates = new Map();
  function removeRow(row, collection) {
    if (canEdit) button(row, tr("Remove"), () => {
      row.remove();
      collection.delete(row);
      box.dispatchEvent(new Event("input"));
    });
    else for (const field of row.querySelectorAll("input,select")) field.disabled = true;
  }
  function addWindow(w) {
    const row = add(weekly,"div",undefined,"actions");
    const day = select(row,tr("Day"),days.map((d,i) => [String(i),d]),String(w.Day));
    const from = field(row,tr("Start"),w.Start), to = field(row,tr("End"),w.End);
    windows.set(row, () => ({Day:Number(day.value), Start:from.value, End:to.value}));
    removeRow(row, windows);
  }
  function addHoliday(h) {
    const row = add(holiday,"div",undefined,"actions");
    const date = field(row,tr("Date"),h.Date,"date"), name = field(row,tr("Holiday"),h.Name);
    const from = field(row,tr("Start"),h.Start), to = field(row,tr("End"),h.End);
    dates.set(row, () => ({Date:date.value, Name:name.value.trim(), Start:from.value, End:to.value}));
    removeRow(row, dates);
  }
  add(weekly,"h3",tr("Weekly windows"));
  add(weekly,"p",tr("Days without a window are closed. A saved schedule with no windows is closed except for holiday openings."),"hint");
  if (canEdit) button(weekly,tr("Add window"),() => { addWindow({Day:1,Start:"09:00",End:"17:00"}); box.dispatchEvent(new Event("input")); });
  for (const w of source.Weekly || []) addWindow(w);
  add(holiday,"h3",tr("Holiday exceptions"));
  add(holiday,"p",tr("A holiday replaces weekly hours for its date. Leave both times blank for an all-day closure."), "hint");
  if (canEdit) button(holiday,tr("Add holiday"),() => { addHoliday({}); box.dispatchEvent(new Event("input")); });
  for(const h of source.Holidays || []) addHoliday(h);
  if (canEdit) {
    const draft = () => ({...source,Zone:zone.value,Weekly:Array.from(windows.values(),fn=>fn()),Holidays:Array.from(dates.values(),fn=>fn())});
    const actions = add(box,"div",undefined,"actions");
    button(actions,tr("Save hours"),() => ui.run(() => ui.save("routing",draft())),true);
    if (source.Zone) button(actions,tr("Restore always open"),() => {
      if (window.confirm(tr("Remove this schedule and its holidays?"))) ui.run(() => ui.save("routing",{...source, Zone:"",Weekly:[],Holidays:[]}));
    });
    else add(box,"p",tr("Currently always open. The preview uses the unsaved schedule."),"hint");
    const number = select(box,tr("Preview number"),[["",tr("Hours only")],...numbers.map(r=>[r.ID,numberLabel(r)])]);
    previewBox(box,()=>number.value,draft);
  }
}
