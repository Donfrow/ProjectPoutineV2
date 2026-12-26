// Optional API-1 local smoke test. No external site or running tenant needed.
import assert from "node:assert/strict";
import {execFile} from "node:child_process";
import {once} from "node:events";
import {mkdirSync,mkdtempSync,realpathSync,rmSync} from "node:fs";
import {fileURLToPath} from "node:url";
import {promisify} from "node:util";
import {viewer} from "./swagger.mjs";
import {buildDocument,operations} from "./api/reference.mjs";

const cache=fileURLToPath(new URL("../.cache",import.meta.url));
mkdirSync(cache,{recursive:true});
assert.equal(realpathSync(cache),cache);
const app=viewer();
const dir=mkdtempSync(cache+"/swagger-qa-");
try {
  app.listen(0,"127.0.0.1");
  await once(app,"listening");
  const origin="http://127.0.0.1:"+app.address().port;
  for(const path of ["/api/admin","/package.json","/api/remaining.json","/?url=untrusted"]) {
    assert.equal((await fetch(origin+path)).status,404);
  }
  const chrome=process.env.POUTINE_TEST_CHROME||"C:/Program Files/Google/Chrome/Application/chrome.exe";
  const {stdout,stderr}=await promisify(execFile)(chrome,["--headless=new","--no-first-run","--disable-sync","--enable-logging=stderr",
    "--disable-background-networking","--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1","--user-data-dir="+dir,
    "--virtual-time-budget=4000","--dump-dom",origin+"/"],{windowsHide:true,timeout:25000,maxBuffer:8<<20});
  const document=buildDocument();
  if(!stdout.includes(document.tags[0].name))console.error(stdout.slice(-900),stderr.slice(-1200));
  for(const tag of document.tags) assert.ok(stdout.includes(tag.name),tag.name);
  for(const {operationId} of operations(document).values())assert.ok(stdout.includes(operationId),operationId);
  assert.ok(!stdout.includes('class="try-out__btn"'));
  console.log("Swagger UI displayed every functional group and operation on loopback.");
} finally {
  app.close();
  app.closeAllConnections();
  if(realpathSync(dir).replaceAll("\\","/")===dir.replaceAll("\\","/"))rmSync(dir,{recursive:true,force:true,maxRetries:4});
}
