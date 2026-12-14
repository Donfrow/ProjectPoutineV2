[CmdletBinding()]
param([switch] $ThirdScope, [switch] $FourthScope, [switch] $FifthScope, [switch] $SixthScope, [switch] $SeventhScope, [switch] $EighthScope,
      [switch] $NinthScope, [switch] $TenthScope, [switch] $EleventhScope, [switch] $TwelfthScope, [switch] $ThirteenthScope,
      [switch] $FourteenthScope, [switch] $FifteenthScope, [switch] $SixteenthScope, [switch] $SeventeenthScope, [switch] $EighteenthScope, [switch] $NineteenthScope,
      [ValidatePattern('\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z')][string] $TwelfthCandidateImage,
      [ValidatePattern('\Adocker\.io/projectpoutine-v2/platform@sha256:(?!0{64}\z)[a-f0-9]{64}\z')][string] $SixteenthCandidateImage)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/CallbackStationPlatformStandby.ps1')
. (Join-Path $root 'deploy/local/CallbackStationThirdRoute.ps1')
$operator = Join-Path $root 'deploy/local/Set-CallbackStationPlatformStandby.ps1'
$parseErrors = $null
$parsed = [Management.Automation.Language.Parser]::ParseFile($operator,[ref]$null,[ref]$parseErrors)
if ($parseErrors) { throw 'The standby operator script does not parse.' }
function Read-ExactAssignment([string] $Name) {
    $matches = @($parsed.FindAll({ param($node) $node -is [Management.Automation.Language.AssignmentStatementAst] -and
        $node.Left -is [Management.Automation.Language.VariableExpressionAst] -and $node.Left.VariablePath.UserPath -ceq $Name -and
        $node.Right.Extent.Text -cne '$null' },$true))
    if ($matches.Count -ne 1) { throw "Expected one standby assignment named $Name." }
    $matches[0].Right.Extent.Text
}

$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$argsKube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'--request-timeout=12s')
$installed = 'projectpoutine-v2'
$qaSuffix = [Guid]::NewGuid().ToString('N').Substring(0,12)
$namespace = "voice-platform-standby-$qaSuffix"
if (@($ThirdScope,$FourthScope,$FifthScope,$SixthScope,$SeventhScope,$EighthScope,$NinthScope,$TenthScope,$EleventhScope,$TwelfthScope,$ThirteenthScope,$FourteenthScope,$FifteenthScope,$SixteenthScope,$SeventeenthScope,$EighteenthScope,$NineteenthScope | Where-Object { $_ }).Count -gt 1) { throw 'Select one Platform replacement scope.' }
$replacement = if ($NineteenthScope) { '332dec13ff' } elseif ($EighteenthScope) { '332dec13fe' } elseif ($SeventeenthScope) { '332dec13fd' } elseif ($SixteenthScope) { '332dec13fc' } elseif ($FifteenthScope) { '332dec13fb' } elseif ($FourteenthScope) { '332dec13fa' } elseif ($ThirteenthScope) { '332dec13f9' } elseif ($TwelfthScope) { '332dec13f8' }
    elseif ($EleventhScope) { '332dec13f7' } elseif ($TenthScope) { '332dec13f6' } elseif ($NinthScope) { '332dec13f5' } elseif ($EighthScope) { '332dec13f4' }
    elseif ($SeventhScope) { '332dec13f3' } elseif ($SixthScope) { '332dec13e2' }
    elseif ($FifthScope) { '332dec13d1' } elseif ($FourthScope) { '332dec13c0' }
    elseif ($ThirdScope) { '332dec13bf' } else { 'bbbf92b231' }
$transition = Get-CallbackStationReplacementTransition $replacement
if ($TwelfthCandidateImage -or $SixteenthCandidateImage) {
    $candidate = if ($SixteenthScope) { $SixteenthCandidateImage } elseif ($TwelfthScope) { $TwelfthCandidateImage }
    if (!$candidate -or ($TwelfthCandidateImage -and $SixteenthCandidateImage) -or
        $candidate -cin @((Get-CallbackStationDiagnosticPlatformImage $transition.priorScope),
            (Get-CallbackStationDiagnosticPlatformImage '332dec13f8'),(Get-CallbackStationDiagnosticPlatformImage '332dec13f7'))) {
        throw 'The provisional exact candidate is only for exact isolated image CAS qualification.'
    }
    $readCommissionedDiagnostic = ${function:Get-CallbackStationDiagnosticPlatformImage}
    function Get-CallbackStationDiagnosticPlatformImage([string] $Scope) {
        if ($Scope -ceq $replacement) { return $candidate }
        & $readCommissionedDiagnostic $Scope
    }
}
$postgresImage = 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$namespaceUID = ''

