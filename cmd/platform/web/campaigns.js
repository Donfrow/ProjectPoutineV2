"use strict";
const campaignText = globalThis.PoutineUI?.translator("tools") || (s => s);

// Synthetic intake is an explicit queue-backed task type. The server resolves
// the destination and retains its version, including on an identical retry.
async function mountCampaigns(root, request, current) {
  const add = toolElement;
  const base = "/api/admin/campaigns";
  const status = add(root, "p", campaignText("Checking campaign access…"));
  status.setAttribute("role", "status");
  const editor = add(root, "div");
  let busy = false;
  let refreshActive;
  const unavailable = error => {
    editor.replaceChildren();
    status.textContent = error.status === 403
      ? campaignText("Campaign access needs routing permission and a campaign tag. Contact your administrator.")
      : error.status === 404 ? campaignText("Campaign or queue unavailable. Refresh to see available destinations.")
      : error.status === 409 ? campaignText("Check the campaign version, name, limit and external ID. Refresh before retrying.")
      : campaignText("Campaigns are unavailable. Refresh before making changes.");
  };

  async function load(selectedID = "", note = "") {
    const data = await request(base);
    if (!current()) return;
    editor.replaceChildren();
    status.textContent = note;
    const input = (label, max) => {
      const el = add(add(editor, "label", label), "input");
      el.maxLength = max;
      return el;
    };
    const select = (label, options) => {
      const el = add(add(editor, "label", label), "select");
      for (const [value, text] of options) add(el, "option", text).value = value;
      return el;
    };
    const button = (text, handler) => {
      const el = add(editor, "button", text);
      el.type = "button";
      el.addEventListener("click", async () => {
        if (!current() || busy || el.disabled) return;
        busy = true;
        refresh();
        try { await handler(); }
        catch (error) {
          if (current()) unavailable(error);
        } finally {
          busy = false;
          if (current()) refreshActive();
        }
      });
      return el;
    };
    const pick = select(campaignText("Campaign"), [["", campaignText("New campaign")], ...data.campaigns.map(c => [c.id, c.name + " " + campaignText("· version") + " " + c.revision])]);
    const name = input(campaignText("Campaign name"), 80);
    const tag = data.owner ? input(campaignText("Routing tag"), 40) : select(campaignText("Routing tag"), data.tags.map(value => [value, value]));
    const queue = select(campaignText("Destination queue"), [["", campaignText("Choose a queue")], ...data.queues.map(q => [q.id, q.name])]);
    const help = add(editor, "p");
    help.className = "hint";
    let selected, uncertain;
    const save = button(campaignText("Save campaign"), async () => {
      const changed = await request(base + "/save", {id: selected?.id || "", revision: selected?.revision || 0,
        name: name.value.trim(), tag: tag.value, queueId: queue.value});
      if (current()) await load(changed.id, campaignText("Campaign saved."));
    });
    const remove = button(campaignText("Remove campaign"), async () => {
      await request(base + "/remove", {id: selected.id, revision: selected.revision});
      if (current()) await load("", campaignText("Campaign removed. Existing receipts keep their original destinations."));
    });
    remove.className = "secondary";
    add(editor, "h3", campaignText("Synthetic intake"));
    const external = input(campaignText("External ID"), 120);
    const subject = input(campaignText("Test subject"), 200);
    const hint = add(editor, "p");
    hint.className = "hint";
    const submit = button(campaignText("Send test interaction"), async () => {
      const attempt = uncertain || {campaignId: selected.id, revision: selected.revision,
        externalId: external.value.trim(), subject: subject.value.trim()};
      try {
        const receipt = await request(base + "/intake", attempt);
        if (!current()) return;
        if (!receipt?.id || !receipt.campaignRevision || !receipt.state) throw {status:0};
        const states = new Map([["received", campaignText("Received")], ["pending", campaignText("Pending")],
          ["offered", campaignText("Offered")], ["active", campaignText("Active")], ["completed", campaignText("Completed")],
          ["wrap_up", campaignText("In wrap-up")], ["abandoned", campaignText("Abandoned")]]);
        status.textContent = campaignText("Receipt") + " " + receipt.id + " " + campaignText("· campaign version") +
          " " + receipt.campaignRevision + " · " + (states.get(receipt.state) ?? receipt.state);
        uncertain = null;
        external.value = subject.value = "";
      } catch (error) {
        if (!current()) return;
        if (!error.status || error.status >= 500) {
          uncertain = attempt;
          status.textContent = campaignText("Delivery uncertain. Retry with the same external ID and original campaign version.");
        } else if (error.status === 429) {
          status.textContent = campaignText("The intake backlog is full. Wait for capacity and retry.");
        } else throw error;
      }
    });

    function refresh() {
      const locked = busy || Boolean(uncertain);
      pick.disabled = name.disabled = queue.disabled = locked;
      tag.disabled = locked || Boolean(selected && !data.owner);
      external.disabled = subject.disabled = locked || !selected;
      const duplicate = data.campaigns.some(c => c.id !== selected?.id && c.name.toLowerCase() === name.value.trim().toLowerCase());
      const changed = !selected || name.value.trim() !== selected.name || tag.value !== selected.tag || queue.value !== selected.queueId;
      help.textContent = !data.queues.length ? campaignText("Create a queue first.") :
        !selected && !data.canCreate ? campaignText("Campaign limit reached. Select an existing campaign to edit it.") :
        !name.value.trim() ? campaignText("Enter a campaign name.") : duplicate ? campaignText("Use a different campaign name.") :
        !/^[a-z][a-z0-9_-]{0,39}$/.test(tag.value) ? campaignText("Start the tag with a lowercase letter. Use up to 40 lowercase letters, digits, underscores or hyphens.") :
        !data.queues.some(q => q.id === queue.value) ? campaignText("Choose an available queue.") : "";
      save.disabled = locked || !changed || Boolean(help.textContent);
      remove.disabled = locked || !selected || changed;
      hint.textContent = !selected || changed ? campaignText("Save or select a campaign before sending a test.") :
        !external.value.trim() || !subject.value.trim() ? campaignText("Enter a unique external ID and subject.") :
        /^(campaign|chat|sms|voice|voicemail|callback|mailbox|whatsapp|customapi):/i.test(external.value.trim()) ? campaignText("Use an external ID without a reserved channel prefix.") : "";
      submit.disabled = busy || Boolean(hint.textContent);
    }
    function choose() {
      selected = data.campaigns.find(c => c.id === pick.value);
      name.value = selected?.name || "";
      tag.value = selected?.tag || data.tags[0] || "";
      queue.value = selected?.queueId || "";
      external.value = subject.value = "";
      refresh();
    }
    pick.addEventListener("change", choose);
    for (const control of [name, tag, queue, external, subject]) control.addEventListener("input", refresh);
    pick.value = selectedID;
    refreshActive = refresh;
    choose();
  }

  try { await load(); }
  catch (error) { if (current()) unavailable(error); }
}
