$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationProtectedSipConfig.ps1')

function Assert-Exact($Value,[string] $Message) {
    if (!$Value) { throw $Message }
}

function Assert-Rejected([scriptblock] $Action) {
    try { & $Action | Out-Null } catch { return }
    throw 'An altered protected SIP input was accepted.'
}

$source = [IO.File]::ReadAllText((Join-Path $PSScriptRoot '../voice/voice.yaml')) -replace "`r",''
$public = [regex]::Match($source,'(?ms)^  freeswitch\.xml: \|\n(?<config>(?:^    [^\n]*\n)+)(?=^---\n)')
Assert-Exact $public.Success 'The stock Voice ConfigMap no longer contains the exact public XML fixture.'
$stock = [pscustomobject]@{
    apiVersion='v1';kind='ConfigMap'
    metadata=[pscustomobject]@{name='voice-switch';namespace='projectpoutine-v2';uid='304e5d3a-1f75-494c-ab15-c3138569a383';
        resourceVersion='63306';labels=[pscustomobject]@{'projectpoutine.version'='v2'}}
    data=[pscustomobject]@{'freeswitch.xml'=($public.Groups['config'].Value -replace '(?m)^    ','')}
}
$first = New-CallbackStationProtectedSipConfigMap -Baseline $stock -Scope 'a11ce00001'
$second = New-CallbackStationProtectedSipConfigMap -Baseline $stock -Scope 'a11ce00002'
Assert-Exact ($first.SHA256 -ceq 'f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de' -and
    $second.SHA256 -ceq $first.SHA256 -and $first.Manifest.metadata.name -cne $second.Manifest.metadata.name) 'Composed public XML or scoping changed.'

$original = Read-CallbackStationPublicSipXML $stock.data.'freeswitch.xml'
$candidate = Read-CallbackStationPublicSipXML $first.Manifest.data.'freeswitch.xml'
$switch = '/document/section[@name="configuration"]/configuration[@name="switch.conf"]/settings'
$rate = $candidate.SelectSingleNode("$switch/param[@name='sessions-per-second']")
$stockRate = $original.SelectSingleNode("$switch/param[@name='sessions-per-second']")
Assert-Exact ($rate.value -ceq '3' -and $stockRate.value -ceq '2' -and
    $candidate.SelectSingleNode("$switch/param[@name='max-sessions']").value -ceq '8') 'The exact two-leg session allowance or original max sessions changed.'
$profiles = '/document/section[@name="configuration"]/configuration[@name="sofia.conf"]/profiles'
$ordinary = $candidate.SelectSingleNode("$profiles/profile[@name='voice-switch']")
foreach ($lane in @(
    @{name='voice-callback-station';port='5074';context='voice-callback-station'},
    @{name='voice-callback-guard';port='5072';context='voice-callback-guard-disabled'}
)) {
    $actual = $candidate.SelectSingleNode("$profiles/profile[@name='$($lane.name)']")
    Assert-Exact ($actual.settings.param | Where-Object { $_.name -ceq 'bind-params' -and $_.value -ceq 'transport=udp' }) 'Expected one UDP-only protected SIP profile.'
    foreach ($name in @('sip-ip','rtp-ip','ext-sip-ip','ext-rtp-ip')) {
        Assert-Exact ($actual.SelectSingleNode("settings/param[@name='$name']").value -ceq '127.0.0.1') 'Protected SIP has a non-loopback address.'
    }
    foreach ($name in @('apply-inbound-acl','local-network-acl')) {
        Assert-Exact ($actual.SelectSingleNode("settings/param[@name='$name']").value -ceq 'loopback.auto') 'Protected SIP lost a loopback ACL.'
    }
    Assert-Exact ($actual.SelectSingleNode('settings/param[@name="sip-port"]').value -ceq $lane.port -and
        $actual.SelectSingleNode('settings/param[@name="context"]').value -ceq $lane.context) 'Protected SIP port or private context changed.'
    $copy = $actual.CloneNode($true)
    $copy.SetAttribute('name','voice-switch')
    $copy.SelectSingleNode('settings/param[@name="sip-port"]').SetAttribute('value','5060')
    $copy.SelectSingleNode('settings/param[@name="context"]').SetAttribute('value','voice-switch')
    $null = $copy.SelectSingleNode('settings').RemoveChild($copy.SelectSingleNode('settings/param[@name="bind-params"]'))
    Assert-Exact ($copy.OuterXml -ceq $ordinary.OuterXml) 'Protected SIP changed other inherited registration, transfer, or audio settings.'
    $null = $actual.ParentNode.RemoveChild($actual)
}
$dialplan = '/document/section[@name="dialplan"]'
$station = $candidate.SelectSingleNode("$dialplan/context[@name='voice-callback-station']")
$recipient = $candidate.SelectSingleNode("$dialplan/context[@name='voice-callback-qualification']")
Assert-Exact ($null -eq $candidate.SelectSingleNode("$dialplan/context[@name='voice-callback-guard-disabled']")) 'The recipient SIP profile acquired an inbound route.'
Assert-Exact ($station.extension.condition.expression -ceq '^7004$' -and
    ($station.extension.condition.action.application -join '|') -ceq 'answer|set|park' -and
    $station.extension.condition.action[1].data -ceq 'park_timeout=5:ALLOTTED_TIMEOUT') 'Protected Station lost its exact private answer and Park.'
