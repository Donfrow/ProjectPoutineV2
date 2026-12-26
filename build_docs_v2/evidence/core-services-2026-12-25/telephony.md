# C11 and C12 isolated telephony verification

December 25, 2026. Two independently usable outcomes passed in a
disposable Linux amd64 deployment. The [design decision](../../CORE_SERVICE_WORK.md#c11-and-c12-telephony)
and [service contracts](../../V2_IMPLEMENTATION_PLAN.md#c11-and-c12-telephony-contracts)
describe the boundaries. Deployment used the application handlers and
stores in test executables with synthetic peers. The installed cluster
remains on its previous images.

| Outcome | Implementation and automated coverage | Observed after deployment |
| --- | --- | --- |
| C11. An Admin can route callers through one local IVR to a queue, a confirmed test callback or voicemail. | `31a7f716` fixes advancement, menu timing and cold transfer expiry. `2178d220` adds the editor, graph validation, binding guards and deployment checks. | Workflow published the shipped template. The operator SQL pinned it twice to the same generation. Private TLS clients exercised all three routes. The agent matched, answered, bridged and entered wrap-up. Another agent accepted the sealed voicemail before playback. The callback stayed queued without delivery. |
| C12. Agents see confirmed recording state and Admins can manage voicemail and recording access independently. | `8e943a93` checks ownership, transfer state, consent, revisions, ordered media and current playback grants. | A recording report and its exact retry were saved after synthetic hangup. Signed-in HTTP tests granted and revoked both media types, crossed a 2,000-entry page boundary and removed inactive reviewer grants. Unauthorized and stale requests were denied. |

## Deployment and checks

`6916f4a0` supplies the [isolated runner](../../../deploy/local/Test-CallbackNext.cjs),
[operator transaction exercise](../../../deploy/local/TelephonyIngress.cjs)
and [private ingress test](../../../cmd/platform/telephony_ingress_linux_test.go).
It installed the application schema, separate runtime roles, managed
inbound migration and Linux executables in a temporary PostgreSQL 16
container with no external network. The application used loopback mutual
TLS, the normal voice handler, maintenance sweep and PostgreSQL manual
matcher. The test runner used a database owner for fixture setup and
independent outcome reads. The Voice, Routing and Workflow stores used
their restricted database roles.

| Repeated run, independently verified | SHA-256 |
| --- | --- |
| Platform test executable | `10f34e852c57c850b7fe2fa0916a39456c9ae7d979f43a3601f6ec603ff8e699` |
| Voice test executable | `7a19f21b2207e991a3f0d8f72b0d4bb08f7d3d4930fc358499023434594539a2` |
| Telephony schema input | `1f2f24379c2d26e2ec78ca764d1ecc0b133ac78a0aa191c09fe5923f3608c71f` |

* All **22** telephony tests passed without skips. The full voice migration
  rolled back and reapplied while preserving the active pin. Replaying
  admissions, confirmation, recording and upload receipts preserved one
  outcome. A browser certificate could not submit switch facts.
* Sixteen waiting IVRs did not starve the seventeenth call. Early keypresses
  were refused. A real five-second menu timeout used the fallback. The
  voicemail grace period stayed open after the normal receipt deadline.
  Expired unclaimed transfers released Hold and End. Already claimed
  transfers retained their fence during a concurrent sweep.
* Both orderings of concurrent publication removal and activation preserved
  a valid binding. Tests refused missing media, station or DID promotion,
  cross-branch replay and private callback substitution. Separate managed
  DID tests covered calendar, revision, tenant, skill and denial paths.
* The extended Docker suite passed, including the signed-in grant tests
  with 2,001 entries, recording pause and resume, delayed reports,
  consent withdrawal, protected playback, transfer and disconnect.
  Default callback tests passed for booking, position, alerts, CLI,
  offers and surveys. Task Router recovery passed with the optional
  callback service schema installed.
* Linux `go build ./...`, `go test ./...` and targeted vet passed.
  JavaScript and deployment checks passed 122 of 123. The opt-in
  installed reset was skipped. The 390-pixel Chrome fixtures verified six
  simulated IVR paths, invalid queue repair, publication, booked callback
  preview and alert validation. The PowerShell manifest check accepted the
  scoped deployment and rejected eleven invalid variants.
* Initial runs exposed a missing test database role, an outdated agent
  grant fixture and stale browser test dependencies and copy. These were
  corrected and the affected checks passed on repeat. Disposable
  containers and temporary browser profiles were removed.

Use the [operator verification steps](../../../deploy/local/TelephonyRouting.md#verify-without-installing-a-route).
Additional regression commands run from the repository root follow.

```powershell
node deploy/local/Test-Linux.cjs
node deploy/local/Test-CallbackNext.cjs
node deploy/local/Test-TaskRouter.cjs --callback-service
node deploy/local/Test-CallbackAdminChrome.cjs
$tests = Get-ChildItem cmd/platform -File -Filter '*.test.*' | ForEach-Object { $_.FullName }
node --test --test-isolation=none $tests deploy/local/CoreServices.test.cjs deploy/local/ServiceHealth.test.cjs deploy/local/StationLauncher.test.cjs deploy/local/ConnectorLab.test.cjs deploy/local/StandaloneConnectors.test.cjs deploy/local/FreeSwitchTopology.test.cjs deploy/local/CallbackC7Profile.test.cjs deploy/local/CallbackReset.test.cjs
```

## Release gates

The read-only `node deploy/local/Recover-StationLaunchers.cjs diagnose`
returned exit 1 at `predecessor-retirement`. All five launchers were
terminal. The earliest reported expiry was 2026-12-28 21:02:03 UTC.
Follow [station recovery](../../../deploy/local/FreeSwitch.md#december-25-launcher-recovery)
without fabricating predecessor records or deleting tenants.

Engineering still needs current authorized station identities, actual
FreeSWITCH SIP and RTP tests, prompt and DTMF timing, real recording
masking, callback dialing and recipient reconciliation. The mixed
binding is restricted to a disposable tenant and cannot deliver its queued
callbacks. Managed callback DIDs, combined scheduled callbacks, carrier
traffic, production capacity and failover remain unqualified. No provider
registration, installed change or tenant-facing activation was performed.
