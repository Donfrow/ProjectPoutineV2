# Five private core services for local Kubernetes

C3 is opt-in. The [base installer](Start-Platform.ps1) leaves these handlers
inside the tenant process on a fresh install. [CoreServices.cjs](CoreServices.cjs)
renders Kubernetes JSON offline. It never connects to the cluster. The
[contract catalogue](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#five-private-core-services)
lists the seven authenticated operations. Existing workspace URLs stay the same.

## Local verification

Use a warmed checkout with the Go module cache, Docker Desktop Linux context
and local images described in the [Task Router guide](task-router.md). From
the repository root run each check and stop on a nonzero exit.

```powershell
node deploy/local/Test-TaskRouter.cjs --core-services
node deploy/local/Test-TaskRouter.cjs --history
node --test --test-isolation=none deploy/local/CoreServices.test.cjs cmd/platform/workspace.test.mjs cmd/platform/callbackconnectedv2.test.cjs
node postman/collection.mjs
```

The first test boots five Linux processes from the same binary, a TLS test
server running the tenant routes and disposable PostgreSQL. Only cluster DNS
resolution is substituted on the HTTPS client. Test certificates and database
credentials stay inside the fixture. The test kills Task Initiator while a
receipt is waiting, restarts every profile separately, checks a partial
rollback and exercises failures of grants and row policies. It passes relay
output directly to the projector. The second test exercises JetStream.
The last two checks cover workspace behavior, deployment rendering and
Postman script consistency offline.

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

No new tenant data store or purge worker is introduced. On tenant removal,
use the existing Identity lifecycle and owner purge procedures. On restore,
keep writes fenced, reconcile lifecycle denials and sessions, verify the
existing Routing and History checkpoints, then start the private services.
Check lease expiry and pending receipts before resuming traffic. Do not
restore service-local process state.

The gateway budgets three seconds for Presence and Live Supervision, eight
for other operations, including its first authorization check. A POST accepts
at most 16 KiB. Upstream JSON is limited to 4 MiB. The gateway permits 16
connections per destination and never replays a POST. The service checks
its database roles and grants on connect and readiness. Each readiness
check has 1.5 seconds. After loss of a dependency, restore that dependency
and verify readiness before resuming calls. Shutdown allows ten seconds for
HTTP requests to drain.

## Before rollout

Use an authorized V2 lab with synthetic tenants. Follow the
[Docker setup guide](../../build_docs_v2/DOCKER_SETUP_GUIDE.md) to check the
Docker context, dedicated kubeconfig, loopback API, namespace ownership,
encrypted Secrets and network policy enforcement. Inventory existing workloads,
policies, images, backups and rollback assets. Stop on unexpected owners,
conflicting names or a policy that permits extra traffic. NetworkPolicies are
additive. Keep the default V2 platform and PostgreSQL policies in place.

Use one verified C3 build for the tenant and all selected services. Verify the
local manifest digest on each target node and the running tenant image ID.
An older platform can ignore the gateway configuration. A digest alone cannot
prove C3 support. Keep the [intake history migration](task-router.md#intake-history-upgrade)
and the existing callback upgrade guards in effect. Confirm Identity, Routing,
Operations, History, the relay and projector are current. Run
[CoreServices.sql](CoreServices.sql) as `v2_bootstrap` against `poutine_v2`
with `psql -X -v ON_ERROR_STOP=1`. It includes its own transaction.

Provision independent passwords for both new login roles through the site's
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
including surge and draining pods. The five single replicas can add 25
connections at steady state. Each replica admits 16 concurrent API requests.

## Render and switch

Run from the repository root. Set `$image` to the approved full reference
`docker.io/projectpoutine-v2/platform@sha256:<64 lowercase hex digits>`.
Choose the complete desired subset. No spaces or trailing comma.

```powershell
$profiles = 'task-initiator,agent-presence,admin-history,live-supervision,reporting'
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

## Rollback and rotation

Keep the C3 tenant image. Re-render `gateway` with a smaller complete list
to return individual profiles to embedded handling. For full rollback replace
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
