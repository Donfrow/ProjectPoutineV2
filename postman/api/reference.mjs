import assert from "node:assert/strict";
import {STATUS_CODES} from "node:http";
import {contract} from "./model.mjs";
import {routing} from "./routing.mjs";
import {workflows} from "./workflows.mjs";

export function buildDocument() {
  const api=contract();
  routing(api);
  workflows(api);
  return api.document;
}

function resolve(doc,node) {
  const seen=new Set();
  while (node?.$ref) {
    const key=node.$ref;
    assert.ok(/^#\/components\/(schemas|responses)\/\w+$/.test(key) && !seen.has(key),"Invalid reference "+key);
    seen.add(key);
    node=key.slice(2).split("/").reduce((obj,name)=>obj?.[name],doc);
    assert.ok(node,"Missing "+key);
  }
  return node;
}

// Check examples against the subset used here. Run a full OpenAPI validator
// when changing the vocabulary. Unknown media types require an explicit adapter.
function checkValue(doc,schema,value,where) {
  schema=resolve(doc,schema);
  assert.ok(schema && value!==undefined,"Missing schema or example at "+where);
  if(schema.oneOf) {
    let matches=0;
    for(const item of schema.oneOf) {
      try {checkValue(doc,item,value,where);matches++;}
      catch(error) {if(!(error instanceof assert.AssertionError)) throw error;}
    }
    assert.equal(matches,1,"Invalid variant at "+where);
    return;
  }
  const kind=value===null?"null":Array.isArray(value)?"array":Number.isInteger(value)?"integer":typeof value;
  const types=[schema.type].flat();
  if(schema.type) assert.ok(types.includes(kind)||kind==="integer"&&types.includes("number"),"Wrong example type at "+where);
  if(schema.enum) assert.ok(schema.enum.includes(value),"Unknown choice at "+where);
  if(kind==="object") {
    for(const name of schema.required||[]) assert.ok(Object.hasOwn(value,name),"Missing "+where+"."+name);
    for(const [name,v] of Object.entries(value)) {
      const sub=schema.properties?.[name]??schema.additionalProperties;
      assert.notEqual(sub,false,"Extra property at "+where+"."+name);
      if(sub && sub!==true)checkValue(doc,sub,v,where+"."+name);
    }
  } else if(kind==="array") value.forEach((v,i)=>checkValue(doc,schema.items,v,where+"["+i+"]"));
  if(kind==="string"&&schema.format==="uuid") assert.match(value,/^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/i,where);
  if(kind==="string"&&schema.format==="date-time") assert.ok(Number.isFinite(Date.parse(value)),where);
  if(schema.minimum!==undefined) assert.ok(value>=schema.minimum,where);
  if(schema.maximum!==undefined) assert.ok(value<=schema.maximum,where);
  if(schema.maxLength!==undefined) assert.ok([...value].length<=schema.maxLength,where);
}

export function operations(doc) {
  const routes=new Map(), ids=new Set(), tags=new Set(doc.tags.map(t=>t.name));
  assert.equal(doc.openapi,"3.1.0");
  assert.equal(tags.size,doc.tags.length,"Duplicate purpose");
  function references(item) {
    if(item && typeof item==="object"){
      if(item.$ref)resolve(doc,item);
      Object.values(item).forEach(references);
    }
  }
  references(doc);
  for(const [path,methods] of Object.entries(doc.paths)) {
    assert.match(path,/^\/[^?#\s]+$/);
    for(const [method,op] of Object.entries(methods)) {
      const route=method.toUpperCase()+" "+path;
      assert.ok(["get","post","put","patch","delete","head","options","trace"].includes(method),route);
      assert.ok(op.tags?.length===1 && tags.has(op.tags[0]),"Missing functional group for "+route);
      for(const field of ["operationId","summary","description","x-summary-fr-CA","x-description-fr-CA","x-access"])
        assert.ok(op[field]?.trim(),"Missing "+field+" for "+route);
      assert.ok(!ids.has(op.operationId),"Duplicate operationId "+op.operationId);
      ids.add(op.operationId);
      assert.ok(Array.isArray(op.security),"Missing authentication for "+route);
      const paths=[...path.matchAll(/\{([^}]+)\}/g)].map(m=>m[1]).sort();
      const params=op.parameters||[];
      assert.deepEqual(params.filter(p=>p.in==="path"&&p.required).map(p=>p.name).sort(),paths,"Path parameters for "+route);
      for(const p of params) assert.ok(p.schema && p.description && p.name,route);
      if(op.requestBody || ["post","put","patch"].includes(method)) {
        const media=op.requestBody?.content?.["application/json"];
        checkValue(doc,media?.schema,media?.example,route+" request");
      }
      const codes=Object.keys(op.responses||{});
      assert.ok(codes.some(c=>/^2\d\d$/.test(c)) && codes.some(c=>/^[45]\d\d$/.test(c)),"Missing success or error for "+route);
      for(const code of codes) {
        const response=resolve(doc,op.responses[code]);
        assert.ok(/^[1-5]\d\d$/.test(code)&&response.description?.trim(),"Response description for "+route);
        const media=response.content?.["application/json"];
        if(code!=="204"&&method!=="head")checkValue(doc,media?.schema,media?.example,route+" "+code);
      }
      routes.set(route,op);
    }
  }
  return routes;
}

const pretty=v=>JSON.stringify(v,null,2);
export function reference(doc) {
  const rows=operations(doc);
  const collection={
    info:{name:"Project Poutine V2 | API reference",schema:"https://schema.getpostman.com/json/collection/v2.1.0/collection.json",
      description:"Read-only request and response examples grouped by purpose. Execution is disabled. For the chained disposable test use the task distribution collection."},
    event:[{listen:"prerequest",script:{type:"text/javascript",exec:["pm.execution.skipRequest();"]}}],
    variable:[{key:"baseUrl",value:"https://tenant.example.invalid"}],item:[]
  };
  for(const tag of doc.tags) {
    const folder={name:tag.name,description:tag.description,item:[]};
    const alternate={name:"Destructive and alternate actions",item:[]};
    for(const [route,op] of rows) {
      if(op.tags[0]!==tag.name)continue;
      const [method,path]=route.split(" ");
      const request={method,url:"{{baseUrl}}"+path.replace(/\{([^}]+)\}/g,"{{$1}}"),header:[],
        description:op["x-summary-fr-CA"]+"\n\n"+op.description};
      for(const p of op.parameters||[]) {
        if(p.in==="header")request.header.push({key:p.name,value:p.name==="Origin"?"{{baseUrl}}":"{{"+p.name+"}}"});
        else request.description+="\n\n"+p.in+" · "+p.name+" — "+p.description;
      }
      if(op.requestBody) {
        request.header.push({key:"Content-Type",value:"application/json"});
        request.body={mode:"raw",raw:pretty(op.requestBody.content["application/json"].example)};
      }
      const response=Object.entries(op.responses).map(([code,definition])=>{
        const entry=resolve(doc,definition), content=entry.content?.["application/json"];
        return {name:code+" · "+entry.description,code:Number(code),status:STATUS_CODES[code],
          header:content?[{key:"Content-Type",value:"application/json"}]:[],body:content?pretty(content.example):""};
      });
      const dest=op["x-alternate"]||method==="DELETE"?alternate:folder;
      dest.item.push({name:op.summary,request,response});
    }
    if(alternate.item.length)folder.item.push(alternate);
    assert.ok(folder.item.length,"Empty group "+tag.name);
    collection.item.push(folder);
  }
  return collection;
}
