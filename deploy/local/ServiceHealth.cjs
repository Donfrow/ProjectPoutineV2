"use strict";

// OPC-6. Render an opt-in patch for exactly one reviewed Deployment. No
// cluster access, administrator credentials or live environment values.
const { readFileSync } = require("node:fs");
const { isDeepStrictEqual: same } = require("node:util");
const { manifests, controllable } = require("./CoreServices.cjs");
const ns = "projectpoutine-v2";
const app = "app.kubernetes.io/name";
const version = {"projectpoutine.version":"v2"};
const target = "/spec/template/spec/containers/0";
const probePath = target+"/readinessProbe/failureThreshold";
const hosts = new Map([
  ["platform-system", ["platform-system","platform","platform","PLATFORM_MODE","system"]],
  ["platform-tenant", ["platform-tenant","platform","platform","PLATFORM_MODE","tenant"]],
  ["task-router", ["taskrouter","task-router","task-router"]],
  ["history-relay", ["events-relay","events","events","EVENT_MODE","relay"]],
  ["history-projector", ["events-projector","events","events","EVENT_MODE","projector"]],
  ["tenant-admin-setup", ["tenantadmin","tenantadmin","setup"]],
  ["workflow", ["workflow","workflow","workflow"]],
]);

function settings(service, supervised) {
  const field = (name,fieldPath)=>({name,valueFrom:{fieldRef:{apiVersion:"v1",fieldPath}}});
  const env = [
    field("V2_POD_UID","metadata.uid"), field("V2_POD_NAME","metadata.name"),
    {name:"V2_SERVICE_HEALTH_DB",valueFrom:{secretKeyRef:{name:"service-health-"+service,key:"dsn"}}},
  ];
  if (supervised) env.push({name:"V2_HEALTH_SUPERVISED",value:"true"});
  return env;
}

function supervisedOK(spec, pod, c) {
  const strategy = spec.strategy;
  const probe = (p,path) => p?.httpGet?.scheme==="HTTPS" && p.httpGet.path===path &&
    p.httpGet.port==="https" && !p.httpGet.host && !p.httpGet.httpHeaders?.length;
  // Withdraw the endpoint on the first missed 5s probe during the 7s drain.
  return Number.isSafeInteger(spec.replicas) && spec.replicas>=2 &&
    strategy?.type==="RollingUpdate" && strategy.rollingUpdate?.maxUnavailable===0 &&
    (pod.terminationGracePeriodSeconds??30)>=20 &&
    probe(c.readinessProbe,"/readyz") && c.readinessProbe.periodSeconds===5 &&
    [1,2].includes(c.readinessProbe.timeoutSeconds) && [undefined,3].includes(c.readinessProbe.failureThreshold) &&
    probe(c.livenessProbe,"/healthz") && !c.lifecycle && !c.startupProbe;
}

