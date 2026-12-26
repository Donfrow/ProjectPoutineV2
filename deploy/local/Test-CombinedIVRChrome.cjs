"use strict";
// WF-1/4, CB-1. Exercise the shipping editor with synthetic responses only.
// Test-CallbackNext.cjs --telephony checks admission and settlement separately.
const fs = require("node:fs");
const path = require("node:path");
const {execFileSync} = require("node:child_process");
const {pathToFileURL} = require("node:url");

function exercise() {
  const queue = "00000000-0000-4000-8000-000000000001";
  const other = "00000000-0000-4000-8000-000000000002";
  const root = "/api/admin/workflows";
  const detail = {id:"local", name:"Incoming", channel:"voice", role:"standard", head:0, active:0};
  const route = root + "/" + detail.id;
  const errors = [];
  const field = id => document.getElementById(id);
  const findOne = selector => document.querySelector(selector);
  const settle = () => new Promise(resolve => setTimeout(resolve, 60));
  const check = (ok, message) => { if (!ok) throw Error(message); };
  const change = (control, value) => {
    control.focus();
    check(document.activeElement === control && !control.disabled, "Inactive selector " + value);
    control.value = value;
    check(control.value === value, "Missing option " + value);
    control.dispatchEvent(new Event("change", {bubbles:true}));
  };
  const click = button => {
    check(button && !button.disabled, "Inactive button " + button?.textContent);
    button.focus();
    check(document.activeElement === button, "Focus " + button.textContent);
    button.click();
  };
  addEventListener("error", event => errors.push(event.message));
  addEventListener("unhandledrejection", event => errors.push(event.reason?.message));
  window.fetch = async (url, request={}) => {
    try {
      const input = request.body && JSON.parse(request.body);
      if (url === "/api/session") return Response.json({role:"admin", displayName:"Fixture", tenantName:"Local"});
      if (url === "/api/admin") return Response.json({queues:[{id:queue,name:"Support"},{id:other,name:"Other"}]});
      if (url === "/api/admin/setup") return Response.json({Catalog:{Resources:[]}});
      if (url === root + "/catalog") return Response.json({contexts:["voice/standard"], nodes:[], basicTreatment:[]});
      if (url === root && !input) return Response.json({workflows:[]});
      if (url === route + "/runs" && !input) return Response.json({runs:[]});
      if (url === root || url === route + "/save") {
        check(input.graph.channel === "voice" && input.graph.role === "standard", "Draft type");
        if (url === root) check(!detail.head && input.name === detail.name, "Create");
        else check(input.expectedHead === detail.head, "Stale save");
        input.graph.revision = "r" + (++detail.head);
        detail.revision = {number:detail.head, graphText:JSON.stringify(input.graph)};
        return Response.json(detail);
      }
      if (url === route + "/publish-voice") {
        check(detail.head === 3 && input.expectedHead === detail.head && input.expectedActive === 0 &&
          !input.bookedCallbacks && !detail.active, "Incorrect voice publication");
        const nodes = JSON.parse(detail.revision.graphText).nodes;
        const targets = nodes.filter(n => ["enqueue","voicemail","callback"].includes(n.kind));
        check(targets.length === 3 && targets.every(n => n.config.queueId === queue), "Wrong publication queue");
        detail.active = detail.head;
        return Response.json(detail);
      }
      throw Error("Unexpected request " + url);
    } catch (error) {
      errors.push(error.message);
      throw error;
    }
  };
  addEventListener("load", async () => {
    try {
      await settle();
      click(findOne('[data-section="workflows"]'));
      await settle();
      const form = field("create-workflow");
      form.elements.name.value = detail.name;
      form.elements.context.value = "voice/standard";
      form.requestSubmit();
      await settle();
      const template = findOne('select[aria-label="Flow template"]');
      check(template?.querySelector('[value="combined"]')?.textContent === "Queue, callback or voicemail", "Combined option");
      change(template, "combined");
      const publish = field("workflow-publish-voice");
      check(publish.disabled, "Dirty publication");
      check(findOne(".vf-note").textContent.includes("without dialing or agent delivery"), "Missing local delivery limitation");
      check(document.querySelectorAll(".vf-pick").length === 8, "Canvas steps");
      click(findOne(".vf-primary"));
      const simulate = (actions, outcome) => {
        for (const label of actions) {
          const button = [...document.querySelectorAll(".vf-sim-stage button")].find(b => b.textContent.startsWith(label));
          check(button, "Missing simulation choice " + label);
          click(button);
        }
        const result = findOne(".vf-sim-result")?.textContent;
        check(result?.startsWith(outcome) && result.endsWith("Support"), "Simulation " + actions + " got " + result);
        click(findOne(".vf-sim-stage button"));
      };
      simulate(["Press 1"], "Queue");
      simulate(["Press 2","Press 1","Press 1","Request accepted"], "Callback");
      simulate(["Press 2","Press 1","Press 1","Request failed"], "Queue");
      simulate(["Press 2","Press 1","No input"], "Queue");
      simulate(["Press 2","Invalid key"], "Queue");
      simulate(["Press 2","Press 2","Continue"], "Voicemail");
      click([...document.querySelectorAll(".vf-sim-actions button")].find(b => b.textContent === "Back to editor"));
      // Check publication against a saved invalid draft, where the generic
      // unsaved-changes restriction can no longer mask missing validation.
      const changeMail = async id => {
        click(findOne('.vf-pick[aria-label^="Voicemail"]'));
        change(findOne(".vf-side select"), id);
        click(findOne(".vf-save"));
        await settle();
      };
      await changeMail(other);
      check(detail.head === 2 && publish.disabled && findOne(".vf-note").textContent.includes("same available queue"),
        "Mismatched queue must block publication");
      await changeMail(queue);
      check(detail.head === 3 && field("workflow-publish").disabled && !publish.disabled, "Repaired draft");
      click(publish);
      await settle();
      check(detail.active === 3 && field("workflow-revisions").textContent.includes("Published revision 3"), "Publication");
      check(publish.disabled && field("workflow-run-form").querySelector("button[type=submit]").disabled, "Synthetic execution");
      check(document.documentElement.scrollWidth <= innerWidth, "Overflow " + document.documentElement.scrollWidth);
    } catch (error) {
      errors.push(error.message);
    }
    parent.document.body.dataset.ivr = errors.length ? errors.join(", ") : "passed";
  });
}

