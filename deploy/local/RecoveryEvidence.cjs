"use strict";
const assert=require("node:assert/strict");
const {createHash}=require("node:crypto");
const profile=Object.freeze({version:"local-dr-1",solo:100,quiet:100,noisy:400,writers:4,limit:1000,p99Us:2000000,rtoMs:120000,lost:1});
const checks=Object.freeze(["rls","replay","capacity","retry","manifest","tamper","generation","source-fence","pitr","revocation","stale-offer","overdue-timer","stale-session","login","intake","report","cleanup"]);
const sha=obj=>createHash("sha256").update(JSON.stringify(obj)).digest("hex");
const encode=report=>JSON.stringify({report,sha256:sha(report)});
// Detect accidental mixing of reports even if a new outer checksum is
// generated. The hashes are public consistency checks, not signatures.
function bind(r){
  const shared=[r.run,r.digest,r.schema,r.started,r.profile];
  return {
    load:sha([...shared,r.load]),
    history:sha([...shared,r.watermark,r.history]),
    restore:sha([...shared,r.backup,r.cut,r.evidence,r.before,r.after,r.ackGapUs,r.rtoMs,r.ended])
  };
}
const keys=(o,s)=>assert.deepEqual(Object.keys(o).sort(),s.split(" ").sort());
const integer=(n,min=1,max=Number.MAX_SAFE_INTEGER)=>assert.ok(Number.isSafeInteger(n)&&n>=min&&n<=max);
function check(line,now=Date.now()) {
  assert.ok(Buffer.byteLength(line)<=16384);
  const {report:r}=JSON.parse(line);
  assert.equal(line,encode(r));
  keys(r,"run started ended profile image schema digest backup cut watermark evidence before after load history backupMs fenceMs restoreMs reconcileMs journeyMs rtoMs acknowledged recovered ackGapUs checks bindings");
  assert.deepEqual(r.bindings,bind(r));
  assert.deepEqual(r.profile,profile);
  assert.deepEqual(r.checks,checks);
  assert.match(r.run,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/);
  assert.equal(r.image,"postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94");
  for(const k of ["schema","digest","backup","evidence"])assert.match(r[k],/^[0-9a-f]{64}$/);
  assert.match(r.cut,/^[0-9A-F]{1,8}\/[0-9A-F]{1,8}$/);
  assert.match(r.watermark,/^1226\|[0-9a-f]{64}$/);
  integer(r.before);integer(r.after,r.before+1);
  const start=Date.parse(r.started),end=Date.parse(r.ended);
  assert.equal(new Date(start).toISOString(),r.started);
  assert.equal(new Date(end).toISOString(),r.ended);
  integer(now-end,0,86400000);integer(end-start,1,900000);
  keys(r.load,"baseline quiet noisy elapsedUs overlap");
  integer(r.load.elapsedUs,1,(end-start)*1000);
  integer(r.load.overlap,1,100);
  for(const name of ["baseline","quiet","noisy"]){
    const v=r.load[name];assert.ok(Array.isArray(v)&&v.length===4);
    v.forEach((n,i)=>integer(n,i?v[i-1]:1,name==="baseline"?(end-start)*1000:r.load.elapsedUs));
    assert.ok(v[2]<profile.p99Us);
  }
  keys(r.history,"events duplicates gapsDetected drainUs");
  assert.equal(r.history.events,20);
  assert.equal(r.history.duplicates,1);assert.equal(r.history.gapsDetected,1);
  for(const k of ["backupMs","fenceMs","restoreMs","reconcileMs","journeyMs","rtoMs"])integer(r[k],1,end-start);
  integer(r.history.drainUs,1,r.reconcileMs*1000);
  const sum=r.fenceMs+r.restoreMs+r.reconcileMs+r.journeyMs;
  assert.ok(r.backupMs+r.rtoMs+Math.floor(r.load.elapsedUs/1000)<=end-start+2);
  assert.ok(sum-3<=r.rtoMs&&r.rtoMs<=sum+2&&r.rtoMs<profile.rtoMs);
  assert.equal(r.acknowledged,2);assert.equal(r.recovered,1);
  integer(r.ackGapUs,1,(end-start)*1000);
  return "LOCAL PASS "+r.run+" | quiet p99 "+r.load.quiet[2]+" us | "+Math.floor(500e6/r.load.elapsedUs)+" admissions/s | recovery "+r.rtoMs+" ms | 1 of 2 sentinel writes lost | hosted approval unavailable";
}
module.exports={profile,checks,encode,check,bind};
if(require.main===module){
  const fs=require("node:fs");
  try{
    const buf=Buffer.alloc(16386);
    let n=0;
    while(n<buf.length){
      const size=fs.readSync(0,buf,n,buf.length-n,null);
      if(!size)break;
      n+=size;
    }
    assert.ok(n<buf.length);
    const line=new TextDecoder("utf-8",{fatal:true,ignoreBOM:true}).decode(buf.subarray(0,n)).replace(/\r?\n$/,"");
    const summary=check(line);
    if(process.argv[2]==="--json") console.log(JSON.stringify({summary,hostedApproval:false}));
    else console.log(summary);
  }catch{console.error("LOCAL EVIDENCE REJECTED: check canonical format, checksum, required metrics, age and lab thresholds.");process.exitCode=1;}
}
