. (Join-Path $PSScriptRoot 'CallbackStationPublishedUnusedPins.ps1')

function Assert-CallbackStationPublishedUnusedInputs($Plan, $VoicePod, [switch] $ReadyUnclaimed, [switch] $AnsweredUnclaimed) {
    if ($ReadyUnclaimed -and $AnsweredUnclaimed) { throw 'Select one exact prepared recovery path.' }
    $pins = if ($AnsweredUnclaimed) {
        Get-CallbackStationAnsweredUnclaimedPin
        Get-CallbackStationEleventhAnsweredUnclaimedPin
        Get-CallbackStationSixteenthAnsweredUnclaimedPin
    } elseif ($ReadyUnclaimed) {
        Get-CallbackStationReadyUnclaimedPin
        Get-CallbackStationThirteenthReadyUnclaimedPin
    } else { Get-CallbackStationPublishedUnusedPins }
    $pin = @($pins | Where-Object {
        $_.Tenant -ceq $Plan.tenant -and $_.Interaction -ceq $Plan.interaction -and
        $_.Generation -ceq $Plan.generation -and $_.VoicePod -ceq $Plan.voicePod -and $_.Core -ceq $Plan.switchCore -and
        $_.VoicePod -ceq $VoicePod.metadata.uid -and $_.Rollout -ceq $VoicePod.metadata.annotations.'projectpoutine.station-physical-rollout'
    })
    if ($pin.Count -ne 1) {
        throw 'Published-unused recovery requires an exact pinned Station attempt and Voice Pod.'
    }
    $pin = $pin[0]
    $signedNativeAbsence = $null -ne $pin.AdapterBoot
    $executorSize = if ($pin.ExecutorSize) { $pin.ExecutorSize } else { 723 }
    $browserSize = if ($pin.BrowserSize) { $pin.BrowserSize } else { 500 }
    $custodySize = if ($pin.CustodySize) { $pin.CustodySize } else { 382 }
    $journalSize = if ($pin.EmptyCustodyJournalSize) { $pin.EmptyCustodyJournalSize } else { 405 }
    $fileGuard = @'
exact_file() {
    test -f "$1" && test ! -L "$1"
    test "$(stat -c '%u:%g:%a:%h:%s' "$1")" = "65532:65532:$2:1:$3"
    test "$(sha256sum "$1" | cut -d ' ' -f 1)" = "$4"
}
'@
    $files = @{
        'voice-switch' = @"
exact_file /station-executor/provision.json 400 $executorSize $($pin.ExecutorDigest)
exact_file /station-sip-plan/browser.json 440 $browserSize $($pin.BrowserDigest)
exact_file /station-witness-provision/scope.json 440 307 $($pin.WitnessDigest)
"@
        'station-prebridge-plan-publisher' = @"
exact_file /station-prebridge-plans/.recipient-published 400 64 $($pin.RecipientDigest)
exact_file /station-prebridge-plans/terminal/scope.json 440 $custodySize $($pin.CustodyDigest)
"@
        'station-completion-plan-publisher' = @"
exact_file /station-physical-end-plan/input/dispatch.json 440 127 $($pin.EndDigest)
"@
    }
    $spools = @{
        'station-physical-end' = '/station-physical-end-spool'
        'station-physical-terminal-pair' = '/station-physical-terminal-pair-spool'
        'station-physical-bridge' = '/station-physical-bridge-spool'
        'station-physical-connected' = '/station-physical-connected-spool'
        'station-recipient-broker' = '/station-recipient-admission-evidence'
    }
    if ($ReadyUnclaimed -or $AnsweredUnclaimed -or $pin.RequireEmptyExecutionStorage) {
        $files['voice-switch'] += "`n" + @'
for file in /station-executor/ready /station-executor/ready.consumed /station-relay-control/input/scope.json; do
    test ! -e "$file" && test ! -L "$file"
done
'@
        $spools['station-park-proof-reporter'] = '/station-recipient-park-proof-spool'
    }
    if ($pin.RequireEmptyExecutionStorage) {
        $spools['station-terminal-inspect'] = '/station-terminal-custody'
    }
    if ($AnsweredUnclaimed -or $signedNativeAbsence) {
        $files['voice-switch'] += "`n" + @'
handoff=/station-handoff/control
test -d "$handoff" && test ! -L "$handoff"
test -z "$(find "$handoff" -mindepth 1 -print -quit)"
'@
    }
    if ($signedNativeAbsence) {
        $files['station-witness'] = @'
test -d /station-park/control && test ! -L /station-park/control
test -z "$(find /station-park/control -mindepth 1 -print -quit)"
'@
        $files['station-relay'] = @'
for dir in /station-terminal-report/control /station-custody-transfer-ready/control /station-physical-admission-handoff/control /station-recipient-admission-plan; do
    test -d "$dir" && test ! -L "$dir"
    test -z "$(find "$dir" -mindepth 1 -print -quit)"
done
'@
        $files['station-prebridge-plan-publisher'] += "`n" + @'
exact_file /station-prebridge-plans/admission.json 440 0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
for file in /station-prebridge-plans/.admission.json.lock /station-prebridge-plans/terminal/custody-p8.json; do
    test ! -e "$file" && test ! -L "$file"
done
'@
        $nativeRead = @'
perl <<'PERL'
use strict;
use warnings;
sub read_file {
    open(my $input, '<', $_[0]) or die "Native input unavailable\n";
    local $/;
    return <$input>;
}
sub sha256 {
    pipe(my $input, my $send) or die "Native hash unavailable\n";
    pipe(my $receive, my $output) or die "Native hash unavailable\n";
    my $pid = fork();
    defined($pid) or die "Native hash unavailable\n";
    if ($pid == 0) {
        close($send); close($receive);
        open(STDIN, '<&', fileno($input)) && open(STDOUT, '>&', fileno($output)) or die "Native hash unavailable\n";
        exec('/usr/bin/sha256sum') or die "Native hash unavailable\n";
    }
    close($input); close($output);
    binmode($send);
    print {$send} $_[0] or die "Native hash input failed\n";
    close($send) or die "Native hash input failed\n";
    my $line = <$receive>;
    close($receive);
    waitpid($pid, 0);
    $? == 0 && defined($line) && $line =~ /\A([a-f0-9]{64})  -\n\z/ or die "Native hash unavailable\n";
    return pack('H*', $1);
}
my $provision = read_file('/station-executor/provision.json');
$provision =~ /"tokenDigest":"([a-f0-9]{64})"/ or die "Native reference unavailable\n";
my $digest = $1;
my $key_hex = read_file('/station-executor/signing-key');
$key_hex =~ /\A[a-f0-9]{64}\z/ or die "Native credential unavailable\n";
my $key = pack('H*', $key_hex) . ("\0" x 32);
my $verb = "status __CORE__ __RUNTIME__ __BOOT__ __ATTEMPT__ $digest 0 -";
my $auth = unpack('H*', sha256(($key ^ ("\x5c" x 64)) . sha256(($key ^ ("\x36" x 64)) . "station-v2 $verb")));
open(my $native, '-|', '/opt/freeswitch/bin/fs_cli', '-n', '-x', "poutine_station_guard $verb $auth", 'voice-switch')
    or die "Native status unavailable\n";
my @reply = <$native>;
close($native) && grep(/^-ERR station-identity\s*$/, @reply)
    && !grep(/\S/ && !/^-ERR station-identity\s*$/, @reply) or die "Native Station absence was unconfirmed\n";
PERL
'@
        $files['voice-switch'] += "`n" + $nativeRead.Replace('__CORE__', $pin.Core).Replace('__RUNTIME__', $pin.Runtime).
            Replace('__BOOT__', $pin.AdapterBoot).Replace('__ATTEMPT__', $pin.Attempt)
    }
    if ($ReadyUnclaimed -or $AnsweredUnclaimed) {
        $files['station-terminal-inspect'] = @'
folder=/station-terminal-custody
lock=$folder/.writer.lock
journal=$folder/terminal-custody.json
test -d "$folder" && test ! -L "$folder"
test "$(find "$folder" -mindepth 1 -maxdepth 1 | wc -l)" -eq 2
test -f "$lock" && test ! -L "$lock" && test "$(stat -c '%u:%g:%a:%h:%s' "$lock")" = 65533:65533:600:1:0
test -f "$journal" && test ! -L "$journal" && test "$(stat -c '%u:%g:%a:%h:%s' "$journal")" = 65533:65533:600:1:__EMPTY_JOURNAL_SIZE__
test "$(sha256sum "$journal" | cut -d ' ' -f 1)" = '__EMPTY_JOURNAL_SHA__'
'@ -replace '__EMPTY_JOURNAL_SHA__', $pin.EmptyCustodyJournalDigest -replace '__EMPTY_JOURNAL_SIZE__', $journalSize
    }
    $processGuard = @'
set -eu
for entry in /proc/[0-9]*/comm; do
    name=$(cat "$entry" 2>/dev/null) || continue
    case "$name" in voicewatch|browsermedia|timeout) exit 1 ;; esac
done
'@
    foreach ($actor in $VoicePod.spec.containers.name) {
        if ($actor -cin @('voice-observer','voice-browser')) { continue }
        $guard = $processGuard + "`n"
        if ($files.ContainsKey($actor)) { $guard += $fileGuard + "`n" + $files[$actor] + "`n" }
        if ($spools.ContainsKey($actor)) {
            $folder = $spools[$actor]
            $guard += "test -d $folder && test ! -L $folder`n"
            $guard += ('first=$(find {0} -mindepth 1 ! -type d -print -quit)' -f $folder) + "`n" + 'test -z "$first"'
        }
        $encoded = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes(($guard -replace "`r",'')))
        Invoke-ScopedKube exec $VoicePod.metadata.name -c $actor '--' /bin/sh -ec "printf %s $encoded | base64 -d | /bin/sh -se" | Out-Null
    }
}
