# System Admin service health

Open **[System Admin](SystemAdminConsole.md) → Tenants → selected tenant → Service health → View services**. Choose a service, then expand **Application history**. The existing System Admin process owns the API. No extra network listener, Kubernetes API token or cluster command runner is needed.

## Reading the panel

The tenant line shows its current lifecycle, Quality setting, channels and whether routing has pending intake or open work. **Ready** describes a reporting process and its listed probe. It cannot establish that an individual tenant can complete a call, deliver a message or download a report. A shared instance can serve multiple tenants. Its Pod UID identifies the Kubernetes pod, its PID is local to the container, and a new boot ID identifies each process start.

* **Shared** identifies a host or a profile selected by the reporting tenant gateways. Missing, stale, unready or conflicting gateway reports leave private placement **Unknown**. Process status is shown independently.
* **Embedded** identifies a handler running in the gateway without its own process probe. **Disabled** means a private-only handler is absent from the gateway selection. An idle worker is never inferred from an empty tenant queue.
* **Unknown** means no usable report or independent probe. **Stale** means the last report expired. **Degraded** means some current instances are ready. **Unavailable** means no reporting instance is ready or all have stopped. A stopped instance stays visible for diagnosis and no longer counts against an active peer.
* The browser checks every six seconds while the detail page is visible. It expires a snapshot after ten seconds, clears it on a tenant change or loss of access, and disables restart when the evidence expires. Process pulses normally arrive every three seconds. PostgreSQL sets the observation clock and rejects reports 15 seconds old for restart decisions.

The console lists all [sixteen private profiles](core-services.md) and ten hosts. The deployment renderer supports the sixteen private profiles by their existing names and the seven hosts below. The portal outside Kubernetes, Voice observer and Callback delivery retain independent qualification procedures and appear as **Unknown** without telemetry. Leave their reporter logins disabled.

| Deployment | Reporting identity | What it checks |
| --- | --- | --- |
| `platform-tenant` | `platform-tenant` | Tenant database connectivity and the selected private profile list |
| `platform-system` | `platform-system` | Operator database connectivity |
| `task-router` | `taskrouter` | Routing store and Redis matcher |
| `history-relay` | `events-relay` | Broker connection and event database |
| `history-projector` | `events-projector` | Broker connection and projection database |
| `tenant-admin-setup` | `tenantadmin` | Tenant setup database |
| `workflow` | `workflow` | Validator process liveness |

## Activation for an authorized local V2 rollout

1. Follow the [Docker setup guide](../../build_docs_v2/DOCKER_SETUP_GUIDE.md). Verify the dedicated V2 kubeconfig, context `k3d-projectpoutine-v2-dev`, namespace `projectpoutine-v2`, approved pinned images and current backups. Plan for the System Admin session reset on rollout. Rebuild the affected binaries and use their normal image qualification procedures. Never apply the patch to an image that predates reporting support.
2. After the platform identity, system account, console, tenant settings, routing and lifecycle migrations, apply [ServiceHealth.sql](ServiceHealth.sql) using `psql -X -v ON_ERROR_STOP=1` as `v2_bootstrap` against `poutine_v2`. The transaction creates or upgrades the registry, retains C8 receipts and replaces the old operator function with `v2_health.console_v2`. Wait for outstanding work to settle first. Roll out the migration and updated System Admin together. Mismatched console and schema versions refuse control. Legacy reporters are observation-only until restarted with the upgraded image. The console API uses the existing `v2_operator` login. Before migration the health check is unavailable and tenant settings remain usable.
3. Reporter roles start with login disabled. For each approved identity, replace hyphens with underscores and prepend `v2_health_`. Use a separate generated credential for each role. For example, in a protected interactive psql session use `\password v2_health_platform_tenant` followed by `ALTER ROLE v2_health_platform_tenant LOGIN`. Keep the role free of memberships and extra grants. The database checks the actual login, so a shared connection that switches roles cannot substitute.
4. Provision a namespaced Secret named `service-health-<reporting identity>` with key `dsn`. Use the exact role, `postgres.projectpoutine-v2.svc.cluster.local` on port 5432, database `poutine_v2`, the protected password and a single explicit SSL mode appropriate to the deployment. Prefer `verify-full` with a trusted database certificate. The isolated development network may use its approved local database transport. Multiple hosts, fallback connections and connection options are refused. Keep credentials out of commands, files in Git, logs and captured evidence.
5. Start in **monitor** mode with the gateways and the selected profiles. For Workflow only, review the two additive network policies from `node deploy/local/ServiceHealth.cjs workflow-access` before enabling its reporter. They permit the validator to use cluster DNS and PostgreSQL. Preserve the existing deny policy.
6. Pass one current Deployment JSON document to [ServiceHealth.cjs](ServiceHealth.cjs) on standard input. The following offline example expects a protected snapshot path and an independently approved digest reference in the two environment variables. It prints a JSON Patch with UID and resource version preconditions. The patch includes Downward API references for Pod UID and name and a Secret reference. It contains no credential value.

