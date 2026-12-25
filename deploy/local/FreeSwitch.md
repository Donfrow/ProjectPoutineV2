# FreeSWITCH qualification and station recovery

FreeSWITCH is the native voice infrastructure for ProjectPoutine V2. Check the serving process, station identities and individual media features separately. A changed pod UID requires new evidence for that instance. Never replace an old UID in a historical qualification.

## Current local deployment

Use the [December 23 commissioned upgrade](VoiceU1.md) for the installed deployment and recovery checks. The previous single-image qualification below is historical.

## December 25 launcher recovery

Run these checks from the repository root against the dedicated loopback V2 cluster. Stop at the first failure.

~~~powershell
node deploy/local/Recover-StationLaunchers.cjs diagnose
node deploy/local/Recover-StationLaunchers.cjs preflight
~~~

The read-only diagnosis checks the U1 switch and C1 tenant deployment, zero active work, immutable trust, policy selectors, retired plan volumes and all five terminal launcher identities. Preflight also requests server dry runs with temporary names while the originals occupy their names. No pod is created by either command.

**Recovery is blocked as of December 25.** All five launchers matched the December 24 failure. The switch had no channels or gateways. The six historical tenant and runtime pairs required by the [original recovery procedure](Restore-FreeSwitchStations.ps1) no longer have retired and drained records. The [C15 monitor](../../build_docs_v2/evidence/callback-c15/monitor.json) recorded zero runtimes after the authorized test reset. The existing [reset verifier](Check-StateRelease.cjs) expects one surviving tenant and now observes two. That snapshot cannot establish the current identity set. Preserve both tenants and all historical evidence. Do not fabricate old records or remove a tenant to pass this check.

Only after every gate passes and the exact five replacements are authorized, use `node deploy/local/Recover-StationLaunchers.cjs recover`. During an idle maintenance window the tool repeats preflight, blocks voice writes and new sign-ins during each swap, and submits deletion with the predecessor UID and resource version. It requests a second dry run at the exact name and creates only the pinned sleeping actors with empty in-memory plans. No identity, route, registration, policy, gateway or serving deployment is provisioned.

The exclusive intent, per-slot markers and successor receipt are local under `bin/projectpoutine-v2/fs-c7-*`. Preserve them together with `fs-v1-stations.json`. If interrupted, repeat diagnosis and preflight before resuming the same recovery. A missing predecessor requires a recorded request for that slot. A running successor must have the recorded generation, exact template and empty mounts. Unexpected changes stop recovery. Never delete a successor to retry.

After recovery, run `node deploy/local/Recover-StationLaunchers.cjs verify` and `node deploy/local/Check-VoiceU1Trust.cjs`. These checks qualify the dormant launchers only. Serving release and callback activation require independent verification. Run isolated regressions with `node --test --test-isolation=none deploy/local/StationLauncher.test.cjs deploy/local/FreeSwitchTopology.test.cjs deploy/local/CallbackC7Profile.test.cjs`.

## December 22 baseline

On December 22, 2026, the V2 switch remained on its existing deployment and image. The five missing launcher pods for scopes 333dec1607 through 333dec1611 were recreated from existing immutable identities after policy, certificate, predecessor and server dry-run checks. The launchers sleep with empty plans. This restores the enrollment infrastructure. Retired station sessions remain retired. No live route, binding, provider, customer or V1 resource was activated.

**The first launcher certificate expires December 28, 2026 at 21:02:03 UTC.** Renew through a separately commissioned trust generation before use beyond that date. Validate the tenant, issuer, client identity, server pin and both network policies. Repeat verification with the new identities and retain the original receipts. Never extend a date in a manifest to pass the check.

## Verify from the repository root

Run each command separately and stop on any failure. Use the dedicated V2 kubeconfig and desktop-linux context. Run the suite without concurrent deployments.

~~~powershell
node bin/projectpoutine-v2/Check-StateRelease.cjs
powershell.exe -NoProfile -File deploy/local/Restore-FreeSwitchStations.ps1 -Mode Verify
& ./deploy/voice/Test-Voice.ps1 -CurrentFreeSwitchQualification -SecurePauseQualification `
    -ExpectedDigest sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74 `
    -QualificationImageDigest sha256:879d3dff640cdec00ed9527407aac9815f521b5e81586dcb6d17f9df515ad9d4
node bin/projectpoutine-v2/Check-StateRelease.cjs
node --test deploy/local/FreeSwitchTopology.test.cjs
~~~

The installed check compares the original ten pods and 42 container identities separately from the five new UIDs and 15 station container identities. Verify also checks trust, mounts, policies, dormant commands and plan absence. The serving switch must have its commissioned controller chain, 27 running containers, six successful init containers, expected SIP configuration, zero active calls and disabled routes. The media test uses a fresh pod with no Service and a deny-all network policy. Check for cleanup by UID and matching protected inventory before accepting results.

[Deployment and QA record](../../build_docs_v2/evidence/freeswitch-v1/qualification.json) covers proposal FS-v1, iteration 1, approved at 83/100. The design retains pinned identities and separates test calls from serving traffic. Tradeoffs include single-node qualification, expiring trust and operator-led recovery.

| Feature | Native coverage and limits |
| --- | --- |
| 3.40 | PCMU masking through Hold and transfer, resumed audio, recording failure and authorized synthetic review. Real tenant consent, storage and workspace integration remain open. |
| 3.41 | One recipient-first INVITE per synthetic case. Includes no answer, late answer, station timeout and pickup. The stand-in archive and station identity do not qualify live voicemail retrieval. |
| 3.42 | Three SIP endpoints measure Listen, Coach and Barge audiences. Revoking the synthetic grant is followed by commanded teardown, confirmed BYE and denied rejoin. Automatic serving revocation and durable intervention audit remain open. |
| 3.56 | The installed eight-module build omits mod_lua, LuaSocket and LuaSec. The isolated Go receiver passed. Native collection requires a reviewed image containing these dependencies, a fixed mutually authenticated callback, one-use collection and sealed release after execution completion. Do not use raw ESL digit events or treat recording masking as protected collection. |
| 3.58 | A real caller remains parked after station release. The survey checks audible treatment, eligibility, ordering, replay and release. Timeout advances the workflow clock. Consent and disposition are synthetic. Serving integration remains open. |

## Recovery controls

The restoration script defaults to Preflight. Restore is a one-time operation for this specific missing set and refuses an existing manifest. Do not repeat it on this installation. On failure it requests removal only of newly created UIDs. Reconcile any interrupted create against live object identity before retrying. Preserve bin/projectpoutine-v2/fs-v1-stations.json, all existing trust resources and deployment history. The host checker installer keeps the two prior versions with the .before-stations suffix. They apply to the earlier topology only.

The original [3.35 harness](Read-Callback335Baseline.cjs) still requires its own historical instance. Use the current checks above. An image or owner change needs a fresh reviewed baseline with matching media evidence.
