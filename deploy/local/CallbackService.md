# Private callbacks on ProjectPoutine V2

## December 23, 2026 release status

**C28 update.** See [private callback acceptance](../../build_docs_v2/CALLBACK_C28_ACCEPTANCE.md) before commissioning. Run `node deploy/local/CallbackC28Retry.cjs status`. The installed database supports private offers, bounded connected sessions and independent retry budgets. The candidate controllers require an authorized station, route and sealed release procedure before cutover. Older records below describe the predecessor releases.

**C27 update.** The [C27 acceptance record](../../build_docs_v2/CALLBACK_C27_ACCEPTANCE.md) supersedes C26 for recurring alert schedules, event delivery, capacity and controller verification. Use `node deploy/local/CallbackC27.cjs status` and `node deploy/local/CallbackRehearsal.cjs --isolated-input`. The package now contains five immutable images and ten resources. The database upgrade is installed. Application cutover remains pending.

**C26 update.** The [acceptance record](../../build_docs_v2/CALLBACK_C26_ACCEPTANCE.md) covers active and wrap-up Call Later, SIP classification, variable retention, alert settings, tests and outstanding requirements. The installed schema now requires the C26 worker, native and tenant package for commissioning. Check it with `node deploy/local/CallbackC26.cjs status`. Use the [current image receipts](../../build_docs_v2/evidence/callback-c26/verification.json) for this release. The older receipts below document its predecessors.

