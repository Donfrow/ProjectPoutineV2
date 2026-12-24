"use strict";
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {randomBytes,randomUUID}=require("node:crypto"),{execFileSync}=require("node:child_process");
const kit=require("./ConnectorLab.cjs"),{image,docker,guard,sha,exec,until,daemon,main}=kit;
const {locked}=require("./JointRecovery.cjs"),builder=require("./Build-RecoveryKit.cjs");
const base=path.resolve(__dirname,"../../bin/projectpoutine-v2"),root=path.join(base,"connector-lab");
const launcher=path.join(__dirname,"ConnectorLab.cjs");
function build(file,workbench=false){
  const env={...process.env,GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0",GOMODCACHE:path.join(base,"go-module-cache"),
    GOCACHE:path.join(base,"go-cache"),GOPROXY:"off",GOSUMDB:"off",GOTOOLCHAIN:"local",GOENV:"off",GOWORK:"off",GOFLAGS:""};
  execFileSync("go",["build","-tags",workbench?"connectorlab,workbench":"connectorlab","-buildvcs=false","-trimpath","-mod=readonly","-o",file,"./cmd/platform"],
    {env,cwd:path.resolve(__dirname,"../.."),windowsHide:true,stdio:"inherit"});
}
function create(file,ddl,trial){
  const release=sha(fs.readFileSync(file)),name="ppv2-lab-"+(trial?"trial-":"local-")+randomUUID();
  const id=docker(["run","--pull=never","-d","--name",name,"--label","ppv2.lab="+release,
    "--network","none","--memory=1g","--pids-limit=256","--mount","type=volume,destination=/lab",
    "-e","POSTGRES_DB=ppv2_lab","-e","POSTGRES_PASSWORD="+randomBytes(32).toString("hex"),
    image,"-c","listen_addresses="]);
  assert.match(id,/^[a-f0-9]{64}$/);
  const r={id,name,release,launcher:sha(fs.readFileSync(launcher)),schema:sha(ddl)};
  try{
    r.volumes=guard(r);
    exec(r,"sh","-ec",'for i in $(seq 1 60); do if test "$(head -1 /var/lib/postgresql/data/postmaster.pid)" = 1 && pg_isready -U postgres; then exit 0; fi; sleep .5; done; exit 1');
    docker(["exec","-i",id,"psql","-XqAt","-U","postgres","-d","ppv2_lab","-v","ON_ERROR_STOP=1"],
      "SET client_min_messages=warning; CREATE ROLE v2_schema_owner NOLOGIN; CREATE ROLE v2_operator LOGIN; CREATE ROLE v2_identity LOGIN; CREATE ROLE v2_routing LOGIN; CREATE ROLE v2_workflow NOLOGIN; CREATE ROLE v2_sms NOLOGIN; CREATE ROLE v2_event_relay NOLOGIN; CREATE ROLE v2_event_projector NOLOGIN; CREATE ROLE v2_ops_reporting NOLOGIN;\n"+ddl);
    docker(["cp",file,id+":/usr/local/bin/connectorlab"]);
    docker(["exec",id,"sh","-ec","chown postgres /lab; chmod 700 /lab; chmod 755 /usr/local/bin/connectorlab"]);
    daemon(r,"fixture");
    until(()=>{exec(r,"test","-s","/lab/lab.json");return true},"simulator initialization");
    docker(["exec",id,"psql","-XqAt","-U","postgres","-d","ppv2_lab","-v","ON_ERROR_STOP=1","-c","ALTER ROLE v2_operator NOLOGIN"]);
    main(r,["start"]);
    return r;
  }catch(e){
    for(const log of ["fixture","serve"]){
      try{console.error(log,exec(r,"cat","/lab/"+log+".log").match(/lab command failed \([\w.*]+\)/)?.[0]||"no failure code")}catch{}
    }
    docker(["rm","-fv",id]);
    throw e;
  }
}
function exercise(call,id){
  const start=call("status");
  assert.deepEqual(start.connectors,["ready","ready","ready"]);
  assert.equal(call("reject",id).rejected,true);
  assert.equal(call("submit",id).replay,false);
  const first=call("accept"),mail=call("mail",id);
  assert.equal(mail.status,"unknown");
  assert.equal(new Set(first.tasks).size,2);
  const before=call("inventory");
  assert.deepEqual(before.map(x=>x.tenant),["alpha","beta","mail"]);
  assert.deepEqual(before.map(x=>x.task),[...first.tasks,mail.task]);
  assert.ok(before.every(x=>x.state==="active"));
  const replacement=call("replace");
  assert.equal(replacement.previous,start.instance);
  assert.ok(replacement.ready && replacement.instance!==start.instance);
  assert.equal(call("submit",id).replay,true);
  assert.deepEqual(call("accept"),first);
  assert.deepEqual(call("mail",id),mail);
  assert.deepEqual(call("inventory"),before);
  const sent=call("reconcile",id);
  assert.equal(sent.status,"sent");
  assert.equal(sent.messageHash,mail.messageHash);
  assert.equal(sent.task,mail.task);
  assert.deepEqual(call("mail",id),sent);
  const effects=call("effects");
  assert.deepEqual(effects,{fetched:1,sent:1});
  const done=call("finish");
  assert.equal(done.finished,true);
  assert.deepEqual(done.tasks,first.tasks);
  const end=call("inventory");
  assert.deepEqual(end.map(x=>x.state),["completed","completed","active"]);
  return {start,negativeProbes:true,before,mail,replacement,replayPreserved:true,sent,effects,end,at:new Date().toISOString()};
}
function install(){
  assert.ok(process.argv.length===2 || (process.argv.length===3 && process.argv[2]==="--test"));
  const test=process.argv[2]==="--test";
  fs.mkdirSync(root,{recursive:true});
  locked(root,()=>{
    const record=path.join(root,"installed.json"),entry=path.join(root,"ConnectorLab.cjs");
    if(!test && (fs.existsSync(record)||fs.existsSync(entry)))throw Error("Existing installation preserved");
    const stage=fs.mkdtempSync(path.join(root,".build-"));
    try{
      const file=path.join(stage,"connectorlab"),ddl=builder.schema(true,false);
      build(file);
      const r=create(file,ddl,true);
      let candidate;
      try{
        candidate=exercise((...a)=>main(r,a),"candidate");
        assert.ok(main(r,["stop"]).stopped);
        assert.ok(main(r,["start"]).ready);
      }finally{guard(r);docker(["rm","-fv",r.id])}
      if(test){console.log(JSON.stringify({release:r.release,candidate}));return}
      const deployed=create(file,ddl,false);
      // Keep the live endpoint private to the installer until the operator
      // entry point has passed the same checks against persistent storage.
      const pending=path.join(stage,"ConnectorLab.cjs");
      let installed;
      try{
        fs.writeFileSync(path.join(stage,"installed.json"),JSON.stringify(deployed),{flag:"wx",flush:true});
        fs.copyFileSync(launcher,pending,fs.constants.COPYFILE_EXCL);
        installed=exercise((...a)=>JSON.parse(execFileSync(process.execPath,[pending,...a],{windowsHide:true,encoding:"utf8",timeout:90000})),"installed");
        fs.renameSync(path.join(stage,"installed.json"),record);
        fs.renameSync(pending,entry);
      }catch(e){
        guard(deployed);
        docker(["stop",deployed.id]);
        fs.writeFileSync(path.join(root,"failed-"+deployed.id+".json"),JSON.stringify(deployed),{flag:"wx"});
        throw e;
      }
      console.log(JSON.stringify({release:deployed.release,schema:deployed.schema,launcher:deployed.launcher,container:deployed.id,candidate,installed}));
    }finally{fs.rmSync(stage,{force:true,recursive:true})}
  });
}
module.exports={exercise,create,build};
if(require.main===module)install();
