# Build Specification — Appendix D: Events, background jobs, pages and widgets

Complete catalogues. Extends spec §9 (EVT-6), §13 and §16. Subjects follow `tenant.{tenant_id}.{domain}.{event}`; the table lists **domain.event**. "Durable" = JetStream stream with durable or ephemeral consumer; "signal" = core-bus (non-durable, at-most-once) message. Every durable event carries a stable event id (EVT-3) and `tenantId`; payload fields below are the **minimum** (add additively).

## D.1 Streams

| Stream | Subjects (domains) | Publishers | Notes |
|---|---|---|---|
| Domain stream | `task.>`, `agent.>`, `reservation.>`, `call.>`, `message.>`, `interaction.>`, `reporting.>` | router, TaskInitiator, workflow engine, voice gateway, digital gateway | The single shared subject list lives in one package (EVT-2); stream creation **merges** with existing subjects (never strips a domain) |
| Identity stream | `user.>`, `tenant.>` | identity service | |
| Schedule stream | `schedule.>` | schedule service | Replicas use independent ephemeral consumers |
| Interaction Log stream | `interactionlog.entry` | any service via the shared publisher | Dedicated so a stripped subject list cannot affect it |
| Monitor stream | `voice.monitor.changed` | voice gateway | Forwarded into the supervisors' filtered feed |
| Dead-letter stream | `deadletter.{source-stream}.tenant.{id}.…` | event bus library | 30-day retention, bounded, refuses when full (alert at 80 %). Preserve failing consumer group and original identity in metadata. |

## D.2 Durable events

| Subject (domain.event) | Publisher | Consumers | Payload (minimum) |
|---|---|---|---|
| `task.received` | TaskInitiator | workflow engine (destination `workflow`), router (destinations `queue`, `user`), Interaction Log and reporting retain all intake records. Dispatch-only consumers ignore `none` | task id, interaction id, intakeRevision, channel, direction, from/to address, caller number, campaign/destination (type workflow\|queue\|user\|none), reason for unrouted, customer key, origin (`inbound`\|`agent_call`\|`agent_text`), agent id (agent origins), outbound ANI, attributes |
| `task.enqueued` | router | Queue Position, reporting, Interaction Log, presence | task id, queue id, task type, interaction id, leg id, status, `enqueuedAt`, required attributes, kind (live\|callback\|voicemail), preferred agent / until / takes-priority |
| `task.accepted`, `task.ended`, `task.completed`, `task.cancelled`, `task.abandoned` | router | presence, digital gateway, voice gateway, Queue Position, reporting, Interaction Log, background worker (completed), workflow engine | task id, interaction id, queue, agent, disconnect party (ended/completed), disposition id and name (completed), cancel reason (e.g. converted to callback) |
| `task.deferred`, `task.resumed` | router | workflow engine, voice gateway, Queue Position, reporting, presence | reason label, id, kind, note, minutes, source, platform-fault flag, attempt count; resume time |
| `task.disposition.set`, `task.attributes.updated` | router | reporting, Queue Position | task id, disposition / attributes |
| `task.transfer.initiated`, `.completed`, `.cancelled` | router | Queue Position, voice gateway, reporting | origin and leg task ids, target |
| `task.workflow.started`, `.resolved` | workflow engine | reporting | workflow id/name, outcome |
| `agent.created`, `.deleted`, `.status.changed`, `.capacity.config.updated`, `.queues.updated`, `.attributes.updated`, `.wrapup.timed_out`, `.status_registry.renamed` | router | presence, Queue Position, reporting, Interaction Log | agent id, status key **and** display name, capacity map, queues, attributes |
| `reservation.created`, `.accepted`, `.rejected` (+reason) | router | presence, Queue Position, reporting, Interaction Log | reservation id, task, agent, `expiresAt`, reason (declined\|expired\|agent deleted) |
| `call.audio_prompt_completed`, `call.menu_digit_captured`, `call.moh_node_elapsed`, `call.digits_collected`, `call.voicemail_recorded`, `call.voicemail_callback_override` | voice gateway | workflow engine (resume of the parked flow) | task id, **segment id** (idempotency key), digit(s) or `digitsSealed`, recording reference |
| `message.chat_message`, `message.chat_typing`, `message.sms_message`, `message.digital_message`, `message.reply_received` | digital gateway | presence (chat), reporting (transcripts), workflow engine (reply resume), Interaction Log excluded | conversation/task id, sender type, sender display name, text, id, server timestamp; SMS carries sender agent id when sent by an agent |
| `interaction.custominfo.set` | router (custom-information store) | reporting | interaction id, task id, variable key, value, sequence, at, source (workflow\|agent) |
| `reporting.variable.changed` | workflow engine | reporting | variable key, current name, kind, default, reported flag (flagged / renamed / un-flagged) |
| `user.created`, `user.deactivated`, `user.queue_assignment.changed` | identity service | router (agent provisioning, removal, queue membership) | user id, username, queues |
| `tenant.deleted` | identity service | **every** data-holding service (durable `<service>-tenant-purge`) | tenant id |
| `schedule.changed` | schedule service | schedule replicas | schedule id, reason |
| `interactionlog.entry` | any | Interaction Log | entry (ILG-3) |
| `voice.monitor.changed` | voice gateway | presence → supervisor feed (and the agent feed when notify-agent) | session, task, queue, agent, supervisor id/name, mode, state started\|changed\|ended, recording-paused + remaining seconds, notify-agent |

