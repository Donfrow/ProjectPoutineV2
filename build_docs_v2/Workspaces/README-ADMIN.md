# Admin Workspace

This README records V1 behavior. For current V2 availability and the intended workspace layout, see the [V2 handoff](../V2_HANDOFF.md#implemented-and-verified) and [workspace plan](../V2_IMPLEMENTATION_PLAN.md#workspace-experience).

**2026-11-19 local header update:** The signed-in company name now appears in the header instead of its tenant UUID, resolved through the existing tenant registry route. The lookup falls back to **Company** if unavailable. The local image and same-origin registry path are verified; signed-in browser rendering remains open. [Evidence](../DEPLOY_UI_2026-11-19.md).

**2026-11-06 Custom API (source only):** named digital channels now support authenticated JSON webhook intake and guarded HTTPS JSON replies, tagged Admin setup and generic Agent threads. Enqueue hides unconfigured API task types; channel IDs keep last-agent history separate. The existing Custom Channels entitlement and thirteen custom_api.* CURD limits apply. No deployment or real-provider verification. See the repository guide `agent_docs/ARCHITECTURE_CUSTOM_API.md` for the protocol and migration/adoption requirements.

**2026-11-06 WhatsApp (source only):** the WhatsApp page uses existing Messaging Configurations permissions/tag scope for Meta connection metadata, immutable phone/business IDs, explicit API version, write-only encrypted credentials and the one-time callback verify token. Enqueue continues hiding unsupported, disabled or unconfigured channels. See [WhatsApp setup](../agent_docs/ARCHITECTURE_WHATSAPP.md).

**2026-11-06 channel enablement (source only; not deployed):** CURD tenant channel controls and tenant-filtered Enqueue choices are described in [ARCHITECTURE_CHANNELS](../agent_docs/ARCHITECTURE_CHANNELS.md). Unconfigured channels are hidden from Enqueue.

**2026-11-05 direct Sign out transfers deployed locally:** while arranging, use Move on the placed Sign out section to transfer it to Home screen, Top bar, Side menu or Additional bar in one draft change, then Save layout. Required visibility is retained. 111 layout checks, frontend builds/lint and public image/file verification pass with existing warnings; authenticated browser saving remains unverified. [Evidence](../FIX_SIGN_OUT_TRANSFER_2026-11-05.md).

**2026-11-03 Pages, wording and usage (deployed locally):** the layout designer has a tab per screen (**Home screen** and each page) with **New page** and the section palette; the **Layouts** page columns are **Made by**, **Given to**, **Pages**, and **Who was given a layout** has **Given on**; the usage report lists each template's people with who gave it and when, and what each person is using with **Given by** / **Given on**. Every heading and column has a tooltip (`helpText.ts` `Layouts.*`). New permission **Can Resize My Layout** (`layout.resize`). Design `agent_docs/ARCHITECTURE_LAYOUTS.md` sections 15 to 17.

**2026-11-03 (Layouts: Supervisor Workspace):** Access > Layouts has a **Workspace** switch, **Agent Workspace** / **Supervisor Workspace**. Each workspace has its own library, company default, assignments and usage report (every call in `services/layoutApi.ts` takes the workspace, default agent). The Supervisor Workspace has no supervisor level: only administrators arrange it for others. Its designer offers Users, Queues, Interaction Log and Dark mode and requires none of them. **Reset to default layout** on a user clears both workspaces. The templates meter counts both workspaces together. Design: `agent_docs/ARCHITECTURE_LAYOUTS.md` section 12.

**2026-11-03 template limit and usage (deployed locally):** the Layouts page shows **N of M templates used** (M is set only by a system administrator in CURD), disables **New layout** / **Import** at the limit, and has a **Usage** section: who made the templates, who each was given to (copies of deleted templates included) and which layout each person is using right now; find box with `*` wildcard.

**2026-11-03 layout copies and files (deployed locally):** a layout given to people is a COPY tied to each person with its source marked, so deleting the layout, or deactivating or deleting the supervisor who gave it, changes nobody's screen (only the company default is a live reference, and only it blocks a delete); **People given it** counts them, a supervisor assignment whose supervisor no longer manages the person shows **no longer managed**, and the editor has **Also update the N people who were given this layout**. **Export** / **Import** (Can Export Layouts / Can Import Layouts): an **Import** button beside **New layout**, an **Export** icon per layout and both in the editor; an imported file is cleaned by the server and every change is listed before you **Create layout** or **Save changes**.

**2026-11-03 Layouts (deployed locally):** Access > **Layouts** (`pages/LayoutsPage.tsx`, designer `components/layouts/LayoutDesigner.tsx`) manages the named Agent Workspace layouts: create and arrange one in a drag-and-drop designer (Save / Cancel in a bar fixed to the bottom of the window), set the **company default layout** (optionally locked), **give a layout to people** (optionally locked), and see who has which. The Users page gained **Reset to default layout** per person (clears their own layout and anything given to them personally). Gated by `admin.layouts.view|edit|delete`; the server refuses deleting a layout that is in use and says where. See [`agent_docs/ARCHITECTURE_LAYOUTS.md`](../agent_docs/ARCHITECTURE_LAYOUTS.md).

**2026-11-03 further configuration review deployed locally:** 64 confirmed findings now have fixes. The ten new fixes cover reference-expression reads, readable/atomic structured lookup outputs, trustworthy queue counts, private type diagnostics, early name validation, UUID normalization, bounded catalog names, canonical/legacy bindings, no-op catalog writes and finite attribute-number JSON. Earlier missing-variable protection also now tracks legacy untyped-row presence. Workflow/IVR runs `ccaas/workflow-ivr:local-20261103135250086-e73a1172`; Admin Workspace is unchanged from the verified 54-fix rollout. Final affected suites: 1,333 test/subtest passes, zero failures/skipped tests; root build/vet pass. Both local components are Ready with zero restarts, SERVING/HTTP 200. No migration or external contract change; physical cluster, browser actions, real calls, load and failover remain unverified. [Findings](../REVIEW_CONFIGURATION_2026-11-03.md), [deployment](../DEPLOY_CONFIGURATION_2026-11-03.md). Earlier entries below preserve prior checkpoints.

**2026-11-03 configuration review deployed locally:** all 54 confirmed fixes are adopted in Workflow/IVR and Admin Workspace on Docker Desktop. Final Workflow/IVR image `local-20261103125128389-2d94d4af`; Admin Workspace `local-20261103123624654-5e0ec910`. Built/running digests match, both replicas are Ready with zero restarts, gRPC is SERVING and the frontend serves HTTP 200. No new migration or external contract. The physical poutine-poc cluster was not updated; browser actions, real calls, load and failover remain unverified. See [deployment evidence](../DEPLOY_CONFIGURATION_2026-11-03.md) and [54 findings](../REVIEW_CONFIGURATION_2026-11-03.md). Earlier source-only entries below are history.

**Continuation editor behavior (source only):** attribute drafts preserve separator-bearing names through flat JSON, reject duplicate normalized keys and handle own keys such as `__proto__`. CSV templates emit explicit IDs for ambiguous reference names, matching backend import/export. The 363 script tests and build/lint pass; browser rendering/timing and deployed bundles remain unverified.

**2026-11-03 configuration review continuation (source only):** 46 total fixes now include atomic variable/column edits, locked tag rechecks, workflow-scope and external-reference fences for variable renames, bounded workflow configuration, lossless reference CSV/attribute editing, and corrected digit/media/Schedule continuations. No new migration, RPC, REST shape or event. Rebuild Workflow/IVR and Admin Workspace; neither target was updated. See [findings and evidence](../REVIEW_CONFIGURATION_2026-11-03.md).

**2026-11-03 configuration review (source only):** 27 fixes cover same-save and concurrent variable typing/security, transaction-local type checks, private/bounded lookup diagnostics, callback/voicemail/disconnect recovery, exact access-rule editing and Data Table editor inputs/cancellation. No new migration or external contract; rebuild Workflow/IVR and Admin Workspace. Neither deployment target was updated. See [findings and verification](../REVIEW_CONFIGURATION_2026-11-03.md).


**2026-10-31 Data Tables corrections/scaling deployed locally:** Workflow/IVR, API Gateway and Admin Workspace rebuilt with fresh tags and independently matched running digests. Migration 047 is applied; counts/references are consistent. Live API checks passed: three 10,000-row/80,000-reference imports in 1.08-1.18 seconds, 200 x 1,000-value rule scoping, a 9.9 MB paged export and the lookup engine. Five disposable tenants were deleted and checked absent. Native browser file saving, real calls and sustained load/recovery remain unverified. Physical poutine-poc unchanged. See [deployment evidence](../DEPLOY_DATA_TABLES_2026-10-31.md). Earlier source-only notes are implementation history.

**2026-10-31 Data Table export scaling (source only):** exports stream pages to a selected file where the browser supports direct file saving, with disk backpressure and cancellation. Other browsers use a bounded 32 MiB Blob download. Larger fallback downloads are refused with an explanation. Build/lint and six CSV/export tests pass; native browser file-save verification remains outstanding. See [scaling corrections](../REVIEW_DATA_TABLE_SCALING_2026-10-31.md).

**2026-10-23 workflow validation:** Reject negative media timing/minimum digits, invalid DTMF/terminators and Set Variable text exceeding 64 KiB in UTF-8. All 183 editor regression tests pass; build/lint retain existing warnings. See [review](../REVIEW_WORKFLOW_NODES_2026-10-23.md).

**2026-10-22 disposition fixes deployed locally:** all four updated workloads are 1/1 Ready with independently matched digests; backend gRPC health and the two workspace HTTP bundles were verified. See [deployment evidence](../DEPLOY_DISPOSITIONS_2026-10-22.md). Real-call/browser-action/load checks remain outstanding; the Agent build reported a Vite development-dependency advisory. Earlier source-only entries are history.

**2026-10-22 disposition review: source fixes only, not deployed.** Offered-list/deadline/leg and permission guards, workflow list/subflow regressions, atomic admin edits and bounded request/cache behavior are documented in [the review](../REVIEW_DISPOSITIONS_2026-10-22.md).

**2026-10-16 (runtime variable guards deployed locally):** Workflow/IVR and Admin Workspace are Ready with independently matched image digests. Workflow gRPC health is SERVING, Admin HTTP is 200, and recent logs have zero ERROR/panic lines. Both runtime-type and callback-fact review groups are included. No migration or live-call/browser verification. See DEPLOY_VARIABLE_GUARDS_2026-10-16.md; earlier source-only notes are historical.

**2026-10-16 (callback system-fact follow-up, source only):** system.qcb_* facts are now read-only at save/runtime and in editor output validation, including resumed digit collection. Alert runs discard legacy saved facts before adding current observations so unavailable metrics remain unset. Newer than deployed/pushed cfe8943; see REVIEW_READONLY_VARIABLES_2026-10-16.md.

**2026-10-16 (variable fixes deployed locally):** Workflow/IVR and Admin Workspace are 1/1 Ready with independently matched built/running digests. gRPC health is SERVING; Admin HTTP is 200 and recent logs have zero ERROR/panic lines. No migration, live data change or real-call/browser verification. See DEPLOY_VARIABLES_2026-10-16.md. Earlier source-only notes below are historical.

**2026-10-16 (variable usage review, source only):** corrected quoted-operator and strict integer condition parsing in Go and the editor, built-in template recognition before registry discovery, template-based time-zone overrides, time values in Log Entry, and ANI template editor validation. See REVIEW_VARIABLES_2026-10-16.md for regressions and verification. No schema, contract or setting-definition change; not deployed.

**Dial Plans in permissions (deployed locally 2026-10-04):** Permission Group cards show assigned plans. Group and user forms have a Dial Plans section listing existing plan names and patterns; user forms mark inheritance from selected groups separately from direct assignments. Save persists selections through the existing assignment API. Master Admin plan assignments are editable separately from its automatic permissions. Requires `admin.dial_plans.view` to display and `.edit` to change. Deployed locally as `local-20261004085524` on 2026-10-04, with matching image digest, Ready rollout, and HTTP 200. Authenticated interaction remains unverified.

The Workflows list checks usage before deletion. Regular Delete is available
only when unused. Full delete removes Campaign assignments, Routing rules,
chat-widget idle transfers, and dependent workflows; active runs block it.

## Settings, System Overrides and reserved variables (2026-10-06, source only)

**System Defaults search and Layouts (2026-11-20):** every page under System Defaults starts with a **Find any system default** box that searches all of them (settings, Post Interaction, Disposition, System Prompts, company default layouts) whichever page you are on, then opens the page, scrolls to the item and flashes it. **System Defaults > Layouts** (`/default-layouts`) sets the company default layout of the Agent and Supervisor Workspace with the same box as Access > Layouts. See `agent_docs/ARCHITECTURE_SYSTEMDEFAULTS_SEARCH.md`.

Settings (`/settings`, `admin.settings.view/edit/delete`) lists the tenant defaults (`system_default_*`) of the platform default+override settings and lets you edit/reset them; the list is whatever `GET /v1/settings` returns (the `pkg/settings` catalog), so a new setting appears with no change here. The Campaign modal has an expandable **System Overrides** section listing every reserved `system_override_*` variable with a typed input and a "Not set" state (saved with the modal, replace-whole). In the workflow editor a step's name is an always-editable box at the top of its panel and is shown on the card, **Find a step by name** (above the canvas) jumps to a step, and a selected step can be resized by dragging (saved with the workflow); the Log Entry step has a **Supervisor Viewable** box (supervisors see the line only when it is on). Deleting a variable that is still used opens the **Show Use** pop-up (every use, grouped by workflow, each a link to the workflow editor with the step selected via `?node=`). The Variables page marks those variables "Override" (their value type and an example are in the toggleable **Type** column, `services/variableTypes.ts`) and hides edit/delete; the Set Variable form quick-picks them, and `validateCanvas` checks their type/bounds. **Post Interaction (2026-10-21):** one editor (`components/postInteraction/PostInteractionEditor.tsx`, data layer `services/postInteraction.ts`) sets what runs when an interaction ends - On Far End Disconnect, On Near End Disconnect, On Wrap-Up (wrap-up codes + workflows) and Post Interaction Survey, as rows of a workflow or a workflow-list variable (Add button, reorderable) - in the Queue dialog, the Campaign dialog and **System Defaults > Post Interaction** (`PostInteractionDefaultsPage`, `admin.settings.view/edit`, fixed Save/Cancel bar). The Initiator has **Post Interaction Workflow** / **Post Interaction Survey** check boxes (exclusive with each other, In Queue Treatment and Callback Pre-Notification; gated by workflow type). Replace-whole saves are made only when the draft differs from what is stored. Model: `agent_docs/ARCHITECTURE_POSTINTERACTION.md`.

**When a new default+override setting is added (CLAUDE.md Rule 16), do not edit these pages** — verify the new setting shows up in all three places. Model: `agent_docs/ARCHITECTURE_QCB.md`.

## Dial Plans (2026-10-02 local deployment)

Permissions > Dial Plans manages tenant-scoped patterns and their assignments to permission groups or individual users. A preview checks a selected user's effective plans against the digits exactly as entered. `X` stands for one digit; plans are additive and have no deny rules. This configuration is not yet enforced on the Agent Workspace's direct SIP calls.

## Permissions (2026-10-02)

The sidebar's Permissions section contains Permission Groups. Admins can
create tenant-scoped groups and edit their permission sets. Default Permission
Group has a fixed name and is assigned to every new user, but can be removed
from a user; Master Admin holds every permission, current and future, and cannot be edited
or deleted. The Users form assigns multiple groups and individual permissions;
only a Master Admin can assign Master Admin, and the last one cannot be removed.
The Master Admin group is flagged with a badge on Permission Groups, and the
User edit form has a Master Admin checkbox (disabled for non-Master Admins).
The tenant's bootstrap user receives Master Admin automatically (existing
Full Admin Access members were migrated to it). See
`services/tenant-identity/README.md` for the catalog and `GAPS.md` for the
current backend enforcement boundary.

