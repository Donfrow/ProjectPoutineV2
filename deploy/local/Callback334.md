# Callback operations for local V2

The tenant Platform exposes callback panels to signed-in Supervisor and Reporting users when `CALLBACK_LIFECYCLE_DB` is set. Supervisors see their assigned queues. Reporting sees queues in its own tenant. Each read rechecks the current session and scope.

## Installed verification

The local V2 installation passed 3.34. See [recorded results](../../build_docs_v2/evidence/callback-3.34/installed.json). The one-time rollout script pins the original 3.33 deployment identities. Its mutation commands are specific to that transition. Keep the encrypted dump and baseline under `bin/projectpoutine-v2/installed-334` private. The dump uses Windows DPAPI for the current user. Its decrypted contents are a PostgreSQL custom archive. Preserve cluster roles and their identifiers for native proof checks.

From the repository root, run `node deploy/local/Rollout-Callback334.cjs verify` to check the original backlog against the saved local baseline. This check expects an empty backlog and the original four quarantine records. Run `node deploy/local/Rollout-Callback334.cjs test` for rollback-only role and cohort tests.

For browser verification, forward the V2 tenant service in a separate PowerShell session.

```powershell
kubectl --kubeconfig bin/projectpoutine-v2/kubeconfig.yaml --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 port-forward --address 127.0.0.1 service/platform-tenant 28443:8443
```

Run `node deploy/voice/callback332/test-callback334-installed.cjs` from the repository root. It uses the existing synthetic acceptance Admin, creates two temporary role accounts and checks the installed service at 390 pixels. Confirm the cleanup message and close the forward after testing.

## Configuration order for a fresh installation

1. Start with the local V2 3.33 schema and a verified backup. Use the dedicated V2 kubeconfig, context `k3d-projectpoutine-v2-dev` and namespace `projectpoutine-v2`. Keep the voice fixtures disabled. Test first on the disposable `ppv2_334_qa` clone. The offline image builder is `deploy/local/Build-Callback334.ps1`.
2. Rebuild the events image from the current `./cmd/events`. Update the History projector before the relay. Verify that both are healthy and pending callback events reach History before interpreting historical totals. An older events image can leave valid callbacks absent from the report.
3. As the V2 database bootstrap owner, apply both files in one transaction, in the order below. Run from the repository root with the connection already scoped to the intended V2 server.

   ```powershell
   psql -X -v ON_ERROR_STOP=1 --single-transaction -U v2_bootstrap -d poutine_v2 -f internal/history/callback_local_lifecycle.sql -f internal/history/callback_local_physical.sql
   ```

4. Set a fresh password for `v2_callback_lifecycle_reader` using the protected V2 credential workflow. Keep `v2_callback_lifecycle_definer` as a non-login role. The reader needs schema usage and execute access to the two lifecycle entry points. Keep it free of role memberships and direct table or column privileges. Do not reuse a station or History worker login.
5. Rebuild the tenant Platform. Inject its PostgreSQL connection URI for the reader through a V2 Secret as `CALLBACK_LIFECYCLE_DB`. Use the same V2 database and transport settings as the other tenant connections. Never set this variable on the System Admin process. Omit the variable to turn the panels off on the next restart.

## Verification

From the repository root, run `node deploy/voice/callback332/test-callback334-clone.cjs` with local Docker Desktop, the V2 kubeconfig, Go, Node and Chrome available. This uses a temporary PostgreSQL clone. It does not upgrade the installed workloads.

In Supervisor, select a queue and a window of 24 hours, 7 days or 31 days. Leave the through date blank for a rolling window or enter the last UTC day to include. In Reporting, choose a UTC range of at most 31 days with an exclusive end date and select the queue. Waiting and Deferred under Current queue always describe the current snapshot. Historical counts include verified events in the selected range. A verified pickup requires a bridge and audio evidence from both sides. Distinct callbacks count each original source once across qualifying events. A selection above 512 candidates fails as a whole.

The clone test uses the December 14, 2026 completion and the three installed deferral paths. It requires the local PostgreSQL 16 Docker image, a free loopback port 29343 and the original evidence. The runner streams a V2 dump without identity sessions into a temporary in-memory database, restores non-login role identifiers for proof checks and creates disposable test identities. The Go relay sends events directly to the projector twice. Fault tests temporarily remove evidence inside rolled-back transactions. The second platform attempt uses a synthetic seed in the clone. These tests do not verify the installed JetStream path.