function Kube {
    & $kubectl @argsKube @args
    if ($LASTEXITCODE -ne 0) { throw 'A scoped standby QA Kubernetes command failed.' }
}

function Submit-Object($Object) {
    $Object | ConvertTo-Json -Depth 80 -Compress | & $kubectl @argsKube create -f - -o json | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0) { throw 'Could not create a scoped disposable standby object.' }
}

function SQL([string] $Statement, [string] $ExpectedFailure = '', [string] $Database = 'poutine_v2') {
    $saved = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $output = @($Statement | & $kubectl @argsKube -n $namespace exec -i postgres '--' /bin/sh -ec `
            'export PGPASSWORD=$(cat /station-db/password); exec psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d $1' sh $Database 2>&1)
        $status = $LASTEXITCODE
    } finally { $ErrorActionPreference = $saved }
    $reply = ($output -join "`n").Trim()
    if ($ExpectedFailure) {
        if ($status -eq 0 -or !$reply.Contains($ExpectedFailure)) { throw 'A guarded standby transaction did not fail as expected.' }
        return
    }
    if ($status -ne 0) { throw 'The disposable standby PostgreSQL command failed.' }
    $reply
}

function Find-TemplateDifference($Expected,$Actual,[string]$Path='') {
    if ($Expected -is [PSCustomObject] -and $Actual -is [PSCustomObject]) {
        $left = @($Expected.PSObject.Properties.Name)
        $right = @($Actual.PSObject.Properties.Name)
        if (($left -join '|') -cne ($right -join '|')) { "Property order or names at $Path" }
        foreach ($key in $left | Where-Object { $_ -cin $right }) {
            Find-TemplateDifference $Expected.$key $Actual.$key "$Path/$key"
        }
    } elseif ($Expected -is [array] -and $Actual -is [array]) {
        if ($Expected.Count -ne $Actual.Count) { "Array size at $Path"; return }
        for ($i=0; $i -lt $Expected.Count; $i++) { Find-TemplateDifference $Expected[$i] $Actual[$i] "$Path/$i" }
    } elseif ($Expected -cne $Actual) { "Value or type at $Path" }
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $installed -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 cluster.'
}
$source = Kube -n $installed get deployment platform-tenant -o json | ConvertFrom-Json
$sourceDatabaseUID = Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}'
$oldTemplate = $source.spec.template
$standby = New-CallbackStationPlatformStandby $oldTemplate $replacement
$scopeChoice = & ([scriptblock]::Create((Read-ExactAssignment 'scopeChoice')))
$tenant = if ($transition) { $transition.tenant } else { 'f5bbc6f9-e004-477e-8953-0788632f00cc' }
$originalBinding = if ($transition) { $transition.binding } else { 'ca991572-791d-441f-a713-48c1edf8b8a2' }
$idlePredicate = & ([scriptblock]::Create((Read-ExactAssignment 'idlePredicate')))
$roleSQL = ($scopeChoice.Values | ForEach-Object { "'$_'" }) -join ','
$transactionNode = @($parsed.FindAll({ param($node) $node -is [Management.Automation.Language.ExpandableStringExpressionAst] -and
    $node.Value.Contains('SELECT pg_advisory_xact_lock(963634)') -and $node.Value.Contains('$sealRoles') },$true))
if ($transactionNode.Count -ne 1 -or $scopeChoice.Count -ne 12) { throw 'The reviewed standby role scope changed.' }

