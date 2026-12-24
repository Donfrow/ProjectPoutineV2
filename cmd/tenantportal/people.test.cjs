"use strict";

// Run with node people.test.cjs. Use an isolated Chrome profile and synthetic
// transport. Exercise the embedded setup shell and editor together.
const {execFileSync} = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const {pathToFileURL} = require("node:url");

async function exercise() {
  const check = (ok, why) => { if (!ok) throw Error(why); };
  const find = id => document.getElementById(id);
  const operatorMode = false, busy = false, adminSections = {};
  let adminPage, session, snapshot, pending, rejected, failure;
  let adminSection = key => { adminPage = key; find("admin-" + key).hidden = false; };
  let navigation = () => {};
  function notice() {}
  class RequestError extends Error {}
  const posts = [];
  async function request(path, body) {
    check(path === "/api/admin/setup", "unexpected request");
    if (!body) return snapshot;
    posts.push(body);
    if (failure) throw Object.assign(new RequestError(), {status:failure});
    const Config = structuredClone(snapshot.Config);
    if (body.Section === "accounts") Config.Accounts[body.Value.UserID] = body.Value.Permissions;
    else Object.assign(Config.People, body.Value);
    snapshot = {...snapshot, Revision:String(Number(snapshot.Revision)+1), Config};
    return snapshot;
  }
  function operation(fn) {
    return pending = fn().catch(error => {
      if (!(error instanceof RequestError)) throw error;
      rejected = error.status;
    });
  }
  /* INSERT SHELL */
  session = {role:"admin"};
  const users = ["owner","a","b","staff"].map(ID => ({
    ID, Role:ID === "staff" ? "agent" : "admin", Name:"Same", Email:ID+"@example.test"
  }));
  const alpha = {Name:"<b>Alpha</b>", Members:["a"], Permissions:["routing","skills"]};
  const beta = {Name:"Beta", Members:["a"], Permissions:["routing"]};
  async function open(Groups, Owner = "owner", Actor = "owner", section = "groups", Accounts = {}) {
    snapshot = {Revision:"7", ActivationRevision:"5", Owner, Actor, Permissions:Owner === Actor ? ["groups","skills","accounts"] : [],
      Catalog:{Users:users}, Config:{Accounts, People:{Groups, Skills:[]}}};
    adminSection(section);
    await pending;
    check(innerWidth === 390 && document.documentElement.scrollWidth <= 390, "page overflow");
  }
  const rows = label => [...document.querySelectorAll('[aria-label="'+label+'"] tbody tr')];
  const access = () => rows("Setup access");
  const changes = () => rows("Access changes");
  const row = (list,id) => list.find(tr => tr.textContent.includes(id+"@example.test"));
  function click(label) {
    const button = [...document.querySelectorAll("button")].find(b => b.textContent === label && b.offsetWidth);
    check(button && !button.disabled, "missing action " + label);
    button.focus();
    button.click();
  }
  await open([], "", "a");
  check(!document.querySelector("form") && access().length === 3 &&
    access().every(tr => [...tr.cells].slice(1).every(cell => cell.textContent === "Read only")), "ownerless grants");
  await open([alpha,beta], "owner", "a");
  check(access().length === 3 && !row(access(),"staff") && !document.querySelector("form") &&
    !row(access(),"a").querySelector("button"), "role boundary");
  const grants = row(access(),"a").textContent;
  check(grants.includes(alpha.Name) && grants.includes("Beta") && !document.querySelector("b"), "grant sources");
  check(row(access(),"owner").textContent.includes("Settings owner") && grants.includes("(you)"), "owner or self missing");

  await open([]);
  delete snapshot.Config.Accounts;
  adminSection("groups");
  await pending;
  check(!document.querySelector("form") && !find("admin-groups").querySelector("button"), "legacy server must not allow edits");

  await open([], "owner", "owner", "groups", {a:["people","routing","skills"]});
  check(row(access(),"a").textContent.includes("Direct access") && !row(access(),"owner").querySelector("button"),
    "direct grants or owner protection");
  const input = document.querySelector("form input");
  input.value = " First ";
  click("Review changes");
  check(document.activeElement.textContent === "Review group changes", "first group focus");
  check(!changes().length && !document.activeElement.parentElement.textContent.includes("Preserved access"),
    "empty group must not generate companion groups");
  check(!/pauses? new calls/i.test(find("admin-groups").textContent) &&
    find("admin-groups").textContent.includes("Edit revision 7"), "incorrect group revision or activation warning");
  check(document.documentElement.scrollWidth <= 390, "review width");
  click("Back to editor");
  check(input.value.trim() === "First" && input.form.contains(document.activeElement) && !posts.length, "back lost input");
  click("Review changes");
  input.value = "Changed after review";
  document.querySelector('[name="Members"]').checked = true;
  click("Save group");
  await pending;
  const saved = posts[0];
  check(posts.length === 1 && saved.Section === "groups" && saved.Revision === "7" &&
    Object.keys(saved.Value).join() === "Groups" && saved.Value.Groups.length === 1 && saved.Value.Groups[0].Name === "First" &&
    !saved.Value.Groups[0].Members.length && !saved.Value.Groups[0].Permissions.length, "reviewed payload");
  const keys = values => [...values].sort().join(",");
  check(row(access(),"a").textContent.includes("Direct access"), "first group displaced direct grants");
  await open([alpha], "owner", "owner", "groups", {a:["routing"], b:["people"]});
  click("Edit");
  click("Review deletion");
  check(changes().length === 1 && /skills/i.test(row(changes(),"a").cells[2].textContent) &&
    !/routes/i.test(row(changes(),"a").cells[2].textContent), "final deletion must preserve overlapping direct grants");
  click("Delete group");
  await pending;
  check(posts.length === 2 && posts[1].Revision === "7" && JSON.stringify(posts[1].Value) === '{"Groups":[]}' &&
    row(access(),"a").cells[2].textContent === "Read only" && row(access(),"a").cells[3].textContent.includes("Direct access") &&
    row(access(),"b").cells[1].textContent.includes("Direct access"), "final deletion widened or removed direct access");
  row(access(),"a").querySelector("button").click();
  const permission = key => document.querySelector('form:not([hidden]) [name="Permissions"][value="'+key+'"]');
  check(permission("routing").checked && !permission("skills").checked, "direct grants not loaded");
  permission("routing").checked = false;
  click("Review access");
  check(changes().length === 1 && /routes/i.test(row(changes(),"a").cells[2].textContent) &&
    document.activeElement.textContent === "Review direct access", "direct loss review");
  click("Back to editor");
  check(posts.length === 2 && !permission("routing").checked, "direct draft lost");
  click("Review access");
  click("Save access");
  await pending;
  const clear = posts[2];
  check(posts.length === 3 && clear.Revision === "8" && clear.Section === "accounts" &&
    keys(Object.keys(clear.Value)) === "Permissions,UserID" && clear.Value.UserID === "a" &&
    Array.isArray(clear.Value.Permissions) && !clear.Value.Permissions.length &&
    row(access(),"a").cells[3].textContent === "Read only", "direct access clear");
  await open([beta]);
  row(access(),"a").querySelector("button").click();
  check(!permission("routing").checked, "group grants copied into direct access");
  permission("skills").checked = true;
  click("Review access");
  check(changes().length === 1 && /skills/i.test(row(changes(),"a").cells[1].textContent) &&
    !/routes/i.test(row(changes(),"a").textContent), "direct gain should omit retained group grants");
  click("Save access");
  await pending;
  check(posts.length === 4 && posts[3].Section === "accounts" && posts[3].Value.UserID === "a" &&
    keys(posts[3].Value.Permissions) === "skills" && row(access(),"a").textContent.includes("Beta") &&
    row(access(),"a").textContent.includes("Direct access"), "adding direct grants affected group");

  await open([alpha,beta]);
  const groupName = document.querySelector("form input");
  for (const badName of ["  ", " beta "]) {
    groupName.value = badName;
    groupName.dispatchEvent(new Event("input"));
    click("Review changes");
    check(!groupName.validity.valid && !groupName.form.hidden && posts.length === 4, "invalid group name accepted");
  }
  click("Edit");
  click("Review deletion");
  check(changes().length === 1 && /skills/i.test(row(changes(),"a").cells[2].textContent) &&
    !/routes/i.test(row(changes(),"a").cells[2].textContent), "overlapping grants");
  click("Back to editor");
  document.querySelector("form input").value = "Renamed";
  click("Review changes");
  check(!changes().length && posts.length === 4 &&
    document.activeElement.parentElement.textContent.includes("No changes to effective setup access"), "rename impact");
  for (failure of [409,403]) {
    click("Save group");
    await pending;
    check(rejected === failure && snapshot.Config.People.Groups[0].Name === alpha.Name, "rejected save");
  }
  failure = 0;
  session = {role:"admin"};
  click("Save group");
  await pending;
  check(posts.length === 6, "retried or saved after session change");
  await open([], "owner", "owner", "skills");
  check(find("admin-skills").textContent.includes("Activation revision 5") &&
    find("admin-skills").textContent.includes("pauses new calls"), "skills activation warning");
  document.querySelector("form input").value = "Spanish";
  click("Create skill");
  await pending;
  check(posts.length === 7 && posts[6].Section === "skills" && posts[6].Value.Skills[0].Name === "Spanish", "skill save");
  snapshot.Catalog.Resources = [{Kind:"did", ID:"lab", Number:"100", Name:"Lab"}];
  adminSection("routing");
  await pending;
  check(find("admin-routing").querySelector("details").textContent.includes("Activation revision 5") &&
    find("admin-routing").textContent.includes("pauses new calls"), "routing activation revision");
  await open([beta], "owner", "owner", "people", {a:["skills"]});
  const detail = find("admin-people").querySelector(".dir-detail").textContent;
  check(detail.includes("a@example.test") && detail.includes("Skills and queue requirements") &&
    detail.includes("Beta") && !detail.includes("Inbound routes"), "directory mixed direct and inherited grants");
  snapshot.Audit = [{At:"2026-01-01T00:00:00Z",Actor:"Owner",Section:"accounts",Revision:"7"}];
  adminSection("setup-audit");
  await pending;
  check(rows("Setup history")[0].cells[2].textContent === "Direct access", "account audit label");
}

