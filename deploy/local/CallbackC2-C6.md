# Local callback qualification C2 through C6

December 23, 2026. The team approved v1, iteration 1 for isolated qualification at 84/100. Security scored 23, scalability 15, architecture 21, experience 12 and functionality 13. Fresh credentials and separate workloads protect the installed service. The tradeoff is that separate trials cannot establish continuity of a single installed attempt across booking, delivery, retries and reports.

## What passed

| Gate | Scope and result | Evidence |
|---|---|---|
| C2 | Disposable PostgreSQL, fresh mutual TLS identities, signed-in reservation, denial of another session, enrollment promotion, browser binding, replay and revocation. The promoted QA identity permits binding only. A separate fixture checked checkout and answer. | [Identity checks](../../build_docs_v2/evidence/callback-c2/c2.json) |
| C3 | A signed-in Agent in a 390 px Chrome window accepted the offer on a disposable switch running the current C1 image. The trial checked reciprocal PCMU audio, owner End, terminal receipts, disposition and capacity release. With recipient terminal proof withheld, settlement and disposition were denied and capacity stayed occupied. This used a test Platform and adapter with an ephemeral database. | [Browser trial](../../build_docs_v2/evidence/callback-c2/c3.json) |
| C4 | Chrome Call Later, durable no-answer deferral and a separate platform fault. Offline process replacements exercised unknown outcome, redelivery, replay and exhaustion after three customer failures. | [Private HTTP and browser](../../build_docs_v2/evidence/callback-c2/c4.json) and [simulator](../../build_docs_v2/evidence/callback-c2/simulator.json) |
| C5 | Reporting and Supervisor views reconciled two attempts on one source, including duplicate handling and grant revocation. That source belonged to the reporting fixture. | [Role checks](../../build_docs_v2/evidence/callback-c2/c4.json) |
| C6 | The isolated C1 switch passed 50 native subtests, including no answer, ringing cancellation and receipt recovery. Seven simultaneous echoes succeeded, the eighth received 503 and subsequent admission recovered. A separate idle process restart preserved the observer and journal. Rotated client and server pins passed on loopback. | [Switch and TLS](../../build_docs_v2/evidence/callback-c2/c6.json) |

## Reproduce

Run separately from the repository root on the Windows V2 host. The browser cases use fixed loopback ports and must run serially, including the reporting clone. The local Workbench check replaces its simulator process. Use an idle simulator. The native checks create temporary deny-all pods and require a drained installed switch. They do not patch the installed switch.

~~~powershell
node deploy/local/CallbackC2.cjs
powershell.exe -NoProfile -File deploy/local/CallbackC3.ps1 -CurrentC1
powershell.exe -NoProfile -File deploy/local/CallbackC3.ps1 -CurrentC1 -ProofLoss
powershell.exe -NoProfile -File deploy/voice/callback332/Test-DisposableCallLaterChrome.ps1
powershell.exe -NoProfile -File deploy/voice/callback332/Test-DisposableCallLaterChrome.ps1 -CustomerNoAnswer
powershell.exe -NoProfile -File deploy/voice/callback332/Test-DisposableCallLaterChrome.ps1 -PlatformPreflight
node deploy/voice/callback332/test-callback334-clone.cjs
node deploy/local/Test-Workbench.cjs --callbacks
node deploy/local/CallbackC6.cjs native
node deploy/local/CallbackC6.cjs restart
go test -count=1 ./internal/voicewire -run TestCallbackStationEnrollment
node --test deploy/local/CallbackReadiness.test.cjs deploy/local/FreeSwitchTopology.test.cjs
~~~

## Installed readiness

[Callback C7](CallbackC7.md) supersedes the generation 58 baseline and verifies alert compatibility on a disposable station profile. The results below describe the earlier release.

Run `node deploy/local/CallbackReadiness.cjs` for a read-only check. Exit 0 means the checks passed, 1 means a certificate expires within seven days, 2 indicates blockers and 3 indicates unavailable checks or an unrecognized template. This is a commissioning diagnostic. It cannot enable delivery. A new deployment template needs an independently verified receipt before the checker can evaluate it.

The [generation 58 verification](../../build_docs_v2/evidence/callback-c2/system58.json) passed. C6b v1 scored 89/100 in iteration 1. The installed v2 checker scored 88/100 in iteration 2 (23 security, 17 scalability, 22 architecture, 12 experience and 14 functionality). The final check pins the current System image, template, owner chain and inventory. It independently compares the original C1 and U1 inventories using the historical System row. A separately rebuilt Docker neighbor was verified by its exact image, replacement event and both inventory hashes. Future replacements require review. The original C1 receipt is unchanged. The installed tools match the source, both endpoints returned 204 and no channels were open.

The [readiness check](../../build_docs_v2/evidence/callback-c2/readiness.json) returned 2 solely for the missing station profile. The historical bootstrap installer rejects every existing V2_CALLBACK_ setting, including V2_CALLBACK_ALERTS required by C1. A compatible commissioning path must preserve that alert worker and verify the replacement identity and current split images before enabling reservations.

Six primary enrollment, promotion, browser and station settings are absent. Provision a fresh tenant-scoped launcher with new trust, enrolled database roles, runtime and issuer identities, exact client and server pins and browser activation. Validate the current split-image topology and replacement scope. The historical offer plans cover retired scopes. Never reuse those scopes or simply turn on the settings. The first dormant launcher certificate expires December 28, 2026 at 21:02:03 UTC. Serving voice certificates have separate March 2027 expiries.

## Closure criteria

1. Commission new enrollment and retain a reversible, verified configuration. Check cross-tenant and sibling-session denial before opening the synthetic route.
2. Carry one installed booking from the [C1 intake](CallbackC1.md) through Agent acceptance, answer, audio, End and wrap-up. Record the same task and attempt references at the station and in both role views.
3. Exercise Call Later, platform failure, customer no answer, exhaustion and an interrupted acknowledgement on installed delivery. Prove no duplicate dial, preserved queue rank and no abandoned capacity. Confirm lifecycle suspension after cancellation and resolution of eligible work. Drain the route.
4. Qualify sustained load, active-call failure, node failover, deployed certificate rotation, monitoring delivery and production carrier access before external use. No external calls were made.
