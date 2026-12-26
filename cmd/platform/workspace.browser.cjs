"use strict";
// Shared offline fixture for the tenant pages. The requested workspace
// script and app.js run, with optional gateway editors in their shipped
// order. Synthetic fetch replaces network access, and CSP
// also refuses any real connection if the fixture forgets to mock one.
const fs = require("node:fs");
const path = require("node:path");
const { pathToFileURL } = require("node:url");
const { execFileSync } = require("node:child_process");

module.exports = function runWorkspace(exercise, script, stageName, locale = "", portal = false) {
  const load = file => fs.readFileSync(path.join(__dirname, "web", file), "utf8");
  const page = load("index.html");
  if (!page.includes('<script src="/assets/' + script + '" defer></script>')) {
    throw Error("Missing script in workspace");
  }
  let bootstrap = "";
  let extra = "";
  if (portal) {
    const tags = load("../../tenantportal/main.go").match(/const setupTags = `([^`]+)<\/body>`/)?.[1];
    if (!tags) throw Error("Missing portal editors");
    extra = tags.replace(/<link rel="stylesheet" href="\/assets\/admin\/([^"]+)">/g,
      (_,file) => "<style>" + load("../../tenantportal/admin/"+file) + "</style>")
      .replace(/<script defer src="\/assets\/admin\/([^"]+)"><\/script>/g,
        (_,file) => "<script>" + load("../../tenantportal/admin/"+file) + "</script>");
  }
  if (locale) {
    const messages = Object.fromEntries(["static", "app", ...(portal ? ["admin","tools","errors"] : [script.slice(0,-3)])]
      .map(scope => [scope, JSON.parse(load("i18n/" + scope + ".json"))]));
    const features = [{ key: "shared.help", title: "Help", titleFR: "Aide", hint: "Help", hintFR: "Aide" }];
    if (portal) {
      for (const row of load("i18n/admin.md").split(/\r?\n/).filter(s=>s.startsWith("| admin."))) {
        const [,key,,title,titleFR,hint,hintFR] = row.split("|").map(cell=>cell.trim());
        features.push({key,title,titleFR,hint,hintFR});
      }
    }
    const catalogue = JSON.stringify({ messages, features }).replaceAll("<", "\\u003c");
    bootstrap = "localStorage.setItem('poutine.ui.language'," + JSON.stringify(locale) + ");\n" +
      load("locale.js").replace("/*UI_CATALOGUE*/", () => catalogue);
  }
  const html = page
    .replace('<link rel="stylesheet" href="/assets/app.css">', () =>
      '<meta http-equiv="Content-Security-Policy" content="default-src \'none\'; script-src \'unsafe-inline\'; style-src \'unsafe-inline\'">' +
      "<style>" + load("app.css") + "</style>")
    .replace(/<script src="\/assets\/[^"]+" defer><\/script>/g, "")
    .replace("</body>", () => "<script>" + bootstrap + "</script><script>(" + exercise.toString() + ")()</script><script>" +
      load(script) + "</script><script>" + load("app.js") + "</script>" + extra + "</body>");
  const cache = path.resolve(__dirname, "../../.cache");
  fs.mkdirSync(cache, {recursive: true});
  if (fs.realpathSync(cache) !== cache) throw Error("Use the dedicated checkout cache");
  const dir = fs.mkdtempSync(path.join(cache, "workspace-qa-"));
  try {
    const file = path.join(dir, "page.html");
    fs.writeFileSync(file, '<body data-' + stageName + '="startup"><iframe width="390" height="844" srcdoc="' +
      html.replaceAll("&", "&amp;").replaceAll('"', "&quot;") + '"></iframe></body>');
    const result = execFileSync("C:/Program Files/Google/Chrome/Application/chrome.exe",
      ["--headless=new", "--disable-background-networking", "--disable-sync", "--no-first-run",
       "--host-resolver-rules=MAP * ~NOTFOUND", "--user-data-dir=" + path.join(dir, "profile"),
       "--virtual-time-budget=3000", "--dump-dom", pathToFileURL(file).href],
      {windowsHide: true, encoding: "utf8", timeout: 20000, maxBuffer: 4 << 20});
    const stage = result.match(new RegExp('<body data-' + stageName + '="([^"]*)"'))?.[1];
    if (stage !== "passed") throw Error(script + " failed at " + stage);
  } finally {
    if (path.dirname(dir) === cache && fs.realpathSync(dir) === dir) {
      fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5 });
    }
  }
};
