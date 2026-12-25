"use strict";

// TOP-2, TOP-5. Offline only. The caller controls applying the private workloads
// and switching the tenant gateway, in that order. No credentials are rendered.
const fs = require("node:fs");
const {isDeepStrictEqual} = require("node:util");

const ns = "projectpoutine-v2";
const version = {"projectpoutine.version":"v2"};
const tenant = {"app.kubernetes.io/name":"platform-tenant", ...version};
const postgres = {"app.kubernetes.io/name":"postgres", "app.kubernetes.io/component":"foundation-data"};
const db = new Map([
  ["task-initiator", ["platform-tenant-db","routing"]],
  ["agent-presence", ["platform-tenant-db","routing"]],
  ["admin-history", ["core-history-db","dsn"]],
  ["live-supervision", ["platform-operations-db","supervisor"]],
  ["reporting", ["platform-operations-db","reporting"]],
  ["report-exports", ["core-report-exports-db","dsn"]],
  ["interaction-log", ["core-interaction-log-db","dsn"]],
  ["queue-position", ["platform-tenant-db","routing"]],
  ["schedule", ["core-schedule-db","dsn"]],
  ["worker-pool", ["core-worker-pool-db","dsn"]],
  ["media-library", ["core-media-library-db","dsn"]],
  ["directory", ["core-directory-db","dsn"]],
  ["workflow-preview", []],
  ["queue-insights", ["core-queue-insights-db","dsn"]],
  ["delivery-health", ["core-delivery-health-db","dsn"]],
  ["worker-health", ["core-worker-health-db","dsn"]],
]);

function controllable(name) {
  return ["report-exports","admin-history","live-supervision","reporting","queue-position",
    "workflow-preview","queue-insights","delivery-health","worker-health"].includes(name);
}

function profiles(selection) {
  const list = selection.split(",");
  if (list.some(name=>!db.has(name)) || new Set(list).size !== list.length) {
    throw Error("Choose distinct core service names separated by commas");
  }
  return list;
}

function checkImage(image) {
  if (!/^docker\.io\/projectpoutine-v2\/platform@sha256:[a-f0-9]{64}$/.test(image)) {
    throw Error("Supply the pinned local V2 platform image");
  }
}

const metadata = name => ({name, namespace:ns, labels:version});
const tlsDir = {name:"CORE_TLS_DIR", value:"/core-tls"};
const mount = {name:"core-tls", mountPath:tlsDir.value, readOnly:true};
const volume = name => ({name:mount.name, secret:{secretName:"core-"+name+"-tls", defaultMode:288}});
const secret = (name,source,key) => ({name,valueFrom:{secretKeyRef:{name:source,key}}});
const probe = (path,periodSeconds) => ({httpGet:{scheme:"HTTPS",path,port:"https"}, periodSeconds, timeoutSeconds:2});
const tcp = port => [{protocol:"TCP",port}];
const peer = matchLabels => ({podSelector:{matchLabels}});

function resources(name, image, redundant) {
  if (redundant && !controllable(name)) throw Error("Redundant control requires an eligible service");
  const labels = {"app.kubernetes.io/name":name,"app.kubernetes.io/part-of":"private-core",...version};
  const policy = (suffix,target,rules) => ({
    apiVersion:"networking.k8s.io/v1",kind:"NetworkPolicy",metadata:metadata("core-"+name+"-"+suffix),
    spec:{...peer(target),...rules},
  });
  // Keep each direction independently removable by profile. Do not inherit
  // the base platform's network permissions by sharing its part-of label.
  return [
    policy("private",labels,{
      policyTypes:["Ingress","Egress"],
      ingress:[{from:[peer(tenant)],ports:tcp(8443)}],
      egress:[
        {to:[peer(postgres)],ports:tcp(5432)},
        {to:[{namespaceSelector:{matchLabels:{"kubernetes.io/metadata.name":"kube-system"}},
          ...peer({"k8s-app":"kube-dns"})}],ports:[{protocol:"UDP",port:53},...tcp(53)]},
      ],
    }),
    policy("tenant",tenant,{policyTypes:["Egress"],egress:[{to:[peer(labels)],ports:tcp(8443)}]}),
    policy("postgres",postgres,{policyTypes:["Ingress"],ingress:[{from:[peer(labels)],ports:tcp(5432)}]}),
    {apiVersion:"v1",kind:"Service",metadata:metadata(name),
      spec:{type:"ClusterIP",selector:labels,ports:[{name:"https",port:8443,targetPort:"https"}]}},
    {apiVersion:"apps/v1",kind:"Deployment",metadata:metadata(name),spec:{
      replicas:redundant||name==="report-exports"?2:1,revisionHistoryLimit:2,selector:{matchLabels:labels},
      strategy:{type:"RollingUpdate",rollingUpdate:{maxSurge:1,maxUnavailable:0}},
      template:{metadata:{labels},spec:{
        automountServiceAccountToken:false,enableServiceLinks:false,terminationGracePeriodSeconds:30,
        securityContext:{runAsNonRoot:true,runAsUser:65532,runAsGroup:65532,fsGroup:65532,
          seccompProfile:{type:"RuntimeDefault"}},
        containers:[{
          name,image,imagePullPolicy:"Never",
          env:[{name:"PLATFORM_MODE",value:name},tlsDir,
            secret("CORE_SESSION_DB","core-session-db","dsn"),
            ...(name==="workflow-preview" ? [] : [secret("CORE_DB",...db.get(name))])],
          ports:[{name:"https",containerPort:8443}],
          readinessProbe:probe("/readyz",5),livenessProbe:probe("/healthz",10),
          securityContext:{allowPrivilegeEscalation:false,readOnlyRootFilesystem:true,capabilities:{drop:["ALL"]}},
          resources:{requests:{cpu:"50m",memory:"48Mi"},limits:{cpu:"500m",memory:"192Mi"}},
          volumeMounts:[mount],
        }],
        volumes:[volume(name)],
      }},
    }},
  ];
}

