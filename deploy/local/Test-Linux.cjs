"use strict";
// TOP-2. Build and exercise the complete Go application for Linux without
// compiling host binaries or mounting a developer's runtime/credential tree.
const fs = require("node:fs");
const path = require("node:path");
const {execFileSync} = require("node:child_process");
const root = path.resolve(__dirname,"../..");
const cache = path.join(root,".cache");
const modules = path.join(root,"bin/projectpoutine-v2/go-module-cache/cache/download");
const docker = process.platform === "win32" ? ["--context","desktop-linux"] : [];
const options = {cwd:root, windowsHide:true};
// API-1. Reject stale generated artifacts before building the snapshot.
// The Linux go test ./... pass independently inventories the registered routes.
for (const args of [["postman/collection.mjs"],["--test","--test-isolation=none","postman/api.test.mjs"]]) {
  execFileSync(process.execPath,args,{...options,stdio:"inherit"});
}
const files = execFileSync("git",["ls-files","-z","--cached","--others","--exclude-standard","--",
  "cmd","deploy","internal","postman","go.mod","go.sum"],{...options,encoding:"utf8",maxBuffer:8<<20}).split("\0").filter(Boolean);
if (!files.includes("go.mod") || !fs.statSync(modules).isDirectory()) throw Error("Warm the V2 Go module cache first");
fs.mkdirSync(cache,{recursive:true});
if (fs.realpathSync(cache)!==cache) throw Error("Use a local checkout with a dedicated .cache directory");
const source = fs.mkdtempSync(path.join(cache,"linux-qa-"));
try {
  for (const name of files) {
    const file = path.resolve(root,name), copy = path.resolve(source,name);
    if (!copy.startsWith(source+path.sep) || !fs.lstatSync(file).isFile() ||
        !fs.realpathSync(file).startsWith(root+path.sep)) throw Error("Unexpected source file");
    fs.mkdirSync(path.dirname(copy),{recursive:true});
    fs.copyFileSync(file,copy);
  }
  const mount = (src,dst) => "type=bind,src="+src+",dst="+dst+",readonly";
  execFileSync("docker",[...docker,"run","--rm","--pull=never","--network","none",
    "--platform","linux/amd64","--mount",mount(source,"/source"),"--mount",mount(modules,"/deps"),
    "--workdir","/source","-e","GOPROXY=file:///deps","-e","GOTOOLCHAIN=local","-e","GOWORK=off",
    "-e","CGO_ENABLED=0","golang:1.27","sh","-ec",
    "go env GOOS GOARCH && go build ./... && go test ./... && "+
    "go vet ./cmd/events ./cmd/platform ./cmd/taskrouter ./cmd/tenantadmin ./cmd/tenantportal ./cmd/workflow "+
    "./internal/servicehealth ./internal/directory ./internal/workflow ./internal/identity ./internal/operations ./internal/routing"
  ],{...options,stdio:"inherit"});
} finally {
  if (path.dirname(source)===cache && path.basename(source).startsWith("linux-qa-") && fs.realpathSync(source)===source) {
    fs.rmSync(source,{recursive:true,force:true,maxRetries:3});
  }
}
