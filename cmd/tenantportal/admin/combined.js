"use strict";
const combinedIVR = (() => {
  const tr = globalThis.PoutineUI?.translator("admin") || (s => s);
  function nodes(queueId){
    const fallback={noInput:"queue",error:"queue"};
    return [
      {id:"start",kind:"start",exits:{next:"menu"}},
      {id:"menu",kind:"menu",config:{digits:["1","2"]},exits:{"digit:1":"queue","digit:2":"more",...fallback}},
      {id:"more",kind:"menu",config:{digits:["1","2"]},exits:{"digit:1":"confirm","digit:2":"cue",...fallback}},
      {id:"confirm",kind:"menu",config:{digit:"1"},exits:{"digit:1":"request",...fallback}},
      {id:"request",kind:"callback",config:{queueId},exits:{failure:"queue"}},
      {id:"cue",kind:"audio",config:{},exits:{next:"mail"}},
      {id:"mail",kind:"voicemail",config:{queueId}},
      {id:"queue",kind:"enqueue",config:{queueId}}
    ];
  }
  // Mixed IVR is a local, fixed-queue publication. Keep drafts editable
  // while an operator rewires a branch, but don't offer invalid publication.
  function mixedIssue(nodes,queues){
    const calls=nodes.filter(n=>n?.kind==="callback"), mail=nodes.filter(n=>n?.kind==="voicemail");
    if(!calls.length||!mail.length)return "";
    if(calls.length!==1||mail.length!==1)return tr("Keep one callback and one voicemail step in the combined IVR.");
    const callback=calls[0], queue=callback.config?.queueId;
    if(callback.config?.callAtVariable!==undefined)return tr("Use a separate workflow for scheduled callbacks.");
    if(!queue||!queues.some(([id])=>id===queue)||nodes.some(n=>
        ["enqueue","voicemail"].includes(n?.kind)&&n.config?.queueId!==queue))
      return tr("Choose the same available queue for live calls, callbacks and voicemail.");
    const index=new Map(nodes.map(n=>[n?.id,n]));
    let confirmations=0,cues=0;
    for(const n of nodes){
      if(n?.kind==="menu"&&["noInput","error"].some(k=>index.get(n.exits?.[k])?.kind!=="enqueue"||n.exits[k]!==callback.exits?.failure))
        return tr("Send No input, Invalid key and callback Failure to the same queue step on every menu.");
      for(const [key,to] of Object.entries(n?.exits||{})){
        if(to===callback.id){
          confirmations++;
          if(key!=="digit:1"||n.kind!=="menu"||n.config?.digit!=="1"||n.config?.digits||
              n.exits.noInput!==callback.exits?.failure||n.exits.error!==callback.exits?.failure)
            return tr("Confirm callbacks with key 1 on a one-key menu. Send No input, Invalid key and Failure to the same queue step.");
        }
        if(to===mail[0].id){
          cues++;
          if(n.kind!=="audio"||key!=="next")return tr("Insert a fixed audio cue immediately before voicemail.");
        }
      }
    }
    if(confirmations!==1||!cues)return tr("Connect one confirmation menu to Callback and an audio cue to Voicemail.");
    return "";
  }
  return {nodes,mixedIssue};
})();
if(typeof module!=="undefined")module.exports=combinedIVR;
