// QM-1. Access and available transitions are derived by the service.
// Closing the panel drops the draft, the feedback and all pending responses.
window.qualityFeedback = (() => {
  const labels = {
    share: "Share with agent", calibrate: "Submit independent score", dispute: "Dispute evaluation",
    uphold: "Keep score", accept: "Accept dispute", withdraw: "Withdraw dispute",
    coach: "Assign coaching", acknowledge: "Acknowledge coaching", finish: "Finish coaching"
  };
  const notes = {
    dispute: "Why are you disputing this score?", uphold: "Explain why the score stands",
    accept: "Explain why the dispute is accepted", coach: "Describe what to practise",
    finish: "What did you work on?"
  };
  const history = {
    share: "Shared with agent", dispute: "Disputed", uphold: "Score upheld", accept: "Dispute accepted",
    withdraw: "Dispute withdrawn", coach: "Coaching assigned", acknowledge: "Coaching acknowledged",
    finish: "Coaching completed"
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
    const title = make("h2", mine ? "My Quality" : "Calibration and feedback");
    const status = make("p", "Checking access…", "hint");
    status.setAttribute("role", "status");
    const body = make("div", "", "stack");
    const controls = make("div", "", "actions");
    if (mine && id) controls.append(button("All my reviews", agent));
    controls.append(button("Refresh reviews", () => id ? open(id, mine) : agent()));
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
    p.status.textContent = error.status === 409 ? "This review changed. Refresh reviews to see the latest version." :
      "Could not confirm the review. Refresh reviews before trying again.";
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
          render(p, data, "Review updated.");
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
    p.status.textContent = items.length ? "Your most recent shared chat evaluations, up to 100." : "No chat evaluations shared yet.";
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
    body.replaceChildren(make("p", "Scorecard version " + view.form.number + " · Review revision " + view.revision, "hint"));
    const { evaluation, calibration } = view;
    if (evaluation) {
      body.append(make("strong", evaluation.score + "% · " + evaluation.earned + " of " + evaluation.possible + " points"));
      const answers = make("ul", "", "quality-answers");
      for (const q of view.form.questions) answers.append(make("li", q.text + " · " + (evaluation.answers[q.id] ? "Yes" : "No")));
      body.append(answers);
    }
    if (calibration) {
      body.append(make("strong", "Primary " + calibration.primary + "% · Independent " + calibration.independent + "%"));
      const changed = view.form.questions.filter(q => calibration.differences.includes(q.id));
      body.append(make("p", changed.length ? "The reviewers disagreed on " + changed.length +
        (changed.length === 1 ? " question." : " questions.") : "Both reviewers agreed on every answer."));
      for (const q of changed) body.append(make("p", q.text));
    }
    for (const step of view.history ?? []) {
      body.append(make("strong", history[step.action] + " · " + historyTime.format(new Date(step.at))));
      if (step.note) body.append(make("p", step.note));
    }
    if (view.blocked) {
      body.append(make("p", view.blocked === "capacity" ? "Finish an open coaching plan before assigning another." :
        "The handling agent and primary reviewer must both be active before the review can continue."));
    } else if (!p.mine && !calibration && !view.actions.length) {
      body.append(make("p", view.revision === 1 ? "A different Quality reviewer must score this chat before sharing." :
        "Calibration is complete. Only the two reviewers may view the comparison."));
    }
    for (const action of view.actions) {
      const form = make("form", "", "form-stack");
      let input;
      if (action === "calibrate") {
        form.append(make("p", "Score every question independently. The comparison appears after submission."));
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
        p.status.textContent = "Saving review…";
        for (const control of p.root.querySelectorAll("button,input,textarea")) control.disabled = true;
        try {
          const result = await request(p.url, cmd);
          p.saving = false;
          render(p, result, "Review saved.");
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
