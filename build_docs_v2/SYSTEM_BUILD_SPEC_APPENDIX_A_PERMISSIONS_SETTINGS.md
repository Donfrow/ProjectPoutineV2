# Build Specification — Appendix A: Permissions, settings, feature switches and channels

Complete catalogues. Requirement IDs extend spec §6.3, §12.4, §12.5 and §11.1. Keys in `code style` are the suggested system values; the **on-screen name** is what administrators see (never the key). Defaults and bounds are starting values (INV-17).

## A.1 Permission catalogue

**PCT-1** The catalogue is defined once. Master Admin holds every key by code expansion (PERM-3). **PCT-2** A key marked *taggable* can be limited over tags (PERM-5); *self-service* keys are checked by the owning handler against the caller's own grants (they are deliberately **not** in the rule table because a rule cannot say "own entries only"). **PCT-3** None of the keys below is granted to anyone by migration except where noted; a default group's grants remain configurable.

### A.1.1 Workspace access

| On screen | Key |
|---|---|
| Agent Workspace / Supervisor Workspace / Reporting Workspace / Admin Workspace / Quality Management Workspace | `workspace.agent` / `workspace.supervisor` / `workspace.reporting` / `workspace.admin` / `workspace.quality` |

The sign-in role of a workspace token is its application (`agent`, `supervisor`, `reporting`, `admin`, `quality`); each maps to exactly one key.

### A.1.2 Single permissions (grouped by the heading they appear under)

| Heading | On screen | Key | Notes |
|---|---|---|---|
| Voice | Can use Hold | `call.hold` | |
| Voice | Can Use Secure Pause | `call.secure_pause` | One of three gates (REC-5) |
| Transfers | Can Warm Transfer Queue / Can Cold Transfer Queue | `call.transfer.queue.warm` / `call.transfer.queue.cold` | |
| Callbacks | Can Choose the Call Later Time | `call.callback.choose_call_later_time` | Gate 1 of 2 with the *Agents may choose the Call Later time* setting |
| Callbacks | Can Type a Free-form Call Later Reason | `call.callback.defer_free_text_reason` | |
| Callbacks | Can Add a Callback Note | `call.callback.add_note` | |
| Chats | Can Change My Chat Display Name | `chat.change_display_name` | Self-service |
| Texts | Can Send a New Text | `sms.send_new` | Starts a conversation: off by default |
| Contacts | Can Manage My Contacts | `contacts.manage_own` | Self-service |
| Buttons | Can Use Custom Buttons | `agent.buttons.use` | **Taggable** over button tags |
| Custom Information | Can Change Custom Information | `interaction.custom_information.edit` | |
| Interaction Log | Can View Interaction Logs | `interaction_log.view` | Standalone (not an admin resource) |
| Layout | Can Change My Layout / Can Resize My Layout | `layout.customize` / `layout.resize` | Self-service; off by default |
| Layout | Can Export Layouts / Can Import Layouts | `layout.export` / `layout.import` | Required **in addition** to the right to see/make layouts |
| Layout | Allow Forced Reload | `layout.force_reload` | Required **in addition** to the right to give layouts |
| Admin | Users: Reset Password | `admin.users.reset_password` | Split from users-edit (riskiest action) |
| Admin | Tags: Remove Tags From Items | `admin.tags.remove` | Needed by **everyone** to remove a tag |
| Admin | Tag Access Only | `admin.tag_access_only` | A **restriction**, not a power |
| Admin | Can Delete Queues and Agents That Have Open Evaluations | `admin.open_evaluations.force_delete` | The one deliberate fence override (REF-6) |
| Supervisor: visibility and changes | See Queues / See Users | `supervisor.queues.view` / `supervisor.users.view` | **Taggable** (queue tags / user tags); a one-time migration may have granted both to existing supervisors |
| Supervisor: visibility and changes | Change Attributes On Users | `supervisor.users.edit_attributes` | **Taggable** over user tags; with *Assign Attributes* both required |
| Supervisor: visibility and changes | Assign Attributes | `supervisor.attributes.assign` | **Taggable** over attribute tags |
| Supervisor: login messages | Login Message / Login Message Tags / Login Message Expires At | `supervisor.login_message` / `supervisor.login_message_tags` / `supervisor.login_message_expiry` | Independent; none implies another |
| Supervisor: layouts | Assign Layouts | `supervisor.layouts.assign` | |
| Supervisor: layouts | Can Manage Contact Directories | `supervisor.contact_directories` | |
| Supervisor: call monitoring | Can Listen In on Calls / Can Coach Agents on Calls / Can Barge Into Calls | `supervisor.calls.monitor` / `supervisor.calls.coach` / `supervisor.calls.barge` | Coach and barge require monitor; not granted by migration |
| Supervisor: chat and message monitoring | Can Monitor Chats and Messages | `supervisor.interactions.monitor` | Read-only |
| Supervisor: phone | Can Use the Supervisor Phone | `supervisor.phone.use` | |
| Quality: scorecards | Can See Scorecards / Can Score With Scorecards / Can Create and Change Scorecards / Can Delete Scorecards | `quality.scorecards.view` / `quality.scorecards.use` / `quality.scorecards.edit` / `quality.scorecards.delete` | **Taggable** over scorecard tags; use, edit, delete imply view on the same tags |
| Quality: scope | Can Review Interactions in Queues / Can Review Interactions Handled by Users | `quality.queues.view` / `quality.users.view` | **Taggable** (queue / user tags); either reaches an interaction |
| Quality: content | Can Listen to Recordings / Can Read Conversations | `quality.recordings.listen` / `quality.transcripts.view` | Not taggable |
| Quality: evaluations | Can See Evaluations / Can Score Interactions / Can Change and Reopen Own Evaluations / Can Change and Reopen Anyone's Evaluations / Can Delete Evaluations | `quality.evaluations.view` / `quality.evaluations.score` / `quality.evaluations.edit_own` / `quality.evaluations.edit_any` / `quality.evaluations.delete` | Visibility follows current review scope |
| Quality: reports | Can See Quality Reports / …by Evaluator / Can Download Quality Reports | `quality.reports.view` / `quality.reports.view_evaluators` / `quality.reports.export` | Export needs view too |
| Quality: assignments | Can Assign and Sample Interactions for Scoring | `quality.assignments.manage` | |
| Quality: feedback | Can Share Evaluations With the Agent / Can Resolve Evaluation Disputes | `quality.evaluations.share` / `quality.disputes.resolve` | |
| Quality: coaching | Can Create and Manage Coaching Follow-ups | `quality.coaching.manage` | |
| My Quality (agents) | Can See My Quality Evaluations / Can Dispute My Quality Evaluations / Can See My Coaching Follow-ups / Can Acknowledge and Finish My Coaching Follow-ups | `quality.my_evaluations.view` / `quality.my_evaluations.dispute` / `quality.my_coaching.view` / `quality.my_coaching.update` | Own evaluations only |

