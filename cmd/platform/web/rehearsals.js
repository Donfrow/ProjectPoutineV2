"use strict";
const rehearsalText = globalThis.PoutineUI?.translator("tools") || (s => s);

async function mountRehearsals(root, request, current) {
  const el = toolElement;
  el(root, "p", rehearsalText("Review a published voice workflow with a saved schedule and WAV prompt. Rehearsals do not place calls or submit work."));
  const status = el(root, "p");
  status.setAttribute("role", "status");
  const view = el(root, "fieldset");
  let busy = false;
  const url = id => "/api/admin/workflows/" + encodeURIComponent(id) + "/rehearsals";
  const button = (parent, label, handler) => {
    const node = el(parent, "button", label);
    node.type = "button";
    node.addEventListener("click", () => {
      if (current() && !busy && !node.disabled) return handler();
    });
    return node;
  };
  async function load(action, recovery) {
    if (busy || !current()) return;
    busy = view.disabled = true;
    status.textContent = rehearsalText("Loading rehearsal…");
    try {
      await action();
    } catch (error) {
      if (!current()) return;
      view.replaceChildren();
      if (error.status === 409 || error.status === 404) {
        status.textContent = rehearsalText("A revision, prompt or schedule changed. Reload the saved rehearsal or choose current inputs.");
      } else if (error.status === 422) {
        status.textContent = rehearsalText("Check the published workflow, input versions and time offset.");
      } else {
        status.textContent = rehearsalText("The result could not be confirmed. Retry to recover the same request.");
        button(view, rehearsalText("Retry"), () => load(action, recovery));
      }
      if (recovery) button(view, rehearsalText("Reload saved run"), () => open(recovery));
      button(view, rehearsalText("Back to rehearsals"), () => load(library));
    } finally {
      busy = view.disabled = false;
    }
  }

  const open = (path, payload) => load(async () => {
    const run = await request(path, payload);
    if (!current()) return;
    render(run);
  }, path.endsWith("/advance") ? path.slice(0, -8) : null);

  async function library() {
    const info = await request("/api/admin/rehearsals");
    // Saved runs remain available when either source service is offline.
    const [hours, media] = await Promise.all([
      request("/api/admin/schedules").catch(() => null),
      request("/api/admin/media-library").catch(() => null),
    ]);
    if (!current()) return;
    view.replaceChildren();
    status.textContent = "";
    button(view, rehearsalText("Reload rehearsals"), () => load(library));
    if (info.saved.length) {
      const list = el(view, "ul");
      for (const item of info.saved) {
        const path = url(item.workflowId) + "/" + encodeURIComponent(item.requestId);
        button(el(list, "li"), rehearsalText("Open ") + item.name + " " + rehearsalText("· revision") + " " + item.revision + " · " + item.requestId, () => open(path));
      }
    }
    const schedules = hours?.schedules || [], prompts = media?.assets || [];
    const prerequisite = info.full ? rehearsalText("This tenant has reached the 100 rehearsal limit. Saved runs remain available.") :
      !info.workflows.length ? rehearsalText("Publish a standard voice workflow with one Schedule, one Audio cue and only Menu, Enqueue or Disconnect steps after Start.") :
      !hours || !media ? rehearsalText("Restore Schedule and Media Library access before starting a new run.") :
      !schedules.length ? rehearsalText("Save a schedule before starting.") :
      !prompts.length ? rehearsalText("Upload a WAV prompt before starting.") : "";
    if (prerequisite) {
      status.textContent = prerequisite;
      return;
    }
    const choose = (label, items) => {
      const select = el(el(view, "label", label), "select");
      el(select, "option", rehearsalText("Choose…")).value = "";
      for (const item of items) {
        el(select, "option", item.name + " " + rehearsalText("· revision") + " " + (item.revision || item.version)).value = item.workflowId || item.id;
      }
      select.addEventListener("change", validate);
      return () => items.find(item => (item.workflowId || item.id) === select.value);
    };
    const flow = choose(rehearsalText("Published voice workflow"), info.workflows);
    const calendar = choose(rehearsalText("Rehearsal schedule"), schedules);
    const prompt = choose(rehearsalText("Rehearsal prompt"), prompts);
    const instant = el(el(view, "label", rehearsalText("Test instant with UTC offset")), "input");
    instant.value = new Date().toISOString();
    instant.addEventListener("input", validate);
    const start = button(view, rehearsalText("Start rehearsal"), () => {
      const selected = flow(), schedule = calendar(), cue = prompt();
      const input = {
        requestId: crypto.randomUUID(), expectedActive: selected.revision,
        scheduleId: schedule.id, scheduleVersion: schedule.version, promptId: cue.id,
        promptVersion: cue.version, at: instant.value.trim(),
      };
      return open(url(selected.workflowId), input);
    });
    function validate() {
      const at = instant.value.trim();
      const valid = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(?:Z|[+-]\d\d:\d\d)$/.test(at) &&
        !at.endsWith("-00:00") && Number.isFinite(Date.parse(at));
      status.textContent = !flow() || !calendar() || !prompt() ? rehearsalText("Choose a workflow, schedule and prompt.") :
        !valid ? rehearsalText("Enter a timestamp such as 2026-11-01T05:15:00Z.") : "";
      start.disabled = Boolean(status.textContent);
    }
    validate();
  }

  function render(run) {
    const path = url(run.workflowId) + "/" + encodeURIComponent(run.requestId);
    view.replaceChildren();
    el(view, "p", rehearsalText("Workflow revision") + " " + run.expectedActive + " " + rehearsalText("· Schedule version") + " " + run.scheduleVersion +
      " " + rehearsalText("· Prompt version") + " " + run.promptVersion);
    const reasons = new Map([["weekly", rehearsalText("Weekly hours")], ["holiday", rehearsalText("Holiday")],
      ["event", rehearsalText("Event")], ["override", rehearsalText("Expiring override")]]);
    el(view, "p", run.decision.local + " · " + (run.decision.open ? rehearsalText("Open") : rehearsalText("Closed")) +
      " · " + (reasons.get(run.decision.reason) ?? run.decision.reason));
    const list = el(view, "ol");
    const steps = new Map([["start", rehearsalText("Start")], ["schedule", rehearsalText("Schedule")],
      ["audio", rehearsalText("Audio")], ["menu", rehearsalText("Menu")], ["enqueue", rehearsalText("Enqueue")],
      ["disconnect", rehearsalText("Disconnect")]]);
    const exits = new Map([["open", rehearsalText("Open")], ["closed", rehearsalText("Closed")],
      ["chosen", rehearsalText("Digit 1")], ["alternative", rehearsalText("Digit 2")],
      ["no_input", rehearsalText("No input")], ["invalid", rehearsalText("Invalid digit")],
      ["reviewed", rehearsalText("Reviewed")], ["next", rehearsalText("Next")]]);
    for (const visit of run.trace) {
      el(list, "li", visit.nodeId + " · " + (steps.get(visit.kind) ?? visit.kind) +
        (visit.exit ? " · " + (exits.get(visit.exit) ?? visit.exit) : ""));
    }
    const advance = outcome => open(path + "/advance", {
      nodeId: run.nodeId, sequence: run.sequence, outcome,
      ...(outcome === "reviewed" ? { promptDigest: run.promptDigest } : {}),
    });
    if (run.status === "prompt_review") {
      status.textContent = rehearsalText("Download the saved WAV and review it before continuing.");
      button(view, rehearsalText("Download saved WAV"), () => load(async () => {
        const cue = await request(path + "/prompt");
        const bytes = Uint8Array.from(atob(cue.audio), byte => byte.charCodeAt(0));
        const digest = await crypto.subtle.digest("SHA-256", bytes);
        const hex = Array.from(new Uint8Array(digest), n => n.toString(16).padStart(2, "0")).join("");
        if (hex !== cue.sha256 || hex !== run.promptDigest) throw new Error(rehearsalText("Prompt changed"));
        if (!current()) return;
        const link = document.createElement("a");
        link.href = URL.createObjectURL(new Blob([bytes], { type: "audio/wav" }));
        link.download = run.promptId + ".wav";
        try { link.click(); } finally { setTimeout(() => URL.revokeObjectURL(link.href), 1000); }
        confirm.disabled = false;
        status.textContent = rehearsalText("Review the downloaded WAV, then mark the cue reviewed.");
      }, path));
      const confirm = button(view, rehearsalText("Mark cue reviewed"), () => advance("reviewed"));
      confirm.disabled = true;
    } else if (run.status === "menu_choice") {
      status.textContent = rehearsalText("Choose a simulated menu result.");
      const labels = { chosen: rehearsalText("Digit 1"), alternative: rehearsalText("Digit 2"), no_input: rehearsalText("No input"), invalid: rehearsalText("Invalid digit") };
      for (const choice of run.choices) {
        if (Object.hasOwn(labels, choice)) button(view, labels[choice], () => advance(choice));
      }
    } else {
      status.textContent = run.status === "enqueue_planned" ? rehearsalText("Rehearsal ended with a plan for queue") + " " + run.queueId + "." : rehearsalText("Rehearsal completed.");
    }
    button(view, rehearsalText("Reload saved run"), () => open(path));
    button(view, rehearsalText("Back to rehearsals"), () => load(library));
  }
  await load(library);
}
