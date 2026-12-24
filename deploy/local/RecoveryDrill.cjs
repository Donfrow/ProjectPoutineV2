"use strict";
// Called only from the isolated runner. Never accept a connection string or a
// container ID on the command line. The primary and clone share no sockets.
const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const {profile} = require("./RecoveryEvidence.cjs");
const hash = data => crypto.createHash("sha256").update(data).digest("hex");
const elapsed = start => Math.ceil(performance.now()-start);
const uuid = /^[a-f0-9-]{36}$/;

function seal(run, manifest) {
  const key=crypto.randomBytes(32), iv=crypto.randomBytes(12);
  const aad=Buffer.from(run+"/evidence/v1/key1");
  const cipher=crypto.createCipheriv("aes-256-gcm",key,iv);
  cipher.setAAD(aad);
  const bytes=Buffer.concat([cipher.update(JSON.stringify(manifest)),cipher.final()]);
  const tag=cipher.getAuthTag(), checksum=hash(Buffer.concat([iv,bytes,tag]));
  return {
    checksum,
    verify() {
      const read=(version,input)=>{
        const c=crypto.createDecipheriv("aes-256-gcm",key,iv);
        c.setAAD(version);
        c.setAuthTag(tag);
        return JSON.parse(Buffer.concat([c.update(input),c.final()]).toString());
      };
      try {
        const corrupt=Buffer.from(bytes);
        corrupt[0]^=1;
        assert.throws(()=>read(aad,corrupt));
        assert.throws(()=>read(Buffer.from(run+"/evidence/v2/key1"),bytes));
        return read(aad,bytes);
      } finally { key.fill(0); }
    }
  };
}

