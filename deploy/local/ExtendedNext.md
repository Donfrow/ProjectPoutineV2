# Local qualification for 3.49 through 3.58

December 22, 2026. The published sequence ends at 3.51. The next seven numbers are working labels for the remaining F5 items in plan order. Scope is a disposable V2 candidate with synthetic accounts and data. No installed migration, real endpoint, telephony connection or provider credentials are involved.

## Design review

The contact-center team approved iteration 1 at **83/100** for local implementation. Security scored 22 for scoped ingress, database isolation and mutually authenticated collection. Scalability scored 14 because writers serialize and load remains unmeasured. Architecture scored 21 for explicit ownership, transactional revocation and recovery fences, with cross-store recovery still open. Usability scored 12 for keyboard access across six roles and limited administration. Functionality scored 14 for bounded coverage of ten capabilities. This is a proposal score.

The review challenged replay after revocation, stale routing work, ambiguous POST results, mixed identities and duplicate final-leg effects. Implementation review added checks against admission after suspension, aliased JSON keys, mismatched status identities in either order and truncated digit submissions. The protected receiver reserves publication per operation so a blocked publisher cannot hold the receiver lock.

## Implemented boundaries

| Milestone | Local behavior | Remaining integration |
| --- | --- | --- |
| 3.49 | `internal/customapi` handles signed, versioned input, durable receipts, replay conflicts, throttling and status correlation. | Receive-only contract. Provisioning and external delivery remain open. |
| 3.50 | Identity SQL and opt-in Platform handlers separate operator suspension, bounded session purge and reactivation from administrator workspace removal. Removed access stays denied. | Single-role users and selected references. Recovery of the full lifecycle journal remains open. |
| 3.51 | Chrome exercises operator, Agent, Supervisor, Reporting, Quality and Admin. The restore test below checks newer denial and stale offer state. | No installed network, cluster failover or full service recovery claim. |
| 3.52 | `internal/directory` provides tenant-scoped typed rows, phone lookup, workflow lookup and grant checks. | Fixed schema, direct user grants and one rule per book. No arbitrary columns or secure cells. |
| 3.53 | `internal/guardedweb` constrains POST destinations to a pinned loopback peer and applies selected response values together. | No public egress or general connector editor. |
| 3.54 | Signed-in directory endpoints apply contact book access and revocation. | Browser management and layout assignments remain open. |
| 3.55 | `internal/interactiontools` stores sequenced reported text and checks edit scope and expected versions. Agent can save, reload and clear an order reference. | One fixture field. No production reporting relay. |
| 3.56 | `internal/protecteddigits` requires a trusted parked leg, isolated media, pinned mutual TLS, a one-use recipient key and separate release proof. | In-memory receiver. Native switch collection, recording exclusion in live media and provisioning remain open. |
| 3.57 | The Agent fixture displays an expiring reminder. Separate tests cover concurrent presses, guarded POST and restart without repeating a claimed effect. | One browser action. The network effect runs separately from the routing transaction. |
| 3.58 | Final-leg plans pin workflow versions, select ordered triggers and check survey eligibility, exclusive claims, expiry and replay. | Synthetic execution outcomes. No native survey media or distributed execution. |

## Verification results

The December 22 run passed 12 required extended Go cases, 11 digital regressions and eight callback regressions in separate disposable containers. Each runner reported fixture removal. The host run of `go test -count=1 ./cmd/... ./internal/... ./deploy/...` passed 29 packages with tests. The corresponding `go vet` passed. Independent QA also exercised the four standalone packages with shuffled tests during review.

All six browser journeys passed. Agent saved, reloaded and cleared a reference and displayed the reminder using the keyboard. Chat and SMS probes returned the expected 404 for the standard work item without either channel. Offline recovery took **2,031 ms** for this synthetic sample. This measurement is not a service-level objective.

| Extended run | SHA-256 |
| --- | --- |
| Platform test binary | `407580fcf687cf0d9e6c3d0e02ec078368881a6c3a9aafe36b8762cb2e250bbf` |
| Schema input | `7e9206526627054a7aa757c6f350008f0dc1db0e5a51359cd292ee7775a78273` |

## Reproduction

Run `node deploy/local/Test-CallbackNext.cjs --extended` from the repository root with the existing Go caches, pinned local PostgreSQL image, desktop-linux Docker context, Chrome and Node. The runner prints the Linux binaries and schema fingerprints and fails on missing or skipped required cases. Run `--digital` and the default mode separately for regression coverage.

The disposable container uses no network or host mounts. Chrome uses a fresh profile and loopback debugging. Intercepted requests reach the real Go handlers over standard input. Each role signs in by keyboard and loads its own data at 390 pixels. The candidate has no public listener. This exercises browser and handler behavior without validating deployed TLS or ingress.

After the browser exits, the runner snapshots the synthetic database with a live session and offer. It releases the offer and removes the user in the source, restores the older snapshot into a second offline database, clears sessions, reapplies that user's denial and advances the offer revision. It rejects reactivation and a stale conditional acceptance. The measured interval includes database creation through verification. This is a single SQL recovery witness. It excludes backup time, Redis, NATS, media, file stores, service restart and recovery of other grants. The runner removes the disposable container and temporary directories.
