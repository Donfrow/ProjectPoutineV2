# ProjectPoutine V2 implementation plan

**Proposal 1.0 · Iteration 1 · November 30, 2026**  
Scope covers the isolated local foundation and a staged implementation of the hosted contact center. The first runtime deliverable is Kubernetes with PostgreSQL, Redis, and NATS JetStream. The first product deliverable is a signed-in Agent completing a routed synthetic interaction in one of two provisioned tenants.

## Build document review

Use the [system overview](SYSTEM_OVERVIEW.md), [build specification](SYSTEM_BUILD_SPEC.md) and its appendices as the behavior baseline. Read the [AI build guide](AI_BUILD_GUIDE.md) for dependency order and evidence, the [Docker guide](DOCKER_SETUP_GUIDE.md) for provider safety and bootstrap controls, and [Appendix I](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md) for recovery and deployment. The [architecture assessment](ARCHITECTURE_ASSESSMENT.md), [audit](AUDIT_REPORT.md) and [coverage index](SOURCE_COVERAGE.md) supply failure cases and a contract inventory. The [workspace READMEs](Workspaces/) supply role capabilities and vocabulary. Decisions below use V2 product requirements and operational needs. The V1 checkout was unnecessary for this review.

| Document issue | V2 decision |
| --- | --- |
| Compose is the documented first deployment | Use a dedicated k3d/K3s cluster on Docker Desktop as the canonical V2 local runtime to satisfy the Kubernetes request. Carry over dependency readiness, data isolation and restart checks. Keep any later Compose harness disposable and isolated. |
| The workspace inventory includes a Tenant Portal | Ship six role workspaces and a tenant sign-in and launcher surface. The portal requests a short-lived, single-use handoff with an explicit tenant, workspace and audience. Platform operators use a separate sign-in, API and origin. |
| Examples mention hosted or PSTN voice | The mandatory provider rule governs every environment. Use self-hosted FreeSWITCH locally, synthetic extensions and DIDs, and offline hosted-contract fixtures. SignalWire registration and traffic remain outside the plan. Any production trunk must use a separately authorized provider and pass staging. |
| Earlier deployments and audit scores appear in the READMEs | Treat them as historical evidence. Verify browser flows, state transitions and outage behavior in V2 before claiming coverage. |
| Several product and operational values lack approval | Use synthetic local data and the defaults in the build guide. Record and approve cloud provider, region and residency, workload and recovery objectives, retention, recording consent, and provider staging before external traffic. |

## Local runtime and isolation

