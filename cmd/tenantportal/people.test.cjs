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
    return {...snapshot, Revision:"8", Config:{People:body.Value}};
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
  async function open(Groups, Owner = "owner", Actor = "owner", section = "groups") {
    snapshot = {Revision:"7", ActivationRevision:"5", Owner, Actor, Permissions:Owner === Actor ? ["groups","skills"] : [],
      Catalog:{Users:users}, Config:{People:{Groups, Skills:[]}}};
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
  check(access().length === 3 && !row(access(),"staff") && !document.querySelector("form"), "role boundary");
  const grants = row(access(),"a").textContent;
  check(grants.includes(alpha.Name) && grants.includes("Beta") && !document.querySelector("b"), "grant sources");
  check(row(access(),"owner").textContent.includes("Settings owner") && grants.includes("(you)"), "owner or self missing");

  await open([]);
  delete snapshot.ActivationRevision;
  adminSection("groups");
  await pending;
  check(!document.querySelector("form"), "legacy server must not allow group edits");

  await open([]);
  check(/default/i.test(row(access(),"a").textContent), "default grants");
  const input = document.querySelector("form input");
  input.value = " First ";
  click("Review changes");
  check(document.activeElement.textContent === "Review group changes", "first group focus");
  check(!changes().length && document.activeElement.parentElement.textContent.includes("Preserved access"),
    "first group should preserve access");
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
    saved.Value.Groups.length === 2 && saved.Value.Groups[0].Name === "First" &&
    !saved.Value.Groups[0].Members.length && !saved.Value.Groups[0].Permissions.length, "reviewed payload");
  const keys = values => [...values].sort().join(",");
  const companion = saved.Value.Groups[1];
  check(keys(companion.Members) === "a,b" && keys(companion.Permissions) === "people,routing,skills",
    "first empty group should preserve exact nonowner grants");
  document.querySelector('[aria-label="Edit Preserved access"]').click();
  click("Review deletion");
  check(changes().length === 2 && changes().every(tr=>/extension/i.test(tr.cells[2].textContent)), "companion deletion losses");
  click("Delete group");
  await pending;
  check(posts.length === 2 && posts[1].Revision === "8" && posts[1].Value.Groups.length === 1, "companion deletion");
  click("Edit");
  check(![...document.querySelectorAll("button")].some(b => b.textContent === "Review deletion") &&
    document.querySelector("form").textContent.includes("Create another group"), "last group deletion available");

  await open([]);
  document.querySelector("form input").value = "PRESERVED ACCESS";
  document.querySelector('[name="Members"][value="a"]').checked = true;
  document.querySelector('[name="Permissions"][value="routing"]').checked = true;
  click("Review changes");
  const review = document.activeElement.parentElement.textContent;
  check(!changes().length && review.includes("Preserved access 2") && review.includes("Preserved access 3"),
    "first partial group should review both companions");
  click("Save group");
  await pending;
  const partial = posts[2].Value.Groups;
  check(posts.length === 3 && partial.length === 3 && new Set(partial.map(g=>g.Name.toLowerCase())).size === 3 &&
    partial.some(g => g.Name === "PRESERVED ACCESS" && keys(g.Members) === "a" && keys(g.Permissions) === "routing") &&
    partial.some(g => keys(g.Members) === "a" && keys(g.Permissions) === "people,skills") &&
    partial.some(g => keys(g.Members) === "b" && keys(g.Permissions) === "people,routing,skills"),
    "atomic collision-safe companions");

  await open([alpha,beta]);
  click("Edit");
  click("Review deletion");
  check(changes().length === 1 && /skills/i.test(row(changes(),"a").cells[2].textContent) &&
    !/routes/i.test(row(changes(),"a").cells[2].textContent), "overlapping grants");
  click("Back to editor");
  document.querySelector("form input").value = "Renamed";
  click("Review changes");
  check(!changes().length && posts.length === 3 &&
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
  check(posts.length === 5, "retried or saved after session change");
  await open([], "owner", "owner", "skills");
  check(find("admin-skills").textContent.includes("Activation revision 5") &&
    find("admin-skills").textContent.includes("pauses new calls"), "skills activation warning");
  document.querySelector("form input").value = "Spanish";
  click("Create skill");
  await pending;
  check(posts.length === 6 && posts[5].Section === "skills" && posts[5].Value.Skills[0].Name === "Spanish", "skill save");
  snapshot.Catalog.Resources = [{Kind:"did", ID:"lab", Number:"100", Name:"Lab"}];
  adminSection("routing");
  await pending;
  check(find("admin-routing").querySelector("details").textContent.includes("Activation revision 5") &&
    find("admin-routing").textContent.includes("pauses new calls"), "routing activation revision");
}

const read = file => fs.readFileSync(path.join(__dirname,file),"utf8");
const test = exercise.toString().replace("/* INSERT SHELL */", () => read("admin/shell.js"));
const html = `<!doctype html><style>${read("../platform/web/app.css")}${read("admin/shell.css")}</style>
<div class="rail" hidden><nav id="navigation"></nav></div>
<button id="admin-refresh" hidden></button><div id="admin"></div>
<script>${read("admin/people.js")}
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
  console.log("Passed tenant setup access, group changes and skills in Chrome at 390px");
} finally {
  fs.rmSync(dir,{recursive:true,force:true,maxRetries:5});
}
