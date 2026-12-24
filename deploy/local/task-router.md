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
agent session, matching queue membership and free capacity. An open session
can outlive a closed browser. The ordinary 30-second offer deadline limits
an unanswered reservation. The voice owner retains responsibility for
native call deadlines and reconciliation. An existing voice transfer enters
matching through its committed destination leg. No worker replays media
commands or reopens a completed leg.

Apply the [identity](../../internal/identity/schema.sql) and
[routing](../../internal/routing/schema.sql) changes under the schema owner
before replacing the tenant process or starting the daemon. Use the normal
site migration procedure and preserve its callback upgrade guards.
The optional private callback eligibility function is resolved at use time.
Missing private service configuration cannot authorize a private recipient.
Never run an old tenant platform alongside the daemon during migration.

## Isolated acceptance

Use Node, Go 1.26+ and the desktop-linux Docker context with postgres:16
and redis:7 cached. From a clean checkout, populate the local module cache
using the pinned go.mod and go.sum before running the offline suite.

~~~powershell
$env:GOMODCACHE = Join-Path (Get-Location) 'bin/projectpoutine-v2/go-module-cache'
go mod download
node deploy/local/Test-TaskRouter.cjs
node deploy/local/Test-TaskRouter.cjs --callback-service
~~~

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
