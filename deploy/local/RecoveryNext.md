# Local capacity and recovery drill

December 22, 2026 · [Measured record](../../build_docs_v2/evidence/recovery-3.59-3.68/qualification.json) · [Roadmap](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md)

The published sequence stopped at 3.51. The team used working labels 3.59 through 3.68 for local prerequisites drawn from F6 and Appendix I after completing the F5 fixtures. This drill changes only disposable resources. It gives no authority to promote a site, enable external effects or approve a hosted rollout.

## Installed V2 operator release

On December 22, 2026 the local V2 host activated release `7a9fb5d1768a07128f84e658d8b20822c45105260beaad9e635b6242f5acc2ff`. The [installed manifest](../../build_docs_v2/evidence/recovery-3.59-3.68/installed-manifest.json) hashes the launcher, scripts, precompiled Linux test binary and frozen schema. The launcher checks those files on each invocation. The local host and operator remain trusted. Node 24.19.0 and Docker 29.10.1 with the desktop-linux context and pinned PostgreSQL image were used. No Go compiler or source checkout is required to run the installed kit.

Deployment proposal v1, iteration 1 scored **85/100** independently. Security scored 22 for isolated execution and file checks, scalability 15 for single-host serialization, architecture 23 for staged activation and rollback, usability 12 for the standalone entry point and functionality 13 for the verified operator scope. This installed the ten milestones' operator tools. No Kubernetes service or application schema changed.

The candidate passed the drill before activation. The [activated release](../../build_docs_v2/evidence/recovery-3.59-3.68/installed-run.json) then ran from outside the checkout. It admitted 934 requests per second in the synthetic workload and completed recovery through fresh signed-in reporting in 3,255 ms. One later write was intentionally outside the recovery point. The runner removed both temporary containers. Eight installed evidence checks and three installer tests passed, including altered files, redirected paths, competing promotions and failed activation.

The [before](../../build_docs_v2/evidence/recovery-3.59-3.68/host-before.json) and [after](../../build_docs_v2/evidence/recovery-3.59-3.68/host-after.json) inventories matched. Seven deployments, three StatefulSets and 15 pods were ready. All 226 claims were bound. Image IDs, pod identities, three existing restarts and other Docker container identities and states were unchanged. The voice observer was healthy with zero channels or pending events.

From the repository root in PowerShell, use the installed launcher

```powershell
$kit = (Resolve-Path bin/projectpoutine-v2/recovery/Recovery.cjs).Path
node $kit status
node $kit test
node $kit run
Get-Content build_docs_v2/evidence/recovery-3.59-3.68/installed-run.json | node $kit check
```

The check rejects receipts over 24 hours old. For a fresh receipt pass just the JSON following EVIDENCE from the new run. To rebuild the same reviewed inputs, run `node deploy/local/Install-RecoveryKit.cjs`. It checks the Linux binary and SQL against the qualified digests, verifies the candidate and restores the prior pointer if the selected release fails verification. For manual rollback use `node $kit rollback RELEASE_ID` with the full current ID from status. The first installation has no predecessor, so rollback deactivates it and preserves the artifacts.

## Original qualification review and decision

Independent review approved iteration 1 of v1 at **85/100** for isolated implementation. Security earned 22/25 for scoped roles, source isolation and revocation replay, with no independent report signature. Scalability earned 16/20 for measured overlap and backpressure on a single host. Architecture earned 22/25 for verified physical recovery and durable event reconciliation, with broker and site failures still open. Usability earned 12/15 for operator diagnostics and real signed-in HTTP journeys. Functionality earned 13/15 for ten bounded increments with synthetic dependencies.

The Skeptic required a successful post-backup write, exclusion of a later write, a new timeline, rejection of a live source connection and a reconnect attempt, a missing interior event and an explicit count of lost acknowledgments. Review also tightened the digest comparison immediately before restore, matched projected business fields under their tenant scope and required the report to include the new admission.

## Measured results

Run `4bffdaf5-1266-4380-9734-434fe7cd6d07` used the pinned PostgreSQL image, a one GiB container, private Unix sockets and no container network or mounts from the host. Both database instances lived in the same disposable failure domain.