try {
    $label = @{'qa.projectpoutine/standby'=$qaSuffix}
    $created = Submit-Object @{apiVersion='v1';kind='Namespace';metadata=@{name=$namespace;labels=$label}}
    if ($created.metadata.name -cne $namespace -or $created.metadata.uid -cnotmatch '^[0-9a-f-]{36}$') { throw 'Unexpected disposable namespace identity.' }
    $namespaceUID = $created.metadata.uid
    Submit-Object @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name='deny';namespace=$namespace};
        spec=@{podSelector=@{};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}} | Out-Null
    Submit-Object @{apiVersion='apps/v1';kind='Deployment';metadata=@{name='platform-tenant';namespace=$namespace;labels=$label};
        spec=@{replicas=0;selector=$source.spec.selector;template=$oldTemplate}} | Out-Null
    Kube -n $namespace rollout status deployment/platform-tenant --timeout=15s | Out-Null
    $deployment = Kube -n $namespace get deployment platform-tenant -o json | ConvertFrom-Json
    $uid = $deployment.metadata.uid
    $changes = @(& ([scriptblock]::Create((Read-ExactAssignment 'changes'))))
    $patch = Join-Path $root ".cache/standby-qa-patch-$qaSuffix.json"
    function Patch($Changes,[switch] $Reject,[switch] $DryRun) {
        [IO.File]::WriteAllText($patch,(ConvertTo-Json -InputObject $Changes -Depth 80 -Compress))
        $extra = @(); if ($DryRun) { $extra += '--dry-run=server' }
        $saved = $ErrorActionPreference
        try {
            $ErrorActionPreference = 'Continue'
            & $kubectl @argsKube -n $namespace patch deployment platform-tenant --type=json --patch-file $patch @extra -o name 2>&1 | Out-Null
            $status = $LASTEXITCODE
        } finally { $ErrorActionPreference = $saved }
        if (($status -ne 0) -ne $Reject.IsPresent) { throw 'The disposable template compare-and-swap outcome differed.' }
    }
    $foreign = ConvertFrom-Json -InputObject (ConvertTo-Json -InputObject $changes -Depth 80 -Compress)
    $foreign[0].value = [Guid]::NewGuid().ToString()
    Patch $foreign -Reject
    $stale = ConvertFrom-Json -InputObject (ConvertTo-Json -InputObject $changes -Depth 80 -Compress)
    $stale[1].value = '1'
    Patch $stale -Reject
    $drift = ConvertFrom-Json -InputObject (ConvertTo-Json -InputObject $changes -Depth 80 -Compress)
    $drift[2].value.metadata.annotations | Add-Member -NotePropertyName 'qa.projectpoutine/drift' -NotePropertyValue 'unexpected'
    Patch $drift -Reject
    Patch $changes -DryRun
    $before = Kube -n $namespace get deployment platform-tenant -o json | ConvertFrom-Json
    if ((Get-CallbackStationTemplateSHA $before.spec.template) -cne (Get-CallbackStationTemplateSHA $oldTemplate)) { throw 'Dry-run changed the old Platform template.' }
    Patch $changes
    Patch $changes -Reject
    $later = Kube -n $namespace get deployment platform-tenant -o json | ConvertFrom-Json
    if ($later.metadata.uid -cne $uid -or $later.spec.replicas -ne 0 -or
        (Get-CallbackStationStandbyTemplateSHA $later.spec.template) -cne (Get-CallbackStationStandbyTemplateSHA $standby)) {
        Find-TemplateDifference $standby $later.spec.template
        throw 'Exact standby template not retained.'
    }
    Write-Output 'Verified real API old-to-standby CAS, dry-run, and wrong UID/resourceVersion/template refusals.'

    if ($SixthScope -or $TwelfthCandidateImage -or $SixteenthScope -or $SeventeenthScope -or $EighteenthScope -or $NineteenthScope -or
        ($FourteenthScope -and (Get-CallbackStationDiagnosticPlatformImage $replacement) -cne $oldTemplate.spec.containers[0].image)) {
        $model = ConvertFrom-Json -InputObject (ConvertTo-Json -InputObject $later -Depth 80 -Compress)
        $model.metadata.uid = $source.metadata.uid
        if ($null -eq $model.status) { $model | Add-Member -NotePropertyName 'status' -NotePropertyValue ([pscustomobject]@{}) -Force }
        $model.status | Add-Member -NotePropertyName 'readyReplicas' -NotePropertyValue 1 -Force
        $model.status | Add-Member -NotePropertyName 'observedGeneration' -NotePropertyValue $model.metadata.generation -Force
        $diagnosticChanges = @(New-CallbackStationDiagnosticPlatformPatch $model $oldTemplate $replacement)
        if ($diagnosticChanges.Count -ne 4 -or $diagnosticChanges[3].path -cne '/spec/template/spec/containers/0/image' -or
            $diagnosticChanges[3].value -cne (Get-CallbackStationDiagnosticPlatformImage $replacement)) {
            throw 'The diagnostic patch must change only the exact platform image digest.'
        }
        $diagnosticChanges[0].value = $uid
        Patch $diagnosticChanges -DryRun
        $beforeImage = Kube -n $namespace get deployment platform-tenant -o json | ConvertFrom-Json
        if ($beforeImage.spec.template.spec.containers[0].image -ceq $diagnosticChanges[3].value) {
            throw 'The diagnostic dry-run changed the predecessor workload.'
        }
        $badImageCAS = ConvertFrom-Json -InputObject (ConvertTo-Json -InputObject $diagnosticChanges -Depth 80 -Compress)
        $badImageCAS[0].value = [Guid]::NewGuid().ToString()
        Patch $badImageCAS -Reject
        $badImageCAS[0].value = $uid
        $badImageCAS[1].value = '1'
        Patch $badImageCAS -Reject
        $badImageCAS[1].value = $diagnosticChanges[1].value
        $badImageCAS[2].value.metadata.annotations | Add-Member -NotePropertyName 'qa.projectpoutine/image-drift' -NotePropertyValue 'unexpected'
        Patch $badImageCAS -Reject
        Patch $diagnosticChanges
        Patch $diagnosticChanges -Reject
        $afterImage = Kube -n $namespace get deployment platform-tenant -o json | ConvertFrom-Json
        $expectedImageTemplate = New-CallbackStationDiagnosticStandby $oldTemplate $replacement
        if ((Get-CallbackStationStandbyTemplateSHA $afterImage.spec.template) -cne (Get-CallbackStationStandbyTemplateSHA $expectedImageTemplate) -or
            $afterImage.spec.replicas -ne 0) { throw 'The exact diagnostic image swap changed the standby template.' }
        Write-Output 'Verified diagnostic image-only CAS, dry-run, wrong UID/version/template refusals, and stale replay refusal.'
    }

    if ($transition) {
        $removed = @($oldTemplate.spec.containers[0].env | Where-Object name -CMatch '^(V2_CALLBACK_|VOICE_CALLBACK_)')
        if ($removed.Count -ne 77 -or @($removed | Where-Object { $_.valueFrom.secretKeyRef }).Count -ne 19 -or
            @($later.spec.template.spec.containers[0].env | Where-Object name -CMatch '^(V2_CALLBACK_|VOICE_CALLBACK_)').Count -or
            $later.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne $replacement) {
            throw 'The successor patch failed to remove the exact previous profile.'
        }
        $address = '10.43.20.10'
        $routeMap = Submit-Object @{apiVersion='v1';kind='ConfigMap';metadata=@{
            name='voice-route-config';namespace=$namespace;labels=@{'projectpoutine.version'='v2'}};
            data=@{ingressAddress=$address;generation=$originalBinding;browserEnabled='true';mediaEnabled='true'}}
        $thirdStationRouteUID = $routeMap.metadata.uid
        $routeMap.metadata.namespace = $installed
        Assert-CallbackStationThirdRouteConfig $routeMap $address $originalBinding
        $routeOps = @(New-CallbackStationThirdRouteCAS $routeMap @{ingressAddress=$address})
        function Test-RoutePatch($Ops,[switch] $Fail,[switch] $DryRun) {
            [IO.File]::WriteAllText($patch,(ConvertTo-Json -InputObject $Ops -Depth 25 -Compress))
            $option = @()
            if ($DryRun) { $option += '--dry-run=server' }
            $saved = $ErrorActionPreference
            try {
                $ErrorActionPreference = 'Continue'
                & $kubectl @argsKube -n $namespace patch configmap voice-route-config --type=json --patch-file $patch @option 2>&1 | Out-Null
                $status = $LASTEXITCODE
            } finally { $ErrorActionPreference = $saved }
            if (($status -ne 0) -ne $Fail.IsPresent) { throw 'Unexpected route CAS outcome.' }
        }
        Test-RoutePatch $routeOps -DryRun
        $other = ConvertFrom-Json -InputObject (ConvertTo-Json -InputObject $routeOps -Depth 25 -Compress)
        $other[0].value = [Guid]::NewGuid().ToString()
        Test-RoutePatch $other -Fail
        $other[0].value = $routeOps[0].value
        $other[1].value = '1'
        Test-RoutePatch $other -Fail
        $other[1].value = $routeOps[1].value
        $other[2].value.generation = [Guid]::NewGuid().ToString()
        Test-RoutePatch $other -Fail
        Test-RoutePatch $routeOps
        $empty = Kube -n $namespace get configmap voice-route-config -o json | ConvertFrom-Json
        $empty.metadata.namespace = $installed
        Assert-CallbackStationThirdRouteConfig $empty $address ''
        Test-RoutePatch $routeOps -Fail
        Write-Output 'Verified exact replacement route CAS refusal for foreign UID, stale version, and wrong data, plus generation removal.'
    }

    $start = @'