function servicePatch(deploy,image,mode) {
  const {metadata:meta,spec} = deploy;
  const {metadata:{labels},spec:pod} = spec.template;
  const [c] = pod.containers;
  const name = meta.name;
  const host = hosts.get(name);
  if (!host) {
    if (!/^[a-z][a-z-]*$/.test(name) || labels["app.kubernetes.io/part-of"]!=="private-core") {
      throw Error("Unrecognized service");
    }
    manifests(name,image); // Use the exact same private profile and pin allowlist.
  }
  const [service,repository,container,flag,value] = host ?? [name,"platform",name,"PLATFORM_MODE",name];
  const env = c.env ?? [];
  const security = c.securityContext;
  if (!["monitor","supervise","off"].includes(mode) ||
      deploy.apiVersion!=="apps/v1" || deploy.kind!=="Deployment" || meta.namespace!==ns || meta.deletionTimestamp ||
      !/^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(meta.uid) || !/^[1-9][0-9]*$/.test(meta.resourceVersion) ||
      meta.labels?.["projectpoutine.version"]!=="v2" || labels["projectpoutine.version"]!=="v2" ||
      labels[app]!==name || spec.selector.matchLabels?.[app]!==name ||
      !image?.startsWith("docker.io/projectpoutine-v2/"+repository+"@") || !/@sha256:[a-f0-9]{64}$/.test(image) ||
      image.split("@").length!==2 || c.image!==image || pod.containers.length!==1 || c.name!==container ||
      pod.initContainers?.length || c.envFrom?.length || c.args?.length || c.command?.length ||
      (pod.restartPolicy??"Always")!=="Always" || pod.automountServiceAccountToken!==false ||
      pod.securityContext?.runAsNonRoot!==true || security?.allowPrivilegeEscalation!==false ||
      security.readOnlyRootFilesystem!==true || !security.capabilities?.drop?.includes("ALL") || security.privileged ||
      new Set(env.map(e=>e.name)).size!==env.length || (flag && !same(env.find(e=>e.name===flag), {name:flag,value}))) {
    throw Error("Expected an unambiguous pinned V2 Deployment");
  }
  const patch = ["uid","resourceVersion"].map(k=>({op:"test",path:"/metadata/"+k,value:meta[k]}));
  const managed = env.filter(e=>/^V2_(POD_|SERVICE_HEALTH|HEALTH_)/.test(e.name));
  if (mode==="off") {
    const supervised = managed.some(e=>e.name==="V2_HEALTH_SUPERVISED");
    if (!same(managed,settings(service,supervised)) ||
        (supervised && (!controllable(service) || c.readinessProbe?.failureThreshold!==1))) {
      throw Error("Reporter settings differ from the managed patch");
    }
    if (supervised) patch.push({op:"remove",path:probePath}); // restore kubelet default of three
    if (env.length===managed.length) patch.push({op:"remove",path:target+"/env"});
    else for (const item of managed.reverse()) patch.push({op:"remove",path:target+"/env/"+env.indexOf(item)});
    return patch;
  }
  if (managed.length || env.some(e=>e.valueFrom?.secretKeyRef?.name?.startsWith("service-health-"))) {
    throw Error("Reporter settings already exist or overlap");
  }
  if (mode==="supervise") {
    if (!controllable(service) || !supervisedOK(spec,pod,c)) throw Error("Lifecycle controls require an eligible, redundant deployment with verified probes");
    patch.push({op:"add",path:probePath,value:1});
  }
  const vars = settings(service,mode==="supervise");
  if (!c.env) patch.push({op:"add",path:target+"/env",value:vars});
  else for (const item of vars) patch.push({op:"add",path:target+"/env/-",value:item});
  return patch;
}

// The preview host normally has no egress. Remove both additive policies
// after withdrawing its reporter. Its original deny policy stays intact.
function workflowAccess() {
  const workflow = {[app]:"workflow",...version};
  const db = {[app]:"postgres","app.kubernetes.io/component":"foundation-data"};
  const peer = matchLabels=>({podSelector:{matchLabels}});
  const tcp = port=>({protocol:"TCP",port});
  const policy = (suffix,who,rules)=>({
    apiVersion:"networking.k8s.io/v1",kind:"NetworkPolicy",
    metadata:{namespace:ns,name:"service-health-workflow-"+suffix,labels:version},
    spec:{...peer(who),...rules},
  });
  return {apiVersion:"v1",kind:"List",items:[
    policy("out",workflow,{policyTypes:["Egress"],egress:[
      {to:[peer(db)],ports:[tcp(5432)]},
      {to:[{namespaceSelector:{matchLabels:{"kubernetes.io/metadata.name":"kube-system"}},...peer({"k8s-app":"kube-dns"})}],
        ports:[tcp(53),{protocol:"UDP",port:53}]},
    ]}),
    policy("in",db,{policyTypes:["Ingress"],ingress:[{from:[peer(workflow)],ports:[tcp(5432)]}]}),
  ]};
}

if (require.main===module) {
  try {
    const [mode,image,...extra]=process.argv.slice(2);
    if (extra.length || (mode==="workflow-access" ? image!==undefined : !image)) throw Error();
    const result=mode==="workflow-access" ? workflowAccess() : servicePatch(JSON.parse(readFileSync(0,"utf8")),image,mode);
    console.log(JSON.stringify(result,null,2));
  } catch {
    console.error("Expected workflow-access or monitor|supervise|off IMAGE with a matching V2 Deployment on stdin");
    process.exitCode=1;
  }
}
module.exports={servicePatch,workflowAccess};
