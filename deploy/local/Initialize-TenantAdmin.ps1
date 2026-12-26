$ErrorActionPreference='Stop'
$k=@('--kubeconfig',(Join-Path $PSScriptRoot '..\..\bin\projectpoutine-v2\kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2')
function Invoke-SetupSQL([string]$Statement){
 $Statement | kubectl @k exec -i postgres-0 -- psql -XqAt -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1
 if ($LASTEXITCODE){throw 'Tenant setup database initialization failed'}
}
$existing=kubectl @k get secret tenant-admin-db --ignore-not-found -o name
if($LASTEXITCODE){throw 'Unable to check setup database secret'}
if(!$existing){
 $random=New-Object byte[] 32
 [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($random)
 $password=[BitConverter]::ToString($random).Replace('-','')
 Invoke-SetupSQL "CREATE ROLE v2_tenant_admin LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS PASSWORD '$password';"
 $dsn="postgres://v2_tenant_admin:$password@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable"
 @{apiVersion='v1';kind='Secret';metadata=@{name='tenant-admin-db';labels=@{'projectpoutine.version'='v2'}};stringData=@{dsn=$dsn}} | ConvertTo-Json -Depth 6 | kubectl @k create -f -
 if($LASTEXITCODE){throw 'Could not create setup secret'}
}
Invoke-SetupSQL (Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'tenant-admin.sql'))
Invoke-SetupSQL (Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'tenant-dial-cleanup.sql'))
Invoke-SetupSQL (Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'tenant-profile.sql'))
Invoke-SetupSQL (Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'tenant-variables.sql'))
Invoke-SetupSQL (Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'station-observation.sql'))
