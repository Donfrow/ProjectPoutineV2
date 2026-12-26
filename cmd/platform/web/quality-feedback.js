// QM-1. Access and available transitions are derived by the service.
// Closing the panel drops the draft, the feedback and all pending responses.
window.qualityFeedback = (() => {
  const tr = globalThis.PoutineUI?.translator("work") || (source => source);
  const labels = {
    share: tr("Share with agent"), calibrate: tr("Submit independent score"), dispute: tr("Dispute evaluation"),
    uphold: tr("Keep score"), accept: tr("Accept dispute"), withdraw: tr("Withdraw dispute"),
    coach: tr("Assign coaching"), acknowledge: tr("Acknowledge coaching"), finish: tr("Finish coaching")
  };
  const notes = {
    dispute: tr("Why are you disputing this score?"), uphold: tr("Explain why the score stands"),
    accept: tr("Explain why the dispute is accepted"), coach: tr("Describe what to practise"),
    finish: tr("What did you work on?")
  };
  const history = {
    share: tr("Shared with agent"), dispute: tr("Disputed"), uphold: tr("Score upheld"), accept: tr("Dispute accepted"),
    withdraw: tr("Dispute withdrawn"), coach: tr("Coaching assigned"), acknowledge: tr("Coaching acknowledged"),
    finish: tr("Coaching completed")
  };
  let panel;
  const make = (tag, text = "", style = "") => {
    const el = document.createElement(tag);
    el.textContent = text;
    el.className = style;
    return el;
  };
  const button = (label, action) => {
    const el = make("button", label, "secondary");
    el.type = "button";
    el.addEventListener("click", action);
    return el;
  };

  function clear() {
    if (!panel) return;
    clearTimeout(panel.timer);
    panel.root.hidden = true;
    panel.root.replaceChildren();
    panel = null;
  }

  function current(p) {
    return p === panel && session === p.account && !document.hidden &&
      (p.mine || quality?.evidence?.interactionId === p.id);
  }

  function begin(mine, id) {
    clear();
    if (document.hidden || session?.role !== (mine ? "agent" : "quality")) return;
    const root = find(mine ? "agent-quality" : "quality-feedback");
    const title = make("h2", mine ? tr("My Quality") : tr("Calibration and feedback"));
    const status = make("p", tr("Checking access…"), "hint");
    status.setAttribute("role", "status");
    const body = make("div", "", "stack");
    const controls = make("div", "", "actions");
    if (mine && id) controls.append(button(tr("All my reviews"), agent));
    controls.append(button(tr("Refresh reviews"), () => id ? open(id, mine) : agent()));
    root.replaceChildren(title, status, controls, body);
    root.hidden = false;
    panel = { root, status, controls, body, mine, id, account: session };
    return panel;
  }

  function fail(p, error) {
    if (!current(p)) return;
    if (error.status === 401) return welcome(true);
    if (error.status === 403 || error.status === 404) {
      if (!p.mine) clearQualityEvidence();
      return clear();
    }
    p.body.replaceChildren();
    p.status.textContent = error.status === 409 ? tr("This review changed. Refresh reviews to see the latest version.") :
      tr("Could not confirm the review. Refresh reviews before trying again.");
  }

  // Remove actions promptly after a change in permission, assignment or state.
  // Keep drafts intact while the same revision and permission remain valid.
  function monitor(p) {
    clearTimeout(p.timer);
    p.timer = setTimeout(async () => {
      if (!current(p) || p.saving) return;
      const generation = p.view;
      try {
        const data = await request(p.url, undefined, undefined, 4000);
        if (!current(p) || p.saving || p.view !== generation) return;
        if (p.id && JSON.stringify(data) !== JSON.stringify(generation)) {
          render(p, data, tr("Review updated."));
        } else if (!p.id && JSON.stringify(data) !== JSON.stringify(generation)) {
          list(p, data);
        } else monitor(p);
      } catch (error) {
        if (!p.saving && p.view === generation) fail(p, error);
      }
    }, 10000);
  }

  function list(p, data) {
    if (!current(p)) return;
    p.view = data;
    const items = data.items;
    p.status.textContent = items.length ? tr("Your most recent shared chat evaluations, up to 100.") : tr("No chat evaluations shared yet.");
    p.body.replaceChildren(...items.map(item => button(historyTime.format(new Date(item.sharedAt)) +
      " · " + history[item.status] + " · " + item.interactionId.slice(-8), () => open(item.interactionId, true))));
    monitor(p);
  }

  async function agent() {
    const p = begin(true);
    if (!p) return;
    p.url = "/api/agent/quality";
    try { list(p, await request(p.url)); } catch (error) { fail(p, error); }
  }

  async function open(id, mine) {
    const p = begin(mine, id);
    if (!p) return;
    const key = encodeURIComponent(id);
    p.url = mine ? "/api/agent/quality/" + key : "/api/quality/evidence/" + key + "/feedback";
    try { render(p, await request(p.url)); } catch (error) { fail(p, error); }
  }

  function render(p, view, message = "") {
    if (!current(p)) return;
    if (view?.interactionId !== p.id || !Number.isInteger(view.revision)) return clear();
    p.view = view;
    p.status.textContent = message;
    const body = p.body;
    body.replaceChildren(make("p", tr("Scorecard version ") + view.form.number + tr(" · Review revision ") + view.revision, "hint"));
    const { evaluation, calibration } = view;
    if (evaluation) {
      body.append(make("strong", evaluation.score + "% · " + evaluation.earned + tr(" of ") + evaluation.possible + tr(" points")));
      const answers = make("ul", "", "quality-answers");
      for (const q of view.form.questions) answers.append(make("li", q.text + " · " + (evaluation.answers[q.id] ? tr("Yes") : tr("No"))));
      body.append(answers);
    }
    if (calibration) {
      body.append(make("strong", tr("Primary ") + calibration.primary + tr("% · Independent ") + calibration.independent + "%"));
      const changed = view.form.questions.filter(q => calibration.differences.includes(q.id));
      body.append(make("p", changed.length ? tr("The reviewers disagreed on ") + changed.length +
        (changed.length === 1 ? tr(" question.") : tr(" questions.")) : tr("Both reviewers agreed on every answer.")));
      for (const q of changed) body.append(make("p", q.text));
    }
    for (const step of view.history ?? []) {
      body.append(make("strong", history[step.action] + " · " + historyTime.format(new Date(step.at))));
      if (step.note) body.append(make("p", step.note));
    }
    if (view.blocked) {
      body.append(make("p", view.blocked === "capacity" ? tr("Finish an open coaching plan before assigning another.") :
        tr("The handling agent and primary reviewer must both be active before the review can continue.")));
    } else if (!p.mine && !calibration && !view.actions.length) {
      body.append(make("p", view.revision === 1 ? tr("A different Quality reviewer must score this chat before sharing.") :
        tr("Calibration is complete. Only the two reviewers may view the comparison.")));
    }
    for (const action of view.actions) {
      const form = make("form", "", "form-stack");
      let input;
      if (action === "calibrate") {
        form.append(make("p", tr("Score every question independently. The comparison appears after submission.")));
        for (const q of view.form.questions) form.append(gradeQuestion(q));
      }
      if (notes[action]) {
        const label = make("label", notes[action]);
        input = make("textarea");
        input.rows = 3;
        input.maxLength = view.noteLimit;
        input.required = true;
        label.append(input);
        form.append(label);
      }
      const send = make("button", labels[action], "primary");
      send.type = "submit";
      form.append(send);
      const ready = () => {
        send.disabled = Boolean(p.saving || (input && !input.value.trim()) || !form.checkValidity());
      };
      form.addEventListener("input", ready);
      form.addEventListener("submit", async event => {
        event.preventDefault();
        if (!current(p) || p.view !== view || send.disabled || p.saving) return;
        const cmd = { action, expectedRevision: view.revision };
        if (input) cmd.note = input.value.trim();
        if (action === "calibrate") cmd.answers = Object.fromEntries([...new FormData(form)].map(([k, v]) => [k, v === "yes"]));
        p.saving = true;
        clearTimeout(p.timer);
        p.status.textContent = tr("Saving review…");
        for (const control of p.root.querySelectorAll("button,input,textarea")) control.disabled = true;
        try {
          const result = await request(p.url, cmd);
          p.saving = false;
          render(p, result, tr("Review saved."));
        } catch (error) {
          p.saving = false;
          fail(p, error);
        } finally {
          if (current(p)) for (const control of p.controls.children) control.disabled = false;
        }
      });
      body.append(form);
      ready();
    }
    monitor(p);
  }

  window.addEventListener("pagehide", clear);
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) {
      if (session?.role === "quality") clearQualityEvidence();
      clear();
    } else if (session?.role === "agent") void agent();
  });
  return { clear, agent, review: id => open(id, false) };
})();
