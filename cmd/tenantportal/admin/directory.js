"use strict";

// State is scoped to this render and discarded when the tenant session changes.
window.renderDirectory = function(root, ui) {
  const tr = globalThis.PoutineUI?.translator("admin") || (s => s);
  const { Catalog, Config, Actor, Owner, FocusID, CanRename } = ui.data;
  const people = Config.People || {};
  const users = [...(Catalog.Users || [])].sort((a,b) => a.Name.localeCompare(b.Name) || a.Email.localeCompare(b.Email));
  const roles = {agent:tr("Agent"), supervisor:tr("Supervisor"), reporting:tr("Reporting"), quality:tr("Quality"), admin:tr("Tenant admin")};
  const queues = Catalog.Queues || [];
  const extensions = (Catalog.Resources || []).filter(r => r.Kind === "extension");
  const links = people.Extensions || [];
  const userById = new Map(users.map(u => [u.ID,u]));
  const extensionById = new Map(extensions.map(e => [e.ID,e]));
  const linked = new Map(links.map(l => [l.UserID,l.ExtensionID]));
  const assigned = new Map(links.map(l => [l.ExtensionID,l.UserID]));
  const valid = links.filter(l => userById.has(l.UserID) && extensionById.has(l.ExtensionID));
  const stale = links.length - valid.length;
  const writable = ui.can("people");
  const memberships = new Map(users.map(u => [u.ID,[]]));
  for (const queue of queues) for (const id of queue.Members || []) memberships.get(id)?.push(queue);
  const number = ext => [ext.Number,ext.Domain].filter(Boolean).join(" @ ");
  const display = u => u.Name+" ("+u.Email+")";
  const linkedText = u => {
    const ext = extensionById.get(linked.get(u.ID));
    return ext ? number(ext) : linked.has(u.ID) ? tr("Unavailable") : tr("Unassigned");
  };
  const save = (Extensions,id) => ui.run(() => ui.save("people",{...people,Extensions},id));
  function add(parent,tag,text,cls,id) {
    const el = document.createElement(tag);
    if (text != null) el.textContent = text;
    if (cls) el.className = cls;
    if (id) el.id = id;
    parent.append(el);
    return el;
  }
  function button(parent,title,fn,id,primary=false) {
    const b = add(parent,"button",title,primary ? "" : "secondary",id);
    b.type = "button";
    b.onclick = fn;
    return b;
  }
  function field(parent,title,type,id,name) {
    const label = add(parent,"label",title);
    const input = add(label,type === "select" ? "select" : "input",null,"",id);
    if (name) input.name = name;
    if (type !== "select") input.type = type;
    return input;
  }
  function dropdown(parent,title,id,items,name) {
    const select = field(parent,title,"select",id,name);
    for (const [key,text] of items) select.add(new Option(text,key));
    return select;
  }
  const page = add(root,"section",null,"dir-page stack");
  const top = add(page,"div",null,"dir-row");
  const heading = add(top,"div");
  add(heading,"h2",tr("User directory"));
  add(heading,"p",users.length+tr(" active · ")+valid.length+tr(" of ")+extensions.length+tr(" extensions assigned"),"hint");
  const actions = add(top,"div",null,"dir-actions");
  button(actions,tr("Resources"),()=>ui.open("resources"));
  button(actions,tr("Add user"),()=>{open(null);},"dir-add",true);
  if (stale) {
    const warning = add(page,"div",null,"dir-warning");
    add(warning,"p",stale+tr(" extension links reference unavailable users or extensions. Review these before editing assignments."));
    for (const l of links) {
      const u=userById.get(l.UserID), ext=extensionById.get(l.ExtensionID);
      if (!u || !ext) add(warning,"p",(u ? display(u) : tr("Unavailable user"))+" → "+(ext ? number(ext) : tr("Unavailable extension")),"hint");
    }
    if (writable) button(warning,tr("Remove unavailable links"),()=>{
      if (confirm(tr("Remove all ")+stale+tr(" unavailable links? Current user assignments will be kept."))) save(valid);
    },"dir-clean");
  }
  const filters = add(page,"div",null,"dir-filters");
  const search = field(filters,tr("Search"),"search","dir-search");
  search.placeholder = tr("Name, login ID, email or extension");
  const role = dropdown(filters,tr("Role"),"dir-role",[["",tr("All roles")],...Object.entries(roles)]);
  const status = dropdown(filters,tr("Extension"),"dir-status",[["",tr("All users")],["linked",tr("Assigned")],["free",tr("Unassigned")]]);
  const queue = dropdown(filters,tr("Queue"),"dir-queue",[["",tr("All queues")],["none",tr("No queue")],...queues.map(q=>[q.ID,q.Name])]);
  const columns = add(page,"div",null,"dir-columns");
  const list = add(columns,"section",null,"dir-list panel");
  const summary = add(list,"div",null,"dir-row");
  const count = add(summary,"span","","hint");
  count.setAttribute("role","status");
  button(summary,tr("Clear filters"),()=>{
    search.value=role.value=status.value=queue.value="";
    filter();
    search.focus();
  });
  const rows = add(list,"div",null,"dir-rows");
  const nav = add(list,"div",null,"dir-row");
  const prev = button(nav,tr("Previous"),()=>{index--;draw();});
  const pos = add(nav,"span","","hint");
  const next = button(nav,tr("Next"),()=>{index++;draw();});
  const detail = add(columns,"section",null,"panel dir-detail");
  const size=10;
  let selected=userById.get(FocusID)||users[0], index=Math.max(0,Math.floor(users.indexOf(selected)/size));
  let matches=users, dirty=false;
  function draw() {
    const pages=Math.max(1,Math.ceil(matches.length/size));
    const start=index*size;
    rows.replaceChildren();
    count.textContent=matches.length ? (start+1)+"–"+Math.min(start+size,matches.length)+tr(" of ")+matches.length : tr("No matching users");
    nav.hidden=pages===1;
    pos.textContent=(index+1)+" / "+pages;
    prev.disabled=index===0;
    next.disabled=index===pages-1;
    for (const u of matches.slice(start,start+size)) {
      const b=button(rows,"",()=>open(u));
      b.className="dir-select";
      b.setAttribute("aria-pressed",String(u===selected));
      const who=add(b,"span");
      add(who,"strong",u.Name);
      if (u.LoginID) add(who,"small",u.LoginID);
      add(who,"small",u.Email);
      const data=add(b,"span");
      add(data,"span",roles[u.Role]||u.Role,"dir-badge");
      add(data,"small",linkedText(u));
    }
  }
  function filter() {
    const term=search.value.trim().toLowerCase();
    matches=users.filter(u=>{
      const qs=memberships.get(u.ID);
      if (role.value && role.value!==u.Role) return false;
      if (status.value && (status.value==="linked")!==linked.has(u.ID)) return false;
      if (queue.value && (queue.value==="none" ? qs.length : !qs.some(q=>q.ID===queue.value))) return false;
      return !term || (display(u)+" "+(u.LoginID || "")+" "+linkedText(u)).toLowerCase().includes(term);
    });
    index=0;
    draw();
  }
  search.oninput=filter;
  role.onchange=status.onchange=queue.onchange=filter;

  function open(user) {
    if (dirty && !confirm(tr("Discard unsaved user edits?"))) return;
    dirty=false;
    selected=user;
    draw();
    showDetail();
    detail.querySelector("h2").focus();
  }
  function showDetail() {
    detail.replaceChildren();
    const user=selected;
    const title=add(detail,"h2",user ? user.Name : tr("Add user"));
    title.tabIndex=-1;
    if (!user) return createForm();
    add(detail,"p",user.Email,"hint");
    const tags=add(detail,"div",null,"dir-actions");
    for (const tag of [roles[user.Role]||user.Role,Actor===user.ID&&tr("You"),Owner===user.ID&&tr("Settings owner")].filter(Boolean)) add(tags,"span",tag,"dir-badge");
    if (CanRename && user.Role!=="admin") {
      const form=add(detail,"form",null,"dir-stack","dir-rename");
      form.method="post";
      const name=field(form,tr("Display name"),"text","","displayName");
      name.required=true; name.maxLength=120; name.value=user.Name;
      const submit=add(form,"button",tr("Save name"),"secondary");
      submit.disabled=true;
      name.oninput=()=>{
        dirty=true;
        submit.disabled=!name.value.trim()||name.value.trim()===user.Name;
      };
      form.onsubmit=e=>{
        e.preventDefault();
        const pending=detail.querySelector("#dir-extension");
        if(((pending && pending.value!==(linked.get(user.ID)||"")) || login.value.trim()!==oldID) &&
          !confirm(tr("Save the name and discard other unsaved changes?")))return;
        if (!submit.disabled) ui.run(()=>ui.rename(user,name.value.trim()));
      };
      const oldID=user.LoginID || "";
      const loginForm=add(detail,"form",null,"dir-stack","dir-login");
      loginForm.method="post";
      const login=field(loginForm,tr("Login ID"),"text","dir-login-id","loginId");
      login.required=true; login.maxLength=64; login.value=oldID;
      login.autocomplete="off"; login.autocapitalize="none"; login.spellcheck=false;
      const rule=tr("Use 3–64 characters. Start with a letter and use a–z, digits, dots, underscores or hyphens.");
      add(loginForm,"p",tr("Email sign-in stays available. Former IDs stay reserved for this account and work in reports only."),"hint","dir-login-help");
      const message=add(loginForm,"p",rule,"hint","dir-login-message");
      message.setAttribute("role","status");
      login.setAttribute("aria-describedby","dir-login-help dir-login-message");
      const saveID=add(loginForm,"button",tr("Save login ID"),"secondary");
      saveID.disabled=true;
      const validateLogin=()=>{
        const value=login.value.trim().toLowerCase();
        const invalid=!/^[a-z][a-z0-9._-]{2,63}$/.test(value);
        const taken=users.some(other=>other.ID!==user.ID && other.LoginID===value);
        message.textContent=invalid ? rule : taken ? tr("Another user has this login ID. Choose a different ID.") :
          value===oldID ? tr("This is the current login ID.") : tr("New sign-in ID will be ")+value+".";
        login.setAttribute("aria-invalid",String(invalid || taken));
        saveID.disabled=invalid || taken || value===oldID;
        return value;
      };
      login.oninput=()=>{ dirty=true; validateLogin(); };
      loginForm.onsubmit=e=>{
        e.preventDefault();
        const value=validateLogin();
        if(saveID.disabled)return;
        const pending=detail.querySelector("#dir-extension");
        if(((pending && pending.value!==(linked.get(user.ID)||"")) || name.value.trim()!==user.Name) &&
          !confirm(tr("Save the login ID and discard other unsaved changes?")))return;
        ui.run(()=>ui.changeLogin(user,value));
      };
    }
    const info=add(detail,"dl",null,"dir-info");
    const line=(title,items)=>{
      add(info,"dt",title);
      add(info,"dd",items.join(", ")||tr("None"));
    };
    if(!CanRename && user.Role!=="admin")line(tr("Login ID"),[user.LoginID || tr("Email only")]);
    line(tr("Extension"),[linkedText(user)]);
    if(user.Role==="agent"){
      line(tr("Queues"),memberships.get(user.ID).map(q=>q.Name));
      line(tr("Skills"),(people.Skills||[]).filter(s=>s.Members?.includes(user.ID)).map(s=>s.Name));
    }
    if(user.Role==="admin"){
      if (Config.Accounts && Owner) {
        const labels = {people:tr("Extension assignments"), skills:tr("Skills and queue requirements"), routing:tr("Inbound routes and business hours")};
        line(tr("Direct access"), user.ID === Owner ? [tr("Settings owner")] : (Config.Accounts[user.ID] || []).map(key => labels[key]));
      }
      line(tr("Permission groups"),(people.Groups||[]).filter(g=>g.Members?.includes(user.ID)).map(g=>g.Name));
    }
    if(!writable) add(detail,"p",tr("Your access to extension assignments is read only."),"hint");
    else if(!extensions.length) add(detail,"p",tr("Ask System Admin to provision extensions for this tenant."),"hint");
    else if(!stale) assign(user);
    add(detail,"p",tr("Directory links do not register phones or transfer active calls."),"hint");
    if(user.Role==="agent") void showStation(user);
  }
  async function showStation(user) {
    const status=add(detail,"p",tr("Checking station…"),"hint","dir-station");
    status.setAttribute("role","status");
    const current=()=>selected===user && detail.contains(status);
    let station;
    try {
      station=await ui.station(user);
    } catch {
      // Lost access and an unavailable service must both leave removal closed.
    }
    if(!current())return;
    if(!station){
      status.textContent=tr("Station unavailable. Refresh the directory to recheck access and account status.");
      return;
    }
    status.textContent=tr("Station ID ")+station.id;
    if(!station.enabled){
      add(detail,"p",tr("Removal requires a settings owner or sole administrator and enabled account removal."),"hint");
      return;
    }
    const remove=button(detail,tr("Remove agent"),()=>{
      if(!current() || remove.disabled)return;
      if(!confirm(tr("Remove ")+display(user)+tr("? This ends access, releases the station and discards unsaved edits. History and the email reservation are retained.")))return;
      ui.run(async()=>{
        if(!current())return;
        remove.disabled=true;
        try {
          await ui.retire(user);
        } catch(error) {
          if(current())status.textContent=tr("Refresh to check the account and station before retrying removal.");
          throw error;
        }
      });
    },"dir-remove");
    remove.disabled=!station.removable;
    remove.setAttribute("aria-label",tr("Remove agent ")+user.Email);
    if(remove.disabled)add(detail,"p",tr("Finish assigned work and quality follow-ups, reconcile pending calls and ask the operator to drain any transfer route for this agent."),"hint");
  }
  function createForm() {
    const form=add(detail,"form",null,"dir-stack","dir-create");
    form.method="post";
    const role=dropdown(form,tr("Account role"),"",Object.entries(roles).filter(([key])=>key!=="admin"),"role");
    const name=field(form,tr("Display name"),"text","","displayName");
    const email=field(form,tr("Email"),"email","","email");
    const password=field(form,tr("Password"),"password","","password");
    name.required=email.required=password.required=true;
    name.maxLength=120;email.maxLength=254;
    email.autocomplete="off";name.autocomplete="off";
    password.autocomplete="new-password";
    password.minLength=12;password.maxLength=256;
    add(form,"p",tr("Use at least 12 characters. Extension assignment is separate."),"hint");
    const capacity=add(form,"p","","hint");
    capacity.setAttribute("role","status");
    const buttons=add(form,"div",null,"dir-actions");
    const create=add(buttons,"button",tr("Create account"));
    role.onchange=()=>{
      const agent=role.value==="agent";
      capacity.hidden=!agent;
      capacity.textContent=agent ? ui.stationCapacity.message : "";
      create.disabled=agent && !ui.stationCapacity.available;
    };
    role.onchange();
    if(users.length)button(buttons,tr("Cancel"),()=>open(users[0]));
    form.oninput=()=>{dirty=true;};
    form.onsubmit=e=>{
      e.preventDefault();
      if(create.disabled)return;
      const input={role:role.value,displayName:name.value.trim(),email:email.value.trim(),password:password.value};
      password.value="";
      if(!input.displayName){name.focus();ui.notice(tr("Enter a display name."),true);return;}
      ui.run(()=>ui.create(input));
    };
  }
  function assign(user) {
    const current=linked.get(user.ID)||"";
    const pick=dropdown(detail,tr("Change extension"),"dir-extension",[["",tr("Unassigned")],...extensions.map(ext=>{
      const owner=userById.get(assigned.get(ext.ID));
      return [ext.ID,number(ext)+(owner ? " · "+owner.Name : tr(" · Available"))];
    })]);
    pick.value=current;
    const view=add(detail,"div",null,"dir-stack");
    pick.onchange=()=>{
      view.replaceChildren();
      const target=pick.value;
      if(target===current)return;
      dirty=true;
      const other=userById.get(assigned.get(target));
      const chosen=target ? number(extensionById.get(target)) : tr("Unassigned");
      const old=current ? number(extensionById.get(current)) : "";
      function commit(swap){
        const plan=[display(user)+" → "+chosen];
        const pending=detail.querySelector("#dir-rename input");
        if(pending&&pending.value.trim()!==user.Name)plan.push(tr("The unsaved display name change will be discarded."));
        const login=detail.querySelector("#dir-login-id");
        if(login&&login.value.trim()!==(user.LoginID || ""))plan.push(tr("The unsaved login ID change will be discarded."));
        if(other)plan.push(display(other)+" → "+(swap?old:tr("Unassigned")));
        if(old&&!swap)plan.push(old+tr(" will be released."));
        if(!confirm(plan.join("\n")+tr("\n\nSave these extension assignments?")))return;
        const next=links.filter(l=>l.UserID!==user.ID&&l.UserID!==other?.ID);
        if(target)next.push({UserID:user.ID,ExtensionID:target});
        if(swap)next.push({UserID:other.ID,ExtensionID:current});
        save(next,user.ID);
      }
      if(other){
        add(view,"p",tr("Currently assigned to ")+display(other)+tr(". A transfer leaves this user unassigned."),"dir-warning");
        if(current) button(view,tr("Swap extensions"),()=>commit(true),"dir-swap",true);
        button(view,tr("Transfer extension"),()=>commit(false),"dir-transfer");
      }else button(view,target?tr("Save assignment"):tr("Clear assignment"),()=>commit(false),"dir-save",true);
    };
  }
  draw();showDetail();
};
