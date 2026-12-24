# Local voice controls

The [commissioned switch upgrade](VoiceU1.md) replaces the December 23 predecessor inventory used below. Use its installed checks for the current paired release. The predecessor image pins and tenant-only release verifier below apply to the pre-upgrade snapshot.

Use synthetic accounts, loopback SIP and the dedicated V2 context only. Keep the production provider configuration empty. A tenant update does not activate the switch, provision a station or authorize an outbound destination.

## Verification

Run from the repository root on the V2 workstation. Run the Docker and Kubernetes suites serially. The switch tests compare the surrounding installation before and after each run.

~~~powershell
$env:GOCACHE="$PWD/bin/projectpoutine-v2/go-cache"
$env:GOMODCACHE="$PWD/bin/projectpoutine-v2/go-module-cache"
$env:GOPROXY="off"
go test -count=1 ./cmd/... ./internal/... ./deploy/...
go vet ./cmd/... ./internal/... ./deploy/...
node deploy/local/Test-CallbackNext.cjs --native
node deploy/local/Test-CallbackNext.cjs --extended
node deploy/local/Test-CallbackNext.cjs
powershell.exe -NoProfile -File deploy/voice/protected/Run.ps1
& ./deploy/voice/Test-Voice.ps1 -CurrentFreeSwitchQualification -SecurePauseQualification -SurveyPromptQualification `
    -ExpectedDigest sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74 `
    -QualificationImageDigest sha256:879d3dff640cdec00ed9527407aac9815f521b5e81586dcb6d17f9df515ad9d4
~~~

The native database suite uses private PostgreSQL over a Unix socket. It exercises the routing database role with a temporary assignment, including the survey, monitoring, recording and voicemail return handlers. The extended suite also checks narrow keyboard journeys and offline restore. The protected-digit launcher uses a separate installed Docker image. [Protected collection](../voice/protected/README.md)

## Workspace checks

* **3.58** In Admin, select a queue on an enabled local media binding and assign a Quality reviewer under Call assistance and surveys. With a bridged caller who agrees to stay, choose the survey End action before the last 18 seconds of the call. The local resolution question accepts 1 for yes and 2 for no. Quality can mark an unresolved result reviewed once. An ordinary End never requests a survey. The local phone question has a 5-second input window and 15-second safety cutoff. The separate workflow engine has a 10-minute deadline and a 15-minute hold limit. The short local call does not demonstrate either long timer.
* **3.40** Grant connected-call playback independently of voicemail access. The assigned Agent confirms consent before recording. Wait for Secure Pause confirmation before treating capture as masked. Withdraw consent to revoke access. Verify playback and then revoke the Quality grant. The local service restricts playback to finalized segments less than 24 hours old. An interrupted final upload needs investigation.
* **3.41** Prepare a synthetic loopback recipient using the voicewatch voicemail-return-pickup or voicemail-return-no-answer command in the isolated switch namespace. Open the assigned active voicemail in Agent. Choose Return local voicemail. Pair the station using 7004 after answer. A lost dial acknowledgement must stay unresolved until the original leg is accounted for. Do not retry against a new archive or destination.
* **3.42** Grant queue access to a Supervisor before granting Listen, Coach or Barge separately. Pair a separate station within eight seconds. Check both audiences and stop the session. Queue removal invalidates dependent grants. Sessions have a 10-second switch cutoff in addition to authorization polling. A recorded claim is not proof that audio started.
* **3.56** Run the isolated protected-digit launcher. It requires an exact image ID and uses its own temporary trust material. This operator test does not enable a protected step in a tenant workflow.

## Release procedure

The installed December 23 tenant image is `faaf1891acaf`. Its platform binary ID is `83ed3979e2ab276bdd62b7d0300236a3268b947f99f63c184d115b0b42908f5c`. Use the following read-only checks.

~~~powershell
node bin/projectpoutine-v2/Check-StateRelease.cjs
node deploy/local/Release-VoiceControls.cjs verify 83ed3979e2ab276bdd62b7d0300236a3268b947f99f63c184d115b0b42908f5c
~~~

The signed-in check `node deploy/local/Accept-Platform.cjs --voice-controls` creates a synthetic tenant, tests media grants and existing workspace paths, then suspends that tenant and purges its sessions. It requires no active route. The callback release verifier compares an older template. Use the voice controls verifier for this version.

Use Release-VoiceControls.cjs stage to rehearse the additive migration twice inside a rolled-back transaction, test the tenant build in a private canary and verify a dry-run patch. Pass the resulting platform binary SHA-256 as the final argument to deploy, verify or rollback. Deployment saves a Windows profile-encrypted database backup. Rollback retains the additive schema and restores the recorded tenant template. For this build the rollback target is 43443a2615ea, which predates the voicemail return fix. Preserve the previous image, original station receipts and the tenant claim. The serving switch requires independent qualification and commissioning before enabling any route.
