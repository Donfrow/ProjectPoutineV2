"use strict";
// Offline Linux operator binary only. This does not modify the active cluster.
const fs = require("node:fs");
const path = require("node:path");
const { createHash } = require("node:crypto");
const { execFileSync } = require("node:child_process");
const root = path.resolve(__dirname, "../..");
const cache = path.join(root, "bin/projectpoutine-v2");
const dest = path.join(cache, "statebackup");
const env = {
  ...process.env, GOOS:"linux", GOARCH:"amd64", CGO_ENABLED:"0",
  GOMODCACHE:path.join(cache,"go-module-cache"), GOCACHE:path.join(cache,"go-cache"),
  GOPROXY:"off", GOSUMDB:"off", GOTOOLCHAIN:"local", GOENV:"off", GOWORK:"off", GOFLAGS:""
};
if (process.argv.length !== 2) throw Error("No installer arguments expected");
fs.mkdirSync(dest, {recursive:true, mode:0o700});
if (path.relative(dest, fs.realpathSync.native(dest)) !== "") throw Error("Unexpected installation path");
const stage = fs.mkdtempSync(path.join(dest, ".build-"));
const candidate = path.join(stage, "statebackup");
const installed = path.join(dest, "statebackup");
const digest = file => createHash("sha256").update(fs.readFileSync(file)).digest("hex");
try {
  execFileSync("go", ["build", "-mod=readonly", "-trimpath", "-buildvcs=false",
    "-o", candidate, "./cmd/statebackup"], {cwd:root, env, windowsHide:true, stdio:"inherit"});
  const sha256 = digest(candidate);
  fs.renameSync(candidate, installed);
  if (digest(installed) !== sha256) throw Error("Installed binary mismatch");
  console.log(JSON.stringify({binary:path.relative(root, installed), platform:"linux/amd64", sha256}));
} finally {
  fs.rmSync(candidate, {force:true});
  fs.rmdirSync(stage);
}
