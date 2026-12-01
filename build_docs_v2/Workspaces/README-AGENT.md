# Agent Workspace

This README records V1 behavior. For current V2 availability and the intended workspace layout, see the [V2 handoff](../V2_HANDOFF.md#implemented-and-verified) and [workspace plan](../V2_IMPLEMENTATION_PLAN.md#workspace-experience).

**2026-11-06 Custom API (source only):** named digital channels now support authenticated JSON webhook intake and guarded HTTPS JSON replies, tagged Admin setup and generic Agent threads. Enqueue hides unconfigured API task types; channel IDs keep last-agent history separate. The existing Custom Channels entitlement and thirteen custom_api.* CURD limits apply. No deployment or real-provider verification. See the repository guide `agent_docs/ARCHITECTURE_CUSTOM_API.md` for the protocol and migration/adoption requirements.

**2026-11-06 WhatsApp (source only):** WhatsApp tasks render a generic bounded conversation thread, owned text replies with stable send request IDs, delivery uncertainty and unsupported-content notices. Polling/older history and pending requests/drafts are scoped to the signed-in identity/task. The server enforces stored recipient, active connection and 24-hour service window. See [WhatsApp](../agent_docs/ARCHITECTURE_WHATSAPP.md).

**2026-11-05 direct Sign out transfers deployed locally:** while arranging, use Move on the placed Sign out section to transfer it to Home screen, Top bar, Side menu or Additional bar in one draft change, then Save layout. Required visibility is retained. 111 layout checks, frontend builds/lint and public image/file verification pass with existing warnings; authenticated browser saving remains unverified. [Evidence](../FIX_SIGN_OUT_TRANSFER_2026-11-05.md).

**2026-11-05 required Sign out deployed locally:** Sign out remains movable/resizable but every layout must keep a visible full copy on home or a shown bar. Existing layouts/imports restore it if missing; offline catalogs also retain its required status. Four fresh images, readiness, public assets and file hashes are verified; 100 layout checks and Go/frontend verification pass with existing warnings. Authenticated persistence/browser remain unverified. [Evidence](../FIX_SIGN_OUT_REQUIRED_2026-11-05.md).

**2026-11-05 layout movement fixes deployed locally:** Sign out is a movable section in both workspace catalogs, with an account-exit fallback when absent or hidden. Grid collisions keep other sections stationary, and drag/resize stops commit the draft explicitly. Four fresh workload images are Ready with matched digests; catalog tests, 98 layout checks and build/vet/frontend verification pass. Authenticated persistence and real calls remain unverified. [Evidence](../FIX_LAYOUT_MOVEMENT_2026-11-05.md).

**2026-11-05 layout follow-up deployed locally:** management authorization is fenced through commit, share fragment navigation resets/cancels its preview, account exit stays reachable, and authored diagnostic details stay out of layout logs. Three workloads have matched running image digests; remaining older review items are unchanged. [Fixes and deployment evidence](../DEPLOY_LAYOUT_FOLLOWUP_2026-11-05.md).

**2026-11-03 Pages and resize-only (deployed locally):** **My pages** in the sidebar: with Can Change My Layout, **New page** makes an extra named screen that combines the sections you choose (a palette with a picture per section; Status, Interactions and Phone stay on the home screen; a section is on one screen only), arranged like the home screen and saved with the layout. With only **Can Resize My Layout** there is no Customize button: drag a section's corner and the size is saved at once (the small **i** explains it). The phone stays mounted on the home screen while you are on a page. Code: `pages/PageScreen.tsx`, `components/layouts/WidgetPalette.tsx`, `NewPageForm.tsx`, `components/layout/NewPageDialog.tsx`; design `agent_docs/ARCHITECTURE_LAYOUTS.md` sections 15 and 16.

**2026-11-03 layout files (phase 3, deployed locally):** with **Can Export Layouts** / **Can Import Layouts** the layout editor bar has **Export** (saves the arrangement being edited to a file) and **Import** (loads a file into the editor; the server cleans it and the bar lists what changed; nothing is saved until **Save layout**, which still refuses a locked layout). A layout given to you by a supervisor or an administrator is your own copy: it does not change if they edit the library layout, leave or are deleted.

**2026-11-04 Reset layout (deployed locally):** a **Reset layout** button (header, beside Customize; also in the arrangement bar) deletes your own arrangement and gives you back the layout you were given. It shows only when you have saved a layout of your own and the layout is not locked, works with Can Change My Layout or Can Resize My Layout, and its dialog says what you get back and when a newer layout was given to you. File: `src/components/layout/ResetLayoutButton.tsx`. Design: `agent_docs/ARCHITECTURE_LAYOUTS.md` section 18.

**2026-11-03 layouts from above (phase 2, deployed locally):** the header now says whose layout is on screen ("Layout from your supervisor Jo: Sales desk", "Company default layout: ...") and shows **Locked** with who locked it; while a layout is locked **Customize** is hidden and the server refuses a save or reset. A person without **Can Change My Layout** gets the layout from their supervisor, an administrator or the company default, in that order.

**2026-11-03 widget layout (deployed locally):** the home screen is a drag-and-drop **widget canvas** instead of a fixed page. Sections (Status, Channel availability, Dark mode and options, Configuration, Phone, Interactions, History, Performance, New text) are widgets; **Customize** (shown with **Can Change My Layout**) lets the agent drag, resize, add and remove them, with Save / Cancel / Reset in a bar fixed to the bottom of the window. History, Performance and New text can be shown as a link tile instead of the full section. The layout is resolved by the server (`GET /v1/me/layout`) and cached per user; Status and Interactions (and the Phone with voice) can never be removed. Files: `src/components/layout/WorkspaceCanvas.tsx`, `LayoutControls.tsx`, `CallBar.tsx`, `src/widgets/registry.tsx`, `src/context/LayoutContext.tsx`, `src/services/layoutApi.ts`, `src/utils/layoutEdit.ts`. The canvas stays mounted but hidden on other pages so a call survives navigation, and the call bar lets the agent answer or end a call from them. Design: [`agent_docs/ARCHITECTURE_LAYOUTS.md`](../agent_docs/ARCHITECTURE_LAYOUTS.md).

**2026-10-29 checkpoint 2 (source only):** voicemail recording requests abort on cleanup, late object URLs are revoked, and rendered audio is bound to its current token/asset. Missing-ANI audit requests also cancel and suppress stale errors. Five deterministic playback lifecycle tests are in `scripts/voicemail-playback.test.mjs`. No browser/live-call verification or deployment. [Review](../REVIEW_SYSTEM_2026-10-29.md).

**2026-10-29 local rollout:** the pending review fixes are deployed under a fresh image, Ready with matched image identity and host page/bundle HTTP 200. [Deployment evidence](../DEPLOY_EXPANDED_REVIEW_2026-10-29.md). The stale Agent port-forward was restarted. No browser-action or call test was performed; earlier source-only notes are history.

**2026-10-28 source hardening:** Custom Information isolates drafts and pending requests per task/auth lifetime, bounds polling and serializes writes. Text counts Unicode code points and number drafts match signed 64-bit limits. See [review](../../REVIEW_HARDENING_2026-10-28.md). Not deployed.

**2026-10-27 (Settings > Chats):** the gear menu has a **Chats** item that opens `/settings/chats`: the agent's **Chat Display Name** (the name a customer sees on their chat messages) as an editable box with **Can Change My Chat Display Name**, otherwise the same box greyed out; hover the "i" for what it is. Save / Cancel sit in a bar fixed to the bottom of the window while there is a change. The server decides who may change it (`GET` / `PUT /v1/me/chat-settings`). See [`ARCHITECTURE_FLOW.md` §4.5](../ARCHITECTURE_FLOW.md).

**2026-10-22 disposition fixes deployed locally:** all four updated workloads are 1/1 Ready with independently matched digests; backend gRPC health and the two workspace HTTP bundles were verified. See [deployment evidence](../DEPLOY_DISPOSITIONS_2026-10-22.md). Real-call/browser-action/load checks remain outstanding; the Agent build reported a Vite development-dependency advisory. Earlier source-only entries are history.

**2026-10-22 disposition review: source fixes only, not deployed.** Offered-list/deadline/leg and permission guards, workflow list/subflow regressions, atomic admin edits and bounded request/cache behavior are documented in [the review](../REVIEW_DISPOSITIONS_2026-10-22.md).

**2026-10-16 deployment:** second-review fixes are deployed to local Docker Desktop, Ready with matching built/running image digest; see [evidence](../DEPLOY_REVIEW_FIXES_2026-10-16.md). Earlier source-only notes below are historical; real call/load/recovery verification remains outstanding.

**2026-10-16 review fix (source only):** active/wrap-up recovery follows every bounded Task Router task page. Snapshot paging accepts AbortSignal and bootstrap cleanup aborts it. Deploy with the updated Gateway/Router contract.

**2026-10-16 (later: Agent Workspace dependency security fixes deployed locally):** updated concurrently 10.0.5 -> 10.0.6 (minimum ^10.0.6), its shell-quote dependency 1.9.0 -> 1.12.0, and source-map-js 1.2.1 -> 1.2.2. Full lockfile audit and clean Linux image-install audit report zero vulnerabilities. Build, lint and all three reconnect tests pass; existing React lint warnings and the 650.20 kB bundle warning remain. Agent Workspace local-20261016090036 is Ready with matching image digest and HTTP 200. No authenticated browser/call verification was performed; poutine-poc unchanged. See [deployment follow-up](../DEPLOY_REVIEW_2026-10-16.md).

**2026-10-16:** reconnect fixes deployed locally with a verified image digest; HTTP 200. See [deployment evidence](../DEPLOY_REVIEW_2026-10-16.md). Authenticated browser/call verification remains outstanding. Build reports one high and two critical dependency vulnerabilities and a large-bundle warning; poutine-poc unchanged.

**2026-10-15, source only:** PresenceSocket retries ticket-fetch and socket failures together, aborts a pending ticket on disconnect, clears retry timers and ignores stale socket/fetch generations. Three deterministic cases in scripts/presence-reconnect.test.mjs cover retry recovery, logout and replacement socket races. No authenticated browser/live-call verification was performed.

**2026-10-04 (held ACD hangup teardown, deployed locally):** Agent Workspace Voice panel now ends active ACD work through EndTask before browser hangup, matching interaction controls. Voice Gateway consumes tenant-scoped task.ended and task.completed events, checks the correlated task status/tenant, and explicitly hangs up caller and agent/customer legs even if SIP hold detached the bridge. Duplicate/stale events, active work and transferred legs are protected; failures retain correlation for paced redelivery. Reconnect reconciliation also closes live correlations whose tasks already ended, confirms uuid_exists instead of trusting stale FreeSWITCH channel-table rows, and ignores full -ERR variable responses. Deployed Voice Gateway local-20261004122554 and Agent Workspace local-20261004122236 with Ready rollouts and matching digests. Go build/vet and focused callflow/gRPC/eventbus tests pass; teardown checks cover detached legs, callbacks, duplicates, tenant isolation, active/transferred work, negative ESL replies, reconnect and stale channel rows. Agent build/lint plus six SIP and five transfer checks pass (existing warnings). No live call was placed; held-caller disconnect still needs user verification. poutine-poc unchanged.

**2026-10-04 (Hold/Resume session-state fix, deployed locally):** Shared SIP controls now read JsSIP isOnHold().local to decide Hold versus Resume and synchronize both the interaction controls and Voice panel from local hold/unhold events. The UI no longer waits for the re-INVITE completion callback to expose Resume. A busy renegotiation preserves the actual hold state and displays a retry message. Session identity guards ignore old hold events. Six SIP setup/hold tests (including no completion callback and busy-then-retry) and five transfer-client tests pass; Agent production build/lint pass with existing warnings. Agent Workspace local-20261004121358 deployed with a Ready rollout and matching digest. Live hold/resume audio verification remains pending; poutine-poc unchanged.

**2026-10-04 (Voice opens by default, deployed locally):** Agent Workspace now opens the left Voice panel by default for voice-enabled logins, including when voice initialization completes after the layout mounts. Voice-disabled sessions reserve no panel space; agents can still close/reopen it from the sidebar. Agent Workspace `local-20261004115603` is deployed with a Ready rollout and matching image digest. Production build/lint pass with existing warnings; authenticated login presentation has not been exercised. The user confirmed the preceding manual outbound call fix is working; two-way audio was not separately confirmed. poutine-poc unchanged.

**2026-10-04 (outbound setup and carrier media fix, deployed locally):** User verification confirms denied entered digits are blocked, but allowed calls exposed an inbound setup leg and ended immediately. FreeSWITCH logs show the carrier returned SIP 488 after receiving Opus/video SDP. Manual originates now constrain media to audio-only PCMU and include a unique SIP setup header. Agent Workspace matches that header to the authenticated REST reply, automatically answers the matching setup leg and presents it as Outbound; unrelated inbound calls are never auto-answered, and cancelled setup legs are rejected. Deployed Voice Media Gateway `local-20261004114730` and Agent Workspace `local-20261004114744`, with Ready rollouts and matching image digests. Go build/vet, focused gateway tests, Agent build/lint, four setup race/cancellation tests and five transfer-client tests pass (existing lint/bundle warnings). Local FreeSWITCH was recreated with its generated Compose override preserved and a module configuration disabling legacy mod_signalwire; saved configuration/adoption storage remain. Expected tenant gateway mounts and voip.ms REGED were verified; Voice Gateway reconnected to ESL. No call was placed by the agent; successful outbound carrier connection/audio still needs user verification. poutine-poc is unchanged.

**2026-10-04 (manual-call route and FreeSWITCH restored locally):** Diagnosed authenticated manual-call POSTs returning 404: the newer Agent UI called a route absent from deployed API Gateway. Deployed API Gateway `local-20261004112715` and Voice Media Gateway `local-20261004112618`, with matching running image digests and Ready rollouts. Restored the live voice provider from SignalWire to FreeSWITCH, preserving SignalWire credentials; Voice Media Gateway confirms ESL connected. Agent Presence restarted to refresh API Gateway's ticket key. Sys Admin Hosted > SignalWire now reads the actual provider/rollout status and can disable hosted voice by selecting FreeSWITCH; it does not delete saved hosts or credentials. Sys Admin frontend `local-20261004113155` and rebuilt Compose backend are deployed with verified image identity, HTTP 200, authenticated provider status/disable 200 and unauthenticated status 401. Six isolated backend tests, Node syntax checks and Sys Admin build/lint pass (existing lint warnings and backend npm audit findings: 5 moderate, 4 critical). One Dial Plan and one group assignment exist; actual user coverage and live-call behavior remain unverified. No call was placed by the agent. poutine-poc is unchanged; narrow provider RBAC is added in source for its service account but not deployed there.

**2026-10-04 (Voice sidebar and persistent controls deployed locally):** Agent Workspace updated through `scripts/update-local.ps1` to `local-20261004111234`. Rollout is Ready with one updated/available replica; built/running digest matches `sha256:cb64051834b8890feee1123bde95e6c43afc1c1c800c567d77a7bed0ca0889b8`. Voice-enabled users open the softphone from the left sidebar, and Hold/Mute/Transfer/End remain visible while idle. Voice, voicemail and queue-callback interactions include the same controls, disabled until connected and during wrap-up. Container production build, lint and five transfer-client checks pass with existing warnings. Live call/browser behavior remains unverified; poutine-poc unchanged.

**2026-10-04 (Voice navigation and persistent controls, source only):** Voice-enabled sessions now show a Voice option in the left sidebar, opening/closing the softphone section to the left of the work area. It starts closed; hiding it preserves the voice session and incoming ringtone, and the sidebar marks incoming calls. Softphone Hold/Mute/Transfer/End buttons stay visible and disabled without an applicable call or during handoff. Interactions now shows the shared controls for voice, voicemail and queue-callback tasks, including disabled controls in wrap-up or before a return call connects. Permissions and ACD transfer paths are unchanged. Production build/lint and existing transfer-client tests pass; live call/browser verification remains pending.

**2026-10-04 (integrated voice and ACD controls deployed locally):** Agent Workspace deployed through `scripts/update-local.ps1` as `ccaas/agent-workspace:local-20261004104050`. Rollout completed with one updated/Ready/available replica. Running image digest matched the built digest `sha256:b95d276dad5633836b40e38044fea3ac32b7bf22fb1f3a76658e03aa35ebff07`; local HTTP root returned 200. Includes the persistent Voice section, shared ACD mute/hold/end controls and cold agent/queue transfer UI. Production container build passed with the existing bundle-size warning. Authenticated browser interactions and live calls remain unverified; poutine-poc was not updated.

**ACD voice controls (source only, 2026-10-04):** Active voice interactions show labeled Hold/Resume (`call.hold`), Mute/Unmute and End call using the same media state as the Voice rail. Cold transfer to an agent username or queue uses `POST /v1/tasks/{task_id}/transfer/cold`; queue selection reads `GET /v1/admin/queues` and requires `call.transfer.queue.cold`. Media Gateway preserves the caller before disconnecting the originating agent. Warm consultation, conference and recording are unavailable; hosted ACD transfer is disabled. Build/lint and `node scripts/agent-call-controls.test.mjs` (from the repository root) passed. No deployment or live call verification.

**Integrated voice (source only, 2026-10-04):** Logging in with voice enabled shows a persistent Voice section beside the work area (above it on narrower screens), available on every workspace page. It replaces the floating softphone with labeled call controls and an expandable dialing/DTMF keypad. Existing voice providers, manual-call authorization, incoming answer/reject, mute, hold permission checks, SIP transfer, call duration and recovery behavior are preserved. Build/lint passed; deployment, browser interaction and real-call verification are pending.

**Manual dialing (source stage 2026-10-02):** the Voice Panel submits exact
entered digits to `POST /v1/voice/manual-calls` and shows the server's denial
message. On approval, the FreeSWITCH Agent extension rings; the Agent answers
the setup leg to dial the destination. The selected country code is applied
only after Dial Plan matching. Rollout and actual SIP verification are pending.

**Permissions (2026-10-02):** the workspace fetches the signed-in user's
effective grants from Tenant & Identity. `call.hold` enables both Hold and
Resume for the WebRTC phone. Task Router enforces separate warm/cold queue
transfer grants, though the ACD queue-transfer UI is not wired yet. The SIP
hold control is browser-gated only; see `GAPS.md`.

Unified Agent + Supervisor product UI for ProjectPoutine. React + Vite +
Tailwind CSS v4. RBAC-gated by the session JWT's `roles` claim — see
`ARCHITECTURE_FLOW.md` §4.5 in the repo root for the full architecture
writeup and `GAPS.md`'s "Agent Workspace UI — call control APIs" entry for
what's mocked vs. real.

Not `admin-ui`/`agent-app` — those are a separate developer's smaller
testing tools. This is the real product surface.

## Run it

```bash
npm install
npm run dev:all   # starts Vite (5173/5174) + the local mock backend (4100) together
```

Or separately: `npm run dev` (frontend only) and `npm run dev:mock` (mock
REST + WebSocket backend only).

Login accepts any Tenant ID / username / password against the mock
server — it returns a fixed demo agent (`roles: ["agent"]`) regardless of
what you type. Against a REAL backend, Tenant ID must be a real tenant's
UUID (`GET /v1/tenants` lists them) — Login requires it today because
usernames are only unique per-tenant, not globally; see `GAPS.md`'s
"Login requires tenant_id" entry for what a tenant-less login would need
and why it isn't built yet. Once "Available" with a channel toggled
ready, the mock server randomly offers a reservation every ~9s so you can
exercise the full accept → active → wrap up →
disposition → complete flow.

To see the Supervisor-only nav items (Team View / Real-time Queues /
Recording Search), edit `src/mock-server/server.ts`'s login handler to
return `roles: ['Agent', 'Supervisor']`.

## Pointing at a real backend

Copy `.env.example` to `.env.local` and set `VITE_API_BASE_URL` /
`VITE_WS_BASE_URL` to a real API Gateway. No code changes needed — every
call in `src/services/*Api.ts` and `src/services/presenceSocket.ts` already
uses the real route paths and request/response shapes documented in
`ARCHITECTURE_FLOW.md` §1.1/§4.1.

## Structure

- `src/services/` — API clients (real contract shapes) + the real
  WebSocket ticket-flow client (`presenceSocket.ts`)
- `src/context/` — Auth, Theme, and AgentState (status/capacity/
  reservation/task) providers
- `src/hooks/usePermissions.ts` — workspace-role mapping plus live effective call permissions from Tenant & Identity
- `src/components/` — layout, header (status/channel/theme), sidebar
  (RBAC-filtered nav), interaction panel + call controls
- `src/mock-server/` — local Express + `ws` server standing in for API
  Gateway + Agent & Presence Service during development

## Containers

`Dockerfile` (poutine-poc) / `Dockerfile.local-dev` (Docker Desktop K8s)
multi-stage build (`npm run build` → static `dist/`) into
`nginx:1.27-alpine`, same pattern as `admin-ui`/`agent-app` — see
`ARCHITECTURE_FLOW.md` §4.5 and `deploy/k8s/agent-workspace/`. The
container never includes `src/mock-server` (only `dist/` is copied in) —
nginx proxies `/v1/` and `/ws` straight to the real `api-gateway-svc`, no
mock backend involved once deployed. Build/deploy loop is the same as
every other service — see `HOW_TO_UPDATE_A_SERVICE.md`, swapping in
`agent-workspace` for `{name}`.

## Wrap-up codes per task (2026-10-22; enforced by the API 2026-10-22)

The Wrap Up panel asks `GET /v1/tasks/{taskId}/dispositions` (`agentApi.listTaskDispositions`) for the codes THIS task offers: every active code unless Disposition Groups (its queue, campaign, Enqueue step, the interaction's `system.disposition_group` list) or its own `system.disposition_list` list narrow it. The panel shows EXACTLY the server's answer - nothing while it loads, and nothing (with a note) if it cannot be read or the interaction offers none, in which case the agent can still complete without a code - because the API now refuses any code the task does not offer (CLAUDE.md Rule 21).

## Call Later (2026-10-06; reworked 2026-10-14, deployed locally)

**2026-10-14:** the control is HIDDEN by default while the call is live (a one-line "Call Later · Attempt N of M · Show" header; it opens by itself in wrap-up) and offers **"Call later (30 minutes)"** (the resolved default) plus **"Call at…"** (a clock-time picker with quick picks) whenever the agent holds `call.callback.choose_call_later_time` — that permission alone is enough now (`qcb_agent_custom_time_enabled` defaults ON; an admin can switch it off). The **Why** is the queue's Callback Defer Reasons (required when the queue has any); "Other (type your own)…" appears with `call.callback.defer_free_text_reason`; "Add a callback note…" with `call.callback.add_note`. `CallbackHistory` shows the next agent why the callback was paused before and the note; `CallbackNotices` explains a callback that left the screen without a click (customer did not answer / system fault). All of it is decided by `GET /v1/tasks/{id}/defer-options`, never client-side. `agent_docs/ARCHITECTURE_QCB.md` §6a/§6b.

Queue-callback tasks (`metadata.callback_number`, Active/WrapUp) show a Call Later control (`CallLaterControl.tsx`): the default time, "Attempt N of M" and whether this agent may pick their own time all come from `GET /v1/tasks/{id}/defer-options` (permission `call.callback.choose_call_later_time` AND the `qcb_agent_custom_time_enabled` setting, decided server-side); `POST /v1/tasks/{id}/defer` pauses the callback and releases the agent. The `task.deferred` WebSocket event removes the task (it also fires on automatic deferral). `agent_docs/ARCHITECTURE_QCB.md` §8.

## History tab (2026-09-29)

`/history` lists every task the logged-in agent **handled** (accepted) in the
last 30 days, newest first, from Historical Reporting (`ListInteractions` with
`handledByAgentId`). Range dropdown: Current Session (since login), Today,
Yesterday, This Week (Sunday-start), Last Week, Custom (date-time pickers) — all
in the browser's local time zone. Filters: task type, queue, disposition.
Columns: started, task type, queue, handle/wrap time, disposition, outcome
(Completed / In progress / Transferred out / Transferred in). Click a row for the
full timeline, wait/SLA, transfer links and — for chat/sms/email — the stored
transcript with .txt/.csv download. See `ARCHITECTURE_FLOW.md` §4.5.1.

## Not yet done

- Performance / Team View / Real-time Queues / Recording Search
  are stub pages, not wired to real data.
- Warm voice consultation, conference and recording controls remain unimplemented.
  Hold/Mute use the live browser session; cold ACD transfer uses Task Router.

## Application access (2026-09-20)

> **Superseded 2026-10-02 — workspace access is now a permission.** Signing into a workspace requires `workspace.agent`, `workspace.supervisor`, `workspace.reporting`, or `workspace.admin` (or the Full Admin `workspace.*` master grant), assigned through permission groups or individual grants (Workspace Access section of the permission selector). The per-user roles field no longer grants application access, `UpdateUser.application_access` is retired (returns `FailedPrecondition`), and the Users page no longer has Application access checkboxes. The token still carries only the single selected role. 

Login requires the stored `agent` role. Admin Workspace's New user form
can grant Supervisor, Agent, and Admin independently; CURD is separate.
Existing accounts keep their roles. Workspace sessions carry only the selected
role, so users with multiple grants get the appropriate WebSocket stream.
See [Tenant Identity](../services/tenant-identity/README.md#application-access-2026-09-20)
for the login contract and compatibility details. Deployed to local Docker Desktop
2026-09-21; physical poutine-poc not updated.

## Conversation threads (2026-09-29)

Chat and SMS tasks render through one channel-neutral component,
`src/components/conversation/ConversationThread.tsx`, driven by a
`ConversationSource` (`src/types/conversation.ts`). Each channel supplies a
small adapter hook: `useChatConversation` (history via `/v1/chat/messages`, live
customer messages/typing from the presence WebSocket's `chat.message`/
`chat.typing` events via `AgentStateContext.subscribeEvents`) and
`useSmsConversation` (polling). A future threaded channel implements the same
interface and inherits timestamps, the typing indicator and the composer. The
mock server does not simulate chat events.

## Email threads (2026-09-30, Email Milestone 3)

`src/components/interaction/EmailThread.tsx` renders an email Task (`taskType === 'email'`) in `InteractionPanel` over the channel-neutral `ConversationThread`; the adapter `src/hooks/useEmailConversation.ts` polls `GET /v1/email/thread?taskId=` every 4s (both directions, oldest first; a `Subject:` line is shown when the subject changes) and sends via `POST /v1/email/reply` (`src/services/emailApi.ts`) — the server chooses the recipient, subject and threading headers, and a failure is shown in the composer with the draft kept. Replies are enabled only for mailboxes whose Email Configuration has an SMTP port. Not mocked in `mock-server/`.

## Sound Alerts (2026-09-30)

Settings gear → **Sound Alerts** opens a slide-out (`components/sound/SoundAlertsPanel.tsx`)
with one row per task type from `GET /v1/admin/task-types` (falls back to
voice/chat/email/sms): a sound dropdown (None + 8 synthesized effects in
`services/soundAlerts.ts`) and a preview button. Choices persist in localStorage per
tenant+user. `context/SoundAlertsContext.tsx` plays the chosen sound once when a
non-voice task is offered; voice instead re-plays its sound every 3 s while a SIP call is
ringing (`hooks/useRingtone.ts`, used by `VoicePanel`) — this replaces the old fixed
ringtone. Audio unlocks on the first click/keypress (browser autoplay policy).

## Login Messages (2026-10-26)

`components/loginMessage/LoginMessageGate.tsx` calls `GET /v1/me/login-messages` right after sign-in and shows the agent any messages addressed to them in one window, with who wrote each; **OK** dismisses it for the session. It sits under the reservation offers so a call can always be answered. Agents see only the text, author and date: never the tags, audience or history. A message its writer made dismissible also has its own **Dismiss** button: the server remembers it for that agent (`POST /v1/me/login-messages/{id}/dismiss`), so the message is not shown again at any later sign-in (until it is edited); it leaves the window only after the server accepted the dismissal.

## New text (2026-10-27)

`/new-text` (sidebar entry **New text**) lets an agent text a customer outside any queue interaction: choose one of the company's text numbers (From), type the customer's number (To, digits only) and the message (up to 1600 characters), then **Send text** in the bar fixed to the bottom of the window. Shown and routed only with the permission **Can Send a New Text** (`sms.send_new`); the server checks it on every call and gives its own message when it refuses. The text is recorded as sent by that agent with no interaction; if the customer replies, the reply arrives as a new interaction through the usual routing. The outcome (a refusal, or "Sent") is shown in that same fixed bar so it is never below the fold of a short window. Files: `src/pages/NewTextPage.tsx`, `src/services/composeSmsApi.ts`. Found in a browser check: `RequirePermission` used to redirect a permitted user home before their grants had been read (the hook started empty), so a grant-based route could never be opened; `usePermissions` now reports `ready` and the guard waits for it (`scripts/agent-new-text.test.mjs` pins it).

**2026-10-29 (Custom Information panel):** an interaction the agent is handling (Active or Wrap Up) shows a **Custom Information** panel (`components/interaction/CustomInformationPanel.tsx`, `services/customInformationApi.ts`) when the campaign has Custom Information with something to show: the reported variables the administrator chose, under their names, in their order. A row the agent cannot change is plain text and appears once it has a value; a row they can change shows its control (a text or whole-number box, Yes/No buttons, a list) with Save, Cancel and Clear, and "Saving...", "Saved" or the server's own refusal beside it. It refreshes every 8 seconds without overwriting a row being edited. Task Router decides everything (`GET/POST /v1/tasks/{task_id}/custom-information`; changing needs "Can Change Custom Information"); see `agent_docs/ARCHITECTURE_CUSTOMINFO.md` section 17.

## Custom buttons and notification banners (2026-11-05)

`widgets/AgentButtonWidget.tsx` and `widgets/NotificationBannerWidget.tsx` render the per-definition layout sections (a button the person does not hold renders nothing). A press posts `{taskId}` and shows each step's result; a page the press returns is opened with `noopener,noreferrer` in a window reserved inside the click. `context/AgentButtonsContext.tsx` loads `GET /v1/me/agent-buttons`; `services/bannerSignal.ts` re-reads `GET /v1/me/agent-banners` on a `banner.update` frame. See `agent_docs/ARCHITECTURE_AGENTBUTTONS.md`.

## My Quality (2026-11-07)

`pages/MyQualityPage.tsx` (`/my-quality`, `/my-quality/:evaluationId`, only with `quality.my_evaluations.view`, "Can See My Quality Evaluations"; a menu entry "My Quality" and the `my_quality` menu screen for layouts with an explicit menu): the evaluations Quality Management shared with the signed-in agent - the score, the form it was scored on, their answers with the evaluator's comments, the notes with their time in the call and the verdict - and, with `quality.my_evaluations.dispute`, **Send dispute** (a written reason; one open at a time; the company limit decides how many in all) and **Withdraw my dispute**, with the resolver's reply shown once answered. Calls `GET /v1/quality/my/evaluations[/{id}]`, `POST .../dispute`, `POST .../withdraw-dispute` (`services/myQualityApi.ts`); display helpers in `services/myQualityFormat.ts` (`scripts/quality-feedback-format.test.mjs`). The agent is identified by the service from their own user; nothing in the request names them. No recording or conversation is offered here.

The same page opens with **What I was asked to work on** (2026-11-07, coaching follow-ups; shown with `quality.my_coaching.view`, "Can See My Coaching Follow-ups"): the follow-ups a coach addressed to the signed-in agent, open ones first, each with its details, due date and who asked; with `quality.my_coaching.update` the agent can press **I have seen this** and **Mark done** (an optional note). Calls `GET /v1/quality/my/coaching`, `POST .../{id}/acknowledge`, `POST .../{id}/complete` (`services/myQualityApi.ts`). The evaluations table below it needs `quality.my_evaluations.view`, so an agent can hold either permission; the menu entry and the route accept either (`RequirePermission anyOf`).

## Contact directories (2026-11-06)

The **Contacts** page (`pages/ContactsPage.tsx`) shows a tab per source the person's layout gives them (`GET /v1/me/contact-sources`): **My contacts**, each directory by name and the **Company directory** unless the layout hides it. With more than one tab a **Search all directories** checkbox (on by default) makes a search look through every tab at once, each result naming its directory; unticked, it searches the tab shown. Only the personal tab adds, changes or removes. The Phone's contact picker has the same sources as chips (**All** by default, which searches every source) and shows the directory's name beside each contact. What is visible is decided by the server from the layout (never the person's own arrangement), so a tab cannot be forced by editing a request. Design: `agent_docs/ARCHITECTURE_CONTACTS.md` section 8.
