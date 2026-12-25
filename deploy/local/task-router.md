# Opt-in task router for local Kubernetes

Enabling this deployment starts matching work across **all active tenants**.
Use an authorized isolated environment. The default installation does not
apply this manifest. Check the target cluster and confirm the new identity
and routing schema, session-aware tenant platform, PostgreSQL and Redis
are deployed first. The worker uses the existing platform-tenant-db routing
key and platform-matcher-redis password. Allow up to five PostgreSQL sessions
per replica including a dedicated LISTEN connection. Use a direct PostgreSQL
connection supporting session state.

## Routing contract

The platform authenticates JSON requests. Both the daemon and Agent Next
use the same Router package and tenant transaction lock. PostgreSQL owns
the interaction ID, enqueue time, assignment, revision, absolute deadline
and outbox. Redis ranks a disposable snapshot of eligible work and agents.
Rebuilding a snapshot never changes queue order or extends a reservation.
The database rechecks the proposed assignment before commit. A crash before
commit rolls back the assignment and event together. A committed offer is
visible on the next authenticated agent snapshot.

New offers require an active tenant, active available agent, unexpired
agent session and receiving lease, matching queue membership and free
capacity. The visible agent workspace renews its 30-second lease every five
seconds. A suspended or disconnected tab can lose availability. Return to
the workspace, recover the snapshot and explicitly set Available again.
The ordinary 30-second offer deadline limits
an unanswered reservation. The voice owner retains responsibility for
native call deadlines and reconciliation. An existing voice transfer enters
matching through its committed destination leg. No worker replays media
commands or reopens a completed leg.