The group editor and the Users form share a permission selector. Admin
resources with View/Edit/Delete grants occupy one row with three action
columns (currently **Permissions**); Voice contains **Can use Hold**, and
Transfers contains the warm/cold queue grants. Search filters by the
displayed permission name, case-insensitively; `*` matches any sequence of
characters, for example `*Transfer*`.

**Tags page, tagging more pages, and creating tags inline (2026-10-06; deployed locally):** **Tags** is now a top-level sidebar item. Its page lists every tag with what it is on ("3 workflows · 2 queues"); **Items** opens everything a tag is on, grouped by resource, with a filter box, an **Open page** link per group, and **Remove** per item or for a ticked selection (it needs the **Tags: Remove Tags From Items** permission and edit over the item; otherwise the buttons are switched off with the reason). Queues, Statuses, Attributes, Dispositions and Task Types join Workflows and Prompts: each has a Tags column, a tag button per row, and a tag choice on its New form. The remaining pages follow the same pattern — Campaigns, Routing, Chat Widgets, Email Configs, Dial Plans, Variables and the whole Schedules menu (Schedules, Schedule Profiles, Weekly Hours, Holidays, Holiday Profiles, Events): chips, a per-row tag button (only where your edit permission reaches that item), and a tag choice on New (a lone tag is applied for you; several force a choice). SMS numbers (Resources) are taggable from the Tags page only. **Users are not taggable yet** (see `GAPS.md`). Wherever you pick tags (New and per-row tag editors), **Create a new tag** adds one on the spot and ticks it — offered only if you hold **Tags: Edit** and can edit every item of that kind (a tag-limited editor has no grant over a brand-new tag). The New task type form now asks for Voice/Digital, which the server requires (creating a task type from this page was previously rejected). Resources you cannot view are left out of the Tags page counts, and it says so.