exports.run=({docker,id,db,image,schema,digest})=>{
  assert.match(id,/^[a-f0-9]{64}$/);
  assert.equal(db,"ppv2_offer_qa_next");
  assert.match(docker(["inspect","--format","{{.Name}} {{.HostConfig.NetworkMode}} {{.HostConfig.AutoRemove}} {{.HostConfig.ReadonlyRootfs}}",id]).trim(),/^\/ppv2-next-[0-9a-f-]{36} none true false$/);
  const run=crypto.randomUUID(), started=new Date().toISOString();
  const exec=(args,input)=>docker(["exec","-i","-u","postgres",id,...args],input).trim();
  const sh=cmd=>exec(["sh","-ec",cmd]);
  const psql=(query,target=false,database=db)=>exec(["psql","-XqAt","-v","ON_ERROR_STOP=1",
    "-h",target?"/tmp/dr/socket":"/var/run/postgresql","-p",target?"55432":"5432","-d",database],query);
  const restored=q=>psql(q,true);
  const admin=q=>psql(q,false,"postgres");
  function phase(name,test,metric) {
    let output;
    try {
      output=docker(["exec","-u","postgres","-e","V2_DR_PHASE="+name,id,"/tmp/platform",
        "-test.v","-test.timeout=80s","-test.run=^TestDR("+test+")$"]);
    } catch(e) { console.error(e.stdout); throw e; }
    console.log(output);
    assert.ok(!output.includes("--- SKIP") && !output.includes("--- FAIL"));
    for(const part of test.split("|"))assert.ok(output.includes("--- PASS: TestDR"+part+" ("));
    if(metric) {
      const rows=output.split("\n").filter(line=>line.startsWith(metric+" "));
      assert.equal(rows.length,1);
      return JSON.parse(rows[0].slice(metric.length+1));
    }
  }
  console.log("Local profile",profile,"run",run);
  assert.equal(sh("sha256sum /tmp/platform").split(" ")[0],digest);
  sh("umask 077; mkdir -p /tmp/dr/wal /tmp/dr/socket; chmod 700 /tmp/dr/wal /tmp/dr/socket");
  const load=phase("load","Load","LOAD");
  phase("before","History|Journey");
  const inventory="SELECT count(*),encode(sha256(convert_to(string_agg(tenant_id::text||id::text||revision::text,',' ORDER BY tenant_id,id),'UTF8')),'hex') FROM v2_routing.outbox";
  const watermark=psql(inventory);
  console.log("Outbox at cut",watermark);
  assert.match(watermark,/^[1-9][0-9]*\|[a-f0-9]{64}$/);
  const baseStart=performance.now();
  sh("pg_basebackup -D /tmp/dr/base -X stream -c fast && pg_verifybackup /tmp/dr/base");
  const backupMs=elapsed(baseStart);
  const backup=sh("sha256sum /tmp/dr/base/backup_manifest").split(" ")[0];
  const before=Number(psql("SELECT timeline_id FROM pg_control_checkpoint()"));
  const user=psql("SELECT u.tenant_id,u.id FROM v2_identity.users u JOIN v2_identity.tenants t ON t.id=u.tenant_id WHERE t.slug='drjourney' AND u.role='agent' AND u.active");
  const [t,u]=user.split("|");
  assert.match(t,uuid);assert.match(u,uuid);assert.equal(user,t+"|"+u);
  const reset="UPDATE v2_routing.interactions SET state='pending',revision=revision+1,assigned_agent_id=NULL,offer_expires_at=NULL WHERE tenant_id='"+t+"' AND assigned_agent_id='"+u+"' AND state='offered' AND revision=1 RETURNING revision";
  psql("CREATE TABLE public.dr_ack(serial_no int PRIMARY KEY,run_id uuid NOT NULL,ack_at timestamptz DEFAULT clock_timestamp()); INSERT INTO public.dr_ack VALUES(1,'"+run+"')");
  const firstAck=performance.now();
  const cut=psql("SELECT pg_create_restore_point('ppv2cut')");
  const segment=psql("SELECT pg_walfile_name('"+cut+"'::pg_lsn)");
  assert.match(segment,/^[A-F0-9]{24}$/);
  const sealed=seal(run,{backup,watermark,cut,run,schema,keyVersion:1,objectVersion:1});
  psql("INSERT INTO public.dr_ack VALUES(2,'"+run+"')");
  const ackGapUs=Math.ceil((performance.now()-firstAck)*1000);
  assert.equal(psql("SELECT count(*) FROM public.dr_ack"),"2");
  assert.equal(psql(reset),"2");
  assert.equal(psql("BEGIN; SET LOCAL app.current_tenant='"+t+"'; SELECT v2_identity.remove_workspace('"+t+"',(SELECT s.token_hash FROM v2_identity.sessions s JOIN v2_identity.users a ON s.user_id=a.id AND s.tenant_id=a.tenant_id WHERE a.role='admin' AND s.tenant_id='"+t+"' LIMIT 1),'"+u+"','agent'); COMMIT;"),"t");
  const denies=psql("SELECT tenant_id,user_id FROM v2_identity.lifecycle_deny ORDER BY 1,2");
  assert.equal(denies,user);
  const journal=psql("SELECT revision,actor FROM v2_identity.lifecycle_events WHERE tenant_id='"+t+"' AND action='remove_workspace' AND target='"+u+"'");
  assert.match(journal,/^1\|[a-f0-9-]{36}$/);
  psql("SELECT pg_switch_wal()");
  sh("for i in $(seq 1 150); do if test -s /tmp/dr/wal/"+segment+"; then exit 0; fi; sleep .1; done; exit 1");
  console.log("Verified backup and archived named recovery point",cut);
  // The image runs postgres as PID 1. Reap the deliberately disconnected
  // client in a shell so its nonzero exit is not mistaken for a backend crash.
  sh("(psql -XqAt -d ppv2_offer_qa_next -c 'SELECT pg_sleep(180)' || true) >/dev/null 2>&1 &");
  sh("for i in $(seq 1 50); do if [ $(psql -XqAt -d postgres -c \"SELECT count(*) FROM pg_stat_activity WHERE datname='ppv2_offer_qa_next' AND state='active' AND query LIKE '%pg_sleep%'\") -gt 0 ]; then exit 0; fi; sleep .1; done; exit 1");
  const interruption=performance.now();
  admin("ALTER DATABASE ppv2_offer_qa_next ALLOW_CONNECTIONS false");
  assert.equal(admin("SELECT pg_terminate_backend(pid,5000) FROM pg_stat_activity WHERE datname='ppv2_offer_qa_next' AND backend_type='client backend' AND query LIKE '%pg_sleep%'"),"t");
  assert.equal(admin("SELECT count(*) FROM pg_stat_activity WHERE datname='ppv2_offer_qa_next'"),"0");
  sh("if psql -XqAt -d ppv2_offer_qa_next -c 'SELECT 1' >/dev/null 2>&1; then exit 1; fi");
  const fenceMs=elapsed(interruption);
  const restoreStart=performance.now();
  const manifest=sealed.verify();
  assert.deepEqual(manifest,{run,backup,watermark,cut,schema,keyVersion:1,objectVersion:1});
  assert.equal(sh("sha256sum /tmp/dr/base/backup_manifest").split(" ")[0],manifest.backup);
  sh("pg_verifybackup /tmp/dr/base");
  sh(`cd /tmp/dr/base
touch recovery.signal
cat >>postgresql.auto.conf <<'CONF'
restore_command = 'cp /tmp/dr/wal/%f %p'
recovery_target_name = 'ppv2cut'
recovery_target_action = 'promote'
archive_mode = off
listen_addresses = ''
unix_socket_directories = '/tmp/dr/socket'
port = 55432
CONF
pg_ctl -D /tmp/dr/base -l /tmp/dr/recovery.log -w -t 50 start || { tail -20 /tmp/dr/recovery.log >&2; exit 1; }`);
  assert.equal(restored("SELECT pg_is_in_recovery(),current_setting('listen_addresses')=''"),"f|t");
  restored("CHECKPOINT");
  const after=Number(restored("SELECT timeline_id FROM pg_control_checkpoint()"));
  assert.ok(after>before);
  assert.equal(restored("SELECT serial_no,run_id FROM public.dr_ack"),"1|"+run);
  assert.equal(restored(inventory),manifest.watermark);
  const restoreMs=elapsed(restoreStart);
  const reconcileStart=performance.now();
  assert.ok(Number(restored("SELECT count(*) FROM v2_identity.sessions"))>0);
  const actor=journal.split("|")[1];
  assert.equal(restored("BEGIN; DELETE FROM v2_identity.sessions; INSERT INTO v2_identity.lifecycle_deny(tenant_id,user_id) VALUES('"+t+"','"+u+"'); INSERT INTO v2_identity.lifecycle_events(tenant_id,revision,actor,action,target) VALUES('"+t+"',1,'"+actor+"','remove_workspace','"+u+"'); UPDATE v2_identity.users SET active=false WHERE tenant_id='"+t+"' AND id='"+u+"' AND active RETURNING 1; "+reset+"; COMMIT;"),"1\n2");
  assert.equal(restored("SELECT count(*) FROM v2_identity.sessions"),"0");
  assert.equal(restored("UPDATE v2_routing.interactions SET state='active',offer_expires_at=NULL WHERE tenant_id='"+t+"' AND assigned_agent_id='"+u+"' AND state='offered' AND revision=1 RETURNING revision"),"");
  restored("DO $$ BEGIN UPDATE v2_identity.users SET active=true WHERE tenant_id='"+t+"' AND id='"+u+"'; RAISE EXCEPTION 'resurrected'; EXCEPTION WHEN raise_exception THEN IF SQLERRM <> 'workspace removed' THEN RAISE; END IF; END $$;");
  const history=phase("replay","History","HISTORY");
  const reconcileMs=elapsed(reconcileStart);
  const journeyStart=performance.now();
  phase("journey","Journey");
  const journeyMs=elapsed(journeyStart),rtoMs=elapsed(interruption);
  sh("pg_ctl -D /tmp/dr/base -m fast -w stop");
  return {run,started,ended:new Date().toISOString(),profile,image,schema,digest,backup,cut,watermark,
    evidence:sealed.checksum,before,after,load,history,backupMs,fenceMs,restoreMs,reconcileMs,journeyMs,rtoMs,
    acknowledged:2,recovered:1,ackGapUs,checks:require("./RecoveryEvidence.cjs").checks};
};
