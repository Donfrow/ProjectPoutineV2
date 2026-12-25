[CmdletBinding()]
param([switch] $ReplayRelayMarker, [switch] $Browser)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$docker = 'C:/Program Files/Docker/Docker/resources/bin/docker.exe'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$node = (Get-Command node.exe -CommandType Application).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$tenantBase = 'https://localhost:28443'
$operatorBase = 'https://127.0.0.1:28444'
$stream = 'V2_ROUTING_HISTORY'
$consumer = 'V2_HISTORY'
$run = 'history-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$ca = Join-Path $scratch 'ca.pem'
$transport = Join-Path $scratch 'https.js'
$probe = "$run-broker"
$tunnels = [System.Collections.Generic.List[System.Diagnostics.Process]]::new()
$tunnelsByService = @{}
$brokerClient = 'docker.io/natsio/nats-box:0.19.2@sha256:8031d190c7ee24081f3f27cc939fb647a1eeb29ebb5c60fef9b5b6c7a846d6a2'

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=75s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes history check failed for $($args[0])." }
}

function Invoke-DockerRead {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'Could not read Docker isolation evidence.' }
}

function Get-ExternalInventory {
    $inventory = [ordered]@{
        containers = @()
        networks = @(Invoke-DockerRead network ls --no-trunc --format '{{.ID}} {{.Name}}' |
            Where-Object { ($_ -split ' ')[1] -ne $context } | Sort-Object)
        volumes = @(Invoke-DockerRead volume ls --format '{{.Name}}' |
            Where-Object { $_ -notin @('projectpoutine-v2-dev-storage',"$context-images") } | Sort-Object)
        kubeconfig = 'absent'
    }
    $containers = @(Invoke-DockerRead ps -aq --no-trunc)
    if ($containers.Count) {
        $inventory.containers = @(Invoke-DockerRead inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}} {{json .HostConfig.PortBindings}} {{json .Mounts}} {{json .NetworkSettings.Networks}}' @containers |
            Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" } | Sort-Object)
    }
    $userKubeconfig = Join-Path ([Environment]::GetFolderPath('UserProfile')) '.kube/config'
    if (Test-Path -LiteralPath $userKubeconfig) {
        $inventory.kubeconfig = (Get-FileHash -LiteralPath $userKubeconfig).Hash
    }
    return ($inventory | ConvertTo-Json -Depth 5 -Compress)
}

function Get-Deployment([string] $Name) {
    $deploy = Invoke-Kube -n $namespace get deployment $Name -o json | ConvertFrom-Json
    if ($deploy.metadata.labels.'projectpoutine.version' -ne 'v2') {
        throw "Refusing to use a workload without the V2 ownership label: $Name."
    }
    return $deploy
}

function Start-PrivateTunnel([string] $Service, [int] $Port) {
    if ($tunnelsByService[$Service] -and !$tunnelsByService[$Service].HasExited) { return }
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Port)
    try { $listener.Start() } catch { return } finally { $listener.Stop() }
    $arguments = @('--kubeconfig', ('"{0}"' -f $kubeconfig), '--context', $context, '-n', $namespace,
        'port-forward', '--address', '127.0.0.1', "service/$Service", "${Port}:8443")
    $process = Start-Process -FilePath $kubectl -ArgumentList $arguments -WindowStyle Hidden -PassThru
    $tunnels.Add($process)
    $tunnelsByService[$Service] = $process
}

function Wait-Condition([scriptblock] $Check, [string] $Description) {
    for ($i = 0; $i -lt 50; $i++) {
        $result = & $Check
        if ($result) { return $result }
        Start-Sleep -Milliseconds 450
    }
    throw "Timed out: $Description."
}

function Initialize-Transport {
    @'
const fs = require('node:fs')
const {request} = require('node:https')
const input = JSON.parse(fs.readFileSync(0, 'utf8'))
const url = new URL(input.url)
const body = input.body ? JSON.stringify(input.body) : ''
const headers = {Accept:'application/json'}
if (input.cookie) headers.Cookie = input.cookie
if (input.bearer) headers.Authorization = 'Bearer ' + input.bearer
if (body) Object.assign(headers, {Origin:url.origin,'Content-Type':'application/json','Content-Length':Buffer.byteLength(body)})
const outgoing = request(url, {
    method:body ? 'POST' : 'GET',
    ca:fs.readFileSync(input.ca),
    rejectUnauthorized:true,
    headers,
}, incoming => {
    let text = ''
    incoming.setEncoding('utf8')
    incoming.on('data', part => { text += part })
    incoming.on('end', () => {
        let value
        try { value = JSON.parse(text) } catch {}
        console.log(JSON.stringify({status:incoming.statusCode,value,cookie:incoming.headers['set-cookie']?.[0]?.split(';')[0]}))
    })
})
outgoing.on('error', error => console.log(JSON.stringify({status:0,error:error.code})))
outgoing.setTimeout(8000, () => outgoing.destroy(new Error('timeout')))
outgoing.end(body)
'@ | Set-Content -LiteralPath $transport -Encoding ASCII
}

