"use strict";
const {test} = require("node:test");
const assert = require("node:assert/strict");
const {spawnSync} = require("node:child_process");
const {createHash} = require("node:crypto");
const {profile, checks, encode, check, bind} = require("./RecoveryEvidence.cjs");

const gate = require.resolve("./RecoveryEvidence.cjs");
const day = 86400000;
const now = Date.parse("2026-12-22T12:00:00.000Z");
const iso = t => new Date(t).toISOString();
function bound(report) {
  report.bindings = bind(report);
  return report;
}

// This synthetic run only exercises the evidence reader. It is never promoted
// to a recovery record and requires no database or local credentials.
function sample(end = now) {
  return bound({
    run: "fbe9a902-7b1a-4010-b41f-f9e6fd0354b9",
    started: iso(end - 180000), ended: iso(end),
    profile: {...profile},
    image: "postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94",
    schema: "1".repeat(64), digest: "2".repeat(64), backup: "3".repeat(64),
    cut: "0/60001A8", watermark: "1226|" + "4".repeat(64), evidence: "5".repeat(64),
    before: 1, after: 2,
    load: {baseline: [10,20,30,40], quiet: [80,90,100,110],
      noisy: [100,120,150,300], elapsedUs: 5000000, overlap: 60},
    history: {events: 20, duplicates: 1, gapsDetected: 1, drainUs: 300000},
    backupMs: 900, fenceMs: 1000, restoreMs: 5000, reconcileMs: 2000,
    journeyMs: 1000, rtoMs: 9000, acknowledged: 2, recovered: 1, ackGapUs: 500000,
    checks: [...checks]
  });
}

function cli(input, ...args) {
  const result = spawnSync(process.execPath, [gate, ...args], {input, encoding: "utf8", timeout: 10000});
  assert.ifError(result.error);
  assert.equal(result.signal, null);
  return result;
}

test("canonical report checksum and local-only summary", () => {
  const report = sample();
  const sha256 = createHash("sha256").update(JSON.stringify(report)).digest("hex");
  const line = encode(report);
  assert.equal(line, JSON.stringify({report, sha256}));
  const summary = check(line, now);
  assert.match(summary, /^LOCAL PASS /);
  assert.ok(summary.includes(report.run));
  assert.match(summary, /quiet p99 100 us .*100 admissions\/s .*recovery 9000 ms .*1 of 2 sentinel writes lost .*hosted approval unavailable/);
});

test("canonical input rejects duplicate keys, extra status claims and mixed runs", () => {
  const line = encode(sample());
  const other = {...sample(), run: "26458362-e678-4829-865f-0046ff5fe35b", digest: "9".repeat(64)};
  for (const invalid of [
    line.replace('"before":1', '"before":3,"before":1'),
    line.replace('{"report":', '{"report":null,"report":'),
    line.replace('{"report":', '{"status":"PASS","report":'),
    line.replace(sample().digest, other.digest),
    JSON.stringify({report: other, sha256: JSON.parse(line).sha256}),
    line + "\n" + encode(other), line.slice(0,-1), " " + line
  ]) assert.throws(() => check(invalid, now));
});

test("outer checksum alone cannot combine evidence from two different runs", () => {
  const report = sample();
  const other = sample();
  other.run = "26458362-e678-4829-865f-0046ff5fe35b";
  other.load.quiet[2]++;
  other.history.drainUs++;
  assert.doesNotThrow(() => check(encode(bound(other)), now));
  for (const key of ["run", "load", "history", "bindings"]) {
    assert.throws(() => check(encode({...report, [key]: other[key]}), now), key);
  }
});

test("age and run length limits are inclusive", () => {
  const line = encode(sample());
  assert.doesNotThrow(() => check(line, now + day));
  assert.throws(() => check(line, now + day + 1));
  assert.throws(() => check(line, now - 1));
  const report = sample();
  report.started = iso(now - 900000);
  assert.doesNotThrow(() => check(encode(bound(report)), now));
  report.started = iso(now - 900001);
  assert.throws(() => check(encode(bound(report)), now));
});

