"use strict";
// Run from a V2 checkout. No cluster access, mounts, TCP listener or live data.
const {execFileSync} = require("node:child_process");
const {randomUUID, randomBytes, createHash} = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const os = require("node:os");
// Run.cjs is a byte-for-byte copy in the verified kit. It accepts no
// mode overrides and never imports checkout code or compiles sources.
const vault = path.basename(__filename) === "VaultRun.cjs" ? require("./Custody.cjs") : null;
const joint = !!vault || path.basename(__filename) === "JointRun.cjs";
const kit = joint || path.basename(__filename) === "Run.cjs";
if (vault) vault.validate(process.argv.slice(2));
else if (kit && process.argv.length !== 2) throw Error("Run.cjs takes no arguments");
const builder = kit ? null : require("./Build-RecoveryKit.cjs");
const root = kit ? __dirname : path.resolve(__dirname, "../..");
const dir = kit ? __dirname : fs.mkdtempSync(path.join(os.tmpdir(), "ppv2-next-"));
const db = "ppv2_offer_qa_next";
const image = "postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
const packages = ["internal/routing", "internal/voice", "cmd/platform","cmd/callbackalerts"];
const digital = joint || process.argv.includes("--digital");
const recovery = (kit && !joint) || process.argv.includes("--recovery");
const telephony = !kit && process.argv[2]==="--telephony";
if (telephony && process.argv.length!==3) throw Error("Run --telephony on its own");
const nativeOnly = !kit && (telephony || process.argv[2]==="--native");
const extended = process.argv.includes("--extended") || recovery || nativeOnly;
if ((digital && extended) || (recovery && process.argv.includes("--extended"))) throw Error("Run each suite against its own database");
const required = {
  "internal/routing":["TestCallbackOffersPostgres","TestCallbackNextAlertsPostgres","TestCallbackNextBookingsPostgres","TestCallbackNextPositionPostgres"],
  "internal/voice":["TestCallbackNextBookingVoicePostgres","TestCallbackNextSurveyPostgres"],
  "cmd/platform":["TestCallbackNextBookingAdminHTTP","TestCallbackNextPositionHTTP"],
  "cmd/callbackalerts":["TestCallbackNextAlertCLI"]
};
if (digital) {
  packages.splice(0, packages.length, "internal/sms", "internal/mailbox", "internal/whatsapp", "internal/statebackup", "cmd/platform");
  packages.push("cmd/statebackup");
  required["cmd/statebackup"] = ["TestCLIValidation"];
  required["internal/statebackup"] = ["TestArchive", "TestInventory", "TestPublication"];
  required["internal/mailbox"] = ["TestMailboxLoopback", "TestCommitAndTLS", "TestProviderMail"];
  required["internal/whatsapp"] = ["TestSignedWebhook", "TestReplyAndEarlyReceipts", "TestStopAndOwnership", "TestExclusiveWriterAndRouteExpiry", "TestConflictingStopSurvivesExpiry",
    "TestCloudDelivery","TestCloudTransport","TestCloudDispatchFences"];
  required["internal/sms"] = ["TestDigitalSMSPostgres"];
  required["cmd/platform"] = ["TestDigitalSMSHTTP", "TestDigitalReportingHTTP", "TestMailboxSignedInPostgres", "TestStandaloneConnectorsPostgres", "TestConnectorConfiguration", "TestStandaloneToolsPostgres", "TestOfflineRootLease"];
}
if (recovery) {
  packages.splice(0,packages.length,"cmd/platform");
} else if (extended) {
  packages.splice(0,packages.length,"cmd/platform","internal/customapi","internal/guardedweb","internal/protecteddigits","internal/interactiontools");
  required["internal/customapi"]=["TestWebhook","TestDurableThrottle","TestCanonicalFields","TestStatusScopeInBothOrders"];
  required["internal/guardedweb"]=["TestPinnedLoopback"];
  required["internal/protecteddigits"]=["TestProtectedLoopback"];
  required["internal/interactiontools"]=["TestReportedValues","TestButton","TestFinalLeg","TestSurveyExclusions"];
  required["cmd/platform"]=["TestExtendedLifecyclePostgres","TestExtendedDirectoryHTTP","TestExtendedQualityHTTP"];
  if(!kit){
    packages.push("internal/voice");
    if(nativeOnly) packages.splice(0,packages.length-1);
    required["internal/voice"]=["TestRecordingPostgres","TestNativeVoiceControlsPostgres","TestReturnPostgres"];
    if (telephony) required["internal/voice"].push(
      "TestVoiceProgressPostgres","TestVoiceInputPostgres","TestVoiceTransferExpiryPostgres",
      "TestMixedVoiceRoutingPostgres","TestMixedVoiceBindingPostgres",
      "TestTenantInboundPostgres","TestVoiceSettlementPostgres","TestHoldSettlementPostgres","TestVoiceTransferPostgres",
      "TestPublishedVoiceRoutingPostgres","TestVoiceWorkflowEffectsPostgres","TestTimedVoiceParkPostgres",
      "TestVoicemailExpiryPostgres","TestVoicemailExactUploadPostgres","TestQueueCallbackPostgres",
      "TestCallbackNextBookingVoicePostgres","TestCallbackNextSurveyPostgres");
    if (telephony) packages.unshift("cmd/tenantadmin","cmd/platform");
  }
}
const dockerEnv = Object.fromEntries(Object.entries(process.env).filter(([key]) =>
  !/^(DOCKER_|NODE_OPTIONS$|NODE_PATH$|LD_|DYLD_)/i.test(key)));
