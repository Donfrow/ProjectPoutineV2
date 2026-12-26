# Core service implementation and verification

## O4 standard digital workflow rules

December 26, 2026. Independent review approved O4 v1, iteration 1 at
**87/100**. The [feature examples and verification](evidence/core-services-2026-12-26/digital-rules.md)
record the subsequent implementation checks separately.

| Dimension | Score | Decision basis |
|---|---:|---|
| Security | 23/25 | Owner-scoped trials and bounded, side-effect-free evaluation keep work local to one tenant. Keep sample data out of traces and diagnostics. |
| Scalability | 17/20 | Source, value and step limits bound a single evaluation. Measure contention when many revisions share the tenant lock. |
| Architecture | 22/25 | One evaluator serves trials, previews and synthetic runs using existing revisions. All readers need to understand the new configuration before authors save it. |
| Experience | 13/15 | Typed choices, editable examples and bilingual help reduce manual entry. Advanced connections still require graph JSON. |
| Functionality | 12/15 | Six authoring and fourteen execution features improve standard digital workflows. Scalar inputs, explicit time samples and synthetic execution limit the release scope. |

The implementation review required explicit failure traces, compatibility
checks across local assignments, bounded declaration lookups and regression
coverage for older planning drafts. See the [release procedure](../deploy/local/core-services.md#digital-workflow-rules)
for the remaining deployment and recovery checks.

## O2 search, account IDs and tenant settings

December 26, 2026. Independent review approved O2 v1, iteration 1 at
**84/100**. [Implementation and acceptance](evidence/core-services-2026-12-26/search-settings.md)
records the installed local deployment separately from this decision.

| Dimension | Score | Decision basis |
|---|---:|---|
| Security | 22/25 | Tenant and date predicates enclose every group. Owner-only changes and permanent alias reservations protect identity. Restricted SQL functions need policy checks. |
| Scalability | 15/20 | Search windows and cursors bound responses. An uncommon match may still require many stage lookups. Measure query and lock costs at site volume. |
| Architecture | 21/25 | UUIDs preserve account continuity and setup retains its revision fence. The installed callback extensions require a separate migration. |
| Experience | 13/15 | Named selectors, visible groups, summary links and setting sources give context. Daylight changes and former logins need explicit labels. |
| Functionality | 13/15 | The proposal covers 21 workflows. Applying all configured settings during live interactions requires more work. |

The project manager assigned Reporting, Identity and Tenant Admin to
separate implementers. Integration owns the workflow contract and the
guarded rollout. The independent challenge identified ambiguity during
renames, paging before filtering and unsafe variable edits. Lead review
added account pinning to setup, session checks around slow reads,
missing-policy refusals and draft-specific preview inputs. Keep load,
recovery and production exposure open.

## O1 reporting and work history

December 26, 2026. The independent decision approved O1 v1, iteration 1
at **86/100** for isolated deployment. The proposal covered eight
Reporting views, two Supervisor views and personal history. The
[verification record](evidence/core-services-2026-12-26/workspaces.md)
counts ten outcomes and records the additional Quality dependency.

| Dimension | Points | Basis and remaining uncertainty |
|---|---:|---|
| Security | 22/25 | Session pinning, narrow grants and forced row security. A privileged function requires separate tests for missing scope and excess access. |
| Scalability | 15/20 | Bounded civil dates, page seeks and indexed task reads. Large historical aggregations and concurrent polling still need load measurements. |
| Architecture | 23/25 | Current owners provide immutable pickup and receipt facts. Reporting depends on the shared database and projector freshness. |
| User experience | 13/15 | Separate intake and handling times, visible denominators, and recovery from stale results. Very busy periods require narrower filters. |
| Functionality | 13/15 | Eleven distinct questions can be answered from available facts. Missing older records cannot be inferred. |

The [contracts](V2_IMPLEMENTATION_PLAN.md#o1-reporting-agent-history-and-live-supervision)
keep assignment history with Routing and aggregate reads with Reporting.
This avoids copying contact data into History or granting general access
to Routing, Identity or the export service. The tradeoff is an indexed
owner lookup for each selected stage that needs metadata. Current names
can change. The original disposition label comes from the receipt.

Independent challenge identified late arrivals, ties at the last displayed
row, stale queue membership and reopened evaluations. Lead review added
fresh session checks after slow reads, a stricter routine privilege check,
and explicit labeling of review coverage. The acceptance tests exercise
the two repeated local hours separately. The [upgrade and rollback guide](../deploy/local/core-services.md#reporting-and-live-work)
covers the existing profiles. No change to live voice or the hosted
release decision follows from this work.

## C15 to C17 station control decisions

December 26, 2026. Independent review approved **T3 v1, iteration 1, at
87/100** for isolated deployment. The three outcomes use the existing
observer, private voice listener, Identity, System Admin and Agent.
The shared database can serialize registration mapping changes, control
and release with routing and dial authorization. A separate service would
need a new protocol to maintain those guarantees across stores.

| Dimension | Points | Evidence and uncertainty at design review |
|---|---:|---|
| Security | 23/25 | The switch uses its own mutual TLS identity. Roles and sessions are checked after waits. Only the assigned tab can renew. Raw switch frames and address reuse remain sensitive. |
| Scalability | 16/20 | Five-second bounded sampling, one current report per tenant and 50-row pages limit output. Large directories, frame size and lock contention need measurement. |
| Architecture | 23/25 | The directory owns stations. Voice owns observation evidence. Identity owns 45-second leases. Recovery compares generations and audits the change atomically. |
| Experience | 13/15 | Operators see observation time and unknown states. Agents choose takeover explicitly. A changed address may require a device to disconnect before registration can be verified. |
| Functionality | 12/15 | Operators can check assignments and recover browser control. Agents can select their tab. Physical registration and media still require separate qualification. |

Review led to four additional checks. A new address requires proof of
absence before a positive match. A browser changing accounts cannot act
from its old page. Unreconciled setup legs prevent retirement. A number or
extension pinned by a route cannot be removed or given a different revision.
See [deployed verification](evidence/core-services-2026-12-26/stations.md)
and the [operator procedure](../deploy/local/TelephonyRouting.md#station-registration-and-browser-control).

## C13 and C14 station and dialing decisions

December 25, 2026. Independent review approved **T2 v1, iteration 1, at
86/100** for isolated use. Security earned 22/25 for fresh session checks
and refusal without a trusted switch route. Scalability earned 16/20 for
bounded patterns and serialized tenant writes, with contention unmeasured.
Architecture earned 23/25 for one station owner, atomic cleanup and
independent policy revisions. Experience earned 13/15 for usage, remedies
and accessible checks. Functionality earned 12/15 for logical provisioning
and dial policy with synthetic dispatch. SIP delivery remains unqualified.

Identity owns logical stations and effective permission. Tenant Admin
edits policy. The voice gateway asks Identity under the caller's session
for each operation. Reuse keeps changes and their authorizations consistent
without another deployable service. It also means a slow handoff can hold
the tenant lock, so the private submission has a 250 ms deadline and an
ambiguous attempt stays blocked. Do not enable a remote adapter that
cannot respect this deadline and fence the station generation.

The independent challenge covered prefix substitution, permission
resurrection, duplicate dispatch, last-seat contention and stale ownership.
Lead review added transfer-route, skill and extension dependency checks
and owner-only retirement. QA added selected-agent lookup past the first
page and session revocation during creation. See the [contracts](V2_IMPLEMENTATION_PLAN.md#c13-and-c14-agent-stations-and-dial-policy)
and [verification and open work](evidence/core-services-2026-12-25/stations.md).

## C11 and C12 telephony

T1 v1, iteration 1, December 25, 2026. Independent design review approved
isolated deployment at **85/100**. Security scored 22/25 for role checks,
tenant isolation and private binding refusal. Scalability scored 16/20 for
selecting runnable calls before limiting the batch. Architecture scored
22/25 for transactional outcomes and explicit migration guards. Experience
scored 12/15 for the combined script and recovery messages. Functionality
scored 13/15 for workflow admission, transfer recovery and recording evidence.

The design keeps Workflow, Voice, Routing and the tenant gateway responsible
for their existing data. A new service or network hop would split the
transaction that decides the call outcome. The private profile count stays
at 16. Admin can test one queue, callback and voicemail journey. Quality
reviewers can have separate grants for voicemail and call recordings.
The tradeoff is one fixed queue and a disposable binding for the combined
script. Its callbacks consume test capacity without station delivery.

The review required a separate confirmation menu, no private or managed
binding promotion, matching receipt windows, safe unclaimed transfer expiry
and exact recording acknowledgements. Follow-up review added media and
listener checks, a disposable tenant pin and paged grant reads. See the
[service contracts](V2_IMPLEMENTATION_PLAN.md#c11-and-c12-telephony-contracts),
[local verification](evidence/core-services-2026-12-25/telephony.md) and
[operator guide](../deploy/local/TelephonyRouting.md). Installed FreeSWITCH,
media quality, station commissioning, scale and failover remain release gates.

## C10 digital channel capacity

C10 v1, iteration 1, December 25, 2026. Independent review approved isolated
implementation at **86/100**. Security scored 22/25 for current tenant,
session and routing checks. Scalability scored 15/20 for bounded matching
with tenant contention still to measure. Architecture scored 23/25 for one
transactional owner and revision checks. Experience scored 13/15 for
visible limits and recovery after a conflict. Functionality scored 13/15
for the six current digital classes and wait estimates.

The sixteen existing private profiles cover this change. Keeping policy
and occupied slots in Routing lets the same transaction enforce both
limits for manual pickup and dispatch. Additional matching data and
coordinated migration are the main costs. The [contract](V2_IMPLEMENTATION_PLAN.md#c10-digital-channel-capacity-contract)
and [verification record](evidence/core-services-2026-12-25/channel-capacity.md)
cover the Admin and Agent outcome. The decision leaves interruption, call
waiting and installed rollout open.

## C9 Linux services and instance controls

C9 v1, iteration 1, December 25, 2026. The independent review approved local implementation at **85/100**. Security scored 22/25 for session checks, restricted tenant readers and audited owner actions. Scalability scored 15/20 for bounded samples and redundancy with database costs still to measure. Architecture scored 23/25 for separate ownership, versioned commands and verified drain. Experience scored 13/15 for explicit replacement warnings, expiry and keyboard access. Functionality scored 12/15 for five new private profiles and nine controllable services.

The [five service contracts](V2_IMPLEMENTATION_PLAN.md#c9-linux-private-service-contracts) bring the private catalogue to sixteen. Each selected service can be deployed and recovered independently. The tradeoffs are added credentials, queries and replica capacity. A process must cooperate with shutdown. Permanent service removal and forced termination of hung processes stay outside the console. See [acceptance evidence and remaining rollout requirements](evidence/core-services-2026-12-25/linux-services.md).

## C8 System Admin tenant service health

C8 v1, iteration 1, December 25, 2026. Independent design approval **84/100** for local implementation. Security scored 22/25 for named accounts, separate reporter roles and filtered audit. Scalability scored 15/20 for bounded polling and history with shared PostgreSQL contention still to measure. Architecture scored 22/25 for durable requests, identity checks and restart coordination without cluster credentials. Experience scored 13/15 for role-specific controls, visible scope and accessible recovery. Functionality scored 12/15 for coverage of all eleven private profiles and selective restart support.

System Admin owns inspection and the operator action. Each monitored process publishes its own readiness. The tenant gateway reports which private profiles serve traffic. The design preserves the existing eleven profiles and avoids an additional privileged control service. Its tradeoffs are reliance on current, trusted reports and a conservative restart scope. Only redundant, supervised Report exports instances may accept a restart. [Local evidence](evidence/core-services-2026-12-25/service-health.md) and the [activation guide](../deploy/local/ServiceHealth.md) distinguish the verified behavior from installed release requirements.

## C7 station recovery and signed-in workspaces

C7 v1, iteration 1, December 25, 2026. The independent design review approved local implementation at **82/100**. Security scored 22/25 for session, identity and assignment checks. Scalability scored 14/20 for bounded connections and serialized admission. Architecture scored 21/25 for shared PostgreSQL state and recoverable receipts. Experience scored 13/15 for visible reconnect, assignment switching and review feedback. Functionality scored 12/15 for limited channel and evidence coverage. The score applies to the proposal. See [verification and remaining release checks](evidence/core-services-2026-12-25/workspaces.md).

| Owner | Delivered and verified locally | Release dependency |
| --- | --- | --- |
| Voice operations | [Guarded station recovery](../deploy/local/FreeSwitch.md) checks all five failed identities and preserves enrollment receipts. | Replacement blocked. The six retirement records are absent and the reset identity no longer matches. Keep registration and routes disabled. |
| Routing, Admin and Agent | [One to four digital assignments per agent](../deploy/local/core-services.md#shared-digital-capacity) across queues. Lower limits preserve work. Supervisor totals respect queue scope. | Apply the schema, update every reader and writer, then qualify installed load. Voice, callbacks and voicemail are exclusive. [C10](#c10-digital-channel-capacity) adds per-channel limits. Interruptible work remains open. |
| Gateway and Supervisor | [WebSocket change notifications](../deploy/local/core-services.md#workspace-update-transport) use a single-use ticket across replicas. Full snapshots enforce current scope. Polling continues through reconnect. | Provision the shared key, qualify the installed proxy and measure reconnect load. |
| Digital channels | [WhatsApp](../deploy/local/StandaloneConnectors.md) adds opt-in assigned-agent text replies, consent checks, throttling and signed status reconciliation. | Local tests use synthetic TLS endpoints. Provider account, approved egress and webhook ingress, retention and failover require qualification. |
| Quality and Agent | [Completed chat reviews](../deploy/local/QualityFeedback.md) support independent calibration, sharing, dispute resolution and coaching. Unfinished work protects its participants against removal. | The reviewer role has tenant-wide chat access. Queue grants, recording consent, sampled assignments and reporting integration remain separate. |

These changes extend the existing services. The private deployment catalogue stays at eleven profiles.

## C6 shared report downloads

C6 v1, iteration 1, December 25, 2026. The independent design review approved local implementation at 87/100. Security scored 23/25 for transaction-time access checks and audit. Scalability scored 16/20 for bounded storage with serialized admission. Architecture scored 22/25 for cross-instance claims with a shared database. Experience scored 13/15 for applied filters and explicit recovery. Functionality scored 13/15 for optional daily rows and compatibility.

* Reporting owns civil dates, the existing totals and an optional daily CSV. The portal requests a fresh snapshot using the last successful filters.
* The private `report-exports` process owns session-bound snapshots. Verify two instances, restart, concurrent claims, authorization changes, limits, expiry and audit rollback. Database crash recovery can discard unlogged rows. A lost reply requires a fresh export.
* The gateway routes creation and download together. Check both browser-facing hops for strict requests, bounded responses and no replay. Keep the embedded handler as the default.
* Activation depends on migration, restricted credentials, mutual TLS, routing and installed validation of cleanup, backup exclusions and throughput. The score covers design only.

The [local test record](evidence/core-services-2026-12-25/report-exports.md) covers the two-replica run, compatibility, audit and browser checks. See the [activation guide](../deploy/local/core-services.md#report-exports) for backup, rollback and cleanup steps.

## C5 existing service work

C5 v1, iteration 1, December 25, 2026. Approved for staged local implementation at 80/100. Security 21/25 for scoped, revocable access. Scalability 14/20 for bounded polling and single-slot capacity. Architecture 21/25 for durable replay and immutable input versions with shared PostgreSQL. Experience 12/15 for reconnect and review workflows. Functionality 12/15 for synthetic delivery and local recovery coverage. These scores assess the proposal. Each service needs separate verification.

| Owner | Intended result and acceptance check |
| --- | --- |
| API Gateway | Short-lived, single-use access to updates. Race redemption across instances and reject a replaced session. |
| Agent and Presence | Resynchronize authorized Agent and Supervisor snapshots after interruptions. Drop stale replies and deny revoked access. |
| Tenant and Identity | Version campaign destinations, enforce permissions, tags, limits and dependencies. Race edits and safe removals. |
| Task Initiator | Pin the selected campaign revision to a durable receipt. Replaying the same source must preserve its destination. |
| Task Router | Use consistent skill eligibility, priority, aging and capacity for automatic assignment, manual selection and position. Exercise overflow. |
| Digital Channels | Preserve account boundaries, inbound deduplication and reconciliation of uncertain sends across replacement. |
| Workflow and IVR | Resolve versioned schedules and prompt references, resume without replaying completed effects. |
| Voice and SIP | Reconcile interrupted local control, preserve evidence and reject stale or unauthorized actions. |
| Historical Reporting | Derive time-zone-aware rollups from deduplicated facts. Repeat queries across replay and daylight-saving boundaries. |
| Quality Management | Preserve evaluations through disputes, coaching and calibration. Recheck evidence access and role on every action. |
| Operator Backend | Check system privileges, dependency status and audit before allowing recovery. Race replay and provisioning. |

The [private service guide](../deploy/local/core-services.md) covers the first ten profiles. Tests here must distinguish embedded handling, private processes and installed behavior. A bounded refresh cannot qualify WebSockets. Multi-slot routing, production scale, external delivery, carrier registration and disaster recovery require separate evidence. Keep synthetic endpoints isolated.

## C5 local baseline before C6 and C7

| User | Candidate behavior | Remaining release work |
| --- | --- | --- |
| Agent and Supervisor | The portal allows [one-use tickets](../cmd/platform/updates.go) for bounded snapshot refresh, with a fresh session and role check on redemption. The workspace recovers from interruption by fetching current state. | Push transport, live reconnect load and browser qualification. |
| Admin and routing team | [Campaign intake](../internal/routing/campaign.go) preserves the original receipt and version across edits and retirement. [Queue policy](../internal/routing/priority.go) applies member skills, rank, availability and delayed reserve eligibility. The settings owner or a delegated routing administrator can edit policy. Campaign access additionally requires a matching tag for a delegate. | Apply the new schemas through each installed upgrade path. Qualify all channel destinations, multiple simultaneous slots and regional failover. |
| Admin and caller experience team | [IVR rehearsals](../internal/workflowauthor/resume.go) capture published rules, hours and one audio prompt at admission. Replaying a confirmed step resumes the saved result. A cue request is required before review. | Live treatment, call control and exactly-once downstream actions require separate integration and switch testing. |
| Digital agent | The [mailbox](../internal/mailbox/reply.go) supports assigned-sender receipt lookup. Unconfirmed delivery blocks another send for that task. A trusted acknowledgement recovers the original result. | External delivery certification, independently recoverable provider state and host-loss tests. The mailbox uses a single writer. POSIX directory synchronization is unavailable on Windows. |
| Voice operations | [VoiceWatch](../cmd/voicewatch/recovery.go) validates interrupted checkpoints, interrupts old claims and preserves ambiguous evidence. | Reconcile the failed station launchers, requalify the local switch and test actual call paths before activation. |
| Reporting | [Local-day counts](../internal/operations/daily.go) include empty days and use the same snapshot as the report totals. | Daily counts are calculated at read time. Qualify long-term storage, rollup capacity and late corrections under production load. |
| Quality and Agent | The [synthetic workbench](../deploy/local/Workbench.md) exercises two independent submissions, calibration, dispute handling and acknowledged coaching. Calibration needs current recording access. | The tagged workbench uses synthetic evidence and an isolated single-writer store. Integration into the installed Quality workspace and real recording consent checks remain open. |
| System owner | The [system console](../cmd/platform/operator_services.go) inspects failures, grants or revokes Admin timeline access, and retries a selected failed job with an audit record. | Tenant-wide recovery automation, external worker destinations, full provisioning and recovery drills remain open. |

See [local verification and installed observations](evidence/core-services-2026-12-25/verification.md).
