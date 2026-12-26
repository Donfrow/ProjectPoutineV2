// API-1. Developer-only, read-only Swagger UI. No API proxy, static file
// traversal, external validator, remote assets or tenant credentials.
import {createServer} from "node:http";
import {readFileSync} from "node:fs";
import {pathToFileURL} from "node:url";
import assert from "node:assert/strict";
import {buildDocument,operations} from "./api/reference.mjs";

export function viewer() {
  const source=readFileSync(new URL("openapi.json",import.meta.url),"utf8");
  const doc=buildDocument();
  operations(doc);
  assert.deepEqual(JSON.parse(source),doc,"Update openapi.json before starting Swagger UI");
  const pages=new Map([
    ["/",["text/html",`<!doctype html><html lang="en"><meta charset="utf-8">
      <meta name="viewport" content="width=device-width, initial-scale=1">
      <title>Project Poutine V2 · API</title>
      <link rel="stylesheet" href="/swagger-ui.css">
      <div id="swagger-ui"></div>
      <script src="/swagger-ui-bundle.js"></script><script src="/init.js"></script></html>`]],
    ["/init.js",["text/javascript",`SwaggerUIBundle({url:"/openapi.json",dom_id:"#swagger-ui",
       deepLinking:true,filter:true,validatorUrl:null,tryItOutEnabled:false,supportedSubmitMethods:[],
       persistAuthorization:false,queryConfigEnabled:false,displayOperationId:true});`]],
    ["/openapi.json",["application/json",source]]
  ]);
  for(const asset of ["swagger-ui.css","swagger-ui-bundle.js"]) {
    pages.set("/"+asset,[asset.endsWith(".css")?"text/css":"text/javascript",
      readFileSync(new URL("node_modules/swagger-ui-dist/"+asset,import.meta.url))]);
  }
  return createServer((req,res)=>{
    const page=pages.get(req.url);
    if(req.method!=="GET" || req.headers.host!=="127.0.0.1:"+req.socket.localPort || !page) {
      res.writeHead(404).end();
      return;
    }
    res.writeHead(200,{"Content-Type":page[0]+"; charset=utf-8","Cache-Control":"no-store",
      "X-Content-Type-Options":"nosniff","Content-Security-Policy":
      "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'"});
    res.end(page[1]);
  });
}
if(process.argv[1] && import.meta.url===pathToFileURL(process.argv[1]).href) {
  const app=viewer();
  app.listen(0,"127.0.0.1",()=>console.log("Read-only Swagger UI at http://127.0.0.1:"+app.address().port+"/"));
}