const read = file => fs.readFileSync(path.join(__dirname,file),"utf8");
const test = exercise.toString().replace("/* INSERT SHELL */", () => read("admin/shell.js"));
const html = `<!doctype html><style>${read("../platform/web/app.css")}${read("admin/shell.css")}${read("admin/directory.css")}</style>
<div class="rail" hidden><nav id="navigation"></nav></div>
<button id="admin-refresh" hidden></button><div id="admin"></div>
<script>${read("admin/people.js")}
${read("admin/directory.js")}
${read("admin/routing.js")}
(${test})().then(()=>parent.document.body.dataset.result="passed",
  e=>parent.document.body.dataset.result=e.message)</script>`;
const dir = fs.mkdtempSync(path.join(os.tmpdir(),"ppv2-people-"));
try {
  const file = path.join(dir,"test.html");
  fs.writeFileSync(file,'<body><iframe width="390" height="844" srcdoc="'+html.replaceAll("&","&amp;").replaceAll('"',"&quot;")+'"></iframe></body>');
  const out = execFileSync(process.env.CHROME_PATH || "C:/Program Files/Google/Chrome/Application/chrome.exe",
    ["--headless=new","--disable-background-networking","--disable-sync","--no-first-run",
      "--user-data-dir="+path.join(dir,"profile"),"--virtual-time-budget=2500","--dump-dom",pathToFileURL(file).href],
    {windowsHide:true,encoding:"utf8",timeout:20000,maxBuffer:2<<20});
  if (!out.includes('<body data-result="passed">')) throw Error("Setup UI failed "+out.slice(0,160));
  console.log("Passed direct access, permission groups, skills and routing revision checks in Chrome at 390px");
} finally {
  fs.rmSync(dir,{recursive:true,force:true,maxRetries:5});
}
