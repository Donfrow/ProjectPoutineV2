"use strict";

// GWY-2. Offline JSON Patch only. Supply the current Deployment on stdin.
// First enable ticketed polling. Rollback leaves that fallback intact.
const {readFileSync} = require("node:fs");
const {isDeepStrictEqual: same} = require("node:util");
const {tenantGateway} = require("./CoreServices.cjs");

const env = {name:"V2_WORKSPACE_SIGNING_KEY_FILE", value:"/workspace-keys/current"};
const name = "workspace-stream-signing";
const mount = {name, mountPath:"/workspace-keys", readOnly:true};
const volume = {name, secret:{secretName:name, defaultMode:288, items:[{key:"current", path:"current"}]}};
const updates = {name:"V2_WORKSPACE_UPDATES", value:"true"};

function streamPatch(deploy, image, mode) {
  const {pod,c,patch} = tenantGateway(deploy,image);
  const spec = "/spec/template/spec";
  const app = spec+"/containers/0";
  const settings = c.env.filter(e=>e.name.startsWith("V2_WORKSPACE_"));
  const mounts = c.volumeMounts.filter(m=>m.name===name || m.mountPath==="/" ||
    m.mountPath===mount.mountPath || m.mountPath.startsWith(mount.mountPath+"/"));
  const volumes = pod.volumes.filter(v=>v.name===name || v.secret?.secretName===name ||
    v.projected?.sources?.some(s=>s.secret?.name===name));
  if (mode==="tickets" && !settings.length && !mounts.length && !volumes.length) {
    return patch.concat({op:"add",path:app+"/env/-",value:structuredClone(updates)});
  }
  if (mode==="stream" && same(settings,[updates]) && !mounts.length && !volumes.length &&
      pod.securityContext?.fsGroup===65532 && !pod.initContainers?.length) {
    return patch.concat([
      {op:"add",path:spec+"/volumes/-",value:structuredClone(volume)},
      {op:"add",path:app+"/volumeMounts/-",value:structuredClone(mount)},
      {op:"add",path:app+"/env/-",value:structuredClone(env)},
    ]);
  }
  if (mode==="poll" && same(settings,[updates,env]) && same(volumes,[volume]) && same(mounts,[mount])) {
    return patch.concat([
      {op:"remove",path:app+"/env/"+c.env.indexOf(settings[1])},
      {op:"remove",path:app+"/volumeMounts/"+c.volumeMounts.indexOf(mounts[0])},
      {op:"remove",path:spec+"/volumes/"+pod.volumes.indexOf(volumes[0])},
    ]);
  }
  if (mode==="off" && same(settings,[updates]) && !mounts.length && !volumes.length) {
    return patch.concat({op:"remove",path:app+"/env/"+c.env.indexOf(settings[0])});
  }
  throw Error("Invalid mode, unexpected workspace settings or unsafe key mount");
}

if (require.main===module) {
  try {
    const [mode,image,...rest] = process.argv.slice(2);
    if (!image || rest.length) throw Error();
    console.log(JSON.stringify(streamPatch(JSON.parse(readFileSync(0,"utf8")),image,mode),null,2));
  } catch {
    console.error("Expected tickets|stream|poll|off IMAGE and a matching V2 tenant Deployment on stdin");
    process.exitCode = 1;
  }
}
module.exports = {streamPatch};