const root = path.resolve(__dirname, "../..");
const cache = path.join(root, ".cache");
const read = (area, file) => fs.readFileSync(path.join(root, "cmd", area, file), "utf8");
const web = "platform/web", admin = "tenantportal/admin";
const scripts = [read(web, "core-tools.js"), read(web, "app.js"),
  ...["canvas","inspector","simulator","combined","ivr"].map(n => read(admin, n+".js"))];
const styles = [read(web, "app.css"), ...["canvas","inspector","simulator","ivr"].map(n => read(admin, n+".css"))];
const html = read(web, "index.html").replace(/<script src="[^"]+" defer><\/script>/g, "")
  .replace('<link rel="stylesheet" href="/assets/app.css">', () =>
    '<meta http-equiv="Content-Security-Policy" content="default-src \'none\'; script-src \'unsafe-inline\'; style-src \'unsafe-inline\'">' +
    "<style>" + styles.join("\n") + "</style>")
  .replace("</body>", () => "<script>(" + exercise + ")()</script>" +
    scripts.map(script => "<script>" + script + "</script>").join("") + "</body>");
if (!html.includes("default-src 'none'") || /<script\s+src=|<link\s+rel="stylesheet"/.test(html)) throw Error("Expected offline editor");
fs.mkdirSync(cache, {recursive:true});
const dir = fs.mkdtempSync(path.join(cache, "combined-ivr-"));
try {
  const file = path.join(dir, "test.html");
  fs.writeFileSync(file, '<meta charset="utf-8"><body><iframe width="390" height="844" srcdoc="' +
    html.replaceAll("&","&amp;").replaceAll('"',"&quot;") + '"></iframe></body>');
  const chrome = process.env.CHROME_BIN || (process.platform === "win32" ? "C:/Program Files/Google/Chrome/Application/chrome.exe" : "google-chrome");
  const out = execFileSync(chrome, ["--headless=new", "--disable-gpu", "--disable-background-networking", "--disable-sync", "--no-first-run",
    "--host-resolver-rules=MAP * ~NOTFOUND", "--disable-extensions", "--disable-component-update", "--no-proxy-server",
    "--user-data-dir="+path.join(dir, "profile"), "--virtual-time-budget=2400", "--dump-dom", pathToFileURL(file).href],
  {windowsHide:true, encoding:"utf8", timeout:20000, maxBuffer:4<<20});
  const status = out.match(/<body[^>]*>/)?.[0] || "";
  if (!status.includes('data-ivr="passed"')) throw Error("Combined IVR check failed " + status);
  console.log("Passed synthetic Admin Chrome at 390px, six IVR paths, queue mismatch denial, repair, focus and voice publication.");
} finally {
  fs.rmSync(dir, {recursive:true, force:true, maxRetries:8, retryDelay:200});
}