function Invoke-Http([string] $Path, [hashtable] $Data, [string] $Cookie, [switch] $Operator) {
    $base = if ($Operator) { $operatorBase } else { $tenantBase }
    $call = @{url="$base$Path";ca=$ca;body=$Data;cookie=$Cookie}
    if ($Operator) { $call.bearer = $operatorToken }
    $output = $call | ConvertTo-Json -Compress -Depth 10 | & $node $transport
    if ($LASTEXITCODE -ne 0) { throw 'Verification HTTPS transport failed.' }
    return ($output | ConvertFrom-Json)
}

function Expect-Http($Response, [int[]] $Expected, [string] $Goal) {
    if ($Response.status -notin $Expected) {
        throw "$Goal returned HTTP $($Response.status), expected $($Expected -join '/')."
    }
    return $Response.value
}

function New-Tenant([string] $Suffix) {
    $slug = "$run-$Suffix"
    $email = 'history-admin@example.invalid'
    $password = 'History!' + [Guid]::NewGuid().ToString('N')
    $tenant = Expect-Http (Invoke-Http /api/tenants @{slug=$slug;name="History QA $Suffix";email=$email;password=$password;displayName="History QA $Suffix"} -Operator) @(201) 'Create QA tenant'
    $login = Invoke-Http /api/login @{tenant=$slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in QA tenant administrator' | Out-Null
    if (!$tenant.id -or $login.cookie -notlike '__Host-poutinev2=*') { throw 'QA tenant or session identity missing.' }
    return @{Id=$tenant.id;Slug=$slug;Cookie=$login.cookie}
}

function New-Interaction($Tenant, [string] $Name) {
    $queue = Expect-Http (Invoke-Http /api/admin/queues @{name="History QA $Name"} $Tenant.Cookie) @(201) 'Create QA queue'
    $interaction = Expect-Http (Invoke-Http /api/admin/interactions @{queueId=$queue.id;externalId="$run-$Name";subject="History QA $Name"} $Tenant.Cookie) @(201,202) 'Receive QA interaction'
    Assert-UUID $interaction.id
    Assert-UUID $interaction.eventId
    return @{Id=$interaction.id;Queue=$queue.id;EventId=$interaction.eventId;ReceivedAt=$interaction.receivedAt}
}

function Get-Chronology($Tenant) {
    return Expect-Http (Invoke-Http /api/admin/history -Cookie $Tenant.Cookie) @(200) 'Read signed-in QA chronology'
}

# INT-4, EVT-3. History is newest first. Only admission starts routing revision 1.
function Assert-AdmissionHistory($Interaction, $Events) {
    if ($Events.Count -ne 2) { throw 'Expected exactly one receipt and one admission.' }
    foreach ($event in $Events) {
        Assert-UUID $event.eventId
        if ($event.interactionId -ne $Interaction.Id -or !$event.occurredAt -or
            @($event.PSObject.Properties.Name | Where-Object { $_ -notin @('eventId','interactionId','revision','kind','occurredAt') }).Count) {
            throw 'Unexpected interaction or fields in Admin history.'
        }
    }
    $queued, $receipt = $Events
    if ($receipt.kind -cne 'task.received' -or $receipt.revision -ne 0 -or $receipt.eventId -ne $Interaction.EventId -or
        [DateTimeOffset] $receipt.occurredAt -ne [DateTimeOffset] $Interaction.ReceivedAt -or
        $queued.kind -cne 'interaction.enqueued' -or $queued.revision -ne 1 -or $queued.eventId -eq $Interaction.EventId) {
        throw 'Admin history failed to distinguish the original intake receipt from admission.'
    }
}

function Invoke-Database([string] $SQL) {
    $shell = 'export PGPASSWORD=$POSTGRES_PASSWORD; exec psql -XAtq -v ON_ERROR_STOP=1 -h 127.0.0.1 -U $POSTGRES_USER -d $POSTGRES_DB'
    $argsList = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace,
        'exec','-i','postgres-0','--','sh','-ec',$shell)
    $lines = $SQL | & $kubectl @argsList
    if ($LASTEXITCODE -ne 0) { throw 'History database assertion failed.' }
    return $lines
}

