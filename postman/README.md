# Project Poutine V2 task distribution

Import [the collection](ProjectPoutineV2.postman_collection.json) into Postman. It targets the tenant HTTPS origin and uses the platform API. The router has no public control endpoint.

## Disposable test setup

Use a fresh, isolated tenant with the router, PostgreSQL and Redis running, an admin and a separate active, unavailable agent listed by GET /api/admin. Keep all other clients and traffic out of this tenant. Calls to Next by another client can produce a false positive.

Create an environment with **local values only**. Mark passwords as sensitive. Do not sync secrets, export the environment, save responses or share runner logs.

| Variable | Value |
| --- | --- |
| baseUrl | Exact tenant-wide HTTPS origin, e.g. `https://localhost:28443` for direct local platform access. Use the tenant portal host when routed through the portal. A role-specific host will block the other role. Omit trailing slash and path. |
| tenant | Canonical tenant slug |
| testTenant | Repeat the disposable tenant slug to enable the requests |
| adminEmail, adminPassword | Dedicated admin credentials |
| agentEmail, agentPassword | Dedicated agent credentials |
| verifyHistory | Optional. Set the string `true` to verify receipt and admission on a site with the [History workers](../deploy/local/task-router.md#intake-history-upgrade) running. |
| verifyChannelLimits | Optional. Set the string `true` with [private Task Initiator](../deploy/local/core-services.md#shared-digital-capacity) and routing permission. This sets the disposable agent's synthetic limit to one across all queues. |

Use a trusted certificate. Keep the cookie jar enabled and empty for this host before starting. The requests send Origin and use the secure `__Host-poutinev2` session cookie. Disable redirect following. Use a runner supporting `pm.execution.skipRequest` and `pm.execution.setNextRequest`.

## Run and interpret

The JSON API uses POST /api/login with tenant, email and password. Send the
session cookie on subsequent requests and match the configured Origin for
mutations. The server derives tenant and role from the session. No operator
token or database credential is needed.

| Caller | Endpoint | Request |
| --- | --- | --- |
| Admin | POST /api/admin/interactions | `{"queueId":"<uuid>","externalId":"ticket-42","subject":"Synthetic check"}` |
| Admin | GET /api/admin/intake/{id} | Use the returned task ID to check delivery |
| Admin | GET /api/admin/history | Read the latest 50 events in the authenticated tenant |
| Admin | GET /api/admin?agentIds={ids} | Resolve one to 100 comma-separated active agent IDs in the current tenant |
| Admin | GET or POST /api/admin/priority/{id} | Read the queue policy or send the current queue revision, required skill, overflow delay and a member with its capacity revision and all six channel settings |
| Agent | POST /api/agent/availability | `{"available":true}` |
| Agent | POST /api/agent/presence | `{"generation":"<presence.generation>"}` |
| Agent | GET /api/agent | Read work.id, work.state, work.revision and work.offerExpiresAt |
| Agent | POST /api/agent/accept or /api/agent/decline | `{"id":"<work.id>","revision":2}` using the actual current revision |

Use a stable externalId for a retry. Identical intake returns the existing
task. Changed content with that ID returns 409. Refresh the agent snapshot
on a stale revision. A 401 requires sign-in and a 403 indicates denied access.
The collection uses the tenant API for standard interactions. Voice actions
have separate call-control prerequisites.

An intake response of 201 means the task reached the Router. A 202 means
the receipt is durable and its state is `received`. Poll the receipt path
until the task reaches a routing state. Keep the same `id` and `eventId`.
If new intake hits the pending limit, wait for the 429 Retry-After interval
and reuse the same external ID. GET /api/admin includes `waitingIntake` and
`oldestIntakeId` while work is awaiting admission.

The optional History check polls up to 30 times for this interaction.
`task.received` at revision 0 carries the original receipt event ID and
timestamp. `interaction.enqueued` at revision 1 starts queue wait and has
its own event ID. History can lag intake. Continue to use the receipt
endpoint for current status. Agent access to Admin History must return 403.

Setting availability returns a session-specific `presence.generation` and
`presence.expiresAt`. Send a heartbeat every five seconds while accepting
work. Reads never extend the 30-second lease. A stale heartbeat returns 409.
Refresh the snapshot and explicitly set availability again. If
`presenceInUse` is true, release the other session or wait for it to expire.
Losing presence does not release an active assignment.

### Voice transfer requests

The [transfer API](../cmd/platform/transfer.go) requires an authenticated
agent who owns an active bridged call and an authorized destination queue.
These requests are excluded from the standard collection to avoid initiating
call control. On an isolated voice fixture, use the current interaction ID
and revision and the same cookie and Origin as the agent requests above.

| POST path | JSON body |
| --- | --- |
| /api/agent/voice/transfer/targets | `{"id":"<work.id>","revision":7}` |
| /api/agent/voice/transfer | `{"id":"<work.id>","revision":7,"queueId":"<target.id>","requestId":"<fresh UUID>"}` |
| /api/agent/voice/transfer/status | `{"id":"<original work.id>"}` |

Use the target returned by the first request. Preserve the request ID on
retry. Query status after an uncertain response before attempting another
action. A pending transfer still needs media confirmation.

Run the **whole collection in order** once with a 500 ms request delay. IDs and revisions are local to the run. Expect 22 distinct requests plus one for `verifyHistory` and two for `verifyChannelLimits` when enabled. Check that all executed tests passed. A skipped run indicates missing configuration.

The admin creates a unique queue, membership and synthetic interaction. The agent must receive HTTP 403 on the admin view. After availability, GET /api/agent polls up to 20 times for this specific offer before Next runs. A timeout stops the run. Check router health, matching dependencies and rescan timing. Decline returns the task to pending and marks the agent unavailable. The agent returns to availability, calls Next, then accepts the newer offer, wraps, completes, becomes unavailable and signs out. Next can observe a new automatic offer or match it directly.

The queue, membership and history persist. A failure may leave an open session or active work. Discard the isolated fixture and clear host cookies after each run. Never run this against a shared or production tenant.

## Maintain

From the repository root run `node postman/collection.mjs` for offline checks of generated JSON, route registrations, body templates and script syntax. Edit [collection.mjs](collection.mjs) and regenerate with `node postman/collection.mjs --write`. These checks make no network requests. Only a runner pass on the intended installation demonstrates the HTTP workflow.
