'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const {spawnSync}=require('node:child_process');
const resources=require('./resources.cjs');

test('default and production omit even Docker and cluster discovery',()=>{
 for(const args of [[],['production'],['develop']]){
  const result=spawnSync(process.execPath,[path.join(__dirname,'profile.cjs'),...args],{encoding:'utf8',env:{PATH:''}});
  if(args[0]==='develop') assert.match(result.stderr,/Unknown profile/);
  else{
   assert.equal(result.status,0);
   assert.match(result.stdout,/No optional resources/);
  }
 }
});

test('the engine has no credentials or network grants and only the worker reads the Secret',()=>{
 const {items}=resources({engine:'engine',worker:'worker'});
 const [engine,worker]=items.filter(item=>item.kind==='Deployment').map(item=>item.spec.template.spec);
 for(const pod of [engine,worker]){
  assert.equal(pod.automountServiceAccountToken,false);
  assert.equal(pod.securityContext.runAsNonRoot,true);
  assert.equal(pod.containers[0].securityContext.readOnlyRootFilesystem,true);
  assert.doesNotMatch(JSON.stringify(pod),/hostPath|hostNetwork|docker.sock|kubeconfig|platform-operator/);
 }
 assert.equal(engine.containers[0].env,undefined);
 assert.equal(worker.containers[0].env[0].valueFrom.secretKeyRef.name,'switch-verifier');
 const policy=items.find(item=>item.kind==='NetworkPolicy'&&item.metadata.name==='switch-verifier-engine');
 assert.deepEqual(policy.spec.egress,[]);
 assert.deepEqual(policy.spec.ingress,[]);
 const dockerfile=fs.readFileSync(path.join(__dirname,'Dockerfile'),'utf8');
 assert.doesNotMatch(dockerfile.split('FROM engine AS validation')[0],/testdata/);
});

test('console stops polling and hides the action when a verifier disappears',async()=>{
 const children=[];
 const element=()=>({append(child){children.push(child)},setAttribute(){}});
 const context={window:{},document:{createElement:element},clearTimeout(){},setTimeout(){assert.fail('unexpected polling')}};
 vm.runInNewContext(fs.readFileSync(path.join(__dirname,'../../../cmd/platform/web/consoleswitch.js'),'utf8'),context);
 let result={status:'idle',available:true,resources:1};
 await context.window.consoleSwitchPanel({replaceChildren(){}},'tenant',{api:async()=>result,can:()=>true});
 const button=children.find(c=>c.textContent==='Test configuration');
 assert.equal(button.hidden,false);
 result={status:'offline',available:false};
 await children.find(c=>c.textContent==='Refresh status').onclick();
 assert.equal(button.hidden,true);
 assert.equal(button.onclick,null);
 assert.ok(children.some(c=>c.textContent.includes('offline')));
});