function Invoke-Probe([string] $Shell) {
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Shell.Replace("`r`n", "`n") + "`n"))
    $probeArgs = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace,
        'exec',$probe,'--','sh','-ec',"printf %s $encoded | base64 -d | sh -se")
    $lines = & $kubectl @probeArgs
    if ($LASTEXITCODE -ne 0) {
        $notice = @($lines | Where-Object { $_ -match '^(Unexpected broker permission|Broker denial lacked a permission error)' })
        throw "V2 broker assertion failed. $($notice -join ' ')"
    }
    return $lines
}

function Invoke-Broker([string] $Subject, [string] $Payload, [ValidateSet('foundation','relay','projector')] [string] $Role = 'foundation') {
    if ($Subject -notmatch '^[a-zA-Z0-9_.\$-]+$' -or $Payload.Contains("`n") -or $Payload.Contains("'")) {
        throw 'Invalid QA broker request.'
    }
    $auth = switch ($Role) {
        'foundation' { '--user foundation --password "$FOUNDATION_PASSWORD"' }
        'relay' { '--user history_relay --password "$RELAY_PASSWORD" --inbox-prefix _INBOX.V2_RELAY' }
        'projector' { '--user history_projector --password "$PROJECTOR_PASSWORD" --inbox-prefix _INBOX.V2_PROJECTOR' }
    }
    $shell = "nats --server nats://jetstream:4222 $auth --timeout 5s request '$Subject' '$Payload' --raw"
    return Invoke-Probe $shell | ConvertFrom-Json
}

function Get-JetStreamPVC {
    $pvc = Invoke-Kube -n $namespace get pvc data-jetstream-0 -o json | ConvertFrom-Json
    if (!$pvc.spec.volumeName -or $pvc.status.phase -ne 'Bound') { throw 'JetStream V2 storage was not bound.' }
    return "$($pvc.metadata.uid):$($pvc.spec.volumeName)"
}

