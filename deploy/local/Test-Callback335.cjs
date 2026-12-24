"use strict";
// Synthetic, local-only qualification against the sealed 333dec1611 deployment.
const assert = require("node:assert/strict");
const {execFileSync} = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");
const root = path.resolve(__dirname,"../..");
const runtime = path.join(root,"bin/projectpoutine-v2");
const voice = "sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74";
const cancel = "-CallbackQualification -CallbackStation -CallbackStationBrowser -CallbackStationBrowserBridge -CallbackStationBrowserRingingCancel -QualificationImageDigest sha256:eb046d8bc51f6ed854e5cfef867298699ca8093f8e2a5389d10480c0c91426e8";
const cases = {
  history: null,
  worker: "-CallbackQualification -CallbackStation -CallbackStationBrowser -CallbackStationPersistence -CallbackStationClaimAuthority -CallbackStationReceiptIngress -CallbackTimerReceiptIngress -CallbackPickupProjection -CallbackTerminalSettlement -CallbackDurableEnd -CallbackWrapRecovery -CallbackNoAnswerClassification -CallbackNoAnswerConsume -CallbackDeferral -CallbackDeferralWorker -QualificationImageDigest sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717",
  transfer: "-TransferQualification",
  inbound: "-Observe",
  voicemail: "-VoicemailQualification -QualificationImageDigest " + voice,
  ivr: "-TimedIVRQualification -QualificationImageDigest " + voice,
  cancel,
  loss: cancel + " -CallbackStationBrowserRingingCancelLoss"
};
const markers = {
  worker:["/EarlyCancellation (","CALLBACK_DEFERRAL_REAL_RESTART ","CALLBACK_DEFERRAL_REAL_WRAPPER_VERIFIED "],
  transfer:["PASS: TestNativeColdTransferQualification","7003 received a matched 200 reply to the client BYE",
    "7003 received a matched switch BYE and sent its 200 response"],
  inbound:["Verified 7001 echo","Two actual 7002 calls"],
  voicemail:["PASS: TestNativeVoicemailQualification (","/early_caller_BYE ("],
  ivr:["TIMED_IVR_QUALIFICATION_VERIFIED "],
  cancel:["cancelled while ringing, replayed the original result","keyboard cancellation, and capacity release"],
  loss:["kept capacity held after loss of the Agent receipt","keyboard cancellation, and capacity release"]
};
const snapshot = () => execFileSync(process.execPath,[path.join(__dirname,"Read-Callback335Baseline.cjs")],
  {cwd:root,encoding:"utf8",windowsHide:true});
function verify(name, log) {
  if (name === "history") {
    assert.match(log,/^Installed 3\.34 passed for both roles, four cohorts, completion window, foreign scope, revocation and expiry\s+ROLLBACK\s*$/m);
    assert.equal(log.trimEnd().split(/\r?\n/).pop(),"ROLLBACK");
    return;
  }
  for (const marker of markers[name]) assert.ok(log.includes(marker),"Missing "+marker);
  assert.match(log,/protected V2 resource identities and the idle product voice baseline matched/);
  assert.match(log,/Local FreeSWITCH readiness, runtime isolation and unchanged V1\/dependencies passed/);
}
module.exports = {verify};
if (require.main !== module) return;
const selected = process.argv.slice(2);
if (!selected.length) selected.push(...Object.keys(cases));
assert.equal(new Set(selected).size,selected.length,"Duplicate qualification case");
for (const name of selected) assert.ok(Object.hasOwn(cases,name), "Unknown qualification case");
const baseline = snapshot();
const directory = fs.mkdtempSync(path.join(runtime,"335-qa-"));
console.log(directory);
fs.writeFileSync(path.join(directory,"before.json"),baseline);
for (const name of selected) {
  console.log("Running",name);
  const file = path.join(directory,name+".log");
  const fd = fs.openSync(file,"wx");
  try {
    if (name === "history") {
      execFileSync("kubectl",["--kubeconfig",path.join(runtime,"kubeconfig.yaml"),
        "--context","k3d-projectpoutine-v2-dev","-n","projectpoutine-v2","exec","-i","postgres-0","--",
        "psql","-XAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],
        {cwd:root,windowsHide:true,stdio:["pipe",fd,fd],input:fs.readFileSync(path.join(__dirname,"Test-Callback334Installed.sql"))});
    } else execFileSync("powershell.exe",["-NoProfile","-ExecutionPolicy","Bypass","-File",
      "deploy/voice/Test-Voice.ps1","-Callback335Baseline","-ExpectedDigest",voice,...cases[name].split(" ")],
      {cwd:root,windowsHide:true,stdio:["ignore",fd,fd]});
    verify(name,fs.readFileSync(file,"utf8"));
  } finally {
    fs.closeSync(fd);
    const after = snapshot();
    fs.writeFileSync(path.join(directory,name+".json"),after);
    assert.equal(after,baseline,"V1 or protected local V2 state changed");
  }
  console.log("Passed",name);
}