function manifests(selection, image, redundant=false) {
  checkImage(image);
  if (typeof redundant!=="boolean") throw Error("Invalid replica selection");
  return {apiVersion:"v1",kind:"List",items:profiles(selection).flatMap(name=>resources(name,image,redundant))};
}

// Pin the exact Deployment version used to resolve array indexes. Never echo a
// live env array, annotations or kube credentials into a patch or diagnostic.
function tenantGateway(deploy, image) {
  checkImage(image);
  const {metadata:meta,spec:{template:{spec:pod,metadata:{labels}}}} = deploy;
  const [c] = pod.containers;
  if (deploy.apiVersion!=="apps/v1" || deploy.kind!=="Deployment" || meta.namespace!==ns ||
      meta.name!=="platform-tenant" || !meta.uid || !meta.resourceVersion || meta.deletionTimestamp ||
      Object.entries(tenant).some(([k,v])=>labels[k]!==v) || pod.containers.length!==1 ||
      c.name!=="platform" || c.image!==image || c.envFrom?.length ||
      c.env.find(e=>e.name==="PLATFORM_MODE")?.value!=="tenant" ||
      new Set(c.env.map(e=>e.name)).size!==c.env.length) {
    throw Error("Expected the pinned V2 tenant Deployment without ambiguous settings");
  }
  const patch = ["uid","resourceVersion"].map(key=>({op:"test",path:"/metadata/"+key,value:meta[key]}));
  return {pod, c, patch};
}

function gatewayPatch(deploy, selection, image) {
  const {pod,c,patch} = tenantGateway(deploy,image);
  const env = name => c.env.find(e=>e.name===name);
  if (selection!==null) {
    const modes = profiles(selection);
    if (modes.includes("directory") && env("DIRECTORY_DB")) {
      throw Error("Remove the embedded directory login before selecting the private directory");
    }
    if (modes.includes("admin-history") && env("V2_CALLBACK_ALERTS") && env("V2_CALLBACK_ALERTS").value!=="false") {
      throw Error("Keep Admin History embedded while callback alerts are configured");
    }
    if ((modes.includes("live-supervision") || modes.includes("reporting")) && env("CALLBACK_LIFECYCLE_DB")) {
      throw Error("Keep supervision and reporting embedded while callback lifecycle is configured");
    }
  }

  const spec = "/spec/template/spec";
  const app = spec+"/containers/0";
  const current = env("CORE_SERVICES");
  const mounts = c.volumeMounts.filter(m=>m.name===mount.name || m.mountPath===mount.mountPath);
  const volumes = pod.volumes.filter(v=>v.name===mount.name);
  const core = c.env.filter(e=>e.name.startsWith("CORE_"));
  if (!current) {
    if (selection===null || core.length || mounts.length || volumes.length) {
      throw Error("Expected a clean embedded tenant configuration");
    }
    return patch.concat([
      {op:"add",path:spec+"/volumes/-",value:volume("platform-tenant")},
      {op:"add",path:app+"/volumeMounts/-",value:mount},
      {op:"add",path:app+"/env/-",value:tlsDir},
      {op:"add",path:app+"/env/-",value:{name:"CORE_SERVICES",value:selection}},
    ]);
  }

  profiles(current.value);
  if (current.valueFrom || core.length!==2 || !isDeepStrictEqual(env(tlsDir.name),tlsDir) ||
      !isDeepStrictEqual(mounts,[mount]) || !isDeepStrictEqual(volumes,[volume("platform-tenant")])) {
    throw Error("Existing core configuration differs from the managed gateway patch");
  }
  if (selection!==null) {
    patch.push({op:"replace",path:app+"/env/"+c.env.indexOf(current)+"/value",value:selection});
  } else {
    for (const entry of core.reverse()) patch.push({op:"remove",path:app+"/env/"+c.env.indexOf(entry)});
    patch.push({op:"remove",path:app+"/volumeMounts/"+c.volumeMounts.indexOf(mounts[0])},
      {op:"remove",path:spec+"/volumes/"+pod.volumes.indexOf(volumes[0])});
  }
  return patch;
}

if (require.main===module) {
  try {
    const [action,image,selection,...extra] = process.argv.slice(2);
    if (extra.length || !image || !["manifests","redundant","gateway","embedded"].includes(action) ||
        (action==="embedded")!==(selection===undefined)) {
      throw Error("Use manifests IMAGE PROFILES, redundant IMAGE PROFILES, gateway IMAGE PROFILES or embedded IMAGE");
    }
    checkImage(image);
    let result;
    if (action==="manifests" || action==="redundant") result = manifests(selection,image,action==="redundant");
    else {
      let deploy;
      try { deploy = JSON.parse(fs.readFileSync(0,"utf8")); }
      catch { throw Error("Supply the tenant Deployment JSON on standard input"); }
      result = gatewayPatch(deploy,selection ?? null,image);
    }
    console.log(JSON.stringify(result,null,2));
  } catch (error) {
    console.error(error instanceof TypeError ? "Malformed V2 Deployment" : error.message);
    process.exitCode = 1;
  }
}

module.exports = {manifests,gatewayPatch,tenantGateway,controllable};
