"use strict";
// Real keyboard events against the workspace assets. TestMailboxSignedInPostgres
// separately exercises the server. No mailbox credentials enter this browser.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const {spawn} = require("node:child_process");
const {pathToFileURL} = require("node:url");
const {setTimeout:pause} = require("node:timers/promises");
const web = path.resolve(__dirname,"../../cmd/platform/web");

function exercise(){
  const id="00000000-0000-4000-8000-000000000001", route="/api/agent/email/"+id;
  window.fixtureReplies=[];
  window.fixtureWork={id,state:"active",subject:"Local email",revision:3,channel:"email"};
  window.fetch=async(url,request)=>{
    if(url==="/api/session")return Response.json({role:"agent",displayName:"Fixture",tenantName:"Local"});
    if(url==="/api/agent")return Response.json({available:true,work:window.fixtureWork});
    for(const kind of ["whatsapp","customApi"])if(url==="/api/agent/connectors/"+kind+"/"+window.fixtureWork?.id && request.method==="GET")
      return Response.json(["<em>"+kind+"</em>"]);
    if(url===route&&request.method==="GET")return Response.json([{Subject:"Help",Text:"Hi",From:"caller@fixture.invalid"}]);
    if(url===route+"/replies"&&request.method==="POST"){
      window.fixtureReplies.push(JSON.parse(request.body));
      return Response.json({status:"sent",messageId:"<x@fixture.invalid>"});
    }
    return Response.error();
  };
}
async function until(read,stage){
  const end=Date.now()+5000;
  while(Date.now()<end){
    const value=await read();
    if(value)return value;
    await pause(40);
  }
  throw Error("Timeout waiting for "+stage);
}
async function main(){
  const dir=fs.mkdtempSync(path.join(require("node:os").tmpdir(),"ppv2-mail-"));
  let child,socket;
  try{
    const file=path.join(dir,"test.html"),profile=path.join(dir,"profile");
    const html=fs.readFileSync(path.join(web,"index.html"),"utf8")
      .replace('<link rel="stylesheet" href="/assets/app.css">',()=>"<style>"+fs.readFileSync(path.join(web,"app.css"),"utf8")+"</style>")
      .replace('<script src="/assets/app.js" defer></script>',()=>"<script>("+exercise.toString()+")()</script>")
      .replace("</body>",()=>"<script>"+fs.readFileSync(path.join(web,"app.js"),"utf8")+"</script></body>");
    fs.writeFileSync(file,html);
    child=spawn("C:/Program Files/Google/Chrome/Application/chrome.exe",[
      "--headless=new","--no-first-run","--disable-background-networking","--disable-sync","--no-proxy-server",
      "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1","--remote-debugging-port=0",
      "--remote-debugging-address=127.0.0.1","--user-data-dir="+profile,"about:blank"
    ],{stdio:"ignore",windowsHide:true});
    const port=await until(()=>{
      const f=path.join(profile,"DevToolsActivePort");
      return fs.existsSync(f)&&Number(fs.readFileSync(f,"utf8").split("\n")[0]);
    },"temporary profile");
    const local="127.0.0.1:"+port;
    const url=new URL(await until(async()=>{
      const targets=await (await fetch("http://"+local+"/json/list")).json();
      return targets.find(t=>t.type==="page"&&t.url==="about:blank")?.webSocketDebuggerUrl;
    },"initial tab"));
    assert.equal(url.host,local);
    socket=new WebSocket(url);
    await new Promise((resolve,reject)=>{socket.onopen=resolve;socket.onerror=reject});
    let seq=0;
    const send=(method,params={})=>new Promise((resolve,reject)=>{
      const id=++seq;
      const timer=setTimeout(()=>reject(Error(method+" timeout")),3000);
      socket.onmessage=({data})=>{
        const msg=JSON.parse(data);
        if(msg.id!==id)return;
        clearTimeout(timer);
        if(msg.error)reject(Error(msg.error.message));else resolve(msg.result);
      };
      socket.send(JSON.stringify({id,method,params}));
    });
    const read=async expression=>(await send("Runtime.evaluate",{expression,returnByValue:true})).result.value;
    const key=async(key,windowsVirtualKeyCode)=>{
      for(const type of key==="Enter"?["rawKeyDown","char","keyUp"]:["rawKeyDown","keyUp"]){
        await send("Input.dispatchKeyEvent",{key,code:key,windowsVirtualKeyCode,type,text:type==="char"?"\r":""});
      }
    };
    await send("Emulation.setDeviceMetricsOverride",{width:390,height:844,deviceScaleFactor:1,mobile:false});
    await send("Page.navigate",{url:pathToFileURL(file).href});
    await until(()=>read("document.querySelector('#agent-email')?.innerText.includes('Hi')"),"assigned message");
    assert.equal(await read("innerWidth"),390);
    assert.ok(await read("document.documentElement.scrollWidth<=document.documentElement.clientWidth"));
    await read("document.querySelector('#agent-email-reply-form textarea[name=text]').focus()");
    assert.equal(await read("document.activeElement.name"),"text");
    await send("Input.insertText",{text:"We can help."});
    await key("Tab",9);
    assert.ok(await read("document.activeElement.form?.id==='agent-email-reply-form' && document.activeElement.type==='submit'"));
    await key("Enter",13);
    await pause(250);
    assert.equal(await read("document.querySelector('#agent-email-status').innerText.trim()"),"Reply sent.");
    const replies=await read("window.fixtureReplies");
    assert.equal(replies.length,1);
    assert.deepEqual(Object.keys(replies[0]).sort(),["requestId","text"]);
    assert.equal(replies[0].text,"We can help.");
    assert.match(replies[0].requestId,/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/);
    console.log("Passed 390px Agent email thread, keyboard reply, request identity and confirmation");
    for(const [kind,subject,last] of [["whatsapp","Local WhatsApp",2],["customApi","Local Custom API",3]]){
      await read("window.fixtureWork="+JSON.stringify({id:"00000000-0000-4000-8000-00000000000"+last,subject,state:"active",revision:1})+"; void refreshAgent()");
      await until(()=>read("document.querySelector('#agent-email-messages').textContent==='<em>"+kind+"</em>'"),kind);
      assert.ok(await read("document.querySelector('#agent-email-reply-form').hidden && !document.querySelector('#agent-email-messages em')"));
      assert.ok(await read("document.documentElement.scrollWidth<=document.documentElement.clientWidth"));
    }
    await read("window.fixtureWork=null; void refreshAgent()");
    await until(()=>read("document.querySelector('#agent-email').hidden && !document.querySelector('#agent-email-messages').textContent"),"transcript removal");
    console.log("Passed both inbound transcripts, escaped content, read-only controls and assignment removal");
    await send("Browser.close");
  }finally{
    socket?.close();
    if(child&&child.exitCode===null){
      await pause(250);
      if(child.exitCode===null){child.kill();await pause(750)}
    }
    fs.rmSync(dir,{recursive:true,force:true,maxRetries:5});
  }
}
main().catch(err=>{console.error(err);process.exitCode=1});
