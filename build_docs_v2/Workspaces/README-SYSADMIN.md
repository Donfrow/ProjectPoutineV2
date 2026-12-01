# sysadmin_workspace

This README records V1 behavior. For current V2 availability and the intended workspace layout, see the [V2 handoff](../V2_HANDOFF.md#implemented-and-verified) and [workspace plan](../V2_IMPLEMENTATION_PLAN.md#workspace-experience).

**2026-11-06 Custom API (source only):** named digital channels now support authenticated JSON webhook intake and guarded HTTPS JSON replies, tagged Admin setup and generic Agent threads. Enqueue hides unconfigured API task types; channel IDs keep last-agent history separate. The existing Custom Channels entitlement and thirteen custom_api.* CURD limits apply. No deployment or real-provider verification. See the repository guide `agent_docs/ARCHITECTURE_CUSTOM_API.md` for the protocol and migration/adoption requirements.

**2026-11-06 channel enablement (source only; not deployed):** CURD tenant channel controls and tenant-filtered Enqueue choices are described in [ARCHITECTURE_CHANNELS](../agent_docs/ARCHITECTURE_CHANNELS.md). Unconfigured channels are hidden from Enqueue.

**Deployment update 2026-11-05:** these security/catalog corrections are now deployed to local Docker Desktop, with verified image identities, migration 047, all 27 limits and 21 passing API checks. All Go JWT consumers were rebuilt. Earlier source-only status below describes the implementation checkpoint. Physical-cluster, browser, real-call and load/failover verification remain open. [Receipt](../DEPLOY_LAYOUT_SECURITY_2026-11-05.md).


## Tenant limits (2026-11-04, source only)

Tenants > Limits is a catalog-driven area/search editor with exact byte units, per-field defaults/resets and visible Save/Cancel. GET `/api/tenants/:tenantId/limits` reads definitions/effective values; PATCH `/api/tenants/:tenantId/size-limits` sends `{limits,resetKeys,expectedRevision}` through API Gateway as the tenant SERVICE token. The revision is a decimal string. Stale edits return 409 and retain the draft. The old POST limits route remains for compatibility. See [policy](../agent_docs/ARCHITECTURE_TENANT_LIMITS.md).

**2026-11-03 (layout template limit):** Tenants > **Limits** has a fifth field, **Layout templates allowed** (`maxLayouts`, default 50, 0 allowed, no ceiling): how many layout templates the tenant's administrators and supervisors may have at once. The backend route accepts it as OPTIONAL (left out = unchanged), so a page that predates it cannot zero it. The tenant's own administrators see "N of M" on the Layouts page and can never raise it. Rebuilt and redeployed locally: the frontend through `./scripts/update-local.ps1 -Name sysadmin_workspace` (note the underscore), the backend through its Compose service.

**2026-11-03 (the FreeSWITCH-link screens are back):** the sidebar has **Extensions**, **TTS Engine Config** and a **FreeSWITCH** section (**Dashboard**, **Active Calls**, **Event Stream**) again (`pages/ExtensionsPage.tsx`, `TtsConfigPage.tsx`, `DashboardPage.tsx`, `ActiveCallsPage.tsx`, `EventStreamPage.tsx`). They need a FreeSWITCH linked to the System Admin API and say so when none is. The Event Stream opens a WebSocket with a one-use, 30-second ticket (`POST /api/events/ticket`, then `/ws/events?ticket=`) instead of the old open socket; this app's nginx proxies `/ws/`. The TTS key box is write-only (shows only whether a key is set and its last four characters). Redeploy: `./scripts/update-local.ps1 -Name sysadmin_workspace` (frontend) and `-Name sysadmin-api` (backend).

**2026-11-03 (CURD's backend moved to a standard Deployment):** the backend (`backend/`) is now the ccaas-dev Deployment `sysadmin-api` (Service `sysadmin-api-svc`; `deploy/k8s/sysadmin-api/`; `./scripts/update-local.ps1 -Name sysadmin-api`) instead of the `freeswitch-gui` service in the FreeSWITCH compose stack, and the FreeSWITCH link (`ESL_HOST`/`ESL_PORT`/`ESL_PASSWORD`) is optional configuration. This app's nginx proxies `/api/` to `sysadmin-api-svc` locally. `FreeswitchGUI/` was deleted (its Active Calls, Dashboard, ESL Event Stream, Extensions and TTS Engine Config screens were rebuilt here the same day, see above). poutine-poc unchanged.

**2026-10-06 (tenant deactivate/delete, favicon, deployed locally and verified with a throwaway tenant):** The Tenants tab can **Deactivate** a tenant (its users cannot sign in; its SIP domain is taken down), **Reactivate** it, and **Delete** it once deactivated (typed-name confirmation; removes the tenant's data in every service and its SIP-domain records, permanently). The backend routes are `POST /api/tenants/:id/deactivate`, `POST /api/tenants/:id/reactivate` and `DELETE /api/tenants/:id`; each mints a service token for the tenant (`serviceToken.js`) because Tenant & Identity accepts these only from a service token for that tenant. `DELETE` refuses unless the tenant is deactivated and its SIP domain is already down, and a retry after a half-finished delete converges. The poutine favicon (`public/favicon.svg`) was referenced by `index.html` but never shipped in this app; added. **Select several at once:** each table on the Tenants tab has a checkbox per row, a header checkbox, and **Select all (N)** / **Deselect all** buttons (they act on the rows currently shown, so a search narrows what "all" means), and you can still tick or untick single rows. Once any are ticked the table offers **Deactivate selected** (active tenants) or **Reactivate selected** / **Delete selected** (inactive ones). Deactivate and reactivate ask once; bulk delete lists the tenants and needs `delete N tenants` typed. They run one tenant at a time with a progress bar, a failure does not stop the rest, every failure is listed by name, and the ones that failed stay selected so you can retry just them. `serviceToken.js` retries a gRPC `UNAVAILABLE` (the first call over a fresh channel can fail while it connects). Backend tests: `backend/tenantLifecycle.test.js`, `backend/serviceToken.test.js`. Deploying the backend locally: `docker build -t freeswitch-gui:local .` in `backend/`, then `docker compose -f local-freeswitch/docker-compose.yml up -d --no-deps --force-recreate freeswitch-gui` (the compose service has no `build:`, so `up --build` alone does NOT pick up code changes).

**2026-10-04 (legacy SignalWire disabled locally):** Compose now mounts `conf/autoload_configs/modules.conf.xml`, preserving the stock module list except that mod_signalwire is commented out. Its adoption storage and signalwire.conf.xml are retained. FreeSWITCH was recreated from this directory with the generated override automatically merged; the tenant gateway mount remains, voip.ms is REGED, mod_signalwire reports absent, no SignalWire Sofia gateway is present, and both CURD and Voice Gateway are ESL-connected. Hosted provider selection separately reports FreeSWITCH/Ready. This change applies to the local instance; poutine-poc was not changed. To enable the legacy connector later, explicitly restore the module load and recreate FreeSWITCH; the hosted provider selector does not control it.

**2026-10-04 (manual-call route and FreeSWITCH restored locally):** Diagnosed authenticated manual-call POSTs returning 404: the newer Agent UI called a route absent from deployed API Gateway. Deployed API Gateway `local-20261004112715` and Voice Media Gateway `local-20261004112618`, with matching running image digests and Ready rollouts. Restored the live voice provider from SignalWire to FreeSWITCH, preserving SignalWire credentials; Voice Media Gateway confirms ESL connected. Agent Presence restarted to refresh API Gateway's ticket key. Sys Admin Hosted > SignalWire now reads the actual provider/rollout status and can disable hosted voice by selecting FreeSWITCH; it does not delete saved hosts or credentials. Sys Admin frontend `local-20261004113155` and rebuilt Compose backend are deployed with verified image identity, HTTP 200, authenticated provider status/disable 200 and unauthenticated status 401. Six isolated backend tests, Node syntax checks and Sys Admin build/lint pass (existing lint warnings and backend npm audit findings: 5 moderate, 4 critical). One Dial Plan and one group assignment exist; actual user coverage and live-call behavior remain unverified. No call was placed by the agent. poutine-poc is unchanged; narrow provider RBAC is added in source for its service account but not deployed there.

The System Admin workspace — CURD's new frontend. Where tenants get
created, SIP trunks get set up and assigned, and DIDs/SMS numbers get
assigned to tenants. Once a number is assigned here, all routing for it
is configured in Admin Workspace → Routing — this app only owns the
tenant/SIP-domain/trunk/DID provisioning side. Product name "CURD" is
retained even though the folder is `sysadmin_workspace`. React + Vite +
Tailwind CSS v4, mirroring `admin-workspace`/`agent-workspace`/
`supervisor-workspace`'s structure and deploy pattern. See
`ARCHITECTURE_FLOW.md` §4.9 for the full architecture writeup and
`FREESWITCH_CONFIG_MODEL.md` for the underlying SIP domain/extension/DID/
gateway config model.

This directory has two independently-deployed pieces (see
`DEPLOY_TARGETS.md`'s CURD rows):

- **This root** — the frontend, a normal Vite SPA container, deployed via
  `./scripts/update-local.ps1 -Name sysadmin_workspace` like every other
  workspace app.
- **`backend/`** — CURD's Express/k8s API (moved from `FreeswitchGUI/
  server/` 2026-09-30, not rewritten — see `backend/README.md`), which
  does NOT go through `update-local.ps1`: it has its own bespoke deploy
  path on both targets (a Docker-Desktop `docker-compose` service, a
  hostNetwork-pinned Deployment on poutine-poc), since it needs a mounted
  kubeconfig and direct ESL access to FreeSWITCH that don't fit the
  standard Deployment model every other workspace app uses.

## What it does

1. **Tenants** (`pages/TenantsPage.tsx`, the landing page) — every ACD
   tenant, cross-referenced against CURD's clients so it's immediately
   visible which tenants still need a SIP domain linked (a tenant created
   through the wizard but stopped before step 3, or created any other
   way, still shows up here — unlike Clients, which only ever lists
   tenants that already have one). "Link SIP domain" on an unlinked
   tenant opens the same registration form the wizard's step 3 uses,
   without going through the rest of the wizard again.
2. **New Tenant** (`pages/TenantWizardPage.tsx`) — create a tenant (with a
   unique login subdomain), its first user, a linked SIP domain
   ("client"), a trunk, and a DID, in one guided flow. Each step after
   the first two is independently skippable. Does NOT double as the
   landing page — login always lands on Tenants.
3. **SIP Domains** (`pages/ClientsPage.tsx`, route `/clients` — CURD's
   internal term for this record is "client", kept in code/URLs but not
   in the nav label since it read as unrelated to "Tenants" in practice)
   — the per-domain management surface: every client, its trunks
   (add/edit/enable/disable/delete) and DIDs (add/edit/delete), plus
   creating a new one directly (without the full wizard) and deleting one.
4. **Trunks** (`pages/TrunksPage.tsx`) — every SIP trunk (the actual
   vendor connection — username/password/realm/proxy registered to a
   real carrier, e.g. "voip.ms Montreal") across every SIP domain, one
   sortable table (click a column header). Distinct from "Providers"
   (below), which is just a name list with no functional role.
5. **DIDs** (`pages/DidsPage.tsx`) — every phone number across every SIP
   domain in one list, since drilling into each SIP domain individually
   to see numbers doesn't scale. Add/edit/delete still goes through the
   owning client (a DID always belongs to exactly one), this page just
   removes the need to open it first.
6. **Outbound Dial Plan** (`pages/DialPlanPage.tsx`) — every outbound PSTN routing
   rule (`outboundRoutes`) across every SIP domain, same aggregate-view
   shape as DIDs, add/edit/delete. Raw regex pattern entry only — the old
   CURD UI's dial-pattern-notation compiler (`+1519XXXXXXX` style, see
   `backend/dialplanPattern.js`) isn't ported to a form here yet.
7. **Extensions** (`pages/ExtensionsPage.tsx`) — SIP extensions grouped by SIP domain (each tenant's own, plus the legacy shared `default` domain), with live registration (registered / offline / unknown). Add, edit (the number is locked; Save is green and enabled only after a change) and delete. A NEW extension makes FreeSWITCH restart its container; editing only reloads configuration, and the page says which.
8. **TTS Engine Config** (`pages/TtsConfigPage.tsx`) — the Google Cloud TTS API key Media Library uses; write-only (never shown once saved).
9. **Dashboard / Active Calls / Event Stream** (the **FreeSWITCH** sidebar section; `DashboardPage.tsx`, `ActiveCallsPage.tsx`, `EventStreamPage.tsx`) — the linked FreeSWITCH live: link and Event Socket state, pod (Kubernetes deployments only), registered phones, trunk/Sofia status; every live call across all tenants (hang up asks first, hold, transfer); the raw event stream with a find box (`*` matches anything), pause and clear.
10. **Providers** (`pages/ProvidersPage.tsx`, reachable at `/providers`,
   deliberately NOT in the sidebar — see Shell.tsx's own comment) — the
   flat, platform-wide carrier name list (e.g. "voip.ms") the SIP-domain
   form offers as a dropdown. No functional role of its own; Trunks
   (above) is the real vendor connection. Add/rename/delete.

## Run it

```bash
npm install
npm run dev
```

Needs the backend running and reachable — see `backend/README.md`. For
`npm run dev`, set `VITE_API_BASE_URL` in `.env.local` (copy from
`.env.example`) to that backend's address.

## Auth

No tenant, no per-operator login — just the backend's shared
`SYSADMIN_API_SECRET` (see `backend/authMiddleware.js`), entered once on
`LoginPage.tsx` and held in `sessionStorage` for the tab's lifetime. This
is a deliberate stand-in, not real per-operator auth/audit — see
`GAPS.md`.

## Structure

- `src/services/api.ts` — every backend call goes through here so the
  bearer token is never forgotten at a new call site.
- `src/services/curdApi.ts` — clients/trunks/DIDs/providers CRUD.
- `src/services/tenantApi.ts` — tenant/first-user creation, via the
  backend's own passthrough (`backend/routes/tenants.js`) to
  tenant-identity.
- `src/services/secretStore.ts` — the shared-secret session (see Auth
  above).
- `src/context/AuthContext.tsx` — login/logout against the secret.
- `src/pages/` — `LoginPage`, `TenantsPage` (landing), `TenantWizardPage`,
  `ClientsPage` (SIP Domains), `TrunksPage`, `DidsPage`, `DialPlanPage`,
  `ProvidersPage` (not in nav).
- `src/components/forms/` — `TrunkForm`/`DidForm`/`OutboundRouteForm`,
  shared create-or-edit forms used by both the per-SIP-domain nested
  sections (ClientsPage) and the cross-domain aggregate pages.
- `src/components/layout/Shell.tsx` — sidebar nav.

## Containers

`Dockerfile` (poutine-poc) / `Dockerfile.local-dev` (Docker Desktop K8s)
multi-stage build (`npm run build` -> static `dist/`) into
`nginx:1.27-alpine`, proxying `/api/` to the backend (see
`nginx.conf`/`nginx.local-dev.conf`) — same pattern as every other
workspace app, swapping `/v1/` → api-gateway for `/api/` → this app's own
backend. `backend/` and `k8s/` are excluded from this image's build
context (`.dockerignore`) — they're a separate deployable.

## Not yet done

- No Extensions, TTS Config, Dashboard, or Calls pages yet — CURD's old
  `FreeswitchGUI/public/` vanilla-JS UI still has those; kept temporarily
  as reference until ported here. See `GAPS.md`.
- Outbound Dial Plan's route form only takes a raw regex pattern — the dial-
  pattern-notation compiler (`+1519XXXXXXX` style) isn't ported to a form.
- `authMiddleware.js`'s shared secret is a stand-in, not real
  per-operator auth — see `GAPS.md`.

## Dead Letters page (added 2026-10-14)

`/dead-letters` lists events the platform event bus set aside after a service failed them repeatedly (the `EVENTBUS_DEAD_LETTER` JetStream stream, `pkg/eventbus`), shows a red count in the sidebar, and lets an operator inspect, replay (aimed at the consumer that gave up) or discard each. The backend (`routes/deadLetters.js`) runs the Go `deadletter --json` tool baked into its image (`cmd/deadletter`; all replay rules live in `pkg/eventbus`, none in Node) against `NATS_URL` (`nats://host.docker.internal:4222` in `local-freeswitch/docker-compose.yml`); without `NATS_URL` the page reports 503. Replay all / Discard all are there too, and every replay/discard is appended to `sysadmin_audit_log`. Platform-operator only - the payloads belong to tenants. See `ARCHITECTURE_FLOW.md` 4.9.1.


**2026-11-05 limits follow-up (source only):** the catalog now has 27 definitions, including layout input records, JSON processing tokens and import cleanup notes. Numeric inputs preserve malformed text and reject it with a validation message; `1.5`, `-1` and `1e3` are never silently converted into different integer limits. Shared `jwtauth` fixes require coordinated Go-service rebuilds. See [security verification](../FIXES_LAYOUT_SECURITY_2026-11-05.md).
