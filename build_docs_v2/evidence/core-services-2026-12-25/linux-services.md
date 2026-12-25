# C9 Linux service verification, December 25, 2026

The [design decision](../../CORE_SERVICE_WORK.md#c9-linux-services-and-instance-controls) approved five private service profiles and wider operator controls for local implementation. Review the [deployment guide](../../../deploy/local/core-services.md#directory-workflow-preview-and-operational-diagnostics) and [instance controls](../../../deploy/local/ServiceHealth.md) before an authorized rollout.

## Reproduction

Start from a warmed checkout with the V2 module cache, Docker Linux engine, local test images, Node and Chrome. The [Linux build runner](../../../deploy/local/Test-Linux.cjs) uses a clean disposable copy of source, an offline module cache and an isolated container. The [integration runner](../../../deploy/local/Test-TaskRouter.cjs) builds Linux executables and exercises the HTTPS entry points with ephemeral credentials. Stop on a nonzero exit.

```powershell
node deploy/local/Test-Linux.cjs
node deploy/local/Test-TaskRouter.cjs --core-services
node deploy/local/Test-ServiceHealthChrome.cjs
node deploy/local/Test-InsightsChrome.cjs
$tests = Get-ChildItem cmd/platform -File -Filter '*.test.*' | ForEach-Object { $_.FullName }
node --test --test-isolation=none $tests deploy/local/CoreServices.test.cjs deploy/local/ServiceHealth.test.cjs deploy/local/StationLauncher.test.cjs deploy/local/ConnectorLab.test.cjs deploy/local/StandaloneConnectors.test.cjs deploy/local/FreeSwitchTopology.test.cjs deploy/local/CallbackC7Profile.test.cjs deploy/local/CallbackReset.test.cjs
node postman/collection.mjs
```

## Results and limits

* Linux amd64 full Go build, full native tests and focused vet passed. No Windows application build was used in C9. Browser tests used a separate local headless Chrome profile and synthetic responses. JavaScript checks passed 115 of 116 with the opt-in installed reset test skipped. Postman validated 23 requests and script syntax.
* TOP-2, TOP-5 and INV-3 passed for sixteen private profiles. The isolated fixture started real Linux services with mutual TLS and PostgreSQL. It verified independently failed routes and replacement, separate directory and workflow credentials, contact and table operations, denied foreign and stale deletes, and the 144 KiB preview limit. Portal tests checked matched hosts and roles, shared hosts, wrong workspaces, tenant mismatch and wrong methods.
* ACD-6, EVT-3 and BWP-1 passed for populated snapshots against two tenants. An agent in two queues contributed one slot ceiling. Relay and projection gaps were distinguished. Direct reader logins could neither read forbidden columns nor see the populated tenant in another scope. An extra grant made the affected snapshot unavailable until revoked. Independent Chrome QA verified the Admin History panels at 420 pixels, isolated failure, recovery, 30-second expiry and session revocation.
* OPC-6 passed for upgrading existing receipts, migration replay and denial of the previous command protocol. Review found an older database could otherwise accept a direct restart. The API and schema now require a versioned function. The upgrade fixture initially failed due to incorrect SQL quoting. It passed after correction. Tests exercised stale peers, legacy reporters, owner revocation, simultaneous tenant requests, cancellation before and during drain, a cancel versus final grant race and refusal to terminate a busy process.
* The Linux test supervised two Report exports processes for restart and two Workflow Preview processes for termination. Only the selected boot ended. The test supplied the replacement step on the original Pod UID and verified the untouched peer. Browser QA verified 390-pixel owner and tenant administrator flows and a 1366-pixel auditor view. It covered both actions, cancellation, stale observations and affected-tenant warnings.

These checks used no live rollout, provider account or installed credentials. Actual supervisory replacement on Kubernetes, load, latency, connection headroom, permission provisioning, network policy, credential rotation and readiness withdrawal under traffic still require site verification. The [station recovery preflight](workspaces.md#installed-station-enrollment) remains a separate unresolved operational dependency.
