# Standalone recovery and tenant deployment

The [callback release](CallbackRelease.md) supersedes the tenant image below. It preserves the state claim and System image.

December 22, 2026 · Local V2 · [Qualification record](../../build_docs_v2/evidence/state-3.74-3.93/qualification.json)

The tenant Platform now uses image `050221177eaa`. The System service stays on `5414fdbac335`. The tenant has one replica, a Recreate strategy and the read-only Secret and 1 GiB claim named `platform-state-391`. The volume root for [offline backup](StateBackup.md) is `/state/data`. The CLI is at `/statebackup` in the tenant image. Do not run backups against a serving volume. The configured test tenant is suspended with no remaining sessions. No other tenant has Agent tools enabled by this change. There are no provider accounts or enabled connector bindings.

## Routine checks

Run from the repository root on the V2 host.

```powershell
node bin/projectpoutine-v2/Check-StateRelease.cjs
node bin/projectpoutine-v2/joint-recovery/JointRecovery.cjs status
node bin/projectpoutine-v2/joint-recovery/JointRecovery.cjs run
```

The first command queries the V2 context, validates both HTTPS service identities and readiness, verifies the mounted claim and Secret, compares unrelated Docker inventory and checks the preserved 83 interaction records. Counts in order cover suspended fixture, fixture sessions, live voice bindings, due callbacks, quarantine, undelivered events, queued replies and completed fixture interactions. The observed values were `1|0|0|0|4|0|0|2`. Four existing quarantine records remain for investigation. The check is specific to this deployment baseline. Review drift before changing its expectations.

The second command verifies the selected host package and file hashes. The third launches an isolated PostgreSQL 16 container using the pinned local image and no network or host volumes. It performs five coordinated restores, including an ambiguous SMTP submission. The entire installed run took 8,275 ms and independent QA took 9,144 ms. These are suite durations. They do not measure service outage. If the host terminates the launcher mid-run, identify any surviving disposable container by its exact run identity and verify its isolation before cleanup.

The drill closes writers, checks for foreign database connections, locks application tables and pairs a PostgreSQL dump with an encrypted file archive and configuration fingerprint. A process-private register checks all inputs before the drill creates a fresh database and tree. The dump is temporary plaintext in isolated memory-backed storage. The key and register disappear with the run. Synthetic sessions test removal and denial replay. Real role logins ran separately against the installed service. Production requires durable independent custody, encrypted SQL storage, retention, access revocation replay and externally measured recovery objectives.

## Delivery and rollback

The recovery installer runs all 20 tests against its staged payload before selecting it. It then repeats the drill through the installed entry point. Its previous selection is available through `JointRecovery.cjs rollback RELEASE` after a subsequent upgrade. The first install has no previous selection. The launcher checks local integrity and assumes a trusted host.

```powershell
node --test deploy/local/JointRecovery.test.cjs
node deploy/local/Install-JointRecovery.cjs
node deploy/local/Install-StateCheck.cjs
```

The tenant rollout was a one-time guarded transition. Preserve the local journals in `bin/projectpoutine-v2/release-state-391` and the synthetic tenant journal. Do not replay the initial installer or create another acceptance tenant to check status. The previous and proposed images each passed isolated readiness before deployment. A separate restored copy of the installed database verified the deferral and SMS catalog, role access and unchanged work. No installed migration ran. Both image changes in a subsequent isolated rollback rehearsal retained the same PostgreSQL process and SQL witness.

The guarded deploy command patched only the tenant template and strategy. It used the previous UID, resource version, image, host inventory and idle checks. The signed-in acceptance runner saved a reference and reminder, restarted the tenant service, verified both values and the original expiry, refused stale writes, completed the task and a synthetic SMS thread, and exercised all six browser roles. The HTTPS harness used loopback forwards. Direct Chrome certificate trust remains open. The backup command refused access on both serving pods. Its generic exit code cannot identify the cause alone. Separate Linux tests verify contention in both directions.

For an authorized rollback, first stop any new effects and verify compatible schema, outstanding work, configuration and retained data. The command `node deploy/local/Release-State.cjs rollback` restores the recorded prior tenant template and strategy. It leaves the Secret and claim in place. Verify both services and check for pending effects before admitting work. A rollback to the prior image removes access to the new tools. Never roll back to the older pre-thread SMS implementation.

## Remaining work

Platform and Operations own coordinated recovery from protected storage beyond the disposable lab. Connectivity owns an isolated installed account profile and verification of real ingress, mailbox policies and delivery reconciliation before provider use. Tenant administrators need an explicit enablement decision before tools are made available outside the test fixture. Hosted recovery, paid services, native media and customer rollout remain separate.
