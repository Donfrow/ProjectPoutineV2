"use strict";

const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const engine = path.resolve(__dirname, "../../internal/workflow/expr");
const source = fs.readFileSync(path.join(__dirname, "admin/expression-parser.js"), "utf8");
const sandbox = {};
vm.runInNewContext(source, sandbox);
const {parse, quoteName, quoteText} = sandbox.PoutineExpression;

test("EXP-2 syntax, references and clock usage match the shared Go vectors", () => {
  const vectors = JSON.parse(fs.readFileSync(path.join(engine, "testdata/syntax_vectors.json"), "utf8"));
  for (const {src, ok, vars, clock} of vectors) {
    if (!ok) {
      assert.throws(() => parse(src), e => Number.isInteger(e.position), src);
      continue;
    }
    const parsed = parse(src);
    assert.deepEqual(Array.from(parsed.variables), vars, src);
    if (clock !== undefined) assert.equal(parsed.usesClock, clock, src);
  }
});

test("EXP-5 browser and service recognize the same function names and arities", () => {
  const files = ["funcs.go", "timefuncs.go"].map(f => fs.readFileSync(path.join(engine, f), "utf8"));
  const go = Array.from(files.join("\n").matchAll(/"([a-zA-Z]+)":\s*\{(\d+), (\d+), fn/g), m => m.slice(1));
  const browser = Array.from(source.matchAll(/\["([a-zA-Z]+)", \{min: (\d+), max: (\d+)\}\]/g), m => m.slice(1));
  assert.ok(go.length > 30);
  assert.deepEqual(browser.sort(), go.sort());
});

test("EXP-2/3 editor quotes literals safely, preserves numbers and rejects oversized sources", () => {
  for (const name of ["true", "null", "1st", "zip-code", "two words", "now"]) {
    assert.deepEqual(Array.from(parse(quoteName(name)).variables), [name]);
  }
  const text = 'Équipe "A" \\ boîte 📬';
  assert.equal(parse(quoteText(text)).ast.value, text);
  assert.equal(parse("-9223372036854775808").ast.text, "-9223372036854775808");
  assert.equal(parse(quoteText("📬".repeat(1998))).ast.value.length, 3996);
  assert.throws(() => parse(quoteText("📬".repeat(1999))));
  assert.throws(() => parse("1+".repeat(200) + "1"));
});