| Working label | Observed result |
| --- | --- |
| 3.59 · Local workload and recovery profile | The predeclared lab limits were p99 below 2 seconds, recovery below 120 seconds and one intentionally excluded acknowledgment. All passed. |
| 3.60 · Admission load | One quiet writer and four noisy writers admitted 500 interactions in 792,954 µs, about 630 per second. Latencies include pool waits and commits. |
| 3.61 · Isolation and backpressure | All 100 quiet requests overlapped noisy traffic. Cross-tenant queue use failed. At 1,000 live items, the noisy tenant refused new work, replayed the original ID, rejected changed content and accepted one retry after completion. Quiet work still advanced. |
| 3.62 · Interrupted event delivery | The first process ended after projecting event eight and losing its delivery acknowledgment. A fresh process replayed the same event once with no duplicate projection. |
| 3.63 · Backup and recovery manifest | A verified physical base backup took 547 ms. The runner checked the binary, schema, backup manifest, WAL position and 1,226 outbox identities and revisions. An in-memory encrypted manifest rejected changed ciphertext and the wrong version. |
| 3.64 · Point-in-time recovery | A separate postmaster recovered archived WAL to the named point at LSN `0/402AF28`. Timeline 1 advanced to 2. The first post-backup acknowledgment survived. The later acknowledgment was deliberately excluded. |
| 3.65 · Access and ownership | The primary database blocked connections and terminated a live client. Before application reads, the recovery worker cleared restored sessions, reapplied the independently retained user denial and lifecycle revision, and fenced the previous offer. |
| 3.66 · Event and timer reconciliation | Sequence four was missing despite equal delivery and projection counts. Replay reconciled all 20 fixture event identities in 81,397 µs including setup and timer checks. Two router reads produced one expiration event for the overdue offer. |
| 3.67 · Signed-in recovery | A stale cookie and removed Agent login failed. Admin created a queue and admitted work. Reporting could read exactly one projected admission and could not submit work. |
| 3.68 · Operator evidence check | The CLI accepted the fresh record. Eight automated tests covered successful input and failure cases including inconsistent metrics, mixed runs, stale reports, tampering and invalid encoding. |

| Request time in µs | p50 | p95 | p99 | Maximum |
| --- | ---: | ---: | ---: | ---: |
| Quiet baseline, 100 requests | 2,734 | 4,302 | 7,939 | 10,813 |
| Quiet under load, 100 requests | 2,261 | 2,803 | 3,428 | 5,114 |
| Noisy under load, 400 requests | 7,170 | 10,940 | 24,440 | 46,274 |

Percentiles use nearest rank. One warm run cannot establish a capacity guarantee or a performance improvement. The 3,965 ms recovery clock starts at deliberate source isolation and ends after the signed-in checks. The rounded phases were 784 ms for fencing, 1,493 ms for restore, 1,204 ms for reconciliation and 485 ms for the journey. Backup time and incident detection are excluded. The gap between the two client acknowledgments was 469,352 µs. This measures one controlled loss for the sentinel class only.

## Reproduce

Use the existing offline Go caches, Node and the desktop-linux Docker context with the pinned image already present. From the repository root in PowerShell run

```powershell
node deploy/local/Test-CallbackNext.cjs --recovery
node --test deploy/local/RecoveryEvidence.test.cjs
Get-Content build_docs_v2/evidence/recovery-3.59-3.68/qualification.json | node deploy/local/RecoveryEvidence.cjs --json
```

A successful drill prints one EVIDENCE line after cleanup. Pass the JSON portion alone to the CLI. A saved run older than 24 hours is historical and will be rejected by the freshness check. Generate a new record by rerunning the drill. The CLI accepts a bounded canonical record and checks internal consistency. Anyone who can rewrite the inputs can recompute the public checksums.

## Remaining release dependencies

The manifest uses an ephemeral local key. The physical database files and WAL stay in disposable memory-backed storage. Independent encrypted backup storage, key custody, deletion coverage and retention controls remain open. The deny replay covers one removed workspace. The event test uses real SQL relay and projector code with simulated stream acknowledgments for one tenant. The load tenant backlog stays isolated. JetStream, Redis, actual evidence objects, carrier fencing, media survival, site loss and provider staging remain unverified. Production still requires an authorized owner, agreed workload and per-class recovery objectives, cross-service drills and rollout approval.