function Assert-UUID([string] $Value) {
    if ($Value -notmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { throw 'Expected a QA UUID.' }
}

function Get-Delivery([string] $Tenant, [string] $Event) {
    Assert-UUID $Tenant
    Assert-UUID $Event
    $sequence = Invoke-Database "SELECT stream_sequence FROM v2_history.delivery WHERE tenant_id='$Tenant' AND event_id='$Event';"
    return [int64] $sequence
}

function Assert-DatabaseRoles {
    $check = @'
SELECT (SELECT count(*)=2 FROM pg_roles WHERE rolname IN ('v2_event_relay','v2_event_projector') AND NOT rolsuper AND NOT rolbypassrls)
   AND (SELECT count(*)=2 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='v2_history' AND c.relname IN ('delivery','events') AND c.relrowsecurity AND c.relforcerowsecurity)
   AND NOT has_table_privilege('v2_event_relay','v2_routing.outbox','UPDATE')
   AND NOT has_column_privilege('v2_routing','v2_routing.outbox','id','INSERT')
   AND NOT has_column_privilege('v2_routing','v2_routing.intake_outbox','event_id','INSERT')
   AND NOT has_column_privilege('v2_event_relay','v2_routing.outbox','agent_id','SELECT')
   AND (SELECT relrowsecurity AND relforcerowsecurity FROM pg_class WHERE oid='v2_routing.intake_outbox'::regclass)
   AND has_column_privilege('v2_event_relay','v2_routing.intake_outbox','history_sequence','UPDATE')
   AND NOT has_any_column_privilege('v2_event_relay','v2_routing.intake_outbox','INSERT')
   AND NOT has_table_privilege('v2_event_relay','v2_routing.intake_outbox','DELETE')
   AND NOT EXISTS (SELECT FROM pg_attribute WHERE attrelid='v2_routing.intake_outbox'::regclass AND attnum>0 AND NOT attisdropped
      AND ((attname NOT IN ('tenant_id','id','event_id','event_kind','received_at','history_required','history_sequence')
            AND has_column_privilege('v2_event_relay',attrelid,attnum,'SELECT'))
        OR (attname <> 'history_sequence' AND has_column_privilege('v2_event_relay',attrelid,attnum,'UPDATE'))))
   AND NOT has_column_privilege('v2_routing','v2_routing.intake_outbox','history_sequence','INSERT')
   AND NOT has_column_privilege('v2_routing','v2_routing.intake_outbox','history_sequence','UPDATE')
   AND NOT has_table_privilege('v2_event_projector','v2_history.delivery','INSERT')
   AND NOT has_table_privilege('v2_event_projector','v2_history.events','UPDATE')
   AND NOT has_table_privilege('v2_routing','v2_history.events','INSERT')
   AND NOT has_column_privilege('v2_routing','v2_history.events','digest','SELECT');
'@
    if ((Invoke-Database $check) -ne 't') { throw 'History database role grants or forced RLS were broader than expected.' }
}

function Replay-Marker($Tenant, $Interaction, $Event, [long] $PreviousSequence) {
    Assert-UUID $Tenant.Id
    Assert-UUID $Interaction.Id
    Assert-UUID $Event.eventId
    if ($Tenant.Slug -cnotmatch '^history-qa-[a-f0-9]{12}-a$' -or $Event.revision -ne 1 -or $PreviousSequence -lt 1) {
        throw 'Refusing a delivery rewind outside the exact synthetic fixture scope.'
    }
    $statement = @"
WITH fixture AS (
    SELECT o.tenant_id, o.id FROM v2_routing.outbox o
    JOIN v2_identity.tenants t ON o.tenant_id=t.id
    JOIN v2_routing.interactions i ON (o.tenant_id,o.interaction_id)=(i.tenant_id,i.id)
    WHERE t.slug='$($Tenant.Slug)' AND t.id='$($Tenant.Id)' AND i.id='$($Interaction.Id)'
      AND i.external_id='$run-before-restart' AND o.id='$($Event.eventId)'
      AND o.revision=1 AND o.event_kind='interaction.enqueued'
)
DELETE FROM v2_history.delivery d USING fixture f
WHERE (d.tenant_id,d.event_id)=(f.tenant_id,f.id) AND d.stream_sequence=$PreviousSequence
RETURNING d.stream_sequence;
"@
    if ([long] (Invoke-Database $statement) -ne $PreviousSequence) { throw 'The exact synthetic relay marker was not rewound.' }
    $restored = Wait-Condition { Get-Delivery $Tenant.Id $Event.eventId } 'relay restores its marker after publish-before-marker simulation'
    if ($restored -lt $PreviousSequence) { throw 'Relay restored the marker to an invalid sequence.' }
    $sameEvent = Get-Chronology $Tenant
    Assert-AdmissionHistory $Interaction $sameEvent.events
    if ($sameEvent.events[0].eventId -ne $Event.eventId) {
        throw 'Replayed relay marker changed the immutable projection.'
    }
    Write-Output 'Exact synthetic publish-before-marker crash simulation passed.'
}

function Test-HistoryBrowser($Tenant, $Interaction) {
    $chrome = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
    if (!(Test-Path -LiteralPath $chrome)) { throw 'Chrome is required for the optional History browser check.' }
    $leaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}'
    $config = @{
        chrome = $chrome; url = $tenantBase; cookie = $Tenant.Cookie; interaction = $Interaction.Id
        leaf = $leaf; profile = (Join-Path $scratch 'browser-profile')
    }
    $driver = Join-Path $scratch 'browser.js'
    @'
const {spawn} = require('node:child_process')
const {X509Certificate, createHash} = require('node:crypto')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const {setTimeout: sleep} = require('node:timers/promises')
const input = JSON.parse(readFileSync(0, 'utf8'))
const leaf = new X509Certificate(Buffer.from(input.leaf, 'base64'))
const pin = createHash('sha256').update(leaf.publicKey.export({format:'der', type:'spki'})).digest('base64')
const browser = spawn(input.chrome, [
    '--headless=new','--no-first-run','--no-proxy-server','--disable-background-networking',
    '--disable-component-update','--disable-default-apps','--disable-sync',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1',
    '--remote-debugging-port=0','--remote-debugging-address=127.0.0.1',
    '--ignore-certificate-errors-spki-list=' + pin,'--user-data-dir=' + input.profile,'about:blank',
], {stdio:'ignore', windowsHide:true})
let socket
async function wait(check, problem) {
    for (let attempt = 0; attempt < 45; attempt++) {
        try {
            const result = await check()
            if (result) return result
        } catch {}
        await sleep(150)
    }
    throw new Error(problem)
}
async function verify() {
    const port = await wait(() => Number(readFileSync(join(input.profile,'DevToolsActivePort'),'utf8').split('\n')[0]), 'Chrome did not start.')
    const target = await wait(async () => {
        const tabs = await (await fetch('http://127.0.0.1:'+port+'/json/list')).json()
        return tabs.find(item => item.type === 'page')
    }, 'Chrome did not provide a test tab.')
    socket = new WebSocket(target.webSocketDebuggerUrl)
    await wait(() => socket.readyState === WebSocket.OPEN, 'Chrome test tab was not accessible.')
    let id = 0
    const rpc = (method, params = {}) => new Promise((resolve, reject) => {
        const request = ++id
        const timer = setTimeout(() => {
            socket.removeEventListener('message', receive)
            reject(new Error('Browser command timed out.'))
        }, 3000)
        const receive = event => {
            const message = JSON.parse(event.data)
            if (message.id !== request) return
            socket.removeEventListener('message', receive)
            clearTimeout(timer)
            if (message.error) reject(new Error('Browser command failed.'))
            else resolve(message.result)
        }
        socket.addEventListener('message', receive)
        socket.send(JSON.stringify({id:request, method, params}))
    })
    const evaluate = async expression => {
        const reply = await rpc('Runtime.evaluate',{expression, returnByValue:true})
        if (reply.exceptionDetails) throw new Error('Browser evaluation failed.')
        return reply.result.value
    }
    const [name,value] = input.cookie.split('=')
    await rpc('Network.setCookie',{name,value,url:input.url,path:'/',secure:true,httpOnly:true,sameSite:'Strict'})
    await rpc('Page.navigate',{url:input.url})
    await wait(() => evaluate('!!document.querySelector("[data-section=history]")'), 'Signed-in Admin History navigation did not render.')
    await evaluate('document.querySelector("[data-section=history]").click()')
    await wait(() => evaluate('document.querySelector("#history-rows")?.innerText.includes(' + JSON.stringify(input.interaction) + ')'), 'Known synthetic chronology did not render.')
    const rows = await evaluate('[...document.querySelectorAll("#history-rows tr")].map(row => [...row.cells].map(cell => cell.textContent))')
    if (rows.length !== 6 || rows[5][0] !== 'Task received' || rows[5][2] !== '0' ||
        rows[4][0] !== 'Interaction queued' || rows[4][2] !== '1' || rows.some(row => row[1] !== input.interaction)) {
        throw new Error('Expected the intake receipt and five routing revisions in History.')
    }
    console.log('Signed-in Admin History showed a receipt and five routing revisions in Chrome.')
    await rpc('Browser.close').catch(() => {})
}
verify().catch(error => {
    console.error(error.message)
    process.exitCode = 1
}).finally(() => {
    if (socket?.readyState === WebSocket.OPEN) socket.close()
    if (browser.exitCode === null) browser.kill()
})
'@ | Set-Content -LiteralPath $driver -Encoding ASCII
    $config | ConvertTo-Json -Compress | & $node $driver
    if ($LASTEXITCODE -ne 0) { throw 'Optional History browser verification failed.' }
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -ne $context -or
    $configuration.clusters[0].cluster.server -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to verify history outside the V2 cluster.'
}
foreach ($workload in @('history-relay','history-projector','platform-tenant','platform-system')) {
    $deployment = Get-Deployment $workload
    if ($deployment.spec.replicas -ne 1 -or $deployment.status.readyReplicas -ne 1) { throw "$workload is not Ready." }
}
$services = Invoke-Kube -n $namespace get services -o json | ConvertFrom-Json
if (@($services.items | Where-Object { $_.metadata.name -in @('history-relay','history-projector') }).Count) {
    throw 'V2 event processing workers should have no Service exposure.'
}
$pvcBefore = Get-JetStreamPVC
$inventoryBefore = Get-ExternalInventory
New-Item -ItemType Directory -Path $scratch | Out-Null
$paused = $false
$probeAttempted = $false

