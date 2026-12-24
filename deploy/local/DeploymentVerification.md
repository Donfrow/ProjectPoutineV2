# V2 deployment verification for 3.36–3.58

December 22, 2026. **The active deployment did not pass feature qualification.** The installed application and the in-cluster candidate were checked separately. No live application, data migration, worker, station profile or provider configuration was rolled out.

This is the pre-upgrade baseline. See [subsequent installed acceptance](DeploymentAcceptance.md) for the current deployment.

## Active services

[Installed probes](../../build_docs_v2/evidence/deployment-3.36-3.58/installed.json) used verified HTTPS over loopback forwards to the System and tenant ClusterIP services. Both health checks returned 204. The six core workspace entry points rejected anonymous requests. Nine feature probes returned 404. A 401 proves an authentication boundary only. A 404 and an absent client marker do not, by themselves, establish whether a server-only capability exists.

[Before](../../build_docs_v2/evidence/deployment-3.36-3.58/before.json) and [after](../../build_docs_v2/evidence/deployment-3.36-3.58/after.json) inventories cover workload identities, image IDs, restarts, claims and Docker containers outside the V2 cluster. [Aggregate SQL checks](../../build_docs_v2/evidence/deployment-3.36-3.58/aggregate.json) show zero enabled or undrained voice bindings, unexpired sessions, due callbacks and undelivered outbox rows. Four history quarantine rows remain, the same count as the 3.35 record. Their contents were not examined.

The active voice image matches the expected local image. The current pod UID is `128bea4a-e763-4f9a-8c80-f2e79ad5904f`. The 3.35 native harness requires `e0f96610-d2d2-4e3c-8af4-46d9464d4368`. The five standalone station launchers in the old baseline were absent before testing. Do not reuse the old native evidence as a current result. The observer health command passed. The delivery status field `observing` represents an active spool. An idle disabled installation has no active spool.

## Evidence by milestone

The [candidate record](../../build_docs_v2/evidence/deployment-3.36-3.58/canary.json) identifies the binaries, schema, test names, pod UID and keyboard actions. Each row remains open for signed-in or end-to-end verification on the active installation.

| Milestone | Candidate coverage | Active deployment finding or missing proof |
| --- | --- | --- |
| 3.36 | Booking, voice and preview handlers | Booking timestamps absent on callback requests. |
| 3.37 | Queue position and estimated wait | Position route returned 404. Both SQL helpers absent. |
| 3.38 | Callback rule and worker tests | Client marker present. Alert rules table absent. |
| 3.39 | Recording authorization, consent and retention | Real archive and session integration unverified. |
| 3.40 | Loopback masking, Hold and transfer | Native Secure Pause harness blocked by the changed voice baseline. |
| 3.41 | Recipient claim, exact bridge and lost dispatch | Voicemail tables exist. No current native return call verified. |
| 3.42 | Supervisor listen, coach and barge with synthetic RTP | Authenticated intervention on an installed call unverified. |
| 3.43 | Recording review and appeals | Existing Quality endpoints require login. No signed-in installed review or appeal tested. |
| 3.44 | Reporting and export handlers | Export route returned 404. Civil-zone control marker absent. |
| 3.45 | SMS threading and recovery | Base SMS present. Thread root column and conflicting STOP table absent. |
| 3.46 | IMAP loopback intake | Agent email read returned 404. No deployed intake worker verified. |
| 3.47 | SMTP loopback and reply recovery | Agent reply route returned 404. |
| 3.48 | Local WhatsApp webhook and delivery stand-in | No provider or deployed routing path tested. |
| 3.49 | Signed Custom API receipts and replay | No deployed connector verified. |
| 3.50 | Operator and tenant lifecycle checks | Both mutation routes returned 404. Lifecycle tables and function absent. |
| 3.51 | Six Chrome keyboard journeys at 390 pixels | Active HTTPS checks were anonymous. No live restore or live tenant sign-in. |
| 3.52 | Typed tables and grant checks | Directory rows returned 404. Books and data tables absent. |
| 3.53 | Pinned loopback POST | Workflow connector on deployed workers unverified. |
| 3.54 | Contact book authorization | Contacts returned 404. Contacts table absent. |
| 3.55 | Reported field history and keyboard edits | Agent tools returned 404. Reporting relay unverified. |
| 3.56 | Protected-digit receiver over mutual TLS | Native parked-leg collection and live recording exclusion unverified. |
| 3.57 | Button replay and keyboard reminder | Agent tools returned 404. Reminder marker absent. |
| 3.58 | Final-leg planning, claims and survey exclusions | Installed executor and native survey media unverified. |

## Method and rerun

The team scored iteration 1 at 78/100 because creating and deleting installed test accounts lacked proven transactional cleanup. Iteration 2 scored 88/100 with security 23, scalability 15, architecture 23, user experience 14 and functionality 13. It moved identity writes and all synthetic work into a temporary V2 pod. This protects existing accounts and leaves installed authentication journeys unproven.

The test pod used the cached PostgreSQL image, memory-backed storage, a private Unix socket, no service token, a non-root user and default-deny networking. The runner checked the network policy and connection failure before loading synthetic data. It tested a fresh schema, not migration of existing tenant state. Chrome passed intercepted requests via standard input to the candidate Go handlers. The 51 tests across 15 suites include stand-ins and package tests. This does not exercise the installed ingress, native media, actual external delivery or hosted failover.

Run from the checkout with the V2 lab idle and the existing Go caches, Chrome, kubectl, Node and Docker context available. The temporary pod is the only cluster resource created. The runner deletes it with a UID precondition.

```powershell
node deploy/local/Check-RecoveryHost.cjs
node deploy/local/Check-InstalledFeatures.cjs
node deploy/local/Test-DeploymentCanary.cjs
node deploy/local/Check-RecoveryHost.cjs
```

Check each exit code. Compare the two host snapshots. A successful inventory command means probes completed, even when features are absent. Inspect the recorded statuses before deciding on deployment. To close the gaps, qualify the schema upgrade and rollback, integrate the missing runtime owners and provision scoped test identities. Revalidate the native station baseline before exercising media.
