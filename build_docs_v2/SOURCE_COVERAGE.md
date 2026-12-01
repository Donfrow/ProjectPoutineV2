# Source coverage for the rebuild documentation

Source baseline `e02ca2d1`. This is an evidence index for the [build specification](SYSTEM_BUILD_SPEC.md), [functional audit](AUDIT_REPORT.md#9-functional-implementation-review), and [architecture assessment](ARCHITECTURE_ASSESSMENT.md). Canonical behavior is specified once in the build spec or the cited appendix. Paths and method counts below describe the source version, so a new implementation can use its own names.

## Contract inventory

The inventory enumerated **50 proto files, 48 service declarations, 557 declared RPCs, and 478 HTTP-annotated RPCs**. It checked registration in the 16 Go service entrypoints and mounting in API Gateway. A method with multiple HTTP bindings counts once. The shared channel-usage contract counts once and is served by two owners. An empty Presence declaration counts as a service block with no RPCs. A mounted annotation describes transport only. It does not imply public access, permission to invoke a method, or feature parity. Source behavior and rebuild-only controls are distinguished in the audit.

| Contract | Registered owner | RPCs | HTTP-annotated RPCs | Capability in the rebuild spec |
|---|---|---:|---:|---|
| [ChannelUsageService](../proto/channels/v1/channel_usage.proto) | task-router, workflow-ivr | 1 | — | Channel-family usage and retirement fences (A.4, SEC-2) |
| [ChatService](../proto/digital-channels-gateway/v1/chat.proto) | digital-channels-gateway | 3 | 3 mounted | Agent chat read/send/typing, session/workflow handoff (E.8 DCH-2–7) |
| [DigitalConversationService](../proto/digital-channels-gateway/v1/conversation.proto) | digital-channels-gateway | 3 | 2 mounted | WhatsApp/Custom API read/send, internal connection usage (E.8 DCH-7/11/12) |
| [EmailService](../proto/digital-channels-gateway/v1/email.proto) | digital-channels-gateway | 5 | 4 mounted | Mailbox diagnostics, thread, reply, continuity facts (E.7 CFG-3, E.8 DCH-9/10) |
| [InteractionMonitorService](../proto/digital-channels-gateway/v1/interaction_monitor.proto) | digital-channels-gateway | 4 | 4 mounted | Scoped read-only text monitors and renew/end/list (H.2 MON-15) |
| [OutboundMessagingService](../proto/digital-channels-gateway/v1/messaging.proto) | digital-channels-gateway | 6 | 4 mounted | SMS reply/compose/list, internal facts and transcript re-projection (E.8 DCH-7/8) |
| [HistoricalReportingService](../proto/historical-reporting/v1/historical_reporting.proto) | historical-reporting | 9 | 9 mounted | Leg facts, all-interaction records, reported variables, transcripts, aggregates (G.3, H.4 HRP) |
| [InteractionLogService](../proto/interaction-log/v1/interaction_log.proto) | interaction-log | 2 | 2 mounted | Linked narrative and restricted interaction inventory (H.4 ILG) |
| [FileLibraryService](../proto/media-library/v1/file_library.proto) | media-library | 10 | 9 mounted | File lifecycle, author picker, limits and internal body read (G.4 WEB-13) |
| [MediaLibraryService](../proto/media-library/v1/media_library.proto) | media-library | 15 | 12 mounted | Prompt assets, TTS, system overrides, private recording storage/list (G.7 REC, H.5 MLB) |
| [PresenceService](../proto/presence/v1/presence.proto) | None | 0 | — | Empty proto declaration. Actual transport is WebSocket (H.5 GWY-2, D.3) |
| [QualityAssignmentService](../proto/quality-management/v1/assignment.proto) | quality-management | 5 | 5 mounted | Assignable users, assignment state, cancellation, manager-triggered sampling (H.3 QMG-8/9) |
| [QualityCoachingService](../proto/quality-management/v1/coaching.proto) | quality-management | 7 | 7 mounted | Follow-up administration and own acknowledgement/completion (H.3 QMG-12) |
| [QualityEvaluationService](../proto/quality-management/v1/evaluation.proto) | quality-management | 7 | 7 mounted | Pinned evaluation, draft, submit, reopen, delete and scoped listing (H.3 QMG-3/4/6) |
| [QualityWorkService](../proto/quality-management/v1/evaluation.proto) | quality-management | 2 | — | Internal usage and authorized open-work discard (H.3 QMG-13, REF-6) |
| [QualityFeedbackService](../proto/quality-management/v1/feedback.proto) | quality-management | 8 | 8 mounted | Share/unshare, own evaluation, dispute, resolution and withdrawal (H.3 QMG-10/11) |
| [QualityReportService](../proto/quality-management/v1/report.proto) | quality-management | 2 | 2 mounted | Scoped aggregates and CSV export (H.3 QMG-7) |
| [QualityReviewService](../proto/quality-management/v1/review.proto) | quality-management | 4 | 4 mounted | Scoped interaction search/detail, transcripts and recording reads (H.3 QMG-5) |
| [QualityScorecardService](../proto/quality-management/v1/scorecard.proto) | quality-management | 8 | 8 mounted | Scorecard lifecycle, versioning, visibility and item tags (H.3 QMG-2/3) |
| [QueuePositionService](../proto/queue-position/v1/queue_position.proto) | queue-position | 2 | — | Workload-only known-task and real/hypothetical queries (F.5 QPW-4/7) |
| [ScheduleService](../proto/schedule/v1/schedule.proto) | schedule | 43 | 42 mounted | Simple/profile and reference CRUD/retag, overrides, previews and conflict detection (F.4 SCH) |
| [SignalWireService](../proto/signalwire/v1/signalwire.proto) | signalwire | 4 | 4 mounted | Optional hosted subscriber token and protected provisioning (I.6 HVP) |
| [TaskInitiatorService](../proto/task-initiator/v1/task_initiator.proto) | task-initiator | 3 | 3 mounted | Durable receipt, route decision, scoped audit detail/list (Spec §7, H.5 INT-8–11) |
| [CustomInfoService](../proto/task-router/v1/custom_info.proto) | task-router | 4 | 2 mounted | Protected workflow values and editable agent custom information (G.3 CI) |
| [CustomerAgentService](../proto/task-router/v1/customer_agent.proto) | task-router | 1 | — | Internal resolved last-agent history (F.2 ACD-17–20) |
| [TaskRouterService](../proto/task-router/v1/task_router.proto) | task-router | 55 | 38 mounted | Agent/capacity, task and offer lifecycles, transfer, deferral, runtime configuration, scoped supervisor views (Spec §8, F, G.1, H.2) |
| [TaskRouterAdminService](../proto/task-router/v1/task_router_admin.proto) | task-router | 57 | 57 mounted | Tag-scoped queue and registry changes, type/disposition/defer associations and queue override configuration (Spec §8/12, A, F and G.1) |
| [AuthorizationProfileService](../proto/tenant-identity/v1/authorization_profile.proto) | tenant-identity | 8 | 7 mounted | Encrypted profile CRUD and internal resolution (E.1 AP, G.4 WEB) |
| [CampaignService](../proto/tenant-identity/v1/campaign.proto) | tenant-identity | 18 | 15 mounted | Campaign CRUD, task-type Workflow assignment, overrides, post-interaction, buttons, Custom Information and usage (Spec §7, D.5, F.1, G.1/3/5) |
| [TenantChannelService](../proto/tenant-identity/v1/channel.proto) | tenant-identity | 2 | 1 mounted | Entitlements and usage fences (A.4, E.8 DCH-13) |
| [ChatWidgetService](../proto/tenant-identity/v1/chat_widget.proto) | tenant-identity | 7 | 6 mounted | Widget settings, origins, questions and private resolution (E.5, E.7 CFG-4) |
| [ContactService](../proto/tenant-identity/v1/contact.proto) | tenant-identity | 17 | 17 mounted | Personal/shared/directory contacts and self-source resolution (G.6 CON) |
| [DialPlanService](../proto/tenant-identity/v1/dial_plans.proto) | tenant-identity | 11 | 11 mounted | Dial rules, group/user assignment and self/admin checks (E.7 DPL) |
| [EmailConfigService](../proto/tenant-identity/v1/email_config.proto) | tenant-identity | 7 | 6 mounted | Mail configuration, tag scope and private poller lookup (E.7 CFG-3, E.8 DCH-9/10) |
| [LayoutService](../proto/tenant-identity/v1/layout.proto) | tenant-identity | 25 | 24 mounted | Personal and assigned layouts, defaults, migration/import/export, share, placement and bulk reset (H.1 LAY) |
| [LoginMessageService](../proto/tenant-identity/v1/login_message.proto) | tenant-identity | 13 | 13 mounted | Messages, tags, visibility, history and self dismiss (E.2 LM) |
| [MessagingConfigService](../proto/tenant-identity/v1/messaging_config.proto) | tenant-identity | 8 | 6 mounted | SMS/WhatsApp/Custom API settings and private credential resolution (E.7 CFG-2, E.8) |
| [PermissionService](../proto/tenant-identity/v1/permissions.proto) | tenant-identity | 11 | 9 mounted | Catalog, groups, effective grants, idle policy and internal verification (Spec §6, A.1, E.6) |
| [RoutingConfigService](../proto/tenant-identity/v1/routing_config.proto) | tenant-identity | 7 | 7 mounted | Route CRUD, tags and exact transition resolution (Spec §7, E.7 CFG-1/7) |
| [SettingsService](../proto/tenant-identity/v1/settings.proto) | tenant-identity | 8 | 7 mounted | Catalogued settings, defaults and internal resolution (A.2, F.1, G.1) |
| [TagService](../proto/tenant-identity/v1/tags.proto) | tenant-identity | 4 | 4 mounted | Tenant tag registry and visibility invalidation (Spec §6.3/12.3, A.1) |
| [TenantFeatureService](../proto/tenant-identity/v1/tenant_features.proto) | tenant-identity | 3 | 1 mounted | Platform feature switches and catalog (A.3, E.4) |
| [TenantService](../proto/tenant-identity/v1/tenant_identity.proto) | tenant-identity | 10 | 10 mounted | Provisioning, lookup, deactivate/reactivate/delete and limits (Spec §6, B, I.3) |
| [IdentityService](../proto/tenant-identity/v1/tenant_identity.proto) | tenant-identity | 24 | 18 mounted | Login/switch/revocation, user lifecycle, profile/queues, signing and service identity (Spec §6, E.2/3/6) |
| [WorkflowReferenceService](../proto/tenant-identity/v1/workflow_references.proto) | tenant-identity | 3 | — | Internal usage and mutation fences (Spec §12.3 REF) |
| [VoiceMediaGatewayService](../proto/voice-media-gateway/v1/voice_media_gateway.proto) | voice-media-gateway | 23 | 13 mounted | Manual call, leases, media/workflow commands, recording/voicemail and monitoring (Spec §11.3, E.7, G.7, H.2) |
| [AgentButtonService](../proto/workflow-ivr/v1/agent_button.proto) | workflow-ivr | 23 | 21 mounted | Button/banner/connector CRUD, self placement/press and reference checks (G.5 BTN, H.1) |
| [WorkflowIvrService](../proto/workflow-ivr/v1/workflow_ivr.proto) | workflow-ivr | 55 | 46 mounted | Flows, variables, post-interaction, author testing, data tables, access rules and usage checks (Spec §10/12, C, G) |

## Entrypoints outside the proto inventory

| Surface | Authority and handoff | Requirements and evidence |
|---|---|---|
| Gateway ticket, verification-key and Presence WebSocket routes | Gateway verifies user and ticket context. Presence opens agent/supervisor views, scoped snapshots and revisioned notifications. Routing state and offers remain with Router. | SEC-14/29, ACD-9/26, H.5 GWY. [Gateway mounts](../services/api-gateway/internal/httpapi/httpapi.go), [Presence socket](../services/agent-presence/internal/wsserver/wsserver.go), [scope invalidations](../pkg/visibility/visibility.go) |
| Quality streaming session and audio routes | Gateway issues and revokes a short-lived recording-specific browser session. Quality checks feature, relation and evidence permission. Media owns content and bounded reads. | QMG-5, REC-4, SEC-17/29. [Streaming handler](../services/api-gateway/internal/httpapi/quality_stream.go), [Quality reader](../services/quality-management/internal/grpcapi/review.go), [player](../quality-workspace/src/components/review/RecordingPanel.tsx) |
| Public digital HTTP, widget and chat WebSocket | Digital owns widget script/config/upgrade, chat delivery, SMS callback, WhatsApp verification and delivery, and Custom API delivery. Confirm provider/account or widget/session proof before accepting data. TaskInitiator admits work and workflow/router perform dispatch. | E.8 DCH-1–14. The generic legacy chat hook needs a verified connector contract before exposure. [Digital ingress mounts](../services/digital-channels-gateway/cmd/main.go), [widget transport](../services/digital-channels-gateway/internal/chatapi/chatapi.go) |
| Voice provider, SIP and secure media edges | Voice owns the selected provider connection and fenced call effects. Switch directory service issues endpoint authority on a separate private transport. Media Library serves reusable prompts privately. | Spec §11.3, H.5 OPC-5/MLB-7, G.7 PDT, I.6 HVP. [Voice startup](../services/voice-media-gateway/cmd/main.go), [operator directory](../sysadmin_workspace/backend/routes/clients.js), [prompt origin](../services/media-library/internal/httpapi/httpapi.go), [switch configuration](../local-freeswitch/docker-compose.yml) |
| Operator REST, streamed diagnostics and reconciliation | The operator console groups tenant provisioning, channels, features and limits, SIP clients, trunks, DIDs, routes, extensions, SMS, calls, providers, TTS and dead letters. Identity owns tenant lifecycle and limits. CURD owns desired switch configuration and apply/readback. Exclude raw telephony passthrough and legacy global routes from the rebuild’s exposed interface. | H.5 OPC, I.1 TOP, I.6 HVP. [Operator mounts](../sysadmin_workspace/backend/index.js), [operator route tree](../sysadmin_workspace/src/App.tsx), [configuration sync](../local-freeswitch/configmap-sync/index.js) |
| Internal subscribers, workers and reconciliation | Inventory applies to source through effect and owner: receipt outbox → router/workflow; router lifecycle → voice, digital, projections and wrap-up worker; media events → parked workflow; live/revision signals → Presence; tenant deletion → data owners; schedule changes → evaluator cache. | D.1–4 and I.2–5. [Event flow](../ARCHITECTURE_FLOW.md), [background job intake](../services/background-worker-pool/internal/wrapupsync/consumer.go), [tenant purge library](../pkg/tenantpurge), [intake outbox](../services/task-initiator/internal/pgstore/outbox.go) |
| Deployment, storage and recoverability | Compare manifest targets separately and check configured dependencies against topology. Postgres and media are authoritative for configured data classes, while routing hot state, timers, stream offsets and live call ownership have separate recovery rules. | Spec §4/16 and Appendix I. [Deployment targets](../DEPLOY_TARGETS.md), [data manifests](../deploy/k8s/infra/data-services.yaml), [JetStream](../deploy/k8s/infra/nats.yaml), [routing recovery](../services/task-router/internal/redisdomain/restore.go) |

## Workspace route trees

| Workspace | User journeys traced against requirements | Source |
|---|---|---|
| Tenant Portal | Tenant discovery, eligible tiles, handoff and sign-out (TEN-1, E.6) | [Routes](../tenant-portal/src/App.tsx) |
| Agent | Home, offers and interaction controls, softphone, history, new SMS, own Quality, contacts, custom pages, sound/debug and chat settings (Spec §13, D.6–8, E.8, H.1–4) | [Routes](../agent-workspace/src/App.tsx) |
| Supervisor | Live home, users, queues, interaction log, layouts/share, directories, login messages, custom pages, phone and monitoring (ACD-26, D.6–7, H.1–4) | [Routes](../supervisor-workspace/src/App.tsx) |
| Admin | Access, routing and resource management, channels, registries, workflows, schedules, content/data, defaults and detail editors. Direct route and backend authorization remain separate checks (D.5, A.1, E–H). | [Routes](../admin-workspace/src/App.tsx), [page permissions](../admin-workspace/src/services/pageAccess.ts) |
| Reporting | Queue and agent stats, leg-oriented interactions and all-interaction search with detail and reported values (H.4 HRP) | [Routes](../reporting-workspace/src/App.tsx) |
| Quality | Scoped search/review, scorecard editors, evaluations and recording playback, assignments, disputes, coaching, reports (H.3 QMG) | [Routes](../quality-workspace/src/App.tsx) |
| Operator | Tenant lifecycle and wizard, connectors and telephony provisioning, active call tools and events, TTS and replay (H.5 OPC) | [Routes](../sysadmin_workspace/src/App.tsx) |

## Review depth and maintenance

- Check source declarations, owner registration, gateway mount, screen routing and relevant hand-mounted transports. For each capability family, follow the owning implementation, authorization or configuration seam, and externally visible lifecycle. Inspect stores, migrations, scripts and tests where they decide behavior or recovery.
- Track compatibility-only paths, placeholders, reserved future channels, and legacy workspaces as exclusions. The docs preserve current supported features while applying separately stated rebuild safeguards. Exact payload fields, migrations and embedded implementation helpers require individual review when recreating a compatible wire or storage format.
- Revalidate the index whenever service declarations, mounts, role policies, event ownership or supported flows change. Count RPC declarations and annotations from the source proto files, then compare service registration and Gateway mounts and review hand-mounted routes separately. Update the canonical requirement and its acceptance test where user-visible, security, lifecycle or recovery behavior changes.
- This pass establishes source and documentation coverage at the capability-family level. Live provider behavior, production traffic, failover and disaster recovery still require the acceptance exercises. Prior test results and their limits are in the audit.