set -eu
umask 077
mkdir /station-db/data
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' >/station-db/password
initdb -D /station-db/data -U v2_bootstrap --auth-local=scram-sha-256 --auth-host=reject --pwfile=/station-db/password --no-locale >/dev/null
exec postgres -D /station-db/data -c listen_addresses= -c shared_buffers=32MB -k /station-db
'@
    Submit-Object @{apiVersion='v1';kind='Pod';metadata=@{name='postgres';namespace=$namespace;labels=$label};spec=@{
        automountServiceAccountToken=$false;enableServiceLinks=$false;restartPolicy='Never';activeDeadlineSeconds=150;
        securityContext=@{fsGroup=999;seccompProfile=@{type='RuntimeDefault'}};
        volumes=@(@{name='database';emptyDir=@{sizeLimit='128Mi'}});containers=@(@{
            name='postgres';image=$postgresImage;imagePullPolicy='Never';command=@('/bin/sh','-ec',$start.Replace("`r`n","`n"));
            env=@(@{name='PGHOST';value='/station-db'},@{name='HOME';value='/station-db'});
            securityContext=@{runAsUser=999;runAsGroup=999;runAsNonRoot=$true;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}};
            resources=@{requests=@{memory='96Mi';cpu='100m'};limits=@{memory='256Mi';cpu='1'}};
            readinessProbe=@{exec=@{command=@('pg_isready','-U','v2_bootstrap','-d','postgres')};periodSeconds=1};
            volumeMounts=@(@{name='database';mountPath='/station-db'})})}} | Out-Null
    Kube -n $namespace wait --for=condition=Ready pod/postgres --timeout=40s | Out-Null
    $pg = Kube -n $namespace get pod postgres -o json | ConvertFrom-Json
    if ($pg.metadata.uid -ceq $sourceDatabaseUID -or $pg.status.containerStatuses[0].imageID -cne $postgresImage) { throw 'Unexpected disposable PostgreSQL image or UID.' }
    SQL 'CREATE DATABASE poutine_v2 OWNER v2_bootstrap;' -Database postgres | Out-Null
    $identity = (SQL 'SELECT concat_ws(''|'',system_identifier,(SELECT oid FROM pg_database WHERE datname=current_database())) FROM pg_control_system();') -split '\|'
    if ($identity.Count -ne 2 -or $identity[0] -cnotmatch '^[1-9][0-9]{9,19}$' -or $identity[0] -ceq '7714077369538420775' -or $identity[1] -cnotmatch '^\d+$') {
        throw 'Disposable PostgreSQL database identity was not independent.'
    }
    $idlePredicate = $idlePredicate.Replace("'7714077369538420775'","'$($identity[0])'").Replace(')=16384',")=$($identity[1])")
    SQL @"