try {
    Initialize-Transport
    $certificate = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    [IO.File]::WriteAllBytes($ca, [Convert]::FromBase64String($certificate))
    $tokenBytes = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $operatorToken = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($tokenBytes))
    Wait-Condition {
        Start-PrivateTunnel platform-system 28444
        (Invoke-Http /healthz -Operator).status -eq 204
    } 'system HTTPS verification' | Out-Null
    Wait-Condition {
        Start-PrivateTunnel platform-tenant 28443
        (Invoke-Http /healthz).status -eq 204
    } 'tenant HTTPS verification' | Out-Null
    Assert-DatabaseRoles

    Write-Output "Creating synthetic history tenants $run-a and $run-b."
    $a = New-Tenant a
    $b = New-Tenant b
    $first = New-Interaction $a 'before-restart'

    $initial = Wait-Condition {
        $history = Get-Chronology $a
        if ($history.events.Count -ge 2) { $history.events }
    } 'receipt and admission in signed-in Admin chronology'
    Assert-AdmissionHistory $first $initial
    $eventA = $initial[0]
    $foreign = Expect-Http (Invoke-Http "/api/admin/history?interactionId=$($first.Id)" -Cookie $b.Cookie) @(200) 'Foreign chronology query'
    if ($foreign.events.Count -ne 0) { throw 'A caller-provided interaction ID widened tenant scope.' }
    Expect-Http (Invoke-Http "/api/admin/history/$($first.Id)" -Cookie $b.Cookie) @(404) 'Foreign direct history path' | Out-Null
    Expect-Http (Invoke-Http /api/admin/history) @(401) 'Unauthenticated chronology read' | Out-Null

    $agentEmail = 'history-agent@example.invalid'
    $agentPassword = 'History!' + [Guid]::NewGuid().ToString('N')
    Expect-Http (Invoke-Http /api/admin/agents @{email=$agentEmail;displayName='History QA Agent';password=$agentPassword} $a.Cookie) @(201) 'Create QA Agent' | Out-Null
    $agent = Invoke-Http /api/login @{tenant=$a.Slug;email=$agentEmail;password=$agentPassword}
    Expect-Http $agent @(200) 'Sign in QA Agent' | Out-Null
    Expect-Http (Invoke-Http /api/admin/history -Cookie $agent.cookie) @(403) 'Agent history denial' | Out-Null

    # Create only the synthetic broker probe and its uniquely labeled private policy.
    $labels = @{ 'qa-history' = $run }
    $probeObjects = @{apiVersion='v1';kind='List';items=@(
        @{apiVersion='v1';kind='Pod';metadata=@{name=$probe;namespace=$namespace;labels=$labels};spec=@{
            automountServiceAccountToken=$false; restartPolicy='Never'; terminationGracePeriodSeconds=3; containers=@(
                @{name='nats';image=$brokerClient;imagePullPolicy='IfNotPresent';command=@('sleep','600');env=@(
                    @{name='FOUNDATION_PASSWORD';valueFrom=@{secretKeyRef=@{name='foundation-auth';key='nats-password'}}}
                    @{name='RELAY_PASSWORD';valueFrom=@{secretKeyRef=@{name='history-relay';key='nats-password'}}}
                    @{name='PROJECTOR_PASSWORD';valueFrom=@{secretKeyRef=@{name='history-projector';key='nats-password'}}}
                )}
            )
        }}
        @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name=$probe;namespace=$namespace;labels=$labels};spec=@{
            podSelector=@{matchLabels=$labels};policyTypes=@('Egress');egress=@(
                @{to=@(@{podSelector=@{matchLabels=@{'app.kubernetes.io/name'='jetstream'}}});ports=@(@{protocol='TCP';port=4222})}
                @{to=@(@{namespaceSelector=@{matchLabels=@{'kubernetes.io/metadata.name'='kube-system'}};podSelector=@{matchLabels=@{'k8s-app'='kube-dns'}}});ports=@(@{protocol='UDP';port=53},@{protocol='TCP';port=53})}
            )
        }}
        @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name="$probe-broker";namespace=$namespace;labels=$labels};spec=@{
            podSelector=@{matchLabels=@{'app.kubernetes.io/name'='jetstream'}};policyTypes=@('Ingress');ingress=@(
                @{from=@(@{podSelector=@{matchLabels=$labels}});ports=@(@{protocol='TCP';port=4222})}
            )
        }}
    )}
    $probeAttempted = $true
    $probeObjects | ConvertTo-Json -Compress -Depth 20 | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace create -f -
    if ($LASTEXITCODE -ne 0) { throw 'Could not create V2 broker probe.' }
    Invoke-Kube -n $namespace wait --for=condition=Ready "pod/$probe" --timeout=65s

    $initialSequence = Wait-Condition {
        Get-Delivery $a.Id $eventA.eventId
    } 'relay marker for queue admission'
    Assert-UUID $a.Id
    $receiptSequence = [long] (Invoke-Database "SELECT history_sequence FROM v2_routing.intake_outbox WHERE tenant_id='$($a.Id)' AND id='$($first.Id)' AND event_id='$($first.EventId)' AND history_required;")
    if ($receiptSequence -lt 1 -or $receiptSequence -ge $initialSequence) {
        throw 'Receipt publication must precede queue admission in the stream.'
    }
    $storedReceipt = Invoke-Broker "`$JS.API.STREAM.MSG.GET.$stream" ('{"seq":' + $receiptSequence + '}')
    if ($storedReceipt.message.seq -ne $receiptSequence -or $storedReceipt.message.subject -cne "tenant.$($a.Id).routing.task.received") {
        throw 'Receipt marker does not identify the expected tenant history subject.'
    }
    $envelope = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($storedReceipt.message.data)) | ConvertFrom-Json
    if ($envelope.version -ne 1 -or $envelope.kind -cne 'task.received' -or $envelope.revision -ne 0 -or
        $envelope.tenantId -ne $a.Id -or $envelope.eventId -ne $first.EventId -or $envelope.interactionId -ne $first.Id -or
        [DateTimeOffset] $envelope.occurredAt -ne [DateTimeOffset] $first.ReceivedAt -or @($envelope.PSObject.Properties).Count -ne 7) {
        throw 'Expected a content-free history event with the original receipt identity.'
    }
    $stored = Invoke-Broker "`$JS.API.STREAM.MSG.GET.$stream" ('{"seq":' + $initialSequence + '}')
    if ($stored.message.seq -ne $initialSequence -or !$stored.message.subject -or !$stored.message.data) {
        throw 'The relay marker does not identify a persisted broker message.'
    }
    $original = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($stored.message.data))
    $duplicate = Invoke-Broker $stored.message.subject $original relay
    if ($duplicate.stream -ne $stream -or $duplicate.seq -le $initialSequence) {
        throw 'The broker suppressed the duplicate fixture before it reached the projector.'
    }

    $conflictEvent = $original | ConvertFrom-Json
    $conflictEvent.occurredAt = ([DateTimeOffset] $conflictEvent.occurredAt).AddSeconds(1).ToString('o')
    $conflict = Invoke-Broker $stored.message.subject ($conflictEvent | ConvertTo-Json -Compress)
    $malformed = Invoke-Broker $stored.message.subject '{"version":1}'
    if (!$conflict.seq -or !$malformed.seq -or $malformed.seq -le $conflict.seq) { throw 'Negative broker fixtures were not accepted by the stream.' }
    Wait-Condition {
        [int] (Invoke-Database "SELECT count(*) FROM v2_history.quarantine WHERE (stream_sequence=$($conflict.seq) AND reason='conflicting_identity') OR (stream_sequence=$($malformed.seq) AND reason='invalid_envelope');") -eq 2
    } 'quarantine for conflict and malformed events' | Out-Null
    $infoSubject = "`$JS.API.CONSUMER.INFO.$stream.$consumer"
    $consumerBefore = Wait-Condition {
        $info = Invoke-Broker $infoSubject '{}' projector
        if ($info.ack_floor.stream_seq -ge $malformed.seq) { $info }
    } 'consumer acknowledges malformed and conflicting records after committing quarantine'
    $stable = Get-Chronology $a
    Assert-AdmissionHistory $first $stable.events
    if ($stable.events[0].eventId -ne $eventA.eventId) {
        throw 'Duplicate, conflicting or malformed delivery changed the immutable projection.'
    }
    if ([int] (Invoke-Database "SELECT count(*) FROM v2_history.quarantine WHERE stream_sequence=$($duplicate.seq);") -ne 0) {
        throw 'An identical durable replay was quarantined.'
    }
    Write-Output 'Durable replay and quarantine checkpoint passed.'
    $permissionCheck = @'
