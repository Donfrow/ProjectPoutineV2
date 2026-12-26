# O2 installed interaction search and tenant settings

December 26, 2026. Application revisions `3ee5f041` and `9e93c971`
include the previous [O1 readers](workspaces.md). The
[proposal decision](../../CORE_SERVICE_WORK.md#o2-search-account-ids-and-tenant-settings),
[contracts](../../V2_IMPLEMENTATION_PLAN.md#o2-interaction-search-and-tenant-settings)
and [operator procedure](../../../deploy/local/core-services.md#installed-workspace-release)
identify the scope and limits.

## Finding yesterday's work

In Reporting, select a period in **Routing report** and open
**Explore this period**. Select **Queue visits**, **Agent pickups** or
**Intake receipts**. The date means the time of the selected event.
A pickup today may belong to a visit that began yesterday.

Select **Add condition**, choose **Date and time**, choose `>` and enter
a local time. Use **Add AND condition** to choose the queue and again to
select an agent by name or login. **Add OR group** starts an alternative.
For example the following search includes all matching voice visits as
well as the first group. The report period and top filters apply to both.

~~~text
(Date > 09:00 AND Queue = Support AND Agent = brfewster) OR (Channel = Voice)
~~~

The clock uses the selected report zone. Select an occurrence for a
repeated local hour. Equality is an exact instant. To include a whole
minute, use a lower bound with `>=` and the following minute with `<`.

An administrator can change the login ID in **People**. Both `bfewster`
and `brfewster` find work associated with the same UUID, including before
the rename. An old ID requires an exact match. Reports show the current
identity. An earlier alias remains reserved to the same account. The
current ID and email can authenticate. Former aliases cannot authenticate.
No event-time login is reconstructed from the current label.

## Delivery matrix

Independent QA used the [signed reporting checks](../../../cmd/platform/operations_workspaces_linux_test.go),
[staff checks](../../../cmd/platform/station_control_linux_test.go),
[tenant setup checks](../../../cmd/platform/variable_setup_linux_test.go)
and browser fixtures. Each row describes a distinct action. V1's
`admin-workspace/src/types/workflowVariable.ts` and `pkg/settings/settings.go`
were the reference catalogues.

| # | Workflow | Acceptance boundary |
|---|---|---|
| 1 | Build mixed AND and OR searches | A bounded group editor and a parameterized reader apply the full predicate before paging. Empty or malformed conditions are refused. |
| 2 | Compare event times | The three event cohorts have separate clocks. Explicit offsets distinguish repeated local times. Nonexistent local times are refused. |
| 3 | Select a queue by its label | The request uses the queue UUID. Top-level queue scope applies to every alternative. |
| 4 | Find an agent by name or login | The selector returns current labels and UUIDs. A prior exact login can resolve the same person. |
| 5 | Investigate wait and intake delays | Numeric comparisons exclude missing or reversed spans. Intake delay is available on receipts. |
| 6 | Isolate channel and outcome combinations | A group can constrain a channel and require completion, transfer, timeout or abandonment. |
| 7 | Search by disposition | The recorded label is a bound value, including punctuation. Missing evidence supplies no label. |
| 8 | Follow an agent performance row | Pickup detail uses the agent UUID and pickup cohort. |
| 9 | Follow a queue demand row | Queue detail uses the corresponding admission cohort. |
| 10 | Search and page intake before admission | Receipt filters and cursor identity are independent of visit paging. A matching record beyond the first page was found. |
| 11 | Assign a sign-in ID | The settings owner can assign a login to staff. Email sign-in remains available. |
| 12 | Rename a login | Concurrent stale edits fail. The account UUID survives and old login authentication is denied. |
| 13 | Locate earlier work without alias reuse | Former IDs remain searchable and a different account cannot acquire the reserved identifier. |
| 14 | Define and find typed variables | The owner can create and edit UUID-backed declarations in all 18 V1 kinds. Reserved names and invalid definitions fail. |
| 15 | Set scalar defaults | Typed text, whole numbers and booleans preserve explicit zero and false. Non-scalar defaults are rejected. |
| 16 | Inspect where a variable is used | Active and latest draft snapshots provide workflow, step, field and expected kind. Missing access cannot prove absence. |
| 17 | Change a type or remove a definition safely | A conflicting workflow save and retype serialize. Removing an in-use declaration fails until its last reference is removed. |
| 18 | Try a saved workflow | The owner can run the latest draft without side effects. A default and an explicit zero followed different branches. |
| 19 | Browse all 14 system defaults | Group, search, bounds, fallback and effective value come from one catalogue. |
| 20 | Override or reset a tenant setting | Invalid values and stale revisions fail. Reset restores the fallback. |
| 21 | Inspect precedence and apply business time | Preview shows the winning source and enforces tenant-only and lower-only settings. Time zone informs setup history, new hours and booked callback preview. |

## Local deployment

The prior installation contained upgraded callback guards and five
unhealthy station enrollment launchers. A base install would have
replaced guarded routing definitions. The scoped upgrade preserved
the relevant constraints and triggers, active Docker inventory and
storage. No switch, station, provider, System Admin or other tenant was
reconfigured. The application used its installed tenant service profile,
private History relay and projector, Tenant Admin and the embedded portal.
The release used Docker Desktop `desktop-linux`, the dedicated V2 K3s
cluster and a gateway bound to loopback. Local TLS and network policies
remained in place. The canary used its own temporary PostgreSQL and no
tenant data.

| Running artifact | Verified SHA-256 |
|---|---|
| History projector and relay | `e85fced4670c444b2bb7496857d9558be33a3511266fef37d9ee213a0a83238b` |
| Tenant Admin | `31fa702d9c7faa1dd01454df154947f680c38ebe202bdfba6cdb83c934905d1e` |
| Tenant Platform | `9eba71be7711b994695516f34aec37daa39a18740438a02140e4e7cc36fb3f5d` |
| Gateway and embedded portal image ID | `f211ddb95895eed41df034e0f7fbfa20381d890519b4a1a83e22d545a9b20697` |

The release verified its encrypted backup by decrypting and comparing
the digest. It replaced the projector before the relay, then setup,
tenant and gateway. The readiness check verified the image identity
of each workload. Nine served assets matched the checkout. The Agent
host denied the Admin settings script.

The [installed acceptance run](../../../deploy/local/Accept-Platform.cjs)
signed in five staff roles and exercised the portal with a new synthetic
tenant. Setup stored zero and restored the built-in time zone after a
tenant override. An agent accepted and completed a real local test intake.
Supervisor saw the offer. Agent found the handled task. After the login
change the previous login was refused and the new login succeeded.
The same UUID and current label appeared for both search terms across
all three historical cohorts. One intake receipt and one completion were
projected. No receipts remained pending and the four pre-existing
quarantine records did not increase. Test tenants were suspended,
sessions purged and login denial checked. No voice bindings were enabled.

## Other verification and open limits

Run from the repository root using the [offline prerequisites](../../../deploy/local/core-services.md#local-verification).
The installed acceptance command creates a dedicated synthetic tenant.
Use it only for an authorized release.

~~~powershell
node deploy/local/Test-Linux.cjs
node deploy/local/Test-TaskRouter.cjs --core-services
node deploy/local/Test-TaskRouter.cjs --history
node deploy/local/Test-CallbackNext.cjs --telephony
node deploy/local/Test-CallbackNext.cjs --digital
node cmd/platform/records.chrome.cjs
node cmd/platform/work-history.chrome.cjs
node deploy/local/Test-ReportingChrome.cjs
node cmd/tenantportal/settings.test.cjs
$tests = Get-ChildItem cmd/platform -File -Filter '*.test.*' | ForEach-Object { $_.FullName }
node --test --test-isolation=none $tests deploy/local/WorkspaceUpgrade.test.cjs deploy/local/CoreServices.test.cjs deploy/local/ServiceHealth.test.cjs deploy/local/StationLauncher.test.cjs deploy/local/ConnectorLab.test.cjs deploy/local/StandaloneConnectors.test.cjs deploy/local/FreeSwitchTopology.test.cjs deploy/local/CallbackC7Profile.test.cjs deploy/local/CallbackReset.test.cjs
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
node cmd/tenantportal/people.test.cjs
node deploy/local/Release-Workspaces.cjs verify 6824c4ebcbf9768525d3dbf8390a4425cf543d24ebc97db69b9c71913f999372
node deploy/local/Accept-Platform.cjs --workspaces
~~~

The offline Linux build, full Go suite, targeted vet and signed isolated
suites passed. Independent QA ran both search rounds across replacement,
login and workflow races, session revocation and missing-policy tests.
Browser fixtures at 390 pixels used synthetic responses. The final
JavaScript and deployment suite passed 142 checks. One opt-in installed
tenant and archive check was skipped. Installed acceptance used HTTPS
separately from the browser fixtures.

During integration, a multiline query fixture, missing input tags and a
test that reused a graph revision as a settings revision caused failures.
The corrected checks passed. Windows blocked a test subprocess in the
sandbox. The permitted rerun passed after correcting a whitespace
assumption in the migration test. The first migration rehearsal encountered
an unrelated verifier permission. The scoped Identity additions passed
twice in a rollback transaction. The initial canary check could not
interpret a gateway selector. The final check first excludes policies
whose required labels cannot match and requires default denial in both
directions. The first installed acceptance run expected Quality access
without the optional entitlement. That synthetic account was suspended.
The workspace run now requires the correct denial in this configuration.

The full 18-kind catalogue describes declarations. The current execution
engine handles a subset of operations. Protected collection and automatic
custom information reporting are separate capabilities. Thirteen settings
support storage, validation and precedence preview only. Changing those
values does not switch on recording, sign-in policies, callback or call
waiting behavior. Continuous Quality synchronization remains open. The
single-node deployment does not establish production load, failover,
station commissioning or disaster recovery. No production system changed.