**Tags and tag-scoped permissions (2026-10-06, deployed locally):** the Permissions
section also has a **Tags** page (create, rename, recolour, delete tags). Tags
label Workflows and uploaded Prompts (chips in the lists, a tag button per row,
and a tag choice on New Flow / Upload prompt). On Permission Groups and on a
user's Individual permissions, check **Tag Access Only** and each View/Edit/Delete
of a taggable resource shows its own tag list — e.g. View Workflows on tag1 and
tag2 but Delete Workflows on tag2 only: a workflow tagged tag1 can be seen but not
deleted; one carrying either tag is reachable. With Tag Access Only on, a checked
permission with no tags reaches nothing (and resources that cannot be tagged, like
permission groups, grant nothing); with it off, a checked permission reaches every item. A
user whose access is tag-limited sees the page, the items they can reach and the
buttons that apply to each; the server enforces the same on every call.
Creating needs a tag from your own scope (a lone tag is applied automatically,
several require choosing one), and un-ticking a tag on an item needs the
**Tags: Remove Tags From Items** permission. See `GAPS.md` and `CLAUDE.md` Rule 17.

On the Users form, individual permissions start collapsed and can be expanded.
Permission Groups are selected from a dropdown filtered by group name with the
same case-insensitive and `*` wildcard search. Selected groups appear as
removable chips, including Default Permission Group.

Operator configuration UI for Users, Queues, Dispositions, Task Types,
Attributes, Statuses, Campaigns (the entry-point container every
interaction lands on), Resources (every number/address assigned to the
tenant, and — as of 2026-10-01 — where it's edited), Prompts (Media
Library's uploaded-asset library, plus the built-in, tenant-overridable
"System" prompts the platform speaks on its own — 2026-10-06), Variables (Workflow/IVR's named,
optionally reference-typed variable catalog), Workflows (added
2026-09-18 — a visual Flow graph builder against `WorkflowIvrService`,
see "Workflow builder" below), and Schedules (two parallel systems,
"Schedule - Simple" and the newer Schedule Profiles — see "Schedules"
below). React + Vite + Tailwind CSS v4. Sibling app to `agent-workspace` (the
unified Agent + Supervisor product UI) and `supervisor-workspace` (the
real-time monitoring dashboard) — this app is neither: it's admin CRUD
against the platform's config registries, not a live operational view. See
`ARCHITECTURE_FLOW.md` §4.8 in the repo root for the full architecture
writeup.

Not `admin-ui` — that's a separate, smaller testing tool (tenant/SIP-domain/
agent/task creation) predating this app, **now deprecated (2026-09-16) in
this app's favor**. `admin-workspace` is now its full functional
replacement: the Users page's **SIP Domain** field (next to Extension)
covers linking/creating a tenant's CURD SIP domain, and the **Login
page's "Create a tenant" toggle** (`CreateTenantPanel.tsx`) covers Tenant
creation itself plus a first user, so a brand new tenant can go from
nothing to a logged-in session without touching `admin-ui` at all.
`admin-ui` stays deployed anyway, same "deprecated but not undeployed"
treatment as `agent-app` — see `GAPS.md`'s "Admin UI and Agent App" entry
and `ARCHITECTURE_FLOW.md` §4.3 vs §4.8 for the full comparison.

## Run it

```bash
npm install
npm run dev
```

Login requires a real Tenant & Identity user (`POST /v1/auth/login`) — there
is no local mock server for this app, unlike `agent-workspace`/
`supervisor-workspace`. Point it at a real API Gateway (see below) before
trying to log in.

## Pointing at a real backend

Copy `.env.example` to `.env.local` and set `VITE_API_BASE_URL` to a real
API Gateway. No code changes needed — every call in `src/services/*Api.ts`
already uses the real route paths and request/response shapes documented in
`ARCHITECTURE_FLOW.md` §1.1/§4.8. This only takes effect for `npm run dev`
— the containerized build talks same-origin through this app's own
`nginx.conf`/`nginx.local-dev.conf` instead.

## Structure

- `src/services/` — API clients: `agentApi.ts` (Task Router Agent
  auto-provisioning, the "Users and Agents are the same" sync — see
  `GAPS.md`'s "Admin Configuration UI backend" and "Task Type Registry"
  sections for why it always sends `ready: true` explicitly), `tenantApi.ts`
  (tenant lookup/list/create), `curdApi.ts` (CURD/FreeSWITCH SIP extension +
  client provisioning), plus `userApi.ts`/`queueApi.ts`/`dispositionApi.ts`/
  `taskTypeApi.ts`
