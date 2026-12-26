# ProjectPoutine — System Overview: What the Platform Must Support

**Audience:** an AI (or a team) that will build this platform from scratch, and anyone who needs the whole
picture of the system before reading the requirements. Read `AI_BUILD_GUIDE.md` first, then this file, then
`SYSTEM_BUILD_SPEC.md`.
**Scope:** the capabilities the system has to provide — channels, routing, workflows, administration, the
people-facing workspaces, security and operations — and the architectural decisions that make them hold together.
**How it relates to the build spec:** this document *explains* the system. `SYSTEM_BUILD_SPEC.md` is the
*normative* document (requirements with IDs, build order, acceptance, pitfalls). Where they differ, the build spec
wins.
**What this is not:** a route table, schema reference or status log. Define exact contracts yourself.

---

## Contents

1. [What the platform is](#1-what-the-platform-is)
2. [Architectural principles](#2-architectural-principles)
3. [Who uses it](#3-who-uses-it)
4. [System shape](#4-system-shape)
5. [The life of an interaction](#5-the-life-of-an-interaction)
6. [Channel capabilities](#6-channel-capabilities)
7. [Routing and agent-handling capabilities (ACD)](#7-routing-and-agent-handling-capabilities-acd)
8. [Workflow capabilities](#8-workflow-capabilities)
9. [Administrative functions](#9-administrative-functions)
10. [The workspaces: what each audience can do](#10-the-workspaces-what-each-audience-can-do)
11. [Quality management, reporting and observability](#11-quality-management-reporting-and-observability)
12. [Security, tenancy and data governance](#12-security-tenancy-and-data-governance)
13. [Infrastructure, deployment and non-functional requirements](#13-infrastructure-deployment-and-non-functional-requirements)
14. [Scope boundaries and decisions to settle](#14-scope-boundaries-and-decisions-to-settle)
15. [The document set](#15-the-document-set)

---

## 1. What the platform is

The platform is a **multi-tenant Contact Center as a Service (CCaaS)** system. A *tenant* is one
customer organization running its own contact center on shared infrastructure. The platform:

- **Receives customer interactions** on many channels — voice, web chat, SMS, email, WhatsApp, and
  tenant-defined custom channels — and normalizes every one of them into a single abstraction, the **Task**.
- **Decides what happens to each interaction**: run it through a tenant-authored **workflow** (IVR
  menus, prompts, data lookups, schedules, web requests, callbacks) and/or **route** it to an
  **agent** through queues, presence, capacity and attributes.
- **Gives people the tools to handle and manage that work**: an Agent Workspace (handle
  interactions), a Supervisor Workspace (monitor, listen, coach, barge, manage), a Quality
  Workspace (score and coach), a Reporting Workspace (history and statistics) and an Admin
  Workspace (configure everything).
- **Gives the platform operator a separate control plane** (the operator console) to create tenants, set their
  commercial limits and feature switches, and manage telephony (trunks, DIDs, extensions).

The target uses Go services with gRPC contracts, NATS JetStream for events, PostgreSQL for durable state
and Redis for real-time matching. The [V2 build](V2_ARCHITECTURE.md#runtime-map) combines embedded
handlers, private HTTPS services and workers on a single-node local cluster with a separate Docker web
relay. The service diagrams and ownership rules below describe the intended architecture.

---

## 2. Architectural principles

These are the decisions every capability below is built to respect. The normative versions, with IDs, are in `SYSTEM_BUILD_SPEC.md` §2 (invariants INV-1…20).

| Principle | What it means in practice |
|---|---|
| **Multi-tenancy at three layers** | The API Gateway takes the tenant from the verified JWT, never from client input; every service re-validates it; Postgres Row-Level Security (`app.current_tenant`) is the last line of defence. One namespace per environment, not per tenant. |
| **Strict domain boundaries** | Routing logic never touches media; media gateways never route; services never read or write each other's tables. Cross-service needs go over gRPC contracts (`/proto`) or the event bus. One shared Postgres instance is intentional — *table ownership* is the boundary. |
| **Event-driven, with synchronous contracts where an answer is needed** | Facts that happened are immutable events on NATS JetStream (`tenant.{tenant_id}.{domain}.{event}`, durable and replayable). "I need an answer now" is gRPC. Redis is *not* the event bus. |
| **One front door for work** | Every channel creates work through TaskInitiator, which resolves a **Campaign** and publishes `task.received`. Gateways never enqueue directly. |
| **Decide ≠ do** | Workflow/IVR decides what should happen; Voice Gateway, Digital Channels Gateway and Task Router *do* it. The engine never touches a customer connection itself. |
| **AI-ready, not AI-dependent** | No core service may block on an AI service. Event streams are replayable and media can be tapped (forked), so AI consumers can be attached later without changing producers. |
| **Server-side enforcement** | The API checks prerequisites on every path. The UI prevents invalid actions and explains the steps required to make them valid. Warnings cannot override these checks. |
| **Default + override settings** | A tenant default and a workflow/campaign override are defined once in a catalogue and resolved most-specific-wins, with the source recorded in logs. |
| **Configurable, not hard-coded** | Behavior choices (how a node reads data, which channel a button affects) are per-feature options with a strict default. Size/capacity limits live in one catalogue and are editable in the operator console, never a constant. |
| **Traceable by construction** | New features must leave enough logs / API responses / UI state to reconstruct what happened after the fact; leveled tracing correlates runs across services. |
| **Kubernetes-first networking** | No hard-coded hostnames between services; everything is environment/ConfigMap driven so the same code runs on any conformant cluster. |

---

## 3. Who uses it

| Persona | Entry point | What they need from the platform |
|---|---|---|
| **Platform operator** | **Operator console** | Create and deactivate tenants, set size limits and paid-feature switches, enable channels, manage voice providers, trunks, DIDs, extensions, SMS numbers, TTS key, dead letters. |
| **Tenant administrator** | **Admin Workspace** | Configure users, permissions, queues, channels, campaigns, workflows, schedules, data, agent experience, and tenant-wide settings — scoped by permission and tag. |
| **Agent** | **Agent Workspace** | Sign in, set status, receive offers, handle voice/chat/SMS/email/WhatsApp, wrap up with dispositions, see history, contacts and custom information, use buttons, view own quality feedback. |
| **Supervisor** | **Supervisor Workspace** | Watch queues and agents live, change agent attributes, monitor/listen/coach/barge, use a phone, post login messages, manage contact directories and layouts. |
| **Quality reviewer / manager** | **Quality Workspace** | Build scorecards, review interactions of any channel, score and annotate, sample and assign work, report, resolve agent disputes, create coaching follow-ups. |
| **Reporting analyst** | **Reporting Workspace** | Queue and agent statistics, service-level attainment, interaction search, transcripts, custom-information filtering. |
| **Customer** | The channel itself | Reach the right place, get treatment while waiting (prompts, position, estimated wait, callback), and be served. |
| **External systems** | Webhooks, Web Request step, provider APIs | Deliver inbound messages, receive outbound requests and wrap-up sync, supply carrier/messaging services. |

A shared **Tenant Portal** (`<tenant-subdomain>.<base-host>`) is the landing page that resolves the
tenant from its sub-domain and links to whichever workspaces the signed-in user may open.

---

## 4. System shape

```mermaid
flowchart TB
    subgraph Clients["People and customers"]
        AW[Agent Workspace]
        SW[Supervisor Workspace]
        QW[Quality Workspace]
        RW[Reporting Workspace]
        ADM[Admin Workspace]
        PORTAL[Tenant Portal]
        OPS[Operator console]
        CUST[Customers: phone, web chat, SMS, email, WhatsApp, custom API]
    end

    subgraph Edge["Edge"]
        GW[API Gateway<br/>REST + WebSocket tickets + JWT]
    end

    subgraph Channels["Channel ingestion / delivery"]
        VMG[Voice/SIP Media Gateway]
        FS[FreeSWITCH telephony edge]
        DCG[Digital Channels Gateway<br/>chat, SMS, email, WhatsApp, custom]
        SWR[Hosted voice provider<br/>optional]
        HVS[Hosted subscriber service<br/>optional]
    end

    subgraph Core["Orchestration core"]
        TI[TaskInitiator]
        WF[Workflow / IVR Engine]
        TR[Task Router — ACD]
        APS[Agent & Presence]
        QP[Queue Position]
        SCH[Schedule]
        ML[Media Library]
    end

    subgraph Identity["Identity & configuration"]
        TIM[Tenant & Identity]
        SYS[Operator API]
    end

    subgraph Insight["Data & insight"]
        HR[Historical Reporting]
        IL[Interaction Log]
        QM[Quality Management]
        BGW[Background Worker Pool]
    end

    subgraph Infra["Infrastructure"]
        PG[(PostgreSQL + RLS)]
        RD[(Redis)]
        NATS[(NATS JetStream)]
    end

    CUST --> FS & DCG
    AW & SW <-- SIP/WSS and media --> FS
    VMG <-- ESL --> FS
    VMG --> SWR
    HVS --> SWR
    AW & SW & QW & RW & ADM & PORTAL --> GW
    OPS --> SYS
    GW --> TIM & TR & APS & HR & IL & QM & WF & SCH & ML & DCG & VMG & HVS
    VMG --> TI
    DCG --> TI
    TI --> TIM
    TI -- task.received --> NATS
    NATS --> WF & TR
    WF --> TR
    WF --> VMG & DCG & ML & SCH & QP
    NATS --> APS
    GW <-- WebSocket proxy --> APS
    TR -. events .-> NATS
    NATS -. durable .-> HR & IL & BGW & QP & WF
    SYS --> TIM
    SYS --> FS & VMG & HVS & NATS
    TIM & TI & TR & WF & DCG & ML & SCH & HR & IL & QM & BGW & SYS & HVS --> PG
    GW & TR & APS & VMG --> RD
    QM --> HR
```

### 4.1 Services at a glance

Sixteen services plus the operator console's backend. Ownership and contracts are
specified in `SYSTEM_BUILD_SPEC.md` §4; design the exact routes and event payloads yourself.

| Service | Responsibility | Deliberately does **not** own |
|---|---|---|
| **API Gateway** | Single external entry: REST (grpc-gateway), JWT validation, WebSocket ticket minting and proxying, sign-in session checks. | Business logic. |
| **Tenant & Identity** | Tenant registry; users; bcrypt login; ES256 JWT issuance with key rotation; sign-in sessions and idle policy; permission groups, tags and tag-scoped grants; Campaigns; Routing Configuration; messaging/email/chat-widget configs; Authorization Profiles; settings (tenant defaults); channel entitlements; tenant limits and feature switches; workspace layouts; login messages. Most upstream service. | Per-item tag storage (owners keep their own tag ids), routing, media. |
| **TaskInitiator** | Durably records channel intake and resolves its destination (routing rule → Campaign → per-task-type Flow). Publishes task.received through an outbox. | Routing decisions and workflow execution. |
| **Task Router** | The ACD "brain": Agent/Task/Reservation state machines, queues, statuses, attributes, dispositions, task types, FIFO + capacity matching, wrap-up, transfers, callbacks, customer-agent history, custom-information live store. | Media, workflows, presence sockets. |
| **Workflow / IVR Engine** | Flow definitions and execution (graph walk with park/resume), variables, expressions, Data Tables, Web Request, post-interaction workflows and surveys, agent-button workflows. | Audio playback, message sending, enqueueing (calls out to the owners). |
| **Voice/SIP Media Gateway** | FreeSWITCH (ESL), or an optional hosted-provider adapter: call setup, prompts/DTMF/MOH, agent legs, call control, transfers, recording, Secure Pause, monitoring (listen/coach/barge), supervisor phone, call waiting. | Routing logic. |
| **Digital Channels Gateway** | Webhooks, widget serving, chat WebSocket, SMS (via a provider adapter), IMAP/SMTP email, WhatsApp (Meta Cloud API), Custom API; durable conversations and transcripts; agent reply delivery. | Per-tenant provider credentials (Identity), routing. |
| **Agent & Presence** | Live WebSocket per signed-in agent and a tenant-wide supervisor broadcast; per-agent filtered event relay. | Routing eligibility. |
| **Queue Position** | Estimates position and wait from a projection seeded and reconciled from Task Router snapshots and maintained by events. | Matching. |
| **Schedule** | Operating hours, holidays, events, expiring overrides, time zones, callback-closing cutoffs. | Using the answer. |
| **Media Library** | TTS and uploaded audio as telephony-ready assets, built-in tenant-overridable system prompts, File Library, recording lookup. | Calling Google TTS directly (uses the operator console's TTS proxy). |
| **Historical Reporting** | Durable ingestion of the full event catalog; `interaction_facts`, interval rollups, chat transcripts, custom-information values; read API. | Anything in a real-time path. |
| **Interaction Log** | Plain-English per-interaction story ("Joined queue sales", "Offered to an agent"). | Real-time paths. |
| **Quality Management** | Scorecards, evaluations, annotations, assignments/sampling, feedback, disputes, coaching follow-ups, reports; per-tenant paid feature. | Recordings/transcripts (reads through owners). |
| **Background Worker Pool** | Database-as-a-queue jobs (wrap-up sync to a tenant URL with retry/backoff). | — |
| **Hosted voice subscriber service** (optional) | Browser subscriber token minting and operator-only management of the provider subscriber pool. | Call orchestration, which is owned by Voice Media Gateway. |
| **Operator API** | Operator backend: tenants, limits, providers, trunks/extensions/DIDs, TTS key, dead letters. | Run like any other service; separate from the tenant-facing services. |

**Shared responsibilities in the target design** — `tenantctx`, `eventbus`, `pgtenant` (RLS), `pgqueue`, `jwtauth`,
`svcauth`, `redact`, `health`, `config`, `trace`, `permissions`/`permcheck` (catalog and
enforcement), `settings`, `tenantlimits`, `tenantpurge`, `refcheck`, `itemtags`, `channels`/`channelgate`,
`featuregate`, `egress` (guarded outbound HTTP), `secretbox`, `interactionlog`.

---

## 5. The life of an interaction

```mermaid
flowchart LR
    A[Customer contacts<br/>a channel address] --> B[Channel gateway<br/>normalizes it]
    B --> C[TaskInitiator.CreateTask]
    C --> D{Routing Configuration<br/>tenant + channel + address}
    D -->|campaign| E[Campaign → Flow for this task type]
    D -->|queue / workflow| F
    E --> F{Destination}
    F -->|workflow| G[Workflow/IVR walks the Flow<br/>prompts · menus · lookups · schedule · callbacks]
    F -->|queue| H
    G --> H[Enqueue to queue<br/>optional in-queue treatment]
    H --> I[Task Router matches<br/>presence · capacity · attributes · preferred agent]
    I --> J[Reservation offered to agent]
    J -->|accepted| K[Active: conversation / call]
    J -->|rejected / timeout| I
    K --> L[Wrap-up + disposition]
    L --> M[Completed]
    M --> N[Post-interaction workflows · survey · wrap-up sync]
    M --> O[Reporting · Interaction Log · Quality]
```

**Task states:** `Pending → Reserved → Active → (WrapUp →) terminal`. **Reservation states:**
`Offered → Accepted | Rejected | Superseded`. Before the queue, TaskInitiator tracks the pre-queue
lifecycle (`Received`/`Processing`/`Abandoned`). A task may also be **Deferred** (a queue callback
paused without losing its place).

Key properties the design guarantees:

- **Durability of an offer.** An offer shown only via a live WebSocket push is *not* durable; any
  ACD client must also recover the reservation from Task Router's state (a hard-won lesson: see ACD-9 in the build spec).
- **Asynchronous intake.** TaskInitiator publishes `task.received` so neither Workflow/IVR nor Task
  Router has to be synchronously available at intake time.
- **A stable `interaction_id`** correlates a Task that is cancelled and replaced (a call converted to
  a callback, a transfer) across Task Router, TaskInitiator, Historical Reporting and the Interaction Log.
- **Fail-open vs fail-closed is chosen per feature**, and recorded: surveys and optional treatment
  fail open (never trap a caller); security, entitlement, deletion and permission checks fail closed.

---

## 6. Channel capabilities

### 6.1 Channel matrix

The platform's finite channel-family catalogue has eight entries. Task Router's
**task-type IDs** remain the channel identity for routing, capacity and customer-agent history; a
"family" is only the commercial/entitlement grouping.

| Channel | Inbound | Agent reply / outbound | Provider / transport | Default on | Scope |
|---|---|---|---|---|---|
| **Voice** | SIP trunk DID, WebRTC browser softphone | Agent leg via the gateway; hold/mute/transfer/end; outbound caller-ID per Campaign/workflow | FreeSWITCH behind a provider interface (an optional hosted provider may be added) | yes | Required (tier T4) |
| **Web chat** | Embeddable widget script + customer WebSocket | Live two-way agent chat, typing indicator, system messages; comfort messages, idle timeout, transcripts, agent display name | Digital Channels Gateway | yes | Required (T2) |
| **SMS** | Provider webhook | Agent reply and new outbound text (permission-gated); durable transcript outbox; last-agent facts | An SMS provider adapter | yes | Required (T2) |
| **Email** | IMAP mailbox poller (tenant's own mail server) | Agent reply over SMTP with `In-Reply-To`/`References` threading; a follow-up continues the in-flight Task | IMAP/SMTP (with TLS and OAuth) | yes | Required (T2) |
| **WhatsApp** | Provider webhook (signed, account-bound) | Assigned agent text replies, 24-hour window check | Meta Cloud API, tenant-owned encrypted credentials | **off** | Extended (T7); templates, attachments optional |
| **Custom channels** | Authenticated JSON webhook | Guarded HTTP JSON reply | Custom API | yes | Extended (T7) |
| **Telegram** | — | — | — | off | Identifier reserved; optional |
| **X Direct Messages** | — | — | — | off | Identifier reserved; optional |

### 6.2 Cross-channel capabilities

The platform requires these to behave the same way on every channel:

- **Campaigns as the common entry point.** A Campaign is a named, task-type-agnostic container; one
  Campaign can service voice, chat and email, each with its own Flow, so an administrator thinks of
  "Customer Service Main" as one thing with several doors. There is deliberately no wildcard fallback.
- **Routing Configuration.** Tenant + channel + address (a DID, a widget, a mailbox) maps to a
  destination (queue, workflow or Campaign), exact-match only.
- **Channel entitlements.** Operators enable or disable a channel per tenant in the operator console. Enforcement is
  server-side at intake, enqueue, task-type registration, and configuration. Disabling is
  refused while anything uses the channel (no force-disable). Pickers (Enqueue, last-agent) only offer
  channels that are enabled *and* configured.
- **Capacity.** Per-channel capacity on each agent (voice is capped at one live call unless call
  waiting is enabled for the tenant).
- **Agent stickiness.** Prefer the last agent (or a named preferred agent from a variable) on any
  channel, keyed by a platform-minted `customer_key` made once at TaskInitiator, optionally holding the
  interaction for a preferred agent for a bounded time.
- **Conversations and transcripts.** Chat, SMS, email and WhatsApp conversations are persisted;
  transcripts are served by Historical Reporting and downloadable.
- **Contacts.** Shared and personal contacts, named contact directories offered to agents by layout.
- **Provider boundary.** Provider credentials live in Tenant & Identity (encrypted at rest);
  gateways resolve them by service-token RPC and never expose them on a REST route.

### 6.3 Voice-specific capabilities

| Area | Capability |
|---|---|
| **Call control** | Answer, hold, mute, end, keypad/DTMF; cold transfer to agent or queue (blind, digits-only phone transfer through the gateway — a browser never moves a call itself). |
| **IVR primitives** | Prompts (TTS or uploaded audio), music on hold, menus, DTMF collection, voicemail. |
| **Secure data** | *Secure variables* are never logged and are sealed with one-time keys; *protected DTMF* collects card/PIN digits through FreeSWITCH Lua without the platform ever holding them in clear. |
| **Recording** | Tenant default → queue → campaign → workflow override hierarchy; **Secure Pause** the recording for a bounded time; stable capture identity for each recorded handling segment. |
| **Callbacks** | Convert a waiting call to a queue callback ("Call Later") with default/override time, defer reasons, notes, alerts when estimated wait/position crosses a threshold, scheduled "call at" callbacks. |
| **In-queue treatment** | Looping basic treatment or a full treatment workflow while waiting; position and estimated wait announcements. |
| **Post-call survey** | Caller held on the line after the agent hangs up; fail-open with a 15-minute limit. |
| **Supervisor monitoring** | Listen, who-is-talking lamps, coach (agent only), barge (both), optional agent notice; several supervisors at once; each monitored call shows by whom. Non-voice interactions can be monitored by reading the conversation. |
| **Supervisor phone** | A baseline softphone in the Supervisor Workspace with a lease so it never collides with the same person's agent phone; keypad, hold, transfer. |
| **Agent buttons** | Custom agent buttons can trigger a workflow, conference, or "return to agent when complete" against the live call. |
| **Telephony administration** | SIP domains, extensions, DIDs, gateways/trunks, dial plans, SIP NAT keepalive — via the operator console. |
| **Dial plans** | Named lists of allowed number patterns assigned to groups and users; every manual call and phone transfer is checked with the caller's **own** token before any telephony command is built; a person with no plan cannot dial (Appendix E.7). |
| **Phone lease and call waiting** | One extension has one registration, so a per-user lease decides which workspace's phone holds it; with the tenant setting on, a second queue call can wait on the browser softphone (Appendix H.2). |
| **Voice after sign-in** | Neither sign-in page has an "enable voice" box: every arrival with voice off offers *Turn on voice?*, and an unreachable voice server is reported with a clear action, never an endless "connecting". |
| **Protected digit collection** | Secure digits travel from the telephony server to the media gateway over mutual TLS with a pinned certificate and a one-shot sealing key, never as plain events or logs; there is no insecure fallback (Appendix G.7). |

---

## 7. Routing and agent-handling capabilities (ACD)

Task Router owns *all* ACD state; no other service decides who a Task goes to.

| Capability | Description |
|---|---|
| **Queues** | Named queues with per-queue service-level target, abandonment, wrap-up timer, post-interaction configuration, Custom Information selection, call-recording value, button workflow. Tag-scoped. |
| **Agents and capacity** | Agent per user (auto-provisioned from Admin Workspace); per-channel capacity; queue membership; a deactivated user's agent leaves routing. |
| **Statuses (presence)** | Tenant-defined status registry (Available, On Call, Wrap-Up, Offline and custom), with a stable key/id/display-name identity. |
| **Attributes** | Tenant-defined attributes assigned to agents and required by interactions; exact-match eligibility. Supervisors may assign them within their tag scope. |
| **Matching** | FIFO + capacity matching over eligible agents; preferred-agent hold; direct-to-agent enqueue as its own primitive (bypasses presence/capacity checks but still needs an agent). |
| **Offer lifecycle** | Reservation offered → accepted / rejected / superseded; durable and recoverable, not WebSocket-only. |
| **Transfers** | Cold and warm transfers to a queue or a specific agent (routing state); a voice-side warm/consult conference is out of scope (spec §21). |
| **Wrap-up and dispositions** | Wrap-up timer (default + override), **disposition groups** offered per queue / Enqueue step (Add or Replace), enforced by the API (`SetTaskDisposition`), not just the picker. |
| **Callbacks** | Deferred state keeps place in queue; defer reasons/lists; scheduled callbacks; alert workflows on wait/position thresholds. |
| **Queue Position & estimated wait** | Position respects attribute eligibility and deferred callbacks resuming in a look-ahead window; EWT from live handle-time samples blended with an optional historical prior; withheld when ungrounded, never guessed. |
| **Queue statistics for workflows** | `GetQueueAgentCounts`: logged in, available, on an interaction, logged in but not available, assigned. |
| **Custom Information** | Named per-interaction facts (a "reported" flag on a workflow variable) written by workflows, visible/editable by agents, stored for reporting. |
| **Customer–agent history** | History keyed by `customer_key` for stickiness on every channel. |
| **Busy-elsewhere lease** | An agent busy on a supervisor phone call is not offered a voice call. |
| **Preferred-agent hold** | A task may be held for one named agent for a bounded time (optionally going first); every static gate still applies to that agent (Appendix F.2). |
| **Dispositions in depth** | Groups; Add or Replace at the queue and the Enqueue step; system default groups; a wrap-up timer resolved through layers; removals per interaction (Appendix F.1). |
| **Queue configuration** | Per-channel wrap-up, service-level target, dispositions, defer reasons, post-interaction rows, Custom Information, recording value and one Button Workflow per queue (Appendix F.2). |

Matching refinements that the original spec listed as future (supervisor force-routing, bullseye /
attribute relaxation over time, queue timeouts) are optional extensions (build spec §21).

---

## 8. Workflow capabilities

Workflow/IVR is the platform's treatment-and-logic engine. It runs a tenant-authored **Flow** — a
directed node graph — before or instead of hard-queueing a Task, and again during and after the
interaction.

### 8.1 Workflow types and where they run

| Kind | Used for |
|---|---|
| **Voice workflow** | Live calls (audio, DTMF). |
| **Digital workflow** | Chat, SMS, email (and other text channels). The type is permanent and enforced at save. |
| **In-queue treatment** | A second, concurrent walk while the Task is `Pending`/`Reserved`. |
| **Callback alert workflow** | Restricted step set; runs when a waiting callback's wait/position crosses a threshold. |
| **Post-interaction workflow / survey** | Runs on disconnect or wrap-up; a voice survey runs on a held caller. |
| **Button workflow** | Run from a custom agent button or banner. |

A Flow's terminal outcome is explicit. **Disconnect**, **Enqueue**, **Sub-Workflow**, and typed voicemail or callback handoffs are defined in the step catalogue. A **Sub-Workflow** is a
tail call to another workflow of the allowed type. There is no implicit dead-end fallback.

### 8.2 Step catalog (voice / digital availability)

| Group | Steps |
|---|---|
| **Start** | Initiator (entry point; carries In Queue Treatment, outbound ANI, callback pre-notification). |
| **Voice interaction** | Audio, Music on Hold, Menu, Collect Digits (can fill a *secure* variable), Voicemail. *(voice only)* |
| **Digital interaction** | Reply Message (optionally waits for the customer's next message). *(digital only)* |
| **Routing outcomes** | Enqueue (with treatment, callback, preferred-agent, disposition and Custom Information choices), Transfer to Agent, Callback, Sub-Workflow, Disconnect. |
| **Information** | Queue Info (position, waiting, estimated wait), Queue Stats (agent counts), Schedule (open/closed/override), Time Zone Difference, Data Table (row lookup). |
| **Logic and data** | Condition and Set Variable (a small expression language with a rule builder and a Try-it panel), Attributes (add/remove/clear), List (add/remove/clear on list variables), Log Entry. |
| **External** | **Web Request** — any method, headers, query, Basic/Bearer/API-key/OAuth Authorization Profile, JSON/text/XML/form/form-data/file/binary/GraphQL/raw, WebSocket messages; keep status, body, headers and picked values in variables; status-code exits; all outbound traffic goes through a guarded egress client, which refuses private addresses. |
| **Agent screen** | Widget Notification (banner on the handling agent's screen). |

Steps are offered only to the workflow types that can run them; Workflow/IVR **refuses the save**
with a plain sentence otherwise (the editor palette, the doc table and server rules are kept in sync
by tests).

### 8.3 Variables and data

- **Variable kinds:** scalar (text, number, boolean, typed), **reference** types (agent, queue,
  workflow, prompt, authorization profile, …), **list** variables, **attributes** variables, and
  **declared types** with typed fields. Default values are supported.
- **Flags and protections:** *secure* variables (never logged, sealed, usable only in Collect Digits
  and Condition), *reported* variables (Custom Information), *read-only* system variables.
- **System variables:** platform-filled facts (`system.*` — attributes, disconnect type, disposition,
  queue-callback facts, last error, last agent …) versus setting-derived names
  (`system_default_*` tenant defaults that a workflow can never read or write, and
  `system_override_*` reserved workflow variables). Naming convention: a dot means platform-filled;
  an underscore means setting-derived or workflow-set. Define a catalogue of system variables (name, type, who writes it) and keep it current.
- **Data Tables:** tenant-owned tables (typed columns, unique columns, secure cells, import/export)
  with a lookup step and **Data Access Rules** that grant row- and column-level access to people.
- **Error handling:** nodes that can fail have an error exit; a failure with no path connected is
  narrated in the Interaction Log; `system.last_error` records it.

### 8.4 Engine mechanics a rebuild must reproduce

- **Park/resume.** Most steps run inline; steps that wait on the outside world (DTMF, prompt end,
  voicemail, customer reply, Web Request) *park* by persisting a cursor row and resume on the
  triggering event, so any replica can continue a flow.
- **Hop guard** against authoring cycles; durable event consumers that recover from stalls;
  redelivery with backoff and dead letters.
- **Stale audio guard:** a treatment walk is cleared on `task.accepted` so hold audio never bleeds into
  a connected call.

### 8.5 Time and schedule

The Schedule service evaluates tenant operating hours, holiday calendars, one-off/recurring events and
expiring Admin/Supervisor overrides in the right time zone; workflows consume it through the
Schedule step and guarded Callback step; "call at a date and time" callbacks use the customer's time zone.

### 8.6 Post-interaction behavior

Three triggers — disconnect, wrap-up with certain codes, and (voice) a pre-release survey — can each
run one or more workflows, chosen at the **Queue**, **Campaign** and **tenant default** level and
optionally the Enqueue step, with `system.disconnect_type` and `system.wrap_up_code` available.

---

### 8.7 Callbacks, schedules and waiting-customer information in depth

- **Queue callbacks.** A callback is a typed kind of task. "Call Later" pauses it (`Deferred`, keeping its place) for a default/override number of minutes, bounded by attempts (default 3); agent-side failures do not spend the customer's attempts and **platform faults are never recorded as customer behaviour**. Reasons come from tenant registries (lists assigned per queue), agents may type a reason or a note with permission, and a callback keeps every workflow variable the interaction had (secure ones as markers). Alert workflows run while a callback waits (estimated wait and position rules that re-arm only when lowered, only inside open hours) — Appendix F.3.
- **Schedules.** Two authoring models (simple, and profiles composed of reusable weekly-hours templates, holidays, holiday profiles and events); strict precedence events → holidays → weekly hours, most-restrictive-wins within a tier; overnight windows, DST-correct effective-close countdown, open-time-between-instants, tenant-time-zone evaluation — Appendix F.4.
- **Queue position and estimated wait.** A separate in-memory service answers "where am I" as `1 + earlier competing tasks` (never a wrong number: a state when unsure) and an estimate from live and historical handle times that is withheld when ungrounded — Appendix F.5.
- **Post-interaction.** Disconnect, wrap-up and survey triggers resolve enqueue-step → queue → campaign → tenant default; a voice survey holds the caller after the agent leaves — Appendix G.1.

## 9. Administrative functions

Administration happens in two tiers with different trust: the **platform operator** (operator console) and the
**tenant administrator** (Admin Workspace).

### 9.1 Platform operator console

| Function | Notes |
|---|---|
| **Tenants** | Create (wizard: login sub-domain, first user, SIP domain, trunk, DID), deactivate, reactivate, **delete** (platform operation requiring a service token; announces `tenant.deleted`). |
| **Limits** | **A Limits screen** edits every registered size/capacity cap from a single limits catalogue (counts, bytes, uploads, quotas, complexity); tenants cannot raise their own. |
| **Feature switches / entitlements** | Per-tenant paid features (Quality Management) and **Channels** (inherit/on/off per family, compare-and-swap revision). |
| **Voice providers** | Self-hosted FreeSWITCH vs an optional hosted provider; trunks, extensions, DIDs, dial plans, SMS numbers. |
| **Platform services** | TTS engine key, dead letters, active calls, event stream, dashboard. |

### 9.2 Tenant administrator (Admin Workspace)

Every page below is gated by a catalog permission and (where taggable) tag scope; the sidebar and
route guard come from one route-to-permission table while the backend independently enforces the same keys.

| Area | Pages / objects | What the administrator controls |
|---|---|---|
| **People and access** | Users, Permission Groups, Tags, Authorization Profiles | Users (independent Agent/Supervisor/Admin/Reporting/Quality application access), groups, direct grants, **Master Admin**, tag registry and tag-limited grants, password reset, deactivation (fenced). |
| **Contact-center configuration** | Queues, Statuses, Attributes, Dispositions (and groups), Defer Reasons/Lists, Task Types | The ACD vocabulary and the registries workflows and agents rely on. |
| **Entry points and channels** | Campaigns, Routing, Resources, Dial Plans, Chat Widgets, Email Configurations, WhatsApp, Custom API | Where interactions land, which Flow handles each task type, which numbers/mailboxes/widgets exist. |
| **Workflows and content** | Workflows (visual builder with palette, Try-it, copy/paste), Prompts, System Prompts, Files, Secure Destinations, Variables, Custom Information, Data Tables, Data Access Rules | Authoring treatment logic; recorded/TTS audio and tenant overrides of built-in prompts; the File Library; reportable facts. |
| **Time** | Schedules, Schedule Profiles, Weekly Hours, Holidays, Holiday Profiles, Events | Operating hours and calendars. |
| **Agent experience** | Layouts, Default Layouts, Agent Buttons, Agent Banners, Connectors, Shared Contacts, Contact Directories, Login Messages | Widget layouts per role/person, custom buttons and banners, contacts, login-time messages. |
| **Settings** | System Defaults (Settings, Post-Interaction defaults, Wrap-Up defaults, Layouts) with a **find-any-default search** | Every default+override setting (queue-callback times, time zone, wrap-up timer, call recording, Secure Pause, chat display name, call waiting, multi-sign-in, maximum idle time). |
| **Observation** | Interaction Log | Plain-English story of any interaction (`interaction_log.view`). |

### 9.3 Cross-cutting administrative rules

| Rule | Requirement |
|---|---|
| **Permission model** | Keys are defined once in a single permission catalogue. Resources use `admin.<resource>.view|edit|delete` (edit/delete imply view). There are no wildcard grants. Other families: `workspace.*`, `call.*`, `supervisor.*`, `quality.*`, `layout.*`, `agent.buttons.use`, `interaction_log.view`. |
| **Master Admin** | The all-access role: a system group storing *no* rows, expanded to the whole catalog in code, so a new permission reaches every Master Admin automatically. Only Master Admins grant/revoke it; a tenant always keeps one active Master Admin. |
| **Every admin RPC and page is gated** | Services declare `permissionRules` (gRPC method → rule); an unmapped mutating RPC is a hole; resolution failure fails closed; denials are logged. |
| **Tag-scoped permissions** | A grant can be narrowed to items carrying listed tags, per permission; the owning service stores tag ids and enforces them on every item RPC (list filtered, get/update/delete check the item, create ends with an in-scope tag, removing a tag needs `admin.tags.remove`). *Tag Access Only* turns a source from "everything" into "only these tags". |
| **Referential integrity** | The owner checks every relevant holder and allows deletion or deactivation when the resulting state is valid. Remove optional associations atomically. Block broken or unverifiable dependencies and name the prerequisite. Saves may only reference existing objects of the right kind. |
| **Tenant limits** | New size/capacity limits are defined once in a limits catalogue and editable in the operator console; lowering a limit preserves existing data. |
| **Tenant deletion** | Every service holding per-tenant data subscribes to `tenant.{id}.tenant.deleted` and purges its *own* data through a shared purge helper (idempotent, at-least-once, parked loudly after 20 failures). |
| **Terminology** | Administrators only ever see on-screen names; a terminology map ties each to its system value, tooltips use on-screen words, tests fail on leaks. Keep a terminology file mapping every on-screen name to its system value. |
| **GUI conventions** | Keep a conventions file with rules such as: Save/Cancel always reachable without scrolling, green staged changes, clickable names, lower-case setting values, type-restricted inputs, every drop-down type-to-find, `*` wildcard filters, reorderable pickers. |
| **Default + override settings** | Defined once in a settings catalogue; precedence workflow → campaign → (queue) → tenant default → built-in fallback; the source is logged; read failure degrades to the fallback rather than failing the customer. |

---

## 10. The workspaces: what each audience can do

| Workspace | Core capabilities |
|---|---|
| **Agent Workspace** | Sign in (optionally with voice); status control; durable offer handling (accept/reject); integrated softphone (hold, mute, keypad, cold transfer, call waiting when enabled); chat, SMS, email-thread and WhatsApp conversation panes; wrap-up with enforced disposition lists; History tab (own handled work, transcripts); Contacts and directories; Custom Information panel; custom buttons, banners, notifications; sound alerts; own Quality feedback (evaluations, disputes, coaching); chat display name; callback controls (choose Call Later time, add note, free-text defer reason — each permission-gated). |
| **Supervisor Workspace** | Real-time Users and Queues monitor fed by the tenant-wide broadcast, scoped by tag; Home screen; listen / lamps / coach / barge / agent notice; monitoring of non-voice interactions; supervisor phone and keypad; assign agent attributes (tag-scoped); Interaction Log; contact directories; login messages; assign/manage layouts. |
| **Quality Workspace** | Interactions and Review (listen / read conversation), Evaluations (scoring + annotations), Scorecards (builder), Reports (+ CSV), Assignments (+ random sampling), Disputes, Coaching. |
| **Reporting Workspace** | Queue Stats, Agent Stats (interval-bucketed rollups; Service Level attainment), Interactions search and all-interactions view with drill-down, transcript download, Custom Information columns/filters. |
| **Admin Workspace** | See §9.2. |
| **Tenant Portal** | Tenant-resolved landing page linking to permitted workspaces. |

**Cross-workspace behavior**

- **One sign-in, many workspaces.** A server-side sign-in *session* backs every workspace token (`sid`
  claim) and is checked per token by the API Gateway; the Admin workspace always re-asks for the
  password; wrong answers are counted and revoke the session after five. Tenants can disable multi-sign-in.
- **Maximum idle time.** Company default plus per-Permission-Group override; idle past the limit signs the
  person out of every workspace.
- **Layouts / widgets.** Agent and Supervisor Workspaces are a canvas of widgets on a grid; precedence
  *Agent > Supervisor > Admin-assigned > system default > built-in*; layouts can be given, locked,
  exported/imported, shared by link, and reset to the company default; given layouts are copies tied to the person.
- **Login messages** and **force reload** let supervisors/admins reach people on their screens.
- **Supervision.** Listening, coaching and barging are authorised from the telephony server's own facts on every request, never registered, and always visible to the agent when a voice can reach them; chats, texts and e-mail are watched read-only; a supervisor phone shares one extension with the agent phone through a lease (Appendix H.2).
- **Quality workflow.** Assignments (status derived from the evaluation), random sampling, share-then-dispute-then-reopen, coaching follow-ups addressed to the agent, and an admin override that discards only open quality work (Appendix H.3).

---

## 11. Quality management, reporting and observability

### 11.1 Quality Management (paid per-tenant feature)

Reviewers find an interaction of **any** channel, review it (listen to the recording; read a normalized
message list), and score it against a **versioned, tag-scoped scorecard** (sections, weighted
Yes/No / scale / multiple-choice / comment questions, critical questions, per-channel questions, pass
mark), annotating moments (voice as millisecond offsets; text by message). Further capabilities:
assignments and random sampling, sharing evaluations with the agent, the agent's own view and
**disputes**, **coaching follow-ups**, and aggregate reports by queue/agent/scorecard/evaluator/channel/day
with CSV export. The tenant switch is asked on every call (fail closed). Open quality work blocks
deleting a queue, agent or user — with one deliberate, narrow override held by a dedicated permission.
Voice transcripts, recurring sampling plans and notifications are out of scope (spec §21).

### 11.2 Reporting

Historical Reporting ingests the *full* event catalog durably (replayable from JetStream) into
`historical_events`, derives one `interaction_facts` row per task lifecycle and 15-minute / hourly /
daily queue and agent rollups, and serves tenant-scoped reads. Service-level attainment is computed
at completion against the owning queue's target. Agents see only their own history; reporting and
service tokens read broadly. The Quality Workspace and Reporting Workspace never sit in anyone's
real-time path.

### 11.3 Observability

| Mechanism | Purpose |
|---|---|
| **Interaction Log** | One plain-English story per interaction, built from existing domain events plus explicit entries; 90-day retention; RLS; permission-gated. |
| **Tracing** | Three trace levels via `TRACE_LEVEL` or `--trace-level`; correlates integration-test runs across services. |
| **Structured step logging** | Handlers log what happened at each step; external integrations log attempt and outcome with correlation ids (call-id, tenant, request id). |
| **Frontend state surfacing** | Meaningful transitions (registration status, call phase) are visible in the UI. |
| **Living registries** | Keep a known-issues register (symptom-first) and a gaps register (deliberate scope decisions) so incidents are not re-debugged. |

---

## 12. Security, tenancy and data governance

| Concern | Requirement / current approach |
|---|---|
| **Authentication** | ES256 JWTs with `kid`-based signing-key rotation (zero-downtime overlap, jittered refresh, readiness flips to `NOT_SERVING` if refresh keeps failing); one role per token; bcrypt passwords; per-tenant/username login attempt throttling reserved before any password verification (shared across replicas, SEC-19), and a server-side sign-in session behind every workspace token (spec §6.2, Appendix E.6). |
| **Service-to-service** | Bearer JWT re-verified by every callee; service tokens for platform operations; a *scoped* secret for each internal 401 case rather than an auth exemption. Each service has its own identity, and mTLS is used where the cluster supports it (SEC-1, SEC-2). |
| **WebSocket** | Short-lived ticket minted by the Gateway, proxied; signing key shared through Redis; raw upstream errors are never logged. |
| **Authorization** | Catalog permissions, tag scope, Data Access Rules for rows/cells, supervisor scope by queue/user tag. Backend is authoritative. |
| **Secrets and sensitive data** | Envelope encryption for provider credentials; secure variables and secure Data Table cells; protected DTMF; log redaction keeps credentials out of logs; recordings can be Secure-Paused. |
| **Egress control** | All outbound HTTP from workflows goes through a guarded egress client (private addresses refused). |
| **Tenant isolation** | Three layers (edge, service, RLS) plus a CI-style test that purge tables cover every `tenant_id` table. |
| **Lifecycle** | Deactivate → delete is a platform operation requiring a service token; every data-holding service purges its own data and records anything deliberately not purged in its gap register. |
| **Telephony and operator credentials** | Extension credentials returned only to their authenticated owner; trunk and extension secrets encrypted; operator writes need a service token **and** the operator credential; event streams need single-use tickets (Appendix H.5). |
| **Webhooks and providers** | Signed, account-bound webhooks verified over raw bytes; staged routing with deterministic ids; unknown outcomes never resent automatically (Appendix E.8). |
| **Retention** | Interaction Log 90 days; histories/transcripts under their service retention; deletions preserve submitted quality evaluations. |

---

## 13. Infrastructure, deployment and non-functional requirements

### 13.1 Data tiers

| Tier | Technology | Holds |
|---|---|---|
| Real-time | **Redis** | Task Router's routing hot path (Lua-atomic), Agent Presence cross-replica fan-out, ticket signing key, phone lease keys, per-tenant volatile state. |
| Event backbone | **NATS JetStream** | Durable, replayable, tenant-scoped domain events with at-least-once delivery. |
| Persistence | **PostgreSQL** with RLS | System of record for configuration, identity, durable ACD mirror, history, quality. |
| Background | **Postgres as a queue** (`FOR UPDATE SKIP LOCKED`) | Transactional, latency-tolerant jobs. |

### 13.2 Environments

Local Docker and production share [one V2 architecture](V2_ARCHITECTURE.md#architecture-parity). Build each release once and promote the tested application images by digest. The environment supplies the host infrastructure and site values.

| | Local Docker | Production |
|---|---|---|
| Host | Single-node k3d/K3s on Docker Desktop | Multi-node Kubernetes without Docker Desktop |
| Images | Use a unique tag per build and verify the application image digests | Promote those same digests through the site registry with immutable tags |
| Workloads | Shared service definitions with local settings | Same definitions with site settings and production capacity |
| Data services | PostgreSQL, Redis and JetStream on dedicated local volumes | Same service contracts with redundant storage, replication and independent backups |

Write install and update runbooks; verify the running image digest after every deploy; run the telephony server
as a managed, declaratively configured component. [System architecture and disaster recovery](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md) defines production dependencies, recovery and verification by subsystem.

### 13.3 Non-functional requirements the architecture is designed around

| Requirement | How it shows up |
|---|---|
| **Horizontal scale** | Every service must support multiple replicas. Coordinate state externally and distribute ownership so another instance can take over if the current owner fails. |
| **Capacity changes** | Add replicas or nodes and resize resources under load. New instances catch up before serving work. Retiring instances drain or hand off work. Single-owner resources require a fenced takeover. See [TOP-6](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md#i1-deployment-and-trust-boundaries). |
| **Service survivability** | Every service must recover from crashes and disconnects without losing acknowledged work when durable storage survives. Task Router preserves queue order, ownership and deadlines across recovery. Verify TOP-5 and TOP-6 with [DR-9 through DR-11](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md#i5-recovery-and-scale-acceptance). |
| **Noisy-neighbour control** | The tenant limits catalogue (operator console), plus bounded queues and pages throughout (bounded WebSocket writers, bounded IMAP pages, bounded Data Table operations). Edge rate limiting and quota enforcement at the Gateway are requirements (SEC-6). |
| **Resilience** | Durable offers; event consumers recover from stalls; backoff and dead-letter parking; intake outbox; snapshot restore of routing state; fail-open for optional treatment, fail-closed for security. |
| **Idempotency** | At-least-once events: purges, rollups and enqueue dedup are designed idempotent; event ids make consumers idempotent (EVT-3). |
| **Consistency of config** | Check-before-write fences across services (not distributed transactions); races are rechecked at runtime admission. |
| **Operability** | Health/readiness probes, tracing levels, dead-letter views in the operator console, an Interaction Log, and a deploy procedure that verifies the running image digest. |
| **Evolvability** | AI consumers attach via durable events and media tap points; new channels follow the adapter + entitlement + task-type pattern; new settings, permissions and limits are one-place definitions. |

---

## 14. Scope boundaries and decisions to settle

### 14.1 Out of scope by default

Not required by the build spec (§21); include only if the build owner says so: warm/consult transfer with a
voice-side conference; escalating a live call to a named supervisor; supervisor force-routing, bullseye attribute
relaxation, queue timeouts and skills beyond exact-match attributes; Telegram, X Direct Messages and WhatsApp
templates/attachments; recurring quality sampling plans, notifications and voice transcripts; monitoring
indicators and a restart sweeper; AI agent assist and conversational IVR (keep the hooks); active-active multi-region and commercial geographic expansion, as well as
schema-per-tenant isolation; billing/usage metering.

### 14.2 Simplifications to avoid, or to decide on knowingly

The full list, with what a real version needs, is in `SYSTEM_BUILD_SPEC.md` §21.1 and §15. The ones most
likely to matter:

- **Routing Configuration is exact-match only by design** (no wildcard fallback). Time-based behavior belongs in
  workflows (Schedule step). Decide whether a tenant default destination is needed.
- **Routing candidates are served from Redis**: protect committed lifecycle revisions in durable storage and recover agents, tasks and current reservations with their original deadlines and ownership.
- **Wrap-up and the wrap-up timer** return the agent to `Available` by default; decide whether to restore the previous status.
- **Email** must support TLS and OAuth to work with real providers; handle HTML, attachments and bounces.
- **Retention and redaction** for transcripts, event payloads and stored message bodies must exist before real customer traffic.
- **Reporting buckets** should follow the tenant's time zone, not UTC.
- **Per-process or at-most-once state** (monitoring sessions, phone leases, force-reload and banner signals, the agent
  "being monitored" notice) must have a stated recovery and a stated behaviour with two replicas.
- **Layouts given to people** are copies while the company default is a live reference; decide this explicitly.
- **Quality Management** needs a notification mechanism, a recurring-sampling decision and a defined dispute model.
- **Security baseline**: TLS everywhere, per-service identity, a distinct database role per service and per-operator
  authentication are requirements (SEC-1, 2, 3, 13), not options.
- **Real-client verification** of voice, providers and multi-node behaviour is required early (build spec §20.1).

---

## 15. The document set

| File | Purpose |
|---|---|
| `AI_BUILD_GUIDE.md` | Operating rules, glossary, stage-by-stage loading plan, default decisions. Read first. |
| `SYSTEM_OVERVIEW.md` (this file) | What the platform is and must support. |
| [V2 architecture and resilience audit](V2_ARCHITECTURE.md) | How the build maps to the target, where scaling is constrained and which recovery checks remain open. |
| `SYSTEM_BUILD_SPEC.md` | Normative requirements, build order, acceptance, lessons and pitfalls. |
| `SYSTEM_BUILD_SPEC_APPENDIX_A…I` | Complete catalogues (permissions, settings, limits, workflow steps, expression language, system variables, events, jobs, pages, widgets) and complete capability requirements for the larger areas. Read the appendix section for the stage you build. |

Exact route tables, schemas and screens are **not** part of this set; design exact contracts, schemas and screens yourself to meet
the requirements, and record them in your own contract catalogue and decision log.

**Keeping this file current:** update it when a *capability* is added, removed or materially changed (a new
channel, a new workflow step group, a new workspace, a new administrative area, a changed principle) — not for
every fix or deployment.
