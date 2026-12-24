# FreeSWITCH qualification and station recovery

FreeSWITCH is the native voice infrastructure for ProjectPoutine V2. Check the serving process, station identities and individual media features separately. A changed pod UID requires new evidence for that instance. Never replace an old UID in a historical qualification.

## Current local deployment

Use the [December 23 commissioned upgrade](VoiceU1.md) for the installed deployment and recovery checks. The previous single-image qualification below is historical.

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
