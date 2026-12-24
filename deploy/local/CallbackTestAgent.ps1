[CmdletBinding()]
param()
$ErrorActionPreference='Stop'
$dir = Join-Path $PSScriptRoot '../../bin/projectpoutine-v2/ai-reset-20261223'
$admin = Import-Clixml -LiteralPath (Join-Path $dir 'admin.xml')
$path = Join-Path $dir 'callback-agent.xml'
if (!(Test-Path -LiteralPath $path)) {
    $bytes = New-Object byte[] 32
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    $secure = ConvertTo-SecureString ([Convert]::ToBase64String($bytes)) -AsPlainText -Force
    [Array]::Clear($bytes,0,$bytes.Length)
    [PSCredential]::new('callback.agent@example.invalid',$secure) | Export-Clixml -LiteralPath $path -NoClobber
}
$agent = Import-Clixml -LiteralPath $path
@{admin=@{email=$admin.UserName;password=$admin.GetNetworkCredential().Password}
  agent=@{email=$agent.UserName;password=$agent.GetNetworkCredential().Password}} |
  ConvertTo-Json -Compress | node (Join-Path $PSScriptRoot 'CallbackTestAgent.cjs')
exit $LASTEXITCODE
