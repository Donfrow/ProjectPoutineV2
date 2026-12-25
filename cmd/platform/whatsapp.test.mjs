import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const code = readFileSync(new URL("./web/whatsapp.js", import.meta.url), "utf8");
class Element {
  children = [];
  value = "";
  attrs = {};
  events = {};
  setAttribute(key, value) { this.attrs[key] = value; }
  append(...children) {
    for (const child of children) child.parent = this;
    this.children.push(...children);
  }
  replaceChildren(...children) { this.children = []; this.append(...children); }
  addEventListener(event, fn) { this.events[event] = fn; }
  remove() { this.parent.children = this.parent.children.filter(e => e !== this); }
}
const settled = () => new Promise(resolve => setImmediate(resolve));
const available = { revision: "2", reason: "", replies: [], canReply: true };

function harness(request) {
  const work = { id: "task", revision: 2, state: "active" };
  const mail = { account: {}, channel: "whatsapp", id: work.id, url: "/api/agent/connectors/whatsapp/task" };
  const root = new Element(), hint = new Element();
  const app = { window: {}, request, agentFresh: true, session: mail.account, agentEmail: mail,
    agentSnapshot: { work }, document: { createElement: () => new Element(), hidden: false },
    find: id => id === "agent-email" ? root : hint, crypto: { randomUUID: () => "unique" } };
  vm.runInNewContext(code, app);
  const panel = app.window.whatsAppPanel;
  const refresh = () => panel.refresh(work);
  const parts = () => {
    const [list, status, form] = root.children[0].children;
    const [label, button] = form.children;
    const text = label.children[0];
    return { list, status, form, button, text,
      type(value) { text.value = value; text.events.input(); },
      submit() { form.events.submit({ preventDefault() {} }); } };
  };
  return { app, work, panel, root, parts, refresh };
}

test("reply prerequisites disable form controls and enforce direct submission guards", async () => {
  for (const reason of ["receive-only", "stopped", "expired", "unconfirmed", "capacity", "throttled"]) {
    let writes = 0;
    const h = harness(async (_, body) => {
      if (body) writes++;
      return { ...available, canReply: false, reason };
    });
    await h.refresh();
    const p = h.parts();
    p.type("test");
    p.submit();
    assert.ok(p.status.textContent && p.button.disabled && p.text.disabled);
    assert.equal(writes, 0);
  }
});

test("lost ack recovered by read or manual same-intent retry, no blind sends", async () => {
  const posts = [];
  const h = harness(async (url, body) => {
    assert.equal(url, "/api/agent/connectors/whatsapp/task/replies");
    if (!body) return available;
    posts.push(JSON.parse(JSON.stringify(body)));
    if (posts.length === 1) throw new Error("interrupted");
    return { ...available, replies: [{ ...body, status: "delivered" }] };
  });
  await h.refresh();
  const p = h.parts();
  assert.ok(p.button.disabled);
  p.type("<img>");
  p.submit();
  p.submit();
  await settled();
  assert.equal(posts.length, 1);
  assert.ok(p.button.disabled);
  await h.refresh();
  assert.equal(posts.length, 1);
  assert.ok(p.text.readOnly && !p.button.disabled);
  p.submit();
  await settled();
  assert.deepEqual(posts, Array(2).fill({ requestId: "unique", revision: 2, text: "<img>" }));
  assert.equal(p.list.children[0].textContent, "Delivered · <img>");
  assert.equal(p.text.value, "");
});

test("stale work, hidden pages and revoked sessions cannot send or show stale text", async () => {
  let writes = 0;
  const h = harness(async (_, body) => { if (body) writes++; return available; });
  await h.refresh();
  const p = h.parts();
  p.type("private");
  h.app.document.hidden = true;
  p.submit();
  h.app.document.hidden = false;
  h.work.revision++;
  p.submit();
  h.work.revision--;
  h.app.session = {};
  p.submit();
  await h.refresh();
  assert.equal(writes, 0);
  assert.equal(h.root.children.length, 0);
  assert.equal(p.text.value, "");
});

test("status response after close cannot populate another session", async () => {
  let finish;
  const h = harness(() => new Promise(resolve => { finish = resolve; }));
  const refresh = h.refresh();
  h.panel.clear();
  finish({ ...available, replies: [{ requestId: "old", status: "read", text: "private" }] });
  await refresh;
  assert.equal(h.root.children.length, 0);
});
