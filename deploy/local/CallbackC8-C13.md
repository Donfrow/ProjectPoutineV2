# Callback qualification C8 through C13

Scope is the local Windows V2 installation and disposable test environments. The [receipts](../../build_docs_v2/evidence/callback-c8/) separate installed checks from isolated delivery. No carrier call or external notification is part of these commands.

## December 23, 2026 results

The [installed trial](../../build_docs_v2/evidence/callback-c8/bootstrap.json) passed mutual TLS. Both unbound and foreign lookups returned 404. A credential for a different purpose returned 403. The restored tenant and switch passed both health checks with HTTP 204. The 15-pod early-exit receipt predates the setup deployment. The later full trial restored 16 ready pods. The [postflight monitor](../../build_docs_v2/evidence/callback-c8/monitor.json) found five sealed roles, zero active station connections and two warnings for certificate expiry and an unrelated container replacement.

The [Chrome trials](../../build_docs_v2/evidence/callback-c8/c9.json) and [no-answer recovery](../../build_docs_v2/evidence/callback-c8/c10.json) passed independently. Installed delivery remains disabled.

## Installed bootstrap and recovery

Run from the repository root during a drained maintenance window. The tenant uses Recreate. A full trial interrupts the tenant twice, including restoration. Keep other cluster changes paused. Do not run a second instance or start an isolated browser pod during verification.

~~~powershell
node deploy/local/Release-CallbackC1.cjs verify
node deploy/local/CallbackC8.cjs interrupt
node deploy/local/CallbackC8.cjs verify
~~~

Check each exit before proceeding. The first command verifies the strict release. The second exercises controlled early exit after role provisioning. The third stages a fresh, network-isolated launcher with a blank plan, deploys the temporary profile, and probes the tenant's private lookup endpoint through loopback port forwarding. The probe checks the server pin, method enforcement, unbound and foreign tenant lookups and refusal of the browser credential. No activation plan, binding or runtime is issued.

Both trial modes use a fresh synthetic tenant and two temporary login roles. Cleanup reseals access, leaves the synthetic tenant inactive for audit, removes scoped resources with UID checks and validates the original templates. A replaced tenant pod receives a new receipt. Original receipts remain available. The System, voice and setup deployments must stay unchanged.

If the process has stopped with bin/projectpoutine-v2/callback-c1/c8-running.json present, preserve that file and run the following from the same checkout.

~~~powershell
node deploy/local/CallbackC8.cjs recover
node deploy/local/Release-CallbackC1.cjs verify
~~~

Stop if ownership, resource UIDs or templates differ. A lost create acknowledgment can require manual reconciliation against the API audit record. Never infer ownership from the name alone. A controlled early exit does not establish recovery from host loss.

### Inventory

C8a checks System generation 61 and the new tenant-admin-setup deployment, ReplicaSet, pod, service, selectors and complete specs. The live inventory contains 16 pods and 58 container entries including init containers. Historical comparisons remove exactly the verified setup row before reconstructing older inventories. New receipts retain the live hash. The clone includes schema owner names as restricted roles without carrying over installed passwords, memberships or privileges.

## Isolated delivery and recovery

~~~powershell
powershell.exe -NoProfile -File deploy/local/CallbackC3.ps1 -CurrentC1 -C9History
powershell.exe -NoProfile -File deploy/local/CallbackC3.ps1 -CurrentC1 -C9History -ProofLoss
node deploy/local/CallbackC10.cjs
~~~

- C9 links a signed-in Chrome attempt on the C1 voice image to native receipts and Admin history. The settled branch shows bridge, paired wrap-up and completion. The lost-proof branch shows only bridge and retains capacity. Replaying events produces no duplicates. Agent access to Admin history is denied. The fixture calls the production relay and projector with a test transport.
- C10 follows a synthetic no-answer attempt through withheld proof, replay, due processing and rank preservation in disposable PostgreSQL. A fresh process retries after a simulated lost History acknowledgment. No-answer settlement releases capacity. The due sweep resumes one item at its original queue rank.
- C11 checks Reporting and Supervisor counts for that same no-answer attempt and Supervisor denial after revocation. The settled Chrome attempt uses a separate database and covers Admin history.
- C12 covers process replacement and idempotent projection in the isolated fixture. It does not resolve an uncertain native dial after a switch failure.

## C13 sealed-state monitoring

~~~powershell
node deploy/local/CallbackMonitor.test.cjs
node deploy/local/CallbackMonitor.cjs
~~~

Use the JSON schema 1 observation with its start and end timestamps. Discard observations older than two minutes. Exit 0 means healthy for the sealed baseline, 1 warning, 2 critical and 3 unknown. Treat unknown as requiring investigation. The command grants no activation approval. The trust verifier requires an idle installation. Partial reads, changed snapshots and collection longer than two minutes are unknown. Inspect individual checks even when the overall status is unknown.

Counts cover eligible waiting work, due bookings and deferrals over one minute late, alert backlog and leases, active reservations, native arms, QA authority, runtime, bindings, station logins and switch channels. Verify the strict release independently. Only a single running FastLaneFamily ID substitution that reproduces the historical neighbor inventory can be advisory. The strict verifier continues to check the exact replacement and image.

Investigate certificate warnings inside seven days. The earliest dormant launcher expiry is December 28, 2026 at 21:02:03 UTC. Rotate or formally retire affected identities before expiry and recheck trust and the release. Serving voice certificates have separate March 2027 expiries.

## Release dependencies

Obtain fresh native authority and an enrolled station with private key custody, a scoped plan and tested revocation. Run one installed booking through the signed-in Agent, answer, two-way audio, End, disposition, broker and role reports with the same identifiers. Repeat under cancellation, Call Later, no answer, exhaustion, lost dial acknowledgment and active-call failure. Verify repeated recovery without duplicate dials and drain the route. Production also needs sustained load, node failover, certificate rotation, an active-service monitor and alert delivery tests before carrier validation.

## Review record

All decisions were version 1, iteration 1. Scores follow security, scalability, architecture, user experience and functionality.

| Proposal | Score | Benefit | Limitation |
| --- | --- | --- | --- |
| C8 through C13 | 85 (22/15/23/12/13) | Reversible installed bootstrap and correlated isolated evidence | Requires maintenance and separate activation authority |
| C8a inventory | 89 (23/17/23/12/14) | Preserves live and historical identity checks | Replacement requires fresh review |
| C13 monitoring | 88 (23/17/22/13/13) | Redacted status and explicit uncertainty | Single observations require external scheduling and freshness enforcement |