```powershell
$deployment = Get-Content -LiteralPath $env:V2_DEPLOYMENT_SNAPSHOT -Raw -Encoding UTF8
$patch = $deployment | node deploy/local/ServiceHealth.cjs monitor $env:V2_APPROVED_IMAGE
if ($LASTEXITCODE -ne 0) { throw 'Deployment or image failed validation' }
$patch
```

7. Apply the reviewed patch as JSON Patch to that same Deployment under the approved rollout procedure. Re-read the object and regenerate on conflict. Verify the expected pod count, UIDs, image digests, readiness, recent check-ins and the gateway selection against the installation. Avoid recording full manifests that may contain sensitive values. Recheck the managed environment after subsequent base upgrades.
8. To enable operator control, render a redundant deployment for an eligible profile with `node deploy/local/CoreServices.cjs redundant $env:V2_APPROVED_IMAGE workflow-preview` or another supported profile. Have the deployment owner verify capacity, routing and both pod identities. Use **supervise** instead of **monitor** on the current unpatched Deployment. First withdraw an existing monitor patch with **off**. The renderer checks redundancy, rolling updates with zero unavailable, termination grace, probes and container restrictions. It sets readiness failure threshold to one. Verify withdrawal under load before operator use. Supervising a deployment is a separate opt-in from adding a replica.

## Instance controls, audit and rollback

Nine profiles support maintenance on a selected supervised Linux process. They are `admin-history`, `live-supervision`, `reporting`, `report-exports`, `queue-position`, `workflow-preview`, `queue-insights`, `delivery-health` and `worker-health`. The remaining services keep their dedicated maintenance paths. Commands cannot stop an entire deployment or force-kill an unresponsive process.

The session-only endpoint is `POST /api/console/tenants/{id}/health`. It requires the exact console origin and a named full administrator or read-only auditor. Inspection uses `{"action":"inspect"}`. Restart and termination require an owner, an active tenant, a selected supervised instance, Pod UID, boot ID, unique request ID, a fixed reason and explicit acknowledgement of impact on **all tenants**. The backend rechecks current permissions and state. No path accepts shell commands, raw logs, provider endpoints or arbitrary deployment targets.

For each service only one operation can be outstanding across all tenants. A request expires after 15 seconds without acceptance. The target rejects new work while preserving liveness. After a seven-second drain it must pass a fresh check within the 14-second drain limit. All registered gateways must still agree on placement and have reported again. A distinct ready peer must have reported again too. A changed account revision, tenant configuration or lifecycle, lost readiness or ambiguous grant prevents an intentional exit. An accepted request remains subject to these checks even after the browser closes.

* **Restart** asks the process to exit gracefully, allowing up to ten additional seconds for HTTP shutdown. Only a new ready boot on the same Pod UID confirms recovery.
* **Terminate** ends the selected process after the same withdrawal checks and only with zero active business requests. Busy instances resume instead. Final HTTP shutdown has a two-second limit. A new process on the same Pod UID confirms the old boot ended even if the replacement is still unready. Kubernetes can immediately restart it. Check current readiness separately.
* **Cancel request** binds the original account revision, tenant, service, operation, request ID, reason, pod and boot. It can succeed while requested or draining. The process resumes at its next check. After the exit grant the console returns a conflict. Cancellation cannot undo a granted exit.
* The API accepts `restart`, `terminate`, `cancel-restart` and `cancel-terminate`. A duplicate original request returns the existing receipt. Wait for evidence within 90 seconds of exit approval. A different Pod UID cannot prove the outcome. Expiry is reconciled on subsequent checks or pulses. Allow at least 60 seconds between requests per service. Reconcile unknown outcomes in history and deployment inventory before intervening again.

History contains the newest 100 visible lifecycle or request events across services. The registry retains up to 500 transitions per service and 64 instance records per identity. A new registration compacts observations older than 24 hours. Unstopped gateway observations remain visible until compaction because they can block routing verification. Operation events include an operator and fixed reason only for the selected tenant. The separate console audit is restricted to owners and auditors for these actions. Preserve request receipts, used boot IDs and audit data across upgrades. Size their retention, database capacity and backups before rollout. A reporter authenticates its profile and relies on deployment-controlled pod metadata. Independently verify inventory and credential isolation.

For rollback, wait for pending work to resolve. Render **off** using a fresh snapshot and the current approved digest for each managed Deployment. Verify removal of the managed variables and restoration of the normal readiness threshold. Withdraw the two Workflow policies if applied, disable the reporter logins, and retire their Secrets under the installation's credential procedure. Preserve the database and audit records. The [local verification record](../../build_docs_v2/evidence/core-services-2026-12-25/linux-services.md) lists the checks to repeat.
