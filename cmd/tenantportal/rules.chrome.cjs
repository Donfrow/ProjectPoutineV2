"use strict";

// VAR-4 / GUI-3. Sign in through the workspace, author a draft using the
// portal scripts and inspect each exact request. Go tests cover evaluation.
function exercise() {
  const french = document.documentElement.lang === "fr-CA";
  const stage = message => {parent.document.body.dataset[french ? "rulesfr" : "rules"] = message;};
  const check = (ok,message) => {if (!ok) throw Error(message);};
  const settle = () => new Promise(resolve => setTimeout(resolve,50));
  const session = {role:"admin",tenantName:"Example",displayName:"QA",
    tenantId:"11111111-1111-4111-8111-111111111111",userId:"22222222-2222-4222-8222-222222222222"};
  const base = "/api/admin/workflows";
  const detail = {id:"local",name:"Queue",role:"standard",channel:"digital",active:0,head:0};
  const variables = [["code","string"],["attempts","int"],["limit","int"],["arrival","date_time"],["deadline","date_time"],
    ["zone","time_zone"],["caller","ani"],["line","queue_ref"],["lines","queue_list"]];
  const errors = [], requests = [];
  let pause = false, resume, owner = true;
  addEventListener("error",e=>errors.push(e.message));
  addEventListener("unhandledrejection",e=>errors.push(e.reason?.message));
  window.fetch = async (url,options) => {
    const body = options.body && JSON.parse(options.body);
    if (url === "/api/session") return Response.json(session);
    if (url === "/api/admin") return Response.json({queues:[]});
    if (url === base+"/catalog") return Response.json({contexts:["digital/standard"],nodes:[],basicTreatment:[]});
    if (url === base && !body) return Response.json({workflows:[]});
    if (url === base+"/local/runs") return Response.json({runs:[]});
    if (url === "/api/admin/setup") {
      if (options.headers["X-Report-Tenant"] !== session.tenantId || options.headers["X-Report-User"] !== session.userId)
        errors.push("authority");
      if (!body) return Response.json({Revision:"8",Owner:"admin",Actor:owner?"admin":"other",Permissions:owner?["variables"]:[],
        Config:{Variables:variables.map(([Name,Kind])=>({Name,Kind}))}});
      if (!owner || body.Section!=="expressionPreview" || body.Revision!=="8") errors.push("trial scope");
      requests.push(body.Value);
      if (pause) await new Promise(resolve=>{resume=resolve;});
      if (body.Value.value==="1 + true") return Response.json({typeProblem:"type"});
      return Response.json({result:body.Value.operation==="condition" ? "true" : '"<b>sample</b>"'});
    }
    if (url === base || url === base+"/local/save") {
      if (url !== base && body.expectedHead!==detail.head) errors.push("revision");
      detail.head++;
      detail.revision={number:detail.head,graphText:JSON.stringify(body.graph)};
      return Response.json(detail);
    }
    if (url === base+"/preview") {
      if (!body.variables.vip || body.graph.nodes[2].config.branches[0].formula !== "vip && (attempts < 3 || urgent)") errors.push("preview");
      return Response.json({status:"completed",trace:[{kind:"condition",nodeId:"rule1",exit:"branch:match"}]});
    }
    errors.push("unexpected "+url);
    return Response.error();
  };
  addEventListener("load",async()=>{
    try {
      await settle();
      const find = id=>document.getElementById(id);
      const tr = PoutineUI.translator("admin");
      const host = document.querySelector(".digital-rules");
      const label = (name,index=0) => [...host.querySelectorAll("label")].filter(l=>l.firstChild.textContent===tr(name))[index]?.control;
      const button = name=>[...host.querySelectorAll("button")].find(b=>b.textContent===tr(name));
      function focus(control) {
        check(control && !control.disabled,"disabled "+(control?.textContent||"?"));
        control.focus();
        check(control===document.activeElement,"hidden "+control.textContent);
      }
      function change(control,value) {
        focus(control);control.value=value;
        check(control.value===String(value),"bad choice "+value);
        for(const type of ["input","change"]) control.dispatchEvent(new Event(type,{bubbles:true}));
      }
      function click(control) {focus(control);control.click();}
      const width = () => check(document.documentElement.scrollWidth<=390,"overflow");
      click(document.querySelector('[data-section="workflows"]'));await settle();
      const form=find("create-workflow");
      form.elements.name.value=detail.name;form.elements.context.value="digital/standard";
      form.requestSubmit();await settle();
      check(host.querySelector('[data-help="admin.workflows.rules"] .help-button') &&
        host.querySelector('[data-help="admin.workflows.try"] .help-button'),"help");
      for (const [key,title] of [["rules","Digital rules"],["try","Try it"]]) {
        const hint = host.querySelector('[data-help="admin.workflows.'+key+'"] .help-button');
        check(hint.getAttribute("aria-label").endsWith(tr(title)),"localized help name");
        click(hint);
        const topic = document.querySelector('dialog[open] [data-feature="admin.workflows.'+key+'"]');
        check(topic && topic.nextElementSibling.textContent.length>40,"missing help text");
        topic.closest("dialog").close();
      }
      check(button("Try it").textContent===(french?"Essayer":"Try it") && button("Try it").disabled,"locale/empty");
      const source = () => label("Expression or template");
      const graph = find("workflow-graph");
      click(host.querySelector("details summary"));
      check(label("Use").value==="code" && ![...label("Use").options].some(o=>o.value==="attempts"),"typed suggestions");
      for (const [i,op] of ["trim","upper","=="].entries()) {
        click(button("Add operation"));
        change(label("Then",i),op);
      }
      change(label("Use",1),"#literal");
      change(label("Fixed value"),"QA");
      click(button("Use this rule"));
      check(source().value==='(upper(trim(code)) == "QA")',"nested rule");
      change(label("Start with"),"int");
      click(button("Add operation"));
      change(label("Use",1),"#literal");change(label("Fixed value"),"2");
      click(button("Add operation"));change(label("Then",1),">=");change(label("Use",2),"limit");
      click(button("Use this rule"));
      check(source().value==="((attempts + 2) >= limit)","arithmetic");
      change(label("Start with"),"date_time");
      click(button("Add operation"));change(label("Then"),"<");change(label("Use",1),"deadline");
      click(button("Use this rule"));
      check(source().value==="(time(arrival) < time(deadline))","date comparison");
      change(label("arrival"),"date_time");
      for (const offset of ["+24:00","-00:60"]) {
        change(label("arrival"+tr(" value")),"2026-12-07T15:00:00"+offset);
        check(button("Try it").disabled,"invalid offset");
      }
      change(source(),"isSet(zone) && isSet(caller) && isSet(line) && !isSet(lines)");
      for (const [key,value] of [["zone","America/Toronto"],["caller","5550100"],["line","A"]]) {
        change(label(key),"string");change(label(key+tr(" value")),value);
      }
      check(label("lines").disabled,"unsupported collection sample");
      click(button("Try it"));await settle();
      check(requests.at(-1).variables.zone==="America/Toronto" && requests.at(-1).variables.caller==="5550100" &&
        requests.at(-1).variables.line==="A" && !Object.hasOwn(requests.at(-1).variables,"lines"),"typed reference samples");
      width();
      change(source(),"true || now() > 1");
      check(button("Try it").disabled,"hidden clock");
      change(source(),"System.value == 1");
      check(button("Try it").disabled,"protected input");
      change(source(),"1 + true");click(button("Try it"));await settle();
      check(button("Add to draft").disabled && host.querySelector(".rule-issue").textContent.includes(french?"opérandes":"operand"),"type problem");
      const recipe = label("Recipe");
      const trials = /* RECIPE REQUESTS */ [];
      const sorted = value => JSON.stringify(value, (_,v)=>v && typeof v==="object" && !Array.isArray(v) ?
        Object.fromEntries(Object.entries(v).sort(([a],[b])=>a.localeCompare(b))) : v);
      check(trials.length===16 && recipe.options.length===trials.length+1,"recipe set");
      for (let i=1;i<=trials.length;i++) {
        change(recipe,i-1);click(button("Try it"));await settle();
        check(sorted(requests.at(-1))===sorted(trials[i-1].request),"recipe request "+i);
        check(!button("Add to draft").disabled && !host.querySelector("output b"),"safe recipe "+i);
      }
      check(requests.at(-1).variables.summary==="Ticket " && requests.at(-1).operation==="concatenate","append");
      pause=true;
      change(recipe,"0");click(button("Try it"));
      change(source(),"false");pause=false;resume();await settle();
      check(button("Add to draft").disabled && host.querySelector("output").hidden,"stale trial");
      change(recipe,"0");click(button("Try it"));await settle();
      click(button("Use samples for graph preview"));
      click(button("Add to draft"));await settle();
      check(detail.head===1 && JSON.parse(graph.value).nodes.length===4 && !graph.value.includes("variables"),"implicit save");
      click(find("workflow-preview"));await settle();
      check(find("workflow-trace").textContent.includes("branch:match"),"preview");
      click(find("workflow-save"));await settle();
      check(detail.head===2 && find("workflow-save").disabled,"save");
      change(label("Step"),0);
      check(source().value==="vip && (attempts < 3 || urgent)","edit");
      change(source(),"attempts > 1");change(label("attempts"),"int");change(label("attempts"+tr(" value")),"4");
      click(button("Try it"));await settle();
      click(button("Update draft step"));await settle();
      check(JSON.parse(graph.value).nodes[2].config.branches[0].formula==="attempts > 1","update");
      change(graph,graph.value.replace('"id": "start"','"id":"start","width":9223372036854775807'));
      await settle();
      change(label("Recipe"),7);click(button("Try it"));await settle();
      click(button("Add to draft"));await settle();
      check(graph.value.includes("9223372036854775807") && JSON.parse(graph.value).nodes.at(-1).config.resultKind==="string","precision");
      width();
      owner=false;click(button("Reload declarations"));await settle();
      check(!button("Try it") && host.textContent.includes(french?"responsable":"owner"),"owner only");
      check(!errors.length,errors.join(" / "));
      stage("passed");
    } catch (error) {
      stage([error.message,error.stack?.split("\n")[1],...errors].join(" / "));
    }
  });
}

const run = require("../platform/workspace.browser.cjs");
const trials = require("../tenantadmin/testdata/rule_recipes.json");
const script = exercise.toString().replace("/* RECIPE REQUESTS */ []",()=>JSON.stringify(trials).replaceAll("<","\\u003c"));
run(script,"core-tools.js","rules","en-US",true);
run(script,"core-tools.js","rulesfr","fr-CA",true);
console.log("Passed digital rule authoring and safe trial requests in both locales at 390px.");
