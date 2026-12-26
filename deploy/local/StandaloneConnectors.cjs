"use strict";
// Offline render only. Never fetch credentials, apply a manifest, or resolve a
// hostname here. The explicit startup switch controls whether this is used.
const fs = require("node:fs");
const path = require("node:path");
const {createHash} = require("node:crypto");
const {isIPv4} = require("node:net");

const tenantDigest = "fe65797b35154e2f7de977778701bf5f4b2d522d0509e502910651676a4fd12d";

function connectorAddress(value) {
  if (!isIPv4(value)) throw Error("Expected one canonical public IPv4 address per connector flag");
  const [a,b,c] = value.split(".").map(Number);
  if (a===0 || a===10 || a===127 || a>=224 ||
      a===100 && b>=64 && b<=127 ||
      a===169 && b===254 ||
      a===172 && b>=16 && b<=31 ||
      a===192 && (b===168 || b===0 && (c===0 || c===2) || b===88 && c===99) ||
      a===198 && (b===18 || b===19 || b===51 && c===100) ||
      a===203 && b===0 && c===113) {
    throw Error("Non-public connector address refused");
  }
  return value;
}

function parse(args) {
  const [mode,...values] = args;
  if (!["--enable","--disable"].includes(mode) || mode==="--disable" && values.length ||
      values.length%2 || values.length>96) {
    throw Error("Use --enable [--imaps IPv4] [--smtps IPv4] [--whatsapp IPv4] or --disable");
  }
  const ports = new Map([[993,new Set()],[465,new Set()],[443,new Set()]]);
  for(let i=0;i<values.length;i+=2) {
    const port = values[i]==="--imaps" ? 993 : values[i]==="--smtps" ? 465 : values[i]==="--whatsapp" ? 443 : null;
    if (!port) throw Error("Unsupported connector flag");
    const set=ports.get(port);
    set.add(connectorAddress(values[i+1]));
    if (set.size>16) throw Error("Maximum of 16 connector addresses per protocol");
  }
  return {enabled:mode==="--enable",ports};
}

function policy(ports) {
  // NetworkPolicies are additive. Scope each /32 only to its selected TCP
  // port, and replace the whole egress list even when removing the last pin.
  const rules=[];
  for(const [port,addresses] of ports) {
    if(!addresses.size)continue;
    rules.push("    - to:");
    for(const addr of [...addresses].sort()) rules.push("        - ipBlock: {cidr: "+addr+"/32}");
    rules.push("      ports:", "        - {protocol: TCP, port: "+port+"}");
  }
  return [
    "apiVersion: networking.k8s.io/v1",
    "kind: NetworkPolicy",
    "metadata:",
    "  name: platform-connectors-mail",
    "  namespace: projectpoutine-v2",
    "  labels: {projectpoutine.version: v2}",
    "spec:",
    "  podSelector:",
    "    matchLabels: {app.kubernetes.io/name: platform-tenant, projectpoutine.version: v2, projectpoutine.connectors: enabled}",
    "  policyTypes: [Egress]",
    rules.length ? "  egress:" : "  egress: []",
    ...rules,
    ""
  ].join("\n");
}

// A standalone claim, not tied to the pod or Deployment by owner references.
// Retain it across disable/re-enable. Never delete this claim during rollback.
const pvc=[
  "apiVersion: v1",
  "kind: PersistentVolumeClaim",
  "metadata:",
  "  name: platform-connectors-state",
  "  namespace: projectpoutine-v2",
  "  labels: {projectpoutine.version: v2}",
  "spec:",
  "  accessModes: [ReadWriteOnce]",
  "  resources:",
  "    requests: {storage: 1Gi}",
  ""
].join("\n");

function inject(tenant) {
  // Reviewed base has one replica, one non-root container, fsGroup 65532,
  // no automounted API token and read-only root. Refuse template drift.
  if(createHash("sha256").update(tenant).digest("hex")!==tenantDigest)
    throw Error("Review the changed tenant deployment before rendering connector mounts");
  return tenant
    .replace("  replicas: 1\n","  replicas: 1\n  strategy: {type: Recreate, rollingUpdate: null}\n")
    .replace("platform, projectpoutine.version: v2}","platform, projectpoutine.version: v2, projectpoutine.connectors: enabled}")
    .replace("          env:\n",[
      "          env:",
      "            - {name: V2_CONNECTOR_CONFIG, value: /etc/poutine-connectors/connectors.json}",
      "            - {name: V2_CONNECTOR_STATE, value: /var/lib/poutine-connectors}",
      ""
    ].join("\n"))
    .replace("          volumeMounts:\n",[
      "          volumeMounts:",
      "            - {name: connectors-config, mountPath: /etc/poutine-connectors, readOnly: true}",
      "            - {name: connectors-state, mountPath: /var/lib/poutine-connectors, readOnly: false}",
      ""
    ].join("\n"))
    .replace("      volumes:\n",[
      "      volumes:",
      "        - name: connectors-config",
      "          secret:",
      "            secretName: platform-connectors",
      "            optional: false",
      "            defaultMode: 288",
      "            items:",
      "              - {key: connectors.json, path: connectors.json}",
      "        - name: connectors-state",
      "          persistentVolumeClaim: {claimName: platform-connectors-state}",
      ""
    ].join("\n"));
}

function render(source,args) {
  const {enabled,ports}=parse(args);
  const docs=source.replace(/\r\n/g,"\n").split(/^---\n/m);
  const tenants=docs.filter(d=>d.startsWith("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: platform-tenant\n"));
  if(tenants.length!==1 || /platform-connectors|V2_CONNECTOR_|projectpoutine\.connectors/.test(source))
    throw Error("Expected exactly one unmodified V2 tenant Deployment");
  const index=docs.indexOf(tenants[0]);
  if(enabled) {
    docs[index]=inject(tenants[0]);
    docs.unshift(pvc);
  }
  docs.unshift(policy(ports));
  return docs.join("---\n");
}
module.exports={render};
if(require.main===module) {
  try{
    const base=fs.readFileSync(path.join(__dirname,"platform.yaml"),"utf8");
    process.stdout.write(render(base,process.argv.slice(2)));
  }catch(e){
    console.error("Connector template refused: "+e.message);
    process.exitCode=1;
  }
}
