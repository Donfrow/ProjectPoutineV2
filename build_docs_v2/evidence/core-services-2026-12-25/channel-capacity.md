# C10 digital capacity verification, December 25, 2026

**One isolated Linux milestone.** A routing administrator can pause new
work or cap the number of assignments on any of six digital channels.
Agents can see occupancy and complete assigned work even after the limit
drops. The [design decision](../../CORE_SERVICE_WORK.md#c10-digital-channel-capacity)
and [API contract](../../V2_IMPLEMENTATION_PLAN.md#c10-digital-channel-capacity-contract)
cover CAP-1/2, ACD-2/3/5/6, QPW-2/10 and INV-1/3/10.

## Implementation and deployment

Backend commit `5089ea99` adds the policy to the existing Routing owner
and admission trigger. Workspace commit `2a9581a1` adds the controls,
usage display and tests. No new database owner, external account or
service profile is required.

The [integration runner](../../../deploy/local/Test-TaskRouter.cjs) installed
Linux amd64 binaries in disposable Docker Desktop containers with synthetic
tenants, temporary credentials and loopback-only networking. The private
service run started all 16 profiles with mutual TLS and PostgreSQL 16.
The tenant gateway used the application handlers in a TLS test server with
local service name resolution. A separate run started the Task Router
executable and Redis 7 alongside PostgreSQL. The runner removed its test
containers and copied executables on exit.

| Deployed executable | SHA-256 in the isolated run |
| --- | --- |
| Task Router | `6b3974564370d33baa6f25df63bafd6cf3c556706e65bef2830d41debf25349d` |
| Private platform profiles, independent QA | `608df13049561ad7dff2ffa4353a968f84bcb3d62876d1dd6392645ff7ace0f4` |
| Private platform profiles, repeat after `2a9581a1` | `e29809e45e38916bd0e33166054d99c0f3817953692a0f0df4a244f07295d1c3` |

## Observed after deployment

* Signed-in Admin set a synthetic limit of one and paused the channel.
  A stale capacity revision returned 409. Invalid requests, an Agent,
  a revoked delegate and a foreign tenant could not change the policy.
  A legacy save that omitted the map preserved it. The Admin directory
  returned only the requested active local agent. The other tenant
  received an empty result.
* After replacing Task Initiator, Agent Presence and Queue Position,
  HTTPS reads returned the same policy, revision and two original
  assignments across queues. The supervisor saw one occupied slot in
  the granted queue. Pausing preserved the waiting position and removed
  the agent from serving capacity. Removing a required function grant
  made all three profiles return 503 on readiness. Restoring it returned
  them to 200. A channel-only edit sent the opaque workspace and Router
  notifications.
* A paused chat at the head allowed the first SMS to be offered.
  A second SMS in another queue waited. Manual matching admitted email.
  With five 60-second SMS samples and separate longer email samples,
  position two yielded a 90-second wait at an SMS limit of one and
  10 seconds at a shared limit of three with one free slot. Reducing and
  pausing SMS preserved acceptance, wrap-up and completion. Resuming it
  filled the last shared slot.
* Competing policy changes produced one success and one conflict. Two
  direct writers competed for one WhatsApp slot. A Custom API assignment
  waiting on a concurrent pause was refused after commit. Malformed maps
  and a change of channel on an occupied task were refused. Two replacement
  Router processes respected a pause written while they were stopped.
  Disabling the policy trigger made readiness fail. Restoring the trigger
  and resuming the channel allowed dispatch.
* A synthetic Redis request with 2,000 tasks, 4,096 memberships and
  fourteen lanes per membership used 774,418 of 786,432 bytes. The real
  Redis script selected the 14 eligible tasks after 1,986 blocked tasks
  in about 34 ms in one local run. This measurement excludes database
  work and does not establish a production latency objective.

## Reproduce

Use the [local prerequisites](../../../deploy/local/core-services.md#local-verification).
Run each command from the repository root and stop on failure.

```powershell
node deploy/local/Test-Linux.cjs
node deploy/local/Test-TaskRouter.cjs
node deploy/local/Test-TaskRouter.cjs --core-services
node deploy/local/Test-TaskRouter.cjs --history
node deploy/local/Test-TaskRouter.cjs --callback-service
node deploy/local/Test-ChannelCapacityChrome.cjs
node deploy/local/Test-PositionChrome.cjs
node deploy/local/Test-InsightsChrome.cjs
$tests = Get-ChildItem cmd/platform -File -Filter '*.test.*' | ForEach-Object { $_.FullName }
node --test --test-isolation=none $tests deploy/local/CoreServices.test.cjs deploy/local/ServiceHealth.test.cjs deploy/local/StationLauncher.test.cjs deploy/local/ConnectorLab.test.cjs deploy/local/StandaloneConnectors.test.cjs deploy/local/FreeSwitchTopology.test.cjs deploy/local/CallbackC7Profile.test.cjs deploy/local/CallbackReset.test.cjs
node postman/collection.mjs
```

The Linux build, full Go tests, targeted vet and four integration modes
passed. JavaScript and deployment checks passed 118 with one opt-in
installed reset check skipped. Chrome verified the narrow Admin and Agent
views, keyboard focus, conflict recovery, pause, resume, sign-out, stale
position results and diagnostic expiry using synthetic responses. Postman
validated 25 request definitions offline. No installed collection was run.

## Review findings and remaining gates

An initial database check broke a callback role that could update only
idle time. Validation now runs on inserts and channel policy changes.
The upgrade test replayed the migration with an active chat and a paused
channel, then exercised the restricted role successfully. The allocator
has a distinct function identity so an older implementation cannot satisfy
readiness. The editor also resolves names beyond the first 100 agents in
bounded Identity requests. A 103-member test covered a missing name.
The shell sandbox initially blocked child processes for CLI checks.
They passed with local process access.

Engineering still owns the [coordinated site upgrade](../../../deploy/local/core-services.md#shared-digital-capacity),
guarded callback catalog qualification, sustained mixed traffic and
failover testing. No installed cluster changes, live provider calls,
carrier or station registration, production cutover or installed browser
verification occurred. Interruption and voice call waiting remain open.
