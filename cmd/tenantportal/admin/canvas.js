"use strict";

(() => {
  const tr = globalThis.PoutineUI?.translator("admin") || (s => s);
  const views = new WeakMap();
  const width = 206;
  const paletteType = "application/x-flow-kind";
  const glyphs = {
    start:"▶", menu:"⠿", enqueue:"≡", audio:"♪", musicOnHold:"♫", voicemail:"✉",
    disconnect:"■", callback:"↩", schedule:"◷", transferToAgent:"↗", condition:"◇"
  };
  const clamp = (value, min, max) => Math.max(min, Math.min(max, value));
  function el(parent, tag, cls, text) {
    const element = document.createElement(tag);
    element.className = cls;
    if (text != null) element.textContent = text;
    parent.append(element);
    return element;
  }
  function button(parent, cls, label, text, fn) {
    const b = el(parent, "button", cls, text);
    b.type = "button";
    b.title = label;
    b.setAttribute("aria-label", label);
    b.onclick = fn;
    return b;
  }

  window.flowCanvas = function(root, ui) {
    const view = views.get(root) || {x:24, y:24, zoom:1, first:true};
    views.set(root, view);
    if (ui.fit) view.fit=true;
    const nodes = ui.graph.nodes;
    const cards = new Map();
    const wires = [];
    let link, drag, skipped;
    root.replaceChildren();
    const panel = el(root,"div","vf-canvas");
    const bar = el(panel,"div","vf-tools");
    el(bar,"span","vf-count",nodes.length + (nodes.length === 1 ? tr(" step") : tr(" steps")));
    button(bar,"vf-tool",tr("Zoom out"),"−",()=>zoom(view.zoom/1.2));
    const percent = button(bar,"vf-tool vf-percent",tr("Reset zoom"),"100%",()=>zoom(1));
    button(bar,"vf-tool",tr("Zoom in"),"+",()=>zoom(view.zoom*1.2));
    button(bar,"vf-tool",tr("Fit workflow in view"),tr("Fit"),fit);
    button(bar,"vf-tool",tr("Arrange steps automatically"),tr("Arrange"),()=>{
      view.fit = true;
      ui.layout();
    });
    const stage = el(panel,"div","vf-stage");
    stage.tabIndex = 0;
    stage.setAttribute("role","region");
    stage.setAttribute("aria-label",tr("Workflow canvas. Arrow keys pan the canvas or move a focused step."));
    const world = el(stage,"div","vf-world");
    const svg = document.createElementNS("http://www.w3.org/2000/svg","svg");
    svg.setAttribute("aria-hidden","true");
    world.append(svg);
    const foot = el(panel,"div","vf-guidance");
    const hint = el(foot,"span","vf-instructions");
    hint.setAttribute("role","status");
    const cancel = button(foot,"vf-tool",tr("Cancel connection"),tr("Cancel"),()=>connecting(null));
    function connecting(next) {
      link?.port.setAttribute("aria-pressed","false");
      link = next;
      link?.port.setAttribute("aria-pressed","true");
      stage.classList.toggle("vf-connecting",!!link);
      hint.textContent = link ? ui.name(link.exit)+tr(" → choose a destination step.") :
        tr("Drag the grid to pan. Select a branch, then a destination. Use arrows to move a focused step.");
      cancel.hidden = !link;
    }
    connecting(null);
    function transform() {
      world.style.transform = "translate("+view.x+"px,"+view.y+"px) scale("+view.zoom+")";
      stage.style.backgroundSize = 20*view.zoom+"px "+20*view.zoom+"px";
      stage.style.backgroundPosition = view.x+"px "+view.y+"px";
      percent.textContent = Math.round(view.zoom*100)+"%";
    }
    function zoom(value, x=stage.clientWidth/2, y=stage.clientHeight/2) {
      const scale = clamp(value,.2,2);
      view.x = x - (x-view.x)*scale/view.zoom;
      view.y = y - (y-view.y)*scale/view.zoom;
      view.zoom = scale;
      transform();
    }
    function fit() {
      const items = [...cards.values()];
      if (!items.length || !stage.clientWidth) return;
      const left = Math.min(...items.map(c=>c.x));
      const top = Math.min(...items.map(c=>c.y));
      const right = Math.max(...items.map(c=>c.x+width));
      const bottom = Math.max(...items.map(c=>c.y+c.box.offsetHeight));
      view.zoom = clamp(Math.min((stage.clientWidth-44)/(right-left),(stage.clientHeight-44)/(bottom-top)),.2,1);
      view.x = Math.max(22,(stage.clientWidth-(right-left)*view.zoom)/2) - left*view.zoom;
      view.y = Math.max(22,(stage.clientHeight-(bottom-top)*view.zoom)/2) - top*view.zoom;
      transform();
    }
    function reveal(c) {
      const x = view.x+c.x*view.zoom, y = view.y+c.y*view.zoom;
      const dx = stage.clientWidth-(x+width*view.zoom)-14;
      const dy = stage.clientHeight-(y+c.box.offsetHeight*view.zoom)-14;
      view.x += x<14 ? 14-x : Math.min(0,dx);
      view.y += y<14 ? 14-y : Math.min(0,dy);
      stage.scrollTop = stage.scrollLeft = 0;
      transform();
    }
    function place(c) {
      c.box.style.transform = "translate("+c.x+"px,"+c.y+"px)";
    }
    function draw() {
      for (const wire of wires) {
        const {source, port, line, target} = wire;
        const x = source.x+width;
        const y = source.y+source.ports.offsetTop+clamp(port.offsetTop+port.offsetHeight/2-source.ports.scrollTop,4,source.ports.clientHeight-4);
        const tx = target.x-3;
        const ty = target.y+28;
        let curve;
        if (tx > x+32) {
          const mid = (x+tx)/2;
          curve = " C"+mid+" "+y+" "+mid+" "+ty+" "+tx+" "+ty;
        } else {
          const lane = target.y>source.y ? target.y-14 : source.y-14;
          curve = " h12 q6 0 6 "+(lane>y?6:-6)+" V"+lane+" H"+(tx-16)+" V"+ty+" H"+tx;
        }
        line.setAttribute("d","M"+x+" "+y+curve+" m-6 -4 l6 4 -6 4");
      }
    }
    function keyboard(event,card) {
      if (event.key==="Escape") { connecting(null); return; }
      const dir = {ArrowUp:[0,-1],ArrowDown:[0,1],ArrowLeft:[-1,0],ArrowRight:[1,0]}[event.key];
      if (!dir) return;
      event.preventDefault();
      event.stopPropagation();
      const step = event.shiftKey ? 50 : 10;
      if (card) {
        view.focus = card.node.id;
        ui.move(card.node.id,card.x+dir[0]*step,card.y+dir[1]*step);
      } else {
        view.x -= dir[0]*step;
        view.y -= dir[1]*step;
        transform();
      }
    }
    stage.onkeydown = e=>keyboard(e,null);
    nodes.forEach((node,i)=>{
      const box = el(world,"div","vf-card");
      const title = ui.title(node), description = ui.describe(node);
      const c = {node,box,x:node.position?.x ?? (i%3)*270,y:node.position?.y ?? Math.floor(i/3)*235};
      cards.set(node.id,c);
      place(c);
      box.classList.toggle("vf-active",ui.selected===node.id);
      box.classList.toggle("vf-plan",ui.planning(node));
      const pick = button(box,"vf-pick",title+" · "+node.id+" · "+description,null,e=>{
        if (skipped===node.id && e.detail) { skipped=null; return; }
        if (link) {
          const {id,exit} = link;
          connecting(null);
          ui.connect(id,exit,node.id);
        } else {
          if (!e.detail) view.focus = node.id;
          ui.select(node.id);
        }
      });
      c.pick = pick;
      pick.setAttribute("aria-pressed",String(ui.selected===node.id));
      el(pick,"span","vf-symbol",glyphs[node.kind]||"◆").setAttribute("aria-hidden","true");
      const copy = el(pick,"span","vf-copy");
      el(copy,"strong","vf-title",title);
      el(copy,"span","vf-desc",description || node.id);
      pick.onkeydown = e=>keyboard(e,c);
      pick.onpointerdown = e=>begin(e,c);
      box.onfocusin = e=>{ if (e.target.matches(":focus-visible")) reveal(c); };
      const exits = ui.exits(node);
      if (!exits.length) return;
      const ports = c.ports = el(box,"div","vf-ports");
      ports.onscroll = draw;
      for (const exit of exits) {
        const id = node.exits?.[exit];
        const name = ui.name(exit);
        const port = button(ports,"vf-port",tr("Connect ")+title+" · "+name+(id?tr(" to ")+id:""),null,()=>{
          connecting(link?.port===port ? null : {id:node.id,exit,port});
        });
        port.setAttribute("aria-pressed","false");
        el(port,"span","vf-label",name);
        el(port,"span","vf-link",id || tr("Connect"));
        el(port,"span","vf-dot",id?"●":"+").setAttribute("aria-hidden","true");
        if (!id) continue;
        const line = document.createElementNS(svg.namespaceURI,"path");
        if (ui.selected===id || ui.selected===node.id) line.setAttribute("class","vf-wire-active");
        svg.append(line);
        wires.push({source:c,port,line,id});
      }
    });
    for (let i=wires.length-1;i>=0;--i) {
      const wire = wires[i];
      wire.target = cards.get(wire.id);
      if (!wire.target) { wire.port.classList.add("vf-missing"); wires.splice(i,1); }
    }
    function begin(e,c) {
      if (e.button!==0 || !e.isPrimary || drag || (link && c)) return;
      const ref = c || view;
      skipped = null;
      drag = {id:e.pointerId,c,x:e.clientX,y:e.clientY,left:ref.x,top:ref.y};
      e.currentTarget.setPointerCapture(e.pointerId);
    }
    stage.onpointerdown = e=>{ if (!e.target.closest(".vf-card")) begin(e,null); };
    stage.onpointermove = e=>{
      if (!drag || e.pointerId!==drag.id) return;
      const dx=e.clientX-drag.x, dy=e.clientY-drag.y;
      if (!drag.moved && Math.hypot(dx,dy)<4) return;
      drag.moved = true;
      if (drag.c) {
        drag.c.x = Math.round(drag.left+dx/view.zoom);
        drag.c.y = Math.round(drag.top+dy/view.zoom);
        place(drag.c);
        draw();
      } else {
        view.x=drag.left+dx;
        view.y=drag.top+dy;
        transform();
      }
    };
    stage.onpointerup = stage.onpointercancel = stage.onlostpointercapture = e=>{
      if (!drag || drag.id!==e.pointerId) return;
      const {c,left,top,moved} = drag;
      drag = null;
      if (!c || !moved) return;
      skipped = c.node.id;
      if (e.type==="pointerup") ui.move(c.node.id,c.x,c.y);
      else { c.x=left; c.y=top; place(c); draw(); }
    };
    stage.addEventListener("wheel",e=>{
      if (!e.ctrlKey && !e.metaKey) return;
      e.preventDefault();
      const r=stage.getBoundingClientRect();
      zoom(view.zoom*(e.deltaY>0 ? .9 : 1.1),e.clientX-r.left,e.clientY-r.top);
    },{passive:false});
    stage.ondragover = e=>{
      if (e.dataTransfer.types.includes(paletteType)) e.preventDefault();
    };
    stage.ondrop = e=>{
      const kind = e.dataTransfer.getData(paletteType);
      if (!kind) return;
      e.preventDefault();
      const r=stage.getBoundingClientRect();
      ui.add(kind,Math.round((e.clientX-r.left-view.x)/view.zoom-width/2),Math.round((e.clientY-r.top-view.y)/view.zoom-28));
    };
    transform();
    requestAnimationFrame(()=>{
      if (!panel.isConnected) return;
      draw();
      if (view.fit || view.first) {
        fit();
        if (view.first && view.zoom < .68) zoom(.8);
        view.first = view.fit = false;
      }
      const focused = cards.get(view.focus);
      const selected = cards.get(ui.selected);
      if (focused) focused.pick.focus({preventScroll:true});
      if (focused || (selected && view.previous !== ui.selected)) reveal(focused || selected);
      view.focus = null;
      view.previous = ui.selected;
    });
  };
})();
