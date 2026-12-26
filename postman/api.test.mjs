import {readFileSync} from "node:fs";
import {test} from "node:test";
import assert from "node:assert/strict";
import {buildDocument,operations,reference} from "./api/reference.mjs";

const read=name=>JSON.parse(readFileSync(new URL(name,import.meta.url),"utf8"));
const sample=doc=>doc.paths["/api/admin/workflows/{id}/runs"].post;
const mutate=(fn,problem)=>{
  const doc=buildDocument();
  fn(sample(doc),doc);
  assert.throws(()=>operations(doc),problem);
};

test("API-1 each operation has one matching Postman request with the documented responses",()=>{
  const doc=read("./openapi.json"), rows=operations(doc);
  const collection=read("./ProjectPoutineV2.API.postman_collection.json");
  assert.deepEqual(doc,buildDocument());
  assert.deepEqual(collection,reference(doc));
  assert.deepEqual(collection.event[0].script.exec,["pm.execution.skipRequest();"]);
  for(const group of collection.item) {
    for(const {request,response,name} of group.item.flatMap(entry=>entry.item??[entry])) {
      const key=request.method+" "+request.url.replace("{{baseUrl}}","").replace(/\{\{(\w+)\}\}/g,"{$1}");
      const op=rows.get(key);
      assert.equal(op?.tags[0],group.name,key);
      assert.equal(op.summary,name);
      assert.deepEqual(response.map(r=>String(r.code)),Object.keys(op.responses));
      for(const r of response) if(r.body) JSON.parse(r.body);
      rows.delete(key);
    }
  }
  assert.equal(rows.size,0);
});

test("API-1 reject missing groups, translations, permissions, parameters and response contracts",()=>{
  mutate(op=>op.tags=["POST"],/functional group/);
  mutate(op=>delete op["x-summary-fr-CA"],/x-summary/);
  mutate(op=>delete op.security,/authentication/);
  mutate(op=>op.parameters=[],/Path parameters/);
  mutate(op=>op.operationId="signIn",/Duplicate operationId/);
  mutate(op=>delete op.responses[201],/Missing success/);
  mutate(op=>op.responses={201:op.responses[201]},/Missing success/);
  mutate((_,doc)=>delete doc.components.schemas.Run,/Missing #/);
  mutate(op=>delete op.requestBody.content["application/json"].example.requestId,/Missing POST/);
  mutate(op=>op.responses[201].content["application/json"].example.revision="1",/Wrong example type/);
});

test("API-1 changing a documented response also changes the grouped reference",()=>{
  const doc=buildDocument();
  sample(doc).responses[409]={description:"Revision conflict",content:{"application/json":{
    schema:{$ref:"#/components/schemas/Problem"},example:{error:"Reload active revision"}}}};
  const row=reference(doc).item.find(g=>g.name==="Workflow tests").item.find(r=>r.name===sample(doc).summary);
  assert.equal(JSON.parse(row.response.find(r=>r.code===409).body).error,"Reload active revision");
});

test("API-1 keep signed-in runner prerequisites, polling names and order across folders",()=>{
  const runner=read("./ProjectPoutineV2.postman_collection.json");
  const requests=runner.item.flatMap(g=>g.item);
  assert.equal(requests.length,25);
  assert.equal(new Set(requests.map(r=>r.name)).size,requests.length);
  assert.equal(requests[0].name,"Sign in as admin");
  assert.equal(requests[10].name,"Sign in as agent");
  assert.equal(requests.at(-1).name,"Sign out agent");
  assert.match(runner.event[0].script.exec.join("\n"),/testTenant/);
  for(const row of requests) {
    assert.ok(row.request.description);
    assert.ok(row.event.some(e=>e.listen==="test"));
    assert.ok(row.request.url.startsWith("{{origin}}/api/"));
  }
});
