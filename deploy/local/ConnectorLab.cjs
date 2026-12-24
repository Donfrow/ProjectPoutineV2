"use strict";
// Local-only operator entry point. Never route user input to a host or shell.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {spawnSync}=require("node:child_process"),{createHash}=require("node:crypto");
const image="postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
const sha=b=>createHash("sha256").update(b).digest("hex");
const wait=ms=>Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,ms);
function docker(args,input){
  const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(DOCKER_|NODE_|LD_|DYLD_)/i.test(k)));
  const p=spawnSync("docker",["--context","desktop-linux",...args],{env,input,encoding:"utf8",timeout:60000,windowsHide:true,maxBuffer:4<<20});
  if(p.status!==0){
    const code=p.stderr?.match(/lab command failed \([\w.*]+\)|ERROR: .{1,100}/)?.[0];
    throw Error("Docker "+args[0]+" failed"+(code?" "+code:""));
  }
  return p.stdout.trim();
}
function guard(r){
  assert.match(r.id,/^[a-f0-9]{64}$/);
  assert.match(r.release,/^[a-f0-9]{64}$/);
  const info=JSON.parse(docker(["inspect","--type","container",r.id]))[0],h=info.HostConfig;
  assert.ok(info.Id===r.id && info.Config.Image===image && info.State.Running &&
    info.Name==="/"+r.name && r.name.startsWith("ppv2-lab-") && info.Config.Labels["ppv2.lab"]===r.release &&
    h.NetworkMode==="none" && !h.Privileged && !h.PublishAllPorts && !Object.keys(h.PortBindings||{}).length &&
    !h.Binds?.length && !h.CapAdd?.length && !h.PidMode);
  assert.deepEqual(info.Mounts.map(m=>[m.Type,m.Destination]).sort(),[["volume","/lab"],["volume","/var/lib/postgresql/data"]]);
  const volumes=info.Mounts.map(m=>m.Name).sort();
  if(r.volumes)assert.deepEqual(volumes,r.volumes);
  return volumes;
}
function exec(r,...args){return docker(["exec","-u","postgres",r.id,...args])}
function check(r){
  guard(r);
  assert.equal(exec(r,"sha256sum","/usr/local/bin/connectorlab").split(" ")[0],r.release);
}
function command(r,...args){
  try{return JSON.parse(exec(r,"/usr/local/bin/connectorlab",...args))}
  catch(e){throw Error(args[0]+" failed. "+e.message)}
}
function daemon(r,name){
  assert.ok(["fixture","serve"].includes(name));
  docker(["exec","-d","-u","postgres",r.id,"sh","-ec",'exec /usr/local/bin/connectorlab "$1" >"/lab/$1.log" 2>&1',"lab",name]);
}
function until(fn,target){
  const end=Date.now()+20000;
  while(Date.now()<end){
    try{const result=fn();if(result)return result}catch{}
    wait(300);
  }
  throw Error("Timed out waiting for "+target);
}
function running(r){
  return exec(r,"sh","-ec",'for f in /proc/[0-9]*/cmdline; do if tr "\\000" " " < "$f" 2>/dev/null | grep -qx "/usr/local/bin/connectorlab serve "; then echo active;fi; done')==="active";
}
function start(r){
  command(r,"effects"); // An absent simulator must never reset the mailbox.
  if(running(r))throw Error("Service already running");
  daemon(r,"serve");
  return until(()=>{const p=command(r,"probe");return p.ready && p},"ready connectors");
}
function stop(r){
  const result=command(r,"stop");
  until(()=>!running(r),"service shutdown");
  return result;
}
function parse(args){
  const [action,id]=args;
  if(["submit","reject","mail","reconcile"].includes(action) && args.length===2 && /^[A-Za-z0-9_-]{1,48}$/.test(id))return args;
  if(args.length===1 && ["start","stop","replace","status","accept","finish","effects","inventory"].includes(action))return args;
  throw Error("Expected status, submit ID, accept, finish, mail ID, replace, reconcile ID, effects, reject ID, inventory, stop or start");
}
function inventory(r){
  const sql="select t.slug,i.id::text,i.state from v2_routing.interactions i join v2_identity.tenants t on t.id=i.tenant_id order by t.slug,i.id";
  const lines=exec(r,"psql","-XqAt","-v","ON_ERROR_STOP=1","-d","ppv2_lab","-c",sql);
  return lines?lines.split(/\r?\n/).map(row=>{const [tenant,task,state]=row.split("|");return {tenant,task,state}}):[];
}
function main(r,args){
  const [action]=parse(args);
  check(r);
  switch(action){
    case "inventory":return inventory(r);
    case "start":return start(r);
    case "stop":return stop(r);
    case "replace":{
      const before=command(r,"probe");
      command(r,"effects");
      stop(r);
      const after=start(r);
      assert.notEqual(before.instance,after.instance);
      return {previous:before.instance,...after};
    }
    default:return command(r,...args);
  }
}
function selected(root,args){
  const r=JSON.parse(fs.readFileSync(path.join(root,"installed.json")));
  assert.equal(sha(fs.readFileSync(__filename)),r.launcher);
  const lock=path.join(root,"busy");
  const fd=fs.openSync(lock,"wx");
  try{return main(r,args)}finally{fs.closeSync(fd);fs.unlinkSync(lock)}
}
module.exports={image,sha,docker,guard,exec,daemon,until,start,stop,parse,main,selected};
if(require.main===module){
  try{console.log(JSON.stringify(selected(__dirname,process.argv.slice(2))))}
  catch(e){console.error(e.message);process.exitCode=1}
}
