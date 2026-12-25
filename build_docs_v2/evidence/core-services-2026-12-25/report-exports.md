# C6 local verification of report exports

December 25, 2026. Baseline `a4ffc4ba`. The candidate through `e3edf76e`
includes the portal contract, reporting queries, private service and workspace.
See [scope](../../CORE_SERVICE_WORK.md) and [reproduction commands](../../../deploy/local/core-services.md#local-verification).
All data came from synthetic fixtures.

| Check | Observed result |
| --- | --- |
| Builds | Windows and Linux `go build ./...` and `go test ./...` passed in isolated source copies with cached dependencies. Focused Linux vet passed. Environment-dependent Go tests run separately as described below. |
| TOP-2, TOP-5, TOP-6 | The [core service test](../../../cmd/platform/core_services_linux_test.go) launched all eleven profiles. Two gateways used separate export processes over mutual TLS. After killing the issuing process and changing the source queue, the second process delivered the original snapshot. The stopped route returned 503. After restart a race yielded one CSV and one 404. A lost successful reply required fresh issuance. Embedded rollback kept the 16-column CSV. |
| INV-3, INV-5, D-19 | Two concurrent first installs succeeded. Reapplying the history grants preserved export access. The disposable archive catalogue retained audit data and omitted slot and snapshot data. Excess table access and a missing claim grant failed readiness. Session replacement, account changes, cross-tenant claims, expiry, logout and suspension races, audit failure, purge guards and cleanup passed. The tenant cap held under concurrent admission. Eight tenants filled 64 slots, replacement worked and a ninth tenant was denied until a slot cleared. |
| REP-2, HRP-2, HRP-3, HRP-5 | The digital suite passed the embedded API, formula-safe labels and a submission superseded by a later reopen. The first reopen fixture shared a date with an existing second submission. Isolating its day corrected the expectation and the rerun passed. The history suite passed grant, replay, broker restart and projection tests. |
| Portal and workspace | 76 JavaScript tests passed across the platform and deployment checks. Postman validated 23 requests and script syntax. Headless Chrome at 390 pixels exercised keyboard focus, UTC calendar dates, the 25-hour fall transition, callback boundaries and the download action with synthetic HTTP responses. Browser startup reported local extension registry warnings. |
| Independent review | QA repeated the disposable core test, 11 focused JavaScript tests, the Chrome fixture and four Go packages. Review led to guards for stale browser accounts, redirect aliases, migrations and backup exclusions. |

No cluster changes, live sessions or installed restore tests were performed.
The [activation checks](../../../deploy/local/core-services.md#report-exports)
remain open, including installed credentials, database recovery, throughput,
backup policy and a signed-in browser journey against the deployed portal.
The service uses a shared primary. Crash recovery may discard pending files.
A committed claim establishes consumption. Receipt by the browser remains uncertain.
