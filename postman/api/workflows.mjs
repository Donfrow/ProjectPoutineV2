import {object,ref,text,uuid,integer,flag,date,list,reply,id,actor,when} from "./model.mjs";

export function workflows({operation,document}) {
  const schemas=document.components.schemas;
  const role="Tenant Admin", design="Workflow design", tests="Workflow tests", settings="Tenant settings";
  const graph={channel:"digital",role:"standard",nodes:[
    {id:"start",kind:"start",exits:{next:"raise"}},
    {id:"raise",kind:"setVariable",config:{variable:"total",operation:"expression",resultKind:"int",value:"count * 2"},exits:{next:"test"}},
    {id:"test",kind:"condition",config:{branches:[{exit:"branch:match",formula:"total == 6"}]},exits:{"branch:match":"yes",otherwise:"no"}},
    {id:"yes",kind:"disconnect"},{id:"no",kind:"disconnect"}
  ]};
  const trace=[{nodeId:"start",kind:"start",exit:"next"},{nodeId:"raise",kind:"setVariable",exit:"next"},
    {nodeId:"test",kind:"condition",exit:"branch:match"},{nodeId:"yes",kind:"disconnect"}];
  const digest="a".repeat(64);
  const summary={id,name:"Trial",channel:"digital",role:"standard",head:1,active:0};
  const saved={...graph,revision:"r1"};
  const info={number:1,digest,createdAt:when};
  const revision={...info,graph:saved,graphText:JSON.stringify(saved)};
  const detail={...summary,revision,revisions:[info]};
  const run={requestId:actor,revision:1,digest,createdAt:when,status:"completed",trace};
  const samples={count:3};
  const parameters=[{in:"path",name:"id",required:true,schema:uuid,description:"Workflow ID in the signed-in tenant."}];
  const positive={...integer,minimum:1}, limit=144*1024;
  schemas.Samples={type:"object",maxProperties:128,additionalProperties:{oneOf:[flag,integer,text]},
    description:"Ordinary variable names only. Text up to 4,096 bytes. Use explicit offsets for date-time samples."};
  schemas.Node=object({id:text,kind:text,exits:{type:"object",additionalProperties:text},config:{type:"object",
    description:"Standard digital conditions accept a boolean formula in a branch. Set variable accepts expression, template or concatenate.",
    properties:{variable:text,operation:text,resultKind:{enum:["int","string","bool"]},value:{type:["string","integer","boolean"]},
      branches:list(object({exit:text,formula:{...text,maxLength:2000}},["exit"]))}},
    position:object({x:{type:"number"},y:{type:"number"}}),width:{type:"number"},height:{type:"number"},comment:text,
    basicTreatment:list(object({id:text,kind:text,target:text},["id","kind"]))},["id","kind"]);
  schemas.Graph=object({channel:text,role:text,revision:text,loopBackNodeId:text,nodes:{...list(ref("Node")),minItems:1,maxItems:256}},["channel","role","nodes"]);
  schemas.Workflow=object({id:uuid,name:text,channel:text,role:text,head:positive,active:integer});
  schemas.RevisionInfo=object({number:positive,digest:text,createdAt:date});
  schemas.Revision=object({...schemas.RevisionInfo.properties,graph:ref("Graph"),graphText:text});
  schemas.Detail=object({...schemas.Workflow.properties,revision:ref("Revision"),revisions:list(ref("RevisionInfo")),
    publication:object({number:positive,previous:integer,createdAt:date})},Object.keys(detail));
  schemas.Trace=list(object({nodeId:text,kind:text,exit:text},["nodeId","kind"]));
  schemas.Run=object({requestId:uuid,revision:positive,digest:text,createdAt:date,status:text,trace:ref("Trace"),enqueueQueueId:uuid},Object.keys(run));
  schemas.Issues=list(object({code:text,nodeId:text,field:text,message:text},["code","message"]));
  schemas.Preview=object({status:text,digest:text,revision:text,nodeId:text,trace:ref("Trace"),issues:ref("Issues"),enqueueQueueId:uuid,callbackBookedFor:date},["status"]);
  const outputs={200:reply("Current draft, head, active revision and history.",ref("Detail"),detail)};
  const invalid=reply("Correct the graph, sample types or revision fields.",object({error:text,issues:ref("Issues")},["error"]),
    {error:"invalid workflow",issues:[{code:"formula_type",nodeId:"test",message:"Check the formula, its input types and the requested result."}]});
  operation(design,"GET /api/admin/workflows/catalog","workflowCatalog","Explore available steps","Explorer les étapes disponibles",
    "Read supported contexts, exits and preview capabilities before composing a graph.",
    "Consultez les contextes, les sorties et les possibilités d’aperçu avant de créer un flux.",
    {role,responses:{200:reply("Workflow palette. Example shows one context and step.",
      object({version:text,contexts:list(text),nodes:list(object({kind:text,name:text,contexts:list(text),previewAvailable:flag})),basicTreatment:list({type:"object"}),basicTreatmentChannel:text}),
      {version:"1",contexts:["digital/standard"],nodes:[{kind:"start",name:"Start",contexts:["digital/standard"],previewAvailable:true}],basicTreatment:[],basicTreatmentChannel:"voice"})}});
  operation(design,"GET /api/admin/workflows","listWorkflows","Find workflows","Rechercher des flux",
    "Read up to 100 workflows. An active value of zero means unpublished.",
    "Consultez jusqu’à 100 flux. La valeur zéro du champ active indique un flux non publié.",
    {role,responses:{200:reply("Workflow headers.",object({workflows:list(ref("Workflow"))}),{workflows:[summary]})}});
  operation(design,"POST /api/admin/workflows","createWorkflow","Create a draft","Créer un brouillon",
    "Choose a unique name. The first revision is saved without publication. Check the list before resubmitting after a timeout.",
    "Choisissez un nom unique. La première révision reste en brouillon. Consultez la liste avant de réessayer après un délai dépassé.",
    {role,limit,body:object({name:{...text,minLength:1,maxLength:120},graph:ref("Graph")}),example:{name:summary.name,graph},
      responses:{201:outputs[200],422:invalid},failures:[409]});
  operation(design,"GET /api/admin/workflows/{id}","readWorkflow","Open a draft","Ouvrir un brouillon",
    "Read head and active before saving or publishing.","Lisez les valeurs head et active avant d’enregistrer ou de publier.",
    {role,parameters,responses:outputs,failures:[404]});
  operation(design,"GET /api/admin/workflows/{id}/revisions/{number}","readRevision","Inspect a saved revision","Consulter une révision enregistrée",
    "Use a positive revision number from the workflow history.","Utilisez un numéro de révision positif provenant de l’historique du flux.",
    {role,parameters:[...parameters,{name:"number",in:"path",required:true,schema:positive,description:"Saved revision number."}],
      responses:{200:reply("Immutable graph and digest.",ref("Revision"),revision)},failures:[404]});
  operation(design,"POST /api/admin/workflows/{id}/save","saveWorkflow","Save a new revision","Enregistrer une nouvelle révision",
    "Send the last observed head. Refresh on conflict. Saving leaves the active revision unchanged.",
    "Fournissez la dernière valeur head connue. Actualisez les données en cas de conflit. La révision active reste inchangée.",
    {role,parameters,limit,body:object({expectedHead:positive,graph:ref("Graph")}),example:{expectedHead:1,graph},
      responses:{200:reply("New head revision.",ref("Detail"),{...detail,head:2,revision:{...revision,number:2,graph:{...graph,revision:"r2"},graphText:JSON.stringify({...graph,revision:"r2"})},revisions:[{...info,number:2},info]}),422:invalid},failures:[404,409]});
  operation(design,"POST /api/admin/workflows/{id}/publish","publishWorkflow","Publish a validated draft","Publier un brouillon validé",
    "Match both the head and active revisions. Use zero for the first publication. Standard digital formulas are for synthetic execution.",
    "Vérifiez les révisions courante et active. Utilisez zéro pour la première publication. Les formules numériques standard servent aux essais fictifs.",
    {role,parameters,body:object({expectedHead:positive,expectedActive:{...integer,minimum:0},callbackAlert:flag},["expectedHead","expectedActive"]),
      example:{expectedHead:1,expectedActive:0},failures:[404,409],
      responses:{200:reply("Published workflow.",ref("Detail"),{...detail,active:1,publication:{number:1,previous:0,createdAt:when}}),422:invalid}});
  operation(tests,"POST /api/admin/workflows/preview","previewGraph","Preview a draft with sample values","Simuler un brouillon avec des valeurs fictives",
    "Run without saving or reading tenant defaults. Check status even on HTTP 200. An unhandled formula failure returns evaluation_error.",
    "Faites un essai sans enregistrement ni valeurs par défaut. Vérifiez status même après une réponse HTTP 200. Une erreur de formule non traitée produit evaluation_error.",
    {role,limit,body:object({graph:ref("Graph"),variables:ref("Samples"),expectedDigest:text,bookedCallbacks:flag},["graph"]),
      example:{graph,variables:samples},responses:{
        200:reply("Inspect status, issues and the ordered trace.",ref("Preview"),{status:"completed",revision:"draft",trace}),
        408:reply("Preview timed out. Simplify the graph.",ref("Preview"),{status:"canceled"}),
        409:reply("Reload the expected graph digest.",ref("Preview"),{status:"revision_mismatch"}),
        422:reply("Correct the graph or sample inputs.",ref("Preview"),{status:"invalid_input"})}});
  operation(tests,"POST /api/admin/workflows/{id}/runs","runWorkflow","Run a published workflow with samples","Tester un flux publié avec des valeurs fictives",
    "Use the active revision and a fresh UUID. Repeat the identical request after a timeout. Changing the payload under the same ID conflicts.",
    "Utilisez la révision active et un nouvel UUID. En cas de délai dépassé, répétez la demande à l’identique. Un changement sous le même identifiant crée un conflit.",
    {role,parameters,limit,body:object({requestId:uuid,expectedActive:positive,variables:ref("Samples")},["requestId","expectedActive"]),
      example:{requestId:actor,expectedActive:1,variables:samples},responses:{201:reply("Saved decision or exact replay. Inspect status and trace.",ref("Run"),run),422:invalid},failures:[404,409]});
  operation(tests,"GET /api/admin/workflows/{id}/runs","listWorkflowRuns","Review synthetic decisions","Consulter les décisions simulées",
    "Review recorded status and paths without resubmitting a run.","Vérifiez les états et les chemins enregistrés sans relancer l’essai.",
    {role,parameters,responses:{200:reply("Recorded synthetic runs.",object({runs:list(ref("Run"))}),{runs:[run]})},failures:[404]});

  const snapshot={Revision:"1",Actor:actor,Owner:actor,Permissions:["variables"],Config:{Variables:[]}};
  schemas.Settings=object({Revision:text,Actor:uuid,Owner:uuid,Permissions:list(text),Config:{type:"object"}});
  operation(settings,"GET /api/admin/setup","readSetup","Inspect tenant settings","Consulter les paramètres du locataire",
    "Use the tenant portal. Read Revision as a string. Check Owner, Actor and Permissions before editing or testing.",
    "Utilisez le portail du locataire. Lisez Revision comme texte. Vérifiez Owner, Actor et Permissions avant toute modification ou simulation.",
    {role,responses:{200:reply("Permitted settings and current revision. Example is abbreviated.",ref("Settings"),snapshot)}});
  schemas.Trial=object({operation:{type:"string",enum:["condition","expression","template","concatenate"]},
    value:{...text,description:"Up to 2,000 expression characters or 4,096 template bytes."},variables:ref("Samples"),
    variable:{...text,description:"Required for assignments only."},resultKind:{type:"string",enum:["string","int","bool"],description:"Required only for expression assignments."}},["operation","value"]);
  // This shared route also accepts older section-specific edits. Keep the
  // documented variant explicit so callers never mistake a write for a trial.
  operation(settings,"POST /api/admin/setup","tryDigitalRule","Test a digital rule","Essayer une règle numérique",
    "Documented variant: expressionPreview only. Use the current Revision and synthetic values. No write or default lookup. Value is limited to 128 KiB. HTTP 200 contains JSON text in result or a typeProblem code. Other sections can change settings.",
    "Seule la variante expressionPreview est décrite. Utilisez la révision actuelle et des valeurs fictives. Aucun enregistrement. La limite de Value est de 128 Kio. Vérifiez result ou typeProblem. D’autres sections peuvent modifier les paramètres.",
    {role:"Tenant settings owner",setup:true,limit:2<<20,
      body:object({Section:{type:"string",enum:["expressionPreview"]},Revision:text,Value:ref("Trial")}),
      example:{Section:"expressionPreview",Revision:"1",Value:{operation:"condition",value:"count * 2 > 5",variables:samples}},
      failures:[409],responses:{200:reply("Check result or correct the reported problem.",{oneOf:[
        object({result:text}),object({typeProblem:{type:"string",enum:["invalid","type","input","evaluation"]}})]},{result:"true"})}});
  operation(settings,"POST /api/admin/setup/preview","previewRouting","Test routing hours","Vérifier les heures de routage",
    "Send the current Revision and an explicit instant. Omit ResourceID to check business hours only.",
    "Fournissez la révision actuelle et un instant précis. Omettez ResourceID pour vérifier uniquement les heures d’ouverture.",
    {role,setup:true,limit:2<<20,body:object({Revision:text,Value:object({At:date,ResourceID:uuid,Routing:{type:"object"}},[])}),
      example:{Revision:"1",Value:{At:when}},failures:[409],
      responses:{200:reply("Local time and routing decision.",object({LocalTime:date,Open:flag,Reason:text,Eligible:list(uuid),Target:{type:"object"}}),
        {LocalTime:when,Open:true,Reason:"Open",Eligible:[],Target:{}})}});
}
