"use strict";

// CAP-1, GWY-2, DCH-11, QM-1. Single-use loopback TLS and browser profile.
// Requires Node 24, Chrome and OpenSSL 3 (Git for Windows includes it).
// Exercise the real assets, CSP and network stack against synthetic APIs only.
// The Docker integration suites separately verify service authorization.
const path=require("node:path"),fs=require("node:fs"),https=require("node:https"),crypto=require("node:crypto");
const {spawn,execFileSync}=require("node:child_process");
const web=path.resolve(__dirname,"../../cmd/platform/web");
const cache=path.resolve(__dirname,"../../.cache");
fs.mkdirSync(cache,{recursive:true});
const dir=fs.mkdtempSync(path.join(cache,"c7-qa-agent-"));
const fixture=(async function(){
 const sleep=ms=>new Promise(r=>setTimeout(r,ms));
 const by=id=>document.getElementById(id), post=(s)=>fetch("/qa",{method:"POST",body:s});
 let step="boot";
 window.addEventListener("error",e=>post("error "+step+" "+e.message));
 const check=(v,msg)=>{if(!v)throw Error(msg)};
 const until=async(f,s)=>{step=s;for(let i=0;i<70;i++){if(f())return;await sleep(80)}throw Error("timeout")};
 try{
  if(location.search==="?quality"){
    const form=by("quality-evidence-form"),panel=by("quality-feedback");
    await until(()=>form.elements.interactionId.options.length===2&&!form.querySelector("button").disabled,"reviews");
    form.elements.interactionId.selectedIndex=1;
    form.elements.interactionId.dispatchEvent(new Event("change",{bubbles:true}));
    form.requestSubmit();
    await until(()=>panel.querySelector("input[value=no]"),"independent score");
    check(by("quality-grading").hidden&&by("quality-result").hidden&&!panel.innerText.includes("%"),"blind score");
    const submit=panel.querySelector("button[type=submit]");
    check(submit.disabled,"required answer");
    panel.querySelector("input[value=no]").click();
    submit.click();
    await until(()=>panel.innerText.includes("Primary 100%")&&panel.innerText.includes("Independent 0%"),"comparison");
    await post("passed");
    return;
  }
  await until(()=>by("assignment-picker")?.options.length===2 && !by("assignment-picker").disabled,"shown");
  const picker=by("assignment-picker"),pick=i=>{picker.selectedIndex=i;picker.dispatchEvent(new Event("change",{bubbles:true}))};
  check(picker.value==="one"&&by("assignment-count").textContent.includes("2 assigned"),"initial");
  check(!by("assignment-next").hidden&&!by("assignment-next").disabled,"next");
  await until(()=>by("stream-status")?.textContent.includes("connected"),"connected");
  await until(()=>!by("stream-retry")?.hidden,"stream failed");
  by("stream-retry").click();
  await until(()=>by("stream-status")?.textContent.includes("connected"),"reconnected");
  pick(1);
  const form=()=>document.querySelector("#agent-email section form");
  await until(()=>form()&&!form().querySelector("textarea").disabled,"reply");
  check(by("agent-email-title").textContent.includes("WhatsApp"),"title");
  const text=form().querySelector("textarea");text.value="Test reply";text.dispatchEvent(new Event("input",{bubbles:true}));
  const button=form().querySelector("button");check(!button.disabled,"reply button");
  button.click();
  await until(()=>by("agent-email").innerText.includes("Delivered"),"delivery");
  check(!text.value,"cleared");
  pick(0);
  await until(()=>by("agent-email").hidden && !form(),"clean first assignment");
  check(by("work-subject").textContent==="Synthetic","subject");
  pick(1);
  await until(()=>form()&&by("agent-email").innerText.includes("Delivered"),"reopen");
  check(innerWidth>=390&&document.documentElement.scrollWidth<=innerWidth,"layout "+innerWidth+" "+document.documentElement.scrollWidth);
  const own=by("agent-quality");
  await until(()=>own.querySelectorAll("button").length===2,"shared reviews");
  own.querySelectorAll("button")[1].click();
  await until(()=>own.querySelector("textarea"),"dispute");
  const dispute=own.querySelector("button[type=submit]"),note=own.querySelector("textarea");
  check(dispute.disabled&&own.innerText.includes("100%"),"dispute requires explanation");
  note.value="Synthetic correction";note.dispatchEvent(new Event("input",{bubbles:true}));
  dispute.click();
  await until(()=>own.innerText.includes("Disputed")&&own.innerText.includes(note.value),"disputed");
  by("signout").click();
  await until(()=>by("agent").hidden&&by("welcome").hidden===false&&by("agent-email").hidden&&!form(),"logout");
  check(own.hidden&&!own.innerText,"cleared reviews");
  location.replace("/?quality");
 }catch(e){await post("fail "+step+" "+e.message+" "+by("notice")?.textContent+" "+by("stream-status")?.textContent+" "+by("agent-email")?.innerText.slice(0,180))}
}).toString();
async function main(){
 const sockets=new Set(),tickets=new Set(),streamTickets=new Set();let browser,server,timer;
 const report={upgrades:0,sends:0,polls:0,disputes:0,calibrations:0};
 try {
  const gitSSL="C:/Program Files/Git/usr/bin/openssl.exe";
  const openssl=process.env.OPENSSL_BIN || (fs.existsSync(gitSSL)?gitSSL:"openssl");
  const key=path.join(dir,"key.pem"),cert=path.join(dir,"cert.pem");
  execFileSync(openssl,["req","-x509","-newkey","rsa:2048","-nodes","-days","1","-subj","/CN=localhost",
    "-addext","subjectAltName=DNS:localhost","-keyout",key,"-out",cert],{stdio:"pipe",windowsHide:true,timeout:15000});
  const pin=crypto.createHash("sha256").update(new crypto.X509Certificate(fs.readFileSync(cert)).publicKey.export({type:"spki",format:"der"})).digest("base64");
  const acct={userId:"user",tenantId:"tenant",tenantSlug:"demo",tenantName:"Test",displayName:"Agent",role:"agent",workspaceStream:true,workspaceUpdates:true};
  const work={subject:"Synthetic",revision:3,id:"one",state:"active",queueId:"q1"},wa={...work,id:"two",subject:"Local WhatsApp",queueId:"q2"};
  const snap={work,available:true,digitalMax:3,assignments:[{work},{work:wa}],dispositions:[]};
  const replies=[];
  const interactionId="00000000-0000-4000-8000-000000000013",at="2026-01-01T12:00:00Z";
  const form={number:1,questions:[{id:"opening",text:"Was there a greeting?",weight:1}]};
  const evaluation={score:100,earned:1,possible:1,answers:{opening:true}};
  let reviewer=false;
  let finish;const done=new Promise(r=>finish=r);
  let authority;
  const trusted=req=>authority && req.headers.host===authority &&
    (req.method==="GET"&&!req.headers.upgrade || req.headers.origin==="https://"+authority);
  server=https.createServer({key:fs.readFileSync(key),cert:fs.readFileSync(cert)},async(req,res)=>{
    if(!trusted(req)){res.writeHead(403).end();return}
    try{
    const p=req.url;

    let body="";for await(const b of req){body+=b;if(body.length>8192){res.destroy();return;}}
    if(p==="/qa"){finish(body);res.end();return;}
    const json=data=>{res.setHeader("content-type","application/json");res.end(JSON.stringify(data))};
    if(p==="/"||p==="/?quality"){
      reviewer=p==="/?quality";
      res.setHeader("content-type","text/html");
      res.setHeader("Content-Security-Policy","default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; media-src 'self' blob:; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'");
      return res.end(fs.readFileSync(path.join(web,"index.html"),"utf8").replace("</head>",'<script src="/qa.js" defer></script></head>'));
    }
    if(p==="/qa.js"){res.setHeader("content-type","application/javascript");return res.end("("+fixture+")()")}
    if(/^\/assets\/[a-z-]+\.(js|css)$/.test(p)&&fs.existsSync(path.join(web,p.slice(8)))){
       res.setHeader("content-type",p.endsWith(".js")?"application/javascript":"text/css");return res.end(fs.readFileSync(path.join(web,p.slice(8))));
    }
    if(p==="/api/session")return json(reviewer?{...acct,role:"quality",userId:"reviewer"}:acct);
    if(p==="/api/agent/quality")return json({items:[{interactionId,sharedAt:at,status:"share"}]});
    if(p==="/api/agent/quality/"+interactionId){
      if(req.method==="POST"){
        const tx=JSON.parse(body);
        if(tx.action!=="dispute"||tx.expectedRevision!==3||tx.note!=="Synthetic correction")finish("invalid dispute");
        report.disputes++;
      }
      const history=[{action:"share",at}];
      if(report.disputes)history.push({action:"dispute",note:"Synthetic correction",at});
      return json({interactionId,form,evaluation,history,revision:3+report.disputes,noteLimit:256,
        actions:report.disputes?["withdraw"]:["dispute"]});
    }
    if(p==="/api/quality")return json({items:[{interactionId,completedAt:at,graded:true}]});
    if(p==="/api/quality/scorecards")return json({scorecards:[]});
    if(p==="/api/quality/evidence/"+interactionId)return json({interactionId,calibrationRequired:true,messages:[]});
    if(p==="/api/quality/evidence/"+interactionId+"/feedback"){
      if(req.method==="POST"){
        const tx=JSON.parse(body);
        if(tx.action!=="calibrate"||tx.expectedRevision!==1||tx.answers?.opening!==false)finish("invalid calibration");
        report.calibrations++;
      }
      const calibration=report.calibrations?{primary:100,independent:0,differences:["opening"]}:undefined;
      return json({interactionId,form,revision:1+report.calibrations,actions:calibration?[]:["calibrate"],calibration});
    }
    if(p==="/api/logout"){res.statusCode=204;return res.end()}
    if(p==="/api/agent/updates/ticket"){
      const stream=JSON.parse(body).stream, ticket=crypto.randomBytes(stream?71:32).toString("base64url");
      (stream?streamTickets:tickets).add(ticket);return json({...acct,ticket});
    }
    if(p==="/api/agent/updates/redeem"&&tickets.delete(JSON.parse(body).ticket)){report.polls++;return json(snap)}
    if(p==="/api/agent/connectors/whatsapp/two")return json(["Hey"]);
    if(p==="/api/agent/connectors/whatsapp/two/replies"){
      if(req.method==="POST"){const tx=JSON.parse(body);if(tx.text!=="Test reply"||tx.revision!==3||!tx.requestId)finish("bad outgoing request");
        replies.push({...tx,status:"delivered"});report.sends++;}
      return json({revision:"3",replies,reason:"",canReply:true});
    }
    res.statusCode=404;return json({error:"Not configured"});
    }catch{res.destroy();finish("fixture request failed")}
  });
  server.on("connection",s=>{sockets.add(s);s.on("close",()=>sockets.delete(s))});
  server.on("upgrade",(req,s)=>{
   const [proto,credential=""]=(req.headers["sec-websocket-protocol"]||"").split(", ");
   if(!trusted(req)||req.url!=="/api/agent/updates/stream"||proto!=="ppv2.workspace.v1"||
     !credential.startsWith("ticket.")||!streamTickets.delete(credential.slice(7))){finish("upgrade malformed");s.destroy();return}
   const accept=crypto.createHash("sha1").update(req.headers["sec-websocket-key"]+"258EAFA5-E914-47DA-95CA-C5AB0DC85B11").digest("base64");
   s.write(["HTTP/1.1 101 Switching Protocols","Upgrade: websocket","Connection: Upgrade","Sec-WebSocket-Accept: "+accept,"Sec-WebSocket-Protocol: "+proto,"",""].join("\r\n"));
   const send=revision=>{const data=Buffer.from(JSON.stringify({type:"refresh",revision}));s.write(Buffer.concat([Buffer.from([0x81,data.length]),data]))};
   send(1);
   if(++report.upgrades===1)setTimeout(()=>{if(!s.destroyed)send(3)},1200);
   s.on("error",()=>{});
  });
  await new Promise(r=>server.listen(0,"127.0.0.1",r));
  authority="localhost:"+server.address().port;
  const chrome=process.env.CHROME_BIN || (process.platform==="win32"?"C:/Program Files/Google/Chrome/Application/chrome.exe":"google-chrome");
  browser=spawn(chrome,["--headless=new","--disable-background-networking","--disable-sync","--no-first-run",
    "--no-proxy-server","--disable-extensions","--disable-component-update","--window-size=400,840",
    "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost","--user-data-dir="+path.join(dir,"profile"),
    "--ignore-certificate-errors-spki-list="+pin,"https://"+authority+"/"],{windowsHide:true,stdio:"ignore"});
  browser.on("error",e=>finish(e.message));
  timer=setTimeout(()=>finish("timeout"),17000);
  const result=await done;
  console.log(result,report);
  if(result!=="passed"||report.upgrades!==2||report.sends!==1||report.polls<3||report.disputes!==1||report.calibrations!==1)process.exitCode=1;
 }finally{
  clearTimeout(timer);
  if(browser&&browser.exitCode===null)await new Promise(resolve=>{browser.once("exit",resolve);browser.kill();setTimeout(resolve,1500)});
  for(const s of sockets)s.destroy();
  if(server)server.close();
  if(path.dirname(dir)===cache&&path.basename(dir).startsWith("c7-qa-agent-"))fs.rmSync(dir,{recursive:true,force:true,maxRetries:8,retryDelay:200});
 }
}
main().catch(e=>{console.log(e.message.slice(0,220));process.exitCode=1});
