"use strict";

// EXP-1 / VAR-4. Assemble ordinary graph edits. Only the service evaluates
// an expression. Samples and results stay outside the workflow snapshot.
(() => {
  if (operatorMode) return;
  const tr = globalThis.PoutineUI?.translator("admin") || (s => s);
  const parser = globalThis.PoutineExpression;
  const graphField = find("workflow-graph");
  const raw = graphField.closest("details");
  const host = document.createElement("section");
  host.className = "digital-rules";
  host.setAttribute("aria-label", tr("Digital rules"));
  raw.before(host);

  const el = (parent, tag, text, cls) => {
    const item = document.createElement(tag);
    if (cls) item.className = cls;
    if (text) item.textContent = text;
    parent.append(item);
    return item;
  };
  const row = parent => el(parent,"div",null,"rule-row");
  const hint = (parent, text) => el(parent,"p",text,"hint");
  function heading(parent, label, key) {
    const h = el(parent, "h3", label);
    h.dataset.help = key;
    if (globalThis.PoutineUI?.helpButton) h.append(PoutineUI.helpButton(key));
    return h;
  }
  function action(parent, label, fn, primary = false) {
    const button = el(parent,"button",label,primary ? "" : "secondary");
    button.type = "button";
    button.onclick = fn;
    return button;
  }
  function field(parent, label, tag = "input") {
    const input = el(el(parent,"label",label),tag);
    input.autocomplete = "off";
    input.spellcheck = false;
    return input;
  }
  function options(input, choices) {
    input.replaceChildren(...choices.map(([key, label]) => new Option(label,key)));
  }
  function select(parent, label, choices) {
    const control = field(parent, label, "select");
    options(control, choices);
    return control;
  }
  const kinds = [["string",tr("Text")], ["int",tr("Whole number")], ["bool",tr("True / false")]];
  const types = [...kinds, ["date_time",tr("Date and time")]];
  const yesNo = [["true",tr("True")],["false",tr("False")]];
  const validName = name => /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(name) &&
    !/^(system[_.]|schedule\.|(?:queue|callback_queue|voicemail_queue|schedule|callbacks_allowed_schedule|voicemail_allowed_schedule|prompt|workflow)_ref$)/i.test(name);
  const dateTime = text => /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(?:Z|[+-](?:[01]\d|2[0-3]):[0-5]\d)$/.test(text) &&
    Number.isFinite(Date.parse(text));
  const sampleKind = kind => kind === "time_zone" || kind === "ani" || kind?.endsWith("_ref") ? "string" : kind;

  function templateNames(value) {
    const names = [];
    while (value) {
      const start = value.indexOf("{{");
      if (value.slice(0,start < 0 ? value.length : start).includes("}}")) return null;
      if (start < 0) break;
      const end = value.indexOf("}}",start+2);
      if (end < 0) return null;
      names.push(value.slice(start+2,end));
      value = value.slice(end+2);
    }
    return names;
  }

  const arrival = "2026-12-07T15:00:00Z";
  const recipes = [
    [tr("Prioritize an urgent request"), "condition", "vip && (attempts < 3 || urgent)", {vip:true, attempts:1, urgent:false}],
    [tr("Compare two dates"), "condition", "time(arrival) < time(deadline)", {arrival, deadline:"2026-12-07T16:00:00Z"}],
    [tr("Test an exact decimal threshold"), "condition", 'number(rate) + 0.2 == 0.3', {rate:"0.1"}],
    [tr("Check list size and membership"), "condition", 'length(json(items)) >= 2 && has(json(items), "A")', {items:'["A","B"]'}],
    [tr("Check local Monday mornings"), "condition", 'weekday(time(arrival), "America/Toronto") == "Monday" && hour(time(arrival), "America/Toronto") < 12', {arrival}],
    [tr("Compute the next attempt"), "expression", "attempts + 1", {attempts:2}, "nextAttempt", "int"],
    [tr("Use a fallback for a missing name"), "expression", 'default(nickname, "Guest")', {}, "greeting"],
    [tr("Normalize a customer code"), "expression", "upper(trim(code))", {code:" qa-123 "}, "cleanCode"],
    [tr("Extract and rewrite a reference"), "expression", 'replace(substring(code, 3), "-", "")', {code:"QA-123-ABC"}, "reference"],
    [tr("Separate and rejoin tags"), "expression", 'join(split(tags, ","), " / ")', {tags:"A,B,C"}, "tagLine"],
    [tr("Find the last tag"), "expression", 'get(split(tags, ","), -1)', {tags:"A,B,C"}, "lastTag"],
    [tr("Look up a tier with a fallback"), "expression", 'get(json(info), "tier", "Basic")', {info:'{"region":"CA"}'}, "tier"],
    [tr("Read and encode nested JSON"), "expression", "toJson(json(info))", {info:'{"order":{"items":[1,2]}}'}, "summary"],
    [tr("Calculate a local deadline"), "expression", 'formatTime(time(arrival) + minutes(30), "America/Toronto")', {arrival}, "deadlineText"],
    [tr("Fill a text template"), "template", "#{{code}}", {code:"QA-123"}, "summary"],
    [tr("Append a reference"), "concatenate", "#{{code}}", {code:"QA-123",summary:"Ticket "}, "summary"]
  ];

  // Keep raw numeric tokens, including existing 64-bit counter values.
  // Refuse a draft with duplicate keys instead of silently dropping one.
  function readGraph(text) {
    const graph = JSON.parse(text, (key, value, context) => {
      if (typeof value !== "number") return value;
      if (JSON.rawJSON && context?.source) return JSON.rawJSON(context.source);
      if (Number.isSafeInteger(value)) return value;
      throw new Error();
    });
    const fields = json => json.replace(/"(?:\\.|[^"\\])*"/g, "").split(":").length;
    const nodes = graph?.nodes;
    if (graph?.role !== "standard" || graph.channel !== "digital" ||
        !Array.isArray(nodes) || nodes.length > 256 || fields(text) !== fields(JSON.stringify(graph)) ||
        nodes.filter(n => n.kind === "start").length !== 1 ||
        new Set(nodes.map(n => n.id)).size !== nodes.length ||
        nodes.some(n => typeof n.id !== "string" ||
          Object.values(n.exits || {}).some(id => !nodes.some(target => target.id === id)))) throw new Error();
    return graph;
  }

  function locations(nodes) {
    const insert = [], edit = [];
    for (const node of nodes) {
      for (const [exit, target] of Object.entries(node.exits || {})) {
        insert.push({id:node.id, exit, target});
      }
      if (node.kind === "condition" && Array.isArray(node.config?.branches)) {
        for (const [index, branch] of node.config.branches.entries()) {
          if (typeof branch?.formula === "string") {
            edit.push({id:node.id, index, label:node.id+" · "+branch.exit, operation:"condition", value:branch.formula});
          }
        }
      }
      if (node.kind === "setVariable" && ["expression","template","concatenate"].includes(node.config?.operation)) {
        edit.push({id:node.id, label:node.id, operation:node.config.operation, value:node.config.value,
          variable:node.config.variable, resultKind:node.config.resultKind});
      }
    }
    return {insert,edit};
  }

  function changeDraft(text, position, input) {
    const graph = readGraph(text), nodes = graph.nodes;
    const condition = input.operation === "condition";
    const source = nodes.find(n => n.id === position.id);
    const {variables, ...config} = input;
    if (!position.exit) {
      if (condition) source.config.branches[position.index].formula = input.value;
      else source.config = config;
    } else {
      function nextID(prefix) {
        let i=1;
        while (nodes.some(n => n.id === prefix+i)) i++;
        return prefix+i;
      }
      const id = nextID(condition ? "rule" : "set");
      source.exits[position.exit] = id;
      if (condition) {
        const match = nextID("match");
        nodes.push({id, kind:"condition", config:{branches:[{exit:"branch:match",formula:input.value}]},
          exits:{"branch:match":match, otherwise:position.target}}, {id:match,kind:"disconnect"});
      } else {
        nodes.push({id, kind:"setVariable", config, exits:{next:position.target}});
      }
    }
    return JSON.stringify(graph,null,2);
  }

  // A term can be a literal, an existing declaration of the selected type,
  // or a name introduced for the first time in the draft.
  function operand(parent, kind, declarations) {
    const choices = [...declarations].filter(([,type]) => sampleKind(type) === kind).map(([name]) => [name,name]);
    const selector = select(parent,tr("Use"),[...choices,["#name",tr("Other variable")],["#literal",tr("Fixed value")]]);
    const box = el(parent,"div");
    let value;
    const draw = () => {
      box.replaceChildren();
      box.hidden = !selector.value.startsWith("#");
      if (box.hidden) return;
      if (selector.value === "#name") value = field(box,tr("Variable name"));
      else if (kind === "bool") value = select(box,tr("Fixed value"),yesNo);
      else {
        value = field(box,tr("Fixed value"));
        if (kind === "date_time") value.placeholder = arrival;
      }
    };
    selector.onchange = draw;
    draw();
    return () => {
      let result;
      if (selector.value !== "#literal") {
        const name = selector.value === "#name" ? value.value.trim() : selector.value;
        if (!validName(name) || (declarations.has(name) && sampleKind(declarations.get(name)) !== kind)) return null;
        result = parser.quoteName(name);
      } else if (kind === "int") {
        if (!/^-?(0|[1-9][0-9]*)$/.test(value.value)) return null;
        result = value.value;
      } else if (kind === "bool") result = value.value;
      else {
        if (kind === "date_time" && !dateTime(value.value)) return null;
        result = parser.quoteText(value.value);
      }
      return kind === "date_time" ? "time("+result+")" : result;
    };
  }

  // Build the next operation around the whole previous result. Comparisons
  // and arithmetic remain grouped when more transformations are applied.
  function builder(parent, declarations, use) {
    const details = el(parent,"details");
    el(details,"summary",tr("Build a rule with controls"));
    const box = el(details,"div",null,"rule-fields");
    const kind = select(row(box),tr("Start with"),types);
    const first = row(box);
    const terms = [];
    const steps = el(box,"div",null,"rule-fields");
    const preview = el(box,"code",null,"revision-content");
    const controls = row(box);
    const more = action(controls,tr("Add operation"),add);
    const apply = action(controls,tr("Use this rule"),() => {
      if (!apply.disabled) use(preview.textContent);
    });
    let start;
    const comparisons = [["==",tr("Equals")],["!=",tr("Does not equal")],
      ["<",tr("Less than")],["<=",tr("At most")],[">",tr("Greater than")],[">=",tr("At least")]];
    const transforms = [["trim",tr("Trim spaces")],["upper",tr("Uppercase")],["lower",tr("Lowercase")],
      ["length",tr("Count characters"),"int"],["contains",tr("Contains"),"bool"]];
    const arithmetic = [["+",tr("Add")],["-",tr("Subtract")],["*",tr("Multiply")],["/",tr("Divide")],["%",tr("Remainder")]];
    function update() {
      let value = start();
      for (const term of terms) {
        const argument = term.read?.();
        if (value == null || argument === null) {value=null;break;}
        const op = term.op.value;
        if (op === "!") value = "!("+value+")";
        else if (/^[a-z]/.test(op)) value = op+"("+value+(argument === undefined ? "" : ", "+argument)+")";
        else value = "("+value+" "+op+" "+argument+")";
      }
      more.disabled = terms.length >= 39;
      apply.disabled = !value || value.length > 2000;
      preview.textContent = value ?? tr("Enter each value and use a variable of the selected type.");
    }
    function truncate(length) {
      for (const old of terms.splice(length)) old.line.remove();
    }
    function add() {
      const type = terms.at(-1)?.result || kind.value;
      const operations = type === "bool" ? [["!",tr("Invert")],["&&",tr("And")],["||",tr("Or")]] :
        type === "int" ? arithmetic : type === "string" ? transforms : [];
      const choices = [...operations, ...(type === "bool" ? comparisons.slice(0,2) : comparisons).map(([op,label])=>[op,label,"bool"])];
      const line = row(steps);
      const op = select(line,tr("Then"),choices);
      const right = row(line);
      const term = {line, op};
      const index = terms.push(term)-1;
      action(line,tr("Remove from here"),()=>{truncate(index);update();more.focus();});
      op.onchange = () => {
        truncate(index+1);
        term.result = choices[op.selectedIndex][2] || type;
        right.replaceChildren();
        right.hidden = ["trim","upper","lower","length","!"].includes(op.value);
        term.read = right.hidden ? null : operand(right,type,declarations);
        update();
      };
      op.onchange();
      op.focus();
    }
    kind.onchange = () => {
      truncate(0);
      first.replaceChildren();
      start = operand(first,kind.value,declarations);
      update();
    };
    // A select emits input before change rebuilds the value controls.
    box.oninput = event => { if (event.target.tagName !== "SELECT") update(); };
    box.onchange = update;
    kind.onchange();
    return details;
  }

  function inputs(parent, declarations) {
    const samples = new Map();
    const unset = ["",tr("Unset")];
    let keys;
    function refresh(names, defaults) {
      const signature = JSON.stringify(names);
      if (keys === signature && !defaults) return;
      keys = signature;
      if (defaults) samples.clear();
      parent.replaceChildren();
      for (const name of names) {
        if (samples.has(name)) {parent.append(samples.get(name).line);continue;}
        const start = Object.hasOwn(defaults || {},name) ? defaults[name] : undefined;
        const type = sampleKind(declarations.get(name));
        const choices = type ? types.filter(([key])=>key===type) : kinds;
        const line = row(parent);
        const pick = select(line,name,[unset,...choices]);
        if (!choices.length) {
          pick.disabled = true;
          hint(line,tr("Only scalar samples are supported. Use json() on a text variable to test a collection."));
        }
        if (start !== undefined) {
          pick.value = type || ({boolean:"bool", number:"int", string:"string"})[typeof start];
          if (!pick.value) pick.value = "";
        }
        const target = el(line,"div");
        let value;
        function draw(initial) {
          target.replaceChildren();
          target.hidden = !pick.value;
          if (!pick.value) return;
          const title = name + tr(" value");
          value = pick.value === "bool" ? select(target,title,yesNo) : field(target,title);
          if (initial !== undefined) value.value = String(initial);
          if (pick.value === "date_time") value.placeholder = arrival;
        }
        pick.onchange = () => draw();
        draw(start);
        samples.set(name,{line,read() {
          if (!pick.value) return undefined;
          const text = value.value;
          if (pick.value === "bool") return text === "true";
          if (pick.value === "int") {
            if (!/^-?(0|[1-9][0-9]{0,18})$/.test(text)) return null;
            const n = BigInt(text);
            if (n < -(2n**63n) || n >= 2n**63n) return null;
            return JSON.rawJSON ? JSON.rawJSON(text) : Number.isSafeInteger(+text) ? +text : null;
          }
          if (pick.value === "date_time" && !dateTime(text)) return null;
          return new TextEncoder().encode(text).length <= 4096 ? text : null;
        }});
      }
      for (const key of samples.keys()) if (!names.includes(key)) samples.delete(key);
    }
    return (names,defaults) => {
      refresh(names,defaults);
      const result = Object.create(null);
      for (const name of names) {
        const value = samples.get(name).read();
        if (value === null) return null;
        if (value !== undefined) result[name] = value;
      }
      return result;
    };
  }

  function compose(state, setup) {
    const {edit, insert} = locations(state.graph.nodes);
    const declarations = new Map((setup.Config.Variables || []).map(v=>[v.Name,v.Kind]));
    const content = el(host,"div",null,"rule-fields");
    const position = row(content);
    const existing = select(position,tr("Step"),[["",tr("Add a step")],...edit.map((item,i)=>[i,item.label])]);
    const edge = select(position,tr("Insert on path"),insert.map((item,i)=>[i,item.id+" · "+item.exit+" → "+item.target]));
    const mode = select(position,tr("Operation"),[
      ["condition",tr("Condition")],["expression",tr("Set a calculated value")],
      ["template",tr("Fill a text template")],["concatenate",tr("Append text")]
    ]);
    const pathHint = hint(content);
    const columns = el(content,"div",null,"rule-columns");
    const left = el(columns,"div",null,"rule-fields");
    const recipe = select(left,tr("Recipe"),[["",tr("Choose an example…")],...recipes.map(([title],i)=>[i,title])]);
    const assign = row(left);
    const target = field(assign,tr("Target variable"));
    const targets = el(assign,"datalist");
    targets.id = "rule-targets";
    target.setAttribute("list",targets.id);
    const kind = select(assign,tr("Result type"),kinds);
    const visual = builder(left,declarations,text=>{
      source.value = text;
      source.dispatchEvent(new Event("input",{bubbles:true}));
      source.focus();
    });
    const source = field(left,tr("Expression or template"),"textarea");
    source.rows = 3;
    const guide = hint(left);
    const trial = el(columns,"div",null,"rule-fields");
    heading(trial,tr("Try it"),"admin.workflows.try");
    hint(trial,tr("Use sample values only. Unset inputs stay empty even if they have a saved default."));
    const readSamples = inputs(el(trial,"div",null,"rule-fields"),declarations);
    const test = action(trial,tr("Try it"),run);
    const output = el(trial,"output",null,"revision-content");
    output.setAttribute("aria-live","polite");
    const issue = el(content,"p",null,"rule-issue");
    issue.setAttribute("role","status");
    const actions = row(content);
    const apply = action(actions,tr("Add to draft"),write,true);
    const copy = action(actions,tr("Use samples for graph preview"),copySamples);
    let checked, ticket = 0;

    function context() {
      return current(state) && !busy && graphField.value === state.text;
    }
    function problem(text) {
      issue.textContent = text;
      test.disabled = true;
    }
    function validate(defaults) {
      ticket++;
      checked = null;
      apply.disabled = copy.disabled = true;
      output.hidden = true;
      output.textContent = "";
      const operation = mode.value, value = source.value;
      const editing = existing.value !== "";
      const condition = operation === "condition";
      const template = operation === "template" || operation === "concatenate";
      const item = editing ? edit[existing.value] : insert[edge.value];
      edge.parentElement.hidden = editing;
      apply.textContent = editing ? tr("Update draft step") : tr("Add to draft");
      assign.hidden = condition;
      kind.parentElement.hidden = template;
      visual.hidden = template;
      guide.textContent = template ? tr("Use {{name}} to insert a variable. An unset value adds no text.") :
        tr("Use spaces around subtraction. Supply a sample instant for time calculations.");
      pathHint.textContent = editing ? tr("Editing keeps the existing paths.") :
        condition ? tr("A match ends the workflow on a new path. Otherwise the current path continues. You can add steps to either path.") :
        tr("The new value is available to the rest of this path.");
      const resultKind = template ? "string" : kind.value;
      targets.replaceChildren(...[...declarations].filter(([,type])=>type===resultKind).map(([name])=>new Option(name,name)));
      let names = [];
      if (template) {
        names = templateNames(value);
        if (!names || new TextEncoder().encode(value).length > 4096)
          return problem(tr("Check the variable placeholders and keep the text within 4,096 bytes."));
      } else {
        if (!value.trim()) return problem(tr("Build a rule or select a recipe first."));
        let parsed;
        try {parsed = parser.parse(value);}
        catch {return problem(tr("Check the expression syntax."));}
        if (parsed.usesClock) return problem(tr("Replace now() with a supplied date and time."));
        names = parsed.variables;
      }
      if (operation === "concatenate" && target.value) names.push(target.value);
      names = [...new Set(names)];
      if (names.length>128 || !names.every(validName)) return problem(tr("Use up to 128 ordinary variable names. Platform names are reserved."));
      const variables = readSamples(names,defaults);
      if (!variables) return problem(tr("Check sample sizes, whole numbers and dates with UTC offsets."));
      const valueToTry = {operation,value,variables};
      if (!condition) {
        const name = target.value;
        if (!validName(name) || (declarations.has(name) && declarations.get(name)!==resultKind))
          return problem(tr("Choose an ordinary target variable that accepts the result type."));
        valueToTry.variable = name;
        if (!template) valueToTry.resultKind = resultKind;
      }
      if (!item || (!editing && state.graph.nodes.length+(condition ? 2 : 1)>256))
        return problem(tr("Choose a connected path with room for the new steps."));
      issue.textContent = tr("Try the current rule before adding it to the draft.");
      test.disabled = false;
      return {item,valueToTry};
    }
    async function run() {
      const attempt = validate();
      if (!attempt || !context()) return;
      const expected = ticket;
      test.disabled = true;
      issue.textContent = tr("Testing the rule…");
      try {
        const reply = await request("/api/admin/setup",{Revision:setup.Revision,Section:"expressionPreview",Value:attempt.valueToTry});
        if (!current(state) || ticket !== expected) return;
        test.disabled = false;
        const problems = new Map([
          ["type",tr("Check operand types and the expected result against the variable declarations.")],
          ["input",tr("Check the type of each sample value.")],
          ["evaluation",tr("The rule could not run. Check missing values, conversions and numeric ranges.")]
        ]);
        if (reply?.typeProblem || typeof reply?.result !== "string") {
          issue.textContent = problems.get(reply?.typeProblem) || tr("Check the expression and sample values.");
          return;
        }
        output.hidden = false;
        output.textContent = reply.result;
        checked = attempt;
        apply.disabled = copy.disabled = false;
        issue.textContent = tr("The test passed. Adding a step changes only the draft. Save it separately.");
      } catch (error) {
        if (!current(state) || ticket !== expected) return;
        test.disabled = false;
        if (error.status === 403 || error.status === 401) {
          state.setup = null;
          host.replaceChildren();
          hint(host,tr("Sign in as the settings owner to test workflow rules."));
          return;
        }
        issue.textContent = error.status === 409 ? tr("Settings changed. Reload declarations before trying again.") :
          tr("Unable to test this rule. Check your connection and try again.");
      }
    }
    function write() {
      if (!context() || !checked) return;
      graphField.value = changeDraft(state.text,checked.item,checked.valueToTry);
      graphField.dispatchEvent(new Event("input",{bubbles:true}));
      find("workflow-save").focus();
    }
    function copySamples() {
      if (!context() || !checked) return;
      const field = find("workflow-variables");
      if (field.value.trim() !== "{}" && !confirm(tr("Replace the current graph preview samples?"))) return;
      field.value = JSON.stringify(checked.valueToTry.variables,null,2);
      field.closest("details").open = true;
      field.focus();
    }
    function load(operation, value, variable, resultKind, defaults) {
      mode.value = operation;
      target.value = variable || "";
      source.value = value;
      kind.value = resultKind || "string";
      validate(defaults);
    }
    content.oninput = content.onchange = event => {
      if (event.type === "input" && event.target.tagName === "SELECT") return;
      if (visual.contains(event.target)) return;
      if (event.target === existing) {
        const item = edit[existing.value];
        for (const option of mode.options)
          option.disabled = !!item && (item.operation === "condition") !== (option.value === "condition");
        for (const option of recipe.options)
          option.disabled = !!item && option.value !== "" && (item.operation === "condition") !== (recipes[option.value][1] === "condition");
        recipe.value = "";
        load(item?.operation || "condition",item?.value || "",item?.variable,item?.resultKind,{});
        return;
      }
      if (event.target === recipe && recipe.value !== "") {
        const [,operation,value,defaults,variable,resultKind] = recipes[recipe.value];
        load(operation,value,variable,resultKind,defaults);
        return;
      }
      if ([mode,source,target,kind].includes(event.target)) recipe.value = "";
      validate();
    };
    validate();
  }

  let state;
  const current = s => state === s && s.owner === session && s.detail === workflow &&
    graphField.value === s.text && adminPage === "workflows";
  async function open(state) {
    heading(host,tr("Digital rules"),"admin.workflows.rules");
    try {state.graph = readGraph(state.text);}
    catch {
      hint(host,tr("Check Advanced graph JSON for invalid steps, duplicate fields or unsupported numbers."));
      return;
    }
    const status = hint(host,tr("Loading tenant settings…"));
    action(host,tr("Reload declarations"),()=>{if (current(state)) sync(true);});
    try {
      // Raw graph edits invalidate the tester, but typing must not trigger
      // repeated scans of every workflow under the tenant lock.
      state.setup ??= request("/api/admin/setup").then(data => ({
        Owner:data.Owner, Actor:data.Actor, Permissions:data.Permissions, Revision:data.Revision,
        VariableUsesUnavailable:data.VariableUsesUnavailable,
        Config:{Variables:(data.Config?.Variables || []).map(({Name,Kind})=>({Name,Kind}))}
      }));
      const setup = await state.setup;
      if (!current(state)) return;
      if (!setup?.Owner || setup.Owner !== setup.Actor || !setup.Permissions?.includes("variables")) {
        status.textContent = tr("Sign in as the settings owner to test workflow rules.");
        return;
      }
      if (setup.VariableUsesUnavailable) {
        status.textContent = tr("Restore access to workflow declarations before testing.");
        return;
      }
      status.remove();
      compose(state,setup);
    } catch {
      if (current(state)) status.textContent = tr("Unable to load declarations. Reload them to try again.");
    }
  }
  function sync(force = false) {
    host.inert = busy;
    host.hidden = session?.role !== "admin" || adminPage !== "workflows" ||
      workflow?.channel !== "digital" || workflow.role !== "standard";
    if (host.hidden) {
      state = null;
      host.replaceChildren();
      return;
    }
    if (!force && state && current(state)) return;
    const setup = !force && state?.owner === session && state?.detail === workflow ? state.setup : null;
    state = {owner:session,detail:workflow,text:graphField.value,setup};
    host.replaceChildren();
    void open(state);
  }
  const controls = updateWorkflowControls;
  updateWorkflowControls = function() {controls();sync();};
  const section = adminSection;
  adminSection = function(...args) {section(...args);sync();};
  sync();
})();
