# C13 and C14 isolated telephony verification

December 25, 2026. Two outcomes passed in a disposable Linux amd64
deployment. [Design review](../../CORE_SERVICE_WORK.md#c13-and-c14-station-and-dialing-decisions)
and [contracts](../../V2_IMPLEMENTATION_PLAN.md#c13-and-c14-agent-stations-and-dial-policy)
cover the scope and tradeoffs. The installed V2 cluster remained unchanged.

## Outcomes

| Outcome | Implementation | Post-deployment evidence |
|---|---|---|
| C13. System Admin limits agent stations. Admin provisions agents and the settings owner retires eligible accounts. | `a4ae24b0`, `c830d397`, `e0e8bce2` | Signed-in System and Admin routes showed actual usage. Two creates competed for the last seat. Zero capacity, direct quota reduction, stale sessions, pending calls, active transfer grants and a delegated deletion were refused. Removal released the station, extension, skill and queue associations and dial grants. A replacement received a distinct ID. |
| C14. The settings owner assigns tenant dial plans. Admin and Agent check the effective permission without placing a call. | `c830d397`, `e0e8bce2` | The actual setup handler saved a group and a plan. Two signed-in agents received direct and inherited decisions. Removing and recreating the group restored no grants. Direct permission remained. The stale edit and deletion of an assigned plan failed. The active routing revision remained stable. |

A separate improvement in `22b38b07` covers voicemail return, stale
replays, status after logout, wrong-leg reports and purge authorization.
It extends the [C11 and C12 evidence](telephony.md).

## Reproduction

Use [offline prerequisites](../../../deploy/local/core-services.md#local-verification)
and the [operator guide](../../../deploy/local/TelephonyRouting.md#station-lifecycle-and-dial-permission).
Run from the checkout with cached modules, Docker images and local Chrome.

~~~powershell
& ./deploy/local/Test-LocalMixedIVR.ps1
node deploy/local/Test-Linux.cjs
node deploy/local/Test-CallbackNext.cjs --telephony
node deploy/local/Test-CallbackNext.cjs --extended
node deploy/local/Test-CallbackNext.cjs --recovery
node deploy/local/Test-TaskRouter.cjs --core-services
node cmd/tenantportal/people.test.cjs
node deploy/local/Test-CombinedIVRChrome.cjs
node deploy/local/Test-CallbackAdminChrome.cjs
~~~

Qualification revision `e25bc2da` compiled the handlers and stores into
test executables and copied them to the pinned network-disabled PostgreSQL
container. The API test used TLS for Platform and a private Unix socket
to Tenant Admin. Sign-in used generated accounts. Runtime queries ran
under restricted roles. A separate fixture connection prepared and checked
synthetic data. No carrier, external browser endpoint or live media was used.

| Deployed test input | SHA-256 |
|---|---|
| Tenant Admin | `bbf388425e64d7ead42ba0cc0ba9e16ac947f001063c092876dc727885197abb` |
| Platform | `99b5eff5c8e27248549ef54b17e88e1c4dc3b4e4ff9b59bd8ed5b5947dbe9de7` |
| Voice | `4da97cfb5a75464bb29a328797138e7dd5811bf14b6dea447fc25d67261c77d9` |
| Isolated schema | `c1ec59a9813681e6d6aedb7cf40e3bb869d1464f0ecae52e123888ce59d23d41` |

All 25 top-level telephony cases passed. The legacy rehearsal populated
10,001 active agents and one inactive account without provisioning, then
applied the upgrade. It produced 10,001 stations and a limit of 10,001.
A rollback and two committed reapplications retained existing station IDs.
The Linux build, full Go tests, targeted vet, private core service suite,
extended role and media checks, and offline recovery drill passed.
The [JavaScript regression command](telephony.md) passed 125 tests and
skipped the optional installed reset snapshot. Chrome at 390 pixels covered
lookup beyond the first 100 agents, disabled actions, retirement, group
access, permission checks, IVR and callback administration.

The first restore attempt hit the new active-assignment guard. The corrected
restore releases the stale offer in the retirement transaction. Recovery
completed in 3,165 ms in the local drill, with one of two sentinel writes
outside the recovery point as allowed by that profile. The connector
renderer refused the changed tenant manifest until its digest was reviewed
and updated. Both regressions passed on rerun. Neither result qualifies a
hosted site.

## Voice coverage

| Requirements | Verified locally | Remaining release work |
|---|---|---|
| VOX-1/2/3, CFG-1, WF-4 | Published IVR, DID admission, tenant and generation checks, private mutual TLS, exact event replay, park, queue, answer, bridge and wrap. | Generalize the single local inlet, verify provider binding and live media, and prove shared correlation and failover across replicas. |
| VOX-4, DPL-1 through DPL-4, PHN-5 | Raw full-number checks use the current caller. Prefix substitution, changed policy, missing station proof, policy failure and replay were tested. A private synthetic adapter accepted one request and fenced uncertain results. The source XML restricts SIP to loopback, fixed destinations and disabled registration and transfer. | No real manual adapter is enabled. Prove server-only setup, reject direct SIP INVITE and REFER on the commissioned profile, correlate auto-answer in either arrival order, verify the unmanaged partner pair and settle uncertain transfers. |
| VOX-5, CB-1, ACD-14 | The combined menu admitted a confirmed synthetic callback without delivery. Tests covered replay, abandonment, booking, position and survey handling. Finalized voicemail flowed to the assigned agent. A recipient-only return reached no answer, wrap, completion, Quality review, revocation and purge. The database suite also exercised matched pickup. | Verify agent-first queue callback delivery and recipient-first return audio, bounded retry or deferral and restart on actual stations. Number overrides are refused. An override needs reason, authorization, dial policy and durable intent. |
| VOX-6/7, REC, protected input | Synthetic recording confirmation, consent, hold, transfer, evidence access, withdrawal and sealed-input loopback passed. | Verify the entire recording policy hierarchy, pause boundaries, coach and barge audiences, evidence retention and native protected digit collection. The installed module set lacks the qualified collection path. |
| VOX-8/9, MON, PHN-1 through PHN-6, OPC-5 | Existing routing presence and logical agent stations are distinct. The station ID grants no SIP authority. Unknown ownership prevents manual delivery. | Single-holder 45-second phone lease, five-second renewals, supervisor permission, short-lived credentials, stale unregister protection, two-way audio, waiting calls, takeover and monitoring revocation need end-to-end qualification. |
| VOX-10/11/12, OPC-6 | Hold and transfer settlement, expired claims, survey handling, restore fencing, station quota and retirement guards passed. | Prove live inventory reconciliation, media teardown, NAT keepalive and trunk health, actual conference and park behavior, and inbound troubleshooting on the target installation. |

The read-only [launcher diagnosis](../../../deploy/local/FreeSwitch.md#december-25-launcher-recovery)
found five terminal launchers and missing predecessor retirement evidence.
Keep registration and traffic disabled until requalification. No paid
provider was contacted or registered.