deny() {
    user="$1"; password="$2"
    output=$({
        printf 'CONNECT {"user":"%s","pass":"%s","verbose":true,"protocol":1}\r\n' "$user" "$password"
        printf 'PING\r\nPUB $JS.API.INFO 2\r\n{}\r\nPING\r\n'
        sleep 1
    } | nc -w 2 jetstream 4222 || true)
    if ! printf '%s' "$output" | grep -Eiq '^\-ERR .*permission.*publish'; then
        echo 'Broker denial lacked a permission error'; exit 1
    fi
}
nats --server nats://jetstream:4222 --user foundation --password "$FOUNDATION_PASSWORD" --timeout 2s request '$JS.API.INFO' '{}' --raw >/dev/null
deny history_relay "$RELAY_PASSWORD"
deny history_projector "$PROJECTOR_PASSWORD"
'@
    Invoke-Probe $permissionCheck
    if ($ReplayRelayMarker) { Replay-Marker $a $first $eventA $initialSequence }
    Write-Output 'Admin role and tenant scopes, durable replay deduplication, and malformed/conflict quarantine passed.'

    $admin = Expect-Http (Invoke-Http /api/admin -Cookie $a.Cookie) @(200) 'Read QA agent directory'
    $agentRecord = @($admin.agents | Where-Object email -eq $agentEmail)
    if ($agentRecord.Count -ne 1) { throw 'Expected the exact QA-only agent in the directory.' }
    Expect-Http (Invoke-Http /api/admin/members @{agentId=$agentRecord[0].id;queueId=$first.Queue} $a.Cookie) @(200,201) 'Assign history QA agent' | Out-Null
    Expect-Http (Invoke-Http /api/agent/availability @{available=$true} $agent.cookie) @(200) 'Agent marks available for ordered events' | Out-Null
    $work = (Expect-Http (Invoke-Http /api/agent/next @{} $agent.cookie) @(200) 'Offer history QA work').work
    if ($work.id -ne $first.Id) { throw 'Expected only the known synthetic history interaction to be offered.' }
    foreach ($action in @('accept','wrap','complete')) {
        $work = (Expect-Http (Invoke-Http "/api/agent/$action" @{id=$work.id;revision=$work.revision} $agent.cookie) @(200) "Agent $action transition").work
    }
    $ordered = Wait-Condition {
        $chronology = Get-Chronology $a
        if ($chronology.events.Count -eq 6) { $chronology.events }
    } 'receipt and all five routing revisions reach the Admin chronology'
    $expectedEvents = @('task.received','interaction.enqueued','offer.created','offer.accepted','interaction.wrap_up','interaction.completed')
    for ($revision=0; $revision -le 5; $revision++) {
        $row = @($ordered | Where-Object { $_.revision -eq $revision -and $_.interactionId -eq $first.Id })
        if ($row.Count -ne 1 -or $row[0].kind -ne $expectedEvents[$revision]) {
            throw "Unexpected ordered history revision $revision."
        }
    }
    Assert-UUID $a.Id
    Assert-UUID $first.Id
    $deliveryOrder = @(Invoke-Database "SELECT d.stream_sequence FROM v2_history.delivery d JOIN v2_routing.outbox o ON (d.tenant_id,d.event_id)=(o.tenant_id,o.id) WHERE o.tenant_id='$($a.Id)' AND o.interaction_id='$($first.Id)' ORDER BY o.revision;")
    if ($deliveryOrder.Count -ne 5 -or ($deliveryOrder -join ',') -ne (($deliveryOrder | Sort-Object { [long] $_ } -Unique) -join ',')) {
        throw 'Relay stream sequence failed to preserve interaction revision order.'
    }
    Write-Output 'Five routing revisions projected and preserved broker sequence order.'

    $paused = $true
    Invoke-Kube -n $namespace scale deployment/history-projector --replicas=0
    Wait-Condition {
        $current = Invoke-Kube -n $namespace get pods -l 'app.kubernetes.io/name=history-projector' -o json | ConvertFrom-Json
        $current.items.Count -eq 0
    } 'stop the V2 projector while preserving its durable consumer' | Out-Null
    $second = New-Interaction $b 'with-projector-stopped'
    Assert-UUID $b.Id
    Assert-UUID $second.Id
    Wait-Condition {
        [int] (Invoke-Database "SELECT count(*) FROM v2_history.delivery d JOIN v2_routing.outbox o ON o.tenant_id=d.tenant_id AND o.id=d.event_id WHERE o.tenant_id='$($b.Id)' AND o.interaction_id='$($second.Id)';") -eq 1
    } 'relay publishes while the projector is stopped' | Out-Null
    if ((Get-Chronology $b).events.Count -ne 0) { throw 'An event projected before the stopped projector restarted.' }
    Invoke-Kube -n $namespace scale deployment/history-projector --replicas=1
    Invoke-Kube -n $namespace rollout status deployment/history-projector --timeout=75s
    $paused = $false
    $resumed = Wait-Condition {
        $result = Get-Chronology $b
        if ($result.events.Count -ge 2) { $result.events }
    } 'projector resumes the durable consumer after restart'
    Assert-AdmissionHistory $second $resumed
    if ((Get-Chronology $a).events.interactionId -contains $second.Id) {
        throw 'A resumed event was exposed in the wrong tenant.'
    }
    $resumeSequence = Get-Delivery $b.Id $resumed[0].eventId
    $consumerAfter = Wait-Condition {
        $info = Invoke-Broker $infoSubject '{}' projector
        if ($info.ack_floor.stream_seq -ge $resumeSequence) { $info }
    } 'durable consumer acknowledges the event projected after restart'
    if ($consumerAfter.created -ne $consumerBefore.created -or
        $consumerAfter.ack_floor.stream_seq -lt $consumerBefore.ack_floor.stream_seq) {
        throw 'The durable consumer identity or acknowledged offset changed on projector restart.'
    }
    if ((Get-JetStreamPVC) -ne $pvcBefore) { throw 'V2 broker backing storage changed.' }
    if ((Get-ExternalInventory) -ne $inventoryBefore) { throw 'Non-V2 Docker inventory or user kubeconfig changed.' }
    Write-Output "Durable projector restart passed. JetStream PVC, non-V2 Docker metadata and user kubeconfig matched. Synthetic fixtures retained for $run."
    if ($Browser) { Test-HistoryBrowser $a $first }
} finally {
    if ($paused) { Invoke-Kube -n $namespace scale deployment/history-projector --replicas=1 }
    if ($probeAttempted) {
        Invoke-Kube -n $namespace delete 'pod,networkpolicy' -l "qa-history=$run" --ignore-not-found --timeout=55s
    }
    foreach ($process in $tunnels) {
        if (!$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
    }
    if (Test-Path -LiteralPath $scratch) {
        $folder = Get-Item -LiteralPath $scratch
        if ($folder.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $run) -or
            ($folder.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Refusing to remove an unverified history test scratch directory.'
        }
        Remove-Item -LiteralPath $scratch -Recurse -Force
    }
}
