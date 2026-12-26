import {object,ref,text,uuid,integer,flag,date,list,reply,id,actor,when} from "./model.mjs";

export function routing({operation,document}) {
  const schemas=document.components.schemas;
  const session={userId:actor,email:"admin@example.invalid",displayName:"Sample Admin",role:"admin",
    tenantId:id,tenantSlug:"example",tenantName:"Example"};
  schemas.Session=object({userId:uuid,email:text,displayName:text,role:text,tenantId:uuid,tenantSlug:text,tenantName:text,
    workspaceUpdates:flag,workspaceStream:flag},Object.keys(session));
  const signedIn={200:reply("The current tenant, role and user.",ref("Session"),session)};
  const access="Sign-in and sessions";
  operation(access,"POST /api/login","signIn","Sign in to a tenant","Se connecter à un locataire",
    "Use dedicated test credentials. Retain the secure session cookie and use the same origin on writes.",
    "Utilisez un compte d’essai. Conservez le témoin de session sécurisé et la même origine pour les modifications.",
    {role:"Public",body:object({tenant:{...text,maxLength:64},email:{...text,maxLength:254},password:{...text,format:"password",writeOnly:true,maxLength:256}}),
      example:{tenant:"example",email:session.email,password:"{{password}}"},responses:signedIn,failures:[401,429]});
  operation(access,"GET /api/session","currentSession","Identify the signed-in user","Identifier la personne connectée",
    "Read the effective tenant and role before using a workspace.","Vérifiez le locataire et le rôle avant d’ouvrir un espace de travail.",
    {role:"Signed-in user",responses:signedIn});
  operation(access,"POST /api/logout","signOut","End the session","Fermer la session",
    "Invalidate the current session and clear its cookie.","Invalidez la session en cours et effacez son témoin.",
    {role:"Signed-in user",body:object({}),example:{},responses:{200:reply("Session ended.",object({status:text}),{status:"signed_out"})}});

  const queues="Queues and membership", role="Tenant Admin";
  schemas.Queue=object({id:uuid,name:text});
  const queue={id,name:"Sample queue"};
  operation(queues,"GET /api/admin","listQueues","Find queues and agents","Trouver les files et les agents",
    "Omit agentIds for the routing snapshot. Supply 1 to 100 comma-separated agent IDs for directory results only.",
    "Omettez agentIds pour consulter le routage. Fournissez de 1 à 100 identifiants séparés par des virgules pour limiter la recherche au répertoire.",
    {role,parameters:[{in:"query",name:"agentIds",schema:text,description:"Comma-separated agent UUIDs."}],failures:[400],
      responses:{200:reply("Directory or full routing snapshot.",object({agents:list(object({id:uuid,email:text})),queues:list(ref("Queue")),waitingIntake:integer,oldestIntakeId:uuid},["agents"]),
        {agents:[],queues:[queue],waitingIntake:0})}});
  operation(queues,"POST /api/admin/queues","createQueue","Create a queue","Créer une file",
    "Use a unique trimmed name of up to 100 bytes. Save the returned ID for assignments.",
    "Choisissez un nom unique de 100 octets au maximum. Conservez l’identifiant pour les affectations.",
    {role,body:object({name:{...text,minLength:1,maxLength:100}}),example:{name:queue.name},failures:[409,422],
      responses:{201:reply("Queue created.",ref("Queue"),queue)}});
  operation(queues,"POST /api/admin/members","assignMember","Assign an agent to a queue","Affecter un agent à une file",
    "Use an active agent and a queue from the same tenant.","Utilisez un agent actif et une file du même locataire.",
    {role,body:object({queueId:uuid,agentId:uuid}),example:{queueId:id,agentId:actor},failures:[404,409],
      responses:{200:reply("Membership assigned.",object({status:text}),{status:"assigned"})}});
  const policy={revision:1,requiredSkill:"",overflowSeconds:0};
  const parameters=[{name:"id",in:"path",required:true,schema:uuid,description:"Queue ID."}];
  const policyFields={revision:integer,requiredSkill:text,overflowSeconds:{...integer,minimum:0,maximum:86400}};
  schemas.Member=object({agentId:uuid,skills:list(text),reserveAgent:flag,slotEnabled:flag,dispatchPriority:integer,digitalMax:integer,
    capacityRevision:integer,channelLimits:{type:"object",additionalProperties:object({ready:flag,max:integer})}},
    ["agentId","skills","reserveAgent","slotEnabled","dispatchPriority"]);
  schemas.Priority=object({...policyFields,members:list(ref("Member")),offeredSeconds:{type:"object",additionalProperties:integer}});
  const priority={role:"Tenant Admin with routing access",parameters,failures:[404],
    responses:{200:reply("Current queue policy, member settings and offer ages.",ref("Priority"),{...policy,members:[],offeredSeconds:{}})}};
  operation(queues,"GET /api/admin/priority/{id}","readPriority","Inspect priority and capacity","Consulter la priorité et la capacité",
    "Read queue and member revisions before editing capacity.","Lisez les révisions de la file et du membre avant de modifier la capacité.",priority);
  operation(queues,"POST /api/admin/priority/{id}","changePriority","Update routing policy","Modifier les règles de routage",
    "Send the current revision. For a capacity change include the member, capacityRevision and all six channel limits. Refresh after a conflict.",
    "Fournissez la révision actuelle. Pour modifier la capacité, indiquez le membre, capacityRevision et les six limites de canal. Actualisez les données après un conflit.",
    {...priority,body:object({...policyFields,member:ref("Member")},Object.keys(policy)),example:policy,failures:[404,409,422]});

  const intake="Interaction intake";
  const task={id:actor,queueId:id,subject:"Example",state:"pending",revision:1,offerExpiresAt:null};
  const receipt={...task,eventId:"44444444-4444-4444-8444-444444444444",receivedAt:when};
  const fields={id:uuid,queueId:uuid,subject:text,state:text,revision:integer,offerExpiresAt:{type:["string","null"]}};
  schemas.Interaction=object(fields);
  schemas.Receipt=object({...fields,eventId:uuid,receivedAt:date});
  const accepted=reply("Stored for admission. Poll the receipt path with this ID.",ref("Receipt"),{...receipt,state:"received",revision:0});
  const admit=reply("Admitted to routing. Retain the receipt and event IDs.",ref("Receipt"),receipt);
  for(const response of [accepted,admit]) response.headers={Location:{description:"Tenant receipt path.",schema:text}};
  operation(intake,"POST /api/admin/interactions","submitInteraction","Submit a synthetic interaction","Soumettre une interaction fictive",
    "Retry identical content with the same externalId. Changed content conflicts. Use up to 120 bytes for the external ID and 200 for the subject.",
    "Réessayez avec le même contenu et le même externalId. Un changement de contenu crée un conflit. Limites de 120 octets pour l’identifiant et de 200 pour l’objet.",
    {role,body:object({queueId:uuid,externalId:{...text,maxLength:120},subject:{...text,maxLength:200}}),
      example:{queueId:id,externalId:"example-42",subject:"Example"},failures:[404,409,422,429],responses:{201:admit,202:accepted}});
  operation(intake,"GET /api/admin/intake/{id}","readReceipt","Check routing admission","Vérifier l’admission au routage",
    "Poll the receipt until the state leaves received. Do not submit a second task.",
    "Consultez le reçu jusqu’à ce que l’état change. Ne soumettez pas une deuxième tâche.",
    {role,parameters:[{name:"id",in:"path",required:true,schema:uuid,description:"Interaction ID."}],failures:[404],
      responses:{200:reply("Current receipt state.",ref("Receipt"),receipt)}});
  operation(intake,"GET /api/admin/history","readHistory","Inspect recent routing events","Consulter les événements de routage récents",
    "Read up to 50 recent events. History can lag admission.","Consultez les 50 derniers événements. L’historique peut être en retard sur l’admission.",
    {role,responses:{200:reply("Recent tenant events.",object({events:list(object({eventId:uuid,interactionId:uuid,revision:integer,kind:text,occurredAt:date}))}),{events:[]})}});

  const presence="Agent availability", offers="Offer handling";
  const generation={generation:id,expiresAt:when};
  schemas.Presence=object({generation:uuid,expiresAt:date});
  schemas.Agent=object({available:flag,work:{oneOf:[ref("Interaction"),{type:"null"}]},presence:ref("Presence"),presenceInUse:flag,
    digitalMax:integer,channelOccupied:{type:"object",additionalProperties:integer},channelLimits:{type:"object"}},["available","work"]);
  function snapshot(work,available=true){
    return {200:reply("Updated agent state. Use the returned work revision on the next action.",ref("Agent"),
      {available,work,...(available?{presence:generation}:{})})};
  }
  const agent={role:"Agent",failures:[404,409,422]};
  operation(presence,"POST /api/agent/availability","setAvailability","Set availability","Modifier la disponibilité",
    "Request or release a presence lease for this session. Another session may already own the lease.",
    "Demandez ou libérez le bail de présence de cette session. Une autre session peut déjà le détenir.",
    {...agent,body:object({available:flag}),example:{available:true},responses:snapshot(null)});
  operation(presence,"POST /api/agent/presence","renewPresence","Renew the presence lease","Renouveler le bail de présence",
    "Renew every five seconds with the current generation. A stale lease requires a fresh availability request.",
    "Renouvelez toutes les cinq secondes avec la génération actuelle. Si le bail a expiré, demandez de nouveau la disponibilité.",
    {...agent,body:object({generation:uuid}),example:{generation:id},responses:{200:reply("Renewed generation and expiration.",ref("Presence"),generation)}});
  operation(offers,"GET /api/agent","readWork","Check assigned work","Consulter les tâches attribuées",
    "Read current assignments and offer deadlines. Reading does not renew presence.",
    "Consultez les tâches attribuées et les échéances. La consultation ne renouvelle pas la présence.",
    {...agent,parameters:[{name:"voiceId",in:"query",schema:uuid,description:"Optional voice interaction ID to check for withdrawal."}],responses:snapshot(null)});
  operation(offers,"POST /api/agent/next","nextOffer","Request the next offer","Demander la prochaine offre",
    "Request work while available. Check work for an existing or new offer.",
    "Demandez une tâche lorsque vous êtes disponible. Consultez le champ work pour voir l’offre.",
    {...agent,body:object({}),example:{},responses:snapshot({...task,state:"offered",offerExpiresAt:when})});
  for(const [action,title,fr,from,to,index] of [
    ["accept","Accept the current offer","Accepter l’offre en cours","offered","active",2],
    ["decline","Decline and become unavailable","Refuser et devenir indisponible","offered",null,2],
    ["wrap","Start wrap-up","Commencer le suivi","active","wrap_up",3],
    ["complete","Finish wrap-up","Terminer le suivi","wrap_up",null,4]
  ]){
    const finish=action==="complete";
    operation(offers,"POST /api/agent/"+action,action+"Work",title,fr,
      "Requires "+from+" and the current work revision. Refresh on conflict."+ (finish?" Include a requestId for a disposition.":""),
      "État requis : "+from+". Utilisez la révision actuelle et actualisez les données en cas de conflit."+(finish?" Ajoutez requestId pour un code de conclusion.":""),
      {...agent,body:object({id:uuid,revision:{...integer,minimum:1},...(finish?{requestId:uuid,dispositionId:uuid,attemptId:uuid}:{})},["id","revision"]),
        example:{id:actor,revision:index},responses:snapshot(to?{...task,state:to,revision:index+1}:null,action!=="decline")});
  }
}