function docker(args,input) {
  return execFileSync("docker",["--context","desktop-linux",...args],{
    cwd:root, env:dockerEnv, input, encoding:"utf8", timeout:150000, maxBuffer:8<<20,
    windowsHide:true, stdio:["pipe","pipe","inherit"]
  });
}
const binaryName = pkg => pkg === "internal/statebackup" ? "statebackup-storage" : path.basename(pkg);
function run() {
  for (const pkg of packages) {
    const binary = path.join(dir,binaryName(pkg));
    if (!kit) builder.compile(pkg,binary,telephony && pkg.startsWith("cmd/") ? "callbackstationqa" : "");
    console.log(pkg, "SHA256", createHash("sha256").update(fs.readFileSync(binary)).digest("hex"));
  }
  const installedAlerts=!kit&&!digital&&!extended;
  let ddl = kit ? fs.readFileSync(path.join(dir,"schema.sql"),"utf8") : builder.schema(digital,extended)+
    (installedAlerts?"\nALTER ROLE v2_routing NOINHERIT;\n"+fs.readFileSync(path.join(__dirname,"CallbackAlerts.sql"),"utf8")+"\n"+fs.readFileSync(path.join(root,"internal/voice/callback_private_hours.sql"),"utf8"):"");
  if (telephony) {
    // Exercise the same FORCE RLS and security-definer ownership as the installed DID route.
    ddl = "CREATE ROLE v2_callback_alert NOLOGIN NOINHERIT; CREATE ROLE v2_tenant_admin NOLOGIN; GRANT CREATE ON DATABASE "+db+
      " TO v2_schema_owner; SET ROLE v2_schema_owner;\n"+ddl+"\n"+
      ["system_accounts.sql","console.sql","consoletelecom.sql","phone.sql","console_stations.sql"].map(f=>fs.readFileSync(path.join(root,"internal/identity",f),"utf8")).join("\n")+"\nRESET ROLE;\n"+
      ["tenant-admin.sql","tenant-dial-cleanup.sql","tenant-profile.sql","tenant-variables.sql","station-observation.sql","tenant-inbound.sql"].map(f=>fs.readFileSync(path.join(__dirname,f),"utf8")).join("\n");
  }
  const schema = createHash("sha256").update(ddl).digest("hex");
  console.log("PostgreSQL",image,"schema SHA256",schema);
  const id = docker(["run","--pull=never","--rm","-d","--network","none","--name","ppv2-next-"+randomUUID(),
    joint?"--memory=2g":"--memory=1g","--tmpfs",joint?"/var/lib/postgresql/data:rw,size=1g":"/var/lib/postgresql/data:rw,size=512m",
    ...(joint?["--tmpfs","/tmp/joint:rw,noexec,size=512m,mode=1777","-e","TMPDIR=/tmp/joint"]:[]),
    "-e","POSTGRES_PASSWORD="+randomBytes(32).toString("hex"),"-e","POSTGRES_DB="+db,
    ...(recovery ? ["--tmpfs","/tmp/dr:rw,size=512m,mode=1777"] : []),
    image,"-c","listen_addresses=",
    ...(recovery ? ["-c","archive_mode=on","-c","archive_command=mkdir -p /tmp/dr/wal && cp %p /tmp/dr/wal/%f.partial && mv /tmp/dr/wal/%f.partial /tmp/dr/wal/%f"] : [])]).trim();
  if (!/^[a-f0-9]{64}$/.test(id)) throw Error("Expected a disposable container ID");
  try {
    if (vault) vault.isolated(docker,id);
    docker(["exec",id,"sh","-ec",'for i in $(seq 1 60); do if test -f /var/lib/postgresql/data/postmaster.pid && test "$(head -1 /var/lib/postgresql/data/postmaster.pid)" = 1 && pg_isready -U postgres; then exit 0; fi; sleep 0.5; done; exit 1']);
    docker(["exec","-i",id,"psql","-XqAt","-U","postgres","-d",db,"-v","ON_ERROR_STOP=1"],
      "SET client_min_messages=warning; CREATE ROLE v2_schema_owner NOLOGIN; CREATE ROLE v2_operator NOLOGIN; "+
      "CREATE ROLE v2_identity NOLOGIN; CREATE ROLE v2_routing NOLOGIN; CREATE ROLE v2_workflow NOLOGIN;\n"+
      (digital || extended ? "CREATE ROLE v2_sms NOLOGIN; CREATE ROLE v2_event_relay NOLOGIN; CREATE ROLE v2_event_projector NOLOGIN; CREATE ROLE v2_ops_reporting NOLOGIN;\n" : "")+
      (extended ? "CREATE ROLE v2_chat NOLOGIN; CREATE ROLE v2_quality NOLOGIN; CREATE ROLE v2_ops_scope NOLOGIN; CREATE ROLE v2_ops_supervisor NOLOGIN; CREATE ROLE v2_directory NOLOGIN;\n" : "")+(vault && process.argv[2]==="restore" ? "CREATE ROLE v2_callback_alert NOLOGIN NOINHERIT;" : ddl));
    if (vault && process.argv[2]==="restore") return vault.restore(docker,id,db,process.argv[3]);
    for (const pkg of packages) {
      const binary = binaryName(pkg);
      docker(["cp",path.join(dir,binary),id+":/tmp/"+binary]);
      docker(["exec",id,"chmod","755","/tmp/"+binary]);
      // The signed-in Platform suite starts this handler on its private socket.
      if (telephony && pkg==="cmd/tenantadmin") continue;
      if (telephony && pkg==="cmd/platform") {
        require("./TelephonyIngress.cjs")({docker,id,db});
        continue;
      }
      if (recovery) {
        const digest=createHash("sha256").update(fs.readFileSync(path.join(dir,binary))).digest("hex");
        return require("./RecoveryDrill.cjs").run({docker,id,db,image,schema,digest});
      }
      const args = ["exec","-u","postgres",...(joint && pkg==="cmd/platform"?["-e","V2_JOINT_DR=1"]:[]),"-e","V2_CALLBACK_OFFER_TEST_DSN=host=/var/run/postgresql dbname="+db+" user=postgres sslmode=disable",
        id,"/tmp/"+binary,"-test.v","-test.timeout=120s",digital || extended ? "-test.run=^("+required[pkg].join("|")+")$" : "-test.run=^(TestCallbackOffersPostgres|TestCallbackNext.*)$"];
      if (vault) args.splice(1,0,"-e","V2_VAULT=1");
      if (!kit && extended && pkg==="internal/voice") args.splice(1,0,"-e","V2_NATIVE_CONTROLS_TEST=1");
      if (telephony) {
        const dsn="host=/var/run/postgresql dbname="+db+" user=postgres sslmode=disable";
        args.splice(1,0,"-e","V2_VOICE_TEST_DSN="+dsn,"-e","V2_INBOUND_TEST_DSN="+dsn);
        args[args.length-1]="-test.run=^Test.*Postgres$";
      }
      if(installedAlerts && pkg==="cmd/platform"){
        args[args.length-1]="-test.run=^(TestCallbackNext.*|TestInstalledCallbackAlertRules)$";
        required[pkg].push("TestInstalledCallbackAlertRules");
      }
      let log;
      try { log = docker(args); } catch (e) { console.error(e.stdout); throw e; }
      console.log(log);
      if (joint && pkg==="cmd/platform" && log.split(/\r?\n/).filter(line=>line==="JOINT_OK").length!==5)
        throw Error("Missing paired restores");
      if (/--- SKIP:/.test(log) || required[pkg].some(name=>!log.includes("--- PASS: "+name+" ("))) {
        throw Error("Incomplete coverage in "+pkg);
      }
    }
    if (vault) vault.capture(id,process.argv[3]);
    if (extended && !nativeOnly) execFileSync(process.execPath,[path.join(__dirname,"Test-ReleaseRoles.cjs"),id],{
      cwd:root,windowsHide:true,timeout:140000,stdio:"inherit"});
  } finally {
    docker(["rm","-f",id]);
    console.log("Removed isolated V2 fixture",id);
  }
}
let report;
try { report=run(); } finally { if (!kit) fs.rmSync(dir,{recursive:true,force:true}); }
if (recovery) {
  const gate=require("./RecoveryEvidence.cjs");
  report.bindings=gate.bind(report);
  const line=gate.encode(report);
  console.log(gate.check(line));
  console.log("EVIDENCE "+line);
}

