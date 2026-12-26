"use strict";
// All saves still use the workspace's expected-head check. The canvas and
// history operate only on the current session's in-memory draft.
(() => {
  const tr = globalThis.PoutineUI?.translator("admin") || (s => s);
  if (operatorMode) return;
  const field = find("workflow-graph"), label = document.querySelector('label[for="workflow-graph"]');
  const queueList = find("assign-agent").elements.queueId;
  const el = (root, tag, text, cls) => {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    if (root) root.append(node);
    return node;
  };
  const button = (root, text, fn, cls="secondary") => {
    const b=el(root,"button",text,cls); b.type="button"; b.onclick=fn; return b;
  };
  const host=el(null,"section",null,"vf-editor");
  host.setAttribute("aria-label",tr("Visual workflow designer"));
  const raw=el(null,"details",null,"vf-raw");
  el(raw,"summary",tr("Advanced graph JSON"));
  label.before(host,raw);
  raw.append(label,find("workflow-graph-help"),field);
  const publicationIssue=el(raw,"p","","vf-warning");
  publicationIssue.setAttribute("role","status");
  const library = find("create-workflow");
  el(library,"p",tr("Choose Voice / Standard to design a call flow."),"hint");
  const names = {start:tr("Incoming call"),menu:tr("Keypad menu"),audio:tr("Audio cue"),musicOnHold:tr("Hold"),enqueue:tr("Queue"),voicemail:tr("Voicemail"),callback:tr("Callback"),disconnect:tr("End call"),schedule:tr("Business hours"),transferToAgent:tr("Extension"),condition:tr("Overflow")};
  const ports={start:["next"],audio:["next"],musicOnHold:["next"],callback:["failure"],schedule:["open","closed","holiday","otherwise"],condition:["branch:overflow","branch:timeout","otherwise"]};
  const planning=n=>n.kind==="transferToAgent"||(n.kind==="condition"&&n.config?.mode==="overflow")||
    (n.kind==="schedule"&&!!n.exits?.holiday)||(n.kind==="audio"&&!!n.config?.announcement);
  // Preserve opaque numeric values and custom shapes in the original editor.
  function safeValues(value){
    if(typeof value==="number")return Number.isSafeInteger(value);
    if(value&&typeof value==="object")return Object.values(value).every(safeValues);
    return true;
  }
  const title=n=>names[n.kind]||n.kind;
  const name=k=>({"digit:1":tr("Press 1"),"digit:2":tr("Press 2"),next:tr("Next"),error:tr("Invalid key"),noInput:tr("No input"),"branch:overflow":tr("Overflow"),"branch:timeout":tr("Timeout"),otherwise:tr("Otherwise"),holiday:tr("Holiday"),open:tr("Open"),closed:tr("Closed"),failure:tr("Failure")})[k]||k;
  const required=n=>n.kind==="menu" ? (n.config?.digits ? ["digit:1","digit:2","noInput","error"]:["digit:1","noInput","error"]) : ports[n.kind]||[];
  const exits=n=>[...new Set([...required(n),...Object.keys(n.exits||{})])];
  let state;
  function layout(graph,force=false) {
    const nodes=new Map(graph.nodes.map(n=>[n.id,n]));
    const order=[graph.nodes.find(n=>n.kind==="start")];
    const depths=new Map([[order[0].id,0]]), counts=new Map();
    for (const n of order) {
      for (const target of Object.values(n.exits||{})) if(nodes.has(target)&&!depths.has(target)){
        order.push(nodes.get(target)); depths.set(target,depths.get(n.id)+1);
      }
    }
    for (const n of graph.nodes) if(!depths.has(n.id)) order.push(n);
    for (const n of order) {
      const col=depths.get(n.id)??0, row=counts.get(col)||0;
      counts.set(col,row+1);
      if(force||!n.position) n.position={x:32+col*270,y:36+row*235};
    }
  }
  function issues(g){
    const nodes=new Map(g.nodes.map(n=>[n.id,n])),seen=new Set(),path=new Set(),errors=[];
    function walk(id) {
      if(path.has(id)){errors.push(tr("Loop at ")+id);return;}
      if(seen.has(id)||!nodes.has(id))return;
      seen.add(id);path.add(id);
      const n=nodes.get(id);
      for(const k of exits(n)){
        const to=n.exits?.[k];
        if(!to&&["schedule","condition"].includes(n.kind)&&k!=="otherwise"&&k!=="branch:overflow") continue;
        if(!nodes.has(to)) errors.push(n.id+tr(" needs a destination for ")+name(k));
        else walk(to);
      }
      if(["enqueue","callback","voicemail"].includes(n.kind)&&!n.config?.queueId) errors.push(tr("Select a queue for ")+id);
      if(n.kind==="transferToAgent"&&!n.config?.extensionId) errors.push(tr("Choose an extension for ")+id);
      path.delete(id);
    }
    walk(g.nodes.find(n=>n.kind==="start").id);
    for(const n of g.nodes) if(!seen.has(n.id)) errors.push(tr("Connect ")+n.id+tr(" to the call flow"));
    return errors;
  }
  function makeNode(kind,id,q){
    const node={id,kind};
    const configs={menu:{digits:["1","2"]},audio:{},musicOnHold:{seconds:2},voicemail:{queueId:q},callback:{queueId:q},enqueue:{queueId:q},transferToAgent:{extensionId:""},condition:{mode:"overflow",seconds:30},schedule:{mode:"weekly",zone:"UTC",checkAtVariable:"instant",intervals:[1,2,3,4,5].map(day=>({day,start:"09:00",end:"17:00"}))}};
    if(configs[kind])node.config=configs[kind];
    return node;
  }
  function template(g,mode,q) {
    const nodes=[];
    const add=(kind,id,branches)=>{
      const n=makeNode(kind,id,q);
      if(branches)n.exits=branches;
      nodes.push(n);return n;
    };
    if(mode==="combined"){
      g.nodes=combinedIVR.nodes(q);
      layout(g,true);
      return;
    }
    add("start","start",{next:mode==="direct"?"queue":"menu"});
    if(mode==="callback"){
      add("menu","menu",{"digit:1":"request",noInput:"queue",error:"queue"}).config={digit:"1"};
      add("callback","request",{failure:"queue"});
    } else if(mode!=="direct") {
      const choices={"digit:1":"queue","digit:2":mode==="nested"?"more":mode==="mail"?"cue":"hold",noInput:"queue",error:"finish"};
      add("menu","menu",choices);
      if(mode==="nested") add("menu","more",{"digit:1":"hold","digit:2":"finish",noInput:"queue",error:"finish"});
      if(mode==="mail"){add("audio","cue",{next:"mail"});add("voicemail","mail");}
      else add("musicOnHold","hold",{next:"queue"});
      add("disconnect","finish");
    }
    add("enqueue","queue");
    g.nodes=nodes;layout(g,true);
  }
  function build(){
    host.replaceChildren();
    const s=state={owner:session,id:workflow.id,source:null,undo:[],redo:[],extensions:[],selected:null};
    const bar=el(host,"div",null,"vf-toolbar");
    el(bar,"strong",tr("Call flow"));
    el(bar,"span",null,"vf-space");
    const select=el(bar,"select");
    select.setAttribute("aria-label",tr("Flow template"));
    for(const [key,text] of [["",tr("Use template…")],["direct",tr("Direct queue")],["menu",tr("Two keys")],["nested",tr("Nested menus")],["mail",tr("Queue or voicemail")],["callback",tr("Request callback")],["combined",tr("Queue, callback or voicemail")]])select.add(new Option(text,key));
    select.onchange=()=>{
      const key=select.value;select.value="";
      if(!key||!s.graph)return;
      if((graphIsDirty()||s.graph.nodes.length>2||s.graph.nodes.some(n=>n.comment||n.config||!["start","disconnect"].includes(n.kind)))&&!confirm(tr("Replace this draft with the template? You can undo this change.")))return;
      s.fit=true;
      edit(g=>template(g,key,s.queues[0]?.[0]||""),"start");
    };
    s.undoBtn=button(bar,tr("↶ Undo"),()=>travel("undo","redo"));
    s.redoBtn=button(bar,tr("↷ Redo"),()=>travel("redo","undo"));
    button(bar,tr("Simulate"),()=>{s.sim.hidden=false;flowSimulator(s.sim,api(s));s.sim.scrollIntoView({block:"nearest"});},"vf-primary");
    s.save=button(bar,tr("Save draft"),()=>find("workflow-save").click(),"vf-save");
    const palette=el(host,"div",null,"vf-palette");
    for(const [kind,text] of Object.entries(names)){
      if(kind==="start")continue;
      const b=button(palette,"+ "+text,()=>api(s).add(kind),planning({kind,config:{mode:"overflow"}})?"vf-plan":"vf-kind");
      b.draggable=true;
      b.ondragstart=e=>e.dataTransfer.setData("application/x-flow-kind",kind);
    }
    s.note=el(host,"div",null,"vf-note");
    s.note.setAttribute("role","status");
    s.sim=el(host,"div"); s.sim.hidden=true;
    const grid=el(host,"div",null,"vf-grid");
    s.canvas=el(grid,"div",null,"vf-board");
    s.inspector=el(grid,"div",null,"vf-side");
    el(host,"p",tr("Drag steps onto the canvas or use the buttons. Connect exits in Step settings. Amber steps are for simulation only. Publishing and switch activation are separate."),"hint");
    request("/api/admin/setup").then(data=>{
      if(state!==s||s.owner!==session)return;
      s.extensions=data.Catalog.Resources.filter(r=>r.Kind==="extension").map(r=>[r.ID,r.Number+" · "+r.Name]);
      if(s.graph?.nodes.find(n=>n.id===s.selected)?.kind==="transferToAgent")flowInspector(s.inspector,api(s));
    }).catch(()=>{if(state===s) s.lookupFailed=true;});
    return s;
  }

  function writable(s){return s&&state===s&&s.owner===session&&workflow?.id===s.id&&!busy&&s.source===field.value;}
  function api(s){
    const graph=s.graph;
    const byID=(g,id)=>g.nodes.find(n=>n.id===id);
    const change=(fn,id)=>{if(writable(s)&&s.graph===graph)edit(fn,id);};
    const message=text=>{s.note.textContent=text;};
    return {
      graph,selected:s.selected,queues:s.queues,extensions:s.extensions,title,exits,name,message,planning,fit:s.fit,
      describe(n){
        const c=n.config||{};
        if(n.comment)return n.comment;
        if(c.announcement)return tr("Spoken preview");
        if(c.queueId)return s.queues.find(([k])=>k===c.queueId)?.[1]||tr("Review queue");
        if(c.extensionId)return s.extensions.find(([k])=>k===c.extensionId)?.[1]||tr("Review extension");
        return ({menu:c.digits?tr("Keys 1 and 2 · 5s"):tr("Key 1 · 5s"),schedule:c.zone,condition:c.seconds+tr("s timeout"),audio:tr("Fixed tone"),musicOnHold:tr("2 seconds"),start:tr("Start here"),disconnect:tr("Hang up")})[n.kind]||n.id;
      },
      select(id){if(writable(s)&&byID(graph,id)){s.selected=id;paint(s);}},
      closeSimulation(){s.sim.hidden=true;s.sim.replaceChildren();},
      layout(){change(g=>layout(g,true));},
      move(id,x,y){if(Number.isFinite(x)&&Number.isFinite(y))change(g=>{byID(g,id).position={x:Math.round(x),y:Math.round(y)};},id);},
      patch(id,values){change(g=>Object.assign(byID(g,id),values),id);},
      connect(from,key,to){
        const src=byID(graph,from);
        if(!src||!exits(src).includes(key)||to&&(to===from||!byID(graph,to)||byID(graph,to).kind==="start"))return message(tr("Choose another destination after Start."));
        change(g=>{const n=byID(g,from);n.exits??={};if(to)n.exits[key]=to;else delete n.exits[key];},from);
      },
      remove(id){
        const n=byID(graph,id);if(!n||n.kind==="start")return;
        change(g=>{
          g.nodes=g.nodes.filter(item=>item.id!==id);
          for(const item of g.nodes)for(const [key,target] of Object.entries(item.exits||{}))if(target===id)delete item.exits[key];
        },graph.nodes.find(n=>n.kind==="start").id);
      },
      add(kind,x,y){
        if(!Object.hasOwn(names,kind)||kind==="start")return;
        if(graph.nodes.length>=256)return message(tr("A flow can contain up to 256 steps."));
        let i=1;while(byID(graph,kind+i))i++;
        const n=makeNode(kind,kind+i,s.queues[0]?.[0]||"");
        const src=byID(graph,s.selected);
        const point=src?.position||{x:30,y:35};
        if(!Number.isFinite(x)||!Number.isFinite(y)){
          x=point.x+270;y=point.y;
          for(let j=0;j<256&&graph.nodes.some(o=>Math.abs(o.position.x-x)<220&&Math.abs(o.position.y-y)<210);j++)y+=235;
        }
        n.position={x,y};
        change(g=>{
          const parent=byID(g,s.selected);
          const free=parent&&exits(parent).find(k=>!parent.exits?.[k]);
          if(free)(parent.exits??={})[free]=n.id;
          else if(parent&&required(parent).length===1&&parent.exits?.next&&required(n).includes("next")){
            n.exits={next:parent.exits.next};parent.exits.next=n.id;
          }
          g.nodes.push(n);
        },n.id);
      }
    };
  }
  function snapshot(s){return {text:field.value,selected:s.selected};}
  function push(stack,item){stack.push(item);if(stack.length>50)stack.shift();}
  function write(s,item){
    s.selected=item.selected;
    s.manual=false;
    field.value=item.text;
    s.source=null;
    s.writing=true;
    try{field.dispatchEvent(new Event("input",{bubbles:true}));}finally{s.writing=false;}
  }
  function edit(fn,selected){
    const s=state;if(!writable(s)||!s.graph)return;
    const next=structuredClone(s.graph);
    fn(next);
    const text=JSON.stringify(next,null,2);
    if(text===field.value)return;
    push(s.undo,snapshot(s));s.redo=[];
    write(s,{text,selected:selected||s.selected});
  }
  function travel(from,to){
    const s=state;if(!writable(s)||!s[from].length)return;
    push(s[to],snapshot(s));write(s,s[from].pop());
  }
  function paint(s){
    const ui=api(s);
    ui.closeSimulation();
    s.fit=false;
    s.undoBtn.disabled=!s.undo.length;
    s.redoBtn.disabled=!s.redo.length;
    const list=issues(s.graph);
    if(s.mixedIssue)list.unshift(s.mixedIssue);
    const combined=s.graph.nodes.some(n=>n.kind==="callback")&&s.graph.nodes.some(n=>n.kind==="voicemail");
    s.blocked=combined&&!!list.length;
    s.note.textContent=list.length?list[0]+(list.length>1?" · "+(list.length-1)+tr(" more"):""):
      s.graph.nodes.some(planning)?tr("Simulation only · This draft includes steps the voice engine cannot publish."):
      combined?tr("Disposable local IVR only. Callbacks enter the test queue without dialing or agent delivery. Use Simulate to check each route."):
      tr("All paths connected · Check the flow with Simulate before publishing.");
    s.note.classList.toggle("vf-warning",!!list.length||s.graph.nodes.some(planning));
    flowCanvas(s.canvas,ui);
    flowInspector(s.inspector,ui);
  }
  const history=find("open-workflow-revision");
  const restore=button(null,tr("Restore selected revision as draft"),()=>{
    const owner=session, current=workflow, number=history.elements.revision.value;
    if(!number||!current||busy)return;
    if(!confirm(tr("Load revision ")+number+tr(" into the editor? ")+(graphIsDirty()?tr("Unsaved edits will be replaced. "):"")+tr("Save draft to record a new revision. The publication stays unchanged.")))return;
    void operation(async()=>{
      const revision=await request(selectedWorkflowPath()+"/revisions/"+encodeURIComponent(number));
      if(owner!==session||workflow!==current||String(revision.number)!==number)return;
      const prior=JSON.parse(revision.graphText);
      if(prior.channel!==current.channel||prior.role!==current.role)throw Error(tr("Unexpected workflow context."));
      if(state){
        push(state.undo,snapshot(state));state.redo=[];
        write(state,{text:revision.graphText,selected:null});
      }else{
        field.value=revision.graphText;field.dispatchEvent(new Event("input",{bubbles:true}));
      }
      notice(tr("Revision ")+number+tr(" loaded. Save draft to create a new revision."));
      find("workflow-name").focus();
    },restore);
  });
  history.after(restore);
  history.elements.revision.addEventListener("change",()=>{restore.disabled=busy||!history.elements.revision.value;});
  field.addEventListener("input",()=>{
    if(state&&!state.writing){state.manual=true;state.undo=[];state.redo=[];}
  },true);
  host.addEventListener("keydown",event=>{
    if(!(event.ctrlKey||event.metaKey)||event.target.matches("textarea,input,select"))return;
    const key=event.key.toLowerCase();
    if(!["z","y"].includes(key))return;
    event.preventDefault();
    if(key==="y"||event.shiftKey)travel("redo","undo");else travel("undo","redo");
  });
  function sync(){
    restore.disabled=busy||!history.elements.revision.value;
    if(!workflow||workflow.channel!=="voice"||workflow.role!=="standard"||session?.role!=="admin"){
      state=null;host.hidden=true;host.replaceChildren();raw.open=true;publicationIssue.hidden=true;return;
    }
    if(!state||state.owner!==session||state.id!==workflow.id){build();raw.open=false;}
    const s=state;
    host.inert=busy;s.save.disabled=busy||!graphIsDirty();
    const queues=[...queueList.options].filter(o=>o.value).map(o=>[o.value,o.textContent]);
    const key=JSON.stringify(queues);
    if(s.source!==field.value||s.queueKey!==key||s.detail!==workflow){
      if(s.detail!==workflow&&!graphIsDirty()){s.manual=false;s.undo=[];s.redo=[];}
      s.detail=workflow;s.source=field.value;s.queues=queues;s.queueKey=key;
      let g;
      try{g=JSON.parse(field.value);}catch{}
      s.graph=null;
      const nodes=g?.nodes;
      s.blocked=false;
      s.mixedIssue=Array.isArray(nodes)?combinedIVR.mixedIssue(nodes,queues):"";
      publicationIssue.textContent=s.mixedIssue;
      publicationIssue.hidden=!s.mixedIssue;
      const supported=Array.isArray(nodes)&&nodes.length<=256&&nodes.filter(n=>n?.kind==="start").length===1&&
        new Set(nodes.map(n=>n?.id)).size===nodes.length&&
        nodes.every(n=>n&&typeof n.id==="string"&&Object.hasOwn(names,n.kind)&&
        (n.kind!=="condition"||n.config?.mode==="overflow")&&
        (n.kind!=="schedule"||n.config?.mode==="weekly")&&
        (!n.position||Math.abs(n.position.x)<=1000000&&Math.abs(n.position.y)<=1000000)&&
        (!n.config||typeof n.config==="object"&&!Array.isArray(n.config)&&safeValues(n.config))&&
        (!n.exits||typeof n.exits==="object"&&Object.values(n.exits).every(v=>typeof v==="string")));
      if(!supported||s.manual){
        host.hidden=true;raw.open=true;
      }else{
        host.hidden=false;
        layout(g);s.graph=g;
        if(!nodes.some(n=>n.id===s.selected))s.selected=nodes.find(n=>n.kind==="start").id;
        paint(s);
      }
      s.planning=Array.isArray(nodes)&&nodes.some(n=>n&&planning(n));
    }
    if(s.planning||s.blocked||s.mixedIssue)for(const id of ["workflow-publish","workflow-publish-voice"])find(id).disabled=true;
  }
  const original=updateWorkflowControls;
  updateWorkflowControls=function(){original();sync();};
  new MutationObserver(sync).observe(queueList,{childList:true});
  sync();
})();
