# O1 reporting, supervision and agent history

December 26, 2026. Independent QA verified ten workflows in disposable
Linux at `72a076fb`. The [contracts](../../V2_IMPLEMENTATION_PLAN.md#o1-reporting-agent-history-and-live-supervision)
and service reads landed in `8ee53bbd`. The gateway, portal, screens and
acceptance checks landed in `72a076fb`. The [design decision](../../CORE_SERVICE_WORK.md#o1-reporting-and-work-history)
and [upgrade procedure](../../../deploy/local/core-services.md#reporting-and-live-work)
cover the scope, tradeoffs and rollback.

The V1 references were the Reporting pages `QueueStatsPage`, `AgentStatsPage`,
`InteractionsPage` and `AllInteractionsPage`, Supervisor's `QueuesPanel`
and `UsersPanel`, Agent's `HistoryPage` and Quality's `ReportsPage`.
These names identify the workflows in the sibling source tree. V2 uses
its own event definitions, session controls and service boundaries.

## Results by workflow

The [signed workspace test](../../../cmd/platform/operations_workspaces_linux_test.go)
ran each read through the tenant gateway before and after replacement.
The numbering matches the contracts. The additional review view is
excluded from the count.

| ID and entry point | Observed behavior |
|---|---|
| 1. Reporting, queue demand | The 25-hour Toronto day kept both occurrences of the repeated hour separate. Visit counts and measured handling and wrap counts increased with the new completion. Missing durations did not count as zero. |
| 2. Reporting, agent performance | Confirmed pickup events credited the handling agent. Name and voice filters selected two pickups. A person who only received an offer earned no pickup. |
| 3. Reporting, queue visit search | Filtering by queue and completed outcome returned two visits, then three. Paging by admission and task ID returned 200 and two distinct results across tied times. |
| 4. Reporting, intake receipts | An intake without a projected admission remained unconfirmed with no queue. A new receipt showed its admission after replacement. The separate relay test checked the receipt and visit against projected intake. |
| 5. Reporting, abandonment | Two abandonments and four pickups gave a one-third loss rate. Only one valid wait contributed to the ten-second average. The fifth pickup changed the denominator to seven. Timeouts stay separate. |
| 6. Reporting, transfer outcomes | One confirmed destination completed with a measured wait. An unmatched transfer had no destination and remained unresolved. The test created constrained voice records without real media. |
| 8. Reporting, disposition mix | The original completion label survived a rename. A receipt with no selection stayed distinct from a completion with no receipt. |
| 9. Supervisor, waiting work and offers | The oldest item appeared first. An expired offer returned to pending and lost its displayed assignee and expiry. Removing the queue grant during a blocked query prevented disclosure. |
| 10. Supervisor, current assignments | A visible member's active assignment moved into wrap-up. Losing queue access also removed the supervisor's view of the member. |
| 11. Agent, My handled work | The agent found personal pickups by queue, channel and disposition. The agent could see their transferred work and could not retrieve the next agent's task by reference. |

**Additional view 7, review coverage.** Two projected segments and two
currently submitted scores on one segment produced 50% coverage and a
90% mean score. Reopening the other review removed its old score.
Quality engineering still needs to synchronize current reviews into
History continuously and validate recovery. Coverage only describes
segments already in `v2_history.review_facts`.

## Deployment and access checks

The [Task Router runner](../../../deploy/local/Test-TaskRouter.cjs)
used Docker Desktop's `desktop-linux` context, Linux amd64 and a private
PostgreSQL 16 container with external networking disabled. The schema
owner applied the migrations. A fixture connection created synthetic
work. Runtime reads used restricted roles and tenant row policies.
The API test binary served signed-in tenant routes over loopback TLS.
The [core service test](../../../cmd/platform/core_services_linux_test.go)
started the compiled private service processes with mutual TLS.
QA replaced Reporting and Live Supervision, used a second tenant gateway
with independent pools and verified both old and new records. The
independent `TestCoreServices` run passed in 55.97 seconds.

| Verified input | SHA-256 |
|---|---|
| PostgreSQL 16 image | `f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94` |
| Go 1.27 Linux build image | `f20d83a83e18dbd2a4714b8ffd4b30b287b6243962dd75608e86abcc63ba4efc` |
| API test executable | `d3e2ee56a652c60891613fa5af3f40e54a3a0934b15372b307085b588ff06448` |
| Platform executable | `288cd8b46d1a65ef33310e99533c85db70101cc0e93b1188c37df1ffc4c05828` |

Unauthenticated sessions, unrelated roles, switched accounts, foreign
tenants, guessed event revisions, repeated filters and reused cursors
with changed filters yielded no unauthorized records. While queries
were waiting, revoking the supervisor grant produced HTTP 404 and
logging out of Reporting produced HTTP 401. Restoring the grant
restored access. The runner also checked routine ownership and denied
direct access to the underlying outbox and completion receipts.

## Reproduction and checks

Use the [local prerequisites](../../../deploy/local/core-services.md#local-verification)
with the offline module cache, cached test images and local Chrome.

~~~powershell
go test -count=1 ./internal/operations ./internal/routing ./cmd/platform ./cmd/tenantportal
node deploy/local/Test-Linux.cjs
node deploy/local/Test-TaskRouter.cjs --core-services
node deploy/local/Test-TaskRouter.cjs --history
node deploy/local/Test-CallbackNext.cjs --digital
node cmd/platform/records.chrome.cjs
node cmd/platform/work-history.chrome.cjs
node deploy/local/Test-ReportingChrome.cjs
$tests = Get-ChildItem cmd/platform -File -Filter '*.test.*' | ForEach-Object { $_.FullName }
node --test --test-isolation=none $tests deploy/local/CoreServices.test.cjs deploy/local/ServiceHealth.test.cjs deploy/local/StationLauncher.test.cjs deploy/local/ConnectorLab.test.cjs deploy/local/StandaloneConnectors.test.cjs deploy/local/FreeSwitchTopology.test.cjs deploy/local/CallbackC7Profile.test.cjs deploy/local/CallbackReset.test.cjs
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
node cmd/tenantportal/people.test.cjs
~~~

The focused Go packages passed. The offline Linux runner passed
`go build ./...`, `go test ./...` and its targeted vet checks. The
[history test](../../../cmd/platform/intake_history_linux_test.go)
covered two tenants, acknowledgement loss, broker restart and projection
recovery. Digital reporting and connector regressions passed.
The two new Chrome fixtures, the existing reporting browser check and
the portal people check passed. Browser fixtures used synthetic responses.
The signed HTTP checks above exercised deployed readers and PostgreSQL.
The JavaScript and deployment suite passed 139 tests. The opt-in installed
tenant and archive check was skipped.

Early checks exposed missing portal routes and assets, a missing schema
dependency, incomplete builds during integration and a stale browser
mock. Two synthetic voice records failed database constraints. The
fixture now supplies the required call binding and transfer state.
The constraints remain in force. Two manifest tests initially could
not start child processes in the sandbox and passed on the permitted
rerun. The disposable containers and build directories were removed.

## Release limits

This qualifies isolated read workflows. No installed tenant, provider,
Kubernetes workload or production release was changed. Browser-to-site
testing, immutable application image promotion, sustained load, scale
changes and site failover remain unverified. Reporting depends on event
delivery. Refresh after late arrivals and narrow searches when the group
limit is reached. The historical views do not infer SLA compliance or
export customer content. The existing CSV export covers the summary.
