# Private callback follow-up

December 23, 2026 (Eastern). This supplements the [C26 requirements matrix](CALLBACK_C26_ACCEPTANCE.md). The [evidence record](evidence/callback-c27/verification.json) contains the installed migration digest, image identities and test outcomes. No external phone traffic or live enrollment was used.

## What changed

| Scope | Implementation and isolated acceptance |
| --- | --- |
| CBK-10, CBK-13 and CBK-14 | Administrators can add weekly hours in an IANA time zone inside approved validity bounds. The schedule accepts up to 56 nonoverlapping ranges and 366 closed dates. Explicit overnight ranges span midnight and truncate at a holiday. The worker calculates the active window and the database checks the closing margin again before recording a fire. Existing fixed windows remain valid. Tests cover spring gaps, autumn folds, overnight boundaries, end-of-week overlap, closing margins, saved settings and the mobile-width editor. |
| CBK-6, CBK-7 and CBK-16 | The history relay now accepts the cancellation produced by a busy or declined call. JetStream carries a stable event identity. A supervisor can retrieve deferred details through GET /api/supervisor/callback-events/{eventId} only for a projected event in the current tenant and a currently authorized queue. The endpoint prevents caching. A lost publish acknowledgement and a disconnect after projection produced four distinct delivery records, four events and zero quarantines. Tests also covered access before projection, revocation, foreign tenants with the same user and queue IDs, and absence of private text on the shared broker. This uses a protected lookup instead of embedding private notes in general history messages. |
| Capacity | An observation warns at 60 reservations. A guarded drain retires a quiet runtime. A different switch core, adapter boot and fresh runtime must be observed before staging. A separate credential transaction checks a pinned material digest and route set, then activates the new runtime. Existing bookings retain the original enrollment. Unknown delivery, stale sessions, incorrect pins and reused identities fail closed. The old budget remains on record. See [capacity operations](../deploy/local/CallbackCapacity.md). |
| Release | The package now includes a fifth local image for the relay and projector. The rehearsal submits four controller replacements and six additions for Kubernetes server-side validation. It checks for unexpected admission changes, re-submits each predecessor for dry-run validation, simulates interruptions in the sequence, and checks the original controller identities, versions and specs again. No resources are applied by this command. |

## Verification commands

Run from the repository root in the configured local V2 environment. Finish disposable Docker tests before running strict installed inventory checks.

- `node deploy/local/CallbackC27.cjs status` verifies the C15, C26 and C27 receipts. The installer supports rehearse and install on the sealed, idle predecessor. Do not replay historical migrations against a later schema.
- `node deploy/local/CallbackCapacity.cjs` reports uncommissioned on this installation. Exit 1 is expected in that state.
- `node deploy/local/Test-CallbackWorkflow.cjs`, `node deploy/local/Test-CallbackHistory.cjs`, `node deploy/local/CallbackCapacity.pg.cjs`, `node deploy/local/Test-CallbackPolicyChrome.cjs`, `node deploy/local/Test-CallbackNext.cjs` and `node deploy/local/Test-CallbackLifecycle.cjs` exercise the isolated paths.
- `node deploy/local/Build-CallbackService.cjs` builds the five images. `node deploy/local/CallbackRehearsal.cjs --isolated-input` uses generated commissioning values exclusively for server dry runs. Pass a protected package input file instead to validate an approved profile. Keep any generated private deployment package outside source control.

## Release limits

The running tenant, history workers and voice switch remain on their earlier images. The database has C27. The Kubernetes API accepted candidate and predecessor specifications. Actual readiness, pod replacement and restoration under failure still require a controlled rollout. The credential and workload CLIs continue to pin the original runtime. Automatic restart, signer provisioning and cutover to a newly approved identity remain open. No background job rotates or enrolls a station.

The five-second setup fence and 30-second connected cutoff remain enforced. Sustained service requires a new connected authorization spanning the signed native media watchdog, both leg identities, SQL custody, browser ownership and relay deadlines. Replacing a single timer would leave the other components stopping the call. Verify revocation, lost media, stale epochs and exactly one End before enabling any extension. The isolated relay test cannot certify that full path.

Other open C26 checks include full linked tenant erasure, repeated agent-side and upstream failure recovery, independent campaign administration and multi-replica throughput. A private SIP endpoint and authenticated directory identity are still required to commission real calls. A carrier trunk is required for public numbers.

C27 v1 iteration 1 scored 84/100 for implementation and non-live testing. Security received 23/25, scalability 15/20, architecture 22/25, experience 12/15 and functionality 12/15. The review favored tenant checks, duplicate protection and explicit rollback checks. Serial capacity, controller cutover and the immutable media cutoff constrain operational acceptance.