- `src/context/` — `AuthContext` (session/login)
- `src/components/` — layout (sidebar + shell), debug (slide-out console,
  ported from `agent-workspace`), `auth/CreateTenantPanel.tsx` (the Login
  page's tenant-bootstrap toggle)
- `src/services/routingRuleApi.ts` — Routing Configuration
  (`RoutingConfigService`, hosted inside Tenant & Identity). As of
  2026-10-01 this is called from `ResourcesPage.tsx`'s per-address edit
  modal and `CampaignsPage.tsx`'s number-assignment shortcut, not from a
  standalone page — `RoutingPage.tsx` (still listed below) still exists
  and still works, but its nav entry was removed the same day in favor
  of those two; see `ARCHITECTURE_FLOW.md` §4.
- `src/services/mediaAssetApi.ts` — Media Library's uploaded-asset CRUD
  (`PromptsPage`'s backend; also reused by the Workflow builder's asset
  picker, see below)
- `src/services/workflowApi.ts` — `WorkflowIvrService` Flow CRUD
  (`FlowsPage`/`FlowEditorPage`'s backend)
- `src/services/attributeApi.ts` (`AttributesPage` — registry CRUD +
  bulk per-attribute agent assignment, see "Attributes & Statuses"
  below) / `statusApi.ts` (`StatusesPage` — registry CRUD + rename) /
  `campaignApi.ts` (`CampaignsPage`, see "Campaigns" below) /
  `workflowVariableApi.ts` (`VariablesPage`, see "Variables" below) /
  `scheduleApi.ts`+`scheduleProfilesApi.ts`+`weeklyHoursApi.ts`+
  `holidaysApi.ts`+`holidayProfilesApi.ts`+`eventsApi.ts` (the two
  parallel Schedule systems, see "Schedules" below)
- **Hover notes are written in on-screen words** (`services/helpText.ts`, never a programming key); `GUI_TERMINOLOGY.md` maps every on-screen name to its system value and must be updated whenever something a user sees is added, removed or renamed (CLAUDE.md Rule 20).
- **Top bar "Hover Tooltips" switch** (default on, remembered per account in the browser): every `InfoTip` (the (i) notes on the settings pages) honours it; off hides the icons.
- **GUI rules live in [`../GUI_CONVENTIONS.md`](../GUI_CONVENTIONS.md)** (CLAUDE.md Rule 19) - Save/Cancel never needs a scroll, green staged changes, lower-case setting values, type-restricted inputs, wildcard filters. Read it before changing a screen.
- **Convention for list pages:** wherever a row has an edit (pencil) button, its NAME is an `components/common/EditableName` that calls the same handler under the same conditions (pass `onEdit` only when the pencil is shown; omit it and the name is plain text). A new list page must do the same.
- `src/pages/` — `UsersPage`, `QueuesPage`, `DispositionsPage`, `DeferReasonsPage` + `DeferListsPage` (Callback Defer Reasons / Lists, 2026-10-14: the "Why" choices of Call Later, assigned to queues as lists and/or individual reasons from the Queues modal; sidebar **Queue Callback > Defer Reasons / Defer Lists**; a list's reasons are reorderable by drag or up/down buttons; the queue callback settings are on **System Defaults > Settings** (`SettingsPage`, every setting, Area column + filter), next to **System Defaults > System Prompts** (`SystemPromptsPage`)),
  `AttributesPage`, `StatusesPage`, `TaskTypesPage`, `CampaignsPage`,
  `RoutingPage`, `ResourcesPage`, `PromptsPage`, `VariablesPage`,
  `FlowsPage`, `FlowEditorPage`, `SchedulesPage`, `SchedulesProfilesPage`,
  `WeeklyHoursPage`, `HolidaysPage`, `HolidayProfilesPage`, `EventsPage`,
  `ChatWidgetsPage`, `EmailConfigsPage`, `LoginPage`

## Workflow builder

`FlowsPage` (list, `/workflows`) + `FlowEditorPage` (canvas editor,
`/workflows/:workflowId`, added 2026-09-18) author `WorkflowIvrService`
Flows visually instead of hand-writing JSON against its REST CRUD (the
only way to do this before this milestone — see `postman/`'s Create/
Update Flow examples, still useful for scripting). This app's first
full-page (not list+modal) detail view, since a graph editor doesn't fit
a modal — built on `@xyflow/react` (the only graph-drawing library
anywhere in this repo; introduced specifically for this page).

- `src/types/workflow.ts` — the wire `Flow`/`FlowNode`/`AudioSource`
  shapes, kept in sync with `workflow_ivr.proto` by hand (no shared
  codegen between this app and the Go backend).
- `src/types/canvas.ts` — the canvas-local node/edge representation used
  WHILE editing: connectivity (`next_node_id` / a Condition branch's
  target / a Menu digit's target) is React Flow edges, not fields on a
  node's data, so `src/components/workflow/flowConversion.ts`'s
  `flowToCanvas`/`canvasToFlowNodes` are the only two places that
  translate between the two shapes (on load/save). Also defines the
  always-present, non-deletable `START_NODE_ID` pseudo-node (added
  2026-09-18) whose single outgoing edge names the Flow's actual entry
  point — never sent to the backend, excluded in `canvasToFlowNodes` —
  and `AudioSourceDraft` (always carries both a TTS draft and an asset-id
  draft, only collapsed to the wire `AudioSource`'s "exactly one set"
  shape at save time, so toggling the mode never discards the inactive
  one).
- `src/components/workflow/` — `nodeTypes.tsx` (one custom React Flow
  node renderer per kind, plus `StartNodeBox` — Condition/Menu render one
  canvas handle per branch/digit, everything else one single output
  handle), `NodePalette` (drag-to-add — click-to-add was removed
  2026-09-18, not kept as a fallback; steps in folding sections with a
  search box and a Recently used list, sections defined in
  `services/paletteGroups.ts`), `nodeClipboard.ts` (copy/paste of
  steps: settings only, never connections), `ContextMenu` (the right-click
  menu), `canvasHistory.ts` (undo / redo / discard changes, editor-only and
  in memory), `canvasDiff.ts` + `ChangesPanel` (what changed since the
  last save, highlighted on the canvas; `main.tsx` uses a data router so
  the editor can block leaving with unsaved changes), `NodeInspector` (the per-kind
  editing side panel; entry-point selection lives on the canvas itself
  now, via Start's edge, not a side-panel toggle),
  `AudioSourceEditor`/`AssetPicker` (the shared "type TTS text or pick an
  existing Media Library asset" control every audio-bearing node kind
  uses — see `GAPS.md`'s `AudioNode`/`AudioSource` entry for why there's
  only one such control, not per-kind ones), `validateFlow.ts`
  (client-side mirror of `grpcapi.validateNodeGraph`'s authoring-time
  checks, including a hand-ported copy of `pgstore.ParseCondition`'s
  six-operator parser that **must be kept in sync by hand** if that Go
  function ever changes — no shared source between them).
- No canvas layout is persisted server-side (no proto field for it) —
  every load re-lays-out from the graph structure alone (a layered BFS
  from the entry point, `flowConversion.ts`'s `layoutPositions`), so a
  saved Flow's node positions are NOT stable across a reload. See
  `GAPS.md` for this and the builder's other still-open simplifications.

### Expressions in Condition and Set Variable (2026-10-17)

**2026-10-18 - easier for people who do not write code:** a Condition branch opens as a **rule builder** (pick a variable, an attribute, the current time or the number of items, say how to compare it in words, give a value; combine rules with all/any) with an **Advanced** text mode that stays in step; Set Variable > Expression has a **fill-in-the-blanks helper**; both forms suggest functions, variables and attribute names as you type and have a **Try it with sample values** panel (calls `POST /v1/workflow-expressions/test`; nothing is saved). Code: `components/workflow/ruleModel.ts`, `ConditionBuilder.tsx`, `recipes.ts`, `ExpressionRecipes.tsx`, `ExpressionInput.tsx`, `expressionHints.ts`, `TryItPanel.tsx`, `sampleValues.ts`.

A Condition branch is now a test written as an *expression*, and Set Variable has an **Expression** type that saves a calculation's result. Examples: `counter >= 3` (as before), `has(system.attributes, "Spanish") && length(names) > 1`, `system.attributes["Tier"] >= 2`, `startsWith(lower(name), "dr ")`, `json(payload)["user"]["id"] == 7`. The form checks the text as you type and shows where it went wrong; **Expression help** (a collapsible panel on both forms) lists the syntax, how *unset* and *missing* behave, examples and every function. **`system.attributes`** is a read-only list of the attributes the interaction has (attribute name -> value); a missing attribute is *null*, not 0 or false, so ask `has(...)` first. A secure variable can be tested in a Condition but not read by a Set Variable expression. Existing conditions are unchanged. Server-side rules: `agent_docs/ARCHITECTURE_WORKFLOWIVR.md` "Expressions".

### Queue Stats node (2026-10-17)

Palette: **Queue Stats** (voice and digital Flows, and callback alert workflows). It is **silent** - it counts the agents of one queue and saves the numbers you choose in variables you name (reworked 2026-10-20): under **Return**, pick a **data point** from the drop-down - **Agents logged in**, **Agents available**, **Agents on an interaction**, **Agents logged in but not available**, **Agents assigned to the queue** - name the variable that receives it, and click **+ Add data point** for another (each may be used once). **A queue is always required** (pick one, or a queue variable) and only that queue's agents are ever counted. **Channel is optional**: left on *Any channel* it counts the queue's agents in general (available = free on at least one of their channels); pick Voice, Chat, SMS or Email to count only agents who handle it, or switch to **Variable** to read the channel from a text variable when the workflow runs (it must hold voice, chat, sms or email; anything else sends the step down its error output). **Attributes are optional, and you can check specific ones**: click *Add attribute* for each one to check (for example French = yes, Tier = 2), picking it by name from the Attribute list and giving its value (yes/no or a number) - or take the name or the value from a workflow variable. Add none and it counts the whole queue; add some and only agents holding every one, with that value, are counted. The rows are written like an Attributes step. **Attributes currently set in flow** (off by default; also on Queue Info) additionally requires the attributes in the read-only variable `system.attributes` - the list only the Attributes step changes, shown on the Variables page - and works in an alert workflow too (there it is the callback's own attributes). **Every explanation is a hover tip**: with the top bar's **Hover Tooltips** switch off, only the controls are shown. The **Set/Remove Attribute** step is now called **Attributes** with **Add / Remove / Clear**, and (2026-10-20) an **Output variable**: `system.attributes` (the interaction's own attributes) by default, or another **Attributes** variable - choose **New variable...**, type a name, and it is created when you save - to build a separate set that leaves the interaction alone. **Queue Stats** and **Queue Info** take an **Attributes from a variable** (attributes variables only). A typed-in attribute value is a **Value type** switch plus one control (a number box or a True/False drop-down). If the numbers cannot be read (Task Router unreachable, the queue does not exist, a variable that does not resolve) no variable changes and the Flow follows the red **on error** output. Zero agents is a real answer. Server-side rules: `agent_docs/ARCHITECTURE_WORKFLOWIVR.md`.

### Queue Info node (2026-10-09; was the spoken Queue Position node) and the node error output

Palette: **Queue Info** (voice Flows). It is **silent** - it reads facts about a queue and stores them in workflow variables you name; use a Condition / Set Variable or your own wording to act on them. **A queue is always required** (pick one, or a queue variable); attributes are optional (the ones Set/Remove Attribute nodes accumulated so far, plus extra entries whose name and value can come from the Registry or variables). It works both before the Enqueue (the place a new interaction would get) and in in-queue treatment (the interaction's real place). **Media type** (default: the same as the interaction running the node) lets you look at another line - e.g. a chat interaction counting waiting voice calls. **Voice only - what counts:** a voice queue holds live calls, waiting queue callbacks and waiting voicemails, and by default all count the same (they compete for the same agents); tick **Exclude queue callbacks** and/or **Exclude voicemail** to leave them out, or **Only consider current media type** to count just that media (a voice node then ignores voicemails and queue callbacks; a voicemail node counts only voicemails). These options are intended for voice interactions and do nothing for chat/SMS/email. Under **Return**, name a variable for each result you want: position in queue (int), interactions waiting (int, = position - 1), estimated wait in seconds (int, only set when an estimate is available - never guessed) and estimate available (true/false). At least one is required, and no two may share a variable. If there is no trustworthy answer (nobody available who could take the call, service unreachable) no variable is changed and the Flow follows the node's red **on error** output. The spoken "Your position in queue is X" (with optional estimated wait and `{position}` / `{wait}` / `{wait_minutes}` wording) lives in the **Simple** treatment's **Queue Position** step, which asks about the Enqueue node's own queue.

**Error output (every node but Disconnect):** each node card ends with a red **on error** tab. Drag from its dot to where the Flow should go when that node fails (a prompt that will not play, a variable that does not resolve, a failed lookup, a Condition with no matching branch...). The error output is optional: connected, that is the path taken on error; unconnected, the node takes its normal exit (the tab reads "on error (continues normally)") - except routing/terminal nodes (Condition, Menu, Enqueue, Transfer, Sub-Workflow), which have no normal exit and still end the pass. Callback / Voicemail "failure", Collect Digits "timeout" and Schedule "error" are separate, expected routes and are unchanged. Type-checked, built and linted; **not browser-verified**.

### Log Entry node (2026-10-09)

Palette → **Log Entry** (any workflow). Adds one line you write to this interaction's **Interaction Log** and carries on; it plays nothing to the caller, changes nothing and cannot fail (so it has no "on error" tab). Use it to leave a marker an operator will want when reading the interaction's story ("VIP path taken", "Fallback queue used"). The message is up to 400 characters; Typing `{{` opens a list of variables whose name contains what you type; a `{{name}}` that is not an existing variable is refused on save (editor and server). `{{variable_name}}` inserts a workflow variable's value (numbers, true/false and text; an unset one is *[not set]*). A **secure** variable can never be used here (it shows as `****` and the flow will not save). Text a caller typed may be personal data - do not log it unless you need to.

**Secure variables (Variables page):** tick **Secure variable** when creating a variable (or use the lock button on an existing one - one-way, refused while anything other than Collect Digits / Condition uses it) for card numbers, SSN/SIN and PINs. A secure variable is never logged (`****`), is encrypted from the phone call to the workflow with a one-time key, and can only be filled by **Collect Digits** and compared in **Condition**. See `agent_docs/ARCHITECTURE_SECUREVARIABLES.md`. Level: Info, Warning or Error (warnings and errors are highlighted and found by the log's filter). Type-checked, built and linted; **not browser-verified**.

### Interaction Log page (2026-10-09)

Sidebar → **Interaction Log** (`/interaction-log`, needs the **Can View Interaction Logs** permission — `interaction_log.view`; Master Admin has it, everyone else must be granted it on the Permission Groups page, where it appears under the other permissions). Enter an **interaction id or a task id** and **Show log** for the plain-English, step-by-step story of what happened to that interaction: where it was routed, which queue it joined, each failure and which way the workflow went (error path taken / "no error path was connected, so it carried on" / "the workflow ended here"), offers to agents, completion. A callback or transfer leg shares its interaction, so either id shows the whole story. Queues and workflows appear as **Name (id)** (looked up when you open the log). Warnings and errors are highlighted; **Warnings and errors only** filters to them; **Details** expands the ids behind an entry. `?id=` deep-links to a lookup. Entries contain no personal data. Backed by `GET /v1/interaction-log/{id}` (services/interaction-log); a 403 is shown as a plain "you do not have permission" message. Type-checked, built and linted; **not browser-verified**. **Since 2026-10-24 the page opens on a list of interactions** (administrators only): a **Received** drop-down (**Today** / **Yesterday**, the administrator's local days) and a table of **Interaction** (a link that opens its log; the task id is shown under it), **Channel**, **ANI**, **DNIS** and **Received**. `?id=` opens one interaction's log and **All interactions** returns to the list. The list comes from `GET /v1/interaction-logs`, which only an administrator's token may call.

## Attributes & Statuses (2026-09-27)

`AttributesPage.tsx` (`/attributes`) is the Attribute registry (list/
create/delete, mirroring `StatusesPage`'s shape) plus a bidirectional
agent-assignment UI: clicking an attribute opens a dual-listbox
(available/assigned agents) backed by `TaskRouterService.
BulkSetAgentAttribute` — a read-modify-write-per-agent RPC that exists
specifically so bulk-editing ONE attribute across many agents from this
side can't clobber each agent's other attributes (a naive loop of the
older `ReplaceAgentAttributes`, a full per-agent replace, could not do
that safely). `UsersPage`'s own User/Agent edit form has the inverse
view — an Attributes dual-listbox with an inline per-row value editor,
saved via that same pre-existing `ReplaceAgentAttributes` RPC.

`StatusesPage.tsx` (`/statuses`) is the Status registry (list/create/
delete/rename). **Since 2026-10-06 (status identity) every status, System ones
included, can be renamed**: a status has an immutable key that agents hold and
Task Router's routing code compares, a UUID this page addresses it by, and an
editable display name; rename changes only the name, so nothing cascades to agents
and renaming "Available" to "Ready" cannot break routing. It still pushes a live
`agent.status_registry.renamed` event so already-connected `agent-workspace`
sessions re-fetch the names they show.

See `ARCHITECTURE_FLOW.md`'s "Attribute admin UI + BulkSetAgentAttribute"
and "Status rename" entries for the full incident/design writeup.

## Schedules (2026-09-22, Schedule Profiles added 2026-09-23)

Two independent, parallel systems against a dedicated `schedule-svc`,
both consumed by Workflow/IVR's `ScheduleNode` and the Callback/
Voicemail nodes' minimum-minutes-before-close guard — an author picks
which system per node (`scheduleKind: 'simple' | 'profile'`):

- **"Schedule - Simple"** — `SchedulesPage.tsx` (`/schedules`). One
  embedded-JSONB `Schedule` per entry: weekly hours, holiday calendar,
  and events all inline, plus expiring admin/supervisor overrides.
- **Schedule Profiles** — five smaller, independently-CRUD'd, reusable
  entities an operator composes rather than re-entering inline every
  time: `WeeklyHoursPage.tsx` (`/weekly-hours`), `HolidaysPage.tsx`
  (`/holidays`) and `HolidayProfilesPage.tsx` (`/holiday-profiles`,
  bundles of Holidays), `EventsPage.tsx` (`/events`), and
  `SchedulesProfilesPage.tsx` (`/schedule-profiles`) — the composite
  that references one Weekly Hours template plus any number of
  Holidays/Holiday Profiles/Events by UUID, with a tiered-precedence,
  most-restrictive-wins evaluator distinct from Simple's single flat
  rule set. `SchedulesProfilesPage`'s "Evaluate now" preview calls a
  draft-evaluation RPC so it reflects the editor's current in-memory
  selections without requiring a save first, and its same-date conflict
  warnings come from the Schedule service's `DetectScheduleProfileConflicts`
  RPC (the editor holds no copy of the date rules).

All five Schedule Profile entities use a shared UUID-reference-with-
live-name-resolution picker convention (`MultiEntityPicker`/
`SingleEntityPicker` in `src/components/schedule/`) — referencing
something by id but always displaying its current name, so a rename
elsewhere shows up automatically with no edit to the referencing row.
Full domain writeup, including the precedence rules:
`agent_docs/ARCHITECTURE_SCHEDULES.md`.

## Disposition Groups and On Disconnect (2026-10-22)

**Dispositions** gains a **Disposition Groups** section (named sets of wrap-up codes; `DispositionGroupsSection`, `services/dispositionGroupApi.ts`). A **Disposition Groups** picker (`DispositionGroupPicker`) sits in the Queue dialog, the Campaign dialog and the Enqueue step (`EnqueueWrapUpSettings`: **Wrap-up codes for the agent** plus a **Post Interaction** section reusing `PostInteractionEditor`). Post Interaction now offers **On Disconnect** (one trigger; the workflow reads `system.disconnect_type`) and **On Wrap-Up** groups whose rows match by code, by group or by a group list variable. The List step and Variables page know `system.disposition_group` (kind Disposition group list). Terminology: `GUI_TERMINOLOGY.md`.

## Disposition lists and "in use" refusals (2026-10-22, CLAUDE.md Rule 21)

The List step also works on a **Disposition list** (the seeded `system.disposition_list`): pick a wrap-up code by name or from a **Disposition** variable (Set Variable's new **Disposition** type); **Remove** stops offering it for ONE interaction only. Deleting a disposition or a disposition group that anything uses is now REFUSED by the server and the page shows its message (which says where it is used); the old "Deactivate anyway" is gone for dispositions (it remains on Task Types - `GAPS.md`, `agent_docs/ARCHITECTURE_REFERENCES.md`). The pickers are a convenience: the API is the authority.

## Disposition defaults, group variables and the disposition timer (2026-10-23)

**System Defaults > Disposition** (`WrapUpDefaultsPage`) holds the default disposition groups (`DispositionGroupPicker`) and the default individual dispositions (`DispositionPicker`; group A, B, C + D, E offers A to E, and a List step can remove B but not D). The Queue dialog has one **Disposition** section (dispositions, groups, group variable, box and the per-channel disposition timer). The Enqueue step has one **Disposition** header with the groups and the timer (a number, or the override variable; blank = system default). Older text below says Wrap-Up for what is now Disposition; the Campaign and Queue dialogs (`GroupVariableControls`) and the Enqueue step take a disposition group variable and **Do not append to system variable**; the Enqueue step has a **Wrap-up timer**; the List step has the box and takes a Disposition group variable; Set Variable has a **Disposition group** type. The default wrap-up timer is on System Defaults > Settings and its override on the Campaign's System Overrides section.

## Campaigns (2026-09-28)

`CampaignsPage.tsx` (`/campaigns`) manages the entry-point container
every interaction is meant to land on before any routing decision is
made — a voice DID, SMS number, chat widget, or email address all
resolve to a Campaign first. One Campaign can simultaneously service
several Task Types (voice/chat/email/...), each independently pointed
at its own Flow via a per-Task-Type workflow-assignment dropdown.

**As of 2026-10-01**, the edit modal also has an "Assigned numbers"
section — a shortcut to assign/unassign a voice DID or SMS number
straight to this campaign without leaving the modal (the full,
all-destination-kinds editor lives on the Resources page, see below;
this is specifically the "I'm already looking at this campaign, give it
a number" path). **Nothing in this modal applies until Save is
clicked** — both the per-Task-Type assignment dropdowns and the numbers
section are local draft state, diffed against a snapshot taken when the
modal opened and committed in one shot on submit (explicit feedback:
"nothing should be real time without the save"). An
`outboundAniVariable` field also lives here — names an `ani`-kind
Workflow/IVR variable whose value should be presented as the outbound
Caller ID on a call routed through this campaign, taking priority over
the assigned Flow's own override; see
`agent_docs/ARCHITECTURE_CAMPAIGNS.md`'s "Outbound ANI override" section.

## Resources (2026-09-30, became the number-assignment editor 2026-10-01)

`ResourcesPage.tsx` (`/resources`) is the inventory of every number/
address assigned to this tenant — voice DID (from CURD), SMS (from
`MessagingConfigService`), email (from `EmailConfigService`) — one
unified list with a Kind filter, showing whether each is routed to
anything yet. **As of 2026-10-01** a voice/SMS row's "Manage" link
(which used to go to the now-unlisted Routing page) became an in-place
Edit action opening a modal with all four `RoutingDestination` kinds
(Campaign/Queue/Workflow/User) plus a fifth pseudo-kind, "Unassigned" —
this is now the primary place that assignment is edited for those two
channels. Email is unaffected — still links out to Email Configurations,
since its `campaign_name` field bypasses `RoutingRule` entirely. There
is deliberately no "Active" toggle anywhere here: a number is either
assigned (a rule exists) or unassigned (it doesn't), full stop — see
`ARCHITECTURE_FLOW.md` §4's Resources entry for why.

## Variables (2026-09-29)

**Column filters and sorting (2026-10-29):** each column heading has a sort arrow and a funnel that opens that column's filter (text with the `*` wildcard, tick boxes, or several tags); they combine with each other and the search box (`GUI_CONVENTIONS.md` section 18; `components/common/ColumnFilter.tsx`, `services/variableFilters.ts`).

`VariablesPage.tsx` (`/variables`) is Workflow/IVR's named-variable
catalog: list/create/rename/delete, plus a "Show Use" drill-down listing
every Flow/node/field currently referencing a given variable (so a
delete attempt that would orphan a reference is caught here, not at
Flow-save time). A variable is either scalar/untyped (type inferred
from however a `SetVariableNode` uses it) or declared reference-typed at
creation (`queue_ref`/`schedule_ref`/`prompt_ref`/`workflow_ref`/
`agent_ref`/`ani` — immutable after creation), which restricts which
Flow-node fields can bind to it; the Workflow builder's
`RefVariablePicker` filters its options to the matching kind
accordingly. `ani` (2026-10-01) is the one kind whose value is a plain
digits-only phone number rather than another entity's UUID — see
`ARCHITECTURE_FLOW.md` §10.

## Containers

`Dockerfile` (poutine-poc) / `Dockerfile.local-dev` (Docker Desktop K8s)
multi-stage build (`npm run build` → static `dist/`) into
`nginx:1.27-alpine`, same pattern as every other workspace app — **except**
this one also proxies `/curd/*` to CURD (FreeswitchGUI) for the Users
page's SIP-extension provisioning, so — like `admin-ui`/`agent-app`/
`agent-workspace` — the Dockerfile itself (not just the image tag) differs
per target: `nginx.conf`'s `/curd/` upstream only resolves on the cluster
it names. See `deploy/k8s/README.md`'s "Rebuilding and redeploying
admin-ui / agent-app / agent-workspace" section (the same build commands
apply here, substituting `admin-workspace`) and `ARCHITECTURE_FLOW.md`
§4.8. No `/ws` location — this app has no WebSocket usage at all.

Build/deploy loop is otherwise the same as every other service — see
`HOW_TO_UPDATE_A_SERVICE.md`, swapping in `admin-workspace` for `{name}`.
NodePort `30884`.

## Not yet done

- No global search/filter across Users/Queues beyond whatever each table's
  own columns sort by.
- The Login page's "Create a tenant" flow makes exactly one user (`roles:
  ['admin']`) — there's no way to add more users to a tenant that has no
  one who can log in yet other than that first one, and no tenant-rename/
  delete screen anywhere (Tenant & Identity has no `UpdateTenant`/
  `DeleteTenant` RPC to call even if there were).
- The Users page's SIP Domain field can link an unlinked tenant or create
  a brand new CURD client, but can't re-point an already-linked tenant at
  a different domain, and has no equivalent for trunk/gateway/DID
  management — those remain CURD's own UI, same as before this field
  existed (this was never `admin-ui`'s job either).
- **Workflow builder (added 2026-09-18) known simplifications** — see
  `GAPS.md`'s `AudioNode`/`AudioSource` and admin-workspace entries for
  the full list; the headline ones: no persisted canvas layout (every
  reload re-lays-out from the graph structure, see above), no
  undo/redo or multi-user editing/locking, no visual diff between the
  canvas and what's actually saved, and the TTS voice/language fields are
  plain text inputs (no validated voice-catalog picker — Media Library's
  `ListVoices` rpc exists but this page doesn't call it yet).

## Dialogs, long text, tags (2026-10-06)

Conventions every page follows (see `src/components/common/`):

- **`Modal` + `ModalFooter`.** The title bar is pinned and only the body scrolls; put a dialog's Save/Cancel row in `<ModalFooter>` (last child, inside the `<form>` so a submit button still submits) and it stays pinned to the bottom edge however far the body is scrolled. `<ModalFooter split>` spreads a status text and the buttons to both edges. Long unbroken text wraps inside the card.
- **Selects shrink.** `index.css` (base layer) lets every `<select>` shrink to its container and clip its own text, so a dropdown with a long option can no longer widen its card. Keep option labels short anyway and put the explanation in a hint under the field.
- **Full-screen editors** (the schedule-menu pages) are `overflow-clip`, not `overflow-hidden`: `hidden` makes the card its own scroll container and silently turns off its sticky header/footer.
- **Workflow editor.** The page fills `<main>` (`h-full`), the node inspector pins its header and Save/Cancel/Delete footer and scrolls only the middle. Typing `{{` + part of a name in any node text field or textarea lists variables whose name contains it (`VariableSuggest`; `NodeInspector` supplies `VariablesContext`; `FormField` wraps itself automatically, a bare `<textarea>` needs `<VariableSuggest>` around it). The runtime does not interpolate `{{name}}` yet - see `GAPS.md`.
- **Tags are a button, never an inline list.** `TagField` shows the chosen tags as a few chips plus "Add tags" / "Edit tags" (or "Choose tag" for a required single pick) that opens `TagPickerModal` (filter box from 8 tags, create-a-tag, Cancel/Done). `NewItemTags` (every "New ..." form) and the per-permission tag lists in `PermissionSelector` are built on it, so hundreds of tags never stretch a page.
- **Bulk tagging.** `useRowSelection` + `DataTable selection={...}` add a checkbox column; `BulkTagBar` adds Select all / Deselect all and the "Add tags" / "Edit tags" button. The window shows each tag checked / half-filled / empty by how many selected items carry it: ticking adds it only to items missing it, un-ticking removes it only from items that have it, half-filled is left alone. Removing needs `admin.tags.remove`, adding needs edit over the tag, and items the caller cannot edit are skipped (the server enforces all of it). Wired into the twelve taggable list pages; Users are not taggable.
- **Sidebar** is ordered Users / Access / Contact Center / Channels / Automation / Schedules / Settings; every child carries an icon so the collapsed sidebar still shows it.

## Users are taggable; supervisor visibility (2026-10-07)

The Users page has a **Tags** column, a per-row tag button, the bulk Add/Edit-tags bar (select users, tick a tag to add it to those missing it, un-tick to remove it from those that have it) and tags on **New user** (global editors; applied right after the user is created). `admin.users.view|edit|delete` can now be granted over tags in the permission selector. The selector also has a **Supervisor Workspace Visibility** section — "See Queues" and "See Users" (`supervisor.queues.view` / `supervisor.users.view`): on a group or user with Tag Access Only checked, each takes a tag list and reaches only the queues / users carrying one of those tags; without Tag Access Only each reaches everything (existing supervisors were granted both). A tag-limited user editor can rename, retag and deactivate users in their scope but not provision Task Router agents or create users (`GAPS.md`).

## Supervisor attribute permissions (2026-10-07)

The permission editor's "Supervisor Workspace Visibility and Changes" section also has "Change Attributes On Users" (`supervisor.users.edit_attributes`, tags = USER tags) and "Assign Attributes" (`supervisor.attributes.assign`, tags = ATTRIBUTE tags). A supervisor needs both to add or remove attributes on agents; with Tag Access Only checked each takes its own tag list (which users / which attributes), otherwise each reaches everything. Off until granted.

## Page permissions (2026-10-03)

Each page needs its resource's `admin.<resource>.view` (table in
`src/services/pageAccess.ts`, which drives both the sidebar and the route guard).
Pages the user cannot open are hidden from the sidebar and show a Not Permitted
page on a direct URL. The backend enforces view/edit/delete on every RPC
(`pkg/permcheck`); the UI does not yet hide individual Edit/Delete buttons. The
user form hides the permission controls (and skips saving them) when the signed-in
user lacks `admin.permissions.view`/`.edit`. Checking Edit or Delete in the
permission selector also checks View.

## Application access (2026-09-20)

> **Superseded 2026-10-02 — workspace access is now a permission.** Signing into a workspace requires `workspace.agent`, `workspace.supervisor`, `workspace.reporting`, or `workspace.admin` (or the Full Admin `workspace.*` master grant), assigned through permission groups or individual grants (Workspace Access section of the permission selector). The per-user roles field no longer grants application access, `UpdateUser.application_access` is retired (returns `FailedPrecondition`), and the Users page no longer has Application access checkboxes. The token still carries only the single selected role. Workspace Access (Agent, Supervisor, Reporting, Admin Workspace) is the first section of the permission selector on Permission Groups and the Users form.

Login requires the stored `admin` role. Admin Workspace's New user form
can grant Supervisor, Agent, and Admin independently; existing users can be changed
under Users > Edit > Application access. Changes apply at next login. CURD is separate.
Existing accounts keep their roles. Workspace sessions carry only the selected
role, so users with multiple grants get the appropriate WebSocket stream.
See [Tenant Identity](../services/tenant-identity/README.md#application-access-2026-09-20)
for the login contract and compatibility details. Deployed to local Docker Desktop
2026-09-21; physical poutine-poc not updated.

## Chat Widgets (2026-09-29)

`src/pages/ChatWidgetsPage.tsx` (`/chat-widgets`, sidebar "Chat Widgets")
manages embeddable webchat widgets (`ChatWidgetService`, `/v1/chat-widgets`):
name, Campaign, title, greeting, colour, allowed origins. "Get embed code"
shows the single `<script src=".../widget/v1/chat.js" data-widget-id="…" async>`
tag; the gateway URL in it is an editable, per-browser-remembered field
defaulting to `http://localhost:18086` (the local port-forward) — replace it
with the public/CDN host when one exists.

## Chat conversation behavior (2026-09-29)

The **Chat Widgets** create/edit form (not the queue form — it was moved off the
queue the same day) has a "Conversation behavior" section
(`src/components/chat/ChatConversationSettings.tsx`): comfort messages (seconds
idle + text) and an agent idle timeout (seconds, Terminate chat / Transfer to
other workflow + a digital Flow picker, customer message), plus a "System
messages" block overriding the queue notice / agent-joined / chat-ended wording
(blank = built-in). Validated client-side (mirrors Tenant & Identity's rules) and
saved with the widget.

## Email Configurations (2026-09-30)

`src/pages/EmailConfigsPage.tsx` (`/email-configs`, sidebar "Email Configurations") manages the mailboxes the platform pulls customer email from (`EmailConfigService`, `/v1/email-configs`): IMAP host/port/username/password (password write-only), poll interval, Campaign and task type. Each row shows live poll status from Digital Channels Gateway (`/v1/email-status`, refreshed every 10s — polling / error with the exact last error / waiting for first poll) and an *Recent messages* drill-down (`/v1/email-messages`). Only mail arriving **after** a config is saved is ingested; editing host/port/username or re-activating restarts that baseline. The mail server itself is external — for local testing use the Mail Sandbox (`local-mailserver/`, host `host.docker.internal`, port `1143`).

**Email M3 (2026-09-30):** the form also takes the mailbox's **SMTP host/port** (blank host = the IMAP host; blank/0 port = agents cannot reply — the table then shows "Replies not configured"). Changing them does not restart the new-mail baseline.

Dial Plan assignment rows show plan names by default; hover or expand a name to inspect patterns. In the permission group editor, Dial Plans uses a heading and divider like Voice/Transfers, without an enclosing box (deployed locally 2026-10-04, `local-20261004090740`).

**Searchable tag pickers (2026-10-06):** wherever a tag is picked from a list, you can type to filter, with `*` as a wildcard (`sales*`, `*-emea`, `s*group`; plain text matches anywhere in the name; case-insensitive). The per-permission tag list (Tag Access Only) is a typeable dropdown with arrow keys, Enter to pick and Escape to close; the tag checkbox list on New/Edit tags shows a filter box once there are 8 or more tags, and always keeps the ticked tags visible.

## Authorization Profiles (2026-10-23)

`src/pages/AuthorizationProfilesPage.tsx` (`/authorization-profiles`, sidebar Automation > Authorization Profiles, permission `admin.authorization_profiles.view`) manages the saved OAuth2 sign-in details a Web Request step uses to get an access token (`AuthorizationProfileService`, `/v1/authorization-profiles`). The list shows each profile's grant, token host, allowed hosts and which secrets are set; the name opens the editor, and rows are taggable. The editor has Type (fixed after creation), Token URL (https), Client ID and authentication style, the secret for the grant (a stored secret shows "leave blank to keep it", and an optional secret has a Remove box), Scope, Audience, Extra parameters, Allowed hosts (one per line) and the header name/prefix. Save and Cancel stay in the dialog's sticky footer. Deactivating a profile a workflow still uses is refused by the server, which names where.

## Files (2026-10-24)

`src/pages/FilesPage.tsx` (`/files`, sidebar Automation > Files, permission `admin.files.view`) is the File Library (`FileLibraryService`, `/v1/files`): documents and data files a Web Request step can send as an attachment. The page shows a space-used bar (from `/v1/file-limits`), a table with type, size, a short SHA-256 fingerprint, tags and Download / Edit / Delete buttons, and an **Upload a file** dialog (a real file chooser; the name is filled in from the file and the size limit is checked before anything is sent). The name opens the rename/description dialog. Deleting a file a workflow uses is refused by the server, which names where.

## Login Messages (2026-10-26)

Access > **Login Messages** (`/login-messages`, `admin.login_messages.view|edit|delete`) lists every message agents and supervisors see after signing in (who it is shown to, who sees it, Expires at, who wrote it and in which workspace, who last changed it, history) and every Login Message Tag (who created it, which messages use it, exactly which users hold it and who put it there). The permission selector has a "Supervisor Workspace Login Messages" section for the three supervisor permissions. `pages/LoginMessagesPage.tsx`, `services/loginMessageApi.ts`. **Can be dismissed (2026-10-27):** the message editor has a "Can be dismissed" box (ticked for a new message; each reader gets a Dismiss button and is not shown the message again) and the list a sortable "Can be dismissed" column (on/off). It needs no permission of its own: an administrator who can edit messages can change it on, or delete, any message, a supervisor's included.

## Buttons, Banners, Connectors and Button Workflow (2026-11-05)

Contact Center > **Buttons**, **Banners** and **Connectors** pages (`AgentButtonsPage.tsx`, `AgentBannersPage.tsx`, `ConnectorsPage.tsx`; mutually exclusive options are disabled with the reason on hover), a **Button Workflow** field on the Queue and Campaign forms (`components/agentButtons/ButtonWorkflowField.tsx`), the **Button Workflow** check box on a workflow's Initiator, the **Widget Notification** workflow step, and Buttons / Banners groups in the layout designer's Sections window (`InstancePicker`). See `agent_docs/ARCHITECTURE_AGENTBUTTONS.md`.

## Contact Directories (2026-11-06)

Contact Center > **Contact Directories** (`/contact-directories`, `/contact-directories/:directoryId`; `ContactDirectoriesPage.tsx`, `admin.contacts.view|edit|delete`) lists every named directory (made by an administrator or a supervisor) with its contact count, who made it, and how many layouts and people's copies use it; rename, delete (the server refuses while a layout still names it and says which) and open one to add, change and remove its contacts (shared `components/contacts/ContactFormModal.tsx`, also used by Shared Contacts). In the layout designer, an **Agent** layout has a **Contact directories** picker and **Hide the company directory** (`components/layouts/ContactDirectoryPicker.tsx`); `layoutApi` sends `contacts` only when the directory list could be read, so a failed load never overwrites a layout's choice. Design: `agent_docs/ARCHITECTURE_CONTACTS.md` section 8.