**EVT-7** Consumers MUST ignore messages they do not own silently. A live projection may subscribe at a bounded watermark with a consistent source snapshot and buffered newer changes (D-24). Durable effect and history consumers resume from their committed checkpoints. Replay uses stable business event IDs and the recovery fences in Appendix I. A replayed dead letter is stamped so other consumers skip it. A durable publish whose loss would change security or routing state (user deactivation, tenant deletion, tag changes) uses an outbox or a periodic reconcile (D-22).

## D.3 Core-bus signals (at-most-once, never the sole carrier of state)

| Subject | Publisher → consumer | Purpose | Recovery |
|---|---|---|---|
| `monitor.notice.{tenant}.{agentUser}` | voice/digital gateway → presence → agent window | The agent's "X is monitoring/coaching/joined" snapshot | Repeated every 10 s; the browser drops it after 35 s without one |
| `banner.update.{tenant}.{agentUser}` | workflow engine → presence → agent window | A banner message changed | The screen re-reads its banner list |
| `layout.reload.{tenant}.{user|all}` | identity service → presence → windows | Force reload | Not stored; next sign-in applies |
| `visibility.changed.{tenant}` | Identity and Router → visibility caches and Presence replicas | Revalidate affected scopes | Carries tenant and safe reason only. Loss is repaired by authorization expiry, refresh and authoritative snapshots. |
| Per-agent and tenant supervisor frames | presence → browsers | Offers, task and status changes | Offers are recoverable from the router (ACD-9) |

## D.4 Background jobs, sweeps, timers and watchers

Every timer has a **durable deadline and a reconcile sweep**; notifications alone are never enough (D-16). Intervals are starting defaults and MUST be configurable.

| Owner | Job | Trigger / interval | Failure behaviour |
|---|---|---|---|
| Router | Reservation expiry | TTL key + notification and bounded repair scan (≈ 1 s) | Same atomic path as manual reject (ACD-7) |
| Router | Wrap-up timer | TTL sentinel + sweep | Applies the offered default disposition only (DSP-5) |
| Router | Deferred resume | Every replica, 5 s, durable sorted index | Idempotent; stale/malformed members removed (CBK-3) |
| Router | Terminal-task eviction | After a 120 s grace; re-checks the task is still terminal | Restartable |
| Router | Recovery scan | Bounded cursor scan (starting cadence 1 s, page budget 15 s) | Repairs missed expiry, wrap-up and offer-publication signals and schedules matching for pending tenants. |
| Router | Custom-information publish sweeper | 5 s, values unconfirmed > 3 s | Republish with the same sequence (CI-5) |
| Router | Customer-history trim | On each write (≤ 500 expired rows of that tenant) | None needed (reads ignore expired rows) |
| TaskInitiator | Dispatch outbox | 1 s; 15 s page budget; failed publish delayed 30 s; 5 s publish timeout | `SKIP LOCKED`; claim rechecks `dispatch after` (INT-8) |
| Workflow engine | Web-request lost sweeper | 15 s; deadline + 20 s grace | Ends the step through its error exit as `lost` (WEB-9) |
| Workflow engine | Callback alert sweeper | 5 s; `SKIP LOCKED` + lease | Adaptive per-callback next check (CBK-12) |
| Workflow engine | Callback variable backstop | Rows older than 14 days | Deleted |
| Workflow engine | Survey watchdogs and survey-hold limit | Durable deadline (15 min hold, 10 min survey walk) | Re-armed after restart; fail-open (PIX-8) |
| Workflow engine | Consumer stall recovery | Resubscribe on stall | Dead-letter after N deliveries |
| Voice gateway | Reconcile on start and ESL reconnect | Before effect admission | Reconcile provider inventory and re-arm eligible timers. Close orphaned monitor legs or re-authorize before adopting. Keep talk legs parked. |
| Voice and digital gateways | Monitor authorization recheck | Within SEC-29 | MON-2 and MON-15 |
| Voice gateway | Orphan monitor-leg sweeper | Start and every 30 s; legs older than 45 s | MON-6 |
| Voice gateway | Secure Pause timer; button maximum hold (10 min); survey hold | In-memory timer + reconcile | REC-5, BTN-8 |
| Voice gateway | Phone lease renewal | Holder renews every 5 s; TTL 45 s | PHN-1 |
| Digital gateway | Chat idle monitor | Every replica; claim by conditional update | DCH-5 |
| Digital gateway | E-mail poller | Per-configuration interval (default 30 s; 5–3,600); config refresh 5 s; rotating scheduling; distributed ownership | Poison message skipped after 3 polls (DCH-9) |
| Digital gateway | Transcript/outbox publisher; retention sweeps; reconcile terminal router states; interrupted sends marked *unknown* after 2 minutes; WhatsApp/custom workers (default 8) | Continuous | DCH-11 |
| Queue Position | Verify / full resync / idle eviction | 30 s / 10 min / 30 min | QPW-7 |
| Queue Position | History prior fetch | Background; TTL 60 min | Backoff on failure (QPW-12) |
| Schedule | Cache expiry | TTL 5 min; invalidation by `schedule.changed` | SCH-14 |
| Interaction Log | Retention sweep; publisher queue | Hourly; 2,048-entry queue | ILG-1, ILG-11 |
| Identity | Session expired-row prune | On session create (≤ 100) | SES-1 |
| Identity | Login-message log prune | On every log write/read (7 days) | LM-10 |
| Identity | Layout/login-message reconcile | After any change that alters a supervisor's view | Hygiene only (LM-7) |
| Reporting | Partition maintenance; rollups | Serialized by advisory lock with a deadline | D-19 |
| Media | TTS cache sweep | Idle TTL 3 h | |
| Background worker | Job poller | 8 concurrent; 2-min lease; 30 s per job | BWP-2 |
| Event bus library | Dead-letter watcher (elected, alerting webhook) and stall detection | Continuous | EVT-5 |
| Tenant purge | Retry 30 s; park after 20 deliveries (loud) | Per `tenant.deleted` | DEL-3 |
| Operator backend | Event-stream ticket expiry | 30 s tickets, ≤ 1,000 | OPC-7 |

