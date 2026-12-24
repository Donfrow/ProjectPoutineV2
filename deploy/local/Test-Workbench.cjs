"use strict";
const assert=require("node:assert/strict"),path=require("node:path");
function verify(root,id,modules=["digital","quality","whatsapp","callback"]){
  const w=require(path.join(root,"Workbench.cjs"));
  const call=(...a)=>{
    const args=a.map(String);
    try{return w.run(root,args)}
    catch(e){throw Error(args.slice(0,3).join(" ")+" failed "+e.message)}
  };
  const results={at:new Date().toISOString(),start:call("status")};
  assert.deepEqual(results.start.connectors,["ready","ready","ready"]);
  for(const module of modules){
    console.error("Checking",module);
    if(module==="digital"){
      const initial=call("effects");
      assert.ok(call("reject",id).rejected);
      assert.equal(call("submit",id).replay,false);
      const tasks=call("accept").tasks;
      assert.equal(new Set(tasks).size,2);
      const mail=call("mail",id);
      assert.equal(mail.status,"unknown");
      const status=call("admin","digital","delivered",id);
      assert.equal(status.status,"delivered");
      assert.throws(()=>call("foreign","digital","receipt",id),/Service refused 403/);
      call("replace");
      assert.ok(call("submit",id).replay);
      assert.deepEqual(call("accept").tasks,tasks);
      assert.deepEqual(call("admin","digital","receipt",id),status);
      assert.deepEqual(call("mail",id),mail);
      const sent=call("reconcile",id);
      assert.equal(sent.messageHash,mail.messageHash);
      assert.equal(sent.status,"sent");
      const effects=call("effects");
      assert.equal(effects.sent,initial.sent+1);
      assert.equal(effects.fetched,initial.fetched);
      const burst=call("admin","digital","burst");
      assert.equal(burst.overflow,429);
      const uid=call("mailadmin","digital","rollover");
      call("replace");
      assert.deepEqual(call("mailadmin","digital","rollover"),uid);
      assert.deepEqual(call("mail",id),sent);
      const final=call("effects");
      assert.deepEqual(final,{sent:effects.sent,fetched:3});
      results.digital={initial,tasks,mail,sent,status,effects,burst,uid,final};
      console.error("Checking tools");
      const tools=require("./BenchTools.cjs");
      results.tools=tools(call,tasks[0]);
      assert.deepEqual(call("finish").tasks,tasks);
      results.post=tools.final(call,tasks[0]);
      continue;
    }
    const check={quality:"Quality",callback:"Callback",whatsapp:"WhatsApp"}[module];
    assert.ok(check);
    results[module]=require("./Bench"+check+".cjs")(call,id,path.basename(root)==="current");
  }
  results.end=call("status");
  assert.ok(results.end.ready);
  return results;
}
module.exports={verify};
if(require.main===module){
  const target=process.argv[2]==="--callbacks"?"callbacks":"current";
  console.log(JSON.stringify(verify(path.resolve(__dirname,"../../bin/projectpoutine-v2/workbench",target),"qa"+Date.now(),target==="callbacks"?["callback"]:undefined)));
}
