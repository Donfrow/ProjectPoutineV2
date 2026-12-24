function Get-CallbackStationProtectedSipSHA256([string] $Value) {
    $hasher = [Security.Cryptography.SHA256]::Create()
    try { ([BitConverter]::ToString($hasher.ComputeHash([Text.Encoding]::UTF8.GetBytes($Value))) -replace '-','').ToLowerInvariant() }
    finally { $hasher.Dispose() }
}

function Read-CallbackStationPublicSipXML([string] $Value) {
    if (!$Value -or $Value.Length -gt 12000) { throw 'The protected Voice XML is outside its public byte bound.' }
    $settings = [Xml.XmlReaderSettings]::new()
    $settings.DtdProcessing = [Xml.DtdProcessing]::Prohibit
    $settings.XmlResolver = $null
    $settings.MaxCharactersInDocument = 12000
    $text = [IO.StringReader]::new($Value)
    $reader = [Xml.XmlReader]::Create($text,$settings)
    try {
        $xml = [Xml.XmlDocument]::new()
        $xml.XmlResolver = $null
        $xml.Load($reader)
        return $xml
    } finally { $reader.Dispose(); $text.Dispose() }
}

function New-CallbackStationProtectedSipConfigMap {
    param([Parameter(Mandatory)]$Baseline,
        [Parameter(Mandatory)][ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $Scope)
    $baseXML = $Baseline.data.'freeswitch.xml'
    $before = '70c2355a5ebcbdfe4b8fd75c481d62ce948d10d0583868666047f6dda540cf1c'
    if ($Baseline.apiVersion -cne 'v1' -or $Baseline.kind -cne 'ConfigMap' -or
        $Baseline.metadata.name -cne 'voice-switch' -or $Baseline.metadata.namespace -cne 'projectpoutine-v2' -or
        $Baseline.metadata.uid -cne '304e5d3a-1f75-494c-ab15-c3138569a383' -or
        $Baseline.metadata.resourceVersion -cne '63306' -or $Baseline.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $Baseline.metadata.deletionTimestamp -or $Baseline.immutable -or $Baseline.binaryData -or
        ($Baseline.data.PSObject.Properties.Name -join '|') -cne 'freeswitch.xml' -or
        $baseXML -isnot [string] -or (Get-CallbackStationProtectedSipSHA256 $baseXML) -cne $before) {
        throw 'Expected the exact installed public V2 stock Voice configuration.'
    }

    $xml = Read-CallbackStationPublicSipXML $baseXML
    $original = $xml.OuterXml
    $dialplan = $xml.SelectSingleNode('/document/section[@name="dialplan"]')
    $rate = $xml.SelectSingleNode('/document/section[@name="configuration"]/configuration[@name="switch.conf"]/settings/param[@name="sessions-per-second"]')
    $profiles = $xml.SelectSingleNode('/document/section[@name="configuration"]/configuration[@name="sofia.conf"]/profiles')
    $stock = $profiles.SelectSingleNode('profile[@name="voice-switch"]')
    $additions = [Collections.Generic.List[Xml.XmlNode]]::new()
    foreach ($lane in @(
        @{profile='voice-callback-station';port='5074';context='voice-callback-station'},
        @{profile='voice-callback-guard';port='5072';context='voice-callback-guard-disabled'}
    )) {
        $profile = $stock.CloneNode($true)
        $profile.SetAttribute('name',$lane.profile)
        $profile.SelectSingleNode('settings/param[@name="sip-port"]').SetAttribute('value',$lane.port)
        $profile.SelectSingleNode('settings/param[@name="context"]').SetAttribute('value',$lane.context)
        $bind = $xml.CreateElement('param')
        $bind.SetAttribute('name','bind-params')
        $bind.SetAttribute('value','transport=udp')
        $null = $profile.SelectSingleNode('settings').AppendChild($bind)
        $additions.Add($profiles.AppendChild($profile))
    }

    $zones = $xml.CreateDocumentFragment()
    $zones.InnerXml = @'
<context name="voice-callback-station">
  <extension name="protected-callback-station">
    <condition field="destination_number" expression="^7004$">
      <action application="answer"/>
      <action application="set" data="park_timeout=5:ALLOTTED_TIMEOUT"/>
      <action application="park"/>
    </condition>
  </extension>
</context>
<context name="voice-callback-qualification">
  <extension name="voice-private-recipient-park">
    <condition field="${poutine_voice_observer}" expression="^v2-callback-recipient$" break="on-false"/>
    <condition field="destination_number" expression="^7006$">
      <action application="sched_hangup" data="${poutine_callback_cutoff} ALLOTTED_TIMEOUT"/>
      <action application="set" data="park_timeout=22:ALLOTTED_TIMEOUT"/>
      <action application="park"/>
    </condition>
  </extension>
</context>
'@
    foreach ($zone in @($zones.ChildNodes | Where-Object NodeType -EQ Element)) { $additions.Add($dialplan.AppendChild($zone)) }
    # The pinned FreeSWITCH gate pre-decrements its counter and denies at zero.
    # Three admits the two original callback legs in one interval.
    if ($rate.value -cne '2') { throw 'The stock native session rate changed.' }
    $rate.SetAttribute('value','3')
    $candidateXML = $xml.OuterXml
    $rate.SetAttribute('value','2')
    foreach ($node in $additions) { $null = $node.ParentNode.RemoveChild($node) }
    if ($additions.Count -ne 4 -or $xml.OuterXml -cne $original) { throw 'Protected Voice composition changed the stock XML.' }

    $hash = Get-CallbackStationProtectedSipSHA256 $candidateXML
    [pscustomobject]@{
        SHA256=$hash
        Manifest=[ordered]@{
            apiVersion='v1';kind='ConfigMap';immutable=$true
            metadata=[ordered]@{
                name="voice-station-sip-$Scope";namespace='projectpoutine-v2'
                labels=[ordered]@{'projectpoutine.version'='v2';'projectpoutine.station-physical-rollout'=$Scope}
                annotations=[ordered]@{'projectpoutine.station-sip-sha256'=$hash}
            }
            data=[ordered]@{'freeswitch.xml'=$candidateXML}
        }
    }
}

function Assert-CallbackStationProtectedSipConfigMap {
    param([Parameter(Mandatory)]$Candidate,[Parameter(Mandatory)]$Plan)
    $expected = $Plan.Manifest.metadata
    if ($Candidate.apiVersion -cne 'v1' -or $Candidate.kind -cne 'ConfigMap' -or !$Candidate.immutable -or
        $Candidate.metadata.name -cne $expected.name -or $Candidate.metadata.namespace -cne $expected.namespace -or
        $Candidate.metadata.uid -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z' -or
        !$Candidate.metadata.resourceVersion -or $Candidate.metadata.deletionTimestamp -or $Candidate.metadata.ownerReferences -or
        $Candidate.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $Candidate.metadata.labels.'projectpoutine.station-physical-rollout' -cne $expected.labels.'projectpoutine.station-physical-rollout' -or
        $Candidate.metadata.annotations.'projectpoutine.station-sip-sha256' -cne $Plan.SHA256 -or $Candidate.binaryData -or
        ($Candidate.data.PSObject.Properties.Name -join '|') -cne 'freeswitch.xml' -or
        $Candidate.data.'freeswitch.xml' -cne $Plan.Manifest.data.'freeswitch.xml' -or
        (Get-CallbackStationProtectedSipSHA256 $Candidate.data.'freeswitch.xml') -cne $Plan.SHA256) {
        throw 'The protected Station ConfigMap is outside its exact scoped public XML pin.'
    }
}

function New-CallbackStationPlatformPreflightSipConfigMap {
    param([Parameter(Mandatory)]$Baseline,
        [Parameter(Mandatory)][ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $Scope,
        [Parameter(Mandatory)][ValidatePattern('\A333dec160[45]\z')][string] $ReplacementScope)

    $restore = New-CallbackStationProtectedSipConfigMap -Baseline $Baseline -Scope $Scope
    $protectedXML = $restore.Manifest.data.'freeswitch.xml'
    $xml = Read-CallbackStationPublicSipXML $protectedXML
    $profilesPath = '/document/section[@name="configuration"]/configuration[@name="sofia.conf"]/profiles'
    $profiles = $xml.SelectNodes($profilesPath)
    $guard = $xml.SelectNodes("$profilesPath/profile[@name='voice-callback-guard']")
    if ($profiles.Count -ne 1 -or $guard.Count -ne 1 -or
        $xml.SelectNodes("$profilesPath/profile/settings/param[@name='sip-port' and @value='5072']").Count -ne 1 -or
        $xml.SelectNodes("$profilesPath/profile[@name='voice-switch']/settings/param[@name='sip-port' and @value='5060']").Count -ne 1 -or
        $xml.SelectNodes("$profilesPath/profile[@name='voice-callback-station']/settings/param[@name='sip-port' and @value='5074']").Count -ne 1 -or
        $guard[0].SelectNodes("settings/param[@name='sip-port' and @value='5072']").Count -ne 1 -or
        $guard[0].SelectNodes("settings/param[@name='bind-params' and @value='transport=udp']").Count -ne 1 -or
        $guard[0].SelectNodes("settings/param[@name='context' and @value='voice-callback-guard-disabled']").Count -ne 1) {
        throw 'The protected Voice configuration lacks one exact synthetic recipient guard profile.'
    }

    # Delete the exact serialized stanza without re-serializing any sibling or dialplan byte.
    $stanza = $guard[0].OuterXml
    $start = $protectedXML.IndexOf($stanza,[StringComparison]::Ordinal)
    if ($start -lt 0 -or $protectedXML.LastIndexOf($stanza,[StringComparison]::Ordinal) -ne $start) {
        throw 'The recipient guard profile has no unambiguous byte span in the protected Voice configuration.'
    }
    $faultXML = $protectedXML.Remove($start,$stanza.Length)
    $null = $guard[0].ParentNode.RemoveChild($guard[0])
    if ((Read-CallbackStationPublicSipXML $faultXML).OuterXml -cne $xml.OuterXml -or
        (Get-CallbackStationProtectedSipSHA256 $faultXML.Insert($start,$stanza)) -cne $restore.SHA256) {
        throw 'The fault configuration did not reconstruct the exact guarded Voice configuration.'
    }
    $sha = Get-CallbackStationProtectedSipSHA256 $faultXML
    [pscustomobject]@{
        Scope=$Scope;ReplacementScope=$ReplacementScope;SHA256=$sha;RestorePlan=$restore
        Manifest=[ordered]@{
            apiVersion='v1';kind='ConfigMap';immutable=$true
            metadata=[ordered]@{
                name="voice-station-platform-fault-$Scope";namespace='projectpoutine-v2'
                labels=[ordered]@{'projectpoutine.version'='v2';'projectpoutine.station-physical-rollout'=$Scope;
                    'projectpoutine.station-replacement'=$ReplacementScope}
                annotations=[ordered]@{'projectpoutine.station-sip-sha256'=$sha;
                    'projectpoutine.station-sip-restore-sha256'=$restore.SHA256}
            }
            data=[ordered]@{'freeswitch.xml'=$faultXML}
        }
    }
}

function Assert-CallbackStationPlatformPreflightSipConfigMap {
    param([Parameter(Mandatory)]$Candidate,[Parameter(Mandatory)]$Plan)
    Assert-CallbackStationProtectedSipConfigMap -Candidate $Candidate -Plan $Plan
    if ($Plan.ReplacementScope -cnotin @('333dec1604','333dec1605') -or $Candidate.metadata.name -cne "voice-station-platform-fault-$($Plan.Scope)" -or
        $Candidate.metadata.labels.'projectpoutine.station-physical-rollout' -cne $Plan.Scope -or
        $Candidate.metadata.labels.'projectpoutine.station-replacement' -cne $Plan.ReplacementScope -or
        $Candidate.metadata.annotations.'projectpoutine.station-sip-restore-sha256' -cne $Plan.RestorePlan.SHA256 -or
        $Plan.RestorePlan.Manifest.metadata.name -cne "voice-station-sip-$($Plan.Scope)" -or
        $Plan.RestorePlan.Manifest.metadata.namespace -cne $Candidate.metadata.namespace -or
        (Get-CallbackStationProtectedSipSHA256 $Plan.RestorePlan.Manifest.data.'freeswitch.xml') -cne $Plan.RestorePlan.SHA256 -or
        $Candidate.metadata.annotations.'projectpoutine.station-sip-restore-sha256' -ceq $Plan.SHA256) {
        throw 'The platform fault ConfigMap or its exact guarded restoration is outside the commissioned scope.'
    }
}

function Get-CallbackStationProtectedSipNativeProbe {
    param([Parameter(Mandatory)][ValidatePattern('\A(?-i:[a-f0-9]{64})\z')][string] $SHA256)
    @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /voice-config/freeswitch.xml | cut -d ' ' -f 1)" = '__CONFIG_SHA__'
awk '$5 == "/voice-config" && $6 ~ /^ro(,|$)/ { good++ } END { exit good != 1 }' /proc/self/mountinfo
status=$(/opt/freeswitch/bin/fs_cli -n -x status voice-switch)
printf '%s\n' "$status" | grep -Eq 'session\(s\) per Sec out of max 3,'
printf '%s\n' "$status" | grep -Eq '^8 session\(s\) max$'
profiles=$(/opt/freeswitch/bin/fs_cli -n -x 'sofia status' voice-switch)
printf '%s\n' "$profiles" | awk '
    $1 == "voice-switch" && $2 == "profile" && $3 ~ /@127\.0\.0\.1:5060$/ && $4 == "RUNNING" { ordinary++ }
    $1 == "voice-callback-guard" && $2 == "profile" && $3 ~ /@127\.0\.0\.1:5072(;transport=udp)?$/ && $4 == "RUNNING" { guard++ }
    $1 == "voice-callback-station" && $2 == "profile" && $3 ~ /@127\.0\.0\.1:5074(;transport=udp)?$/ && $4 == "RUNNING" { station++ }
    $2 == "profile" && $1 !~ /^[0-9]+$/ { profiles++ }
    END { exit !(ordinary == 1 && guard == 1 && station == 1 && profiles == 3) }'
awk '$2 == "0100007F:13D0" { guard++ } $2 == "0100007F:13D2" { station++ }
    $2 ~ /:(13D0|13D2)$/ && $2 !~ /^0100007F:/ { bad++ }
    END { exit !(guard == 1 && station == 1 && !bad) }' /proc/net/udp
awk '$2 ~ /:(13D0|13D2)$/ { bad++ } END { exit bad != 0 }' /proc/net/tcp /proc/net/tcp6 /proc/net/udp6
printf '%s\n' protected-station-sip-ready
'@ -replace '__CONFIG_SHA__',$SHA256
}

function Get-CallbackStationPlatformPreflightSipNativeProbe {
    param([Parameter(Mandatory)][ValidatePattern('\A(?-i:[a-f0-9]{64})\z')][string] $SHA256)
    @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /voice-config/freeswitch.xml | cut -d ' ' -f 1)" = '__CONFIG_SHA__'
awk '$5 == "/voice-config" && $6 ~ /^ro(,|$)/ { good++ } END { exit good != 1 }' /proc/self/mountinfo
status=$(/opt/freeswitch/bin/fs_cli -n -x status voice-switch)
printf '%s\n' "$status" | grep -Eq 'session\(s\) per Sec out of max 3,'
printf '%s\n' "$status" | grep -Eq '^8 session\(s\) max$'
test "$(/opt/freeswitch/bin/fs_cli -n -x 'sofia xmlstatus profile voice-callback-guard' voice-switch)" = 'Invalid Profile!'
profiles=$(/opt/freeswitch/bin/fs_cli -n -x 'sofia status' voice-switch)
printf '%s\n' "$profiles" | awk '
    $1 == "voice-switch" && $2 == "profile" && $3 ~ /@127\.0\.0\.1:5060$/ && $4 == "RUNNING" { ordinary++ }
    $1 == "voice-callback-station" && $2 == "profile" && $3 ~ /@127\.0\.0\.1:5074(;transport=udp)?$/ && $4 == "RUNNING" { station++ }
    $1 == "voice-callback-guard" || $3 ~ /:5072(;|$)/ { guard++ }
    $2 == "profile" && $1 !~ /^[0-9]+$/ { profiles++ }
    END { exit !(ordinary == 1 && station == 1 && profiles == 2 && !guard) }'
awk '$2 == "0100007F:13C4" { ordinary++ } $2 == "0100007F:13D2" { station++ }
    $2 ~ /:13D0$/ || ($2 ~ /:13D2$/ && $2 !~ /^0100007F:/) { bad++ }
    END { exit !(ordinary == 1 && station == 1 && !bad) }' /proc/net/udp
awk '$2 ~ /:(13D0|13D2)$/ { bad++ } END { exit bad != 0 }' /proc/net/tcp /proc/net/tcp6 /proc/net/udp6
printf '%s\n' platform-preflight-station-sip-ready
'@ -replace '__CONFIG_SHA__',$SHA256
}
