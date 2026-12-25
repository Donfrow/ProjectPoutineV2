"use strict";
// CAP-1/2. Exercise both signed-in views against synthetic responses only.
// The Docker routing suites independently verify session and admission rules.
const fs = require("node:fs");
const path = require("node:path");
const {pathToFileURL} = require("node:url");
const {execFileSync} = require("node:child_process");
const web = path.resolve(__dirname, "../../cmd/platform/web");
const cache = path.resolve(__dirname, "../../.cache");

function exercise(role) {
  const keys = ["chat", "sms", "email", "whatsapp", "customapi", "synthetic"];
  const limits = Object.fromEntries(keys.map(k => [k, {ready:false, max:2}]));
  const member = {agentId:"agent", skills:[], slotEnabled:true, reserveAgent:false, dispatchPriority:1,
    digitalMax:3, capacityRevision:7, channelLimits:limits};
  const policy = {revision:2, requiredSkill:"", members:[member], overflowSeconds:0, offeredSeconds:{agent:5}};
  const work = {id:"active", revision:1, state:"offered", subject:"Fixture", offerExpiresAt:new Date(Date.now()+30000)};
  const counts = Object.fromEntries(keys.map(k => [k, k === "synthetic" ? 1 : 0]));
  const by = id => document.getElementById(id);
  const check = (result, step) => { if (!result) throw Error(step); };
  const settle = () => new Promise(resolve => setTimeout(resolve, 80));
  let saved;
  window.fetch = async (url, request) => {
    if (url === "/api/session") return Response.json({role, displayName:"Fixture", tenantName:"Local"});
    if (url === "/api/admin") return Response.json({agents:[{id:"agent",displayName:"Amy",email:"amy@example.test"}],
      queues:[{id:"queue",name:"Support"}], interactions:[]});
    if (url === "/api/admin/history") return Response.json({events:[]});
    if (url === "/api/admin/services") return Response.json({priority:true});
    if (url === "/api/admin/priority/queue") {
      if (request.method === "POST") {
        saved = JSON.parse(request.body);
        return Response.json({}, {status:409});
      }
      return Response.json(policy);
    }
    if (url === "/api/agent") return Response.json({available:true, work, assignments:[{work}], digitalMax:3,
      channelLimits:limits, channelOccupied:counts});
    if (url === "/api/logout") return Response.json({});
    return Response.json({}, {status:404});
  };
  window.addEventListener("load", async () => {
    try {
      await settle();
      if (role === "admin") {
        document.querySelector('[data-section="history"]').click();
        await settle();
        const tools = by("core-tools");
        const memberPicker = tools.querySelector(".routing-editor select");
        memberPicker.value = "agent";
        memberPicker.dispatchEvent(new Event("change"));
        const rows = tools.querySelectorAll("fieldset");
        const [reload, save, cancel] = tools.querySelectorAll("button");
        check(rows.length === 6 && !save.disabled, "channel controls");
        const chat = rows[0].querySelector("input");
        const max = rows[0].querySelector("select");
        chat.focus();
        check(document.activeElement === chat && chat.labels.length && max.labels.length, "labeled controls");
        check([...rows].every(row => row.scrollWidth <= row.clientWidth+1), "channel layout");
        chat.click();
        max.value = "1";
        max.dispatchEvent(new Event("input"));
        check(rows[0].dataset.changed === "true" && !save.disabled, "staged edit");
        check([save, cancel].every(button => {
          const rect = button.getBoundingClientRect();
          return rect.top >= 0 && rect.bottom <= innerHeight;
        }), "sticky actions");
        check(document.documentElement.scrollWidth <= innerWidth, "admin page width");
        save.click();
        await settle();
        check(saved.member.channelLimits.chat.ready && saved.member.channelLimits.chat.max === 1 &&
          Object.keys(saved.member.channelLimits).length === 6 && saved.member.capacityRevision === 7, "versioned edit");
        check(tools.innerText.includes("Settings or offers changed"), "conflict message");
        check(document.activeElement === reload, "reload focus");
        reload.click();
        await settle();
        check(tools.querySelector(".routing-editor select").value === "", "fresh policy");
      } else {
        // The two views share a Chrome window. Finish Admin keyboard checks
        // before the Agent sign-out moves focus to the welcome page.
        while (!parent.document.body.dataset.admin) await settle();
        const next = by("assignment-next");
        check(next.disabled && !next.hidden && by("capacity-note").innerText.includes("paused"), "paused channels");
        check(by("capacity-counts").innerText.includes("Synthetic · 1 of 2 · Paused"), "occupied channels");
        check(!document.querySelector('[data-action="accept"]').disabled, "offer retained");
        limits.chat.ready = true;
        by("agent-refresh").click();
        await settle();
        check(!next.disabled && by("capacity-counts").innerText.includes("Chat · 0 of 2 · Ready"), "resume");
        check(document.documentElement.scrollWidth <= innerWidth, "agent page width");
        by("signout").click();
        await settle();
        check(by("agent-capacity").hidden && !by("capacity-counts").childElementCount, "sign-out");
      }
      parent.document.body.dataset[role] = "passed";
    } catch (error) {
      parent.document.body.dataset[role] = error.message;
    }
  });
}

fs.mkdirSync(cache, {recursive:true});
const dir = fs.mkdtempSync(path.join(cache, "c10-capacity-"));
try {
  const read = name => fs.readFileSync(path.join(web, name), "utf8");
  const scripts = ["core-tools.js", "priority.js", "app.js"].map(name => "<script>" + read(name) + "</script>").join("");
  const frames = ["admin", "agent"].map(role => {
    const html = read("index.html").replace(/<script src="[^"]+" defer><\/script>/g, "")
      .replace('<link rel="stylesheet" href="/assets/app.css">', () =>
        '<meta http-equiv="Content-Security-Policy" content="default-src \'none\'; script-src \'unsafe-inline\'; style-src \'unsafe-inline\'">' +
        "<style>" + read("app.css") + "</style>")
      .replace("</body>", () => "<script>(" + exercise + ")('" + role + "')</script>" + scripts + "</body>");
    return '<iframe width="390" height="844" srcdoc="' + html.replaceAll("&", "&amp;").replaceAll('"', "&quot;") + '"></iframe>';
  });
  const file = path.join(dir, "test.html");
  fs.writeFileSync(file, "<body>" + frames.join("") + "</body>");
  const chrome = process.env.CHROME_BIN || (process.platform === "win32" ? "C:/Program Files/Google/Chrome/Application/chrome.exe" : "google-chrome");
  const out = execFileSync(chrome, ["--headless=new", "--disable-gpu", "--disable-background-networking", "--disable-sync", "--no-first-run",
    "--host-resolver-rules=MAP * ~NOTFOUND", "--disable-extensions", "--disable-component-update", "--no-proxy-server",
    "--user-data-dir="+path.join(dir,"profile"), "--virtual-time-budget=1500", "--dump-dom", pathToFileURL(file).href],
  {windowsHide:true, encoding:"utf8", timeout:20000, maxBuffer:4<<20});
  const status = out.match(/<body[^>]*>/)?.[0] ?? "";
  if (!status.includes('data-admin="passed"') || !status.includes('data-agent="passed"')) throw Error("Channel capacity check failed " + status);
  console.log("Passed synthetic 390px Admin and Agent capacity, keyboard focus, conflict recovery, resume and sign-out.");
} finally {
  fs.rmSync(dir, {recursive:true, force:true, maxRetries:8, retryDelay:200});
}
