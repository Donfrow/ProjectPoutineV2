"use strict";

// VKD-1/2/4 and Appendix A.2. Definitions and bounds come from the
// signed setup snapshot. Only store an explicit choice on a save.
function renderSettings(section, root, ui) {
  const tr = globalThis.PoutineUI?.translator("admin") || (s => s);
  const data = ui.data, config = data.Config;
  const mode = section === "variables";
  const el = (parent, tag, text, cls) => {
    const node = document.createElement(tag);
    if (text !== undefined) node.textContent = text;
    if (cls) node.className = cls;
    parent.append(node);
    return node;
  };
  const hint = (parent, text) => el(parent, "p", text, "hint");
  const button = (parent, title, fn, type = "button") => {
    const b = el(parent, "button", title, type === "button" ? "secondary" : "");
    b.type = type;
    if (fn) b.onclick = fn;
    return b;
  };
  const input = (parent, title, val = "", type = "text") => {
    const control = el(el(parent, "label", title), "input");
    control.type = type;
    control.value = val;
    control.autocomplete = "off";
    return control;
  };
  const select = (parent, title, choices, value) => {
    const control = el(el(parent, "label", title), "select");
    for (const [key,label] of choices) control.add(new Option(label,key));
    if (value !== undefined) control.value = String(value);
    return control;
  };
  const labels = { first_last:tr("First name + last name"), first_last_initial:tr("First name + last initial"),
    first_initial_last:tr("First initial + last name") };
  const show = value => typeof value === "boolean" ? value ? tr("on") : tr("off")
    : typeof value === "string" && Object.hasOwn(labels,value) ? labels[value] : String(value);
  const typed = (parent, title, d, start) => {
    let field;
    if (d.Kind === "bool") {
      field = select(parent,title,[[true,tr("on")],[false,tr("off")]],start ?? false);
    } else if (d.Kind === "time_zone") {
      const zones = new Set(["UTC",start,...(Intl.supportedValuesOf?.("timeZone") || [])].filter(Boolean));
      field = select(parent,title,[...zones].map(z=>[z,z]),start);
    } else if (d.Kind === "choice") {
      field = select(parent,title,d.Choices.map(v=>[v,show(v)]),start);
    } else if (d.Kind === "int") {
      field = input(parent,title,start ?? 0,"number");
      field.required = true;
      field.min = d.Min ?? Number.MIN_SAFE_INTEGER;
      field.max = d.Max ?? Number.MAX_SAFE_INTEGER;
      field.step = 1;
    } else {
      field = input(parent,title,start ?? "");
      field.maxLength = 4096;
      if (d.Kind === "date_time") {
        field.required = true;
        field.placeholder = "2026-11-01T01:30:00-04:00";
        field.title = tr("Enter an ISO date and time with seconds and an explicit UTC offset or Z.");
        field.pattern = "[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:[.][0-9]{1,9})?(?:Z|[+\\-][0-9]{2}:[0-9]{2})";
        field.oninput = () => field.setCustomValidity(Number.isFinite(Date.parse(field.value)) ? "" : field.title);
      }
    }
    return {field, read:() => d.Kind === "bool" ? field.value === "true"
      : d.Kind === "int" ? field.valueAsNumber : field.value};
  };
  const optional = (parent, title, d, start, enabled = false) => {
    const holder = el(parent,"div",undefined,"stack");
    const box = input(holder,title,"","checkbox");
    box.parentElement.className = "queue-option";
    box.checked = enabled;
    const control = typed(holder,title+tr(" value"),d,start);
    box.onchange = () => {
      control.field.disabled = !box.checked;
      control.field.parentElement.hidden = !box.checked;
    };
    box.onchange();
    return () => box.checked ? control.read() : undefined;
  };
  if (!ui.can(section) || !data.Owner || data.Owner !== data.Actor) {
    el(root,"p",tr("Only the tenant settings owner can open this section."),"panel");
    return;
  }
  const uses = data.VariableUses || {};
  // Localize catalogue metadata only. Names, descriptions and defaults in
  // tenant-defined variables are user content, even if they match a label.
  const kinds = (data.VariableKinds || []).map(k => ({...k, Label:tr(k.Label)}));
  const settings = (data.SettingCatalog || []).map(d => ({
    ...d, Label:tr(d.Label), Group:tr(d.Group), Description:tr(d.Description)
  }));
  const kind = key => kinds.find(k => k.Kind === key);
  const variables = config.Variables || [];
  const defaults = config.Defaults || {};
  const refs = name => Object.hasOwn(uses,name) ? uses[name] : [];
  const compatible = (linked,key) => linked.every(ref => ref.Kind === "any"
    ? ref.AllowedKinds?.includes(key)
    : ref.Kind === key || (ref.Kind === "date_time" && key === "string"));
  const unavailable = data.VariableUsesUnavailable;
  const list = el(root,"section",undefined,"panel stack");
  const header = el(list,"div",undefined,"actions");
  el(header,"h2",mode ? tr("Workflow variables") : tr("Tenant defaults"));
  if (mode) {
    if (unavailable) hint(list,tr("Workflow dependencies could not be checked. Restore access to saved revisions, then refresh before editing."));
    hint(list,tr("Values apply to saved workflow previews. Secure collection and automatic reporting are unavailable here. Use sample data only."));
  } else {
    hint(list,tr("The time zone applies to setup history and new business hours. Other settings are stored for preview only. Saving does not enable recording or change live calls or sign-in."));
  }
  const find = input(list, mode ? tr("Find a variable or workflow") : tr("Find a setting or group"),"","search");
  const status = el(list,"p","","hint");
  status.setAttribute("role","status");
  const rows = el(list,"div",undefined,"settings-list");
  const editor = el(root,"section",undefined,"panel stack");
  editor.hidden = true;

  function open(title, focus) {
    editor.hidden = false;
    editor.replaceChildren();
    const heading = el(editor,"h2",title);
    heading.tabIndex = -1;
    heading.focus();
    if (focus) heading.scrollIntoView({block:"start"});
  }
  function close() {
    editor.replaceChildren();
    editor.hidden = true;
    find.focus();
  }
  function usage(box,name) {
    const linked = refs(name);
    if (!linked.length) return;
    el(box,"h3",tr("Where used"));
    const list = el(box,"ul");
    for (const ref of linked) {
      const detail = ref.Kind === "any" ? tr("Expression input")+" · "+
        (ref.AllowedKinds?.length === kinds.length ? tr("Any compatible type") :
          kinds.filter(k=>ref.AllowedKinds?.includes(k.Kind)).map(k=>k.Label).join(", "))
        : ref.Field+" · "+(kind(ref.Kind)?.Label || ref.Kind);
      el(list,"li",ref.Name+tr(" · revision ")+ref.Revision+(ref.Active ? tr(" (active)") : "")+" · "+ref.Step+" · "+detail);
    }
  }

  function editVariable(v = {}) {
    open(v.ID ? tr("Edit ")+v.Name : tr("Declare a variable"),true);
    if (v.Name) usage(editor,v.Name);
    const form = el(editor,"form",undefined,"form-stack");
    const name = input(form,tr("Variable name"),v.Name);
    name.required = true;
    name.maxLength = 64;
    name.pattern = "[A-Za-z0-9][A-Za-z0-9_.\\-]{0,63}";
    const oldRefs = refs(v.Name);
    if (oldRefs.length && v.ID) {
      name.readOnly = true;
      hint(form,tr("Update the workflows above before renaming or deleting this variable."));
    } else {
      hint(form,tr("Start with a letter or number. Use up to 64 letters, numbers, underscores, dots or hyphens. System and schedule names are reserved."));
    }
    const description = input(form,tr("Description"),v.Description);
    description.maxLength = 512;
    const options = kinds.filter(k=>!v.ID || k.Kind === v.Kind || (k.Scalar && kind(v.Kind)?.Scalar));
    const type = select(form,tr("Type"),options.map(k=>[k.Kind,k.Label]),v.Kind);
    const rest = el(form,"div",undefined,"stack");
    const error = el(form,"p","","hint");
    error.setAttribute("role","status");
    const controls = el(form,"div",undefined,"actions");
    const save = button(controls,v.ID ? tr("Save variable") : tr("Create variable"),null,"submit");
    button(controls,tr("Cancel"),close);
    if (v.ID) button(controls,tr("Delete variable"),()=>{
      if (window.confirm(tr("Delete ")+v.Name+"?")) ui.run(()=>ui.save(section,{Action:"delete",ID:v.ID}));
    }).disabled = !!oldRefs.length;
    let read;
    function values() {
      rest.replaceChildren();
      const d = kind(type.value);
      if (d?.Scalar) {
        const existing = d.Kind === v.Kind && Object.hasOwn(v,"Default");
        read = optional(rest,tr("Set a default"),d,existing ? v.Default : undefined,existing);
      } else {
        read = () => undefined;
        hint(rest,tr("This declaration reserves a type. Only text, whole numbers and true/false support defaults. Reference and list assignments need a compatible workflow step."));
      }
    }
    function validate() {
      const key = name.value.trim();
      const duplicate = variables.some(item=>item.ID !== v.ID && item.Name.toLowerCase() === key.toLowerCase());
      const reserved = /^(system[_.]|schedule\.|(?:queue|callback_queue|voicemail_queue|schedule|callbacks_allowed_schedule|voicemail_allowed_schedule|prompt|workflow)_ref$)/i.test(key);
      for (const opt of type.options) {
        opt.disabled = !compatible(refs(key),opt.value);
      }
      type.disabled = options.length === 1;
      const problem = duplicate ? tr("Choose a unique name.") : reserved ? tr("This name belongs to the platform.")
        : type.selectedOptions[0]?.disabled ? tr("Choose a type accepted by every saved step that uses this name.") : "";
      error.textContent = problem;
      save.disabled = !key || !!problem || !form.checkValidity();
    }
    type.onchange = () => { values(); validate(); };
    form.oninput = form.onchange = validate;
    values();
    validate();
    form.onsubmit = event => {
      event.preventDefault();
      validate();
      if (save.disabled) return;
      const Variable = {ID:v.ID,Name:name.value.trim(),Description:description.value.trim(),Kind:type.value,Default:read()};
      ui.run(()=>ui.save(section,{Action:v.ID ? "update" : "create",Variable}));
    };
  }

  function editDefault(d) {
    open(d.Label,true);
    hint(editor,d.Description);
    const start = defaults[d.Key] ?? d.Fallback;
    const range = d.Kind === "int" ? " · "+d.Min+tr(" to ")+d.Max : "";
    hint(editor,tr("Built-in ")+show(d.Fallback)+range+" · "+(d.TenantOnly ? tr("Tenant only") : tr("Workflow override system_override_")+d.Key));
    const form = el(editor,"form",undefined,"form-stack");
    const control = typed(form,tr("Tenant value"),d,start);
    const controls = el(form,"div",undefined,"actions");
    const save = button(controls,tr("Save default"),null,"submit");
    button(controls,tr("Reset to built-in"),()=>ui.run(()=>ui.save(section,{Key:d.Key,Reset:true}))).disabled = !Object.hasOwn(defaults,d.Key);
    button(controls,tr("Close"),close);
    form.oninput = () => { save.disabled = !form.checkValidity() || defaults[d.Key] === control.read(); };
    form.oninput();
    form.onsubmit = event => {
      event.preventDefault();
      if (!save.disabled) ui.run(()=>ui.save(section,{Key:d.Key,Value:control.read()}));
    };
    el(editor,"h3",tr("Preview priority"));
    hint(editor,tr("Uses the saved tenant value. Sample choices here are discarded when you close this panel."));
    const trial = el(editor,"form",undefined,"form-stack");
    const layers = {};
    if (d.Queue) layers.Queue = optional(trial,tr("Queue"),d,start);
    if (!d.TenantOnly) {
      layers.Campaign = optional(trial,tr("Campaign"),d,start);
      layers.Workflow = optional(trial,tr("Workflow"),d,start);
    }
    const result = el(trial,"output");
    const run = button(trial,tr("Resolve value"),null,"submit");
    let sequence=0;
    trial.oninput = trial.onchange = () => {
      sequence++;
      result.textContent = "";
      let problem = "";
      if (d.LowerOnly && layers.Workflow() > (layers.Campaign() ?? start)) problem = tr("A workflow may only lower this alert threshold.");
      result.textContent = problem;
      run.disabled = !!problem || !trial.checkValidity();
    };
    trial.onsubmit = event => {
      event.preventDefault();
      if (run.disabled) return;
      const current=++sequence;
      const input = {Key:d.Key};
      for (const [key,read] of Object.entries(layers)) input[key] = read();
      result.textContent = "";
      ui.run(async()=>{
        const value = await ui.trySettings(input);
        if (value && sequence===current) result.textContent = tr(value.Source)+" · "+show(value.Value);
      });
    };
  }

  function renderList() {
    const term = find.value.trim().toLowerCase();
    rows.replaceChildren();
    let count = 0;
    function entry(title, detail, context, onOpen) {
      count++;
      const card = el(rows,"div",undefined,"settings-row");
      const meta = el(card,"div");
      el(meta,"strong",title);
      hint(meta,detail);
      if (context) el(meta,"small",context);
      if (onOpen) button(card,tr("Open ").trim(),onOpen).setAttribute("aria-label",tr("Open ")+title);
    }
    if (mode) {
      for (const v of variables) {
        const linked = refs(v.Name);
        const label = kind(v.Kind)?.Label || v.Kind;
        if (![v.Name,v.Description,label,...linked.map(r=>r.Name)].join(" ").toLowerCase().includes(term)) continue;
        const initial = Object.hasOwn(v,"Default") ? tr(" · Default ")+JSON.stringify(v.Default) : "";
        entry(v.Name,label+initial+" · "+(unavailable ? tr("Usage unavailable") : linked.length+tr(" step references")),v.Description,
          unavailable ? null : ()=>editVariable(v));
      }
      if (!unavailable) for (const [name,links] of Object.entries(uses)) {
        if (!links.length || variables.some(v=>v.Name===name)) continue;
        const linked = [...new Set(links.map(r=>r.Name))].join(", ");
        if (!(name+" "+linked).toLowerCase().includes(term)) continue;
        const first = kinds.find(k=>compatible(links,k.Kind));
        entry(name,tr("Undeclared · ")+links.length+tr(" step references"),linked,
          full ? null : ()=>editVariable({Name:name,Kind:first?.Kind || kinds[0]?.Kind}));
      }
    } else {
      for (const d of settings) {
        if (![d.Label,d.Group,d.Description,"system_default_"+d.Key,d.TenantOnly?"":"system_override_"+d.Key].join(" ").toLowerCase().includes(term)) continue;
        const saved = Object.hasOwn(defaults,d.Key);
        const state = d.Key === "time_zone" ? tr("In use") : tr("Preview only");
        entry(d.Label,d.Group+" · "+(saved ? tr("Tenant") : tr("Built-in"))+" · "+show(saved ? defaults[d.Key] : d.Fallback),
          state+" · system_default_"+d.Key,()=>editDefault(d));
      }
    }
    status.textContent = count ? count+" "+(mode?tr("variables"):tr("settings")) : term ? tr("No matches. Try a different search.") : tr("No variables declared yet.");
  }
  const full = variables.length >= 128;
  find.oninput = renderList;
  renderList();
  if (!mode) return;
  const create = button(header,tr("New variable"),()=>editVariable());
  create.disabled = unavailable || full;
  if (full) hint(list,tr("Remove an unused declaration before adding another. The limit is 128."));
  if (unavailable) return;

  const preview = el(root,"section",undefined,"panel stack");
  el(preview,"h2",tr("Try a saved workflow"));
  const choices = new Map((data.Catalog.Workflows || []).map(w=>[w.ID,w.Name]));
  for (const ref of Object.values(uses).flat()) choices.set(ref.WorkflowID,ref.Name);
  if (!choices.size) { hint(preview,tr("Save a workflow with a variable to preview its latest revision here.")); return; }
  hint(preview,tr("Preview runs the latest saved revision without placing a call or changing the published flow. Leave inputs unchecked to test defaults."));
  const workflow = select(preview,tr("Workflow"),[...choices]);
  const trial = el(preview,"form",undefined,"form-stack");
  const result = el(preview,"output");
  let version=0;
  function showInputs() {
    trial.replaceChildren();
    result.textContent = "";
    version++;
    const inputs = new Map();
    for (const [key,linked] of Object.entries(uses)) {
      const related = linked.filter(ref=>ref.WorkflowID===workflow.value && ref.Head!==false);
      if (!related.length) continue;
      const def = variables.find(v=>v.Name===key) || related.find(ref=>ref.Kind!=="any") ||
        kinds.find(k=>compatible(related,k.Kind)) || related[0];
      if (!["bool","string","int","date_time","time_zone","ani"].includes(def.Kind) && !def.Kind.endsWith("_ref")) continue;
      inputs.set(key,optional(trial,key,def,def.Default));
    }
    const submit = button(trial,tr("Run preview"),null,"submit");
    trial.oninput = trial.onchange = () => {
      version++;
      result.textContent = "";
      submit.disabled = !trial.checkValidity();
    };
    trial.onsubmit = event => {
      event.preventDefault();
      if (submit.disabled) return;
      const current=++version;
      const Variables = Object.fromEntries([...inputs].map(([name,read])=>[name,read()]));
      result.textContent = "";
      ui.run(async()=>{
        const answer = await ui.trySettings({WorkflowID:workflow.value,Variables});
        if (!answer || version!==current) return;
        el(result,"strong",answer.status.replaceAll("_"," "));
        for (const issue of answer.issues || []) hint(result,globalThis.PoutineUI?.error(issue.message) || issue.message);
        for (const item of answer.trace || []) hint(result,[item.nodeId,item.kind,item.exit].filter(Boolean).join(" · "));
      });
    };
  }
  workflow.onchange = showInputs;
  showInputs();
}
