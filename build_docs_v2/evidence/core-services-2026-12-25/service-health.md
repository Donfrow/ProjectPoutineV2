# System Admin service health verification, December 25, 2026

[Design decision C8 v1](../../CORE_SERVICE_WORK.md#c8-system-admin-tenant-service-health) approved iteration 1 at 84/100. The [activation guide](../../../deploy/local/ServiceHealth.md) describes trust assumptions, reporter provisioning, supervision and rollback. These results support local implementation of OPC-6, TOP-2 and INV-3.

## Reproduce locally

Use the supported Go and Node toolchains, a clean source copy outside generated output and the offline dependencies in the [core services guide](../../../deploy/local/core-services.md#local-verification). The Docker tests require the local Linux engine and test images. The browser test uses headless Chrome with a disposable profile on loopback. Run from the project root and stop on any failed command.

```powershell
go build ./...
go test ./...
go vet ./internal/servicehealth ./cmd/platform ./cmd/events ./cmd/taskrouter ./cmd/tenantadmin ./cmd/workflow
node deploy/local/Test-TaskRouter.cjs --core-services
node deploy/local/Test-TaskRouter.cjs --history
node deploy/local/Test-TaskRouter.cjs
$tests = Get-ChildItem cmd/platform -File -Filter '*.test.*' | ForEach-Object { $_.FullName }
node --test --test-isolation=none $tests deploy/local/CoreServices.test.cjs deploy/local/ServiceHealth.test.cjs deploy/local/StationLauncher.test.cjs deploy/local/ConnectorLab.test.cjs deploy/local/StandaloneConnectors.test.cjs deploy/local/FreeSwitchTopology.test.cjs deploy/local/CallbackC7Profile.test.cjs deploy/local/CallbackReset.test.cjs
node deploy/local/Test-ServiceHealthChrome.cjs
node postman/collection.mjs
```

## Results

* Full builds and Go tests passed on Windows and in an isolated Linux container. Linux cross-build and focused vet passed. The first vet run flagged positional calendar literals in Tenant Admin tests. The fixtures now name fields and both verification runs passed on repetition.
* Disposable PostgreSQL applied the health migration twice. The HTTPS console test exercised real profile logins, access checks, malformed requests, unknown placement, singleton denial, stale boot rejection, peer loss, missing peer observation during drain, access withdrawal and audit visibility. Two tenant requests for different real export processes raced. One succeeded, one conflicted, and the winning process exited gracefully. The test harness relaunched it with the original Pod UID. The peer retained its boot ID. Replaying the request returned the recovered receipt with four audited transitions. The time adjustments for cancellation and cooldown affected disposable test rows only.
* Lead review found that a single peer observation could span the drain. The final grant now needs new observations from both the peer and the gateways. Other fixes recheck the session after reading the request, restrict health data in the general audit view and keep blocking stale gateways visible.
* Existing core profile outage, reporting, router, scale, intake recovery, history relay and history grant checks passed. JavaScript and deployment tests passed 108 of 109 with one opt-in installed reset verification skipped. The Postman validator checked 23 requests. Renderer tests cover monitor, supervise, rollback and rejected resource drift.
* Independent Chrome QA and the final rerun passed for a 390-pixel owner and tenant administrator and a 1366-pixel auditor. The browser loaded real console assets against synthetic HTTP responses. It covered keyboard navigation, identity display, withheld payloads, expired peer consent, exactly one restart submission, tenant switching with a delayed result, revocation and logout. An early focus issue was corrected. Separate JavaScript checks cover snapshot expiry and gateway expiration between refreshes.

## Release limits

No installed migration, reporter rollout, cluster restart, station change or external provider test was performed for C8. The restart test used real child processes and a simulated supervisor. Verify pinned image rollout, current pod inventory and credential isolation, PostgreSQL capacity, gateway coverage, readiness withdrawal under download load, actual supervisor recovery, retention and backup procedures before operational use. The [earlier station preflight](workspaces.md#installed-station-enrollment) remains independent of this feature.