## D.5 Administration pages (Admin Workspace) and the permission each needs

The sidebar and the route guard come from **one table** (route → permission); the backend independently enforces the same keys. "view" means `admin.<resource>.view` (A.1.3).

| Group > Page | Needs | Notes |
|---|---|---|
| Users | users view | |
| Access > Permission Groups | permissions view | Includes maximum idle time per group and the Data Access Rule grant editor |
| Access > Tags | tags view | |
| Access > Login Messages | login_messages view | |
| Access > Layouts | layouts view | Library, assignments, usage report |
| Access > Dial Plans | dial_plans view | |
| Interaction Log | `interaction_log.view` | |
| Contact Center > Queues | queues view | |
| Contact Center > Task Types | task_types view | |
| Contact Center > Statuses / Attributes / Dispositions | statuses / attributes / dispositions view | |
| Contact Center > Campaigns | campaigns view | Includes System Overrides and Custom Information choice |
| Contact Center > Custom Information | custom_information view | |
| Contact Center > Data Tables / Data Access Rules | data_tables (or data_rows) view / data_access_rules view | |
| Contact Center > Buttons / Banners | agent_buttons / agent_banners view | |
| Contact Center > Shared Contacts / Contact Directories | contacts view | |
| Queue Callback > Defer Reasons / Defer Lists | defer_reasons / defer_lists view | |
| Channels > Resources / Routing Configuration | routing view | Inventory and destination binding follow CFG-7. |
| Channels > Chat Widgets / Email Configurations | chat_widgets / email_configs view | |
| Channels > WhatsApp / Custom API | messaging_configs view | |
| Automation > Workflows | workflows view | Visual builder with palette, Try-it, copy/paste |
| Automation > Prompts | prompts view | |
| Automation > Variables | workflow_variables view | |
| Automation > Authorization Profiles / Files / Secure Destinations / Connectors | authorization_profiles / files / secure_destinations / connectors view | |
| Schedules > Schedule - Simple / Schedule Profiles / Weekly Hours / Holidays / Holiday Profiles / Events | schedules view | |
| System Defaults > Settings / Post Interaction / Disposition | settings view | Edit needs settings edit; a find-any-default search |
| System Defaults > System Prompts | prompts view | |
| System Defaults > Layouts | layouts view | Company default for each workspace |

## D.6 Other workspace pages

