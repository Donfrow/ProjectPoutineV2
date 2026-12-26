# AI Agent Build Guide

**Default to production when selecting runtime components.** Keep development workers, automated runners, simulated callers and agents, fixture credentials and synthetic data out of the production image and base install. Use identical application images for development and production. Put optional checks in a [separate Docker profile](../deploy/local/verification/README.md). Test clean omission, explicit installation and loss of the worker. Never introduce a Windows sign-in task or host watcher as a runtime dependency.

Follow the [repository workflow](../AGENTS.md) for build and test cleanup, commit checkpoints and push verification.

**Every local Docker build and update must match the production architecture.** Docker Desktop hosts local V2 only. The production Kubernetes cluster runs the same containerized application without Docker Desktop. Apply the [production implementation standard](SYSTEM_BUILD_SPEC.md#production-implementation-standard) before coding and the [architecture parity check](V2_ARCHITECTURE.md#architecture-parity) before reporting completion. Reject designs that require a second implementation or a production rebuild.

For a fresh site, upgrade or recovery, follow the [AI production deployment guide](AI_PRODUCTION_DEPLOYMENT.md). Record site-specific sizing, ownership and release evidence before enabling traffic.

**FreeSWITCH is the native voice infrastructure for ProjectPoutine V2.** Verify the running switch, its station topology and each feature separately. A stale pod identity or missing station launcher calls for requalification. Local voice tests use FreeSWITCH without an external carrier. [FreeSWITCH qualification and station recovery](../deploy/local/FreeSwitch.md).

**Count milestones by independently usable outcomes.** Apply the [milestone completion criteria](SYSTEM_BUILD_SPEC.md#milestone-completion-criteria) when planning and reporting work. For each milestone, name the user and outcome, then provide evidence of implementation, passing automated tests, deployment and successful post-deployment verification. Never split a capability into numbered tasks or checks to meet a requested milestone count.

ProjectPoutine V2 is a multi-tenant Contact Center as a Service (CCaaS) platform. Start with the [V2 handoff](V2_HANDOFF.md) and [implementation plan](V2_IMPLEMENTATION_PLAN.md) for delivered milestones, open work and decisions. Use the build documents and nine appendices for the full product requirements.

| File | What it is | When to read |
|---|---|---|
| `AI_BUILD_GUIDE.md` (this file) | How to work: rules, glossary, loading plan, default decisions, templates | First, always |
| `SYSTEM_OVERVIEW.md` | What the platform is, who uses it, what it must support, and why it is shaped this way | Second; then per stage |
| [V2 architecture and resilience audit](V2_ARCHITECTURE.md) | Maps logical owners to commands, private profiles, stores, failure modes and open release gates | Before changing service boundaries, capacity or recovery |
| `SYSTEM_BUILD_SPEC.md` | **Normative requirements** with IDs, build order, acceptance criteria, pitfalls | Per stage; it is the authority |
| `SYSTEM_BUILD_SPEC_APPENDIX_A_PERMISSIONS_SETTINGS.md` | Complete permission, settings, feature-switch and channel catalogues | At T0 (mechanics) and T5 |
| `SYSTEM_BUILD_SPEC_APPENDIX_B_LIMITS.md` | Complete tenant limits catalogue and the fixed safety bounds | At T0 (mechanics) and T5; whenever you add a limit |
| `SYSTEM_BUILD_SPEC_APPENDIX_C_WORKFLOW_CATALOGUES.md` | Workflow steps, variables, expression language, system variables, built-in prompts | T3 |
| `SYSTEM_BUILD_SPEC_APPENDIX_D_EVENTS_JOBS_PAGES.md` | Events, signals, background jobs, pages and permissions, layout widgets, capacity rules | T0–T6, as the plan says |
| `SYSTEM_BUILD_SPEC_APPENDIX_E_CAPABILITIES_IDENTITY_CHANNELS.md` | Complete rules: identity, sessions, channels and their configuration | By stage |
| `SYSTEM_BUILD_SPEC_APPENDIX_F_CAPABILITIES_ROUTING_TIME.md` | Complete rules: dispositions, stickiness, callbacks, schedules, queue position | By stage |
| `SYSTEM_BUILD_SPEC_APPENDIX_G_CAPABILITIES_WORKFLOW_DATA.md` | Complete rules: post-interaction, Data Tables, Custom Information, Web Request, buttons, contacts, recording, secure input | By stage |
| `SYSTEM_BUILD_SPEC_APPENDIX_H_CAPABILITIES_EXPERIENCE_OPERATIONS.md` | Complete rules: layouts, monitoring and phone, Quality Management, log and reporting, operator console, media, intake, gateway | By stage |
| [Appendix I](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md) | System topology, dependency and data ownership, disaster recovery, optional hosted voice | I.1–I.3 at T0, I.4–I.6 as applicable |
| [Docker setup guide](DOCKER_SETUP_GUIDE.md) | Isolated k3d/K3s topology on Docker Desktop, startup, verification and mandatory voice-provider restrictions | Before T0 or any voice test |

The build spec and appendices are normative. The overview explains the product. For review evidence, see the [source coverage index](SOURCE_COVERAGE.md), [functional audit](AUDIT_REPORT.md#9-functional-implementation-review), and [historical architecture assessment](ARCHITECTURE_ASSESSMENT.md). Add each new owner and external boundary to the contract catalogue, update the [V2 runtime map](V2_ARCHITECTURE.md#runtime-map) and apply Appendix I at its stage gate. Where a detail is not specified, you design it (§3 below).

Load only the current stage and its dependencies. Use the loading plan in §4.

**Prevent invalid changes at the source.** Enforce prerequisites in the owning service across all write paths. Disable invalid actions and explain the required first step. Warnings and confirmations cannot authorize unsafe changes. Allow authorized removal of an item in use whenever the resulting state remains valid. For example, deleting an ordinary permission group removes its memberships and grants while keeping account permissions and other group grants. Follow [REF-1 through REF-5](SYSTEM_BUILD_SPEC.md#123-referential-integrity-ref).

## 0. Start a build

Use the current [build specification](SYSTEM_BUILD_SPEC.md) and its appendices for intended behavior. Use the [architecture assessment](ARCHITECTURE_ASSESSMENT.md#architecture-requirements-for-a-production-contact-center) for the outcomes the design must demonstrate. Use the source coverage index to find the relevant capability and the audit to turn observed failure modes into tests. An as-built limitation in the audit does not relax a requirement.

Give the build agent the current stage, the target environment and the set of capabilities it may expose. Begin with T0 if the target repository is empty. If work already exists, map each claimed capability to a normal entry point and test result before choosing the first incomplete slice. In the first working response, identify the requirement IDs, ownership boundaries, external dependencies, and tests for that slice. Then implement and verify the slice in the authorized environment.

The local runtime is a dedicated V2 k3d/K3s cluster on Docker Desktop. Inspect the existing V2 deployment through its explicit kubeconfig before installing or applying changes. Use the [local runbook](../deploy/local/README.md) for scoped commands and verification. Keep V2 resources and credentials dedicated to V2. Apply the [mandatory provider restriction](DOCKER_SETUP_GUIDE.md#mandatory-voice-provider-restriction) before any startup, test or recovery. Never register a DID, trunk, gateway, station, softphone or subscriber with SignalWire. Use local FreeSWITCH and synthetic test data for real browser and media tests. Exercise SignalWire interfaces only with offline fixtures or local mocks.

The first deliverable is a deployable tenant-scoped vertical slice in an isolated environment. It includes authenticated ingress, a runtime database role, a versioned contract, durable state and its recovery evidence. Demonstrate that tenant A can operate on its own data while tenant B cannot read or mutate it. Add routing and providers in the order below.

---

## 1. Ground rules

**API-1 applies to every V2 API change.** Follow the [Swagger and Postman workflow](../postman/README.md#maintain).
Update the OpenAPI source, generated Swagger document, matching purpose folders in Postman,
any affected scenario collections and contract tests with the implementation.
Include new variants of shared endpoints, auth changes, deprecations and removals.
Document any affected pre-existing gap. Never add a gap to pass the check.

**GUI-3 applies to every interface change.** Start with the [V2 interface inventory and editing guide](Workspaces/V2_INTERFACES.md). Update the corresponding Markdown requirements and en-US and fr-CA help in the same change as any added, modified or removed feature. Preserve the documented behaviors in redesigns. Check the affected labels, accessibility text and browser workflows in both languages. The deployed help comes from these Markdown files.

1. **Requirements are authoritative.** MUST / MUST NOT are mandatory; SHOULD is a strong default; MAY is optional.
   Cite requirement IDs (`INV-3`, `ACD-7`, `SEC-13`, `D-4`, …) in code comments, test names and commit messages.
2. **Build in stages (tiers T0–T7, spec §1 and §17). Do not start a stage until the previous stage's exit gate passes.**
   Build thin vertical slices that work end to end; do not scaffold every service up front.
3. **Invariants (spec §2) apply to every line of code.** If a change would violate one, stop and fix the design.
   The most commonly broken: tenant from the verified token only (INV-1); RLS tested as a **non-superuser** role (INV-3);
   unknown ≠ absent (INV-11, D-2); persist intent before the effect and acknowledge at the documented boundary (D-3, §10.1); decide ≠ do (INV-6).
4. **Implement mandatory controls before exposure.** Day-one improvements are requirements. The owner may select documented simplifications that preserve mandatory security, durability, tenancy and recovery requirements. Apply SEC-1…29 to each affected boundary before exposing it.
5. **Do not invent product features.** Build what the documents specify. Anything in spec §21 ("Out-of-scope items")
   is out of scope unless the owner says otherwise.
6. **Silence rule.** Where the documents are silent: choose the simplest option consistent with the invariants; if the
   choice touches security, tenancy, money or data deletion, choose the **stricter** option. Record every such choice
   in the decision log (§7).
7. **Every requirement gets a test.** A stage is not done until its tripwire tests (spec §22.3) and exit gate pass.
   Write the failing test first for any defect class in spec §22.1 that your code could exhibit.
8. **Make numbers configurable.** Timeouts, TTLs, limits and retention values quoted in the spec are *starting
   defaults*. Put every one in configuration or the limits catalogue (INV-17), never a bare constant.
9. **Contracts are yours to define, and must be written down.** Keep one contract catalogue (§7): every RPC, REST
   route, event subject and payload, table owner. Services agree through it. Version events; give every event an id (EVT-3).
10. **One owner per table; no cross-service table access (INV-4).** Cross-service needs use RPCs or events.
11. **Keep secrets and customer text out of diagnostics. Restrict authorized customer-message payloads to protected content contracts** (INV-16, D-9). Mask credential-bearing types at the type level.
12. **Keep registers current in the same change** (spec §19): a flow map (what talks to what), a gaps register
    (every deliberate shortcut with "real version needs"), a known-issues register, a progress log, and your
    decision log. A shortcut not written down does not exist.
13. **Verify, do not assume.** Say "verified with X" or "not verified with Y" explicitly (spec §20.1). Never claim a
    flow works end to end on the strength of unit tests alone.
14. **Clean up after live tests.** Remove anything a smoke test left running, retrying or stuck.

## 2. The loop for each stage

Apply the [standalone infrastructure requirements](INFRASTRUCTURE_REQUIREMENTS.md) to every milestone. Name the engineering owner of each dependency before coding. Include installation, migration, operation, recovery and automated checks in the work estimate. Keep incomplete infrastructure assigned to engineering even when an external account is unavailable.

1. **Load** the sections listed for the stage (§4). Re-read the invariants (spec §2).
2. **Plan.** List the services, tables, RPCs, events and screens the stage needs. Write them into the contract catalogue
   *before* coding. List the requirement IDs you will satisfy.
3. **Implement** in small steps; after each step run build, lint, unit tests.
4. **Test.** Unit, contract, isolation (RLS as runtime role), concurrency, permission ("no other way in"), fence and failure-injection tests as the stage requires.
5. **Review against §22 and the production design.** For each defect class D-1…D-26, ask whether your new code can exhibit it. Fix or write the test. For local builds and updates, compare the affected images, service paths, workers, migrations and recovery behavior. Record site configuration differences and any unverified paths.
6. **Update registers** (flow map, gaps, known issues, decision log, traceability matrix).
7. **Report** using the stage report template (§7): what was built, requirement IDs covered, tests run and results,
   what was *not* verified, open decisions.
8. **Advance when the exit gate passes.** Keep an unverified capability gated and record the missing evidence or dependency. Continue independent work that remains within the authorized stage. Production exposure requires the release evidence in §10.

## 3. What the documents do not specify (you design it)

The documents specify **behavior, ownership, algorithms, invariants and limits**, not every concrete artifact.
You must design, consistently and in writing:

| Design yourself | Constraints from the documents |
|---|---|
| Database schemas and migrations | Tenant column + RLS on every tenant table (INV-2/3/5); per-service ownership; add to purge list (INV-5); migration advisory lock (D-19) |
| gRPC/proto and REST routes | One proto package per service; REST via a gateway; lowerCamelCase JSON; tenant never taken from the request body (INV-1) |
| Event subjects and payloads | `tenant.{tenantId}.{domain}.{event}`; event id; payload fields listed in spec §9; additive evolution; one shared subject catalogue (EVT-2) |
| Redis key layout | Every key tenant-qualified with an unambiguous encoding (D-7) |
| UI layouts, visual design, component library | Follow the conventions in spec §13 (Save/Cancel always visible, type-to-find drop-downs, etc.) |
| Schemas for schedules, layouts, scorecards, data tables, custom information | Capabilities and rules are in the overview §8–§11 and spec §10–§14; derive the model from them |
| Error messages and wording | Plain language; static strings for remote errors (D-9); on-screen names only, never internal keys |
| Exact numeric limits | Start from the spec's defaults; register each in the limits catalogue |

Choose your own names for packages, services, routes and tables, and keep them consistent.

## 4. Loading plan (what to read at each stage)

Token counts are approximate (bytes ÷ 4). "Spec §n" = `SYSTEM_BUILD_SPEC.md`; "Ov §n" = `SYSTEM_OVERVIEW.md`; "App X.n" = section n of the appendix file `SYSTEM_BUILD_SPEC_APPENDIX_<X>_….md` (see the document table at the top of this file, or spec §24). An appendix requirement is as binding as a spec requirement; where an appendix extends a spec ID it only adds rules.

**Always load:** this guide; Ov §1–§5; Spec §1, §2, §3, §19; Spec §22.1 (defect classes D-1…D-26, ≈ 4k) and §22.3 (tripwires). Load Appendix I.1–I.3 at T0 and the recovery sequence and acceptance gates for each affected subsystem or dependency.

| Stage | Load in addition | ≈ tokens |
|---|---|---|
| **T0 Foundations** | Spec §4, §5, §6.1–6.2, §9, §15, §16, §17 (rows 0–1); §22.2 "Tenant lifecycle and the event bus", "Deploy, operations and tooling"; Ov §13; **App A.1 (catalogue mechanics PCT-1…4), App B intro (LIM-1…6), App D.1 (streams), App H.5 "API Gateway" (GWY-1…3)** | 11k |
| **T1 Core ACD** (identity, Task Router, presence, gateway, agent/admin UI) | Spec §6 (all), §8, §13.1–13.2 (Agent/Admin), §12.3; §22.2 "Task Router / ACD", "Identity, sessions, admin"; Ov §7, §10; **App F.1 (DSP-1…3), App F.2 (ACD-22…25), App E.6 (SES-1…6), App D.6–D.8 (pages, widgets, capacity)** | 14k |
| **T2 Intake and digital** (TaskInitiator, Campaigns, chat/SMS/email, reporting basics, interaction log) | Spec §7, §11.1–11.2, §14; §22.2 "Digital channels", "Reporting and Quality"; §21.1 "Intake, routing and ACD" and "Channels"; Ov §5, §6; **App E.3, E.5, E.7 (DPL-1…2, CFG), E.8 (DCH-1…10), App F.2 (ACD-17…21), App H.4 (ILG, HRP), App H.5 (INT-8…11, BWP)** | 21k |
| **T3 Workflow** (workflow engine, schedule, media library) | Spec §10, §12.4; §22.2 "Workflow engine, variables and expressions", "Post-interaction and survey", "Schedule", "Queue Position", "Media Library, TTS and file storage"; §21.1 "Workflow", "Callbacks"; Ov §8; **App C (all), App F.3 (CBK), F.4 (SCH), F.5 (QPW), App G.1 (PIX), App H.5 "Media library" (MLB)** | 31k |
| **T4 Voice** (media gateway, operator console, softphone, recording) | Spec §11.3, §12.1, §15 (SEC-24/25/26); §22.2 "Voice / media gateway"; §21.1 "Voice and telephony"; Ov §6.3; **App G.7 (REC, SECV, PDT), App E.7 (DPL-3…4), App H.5 "Operator console" (OPC), App H.2 (PHN-1…5)** | 16k |
| **T5 Governance** (full permissions, tags, fences, limits, settings, layouts) | Spec §6.3, §12 (all), §13.3; §22.2 "Permissions, tags and references", "Layouts and experience layer"; §21.1 "Layouts, sessions and experience"; Ov §9, §10; **App A (all), App B (all), App D.5–D.7, App E.2, E.4, E.6 (SES-7…10), App G.6 (CON), App H.1 (LAY)** | 33k |
| **T6 Supervision and quality** | Spec §11.3 (VOX-8/9), §13.2 (Supervisor/Quality/Reporting), §14; §22.2 "Reporting and Quality"; §21.1 "Quality Management"; Ov §10, §11; **App H.2 (MON, PHN-6), App H.3 (QMG), App H.4 (HRP-5)** | 19k |
| **T7 Extended** (WhatsApp, Custom API, Data Tables, Web Request, secure DTMF, buttons, contacts, custom information) | Spec §10.5, §11.2; §15 (SEC-25–28); §22.2 "Data Tables and Data Access Rules", "Outbound HTTP, secure data and stored files"; §21.1 "Workflow, data and expression features"; **App G.2 (DT, DAR), G.3 (CI), G.4 (WEB), G.5 (BTN), App E.1 (AP), App E.8 (DCH-11…14)** | 27k |
| **Hardening / final review** | Spec §15 (all), §18, §20, §20.1, §22 (all), §24; the appendix sections for every area still open | 20k + 5–15k per open area |

If your context is small, load §22.1 + §22.3 always and the per-area bullets of §22.2 only when you touch that area; load an appendix section only for the area you are building.

### 4.1 Stage exit evidence

Run a normal user journey plus the negative case below for each slice. Apply §10 to every boundary the slice introduces. The cumulative production release gate includes the evidence from all enabled slices.

| Stage | Normal path | Failure or isolation case |
|---|---|---|
| **T0 Foundations** | Deploy a tenant-scoped service, migrate its owned tables and authenticate a request end to end. Register the first data owner, dependency, health contract and restore procedure. | Cross-tenant read and mutation fail as the actual non-superuser runtime role. Wrong audience and expired credentials fail. Restore an isolated fixture and verify its key and data checksums. |
| **T1 Core ACD** | Agent signs in, becomes Available, receives a durable offer, accepts, wraps up and completes. Supervisor and agent views reconcile from authorized snapshots where available. | Race accept, reject and expiry across workers. One assignment wins, capacity balances and a reconnect restores only current offers. Restart during commit or publication and reconcile without repeating effects. |
| **T2 Intake and digital** | Route chat, SMS and email through verified account binding and one durable intake into handling and history. Exercise a supported reply and a report drill-down. | Replay duplicates and conflicting IDs, race first chat messages, interrupt an inbox commit, and drop a provider response after an outbound attempt. Show a recoverable or uncertain outcome with no duplicate task or send. |
| **T3 Workflow** | Publish a flow, branch on data and schedule, persist a parked run, resume it and queue work. Exercise callback and post-interaction paths included in the slice. | Edit a published graph while a run waits, then restart and replay the resume event. The run keeps its pinned revision and original deadlines and advances once. Unavailable schedule or provider state follows the explicit error path. |
| **T4 Voice** | Walk a synthetic local inbound call through IVR, offer acceptance, agent telephone answer, bridge, hangup and wrap-up using self-hosted FreeSWITCH and browsers. Verify recording access and controls where enabled. | Prove the forbidden provider configuration is rejected before startup. Disconnect media/control during setup or an active call, trigger a late event and restart the local media owner. Reconcile both legs and ownership before acting. Check caller abandon, no duplicate originate and documented active-call outcome. |
| **T5 Governance** | Create scoped roles, settings, limits and layouts. A restricted admin sees and edits only their assigned scope. A tenant purge completes at each data owner. | Use direct IDs outside scope, an unavailable reference owner and a stale revision. Deny unsafe writes. Restore a backup from before a tenant deletion and confirm that the deleted data remains inaccessible and is purged before reopening. |
| **T6 Supervision and quality** | Verify live scoped supervision, monitoring modes, seekable recording playback, pinned evaluation, sharing, disputes, coaching and bounded reports as scoped. | Revoke a grant mid-stream and repeat through alternate routes. Verify no further unauthorized audio, content or actions. Check report load, missing data and independent queue-versus-agent scope. |
| **T7 Extended** | Verify every enabled connector and extended workflow feature from configured authoring through runtime and reporting. | Exercise guarded egress, token rotation, protected input, conflicting webhook deliveries, stale writes and connector delays. Enforce tenant isolation and show the result and recovery path in the workspace. |

## 5. Glossary

| Term | Meaning |
|---|---|
| **Tenant** | One customer organization running its own contact center on shared infrastructure. Every record belongs to exactly one tenant. |
| **Operator / operator console** | The platform owner's control plane (tenants, limits, telephony). Not a tenant feature. |
| **Workspace** | A browser app for one audience: Agent, Supervisor, Quality, Reporting, Admin (tenant admin), plus the Tenant Portal landing page. |
| **Application role** | The single role a token carries (`agent`, `supervisor`, `reporting`, `admin`, `quality`); it decides which workspace the token works in. |
| **Task** | The unit of work routed to an agent. Use task ID and leg ID together for lifecycle identity. Its type is the channel (voice, chat, SMS, email, …). |
| **Interaction** | One customer contact from start to finish, identified by `interaction_id`. It may have no queued task or span several tasks and legs. |
| **Leg** | A distinct routing lifecycle in the interaction. A transfer may allocate a new task ID. A conversion may retain a task ID and advance its leg ID. |
| **Task type** | A registered channel identity used for routing, capacity and history. |
| **Queue** | A named bucket of waiting Tasks; agents belong to queues. |
| **Agent** | An agent's live routing profile: status, per-channel capacity, queues, attributes. Linked to one user. |
| **Status** | An agent presence value from a registry. Only `Available` makes an agent eligible. Has an immutable key, an id and a renameable display name. |
| **Attribute** | A typed key/value on an agent or required by a Task; matching is exact value and type. |
| **Reservation** | The offer of one Task to one Agent: `Offered` → `Accepted` / `Rejected` / `Superseded`. |
| **ACD** | Automatic Call Distribution: matching waiting Tasks to available agents. Owned by Task Router. |
| **Wrap-up / Disposition** | The after-contact stage and the outcome code the agent records; allowed codes can be restricted per queue/group. |
| **TaskInitiator** | The authority for channel intake receipts and destination resolution. It publishes `task.received`. Task Router creates the live routing task at enqueue. |
| **Routing Configuration / RoutingRule** | Exact match over tenant, channel and address. A destination is a workflow, queue, Campaign or authorized direct-to-user route with a fallback queue. |
| **Campaign** | A named, channel-agnostic entry point; assigns a Flow per task type. |
| **Flow / Workflow** | A tenant-authored node graph (IVR/chat logic). Type `voice` or `digital`. A **step** or **node** is one element. |
| **Park / resume** | A Flow waiting for an outside event persists a cursor and resumes on the event (DTMF, prompt end, reply, web response). |
| **In-queue treatment** | A concurrent Flow run while a Task waits (hold music, announcements, callback offers). |
| **Callback / Call Later** | A queue callback: the customer is called back instead of waiting; **Deferred** keeps the FIFO place. |
| **Post-interaction workflow** | A workflow run after the interaction ends (disconnect, wrap-up code, voice survey). |
| **Secure variable** | A workflow variable (card, PIN) never logged, sealed in memory, usable only in a few steps. |
| **Reported variable / Custom Information** | A workflow variable flagged so its value is stored per interaction for agents and reporting. |
| **Data Table** | A tenant-owned table a workflow can look up; row/cell access via Data Access Rules. |
| **Default + override setting** | A tenant default plus a workflow/campaign override, defined once in a catalogue; precedence most-specific-wins. |
| **Tag / tag-scoped permission** | A label on items; a permission grant can be limited to items carrying listed tags. |
| **Master Admin** | System group that holds the whole permission catalog by code expansion, with no stored rows. |
| **Service token** | A token proving a service (not a person) is calling; used for internal and platform operations. |
| **Runtime role** | The non-superuser Postgres role used for all steady-state queries so RLS applies. |
| **RLS** | Postgres Row-Level Security keyed on a per-transaction `app.current_tenant`. |
| **Fence** | A service check that protects required dependencies through commit and allows safe removal of optional associations. |
| **Outbox** | A table committed with the business change so an event/effect is published reliably after a crash. |
| **Dead letter** | A message that failed delivery repeatedly and was parked for operator replay. |
| **Tripwire test** | A test whose failure signals that a rule (permission, purge coverage, step table) has drifted. |
| **ESL / DTMF / ANI / DNIS** | FreeSWITCH Event Socket control link; touch-tone digits; caller number; dialed number. |
| **EWT** | Estimated wait time. **SLA** here means service-level attainment (target % within N seconds). |
| **Entitlement / feature switch** | Operator-controlled per-tenant enablement of a channel or paid feature. |
| **Limit** | A registered per-tenant size/capacity cap enforced by the owning service and editable only by the operator. |
| **Layout / widget** | A person's arrangement of screen sections on a grid in the Agent/Supervisor workspaces. |
| **Self-service RPC** | An RPC that is deliberately **not** in the permission-rule table because only the handler can decide "your own entries only" or a role floor (own layout, own contacts, own display name, supervisor-mode login messages). A tripwire pins the exact set. |
| **Phone lease** | A per-user, TTL-based claim on the single SIP registration of an extension, so the Agent and Supervisor phones never fight for it. |
| **Hold (preferred-agent)** | A task kept eligible only for one named agent for a bounded time; the rest of the queue is unaffected. |
| **Deferred / Call Later** | A queue callback paused without losing its place; resumed by a durable sweep. |
| **Platform fault** | A failure on the platform's own side (for example a failed trunk lookup) that must never be recorded as customer behaviour or spend a customer's attempt. |
| **Booked callback** | A callback created already waiting until a requested date and time (in the customer's or business time zone). |
| **Schedule profile** | A schedule composed of reusable weekly-hours templates, holidays, holiday profiles and events, with strict tier precedence. |
| **Customer key** | The platform-minted `<kind>:<value>` identity of a customer, created once at intake and used for agent stickiness. |
| **Reported variable / Custom Information set** | A flagged variable whose per-interaction value is stored for reporting; a set names which ones an agent sees and may edit. |
| **Data Access Rule** | A per-table rule naming a key column, allowed values and visible/read-only columns; granted to people over the data-rows permissions. |
| **Authorization Profile** | A stored OAuth2 token-generating profile (never a static key) with a mandatory host allow-list, used by Web Request. |
| **Secure Destination** | A tenant allow-list of hosts that may receive secure variable values. |
| **Login Message Tag** | A label (separate from permission tags, unique per creator) that decides who sees a login message. |
| **Monitor session** | One supervisor's listening (and optional talk) legs on one call; authorised from the telephony server's own facts. |
| **Protected digit collection** | Secure DTMF collected by a script over mutual TLS and sealed to a one-shot key; no plaintext path exists. |

## 6. Default decisions (proceed with these unless the owner overrides)

The documents list open decisions (spec §21). So you are not blocked, use these defaults and record each in the
decision log. They are recommendations.

| # | Decision | Default |
|---|---|---|
| 1 | Language and stack | The target in spec §3 uses Go services, gRPC and Protobuf, REST via a gateway, PostgreSQL 16 with RLS, NATS JetStream, Redis, and React and TypeScript SPAs. Develop in the dedicated k3d/K3s lab and qualify the hosted topology against Appendix I. |
| 2 | Tenant login | **Sub-domain first**: `<tenant-slug>.<base-domain>` resolves the tenant; slug unique and immutable; users unique per tenant. Never ask a person to type a tenant UUID |
| 3 | Service identity | Each service has its own credential; internal tokens are short-lived signed tokens with `sub=service:<name>`; mTLS between services where the cluster supports it; a distinct Postgres role per service (SEC-2, SEC-13) |
| 4 | Event id | UUIDv7 in the event envelope **and** as the stream message id; consumers dedupe with an inbox keyed by (consumer, eventId) (EVT-3) |
| 5 | Secrets | Read from the platform secret store through a config interface; never committed; rotate-able |
| 6 | Voice | Self-hosted FreeSWITCH behind a provider interface (VOX-2); the hosted-CPaaS provider is deferred |
| 7 | Recording storage | Object storage with a per-tenant prefix, authorization through the owning service; retention is a tenant setting, **owner to confirm the default** |
| 8 | Routing hot path | Redis candidate and admission layer; versioned durable transitions and effect intent before success, with validated tenant recovery (ACD §8.7, DR-1) |
| 9 | Agent tie-break | **Longest idle** among eligible agents |
| 10 | Reporting day buckets | Store UTC; bucket by the tenant's time zone at query time |
| 11 | Retention | Make retention configurable per data class (logs, transcripts, events, recordings); pick a conservative default and record it; **owner to confirm** |
| 12 | Scope | Everything in spec §21 "Out-of-scope items" is **out of scope** until the owner includes it |
| 13 | Observability | Structured logs with a correlation id on every request/event; tracing levels per spec §14; an external tracing system is optional |
| 14 | UI toolkit | Any mainstream component library; the conventions in spec §13 are mandatory |
| 15 | Recovery topology and data location | Owner approves recovery targets and any residency constraints. Use a single active writer with a fenced recovery target. Active-active traffic and geographic expansion require separate scope. |
| 16 | Campaign rename vs name-referencing digital configurations (chat widget, mailbox, messaging config) | **Refuse the rename while any configuration names the campaign** (or propagate it in one transaction); never leave a configuration pointing nowhere |
| 17 | Webhook authentication for a provider that can neither sign nor set a header | A long random per-configuration URL token treated as a credential (never logged, rotatable), recorded as a stated limit; prefer a provider-native signature or header secret whenever available |
| 18 | Hold audio during a live Web Request wait | Play a short hold prompt or music before the step when the expected wait exceeds a few seconds; record the policy |
| 19 | Session secret cookie | Host-only Secure HttpOnly, with CSRF protection and a one-use workspace handoff code (SEC-18, SES-7) |
| 20 | SIP credentials | Per-user short-lived or derived credentials returned only to the authenticated owner (SEC-24) |
| 21 | What an agent may see of their own evaluation | Submitted-and-shared evaluation, notes and verdict only; **not** the recording or conversation unless the owner decides otherwise |
| 22 | Quality Management notifications (assignment, share, dispute answer, overdue) | Out of scope until the owner chooses a notification channel; keep the hook (a durable event per transition) |
| 23 | Per-tenant control of queue-position and estimated-wait parameters, callback sweep interval, schedule cache | Environment tunables with the documented defaults; promote to settings only if an operator needs per-tenant values |
| 24 | Retention for recordings, transcripts, Interaction Log, quality evidence | Configurable per data class with a conservative default; **owner to confirm** (decision 11) |

## 7. Templates

**Decision log entry** (file `DECISIONS.md`, one per decision):
```
ID: DEC-014   Date: …   Stage: T2
Question: …
Options considered: A … B …
Chosen: …   Because: …
Requirement IDs touched: INV-…, SEC-…
Revisit when: …
```

**Contract catalogue** (file `CONTRACTS.md`): per service — owned tables; RPCs (name, caller services, permission rule, tag-scoped?);
REST routes; events published (subject, payload fields, when); events consumed (subject, consumer name, idempotency key).
For each HTTP operation record its stable OpenAPI operation ID, tag, Postman folder and service contract test. The [machine-readable contract](../postman/openapi.json) defines the published request and response shapes.
For each consequential operation also record the principal and tenant source, state authority and revision, success acknowledgement boundary, replay behavior, time and capacity budget, and degraded outcome. For each durable store include purge, backup, restore and key dependencies.

**Traceability matrix** (file `TRACE.md`): `Requirement ID → code location → test name → status (verified / not verified, and with what)`.

**Stage report** (end of each stage):
```
Stage: T… Exit gate: passed / failed
Built: …            Requirement IDs covered: …
Tests run (counts and results): unit … contract … isolation … concurrency … permission … fence … failure-injection …
Verified with: …    NOT verified with: …
Docker and production parity: tested digests … workload and migration comparison … site differences … evidence pending …
New gaps recorded: …   Open decisions: …
Next stage prerequisites: …
```

**Gaps register entry** (file `GAP_REGISTER.md`): `Area — what is simplified — why — real version needs — date`.

## 8. When to stop and ask a human

Stop and ask rather than guessing when: two requirements conflict; a requirement cannot be met with the chosen stack;
you need an external account, credential, phone number or provider; an action is destructive or irreversible
(deleting data, dropping a table, rotating a production key); a decision in §6 marked "owner to confirm" blocks
you; or a security or tenancy invariant cannot be satisfied.

## 9. Self-check before declaring a stage done

- [ ] Record each required tool or service in the [infrastructure inventory](INFRASTRUCTURE_REQUIREMENTS.md). Link the installer, configuration, diagnostics, recovery steps and test evidence. Assign an owner and next verification step to every gap.
- [ ] Verify clean startup without paid accounts, then test configured paths using isolated substitutes. Record installed acceptance separately. Keep a feature open for standalone delivery while required infrastructure is missing or only a fixture exists.

- [ ] Each new owner has a tested restore path, readiness criteria, and replay fences. Record the applicable Appendix I gates, observed recovery time and any loss or unresolved external effects.
- [ ] For every new or changed service and worker, document TOP-5 and TOP-6 behavior and run the applicable [DR-9 through DR-11 drills](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md#i5-recovery-and-scale-acceptance) for crashes, disconnects, expansion and removal under load. Verify DR-1 queue continuity where applicable. Record results against approved DR-2 targets and identify any unverified deployment claims.

- [ ] Every tenant table has RLS, is in the grant list and the purge list, and an isolation test passes **as the runtime role**.
- [ ] No endpoint takes a tenant id from the request as authority.
- [ ] API-1 checked with `node postman/collection.mjs`, `node --test --test-isolation=none postman/api.test.mjs` and `go test -count=1 ./postman`. Every affected operation has grouped Swagger and Postman coverage, examples and applicable permission, validation, conflict and failure tests. Record any unverified installed runner checks separately.
- [ ] Every new mutating RPC has a permission rule; a test proves each rule names a real method; a restricted principal is refused on the sibling RPC, the REST route and with a service token it should not have.
- [ ] Every delete/deactivate path tests safe removal, broken dependencies, concurrent changes and unavailable dependency checks.
- [ ] Every event consumer is idempotent and ignores messages it does not own. Failure injection verifies the documented acknowledgement boundary and recovery of unfinished effects.
- [ ] Every input, output, cache, queue and pool has a bound; no secret or customer text reaches logs, errors or generic events. Authorized content events use dedicated ACLs and retention.
- [ ] New operations and state transitions implement TRC-1. With trace Off, verify that operational INFO/WARN/ERROR remain available and DEBUG traces are absent. Enable L1 through L3 to verify cumulative DEBUG output and flag-over-environment precedence. Use safe correlation IDs and test that secrets and customer content cannot appear even in L3 or a debug export.
- [ ] Every multi-step admin operation is atomic or reports exactly what completed (D-21).
- [ ] Every self-service or role-floor RPC is decided in its handler, is deliberately unmapped in the rule table, and appears in the pinned list of unmapped RPCs (D-25); a both-roles token is not an administrator.
- [ ] Every connection whose failure the client cannot see has a deadline and a visible, actionable failure; no remembered local state can remove the only path to a capability (D-26).
- [ ] Every new limit, setting, permission, system variable, event and background job is added to the matching appendix catalogue in the same change.
- [ ] Registers updated; stage report written; "not verified" list is honest.

## 10. Production acceptance for the four required outcomes

| Outcome | Build requirements | Evidence needed to release |
|---|---|---|
| **Security** | Use verified tenant and principal context on public ingress, direct RPC, WebSocket, provider events, job and replay paths. Resolve current role, tag and item access at the owner. Separate operator and workload privileges. Enforce transport identity, guarded egress, scoped credentials, safe diagnostics and content retention. Scope evidence reads and privileged replay separately. | Exercise two tenants and multiple roles through the normal API and alternate entry points. Prove runtime database isolation, signed/otherwise explicitly approved provider ingress, live revocation within SEC-29, and denied reads or effects after authorization expires. Record accessible and denied decisions without storing customer content in diagnostics. [Spec security requirements](SYSTEM_BUILD_SPEC.md#15-security-requirements-including-day-one-improvements) |
| **Scalability** | Define tenant admission, deadlines, bounded queues, pagination, retry limits and fair processing. Keep provider latency, report queries and catch-up work off the routing critical path. Protect healthy tenants against an overloaded tenant, failed connector or reconnect storm. | Benchmark a declared workload with healthy traffic, a noisy tenant, large exports, reconnect bursts and replay. Capture p95/p99 route-to-offer, offer-to-connect and API latency, along with rejection, oldest queued age, projection lag and backlog drain. Compare each against its agreed threshold. [Architecture assessment](ARCHITECTURE_ASSESSMENT.md#architecture-requirements-for-a-production-contact-center) |
| **Architecture** | Assign one authority for each item of state and external effect. Preserve separate intake, routing, workflow, media, projection and operator responsibilities. Version contracts and pin active work to the applicable policy/flow revision. Preserve interaction, leg, reservation, provider delivery and external attempt identities. Keep desired, applied and verified configuration state visible to operators. | Trace one end-to-end interaction and one configuration change through the owning services. Show the original policy and stable IDs after retry and replay. Verify mixed-version rollout, rollback and stale ownership fencing. Provide structured diagnostics that let a scoped operator explain the outcome. [Service ownership](SYSTEM_BUILD_SPEC.md#4-service-decomposition-and-ownership) |
| **Survivability** | Persist accepted work and recoverable dispatch intent before acknowledging success. A provider timeout can leave an unknown attempt that needs reconciliation. Fence stale owners, recover monotonic state and original deadlines, and prevent old snapshots from restoring access or deleted tenants. Maintain independent backups and the keys and checkpoints needed to restore. | Inject failures around commit, publish, provider response and acknowledgement. Exercise partial hot-state loss, server and store loss, logical corruption and a fenced recovery site. Restore in isolation with effects disabled, reconcile, reopen in controlled stages and measure loss and time to usable service. Report active-call survival separately from new-call admission. [Recovery gates](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md#i5-recovery-and-scale-acceptance) |

### 10.1 Record objectives and decide release scope

Set objectives with the owner before enabling real customer traffic. Use synthetic fixtures and provisional values for development when production objectives are still open. Store the workload, thresholds, recovery ownership and measurement method in the decision and traceability records. At minimum cover:

- **Security:** revocation duration and the data classes, principals and actions covered by retention, audit and deletion.
- **Load:** active tenants and agents, concurrent media and sockets, channel mix, queue depth, arrival burst, connector quotas and query/report volume.
- **Continuity:** numeric RPO and RTO for identity/configuration, actionable work, content and evidence, reporting, and new media admission. State the failure domain, restore destination and active-call behavior for each tested scenario.

For asynchronous work, name what every acknowledgement confirms. A provider delivery can be accepted after the durable inbox and dedupe commit. A worker acknowledges processing after the durable transition or a recoverable effect record justifies it. A send with an ambiguous response remains pending reconciliation and cannot be reported as a confirmed delivery.

Record the observed result and environment beside each requirement. Use one of **verified**, **failed**, **pending evidence**, or **out of release scope**. A mock call supports a contract claim, a staging walk supports a provider-flow claim, and a measured restore supports a recovery claim only for the tested conditions. A failed or pending gate keeps the affected capability out of production. Re-run affected gates after changes to authority, event semantics, deployment, data, provider contracts or key management.
