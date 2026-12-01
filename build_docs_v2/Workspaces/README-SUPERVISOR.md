# Supervisor Workspace

This README records V1 behavior. For current V2 availability and the intended workspace layout, see the [V2 handoff](../V2_HANDOFF.md#implemented-and-verified) and [workspace plan](../V2_IMPLEMENTATION_PLAN.md#workspace-experience).

**2026-11-19 local company-name update:** The movable Identity section and About dialog show the signed-in company's name instead of its UUID. The layout designer still shows **Sample company** without a network lookup. The local image, registry path and layout checks passed; signed-in browser rendering remains open. [Evidence](../DEPLOY_UI_2026-11-19.md).

**2026-11-05 direct Sign out transfers deployed locally:** while arranging, use Move on the placed Sign out section to transfer it to Home screen, Top bar, Side menu or Additional bar in one draft change, then Save layout. Required visibility is retained. 111 layout checks, frontend builds/lint and public image/file verification pass with existing warnings; authenticated browser saving remains unverified. [Evidence](../FIX_SIGN_OUT_TRANSFER_2026-11-05.md).

**2026-11-05 required Sign out deployed locally:** Sign out remains movable/resizable but every layout must keep a visible full copy on home or a shown bar. Existing layouts/imports restore it if missing; offline catalogs also retain its required status. Four fresh images, readiness, public assets and file hashes are verified; 100 layout checks and Go/frontend verification pass with existing warnings. Authenticated persistence/browser remain unverified. [Evidence](../FIX_SIGN_OUT_REQUIRED_2026-11-05.md).

**2026-11-05 layout movement fixes deployed locally:** Sign out is a movable section in both workspace catalogs, with an account-exit fallback when absent or hidden. Grid collisions keep other sections stationary, and drag/resize stops commit the draft explicitly. Four fresh workload images are Ready with matched digests; catalog tests, 98 layout checks and build/vet/frontend verification pass. Authenticated persistence and real calls remain unverified. [Evidence](../FIX_LAYOUT_MOVEMENT_2026-11-05.md).

**2026-11-05 layout follow-up deployed locally:** management authorization is fenced through commit, share fragment navigation resets/cancels its preview, account exit stays reachable, and authored diagnostic details stay out of layout logs. Three workloads have matched running image digests; remaining older review items are unchanged. [Fixes and deployment evidence](../DEPLOY_LAYOUT_FOLLOWUP_2026-11-05.md).

**2026-11-03 Pages and resize-only (deployed locally):** **My pages** in the sidebar: with Can Change My Layout, **New page** makes an extra named screen that combines the sections you choose (a palette with a picture per section; Status, Interactions and Phone stay on the home screen; a section is on one screen only), arranged like the home screen and saved with the layout. With only **Can Resize My Layout** there is no Customize button: drag a section's corner and the size is saved at once (the small **i** explains it). The Layouts page now shows, per layout, which agents hold it and when you gave it, with tooltips. Code: `pages/PageScreen.tsx`, `components/layouts/WidgetPalette.tsx`, `NewPageForm.tsx`, `components/layout/NewPageDialog.tsx`; design `agent_docs/ARCHITECTURE_LAYOUTS.md` sections 15 and 16.

**2026-11-03 Share a layout (deployed locally):** **Share** (Home header, with Can Export Layouts; `components/layout/ShareLayoutControl.tsx`) makes a link to a COPY of the layout on your screen (1, 7 or 30 days; copy it, end it from **Your live links**). A colleague opens `/shared-layout/<secret>` (`pages/SharedLayoutPage.tsx`, signing in first if needed), sees a preview (`components/layouts/LayoutPreview.tsx`) and **Accept as my layout** (needs Can Import Layouts + Can Change My Layout and an unlocked layout) or **Not now**. Design: `agent_docs/ARCHITECTURE_LAYOUTS.md` section 13.

**2026-11-04 Reset layout (deployed locally):** a **Reset layout** button (header, beside Customize; also in the arrangement bar) deletes your own arrangement and gives you back the layout you were given. It shows only when you have saved a layout of your own and the layout is not locked, works with Can Change My Layout or Can Resize My Layout, and its dialog says what you get back and when a newer layout was given to you. File: `src/components/layout/ResetLayoutButton.tsx`. Design: `agent_docs/ARCHITECTURE_LAYOUTS.md` section 18.

**2026-11-03 Home screen (deployed locally):** the first sidebar item, **Home** (route `/`, `pages/HomePage.tsx`), is the supervisor's own arrangement of live sections: **Users**, **Queues**, **Interaction Log** (only with Can View Interaction Logs) and **Dark mode**, on the same 12-column canvas as the Agent Workspace (`components/layout/WorkspaceCanvas.tsx`, `LayoutControls.tsx`, `context/LayoutContext.tsx`, `services/myLayoutApi.ts`, `widgets/registry.tsx`). **Customize** (header, Home only; needs Can Change My Layout and an unlocked layout) opens the arrangement bar fixed to the bottom of the window (Add section, Reset layout, Export / Import with the file permissions, Cancel, Save). Which layout applies is decided by the server: your own, an administrator's assignment, the company default, then the standard one (an administrator arranges the Supervisor Workspace for others in Admin Workspace > Access > Layouts > **Supervisor Workspace**; a supervisor cannot give a layout to another supervisor). A section can also be a small link tile that opens its page. The Users, Queues and Interaction Log pages are unchanged; their bodies are now panels (`components/users/UsersPanel.tsx`, `queues/QueuesPanel.tsx`, `interactionLog/InteractionLogPanel.tsx`) shared with the sections. Design: `agent_docs/ARCHITECTURE_LAYOUTS.md` section 12.

**2026-11-03 Layouts (deployed locally):** **Layouts** (`pages/LayoutsPage.tsx`, offered with the permission **Assign Layouts**, `supervisor.layouts.assign`) lets a supervisor arrange Agent Workspace layouts in a drag-and-drop designer, and give them - optionally locked - to the agents they can see (type to find; `*` is a wildcard). Only their own layouts and agents; the agent gets their own copy with the supervisor marked as its source, which stays exactly as it is if the supervisor is deactivated, deleted or loses sight of them (until an administrator, another supervisor or the agent changes it); editing the layout later changes the agents' copies only if you tick **Also update the agents you gave this layout**; a later supervisor's assignment replaces an earlier one. **Export** / **Import** of layout files appear with Can Export Layouts / Can Import Layouts. See [`agent_docs/ARCHITECTURE_LAYOUTS.md`](../agent_docs/ARCHITECTURE_LAYOUTS.md).

**2026-10-16 deployment:** second-review fixes are deployed to local Docker Desktop, Ready with matching built/running image digest; see [evidence](../DEPLOY_REVIEW_FIXES_2026-10-16.md). Earlier source-only notes below are historical; real call/load/recovery verification remains outstanding.

**2026-10-16 review fix (source only):** dashboard hydration follows every bounded Task Router page, merges independent agent/task pages, and cancels superseded/session-ended paging. Deploy with the updated Gateway/Router contract.

Real-time-only monitoring UI for Users and Queues, for a "supervisor" role
user. React + Vite + Tailwind CSS v4. Sibling app to `agent-workspace`
(the unified Agent + Supervisor product UI) and `admin-workspace` (tenant
configuration CRUD) -- this app is neither: it's a read-mostly live
dashboard, not a config tool, and not the agent's own working surface.
See `ARCHITECTURE_FLOW.md` in the repo root for the full architecture
writeup.

There is deliberately no historical data anywhere in this app -- no charts,
no time-range picker, no "last 24h" anything. Everything shown is either a
snapshot from `GET /v1/dashboard` at hydrate time or a live patch applied
from the Agent & Presence Service WebSocket broadcast. If the WebSocket
drops, the header shows "Disconnected" and both pages flag that the data
may be stale, rather than silently going quiet.

## Run it

```bash
npm install
npm run dev
```

Login requires a session whose JWT `roles` claim includes `"supervisor"` --
that's what makes Agent & Presence Service deliver tenant-wide broadcast
frames instead of per-agent ones (see `src/services/supervisorSocket.ts`).
Tenant ID must be a real tenant's UUID or plain name; usernames are only
unique per-tenant, not globally, so Login requires it today -- see
`GAPS.md`'s "Login requires tenant_id" entry.

## Pointing at a real backend

Copy `.env.example` to `.env.local` and set `VITE_API_BASE_URL` /
`VITE_WS_BASE_URL` to a real API Gateway. No code changes needed -- every
call in `src/services/*Api.ts` and `src/services/supervisorSocket.ts`
already uses the real route paths and request/response shapes documented
in `ARCHITECTURE_FLOW.md` §1.1/§4.1. Those env vars only take effect for
`npm run dev` -- the containerized build talks same-origin through this
app's own `nginx.conf`/`nginx.local-dev.conf` instead; see
`src/services/config.ts`'s header comment for why.

## Env vars

- `VITE_API_BASE_URL` -- REST base URL, `npm run dev` only.
- `VITE_WS_BASE_URL` -- WebSocket base URL, `npm run dev` only.
- `VITE_DEBUG_CONSOLE` -- set to `false` to strip the slide-out Debug
  console (`src/components/debug/DebugPanel.tsx`) out of a production
  build. Defaults on.

## Structure

- `src/services/` -- API clients (`dashboardApi.ts`, `userApi.ts`,
  `authApi.ts`) + the real WebSocket ticket-flow client
  (`supervisorSocket.ts`)
- `src/context/` -- `AuthContext` (session/login) and
  `SupervisorStateContext` (the hydrate-then-patch live Users/Queues
  state -- see that file's header comment for the full resync strategy)
- `src/components/` -- layout (sidebar + shell), users (row/badges),
  queues (queue group / status subgroup / interaction row), debug (the
  slide-out troubleshooting console, ported from agent-workspace)
- `src/pages/` -- `LoginPage`, `UsersPage`, `QueuesPage`

## Containers

`Dockerfile` (poutine-poc) / `Dockerfile.local-dev` (Docker Desktop K8s)
multi-stage build (`npm run build` -> static `dist/`) into
`nginx:1.27-alpine`, same pattern as every other workspace in this repo --
see `ARCHITECTURE_FLOW.md` and `HOW_TO_UPDATE_A_SERVICE.md`, swapping in
`supervisor-workspace` for `{name}`.

## Deferred callbacks (2026-10-06, source only)

A waiting interaction that its workflow is HOLDING for one agent (agent stickiness with a wait time) shows a badge under it, "Held for {agent} · m:ss left · goes first" or "· keeps its place in line", counting down to when the wait ends (`components/queues/HoldBadge.tsx`; data from `Task.preferred_*` and the `task.enqueued` event). Nobody else is offered the interaction until then, which is why a free agent may sit beside a waiting interaction; it stays in the Waiting count. A queue callback paused by Call Later shows in a separate "Call later" subgroup (resume time, attempts used) instead of Waiting, stays disconnectable, and its timer excludes paused time. Driven by the broadcast `task.deferred`/`task.resumed` events. See `agent_docs/ARCHITECTURE_QCB.md` §7.

## What a supervisor sees is limited by permission (2026-10-07)

`supervisor.queues.view` and `supervisor.users.view` (granted in Admin Workspace, optionally limited to tags) decide which queues and users this app shows.

**Listening in on a call (2026-11-19).** With `supervisor.calls.monitor` ("Can Listen In on Calls"), an Active voice call on the Queues page shows a headphones button. It opens a small dialog ("Tell the agent I am listening", remembered in this browser) and then a corner window with two lamps (agent, customer) and Stop (`src/context/MonitorContext.tsx`, `src/components/monitor/`). The browser never registers the supervisor's phone extension (that would displace the softphone of someone who is also an agent): it asks the Voice Gateway to authorise a session (`POST /v1/calls/{taskId}/monitor`) and then CALLS IN to the reserved extension `pp_monitor_join` twice with JsSIP, receive-only, authenticating with the supervisor's own extension from `/lookup-extension/` (this app's nginx proxies it to CURD). The lamps are measured in the browser (`src/services/levelDetector.ts`) because FreeSWITCH cannot report who is talking. **Coach and barge (2026-11-19):** with Can Coach Agents on Calls or Can Barge Into Calls the dialog also offers "I may need to speak on this call"; ticking it asks the browser for the microphone BEFORE anything starts, opens a third (talk) leg, and the window then has Listen / Coach / Barge (a button is disabled without its permission) and Mute. The microphone is switched off at the track level until the server CONFIRMS a mode and is muted before the request when going quiet. The agent is always told about coach and barge. **Who is monitoring (chips):** every call row shows "sam · listening / coaching / barging in" (yours reads "You") from `ListCallMonitors`, polled every 10 s, for supervisors who may monitor that call (`src/components/monitor/MonitorChips.tsx`). A session also ends or drops back to listening on its own if the platform takes a permission away (checked every ~30 s). The browser must trust FreeSWITCH's self-signed secure WebSocket certificate (port 7443), like the Agent Workspace softphone. Design and limits: `agent_docs/ARCHITECTURE_MONITORING.md`, `GAPS.md`. It is enforced on the server — the dashboard, queue and user lists, the Disconnect action and the live feed are all narrowed — so the app does nothing special except cope with two consequences: the live feed contains `stream.noop` frames (an event this supervisor may not see: the revision advances, nothing changes), and when the supervisor's visibility changes the server closes the socket (code 4001) and the reconnect re-reads dashboard, queues and users. A supervisor holding neither permission sees empty pages.

## Changing agents' attributes (2026-10-07)

The Users page has an **Attributes** column. When the signed-in supervisor holds both `supervisor.users.edit_attributes` and `supervisor.attributes.assign` (each globally or over tags; Admin Workspace → permission editor → "Supervisor Workspace Visibility and Changes") the agents they may change get a pencil that opens an editor: remove an attribute, or pick one and give it a number / true-false value. The page asks `GET /v1/supervisor/capabilities` (re-read when the socket connects and right after the server refuses a change; it never polls: when what the supervisor may see or change differs, the server closes the socket and the reconnect re-reads) to decide which agents and attributes to offer; Task Router enforces every change and a refusal shows the server's reason. Changes reach other supervisors through the `agent.attributes.updated` event.

## Not yet done

- No per-queue SLA/wait-time thresholds or alerting -- just live depth and
  elapsed time per interaction.
- No agent status change / capacity toggle actions from this app -- it's
  observe-only for Agents (the only write here is editing a User's
  username). Forcing an agent's status or capacity is out of this app's
  scope per the task brief.

## Application access (2026-09-20)

> **Superseded 2026-10-02 — workspace access is now a permission.** Signing into a workspace requires `workspace.agent`, `workspace.supervisor`, `workspace.reporting`, or `workspace.admin` (or the Full Admin `workspace.*` master grant), assigned through permission groups or individual grants (Workspace Access section of the permission selector). The per-user roles field no longer grants application access, `UpdateUser.application_access` is retired (returns `FailedPrecondition`), and the Users page no longer has Application access checkboxes. The token still carries only the single selected role. 

Login requires the stored `supervisor` role. Admin Workspace's New user form
can grant Supervisor, Agent, and Admin independently; CURD is separate.
Existing accounts keep their roles. Workspace sessions carry only the selected
role, so users with multiple grants get the appropriate WebSocket stream.
See [Tenant Identity](../services/tenant-identity/README.md#application-access-2026-09-20)
for the login contract and compatibility details. Deployed to local Docker Desktop
2026-09-21; physical poutine-poc not updated.

## Interaction Log (2026-10-09)

Sidebar → **Interaction Log** (`/interaction-log`): enter an interaction id or task id for the plain-English, step-by-step story of what happened to it (where it was routed, queue joined, each failure and the path the workflow took, offers to agents, completion). Needs the **Can View Interaction Logs** permission (`interaction_log.view`); the nav item is shown to every supervisor and the server's 403 is shown as a clear message (this app has no effective-permissions feed). Same page and API client as Admin Workspace's. Type-checked, built and linted; **not browser-verified**.

## Login Messages

> A supervisor's Login Messages page appears only with the Login Message permissions. The workspace re-reads the signed-in person's permissions when the window regains focus and every minute while visible (2026-10-27), so a permission an administrator grants while someone is already signed in shows up without signing out. (2026-10-26)

Two parts. `components/loginMessage/LoginMessageGate.tsx` shows the supervisor any messages addressed to supervisors right after sign-in (once per session). A **Login Messages** page (`/login-messages`, shown only to a supervisor holding `supervisor.login_message` or `supervisor.login_message_tags`, read by `context/MyPermissionsContext.tsx`) lets them write their OWN messages and Login Message Tags and put a tag on the users they can see; an expiry needs `supervisor.login_message_expiry`. The server enforces everything, a tag lapses on a user the supervisor can no longer see, and everything a supervisor created is removed when they are deactivated. A message its writer made dismissible has a **Dismiss** button in that window (remembered by the server, so it is not shown to that supervisor again until edited). The message editor has a "Can be dismissed" box (ticked for a new message) and the list a "Can be dismissed" column (on/off); the supervisor chooses it on their own messages, with no permission of its own.

## Buttons and banners in the layout designer (2026-11-05)

Supervisors who assign layouts see Buttons / Banners groups in the designer's Sections window (shared `InstancePicker` / `instanceItems`, identical to the Admin and Agent copies). See `agent_docs/ARCHITECTURE_AGENTBUTTONS.md`.

## Contact Directories (2026-11-06)

`/contact-directories` (`pages/ContactDirectoriesPage.tsx`; offered with **Can Manage Contact Directories**, `supervisor.contact_directories`, and listed as a built-in screen a layout's menu can include): the supervisor's OWN named directories and their contacts (create, rename, delete, add/change/remove contacts); directories made by others are listed but read-only. A directory a layout still names cannot be deleted (the server says which). The layout designer has the same **Contact directories** picker and **Hide the company directory** as the Admin Workspace (`components/layouts/ContactDirectoryPicker.tsx`; a supervisor with Assign Layouts alone can choose from every directory but not make one). Design: `agent_docs/ARCHITECTURE_CONTACTS.md` section 8.