test("the strict budgets still allow the last passing microsecond and millisecond", () => {
  const report = sample();
  report.load.quiet[2] = profile.p99Us - 1;
  report.load.quiet[3] = profile.p99Us + 1;
  report.restoreMs += profile.rtoMs - 1 - report.rtoMs;
  report.rtoMs = profile.rtoMs - 1;
  assert.doesNotThrow(() => check(encode(bound(report)), now));
});

test("a fresh checksum cannot override checks, identity, load or recovery bounds", () => {
  const cases = {
    omitted: r => delete r.backup,
    claim: r => r.hostedApproval = true,
    skipped: r => r.checks.splice(r.checks.indexOf("cleanup"), 1),
    duplicated: r => r.checks[0] = r.checks[1],
    profile: r => r.profile.limit++,
    run: r => r.run = "00000000-0000-0000-0000-000000000000",
    image: r => r.image = "postgres:latest",
    malformedHash: r => r.schema = "z".repeat(64),
    cut: r => r.cut = "0/123456789",
    watermark: r => r.watermark = "1225|" + r.digest,
    timeline: r => r.after = r.before,
    precision: r => r.after = Number.MAX_SAFE_INTEGER + 1,
    duration: r => r.started = r.ended,
    timestamp: r => r.ended = r.ended.replace(".000Z", "Z"),
    missingPercentile: r => r.load.noisy.pop(),
    order: r => r.load.quiet[1] = 101,
    fractional: r => r.load.quiet[1] = 90.5,
    overlap: r => r.load.overlap = 0,
    elapsed: r => r.load.noisy[3] = r.load.elapsedUs + 1,
    threshold: r => r.load.quiet[2] = r.load.quiet[3] = profile.p99Us,
    history: r => r.history.events--,
    duplicateCount: r => r.history.duplicates = 2,
    gaps: r => r.history.gapsDetected = 2,
    drain: r => r.history.drainUs = r.reconcileMs * 1000 + 1,
    inconsistent: r => r.rtoMs += 3,
    aggregate: r => r.backupMs = 179000,
    rto: r => { r.restoreMs += profile.rtoMs - r.rtoMs; r.rtoMs = profile.rtoMs; },
    writes: r => r.acknowledged = 1,
    loss: r => r.recovered = 2,
    gap: r => r.ackGapUs = 0
  };
  for (const [name, mutate] of Object.entries(cases)) {
    const report = sample();
    mutate(report);
    const line = encode(bound(report));
    assert.throws(() => check(line, now), name);
  }
});

test("stdin CLI accepts a single fresh record in plain and JSON modes", () => {
  const line = encode(sample(Date.now() - 1000));
  const summary = check(line);
  for (const suffix of ["", "\n", "\r\n"]) {
    const result = cli(line + suffix);
    assert.equal(result.status, 0);
    assert.equal(result.stderr, "");
    assert.equal(result.stdout.trimEnd(), summary);
  }
  const json = cli(line + "\n", "--json");
  assert.equal(json.status, 0);
  assert.deepEqual(JSON.parse(json.stdout), {summary, hostedApproval: false});
});

test("stdin CLI rejects stale, mixed, malformed or oversized evidence without echoing input", () => {
  const line = encode(sample(Date.now() - 1000));
  for (const input of [
    "", "untrusted-marker", encode(sample(Date.now() - day - 10000)),
    line + "\n" + line, line + "\n\n", line + " ".repeat(16386), "\uFEFF" + line,
    Buffer.concat([Buffer.from(line), Buffer.from([0xff])])
  ]) {
    const result = cli(input, "--json");
    assert.equal(result.status, 1);
    assert.equal(result.stdout, "");
    assert.match(result.stderr, /^LOCAL EVIDENCE REJECTED:/);
    assert.doesNotMatch(result.stderr, /untrusted-marker|fbe9a902|LOCAL PASS/);
  }
});
