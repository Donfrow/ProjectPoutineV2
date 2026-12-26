"use strict";

// All references in this editor come from the selected tenant's current snapshot.
async function renderTelecom(root, ui, page, tenantID, kind) {
  const tr = globalThis.PoutineUI?.translator("console") || (s => s);
  const voice = page === "telephony";
  const types = {
    provider: [tr("VoIP provider"), tr("VoIP providers"), "host port transport credential"],
    domain: [tr("SIP domain"), tr("SIP domains"), "domain"],
    trunk: [tr("SIP trunk"), tr("SIP trunks"), "provider domain username credential"],
    plan: [tr("Dial plan"), tr("Dial plans"), "patterns"],
    extension: [tr("Extension"), tr("Extensions"), "domain extension plan credential"],
    did: [tr("DID"), tr("Phone numbers (DIDs)"), "number trunk"],
    callerid: [tr("Caller ID"), tr("Caller ID"), "trunk did"],
    smsprovider: [tr("SMS provider"), tr("SMS providers"), "host port transport credential"],
    smsnumber: [tr("SMS number"), tr("SMS numbers"), "number smsprovider"],
  };
  const labels = {host:tr("Provider hostname"), port:tr("Port"), transport:tr("Transport"), username:tr("SIP username (optional)"),
    credential:tr("Credential reference (optional)"), number:tr("Phone number"), patterns:tr("Allowed patterns"), name:tr("Name")};
  const hints = {host:tr("Example: gateway.example.test"), credential:tr("Example: secret:local-trunk. Never paste a password or token."),
    number:tr("Include the country code, for example +12025550123."), patterns:tr("One rule per line. X = 0–9, N = 2–9, Z = 1–9. Sets such as [246] and ranges such as [3-7] each match one digit. A leading + is literal. Up to 100 rules, 32 positions each."),
    username:tr("Leave blank for a local trunk without authentication.")};
  const kinds = Object.keys(types).filter(k => k.startsWith("sms") !== voice);
  const { tenants } = await ui.api("/api/console/tenants");
  const previewPath = "/api/console/dial-preview";
  const presets = kind==="plan" && tenantID ? (await ui.api(previewPath)).presets : [];
  const tenant = tenants.find(t => t.id === tenantID);
  const descriptions = {
    provider:tr("The phone company that carries calls. Store its server address and transport here."),
    domain:tr("The tenant’s SIP address space. In 101@acme.example, acme.example is the domain."),
    trunk:tr("The connection between a tenant’s SIP domain and a provider. A trunk can carry calls for several numbers."),
    did:tr("A DID is a public number assigned to a tenant through a SIP trunk. The tenant decides where incoming calls go."),
    extension:tr("An internal phone address within a SIP domain, such as 101. It is separate from the tenant’s public numbers."),
    plan:tr("Allowed outbound number patterns. Preview the FreeSWITCH rules or test a number without calling."),
    callerid:tr("Select a number from the same trunk to present on outgoing calls."),
    smsprovider:tr("A messaging service that handles text messages for the tenant."),
    smsnumber:tr("A text messaging number assigned to the tenant through its messaging provider.")
  };
  function el(tag, parent, text, cls) {
    const node = document.createElement(tag);
    if (text !== undefined) node.textContent = text;
    if (cls) node.className = cls;
    parent.append(node);
    return node;
  }
  function button(parent, title, action, primary = false) {
    const b = el("button", parent, title, primary ? "" : "secondary");
    b.type = "button";
    b.onclick = action;
    return b;
  }
  function select(parent, title, pairs) {
    const box = el("select", el("label", parent, title));
    for (const [value, label] of pairs) box.add(new Option(label, value));
    return box;
  }
  root.replaceChildren();
  const wrap = el("div", root, undefined, "stack");
  const heading=el("div",wrap,undefined,"page-heading");
  el("h1",heading,kind?types[kind][1]:voice?tr("Telephony"):tr("Messaging"));
  button(heading,tenant?tr("Switch tenant"):tr("Select tenant"),()=>ui.run(ui.pick),!tenant);
  const scope=el("div",wrap,undefined,"scope-note");
  el("strong",scope,tenant?tenant.name+" · "+tenant.slug:tr("All tenants"));
  el("span",scope,tenant?tr("Local configuration · External connections disabled"):tr("Read only · Select a tenant to make changes."));
  if(kind)el("p",wrap,descriptions[kind],"hint");
  if(!tenant || !kind) {
    const items=tenant?(await ui.api("/api/console/telecom/"+tenant.id)).items.map(i=>({...i,tenantId:tenant.id})):
      (await ui.api("/api/console/inventory")).items;
    if(!kind){
      const grid=el("div",wrap,undefined,"tele-grid");
      for(const k of kinds){
        const tile=button(grid,"",()=>ui.run(()=>ui.open(page,tenant?.id,k)));
        tile.className="tele-tile";
        el("strong",tile,types[k][1]);
        el("span",tile,String(items.filter(i=>i.kind===k).length));
        el("small",tile,descriptions[k]);
      }
      if(voice&&tenant)await window.consoleSwitchPanel(el("div",wrap),tenant.id,ui);
    }
    const panel=el("section",wrap,undefined,"panel stack");
    el("h2",panel,kind?tr("Across all tenants"):tr("Configuration inventory"));
    const search=el("input",panel);search.type="search";search.placeholder=tr("Search configuration or tenant");search.setAttribute("aria-label",search.placeholder);
    const frame=el("div",panel,undefined,"table-wrap");frame.tabIndex=0;
    const table=el("table",frame), tableRow=table.createTHead().insertRow();
    for(const text of [tr("Tenant"),tr("Type"),tr("Name"),tr("Configuration")])el("th",tableRow,text);
    const body=table.createTBody(),empty=el("p",panel,tr("No matching records."),"hint");
    const owners=new Map(tenants.map(t=>[t.id,t]));
    const recordsByID=new Map(items.map(i=>[i.tenantId+"/"+i.id,i]));
    function render(){
      body.replaceChildren();
      for(const item of items){
        const k=item.kind,t=owners.get(item.tenantId);
        if(!t||!kinds.includes(k)||(kind&&kind!==k))continue;
        const ref=id=>recordsByID.get(t.id+"/"+id);
        const details=types[k][2].split(" ").filter(key=>!["credential","username"].includes(key)&&item.settings[key]).map(key=>{
          const value=item.settings[key];
          const label=labels[key]||types[key][0];
          return label+" · "+(types[key]&&key!==k?ref(value)?.name||tr("Unavailable"):value.split("\n").join(", "));
        });
        if(k==="did")details.push(tr("SIP domain · ")+(ref(ref(item.settings.trunk)?.settings.domain)?.settings.domain||tr("Unavailable")),
          item.settings.extension?tr("Legacy override · Review required"):tr("Tenant routing · No extension override"));
        if(![t.slug,t.name,item.name,types[k][1],...details].join(" ").toLowerCase().includes(search.value.trim().toLowerCase()))continue;
        const row=body.insertRow(),cell=row.insertCell();
        button(cell,t.name,()=>ui.run(()=>ui.open(page,t.id,k)));
        el("div",cell,t.slug,"hint");
        row.insertCell().textContent=types[k][0];
        button(row.insertCell(),item.name,()=>ui.run(()=>ui.open(page,t.id,k)));
        const values=row.insertCell();
        for(const d of details)el("div",values,d);
      }
      empty.hidden=body.rows.length>0;
    }
    search.oninput=render;render();return;
  }
  const path = "/api/console/telecom/" + tenant.id;
  const byID = new Map();
  let writable = false;
  const work = el("div", wrap);
  const sync = el("div", wrap);
  function applySnapshot(data) {
    byID.clear();
    for (const item of data.items) byID.set(item.id, item);
    writable = data.active && ui.can("telephony");
    draw();
  }
  async function reload() {
    applySnapshot(await ui.api(path));
    sync.replaceChildren();
    if (voice && typeof window.consoleSwitchPanel === "function") await window.consoleSwitchPanel(sync, tenant.id, ui);
  }
  const records = k => [...byID.values()].filter(r => r.kind === k);
  const keys = k => types[k][2].split(" ");
  const isReference = k => types[k] && k !== kind;
  function draw() {
    work.replaceChildren();
    const cols = el("div", work, undefined, writable ? "columns" : "stack");
    const panel = el("section", cols, undefined, "panel stack");
    const head = el("div", panel, undefined, "page-heading");
    const list = records(kind);
    el("h2", head, types[kind][1] + " (" + list.length + ")");
    button(head, tr("Refresh"), () => ui.run(reload));
    if (!writable) el("p", panel, tr("Read only. Editing requires an active tenant and telephony permission."), "hint");
    const side = el("div", cols, undefined, "stack");
    if (list.length) {
      const frame = el("div", panel, undefined, "table-wrap");
      frame.tabIndex = 0;
      const table = el("table", frame);
      const row = table.createTHead().insertRow();
      for (const h of [tr("Name"), tr("Configuration"), tr("Revision"), ...(writable ? [tr("Action")] : [])]) el("th", row, h).scope = "col";
      const body = table.createTBody();
      for (const item of list) {
        const tableRow = body.insertRow();
        tableRow.insertCell().textContent = item.name;
        const details = tableRow.insertCell();
        for (const key of keys(kind)) {
          const value = item.settings[key];
          if (!value) continue;
          const display = isReference(key) ? byID.get(value)?.name : value.split("\n").join(", ");
          el("div", details, (labels[key] || types[key][0]) + ": " + display);
        }
        tableRow.insertCell().textContent = item.revision;
        const legacy=kind==="did"&&Object.hasOwn(item.settings,"extension");
        if(kind==="did"){
          const trunk=byID.get(item.settings.trunk);
          el("div",details,tr("SIP domain: ")+(byID.get(trunk?.settings.domain)?.settings.domain||tr("Unavailable")));
          el("div",details,legacy?tr("Legacy extension override · Review required"):tr("Tenant routing · No extension override"));
        }
        if (item.routeBlocked) {
          const reason = item.routeUnverified
            ? tr("Cannot verify inbound routes. Check Tenant Admin routing and refresh before editing or deleting.")
            : tr("To edit or delete this record, reassign or remove its inbound route in Tenant Admin, then refresh.");
          el("div", details, reason, "hint").id = "route-block-" + item.id;
        }
        if (writable&&!legacy) {
          const editButton = button(tableRow.insertCell(), tr("Edit"), () => edit(item, true));
          editButton.setAttribute("aria-label", tr("Edit ") + item.name);
          if (item.routeBlocked) {
            editButton.disabled = true;
            editButton.setAttribute("aria-describedby", "route-block-" + item.id);
          }
        }
      }
    } else el("p", panel, tr("No records for this tenant yet."), "empty");
    if (kind === "plan" && list.length && tenant.active) {
      const tester = el("form", panel, undefined, "form-stack");
      el("h2", tester, tr("Check a destination"));
      const plan = select(tester, tr("Saved dial plan"), list.map(p => [p.id, p.name]));
      const digits = el("input", el("label", tester, tr("Dialed number")));
      digits.required = true;
      digits.maxLength = 32;
      digits.type = "tel";
      el("button", tester, tr("Check without calling")).type = "submit";
      const output = el("output", tester);
      tester.oninput = () => { output.textContent = ""; };
      tester.onsubmit = e => {
        e.preventDefault();
        const input = {plan:plan.value, digits:digits.value};
        ui.run(async () => {
          output.textContent = "";
          const result = await ui.api(path + "/check", input);
          if (digits.value === input.digits && plan.value === input.plan)
            output.textContent = result.allowed ? tr("Allowed by this plan.") : tr("Denied by this plan.");
        });
      };
    }
    if (writable) edit();

    function edit(item, focus) {
      if (item?.routeBlocked) return;
      side.replaceChildren();
      const form = el("form", side, undefined, "panel form-stack");
      const title = types[kind][0];
      el("h2", form, (item ? tr("Edit ") : tr("New ")) + title);
      if(kind==="did")el("p",form,tr("Choose the inbound trunk. This saves ownership only. Live routing is not connected."),"hint");
      const inputs = {};
      const defaults = {port:voice ? "5060" : "443", transport:voice ? "UDP" : "HTTPS"};
      let missing = false;
      for (const key of ["name", ...keys(kind)]) {
        const label = labels[key] || types[key][0];
        const value = (key === "name" ? item?.name : item?.settings[key]) ?? defaults[key] ?? "";
        let input;
        if (isReference(key)) {
          const choices = records(key);
          input = select(form, label, [["", tr("Select ") + label], ...choices.map(r => [r.id,
            key==="trunk"?r.name+" · "+(byID.get(r.settings.domain)?.settings.domain||tr("Unknown domain")):r.name])]);
          if (!choices.length) {
            missing = true;
            button(form, tr("Add ") + label + tr(" first"), () => ui.run(()=>ui.open(page,tenant.id,key)));
          }
        } else if (key === "transport") {
          input = select(form, label, (voice ? ["UDP", "TCP", "TLS"] : ["HTTPS"]).map(s => [s, s]));
        } else {
          const field = el("label", form, label);
          input = el(key === "patterns" ? "textarea" : "input", field);
          input.autocomplete = "off";
          input.maxLength = key === "patterns" ? 9700 : key === "name" ? 80 : 253;
          if (key === "patterns") input.rows = 6;
          if (key === "port") { input.type = "number"; input.min = 1; input.max = 65535; }
          if (key === "credential") input.pattern = "secret:[a-z0-9][a-z0-9._\\-]{0,62}";
          if (hints[key]) el("span", field, hints[key], "hint");
        }
        input.value = value;
        input.required = !["username","credential"].includes(key);
        input.name = key;
        inputs[key] = input;
      }
      if (kind === "plan") {
        const box = el("section",form,undefined,"stack dial-presets");
        form.insertBefore(box,form.firstElementChild.nextElementSibling);
        const preset=select(box,tr("Start with a NANP preset"),[
          ["",tr("Select a preset…")],...presets.map((p,i)=>[String(i),tr(p.name)]),["area",tr("NANP · selected area codes")]
        ]);
        const areaLabel=el("label",box,tr("Area codes, separated by commas"));
        const area=el("input",areaLabel);
        area.placeholder="416, 647, 905";
        area.maxLength=200;
        areaLabel.hidden=true;
        const use=button(box,tr("Load preset"),()=>{});
        use.disabled=true;
        preset.onchange=()=>{areaLabel.hidden=preset.value!=="area";use.disabled=!preset.value};
        el("p",box,tr("All three formats means 10 digits, 1 plus 10 digits, or +1 plus 10 digits. These rules check number structure only. They include NANP destinations outside the US and Canada and do not verify assignment or cost."),"hint");
        const draft=el("section",form,undefined,"stack");
        const example=el("input",el("label",draft,tr("Test an unsaved number (optional)")));
        example.type="tel";example.maxLength=32;example.placeholder="+14165550123";
        const preview=button(draft,tr("Preview FreeSWITCH rules"),()=>ui.run(update));
        const output=el("output",draft);
        output.setAttribute("aria-live","polite");
        const code=el("pre",draft,undefined,"dial-preview");
        code.hidden=true;
        function clear(){output.textContent="";code.hidden=true;code.textContent=""}
        inputs.patterns.oninput=example.oninput=clear;
        async function update(){
          clear();
          const patterns=inputs.patterns.value,digits=example.value.trim();
          preview.disabled=true;
          try {
            const data=await ui.api(previewPath,{patterns,digits});
            if(patterns!==inputs.patterns.value||digits!==example.value.trim())return;
            output.textContent=(digits?(data.allowed?tr("Matched ")+data.matched+". ":tr("No match. ")):"")+
              data.rules.length+tr(" destination_number expression")+(data.rules.length===1?"":"s");
            code.textContent=data.rules.map(r=>r.pattern+"  →  "+r.expression).join("\n");
            code.hidden=false;
          } finally {preview.disabled=false}
        }
        use.onclick=()=>ui.run(async()=>{
          let choice=presets[Number(preset.value)];
          if(preset.value==="area"){
            const codes=[...new Set(area.value.split(",").map(s=>s.trim()))];
            if(codes.length>33||codes.some(c=>!/^[2-9][0-9]{2}$/.test(c)||c.endsWith("11")))
              throw Error(tr("Use 1–33 three-digit area codes starting with 2–9. N11 codes are reserved."));
            choice={name:tr("NANP · ")+(codes.length<7?codes.join(", "):codes.length+tr(" area codes")),
              patterns:codes.flatMap(c=>["","1","+1"].map(prefix=>prefix+c+"NXXXXXX")).join("\n"),
              example:codes[0]+"5550123"};
          }
          if(!choice)return;
          if(inputs.patterns.value.trim()&&!window.confirm(tr("Replace the patterns in this draft? The saved plan stays unchanged until you save.")))return;
          if(!item&&(!inputs.name.value||inputs.name.value===inputs.name.dataset.suggested)){
            inputs.name.value=inputs.name.dataset.suggested=choice.name;
          }
          inputs.patterns.value=choice.patterns;
          example.value=choice.example;
          await update();
        });
      }
      if (focus) inputs.name.focus();
      const submit = el("button", form, item ? tr("Save changes") : tr("Create ") + title);
      submit.type = "submit";
      submit.disabled = missing;
      async function change(action, data) {
        if (item && byID.get(item.id) !== item) return;
        try {
          await ui.api(path + "/" + action, data);
        } catch (error) {
          // A tenant administrator may have pinned the record while the
          // editor was open. Remove stale controls on a new dependency.
          if (item && error.status === 409 && ["did","smsnumber","extension"].includes(kind)) {
            const current = await ui.api(path);
            if (current.items.some(row => row.id === item.id && row.routeBlocked)) applySnapshot(current);
          }
          throw error;
        }
        await reload();
        ui.notice(title + (action === "delete" ? tr(" deleted.") : tr(" saved for ") + tenant.name + "."));
      }
      form.onsubmit = e => {
        e.preventDefault();
        const settings = Object.fromEntries(keys(kind).map(key => [key, inputs[key].value]));
        const data = {...item, kind, name:inputs.name.value, settings};
        ui.run(() => change("save", data));
      };
      if (item) {
        button(form, tr("Cancel"), () => edit());
        button(form, tr("Delete"), () => {
          if (!window.confirm(tr("Delete ") + item.name + tr(" from ") + tenant.name + "?")) return;
          ui.run(() => change("delete", {id:item.id, kind:item.kind, revision:item.revision}));
        });
      }
    }
  }
  await reload();
}