Follow the [production implementation standard](../../build_docs_v2/SYSTEM_BUILD_SPEC.md#production-implementation-standard). The installed database has the C14 reservation outbox, [TLS](../../build_docs_v2/evidence/callback-c15/database-tls.json), [TLS-only access for six service accounts](../../build_docs_v2/evidence/callback-c15/tls-roles.json), return routing, station custody, retry policy support and completion functions. The [four Linux images](../../build_docs_v2/evidence/callback-c15/images.json) are in local Docker storage. The running tenant and switch still use the prior release. No customer calls are enabled.

The authorized reset left one test tenant, automated-ai-testing. Callback Agent (callback.agent@example.invalid) signed in successfully through the tenant API and belongs to Private Callbacks. The agent has ordinary Agent privileges. Its Windows credential is stored in bin/projectpoutine-v2/ai-reset-20261223/callback-agent.xml under the provisioning user's Windows encryption. Keep it outside source control. [CallbackTestAgent.ps1](CallbackTestAgent.ps1) verifies the same account and membership on repeat runs. It needs the local administrator credential and a working V2 cluster. It logs out both sessions.

The installed [monitor report](../../build_docs_v2/evidence/callback-c15/monitor.json) found ten sealed roles, no open callback connections, no active bindings, no commissioned stations and zero pending or unknown dispatches. It flagged a dormant certificate expiring December 28 at 21:02:03 UTC and a neighboring Docker image change. The stricter installed release verifier checked the neighboring application's isolation and the authorized reset against retained evidence. Keep the old archive and encrypted backup receipts.

## What the service does

1. An authenticated directory UUID on an inbound parked call identifies the approved private return route for that tenant, binding and queue. Caller ID and arbitrary SIP headers confer no authority. The queue workflow must record the caller's choice. The booking retains that route version through retries. Revocation prevents reuse. A station target never substitutes for the booking's return destination.
2. A signed-in Agent reserves the work and starts a protected browser station. The adapter and station executor collect separate one-use plans over mutually authenticated TLS. An independent witness authenticates the current switch core and protected park before dispatch. The worker and receiver recheck the original session, assignment, route, deadline and exact leg identities.
3. A durable intent precedes native admission. The switch uses its signed join and bridge controls and a kernel-timestamped loopback SIP exchange. The private peer client accepts only approved RFC1918 IPv4 extensions on UDP 5060 and same-host PCMU media. It refuses redirects. A verified bridge enters Active. Both terminal events are required for Wrap-up. Agent completion validates the session, revision and queue disposition and records a replay-safe receipt.
4. Verified unanswered attempts and pre-send station losses use separate retry budgets. Ambiguous delivery remains quarantined. Never clear this by deleting evidence or resetting a lease. Inspect both native legs, reconcile, then drain and revoke the station before credential rotation.

## Commissioning requirements

- Obtain a routable, authorized private SIP user, peer address, exact RTP port range, and the authenticated inbound directory UUID. The current switch profiles are loopback only. Provide and verify the authenticated ingress path. The direct peer must accept UDP without a SIP digest challenge, return a matching Contact and offer PCMU payload 0 on an even RTP port on that same host. Use an isolated private voice network. The peer leg does not provide SIP TLS or SRTP. Public numbers require a separate carrier integration, trunk, caller ID and consent controls.
- Confirm the current switch signer, adapter generation, private workflow, tenant and queue. Set an explicit customer and platform retry policy for the same binding. Keep inbound traffic fenced. Do not grant credentials to a test fixture or use the qualification enrollment tables to activate service.
- Build with Build-CallbackService.cjs. Verify local digests with CallbackPackage.cjs. To render a candidate, supply a protected JSON file containing binding (UUID), profile (the [credential input](CallbackCredentials.md) object), rtpMin and rtpMax. Run node deploy/local/CallbackPackage.cjs followed by that path. The package is written under bin/projectpoutine-v2/callback-service by digest. It contains deployment metadata and network configuration. Do not publish it. The renderer pins the predecessor, verifies the native switch profile and scopes egress to peer addresses and at most 512 RTP ports. The worker starts at zero replicas.
- During a drained maintenance window, verify database TLS, release and namespace access. Issue the [six separate credentials](CallbackCredentials.md) with the identical profile. Import digest-pinned images to the target node, review the candidate, stage the policies and workloads under release control, check the existing ESL credential for drift and qualify rollback. Expose private browser ICE on TCP 28573 through the approved local path, keeping ordinary browser media on 28572. Verify both paths with the actual browser.
- The installed C1 enrollment check pins the old controller templates and pod identities. A successor release must qualify the new tenant and switch identities and record their receipt before enrollment. Keep this gate intact. Associate the approved binding with the actual published workflow, fresh observation, current switch core and adapter boot. No automatic controller promotion, live identity creation or endpoint enrollment has been performed.
- Use Install-CallbackService.cjs enroll with a protected file containing tenant, station, binding, queue, runtime, target and expires (UTC, within 30 days). Register each authorized identity with CallbackRoutes.cjs register using tenant, binding, queue, identity and target. Confirm the route, queue membership and policy before starting one worker. Rotate before expiry. Stop admission and run drain with tenant and station UUIDs, reconcile, then revoke with the same identifiers. Restore the drained release before retiring credentials. Preserve the signed-in completion history.
- Run two actual calls, replace the worker and complete a third. Confirm intelligible two-way audio, End, Wrap-up, disposition, reporting, caller cancellation, no answer, retry exhaustion, revocation, restart, loss of an acknowledgment, no duplicate dial and recovery. Do not claim release acceptance until these pass. The current design allows one serial station, a five-second browser readiness lease, a reservation window of up to 30 seconds and a limit of 63 reservations per switch boot. Sustained use requires longer-call qualification and safe capacity rollover.

## Verification

For the local browser, run [Start-PrivateCallbackMediaForward.ps1](../voice/Start-PrivateCallbackMediaForward.ps1) with the approved voice pod UID in -ExpectedPodUID and the route generation in -Binding. The forwarder verifies the media digest and observer generation and listens only on 127.0.0.1 port 28573. It refuses the uncommissioned deployment. Recheck the identity following a replacement. Production hosts need a managed browser media path with appropriate network isolation.

Run from the repository root. Status commands are read-only. The monitor returns 1 for a warning. The isolated tests use disposable databases or loopback peers and never substitute for service enrollment.

~~~powershell
node deploy/local/Check-StateRelease.cjs
node deploy/local/Install-CallbackService.cjs status
node deploy/local/CallbackTLS.cjs verify
node deploy/local/CallbackRoutes.cjs status
node deploy/local/CallbackLifecycle.cjs status
node deploy/local/CallbackMonitor.cjs
node deploy/local/Test-CallbackService.cjs
node deploy/local/Test-CallbackLifecycle.cjs
node deploy/local/CallbackCredentials.pg.cjs
go test ./cmd/callbackservice ./cmd/voicewatch ./cmd/platform ./internal/callbacknative ./internal/voice ./internal/routing ./internal/privatepeer
go -C deploy/voice/browsermedia test ./...
node deploy/local/Build-CallbackService.cjs
node deploy/local/CallbackPackage.cjs
~~~

The [isolated lifecycle log](../../build_docs_v2/evidence/callback-c15/lifecycle.txt) covers three independent reservations on one station, a fresh browser epoch, End replay, invalid evidence, completion conflict and settlement. The switch events are synthetic. The SIP and RTP tests use real loopback datagrams. The credential tests exercise actual PostgreSQL authentication, rotation, stale-session termination and revocation.

## Design review

| Proposal, first iteration | Security | Scale | Architecture | UX | Functionality | Total |
| --- | --- | --- | --- | --- | --- | --- |
| C14 | 23 | 16 | 23 | 11 | 13 | 86 |
| C14a | 23 | 16 | 23 | 12 | 13 | 87 |
| C15 through C25 | 23 | 16 | 22 | 11 | 13 | 85 |
| C26 | 23 | 15 | 22 | 12 | 12 | 84 |
| C27 | 23 | 15 | 22 | 12 | 12 | 84 |

The approved design separates dispatch authority, switch evidence and Agent completion. Serial capacity, short leases and the need for a commissioned private endpoint constrain the release. These scores cover the proposal. The operational checks above determine acceptance.