CREATE SCHEMA v2_voice;
CREATE TABLE v2_voice.callback_enrollment_qa_authority(tenant_id uuid,enabled boolean,not_after timestamptz);
CREATE TABLE v2_voice.calls(state text);
CREATE TABLE v2_voice.callback_reservations(state text);
CREATE TABLE v2_voice.callback_station_runtimes(drained_at timestamptz);
CREATE TABLE v2_voice.callback_station_claims(settled_at timestamptz);
CREATE TABLE v2_voice.bindings(generation uuid,enabled boolean,drained boolean);
INSERT INTO v2_voice.callback_enrollment_qa_authority VALUES ('$tenant',false,clock_timestamp()-interval '1 second');
INSERT INTO v2_voice.bindings VALUES ('$originalBinding',false,true);
CREATE ROLE v2_station_standby_qa_foreign LOGIN PASSWORD 'disposable unrelated QA login';
"@ | Out-Null
    $hex = [ordered]@{}
    $random = [Security.Cryptography.RandomNumberGenerator]::Create()
    try {
        foreach ($role in $scopeChoice.Values) {
            $raw = New-Object byte[] 32
            $random.GetBytes($raw)
            $hex[$role] = ([BitConverter]::ToString($raw)).Replace('-','').ToLowerInvariant()
            SQL "CREATE ROLE $role LOGIN NOINHERIT PASSWORD '$($hex[$role])';" | Out-Null
        }
    } finally { $random.Dispose() }
    $catalog = "SELECT concat_ws('|',rolname,oid,rolcanlogin::text,COALESCE(rolpassword,'-')) FROM pg_authid WHERE rolname IN ($roleSQL) ORDER BY rolname;"
    $allOriginal = SQL $catalog
    $foreignCatalog = "SELECT row(oid,rolcanlogin,rolpassword)::text FROM pg_authid WHERE rolname='v2_station_standby_qa_foreign';"
    $foreignOriginal = SQL $foreignCatalog
    $rolesBefore = [ordered]@{}
    $first = $null
    foreach ($line in $allOriginal -split "`n") {
        $field = $line -split '\|'
        $role = $field[0]
        if ($field.Count -ne 4 -or $field[1] -cnotmatch '^\d+$' -or $field[2] -cne 'true' -or
            !(Test-CallbackStationScramVerifier $field[3] $hex[$role]) -or
            (Test-CallbackStationScramVerifier $field[3] ('9'*64))) { throw 'A PostgreSQL-generated SCRAM verifier did not match the exact intended credential.' }
        $rolesBefore[$role] = @{oid=$field[1];login=$field[2];verifier=$field[3]}
        if (!$first) { $first = $role }
    }
    if ($rolesBefore.Count -ne 12) { throw 'Expected twelve disposable receiver logins.' }
    $owned = & ([scriptblock]::Create((Read-ExactAssignment 'owned')))
    $sealRoles = & ([scriptblock]::Create((Read-ExactAssignment 'sealRoles')))
    $block = & ([scriptblock]::Create((Read-ExactAssignment 'block')))
    $transaction = $ExecutionContext.InvokeCommand.ExpandString($transactionNode[0].Value)
    $refusal = 'Callback profile transition still has a route, foreign role, or original session'
    foreach ($fixture in @(@{on='UPDATE v2_voice.bindings SET enabled=true';off='UPDATE v2_voice.bindings SET enabled=false'},
        @{on="INSERT INTO v2_voice.calls VALUES ('parked')";off='DELETE FROM v2_voice.calls'},
        @{on="INSERT INTO v2_voice.callback_reservations VALUES ('reserved')";off='DELETE FROM v2_voice.callback_reservations'})) {
        SQL $fixture.on | Out-Null
        SQL $transaction -ExpectedFailure $refusal
        SQL $fixture.off | Out-Null
        if ((SQL $catalog) -cne $allOriginal) { throw 'The rejected transition changed one or more original login rows.' }
    }
    $oldOID = $rolesBefore[$first].oid
    SQL ($transaction.Replace("AND oid=$oldOID AND",'AND oid=1 AND')) -ExpectedFailure $refusal
    SQL ($transaction.Replace($rolesBefore[$first].verifier, 'foreign-preimage')) -ExpectedFailure $refusal
    'PGPASSWORD="$2" psql -XqAtw -U "$1" -d poutine_v2 -c "SELECT pg_sleep(5)" </dev/null >/station-db/session.out 2>&1 &' |
        & $kubectl @argsKube -n $namespace exec -i postgres '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se -- `$1 `$2" sh $first $hex[$first]
    if ($LASTEXITCODE -ne 0) { throw 'Could not launch the disposable SCRAM session.' }
    $inUse = $false
    for ($try = 0; $try -lt 10; $try++) {
        if ((SQL "SELECT count(*) FROM pg_stat_activity WHERE usename='$first';") -ceq '1') { $inUse=$true; break }
        Start-Sleep -Milliseconds 100
    }
    if (!$inUse) { throw 'The exact old SCRAM login could not establish a real guarded session.' }
    SQL $transaction -ExpectedFailure $refusal
    $closed = $false
    for ($try = 0; $try -lt 25; $try++) {
        if ((SQL "SELECT count(*) FROM pg_stat_activity WHERE usename='$first';") -ceq '0') { $closed=$true; break }
        Start-Sleep -Milliseconds 200
    }
    if (!$closed) { throw 'The disposable SCRAM session did not close.' }
    SQL ($transaction.Replace('COMMIT;',"SELECT 1/0;`nCOMMIT;")) -ExpectedFailure 'division by zero'
    if ((SQL $catalog) -cne $allOriginal -or (SQL $foreignCatalog) -cne $foreignOriginal) { throw 'A rejected or rolled back change modified role preimages.' }
    if (((SQL $transaction) -split "`n")[-1] -cne '12' -or (SQL $foreignCatalog) -cne $foreignOriginal) { throw 'The final transition did not seal all and only the owned roles.' }
    Write-Output 'Verified real PostgreSQL SCRAM matching, stale role preimages, active route/call/reservation/session refusals, fault rollback, and all twelve exact role seals.'
    if ($transition) {
        SQL @"
ALTER TABLE v2_voice.bindings ADD COLUMN tenant_id uuid, ADD COLUMN queue_id uuid, ADD COLUMN media_enabled boolean,
    ADD COLUMN browser_enabled boolean, ADD COLUMN local_callback_offers boolean, ADD COLUMN local_callback_reservations boolean,
    ADD COLUMN disabled_at timestamptz;
UPDATE v2_voice.bindings SET enabled=true, drained=false, tenant_id='$tenant',queue_id='$($transition.queue)',
    media_enabled=true,browser_enabled=true,local_callback_offers=true,local_callback_reservations=true;
"@ | Out-Null
        $foreignBinding = [Guid]::NewGuid().ToString()
        $routeSQL = (Get-CallbackStationThirdRouteDisableSQL $replacement).Replace('7714077369538420775',$identity[0]).Replace('16384',$identity[1])
        $refusal = 'Third-scope predecessor route has active or unrelated authority'
        $routeBefore = SQL "SELECT row(enabled,drained,disabled_at)::text FROM v2_voice.bindings WHERE generation='$originalBinding';"
        foreach ($fixture in @(
            "INSERT INTO v2_voice.bindings(generation,enabled,drained) VALUES ('$foreignBinding',true,false)",
            "INSERT INTO v2_voice.bindings(generation,enabled,drained) VALUES ('$foreignBinding',false,false)"
        )) {
            SQL $fixture | Out-Null
            SQL $routeSQL -ExpectedFailure $refusal
            SQL "DELETE FROM v2_voice.bindings WHERE generation='$foreignBinding';" | Out-Null
        }
        SQL "UPDATE v2_voice.bindings SET queue_id='$foreignBinding';" | Out-Null
        SQL $routeSQL -ExpectedFailure $refusal
        SQL "UPDATE v2_voice.bindings SET queue_id='$($transition.queue)';" | Out-Null
        SQL ($routeSQL.Replace('COMMIT;', "SELECT 1/0;`nCOMMIT;")) -ExpectedFailure 'division by zero'
        if ((SQL "SELECT row(enabled,drained,disabled_at)::text FROM v2_voice.bindings WHERE generation='$originalBinding';") -cne $routeBefore) {
            throw 'Rejected route transitions changed the selected binding.'
        }
        SQL $routeSQL | Out-Null
        $afterRetire = SQL "SELECT disabled_at FROM v2_voice.bindings WHERE generation='$originalBinding' AND NOT enabled;"
        SQL $routeSQL | Out-Null
        if (!$afterRetire -or (SQL "SELECT disabled_at FROM v2_voice.bindings WHERE generation='$originalBinding' AND NOT enabled;") -cne $afterRetire) {
            throw 'The exact route retirement did not retain its first timestamp on replay.'
        }
        Write-Output 'Verified guarded exact route retirement, replay, foreign active and undrained route denial, and rollback.'
    }
} finally {
    if ($patch -and (Test-Path -LiteralPath $patch)) { Remove-Item -LiteralPath $patch }
    if ($namespaceUID) {
        $check = Kube get namespace $namespace -o json | ConvertFrom-Json
        if ($check.metadata.uid -cne $namespaceUID -or $check.metadata.labels.'qa.projectpoutine/standby' -cne $qaSuffix) { throw 'The disposable standby namespace identity changed.' }
        @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$namespaceUID}} | ConvertTo-Json -Compress |
            & $kubectl @argsKube delete --raw "/api/v1/namespaces/$namespace" -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Could not UID-delete the exact standby QA namespace.' }
        Kube wait --for=delete "namespace/$namespace" --timeout=60s | Out-Null
        Write-Output "Removed disposable standby namespace $namespace by UID."
    }
}