### A.1.3 Admin resources (View / Edit / Delete)

Each resource has three keys `admin.<resource>.view|edit|delete`. **Edit and Delete imply View** (the selector enforces it; the backend also requires it). *Edit* = create + update + the resource's other mutating actions; *Delete* = removal. A mutating RPC with no rule is a security hole (PERM-9).

| On screen row | `<resource>` | Covers | Taggable |
|---|---|---|:-:|
| Users | `users` | Users | ● |
| Permissions | `permissions` | Permission Groups | |
| Queues | `queues` | Queues | ● |
| Statuses | `statuses` | Statuses | ● |
| Attributes | `attributes` | Attributes | ● |
| Dispositions | `dispositions` | Dispositions (and groups: global-only) | ● |
| Task Types | `task_types` | Task Types | ● |
| Campaigns | `campaigns` | Campaigns | ● |
| Routing | `routing` | Resources, routing rules | ● |
| Dial Plans | `dial_plans` | Dial Plans | ● |
| Messaging Configs | `messaging_configs` | SMS numbers, WhatsApp connections, Custom API connections | ● |
| Chat Widgets | `chat_widgets` | Chat Widgets | ● |
| Email Configs | `email_configs` | Email Configurations | ● |
| Prompts | `prompts` | Prompts and System Prompts | ● |
| Workflows | `workflows` | Workflows | ● |
| Workflow Variables | `workflow_variables` | Variables | ● |
| Schedules | `schedules` | All six Schedules kinds | ● |
| Defer Reasons / Defer Lists | `defer_reasons` / `defer_lists` | Callback Defer Reasons / Lists | ● |
| System Defaults | `settings` | System Defaults (Delete = reset to default); Post Interaction; Disposition defaults | |
| Tags | `tags` | The tag registry | |
| Authorization Profiles | `authorization_profiles` | Authorization Profiles | ● |
| Files | `files` | File Library | ● |
| Secure Destinations | `secure_destinations` | Secure Destinations | |
| Login Messages | `login_messages` | Messages, Login Message Tags, who holds each tag (a supervisor reaches the same RPCs through the supervisor keys) | |
| Layouts | `layouts` | Layout library, company default, assignments, reset (Edit covers assigning) | |
| Custom Information | `custom_information` | Custom Information sets (and the campaign's choice, which also needs Campaigns Edit) | |
| Data Tables | `data_tables` | Table **structure** | ● |
| Data Table Rows | `data_rows` | Row data; also grantable over **Data Access Rules** | ● |
| Data Access Rules | `data_access_rules` | Defining rules (granting is permission-editor work) | |
| Agent Buttons / Agent Banners / Connectors | `agent_buttons` / `agent_banners` / `connectors` | Buttons / Banners / Connectors | ● |
| Shared Contacts and Contact Directories | `contacts` | Company address book and contact directories | |

**PCT-4** Aside from the keys above no wildcard exists. The *terminology map* (an on-screen name for every key and every setting) and its guard tests are part of the build (spec §12.6).

## A.2 Settings catalogue (default + override)

Each setting is defined once (key, type, label, description, bounds, fallback, group, whether it has an override). Tenant default = `system_default_<key>`; override = `system_override_<key>` (workflow) and a per-campaign value. Precedence: workflow override → campaign override → (queue where the setting has a queue layer) → tenant default → built-in fallback. On/off values display lower case.

| Key | On screen (group) | Type and bounds | Built-in | Override | Notes |
|---|---|---|---|:-:|---|
| `qcb_agent_custom_time_enabled` | Agents may choose the Call Later time (Queue Callback) | on/off | on | ● | With the *Can Choose the Call Later Time* permission (both required) |
| `qcb_alert_position` | Callback alert position (Queue Callback) | 1–10,000 | 3 | ● | A workflow can lower, never raise (CBK-11) |
| `qcb_deferral_minutes` | Call Later time, minutes (Queue Callback) | 1–10,080 | 30 | ● | |
| `qcb_ewt_alert_minutes` | Callback alert wait, minutes (Queue Callback) | 1–1,440 | 15 | ● | |
| `qcb_max_attempts` | Maximum callback attempts (Queue Callback) | 1–10 | 3 | ● | |
| `disposition_timer` | Disposition timer, seconds (Disposition) | 0–86,400 (0 = no timer) | 0 | ● | The queue's own per-channel wrap-up time sits between campaign and tenant default (DSP-5) |
| `call_recording_enabled` | Record calls (Call Recording) | on/off | off | ● | The queue also has its own value (REC-1) |
| `secure_pause_enabled` | Agents may use Secure Pause (Call Recording) | on/off | on | ● | |
| `secure_pause_seconds` | Secure Pause time, seconds (Call Recording) | 5–1,800 | 60 | ● | |
| `time_zone` | Time zone (Time) | an IANA zone from the supported list | UTC | ● | The business zone; used when a date-time has no zone of its own |
| `allow_multi_workspace_sign_in` | Allow signing into several workspaces at once (Sign-in) | on/off | on | tenant-only | SES-1 |
| `max_idle_minutes` | Maximum idle time, minutes (Sign-in) | 0–1,440 (0 = no limit) | 0 | tenant-only | A Permission Group can carry its own (SES-5) |
| `allow_call_waiting` | Agents can take a queue call while on a call (Voice) | on/off | off | tenant-only | Call waiting (PHN-6) |
| `chat_display_name_format` | Chat display name format (Chat) | `first_last`, `first_last_initial`, `first_initial_last` | first name + last initial | tenant-only | CDN-2 (a choice setting; value labels Title Case by exception) |

**SET-1** A setting's *group* names its Settings-page area; the Settings page supports a find-any-default search box (also on every System Defaults page). The search covers tenant-editable System Defaults sections across Settings, System Prompts, Post Interaction, Disposition, and Default Layouts. Index only accessible sources, group matching results, provide keyboard selection, and navigate to and focus the relevant section. A source failure leaves other authorized results usable. Fetch bounded catalogue/default summaries and avoid loading all assignments to render a company default name. **SET-2** Settings read with `ResolveSettings` degrade to the fallback on read failure (INV-12) and log the layer that won. **SET-3** The queue-position and estimated-wait parameters, the callback sweep interval, the schedule cache and similar are **environment tunables**, not tenant settings (a stated limit; decide per-tenant control).

## A.3 Tenant feature switches

| ID | On screen | Description | Pre-ticked on create |
|---|---|---|:-:|
| `quality_management` | Quality Management | Lets the tenant's quality reviewers score interactions, build scorecards and run quality reports | ● |

## A.4 Channel entitlements

| ID | On screen | Default | Supported |
|---|---|:-:|:-:|
| `voice` | Voice | on | ● |
| `chat` | Web Chat | on | ● |
| `sms` | SMS | on | ● |
| `email` | Email | on | ● |
| `whatsapp` | WhatsApp | **off** | ● |
| `telegram` | Telegram | off | identifier reserved |
| `x_dm` | X (Twitter) Direct Messages | off | identifier reserved |
| `custom` | Custom Channels | on | ● |

**CHN-1** A tenant's override per family is `inherit | enabled | disabled` (sparse; effective = override if set else default) with a revision for compare-and-swap. **CHN-2** A **family** maps task-type ids to an entitlement: a native id maps to itself and **any other task-type id maps to `custom`**; the actual task type remains the routing/capacity/history identity. **CHN-3** Native ids `voice`, `chat`, `sms`, `email`, `custom` pre-date adoption and are not "reserved"; `whatsapp`, `telegram`, `x_dm` are reserved native ids that MUST be inventoried before the gates are adopted (DCH-13). **CHN-4** The family list is code; the operator UI renders itself from the catalogue.
