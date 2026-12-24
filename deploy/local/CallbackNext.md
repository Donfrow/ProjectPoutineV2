# Callback milestones 3.36 through 3.38

See [Callback C1](CallbackC1.md) for the installed callback behavior, current image pair and verification commands.

See the [subsequent local release](CallbackRelease.md) for installed policy controls, the tenant worker and the synthetic callback lifecycle. The limits below describe the original isolated suite.

Run from the repository root with Go, Node, Chrome, the populated V2 Go module cache and the pinned PostgreSQL image already available in Docker Desktop's desktop-linux context.

```powershell
$env:GOCACHE="$PWD/bin/projectpoutine-v2/go-cache"
$env:GOMODCACHE="$PWD/bin/projectpoutine-v2/go-module-cache"
$env:GOPROXY="off"
go test -count=1 ./cmd/... ./internal/... ./deploy/...
go vet ./cmd/... ./internal/... ./deploy/...
node deploy/local/Test-CallbackNext.cjs
node deploy/local/Test-CallbackAdminChrome.cjs
node deploy/local/Test-PositionChrome.cjs
```

Check each exit code. The database runner builds four Linux test binaries, creates an isolated network-disabled PostgreSQL fixture and removes it on exit. Expect eight top-level passes with no skips. It uses the deferral data contract without installing the station profiles. Chrome exercises synthetic responses at 390 pixels. The HTTP and database tests exercise real handlers and role checks separately. [Recorded results](../../build_docs_v2/evidence/callback-3.36-3.38/qualification.json)

## What to verify

* Enable bookedCallbacks for the voice workflow and supply callAtVariable from an ordinary private variable. Check UTC preview, invalid-time fallback, confirmation and cancellation. A future booking retains its rank while offers wait for durable admission. Concurrent recovery and Agent Next must admit it once.
* Compare the Agent and IVR position reads. A missing handle sample can withhold wait while keeping position. A revoked session or wrong leg must deny access. Check that an older response cannot replace a newer Agent result.
* Use the fixture's tenant, pinned digital callbackAlert workflow, hours and two rules. Confirm closed hours prevent execution and raising a threshold preserves its earlier minimum. Only manual Call Later resume starts another episode. Failure of a secure write must leave the other rule's permitted changes intact.

## Operational limits

The worker targets the disposable database only. It commits the firing record before sandbox execution. A crash in between can suppress an alert. The forced shutdown test checks that lease recovery cannot replay it. No external message is sent.

The startup path covers fresh setup. An installed upgrade needs separate migration and rollback qualification for the extended 3.33 constraints, roles and existing callbacks. The isolated tests do not establish hosted throughput, spoken IVR output or provider delivery. Leave installed bindings disabled and station profiles sealed.
