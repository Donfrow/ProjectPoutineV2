"use strict";

// All graph edits go through the canvas undo stack. Do not rebuild a node
// from its visible properties; custom JSON fields must survive ordinary edits.
(() => {
  const tr = globalThis.PoutineUI?.translator("admin") || (s => s);
  function add(parent,tag,text,cls) {
    const el = document.createElement(tag);
    if (text != null) el.textContent = text;
    if (cls) el.className = cls;
    parent.append(el);
    return el;
  }
  function button(parent,title,act,cls="vf-small") {
    const b = add(parent,"button",title,cls);
    b.type = "button";
    b.onclick = act;
    return b;
  }
  function field(parent,title,tag) {
    const label = add(parent,"label",null,"vf-property");
    add(label,"span",title);
    return add(label,tag);
  }
  function select(parent,title,items,value,act) {
    const control = field(parent,title,"select");
    for (const [id,name] of items) control.add(new Option(name,String(id)));
    const key = String(value ?? "");
    if (!items.some(([id]) => String(id) === key)) control.add(new Option(tr("Unavailable · ") + key,key));
    control.value = key;
    control.onchange = () => act(control.value);
    return control;
  }
  function edit(parent,title,value,act,type="text") {
    const input = field(parent,title,"input");
    input.type = type;
    input.value = value ?? "";
    input.onkeydown = e => {
      if (e.key === "Enter") { e.preventDefault(); input.blur(); }
      if (e.key === "Escape") { e.preventDefault(); input.value = value ?? ""; input.blur(); }
    };
    input.onchange = () => {
      if (input.reportValidity()) act(input.value);
      else input.value = value ?? "";
    };
    return input;
  }
  const days = [tr("Monday"),tr("Tuesday"),tr("Wednesday"),tr("Thursday"),tr("Friday"),tr("Saturday"),tr("Sunday")];
  function weekly(panel,cfg,save,hint) {
    const zones = [...new Set(["UTC", cfg.zone, Intl.DateTimeFormat().resolvedOptions().timeZone,
      ...(Intl.supportedValuesOf?.("timeZone") || [])].filter(Boolean))];
    select(panel,tr("Time zone"),zones.map(z => [z,z]),cfg.zone,z => save({zone:z}));
    const list = Array.isArray(cfg.intervals) ? cfg.intervals : [];
    hint(tr("The holiday path is a simulator override. Overnight windows continue past midnight. Equal times cover 24 hours."));
    list.forEach((item,index) => {
      function change(values) {
        save({intervals:list.map((w,i) => i === index ? {...w,...values} : w)});
      }
      const row = add(panel,"div",null,"vf-window");
      select(row,tr("Weekday"),days.map((d,i) => [i+1,d]),item.day,v => change({day:Number(v)}));
      const remove = button(row,tr("Remove"),() => save({intervals:list.filter((_,i) => i !== index)}));
      remove.setAttribute("aria-label",tr("Remove window ") + (index+1));
      for (const key of ["start","end"]) {
        const input = edit(row,key === "start" ? tr("Opens") : tr("Closes"),item[key],v => change({[key]:v}));
        input.maxLength = 5;
        input.required = true;
        input.pattern = key === "end" ? "(([01][0-9]|2[0-3]):[0-5][0-9]|24:00)" : "([01][0-9]|2[0-3]):[0-5][0-9]";
        input.title = tr("Use 24-hour HH:MM.");
      }
    });
    if (list.length < 56) {
      const day = days.findIndex((_,i) => !list.some(item => item.day === i+1));
      button(panel,tr("+ Add window"),() => save({intervals:[...list,{day:day < 0 ? 1 : day+1,start:"09:00",end:"17:00"}]}));
    }
    if (!list.length) hint(tr("No weekly windows. This schedule stays closed."));
  }

  window.flowInspector = function(root,ui) {
    const nodes = ui.graph.nodes;
    const node = nodes.find(n => n.id === ui.selected);
    root.replaceChildren();
    const panel = add(root,"div",null,"vf-props");
    const hint = text => add(panel,"p",text,"vf-tip");
    add(panel,"div",tr("Step settings"),"vf-eyebrow");
    if (!node) {
      hint(tr("Choose a step to edit its settings or connect a path."));
      return;
    }
    add(panel,"h3",ui.title(node));
    add(panel,"code",node.id,"vf-stepid");
    const cfg = node.config || {};
    const patch = values => ui.patch(node.id,values);
    const save = values => patch({config:{...cfg,...values}});
    edit(panel,tr("Comment"),node.comment,v => patch({comment:v})).placeholder = tr("Add a short note");
    const incoming = nodes.flatMap(n => Object.entries(n.exits || {})
      .filter(([,target]) => target === node.id).map(([key]) => [n,key]));
    if (["enqueue","voicemail","callback"].includes(node.kind)) {
      select(panel,tr("Queue"),[["",tr("Choose a queue")],...ui.queues],cfg.queueId,id => save({queueId:id}));
      if (!ui.queues.length) hint(tr("Create a queue in Queues before selecting a destination."));
    }
    switch (node.kind) {
      case "menu": {
        const two = Array.isArray(cfg.digits);
        const keys = select(panel,tr("Keypad choices"),[["1",tr("1 only")],["2",tr("1 and 2")]],two ? "2" : "1",v => {
          const config = {...cfg}, exits = {...node.exits};
          if (v === "1") {
            if (exits["digit:2"] && !window.confirm(tr("Remove the connection for key 2? Its destination step will stay on the canvas."))) {
              keys.value = "2";
              return;
            }
            delete config.digits;
            delete exits["digit:2"];
            config.digit = "1";
          } else {
            delete config.digit;
            config.digits = ["1","2"];
          }
          patch({config,exits});
        });
        hint(tr("Connect every path. No input applies after five seconds. To add another level, send a key to a second menu."));
        break;
      }
      case "audio": {
        hint(tr("Leave blank for the fixed lab tone. A spoken announcement is for local simulation only."));
        const prompt=edit(panel,tr("Announcement"),cfg.announcement||"",value=>{
          const config={...cfg};
          if(value.trim())config.announcement=value.trim();else delete config.announcement;
          patch({config});
        });
        prompt.maxLength=300;
        break;
      }
      case "musicOnHold": hint(tr("Plays a fixed two-second hold.")); break;
      case "callback": {
        hint(tr("Requires key 1 from a one-key menu. Connect Failure, No input and Invalid key to the same queue step. The lab DID route cannot activate callbacks."));
        const menu = incoming[0]?.[0];
        if (incoming.length !== 1 || menu?.kind !== "menu" || menu.config?.digit !== "1" || incoming[0][1] !== "digit:1") {
          hint(tr("Check the incoming confirmation menu."));
        }
        if (cfg.callAtVariable) hint(tr("Booking time variable · ") + cfg.callAtVariable);
        break;
      }
      case "voicemail":
        hint(tr("Records up to three seconds after an audio cue. This step ends the call."));
        if (!incoming.length || incoming.some(([from]) => from.kind !== "audio")) hint(tr("Insert an audio step directly before voicemail on every path."));
        break;
      case "schedule":
        hint(tr("Weekly hours use the call arrival time. A connected holiday exit makes this a simulation draft. Set live holiday exceptions in Hours & holidays."));
        if (cfg.mode === "weekly" && Array.isArray(cfg.intervals) && cfg.intervals.every(i => i && typeof i === "object")) weekly(panel,cfg,save,hint);
        else hint(tr("Use the advanced editor for this custom schedule."));
        break;
      case "transferToAgent":
        hint(tr("Simulation only. No extension will ring."));
        select(panel,tr("Extension"),[["",tr("Choose an extension")],...ui.extensions],cfg.extensionId,id => save({extensionId:id}));
        if (!ui.extensions.length) hint(tr("System Admin assigns extensions to this tenant."));
        break;
      case "condition":
        if (cfg.mode === "overflow") {
          hint(tr("Simulation only. Test a full queue or a caller waiting past the timeout."));
          const seconds = edit(panel,tr("Timeout in seconds"),cfg.seconds,v => save({seconds:Number(v)}),"number");
          seconds.min = "1"; seconds.max = "86400"; seconds.step = "1"; seconds.required = true;
        }
        break;
    }
    if (["callback","voicemail"].includes(node.kind) && nodes.some(n => n.kind === (node.kind === "callback" ? "voicemail" : "callback"))) {
      hint(tr("Use one queue and a disposable local binding with media. Callback requests stay queued without dialing or station delivery. Managed numbers are unavailable."));
    }
    const exits = [...new Set([...ui.exits(node),...Object.keys(node.exits || {})])];
    if (exits.length) {
      add(panel,"div",tr("Connections"),"vf-eyebrow");
      const targets = nodes.filter(n => n.kind !== "start" && n.id !== node.id)
        .map(n => [n.id,ui.title(n) + " · " + n.id]);
      for (const key of exits) {
        select(panel,ui.name(key),[["",tr("Unconnected")],...targets],node.exits?.[key],target => ui.connect(node.id,key,target));
      }
    }
    if (incoming.length) {
      add(panel,"div",tr("Incoming paths"),"vf-eyebrow");
      for (const [n,key] of incoming) button(panel,n.id+" · "+ui.name(key),() => ui.select(n.id),"vf-origin");
    }
    if (node.kind !== "start") button(panel,tr("Delete step"),() => ui.remove(node.id),"vf-delete-step");
  };
})();
