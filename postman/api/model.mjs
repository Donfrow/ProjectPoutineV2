// API-1. Shared OpenAPI 3.1 components. Changes belong with the operation
// that owns the behavior. No deployment configuration or live examples.
import assert from "node:assert/strict";

export const text = {type:"string"}, flag = {type:"boolean"}, integer = {type:"integer",format:"int64"};
export const uuid = {...text,format:"uuid"}, date = {...text,format:"date-time"};
export const list = items => ({type:"array",items});
export const object = (properties,required=Object.keys(properties)) => ({
  type:"object",properties,...(required.length ? {required} : {})
});
export const ref = name => ({$ref:"#/components/schemas/"+name});
export const id = "22222222-2222-4222-8222-222222222222";
export const actor = "33333333-3333-4333-8333-333333333333";
export const when = "2026-12-07T15:00:00Z";
export const json = (schema,example) => ({"application/json":{schema,example}});
export const reply = (description,schema,example) => ({description,content:json(schema,example)});

const errors = {
  400:["Correct malformed JSON, fields or query parameters.","request is not valid JSON for this action"],
  401:["Sign in again. The credentials or session are invalid.","Sign in again."],
  403:["Check the role, owner, host and Origin before retrying.","access denied"],
  404:["Refresh the identifiers in the current tenant.","this work item or resource is unavailable"],
  408:["The operation exceeded its deadline. Inspect the result before retrying.","request timeout"],
  409:["Refresh the revision or reconcile the previous request before retrying.","the request conflicts with current work. Refresh and try again"],
  413:["Reduce the request size.","request is too large"],
  415:["Send Content-Type application/json.","send an application/json request"],
  422:["Correct invalid values or graph issues before resubmission.","invalid input"],
  429:["Respect Retry-After when present. Reuse the same request identity.","too many requests"],
  503:["Service unavailable. Verify state before retrying a write.","request could not be completed. Try again"]
};

export const groups = {
  "Sign-in and sessions":"Connexion et sessions",
  "Queues and membership":"Files et affectations",
  "Interaction intake":"Réception des interactions",
  "Agent availability":"Disponibilité des agents",
  "Offer handling":"Traitement des offres",
  "Tenant settings":"Paramètres du locataire",
  "Workflow design":"Conception des flux",
  "Workflow tests":"Essais des flux"
};

export function contract() {
  const document = {
    openapi:"3.1.0",
    info:{title:"Project Poutine V2",version:"2.0.0",
      description:"Reviewed V2 operations by purpose. See api/remaining.json for earlier routes awaiting documentation. Examples use synthetic data. Use a disposable tenant only."},
    servers:[{url:"https://tenant.example.invalid",description:"Replace with the authorized tenant HTTPS origin."}],
    tags:Object.entries(groups).map(([name,fr])=>({name,description:fr})),
    paths:{},components:{
      securitySchemes:{session:{type:"apiKey",in:"cookie",name:"__Host-poutinev2",description:"Secure session from tenant sign-in. Never copy a live cookie into documentation."}},
      schemas:{Problem:object({error:text})},
      responses:Object.fromEntries(Object.entries(errors).map(([code,[description,error]])=>
        ["Error"+code,reply(description,ref("Problem"),{error})]))
    }
  };
  function operation(group,route,operationId,summary,summaryFR,description,descriptionFR,options) {
    const [method,path]=route.split(" ");
    const {role,body,example,responses,failures=[],parameters=[],setup=false,limit=16384,alternate=false}=options;
    assert.ok(groups[group] && role && path && method && responses,route);
    const item=document.paths[path]??={};
    const verb=method.toLowerCase();
    assert.ok(!item[verb],"Duplicate route "+route);
    const params=[...parameters];
    if(method!=="GET") params.push({name:"Origin",in:"header",required:true,schema:text,
      description:"Exact HTTPS origin of the current tenant. No trailing slash."});
    const codes=new Set([403,503,...failures]);
    if(role!=="Public") codes.add(401);
    if(body) for(const code of setup?[400]:[400,413,415]) codes.add(code);
    const outcomes=Object.fromEntries([...codes].map(n=>[n,{$ref:"#/components/responses/Error"+n}]));
    item[verb]={
      operationId,tags:[group],summary,"x-summary-fr-CA":summaryFR,
      description:description+"\n\n**Français (Canada)** — "+descriptionFR+"\n\n**Access** — "+role,
      "x-description-fr-CA":descriptionFR,"x-access":role,security:role==="Public"?[]:[{session:[]}],
      ...(alternate?{"x-alternate":true}:{}),
      ...(params.length?{parameters:params}:{}),
      ...(body?{requestBody:{required:true,description:"JSON · "+limit+" bytes maximum",content:json(body,example)}}:{}),
      responses:{...outcomes,...responses}
    };
  }
  return {document,operation};
}
