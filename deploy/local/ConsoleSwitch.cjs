'use strict';
// Standalone local verifier, never attaches to the commissioned switch.
const {execFileSync} = require('node:child_process');
const {randomBytes} = require('node:crypto');
const {readFileSync} = require('node:fs');
const {resolve} = require('node:path');
const assert = require('node:assert/strict');
const root=resolve(__dirname,'../..');
const image='projectpoutine-v2/voice:ppv2-333-reviewed-base';
const run=(cmd,args,input,timeout=30000)=>execFileSync(cmd,args,{input,timeout,windowsHide:true,encoding:'utf8',maxBuffer:4194304,stdio:['pipe','pipe','pipe']}).trim();
function db(sql) {
 return run('kubectl',['--kubeconfig',resolve(root,'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','exec','-i','postgres-0','--','psql','-XqAt','-U','v2_bootstrap','-d','poutine_v2','-v','ON_ERROR_STOP=1'],
 'BEGIN; SET LOCAL ROLE v2_operator; SET LOCAL statement_timeout=\'8s\'; '+sql+'; COMMIT;');
}
// Compile the dial-plan grammar, never caller-provided regular expressions.
function expression(pattern) {
 assert.ok(typeof pattern==='string'&&pattern.length<=96);
 const plus=pattern.startsWith('+');
 let i=plus?1:0, positions=i, result=plus?'^\\+':'^';
 assert.ok(i<pattern.length);
 const digit=c=>c!==undefined&&c>='0'&&c<='9';
 while(i<pattern.length) {
  assert.ok(++positions<=32);
  const token=pattern[i++];
  if(digit(token))result+=token;
  else if(token==='X')result+='[0-9]';
  else if(token==='N')result+='[2-9]';
  else if(token==='Z')result+='[1-9]';
  else {
   assert.equal(token,'[');
   const start=i-1;
   do {
    const from=pattern[i++];
    assert.ok(digit(from));
    if(pattern[i]==='-'){
     const to=pattern[++i];
     assert.ok(digit(to)&&from<to);
     i++;
    }
   }while(pattern[i]!==']');
   result+=pattern.slice(start,++i);
  }
 }
 return result+'$';
}
const uuid=/^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/;
function config(resources,digest,password,tenant) {
 assert.match(tenant,uuid);
 const xml=readFileSync(resolve(root,'deploy/voice/voice.yaml'),'utf8').replaceAll('\r','');
 const start=xml.indexOf('<document type="freeswitch/xml">');
 const stop=xml.indexOf('</section>',start);
 assert.ok(start>=0&&stop>start);
 const head=xml.slice(start,stop+10).replace('__VOICE_ESL_PASSWORD__',password);
 const all=kind=>resources.filter(x=>x.kind===kind);
 const get=(kind,id)=>{const r=all(kind).find(x=>x.id===id);assert.ok(r);return r.settings};
 const digits=n=>{assert.match(n,/^\+?\d{1,32}$/);return n};
 const rule=(name,value,tag)=>'<extension name="'+name+'"><condition field="destination_number" expression="'+expression(value)+'"><action application="set" data="console_route='+tag+'"/><action application="hangup" data="NORMAL_CLEARING"/></condition></extension>';
 for(const item of resources)assert.match(item.id,/^[a-f0-9-]{36}$/);
 const contexts=all('plan').map(({id,settings:s})=>'<context name="plan-'+id+'">'+s.patterns.split('\n').map((p,i)=>{
 return rule('pattern-'+i,p,id)
 }).join('')+'</context>').join('');
 const inbound=all('did').map(({id,settings:s})=>{
 assert.ok(!Object.hasOwn(s,'extension'),'Legacy DID requires review');
 const trunk=get('trunk',s.trunk);
 get('provider',trunk.provider);get('domain',trunk.domain);
 assert.match(s.number,/^\+[1-9][0-9]{1,14}$/);
 return '<extension name="did-'+id+'"><condition field="destination_number" expression="'+expression(s.number)+'">'+
  '<action application="set" data="acd_tenant_id='+tenant+'"/><action application="set" data="acd_did='+s.number+'"/>'+
  '<action application="hangup" data="NORMAL_CLEARING"/></condition></extension>'
 }).join('');
 const domains=all('domain').map(({id,settings:s})=>{
 assert.match(s.domain,/^[a-zA-Z0-9.-]+$/);
 const users=all('extension').filter(x=>x.settings.domain===id).map(({settings:e})=>{
 get('plan',e.plan);
 return '<user id="'+digits(e.extension)+'"><variables><variable name="user_context" value="plan-'+e.plan+'"/></variables></user>'
 }).join('');
 return '<domain name="'+s.domain+'"><groups><group name="default"><users>'+users+'</users></group></groups></domain>'
 }).join('');
 // Loopback-only gateway stubs. Neither provider hosts nor credentials enter FreeSWITCH.
 const gateways=all('trunk').map(({id,settings:s})=>{
 get('provider',s.provider);get('domain',s.domain);
 const cid=all('callerid').find(x=>x.settings.trunk===id);
 const user=cid?digits(get('did',cid.settings.did).number):'isolated';
 return '<gateway name="trunk-'+id+'"><param name="proxy" value="127.0.0.1:5099"/><param name="username" value="'+user+'"/><param name="register" value="false"/></gateway>'
 }).join('');
 return head.replace('<profile name="voice-switch">','<profile name="voice-switch"><gateways>'+gateways+'</gateways>')+
 '<section name="directory">'+domains+'</section><section name="dialplan"><context name="voice-switch"><extension name="revision-'+digest+'"><condition field="destination_number" expression="^$"><action application="hangup"/></condition></extension>'+inbound+'</context>'+contexts+'</section></document>';
}
function verify(resources,digest,tenant,probes=[]) {
 assert.match(digest,/^[a-f0-9]{64}$/);
 const password=randomBytes(32).toString('hex');
 const xml=config(resources,digest,password,tenant);
 const entry=[
 'set -eu','umask 077','cd /tmp','mkdir conf db log run temp cache storage recordings',
 'cat >conf/freeswitch.xml', 
 "printf '[fixture]\\nhost => 127.0.0.1\\nport => 8021\\npassword => "+password+"\\n' >.fs_cli_conf",
 '/opt/freeswitch/bin/freeswitch -nf -nc -nonat -nonatmap -base /tmp -conf /tmp/conf -mod /opt/freeswitch/mod -log /tmp/log -run /tmp/run -db /tmp/db -temp /tmp/temp -cache /tmp/cache -storage /tmp/storage -recordings /tmp/recordings >log/fs.log 2>&1 &',
 'cli(){ /opt/freeswitch/bin/fs_cli -n -x "$1" fixture </dev/null; }',
 'for i in $(seq 1 12); do if cli "sofia status" 2>/dev/null | grep -q RUNNING; then break; fi; sleep 1; done',
 'cli "sofia status" | grep RUNNING',
 'cli reloadxml | grep +OK',
 'cli "xml_locate dialplan"',
 'cli "xml_locate directory"',
 'cli "sofia status gateway"',
 ...probes.map(({pattern,digits},i)=>{
  assert.match(digits,/^\+?[0-9]{1,33}$/);
  return "printf 'probe-"+i+":'; cli 'regex "+digits+"|"+expression(pattern)+"'; echo";
 })
 ].join('\n');
 const output=run('docker',['--context','desktop-linux','run','-i','--rm','--pull=never','--network','none','--user','65532:65532','--cap-drop=ALL','--security-opt=no-new-privileges','--read-only','--tmpfs','/tmp:rw,nosuid,nodev,noexec,size=64m,mode=1777','--memory','256m','--pids-limit','128','--cpus','1','-e','HOME=/tmp','--entrypoint','/usr/bin/timeout',image,'22','/bin/sh','-ec',entry],xml);
 assert.ok(output.includes('revision-'+digest),'Missing dialplan revision');
 probes.forEach(({expected},i)=>{
  const result=output.split('probe-'+i+':')[1]?.trim().split(/\s+/)[0];
  assert.equal(result,String(expected),'FreeSWITCH regex match '+i+' ('+result+')');
 });
 for (const {kind,id,settings:s} of resources){
 const value={domain:'domain name="'+s.domain+'"',extension:'user id="'+s.extension+'"',did:'did-'+id,plan:'plan-'+id,trunk:'trunk-'+id}[kind];
 if(value)assert.ok(output.includes(value),'Missing '+kind+' readback');
 if(kind==='did'){
  const block=output.split('<extension name="did-'+id+'"')[1]?.split('</extension>')[0];
  assert.ok(block?.includes('expression="'+expression(s.number)+'"'),'Unexpected DID number');
  assert.deepEqual([...block.matchAll(/<action application="([^"]+)" data="([^"]+)"/g)].map(m=>m.slice(1)),
   [['set','acd_tenant_id='+tenant],['set','acd_did='+s.number],['hangup','NORMAL_CLEARING']],'Unexpected DID handoff');
  assert.equal((block.match(/<action\b/g)||[]).length,3);
 }
 if(kind==='plan'){
  const context=output.split('<context name="plan-'+id+'"')[1]?.split('</context>')[0];
  assert.ok(context,'Missing dialplan context');
  assert.deepEqual([...context.matchAll(/expression="([^"]+)"/g)].map(m=>m[1]),s.patterns.split('\n').map(expression),'Unexpected FreeSWITCH expressions');
 }
 }
}
function once(scope) {
 if(scope!==undefined)assert.match(scope,uuid);
 const row=db(`WITH job AS (
    SELECT tenant_id FROM v2_identity.console_switch
    WHERE status='queued' ${scope ? "AND tenant_id='"+scope+"'" : ""}
    ORDER BY changed_at FOR UPDATE SKIP LOCKED LIMIT 1
  ), claimed AS (
    UPDATE v2_identity.console_switch s SET status='testing',changed_at=now()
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
   try{verify(resources,desired,tenant);result='verified'}catch{result='failed'}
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
function selfTest(){
 const id=n=>String(n).padStart(36,'0');
 const tenant='00112233-4455-4677-8899-aabbccddeeff';
 const resources=[['domain',{domain:'fixture.invalid'}],['plan',{patterns:'+1XXXXXXXXXX\n7001'}],['extension',{domain:id(0),plan:id(1),extension:'1001'}],['provider',{}],['trunk',{domain:id(0),provider:id(3)}],['did',{trunk:id(4),number:'+15550100001'}],['callerid',{trunk:id(4),did:id(5)}]].map(([kind,settings],i)=>({id:id(i),kind,settings}));
 const vectors=JSON.parse(readFileSync(resolve(root,'cmd/platform/testdata/dialpatterns.json'),'utf8'));
 const probes=[],patterns=[];
 for(const v of vectors){
  if(!v.expression){assert.throws(()=>expression(v.pattern));continue}
  assert.equal(expression(v.pattern),v.expression);
  patterns.push(v.pattern);
  for(const [expected,inputs] of [[true,v.allow],[false,v.deny]])for(const digits of inputs){
   // Reject non-dialable characters before sending any value to the line protocol.
   if(!/^\+?[0-9]+$/.test(digits)||digits.length>32){assert.equal(expected,false);continue}
   probes.push({pattern:v.pattern,digits,expected});
  }
 }
 assert.ok(probes.some(p=>p.expected)&&probes.some(p=>!p.expected));
 resources[1].settings.patterns=patterns.join('\n');
 const legacy=structuredClone(resources);
 legacy[5].settings.extension=id(2);
 assert.throws(()=>config(legacy,'a'.repeat(64),'fixture',tenant),/Legacy DID requires review/);
 verify(resources,randomBytes(32).toString('hex'),tenant,probes);
 console.log('Disposable FreeSWITCH XML readback and',probes.length,'regex checks verified');
}
if(process.argv[2]==='--self-test')selfTest();
else if(process.argv[2]==='--once')once(process.argv[3]);
else if(process.argv[2]==='--watch'){
 const tick=()=>{try{once()}catch{console.warn('Isolated switch worker unavailable')}setTimeout(tick,30000)};
 tick();
}else throw Error('Expected --self-test, --once or --watch');
