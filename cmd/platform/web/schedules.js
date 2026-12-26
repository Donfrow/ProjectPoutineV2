"use strict";
const scheduleText = globalThis.PoutineUI?.translator("tools") || (s => s);

// SCH-17. Preview and save share the service's evaluator. Never guess a
// calendar result from the browser's local time or a stale schedule revision.
async function mountSchedules(root, request, current) {
  const base = "/api/admin/schedules";
  const add = toolElement;
  const status = add(root, "p", scheduleText("Loading schedules…"));
  status.setAttribute("role", "status");
  const editor = add(root, "div");
  let pending = false, blocked = true;
  const button = (parent, text, handler) => {
    const item = add(parent, "button", text);
    item.className = "secondary";
    item.type = "button";
    item.addEventListener("click", handler);
    return item;
  };
  const input = (parent, label, type, value = "") => {
    const el = add(add(parent, "label", label), "input");
    el.type = type;
    el.value = value;
    return el;
  };
  const select = (parent, label, options, value) => {
    const el = add(add(parent, "label", label), "select");
    for (const [key, name] of options) add(el, "option", name).value = key;
    el.value = value;
    return el;
  };
  const retry = button(root, scheduleText("Reload schedules"), () => load());
  async function load(id = "", message = "") {
    if (!current() || pending) return;
    pending = true;
    retry.disabled = true;
    blocked = true;
    editor.replaceChildren();
    status.textContent = scheduleText("Loading schedules…");
    try {
      const {schedules, limit} = await request(base);
      if (!current()) return;
      const choice = select(editor, scheduleText("Schedule"), [["", scheduleText("New schedule")],
        ...schedules.map(s => [s.id, s.name + " · v" + s.version])], id);
      const fields = add(editor, "div");
      function choose() {
        fields.replaceChildren();
        status.textContent = "";
        render(fields, choice, schedules.find(s => s.id === choice.value), schedules.length >= limit);
      }
      choice.addEventListener("change", choose);
      pending = blocked = false;
      choose();
      status.textContent = message;
    } catch {
      if (current()) status.textContent = scheduleText("Could not load schedules. Reload to check access and try again.");
    } finally {
      pending = false;
      retry.disabled = false;
    }
  }

  function render(parent, choice, saved, full) {
    const box = add(parent, "fieldset");
    box.className = "form-stack";
    add(box, "legend", saved ? scheduleText("Edit schedule") : scheduleText("Create schedule"));
    const name = input(box, scheduleText("Name"), "text", saved?.name);
    name.maxLength = 100;
    const zoneNames = ["UTC", ...(Intl.supportedValuesOf?.("timeZone") ?? ["America/Toronto"])];
    if (saved && !zoneNames.includes(saved.zone)) zoneNames.push(saved.zone);
    const zone = select(box, scheduleText("Time zone"), zoneNames.map(z => [z,z]), saved?.zone || "UTC");
    add(box, "h3", scheduleText("Weekly hours"));
    add(box, "p", scheduleText("Outside these times the schedule is closed. An end before the start runs overnight. Equal times give a full day.")).className = "hint";
    const windows = add(box, "div");
    const weekly = new Map();
    const weekdays = [scheduleText("Monday"),scheduleText("Tuesday"),scheduleText("Wednesday"),scheduleText("Thursday"),scheduleText("Friday"),scheduleText("Saturday"),scheduleText("Sunday")];
    function insertWindow(w) {
      const row = add(windows, "div");
      row.className = "actions";
      const day = select(row, scheduleText("Weekday"), weekdays.map((n,i) => [i+1,n]), w.day);
      const start = input(row, scheduleText("Open"), "time", w.start);
      const end = input(row, scheduleText("Close"), "time", w.end === "24:00" ? "00:00" : w.end);
      weekly.set(row, () => ({day: Number(day.value), start: start.value, end: end.value}));
      button(row, scheduleText("Remove window"), () => { weekly.delete(row); row.remove(); check(); });
    }
    for (const w of saved?.weekly ?? []) insertWindow(w);
    const more = button(box, scheduleText("Add weekly window"), () => {
      insertWindow({day:1, start:"09:00", end:"17:00"});
      check();
    });

    add(box, "h3", scheduleText("Holidays and events"));
    add(box, "p", scheduleText("Events take priority over holidays. A closure wins ties. Leave both times empty for all day.")).className = "hint";
    const exceptions = new Map();
    const rules = add(box, "div");
    function insertException(e) {
      const row = add(rules, "div");
      row.className = "actions";
      const date = input(row, scheduleText("First date"), "date", e.date);
      const repeat = select(row, scheduleText("Repeat"), [["once",scheduleText("Once")],["annual",scheduleText("Every year")]], e.annual ? "annual" : "once");
      const kind = select(row, scheduleText("Type"), [["holiday",scheduleText("Holiday")],["event",scheduleText("Event")]], e.kind);
      const state = select(row, scheduleText("Availability"), [["closed",scheduleText("Closed")],["open",scheduleText("Open")]], e.closed ? "closed" : "open");
      const start = input(row, scheduleText("From"), "time", e.start);
      const end = input(row, scheduleText("Until"), "time", e.end === "24:00" ? "00:00" : e.end);
      exceptions.set(row, () => ({date: date.value, annual: repeat.value === "annual", kind: kind.value,
        closed: state.value === "closed", start: start.value, end: end.value}));
      button(row, scheduleText("Remove exception"), () => { exceptions.delete(row); row.remove(); check(); });
    }
    for (const e of saved?.exceptions ?? []) insertException(e);
    const another = button(box, scheduleText("Add holiday or event"), () => { insertException({kind:"holiday",closed:true}); check(); });

    const o = saved?.override;
    const state = select(box, scheduleText("Expiring override"), [["none",scheduleText("None")],["open",scheduleText("Open")],["closed",scheduleText("Closed")]],
      o ? o.open ? "open" : "closed" : "none");
    const override = add(box, "div");
    const from = input(override, scheduleText("Start with UTC offset"), "text", o?.start);
    const until = input(override, scheduleText("Expiry with UTC offset"), "text", o?.end);
    from.placeholder = "2027-01-01T09:00:00-05:00";
    until.placeholder = "2027-01-01T17:00:00-05:00";
    const reason = input(override, scheduleText("Override reason"), "text", o?.reason);
    reason.maxLength = 200;

    const at = input(box, scheduleText("Preview instant with UTC offset (leave empty for now)"), "text");
    at.placeholder = "2027-01-01T12:00:00Z";
    const hint = add(box, "p");
    hint.className = "hint";
    const controls = add(box, "div");
    controls.className = "actions";
    const preview = button(controls, scheduleText("Preview"), () => submit("preview"));
    const save = button(controls, scheduleText("Save schedule"), () => submit("save"));
    save.className = "";
    const remove = button(controls, scheduleText("Delete schedule"), () => submit("remove"));
    remove.hidden = !saved;
    const referenced = Boolean(saved?.uses.length);
    if (referenced) add(box, "p", scheduleText("Remove these references before deleting the schedule —") + " " + saved.uses.join(", ")).className = "hint";

    const read = rows => Array.from(rows.values(), fn => fn());
    const validInstant = s => /^\d{4}-\d{2}-\d{2}T(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d{1,9})?(?:Z|[+-](?:[01]\d|2[0-3]):[0-5]\d)$/.test(s) &&
      !s.endsWith("-00:00") && Number.isFinite(Date.parse(s)) &&
      new Date(s.slice(0,10)).toISOString().slice(0,10) === s.slice(0,10);
    // Date.parse compares milliseconds. Preserve the remaining fractional digits.
    const fraction = s => (s.match(/\.(\d+)/)?.[1] ?? "").padEnd(9,"0");
    const before = (a,b) => Date.parse(a) < Date.parse(b) ||
      (Date.parse(a) === Date.parse(b) && fraction(a) < fraction(b));
    function check() {
      override.hidden = state.value === "none";
      more.disabled = weekly.size >= 56;
      another.disabled = exceptions.size >= 64;
      let problem = "";
      if (!name.value.trim()) problem = scheduleText("Enter a schedule name.");
      else if (read(weekly).some(w => !w.start || !w.end)) problem = scheduleText("Complete each weekly window.");
      else if (read(exceptions).some(e => !e.date || Boolean(e.start) !== Boolean(e.end))) problem = scheduleText("Choose a date and fill both times or neither.");
      else if (!override.hidden && (!reason.value.trim() || !validInstant(from.value) || !validInstant(until.value) ||
          !before(from.value,until.value))) problem = scheduleText("Enter an override reason and a start before expiry with UTC offsets.");
      const invalidPreview = at.value && !validInstant(at.value);
      preview.disabled = blocked || Boolean(problem || invalidPreview);
      save.disabled = blocked || Boolean(problem) || (!saved && full);
      remove.disabled = blocked || referenced || !saved;
      hint.textContent = problem || (invalidPreview ? scheduleText("Enter a preview instant with a UTC offset.") :
        !saved && full ? scheduleText("Remove an unused schedule before creating another.") : "");
    }
    box.addEventListener("input", () => { status.textContent = ""; check(); });
    box.addEventListener("change", check);
    check();

    async function submit(action) {
      if (!current() || pending || blocked) return;
      check();
      if ((action === "preview" ? preview : action === "save" ? save : remove).disabled) return;
      const draft = {name:name.value.trim(), zone:zone.value, weekly:read(weekly), exceptions:read(exceptions)};
      if (!override.hidden) draft.override = {open:state.value === "open",start:from.value,end:until.value,reason:reason.value.trim()};
      const identity = saved ? {id:saved.id,version:saved.version} : {version:0};
      box.disabled = choice.disabled = retry.disabled = pending = true;
      status.textContent = scheduleText("Checking schedule…");
      try {
        if (action === "preview") {
          const result = await request(base + "/evaluate", {draft, at:at.value});
          if (!current()) return;
          const reasons = new Map([["weekly", scheduleText("Weekly hours")], ["holiday", scheduleText("Holiday")],
            ["event", scheduleText("Event")], ["override", scheduleText("Expiring override")]]);
          status.textContent = (result.open ? scheduleText("Open") : scheduleText("Closed")) + " " + scheduleText("at") + " " + result.local +
            " (" + (reasons.get(result.reason) ?? result.reason) + ")." +
            (result.nextTransition ? " " + scheduleText("Next change at") + " " + result.nextTransition + "." : "");
        } else {
          const deleting = action === "remove";
          const result = await request(deleting ? base + "/remove" : base, deleting ? identity : {...draft,...identity});
          if (!current()) return;
          pending = false;
          await load(deleting ? "" : result.id, deleting ? scheduleText("Schedule deleted.") : scheduleText("Schedule saved."));
        }
      } catch (error) {
        if (!current()) return;
        if (error.status === 401 || error.status === 403) {
          editor.replaceChildren();
          blocked = true;
          status.textContent = scheduleText("Schedule access ended. Reload to check your permissions.");
        } else if (action !== "preview" && ![400,422].includes(error.status)) {
          blocked = true;
          status.textContent = (error.status === 409 ? error.message : scheduleText("Could not confirm this change.")) + " " + scheduleText("Reload schedules before editing again.");
        } else {
          status.textContent = error.message || scheduleText("No schedule result is available. Try again.");
        }
      } finally {
        pending = retry.disabled = false;
        box.disabled = choice.disabled = blocked;
      }
    }
  }
  await load();
}
