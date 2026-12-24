# Offline recovery of standalone V2 state

The [subsequent deployment](StateRelease.md) added the CLI and directory lock to the tenant Platform and installed a separate paired recovery drill. Use the deployed state directory `/state/data` for that profile. The commands below illustrate the generic standalone layout.

Working milestones 3.69–3.73 cover the Linux tenant Platform connector directory, including Agent tools. The archive contains customer data for all configured tenants. Only a trusted backup operator may have access. The command opens no network connections. It does not back up the configuration Secret, PostgreSQL, recordings, or keys.

## Install and verify

From the V2 checkout on the build host, run these commands with the existing Go module cache and pinned local test images.

```powershell
node deploy/local/Install-StateBackup.cjs
node deploy/local/Test-CallbackNext.cjs --digital
node deploy/local/Test-CallbackNext.cjs --extended
node deploy/local/Test-CallbackNext.cjs --recovery
```

The installer builds a static Linux amd64 executable at `bin/projectpoutine-v2/statebackup/statebackup`. Verify its reported SHA-256 against the copy on the offline Linux host. It is separate from the database recovery kit. The tests use disposable synthetic data. [Local evidence](../../build_docs_v2/evidence/state-3.69-3.73/qualification.json)

## Capture

1. Stop ingress, drain workers and keep the tenant Platform stopped. Prevent automatic restart and access by other writers for the entire operation. Use the volume owner on private storage supporting flock, directory sync and atomic rename without replacement. The new Platform and backup command take mutually exclusive directory locks. Existing store locks provide a second check. Older writers cannot be safely fenced by a directory lock alone.
2. Verify the mounted volume, expected connector IDs and Agent tools against the approved configuration. Use a dedicated state directory with no unrelated files. Empty roots, unrecognized entries, links, missing leases and partial files fail validation. The local limits are 4,096 files, 32 MiB total plaintext and 48 MiB encrypted archive. Allow additional memory for JSON encoding and validation. A larger volume needs a separately qualified backup process.
3. Record a unique 64-character lowercase hexadecimal checkpoint in a protected external register with the matching frozen SQL backup identity, configuration revision, key reference and inventory. Never reuse it. Obtain a random 32-byte binary key from separate protected storage. Keep the archive outside the state root. Use normalized paths under trusted directories and a new destination.

```sh
umask 077
./statebackup backup /var/lib/poutine-connectors /backup/standalone.v1 "$CHECKPOINT" < /run/secrets/backup-key
```

The key stream must end after exactly 32 bytes. AES-256-GCM authenticates the version and supplied checkpoint. The checkpoint is an operator assertion. The command cannot establish SQL freshness or detect a stale register. Protect the register, keys and archive independently and apply retention and deletion policy to every copy.

## Restore and release checks

Keep both sources fenced. Select the matching checkpoint from the register. Use a new path on the destination filesystem and run as the intended volume owner.

```sh
./statebackup restore /backup/standalone.v1 /restore/new-state "$CHECKPOINT" < /run/secrets/backup-key
```

Exit 0 indicates publication and directory sync. Exit 2 indicates invalid arguments or key input. Exit 1 indicates an operation failure. Inspect the destination before retrying because directory sync can fail after publication. Retain the original source. Quarantine an uncertain result and use a fresh destination. Inspect private staging remnants after a process or host crash.

Verify inventory, ownership, binding markers and the matching SQL and configuration before opening the restored tree. The command validates layout and JSON syntax. Platform must validate store semantics. Start a single isolated writer with upstream traffic blocked. Verify assignment, transcript, reminder and reference state. Reconcile ambiguous SMTP submissions against the original message identity before allowing another send. Reapply access revocations. If checks fail, stop the candidate and preserve both trees for investigation. Never switch back to an older source after new effects without reconciliation.

## Acceptance boundary

The local tests restore files while SQL remains fixed. The separate database drill deliberately cuts between two sentinel writes. These runs do not demonstrate a common cross-service recovery point. Engineering still owns coordinated SQL and volume recovery, key custody integration, production-sized storage tests, deletion replay and a compatible installed upgrade. No active cluster change or provider traffic is part of this procedure.
