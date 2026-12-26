"use strict";
// GUI-3. The three documents and both navigation providers must remain
// reproducible from the checked-in bilingual catalogues.
const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const read = file => fs.readFileSync(path.resolve(__dirname, "web", file), "utf8");
const files = folder => fs.readdirSync(path.resolve(__dirname, "web", folder));
const catalogue = name => JSON.parse(read("i18n/" + name + ".json"));
const keys = new Set(files("i18n").filter(f => f.endsWith(".md")).flatMap(file =>
  Array.from(read("i18n/" + file).matchAll(/^\|\s*([a-z][\w.-]*\.[\w.-]+)\s*\|/gm), m => m[1])));

test("GUI-3 Markdown covers every workspace, feature anchor and navigation provider", () => {
  assert.ok(keys.has("shared.help"));
  for (const name of ["index", "chat", "console"]) {
    for (const [, key] of read(name + ".html").matchAll(/data-help="([^"]+)"/g)) {
      assert.ok(keys.has(key), key + " has no help");
    }
  }
  const pages = JSON.parse(read("app.js").match(/const pages = (\[.*?\]);/)[1]);
  for (const page of [...pages, "chat"]) {
    assert.ok(Array.from(keys).some(k => k.startsWith(page + ".")), page + " has no inventory");
  }
  for (const [file, map, surface] of [
    ["app.js", "adminSections", "admin"], ["../../tenantportal/admin/shell.js", "sections", "admin"],
    ["app.js", "qualityPages", "quality"], ["reports.js", "views", "reporting"], ["console.js", "pages", "console"]
  ]) {
    const block = read(file).match(new RegExp("const " + map + "\\s*=\\s*\\{([\\s\\S]*?)\\};"))?.[1];
    const entries = Array.from(block.matchAll(/(?:^|,)\s*"?([\w-]+)"?\s*:\s*\[/g), m => m[1]);
    assert.ok(entries.length >= 3, file + " registry not found");
    for (const id of entries) assert.ok(keys.has(surface + "." + id), surface + "." + id + " needs bilingual help");
  }
});

test("GUI-3 every static text and field has Canadian French or a language-neutral value", () => {
  const labels = catalogue("static");
  const literals = new Set(["P", "Project Poutine", "ProjectPoutine", "ProjectPoutine V2", "America/Toronto", "acme"]);
  for (const file of ["index.html", "chat.html", "console.html"]) {
    for (const [, key] of read(file).matchAll(/data-i18n(?:-title|-aria-label|-alt|-placeholder)?="([^"]+)"/g)) {
      assert.ok(Object.hasOwn(labels, key), file + " has an unknown language tag " + key);
    }
    const html = read(file).replace(/<(datalist|textarea|script|noscript|code)\b[^>]*>[\s\S]*?<\/\1>/g,"<span></span>").replace(/<!--[\s\S]*?-->/g,"");
    for (const m of html.matchAll(/>([^<>]+)<|(?:aria-label|placeholder|title|alt)="([^"]+)"/g)) {
      const src = (m[1] || m[2]).trim().replace(/\s+/g," ").replace(/&amp;/g,"&").replace(/&gt;/g,">").replace(/&lt;/g,"<");
      if (/[a-zA-Z]/.test(src)) assert.ok(literals.has(src) || Object.hasOwn(labels, src), file + " needs translation for " + src);
    }
  }
});

test("GUI-3 each dynamic translation call has a paired French message", () => {
  for (const folder of [".", "../../tenantportal/admin"]) {
    for (const file of files(folder).filter(f => f.endsWith(".js") && f !== "locale.js")) {
      const js = read(folder + "/" + file);
      const binding = js.match(/const (\w+)\s*=\s*globalThis\.PoutineUI\?\.translator\("(\w+)"\)/);
      assert.ok(binding, file + " needs a translation scope");
      const labels = catalogue(binding[2]);
      const literal = new RegExp("\\b" + binding[1] + '\\(("(?:[^"\\\\]|\\\\.)*")\\)', "g");
      for (const [, quoted] of js.matchAll(literal)) {
        const key = JSON.parse(quoted);
        assert.ok(Object.hasOwn(labels,key), file + " needs translation for " + key);
      }
    }
  }
});
