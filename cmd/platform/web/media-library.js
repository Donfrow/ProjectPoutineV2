"use strict";
const mediaText = globalThis.PoutineUI?.translator("tools") || (s => s);

async function mountMediaLibrary(root, request, current) {
  const base = "/api/admin/media-library";
  const status = toolElement(root, "p", mediaText("Loading prompts…"));
  status.setAttribute("role", "status");
  const content = toolElement(root, "div");
  let busy = false;
  const button = (row, label, handler) => {
    const b = toolElement(row, "button", label);
    b.type = "button";
    b.addEventListener("click", async () => {
      if (current() && !busy && !b.disabled) await handler();
    });
    return b;
  };
  async function change(path, body) {
    if (!current() || busy) return;
    busy = true;
    content.replaceChildren();
    status.textContent = mediaText("Updating the library…");
    try {
      await request(base + path, body);
      if (current()) await load();
    } catch (error) {
      if (current()) status.textContent = error.status === 422 ? mediaText("Check the WAV format and prompt name, then refresh.") :
        error.status === 409 ? mediaText("This prompt is in use or has changed. Refresh before editing.") :
        mediaText("Update unconfirmed. Refresh to check the saved prompts.");
    } finally {
      busy = false;
    }
  }
  async function download(id) {
    busy = true;
    try {
      const result = await request(base + "/" + id);
      if (!current() || id !== result.id) return;
      const audio = Uint8Array.from(atob(result.audio), byte => byte.charCodeAt(0));
      const link = document.createElement("a");
      link.download = id + ".wav";
      link.href = URL.createObjectURL(new Blob([audio], {type:"audio/wav"}));
      try { link.click(); } finally { setTimeout(() => URL.revokeObjectURL(link.href), 1000); }
    } catch {
      if (current()) status.textContent = mediaText("Could not download the prompt. Refresh to check access.");
    } finally {
      busy = false;
    }
  }
  async function load() {
    const {assets, slots, limit} = await request(base);
    if (!current()) return;
    content.replaceChildren();
    status.textContent = assets.length + " " + mediaText("of") + " " + limit + " " + mediaText("prompt spaces used. Assignments are saved here for later call-flow integration.");
    const form = toolElement(content, "form");
    const name = toolElement(toolElement(form, "label", mediaText("Prompt name")), "input");
    name.maxLength = 200;
    name.required = true;
    const file = toolElement(toolElement(form, "label", mediaText("Mono 8 kHz µ-law WAV, up to 1 MiB")), "input");
    file.type = "file";
    file.accept = ".wav";
    const upload = toolElement(form, "button", mediaText("Upload"));
    upload.type = "submit";
    const hint = toolElement(form, "p");
    hint.setAttribute("role", "status");
    let audio, revision = 0;
    function validate() {
      const text = name.value.trim();
      const reason = assets.length >= limit ? mediaText("Remove an unused prompt to free space.") :
        !text ? mediaText("Enter a prompt name.") :
        assets.some(a => a.name === text) ? mediaText("Choose an unused prompt name.") :
        !audio ? mediaText("Select a valid WAV file.") : "";
      upload.disabled = Boolean(reason);
      hint.textContent = reason;
    }
    name.addEventListener("input", validate);
    file.addEventListener("change", async () => {
      const read = ++revision;
      const selected = file.files[0];
      audio = undefined;
      validate();
      if (!selected || selected.size < 46 || selected.size > 1048576) return;
      try {
        const bytes = new Uint8Array(await selected.arrayBuffer());
        if (read !== revision || !current() || !isPromptWave(bytes)) return;
        const chunks = [];
        for (let i=0; i<bytes.length; i+=8192) chunks.push(String.fromCharCode(...bytes.subarray(i,i+8192)));
        audio = btoa(chunks.join(""));
        validate();
      } catch {
        if (current() && read === revision) hint.textContent = mediaText("This file could not be read.");
      }
    });
    validate();
    form.addEventListener("submit", async event => {
      event.preventDefault();
      validate();
      if (!upload.disabled) await change("/upload", {name:name.value.trim(),audio});
    });
    const taken = new Set(assets.flatMap(a=>a.uses));
    const prompts = new Map([
      ["callback.ani_intro", mediaText("Caller number introduction")],
      ["callback.confirm_options", mediaText("Caller number confirmation options")],
      ["callback.enter_number", mediaText("Enter a number")],
      ["callback.entered_intro", mediaText("Entered number introduction")],
      ["callback.confirm_entered_options", mediaText("Entered number confirmation options")],
      ["callback.confirmed", mediaText("Callback confirmed")],
      ["callback.failed", mediaText("Callback failed")],
    ]);
    const slotLabel = key => prompts.get(key) ?? key;
    for (const asset of assets) {
      const row = toolElement(content, "section");
      toolElement(row, "h3", asset.name);
      toolElement(row, "p", asset.size + " " + mediaText("bytes · Revision") + " " + asset.version);
      const ref = {id:asset.id,version:asset.version};
      button(row, mediaText("Download WAV"), () => download(asset.id));
      const select = toolElement(toolElement(row,"label",mediaText("Callback prompt")),"select");
      for (const slot of slots) {
        if (taken.has(slot) && !asset.uses.includes(slot)) continue;
        const option = toolElement(select,"option",slotLabel(slot));
        option.value = slot;
        if (!select.value) select.value = slot;
      }
      const assign = button(row, mediaText("Assign"), () => change("/assign", {...ref,slot:select.value,assigned:!asset.uses.includes(select.value)}));
      function update() {
        assign.textContent = asset.uses.includes(select.value) ? mediaText("Unassign") : mediaText("Assign");
        select.disabled = assign.disabled = !select.value;
      }
      select.addEventListener("change", update);
      update();
      if (!select.value) toolElement(row,"p",mediaText("Unassign a callback prompt first."));
      const remove = button(row,mediaText("Remove"),()=>change("/remove",ref));
      remove.disabled = asset.uses.length > 0;
      if (remove.disabled) toolElement(row,"p",mediaText("Unassign before removing. Used by") + " " + asset.uses.map(slotLabel).join(", ") + ".");
    }
  }
  await load();
}

// Mirror the service's canonical codec and chunk bounds in the upload form.
function isPromptWave(bytes) {
  if (bytes.length < 46 || bytes.length > 1048576) return false;
  const header = new DataView(bytes.buffer,bytes.byteOffset,bytes.length);
  const valid = header.getUint32(0) === 0x52494646 && header.getUint32(4,true) === bytes.length-8 &&
    header.getUint32(8) === 0x57415645 && header.getUint32(12) === 0x666d7420 &&
    header.getUint16(20,true) === 7 && header.getUint16(22,true) === 1 &&
    header.getUint32(24,true) === 8000 && header.getUint32(28,true) === 8000 &&
    header.getUint16(32,true) === 1 && header.getUint16(34,true) === 8;
  const format = header.getUint32(16,true);
  if (!valid || ![16,18].includes(format) || (format===18 && header.getUint16(36,true)!==0)) return false;
  let pos = 20 + format, samples;
  if (header.getUint32(pos) === 0x66616374) {
    if (pos+20 > bytes.length || header.getUint32(pos+4,true)!==4) return false;
    samples = header.getUint32(pos+8,true);
    pos += 12;
  }
  const size = header.getUint32(pos+4,true);
  return header.getUint32(pos)===0x64617461 && size>0 && (samples===undefined || size===samples) &&
    pos+8+size+size%2===bytes.length && (size%2===0 || bytes[bytes.length-1]===0);
}