| Workspace | Pages | Needs |
|---|---|---|
| **Agent** | Home (widget canvas), History (own handled work, transcripts), New text (link-only section), Contacts, My Quality (+ evaluation detail), Settings > Chats (own display name), Settings > Sound alerts (LAY-17) and debug, custom pages of the person's layout | `workspace.agent`; each page its own permission where listed in A.1 |
| **Supervisor** | Home, Users, Queues, Interaction Log, Login Messages, Layouts, Contact Directories, Phone (section), custom pages | `workspace.supervisor` + the supervisor keys |
| **Quality** | Interactions, Review, Evaluations, Evaluation, Disputes, Coaching, Assignments, Reports, Scorecards, Scorecard builder | `workspace.quality` + QMG-15 |
| **Reporting** | Queue Stats, Agent Stats, Interactions, All Interactions | `workspace.reporting` |
| **Tenant Portal** | Landing page with tiles | Resolves the tenant from the sub-domain |
| **Operator console** | OPC-6 | Operator credential |

## D.7 Layout widget catalogue (complete)

Grid 24 columns; sizes are grid units (`min w × min h`, default `w × h`). *Required*: cannot be removed or turned into a link. *Gated*: shows an optional note instead of a gap when the person cannot use it. *Pinnable*: may be placed in the additional bar.

**Agent workspace**

| Section | Size min / default | Modes | Flags |
|---|---|---|---|
| Status | 3×2 / 4×2 | full | Required, pinnable |
| Channel availability | 6×2 / 10×2 | full | Pinnable |
| Dark mode and options | 2×1 / 2×1 | full | Pinnable |
| Configuration | 2×1 / 2×1 | full | Pinnable |
| Phone | 6×8 / 6×14 | full | Required when voice is enabled; gated |
| Call controls | 4×2 / 8×2 | full | Pinnable; gated |
| Interactions | 8×6 / 18×14 | full | Required |
| History | 8×6 / 16×12 | full, link | |
| Performance | 6×4 / 12×8 | full, link | |
| New text | 2×1 / 4×2 | link | Pinnable; gated |
| Link bar | 4×1 / 16×2 | full | Pinnable; multi-instance |
| Button | 2×1 / 4×2 | full | Pinnable; gated; one per button definition |
| Notification banner | 4×1 / 12×2 | full | Pinnable; one per banner definition |
| Name and connection | 4×1 / 7×1 | full | Pinnable |
| Layout buttons | 6×1 / 10×1 | full | Pinnable |
| Workspace logo | 4×1 / 8×1 | full | Pinnable |
| Menu of screens | 4×2 / 24×10 | full | Pinnable |
| Other workspaces | 4×2 / 24×3 | full | Pinnable |
| Sign out | 2×1 / 3×1 | full | Required, pinnable |

**Supervisor workspace**

| Section | Size min / default | Modes | Flags |
|---|---|---|---|
| Users | 10×8 / 14×16 | full, link | |
| Queues | 8×8 / 10×16 | full, link | |
| Interaction Log | 10×8 / 24×14 | full, link | Gated |
| Phone | 6×8 / 8×12 | full | Gated |
| Dark mode | 2×1 / 2×1 | full | Pinnable |
| Link bar | 4×1 / 16×2 | full | Pinnable; multi-instance |
| Name and connection | 4×1 / 6×1 | full | Pinnable |
| Layout buttons | 6×1 / 9×1 | full | Pinnable |
| Workspace logo | 4×1 / 8×1 | full | Pinnable |
| Menu of screens | 4×2 / 24×10 | full | Pinnable |
| Other workspaces | 4×2 / 24×3 | full | Pinnable |
| Debug console button | 2×1 / 2×1 | full | Pinnable |
| Sign out | 2×1 / 3×1 | full | Required, pinnable |

**Built-in screens a menu may list** (besides home, pages and sections with their own page): supervisor — Login Messages, Layouts, Contact Directories; agent — My Quality (the agent's History, Contacts and New text are sections/pages of their own). Placeholder screens that carry no function MUST NOT be offered.

## D.8 Task-type and channel capacity rules

- **CAP-1** A task type is the channel identity for routing, capacity and history; a *category* (voice, digital) and a *conversation transport* (task-only or Custom API; immutable) are set at creation; the id is a stable lower-case string. Each agent has per-task-type capacity `{ready, max, active, interruptible}`; `active` is system-managed (ACD-3).
- **CAP-2** Voice capacity is capped at one live call unless the tenant enabled call waiting, which allows **one** additional voice slot (ACD-5, PHN-6); other channels follow the configured `max`. Capacity configuration changes never reset `active` and lowering `max` below `active` evicts nothing; removing then restoring a channel carries `active` forward for retained channels.
- **CAP-3** Task-type registration, enqueue (including direct enqueue) and configuration all check the channel entitlement (CH-1); a Custom-API task type without an active connection is not offered and is refused at direct enqueue.
- **CAP-4** A callback task, a voicemail task and a live task of the same task type share a queue and compete for the same agents; their *kind* is a typed field derived by the router and used by Queue Position and supervisors.
