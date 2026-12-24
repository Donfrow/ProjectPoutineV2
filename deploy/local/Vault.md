# Local connector and recovery qualification

December 22, 2026. [Decision and milestones](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#local-connector-and-recovery-qualification) and [measured results](../../build_docs_v2/evidence/vault-3.94-3.123/qualification.json).

## Operator contract

Run these commands from the repository root under the Windows account that installed the package. The account needs Docker Desktop access and its original DPAPI profile. Use the local desktop-linux context and cached PostgreSQL 16 image pinned in Test-CallbackNext.cjs. Installation also requires the V2 Go caches, Go and Node. The installed entry point uses Node, Windows PowerShell and Docker. No provider secrets, Kubernetes edits or incoming host ports are required.

~~~powershell
node bin/projectpoutine-v2/vault/Vault.cjs status
node bin/projectpoutine-v2/vault/Vault.cjs run
node bin/projectpoutine-v2/vault/Vault.cjs restore e06e24a76e43447192f6a45a36c179e3
node bin/projectpoutine-v2/Check-StateRelease.cjs
~~~

Status verifies the selected package inventory. Run creates a new synthetic set and reports its ID. Restore accepts the 32 lowercase hexadecimal characters returned by run. It validates the whole pair before handing either generation to the isolated restore process. Use restore on an existing set to avoid generating additional sets. Each invocation uses fresh disposable databases. No restored database serves traffic.

The source uses real Platform routes through loopback HTTPS and synthetic IMAPS and SMTPS servers. Docker networking is disabled. PostgreSQL uses a Unix socket, ephemeral storage and role-scoped application connections. The runner uses the disposable database owner for setup and recovery. The memory limit is 2 GiB with 1 GiB database and 512 MiB scratch tmpfs limits. Payloads have a 16 MiB encrypted envelope cap. Package selection and evidence assume a trusted local host.

## Recovery and rollback

Each set under bin/projectpoutine-v2/vault/sets has two encrypted generations, a set-specific deletion instruction and a DPAPI-protected receipt binding the keys, digests and deletion instruction. Key material moves through private pipes. The generation files contain synthetic configuration, SQL, state and recording evidence. The first checkpoint covers WhatsApp, the second adds Custom API state. Both use the same synthetic recording identities. The mailbox cursor and uncertain reply are exercised separately by the paired in-process restores.

The source container is removed before a separate process reopens the set. The older and newer checkpoints both lose all old sessions and apply the recording tombstone twice before playback. Reopening an older generation cannot select an older deletion instruction within the pair. This is a fixed synthetic deletion case. It does not implement a continuously updated tenant deletion journal, protection against whole-host rollback, or an independent recovery key service.

A failed verification stops the drill. Preserve the failing set and use the recorded successful set above. Incomplete .pending- directories cannot be selected by ID. The local operator owns retention and disk monitoring. Keep the receipt, ledger and both generation files together. Never substitute keys or mix sets. An interrupted process may leave a disposable container. Check its exact run identity, network mode and mounts before cleanup.

For a rebuild run the following commands with the same profile.

~~~powershell
node --test deploy/local/Custody.test.cjs deploy/local/JointRecovery.test.cjs deploy/local/StandaloneConnectors.test.cjs
node deploy/local/Install-Vault.cjs
~~~

The installer tests the staged package before selection and repeats the drill after installation. Failure of the installed run restores the prior selection or deselects a failed first install. This first release has no earlier vault package. For operational fallback stop using Vault and run the unchanged [joint recovery package](StateRelease.md). It cannot read these protected sets. No tenant image rollback or SQL migration is involved.