CAP-1/2 and ACD-6 use [per-agent digital channel limits](core-services.md#shared-digital-capacity).
Each Redis snapshot contains only requested combinations of queue, channel
and reserve eligibility. Short identifiers are local to that snapshot.
Each pass proposes at most one new task per agent. PostgreSQL rechecks
the proposal and counts occupied slots across queues before committing.
A paused channel can still contribute to queue position. Its slots do
not contribute to the wait estimate until it resumes. Digital work uses
the smaller of the shared and channel limits for serving capacity and the
smaller of their remaining slots for free capacity.

Apply the [identity](../../internal/identity/schema.sql) and
[routing](../../internal/routing/schema.sql) changes under the schema owner
before replacing the tenant process or starting the daemon. Use the normal
site migration procedure and preserve its callback upgrade guards.
Include the [lifecycle guard](../../internal/identity/lifecycle.sql),
[operator checks](../../internal/identity/consoletenants.sql) and
[supervisor scope](../../internal/operations/schema.sql). Upgrade the
tenant portal allowlist and both platform workspaces in the same window.
The optional private callback eligibility function is resolved at use time.
Missing private service configuration cannot authorize a private recipient.
Never run an old tenant platform alongside the daemon during migration.

## Intake and presence rollout

Both services run inside the tenant platform. The [API guide](../../postman/README.md)
documents the receipt and heartbeat contracts. The same PostgreSQL
transaction lock protects admission, suspension and routing. Start-Platform
loads the new schema on compatible sites. A site with a guarded callback
catalog needs its separately qualified migration. Preserve the database,
session and event records and the previous image set before any change.

Pause new admissions and drain existing offers before migration. Stop all
old matchers, including manual Next requests. The new session predicate
requires a fresh lease, so old clients will stop receiving work. Have
agents refresh the updated workspace and explicitly set Available. Confirm
that the new APIs, supervisor scope and heartbeat work for a test tenant
before opening traffic. Monitor the oldest receipt and pending count,
presence renewal failures, database pool pressure and offer expiry.

On rollback, stop new intake and let the current relay drain. If receipts
remain pending, preserve the new relay and investigate before reverting.
Keep accepted IDs and retry deadlines. Never restart an older matcher
against a partially migrated schema. Rehearse a coordinated restore or
forward fix in isolation before reopening traffic.

### Intake history upgrade

For INT-4, INT-5 and EVT-3, the tenant platform commits the synthetic Admin
receipt before attempting enqueue. The History relay can publish it while
the Router is unavailable. It never publishes subject text or the external
ID. Delivery to History and handoff to the Router have separate markers.
An older receipt or a retry that adopts a legacy interaction keeps its ID
and creates no new history observation.

On a fresh site, install the base platform and then [History](README.md#routing-history)
before admitting traffic. For an upgrade, pause intake and drain existing
writers and relays. Preserve the database, stream and durable consumer.

1. Apply the compatible [routing migration](../../internal/routing/schema.sql)
   under the schema owner in a transaction. Check the callback catalog first.
   Sites with guarded extensions need a qualified migration that preserves
   their interaction and reservation constraints. The same prerequisite
   applies to restored databases and installed-schema callback clones.
2. Run [Start-History](Start-History.ps1) to apply the [History migration](../../internal/history/schema.sql).
   It checks both intake columns, replaces the projector and verifies its
   running image before starting the new relay. Older projectors would
   quarantine receipt events and older relays could publish enqueue first.
3. Replace the tenant platform and workspace. [Start-Platform](Start-Platform.ps1)
   checks existing History deployments and pods for receipt support.
   Confirm one test intake produces one receipt and one admission with the
   same interaction ID. Verify the receipt event ID against the POST result.
   Reporting should count one entry. Check for new quarantines before opening traffic.

Monitor publishing lag as well as pending handoffs. Use an authorized
maintenance connection with visibility across the tenants being checked.

~~~sql
SELECT count(*) AS pending_publications,
       clock_timestamp() - min(received_at) AS oldest_age
FROM v2_routing.intake_outbox
WHERE history_required AND history_sequence IS NULL;
~~~

If only **Task received** appears, check the receipt status API for handoff
and inspect the relay backlog and consumer lag. Check stream capacity before
retrying. A broker outage leaves the receipt pending for automatic replay.
Retain the event ID and original source time. After the broker deduplication
window, replays can have a different sequence while projecting the same event.
Never clear a marker to force progress. Keep the compatible workers while
draining. [The release check](Require-IntakeDrained.sql) blocks a rollback
over unpublished receipts or incomplete handoffs. Keep the new projector
for any stream containing receipt events, including after restore.

## Isolated acceptance

Use Node, Go 1.26+ and the desktop-linux Docker context with postgres:16
and redis:7 cached. From a clean checkout, populate the local module cache
using the pinned go.mod and go.sum before running the offline suite.

~~~powershell
$env:GOMODCACHE = Join-Path (Get-Location) 'bin/projectpoutine-v2/go-module-cache'
go mod download
node deploy/local/Test-TaskRouter.cjs
node deploy/local/Test-TaskRouter.cjs --callback-service
node deploy/local/Test-TaskRouter.cjs --history
& ./deploy/local/Test-HistoryUpgrade.ps1
~~~

The History suite also needs the cached `nats:2-alpine` image pinned by
digest in [Test-TaskRouter.cjs](Test-TaskRouter.cjs). It runs the actual
bootstrap, relay and projector binaries under the installer's broker ACLs
with isolated PostgreSQL, Redis and JetStream. Each worker can override
the default health listener `:8080` with `EVENT_HEALTH_ADDR` when sharing
the test network. The PowerShell check uses mocked Kubernetes operations.

The suite compiles Linux binaries, starts disposable PostgreSQL and Redis
on isolated loopback and tests two Router processes, crash recovery, Redis
failure, expiry and the authenticated HTTPS journey. The second run includes
the optional callback service schema. This does not exercise a real station,
database failover, a Kubernetes rollout or provider delivery.

## Build

From the repository root in a Linux AMD64 build environment with Go 1.26+
and Docker, use a fresh build context containing only the binary.

~~~sh
set -eu
mkdir -p bin
context=$(mktemp -d bin/taskrouter.XXXXXX)
trap 'rm -f "$context/taskrouter"; rmdir "$context"' EXIT
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$context/taskrouter" ./cmd/taskrouter
tag=$(sha256sum "$context/taskrouter" | cut -c1-32)
image="projectpoutine-v2/task-router:$tag"
docker build -f deploy/local/task-router.Dockerfile -t "$image" "$context"
echo "$image"
~~~

Import that image into every local cluster node. Render a copy of
[task-router.yaml](task-router.yaml) with the printed binary-specific tag
in place of resolve-local-digest. Verify the rendered image against the
imported image, review the Kubernetes diff and apply the rendered copy
only after rollout approval. No public Service is needed.

## Verification and rollback

Run go test ./cmd/taskrouter and the [isolated integration check](Test-TaskRouter.cjs)
before rollout. Confirm both replicas become ready. GET /readyz on pod port
8080 checks tenant discovery and a disposable Redis script generation.
ROUTER_HEALTH_ADDR overrides the listen address for isolated process tests.
Readiness alone does not verify delivery or suspend a worker.

In a test tenant, sign in an eligible queue member and set them available.
Enqueue work, observe one offer without pressing Get next interaction and
verify acceptance. Check recovery after a replica restart and a lost wake.
Notifications carry no tenant identifiers. Each replica scans pages of 128
active tenants, then waits one second or starts earlier after a coalesced
wake signal. Busy tenants are skipped until the next sweep. A long sweep can
delay recovery. Measure lag and database load at site scale before rollout.

To stop autonomous matching, scale deployment/task-router to zero in the
projectpoutine-v2 namespace and wait for both pods to exit. Existing offers
remain in PostgreSQL. Verify manual next and expiry recovery on the tenant
platform before considering any further rollback.