$conditions = $recipient.extension.condition
Assert-Exact ($conditions[0].field -ceq '${poutine_voice_observer}' -and $conditions[0].expression -ceq '^v2-callback-recipient$' -and
    $conditions[0].break -ceq 'on-false' -and $conditions[1].expression -ceq '^7006$' -and
    ($conditions[1].action.application -join '|') -ceq 'sched_hangup|set|park' -and
    $conditions[1].action[0].data -ceq '${poutine_callback_cutoff} ALLOTTED_TIMEOUT' -and
    $conditions[1].action[1].data -ceq 'park_timeout=22:ALLOTTED_TIMEOUT') 'Recipient Park lost its native marker or cutoff.'
$null = $station.ParentNode.RemoveChild($station)
$null = $recipient.ParentNode.RemoveChild($recipient)
$rate.SetAttribute('value',$stockRate.value)
Assert-Exact ($candidate.OuterXml -ceq $original.OuterXml) 'Anything outside the four protected nodes and exact two-leg rate allowance changed.'

$readback = $first.Manifest | ConvertTo-Json -Depth 10 -Compress | ConvertFrom-Json
$readback.metadata | Add-Member -NotePropertyName uid -NotePropertyValue '6f61bb28-6934-4ae7-9e2f-cdd10b35cf30'
$readback.metadata | Add-Member -NotePropertyName resourceVersion -NotePropertyValue '1234'
Assert-CallbackStationProtectedSipConfigMap -Candidate $readback -Plan $first
Assert-Rejected { Assert-CallbackStationProtectedSipConfigMap -Candidate $readback -Plan $second }
$readback.immutable = $false
Assert-Rejected { Assert-CallbackStationProtectedSipConfigMap -Candidate $readback -Plan $first }
$readback.immutable = $true
$readback.data.'freeswitch.xml' = $readback.data.'freeswitch.xml'.Replace('127.0.0.1','0.0.0.0')
Assert-Rejected { Assert-CallbackStationProtectedSipConfigMap -Candidate $readback -Plan $first }
$stock.metadata.resourceVersion = '63307'
Assert-Rejected { New-CallbackStationProtectedSipConfigMap -Baseline $stock -Scope 'a11ce00001' }
$stock.metadata.resourceVersion = '63306'
$stock.data.'freeswitch.xml' = $stock.data.'freeswitch.xml'.Replace('value="2"','value="4"')
Assert-Rejected { New-CallbackStationProtectedSipConfigMap -Baseline $stock -Scope 'a11ce00001' }
Assert-Rejected { Read-CallbackStationPublicSipXML '<!DOCTYPE config [<!ENTITY probe "not allowed">]><config>&probe;</config>' }

Write-Output 'Exact immutable SIP map, four-node composition, two-leg rate, stock roundtrip, private loopback profiles, Park fences, and invalid maps passed.'
