# C15 to C17 isolated station verification

December 26, 2026. Qualification revision `055a1799` delivered three
workflows in a disposable Linux amd64 environment.
[Design review](../../CORE_SERVICE_WORK.md#c15-to-c17-station-control-decisions),
[contracts](../../V2_IMPLEMENTATION_PLAN.md#c15-to-c17-station-registration-and-control)
and the [operator guide](../../../deploy/local/TelephonyRouting.md#station-registration-and-browser-control)
describe the boundaries and remaining work.

## Delivered outcomes

| Outcome and implementation | Verification after deployment |
|---|---|
| C15. Full and telephony administrators can find assigned users and check extension registration in System Admin. `7fc6dcec` and `cf398c73` | Signed-in operators configured a domain, plan and extensions. Tenant Admin linked a user. A synthetic switch with the required client certificate reported absence and presence. The roster showed assigned and unassigned extensions and an agent without a desk. Browser certificates, foreign addresses, wrong observations, replay, expired contacts and stale evidence never supplied a new positive match. Reassignment required fresh absence. The 51-result search returned disjoint pages. |
| C16. Agents can select which tab controls their phone. `588e8d50` | Two tabs competed for the same phone. Exactly one acquired it. Explicit takeover replaced the generation. A wrong tab, changed browser account, stale generation, expired lease and logout could not retain control. The manual handoff test rejected takeover during route resolution and a stale proof. A synthetic adapter enforced the current dial policy and replay rules. |
| C17. Operators can recover a stuck browser lease safely. `cf398c73` | The service refused unauthorized roles, a foreign tenant, stale generations, active assignments, pending or submitted calls and an administrator disabled during a lock wait. A successful operator release invalidated renewal and left the SIP evidence and user intact. Retrying created no second audit entry. |

The integration and Chrome checks are in `055a1799`.
[The signed-in test](../../../cmd/platform/station_control_linux_test.go)
also confirmed that either an open or closed inbound destination prevents
deletion or revision changes through the API and direct database requests.
Removing the route allowed desk deletion and cleared the optional user
assignment. A separate admission fixture checks a mismatched revision
restored from a legacy site.

## Deployment and reproduction

Use [offline prerequisites](../../../deploy/local/core-services.md#local-verification)
from the checkout. The [telephony runner](../../../deploy/local/Test-CallbackNext.cjs)
built Linux executables, loaded the migrations under the schema owner
and copied the binaries into a temporary PostgreSQL container on Docker
Desktop with networking disabled. Platform served the normal handlers on
loopback TLS and Tenant Admin served its own routes on a private Unix
socket. A separate private listener checked client certificates. Runtime
queries used the service roles. A fixture connection created synthetic
records and verified persisted state. The container was removed at exit.

| Deployed input | SHA-256 |
|---|---|
| PostgreSQL image | `f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94` |
| Tenant Admin | `2c3fa8d8d91f9fd97ced58f6914118fd6b3a1d807e8635d47164f4fecf991223` |
| Platform | `c5e4cba561ac0b753e53291797bd14c0b780883ec4a6fae1e26081133e18c91e` |
| Voice | `748c5be6269e1aeba0367c8afcc68c8fa351f8b97f5d8b35dafde05b986c6b31` |
| Schema | `fd99f4d98aa0fdfe4e64c5fc38fa09fd7671af9d3cc34eee0f534423f4f5c7bf` |

~~~powershell
& ./deploy/local/Test-LocalMixedIVR.ps1
node deploy/local/Test-Linux.cjs
node deploy/local/Test-CallbackNext.cjs --telephony
node deploy/local/Test-CallbackNext.cjs --extended
node deploy/local/Test-TaskRouter.cjs --core-services
node deploy/local/Test-StationControlChrome.cjs
node cmd/tenantportal/people.test.cjs
node deploy/local/Test-CombinedIVRChrome.cjs
node deploy/local/Test-CallbackAdminChrome.cjs
$tests = Get-ChildItem cmd/platform -File -Filter '*.test.*' | ForEach-Object { $_.FullName }
node --test --test-isolation=none $tests deploy/local/CoreServices.test.cjs deploy/local/ServiceHealth.test.cjs deploy/local/StationLauncher.test.cjs deploy/local/ConnectorLab.test.cjs deploy/local/StandaloneConnectors.test.cjs deploy/local/FreeSwitchTopology.test.cjs deploy/local/CallbackC7Profile.test.cjs deploy/local/CallbackReset.test.cjs
~~~

## Results and limits

- All 26 top-level telephony cases passed without skips. Independent QA
  reproduced the hashes and results. Rollback and reapplication preserved
  observation data, audit count and station allocation. Callback routing,
  voicemail return, recording, transfer, published workflows and settlement
  regressions passed.
- The offline Linux build, Go tests, targeted vet, manifest checks, both
  changed PowerShell parsers, extended suite with logical restore and
  core routing regressions passed. The JavaScript run passed 139 tests.
  One opt-in installed tenant and archive check was skipped.
- Headless Chrome at 390 pixels used the shipped pages with synthetic
  responses. It covered pinning the tenant, search, keyboard focus, release
  reason, confirmation, expiry and Agent acquire and release. People,
  callback configuration and combined IVR fixtures also passed.
- An earlier admission fixture tried to break a live route by changing its
  DID revision. The new write guard refused that mutation. The corrected
  fixture sets up a stale restored route before exercising admission.
  The operator workflow independently verifies refusal of a normal edit.

The local switch parser was tested with synthetic ESL frames. Physical
devices, SIP admission and unregister, production handoff, supervisor
phones, live media and failover under load remain unverified. The installed
cluster was unchanged. Follow [station recovery](../../../deploy/local/FreeSwitch.md#december-25-launcher-recovery)
before considering live qualification. No carrier was contacted.
