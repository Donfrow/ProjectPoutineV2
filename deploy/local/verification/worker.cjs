'use strict';
const assert=require('node:assert/strict');
const {execFileSync}=require('node:child_process');
function db(sql){
 return execFileSync('psql',['-XqAt','-v','ON_ERROR_STOP=1'],{
  input:"BEGIN; SET LOCAL statement_timeout='8s'; "+sql+"; COMMIT;",
  encoding:'utf8',stdio:'pipe',timeout:15000,maxBuffer:4194304,
  env:{PATH:process.env.PATH,PGHOST:'postgres.projectpoutine-v2.svc.cluster.local',PGDATABASE:'poutine_v2',
   PGUSER:'v2_verifier',PGPASSWORD:process.env.PGPASSWORD,PGSSLMODE:'require'}
 }).trim();
}
function request(payload){
 return new Promise((resolve,reject)=>{
  const client=require('node:net').connect('/exchange/verify.sock');
  client.setTimeout(30000,()=>client.destroy(Error('timeout')));
  client.on('error',reject);
  let response='';
  client.on('data',chunk=>response+=chunk);
  client.on('end',()=>response==='ok'?resolve():reject(Error('Rejected')));
  client.end(JSON.stringify(payload));
 });
}
async function once() {
 await request({ping:true});
 const row=db(`UPDATE v2_identity.console_verifier SET seen=now(); WITH job AS (
    SELECT tenant_id FROM v2_identity.console_switch
    WHERE status='queued' OR (status='testing' AND changed_at < now()-interval '2 minutes')
    ORDER BY changed_at FOR UPDATE SKIP LOCKED LIMIT 1
  ), claimed AS (
    UPDATE v2_identity.console_switch s SET status='testing',attempt=s.attempt+CASE WHEN s.status='testing' THEN 1 ELSE 0 END,changed_at=now()
    FROM job j WHERE s.tenant_id=j.tenant_id RETURNING s.*
  ) SELECT json_build_object('tenant',s.tenant_id,'desired',s.desired,'attempt',s.attempt::text,
    'current',c.active AND s.desired=c.digest,'resources',c.resources)
    FROM claimed s JOIN v2_identity.console_switch_config c USING(tenant_id)`);
 if(!row)return;
 const {tenant,desired,attempt,current,resources}=JSON.parse(row);
 assert.match(tenant,uuid);
 assert.match(attempt,/^\d+$/);
 assert.match(desired,/^[a-f0-9]{64}$/);
 let result='superseded';
 if(current){
   try{await request({resources,desired,tenant});result='verified'}catch{result='failed'}
 }
 const outcome=db(`SELECT pg_advisory_xact_lock(hashtextextended('${tenant}',963634));
  WITH result AS (
    SELECT CASE WHEN active AND digest='${desired}' THEN '${result}' ELSE 'superseded' END AS state
      FROM v2_identity.console_switch_config WHERE tenant_id='${tenant}'
  ), completed AS (
    UPDATE v2_identity.console_switch s SET status=result.state,changed_at=now(),
     applied=CASE WHEN result.state='verified' THEN desired ELSE applied END,
     verified_at=CASE WHEN result.state='verified' THEN now() ELSE verified_at END
    FROM result WHERE tenant_id='${tenant}' AND attempt=${attempt} AND status='testing' RETURNING status
  ), audited AS (
    INSERT INTO v2_identity.console_audit(actor,action,tenant_id,target)
    SELECT 'isolated-switch-worker','switch.'||status,'${tenant}','${desired}' FROM completed
  ) SELECT status FROM completed`);
 console.log('Isolated switch:',outcome||'superseded');
 if(outcome==='failed')throw Error('Readback failed');
}

async function tick(){
 try{await once();require('node:fs').writeFileSync('/tmp/ready','ok')}
 catch{console.warn('Verification unavailable')}
 setTimeout(tick,30000);
}
tick();