- Pin k3d, K3s and dependency images. Use a unique cluster name, project-owned kubeconfig, private Docker network and V2-owned Kubernetes storage. Explicitly select the Docker Desktop Linux endpoint and V2 kubeconfig for each operation. Kubernetes API binds to loopback. Leave Docker Desktop Kubernetes and the user's default kubeconfig and context settings alone. Docker Desktop and the physical workstation provide the host substrate.
- No V1 database, credentials, images for application code, container network, nodes, namespace, registry, mounts, volumes, DNS, SIP configuration or other running service is a V2 dependency. Capture before/after V1 container IDs, configuration fingerprints, network membership and volume identities, excluding expected volatile runtime fields. Check collisions even when existing containers are stopped. Keep test and restore state disposable and separate from the main lab.
- Run private PostgreSQL 16, Redis, and JetStream, each with a distinct persistent claim, resource requests/limits, readiness probes and fresh credentials. PostgreSQL uses service-specific migrator and runtime roles; the runtime role is a non-owner with `NOSUPERUSER NOBYPASSRLS`. Use `FORCE ROW LEVEL SECURITY` and transaction-local tenant context. Never print credentials in bootstrap output. Use TLS and distinct ingress when app traffic arrives. Add object storage with evidence access and retention at the media stage.
- Apply default-deny ingress and egress to workload namespaces, allowing only declared flows. Check blocked and allowed traffic from representative workloads. Scope Kubernetes credentials and storage to V2. Before voice starts, verify provenance of the FreeSWITCH artifact and module set, deny provider traffic from both media workloads and customer test clients, and prove enforcement with a controlled canary. Use dedicated V2 port mappings for HTTPS/WSS and bounded SIP/RTP when media is introduced. [k3d configuration](https://k3d.io/stable/usage/configfile/) · [Kubernetes NetworkPolicy](https://kubernetes.io/docs/concepts/services-networking/network-policies/)

## Product architecture

| Boundary | Ownership and behavior |
| --- | --- |
| Operator and tenant identity | Operator provisioning, entitlement and limits use a distinct origin, issuer/audience and MFA. Tenant identity is derived from current verified credentials, with host binding and workspace-specific grants. Enforce tenant, permission, assignment and tag scope at each service and PostgreSQL tenancy at storage. Include direct RPC, WebSocket tickets, evidence playback and exports. Verify lifecycle and revocation within SEC-29 across all paths. |
| Intake and routing | All ingress goes through TaskInitiator. Preserve stable delivery, conversation, interaction, leg, reservation, and external attempt identifiers at their respective boundaries. Intake commits a durable receipt and outbox before acknowledgment. Redis indexes keep candidate scans Redis-only, skipping ineligible heads, applying priority/aging and selecting eligible agents by longest idle with a stable tie break. Atomic prepare fences queue, task and total agent capacity. PostgreSQL commits the reservation, capacity revision, routing journal and outbox together before reporting success or issuing effects. Project the committed revision back to Redis. Quarantine inconsistent revisions and use a bounded reconciler to resolve interrupted prepares. Suspend matching for an affected tenant until a validated generation can be rebuilt. |
| Events and workflow | Go services and versioned gRPC/Protobuf contracts serve synchronous reads and commands. REST and ticketed WSS serve browsers. JetStream carries versioned events from durable outboxes and consumers deduplicate using transactional inboxes. Persist workflow version, cursor, retry budget and original deadlines before executing steps. Keep scheduled callback, resume and post-interaction effects fenced with per-attempt identifiers. Store UTC instants and preserve IANA zones and DST semantics. |
| Digital and voice edges | Adapters authenticate each delivery and bind verified account and destination to a current tenant/connector configuration. Replay matching duplicates, quarantine conflicting duplicates, and reconcile sends with unknown outcomes before retrying. Voice Gateway owns call/leg correlation and effect intent, FreeSWITCH owns live media truth, and Router owns work admission. Reconcile abandon and late answer before bridge, retain effect ownership on recovery, finalize recording before voicemail intake, and distinguish agent-first queue callbacks from recipient-first voicemail returns. |
| Evidence, live state and history | Presence reconnects using a scoped snapshot and revision. Reporting and Interaction Log materialize facts from the initial routing events, keeping interaction, queue-visit and handling-leg grains. Quality owns scorecards, evaluations and disputes and requests authorized evidence from the relevant owner. Preserve immutable scorecard versions, fresh evidence grants, access audit and retention/purge lineage. |

## Workspace experience

Use React and TypeScript with shared components and separate operator and tenant entry points. Establish an editable design token set for typography, spacing, density, color and focus. Use visible tenant and role, labeled status and freshness, accessible forms, deep-linked filters, and predictable keyboard paths. Cover loading, empty, denied, disconnected, stale, retrying and conflict states. Target WCAG 2.2 AA with keyboard, screen-reader, zoom and narrow-screen walkthroughs. Provide an accessible alternative to drag-and-drop and keep focused content visible beside pinned action bars. [WCAG 2.2](https://www.w3.org/TR/WCAG22/)

| Workspace | Layout and critical journey |
| --- | --- |
| System Admin | Tenant directory and detail panels, with a resumable provisioning wizard for tenant, first admin, entitlements and local telephony settings. Show provisioning checkpoints, retries, applied revision and audit. A tenant session can never enter the operator application or APIs. |
| Admin | Searchable navigation for People and Access, Routing and Workflows, Channels, Defaults, and Audit. Make effective settings and inheritance visible. Provide a workflow canvas and keyboard-accessible step editor, with draft, validation, simulation, impact preview, publish and rollback via a new revision. Preserve drafts on concurrent edits. |
| Agent | Offers and active work on the left, conversation/composer or call content in the center, customer context and notes on demand. Keep call controls and availability visible, distinguish occupied capacity and availability, use server offer deadlines and separate accept, ring and bridged states. Show reconnect, uncertain send, wrap-up and own history. |
| Supervisor | Live operations board with waiting, offered, active and deferred work, oldest wait, capacity and freshness. Drill into queue or agent without losing filters. Suspend interventions on stale state, scope monitoring to allowed queue and agent, and audit reason and revision for actions. Separate listen, coach and barge permissions. |
| Quality | Searchable worklist and split evidence/scorecard review with persistent draft and submit actions. Segment-bound playback, transcript and annotations. Cover assignment, scoring, sharing, disputes, coaching and calibration with appropriate permissions. Verify concurrent sampling and stale drafts. |
| Reporting | Queue Stats, Agent Stats, Interactions and All Interactions with bounded date/timezone filters, freshness, metric definitions, scoped drilldown and audited exports. Entered and completed cohorts are distinct. Calculate average queue wait over eligible accepted visits with measured durations. Calculate AHT from measured talk, hold and wrap, with elapsed handling labeled separately. Show effective SLA policy and eligible denominator. |

## Delivery milestones

| Milestone | Owner and dependencies | Exit evidence |
| --- | --- | --- |
| F0 · Local foundation | Platform and independent QA. Official pinned artifacts, Docker API access and unused loopback bindings. | V2 node Ready, stateful dependencies healthy, V2-only labels and resources, blocked canary and allowed traffic, authenticated Postgres/Redis/JetStream, persistence across pod restart, V1 baseline comparison. Deliver the bootstrap, manifest and evidence. |
| F1 · First signed-in slice | Identity, Operator, Router, Admin and Agent, after F0. Build auth, contracts, observability, permission/catalog, reference and purge tripwires in parallel with design tokens. | Provision two synthetic tenants, enforce tenant/role boundaries across actual runtime identities, route a canonical synthetic intake through offer, accept, wrap and completion, and recover the same IDs after a process restart. |
| F2 · Digital and history | Connectivity and Reporting, after F1 intake and event contracts. Web chat first, then local SMS and IMAP/SMTP fixtures. | Two browsers exchange messages; simultaneous first sends produce one interaction. Simulate duplicate/conflicting delivery, opt-out, cursor reset, spoofed threading and lost outbound acknowledgment. Reporting reproduces the resulting event history. |
| F3 · Workflow and voice | Workflow and Telecom, after F1 contracts; coordinate media/recording with Quality. | Run version-pinned flows with schedules, timed resume and callbacks. Route a synthetic call through local IVR, queue, accept, phone answer, real two-way media and wrap. Exercise caller abandon, late bridge, voicemail finalization, restart reconciliation and scoped recording access. |
| F4 · Governance and role completion | UX, tenant workspace specialists and service owners, after relevant F1–F3 contracts. | Complete permission, limits, referential, settings, layouts and tenant purge suites. All six workspaces pass role-scoped browser journeys, including supervisor stream revocation, quality playback/appeals and reporting replay, transfer, abandonment and DST denominators. |
| F5 · Extended features | Connectivity, Workflow and Governance, after F2–F4. | Add WhatsApp and Custom API, Data Tables/Access Rules, guarded web requests, contacts, reporting variables, protected DTMF, agent tools and post-interaction features per E–H. Telegram and X remain reserved pending explicit scope. |
| F6 · Hosted qualification | Platform, Telecom, Security, QA and product owner. | Staging provider acceptance, negotiated numeric capacity and recovery objectives, measured noisy-tenant load and failover, secured backups and restoration into an isolated environment, and separately approved customer rollout. |

## Verification and hosted release

- QA records configuration, requirement IDs, evidence, environment, owner and result per gate. F0 records cluster and volume fingerprints, runtime image digests, private service exposure, database RLS under a non-owner role, authenticated Redis write/read, acknowledged JetStream publish/durable consume, a negative traffic test with a positive control, and retained data on V2 pod recreation. F1 onward adds browser authorization, server enforcement and duplicate/concurrency/restart scenarios through normal entry points. Re-run tests on authorization, storage, provider or deploy changes.
- Deploy the same logical components through versioned overlays to managed multi-zone Kubernetes, private PostgreSQL with point-in-time recovery, replicated JetStream and encrypted object storage. Use workload identity, managed secrets/keys, verified network enforcement and distinct operator/workspace/digital/telephony ingress. Give media a dedicated UDP-capable edge with fixed addressing, controlled NAT and reconciled ownership. Test service draining, websocket reconnect, callback and effect ownership before permitting failover.
- Set approved throughput and latency objectives for tenant counts, concurrency, voice calls, socket fan-out, channel bursts, queue depth, exports and reconnect storms. Define per-data-class RPO and RTO, evidence residency and retention, backup custody and restoration order. Measure time from failure through reconciliation and backlog recovery. Measure active-call survival separately from new-call admission. Local results qualify only the tested paths and topology.

## Independent review record

**Approved for the isolated local foundation and staged implementation planning. Proposal 1.0, iteration 1, scored 86/100.**

| Dimension | Score | Rationale |
| --- | --- | --- |
| Security | 22/25 | Separate operator identity, tenant checks and database enforcement. Close the target ownership and egress checks with runtime evidence. |
| Scalability | 15/20 | Redis-only candidate scans, bounded reconciliation and a noisy-tenant test plan. Set numeric concurrency, queue, fairness and latency budgets before qualifying product and hosted milestones. |
| Architecture | 22/25 | Clear state ownership and durable intent. Verify concurrent prepare/expiry/commit, stale external-effect ownership and restore cutover sequencing. |
| User experience | 14/15 | Six role-specific layouts with accessibility and recovery states. Interactive design and usability validation belong in delivery. |
| Functionality | 13/15 | Staged voice, digital, governance, quality and history cover the documented requirements. Provider compatibility and selected quality, SLA and retention policies require decisions and evidence. |

The reviewer favored separate operator trust, early tenant isolation and real local media acceptance. The lab shares Docker Desktop's administrator and physical failure domain. The routing commit and external-effect fencing protocols add implementation and verification work.

| Milestone | Review conditions |
| --- | --- |
| F0 | Enforce explicit engine, cluster and resource ownership. Compare non-V2 metadata, prove loopback and private access, use positive/negative egress checks, and report persistence for the tested replacement scenario. |
| F1 | Race prepare expiry against durable commit and Redis-generation cutover. One offer may consume the relevant capacity when two queues compete. Reconcile a committed reservation without repeating its effect. Check direct-to-agent separately from normal queue matching. New work originates at TaskInitiator. Adapters retain their lifecycle events. |
| F3 | Before launching clients, reject unsafe workloads, switch modules, gateway XML, browser bundles and configuration, and fixture targets. Apply egress controls to host-side clients as well as media workloads. Confirm old owners cannot issue an effect after takeover and unknown sends or dials remain pending. |
| F4 | Resolve Quality calibration details, the SLA treatment of short abandons, and local retention defaults. |
| F6 | Approve numeric workload and recovery objectives and the provider staging path. During isolated PITR, disable external effects, reconcile outbox and JetStream positions, object and key versions, and revoked/deleted state. Confirm former-site effect fencing before reopening traffic. |

Implementation evidence for the Docker foundation is tracked in the [local runtime notes](../deploy/local/README.md).

## Workflow catalog continuation

**Proposal 1.1 · Iteration 1 · 88/100.** The independent reviewer approved the private workflow catalog, structural validator and synthetic preview. Security 23/25, scalability 17/20, architecture 23/25, user experience 12/15, functionality 13/15.

The increment brings the [Appendix C step catalog](SYSTEM_BUILD_SPEC_APPENDIX_C_WORKFLOW_CATALOGUES.md#c2-step-catalogue) forward for use by the future Admin workflow palette and server validation. It covers 24 graph nodes and five basic in-queue treatment steps, their channel/role availability, structural exits and explicit loop-backs. [Appendix G WEB-9](SYSTEM_BUILD_SPEC_APPENDIX_G_CAPABILITIES_WORKFLOW_DATA.md) supplies the tighter Web Request role restriction. A request supplies a graph revision and can require the exact snapshot digest for preview.

Preview runs Initiator, boolean Condition, literal Set Variable and Disconnect against synthetic inputs. Other nodes stop preview at the visited node with `runtime_required`. The catalog separates workflow placement from preview support. The service runs within V2 with private Kubernetes access, deny-all pod networking and no data-store or provider credentials.

Use the subsequent F1 and F3 work for tenant authorization, persisted publish/revisions, the accessible Admin editor, typed configuration/reference validation, the complete expression language, durable park/resume, the basic-treatment compiler, and live channel, schedule, data and transfer handlers. A workflow is ready for publication once its full configuration, references, permissions and dependencies pass those gates. See the [workflow API and verification instructions](../deploy/local/README.md#workflow-catalog-and-preview).

## First signed-in interaction

**Proposal 1.2 · Iteration 1 · 89/100.** The independent review approved the local synthetic System Admin, tenant Admin and Agent journey. Security 23/25, scalability 16/20, architecture 24/25, user experience 13/15, functionality 13/15.

System Admin has its own HTTPS hostname, listener, token and database role. Tenant sign-in uses revocable opaque sessions stored by hash, hostname-bound cookies and exact Host and Origin checks. The authenticated session establishes transaction-local tenant scope. Separate PostgreSQL roles and forced row-level security scope identity and routing records. Operator provisioning atomically creates the tenant and first Admin and fences retries against the original request.

Tenant Admin creates an Agent, queue and membership and submits a synthetic interaction. The Agent sets availability, requests an offer, accepts it, wraps it up and completes it. The local router serializes admission per tenant, matches eligible work by enqueue time and longest-idle agent, fences offer expiry and revisions at the database, and stores lifecycle events in the same transaction as each transition. This establishes durable intent and replay identity for later JetStream publication. The local PostgreSQL-only matcher is the approved lab exception to the Redis candidate-scan design.

Expand the next increment to the Redis candidate and recovery path, delivery and consumer replay from the outbox, and signed-in Workflow publishing when their dependencies are ready. Continue F2–F6 for real digital intake, local FreeSWITCH, Supervisor, Quality and Reporting journeys, extended channels, and hosted release qualification. [Local platform access and evidence](../deploy/local/README.md#signed-in-platform).

## Durable routing history

**Proposal 1.3 · Iteration 1 · 90/100.** The independent review approved the local routing relay, history projection and Admin History. Security 23/25, scalability 17/20, architecture 24/25, user experience 13/15, functionality 13/15.

The relay uses its own broker identity and a least-privilege PostgreSQL login. It visits bounded pages of tenants, takes a tenant delivery fence, and sends the earliest undelivered revision of an interaction. Each publish uses the outbox UUID and is recorded as delivered after JetStream confirms it. The projector validates the subject and event identity, commits an immutable history row or a quarantine outcome, and then acknowledges the delivery. The history projection uses both the event UUID and the interaction revision as deduplication keys. The signed-in Admin sees a bounded list with source timestamps, interaction IDs and event kinds. Customer text stays in the owning service.

The V2 broker retains the existing PVC and foundation login. The dedicated file stream rejects new events at its lab storage cap, leaving source outbox events available for retry. An invalid source row can hold back delivery within its tenant. Projection, stream retention, relay throughput and operator remediation for stalled delivery need separate release tests. [Local history setup and verification](../deploy/local/README.md#routing-history).

## Signed-in workflow authoring

**Proposal 1.4 · Iteration 1 · 91/100.** The independent review approved local draft editing, preview and synthetic publication in the tenant Admin workspace. Security 24/25, scalability 17/20, architecture 24/25, user experience 13/15, functionality 13/15.

The Admin catalog supports the existing voice, digital and workflow-role contexts. Each save appends a server-assigned immutable snapshot, with exact bytes and a SHA-256 digest. Saves fence the expected draft head. Publication fences both draft and active heads, validates every path in the stored graph, and records the resulting transition. Replaying a published revision returns its original publication record and the current active head.

Local publication supports standard workflows using Initiator, Condition, Set Variable and Disconnect. The synthetic publication checks all branches, rejects cycles and bounds path length. Browser editing uses a keyboard-accessible JSON form and a read-only revision view. Campaign bindings and provider execution retain their separate release gates. [Local workflow authoring](../deploy/local/README.md#workflow-authoring).

## Local browser chat

**Proposal 1.5 · Iteration 1 · 91/100.** The independent review approved an invitation-gated visitor exchange through the local V2 router. Security 24/25, scalability 17/20, architecture 24/25, user experience 13/15, functionality 13/15.

A tenant Admin issues a short-lived, single-use invitation bound to a queue. Its redemption persists the first visitor message and the pending thread together. An exact retry can recover the same thread with the original visitor proof. The intake worker uses a reserved key derived from the thread and reconciles the resulting interaction on retry. The router receives a generic Web chat subject. The tenant chat store keeps message content under its own scoped database identity.

The local tenant HTTPS service exposes separate visitor and staff endpoints and cookies. The Agent sees a transcript only for their current active assignment. Replies recheck the assignment under the routing lock before committing. The visitor and Agent use bounded polling. Public widgets, provider integrations, live presence updates and hosted ingress have separate release gates. [Local chat setup and verification](../deploy/local/README.md#local-browser-chat).

## Supervisor and Reporting workspaces

**Proposal 1.6 · Iteration 1 · 90/100.** The independent review approved local read-only Supervisor and Reporting. Security 24/25, scalability 16/20, architecture 23/25, user experience 14/15, functionality 13/15.

Tenant Admin provisions each role and replaces Supervisor queue grants atomically. The Supervisor board polls a bounded queue and member snapshot. It shows counts, oldest pending wait and coarse availability for granted queues. Empty grants return an empty board.

Reporting uses a bounded half-open UTC window. Entered and completed counts have separate cohorts. Queue wait, elapsed handling and wrap-up use independent measured samples within the completed cohort, including lifecycle events before the reporting window. Missing stages do not contribute to the corresponding duration. The received-event watermark shows observed projection progress. Live interventions, recording access, rollups and exports have separate delivery gates. [Local Supervisor and Reporting](../deploy/local/README.md#supervisor-and-reporting).

## Quality workspace

**Proposal 1.7 · Iteration 1 · 92/100.** The independent review approved local Quality over completed web chats. Security 24/25, scalability 17/20, architecture 24/25, user experience 14/15, functionality 13/15.

Quality is a separate role. An evidence read checks the completed chat link and commits a content-free access audit before returning the transcript. Scorecard edits append immutable weighted Yes/No versions. Each evaluation pins an interaction and scorecard version, records exact earned and possible points, and resolves a repeated identical submission idempotently. Voice evidence, calibration and appeals remain separate requirements. [Local Quality workflow](../deploy/local/README.md#quality).

## Redis-backed offer selection

**Proposal 1.8 · Iteration 1 · 90/100.** The independent review approved local Redis candidate selection. Security 23/25, scalability 17/20, architecture 24/25, user experience 13/15, functionality 13/15.

For new offers, the router reads a bounded canonical PostgreSQL snapshot under the tenant lock. Redis selects candidates in FIFO and longest-idle order and records a short-lived preparation. The requester rebuilds the input each time and never resumes an earlier preparation. PostgreSQL rechecks the selected work and agent capacity and commits reservations and outbox records together. New matching pauses if Redis is unavailable. Issued offers and active work continue through PostgreSQL. The per-request rebuild and SQL lock remain local design limits. [Local offer selection](../deploy/local/README.md#redis-offer-selection).

## Private voice switch foundation

**Proposal 1.9 · Iteration 1 · 90/100.** The independent review approved a private FreeSWITCH foundation. Security 24/25, scalability 17/20, architecture 24/25, user experience 12/15, functionality 13/15.

The build pins public FreeSWITCH, Sofia-SIP and SpanDSP source commits and checks archive digests. Compilation runs with networking disabled after source and Debian package acquisition. The local switch uses a fresh configuration and a six-module allowlist for the local dial plan, Sofia SIP and authenticated ESL. SIP, RTP and ESL use loopback inside the pod. Network policies deny incoming and outgoing pod traffic. Browser voice, routing and real media flows retain separate release gates. [Private voice foundation](../deploy/local/README.md#private-voice-foundation).

## Published local workflow runs

**Proposal 2.0 · Iteration 1 · 92/100.** The independent review approved durable local execution of published synthetic workflows.

Tenant Admin can run the active published revision from the workflow detail. The request pins the revision and uses a tenant-scoped UUID. The server records the original revision digest and a bounded trace of visited nodes and exits. Exact retries by the originating Admin return the same outcome after republishing. A new request for an older active revision returns a conflict. PostgreSQL stores a keyed comparison fingerprint and the trace. Run variables are used in memory and discarded after execution. Scheduled resume, channel bindings, and external effects have separate delivery gates. [Published local workflow runs](../deploy/local/README.md#published-local-workflow-runs).

## Whole-number workflow steps

**Proposal 2.1 · Iteration 1 · 91/100.** The independent review approved signed whole-number counters and comparisons in the synthetic Workflow runtime. Security 24/25, scalability 18/20, architecture 24/25, user experience 12/15, functionality 13/15.

Set Variable adds increment and decrement with a quoted nonnegative decimal amount. An unset counter starts at zero. Condition accepts an ordinary variable name, one comparison operator and a signed 64-bit integer. Branches keep their existing order. Wrong runtime types and counter overflow use the existing technical error path. The editor and synthetic input forms preserve the original numeric text through requests. Legacy saved graphs and digests stay intact. [Whole-number workflow examples](../deploy/local/README.md#whole-number-workflow-examples).

## Loopback SIP and media verification

**Proposal 2.2 · Iteration 1 · 90/100.** The independent review approved two synthetic call and media checks inside the existing switch pod. Security 24/25, scalability 17/20, architecture 24/25, user experience 12/15, functionality 13/15.

The verification uses the existing extension 7001 and validates the SIP dialog, the loopback SDP address and the negotiated RTP port. It checks that the switch returns distinct PCMU sample payloads, confirms termination, and checks the switch's channel count and private network boundary. The fixture uses a temporary executable in the switch pod. Browser media, two-party bridging, queue admission and trunk interoperability have separate gates. [Loopback media verification](../deploy/local/README.md#loopback-sip-media-check).

## Local inbound SMS fixture

**Proposal 2.3 · Iteration 1 · 92/100.** The independent review approved local synthetic inbound SMS. Security 24/25, scalability 17/20, architecture 24/25, user experience 14/15, functionality 13/15.

Tenant Admin binds a synthetic account and destination to an owned queue. A signed fixture request authenticates the binding, timestamp and exact body before admission. The receipt records intake intent in the same transaction. Exact delivery retries resolve to the original receipt. A conflicting retry produces a content-free quarantine record. The worker links one Router interaction to the receipt under a reserved ID. The assigned Agent can read the inbound text while the interaction is active. Conversation continuity, replies and external delivery have separate release gates. [Local SMS setup and verification](../deploy/local/README.md#local-inbound-sms).

## Weekly availability in workflows

**Proposal 2.4 · Iteration 1 · 92/100.** The independent review approved the weekly Schedule node for synthetic execution. Security 24/25, scalability 18/20, architecture 24/25, user experience 13/15, functionality 13/15.

An inline weekly Schedule reads an explicit timestamp with a UTC offset. It evaluates the instant in the configured IANA time zone and follows the Open or Closed branch when connected. Otherwise handles missing availability branches. Invalid input follows the evaluation error path. Schedule rules live in the immutable workflow revision, and the local scratch images supply their own time-zone data. Exact replay returns the already recorded outcome. Fresh evaluations use the deployed image’s time-zone database. Schedule profiles, temporary overrides, holidays, closing-time predictions, and live routing retain separate delivery gates. [Weekly Schedule configuration](../deploy/local/README.md#weekly-schedule-in-workflows).

## Local SMS replies

**Proposal 2.5 · Iteration 1 · 93/100.** The independent review approved outbound replies to a private V2 test mailbox. Security 24/25, scalability 18/20, architecture 24/25, user experience 14/15, functionality 13/15.

An Admin chooses whether a fixture binding allows replies when creating it. While a permitted inbound interaction is active, the assigned Agent can queue a reply tied to its assignment revision. The worker derives the reversed addresses from the original receipt and checks assignment and suppression before creating one mailbox record. A signed STOP control records suppression before acknowledgement. After a restart, a committed mailbox record confirms the same effect and prevents another send. A regular inbound message containing the word STOP still follows the message path. Carrier delivery, standalone compose, and conversation continuity have separate release gates. [Local SMS reply verification](../deploy/local/README.md#local-sms-replies).

## Optional Agent wrap-up dispositions

**Proposal 2.6 · Iteration 1 · 93/100.** The independent review approved tenant disposition codes and their recording at completion. Security 24/25, scalability 18/20, architecture 24/25, user experience 14/15, functionality 13/15.

Tenant Admin creates codes and labels in an append-only catalog. The assigned Agent can choose one at wrap-up or complete without a code. The Router checks the current assignment, interaction revision and tenant catalog in the completion transaction. It records the optional code and label with completion, releases capacity and writes the existing completion event. A request UUID lets the same Agent replay the exact completion without writing another event. Admin Interactions shows the saved result. Disposition groups, retirement, queue and workflow selection rules, and event enrichment retain separate gates. [Local disposition use and verification](../deploy/local/README.md#agent-wrap-up-dispositions).

## Queue disposition groups

**Proposal 2.7 · Iteration 1 · 93/100.** The independent review approved tenant groups and queue-scoped selection. Security 24/25, scalability 18/20, architecture 24/25, user experience 14/15, functionality 13/15.

Tenant Admin creates named groups from existing codes and replaces the group assignments on a queue. The replacement compares the current unordered set with the Admin’s saved view. Set equality permits a write if an intervening edit returned the queue to that same set. A queue with groups offers the union of their codes. A queue with no groups offers the full tenant catalog. The Router uses the same rule for the picker and for a new completion. An exact retry confirms the existing completion and leaves its saved choice intact after a policy change. Group lifecycle, direct queue codes, and workflow or default overrides retain separate gates. [Queue group configuration](../deploy/local/README.md#queue-disposition-groups).

## Visitor leaves the chat queue

**Proposal 2.8 · Iteration 1 · 92/100.** The independent review approved explicit visitor abandonment before Agent acceptance. Security 24/25, scalability 17/20, architecture 24/25, user experience 14/15, functionality 13/15.

Visitor leave and Agent acceptance use the same tenant routing lock. The leave transaction verifies the visitor proof, finds the canonical Router interaction even if its chat link is missing, closes pending or offered work, and writes one content-free abandonment event. Any outstanding offer frees the Agent’s capacity. For a chat left before Router admission, the transaction closes the thread and a database guard prevents delayed intake. The event workers accept the new kind before the workspace can produce it. Admin History and Reporting expose the admitted abandonment. Browser tab close, inactivity, post-accept hangup, and voice abandonment retain separate delivery gates. [Local chat abandonment](../deploy/local/README.md#leaving-the-chat-queue).

## Visitor ends an active chat

**Proposal 2.9 · Iteration 1 · 93/100.** The independent review approved visitor-initiated closure of an accepted local chat. Security 24/25, scalability 18/20, architecture 24/25, user experience 14/15, functionality 13/15.

The guest action checks the displayed thread against the visitor cookie. Under the tenant routing lock it resolves the canonical chat route, including when the relay has yet to attach it, moves an active chat to Wrap-up, and records the visitor outcome and existing wrap-up event together. The Agent stays assigned until completing the interaction, with the existing optional disposition. New transcript messages stop at Wrap-up. The guest can retry their own committed end and read the transcript through completion until their session expires. Browser tab close, inactivity, and voice hangup retain separate gates. [Local chat closure](../deploy/local/README.md#ending-an-active-chat).

## Local voice lifecycle observation

**Proposal 3.0 · Iteration 1 · 91/100.** The independent review approved a passive observer for a second loopback SIP fixture. Security 24/25, scalability 17/20, architecture 24/25, user experience 13/15, functionality 13/15.

FreeSWITCH answers and parks the trusted synthetic extension 7002 with a bounded timeout. A separate process in the same V2 pod subscribes to authenticated loopback ESL and records the verified park and hangup events in a private volume. It retains bounded switch boot and leg identifiers and event times. If observation is interrupted, open records show that the observer lost coverage. Router admission, Agent media and provider traffic remain separate delivery gates. [Local voice observation](../deploy/local/README.md#observing-local-voice-calls).

## Local voice queue admission

**Proposal 3.1 · Iteration 1 · December 1, 2026.** The increment takes one real loopback SIP call through trusted intake, tenant queue admission, an offer to a signed-in Agent, and automatic offer withdrawal. The local acceptance target ends at the offer and its cleanup. Agent acceptance and two-way audio are the next voice increment.

### Contracts and failure behavior

1. **Identify and bind the call.** Add extension `7003` with a distinct marker set by the private V2 dialplan, an inbound context check and a 20-second park timer. Keep `7001` for echo and `7002` for passive observation. Identify one call as the authenticated switch identity plus FreeSWITCH core boot UUID and inbound channel UUID. Define a versioned message with a stable event ID, event kind, capture time, binding generation and normalized end reason. Derive event IDs independently of the canonical payload digest. A server-owned, disabled-by-default binding maps one switch and fixture to one existing tenant and queue. Validate and pin its generation, tenant and queue at first receipt. Disable and drain before rebinding, and reject new work from retired generations. SIP headers and message bodies have no authority over tenant, queue or assignment. [FreeSWITCH event catalog](https://developer.signalwire.com/freeswitch/programming/events-catalog/)
2. **Deliver with a durable receipt.** The same-pod edge reads fixed events over authenticated loopback ESL and persists normalized park, end and coverage-loss facts before attempting delivery. Keep this spool separate from the 128-row diagnostic ring. A single bounded sender retries the same event ID and canonical payload with paced backoff and removes an entry only after a matching durable receipt or permanent rejection receipt. Preserve permanent rejection reason and event ID as bounded, content-free evidence. Use a distinct internal HTTPS listener and a per-switch client identity with both peers verifying certificate identity. Use a separate Kubernetes Service and permit only the exact V2 voice-to-receiver flow. The voice pod has no database, broker or workspace credentials. SIP, RTP and ESL remain loopback-only. NetworkPolicy applies to the entire pod. Verify peer identity even on allowed network paths. [FreeSWITCH Event Socket](https://developer.signalwire.com/freeswitch/integration/event-socket/) · [Kubernetes Network Policies](https://kubernetes.io/docs/concepts/services-networking/network-policies/)
3. **Persist before routing.** Commit the authenticated inbox and normalized call facts before acknowledging. An identical replay returns the original receipt. A conflicting payload is rejected and logged with a reason code and safe correlation ID. A bounded worker processes pending intake through the same transaction-scoped enqueue logic as existing TaskInitiator callers. Under the existing PostgreSQL tenant lock, atomically link the call to the unique Router interaction and write its routing outbox event. Use composite tenant and queue protection and force RLS on tenant-owned records. Guard the reserved `voice:` source namespace at browser intake and at storage. Workflow and Redis health do not gate receipt persistence. Redis still selects candidates, and PostgreSQL owns the offer and its single capacity reservation.
4. **Withdraw once.** An end received before admission prevents a later park from creating work. An end received after admission clears pending or offered work under the same tenant lock, advances its revision once and writes one terminal history event. A confirmed caller BYE after admission counts as abandonment. A proved switch timeout gets its own reason. Unknown ownership or missing coverage yields interruption, with no fabricated hangup time. Prove the normalized reason against the real SIP fixture and use an unknown reason when switch evidence is ambiguous. A late terminal fact may enrich authorized diagnostics without reopening work or changing capacity and cohort counts. Reject generic Agent accept and decline commands for this fixture at the server; the future media milestone owns accept, ring, bridge and wrap-up.
5. **Fence the deadline and recover.** Validate park time against the receiver clock and pin the deadline from the 20-second fixture. Check current call state and deadline in both candidate selection and offer commit, and cap the offer deadline to the call deadline. Exclude these offers from generic offer expiry, which can requeue work and change Agent availability. Voice cleanup uses one locked terminal transition and preserves availability. A bounded sweeper runs without Agent traffic and releases any overdue reservation within five seconds of the deadline under healthy database conditions. Keep the observation generation distinct from the switch boot and binding generation. On disconnect, restart or full spool, stop sending new park facts for the affected generation and persist a coverage-loss marker. Deliver and acknowledge that marker before replaying the generation's queued events or opening a new generation. Retirement serializes with intake and offer commit, fences delayed parks, and resolves tracked calls as interrupted when their status cannot be proved. Replayed old events can return receipts and enrich diagnostics. If retirement cannot reach the receiver, the deadline fences stale work. Calls wholly inside a capture gap can remain unknown; report lost coverage. Store at most 512 unacknowledged lifecycle records, with separate space for the coverage-loss marker. Refuse new work at the cap and retain unacknowledged entries. Preserve receipt and tombstone identity for at least 24 hours with an indexed cleanup policy, and reject new admissions older than their call deadline.

### Workspace behavior

| Workspace | 3.1 role journey |
| --- | --- |
| System Admin | Provision synthetic tenants through the separate operator origin. Use V2 operator-managed fixture configuration for the single test binding. |
| Tenant Admin | Create the queue, assign an Agent, and inspect tenant-scoped voice admission and closure in History. |
| Agent | Request work through the existing signed-in Next action. Show a text-labeled local voice offer with its server deadline and clear audio availability. When an offer disappears, announce that it is no longer available and keep keyboard focus on the work panel or next available action. |
| Supervisor | Show pending and offered voice work and its removal only in granted queues. |
| Reporting | Count actual queue entries and confirmed admitted caller abandonment. Track timeout and interruption outcomes separately from abandonment and keep pickup and handling durations tied to measured handling events. |
| Quality | Continue reviewing completed web chats from the existing worklist. Voice evidence becomes available with authorized recording and playback. |

Use the existing responsive workspace shell, explicit channel labels, a non-disruptive live region for offer changes, visible keyboard focus and text independent of status color. Verify the Agent journey by keyboard and at a narrow viewport. Review the [workspace plan](#workspace-experience) for the six role layouts.

### Implementation and evidence gates

| Order and owner | Required evidence |
| --- | --- |
| 1. Telecom and Platform | Add the fixture, durable spool and scoped receiver transport. Confirm one valid callback with a durable receipt. Prove denied access from an unrelated V2 pod, the tenant origin and a controlled egress canary. Verify the switch configuration and the `7001`/`7002` regressions with the existing local fixture. |
| 2. Routing, Event History and Reporting | Deploy compatible relay and projector changes before enabling new terminal events. Test terminal-first delivery, identical replay, altered payload, failed ACK after commit, stale binding and observation generations, receive/admission interruption, and concurrent matching and end. Race Admin/Agent reads and Next against deadline cleanup. Show exactly one task and one terminal transition for an admitted call, zero tasks for an ended-before-admission call, unchanged Agent availability at cleanup, and successful delivery of a subsequent ordinary offer to the same Agent after release. |
| 3. Workspace engineering | Use explicit channel metadata and the existing signed-in role screens. Confirm Agent offer and withdrawal, Admin chronology, Supervisor queue scope and Reporting outcomes. Prove tenant B cannot resolve tenant A’s call or offer, or submit a synthetic `voice:` request. Run baseline chat and SMS journeys alongside voice. |
| 4. Independent QA | Add a distinct loopback `7003` fixture mode that waits while a signed-in, available Agent uses Next. Measure park-to-queue and confirmed end-to-server-withdrawal within three seconds each under healthy conditions. Verify browser withdrawal by the next successful refresh, currently every five seconds. Compare caller BYE with switch timeout. Interrupt receiver delivery and replace the V2 voice pod with work pending or offered, verifying no stale offer is servable past the deadline and completed receipts remain stable. Interrupt the sender before retirement acknowledgement and prove old queued park facts cannot create a new offer on replay. Exercise saturation, reconnection and replay across disable, drain and rebind. Record V1 inventory, network membership and storage fingerprints before and after, as well as V2 image digests, policy checks and test results. |

Stage rollout behind the disabled fixture binding. To roll back, disable new fixture intake, let the reaper or normal terminal path clear reservations, and retain durable receipts and history. Roll back producers before consumers and keep read compatibility for recorded events. The local gates qualify the single-switch synthetic call path. Hosted media and failover require separate proof of effect fencing, authorized evidence, workload isolation and recovery. [Appendix I](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md)

### Independent review

**Approved as a local implementation plan. Proposal 3.1, iteration 1, scored 89/100.**

| Dimension | Score | Reviewer rationale |
| --- | --- | --- |
| Security | 23/25 | Per-switch identity, verified binding, separate private ingress and RLS. Verify the actual principal and reachability during implementation. |
| Scalability | 16/20 | Bounded spool, sweeper and call deadline. Measure saturated-spool recovery, tenant-lock contention and local latency. |
| Architecture | 23/25 | Durable receipts and history, retirement before replay, and a single locked terminal transition. A receiver partition can delay withdrawal until the fixed deadline. |
| User experience | 14/15 | Agent deadline, accessible withdrawal feedback, role scope and separate browser and server gates. Verify keyboard focus and narrow-screen behavior in the running workspace. |
| Functionality | 13/15 | Complete local offer and withdrawal journey with capacity reuse. Prove caller versus switch termination with the real SIP fixture and exercise compatible schema and projections. |

The reviewer favored preserving the two existing SIP fixtures, Agent availability and testable recovery. The trade-offs are additional schema and event rollout work and bounded loss of observation during a partition.

### Implementation verification

Milestone 3.1 ran in the isolated V2 lab on December 1, 2026. The compatible history consumers rolled out before the receiver and switch. Independent QA exercised the actual loopback SIP dialog and signed-in Agent workspace, with keyboard Next, a visible deadline, automatic withdrawal and focus retained at a 390-pixel viewport. The caller-BYE case measured 285 ms from SIP establishment to queue visibility and 162 ms from BYE to server withdrawal. The switch-timeout case measured 101 ms and 105 ms respectively. A database check measured 207 ms and 36 ms from the captured park to queue commit. Reporting recorded each outcome in its own cohort.

The private endpoint passed mTLS and negative reachability checks, exact replay and conflict, end-before-park, and retirement fencing. During a controlled receiver partition and switch pod replacement, the Router released the offer autonomously, preserved interruption as the only terminal routing outcome, and offered ordinary work to the same Agent afterward. The durable spool tests covered saturation and rejection of a stale observation. The shipped SIP regression passed `7001` echo and both caller and switch termination for `7002` and `7003`. Chat and SMS regressions passed. The test binding was drained and disabled after verification. See the [local runbook](../deploy/local/README.md#offering-a-local-voice-call) for setup and deployment evidence.

## Local Agent answer and two-way audio

**Proposal 3.2 · Iteration 1.** Extend the `7003` signed-in offer journey with Answer, a two-way PCMU bridge to a loopback SIP station and ordinary Agent wrap-up. This qualifies the local media adapter. The browser is the Agent control surface, and the station is a separate local test process. Browser WebRTC, provider registration, IVR, transfer and recording retain their later milestones.

1. **Accept and reserve.** Opt in to station media on the operator-managed V2 binding. Offer-only bindings keep their existing behavior. The assigned signed-in Agent can answer at the exact offer revision and before its deadline. Under the tenant lock create one connecting interaction and durable attempt. Capacity remains held. Allow one connecting or connected station attempt on the single active lab binding. The Agent generates a random 128-bit station code for the Answer request. Persist only its digest and treat an exact authenticated retry as the same attempt. Keep the code in the current Agent browser view for the local station fixture. Deny generic accepts and browser-supplied dial destinations.
2. **Admit the station.** Add fixed loopback extension `7004` with a separate trusted dialplan marker and a fixed timeout. The synthetic SIP process supplies the one-use code on its local station request. The edge validates shape and sends its digest, station leg and switch/observation IDs through the existing private mTLS endpoint. Pin the first eligible station to the outstanding attempt under the tenant lock. Wrong, stale, replayed or already-used station codes cannot replace the pinned leg. FreeSWITCH uses bounded timers on both fixture legs, and the existing SIP, RTP and ESL exposure stays on pod loopback.
3. **Execute a single effect.** The same authenticated switch pulls one typed bridge command. The server atomically marks it dispatched and returns the attempt and verified leg identifiers only while the reservation, binding and observation are current and both park deadlines remain open. The local worker takes at most one shot at the command on the exact observed switch core, checks both live, correctly marked leg UUIDs, and checks the earliest park deadline again at the socket write. No socket reply or claim response can authorize a resend. A lost command response stays uncertain. Reconcile only a positively identified pair, otherwise allow the fenced attempt and native leg limits to terminate it. A switch bridge event with both exact leg UUIDs is required to enter Active. Unexpected or late proof cannot revive an ended or replaced attempt. Preserve terminal event ordering for a proved bridge followed by hangup. [FreeSWITCH API](https://developer.signalwire.com/freeswitch/reference/cli-and-api/) · [FreeSWITCH event catalog](https://developer.signalwire.com/freeswitch/programming/events-catalog/)
4. **End and wrap.** A known end before verified bridge closes the connecting attempt with the appropriate abandonment or technical reason and releases capacity exactly once. A verified bridge uses a separate finite media deadline. A verified end of either connected leg triggers a single Wrap-up for the same Agent, using existing optional dispositions and keyed completion. Coverage loss of a connected call also resolves to Wrap-up with an unconfirmed-end event and no inferred duration. An uncertain bridge stays unconnected and never counts as pickup. Generic manual wrap-up is gated for voice. Reporting measures pickup from a verified bridge and keeps technical closure and known hangup distinct.
5. **Expose current state.** Agent shows Answer only for an enabled offer, then a local station code, Connecting and the deadline. Keep the code out of URLs, browser persistence, process arguments, event bodies and logs. The fixture reads it from standard input. The workspace clears the code on connection, logout or end, announces Connected only after bridge proof, and offers normal Wrap-up controls afterward. Refresh shows server state without minting a replacement code for an uncertain answer. Preserve keyboard focus and text state labels. Admin sees scoped history, Supervisor sees scoped Connecting and Active counts, and Quality retains authorized existing evidence paths.

Deliver compatible history relay and projector first, then migrate and deploy the platform, switch and fixture with station media gated by the operator binding. Update every capacity-held query and unique index for Connecting and scope the park deadline to pre-bridge work. Verify actual signed-in two-leg PCMU in both directions with distinct payloads, normal hangup and disposition, exact retries, wrong code and tenant, duplicate station events, caller or station loss before bridge, post-deadline commands, failure to observe a dispatch result, and restart during a live call. Keep a second interaction waiting while the same Agent connects, stays active past the park deadline and wraps up, then verify it becomes available after completion. Exercise the 390-pixel Agent view, scoped reporting, and existing chat, SMS and `7001`–`7003` regressions. Keep a V1 metadata and V2 storage baseline for the controlled rollout.

For rollback, disable new station attempts and reconcile outstanding connecting, active and wrap-up work first. Preserve stored history and schema compatibility with completed voice interactions.

### Independent review

**Approved for local implementation. Proposal 3.2, iteration 1, scored 89/100.**

| Dimension | Score | Reviewer rationale |
| --- | --- | --- |
| Security | 23/25 | Fixed loopback media, verified switch identity, assignment fencing and digest-only one-use station authorization. Verify isolation and token handling in the deployed path. |
| Scalability | 16/20 | One attempt and two bounded legs keep the lab workload finite. Verify Agent capacity retention and release. |
| Architecture | 23/25 | Transactional answer, one-shot dispatch and positive pair proof preserve event ordering. Prove recovery and native leg shutdown on the pinned switch. |
| User experience | 14/15 | Distinct Agent connection states and a clear local SIP station handoff. Verify narrow-screen behavior, keyboard focus and code clearing. |
| Functionality | 13/15 | Real two-way audio and ordinary wrap-up are testable. Release requires correlated live bridge, distinct audio payloads, and correct history and capacity outcomes. |

### Implementation verification

Independent QA verified 12 distinct peer PCMU frames in each direction on the deployed V2 pair, an Active call past its original park deadline, native hangup from each party, and wrap-up with an optional saved disposition. Chrome at 390 CSS pixels exercised keyboard Answer and exact retry after a lost reply. Wrong, reused and late codes did not connect another leg. A controlled receiver partition and V2 voice pod replacement preserved the confirmed bridge and led to one unconfirmed Wrap-up. Storage and V1 metadata matched the baseline. The shipped SIP, chat and SMS regressions passed. [Local media runbook](../deploy/local/README.md#answering-and-completing-a-local-voice-call)

## Ending a connected call from the Agent workspace

**Proposal 3.3 · Iteration 1.** Add a signed-in **End call** action for the verified local SIP pair. This extends server-controlled telephony on existing loopback transport. The browser controls the call lifecycle while the local SIP station carries audio. Browser microphone and ICE transport qualification follow separately.

1. **Authorize and record the request.** Require the currently assigned Agent, the exact Active interaction revision and a request UUID. The server gets both legs from the already confirmed attempt. Under the tenant lock, persist a single End request, advance the interaction revision without releasing Active capacity, and emit an audit event. Bind the replay key to tenant, Agent, interaction and source revision. Exact replay by the requesting Agent returns current authorized state without sending another command. A changed request, stale revision or different tenant or Agent has no effect. A natural hangup that commits first prevents a new End request. A natural hangup observed after intent is recorded still reports its native outcome.
2. **Claim and issue once.** An authenticated switch with current binding, core and observation claims one typed End command for the confirmed attempt and the still-active Agent assignment and revision. The receiver records dispatch atomically and uses a short command deadline bounded by the call’s native lifetime. The local edge requires its positive bridge observation, exact caller and station markers, and reciprocal current partner evidence. Invalidate local pair eligibility on unbridge, either end or observation loss. Persist the End dispatch separately from bridge dispatch, then recheck local eligibility and deadline immediately before issuing a fixed `uuid_kill` for the verified caller UUID. A lost response, partial socket write or process restart cannot send it again. Existing native limits bound both legs when the effect is uncertain. [FreeSWITCH API reference](https://developer.signalwire.com/freeswitch/reference/cli-and-api/)
3. **Wait for switch evidence.** The workspace shows Ending while the connected reservation remains held. Verified native termination of either leg moves it once to ordinary Wrap-up for that Agent. The End request records agent intent independently of the observed termination cause. On lost coverage, use the existing unconfirmed Wrap-up path and omit inferred duration. Earlier Connecting work keeps its existing behavior and timeout.
4. **Release gates.** Upgrade the compatible history readers before enabling End control. Independently verify real two-way media before the button action, native BYEs on both SIP legs, one End request and dispatch, correct competing natural-end outcomes, stale and cross-role denials, exact retry after a lost HTTP reply and after Wrap-up, rejection of the same UUID on another interaction, missed switch outcome and restart, keyboard feedback and focus at a narrow viewport, and held capacity until disposition completion. Retain earlier voice and digital regression coverage and compare V1 Docker and V2 storage identities.

### Independent review

**Approved for local implementation. Proposal 3.3, iteration 1, scored 90/100.**

| Dimension | Score | Reviewer rationale |
| --- | --- | --- |
| Security | 23/25 | Agent, revision, observation and reciprocal pair fences restrict the effect. Verify denial and request UUID collision on the actual entry points. |
| Scalability | 17/20 | The existing reservation and a bounded single dispatch constrain load. Verify capacity and retries through termination. |
| Architecture | 23/25 | Separate intent, effect and terminal evidence make uncertain outcomes recoverable. Prove native BYEs and no second write after loss. |
| User experience | 14/15 | Durable Ending and ordinary Wrap-up describe the Agent state. Verify narrow-screen focus and reload. |
| Functionality | 13/15 | The local command preserves media, disposition and history contracts. Qualify both natural-end race orders and the retained isolation baseline. |

### Implementation verification

The deployed V2 Agent workspace sent one End request and one switch dispatch after a real two-way bridge. Chrome at 390 CSS pixels exercised keyboard End, a lost committed HTTP response and exact replay after Wrap-up. Both real SIP legs acknowledged the switch's BYE. Tenant, role, assignment, stale revision and request-ID reuse checks denied unauthorized effects. A competing natural hangup completed with its native outcome. Capacity stayed assigned until the keyed disposition completed.

With the exact V2 observer paused, the call stayed Active with durable Ending and zero dispatches. Both native SIP dialogs terminated within their configured limit. In a separate UID-preconditioned voice pod replacement, the original claim retained the handoff and the Agent received one unconfirmed Wrap-up. Recovery issued zero stale End dispatches. SIP, chat closure and SMS reply regressions passed. V1 and protected V2 storage identities matched their baselines. The fixture was drained and disabled after testing. [Agent End runbook](../deploy/local/README.md#ending-a-connected-call-from-agent)

## Qualifying the browser media transport

**Proposal 3.4 · Iteration 1.** Determine whether installed Windows Chrome connects over ICE-TCP to a passive WebRTC peer in the existing V2 k3d cluster. Kubernetes port-forwarding exposes TCP. A successful proof can inform the browser softphone design. [Kubernetes port forwarding](https://kubernetes.io/docs/tasks/access-application-cluster/port-forward-access-application-cluster/) · [Pion ICE-TCP example](https://github.com/pion/webrtc/tree/main/examples/ice-tcp)

1. Build a disposable Go prototype with a separately pinned Pion module, synthetic PCMU and short-lived session authorization. Keep its module, image and runtime files isolated from application dependencies. Run one unprivileged V2 test pod, with deny-all networking and no application or provider credentials. Bind a unique pair of ports to workstation loopback through the explicit V2 kubeconfig. Keep the existing switch and all production manifests outside the trial.
2. Advertise the exact workstation loopback address and forwarded port as the only passive IPv4 TCP ICE host candidate. Use one bounded offer and one answer. Give the browser a synthetic audio source and verify two distinct decoded patterns in opposite directions after the browser audio context resumes. Capture the browser's actual selected pair and both candidates, with the SDP and connection accept as corroboration if statistics omit the active/passive type. Apply finite connect and media timeouts. Use ICE connectivity checks over the candidate TCP flow and disable external discovery servers, TURN relay, UDP and public listeners.
3. Compare denied stale or missing test session authorization and failure when only the media tunnel is closed and signaling stays available. Verify teardown releases both local ports and removes only the UID-scoped V2 scratch pod. Record the pinned Go dependency versions, browser and tested topology, selected ICE candidate pair, bidirectional signal and V1/V2 isolation. An implementation of the browser softphone can use this proof only after testing the deployed local path. If the trial does not connect, keep native browser media gated and retain the verified loopback SIP station.

### Independent review

**Approved for isolated transport qualification. Proposal 3.4, iteration 1, scored 90/100.** Security 23/25, scalability 17/20, architecture 23/25, user experience 13/15, functionality 14/15.

The reviewer credited the scoped lab, finite session, actual selected pair, distinct decoded signals and independent tunnel negative control. The test covers one disposable peer and leaves product softphone integration subject to a separate review.

### Qualification result

The disposable V2 trial qualified two-way PCMU over the forwarded TCP path. Windows Chrome 158.0.8127.37 nominated an active TCP peer-reflexive candidate to Pion v4.2.29's passive host candidate at `127.0.0.1:28572` in 742 ms. The Go peer decoded Chrome's 440 Hz tone. Chrome decoded the Go peer's 880 Hz tone and measured it 25.25 dB above the 440 Hz comparison band. Both directions were confirmed in 920 ms. Chrome used its default ICE policy and the prototype exchanged only TCP candidates.

Missing, expired and reused session authorization were denied. With the media forward closed, signaling returned a valid answer and ICE failed without a selected pair. The trial removed its pod and network policy, released the loopback ports and independently verified all 44 protected V2 object identities. The Agent microphone, authenticated session handoff and routed call integration are the next product slice. The [trial evidence](../bin/projectpoutine-v2/webrtc-transport/evidence.json) and [module versions](../bin/projectpoutine-v2/webrtc-transport/dependencies.txt) are in the local runtime directory.
