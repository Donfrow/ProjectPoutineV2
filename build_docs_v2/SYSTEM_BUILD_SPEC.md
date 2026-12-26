# ProjectPoutine — Build Specification (for building the system from scratch)

**FreeSWITCH is the native voice infrastructure for ProjectPoutine V2.** Verify the running switch, its station topology and each feature separately. A stale pod identity or missing station launcher calls for requalification. Local voice tests use FreeSWITCH without an external carrier. [FreeSWITCH qualification and station recovery](../deploy/local/FreeSwitch.md).

**Audience:** an AI (or a team) that will build this platform from nothing. **Read `AI_BUILD_GUIDE.md`
first** (operating rules, glossary, which sections to load at each stage, default decisions), then
`SYSTEM_OVERVIEW.md` (what the system is and why it is shaped this way). **This** document says what must be
true of a correct build, in what order to build it, and which mistakes to avoid.

## Production implementation standard

**Local Docker and production MUST use one V2 architecture.** Docker Desktop hosts the local k3d/K3s cluster. The production Kubernetes cluster runs the same containerized services without Docker Desktop. Every local build, installation, upgrade, repair, automation and recovery change MUST follow the production design from its first implementation. Earlier pilots and synthetic trials describe the evidence available at the time.

1. **Use one product implementation.** For each enabled capability, use the same service boundaries, entry points, workers, APIs, authorization rules, data owners, migrations, queues and failure handling in both environments. Build once and promote the tested application images by immutable digest. Maintain shared workload definitions with environment-specific configuration for hosting, capacity, placement, networking, storage, trust and external endpoints. Apply the [architecture parity check](V2_ARCHITECTURE.md#architecture-parity) to every local build and update. Record any deviation as unfinished work.
2. **Make installation repeatable.** Check in deployment definitions, migrations, configuration validation and upgrade and recovery procedures. A replacement container must recover from durable state without a developer manually rebuilding the service, reseeding business data or running a test script. Use supported administrative workflows for provisioning and revocation.
3. **Operate the service continuously.** Supervise recurring workers, persist pending work and protect against duplicate effects after restart. Provide health checks, actionable diagnostics, access controls and a way to drain or recover safely. Rotate credentials without losing business state. Keep tenant data and permissions isolated.
4. **Keep test substitutes at the boundary.** Disposable databases, synthetic tenants and simulated providers are appropriate for isolated tests. Exercise the shipped code through its normal interfaces. Do not build a second delivery path, hard-code a test destination, or depend on one-use credentials or manual database edits for routine operation. When an external dependency is missing, keep that integration safely disabled and record the remaining work.
5. **Prove the installed outcome.** Verify the normal user or operator workflow, repeat it with new work, replace the relevant process or container, then verify recovery and continued operation. For operations with external effects, also test interrupted acknowledgments and reconciliation. Record evidence separately for implementation, installation, local operation and live production verification. A successful simulation, dry run or inactive installation alone cannot close an operational feature.

## Milestone completion criteria

**A milestone is complete only when it delivers meaningful, independently usable functionality and all four delivery steps have passed.** Identify who can use the capability, what they can accomplish through a supported entry point, and how to verify the outcome without waiting for a later milestone.

1. **Implementation** delivers the working capability and its required dependencies.
2. **Automated testing** passes for the intended workflow, relevant failure cases and regressions.
3. **Deployment** installs the tested version in the intended target environment. Record the environment and deployed version.
4. **Post-deployment verification** exercises the capability through its supported entry point in that environment and confirms the expected outcome. Service health alone cannot establish functionality.

Link evidence for each step in the implementation plan and handoff. If any step is missing, blocked or unsuccessful, keep the milestone open and state what remains. Count each independently usable capability once. Supporting tasks, tests, documentation, deployment steps and acceptance checks belong to that capability and earn no separate milestone credit.

## Local workbench contract

**December 22, 2026 · Local acceptance for 3.36–3.58.** The new synthetic workbench runs release 9e629fc90481 on desktop-linux. The serving Kubernetes tenant and 3.124 lab are unchanged. [Workbench commands and limits](../deploy/local/Workbench.md) · [Release and independent QA](evidence/closure-3.36-3.58/qualification.json).

Keep synthetic role selection inside the offline operator installation. Recheck current identity, queue membership and grants on scoped reads. Reject stale revisions and preserve completed effects across tenant replacement. Use synthetic IDs only. The workbench covers scheduling and position reads without dialing, synthetic evidence and review, messaging fixtures and Agent actions. Keep native acceptance separate.

## Local synthetic connector contract

The [3.124 operator interface](../deploy/local/ConnectorLab.md) supports signed synthetic intake, task handling and receipt-based email reconciliation across tenant process replacement. The connectorlab build confines its control routes and assigned-agent reply lookup to the isolated service. The ordinary Platform build excludes them.

**This document set is self-contained.** The specification and its appendices define the rebuild requirements. The overview explains scope and AUDIT_REPORT.md records source evidence. Resolve any conflict in the normative requirements before implementation. Apply the tighter authorization or durability rule while that conflict is open. Where a
detail is not specified (exact wire formats, table schemas, UI layouts), **you design it** to satisfy the stated
requirements, record the choice in a decision log (see the guide), and keep it consistent.

## How to use this document

- **Normative words.** MUST / MUST NOT are requirements. SHOULD is a strong default. MAY is optional.
- **Day-one requirements.** Items marked **Day-one improvement** are requirements that are easy to defer and
  expensive to retrofit; build them from the start. Items described as a **simplification** (§21.1)
  are common shortcuts: the build owner can choose and record them only when mandatory security, recovery, durability and tenant isolation requirements still hold.
- **Requirement IDs** (for example `INV-3`, `ACD-7`, `SEC-13`, `D-4`) exist so code comments, tests,
  tickets and reviews can cite them. Cite them.
- **Exact detail is yours to design.** This document does not give every REST route, event payload or table
  schema. Define them as you build, following the conventions here (tenant-scoped subjects, lowerCamelCase
  JSON, immutable ids, and so on), and keep a single contract catalogue so services agree.

  The [local recovery operator contract](../deploy/local/Vault.md#operator-contract) defines the 3.94–3.123 offline package entry points, prerequisites, checkpoint selection and failure handling. It adds no serving API or provider binding.
- **Starting defaults** quoted below (timeouts, retention, TTLs, limits) are sensible starting values, not
  contractual numbers; make each one configurable.
- **Appendices.** The complete catalogues (permissions, settings, limits, workflow steps, expression language, system variables, events, jobs, pages, widgets) and the complete rules for the larger capabilities are in Appendices A–I (§24). An appendix requirement is as binding as one in this file; load the appendix sections for the stage you are building (guide §4).

## Contents

1. [Product scope and delivery tiers](#1-product-scope-and-delivery-tiers)
2. [Architectural invariants](#2-architectural-invariants)
3. [Technology baseline](#3-technology-baseline)
4. [Service decomposition and ownership](#4-service-decomposition-and-ownership)
5. [Foundation libraries (build these first)](#5-foundation-libraries-build-these-first)
6. [Tenancy, identity and authorization](#6-tenancy-identity-and-authorization)
7. [Interaction intake, routing configuration and Campaigns](#7-interaction-intake-routing-configuration-and-campaigns)
8. [Task Router (ACD): domain, algorithm, state machines](#8-task-router-acd-domain-algorithm-state-machines)
9. [The event bus](#9-the-event-bus)
10. [Workflow / IVR engine](#10-workflow--ivr-engine)
11. [Channel requirements](#11-channel-requirements)
12. [Administrative requirements](#12-administrative-requirements)
13. [Workspace (browser app) requirements](#13-workspace-browser-app-requirements)
14. [Reporting, quality management and observability](#14-reporting-quality-management-and-observability)
15. [Security requirements (including day-one improvements)](#15-security-requirements-including-day-one-improvements)
16. [Non-functional requirements and starting defaults](#16-non-functional-requirements-and-starting-defaults)
17. [Recommended build order](#17-recommended-build-order)
18. [Hard-won lessons: mistakes not to repeat](#18-hard-won-lessons-mistakes-not-to-repeat)
19. [Engineering process requirements](#19-engineering-process-requirements)
20. [Verification and acceptance](#20-verification-and-acceptance)
21. [Out-of-scope items and open decisions](#21-out-of-scope-items-and-open-decisions)
22. [Pitfalls and defect classes by area](#22-pitfalls-and-defect-classes-by-area)
23. [The document set](#23-the-document-set)
24. [Additional capability requirements (appendices)](#24-additional-capability-requirements-appendices)

---

## 1. Product scope and delivery tiers

**Standalone implementation responsibility applies to every tier.** The team delivering a feature owns the software, workers, configuration, deployment, diagnostics and recovery needed to run it. Supply installation and verification for required dependencies, including third-party software. Operators supply host resources, site-specific values and optional external accounts or credentials. The product supplies the integration. Follow the [infrastructure requirements](INFRASTRUCTURE_REQUIREMENTS.md) and record any missing implementation as open engineering work.

The [standalone recovery command](../deploy/local/StateBackup.md) shares a Linux directory lock with the tenant Platform. It operates offline on a private connector and Agent tools volume, reads the key through standard input and publishes only to fresh destinations. The operator supplies the checkpoint matching SQL and configuration. Starting workers requires separate access and effect reconciliation.

A multi-tenant CCaaS: customers contact a tenant on a channel; the platform normalizes the contact into a
**Task**, optionally runs a tenant-authored **workflow** on it, and **routes** it to an **agent**; people
handle, supervise, score and report on that work; administrators configure everything; a platform operator
runs tenants and telephony.

Build in tiers. Each tier ends in something demonstrable end to end.

| Tier | Contents | Done when |
|---|---|---|
| **T0 — Foundations** | Repo, proto/buf, foundation libraries (§5), infra, auth, tenancy, CI | A service can be generated, migrated, deployed, called with a tenant-scoped JWT, and proves RLS isolation under the runtime DB role |
| **T1 — Core ACD** | Tenant & Identity (users, login), Task Router, Agent & Presence, API Gateway, Agent Workspace (status + offers), Admin Workspace (users/queues/statuses) | An agent signs in, goes Available, receives an offer for a task enqueued by API, accepts, wraps up, completes |
| **T2 — Intake and digital** | TaskInitiator, Routing Configuration, Campaigns, Digital Channels Gateway (web chat, SMS, email), Historical Reporting (basic), Interaction Log | A customer chats/texts/emails a tenant address, lands on a Campaign, is routed, handled and reported on |
| **T3 — Workflow** | Workflow/IVR engine (digital steps first), Schedule, Media Library, variables, expressions, callbacks, post-interaction | A tenant-authored flow runs before queueing, branches on data/time, and queues |
| **T4 — Voice** | Voice/SIP Media Gateway + FreeSWITCH, operator console (control plane), softphone, IVR steps, recording | A real inbound call is IVR'd, routed, bridged to a browser agent, wrapped up |
| **T5 — Governance** | Full permission catalog, tags, referential integrity fences, tenant limits, tenant deletion, layouts/settings system | A restricted admin stays within scope. Safe deletions succeed and broken dependencies are prevented. A tenant can be purged. |
| **T6 — Supervision and quality** | Supervisor Workspace, monitoring (listen/coach/barge), supervisor phone, Quality Management, Reporting Workspace | |
| **T7 — Extended channels and features** | WhatsApp, Custom API channel, Data Tables, Web Request, secure DTMF, agent buttons, contacts, custom information | |
| **Deferred** | See §21 | |

> **Governance (T5) is cheaper early than late.** Retrofitting RLS, tag scope, permission gating, tenant purge and
> referential fences after the fact touches every service. Define the permission catalog, tenant-purge
> subscription and delete-fence mechanisms in T0/T1 and use them from the first table onward (§5, §17).

---

## 2. Architectural invariants

These hold for every service and every change. A build that violates one is wrong even if it works.

| ID | Invariant |
|---|---|
| **INV-1** | **Tenant identity comes only from the verified token.** Never from a body field, header or URL the client controls. A client-supplied tenant id is only cross-checked (reject on mismatch). |
| **INV-2** | **Isolation is enforced at three layers**: edge resolves the tenant; every service independently re-validates it; every tenant-scoped table has Postgres RLS keyed on `app.current_tenant` set per transaction. |
| **INV-3** | **RLS must be enforced against a non-superuser role.** Services open two Postgres identities: a migration identity (schema, role provisioning) used only at startup, and a **runtime role that is `NOSUPERUSER NOBYPASSRLS`** used for all steady-state queries. (A service that runs its steady-state queries as the database's bootstrap superuser silently disables every RLS policy: `FORCE ROW LEVEL SECURITY` does not bind superusers. Prove isolation with a live cross-tenant read.) |
| **INV-4** | **One owner per table; no cross-service table access.** Services may share a Postgres instance, but each table belongs to exactly one service's migrations. Cross-service needs go over a versioned gRPC contract or an event. |
| **INV-5** | **Every new tenant-keyed table** is added to (a) the runtime-role grant list, (b) the service's tenant-purge list, and (c) a test that fails when a `tenant_id` table is in neither. (A table missing from the grant list fails with `permission denied` only at runtime.) |
| **INV-6** | **Decide ≠ do.** Workflow/IVR and Task Router decide; gateways perform I/O with customers. Routing never touches media; media gateways never route. |
| **INV-7** | **Every interaction is created exactly once, by TaskInitiator,** before anyone decides what to do with it. No gateway enqueues directly into Task Router. |
| **INV-8** | **Synchronous contract (gRPC) for "I need an answer"; durable event for "a fact happened".** Redis is never the domain event bus. |
| **INV-9** | **Events are at-least-once.** Every consumer MUST be idempotent. Every handler that does not own a message ignores it silently (the common case), not as an error. |
| **INV-10** | **The API is the authority.** Enforce permissions, scope, prerequisites and resulting-state validity on every server write path. Disable invalid actions and explain the prerequisite in the UI. A warning or confirmation cannot bypass enforcement. |
| **INV-11** | **Unknown is never "unused" or "allowed".** If a check requires asking another service and that service is unreachable, unconfigured, or errors, the guarded operation is **refused** (fail closed) — except where a feature is explicitly **fail-open** (INV-12). |
| **INV-12** | **Fail-open is a documented per-feature choice** and limited to features where failing closed would strand a customer: optional treatment, post-call survey, in-queue announcements, settings reads (fall back to built-in default). Security, entitlement, permission, deletion and reference checks always fail closed. |
| **INV-13** | **No hard-coded service addresses.** Hostnames/ports come from environment/ConfigMap; `localhost` only as a standalone-run default that every deployment manifest overrides. |
| **INV-14** | **Platform-owned values cannot be written by ordinary callers** (reserved metadata keys, system variables, marker characters in lists); caller-chosen ids are shape-restricted so they cannot collide with separators/markers. |
| **INV-15** | **Every new behavior is reconstructable after the fact** from logs, API responses or visible UI state (step logs for handlers; attempt+outcome logs with correlation ids for integrations; surfaced transitions for frontend state machines). |
| **INV-16** | **Secrets never appear in logs, errors, debug exports or events** (credentials, JWTs, WebSocket tickets, secure variable values, URLs containing tickets). |
| **INV-17** | **Limits live in one catalog**, enforced by the owning backend, editable only by the platform operator; never an unregistered constant. |
| **INV-18** | **AI-ready, not AI-dependent.** No core path may block on an AI service. Events are durable/replayable and a media tap point exists, so AI consumers can attach later without changing producers. |
| **INV-19** | **Identity of work is stable across legs.** An `interaction_id` correlates every Task leg (queue → transfer → callback → post-interaction) for reporting and logging. |
| **INV-20** | **One mutually exclusive resolution for contested transitions.** Anything that can be resolved by several racing actors (accept/reject/expire a reservation; delete an agent holding work) resolves through one atomic operation that re-checks state and returns a distinguishable "already resolved". |

---

## 3. Technology baseline

| Concern | Baseline | Notes / allowed substitution |
|---|---|---|
| Services | **Go**, one deployable per bounded context, multi-replica by design | Any language works if INV-1…20 hold |
| Sync contracts | **gRPC + protobuf**, `buf` generation, one proto package per service, `google.api.http` annotations for REST | Contract tests per RPC |
| External API | REST via **grpc-gateway** behind one API Gateway; **responses lowerCamelCase** | Keep one casing convention and test it |
| Event bus | **NATS JetStream**, tenant-scoped subjects `tenant.{tenant_id}.{domain}.{event}` | Substitutable only with durable, replayable, per-consumer-group delivery |
| System of record | **PostgreSQL 16** with RLS | |
| Hot-path state | **Redis** (routing hot path with Lua-atomic mutations; WebSocket fan-out; short-lived leases/keys) | **Day-one:** persistent volume or fully rebuildable from Postgres |
| Background jobs | Postgres as queue (`FOR UPDATE SKIP LOCKED`) | |
| Voice media | **Self-hosted FreeSWITCH** (SIP/WebRTC/ESL) behind a provider interface | SignalWire is offline fixture/mock coverage only. The [provider restriction](DOCKER_SETUP_GUIDE.md#mandatory-voice-provider-restriction) applies to every environment. |
| Browser apps | React + TypeScript SPA per workspace, served by nginx | Shared component conventions (§13) |
| Runtime | **One containerized V2 architecture** on Kubernetes | Use dedicated k3d/K3s on Docker Desktop locally and a versioned site overlay on production Kubernetes without Docker Desktop. [Docker setup guide](DOCKER_SETUP_GUIDE.md) |
| TTS | Cloud TTS reached only through one proxy owned by the operator backend | |
| Auth tokens | **ES256 JWT** with `kid` rotation | |

---

## 4. Service decomposition and ownership

Preserve these logical ownership boundaries. This table follows the current service decomposition. Select deployment units using isolation, independent scaling, ownership and operational evidence. "Owns" lists the data each component alone may access directly.

| Service | Owns (data) | Exposes (sync) | Publishes | Subscribes |
|---|---|---|---|---|
| **API Gateway** | Shared, revocable ticket signing and consumption state; bounded session-check cache | REST→gRPC, WebSocket ticket mint + proxy, token + session checks | — | — |
| **Tenant & Identity** | tenants, users, signing keys, sessions, permission groups/grants, tags + tag grants, Campaigns, routing rules, messaging/email/widget configs, authorization profiles, tenant settings, channel entitlements, size limits, feature switches, layouts, login messages, contacts config | Identity, Permission, Tag, Campaign, RoutingConfig, Messaging/Email/ChatWidget config, Settings, TenantChannel/Feature, Layout, LoginMessage, DialPlan, AuthorizationProfile, Contact and internal WorkflowReference | `user.created/deactivated`, `tenant.deleted` (`TENANT_IDENTITY_EVENTS`) | — |
| **TaskInitiator** | intake audit record, intake outbox | `CreateTask` | `task.received` (+ record-only for unroutable) | `tenant.deleted` |
| **Task Router** | agents, tasks, reservations (Redis hot path + authoritative durable revisions), queues, statuses, attributes, dispositions, task types, transfers, customer-agent history, custom-info live store, item tags | TaskRouter (agent/task/reservation/queue ops), TaskRouterAdmin, CustomerAgent, queue counts/feeds | `task.*`, `agent.*`, `reservation.*` (transfers use `task.transfer.*`) | `task.received` (queue and user destinations), `user.*`, `tenant.deleted` |
| **Agent & Presence** | Live socket registry, Redis fan-out and scope caches | WebSocket per agent; scoped supervisor broadcast and resync | — | Tenant-scoped task, agent, reservation and workspace signals |
| **Workflow/IVR** | Flows, run-state cursors, variables, data tables, access rules, callback watches, secure destinations, button/banner state, item tags | WorkflowIvr, AgentButton, survey start | Task-domain workflow events, reporting.variable.changed | task.received (workflow destinations), call, message and task lifecycle events |
| **Voice/SIP Media Gateway** | Call and leg correlation, effect intent, media deadlines and phone/monitor ownership; recording staging uses media-node storage | VoiceMediaGateway (play, collect, bridge, transfer, record, monitor, phone lease) | call and voice.monitor events | Task lifecycle and transfer events |
| **Digital Channels Gateway** | conversations, messages, SMS/WhatsApp/custom stores, mailbox cursors | Chat, Email, OutboundMessaging, DigitalConversation; **public** webhook/widget/WebSocket endpoints | `message.*` | `task.*` lifecycle |
| **Queue Position** | In-memory projection seeded and reconciled from Router waiting tasks and agents | QueuePosition | — | task, agent and reservation events |
| **Schedule** | schedules, profiles, hours, holidays, events, overrides, item tags | Schedule evaluation | `schedule.changed` | `schedule.>` (cache invalidation) |
| **Media Library** | Asset/file metadata and contents, archived recordings and voicemail, system-prompt overrides; derived TTS and published prompt copies | MediaLibrary, FileLibrary, private raw-prompt HTTP fetch | — | tenant.deleted |
| **Historical Reporting** | `historical_events`, `interactions`, `interaction_facts`, rollups, transcripts, custom-info values (partitioned) | HistoricalReporting | — | **all** domain events (durable) |
| **Interaction Log** | log entries (90-day retention) | InteractionLog | — | domain events + explicit entries |
| **Quality Management** | scorecards, evaluations, annotations, assignments, feedback, disputes, follow-ups | Quality* services | — | — (reads via owners) |
| **Background Worker Pool** | `background_jobs`, wrap-up targets | — | — | `task.completed` |
| **Hosted voice subscriber service** (optional) | Account-scoped billed pool, tenant/user bindings and provisioning intent | Own-user subscriber token; operator-only list, create and reassign | — | Tenant lifecycle to remove bindings |
| **Operator backend** (the operator console API) | tenants' operator view, voice providers, trunks/extensions/DIDs, TTS key, dead-letter views | operator REST | — | — |

See [Appendix I](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md) for deployable registration, trust boundaries, dependencies and state recovery. Any service that holds per-tenant state MUST subscribe to `tenant.deleted` (§6.6).

Every service and worker MUST meet TOP-5 and TOP-6 for crash recovery, disconnects and changes in resource capacity. Apply the [DR-9 through DR-11 acceptance drills](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md#i5-recovery-and-scale-acceptance) to new services and changes to existing services. Include Task Router queue continuity under DR-1 whenever routing is affected.

---

## 5. Foundation libraries (build these first)

Build as shared packages before the first service. Retrofitting these late touches every service; building them early is the single biggest saving.

| Library | Requirement |
|---|---|
| **`tenantctx` / `jwtauth`** | Verify tokens (multi-key by `kid`), put tenant + principal on the context, gRPC interceptor applied uniformly. Background refresh of the verification key set with jitter (~2 min); readiness flips to `NOT_SERVING` if refresh keeps failing; **never cache a key forever at startup.** |
| **`pgtenant`** | A pool wrapper whose only way to run a query is `WithTenant(ctx, tenant, fn)` setting `app.current_tenant` per transaction; refuses to run without one. Compile-time smell if a repository method has no tenant. |
| **`eventbus`** | Publish/subscribe with: tenant subject convention; durable and ephemeral consumers; handler-error redelivery with backoff (default: 2 immediate retries, then 1 s doubling to 30 s); **dead-letter after N deliveries (default 100)** to a dead-letter stream with replay tooling; elected dead-letter watcher with alerting; **stream subject lists defined in one shared place** (see §18). Idempotency key support (§9). |
| **`permissions` + `permcheck`** | The permission **catalog** as the single source of truth (§6.3); a per-service rules table (RPC → required permission, optionally tag-scoped); interceptor installed after tenant context; authenticate and authorize each workload against an explicit per-RPC service policy (SEC-2). Only a permitted workload skips human permission resolution. Every unmapped RPC needs an explicit handler or ingress authorization rule and a coverage test. Deny on resolution failure and log safe reason codes. |
| **`svcauth`** | Service-to-service tokens scoped per service (see §15 day-one). |
| **`tenantpurge`** | Subscribe to tenant deletion; per-service purge table list; **migration-coverage test** that fails if a `tenant_id` table is neither listed nor deliberately ignored; idempotent; park loudly after repeated failure. |
| **`refcheck`** | Referential-integrity helper: owner asks every holder for usage, refuses naming where, refuses when a holder cannot be asked. |
| **`itemtags`** | Shared tag-link store + guard for tag-scoped permissions. |
| **`settings`** | The default+override settings catalog (§12.4). |
| **`tenantlimits`** | The size/capacity limit catalog (§12.5). |
| **`secretbox`** | Envelope encryption for stored credentials; key from configuration, rotation path. |
| **`egress`** | Guarded outbound HTTP client: refuses private/loopback/link-local addresses (including after redirects/DNS), size/time limits, no secret logging. |
| **`redact`** | Strip credentials/tickets from logs and errors. |
| **`trace`** | Leveled tracing (three levels) via env or CLI flag (flag wins), with a run-id to correlate integration tests across services. |
| **`health`, `config`** | Liveness/readiness (gRPC health + HTTP); typed env config with documented defaults. |
| **`pgqueue`** | Database-as-queue claim/mark/retry with recoverable (leased) claims. |

---

## 6. Tenancy, identity and authorization

### 6.1 Tenant and user model
- **TEN-1** A tenant has a unique login sub-domain; users are unique per tenant. Login by tenant (resolved from sub-domain) + username + password. **Day-one:** support a tenant-less / sub-domain-first login so a raw tenant UUID is never typed. The Portal can resolve an exact normalized DNS-safe tenant slug before authentication. Reserve infrastructure labels. Return only minimal branding and the locator needed for login. Rate-limit discovery and do not derive authorization from the hostname or allow tenant enumeration.
- **TEN-2** Passwords hashed (bcrypt or stronger); login attempts throttled per tenant+username; refusals and grants logged with tenant, user, application. User administration may coordinate Identity profile, grants, queue membership, Router capacity and attributes, and operator-provisioned extension/DID linkage. Each owner validates and reports its own update. Keep one stable user/agent link, show partial failure and retry safely. Version queue membership events and reconcile authoritative membership after missed delivery.
- **TEN-3** The **first user** of a tenant is created through an atomic "only if no users exist" path (per-tenant lock, check and insert in one transaction) and becomes Master Admin. A test MUST fire the requests concurrently. Require a one-use operator-authorized bootstrap bound to the tenant and consume it in the first-user transaction.
- **TEN-4** Tenant lifecycle: active → deactivated → deleted. Deactivate/reactivate/delete are **platform operations** requiring a service token for that tenant; never reachable through unauthenticated bootstrap routes. Reactivation is permitted only before deletion starts. The durable deletion fence blocks reactivation and new intake even if later cleanup must retry.

### 6.2 Tokens, sessions, applications
- **TOK-1** ES256 JWTs with `kid`; zero-downtime rotation (new key signs, old key verifies during an overlap; explicit retire). Rotation RPCs MUST be gated by a **platform-operator** privilege (never by "any tenant admin").
- **TOK-2** A workspace token carries one application role (agent, supervisor, reporting, admin, quality) and a workspace audience. The Tenant Portal has a separate audience and may list multiple eligible applications. Its credential may request a strictly scoped switch through Identity.
- **TOK-3** Sign-in creates a **server-side session** (id, person, tenant, start, expiry, revoked, last activity). Workspace tokens carry the session id; the gateway checks liveness per token. One sign-in may open several workspaces (tenant switch can disable). Admin always re-confirms the password; five wrong confirmations revoke the session.
- **TOK-4** Maximum idle time: tenant default plus per-permission-group override (0 = none; longest group limit wins); idle past the limit ends the session for every workspace.
- **TOK-5** Workspace access, tenant/user activation, and session revocation are enforced on REST, user-delegated RPCs and existing sockets within the bound in SEC-29 and SES-4.
- **TOK-6** The API Gateway mints short-lived, single-use WebSocket tickets. Replicas share the signing and consumption state. Verifiers refresh keys and check ticket audience and current authorization (GWY-2).
- *Detail:* sessions, the session token, the edge liveness check, idle policy, cookies, hand-over and the tenant portal in full: Appendix E.6 (SES-1…10).

### 6.3 Permission model (the heart of administration)
- **PERM-1** A single **catalog** defines every permission key. Families: `workspace.<app>` (may sign in), `admin.<resource>.view|edit|delete`, `call.*`, `supervisor.*`, `quality.*`, `layout.*`, `agent.buttons.use`, `interaction_log.view`, plus a few special keys (`admin.users.reset_password`, `admin.tags.remove`, `admin.tag_access_only`, `admin.open_evaluations.force_delete`).
- **PERM-2** Edit and Delete imply View. **No wildcard grants.** Consumers match exact keys against an already-expanded effective list.
- **PERM-3** **Master Admin** is a system group that stores **no permission rows**; membership expands in code to the **whole catalog**, so a new permission reaches every Master Admin with no migration. Guardrails: only a Master Admin may grant/revoke it; a tenant always retains one active Master Admin. Define new permissions only in the catalog (never copy into a group, add wildcards, or special-case Master Admin in a consumer). Tripwire tests: every catalog key ⊂ Master; a future key reaches Master automatically.
- **PERM-4** A **Default Permission Group** (fixed name) is assigned to every new user; its grants and membership stay editable. Ordinary groups have unique names per tenant. Deleting one removes its memberships, scoped grants and idle overrides together and invalidates visibility. The reserved groups cannot be removed. Master Admin remains immutable and Default grants and membership stay editable.
- **PERM-5 Tag-scoped permissions.** A taggable resource's View/Edit/Delete can be limited to items carrying listed tags (per permission). A source (a user or one group) marked **Tag Access Only** holds each such permission only over the listed tags; others hold it over everything including untagged. Sources resolve separately and union (so Master Admin is never narrowed). Item matches on **any** listed tag. Resources that cannot be tagged (permission groups, Settings, the tag registry) grant nothing via tags.
- **PERM-6** Tag ownership: Tenant & Identity owns the **tag registry and the grants**; each owning service stores **tag ids on its own rows** (an array column or a service-owned link table) with **no foreign key**. Tag-scoped RPCs are marked Scoped and the handler narrows: list filters; get/update/rename/delete load the item first and check; create ends with an in-scope tag; changing tags needs edit over added tags and `admin.tags.remove` for **removals** (for everyone).
- **PERM-7** Supervisor keys are taggable too (queues, users, attribute assignment) and enforced by the service that owns the data.
- **PERM-8** Data-row/cell permissions for Data Tables are a separate layer (Data Access Rules granted to groups/users, counted only for tag-restricted sources).
- **PERM-9** Every Admin RPC is gated; a mutating RPC with no rule is a security hole; a test proves each rule names a real method; a validation test proves the table is well-formed.
- *Detail:* the complete permission catalogue (every key, on-screen name, taggable and self-service flags) is Appendix A.1 (PCT-1…4); the tenant limits catalogue is Appendix B.

### 6.4 Authorization Profiles and credentials
Stored OAuth/credential profiles used by the Web Request step live in Tenant & Identity; secrets encrypted with `secretbox`; never returned by read APIs.

*Detail:* Appendix E.1 (AP-1…9).

### 6.5 Tenant defaults
Tenant defaults of settings are ordinary tenant settings in Tenant & Identity under reserved keys that no workflow can bind or write.

### 6.6 Tenant deletion
- **DEL-1** Deleting a deactivated tenant fences new intake and writes. Tenant & Identity commits the deletion tombstone and durable tenant.deleted intent before asynchronous cleanup. Recovery preserves this record independently of the tenant data (DR-4).
- **DEL-2** Every data-holding service subscribes (durable consumer `<service>-tenant-purge`) and deletes **its own** data: Postgres via `tenantpurge`, Redis by tenant-prefix scan, files, in-memory state, dead letters.
- **DEL-3** Purges are idempotent and logged with tenant id and outcome; retried (default: after 30 s; parked after 20 deliveries).
- **DEL-4** Anything deliberately not purged (a global billed pool, files on an external server) is a recorded decision.

---

## 7. Interaction intake, routing configuration and Campaigns

### 7.1 Requirements
- **INT-1** TaskInitiator records accepted channel intake before work is routed or a provider effect is initiated (INT-8). The caller supplies direction, destination address and channel/task type. Source address may be empty for withheld or unavailable identity. TaskInitiator derives the optional customer key under INT-11.
- **INT-2** Resolution: `(tenant, channel, address)` → **RoutingRule** (exact match, at most one active per key) → destination. Destination is a **discriminated union**: `workflow`, `queue`, `campaign` (resolved one step further), later `voicemail`, `agent`, `terminal`. **No wildcard or default fallback anywhere.** An authorized direct-to-user destination carries an explicit tenant-owned fallback queue. When the named user resolves to a routable agent, the first offer goes only to that agent. Apply the declared fallback policy for a missing agent, rejection or expiry, preserving the intake identity.
- **INT-3** A **Campaign** is a named, task-type-agnostic container with sparse **per-task-type → Flow assignments** (full replace on set). A task type with no assignment is not serviced. Workflow type (voice/digital) is fixed at creation and enforced against the assigned Flow's type.
- **INT-4** TaskInitiator persists the intake durably **before** publishing and publishes through an **outbox with retry and backoff**; a Task Router or Workflow outage must never prevent an interaction from being received and recorded.
- **INT-5** Publish one logical task.received event per committed intake revision and reuse its event ID on retry. A routed retry can supersede an Unrouted row for the same attempt, preserving task and interaction IDs and publishing a higher revision with a distinct event ID. Observational consumers retain the history but stale revisions cannot regress the current projection. Workflow/IVR acts only on workflow destinations and Router on queue or user destinations. Reporting and Interaction Log retain destination none.
- **INT-6** The **customer key** (`<kind>:<value>`, normalized per kind) is minted once here, never by a workflow; it keys customer-agent history for stickiness on every channel.
- **INT-7** Outbound ANI override per Campaign/workflow; interaction origin recorded (`inbound` / `agent_call` / `agent_text`).
- *Detail:* durable dispatch, record-only and unrouted interactions, required parties and the customer key in full: Appendix H.5 (INT-8…11).

### 7.2 Task lifecycle (system-wide)

```mermaid
stateDiagram-v2
    [*] --> Received: TaskInitiator.CreateTask
    Received --> Processing: destination = workflow
    Received --> Pending: destination = queue
    Processing --> Pending: Enqueue step
    Pending --> Reserved: match committed
    Reserved --> Active: reservation accepted
    Reserved --> Pending: rejected / expired / agent deleted (original FIFO position)
    Pending --> Deferred: DeferTask (queue callback)
    Deferred --> Pending: resume sweep (original FIFO position)
    Active --> WrapUp: EndTask
    Active --> Completed: CompleteTask
    WrapUp --> Completed: CompleteTask or wrap-up timer
    Active --> Transferred: transfer (new linked Task for destination)
    Received --> Abandoned: customer left (pre-queue)
    Processing --> Abandoned
    Pending --> Cancelled: CancelTask
    Reserved --> Cancelled
    Completed --> [*]
    Cancelled --> [*]
    Abandoned --> [*]
    Transferred --> [*]
```

Task Router is the **single system of record** for the Task entity and its legal transitions from `Received`
onward (TaskInitiator creates the row; Task Router defines legality; reporting treats Task Router's events
as authoritative). `Abandoned` (left before reaching a queue) and in-queue abandonment MUST share one
definition for reporting.

---

## 8. Task Router (ACD): domain, algorithm, state machines

### 8.1 Entities
| Entity | Key fields |
|---|---|
| **Agent** | id, status (key), `statusChangedAt`, `attributes` (name → number\|bool), `capacity` (channel → `{ready, max, active, interruptible}`), queue memberships, linked user id |
| **Task** | id, queue, task type (the channel identity), versioned required attributes (editable under a fenced operation), `enqueuedAt` (FIFO key), status, current reservation, assigned agent, interaction id, leg id, disconnect party, disposition, wrap-up timeout, preferred-agent hold fields, metadata (reserved keys protected) |
| **Reservation** | id, task, agent, status (`Offered`→`Accepted`\|`Rejected`\|`Superseded`), createdAt, **expiresAt** |
| **Queue** | id/name, per-channel wrap-up timeout and default disposition, service-level target, post-interaction config, custom-info selection, recording value, button workflow, item tags |
| **Status** | key (immutable identity), id, display name (renameable), item tags. Seed protected machine statuses (Available, Offline, Not Responding and WrapUp) and a removable custom Break. Allow labels to be renamed without changing stable keys or occupancy. Enforce tenant-unique labels ignoring case. Retire custom statuses only once unused, notify clients to refresh, and match only the Available machine status |
| **Attribute** | name, type (`numeric`\|`boolean`; a boolean is **not** numeric) — registry validates the shape of agent/task attribute maps; no partial application on violation |
| **Disposition / group** | id, name, groups; queue and Enqueue-step lists (Add or Replace) |
| **Task type** | id = channel identity for routing, capacity and history; "family" is only the entitlement grouping |

- **ACD-26 Supervisor views and attribute changes.** Router supplies a bounded authoritative dashboard and scope. Filter agents by user visibility and tasks by queue reach, redact sensitive metadata, and derive occupied counts from live channel occupancy independently of the current task page. Reconcile snapshot and revisioned events after gaps. Supervisor set/clear needs agent visibility plus authority over the target user and the specific typed attribute. An administrator bulk-applies one typed attribute by atomic per-agent merge, preserving unrelated values. Bound and deduplicate targets, return per-target outcomes, publish actual changes and re-evaluate matching.

### 8.2 Matching algorithm (normative)
```
agent_can_take(agent, task):                  # all must hold
  agent.status == "Available"                 # Gate 1 presence
  task.queue in agent.queues                  # 2a membership
  capacity = agent.capacity[task.type] exists # 2b channel
  capacity.ready                              # 2c ready flag
  capacity.active < capacity.max              # 2d headroom
  for each (k, want) in task.requiredAttributes:
      agent.attributes[k] exists, same type, equal value   # 2e exact match, no coercion

evaluate_once():                              # trigger on relevant events and repair missed triggers with a bounded scan
  for task in Pending ordered by enqueuedAt asc:           # strict FIFO
      for agent in eligible agents:
          if atomically_commit_match(agent, task): break   # re-validates ALL gates at commit
```
- **ACD-1** Task order is strict FIFO by `enqueuedAt`; a re-queued task (rejected, deferred, agent deleted) keeps its **original** `enqueuedAt`, and a later leg carries the original in the event payload.
- **ACD-2** Selection among eligible agents MUST follow a deterministic, documented rule (default: longest idle); "first one found" is not acceptable.
- **ACD-3** `active` is exclusively system-managed: +1 at match commit; −1 (floor 0) on completion, reject/expiry, or agent deletion. A capacity-config change never resets `active`; lowering `max` below `active` evicts nothing.
- **ACD-4** **Preferred-agent hold:** a task may name a preferred agent (from last-agent history or a variable) and be held for a bounded time; the preferred agent must still pass the static gates (queue, channel, attributes unless told to ignore); a preferred agent is never a way around the queue's rules.
- **ACD-5** **Voice capacity is capped at one live call** per agent unless the tenant enables call waiting. Offer an extra slot only to a currently eligible client that supports call waiting and only for a second live queue call. An unavailable lease or client capability never grants an extra slot.
- **ACD-6** Queue Position re-implements gates 1, 2a, 2b, 2e (and deliberately ignores the transient 1-Available, 2c, 2d). A change to a gate MUST change both and their table test in the same commit. Updating required attributes applies removals before typed additions, so additions win. Authorize the current task/leg and compare its revision. Before matching again, invalidate any unaccepted offer whose eligibility changed through a normal atomic release. Active and WrapUp handling retain their current ownership. Publish the changed revision.

### 8.3 Reservation lifecycle and expiry
- **ACD-7** A match creates a Reservation (`Offered`) with `expiresAt = matchedAt + TTL` (default 30 s). Expiry is enforced by a sweep/timer (default: Redis TTL keys + keyspace notifications) and resolves through **the same atomic path as a manual reject**, tagged with a reason (`declined`/`expired`/`agent deleted`).
- **ACD-8** A manual reject or an expiry sets the agent's status to the system value `Not Responding` (not set on agent deletion) and re-triggers matching; a rejected reservation is never reopened — a new one is created on re-match.
- **ACD-9** **An offer must be durable.** A client that missed the WebSocket push MUST be able to recover the live reservation from Task Router state; delivery (Agent & Presence) is only a notification mechanism and has no replay buffer. For reconnect, list only the current agent’s linked Offered reservations whose corresponding task is still Reserved and whose absolute deadline has not passed. Scoped staff and service reads use explicit authority. Merge the snapshot and live frames by reservation ID and revision and remove replaced or expired cards.

### 8.4 Concurrency and atomicity (INV-20 specialised)
1. Uniqueness on create (agent, task) is atomic check-and-reserve.
2. Capacity mutation is never read-modify-write in application code (use atomic scripts/transactions).
3. Match commit re-validates status, queue, channel, ready, headroom, attributes atomically and refuses (no partial apply).
4. Accept/reject/expire resolution is exclusive and idempotent-safe against races (returns "already resolved").
5. Agent deletion with in-flight work is one atomic step: task returns to `Pending` at its original position, any reservation becomes `Rejected`, exactly one accurate event is published.
6. Multiple matching-engine instances MUST be safe without coordination (a consequence of 3).

### 8.5 Wrap-up and completion
- `EndTask` (Active→WrapUp; agent status → `WrapUp`) stops the channel; `SetTaskDisposition` tags the task from the allowed list; `CompleteTask` (valid from Active or WrapUp) completes and resets the agent to `Available`.
- **ACD-10** The wrap-up timer (queue per channel, task-level override, tenant default→override setting) **auto-completes**, applying the queue's default disposition if none set.
- **ACD-11** The API enforces the allowed disposition list per task; a picker is not the check.
- **ACD-12** `EndTask` records **who ended** the interaction (`disconnect_party`: `far_end`/`near_end`); only a service token may assert `far_end`.
- **ACD-13** Terminal tasks are evicted from Redis after a grace period (default 120 s) so a following leg on the same id can begin; eviction re-checks the task is still terminal.

### 8.6 Transfers, callbacks, direct-to-agent
- **ACD-14** A cold transfer (to a queue or an agent) creates a new linked destination Task and terminally transfers the origin when committed. Direct-to-agent is its own primitive: it begins Reserved, requires an agent record, and bypasses matcher presence/capacity checks. If warm transfer is enabled, reserve a linked consulting leg and keep the origin Active until commit. Cancel or expiry releases the consulting leg and preserves the origin. Require media and browser acceptance tests before exposing warm transfer. For a targeted offer with an explicit fallback queue, rejection or expiry can return the destination leg to that queue. This is separate from explicit consult cancellation, which closes the consult. Fence the original and destination legs and each media action by the transfer revision.
- **ACD-15** **Deferred** state keeps a queue callback's FIFO place while waiting for its call-back time; the sweeper returns it to `Pending` at its original position; defer reasons (registry, free text, system), notes, attempts and sources are recorded; platform faults are distinguished from customer behavior.
- **ACD-16** Task Router publishes the facts Queue Position needs; it does **not** compute position or estimated wait.
- *Detail:* disposition groups, the wrap-up list, the timer layers and fences: Appendix F.1 (DSP-1…6); preferred-agent hold, customer agent history, busy-elsewhere lease, queue facts and queue configuration: Appendix F.2 (ACD-17…25); capacity rules: Appendix D.8.

### 8.7 Durability
Redis owns candidate selection and atomic routing admission. A successful externally observable lifecycle transition MUST have an authoritative versioned durable record or replayable journal entry, with stable intent and dedupe state, before acknowledgement or effect dispatch. Specify the commit protocol, allowed intermediate states, and recovery after a crash between Redis and PostgreSQL. Keep candidate search Redis-only and fence observable state by committed revision. DR-1 reconstructs agents, live tasks and current reservations, deadlines, indexes and occupancy from validated durable state on loss of the routing namespace.

---

## 9. The event bus

- **EVT-1** Subject: `tenant.{tenant_id}.{domain}.{event}`. Suggested streams: `TASK_ROUTER_EVENTS` (task, agent, reservation, call, message, workflow, reporting), `TENANT_IDENTITY_EVENTS` (user, tenant), `SCHEDULE_EVENTS`, `EVENTBUS_DEAD_LETTER`.
- **EVT-2** **Single source of truth for each stream's subject list.** Stream creation that *replaces* the subject list lets a publisher with a stale copy strip other domains from the shared stream (this caused real outages twice). Ensuring a stream MUST **merge** the wanted subjects into the existing list (never strip a domain), and the subject catalog MUST also live in one shared package that every publisher/subscriber imports, with a test.
- **EVT-3** **Day-one improvement: every event carries a stable event id** assigned by the publisher; consumers dedupe on it. (Without it, at-least-once delivery leaves a double-insert window in reporting and wrap-up sync.)
- **EVT-4** Consumers of live state use a bounded-start policy (do not replay the whole history on restart; this once flooded logs with ancient poisoned data), plus stall detection and resubscribe.
- **EVT-5** A failing message is retried with backoff, then dead-lettered (never blocks a stream forever), with operator tooling to list, show, replay and delete, and an alert when dead letters exist. Replays are stamped so other consumers skip them.
- **EVT-6** Core event catalog (carry the listed fields; add additively):

| Domain | Events | Notes |
|---|---|---|
| `task` | `received`, `enqueued`, `accepted`, `ended`, `completed`, `cancelled`, `abandoned`, `deferred`, `resumed`, `disposition.set`, `attributes.updated`, `transfer.initiated/completed/cancelled`, `workflow.started/resolved` | `enqueued` carries `taskId, queueId, taskType, interactionId, legId, status, enqueuedAt, requiredAttributes` (+ preferred-agent fields, `kind`); `completed/ended` carry `disconnectParty`, disposition |
| `agent` | `created`, `status.changed` (key + display name), `capacity.config.updated`, `queues.updated`, `attributes.updated`, `deleted`, `wrapup.timed_out`, `status_registry.renamed` | |
| `reservation` | `created`, `accepted`, `rejected` (+reason) | |
| `call` | `moh_node_elapsed`, `menu_digit_captured`, `audio_prompt_completed`, `digits_collected`, `voicemail_recorded` | Resume triggers for parked flows; carry a **segment id** as idempotency key where re-arming is possible |
| `message` | `chat_message`, `chat_typing`, `sms_message`, `reply_received`, `digital_message` | Transcript sources |
| `user` / `tenant` | `user.created`, `user.deactivated`, `tenant.deleted` | |
| `schedule` | `changed` | Cache invalidation (replicas keep independent ephemeral consumers) |
| `reporting` | `variable.changed` | Reported-variable definitions |

*Detail:* the complete event catalogue (streams, every subject, publishers, consumers, payload minimums), the core-bus signals and every background job: Appendix D.1–D.4.

---

## 10. Workflow / IVR engine

### 10.1 Model
- A **Flow** is a directed node graph with a server-generated UUID identity separate from a renameable display name (a rename never breaks references). Workflow **type** (`voice`/`digital`) is permanent.
- **WF-1** A Flow's terminal outcome is **always an explicit node**: Disconnect, Enqueue, Sub-Workflow (tail call within the type rules), or another catalogued terminal handoff such as callback or voicemail conversion. A node with a continuation continues only through its named exit. **No implicit dead-end fallback**; save-time validation enforces it. (Implicit "enqueue here" was tried and required a breaking redesign.)
- **WF-2** A **hop counter** guards against cycles with no yielding node. Pin a published graph revision when the run starts, including sub-flow revision references. Persist it with the cursor and carry it through retries and recovery. Concurrent edits use expected revisions. Keep referenced revisions available until their runs and wait windows end.
- **WF-3** Steps are offered only to the workflow types that can run them; the **server refuses the save** with a plain sentence. Palette, documentation table and server rule are kept in sync by tests.
- **WF-4 Park/resume.** Steps that wait on the outside world (DTMF, prompt end, MoH segment, voicemail, customer reply, Web Request) **park**: persist a cursor row (`tenant, task` key) holding the current node, all variables, channel/address/interaction id, and **exactly one** pending-event marker (a full replace, never a merge). Resume happens on the specific event; a handler for a task with no cursor, or parked on a different kind, **silently ignores** it. Idempotency by segment id where a re-arm is possible. Do not add cursor columns speculatively.
- **WF-5** **In-queue treatment** is a second, concurrent walk while the task waits; cleared on `task.accepted` so hold audio never bleeds into a connected call (guard on both the workflow side and the media gateway side). The last basic-treatment step MUST be an explicit loop-back.
- **WF-6** Nodes that can fail have an **error exit**; an unconnected failure is narrated in the Interaction Log and recorded in `system.last_error`.
- **WF-7** The engine never performs customer I/O: it calls the Voice Gateway, Digital Channels Gateway, Media Library, Schedule, Queue Position and Task Router through their gRPC clients.

### 10.2 Step catalog (voice / digital availability)
| Step | V | D | Notes |
|---|:-:|:-:|---|
| Initiator (Start) | ● | ● | Entry; In Queue Treatment flag; outbound ANI; callback pre-notification (digital) |
| Audio, Music on Hold, Menu, Collect Digits, Voicemail | ● | | Collect Digits may fill a secure variable |
| Reply Message | | ● | Optionally waits for the customer's next message |
| Queue Info | ● | ● | Position, waiting, EWT into variables; asks Queue Position about the interaction's own channel |
| Queue Stats | ● | ● | Five agent counts; asks Task Router |
| Web Request | ● | ● | See §10.5 |
| Sub-Workflow, Callback, Schedule, Enqueue, Transfer to Agent, Disconnect | ● | ● | |
| Condition, Set Variable, Attributes, List, Log Entry, Time Zone Difference | ● | ● | |
| Data Table | ● | ● | Inline; found / no-match / error outputs |
| Widget Notification | ● | ● | Banner on handling agent's screen; never fails the walk |

Callback alert workflows may use only Condition, Set Variable, Log Entry, Schedule, Queue Info, Queue Stats and Disconnect. Keep a test that the editor palette and the server rules agree.

### 10.3 Variables, expressions, settings
- **VAR-1** Kinds: scalar, reference (agent, queue, workflow, prompt, authorization profile, …), list, attributes, declared types with typed fields, default values. Variable names validated; Set Variable matched to the variable's kind; variables created on save.
- **VAR-2** **Secure** variables are never logged (`****`), sealed with one-time in-memory keys, usable only in Collect Digits and Condition; secure Data Table cells likewise. **Reported** variables are the Custom Information flag. System variables are read-only to workflows.
- **VAR-3** Naming convention: a **dot** = platform-filled fact (`system.attributes`, `system.disconnect_type`, `system.wrap_up_code`, `system.last_error`, last-agent facts, queue-callback facts, direction/from/to); an **underscore** = setting-derived or workflow-set. `system_default_*` tenant defaults are **never** readable or writable by any workflow; `system_override_*` are reserved workflow variables and per-Campaign values. Precedence: **workflow override → campaign → (queue) → tenant default → built-in fallback**; the source is recorded in logs/events; a settings read failure degrades to the fallback, never fails the customer.
- **VAR-4** An **expression language** for Condition and Set Variable (typed, with a rule builder and a Try-it panel in the editor) — required; do not make authors write code.
- **VAR-5** Per-node data-handling choices (number-as-text, 1/0 vs true/false, JSON insertion mode) are **options with a strict default**, never baked in.
- *Detail:* the complete step catalogue with fields and exits, variable kinds and operations, the expression language (grammar, limits, every function), every system variable and every built-in system prompt: Appendix C (WFC, ENQ, VKD, EXP).

### 10.4 Callbacks, schedules, post-interaction
- **CB-1** A queue callback keeps **every workflow variable** the interaction had (secure ones as name-only markers); supports "Call Later" with default/override time, reasons, notes, "call at a date/time" in the customer's time zone, and **alert workflows** triggered when estimated wait or position crosses a threshold (optionally only during open hours).
- *Detail:* Deferred state, attempts, resume sweep, defer reasons, platform-fault classification, callback variables, alert rules and "call at" bookings: Appendix F.3 (CBK-1…17); queue position and estimated wait: Appendix F.5 (QPW-1…17).
- **SCH-1** The Schedule service evaluates weekly hours, holiday calendars, one-off/recurring events and expiring Admin/Supervisor overrides in an IANA time zone (DST-correct: no ambiguity in repeated hours; overnight rules; fractional seconds; invalid zones rejected), serving the Schedule step and callback-closing cutoffs.
- *Detail:* the Schedule service in full (entities, precedence, overnight windows, effective close, open time, cache): Appendix F.4 (SCH-2…17).
- **PI-1** Post-interaction: three triggers (disconnect, wrap-up with codes, voice pre-release survey), each running one or more workflows chosen at Queue, Campaign, tenant default (and the Enqueue step as the most specific level), with `system.disconnect_type`/`system.disposition`. The voice survey holds the caller after the agent leaves and is **fail-open**.
- *Detail:* Appendix G.1 (PIX-1…10).

### 10.5 Web Request, Data Tables
- **WEB-1** One request, one answer; any method; headers/query tables; Basic / Bearer / API key / OAuth Authorization Profile; JSON, text, XML, form, form-data with File Library files, binary, GraphQL, raw; WebSocket message mode; keep status, body, headers and picked values (by path or by searching a list) in variables; exits by status code. All traffic through `egress`; request cap (default 10 MiB). A live walk **parks** while waiting; a post-interaction walk runs inline.
- **DT-1** Data Tables: typed columns, unique columns, secure cells, import/export, tag scope on the table, and row/cell **Data Access Rules**; a table in use by a workflow cannot be deleted (fence).
- *Detail:* Data Tables, the Data Table step and Data Access Rules: Appendix G.2; Web Request, File Library and Secure Destinations: Appendix G.4; Custom Information: Appendix G.3.

---

## 11. Channel requirements

A channel is added by: a **task-type identity** in Task Router, an **adapter** in the right gateway, **provider/credential config** in Tenant & Identity, an **entitlement** entry, a **Routing Configuration** address type, **TaskInitiator intake**, **agent reply delivery**, **transcript events** to reporting, and an **Enqueue-picker/last-agent** integration.

### 11.1 Cross-channel
- **CH-1 Entitlements.** The operator enables/disables each channel family per tenant (inherit/on/off with compare-and-swap revision); enforced server-side at intake, direct enqueue, task-type registration and configuration; refused while in use; no force-disable; unavailable checks refuse new admission.
- **CH-2** Operational pickers show only channels that are enabled **and** configured; previously saved unavailable selections stay visible with a repair warning.
- **CH-3** Conversations (chat, SMS, email, WhatsApp, custom) are **persisted**; transcripts flow to Historical Reporting by event; agent reads of a conversation verify task ownership; sends require ownership of an Active/WrapUp task and the exact recipient/sender pair of an inbound message.
- **CH-4** Provider credentials: tenant-owned, encrypted at rest, never returned by read APIs, resolved by service-token RPC only (never a REST route), immutable account identifiers.
- **CH-5** Authenticate each provider delivery before processing. Use a provider signature where supported and verify account, destination and replay identity. If a provider supports neither signature nor header credentials, a scoped rotatable bearer URL is a documented legacy exception requiring explicit approval, tenant binding, replay controls, and end-to-end validation (DCH-8).
- **CH-6** Outbound provider calls: bounded deadlines, no redirects where unsafe, success requires protocol success **and** a provider id; no echo of customer text or secrets in diagnostics.
- *Detail:* dial plans, routing, messaging, e-mail and widget configurations: Appendix E.7; chat, SMS, e-mail, WhatsApp and custom API channels: Appendix E.8.

### 11.2 Per channel
| Channel | Requirements |
|---|---|
| **Voice** | See §11.3 |
| **Web chat** | Embeddable widget script (`data-widget-id`), configurable widget (questions, visitor-id recipe), customer WebSocket, two-way agent chat, typing indicators, system messages with tenant-configurable wording, comfort messages and an agent idle timeout (terminate or transfer to a flow), stored transcripts + download, chat display name (tenant default format, self-service permission) |
| **SMS** | Provider webhook intake; agent reply and new outbound (separate permission); durable transcript outbox (publication recorded with the message so nothing is lost or duplicated on restart); last-agent facts |
| **Email** | Poll tenant IMAP mailboxes (bounded pages, size limits, MIME traversal limits, charset handling); thread by `In-Reply-To`/`References`; a follow-up continues the in-flight Task; agent reply over SMTP with threading headers; **day-one:** distributed (not single-instance) poller ownership |
| **WhatsApp** | Meta Cloud API, tenant-owned encrypted credentials, signed account-bound webhook, durable inbox/outbox, assigned-agent text replies within the 24-hour window; templates and attachments are out of scope (§21) |
| **Custom API** | Authenticated JSON webhook, durable conversations, guarded HTTP JSON reply; named task types share one entitlement |
| **Telegram, X DM** | Identifiers reserved; adapters optional (§21) |

### 11.3 Voice requirements

The staged local acceptance for inbound call admission and offer withdrawal is defined in [Proposal 3.1](V2_IMPLEMENTATION_PLAN.md#local-voice-queue-admission). The complete Agent handling and media requirements follow below.

- **VOX-1** The media gateway owns a single provider connection and a **per-call correlation record** (state: `parked` → `dialing` → `bridged`; callback `dialing_agent_for_callback`/`dialing_customer`; `survey`) in Redis, keyed by call uuid with a tenant+task index. It never decides routing and never reads tenant config; when it needs a decision it **asks the owner** (survey = the model).
- **VOX-2 Provider interface.** One interface (play, collect, bridge, hangup, record, transfer, monitor) implemented by a FreeSWITCH/ESL adapter and optionally a hosted provider; a missing capability on one provider is refused with a clear error, never silently ignored. For a hosted connector, derive tenant from the verified provider account, event context and observed destination. Validate the selected adapter binding before accepting or answering the call. Record and fence the logical answer/connect operation, and reconcile an ambiguous provider result before retrying.
- **VOX-3** Inbound call → park → `TaskInitiator.CreateTask` → (workflow and/or queue) → reservation accepted → originate the assigned agent leg with caller identity → agent answers the telephone leg → verify it matches the reservation and bridge → wrap-up → complete. The gateway is the only component that sees who hung up and reports `disconnect_party`. For a manual dial, record a stable client operation and its outcome before/after originate. Double submission reuses the same intent. Distinguish recorded intake, failed setup and completed contact. Generated telephony configuration binds inbound DID to the tenant. TaskInitiator resolves the destination through Routing Configuration. Migrate any legacy switch-level destination override to an explicit tenant routing rule. Verify any existing intake matches the intended binding before treating it as success.
- **VOX-4** Agent endpoints are **browser WebRTC softphones**; a browser **never dials or moves a call itself** (dial-plan context rejects browser-dialed calls and REFER); all call movement is orchestrated by the gateway with **Dial Plans always enforced** (except listen/coach/barge).
- **VOX-5** Callbacks: convert a waiting call into a callback; dial the agent first for a queue callback. Voicemail return is a separate recipient-first path with a bounded agent connection wait, never leaving a caller parked in silence while an agent's phone rings; on failure, retry/defer rather than orphan a leg; never re-dial on restart for an already-completed callback. Queue voicemail only after a finalized recording is durably saved and correlated to its segment. Carry the original interaction across conversion. Default a return call to the recorded caller identity. A number override requires one authorized operation with reason, verified current assignment, validated dial policy, and auditable effect intent. Reconcile an unknown attempt before dialing again.
- **VOX-6** Recording: hierarchy enforced by Task Router resolution (Enqueue step/workflow override → campaign → queue → tenant default → built-in); **Secure Pause** (bounded seconds) masks recording only; one stable capture identity per recorded handling segment; coaching not recorded, barge recorded.
- **VOX-7** Protected DTMF: collected by a one-shot-key sealed path so secure digits never exist in clear in the platform; refuse the insecure path for a secure variable.
- **VOX-8** Monitoring: listen, who-is-talking lamps, coach (agent only), barge (both), optional agent notice; several supervisors per call; every other supervisor sees who is monitoring; gateway requires the tenant's permission and re-checks.
- **VOX-9** Supervisor phone with a **phone lease** (so it cannot collide with the same person's agent phone; busy-elsewhere blocks new offers), keypad, hold, blind transfer; call waiting when enabled.
- **VOX-10** Teardown rules: a state that outlives its task (the survey hold) must be taught to every generic cleanup path (`task.*` handlers, reconcile). Reconcile on restart re-arms timers and closes out orphaned channels. Verify live inventory and channel role, queue/task leg, and operation generation before adopting a correlation. A missing Redis entry cannot establish that a live channel is parked or safe to dial. Hold or declare interrupted ambiguous calls under a bounded reconciliation policy.
- **VOX-11 FreeSWITCH recipe lessons**: set `park_after_bridge=true` on **both** legs before pulling one out of a bridge (else the other hangs up); `uuid_transfer … conference:<name>@default inline` for conferences; shape-check leg ids before building commands; ICE-candidate filtering must be relaxed for Docker-hosted browsers; ship the English voice prompts in the image; gateway names must use the real composite name, not a bare UUID; outbound-route regexes validated on save.
- **VOX-12** Telephony administration (SIP domains, extensions, DIDs, trunks, SIP OPTIONS keepalive for NAT-mapping drift) is an **operator control plane**, not a tenant feature (§12.1). Inbound is more fragile than outbound; build the keepalive and an inbound debugging checklist.
- *Detail:* recording and Secure Pause, secure variables and protected digit collection: Appendix G.7; monitoring, supervisor phone, lease and call waiting: Appendix H.2.

---

## 12. Administrative requirements

### 12.1 Platform operator console
- **OP-1** Operator surface separate from tenant admin: tenants (wizard: sub-domain, first user, SIP domain, trunk, DID), deactivate/reactivate/delete, **size limits**, **feature switches** (Quality Management; pre-ticked for new tenants), **channel entitlements**, voice providers/hosted account, trunks/extensions/DIDs/dial plans/SMS numbers, TTS key, dead letters, active calls, event stream.
- **OP-2** **Day-one improvement:** per-operator authentication with audit. Operator writes that tenants must not self-grant (channels, limits) require both a service identity **and** a separately provisioned operator credential; an empty expected credential refuses every write.
- **OP-3** Operator extension lookups and platform-to-backend calls are authenticated.
- *Detail:* operator console backend, screens, event stream and the authenticated extension lookup: Appendix H.5 (OPC-1…8).

### 12.2 Tenant administration — page and object inventory
Every item is gated by catalog permissions + tag scope (§6.3) and each owning service enforces its own rules.

| Area | Objects |
|---|---|
| People & access | Users (independent workspace access), Permission Groups, Tags, Authorization Profiles |
| ACD vocabulary | Queues, Statuses, Attributes, Dispositions (+groups, wrap-up defaults), Defer Reasons/Lists, Task Types |
| Entry points | Campaigns, Routing, Resources, Dial Plans, Chat Widgets, Email Configurations, WhatsApp, Custom API |
| Workflows & content | Workflows (visual builder), Prompts, System Prompts, Files, Secure Destinations, Variables, Custom Information, Data Tables, Data Access Rules |
| Time | Schedules, Schedule Profiles, Weekly Hours, Holidays, Holiday Profiles, Events |
| Agent experience | Layouts (+defaults), Agent Buttons, Banners, Connectors, Shared Contacts, Contact Directories, Login Messages |
| Settings | System Defaults (searchable), post-interaction defaults, wrap-up defaults |
| Observation | Interaction Log |

### 12.3 Referential integrity (REF)
- **REF-1** Allow authorized deletion or deactivation of an item in use when the result remains valid. The owner checks every relevant holder, including other services, and protects the decision through commit. Remove optional associations atomically. Deleting an ordinary permission group, including the last ordinary group, removes its contributions and leaves each user's account permissions and remaining group grants intact (PERM-4). Never copy deleted grants onto accounts or reinstate implicit privileges. Block a broken dependency with `FailedPrecondition`, identify the authorized prerequisite and refuse an unverifiable check with `Unavailable`. Apply the same rules to soft deletion. For workflow retirement show authorized direct and transitive dependants and queued or parked versions. Require migration or unlinking of required references first. Live pinned runs block retirement.
- **REF-2** Saving a configuration may only name things that exist and are of the right kind; the saving service asks the owner on **create and update**.
- **REF-3** Enforce, do not merely offer: if a screen narrows the choices, the API refuses the rest.
- **REF-4** Maintain a **delete matrix** (every delete path and whether it is fenced); a delete path without a fence is a known gap, never a design.
- **REF-5** Test each holder and every equivalent write path. Allow unused objects and safe removal of optional associations. Verify remaining rights and dependencies. Reject missing or unavailable checks, broken required references, nonexistent targets on create or update, and stale decisions after concurrent changes. Name the blocking prerequisite and leave state unchanged on rejection.
- **REF-6** The one deliberate exception: **open Quality Management work** blocks deleting a queue/agent/user with a message naming how many and whose; an admin holding a dedicated permission may override; the owner asks QM to discard the open work *before* deleting; submitted evaluations are never touched; an unreachable QM refuses even the override.

### 12.4 Default + override settings
Define each such setting **once** (key, type, label, description, bounds, built-in fallback, group); everything else derives: the tenant default name, the override name, validation, the Admin Settings page, the reserved variable on the Variables page, and the Campaign System Overrides section. Tenant-only choices (no override) are supported. Reference settings: queue-callback times and alert thresholds, time zone, wrap-up timer, chat display-name format, call-recording family (enabled, secure pause enabled, seconds), allow call waiting, allow multi-workspace sign-in, maximum idle minutes. Tripwire tests cover the catalog, permission rules and the workflow side.

### 12.5 Tenant limits
Every tenant-facing size/capacity limit (counts, text lengths, bytes, uploads, imports/exports, storage, pages, complexity) is a registered entry (area, purpose, unit, default, minimum, safe ceiling, meaning of zero) editable only by the operator; the **owning backend enforces it**; lowering preserves existing data; transports, consumers and UI hints stay consistent. A generated catalog doc is produced from the code.

### 12.6 Naming and screen conventions
Administrators see only on-screen names; a maintained map (terminology doc) ties each to its system value and tests fail when a catalog entry has no row/help text or help text leaks a programming key. GUI conventions are mandatory (§13).

---

## 13. Workspace (browser app) requirements

### 13.1 Common
- **GUI-1** **Save/Cancel are always on screen without scrolling** (modal footer sticky; staged list edits use a fixed floating bar; full-page forms a fixed action bar).
- **GUI-2** Staged changes highlighted green; clickable names open the edit dialog; setting values lower-case (`on`/`off`); inputs type-restricted (digits only for whole numbers; drop-down for fixed choices); **every drop-down is type-to-find**; `*` wildcard filters; reorderable and assign-all pickers.
- **GUI-3** Use one switchable help component with hover, keyboard and touch access. Maintain the [per-interface behavior, labels and help contract](Workspaces/V2_INTERFACES.md) with every UI change. Support en-US and fr-CA for authored text, including accessible names, hints, status and field labels. Keep identifiers, user data and protocol values intact.
- **GUI-4** Responses are lowerCamelCase; clients never send tenant ids as authority.
- **GUI-5** Every async/stateful flow surfaces meaningful transitions in the UI or console (registration status, call phase, reconnect).
- **GUI-6** Browser debug exports MUST NOT retain passwords or request payloads.
- **GUI-7** A WebSocket client MUST survive a failed ticket request (retry with backoff), idle proxy timeouts (heartbeat shorter than the ingress idle timeout), and show "disconnected — data may be stale".
- *Detail:* every administration and workspace page with its permission and the layout widget catalogue: Appendix D.5–D.7.

### 13.2 Per workspace (minimum)
| Workspace | Requirements |
|---|---|
| **Agent** | Status; **durable** offer handling (re-read reservations from the server, not only from the push); accept/reject; softphone (answer, hold, mute, keypad, cold transfer, call waiting); channel conversation panes (chat/SMS/email/WhatsApp); wrap-up with enforced dispositions; history with transcripts; contacts/directories; custom-information panel; buttons/banners; sound alerts; own quality feedback; callback controls gated by permission. Closing a call must stop the audio; a caller hanging up during an offer must clear the card |
| **Supervisor** | Real-time Users and Queues from the tenant broadcast, scoped by tag; Home; monitor/listen/coach/barge; supervisor phone; attribute assignment (scoped); Interaction Log; directories; login messages; layout assignment |
| **Quality** | Interactions, Review (recording + normalized messages), Evaluations, Scorecard builder (versioned, weighted, critical questions, per-channel questions, pass mark), Reports + CSV, Assignments/sampling, Disputes, Coaching |
| **Reporting** | Queue stats, Agent stats (interval rollups, service level), Interaction search, transcripts (.txt/.csv), custom-information columns/filters |
| **Admin** | §12.2 |
| **Tenant portal** | Resolve the tenant from the sub-domain; link only to permitted workspaces; **must retain the sign-in on sub-domains** (cookie fallback where `Domain=` is refused) |

### 13.3 Layouts
Agent and Supervisor workspaces are widget canvases on a grid; precedence **Agent > Supervisor > Admin-assigned > System default > built-in**; the agent's own layout counts only while they hold the customize permission (kept, skipped when revoked); given layouts are **copies tied to the person**; locks, company default, reset-to-default, export/import, share links, template limits and usage; force-reload message to a person.

---

## 14. Reporting, quality management and observability

- **REP-1** Historical Reporting durably records accepted domain events. Keep distinct interaction and immutable task-leg facts, including intake for IVR-only and unroutable interactions. Publish ready-state rollups at 15-minute, hourly and daily intervals with explicit cohorts and metric versions (HRP-1/2).
- **REP-2** Reporting reads enforce current tenant and operation scope. Agents read only qualifying handled work. Authorize delegated workload reads individually. Use stable cursors at the correct grain, bounded time windows and result sizes, and consistent list/detail access checks (HRP-3).
- **REP-3** Custom-information values: stored only when SET/cleared, partitioned by month, "not set"/"(default)" decided at **read** time.
- **QM-1** Per-tenant paid feature asked on **every call** (fail closed). Versioned, tag-scoped scorecards; evaluations pin a version; server-side scoring; annotations (voice as ms offsets, text by message); assignments with random sampling; feedback sharing, agent view, disputes; coaching follow-ups; aggregate reports + CSV. Reads recordings/transcripts only through their owners.
- **LOG-1** The **Interaction Log** tells one plain-English story per interaction (decisions and failures, not every node) built from events plus explicit entries services publish; 90-day retention; permission-gated; includes failures that took (or would have taken) an error path; sensitive text never copied in.
- **TRC-1 Structured logging and debug tracing.** Each service emits structured operational logs using `DEBUG`, `INFO`, `WARN` and `ERROR` severity. The default threshold is `INFO`, and operational warnings and errors remain visible when debug tracing is off. Use the shared tracer for diagnostic records at `DEBUG`. Its process-level verbosity is cumulative: Off/0, L1 lifecycle milestones, L2 operations and retry decisions, L3 bounded per-event or execution detail. `TRACE_LEVEL` configures startup verbosity and `--trace-level` overrides it. Configure the sink to accept `DEBUG` when tracing is enabled. Carry safe request, tenant and interaction/task/leg identifiers where applicable, with stable operation and outcome codes. Redact credentials, secure digits and customer content before emission or buffering at every level, including L3 and downloadable debug exports. Maintain a per-service instrumentation map and verify level filtering, precedence, baseline warnings/errors and redaction.
- *Detail:* Interaction Log in full: Appendix H.4 (ILG-1…12); Historical Reporting: Appendix H.4 (HRP-1…5); Quality Management: Appendix H.3 (QMG-1…16).

---

## 15. Security requirements (including day-one improvements)

| ID | Requirement |
|---|---|
| SEC-1 | TLS everywhere: edge (Gateway ingress) **and** service-to-service (mTLS or equivalent) |
| SEC-2 | **Per-service identity** for service tokens (callee knows which service called and authorizes per RPC); shared secrets rotated via a secrets manager |
| SEC-3 | Per-operator authentication and audit for the operator control plane |
| SEC-4 | Signed, account-bound inbound webhooks for every provider |
| SEC-5 | Platform-operator privilege for signing-key rotation/retirement and tenant creation. Test that an ordinary tenant administrator and unauthorized workloads cannot invoke these operations. Confirm verifier overlap before switching signers. |
| SEC-6 | Edge rate limiting and per-tenant quotas at the Gateway |
| SEC-7 | Egress guard on all workflow/outbound HTTP |
| SEC-8 | Secret handling: encrypted at rest, redacted in logs, never in events; secure values sealed; recordings Secure-Pausable |
| SEC-9 | Token-ticket hygiene: tickets never logged; raw upstream errors never logged |
| SEC-10 | Password-attempt throttling, session revocation, idle limits |
| SEC-11 | Retention policies for logs, transcripts, recordings, phone numbers in reporting |
| SEC-12 | Dependency vulnerability scanning in CI |
| SEC-13 | **A distinct Postgres role per service**, each granted only its own tables, so the table-ownership boundary (INV-4) is enforced by the database and not only by review. Credentials short-lived or issued per service (for example SPIFFE/SPIRE-style), with rotation |
| SEC-14 | Every external WebSocket upgrade ticket is short-lived, audience-bound and single-use across replicas. Consume it atomically at the edge and authenticate the internal hop separately (GWY-2). |
| SEC-15 | **Key management and rotation for stored credentials**: re-encryption tooling and a rotation procedure for the `secretbox` key; losing or rotating it must not strand every stored provider/mailbox credential |
| SEC-16 | **Rate limiting in front of every public endpoint** (provider webhooks, widget, chat WebSocket) before first public exposure; local port-forwards bind to loopback, never `0.0.0.0` |
| SEC-17 | **A durable, tenant-visible access audit** for reads of recordings and conversations (who opened what, when), not only a log line |
| SEC-18 | Workspace credentials and session secrets stay in host-only Secure HttpOnly cookies. Require CSRF protection for state-changing requests and a one-use, tenant- and audience-bound handoff code (SES-7). |
| SEC-19 | Shared, replica-safe limiters for login, switch and admin-password attempts (not per-replica in-memory) |
| SEC-20 | No default credentials on the telephony link (ESL password) and least-privilege service accounts for operator backends (no blanket read/write on Secrets) |
| SEC-21 | Operator-visible streams (raw call events across tenants) require per-operator identity and an audit of who watched |
| SEC-22 | Operator actions on tenants (feature switches, channel entitlements, limits) are **stored as an audit trail** (who, when, old→new), each with its **own credential** rather than reusing another feature's secret |
| SEC-23 | Retention, redaction and data-handling policy for customer free text (chat/SMS/email bodies, transcripts, event payloads, phone numbers in reporting) **before real customer traffic** |
| SEC-24 | **Telephony credentials:** never return a SIP password to an unauthenticated or non-owner caller; give each user their own registration credential (short-lived or derived), encrypt stored trunk/extension secrets at rest, and record the unavoidable limit that provider-side gateway config files may hold a secret in the clear because the switch cannot decrypt at load |
| SEC-25 | **Network-level egress control:** Kubernetes NetworkPolicy (or equivalent) in addition to the application-level egress guard, so a bug in the guard does not reach internal addresses; per-host rate limit and circuit breaker for workflow web requests |
| SEC-26 | **Card-data (PCI) scope assessment** before secure DTMF or secure web sending carries real card data; digits collected before secure handling existed must be backfilled/redacted in reporting; chat/SMS bodies are not protected by secure variables, so decide a policy for card numbers typed into text channels |
| SEC-27 | **Secure-variable keys survive restart and scale-out:** per-interaction keys must not live only in one process's memory (a restart strands parked secure values; a second replica cannot open the first's values) |
| SEC-28 | **Content and credential storage:** per-tenant encryption of stored file contents and a malware/content-type policy for uploads; secrets typed into a workflow step are stored encrypted or disallowed in favour of Authorization Profiles; a rotated OAuth refresh token is **persisted**, not kept only in memory |
| SEC-29 | Enforce a documented maximum revocation delay for human REST, delegated RPCs and live streams (starting maximum 10 s). Revalidation includes tenant and user status, session lifetime, and authorizations relevant to the operation. Authorization becomes unavailable if fresh evidence cannot be obtained within the bound. |

---

## 16. Non-functional requirements and starting defaults

| Area | Requirement |
|---|---|
| **Scale** | Every service runs multi-replica; stateful ones use external coordination (Redis, row locks) or documented single-owner designs; no correctness dependence on a single matching-engine instance |
| **Bounded everything** | Bounded WebSocket write queues, IMAP pages, message sizes, request bodies, table operations, pagination, goroutine pools; shutdown joins workers |
| **Hot-path latency** | Matching reads Redis only; no Postgres call in the match loop |
| **Resilience** | Durable offers and effects, backoff and dead-letter parking, service-aware backups, fenced recovery and restore drills ([Appendix I](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md)) |
| **Consistency** | Cross-service fences are check-before-write, not distributed transactions; races re-checked at runtime admission |
| **Idempotency** | Purges, rollups, enqueue dedup, event consumers (EVT-3) |
| **Operability** | Health/readiness, jittered refresh loops, dead-letter alerting webhook, image-digest verification on deploy |
| **Time** | All times UTC internally; every user-facing time/booking carries an IANA zone |

**Starting defaults:** reservation TTL 30 s; recovery sweep ≈1 s; terminal-task Redis grace 120 s; verifier key refresh ≈2–2.5 min jittered; event retry 1 s→30 s, dead-letter after 100 deliveries, 30-day dead-letter retention; tenant purge retry 30 s, park after 20; Interaction Log retention 90 days; post-call survey hold limit 15 min (workflow survey timeout 10 min); button-away limit 10 min; Web Request body cap 10 MiB; IMAP pages of 50, raw mail ≤10 MiB, text ≤1 MiB.

---

## 17. Recommended build order

Ordered to avoid costly retrofits. Each step has an exit gate.

| # | Step | Exit gate |
|---|---|---|
| 0 | Appendix I foundations, recovery objectives and deployable inventory, repo layout, `buf` proto pipeline, CI, dedicated k3d/K3s manifests, infra (Postgres with the two-role pattern, Redis, NATS JetStream), verification of running image digests | First tenant-scoped service deploys in the dedicated V2 cluster. RLS isolation passes as the runtime role. Provider-safety preflight passes. |
| 1 | Foundation libraries (§5): `config`, `health`, `trace`, `redact`, `pgtenant`, `jwtauth`/`tenantctx`, `eventbus` (+dead letter), `permissions` catalog + `permcheck`, `tenantpurge`, `refcheck`, `itemtags`, `secretbox`, `egress`, `settings`, `tenantlimits` skeletons | Library tests incl. purge-coverage and permission tripwires |
| 2 | **Tenant & Identity**: tenants, users, login, JWT + rotation, permission groups/Master Admin, tags, first-user atomic path, sessions | Concurrent first-user test; Master-Admin tripwires |
| 3 | **API Gateway** (REST mapping, token checks, WS tickets) | Browser-callable login |
| 4 | **Task Router** (Redis + durable routing revisions, Lua-atomic ops, matching, reservations, statuses/attributes/queues, wrap-up) + **Agent & Presence** | Concurrency tests (double-accept, expire-vs-accept, agent delete) pass |
| 5 | **Admin Workspace** (users, permissions, queues, statuses) + **Agent Workspace** (status, durable offers, wrap-up) | Scenario: enqueue by API → offer → accept → wrap-up → complete |
| 6 | **TaskInitiator + Routing Configuration + Campaigns** | Every intake goes through `CreateTask`; outbox survives Task Router outage |
| 7 | **Historical Reporting** + **Interaction Log** (subscribe to everything from the start) | Reports reproduce a scenario; log reads as a story |
| 8 | **Digital Channels Gateway**: web chat → SMS → email (adapter pattern; entitlement hooks present) | Each channel end to end with transcripts |
| 9 | **Schedule**, **Media Library**, **Workflow/IVR** (digital steps first; park/resume; variables; expressions) | Flow branches on data/time and queues |
| 10 | **Operator console + Voice Gateway + FreeSWITCH**; voice steps; softphone; recording; callbacks | Real inbound call, IVR, bridge, wrap-up |
| 11 | Governance completion: full tag scope, referential fences everywhere, limits UI in the operator console, layouts/settings system, terminology/GUI-conventions tests | Delete-matrix has no unfenced path |
| 12 | Supervisor Workspace, monitoring, supervisor phone, call waiting | Walk with real browsers on a real-media call |
| 13 | Quality Management + Quality Workspace + Reporting Workspace | |
| 14 | Extended: WhatsApp, Custom API, Data Tables/Access Rules, Web Request/Authorization Profiles, secure DTMF, agent buttons, contacts, custom information, post-interaction/survey | |
| 15 | Verify hardening and recovery in a production-like environment. Implement controls before exposing each affected boundary. | SEC-1…29 and Appendix I release gates pass |

---

## 18. Hard-won lessons: mistakes not to repeat

Each is expensive to discover late. Group by theme. This list is the short version; **§22 is the
detailed catalogue** of recurring defect classes (D-1…D-26) and per-area pitfalls mined from the
code-review corpus, and every class there is also a design requirement for the new build.

**Isolation and data**
1. **RLS silently no-op'd** because every query ran as the superuser (INV-3). Prove isolation with a live cross-tenant read as the runtime role.
2. A new table without a runtime-role grant fails only at runtime (`42501`); a new service RPC registered but not mounted on the gateway 404s every REST call. Add both to the checklists/tests.
3. "Allowed only if nothing exists yet" rules (first user) need an atomic decide-and-insert and a concurrent test.
4. Test suites run against a shared/live Postgres have deleted live signing keys; tests use a disposable database or an unreachable DSN.
5. Redis-only state is lost on restart; creation must block on the durable write.

**Events**
6. A service's stale copy of a stream's subject list **stripped other domains** after restart (twice). One shared catalog (EVT-2).
7. A restart replayed the whole event history and flooded logs; a redelivered event Nak'd forever in an unthrottled loop. Bounded starts, backoff, dead-letter.
8. At-least-once without event ids leaves a double-insert window (EVT-3).
9. An event the handler "has no opinion on" must be a silent no-op.

**Auth and sessions**
10. Services that cached the signing key once at startup locked out the whole platform on any key change; two manually distributed keys (JWT, ticket) went stale on every restart. Refresh with jitter, share via Redis.
11. A multi-workspace sign-in overwrote the shared cookie; browsers refuse `Domain=.localhost`, so tenant sub-domain logins failed until a cookie fallback existed. Design sessions up front (TOK-3).
12. A 401 between internal services deserves its **own narrow secret**, not an auth exemption.

**Routing and ACD**
13. An offer delivered only over WebSocket was lost when the socket was down or the ticket key had changed ⇒ "assigned but invisible" calls that expired into Not Responding (ACD-9).
14. A `ready` toggle that does nothing, a callback task typed `callback` that no agent could match, a task whose phantom enqueue consumed capacity after the caller hung up — define each flag's semantics before building the UI.
15. Completed tasks lingering in Redis made supervisors see ghost assignments (ACD-13).

**Workflow**
16. Implicit dead-end routing → breaking redesign (WF-1). Never reintroduce.
17. A digit pressed during a plain prompt was captured by the **next** node's input; a hold-music walk bled into a connected call (WF-5). Guard both sides.
18. Park cursors must be a full replace; at most one pending marker; ignore events for tasks parked elsewhere (WF-4).
19. Secure values keyed by task id alone were destroyed by another tenant's task with the same id: key by tenant **and** task.
20. Schedule bugs cluster around DST, overnight rules, fractional seconds, invalid zones, host-dependent zones — property-test the evaluator.

**Voice**
21. Pulling a leg from a bridge hangs up the other unless `park_after_bridge` is set (VOX-11); real-media and real-NAT paths hide whole bug classes (silent audio, ICE rejection, missing prompts in the image, wrong gateway name, caller ID 0000000000). Test against real FreeSWITCH early.
22. Generic teardown ("task terminal ⇒ kill legs") is wrong for any state that outlives its task (VOX-10).
23. Inbound calls are more fragile than outbound (NAT mapping drift) — build the keepalive and checklist.
24. A callback re-dialed a real number on every restart; a callback dial-back left the customer in silence. Idempotent, reconciled call actions.

**Permissions and admin**
25. Wildcards were tried and dropped; expand the catalog at source (PERM-2/3).
26. Two sources of truth for "may this user enter this app" let UI and login disagree; one grant model, and a loud failure for the legacy path.
27. Adding a permission to the Default group handed Agent Workspace to everyone existing — migrate existing users to explicit copies first.
28. Tag scope retrofitted in passes touched every service — design it once (PERM-5/6).
29. `ListTags`-style read-only catalogs needed by every admin user are an explicit, commented exception to gating.

**Deploy and ops**
30. A local container runtime can serve a stale image for a reused tag: deploy under a fresh tag each time and **verify the running digest**.
31. `kubectl rollout restart` does not re-read an edited manifest; applying the wrong manifest variant silently targets the wrong environment; a new env var in a manifest does not reach a live Deployment through an image-only update script.
32. A port-forward/proxy that dies on pod restart, a database-only dependency on a compose stack that stops — keep operator backends deployed like services.
33. Frontend: a new dependency vulnerability scan, debug exports leaking secrets, and a WebSocket that never reconnects after a ticket failure were each found only in review — put them in CI/checklists.

**Design and product-shape lessons (from the closed-gap history)**
34. **A display string used as a primary key cannot be renamed.** Statuses were keyed by their own name, so a rename meant delete-and-recreate and orphaned agents; the fix was an immutable key, a stable id and a renameable display name (carried alongside the key in events). Give every renameable registry entry an immutable identity from day one.
35. **Decide the naming convention before the first variable exists.** Mixing `system_*` and `system.*` styles for built-in variables forces a later migration that rewrites saved workflows. Fix the dot-vs-underscore rule (platform-filled vs setting-derived) up front.
36. **No authorable no-ops.** A "queue callback" checkbox compiled to a Disconnect placeholder and silently did nothing; a per-channel `ready` toggle changed nothing in matching. Anything an administrator can set must compile to real behavior or not be offered.
37. **One authority per decision.** An operator-side per-DID override and the tenant's Routing Configuration both claimed to know where a DID goes and diverged. Remove the second authority rather than reconciling.
38. **Tenant deletion must be tested end to end, not assumed.** Agent & Presence and the Voice Gateway were never subscribed, leaving hundreds of orphaned Redis keys, correlation records, live legs and recording files; files on an external origin were not removed. Per-replica local state (in-memory metadata, held encryption keys) must be purged **on every replica**, so purge uses per-process retained-history delivery, not one shared competing consumer.
39. **A lookup endpoint that returns credentials is a credential leak.** An operator-console "lookup extension" route answered anyone who knew an extension number with its domain and plaintext SIP password, so anyone could register as the agent and receive their calls. Credentials are returned only to the authenticated owner, for their own tenant; prefer per-user, short-lived or derived credentials (see §15 SEC-24).
40. **Isolate workspace credentials by origin.** Use host-only Secure HttpOnly cookies, CSRF protection and one-use handoff codes (SES-7). Test attempts to use a code from another tenant or origin.
41. **A gateway that predates a proto change drops new fields silently** (an agent-call request lost its `origin` field and failed as an ordinary 400 instead of a forged-request refusal). Every gateway/proxy must be regenerated and tested for every exposed field; add a contract test that round-trips each field through the gateway.
42. **Bound reporting by scope *before* the row cap.** Hidden evaluations consumed a reviewer's report allowance; large tag-scoped reports scanned full directories and downloaded whole recordings. Apply the reviewer's reach in SQL before any limit, aggregate in the database, resolve owner tags in bounded batches (default 256 ids), and stream media in bounded ranges (never assemble a whole blob in a server or browser).
43. **Design editors around the real thing.** The layout designer drew static wireframes and approximate row heights, so what people built did not match what they got; the fix was drawing the real frame at the real scale. A builder that previews something other than the runtime will mislead.

---

## 19. Engineering process requirements

Adopt these from day one (create a `PROJECT_RULES.md` from this table and keep it current).

| Practice | Requirement |
|---|---|
| Living **data-flow map** | Any new/changed service, endpoint, gateway or event updates one document of "what talks to what" in the same change |
| **Gaps registry** | Every deliberate shortcut is recorded (with a closed-gaps history) in the same change |
| **Known-issues registry** | Operational quirks, symptom-first (symptom / cause / fix), with a resolved section |
| **Progress doc** | Status table + To-Do + dated changelog, updated in the same change as a milestone |
| **Per-service architecture docs** | Written for a future fresh build: ownership, domain model, state machines, contracts, hard-won lessons |
| **API-1 · Swagger and Postman** | Every V2 HTTP operation must appear in [OpenAPI 3.1](../postman/openapi.json) and the [Postman reference](../postman/ProjectPoutineV2.API.postman_collection.json). Use matching business-purpose tags and folders. Keep affected scenario collections runnable in order on a disposable tenant using chained variables. Separate destructive and alternate actions. |
| **Onboarding checklist for a new service/app** | README, flow-map row, deploy loops, overview table, tenant-purge subscription |
| **Target discipline** | Say which deploy target a change affects; change both or explain why one |
| **Live-test cleanup** | After a smoke/live test, find and clear anything left running, retrying or stuck |
| **Traceability** | INV-15 for every new feature |
| **Tripwire tests** | Permission catalog/Master Admin; permission rules name real methods; purge coverage; terminology/help text; settings catalog; step table vs palette; delete fences |

### API-1 acceptance

For additions, changes, deprecations and removals, the implementation and
[API documentation](../postman/README.md#maintain) must ship in the same change.
Include gateway, direct, private, operator, webhook and optional profile routes.
Keep private contracts restricted to their intended callers. Documentation
never authorizes public exposure or production testing.

Each operation needs a stable operation ID, purpose and descriptions in English
and Canadian French, caller permissions and prerequisites, authentication,
tenant authority, parameters, body and limits. Describe success and failure
status codes, response schemas, recovery, revisions, retries and side effects.
Include sanitized examples. Apply this to every action on a shared URL.
Update the Swagger document and all applicable Postman collections together.
Missing, stale, ungrouped or untested contracts block acceptance. Earlier
gaps remain open until documented or retired. New gaps are prohibited.
| **Disposable test databases** | Never run DB-touching tests against live data |

---

## 20. Verification and acceptance

A milestone is not done until each applies. In addition, include the per-defect-class tripwires in
§22.3 from the first service onward — such defects are normally found late, in review, unless these tests exist from the start.

1. **Unit and contract tests** pass. Every RPC has a contract test. Every gateway route meets API-1. Run the [API checks](../postman/README.md#maintain) and verify affected requests and responses against the owning services.
2. **Isolation proof:** as the runtime role, a read in tenant A never returns tenant B rows (every RLS table).
3. **Concurrency proofs:** double-accept, accept-vs-expire, reject-vs-agent-delete, concurrent first user, concurrent create of the same id, two matching engines.
4. **Permission proofs:** a restricted principal is refused on every mutating RPC, on the sibling RPC, REST route, metadata map, variable and service token ("no other way in"); tag-scoped principals see only their items; Master Admin sees a newly added key with no migration.
5. **Fence proofs (REF-5)** for every delete/deactivate.
6. **Failure drills:** kill Task Router mid-intake (outbox recovers); drop NATS; wipe Redis (state rebuilds); expire the signing key; restart the media gateway mid-call (reconcile); dead-letter and replay an event.
7. **Live walks with real clients** (browser + real media): inbound call end to end; chat/SMS/email each way; callback; transfer; recording + Secure Pause; monitoring; sign-in across workspaces. Record what was walked and what was *not* (keep an explicit "verified vs not verified" list per feature).
8. **Cleanup check** (§19) after each live walk.
9. **Load/failover:** realistic queue depth and agent count, WebSocket reconnect storm, replica and store loss, and the recovery drills in Appendix I.5.

### 20.1 Verify early with real clients

For voice, a real client means a browser or SIP test client connected to the self-hosted FreeSWITCH lab using synthetic local endpoints. Never register any DID, trunk, gateway, station, softphone or subscriber with SignalWire. The [mandatory provider restriction](DOCKER_SETUP_GUIDE.md#mandatory-voice-provider-restriction) takes precedence over live-provider, hosted-parity and recovery test language.

Synthetic checks (service-token calls, throwaway tenants, mocks, unit tests) hide whole classes of bugs. Plan to
verify each of these early with real clients and record "verified with X / not verified with Y" for every feature.

| Area | Must be verified with real clients |
|---|---|
| **Inbound voice** | A real PSTN call through a trunk, ACD-routed and bridged to a browser agent, with real caller ANI; pre-queue IVR and menus on real calls end to end; in-queue announcements actually heard; two-person audio quality |
| **Callbacks** | A callback placed to a real phone, including across a business-hours boundary; the platform-fault path under a real carrier failure |
| **Recording, Secure Pause** | A real call between two people recorded, paused and played back in the Quality Workspace; masking silences exactly the masked span; "never recorded" distinguishable from "store failed" |
| **Protected DTMF** | A real carrier call with a real tenant workflow collecting a secure value |
| **Post-call survey, post-interaction workflows** | A real phone call through a survey; real hang-up timing |
| **Agent buttons (voice)** | What people actually **hear** during conference and return-to-agent; a real phone call; a restart while a caller is away |
| **Supervisor monitoring, phone, sessions** | Real browsers on a real-media call (listen, coach, barge, lamps); the agent notice in a real browser; echo/feedback behaviour; restart recovery |
| **Digital: chat, SMS, email** | Chat and SMS end to end; email against real providers (TLS, OAuth, HTML, attachments, bounces); provider failure and rate behaviour |
| **WhatsApp, Custom API** | A real provider account/number, real delivery and the 24-hour window |
| **Quality Management** | Voice, email, WhatsApp and custom content through the real readers; message-anchored notes; recording streaming playback and failover |
| **Layouts and widgets** | The phone widget and call bar with a live call; designers by drag; keyboard use; narrow screens |
| **Load and failover** | Matching under realistic queue depth and agent counts; WebSocket reconnect storms; the email poller at scale; a multi-replica media gateway; replica loss |
| **Second environment** | Every feature on a multi-node cluster, not only a single-node one |

For each new feature, record the same split ("verified with X, not verified with Y") in the feature's own
doc and in the gaps register the day it ships.

---

## 21. Out-of-scope items and open decisions

Not required by this specification. Each is **out of scope by default**; include one only if the build owner says so.

| Item | Scope note |
|---|---|
| Warm/consult transfer: the voice-side three-way conference | Optional; cold/blind transfer is required |
| Escalating a live call to a **named supervisor** | Optional |
| Supervisor force-routing, attribute relaxation over time (bullseye), queue timeouts, skills beyond exact-match attributes, per-queue priority/service-level routing strategies | Optional routing extensions |
| Telegram, X Direct Messages; WhatsApp templates and attachments | Optional channels/features (their identifiers are reserved) |
| Quality: recurring sampling plans, notifications, voice transcripts, layouts for the Quality Workspace | Optional |
| Monitoring enhancements beyond H.2 | Optional when they preserve required authorization, notice and teardown behavior |
| Agent AI assist, conversational IVR | Not required; keep the hooks (INV-18) |
| Active-active multi-region and commercial geographic expansion; schema-per-tenant isolation | Separate scope. A fenced recovery target and restore locations compatible with approved data policy are required by Appendix I. |
| ClickHouse (or similar) for call-detail analytics | An optional analytical-store upgrade path |
| Billing/usage metering rollups | Out of scope unless required |

Open decisions to settle early: login model (sub-domain-first), per-service identity mechanism, event-id scheme, secrets manager, voice-provider strategy (self-hosted FreeSWITCH vs. hosted), recording storage/retention, whether to keep Redis as the routing hot path or move to an in-process engine with Postgres/NATS recovery.

### 21.1 Common simplifications, and what the real version needs

Use this table as a review checklist. Any selected simplification must satisfy the mandatory tenant isolation, security, durability and recovery requirements. Record allowable tradeoffs and omit a capability if its mandatory gates cannot be met.

**Identity and data model**

| Simplification | Real version needs |
|---|---|
| Agent↔User link: an agent is auto-provisioned from `user.created`; uniqueness is checked only inside Task Router; **existence** is never checked against Identity; Agent & Presence maps a socket to an agent by the JWT `sub` convention | One owner of the link, a synchronous existence check on create, and presence resolving identity by lookup, not convention |
| Wrap-up and the wrap-up timer reset the agent to `Available`, never to the status held before the task | Capture a "resume status" at match, or a configurable post-wrap-up default |
| System-assigned statuses (`Not Responding`, `WrapUp`) can still be set by hand (removal is blocked) | A registry flag separating system-assigned from operator-settable statuses, applied consistently |
| Soft-deleted queues/dispositions leave association rows behind | Periodic cleanup, or cleanup on the owning side |
| No application event id on events | EVT-3 (stable event id + dedupe) |
| Background Worker Pool: linear backoff (`attempts × 30 s`, capped 5 min), 5 attempts, then permanent failure that triggers nothing; target URL lives in a service-owned table with no admin API | Exponential backoff with jitter; alert or dead-letter on permanent failure; target configuration exposed through tenant settings |
| A Redis admission outlives its failed durable commit | Fence observable state and external effects by committed revision. Recover or abort provisional admission using the commit protocol in §8.7. |

**Intake, routing and ACD**

| Simplification | Real version needs |
|---|---|
| Routing rules are exact-match only: no wildcard/default destination, no time-of-day, holiday or overflow awareness | A product decision on fallback; then a tenant default destination or a lowest-priority wildcard, and a "routing policy" of time-scoped rules |
| Abandonment before a queue has no uniform detection | Define "abandoned" per channel (voice hang-up; chat/SMS inactivity timeout) and share **one** `task.abandoned` definition with in-queue abandonment and queue timeouts |
| TaskInitiator's row is an intake audit record never updated afterwards (its `status` implies liveness it does not have) | Either keep it current from events or make "audit only" the documented contract and drop the status |
| Routing rule → workflow existence validated only partially across services | Validate at save through the owner (REF-2) or react to a `workflow.deleted` event |
| Queue renames are not pushed to the Supervisor Workspace | A `queue.updated` event on the stream, subscribed by the broadcast path |
| A voice reservation failure re-enqueues with a suffixed id, capped at 3 attempts, then the caller is released with no announcement | A first-class "reservation failed → re-match" primitive; an announcement; overflow or callback-conversion fallback |
| Gateway reconciliation rebuilds a lost correlation as always `Parked` | Inspect per-channel state to recover `Dialing`/`Bridged` accurately |
| "Enable voice" (browser phone) and agent availability are independent switches | Make presence for voice derive from phone registration, or tie the two in the UI and the matcher |

**Channels**

| Simplification | Real version needs |
|---|---|
| Chat webhook trusts the URL tenant id; SMS uses a URL-embedded token because the provider does not sign | Per-tenant HMAC or provider-native signature checked before processing (CH-5); a documented rule for providers that cannot sign |
| One generic inbound chat shape | Provider-specific adapters normalizing into one shape |
| `Reply Message` waiting for a reply has no timeout, re-prompt or unmatched-reply recovery | A node-level timeout (like the Menu's no-input timeout), a bounded re-prompt, and a fallback branch |
| SMS statuses are only `received`/`sent`/`failed`; no delivery or read receipts | Consume provider delivery callbacks |
| Email is threaded by Message-ID and polls INBOX only. | Require encrypted authentication, durable inbound/outbound intents, distributed polling, protected content and operator review for failures or unknown sends (DCH-9/10). |
| Transcripts: no retention or redaction; any reporting user can read any transcript with no audit; exports are browser-built text/CSV only; email transcripts do not exist in reporting; messages published while the stream was misconfigured are absent | Retention + redaction policy; per-queue/supervisor read scope and an audit; server-side export; an outbox so publication cannot be lost (built for SMS) |
| Agent sound-alert settings live in browser `localStorage` | Server-side per-user preference |

**Voice and telephony**

| Simplification | Real version needs |
|---|---|
| A callback dial-back bypasses the operator dial plan: no number normalization and no per-extension authorization; outbound caller ID resolves only when a tenant has exactly one trunk | Route dial-backs through the same rewrite engine or give them rewrite rules; per-queue/per-node caller-ID override |
| No least-cost routing or multi-gateway failover; outbound rewrite rules cover NANP and UK only (data entry, not mechanism); route ordering is a heuristic | Failover/LCR policy; per-country routes; a real pattern analyzer |
| No per-extension internal-dialing restriction; no per-agent PSTN authorization beyond the tenant route list | A per-caller allow-list on extensions and routes |
| Phone transfer is blind and digits-only; a warm/consult conference is out of scope | Consult conference and named-target transfer |
| Monitoring: sessions in gateway memory; permission is re-checked every 30 s but **scope is not**; the agent notice is best-effort over core NATS; no "who is monitoring" chips; only `voice` task type is covered by the busy lease | Durable/recoverable sessions, live scope re-check, reliable notice, chips, lease for every voice-category type |
| Call waiting: browser softphone only, one waiting call, queue voice only | Per-device support and policy |
| Agent buttons: conference cannot be undone; only ordinary inbound calls; the agent hears silence during a Return workflow; button workflow variable changes last one press; banner delivery is at-most-once | Reversible conference, support for callbacks/voicemail legs, hold audio for the agent, persisted variable write-back, replayable banner delivery |
| Audio blobs stored in Postgres `bytea`; TTS cache has no pin so a published prompt cold-starts after idle; the FreeSWITCH-facing raw-audio fetch is unauthenticated (opaque id, cluster-only) and runs on the superuser pool | Object storage + CDN path; a pin signal from workflow publish; an authenticated or signed fetch; no cross-tenant sweep on the privileged pool |
| Hosted-provider path lacks transfers, conference, platform-owned recording | Feature parity matrix per provider, enforced by VOX-2 |

**Workflow**

| Simplification | Real version needs |
|---|---|
| A node that fails to resolve/play was logged and skipped (best effort) | Error exits (WF-6) and an observable event instead of a silent skip |
| Callbacks started outside business hours were immediate | Schedule-aware booking through the Schedule service — make it the default design |
| `system.caller_ani` + multi-digit collection needed for "call me back at another number" had no authoring convenience | Authoring recipes/templates for common patterns |
| Effective-close search bounded to eight local calendar days | Document the bound; extend if recurring rules need it |

**Reporting and analytics**

| Simplification | Real version needs |
|---|---|
| Interval buckets are UTC, not tenant-local | Tenant-time-zone buckets via Schedule's evaluation |
| SLA target read by a live gRPC call on every completion/abandon event, uncached | A cache with a revision/invalidation contract |
| `task.cancelled` not reflected in `interaction_facts`; the registered task type is not stored on facts; time filter is on `enqueued_at`; facts backfill exact only where `task.accepted` was captured | Reflect every terminal event; store task type; choose the filter semantics deliberately |
| `historical_events` unpartitioned; no retention; the 30-day UI window is a clamp, not a policy; no export/saved filters | Partitioning (ClickHouse as the documented path), server-enforced retention/purge, export |

**Quality Management**

| Simplification | Real version needs |
|---|---|
| Follow-ups are a note + due date; no notifications or reminders anywhere (assignment, share, dispute answer, overdue); no coaching metrics in reports | A notification channel; follow-up plans/templates; coaching and dispute counts in reports |
| Disputes: one open at a time, one per evaluation by default, no appeal tier, no time limit; a resolver can be the evaluator; "accept" reopens and clears the old result | A configurable dispute policy, separation of duties, kept history of replaced scores |
| Assignment does not check the assignee holds the scoring permission (no cross-service "who holds X" contract) | A service-token permission-query contract |
| Sampling is a one-off uniform draw by count; no recurring plans, stratification or coverage figure; reports cap rows, bucket days in UTC, no trends/histograms/drill-down | Scheduled plans, stratified draws, coverage metric, richer reports |
| The force-delete **discard + delete are two calls**, not one transaction | A saga with compensation, or an idempotent retry that completes the delete |
| Only interactions with a handling agent can be scored; the agent cannot hear the recording or open the conversation | Model unhandled/IVR-only scoring; agent-visible evidence policy |
| Feature gate costs one Identity call per request (deliberately uncached) | A cache with a revision/invalidation contract |
| A new feature column's migration decides existing tenants (NULL = off unless set) | Decide explicit defaults per feature in the migration |

**Layouts, sessions and experience**

| Simplification | Real version needs |
|---|---|
| Layouts given to a person are **copies**; library edits reach them only when asked; a push overrides only layouts as old as the push; no "who is behind" view | Decide copy vs reference explicitly; a staleness report |
| Force-reload and banner nudges are at-most-once over core NATS; the notice is not stored | Durable delivery or acknowledgement where it matters |
| An orphaned supervisor assignment never expires; `admin.layouts.*` is tenant-wide (not tag-scoped); the template limit is one number across both workspaces; the usage report is cut at 2,000 people | Orphan expiry, a scoped permission model, per-workspace limits, paged usage |
| Arranging is pointer-only; narrow screens stack and cannot be edited; the layout cache in `localStorage` is not cleared at sign-out | Keyboard geometry controls, responsive editing, clear on sign-out |
| A token minted outside a session is idle-timed only by its own tab; idle checks are as fresh as a 10 s cache | Require a session for every human token and enforce the SEC-29 bound |
| Workspace addresses are derived from the current one (host-label swap) | A configured workspace-URL map |

**Operator backend and infrastructure**

| Simplification | Real version needs |
|---|---|
| Operator event-stream tickets are in memory, so the operator API runs as exactly one replica | Shared ticket store |
| Raw FreeSWITCH passthrough/originate/bridge are API-only by design | Keep restricted; per-operator audit (SEC-21) |
| No external ingress/TLS scaffolded; every Service is `ClusterIP` | Ingress + certificates as part of the base platform |
| Run-id correlation does not survive an event hop; instrumentation depth is uneven | Carry `run_id` on event envelopes; instrument integration points as incidents show need |
| Re-encryption/rotation tooling for the config encryption key does not exist | SEC-15 |

**Workflow, data and expression features**

| Simplification | Real version needs |
|---|---|
| Data Tables: exact-match only (no wildcard, range, regex, last-N-digits, default row, multi-row result); tags on the table not rows/columns; one column order for everybody; secure cells sealed under one static key (no rotation, KMS or HSM); no per-table row-size accounting or tenant storage quota; TTS text from a variable is plain text only | Lookup operators and default row; per-row/column scoping if needed; key management; quotas |
| Data Access Rules: one key column, no AND/OR; rules govern people, not workflows; revocation lags the permission cache | A richer rule language; cache-aware revocation |
| Custom Information: values live 24 h in Redis then in Reporting; values lost on Redis loss before publication; text cut at 200 chars and lists over 2048 skipped at run time; no retention; "default" shown only at read time | Durable publish outbox (partly built), retention and partition drops, explicit truncation reporting |
| Expressions: no decimal or date variable kind; limits (2000 chars, 400 parts, 20,000 steps, 64 KB) fixed in code, not tenant limits; the editor checks syntax, the Try-it panel checks types; renaming an attribute does not rewrite conditions that mention its name as text | Decimal/date kinds; limits in the catalog (INV-17); a type checker that covers every form; reference-aware rename |
| Variables created by a flow save are untagged and created without the variable permission or tag scope; reading is not checked against a variable's kind; a variable's kind is immutable | Decide ownership/tagging of discovered variables; allow kind migration |
| Web Request: exact status codes for exits only (no `4xx`/`5xx`/catch-all), 20 exits per step, one WebSocket exchange not a session, no response-to-file, no cURL/Postman import, no per-host rate limit or breaker | Range and catch-all exits, sessions if needed, file capture, import |
| File Library: no antivirus, content inspection or type enforcement; bytes in Postgres; response cannot be saved as a file; email/SMS/chat attachments stored nowhere | Object storage, content policy, attachment handling |
| Authorization Profiles: one shared encryption key for every tenant; only the three non-interactive OAuth2 grants; rotated refresh token kept only in memory; profile names visible to every workflow editor | Per-tenant keys with versioning, the missing grant types, persisted rotation, scoping |
| Secure variables: single workflow-ivr replica; digits collected before the feature remain in reporting in the clear; chat/SMS bodies unprotected | SEC-26/27 |
| Step set of a post-interaction workflow was an assumption (alert-safe set plus List); the tenant default is a table, not a settings entry | Confirm the step set with the owner of the requirement; align with the settings catalog |

**Callbacks, post-interaction and time**

| Simplification | Real version needs |
|---|---|
| An agent-side failure ends the callback; resume ignores business hours; no agent affinity on resume; any agent may defer any callback; no callback SLA report | Return to Pending for another agent without spending an attempt; snap resume to the next open window; optional affinity; ownership check; callback reports |
| Booked callbacks have no maximum horizon; a booked time that comes due outside hours is offered anyway; alerts cannot tell a booked wait from Call Later; thresholds only go down; two alert rules only with one shared hours schedule | Horizon policy; closed-hours handling; `system.qcb_scheduled_for`; configurable alert policy |
| Alert action is out of scope (the platform decides when and with what, never sends) | SMS/email/webhook action nodes |
| Surveys: voice only, inbound ordinary calls ended first by the **agent**; callbacks, voicemail returns and non-bridged calls are not surveyed; limits are per deployment, not per tenant | Per-tenant survey policy and wider coverage |
| Transfers create a new interaction to Workflow/IVR with no remembered state (no campaign id, no origin variables) | Carry interaction state across transfer legs where the business needs it |
| Disposition: wrap-up code picker offers every active code and matches by id (a rename changes meaning for conditions comparing the name); groups are not taggable; reporting records the code, not the group; default Add vs Custom-Information default Replace | One consistent list rule; group scope and reporting |

**Observability, experience and administration**

| Simplification | Real version needs |
|---|---|
| Interaction Log: only Today/Yesterday list, no filters, no backfill, no export, best-effort entries can be lost (publisher queue 2048), agents not named (personal data), phone numbers stored for administrators without a retention rule | Filters/export, an outbox where completeness matters, retention |
| Login Messages: plain text, 2000 chars, no read receipts, per-creator tag names, shown only in Agent and Supervisor workspaces | Rich text and receipts if wanted; show in every workspace |
| Chat display name: only web chat shows it; format applies to new accounts only; no moderation or uniqueness; one tenant-wide format | Per-channel naming, moderation, per-campaign format |
| Native `<select>` elements outside the Admin Workspace; hover-note and GUI-convention coverage incomplete; drop-downs have no server-side search | Apply the shared type-to-find component everywhere; paged choice lists |
| Dial Plans: no default plan assigned; enforcement fails closed so a user without a plan cannot dial | Provisioning default plans on user creation |
| Settings changes have no history table | Audit trail for tenant settings |
| Agent Workspace keeps no concept of "reply on behalf of"; only the assigned agent may reply | Delegation/supervisor takeover if required |

**Scope reminder:** every simplification above was a deliberate scope decision recorded with a reason. A
rebuild should keep that discipline: record each new shortcut with its reason and "real version needs" the
day it is taken (§19), so this table can be regenerated from your own registers.

---

## 22. Pitfalls and defect classes by area

This section catalogues the defect classes and per-area pitfalls that recur in systems of this kind. The same
handful of mistakes recur in every service; treat §22.1 as design rules and §22.2 as per-area checklists. Most of
these defects are found late, in review, rather than by ordinary tests — build the tripwires in §22.3 up front.

### 22.1 Recurring defect classes (each is a requirement)

| ID | Class | What went wrong (examples) | Requirement |
|---|---|---|---|
| **D-1** | **Authorization checked earlier than it is used** | Tag access checked, then a remote validation or a concurrent retag happened, then the mutation ran under the stale decision: prompt/file retag-delete-audio reads, workflow update/delete, variable edit, layout save after an admin lock, share acceptance after revoke | **Bind the decision to the mutation.** Row-lock and write under the *expected tag snapshot*; if it changed, abort (`Aborted`) and force re-authorization. Include the authorizing snapshot in the read itself (SELECT … WHERE tags = snapshot) |
| **D-2** | **Unknown treated as absent** | A correlation-lookup error entered the "no call" callback path; reconciliation from a failed/incomplete channel list closed tasks; owner/Redis outage treated as "task missing" and re-ran intake; a layout lookup failure deleted a supervisor assignment; a failed survey close removed its own safety net | **Only a confirmed NotFound permits the absent-path.** Any other error returns to the event bus for paced redelivery. Never run a destructive reconciliation from an unverified inventory |
| **D-3** | **Acknowledge before the durable effect** | Events arriving before their prerequisite fact were acked and lost; resume handlers acked cursor-storage failures; a failed audit insert still advanced the mailbox cursor; a close that failed was acknowledged as success; completion ran while a survey was still collecting | Order: **persist → effect → ack**. A missing prerequisite rolls back the receipt so the event is redelivered. Propagate storage errors to redelivery. Advance cursors only after the row persists. Return `Unavailable` (not success) when a close/commit failed |
| **D-4** | **Dispatch before the continuation is saved** | Menu/Collect Digits/MoH/Voicemail/SMS-wait dispatched the media command before saving the cursor; a fast completion arrived before the row existed; failed writes started media with nothing to resume | **Save the parked cursor first, then dispatch**; a failed save must not start the effect |
| **D-5** | **Lost update / stale snapshot** | Whole-document layout writes dropped concurrent edits (including auto-resizes); assign copied a stale template; unconditional deletes removed a *rekeyed* live call or a replacement call's alias; initial UI revalidation overwrote a just-saved layout | **Version every mutable document and compare-and-swap**; conditional deletes only while the pointer still references this owner; return conflict, never last-write-wins, for user-visible config |
| **D-6** | **Multi-step Redis is not a transaction** | Separate record+index commands left half a correlation; script errors do not roll back earlier commands; originate-before-state lost a fast answer and reset `Bridged` to `Dialing` | **One Lua script per transition**, all fallible reads before any write; claim the observed transition with CAS **before** the external effect |
| **D-7** | **Tenant-scoped ids used as global keys** | A global task alias collided across tenants (tenants reuse task ids); secure values keyed by task alone; caches keyed by raw/uppercase UUID spellings; negative caches | **Every key, alias and cache entry is tenant-qualified** with an unambiguous encoding (length-prefix, never a delimiter); canonicalize ids before use as a key; two-tenant same-id tests |
| **D-8** | **Unbounded input, work or memory** | Unbounded SMTP/IMAP/FTP/ESL frames and literals, MIME depth, JSON amplification (`replace`, `join`, `toJson`), quadratic literal scans, an `int64` overflow in `substring`, unlimited media child processes and temp files, per-tenant caches that grew forever, per-request refreshes with no coalescing or backoff, HTTP bodies buffered before admission, list/report payloads with no pagination | **Every input, output, collection, cache, queue, goroutine pool and process pool has an explicit bound** (size, count, depth, time). Caches: capped (default 1,024 tenants) with idle eviction, copy-on-read for mutable values, **coalesced refresh, backoff on failure, purge on tenant deletion, independent query deadline**. Check cumulative limits *before* rendering each item. Admit work per tenant (fair), not just per process |
| **D-9** | **Secrets and customer text leak through diagnostics** | `fmt`/`slog` printing of config and client structs exposed passwords, DSNs, bearer tokens; error strings echoed server-authored text (SMTP/IMAP/FTP/provider/TTS responses) and URLs with credentials; redirects forwarded `Authorization`/service secrets (header deletion missed non-canonical case); `system.last_error` copied "safe-code" messages; type-change refusals quoted another workflow's expression text; customer text in logs and filenames in diagnostics | **Mask at the type**: implement `String`/`GoString`/`LogValue` on every credential-bearing struct (value *and* pointer), including intermediate containers. **Static error strings** (stage + status); never wrap remote text. Disable redirects or strip credentials case-insensitively. Redact URLs. Never put customer text or another principal's configuration in an error visible to a lower-privileged caller |
| **D-10** | **Boundary validation missing** | NUL/invalid UTF-8 accepted then rejected by Postgres; UTF-16 vs code-point counting; CRLF header injection; ESL and FTP command injection (caller ID, trunk, extension, directory); path traversal in asset identifiers; PASV redirected uploads to another host; NaN/∞/negative/overflow numbers; sized integers parsed at 64 bits and truncated; spreadsheet formula injection in CSV (leading `=`, `+`, `-`, `@`, tab, CR, LF); export larger than the importer accepts; config env parsing that echoed pasted secrets and panicked on unexported fields | **Validate every external value at the boundary, before cache/DB/process/network effects.** Allow-list command fields; opaque bounded identifiers; parse numbers at their destination width; escape CSV; make export ⊂ import limits; static config-parse errors |
| **D-11** | **"Service-only" documented but not enforced** | `ResolvePrompt` and `StoreInteractionRecording` were commented as internal but any signed user token could call them; ordinary callers could stamp reserved metadata (voicemail links, callback destinations, caller ID, settings overrides) on `EnqueueTask`; `OpenRoles` granted agents all prompt content | **A comment is not authorization.** Service-only RPCs verify a service principal; reserved metadata keys are rejected for non-service callers *before any work*; open-role exceptions are narrow, justified in code, and still tag-checked |
| **D-12** | **Client-supplied filter trusted as scope** | Agents read other agents' tasks, customer metadata, reporting history and transcripts by passing a filter; supervisor queue scope applied to `GetTask` but not `ListTasks`; conversation list RPCs accepted any tenant token; an admin list endpoint had no permission rule | **Derive scope from the verified principal on every read path** (get *and* list *and* export *and* stream); filter each page while preserving continuation tokens; fail closed if the scope resolver is unavailable |
| **D-13** | **Process and ownership lifecycle** | `replicas: 1` still ran two pods during a RollingUpdate, both consuming events and the ESL connection; a healthy gRPC process whose call-owner loop had died; workers outliving `Run`; `Close` not idempotent or reusable after close; token-source mutex waits that ignored cancellation | **Singleton owners use `Recreate` (or leader election)** and document adoption/rollback; the main goroutine observes the owner loop and degrades health/exits on unexpected stop; shutdown cancels **and joins** workers; `Close` is final and idempotent; every wait honours the context |
| **D-14** | **Fail-open defaults on missing configuration** | Removing the last applicable disposition group reopened the whole catalog; empty groups and missing group/code references failed open; timer expiry applied a default the task never offered; a late write landed after the wrap-up deadline | **Capture whether a restriction exists before subtracting from it**; absence of a rule is a deny where a rule was expected; validate on the *server clock* inside the atomic step |
| **D-15** | **External effects not idempotent** | Repeated voicemail return minted a fresh UUID and originated twice; overlapping callback setup replaced the same task index; stale event task/agent trusted without checking the current owner; stale secondary-leg alias bridged a newer call | **Atomically claim the identity of the effect before performing it**; verify the event's task *and* assignee against current state; match the *current* leg uuid, discard stale aliases |
| **D-16** | **Timers and watchdogs that die quietly** | A Redis lookup failure permanently disabled the survey watchdog; a resumed survey after restart had no watchdog or cancel source; timers held contexts after completion; in-memory deadlines lost on restart; a missed keyspace notification left offers and wrap-up stuck | **Every timer has a durable deadline and a reconcile sweep** (do not rely on notifications alone); on restart re-arm remaining time or close out; stop timers and cancel walks on closure; bound watchdog retries but keep one tracked safety net |
| **D-17** | **Tests that do not test what they claim** | A storage test rewrote credentials but `ConnString` returned the migration DSN, so RLS was bypassed unnoticed; a suite run against a shared DB changed live signing keys; a Windows-clock flake; build contexts sent `.env` files and frontend `node_modules` to the Go builder; update helper printed success without a digest | **Assert the effective DB role in test setup (non-superuser, no `BYPASSRLS`)**; disposable DBs only; ignore-file the build context; deployment tooling must fail loudly on missing evidence |
| **D-18** | **UI asynchronous state** | Stale results after navigation, tab switch or logout; requests not cancelled on unmount; edits made while Save was pending were discarded; Blob URLs leaked; component state reused when only a URL id changed (another record's answers shown); the UI let users submit what the server refuses (and the reverse); share secrets in request paths landed in proxy logs; a destructive "Reset" removed a second workspace the dialog did not mention; two non-atomic destructive RPCs | **Abort every request on unmount/auth change; key editors by record id; version drafts; keep one poll in flight; mirror server validation limits in the UI but never rely on them; secrets in headers/bodies, never paths; destructive confirmations describe exactly what will be removed; multi-part destructive actions are one atomic RPC** |
| **D-19** | **Derived data and maintenance races** | A reporting fact for a custom value was split across a month boundary; rows caught by a DEFAULT partition permanently blocked creating that month; concurrent partition keepers raced DDL; version-less no-op UPSERTs on every read generated WAL churn; a concurrent replica startup applied a migration twice | **Derive atomically with the raw receipt**; serialize maintenance (advisory lock) with an overall deadline; migrations guarded by an advisory lock; reads never write |
| **D-20** | **Order and race between related events** | A fast `task.completed` overtook `task.ended` and hung up a caller before the survey; End-before-Start reopened a cancelled survey; a delayed Start RPC response left a survey running; a stale "next survey" pop advanced a closed survey | **Tombstone terminal events** so a late start is refused; accept either ordering where both are legitimate; the gateway explicitly ends *uncertain* starts; every consumer checks persisted state, not message order |
| **D-21** | **Multi-step admin operations are not atomic** | A user was created and then their groups applied in a second save; items were created then tagged in a second statement; bulk tag edits were one call per item (a mid-way failure left some updated); "Reset layout" ran two destructive RPCs; a force-delete discarded work in one service and deleted in another; permission and dial-plan saves were separate calls | **Express a multi-part operation as one RPC with all-or-nothing semantics** (or an idempotent, resumable saga that reports exactly what completed). A refusal must create nothing (validate tags/permissions *before* creating the item) |
| **D-22** | **Display strings and best-effort signals used as identity or guarantee** | A status name was its own key; callbacks were recognised by a metadata convention (`callback_number`), not a typed field; a lost best-effort publish left a deactivated user's agent routable; dead letters were aimed at a whole service instead of the failing consumer | **Typed, immutable identities; explicit kind fields; outbox for any publish whose loss changes security or routing state** (deactivation, tenant deletion, tag changes) |
| **D-23** | **State that lives in one process** | Sessions, monitor sessions, secure-value keys, survey timers, the operator event-stream tickets, login limiters, the Interaction Log publisher queue (2048, drops counted) and Queue Position's projection were per process; a restart or a second replica changed the answer | **Classify every piece of state as durable, shared-with-TTL, or per-process-by-design**; per-process state needs a documented recovery on restart and a statement of what happens with two replicas; losing it must never grant access or strand a caller |
| **D-24** | **Recovery that loses the gap** | A consumer replaced after a stall starts at "now" and the events in the gap are gone; a dead letter replayed arrives after later events and may be stale; a lost enqueue or terminal event heals only on a 10-minute resync; only "consumer not found" counted as loss | **Every event-fed projection has a resync/reconcile path** (snapshot + sequence) and consumers that need strict order do not rely on replay; surface stalls and resyncs as metrics/alerts, not only WARN logs |
| **D-25** | **Own-entries and role-floor RPCs decided by an interceptor that cannot express them** | A permission rule table cannot say "your own contacts only", "only your own login messages" or "your own layout"; a token carrying two roles became an administrator through an open role floor; a supervisor could rename a user through a route open to the supervisor role | **Decide in the handler** from the caller's own resolved grants (never from the token's roles or the grants an open route put on the context); leave such RPCs deliberately **unmapped** and pin the exact unmapped set in a tripwire that fails for any new unclassified RPC; answer an id that is not the caller's with the same *not found* as a missing id |
| **D-26** | **A failure the platform cannot see, with no deadline** | A browser WebSocket to a server with an untrusted certificate sat on "connecting" for ever; a remembered "not now" removed the only way to turn voice on; a remembered answer survived sign-out | **A connection whose failure the client hides MUST have a deadline and a visible, actionable failure**; never let remembered local state remove the only path to a capability; clear per-person caches at sign-out |

### 22.2 Pitfalls by area

**Task Router / ACD**
- A client could accept or reject **another agent's reservation**: every reservation action verifies the caller's own agent/user link (D-12).
- The atomic commit MUST re-check every gate in §8.2, including readiness and required attributes — the scan and the commit share one definition of eligibility.
- **Partial matching success was discarded when a later operation failed**; matching must commit each independent match and continue.
- Removing then restoring a capacity channel **lost `active` accounting**; `active` is carried forward for retained channels, zero only for new ones (§8.3).
- **Missed expiry notifications left offers and wrap-up stuck:** pair notification timers with a reconciling sweep (D-16). Terminal-task eviction can also be lost during router downtime — the sweep must be restartable.
- Redis history and terminal tasks need a **complete reclamation path**; matching on every event with a full synchronous scan amplifies under load — index and coalesce evaluation per replica.
- **A slow supervisor delayed the tenant's whole broadcast**: bounded, ordered per-connection outbound queues with drop/close on overflow.
- Disposition checks: the allowed list is evaluated at *the task's* snapshot (leg and owner), the timer applies only a default the task offered, and a write after the wrap-up deadline is refused on the server clock (D-14). A supervisor may list choices only for queues in scope.
- A Transfer to Agent step after an Enqueue collided with the existing task id; transfer needs an explicit "resume the exact leg cancelled for transfer" operation with an atomic status/reason/channel/leg re-check.
- Pick one leg numbering (zero- or one-based) and test it end to end: an event and the stored task must agree.

**Voice / media gateway**
- Correlation keyed by a global task alias collided across tenants (D-7); rekeying must prune superseded aliases and validate tenant **and** task on lookup.
- Channel park replay **overwrote a live bridged/transferred/survey record** — creation is an atomic Create that refuses to replace.
- ESL: bound frame/header/body sizes (default: 64 KiB headers, 8 MiB bodies, 256 KiB events); bound the whole connect/auth exchange (30 s); a blocked event queue must never stop reply delivery; broadcast on close; a timed-out reply must never be served to the next command; **never interpolate remote Reply-Text into errors** (credentials).
- Dial strings: validate extension/domain/trunk/caller-ID fields before any command is built; bound caller text to a safe character set.
- Voicemail/recording: check the provider is available **before** creating state (no phantom correlation); refuse oversized/non-regular files before allocation; verify the task is still the right kind, status and assignee before dialing a stale return.
- Recording start/pause: claim state with CAS; clear only your own failed intent with a cancellation-independent bounded cleanup (a failed start must not make retries report "recording").
- Recording authorization is **per task/interaction reference**, not "any recording in the tenant"; internal recording URLs are private/no-store and unauthenticated opaque-id fetch is a recorded exception if you choose to allow it.
- A missing/failed owner (task lookup, router) must never be read as "no work".

**Workflow engine, variables and expressions**
- **Type safety across a save:** conflicting inferred types from two steps, same-save new variables, concurrent type changes, a legacy variable becoming secure — validate against a registry read *under the lock* in one transaction, include newly created variables in the guard, and never hold a transaction while another pool connection is needed (deadlock on single-connection pools).
- Updates are all-or-nothing: a multi-field variable update must not commit type/default/security before a later rename fails; renames must update **all** references including other services' (queue/campaign names), and editing a variable must not edit workflows the caller cannot edit.
- Expression language: overflow on integer increment/decrement, unbounded concatenation/template expansion, `substring` overflow, `replace`/`join` amplification before the result check, decimal precision (1e-480 became zero), JSON numeric parsing bounds, type inference for functions with variable-typed fallbacks, secure/wrong-kind values reaching timezone/schedule/SMS/attribute bindings.
- Time-zone and schedule errors must not echo the runtime value; schedule RPC faults follow the **error exit**, not "closed".
- **Error exits:** audio-resolution failures, failed-callback audio, a Disconnect whose hang-up failed, and awaited playback failures must use the node's error output or fail loudly; a failed cancel must stop the operation, not fall through to hangup/enqueue.
- Collect Digits: a timeout must clear any earlier value (a later Callback dialed a stale number); malformed or oversized results, unreadable sealed data and missing keys are failures, not plaintext successes.
- A parked event must not resume after its node was edited into a different kind; a `not_parked` media reply must not leave a completion wait.
- Secure-variable keys and purge: per-interaction keys are tenant-qualified and removed on tenant deletion; metadata caches (secure names, defaults, reported variables) coalesce, back off, cap, and fence in-flight refresh against purge.
- Callback alert state and chat idle automation need their own reviews: per-callback rows, idempotent re-arms, deletion on completion/cancel/abandon plus a backstop sweep.

**Post-interaction and survey**
- Completion must wait for an active survey fence and plan from the final claimed variables; caller hang-up/timeout must keep partially collected answers; terminal-task expiry must not strip queue/channel context before delayed completion (events carry it).
- Configuration reads happen **before** claiming a completion; a load failure after claiming must release a pre-effect claim; late ordinary writers must not overwrite frozen survey answers.
- Agent release precedes the Start RPC; failed release refuses the survey; uncertain starts are explicitly ended; a restart restores the original deadline's remaining time; dead ends and hop exhaustion close the survey and the caller immediately (D-16, D-20).

**Digital channels**
- **Email:** SMTP/IMAP ignored cancellation after connect and had their own deadlines overwritten by the library — enforce a context budget and close the connection on cancel; bound literals, fetch rows and MIME depth/entities; header CRLF injection and 998-byte line limits; NUL/invalid UTF-8 must refuse task creation; attachments are not the customer message; unknown-charset parts are usable; broken MIME must create neither task nor message; persist a failed-message row **before** advancing the cursor; fixed-order scheduling starves later mailboxes (rotate); cancel workers on config change/removal; expire decrypted credential snapshots after an outage (deliberate availability trade-off); join workers on shutdown.
- **SMS:** the provider client must not follow redirects with account credentials; an HTTP error with a success-shaped body is a failure; success requires a valid provider id; every send has a deadline; provider errors never echo customer text; transcript publication is **recorded with the message and retried** (best-effort publication silently lost transcripts).
- Conversation reads and sends verify task ownership first; an agent may send only on an Active/WrapUp task and only to the exact reversed address pair of an inbound message; broad read access never grants send.
- Idle/comfort automation and callback alerts share state machines with tests for each transition.

**Media Library, TTS and file storage**
- Prompt reads authorize on metadata first; load bytes only after authorization; metadata catalogs use a projection that never loads blobs; HEAD must not load the blob.
- Duration probing must force the input format and local protocol (a playlist referenced another file); bound subprocess stdout/stderr, count, temp files and time; return static process errors (stderr leaked uploaded metadata); finite, non-negative, in-range durations only.
- TTS: validate text/voice/language/rate/pitch before any proxy I/O; enforce the provider content limit in **bytes**; canonicalize numeric defaults for cache keys; preview must apply the same defaults as resolve; the internal proxy client refuses redirects (secret header) and caps response size.
- FTP-style publishers: one operation deadline across all sockets, close sockets on cancel, bound control replies, pin PASV data to the control peer, unique temp names, delete partial temp files, validate bases/identifiers/credentials against delimiters.
- Prompt fetch/cache on the gateway: key by **full** URL (basename collisions served the wrong audio), refuse `..`, single-flight concurrent misses, bounded admission, overall deadline and body limit, never cache an empty success, never print URLs.
- Concurrent writes to the same key (system-prompt replacement) serialize by lock; tag-scoped file/prompt edits fence on expected tags (D-1).

**Schedule**
- Coverage arithmetic on wall-clock minutes is wrong across DST: use elapsed instants. Overnight windows, `24:00`, `00:00–00:00`, repeated hours in callback booking, fractional seconds, invalid/host-dependent time zones, duplicate profile references, update with expected-version zero creating a new entity, missing operations returning server errors instead of NotFound, drafts and compositions bypassing dependency tag scope, cache restoring stale data after update — each is a regression test (property-test the evaluator).

**Queue Position**
- A projection built from events needs **version checks for every fetched object** (agents as well as tasks), a lost resync retry path, a failed-lookup path that does not guess, and a mirrored gate definition shared with the matcher (ACD-6). Always ack unusable messages; detect a server-deleted stalled consumer and resubscribe + resync.

**Data Tables and Data Access Rules**
- Runtime lookups must use the index under the non-superuser role (verify the plan); rule counts, import/export concurrency, CSV allocation, JSON bodies before gRPC admission, and slow downloads need bounds and per-tenant fairness.
- Moving a row can bypass destination column permissions; delayed row work can use a changed/deleted rule (version rules); tag revocation and concurrent retagging need transaction fences; a save response must not return a later writer's data; secure cells and CSV import must not alter credentials (no trimming); row-size checks include hidden and unchanged secure cells; workflow saves lock tables in sorted order and recheck table/column existence; schedule cells need their real kind; CSV rows must match header width.
- Reference CSVs with ambiguous names import the wrong item — key by id and refuse ambiguity.

**Layouts and experience layer**
- Supervisor-only callers must not edit library/company-default layouts outside their scope; self-service must not trust obsolete roles or inactive accounts; lock/revoke races on save and share acceptance (D-1/D-5); orphan clean-up must not delete on lookup failure (D-2); bulk assignment deadlock when users are locked in caller order (sort); counts count people not slots; reports bounded and paged; exported files must be importable (schema upgrades, size); repair must produce a valid layout.
- UI: unmount/auth cancellation, dirty-draft check at the right moment, undo not overwriting a newer layout, preview must render the real frame, geometry controls must match server rules.

**Reporting and Quality**
- Agent-scoped reporting reads verify the Agent↔User link and handled-agent membership; transcripts follow the same rule.
- Rollups are retryable atomically with the receipt; replays keep original event identity/time; cursors are stable (timestamp + id) with lookahead; searches reject unbounded filters before any DB call; batch detail reads instead of a transaction per leg; one poll in flight in the UI.
- Quality: cross-item screen state (URL id change reuses editor state), CSV formula safety including a leading line feed, scaling (list/report limits), and rate/stream limits were found late; recordings are read through the owner with task-scoped authorization.

**Tenant lifecycle and the event bus**
- Deactivation blocks sign-in but **does not stop running work**: issued sessions and running agents continue until expiry — decide whether deactivation must revoke sessions and drain work. Purging is asynchronous (the delete returns when the event is published); a write that races the purge can leave a stray row, so purge handlers must be idempotent and re-runnable.
- Often left unpurged, and therefore decisions to make: a global billed pool (the hosted-voice subscriber pool), in-memory state that ends with the process, WebSocket Pub/Sub subscriptions. Files on an external origin live in **one folder per tenant** so deletion is a single remove.
- Dead letters are aimed at a **consumer group**; an ephemeral group is a whole service, so a replay targets every replica of it. A replayed event arrives after later ones and may be stale. Dead letters hold tenant payloads and must be purged with the tenant; the dead-letter stream is bounded and refuses when full (alert from 80%).
- A replacement consumer after a stall starts at "now": the gap is lost unless the projection can resync (D-24). Detection by polling takes up to 30 s; only "consumer not found" was treated as loss (a recreated stream was retried but never reported).
- Which listeners stay ephemeral is deliberate: only those that need every replica to see every event (presence fan-out, queue position, cache invalidation); everything else is a durable shared consumer.
- A reservation-state or status change must not depend on a best-effort publish; the publisher of a security-relevant event (user deactivated, tag changed, permission revoked) uses an outbox or a periodic reconcile.

**Permissions, tags and references — limits commonly accepted early (know them)**
- Tag scope was checked then mutated in separate statements (fixed by D-1 fences); tag ids are format-checked, not existence-checked, by services; **deleting a tag leaves dangling ids** that confer nothing; related list RPCs carry no tag ids; seeded defaults are untagged; a tag-limited user editor cannot provision agents or create users; usage and delete-confirmation lists can name items outside the caller's scope (decide the policy); a holder of `admin.tags.remove` can remove their own last tag.
- Recheck workspace authorization after login (SES-4). Configure the Default Permission Group explicitly. For a tag grant, require the associated permission key and test that item scoping remains enforced through direct calls.
- Browser-direct SIP **hold/resume was UI-gated only** because the browser sent the SIP re-INVITE; a server cannot enforce a permission the browser bypasses — hence VOX-4 (the browser never moves a call).
- An unfenced delete path is a recorded gap, never a design; a check-then-act race remains between a reference saved and a delete running in two services — re-check at runtime admission and keep the matrix current (REF-4).
- Setting changes had **no history table** (latest value plus `updated_by`); decide whether audit of tenant settings is required.
- **Callback and time traps:** an agent-side failure should return a callback to Pending for another agent without spending one of the customer's attempts (a naive implementation ends the callback); a deferred callback resumed at `now + minutes` ignoring business hours; "is a callback" was a metadata convention; a deferred task lived only in Redis (durable mirror, restore not assumed); any agent token could defer any callback in the tenant (check ownership); no agent affinity on resume; no maximum booking horizon; an ambiguous autumn wall-clock time means its **first** occurrence and a skipped spring time is refused; the time-zone list was generated from Node's ICU and must be regenerated when tzdata changes.
- **Workflow data traps:** a callback keeps every variable *except* secure ones (name-only marker); `{{variable}}` text has no escape or formatting; a `Set Variable` result has no decimal or date kind; one Data Access Rule matches on **one** key column (no AND/OR); a Data Table lookup compares text exactly (case-sensitive) and the Test tab needs table-wide access; reported values are written at the next step, not instantly; live Custom Information lives 24 h in Redis and values are lost on a Redis flush before publication; Replace/Add defaults differ between lists (Custom Information empty = Replace; disposition groups empty = Add) — pick one rule.

**Outbound HTTP, secure data and stored files**
- Web Request waits are silent to a caller (no automatic hold audio) up to the step's limit — decide a hold policy. A WebSocket step is one exchange, not a session. HTTP/2 carries no reason phrase, so status text is the standard words for the code. Typed test credentials are shown as sent in the Test tab and test values are saved with the workflow unless removed — never persist test credentials.
- Files are stored as `bytea`; bound per-file and per-tenant sizes (default 10 MiB / 200 MiB); file names are visible to every admin (a catalogue option list is open to the admin role) — a decision, not an accident.
- A rotated refresh token must be persisted; only non-interactive OAuth2 grants are supported (authorization-code, JWT-bearer, Digest, SigV4 and client-certificate flows are not).

**Queue position and estimated wait**
- The position is an **upper bound** ("next in line" does not promise a free agent); the estimate is mean-based (`AHT × (m − 0.5) / S`) and withheld when ungrounded; its settings and the deferred look-ahead are environment values, not tenant defaults with overrides — decide per-tenant control; wording is English with `{wait}`/`{wait_minutes}` placeholders; a cold tenant's first caller may get no announcement while the snapshot loads (1.5 s budget); counters are logged, not exported; kind (live, callback, voicemail) is derived from metadata and mirrored — keep one definition.

**Identity, sessions, admin**
- First-user path atomic (TEN-3); login throttling reserved **before** lookup/bcrypt; sign-in creation retires stale sessions up to a bound; idle policy checked **before** an exchange can refresh activity; unreadable policy refuses the exchange; session-policy reads refused for ended/idle sessions; target-workspace permission checked on switch.
- Remote permission lookups need a bounded deadline (default 3 s) while keeping caller cancellation; every unmapped RPC is a hole (D-11).
- Deactivating a user must ask every holder (Data Table cell naming the agent, Quality open work, etc.) and refuse when it cannot ask (REF-1).

**Deploy, operations and tooling**
- Update helpers must: require build evidence before mutating anything; verify the **named** container, exact tag, readiness and digest for enough replicas (ignore terminating pods); pin every kubectl call and port-forward to the intended context (a concurrent context switch redirected an update); use unique tags (second resolution collided); fail the command and preserve rollback images on mismatch; never stop unrelated kubectl processes when resetting port-forwards.
- A shared generated-code package means **every consumer must be rebuilt** (a proto field reached one service but not the gateway: "invalid wire-format data" / silent drop); a new migration run by concurrent replicas or tests must be advisory-locked.
- Config: a new required env var must be added to the live Deployment *before* the new image (image-only updates do not apply manifest changes); durations in env vars need a documented format (`5m` crashed a parser).
- Environment quirks recorded as operational issues (Windows reserved port ranges, a container restart reviving old images, a compose stack dying with its dependents, FreeSWITCH starting with only the default domain after a recreate) show that **everything the platform needs should be reproducible from declarative config**, not hand-applied.

### 22.3 Tripwires to build up front

| Defect class | Test/technique to include from the start |
|---|---|
| D-1, D-5 | Concurrent retag/revoke vs mutate; stale-snapshot refusal returns `Aborted`; version-conflict tests on every user-visible document |
| D-2, D-3, D-20 | Fault-injection: fail the store/lookup at each step and assert redelivery (not ack, not destructive path); out-of-order event delivery tests |
| D-4, D-6 | Race tests where completion arrives before the cursor/state write; Lua-script atomicity tests |
| D-7 | Two-tenant, same-id tests for every key, alias, cache and secure store |
| D-8 | Boundary tests with 1 MiB inputs, 1,100-tenant cache growth, N parallel requests; deadline/cancel tests; measure work counts (queries issued, children spawned) before and after |
| D-9 | Inject private markers into credentials, remote errors and customer text. Verify no leakage to diagnostics, errors or generic events. Authorized content events require a dedicated protected contract with ACLs, encryption and retention. |
| D-10 | Hostile-input table tests (NUL, invalid UTF-8, CRLF, `..`, NaN, overflow, formula prefixes, alternate UUID spellings); export→import round trip |
| D-11, D-12 | Run every RPC as agent/supervisor/admin/reporting/service/other-tenant and assert each is refused/narrowed as designed; "sibling route" tests |
| D-13 | Rolling-update drill with two pods; kill the owner loop and assert health degrades; shutdown joins workers |
| D-14 | Remove the last rule/group and assert deny; clock-skew and deadline tests on the atomic step |
| D-15 | Repeat the same effect request N times concurrently; assert exactly one external effect |
| D-16 | Restart mid-timer; lose the store at timer fire; missed-notification recovery |
| D-17 | A test-setup assertion of the effective DB role; a CI check that the deployment tool refuses missing evidence |
| D-18 | Component tests for unmount mid-request, tab switch, save-while-editing, id change |
| D-19 | Month-boundary and out-of-order replay tests; concurrent maintenance and migration runs |
| D-21 | Failure injected between each step of every multi-step operation; assert all-or-nothing or a precise partial-result report; a refused create leaves nothing behind |
| D-22 | Rename tests (key unchanged, name changed, events carry both); a dropped publish of each security-relevant event is repaired by the outbox/reconcile |
| D-23 | Two-replica and restart tests for every piece of per-process state; assert no access is granted and no caller is stranded after loss |
| D-24 | Stall a consumer, delete its consumer or stream, replay a stale dead letter; assert the projection resyncs and an alert is raised |
| D-25 | A tripwire listing the unmapped RPCs; a both-roles token is not an administrator; an id that is not the caller's answers like a missing id |
| D-26 | A hidden-failure simulation (untrusted certificate, unreachable server) proves a deadline and a visible failure; a stored "not now" never hides the only entry point; sign-out clears cached per-person state |

### 22.4 Limits of this section

This catalogue keeps the *rule* behind each pitfall, not exact limits or dates. Some areas are covered more
thinly than others (the layout designer, Data Table scaling, quality-report scaling, environment-specific
operational quirks), so treat a missing pitfall in those areas as "not recorded", not "none exists". Add to this
section whenever your own review finds a defect that fits no class above, and add a new class when one recurs.

---

## 23. The document set

| File | Purpose |
|---|---|
| `AI_BUILD_GUIDE.md` | Operating rules for the builder, glossary, a stage-by-stage loading plan, default decisions for open questions, templates for the decision log and traceability matrix. **Read first.** |
| `SYSTEM_OVERVIEW.md` | What the platform is, who uses it, system shape, channel/routing/workflow/admin capabilities, workspaces, governance. **Read second; the explanatory document.** |
| `SYSTEM_BUILD_SPEC.md` (this file) | Normative requirements, build order, acceptance, lessons and pitfalls, known shortcuts to avoid. **The authority for what must be built.** |
| `SYSTEM_BUILD_SPEC_APPENDIX_A…I` | Complete catalogues (A permissions and settings, B limits, C workflow, D events/jobs/pages/widgets) and complete capability requirements (E identity and channels, F routing and time, G workflow and data, H experience and operations, I system architecture and disaster recovery). **Read the section for the stage you build; each is as binding as the spec.** |

Exact route tables, event payload catalogues, proto definitions and table schemas are **not** part of this set:
design them yourself to meet the requirements and record them in your contract catalogue.

**Names of packages and libraries** that appear above (for example `tenantlimits`, `eventbus`, `permcheck`) are
suggested names, not required ones.

**Keeping this file current:** update it when a *requirement, invariant, build-order dependency or lesson* changes —
not for status. If a day-one improvement in §15 is built into the new system, mark it done here.


---

## 24. Additional capability requirements (appendices)

The requirements in §1–§23 state the architecture, invariants and the core of each capability. The **complete** rules for the capabilities below, and every catalogue a builder needs from nothing, are in the appendices. An appendix requirement is as binding as a requirement in this file; where an appendix extends an ID in this file the appendix adds rules and never weakens the original.

### 24.1 Appendix map

| Appendix | File | Contents |
|---|---|---|
| **A** | `SYSTEM_BUILD_SPEC_APPENDIX_A_PERMISSIONS_SETTINGS.md` | Complete permission catalogue (keys, on-screen names, taggable, self-service), admin resource rows, settings catalogue (default + override), feature switches, channel entitlements |
| **B** | `SYSTEM_BUILD_SPEC_APPENDIX_B_LIMITS.md` | Complete tenant limits catalogue (area, unit, default, minimum, ceiling, meaning) and the fixed safety bounds |
| **C** | `SYSTEM_BUILD_SPEC_APPENDIX_C_WORKFLOW_CATALOGUES.md` | Workflow types and step restrictions, complete step catalogue with fields and exits, the Enqueue step, variable kinds and operations, the expression language (grammar, limits, every function), every system variable, every built-in system prompt |
| **D** | `SYSTEM_BUILD_SPEC_APPENDIX_D_EVENTS_JOBS_PAGES.md` | Streams and every event, core-bus signals, every background job/sweep/timer, administration and workspace pages with permissions, the layout widget catalogue, task-type capacity rules |
| **E** | `SYSTEM_BUILD_SPEC_APPENDIX_E_CAPABILITIES_IDENTITY_CHANNELS.md` | Authorization profiles, login messages, chat display name, feature switches, chat widget questions, sign-in sessions and idle policy, dial plans and channel configurations, digital channels (chat, SMS, e-mail, WhatsApp, custom API) |
| **F** | `SYSTEM_BUILD_SPEC_APPENDIX_F_CAPABILITIES_ROUTING_TIME.md` | Dispositions and wrap-up, preferred-agent hold / customer history / busy lease, queue callbacks and Call Later, schedules, queue position and estimated wait |
| **G** | `SYSTEM_BUILD_SPEC_APPENDIX_G_CAPABILITIES_WORKFLOW_DATA.md` | Post-interaction and survey, Data Tables and access rules, Custom Information, Web Request / File Library / Secure Destinations, agent buttons and banners, contacts and directories, call recording, secure variables and protected digit collection |
| **H** | `SYSTEM_BUILD_SPEC_APPENDIX_H_CAPABILITIES_EXPERIENCE_OPERATIONS.md` | Layouts, supervisor monitoring / phone / call waiting, Quality Management, Interaction Log and Historical Reporting, operator console, media library, background worker pool, TaskInitiator and API Gateway in full |
| **I** | [Appendix I](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md) | System topology, state authority, backup, restore and recovery acceptance, optional hosted voice |

### 24.2 Requirement-ID prefixes introduced

| Prefix | Area | Where | Tier |
|---|---|---|---|
| TOP | Deployables, trust boundaries and dependencies | I.1 | T0 onward |
| DR | Durable recovery, backup, failover and validation | I.2–I.5 | T0 onward |
| HVP | Optional hosted voice and subscriber control | I.6 | T4 extension |
| `PCT`, `SET`, `CHN` | Permission, settings and channel catalogues | A | T0–T5 |
| `LIM` | Limits catalogue rules | B | T0–T5 |
| `WFC`, `ENQ`, `VKD`, `EXP` | Workflow types, steps, Enqueue, variables, expressions | C | T3 |
| `CAP` | Task-type and capacity rules | D.8 | T1 |
| `AP` | Authorization profiles | E.1 | T7 (defined T3) |
| `LM` | Login messages | E.2 | T5 |
| `CDN` | Chat display name | E.3 | T2 |
| `FS` | Tenant feature switches | E.4 | T5 |
| `CW` | Chat widget questions and visitor identity | E.5 | T2 |
| `SES` | Sessions, idle policy, workspace switching, tenant portal | E.6 | T5 |
| `DPL`, `CFG` | Dial plans; routing, messaging, e-mail and widget configurations | E.7 | T2 / T4 |
| `DCH` | Digital channels | E.8 | T2 / T7 |
| `DSP` | Dispositions, groups, wrap-up timer | F.1 | T1 → T5 |
| `ACD-17…25` | Preferred-agent hold, customer history, busy lease, queue facts, queue configuration | F.2 | T2 / T6 |
| `CBK` | Queue callbacks, Call Later, alert workflows | F.3 | T3 |
| `SCH-2…17` | Schedule service | F.4 | T3 |
| `QPW` | Queue Position and estimated wait | F.5 | T3 |
| `PIX` | Post-interaction behaviour and survey | G.1 | T3 / T4 |
| `DT-2…13`, `DAR` | Data Tables and Data Access Rules | G.2 | T7 |
| `CI` | Custom Information | G.3 | T7 |
| `WEB-2…17` | Web Request, File Library, Secure Destinations | G.4 | T7 |
| `BTN` | Agent buttons, banners, connectors | G.5 | T7 |
| `CON` | Contacts and directories | G.6 | T7 |
| `REC`, `SECV`, `PDT` | Recording and Secure Pause; secure variables; protected digit collection | G.7 | T4 / T7 |
| `LAY` | Workspace layouts | H.1 | T5 |
| `MON`, `PHN` | Supervisor monitoring; supervisor phone, lease, call waiting | H.2 | T6 (PHN-1…5 T4) |
| `QMG` | Quality Management | H.3 | T6 |
| `ILG`, `HRP` | Interaction Log; Historical Reporting | H.4 | T2 / T6 |
| `OPC`, `MLB`, `BWP`, `INT-8…11`, `GWY` | Operator console; media library; worker pool; TaskInitiator; API Gateway | H.5 | T0 / T2 / T3 / T4 |

### 24.3 Placement in the build order (extends §17)

| §17 step | Added capabilities built or laid down in that step |
|---|---|
| 0–1 | `LIM`, `PCT`, `SET` catalogue mechanics; gateway ticket signer, ingress bounds (`GWY`) |
| 2–3 | Session record, session id in tokens, edge liveness check, idle policy (`SES-1…6`) |
| 4 | `DSP-1…3`, `CAP`, `ACD-22…25`; the preferred-agent hold and history stores are specified here and built when stickiness is needed (step 9/14) |
| 5 | Agent workspace pages and the layout canvas foundations (App. D.6, D.7) |
| 6 | `INT-8…11` (durable dispatch, every interaction exists, parties, customer key) |
| 7 | `ILG`, `HRP-1…4` |
| 8 | `CDN`, `CW`, `CFG`, `DCH-1…10` (chat, SMS, e-mail); `DPL-1…2` |
| 9 | `SCH-2…17`, `QPW`, `CBK-1…9`, `PIX`, `WFC`, `ENQ`, `VKD`, `EXP`, `MLB`, App. C catalogues; `ACD-17…21` when stickiness is built |
| 10 | `DPL-3…4`, `REC`, `PDT`, `SECV`, `CBK-8/15`, `OPC`, `PHN-1…5`, `BWP` |
| 11 | `LAY`, `LM`, `FS`, `CON`, `SES-7…10`, limits and settings UIs, terminology tripwires |
| 12 | `MON`, `PHN-6` |
| 13 | `QMG`, `HRP-5` |
| 14 | `DT`, `DAR`, `CI`, `WEB`, `BTN`, `AP`, `DCH-11…14` |
| 15 | Every item in the "stated limit" lists of §21.1 that the owner chooses to close |

### 24.4 Acceptance additions (extends §20)

In addition to §20, a milestone that touches an area below is not done until its verification paragraph in the appendix passes. The cross-cutting checks are:
1. **Self-service and role-floor RPCs:** every RPC that is decided by the handler (own-entries-only, role floor) is pinned in a tripwire that lists exactly which RPCs are unmapped in the permission-rule table and fails for a new unclassified RPC (own contacts, own layout, chat display name, login messages in supervisor mode, directory management).
2. **Fence completeness:** exercise each holder in the delete matrix (including Appendix G.2 DT-9, F.1 DSP-6, H.3 QMG-13). Verify safe unlinking where supported, refusal of broken or unverifiable dependencies and successful removal of unused ordinary objects.
3. **Two-replica and restart drills** for every piece of per-process state (D-23): monitor sessions, secure-value keys, survey timers, phone lease, event-stream tickets, idle-state monitors, web-request in-flight steps.
4. **Failure-injection** for the durable-before-effect rules: custom-information publish, e-mail cursor, WhatsApp inbox, TaskInitiator outbox, callback variable write, quality force-delete (discard succeeds, delete fails).
5. **Secrecy drills:** marker injection into authorization profile secrets, secure variables, protected digits, web-request headers and webhook secrets must never appear in logs, errors, events, Interaction Log entries or API reads.
6. **Real-client walks** per §20.1 for monitoring, phone lease/hand-over, call waiting, recording and Secure Pause, protected digit collection, e-mail against a real provider, WhatsApp with a real account, and layout designers by drag and keyboard.

### 24.5 Tripwires added (extends §22.3)

| Area | Test or technique to include from the start |
|---|---|
| Permissions | Every catalogue key has an on-screen name and help text; a key defined only in the catalogue reaches Master Admin; the unmapped-RPC list is pinned (above) |
| Settings / limits | Every setting and limit used in code is registered; the browser fallback defaults and the catalogue document regenerate without diff |
| Workflow steps | Palette ⇔ server rule ⇔ documentation table agree (including the safe-step sets of alert, post-interaction and button workflows); the expression checker never refuses an expression that runs; every built-in variable has a declared shape |
| Schedule | Property tests over DST, overnight windows, `24:00`, `00:00–00:00`, fractional seconds and invalid zones, on **both** evaluation paths |
| Callbacks | Concurrent defers cannot exceed the attempt cap; a trunk-lookup failure never spends an attempt; secure variables never reach the callback store |
| Queue Position | The Sales/VIP/SalesSupport worked example; hypothetical reads never mutate; mirror test against the matcher |
| Data Tables | Concurrent unique writers; export ⊂ import; secure cell moved to another row does not open; hidden-column probe returns nothing |
| Web Request | DNS-rebinding and private-address refusals; secure value in query refused; echo check; full pool ⇒ `busy` with nothing sent |
| Digital channels | Deterministic ids on retry (e-mail, WhatsApp); signature over raw bytes; unknown vs failed outcomes never auto-resent; idle-monitor claims exactly once across replicas |
| Monitoring | Omitted notify-agent tells the agent; foreign SIP user's leg killed; transfer ends sessions; restart re-adopts with the talk leg parked |
| Layouts | Lock beats own layout; resize-only cannot change structure; concurrent saves conflict; share links answer identically when invalid; force reload without permission stores nothing |
| Quality | Evaluator cannot score a leg they handled (even Master Admin); unshared evaluation answers 404 in the same words as a missing one; refused sample leaves nothing behind |
| Sessions | An idle session cannot be revived by the call that checks it; a policy read is not activity; a switch token never outlives the presented one |

### 24.6 Open decisions raised by the added capabilities

These feed the guide's default decisions (guide §6, items 16–24): campaign rename propagation to name-referencing digital configurations; webhook authentication for providers that cannot sign; retention of recordings, transcripts and the Interaction Log; hold audio during a live Web Request wait; HttpOnly session secret; per-user short-lived SIP credentials; evaluator-visible evidence for agents; notification mechanism for Quality Management; per-tenant control of queue-position and estimated-wait parameters.
