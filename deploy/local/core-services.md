# Private core services for local Kubernetes

Private profiles are opt-in. The [base installer](Start-Platform.ps1) keeps the
original handlers embedded. The new log, schedules, jobs and prompt APIs
require their respective services. [CoreServices.cjs](CoreServices.cjs)
renders Kubernetes JSON offline. It never connects to the cluster. The
[contract catalogue](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#five-private-core-services)
lists the original operations and the [second group](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#second-group-of-private-services).
Existing workspace URLs stay the same.

## Local verification

Use a warmed checkout with the Go module cache, Docker Desktop Linux context
and local images described in the [Task Router guide](task-router.md). From
the repository root run each check and stop on a nonzero exit.

```powershell
node deploy/local/Test-Linux.cjs
node deploy/local/Test-TaskRouter.cjs --core-services
node deploy/local/Test-ChannelCapacityChrome.cjs
node deploy/local/Test-PositionChrome.cjs
node deploy/local/Test-InsightsChrome.cjs
node deploy/local/Test-ServiceHealthChrome.cjs
node deploy/local/Test-TaskRouter.cjs --history
node deploy/local/Test-TaskRouter.cjs
node deploy/local/Test-TaskRouter.cjs --callback-service
node deploy/local/Test-CallbackNext.cjs --digital
node deploy/local/Test-ReportingChrome.cjs
node cmd/platform/records.chrome.cjs
node cmd/platform/work-history.chrome.cjs
$tests = Get-ChildItem cmd/platform -File -Filter '*.test.*' | ForEach-Object { $_.FullName }
node --test --test-isolation=none $tests deploy/local/CoreServices.test.cjs deploy/local/ConnectorLab.test.cjs deploy/local/StandaloneConnectors.test.cjs deploy/local/FreeSwitchTopology.test.cjs
node postman/collection.mjs
```

The core services test boots sixteen Linux profiles from the same binary, TLS test
servers running the tenant and system routes and disposable PostgreSQL. Only cluster DNS
resolution is substituted on the HTTPS client. Test certificates and database
credentials stay inside the fixture. The test kills Task Initiator while a
receipt is waiting, restarts every profile separately, checks a partial
rollback and exercises failures of grants and row policies. It passes relay
output directly to the projector. A second export process and tenant gateway
exercise failover and race the same download. The history test exercises JetStream.
The digital suite covers the embedded reporting routes. Chrome tests use
synthetic responses in desktop and narrow viewports.
The last two checks cover workspace behavior, deployment rendering and
Postman script consistency offline. See the [report verification record](../../build_docs_v2/evidence/core-services-2026-12-25/report-exports.md).

## Ownership and limits

All profiles use `cmd/platform` with `PLATFORM_MODE` set to one profile name.
The tenant gateway sets `CORE_SERVICES` to a comma-separated subset. An
absent or empty selection runs the embedded API. Direct private traffic uses
TLS 1.3 on `CORE_ADDR` (default `:8443`). The client verifies the selected
service name and the service verifies the tenant gateway. Each request must
also have one current session cookie for the required workspace. The private
Identity reader checks the tenant, user, expiration and role without access
to the tenant directory, staff email or password fields.

| Recovery owner | State and recovery contract |
| --- | --- |
| Routing | Task Initiator resumes from `v2_routing.intake_outbox` on every start. Replicas serialize admission under the existing tenant lock. Each pass takes up to 64 tenants, up to 16 receipts per tenant and up to 15 seconds. Discovery runs on a one-second ticker. A failed handoff defers another attempt for 30 seconds. No separate broker cursor. |
| Routing and Identity | Agent Presence uses the existing agent state and session-bound 30-second lease. On uncertain availability, stop renewal until the workspace reads a fresh snapshot. After expiration or ownership loss, require an explicit availability action. |
| History | Admin History reads the latest 50 projected events. Existing relay and projector processes retain their own durable checkpoints. Retry reads after recovery. A delayed projection never authorizes another intake. |
| Operations | Live Supervision checks current queue scope on every read. Reporting uses the existing projected cohorts, an exclusive end and a maximum of 31 days. Retry against the same window after an outage. Neither profile maintains a local copy. |
| Report Exports | Both replicas use the same PostgreSQL primary. Every issue and claim rechecks the session, account, role and tenant. Claim and audit commit together before delivery. Database crash recovery can discard unlogged snapshots. Request a fresh export after failure. |

The first five profiles use existing stores. On tenant removal,
use the existing Identity lifecycle and owner purge procedures. On restore,
keep writes fenced, reconcile lifecycle denials and sessions, verify the
existing Routing and History checkpoints, then start the private services.
Check lease expiry and pending receipts before resuming traffic. Do not
restore service-local process state.

The gateway budgets 2.5 seconds for Queue Position, three seconds for Presence and Live Supervision, eight
for other operations, including its first authorization check. A POST accepts
at most 16 KiB except Workflow Preview (144 KiB) and the Media Library upload
(2 MiB including base64). Upstream JSON is limited to 4 MiB. The gateway permits 16
connections per destination and never replays a POST. The service checks
its database roles and grants on connect and readiness. Each readiness
check has 1.5 seconds. After loss of a dependency, restore that dependency
and verify readiness before resuming calls. Shutdown allows ten seconds for
HTTP requests to drain.

## Directory, Workflow Preview and operational diagnostics

The [contract catalogue](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#core-service-follow-up) describes five additional profiles. The private gateway authenticates the client at both hops and keeps the public paths unchanged. If a selected service fails, its requests return an error without a fallback write. A failed Directory write can have an unknown outcome. Refresh its scoped list and check IDs and revisions before deciding what to do next.

* **Directory** owns the contacts and data-table API. Confirm the [existing directory schema](../../internal/directory/schema.sql) and provision the dedicated role with LOGIN, NOINHERIT, no memberships and no elevated privileges. The schema expects that role to exist. Use the existing approved directory grant migration on an installed site. Withdraw the embedded `DIRECTORY_DB` credential in the same reviewed gateway change as selection. The runtime and patch generator reject conflicting credentials. For rollback deselect the profile and restore the embedded credential together. Both paths use the same tenant data. Neither the API nor the operator console displays passwords.
* **Workflow Preview** handles Admin catalog and preview requests in a separate process using only the session reader. Save, publish and execution stay with the existing workflow owner. Roll back by removing `workflow-preview` from the selection.
* **Admin → History** displays Queue workload, Intake and history, and Wrap-up backlog independently when their profiles are selected. A failure clears the affected metrics. Refresh a snapshot after 30 seconds. Queue totals cover up to 2,000 oldest open interactions and 2,000 distinct enabled members plus agents assigned to the sampled work. A configured ceiling alone cannot predict an available agent. Intake shows the oldest 2,000 pending handoffs across all ages. Publication and projection use up to 2,000 newest receipt events and 2,000 newest routing events from the last hour. Jobs cover the oldest 2,000 unfinished records by due time. Truncated snapshots are labelled. No profile returns customer content or individual staff identities.
* Apply [Insights.sql](Insights.sql) as bootstrap after Routing, History and Worker Pool. It grants the three read-only roles only the columns needed for their respective snapshots and sets explicit tenant policies. Review the cost and lock window for creating indexes on a populated site. Only provision credentials for enabled profiles. Remove the selected route before retiring any reader or credential. Restore source data and grants through the owning service, then recheck permissions. These readers own no additional business records or event cursors.

To opt into redundant deployments, use `node deploy/local/CoreServices.cjs redundant $env:V2_APPROVED_IMAGE workflow-preview,queue-insights,delivery-health,worker-health` with an approved Linux image digest. This renders two replicas per requested eligible service. The ordinary `manifests` action keeps previous defaults. Apply [service monitoring and supervision](ServiceHealth.md) separately. Verify the [local acceptance cases](../../build_docs_v2/evidence/core-services-2026-12-25/linux-services.md) against the target environment before enabling operator controls.

## Before rollout

Use an authorized V2 lab with synthetic tenants. Follow the
[Docker setup guide](../../build_docs_v2/DOCKER_SETUP_GUIDE.md) to check the
Docker context, dedicated kubeconfig, loopback API, namespace ownership,
encrypted Secrets and network policy enforcement. Inventory existing workloads,
policies, images, backups and rollback assets. Stop on unexpected owners,
conflicting names or a policy that permits extra traffic. NetworkPolicies are
additive. Keep the default V2 platform and PostgreSQL policies in place.

Use one verified build supporting every selected service for both tenant and private deployments. Verify the
local manifest digest on each target node and the running tenant image ID.
An older platform can ignore the gateway configuration. A digest alone cannot
prove C3 support. Keep the [intake history migration](task-router.md#intake-history-upgrade)
and the existing callback upgrade guards in effect. Confirm Identity, Routing,
Operations, History, the relay and projector are current. Run
[CoreServices.sql](CoreServices.sql) as `v2_bootstrap` against `poutine_v2`
with `psql -X -v ON_ERROR_STOP=1`. It includes its own transaction.

Apply the selected scripts below after the base grant migration.
Each is a separate transaction. Use the same bootstrap connection and
stop on any failure. The Queue Position API uses the Router's existing
identity, voice position and deferral migrations. Its connection starts
read-only, though the shared routing login still has write privileges.

| Profile | Additional migration | Service state |
| --- | --- | --- |
| `interaction-log` | [InteractionLog.sql](InteractionLog.sql) | Log grants, access audit and installation boundary. Reads projected events since that boundary within a rolling 90 days. Deletes expired audits hourly. |
| `queue-position` | None after the Router prerequisites | Rebuilds a fresh advisory projection per Agent request. Rechecks session and membership after restart. |
| `schedule` | [Schedules.sql](Schedules.sql) | Versioned calendars and owner references. Use the stored time zone for DST. Retire only after all required references have been removed. |
| `worker-pool` | [WorkerPool.sql](WorkerPool.sql) | Completion jobs, claims, attempt results, local receipts and manual retry audit. Starting the process selects existing completion events too. |
| `media-library` | [MediaLibrary.sql](MediaLibrary.sql) | Immutable prompt bytes with a digest, version and slot assignments. Clear active assignments before removal. |
| `report-exports` | [ReportExports.sql](ReportExports.sql) after [reporting grants](../../internal/operations/history_grants.sql) | Session-bound, one-use snapshots and content-free issue and claim audit. |

Provision independent passwords for new login roles through the site's
secret manager. Use the same direct PostgreSQL host
`postgres.projectpoutine-v2.svc.cluster.local`, port 5432 and database
`poutine_v2` in both DSNs. Specify the transport mode explicitly. The runtime
rejects fallback connections, multi-host lists and custom startup parameters.
The existing local base installer uses `sslmode=disable` in an isolated lab.
Preserve site transport controls and qualify encrypted database connections
before any production use.
Keep credentials out of commands, manifests, logs and source control.

| Profile | Domain Secret / key | Required login |
| --- | --- | --- |
| `task-initiator` | `platform-tenant-db` / `routing` | `v2_routing` |
| `agent-presence` | `platform-tenant-db` / `routing` | `v2_routing` |
| `admin-history` | `core-history-db` / `dsn` | `v2_core_history` |
| `live-supervision` | `platform-operations-db` / `supervisor` | `v2_ops_supervisor` |
| `reporting` | `platform-operations-db` / `reporting` | `v2_ops_reporting` |
| `report-exports` | `core-report-exports-db` / `dsn` | `v2_report_export` |
| `interaction-log` | `core-interaction-log-db` / `dsn` | `v2_interaction_log` |
| `queue-position` | `platform-tenant-db` / `routing` | `v2_routing` |
| `schedule` | `core-schedule-db` / `dsn` | `v2_schedule` |
| `worker-pool` | `core-worker-pool-db` / `dsn` | `v2_worker_pool` |
| `media-library` | `core-media-library-db` / `dsn` | `v2_media_library` |
| `directory` | `core-directory-db` / `dsn` | `v2_directory` |
| `workflow-preview` | No domain Secret | Session reader only |
| `queue-insights` | `core-queue-insights-db` / `dsn` | `v2_queue_insights` |
| `delivery-health` | `core-delivery-health-db` / `dsn` | `v2_delivery_health` |
| `worker-health` | `core-worker-health-db` / `dsn` | `v2_worker_health` |

Each profile also reads `core-session-db` / `dsn` as `v2_core_session`.
Use a dedicated CA for this hop. Mount a unique Secret per workload containing
`ca.crt`, `tls.crt` (leaf first) and `tls.key`. Keep the signing key offline.
Each leaf must have only one DNS SAN and one extended key usage.

* `core-<profile>-tls` uses `<profile>.projectpoutine-v2.svc.cluster.local`
  and server authentication.
* `core-platform-tenant-tls` uses `platform-tenant.projectpoutine-v2.svc.cluster.local`
  and client authentication.

Keep Admin History embedded with `V2_CALLBACK_ALERTS=true`. Keep Live
Supervision and Reporting embedded with `CALLBACK_LIFECYCLE_DB`. Omit
incompatible names from the selection. Launching Task Initiator starts the
receipt recovery loop for **all active tenants**, even before cutover.
Allow overlap with the existing relay during a controlled handoff only.
Account for up to two session and three domain connections per replica,
including surge and draining pods. Workflow Preview uses only two session
connections. The default sixteen profiles use up to 82 connections across
17 pods. Redundant deployments of all nine eligible profiles use up to 119
connections across 25 pods. Budget one more connection per monitored pod,
plus gateway and host capacity. Verify the actual site limits first.
Each replica admits 16 concurrent API requests.

## Installed workspace release

This is the December 26 successor to the local C1 tenant and generation
4 setup. The [receipt](../../build_docs_v2/evidence/core-services-2026-12-26/search-settings.md)
identifies the installed images. The [release tool](Release-Workspaces.cjs)
is specific to the guarded predecessor in the V2 Docker Desktop cluster.
Do not run the base installer over its callback catalogue.

Use the [Docker prerequisites](../../build_docs_v2/DOCKER_SETUP_GUIDE.md)
and [local verification](#local-verification). Keep tenant traffic paused
through verification. Check sessions, active work, switch bindings,
callback deferrals, pending intake, delivery and quarantine counts.
Keep the previous images, the connector claim, station assets and the
portal TLS volume. The [migration](WorkspaceUpgrade.cjs) imports the
applicable schema fragments from this checkout and compares the protected
catalogue before commit. The independent migration command always rolls
back. Staging builds locally, dry-runs each patch and tests the tenant
image with an isolated PostgreSQL sidecar. Review its ID and digests.

~~~powershell
node --test --test-isolation=none deploy/local/WorkspaceUpgrade.test.cjs
node deploy/local/WorkspaceUpgrade.cjs
node deploy/local/Release-Workspaces.cjs stage
~~~

Use the exact candidate ID from staging. For the installed December 26
build, verification can be repeated with the following command.

~~~powershell
$candidate = '6824c4ebcbf9768525d3dbf8390a4425cf543d24ebc97db69b9c71913f999372'
node deploy/local/Release-Workspaces.cjs verify $candidate
~~~

On the matching predecessor only, use `deploy` in place of `verify`.
The release encrypts a database backup for the current Windows account
and verifies decryption. It updates the projector before the relay,
then Tenant Admin, tenant Platform and the gateway. The dedicated
`bin/projectpoutine-v2/workspace-releases` directory contains local
receipts and protected backups. Do not commit it.

After an authorized local release, `node deploy/local/Accept-Platform.cjs --workspaces`
creates a new synthetic tenant, completes an interaction through the
installed services, checks both login IDs and suspends the tenant.
It leaves a disabled record and purges the temporary sessions. Verify
no new quarantines or pending receipts and check `node deploy/local/web/check.cjs`.

If a deployment step fails, inspect the automatic rollback and the
last ready image before retrying. For a fully deployed candidate that
still matches its receipt, the operator may use `rollback` in place of
`verify` once idle. Compatible readers must remain if intake has begun.
The tool leaves additive schema changes and the new History processes
in that case. Do not resume writes from a predecessor that does not
understand the new setup fields or current identity rules. Keep the
site paused until a compatible roll-forward or a rehearsed restore.
The production release and paired voice upgrade are separate decisions.

## Reporting and live work

The [O1 reads](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#o1-reporting-agent-history-and-live-supervision)
use the existing Reporting and Live Supervision profiles and the tenant
Router. There is no extra worker or credential. Confirm the enabled service
selection before a site upgrade. Keep the restrictions on callback
lifecycle and private profile combinations.

1. Follow [Before rollout](#before-rollout). Use the normal schema owner
   migrations in [Start-Platform](Start-Platform.ps1) and
   [Start-History](Start-History.ps1). Verify Identity, the
   [Routing schema](../../internal/routing/schema.sql), the
   [session check](../../internal/voice/callback_position.sql) and History
   before the [reporting grants](../../internal/operations/history_grants.sql).
   On first install the grants wait for History. Schedule the index builds
   for a maintenance window. Keep the existing upgrade guards in place.
2. Check Reporting readiness with its non-owner login. The stage function
   needs forced row security and only the owner and Reporting may execute
   it. Restore the migration and remove any extra grants if readiness fails.
   Do not grant table access to resolve a missing label.
3. Roll the selected private readers, Tenant Portal and tenant Platform
   together with matching application versions. Confirm the portal serves
   both new scripts. Use fresh synthetic work in the authorized site.
   Sign in as Reporting and select **Routing report → Explore this period**.
   Compare an intake receipt with its queue visit, then check the agent,
   disposition and measured intervals. Allow time for event delivery.
   **Download fresh CSV** still exports the summary only.
4. In Supervisor, choose an assigned queue under **Waiting work and offers**
   and an agent under **Current assignments**. Verify the work moves
   from an offer to an assignment. Remove queue access and confirm the
   rows disappear. In Agent, open **My handled work**, search the pickup
   date, then check the same reference is absent for a different agent.
5. After a process replacement, rerun the reads and check new work too.
   If results lag, check the relay, stream and projector before assuming
   the customer abandoned. If rollback is necessary, restore the previous
   portal, gateway and reader images and service selection together.
   Leave the additive indexes and function in place until no dependent
   reader remains. No historical rows need rewriting.

## Report exports

Upgrade the tenant gateway, portal and selected profiles together. Apply
the reporting grants as schema owner before installing the export role.
Allow time for the two review date indexes to build during the upgrade.
Enable `report-exports` independently of `reporting`. Both export routes
move together. The Reporting workspace uses civil dates including UTC.
The end date is exclusive. The preview and callback reads check the displayed
account against the current session. The CSV captures fresh data for the
applied filters and shows its own snapshot time.

The legacy POST to `/api/reporting/exports` takes `from`, `to` and `zone`.
Adding `"daily":true` appends Local date and Abandoned columns and one
Day row per date, including empty dates. The workspace also sends
`tenantId` and `userId` as assertions. A 201 response contains an opaque
`id` for one GET at `/api/reporting/exports/{id}`. Never log that path,
request parameters, cookies or CSV bytes. Disable intermediary retries,
prefetch and caching. After ambiguous delivery, check downloads first.

Limits are 200 queues, 256 KiB, one pending file per session, eight per tenant
and 64 across replicas. A new file replaces the previous one for that session.
Expiry is the earlier of one minute and session expiry. Each replica sweeps
expired rows on startup and every 15 seconds. Verify 404 on replay, 429 at
capacity, immediate revocation, restart between requests and cleanup after
idle periods. Keep this state on the primary. Exclude table data for
`v2_exports.slots` and `v2_exports.snapshots` from all logical backups and
clones. Retain schema and `v2_exports.audit`. Audit rows remain until tenant
purge. Qualify audit retention and storage capacity before activation.

For rollback, withdraw the profile from the tenant selection and drain old
gateways. Keep the private workers running for at least 75 seconds after
the last issue. Confirm the expiry sweep emptied both temporary tables
before scaling down. Reissue pending exports after switching stores.
Embedded downloads remain local to the issuing tenant process.

## Admin and Agent verification

Open **History** as a tenant administrator. Only activated tools appear.
Interaction Log starts with access denied. The authorized database administrator
uses the parameterized statement `SELECT v2_interaction_log.set_access($1,$2,$3)`
with the verified tenant UUID, active Admin UUID and boolean permission.
Pass false to revoke. Test with an interaction received after installation.
Confirm the audit is written and that revocation prevents the next lookup.
The timeline contains no customer text. Supervisor linkage and explicit
workflow diagnostics require separate scope controls.

Preview a schedule, save it and reload after a concurrent edit. Upload a mono
8 kHz µ-law WAV file up to 1 MiB. Assign and unassign a prompt and verify
removal is blocked while referenced. This library does not change existing
recording, voicemail or playback permissions. Query Queue Position in the
Agent workspace as a current member of the task's queue.

The worker polls projected completions in pages of 32 tenants. It stages
up to 64 jobs and claims up to eight per tenant per turn. A two-minute
lease fences each attempt. Five unsuccessful attempts require review before
manual retry. The recipient is a durable local fixture with no external
delivery. Stopping the process pauses dispatch. Restarting preserves job
identity and allows expired leases to be reclaimed. Inspect failed jobs
before using Retry. Avoid a second request while the outcome is unknown.

For tenant removal, suspend intake, drain workers and fence restoration first.
The authorized lifecycle operator must include `v2_interaction_log.purge`,
`v2_schedule.purge`, `v2_worker.purge_tenant`, `v2_exports.purge_tenant`
and `v2_media_library.purge`
for the installed profiles. Use a transaction per owner with
`SELECT set_config('app.current_tenant',$1,true)` and the same tenant UUID for
the purge argument. Remove owner references under the applicable lifecycle
contract before purging. Fence upstream writers and purge History completions
before deleting worker receipts. The worker refuses to retire receipts while
those completions can replay. Check all owner tables and the log registry. Keep
the tenant suspended if an owner is unavailable. These procedures do not
constitute an automated tenant deletion or restore system.

## Render and switch

Run from the repository root. Set `$image` to the approved full reference
`docker.io/projectpoutine-v2/platform@sha256:<64 lowercase hex digits>`.
Choose the complete desired subset. No spaces or trailing comma.

```powershell
$profiles = 'task-initiator,agent-presence,admin-history,live-supervision,reporting,interaction-log,queue-position,schedule,worker-pool,media-library,report-exports'
$renderer = '.\deploy\local\CoreServices.cjs'
node --test --test-isolation=none deploy/local/CoreServices.test.cjs
if ($LASTEXITCODE) { throw 'Core deployment checks failed' }
$resources = node $renderer manifests $image $profiles
if ($LASTEXITCODE) { throw 'Core rendering failed' }
```

Review the output. Each profile gets three policies, a ClusterIP Service on
TCP 8443 and one Deployment. Only tenant pods may call the private endpoint.
Service egress goes to PostgreSQL and cluster DNS. On the authorized target
use the explicit context for every command.

```powershell
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$k = @('--kubeconfig','.\bin\projectpoutine-v2\kubeconfig.yaml',
       '--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2')
$resources | & $kubectl @k apply --dry-run=server -f -
if ($LASTEXITCODE) { throw 'Review the server validation failure' }
```

After reviewing the dry run, apply the same resources without
`--dry-run=server`. Wait for `rollout status deployment/<profile>` on
every selected workload. Verify the running image IDs, private endpoints,
effective network policy, certificate identities and database access.
Kubelet probes use HTTPS GET `/healthz` and `/readyz` without client
credentials. They cannot prove the authenticated path.

Create the local `.cache` directory if absent. Produce a JSON Patch against
the current tenant resource version. Keep tenant
Deployment JSON in the pipe. The patch contains only version guards and
changes to the two core settings and the dedicated certificate mount.

```powershell
$patch = & $kubectl @k get deployment platform-tenant -o json |
    node $renderer gateway $image $profiles
if ($LASTEXITCODE) { throw 'Cannot switch this tenant deployment' }
$patchFile = Join-Path '.cache' ("core-" + [guid]::NewGuid().ToString('N') + ".json")
$patch | Set-Content -LiteralPath $patchFile -Encoding ascii
& $kubectl @k patch deployment platform-tenant --type=json --patch-file $patchFile --dry-run=server
if ($LASTEXITCODE) { throw 'Review the tenant change and regenerate the patch' }
```

Review the patch, then
apply that patch without `--dry-run=server`. On a version conflict inspect
the new deployment and render again. Remove the task-owned patch file after
use. Wait for tenant rollout and check every selected route through the normal
signed-in workspace. Confirm identical receipt retries, availability renewal,
redacted history, current supervisor scope and reporting time boundaries.
Verify wrong-role denial and independent outage recovery. A lost upstream
returns 503. A timed-out write can already have committed. Reuse the same
external ID or reconcile the Agent snapshot before trying another change.

## Routing and workspace updates

Before rolling out the updated Task Initiator, Router or Queue Position,
apply [Routing](../../internal/routing/schema.sql) as the schema owner using
the normal upgrade procedure. Preserve outstanding intake and verify the
drain guard. For the private Task Initiator, also apply [Campaigns](Campaigns.sql)
as bootstrap after the identity, routing and setup schemas. Verify the
private instance before enabling it. The Admin History page then includes
campaign intake and queue routing. An absent migration fails readiness.

The settings owner can configure campaigns. Delegated administrators need
the routing permission and a matching `v2_identity.campaign_tag_grants` row.
Only bootstrap manages tag grants and `v2_identity.campaign_limits`.
Use synthetic campaign intake with a stable external ID. On uncertainty
reuse the same request. The receipt keeps its original destination across
edits and retirement. This does not redirect existing provider ingress.
Queue membership defaults to enabled, with no skill restriction. Reserve
delay is in seconds. Lower priority numbers rank first within a tier.
Review live offers before changing eligibility. A rejected change requires
a fresh queue snapshot.

### Shared digital capacity

**Using the controls.** With private Task Initiator enabled, open Admin
History, choose the queue and select a member in the routing editor.
Set the shared limit from one to four. For each channel, choose a limit
from one to four and clear Ready to pause new offers. Save routing applies
these settings to that agent in every queue. The effective channel limit
is the lower of its setting and the shared limit. For example, a shared
limit of three and an SMS limit of one permit one SMS and two chats when
chat is ready with a limit of at least two. Setting readiness does not
activate any connector or provision a provider.

The queue and agent capacity have separate revisions. Reload on a
conflict or an uncertain save. An unavailable name requires a directory
refresh before selecting that member. Offers, active tasks and wrap-up
occupy slots. Pausing or lowering a limit preserves current assignments.
Agents can see each channel's usage under My work. With an empty workspace
they can still receive exclusive voice, voicemail and callback work.
Supervisors see occupancy only within their assigned queues.

**Upgrade.** Follow the [routing rollout procedure](task-router.md#intake-and-presence-rollout).
Pause admissions and drain old dispatchers and manual matching before the
migration. On a compatible site apply [Routing](../../internal/routing/schema.sql)
in a schema-owner transaction, then the [Operations grants](../../internal/operations/schema.sql).
For workspace notifications reapply [WorkspaceStreams.sql](WorkspaceStreams.sql)
after Updates. A guarded callback installation requires a separately
qualified upgrade. Never replay the base schema over a commissioned
callback catalog.

Verify that `validate_channel_limits` is enabled on `agent_state`, that
the enabled `allocate_slot` trigger on `interactions` calls
`v2_routing.allocate_channel_slot()` and that the unique index
`agent_one_open_with_callback_delivery` includes the third key `slot_number`.
Replace the tenant gateway, Router, Task Initiator, Agent Presence, Queue
Position and browser assets together. Confirm readiness and check the
default shared limit of one on a new agent. Existing shared limits remain
unchanged. All six digital channels initially permit four subject to that
shared limit. In a test tenant, pause one channel and enqueue work for it
and a ready channel in the same queue. Only the latter should be offered.
After replacement verify the pause, resume it, and finish both tasks.

**Rollback.** Keep the current migration and services in place if any
channel restriction must remain enforced. For a compatible rollback,
suspend admissions, preserve a backup, drain assignments and use the
editor to restore ready and four for every changed channel before
replacing all readers and writers. Restore the shared limit to one for
single-assignment clients. Verify the policy of every affected agent
including agents no longer assigned to a queue. If any setting cannot be
verified, keep traffic closed and repair forward. Preserve the allocator,
trigger and slot metadata. An older schema can replace the allocator and
make the new services fail readiness.

### Workspace update transport

Apply [Updates](Updates.sql) after Identity and the core grants. Enable
`V2_WORKSPACE_UPDATES=true` only on the tenant gateway. Sign in again and
check Agent and Supervisor refresh through the portal. Each poll needs a
fresh, single-use ticket bound to the session, role and optional voice task.
The ticket expires after 15 seconds. The ninth ticket displaces the oldest.
Sign-out removes outstanding tickets. Disable the flag and reload the
workspace to restore ordinary polling.

For WebSocket delivery, apply [WorkspaceStreams.sql](WorkspaceStreams.sql)
after the ticket, routing and operations migrations. Verify all four enabled
`workspace_changes` triggers. Allow one long-lived routing database connection
per gateway for PostgreSQL LISTEN. Use a matching portal build and HTTP/1.1
Upgrade over TLS on both hops. Exclude cookies and WebSocket subprotocols
from proxy logs. Stream events contain only a type and sequence number.
The browser retrieves authorized snapshots after refresh signals and keeps
the five-second polling path during interruptions.

The [offline patch renderer](WorkspaceStreams.cjs) reads the current
`platform-tenant` Deployment JSON on standard input. Run
`node deploy/local/WorkspaceStreams.cjs MODE IMAGE` with the exact pinned
image digest. Review the JSON Patch, including UID and resource version
checks, and use a fresh Deployment for each step. The renderer never reads
the key or applies a patch.

1. Use `tickets` on a clean gateway and verify polling. Skip this step if
   ticketed polling is already enabled.
2. Provision a dedicated Secret named `workspace-stream-signing` with key
   `current` containing exactly 32 random binary bytes. All gateway replicas
   need the same key. Use `stream` to mount the directory read-only for the
   platform group and set `V2_WORKSPACE_SIGNING_KEY_FILE=/workspace-keys/current`.
3. Sign in as Agent and Supervisor. Verify live status and revoke a session.
   Rotate the projected Secret and confirm existing connections close and
   authorized tabs reconnect after propagation. Never use a subPath mount.
4. Use `poll` to withdraw the stream and retain tickets. After all replicas
   have drained, `off` restores ordinary polling. Reload the browser after
   either change. Leave the additive migrations in place.

Per process, a portal permits 32 upgrades. A gateway permits 128 sessions
and four per tenant user. Reauthorization occurs at each signal and every
five seconds. A stream reconnects after at most 15 minutes. The local checks
cover ticket races, scope changes, key rotation, slow peers and browser
reconnect. Qualify proxy capacity and reconnect load before rollout.

For the other signed-in workflows see [chat reviews](QualityFeedback.md),
[WhatsApp delivery](StandaloneConnectors.md) and
[dormant station recovery](FreeSwitch.md).

## Digital workflow rules

O4 adds [formula and template configuration](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#o4-digital-workflow-expressions)
to standard digital revisions. It uses the existing database, grants and
service routes. Coordinate Tenant Portal, Tenant Admin, the tenant Platform
and any separate Workflow Preview instances on the same reviewed image.
Use the [installed release procedure](#installed-workspace-release).
Keep edits and publications closed until the readers agree on the format.

In a test tenant, follow the [digital rule checks](../../build_docs_v2/evidence/core-services-2026-12-26/digital-rules.md).
Compare the owner trial, draft preview and published synthetic trace with
the same explicit samples. Retry the run, change the draft and verify that
the active revision still protects its inputs. Check the error path with
an overflowing counter. Verify access in both languages. Record versions,
observed results and lock wait times under representative load.

Before rolling back, stop edits and new runs. Older readers cannot validate
these configurations. Verify compatibility of every retained revision
needed by the previous image, or use a rehearsed, consistent recovery
point with the corresponding image and data. Preserve revision history
and retry records. No customer delivery is enabled by this change.

## Optional workflow and system features

Use the same reviewed candidate image for the portal, gateways and services.
These flags are separate from profile selection. Keep the flags absent on
unrelated processes. The base installation leaves both disabled.

| Where | Setup and verification |
| --- | --- |
| Tenant | Apply [WorkflowResources.sql](WorkflowResources.sql) as bootstrap after Workflow Author, Schedule and Media Library. Select both private profiles before enabling `V2_WORKFLOW_RESOURCES=true`. In Admin History, start an IVR rehearsal from a published standard voice workflow with one schedule and one audio cue. Select saved hours and a prompt. Fetch the cue before acknowledging review. Resolve a simulated menu, reload, and verify that an exact retry returns the same result. Only the initiating Admin can access this saved run. |
| System | Apply [OperatorServices.sql](OperatorServices.sql) after System Accounts, Console, Interaction Log and Worker Pool. Set `V2_OPERATOR_SERVICES=true` only on the system platform. A signed-in full administrator opens an active tenant and chooses **Check services**. Check access against the intended Admin ID before granting or revoking timeline access. Failed jobs can be retried once per inspected revision. After a timeout, inspect again. Verify the named actor in console activity. |

The rehearsal retains a copy of the schedule and cue, including after
retirement of either source. Its 100-run limit applies per tenant. It checks
the workflow plan without placing calls or creating queue work. The system
view shows up to 50 failed jobs and 100 Admin accounts with grants first.
Job retries use the same receiver identity and deduplication ledger.

Disable the flags before withdrawing either dependency or downgrading the
image. Preserve version and receipt tables during rollback. The scoped
deletion workflow must include `v2_workflow.purge_rehearsals` before
retiring referenced publications and `v2_routing.purge_campaigns` before
retiring queues. Both require the matching suspended tenant. Keep pending
sources fenced and drain intake first. Update tickets expire with the
session and cascade on session removal. Keep console audit under the site's
audit retention policy.

## Rollback and rotation

Keep the compatible tenant image. Re-render `gateway` with a smaller complete list
to return existing routes to embedded handling and disable private-only APIs. For full rollback replace
`node $renderer gateway $image $profiles` in the pipeline with
`node $renderer embedded $image`. Dry-run and apply the guarded patch,
wait for tenant rollout, then verify the restored routes and receipt backlog.
Drain retired workloads before retiring only their dedicated policies and
Services. Preserve shared database credentials, data, recovery assets and
other workloads. Finish this rollback before installing an older tenant
binary or rerunning a base installer that lacks these controls.

Credentials load at startup. For a CA change distribute overlapping trust,
roll and verify each side, replace leaf credentials and roll again before
removing old trust. Check capacity during overlap. Local renderer and Docker
checks do not qualify an installed rollout, database failover or production
recovery under DR-9 through DR-11.
