# ProjectPoutine V2 architecture and resilience audit

**26 December 2026 · Source baseline `b5831f0f` · Hosted release blocked**

**Local Docker is the reference deployment for the production architecture.** Docker Desktop hosts the local environment only. Production runs the same containerized V2 services on Kubernetes infrastructure without Docker Desktop. Every local build and update must implement that shared design.

V2 can grow in stages. PostgreSQL retains committed offers across router restarts, and a private reporting process can be replaced independently. Both still depend on the same database service. The local build also depends on one host, one web relay, a single connector directory writer and one switch. **Adding application replicas alone cannot protect this installation from host loss or guarantee higher throughput.**

First prove that recovery preserves accepted work and prevents duplicate calls or messages. Then establish safe retention for the 64 MiB History stream and measure database and routing contention. Expand only the services that pass the failure and drain checks below.

| Question | Where to look |
|---|---|
| What must match on every build or update? | [Architecture parity](#architecture-parity) |
| What runs together and what can move? | [Runtime map](#runtime-map) and [private profiles](#private-service-profiles) |
| What does a successful operation guarantee? | [Interaction and configuration flows](#interaction-and-configuration-flows) |
| Which limits matter first? | [Findings and owners](#findings-and-owners) and [capacity checks](#capacity-checks) |
| What survives a failure? | [Recovery sequence](#recovery-sequence) and [evidence and release gates](#evidence-and-release-gates) |

The [specification](SYSTEM_BUILD_SPEC.md#4-service-decomposition-and-ownership) and [Appendix I](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md) govern the **target**. **Build** describes source and checked-in deployment definitions. **Recorded evidence** identifies a particular isolated run or installed local release. This review did not inspect a running installation. Use the [handoff](V2_HANDOFF.md) for later changes and the [production guide](AI_PRODUCTION_DEPLOYMENT.md) for site decisions.

## Architecture parity

Apply the [production implementation standard](SYSTEM_BUILD_SPEC.md#production-implementation-standard) to each capability at the same release revision. Existing gaps in the audited build are work to close in the shared implementation. They do not define a second architecture for local use.

| Keep identical for the enabled capability | Configure for the environment |
|---|---|
| Application image digests, service boundaries, process modes, workers, APIs and event contracts | Local Docker Desktop and k3d provisioning or site Kubernetes provisioning, registry location, nodes, replica counts and resource limits |
| State ownership, migrations, durability, acknowledgement rules, retry and recovery behavior | Storage classes and sizes, placement across failure domains, backup destinations and replication settings that meet the required guarantees |
| Authorization, tenant isolation, service identity checks, ingress policies and provider adapter code | DNS, load balancers, certificates, secrets and approved endpoints. Use isolated substitutes at external boundaries in local tests. |

**Check every local change.** Compare the affected workloads and configuration with the intended production deployment. Verify the running image digests, service routes, worker selection and migration versions. Exercise the normal user or operator path and the applicable restart, retry and rollback checks. Record the differences and evidence in the handoff. If the site overlay is missing, compare against the documented target and mark the deployment comparison pending.

For example, when production will use the private Reporting service, exercise that profile through the tenant gateway in local Docker. A passing embedded-handler test alone leaves the private route unverified. A single local node can prove restart behavior. Multi-node failover, site recovery and capacity still require [separate evidence](#evidence-and-release-gates).

## Runtime map

The [local topology](DOCKER_SETUP_GUIDE.md#1-local-topology-and-isolation) places a Docker web container beside a single-node k3d/K3s cluster. The diagram shows the main application paths available across configurations. Dashed paths require a selection or commissioning.

```mermaid
flowchart TB
    Operator["System Admin"] --> Edge["Docker TLS relay"]
    Staff["Tenant Admin, Agent, Supervisor, Reporting, Quality"] --> Edge
    Edge --> System["Platform system"]
    Edge --> Portal["Tenant portal"]
    Edge -->|28446| Setup["Tenant setup"]
    Edge -->|28443| Tenant["Platform tenant"]
    Portal -->|via relay| Setup
    Portal -->|via relay| Tenant
    Tenant -. mutual TLS .-> Core["Selected private profiles"]
    Tenant -.-> Files["Connector and Agent files"]
    Switch["FreeSWITCH and voicewatch"] -->|private observations| Tenant
    Callback["Callback dispatch"] -. private receiver .-> Switch
    System --> PG[("PostgreSQL")]
    Setup --> PG
    Tenant --> PG
    Core --> PG
    Callback -.-> PG
    Router["Autonomous Task Router"] -.-> PG
    Router -.-> Redis[("Redis proposals")]
    Tenant --> Redis
    PG -->|intake and routing outboxes| Relay["History relay"]
    Relay --> JS[("JetStream")]
    JS --> Project["History projector"]
    Project --> PG
```

### Commands and responsibilities

These are the 14 directories under [cmd](../cmd/). A command may have multiple roles, run inside another workload or be used only for maintenance. The base manifests and the versioned upgrades have different dependencies.

| Build and placement | Authority and dependencies | Failure boundary |
|---|---|---|
| [admingateway](../cmd/admingateway/main.go) and [tenantportal](../cmd/tenantportal/main.go) in [web Compose](../deploy/local/web/compose.yaml) | The relay passes opaque TLS to one named k3d node or its portal child. The portal checks tenant host and workspace, then proxies allowed routes. System has a distinct origin. | The processes share a lifetime. Losing the relay affects all four loopback listeners. Tenant and setup APIs also accept direct relay traffic, so both must enforce authorization independently. |
| [platform](../cmd/platform/main.go) in [system and tenant modes](../deploy/local/platform.yaml), one pod each in the base | System owns operator actions and service inspection. Tenant serves workspace APIs, identity sessions, routing commands, workflow authoring, Quality, digital relays and voice ingress. Both use SQL. Tenant also uses Redis and optionally [connector state](../deploy/local/StateRelease.md). | Separate credentials and mode checks. One tenant process failure can interrupt unrelated journeys and background dispatch. A file-backed tenant must remain a single writer. |
| [tenantadmin](../cmd/tenantadmin/main.go) in [tenant-admin-setup](../deploy/local/tenant-admin.yaml) | Tenant setup, people and routing configuration use the setup database role. | Loss interrupts administration. Re-read current configuration after an uncertain write. Never redirect to the operator API. |
| [taskrouter](../cmd/taskrouter/main.go) in the [optional two-pod deployment](../deploy/local/task-router.yaml) | Autonomous sweeps and Agent Next use the same [routing transactions](../internal/routing/dispatch.go). PostgreSQL holds work. Redis proposes candidates. | Without the daemon, automatic sweeps stop. Lost wakeups are covered by polling while running. If matching is unavailable, retain queued work and respect current offers. |
| [events](../cmd/events/main.go) in [History](../deploy/local/history.yaml) | Bootstrap checks broker configuration. One relay publishes routing facts. One projector commits history or quarantine before acknowledging. | Worker loss delays projections and completion-driven jobs. Dispatch does not wait for the broker. Preserve outboxes and consumer positions. |
| [workflow](../cmd/workflow/main.go) in the [private validator deployment](../deploy/local/workflow.yaml) | Stateless HTTP catalogue, validation and preview. The tenant application uses [workflow authoring and runs](../internal/workflowauthor/) for persisted versions and execution. | A validator restart loses in-flight previews. It cannot resume a parked interaction. Recover the pinned version, cursor, deadlines and keys at the execution owner. |
| [voicewatch](../cmd/voicewatch/main.go) beside [FreeSWITCH](../deploy/voice/voice.yaml) | The switch owns live dialogs and media. The observer uses the private event socket, locked journal and [delivery spool](../cmd/voicewatch/recovery.go). The [commissioned U1 topology](../deploy/local/VoiceU1.md) has additional containers and trust material. | Retire lost observation coverage. Reconcile current inventory and both legs before acting. Never clone the journal or use the bootstrap template to replace a commissioned switch. |
| [callbackdeferral](../cmd/callbackdeferral/main.go) and [callbackservice](../cmd/callbackservice/main.go) | Separate due-work sweeper and serial private SIP dispatcher. The [deferral](../deploy/local/callback-deferral.yaml) and [dispatch](../deploy/local/callback-service.yaml) templates start at zero replicas. The [native receiver](../deploy/local/callback-native.yaml) targets the switch. | SQL retains deadlines, attempt identity and custody. Reconcile pending or unknown attempts before dispatch. Installed activation is a separate gate. |
| [callbackcredentials](../cmd/callbackcredentials/), [callbackstationpki](../cmd/callbackstationpki/), [statebackup](../cmd/statebackup/) and [callbackalerts](../cmd/callbackalerts/main.go) | Trust provisioning, offline file backup and an isolated alerts fixture. Operational alert processing, when enabled, runs in tenant Platform. | Protect key versions separately. Keep fixtures and [optional verification workers](../deploy/local/verification/README.md) out of the production install. |

The [foundation](../deploy/local/foundation.yaml) has one StatefulSet replica and one ReadWriteOnce claim per store. PostgreSQL 16 holds durable relational state on 5 GiB, Redis uses 1 GiB and JetStream uses 2 GiB. Reusing a claim after pod replacement exercises restart. The three claims share the host failure domain.

The [connector deployment](../deploy/local/StandaloneConnectors.cjs) changes tenant Platform to one `Recreate` replica. The [recorded installation](../deploy/local/StateRelease.md) adds a 1 GiB claim with a locked `/state/data` directory. Replacement interrupts tenant service. Stop the writer and prevent automatic restart before offline backup. The archive excludes SQL, configuration, recordings and keys. Pair all required state at a verified checkpoint.

Two process-local dependencies constrain load balancing. [System Admin sessions](../cmd/platform/systemaccounts.go) disappear on restart even though accounts persist. Embedded report downloads must return to their issuing process. Before spreading requests across replicas, prove operator reauthentication and revocation during turnover and use the shared export path for cross-instance downloads.

### Private service profiles

[CoreServices.cjs](../deploy/local/CoreServices.cjs) renders 16 optional deployments from the same Platform image. `PLATFORM_MODE` selects the process. `CORE_SERVICES` selects the routes on the tenant gateway. Existing embedded routes remain the default where available. Private-only routes require selection. A selected upstream failure returns an error without a fallback write or automatic POST replay.

| Profiles | Responsibility and recovery | Eligible for a supervised pair |
|---|---|---|
| `task-initiator`, `agent-presence` | Admin intake, campaigns and receipt recovery, or session-bound availability. Recover pending receipts and require fresh availability after lease loss. | Neither |
| `queue-position`, `live-supervision` | Scoped position estimates and live workload snapshots. Fetch again from current state after gaps. Neither allocates capacity. | Both |
| `admin-history`, `reporting`, `report-exports` | Projected chronology, cohorts and shared single-use downloads. Check projection lag and request a fresh export after an uncertain claim. | All three |
| `directory`, `workflow-preview` | Contacts and data tables use a dedicated role. Preview uses only the session reader. Refresh versions after failed edits. | Preview only |
| `interaction-log`, `schedule`, `media-library`, `worker-pool` | Audited timelines and expiry, saved schedules, prompt assets and completion jobs. Restore grants, references, jobs and attempt receipts. The [worker](../cmd/platform/workerpool.go) consumes projected completions and delivers to a local fixture. | None |
| `queue-insights`, `delivery-health`, `worker-health` | Bounded read-only snapshots of queues, relay/projection gaps and jobs. Clear unavailable metrics and show sample limits. | All three |

Only `report-exports` defaults to two replicas when selected. The other profiles default to one. [Supervision](../deploy/local/ServiceHealth.md) requires separate configuration, a healthy peer and a cooperating process. Losing a health report leaves placement uncertain. The console cannot prove that the tenant journey succeeds.

The [gateway](../cmd/platform/core_gateway.go) and [runtime](../cmd/platform/core_runtime.go) use HTTPS/JSON, mutual TLS for application calls and a current workspace session. [Route registration](../cmd/platform/core_routes.go) restricts each profile. Callback alerts require embedded Admin History. The lifecycle reader requires embedded Live Supervision and Reporting. Withdraw the embedded Directory credential when selecting private Directory. Follow the [migration and rollback order](../deploy/local/core-services.md) and verify the exact image and profile combination.

## Interaction and configuration flows

The [O2 workspace contracts](V2_IMPLEMENTATION_PLAN.md#o2-interaction-search-and-tenant-settings)
add no background service. Reporting filters the signed tenant's events
and resolves current labels through scoped database functions. Identity
keeps an alias reservation with the staff UUID after a rename.
Tenant Admin and Workflow serialize declaration checks on the tenant
advisory lock. Workflow sees only declaration names and kinds. The
settings owner can inspect usage in the active and latest saved revisions.
These lookups depend on one PostgreSQL primary and its row policies.
Measure setup lock wait and report query latency before expanding traffic.

### From a signed-in change to a completed interaction

1. **Configure.** With private Task Initiator selected, an authorized Admin saves a campaign through [the campaign API](../cmd/platform/campaigns.go). [ChangeCampaign](../internal/routing/campaign.go) checks scope, tag, expected revision and destination on save, then records the version and actor in the transaction. Synthetic intake binds the external ID to a receipt and campaign revision. After a safe edit or removal, exact replay checks access to the original tag and returns the original decision. A conflicting subject or campaign fails. This path does not reconfigure provider ingress.
2. **Receive.** For ordinary Admin intake, `POST /api/admin/interactions` calls [CreateTask](../internal/routing/initiator.go). HTTP 202 confirms a committed receipt awaiting handoff. HTTP 201 returns a routed interaction. After response loss, use the original key and payload or read `GET /api/admin/intake/{id}`. The relay takes due queue heads, inserts the interaction with the receipt ID, records the enqueue event and marks delivery together. A failed handoff can defer that queue head for 30 seconds.
3. **Offer.** [Agent Next or a daemon sweep](../deploy/local/task-router.md) uses the tenant transaction lock. [SQL builds an ordered snapshot](../internal/routing/candidates.go) by enqueue time and stable IDs, with primary and reserve eligibility, member priority and idle time. [Redis Lua](../internal/redismatch/matcher.go) selects from eligible lanes so a blocked channel need not block another. SQL rechecks session, revision, queue and capacity across queues before commit. A Redis proposal alone grants nothing. Ordinary offers have a 30-second deadline, shortened where necessary by voice expiry. Voice, voicemail and callbacks require exclusive capacity. Lowering a digital limit preserves existing work.
4. **Handle.** A receiving lease controls new availability. For ordinary work, [Router transitions](../internal/routing/store.go) check the assigned Agent, state and revision. Accept must beat expiry. Wrap-up retains the slot until [completion](../cmd/platform/dispositions.go) with an allowed disposition where required. Losing the notification socket alone must never release an active assignment.
5. **Reconnect.** Optional [ticketed WebSockets](../cmd/platform/streams.go) use PostgreSQL LISTEN to signal changes. Agent and Supervisor reload authorized snapshots and retain polling. After a receiving lease expires, the Agent must explicitly set Available again. Show stale data, disable unsafe controls and reject stale direct requests at the owner. Recover microphone and media authorization separately.
6. **Project.** The [History relay](../internal/history/history.go) publishes routing facts throughout this flow. The filter is `tenant.*.routing.>`. New Admin receipts publish `tenant.<tenantId>.routing.task.received` at revision zero. Queue wait starts at enqueue, revision one. A broker acknowledgement permits the SQL delivery marker. The `V2_HISTORY` consumer of `V2_ROUTING_HISTORY` acknowledges after a committed event, matching duplicate or quarantine record.
7. **Report and review.** [Reporting](../internal/operations/report.go) exposes an exclusive end, metric version, as-of time, latest receipt and separate entry, completion, visit and pickup counts. Keep the 31-day window, time zone, measured denominators and truncation visible. Some counts join current routing rows. A private [export claim](../cmd/platform/export_store.go) commits with audit before delivery. Unlogged snapshots can disappear after a database crash. [Quality](../deploy/local/QualityFeedback.md) checks the completed chat and scorecard version. Reviewers have tenant-wide completed-chat access. Sharing feedback with the handling Agent excludes the transcript and calibration. Queue-specific reviewer grants and native recording access need separate verification.

The [O1 workspace reads](V2_IMPLEMENTATION_PLAN.md#o1-reporting-agent-history-and-live-supervision)
follow the existing portal and tenant gateway. Reporting reads projected events
and asks the [Routing metadata function](../internal/operations/history_grants.sql)
for the matching stage under row security. Live Supervision reads visible
queue work. The tenant Router verifies an agent's session and own pickup
history. No new service profile, worker or recovery store is involved.
The shared-database function depends on the current schema and role
boundaries. A move to separate stores requires a versioned replacement
for this read contract before cutover.

### Channel-specific boundaries

| Ingress | What the build does | Required recovery behavior |
|---|---|---|
| [Invited chat](../cmd/platform/chat.go) and [local SMS](../cmd/platform/sms.go) | Session or signed fixture checks precede channel storage. [Chat](../internal/chat/relay.go) and [SMS](../internal/sms/relay.go) relay pending work through `enqueueInteraction` to [Router.Enqueue](../internal/routing/store.go) and link the result. | Crash between enqueue and link, retry the stable scoped ID and prove one interaction. A stored message does not confirm outbound delivery. |
| [Mailbox, WhatsApp and Custom API](../cmd/platform/connectors.go) | Tenant Platform loads configured bindings and locked file state. Mail polling and signed deliveries feed channel-specific dispatch. Each cycle attempts up to 16 dispatches within 15 seconds. | Preserve account binding, inbox, conversation link, mailbox UID validity and cursor, outbound attempts and Agent tools. Reconcile an ambiguous send before retry. The [connector lab](../deploy/local/ConnectorLab.md) uses synthetic endpoints. |
| [Inbound voice](../internal/routing/voice.go) and [media](../internal/voice/media.go) | Answer enters connecting. A confirmed bridge establishes active handling. End intent and terminal observation differ. Wrap-up retains capacity. | Reconcile abandon, late bridge, transfer legs, recordings and monitoring authorization. Finalize voicemail before routing it. Distinguish interrupted calls from admission of new calls. |
| [Private callbacks](CALLBACK_C28_ACCEPTANCE.md) | Deferral preserves rank. A dispatch binds tenant, station, switch core, epoch, attempt and two leg IDs. One serial station has a warning at 60 and a hard limit of 63 reservations per switch boot. | Preserve due time, time zone, attempts and both terminal receipts. Do not redial or free a possibly occupied slot on timeout. Drain and verify an approved successor before rollover. |

### Intended ownership

The [product plan](V2_IMPLEMENTATION_PLAN.md#product-architecture) requires verified tenant and workload identity, versioned gRPC contracts for synchronous calls, outboxes and idempotent consumers for facts, and one table owner per domain. Keep operator, workspace, provider and telephony ingress separate. Bind provider accounts to configured tenants. Keep private media, directory, broker, database and switch controls off public ingress. The optional hosted subscriber service stays deferred. [SignalWire is offline only](DOCKER_SETUP_GUIDE.md#mandatory-voice-provider-restriction), including during recovery.

The intended production site spreads stateless endpoints across three independent failure domains. Keep one active database writer and a fenced recovery target. A switch or mailbox has one active effect owner. Additional capacity comes from independently owned switches or connector partitions. Existing calls stay on their switch during drain. An active-active site design would require a separate decision.

The next three migrations apply to local Docker and production together.

* **INV-4, INV-8 and SEC-13.** Process separation still shares trust and data. Task Initiator, Presence and Queue Position use `v2_routing`. Matching joins Identity users. [Diagnostics](../deploy/local/Insights.sql) read selected columns across schemas. Reporting joins History to Routing. Preserve runtime row-level security (RLS), then migrate shared reads to owner APIs or versioned projections, split credentials and revoke old grants. Require parity during mixed-version rollout before dropping a path.
* **INV-6 and INV-7.** The intended channel path is verified adapter → Task Initiator → pinned workflow or Router → effect owner. Current Admin receipts, digital relays and voice admission differ. Introduce one durable intake contract channel by channel, preserving original keys, receipt time, selected policy and deduplication across cutover. Keep workflow and routing decisions separate from provider execution.
* **ACD §8.7, §16 and DR-1.** The build reads SQL on every match pass and creates disposable Redis generations. The target calls for Redis-only candidate search and atomic admission, followed by durable revision and effect commitment before success. A future index needs a validated recovery watermark, occupancy checks, bounded cleanup of interrupted preparations and atomic publication. Retain the SQL commitment boundary throughout.

## Findings and owners

Priorities reflect potential loss of acknowledged work, unauthorized effects and disruption under growth. These are source-based risks unless a recorded failure is cited. The exit checks are future work.

| Priority and owner | Failure and consequence | Required change and exit check |
|---|---|---|
| **Critical · Platform, Data and Operations** | The edge, node, stores and local backups can share one outage. Pod replacement cannot recover a lost host. The [vault](../deploy/local/Vault.md) depends on the original Windows profile. | Build the [three-domain target](AI_PRODUCTION_DEPLOYMENT.md#4-build-the-production-topology) with a fenced PostgreSQL primary, two replicas, independent failover for Redis, replicated streams and consumers, and separate recovery storage and keys. Lose the largest domain, then restore a lost site in isolation against approved objectives. |
| **Critical · Telecom and Connectivity** | A directory lock, lease or `Recreate` strategy cannot stop a partitioned former owner from reaching a remote endpoint. [Launcher recovery failed](../deploy/local/FreeSwitch.md#december-25-launcher-recovery) with five terminal launchers and missing retirement evidence. | Preserve the existing identities and records. Requalify before enabling delivery. Separate connector writers from the tenant edge before horizontal expansion. Fence each switch, station and mailbox at the effect boundary. Resume a stale worker with provider connectivity to a test sink and prove zero duplicate sends, dials or bridges. |
| **Critical · Identity and domain owners** | Shared credentials and direct cross-domain SQL widen the impact of a grant or schema change. A restored session or deleted tenant can regain access if newer denials are missing. | Enforce dedicated roles, owner contracts and an independent deletion and revocation record. With two tenants reusing an ID, test runtime RLS, direct and delegated requests, live sessions, evidence and replay. Enforce SEC-29 (starting maximum 10 seconds) and prove zero disclosure or unauthorized effects. |
| **High · History and Data** | [Broker bootstrap](../cmd/events/main.go) enforces one replica, 64 MiB, `LimitsPolicy`, `DiscardNew`, no age expiry and no delete or purge. Consuming events does not release that retained space. The outbox can grow while the broker and SQL health probe passes. One outstanding acknowledgement and `Fetch(1)` serialize projection. | Alert on bytes remaining, oldest unpublished event, lag and quarantine. Migrate bootstrap and retention together with a tested replay window. Bound failed delivery and provide scoped dead-letter recovery (EVT-5). Fill the stream, lose an acknowledgement and drain under continuing load without missing or duplicating facts. |
| **High · Routing** | Each [router replica](../cmd/taskrouter/main.go) serially walks the same active tenants in pages of 128 with a two-second attempt budget. Slow tenants delay later tenants. The [tenant lock](../internal/routing/store.go) spans snapshot preparation and Redis selection. More replicas repeat work. | Measure sweep duration, skipped locks and oldest eligible wait. Partition discovery fairly by tenant if needed, retaining the shared capacity fence with manual Next. Test 127, 128 and 129 tenants with a slow first tenant, forced replacement and simultaneous accept and expiry. |
| **High · Gateway and Operations** | [Tenant health](../cmd/platform/main.go) pings its registered database pools serially within a shared one-second deadline. An exhausted reporting pool can remove a tenant endpoint serving unrelated flows. That check does not probe Redis. Hostnames and trusted origins are pinned to the lab. | Isolate heavy queries and readiness by traffic class. Configure and verify site trust, DNS, failover endpoints and ingress redundancy. Saturate reports, lose Redis and replace a gateway during reconnect. Measure sign-in, existing call control and new-offer behavior separately. |

## Capacity checks

Use the [site workload record](AI_PRODUCTION_DEPLOYMENT.md#1-choose-the-operation-and-identify-the-target) before selecting a tier. Record active tenants, agents, calls and starts per second, sockets, channel mix, burst length, provider quotas, report volume, data growth and retention. The [sizing examples](AI_PRODUCTION_DEPLOYMENT.md#3-plan-servers-and-capacity) are benchmark inputs. No hosted limit or availability percentage was established here.

| Constraint | Build limit and measurement |
|---|---|
| PostgreSQL | [Private pools](../deploy/local/core-services.md#before-rollout) allow two session and three domain connections per replica, except Preview with two session connections only. A compatible selection of all 16 profiles gives `16 × 5 + 2 = 82` across 17 pods. Pairing all nine eligible profiles gives `23 × 5 + 2 × 2 = 119` across 25. Add one per monitored pod. |
| Shared resources | One base tenant process opens nine pools with ceilings totaling `4 × 10 + 5 × 3 = 55`, even when Reporting is selected privately. The optional workspace listener occupies one routing pool slot. Add System, setup, each router (four plus a separate LISTEN), relay and projector (three each), other workers, rolling surge, draining pods and maintenance reserve. Compare these configured maxima with measured capacity for each role and surviving server. |
| Matching | [Limits](../internal/routing/candidates.go) include 1,000 live items plus [1,000 dormant callbacks](../internal/routing/callback.go) for a 2,000-task snapshot ceiling, 4,096 qualifying membership rows, 768 KiB encoded matcher input, 250 ms for preparation and 16 proposals per pass. Overflow can stop matching for the tenant. Test 4,096 and 4,097 rows independently of payload size. Preserve work, surface the limiting reason and protect quiet tenants. |
| Edge and reconnect | Relay capacity is 128 connections per listener. [Workspace transport](../deploy/local/core-services.md#workspace-update-transport) allows 32 upgrades per portal, 128 per gateway and four per tenant user per gateway. A private profile admits 16 concurrent requests per pod. Measure polling and new tickets during mass reconnect. Enforce tenant quotas across replicas. |
| History and jobs | Estimate seconds to full as `remaining bytes / net retained bytes per second` when growth is positive. Estimate catch-up seconds as `backlog / (completions per second − arrivals per second)` at sustained rates. If arrivals meet or exceed completions, the backlog cannot drain. Include [worker leases and retries](../deploy/local/core-services.md#admin-and-agent-verification) in the measurement. |
| Files and media | The [offline archive](../deploy/local/StateBackup.md) accepts up to 4,096 files, 32 MiB plaintext and 48 MiB encrypted. A larger claim can outgrow the backup tool. Track bytes, file count and restore time separately. Size switch capacity by concurrent legs, setup rate, codec, recording and bandwidth. Seven [echo calls](../deploy/local/VoiceU1.md#capacity-and-release-limits) do not establish seven bridged calls. |

**Expansion order (TOP-5 and TOP-6).** First instrument saturation, lag, errors and oldest work. Set warning and abort thresholds with owners, including the time to provision or drain. Next separate read-heavy profiles and the file writer, qualify catch-up and bounded queues, then scale stateless traffic across domains. Add independent effect partitions only after takeover tests pass. A new node or larger pod must pass the same readiness and ownership checks as a replica.

Require surviving throughput after loss of the largest domain to cover peak demand plus approved growth and recovery load. During scale-in stop admission, drain streams and requests, persist outstanding intent and fence ownership before reassignment. The private runtime allows 10 seconds for normal HTTP shutdown and two for supervised termination. Test forced removal at the limit. Never multiply shared quotas, reservations or dispatch authority during overlap.

## Recovery sequence

**DR-2 decision pending.** Before cutover, name an incident owner and recovery destination. Approve numeric recovery point objectives (RPO, tolerable loss of acknowledged writes) and recovery time objectives (RTO, time from interruption to a usable journey) per row below. For replica loss, store loss, logical corruption and site loss, identify the last recoverable acknowledgement and any earlier gaps. Measure detection, restore, reconciliation and backlog drain separately.

| Recovery owner and class | Protect and reconcile | Journey that stops the RTO clock |
|---|---|---|
| Identity and Security | Configuration, grants, audit, key versions and newer denials | A permitted login succeeds. Suspended tenants, revoked users and obsolete tickets fail. |
| Intake and Routing | Receipts, queue order, revisions, assignments, reservations, deadlines and outboxes | Replay returns the original receipt. An eligible Agent sees the correct offer with no duplicated slot. |
| Workflow and Callbacks | Pinned graph, variables, wrapped keys, cursor, due time, attempt and leg receipts | Resume a due wait once. An unknown attempt stays blocked for reconciliation. |
| Connectivity and Quality | File bindings, messages, cursors, objects, recording consent, versions, feedback and access audit | Reopen an authorized conversation and retained evidence. Deny removed evidence and duplicate sends. |
| History and Reporting | Source facts, broker generation, consumer position, delivery, quarantine and projections | Reconcile the report and log to the expected cohort and approved freshness watermark. |
| Telecom | Switch configuration, trust, journal, pending effects, station and media inventory | A new controlled call completes the required media checks. Account for every pre-existing leg separately. |

Follow [Appendix I.4](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md#i4-recovery-sequence) and the [site recovery procedure](AI_PRODUCTION_DEPLOYMENT.md#8-roll-back-or-recover).

1. **Fence both environments.** Record the interruption and cutover generation. Stop affected ingress, job claims, writes and egress. Prove the former owner cannot act through the database, switch, mailbox or provider. Keep restored workers stopped or demonstrably isolated. Private Task Initiator starts recovery for all active tenants before gateway cutover. Tenant Platform can start connector, SMS, chat and callback loops without a browser request.
2. **Restore from independent custody (DR-3).** Keep encrypted backups outside the primary failure domain and separate backup and restore privileges. Verify a protected manifest of release and schema versions, PostgreSQL base backup, timeline and write-ahead log position, event identities, stream generation and consumer checkpoints, file and object versions, checksums, configuration and key versions. Restore to fresh isolated targets. Verify decryptability, permissions and RLS as non-owner runtime roles. Missing keys or generations block affected access.
3. **Reapply deletions and revocations (DR-4).** Use an independently protected journal covering the oldest backup. Apply newer suspensions, erasures, retention and holds across owners, files, projections and dead letters before serving reads or replay. Invalidate restored sessions, tickets and authorization epochs where continuity is uncertain. Keep deleted tenants fenced against new writes.
4. **Reconcile by identity.** Compare receipt, outbox, delivery, broker and projection records per tenant and event. A restored delivery marker can hide an event lost from the stream. [Quarantine](../internal/history/schema.sql) keys only on stream sequence. Reusing a sequence after recreation can mask another failure. Test a reused sequence and a missing interior event despite matching totals. Require the correct stream generation and retain unresolved quarantine records. Replay projections with effects disabled.
5. **Recover work and effects (DR-1).** Validate enqueue order, tie-breakers, sequence floors, current revisions, occupancy, reservations, transfer links and both media legs. Rebuild hot state without emitting business events. Resolve overdue timers once through normal transitions. Reconcile unknown sends and dials by attempt ID. Hold unresolved effects for audited review. Classify lost calls and missing recordings explicitly.
6. **Reopen by cohort.** Verify the journeys above, compare loss and time to agreed objectives, then admit a controlled cohort while monitoring backlog and duplicate signals. Stop on any isolation failure, unaccounted effect, duplicate assignment or breached abort limit. Roll back images only against compatible state. Preserve newer commits and repeat fencing and reconciliation for failback.

## Evidence and release gates

The table separates prior evidence from open [acceptance drills](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md#i5-recovery-and-scale-acceptance). No row establishes hosted acceptance.

| Gate | Recorded result and remaining test |
|---|---|
| TOP-1 and TOP-4 · Security and Platform | [C9 isolated Linux checks](evidence/core-services-2026-12-25/linux-services.md) exercised 16 private profiles, mutual TLS, grants, denied operations and process replacement. Qualify site ingress, credential rotation and dependency-specific readiness. Through UI and direct requests, allow safe removals, reject broken references and repeat with concurrent writes and unavailable dependencies. |
| TOP-2 and TOP-3 · Each service owner | Complete the [contract catalogue](V2_IMPLEMENTATION_PLAN.md#core-service-follow-up) per deployable with migration and runtime roles, purge and restore steps, retry budgets, ownership and drain limits. Test mixed-version rollback and prove the former owner cannot act after takeover even when it retains network access. |
| DR-1 and DR-5 · Routing | [C10](evidence/core-services-2026-12-25/channel-capacity.md) covers shared channel capacity in isolation. [Local matching](../deploy/local/README.md#redis-offer-selection) includes Redis loss. Crash before and after commit, publish, provider response and acknowledgement. Verify one durable result and unchanged ordering for unaffected eligible work across transfers, offers, active work and wrap-up. |
| DR-2, DR-3, DR-4 and DR-7 · Operations | The [local point-in-time recovery drill](../deploy/local/RecoveryNext.md#measured-results) admitted 500 interactions in one warm run. Recovery took 3,965 ms from deliberate isolation to signed-in checks, excluding detection. One later acknowledgement was deliberately excluded. Broker acknowledgements were simulated. [Paired SQL and file recovery](../deploy/local/StateRelease.md) and [two protected generations](../deploy/local/Vault.md) used isolated restores. Prove independent key recovery after rotation and later deletions beyond the fixed fixture. Confirm a missing object or truncated stream blocks affected access until restored and reconciled. |
| DR-6 and DR-8 · Telecom and Connectivity | [C28](CALLBACK_C28_ACCEPTANCE.md) recorded installed database changes with dispatch sealed. [C15–C17](evidence/core-services-2026-12-26/stations.md) exercised station control with a synthetic switch. [Launcher recovery](../deploy/local/FreeSwitch.md#december-25-launcher-recovery) remains blocked in the latest record. Require [switch qualification](../deploy/local/TelephonyRouting.md#switch-release-gates), store partitions, old-owner exclusion, duplicate-free callbacks and messages, and separate active-call and new-call outcomes. |
| TOP-5 and DR-9 · Each service owner | [C9](evidence/core-services-2026-12-25/linux-services.md) tested selected process restarts. Kill an instance, a node and all application replicas during load with durable stores intact. Require zero acknowledged work lost, stranded work or duplicate effects and recovery within approved targets. |
| TOP-5 and DR-10 · Workspace and channel owners | [Workspace checks](evidence/core-services-2026-12-25/workspaces.md) cover local reconnect behavior. Interrupt clients, services, stores, broker and provider substitutes independently. Reconnect valid, expired and revoked sessions together. Verify bounded retries with jitter, accessible stale and recovery states, scope refresh and refusal of outdated commands. |
| TOP-6 and DR-11 · Platform and performance QA | [Export tests](evidence/core-services-2026-12-25/report-exports.md) cover two instances. Under mixed traffic, add, resize, drain and forcibly remove capacity while a noisy tenant, exports, replay and reconnect compete. Compare per-tenant p95/p99 route-to-offer, offer-to-connect and API latency, throughput, rejections, oldest wait, lag, drain time and connection headroom with preapproved thresholds. |

Attach the revision, topology, workload, owners, thresholds, before and after capacity, observed loss and elapsed times to the [release record](AI_PRODUCTION_DEPLOYMENT.md#9-return-an-evidence-based-decision). Use opaque correlation IDs and reason codes. Exclude content and credentials. Repeat affected drills after changes to ownership, deployment, keys, persistence or event semantics.

### Review record

On 26 December 2026 the independent review approved the documentation proposal v1, iteration 1, at **88/100**. Security scored 22/25, scalability 17/20, architecture 23/25, user experience 12/15 and functionality 14/15. The approach ties a phased migration to source and measurable checks. Maintaining the map requires updates when commands, profile selection or ownership change. The score does not rate production readiness or resolve the runtime findings.

**Verification of this audit.** Lead and QA review checked the service map, handler paths, broker filter and evidence boundaries. Offline rendering reproduced the 16 profiles, nine eligible pairs and both pool calculations. All 39 checks passed with Node 24.19.0 after rerunning with child processes available. Run from the repository root in PowerShell.

```powershell
node --test --test-isolation=none deploy/local/CoreServices.test.cjs deploy/local/ServiceHealth.test.cjs deploy/local/StandaloneConnectors.test.cjs deploy/local/RecoveryEvidence.test.cjs deploy/local/JointRecovery.test.cjs deploy/local/StationLauncher.test.cjs deploy/local/FreeSwitchTopology.test.cjs
```

These checks exercise manifests, evidence validation, recovery package selection and station safeguards. This documentation change ran no Go build, Docker deployment, installed acceptance, load test or live failover.
