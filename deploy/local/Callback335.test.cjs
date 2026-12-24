"use strict";
const assert = require("node:assert/strict");
const {test} = require("node:test");
const acceptance = require("../../build_docs_v2/evidence/callback-3.32/installed-acceptance.json");
const durable = require("../../build_docs_v2/evidence/callback-3.32/independent-completion.json");
const noAnswer = require("../../build_docs_v2/evidence/callback-3.33/installed-customer-no-answer.json");
const installed = require("../../build_docs_v2/evidence/callback-3.34/installed.json");
const {verify} = require("./Test-Callback335.cjs");

test("a generic successful cleanup cannot stand in for SIP or worker evidence", () => {
  const clean = "1251 protected V2 resource identities and the idle product voice baseline matched.\n"+
    "Local FreeSWITCH readiness, runtime isolation and unchanged V1/dependencies passed.";
  const transfer = "PASS: TestNativeColdTransferQualification\n7003 received a matched 200 reply to the client BYE.\n";
  assert.throws(()=>verify("transfer",transfer+clean),/Missing 7003 received a matched switch BYE/);
  assert.throws(()=>verify("worker",clean),/Missing/);
  assert.throws(()=>verify("history","Installed 3.34 passed for both roles, four cohorts, completion window, foreign scope, revocation and expiry\nCOMMIT"));
  assert.throws(()=>verify("loss","cancelled while ringing, replayed the original result\n"+clean),/Missing/);
});

test("original browser completion matches the durable media, request and revisions", () => {
  assert.deepEqual(durable.browser,acceptance);
  assert.equal(durable.completion.request_id,acceptance.completionRequestId);
  assert.equal(durable.completion.completed_revision,acceptance.completeRevision);
  assert.deepEqual([durable.pickup.revision,durable.completion.wrap_revision,acceptance.completeRevision],[4,5,6]);
  assert.deepEqual([durable.pickup.station_packets,durable.pickup.recipient_packets],[12,12]);
  assert.notEqual(acceptance.nextInteraction,acceptance.interaction);
});

test("automatic no-answer preserves queue rank and resumes once after due", () => {
  const {beforeDue,afterDue,acceptance:call} = noAnswer;
  assert.equal(noAnswer.mode,"automatic");
  assert.equal(call.resume.observedBeforeDue,true);
  assert.equal(beforeDue.resumed_at,null);
  assert.equal(beforeDue.source_task,call.resume.source);
  for (const key of ["attempt_id","interaction_id","source_task","enqueued_at","due_at"]) {
    assert.ok(beforeDue[key]);
    assert.equal(beforeDue[key],afterDue[key]);
  }
  assert.ok(Date.parse(afterDue.resumed_at)>=Date.parse(beforeDue.due_at));
  assert.equal(afterDue.customer_attempt_count,1);
  assert.deepEqual([noAnswer.resumeTransitions,noAnswer.resumeEvents,noAnswer.platformFaults],[1,1,0]);
});

test("both installed panels identify the original callback and enforce scope", () => {
  const panel = installed.installedChrome;
  assert.equal(panel.interaction,acceptance.interaction);
  assert.deepEqual(panel.roles,["reporting","supervisor"]);
  assert.deepEqual([panel.distinctSources,panel.verifiedPickups,panel.verifiedCompletions],[1,1,1]);
  assert.deepEqual([panel.foreignQueueHTTP,panel.revokedSupervisorHTTP,panel.sameSessionFiguresCleared],[404,404,true]);
});
