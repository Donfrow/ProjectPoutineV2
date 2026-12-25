# C7 local verification, December 25, 2026

The [scope and design decision](../../CORE_SERVICE_WORK.md#c7-station-recovery-and-signed-in-workspaces) cover five changes to existing services. This record separates the installed diagnostic result from disposable integration checks.

## Installed station enrollment

**Blocked before any replacement.** Read-only inspection of the local V2 namespace found all five commissioned launchers in Failed state with the same December 24 terminal signature. Their identities matched. No stale plan, active channel, enabled gateway, live enrollment authority or active session was observed. Image, switch controller, workload, trust, isolation and repeat inventory checks passed. The earliest certificate expiration observed was December 28, 2026 at 21:02:03 UTC.

Both `node deploy/local/Recover-StationLaunchers.cjs diagnose` and `node deploy/local/Recover-StationLaunchers.cjs preflight` returned failure at `predecessor-retirement`. The runtime table was empty. The six required predecessor pairs therefore lacked proof of retirement and drain. The historical reset checks matched the protected backup hashes but found two tenants where the recorded reset requires exactly one. A previous zero count cannot prove the current set.

The [recovery procedure](../../../deploy/local/FreeSwitch.md#december-25-launcher-recovery) stops before server admission under these conditions. No deletion, creation, journal, registration, routing or provider change occurred. A verified retirement or superseding reset record covering the present installation is needed before a new preflight. Preserve both tenants and the historical receipts. Admission, replacement, post-recovery verification, calls and provider qualification remain untested.

## Disposable service tests

| Check from repository root | Observed result |
| --- | --- |
| `node deploy/local/Test-TaskRouter.cjs` and `--callback-service` | Passed PostgreSQL and Redis admission, expiry, safe reduction, competing sessions and assignment, exclusive work, intake recovery and scale tests. |
| `node deploy/local/Test-TaskRouter.cjs --history` | Passed the migration from the two-column callback index, second schema application and history regressions. |
| `node deploy/local/Test-TaskRouter.cjs --core-services` | Passed scoped Admin, Agent and Supervisor flows. Two TLS gateways raced one ticket. Only one upgraded. Wrong account, role, origin, replay and retired keys failed. Committed membership and scope changes prompted refresh. Logout closed the connection. |
| `node deploy/local/Test-CallbackNext.cjs --digital` | Passed the synthetic HTTP, signed receipt, throttling, ambiguous response, pre-write cancellation, mixed-batch STOP, restart and authorization tests. No Meta account or public ingress was used. |
| `node deploy/local/Test-CallbackNext.cjs --extended` | Passed authenticated independent scoring, disclosure restrictions, disputes, coaching, exact replay, evidence mismatch, account revocation, disabled features, removal counts and a concurrent coaching versus removal race. Passed the 390-pixel keyboard checks for six roles and offline logical restore. |
| `node deploy/local/Test-WorkspacesChrome.cjs` | A fresh headless Chrome profile used real workspace assets with synthetic loopback HTTPS and WebSocket endpoints. Two upgrades, four snapshot redemptions, one WhatsApp submission, one dispute and one independent calibration passed. Confirmed switching, retry after a sequence gap and logout cleanup. |
| `node deploy/local/Test-MailChrome.cjs` | Passed narrow-screen email, keyboard send, inbound-only transcripts and assignment removal. |

## Build and regression checks

Clean source copies excluded local binaries and caches. Windows and isolated Linux builds and tests ran with the pinned dependency cache. Linux used the local Go 1.27 image with networking disabled. `golang.org/x/net` is a direct requirement backed by the existing module checksum. The Docker harnesses removed their fixtures. The Chrome smoke test requires Node, Chrome and OpenSSL 3. It uses disposable key material and a new profile under `.cache`.

~~~powershell
go build ./...
go test ./...
go vet ./cmd/platform ./cmd/tenantportal ./internal/identity ./internal/quality ./internal/routing ./internal/operations ./internal/whatsapp ./internal/workspacewire
$checks = Get-ChildItem cmd/platform -File -Filter '*.test.*' | ForEach-Object { $_.FullName }
node --test --test-isolation=none $checks deploy/local/CoreServices.test.cjs deploy/local/StationLauncher.test.cjs deploy/local/ConnectorLab.test.cjs deploy/local/StandaloneConnectors.test.cjs deploy/local/FreeSwitchTopology.test.cjs deploy/local/CallbackC7Profile.test.cjs deploy/local/CallbackReset.test.cjs
node --test --test-isolation=none deploy/local/StationLauncher.test.cjs deploy/local/FreeSwitchTopology.test.cjs deploy/local/CallbackC7Profile.test.cjs deploy/local/CallbackCredentials.test.cjs deploy/local/CallbackReset.test.cjs
node postman/collection.mjs
~~~

The JavaScript and deployment suite passed 98 tests, including late transcript suppression after tab or account changes. The overlapping launcher and credential suite passed 17. Each skipped the opt-in installed reset test. The reset check was exercised independently and failed as described above. The Postman validator accepted 23 requests and their scripts. These are syntax and local behavior checks. Production rollout, sustained reconnect load, per-channel capacity, hosted failover, live message delivery and recording-based reviews require separate qualification.
