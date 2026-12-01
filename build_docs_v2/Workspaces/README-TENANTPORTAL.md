# Tenant Portal

This README records V1 behavior. For current V2 availability and the intended workspace layout, see the [V2 handoff](../V2_HANDOFF.md#implemented-and-verified) and [workspace plan](../V2_IMPLEMENTATION_PLAN.md#workspace-experience).

The `<tenant-subdomain>.<base-host>` landing page (e.g. `acme.localhost` /
`acme.example.com`) a tenant's users reach first, before picking which
app they actually want. React + Vite + Tailwind CSS v4, deliberately the
smallest app in this repo — no router, no dashboard, no debug console.
Sibling to `admin-workspace`/`agent-workspace`/`supervisor-workspace`
(and, once it exists, `sysadmin_workspace`), but a different kind of app
from all of them: it holds no product functionality of its own, only a
login form and a set of links. See `ARCHITECTURE_FLOW.md` §4.11 for the
full architecture writeup.

## What it does

1. Resolves the tenant from its own subdomain (`src/hooks/
   useSubdomainTenant.ts` — unlike every other workspace app's identically
   named hook, this one has no app-slug label to anchor on, since it IS
   the root/no-app-label destination).
2. Shows a login form with no manual Tenant field — if the subdomain
   doesn't resolve, it shows "Unknown tenant" instead of falling back to
   one (there's no meaningful non-tenant use of this app the way the
   other workspace apps have a bare-NodePort fallback).
3. Logs in WITHOUT an `application` filter (unlike every other workspace
   app's login call — see `src/services/authApi.ts`'s doc comment), so
   the returned JWT's `roles` claim carries the user's FULL set of
   granted applications.
4. Shows a link per granted role — "Agent"/"Admin"/"Supervisor" — each
   pointing at `<tenant-subdomain>.<app-slug>.<base-host>`. Visiting one
   of those apps directly (not through here) still works on its own via
   that app's own subdomain-aware login. The Portal keeps a host-only cookie
   (`src/services/sharedSession.ts`) so sibling tenant subdomains cannot read
   it. Each tile
   (except Admin, which always needs the password) asks `POST /v1/auth/switch`
   for that workspace's token and opens `<workspace>#ccaas_handoff=<token>`;
   if that is refused it falls back to the plain link (the workspace's own
   sign-in page).

## Run it

```bash
npm install
npm run dev
```

There is no meaningful local-only login path — this app needs a real
tenant with a `subdomain` set (see `services/tenant-identity/internal/
pgstore/migrations/012_tenant_subdomain.sql`) and a resolvable
`<subdomain>.localhost` host to do anything at all. For `npm run dev`,
either edit your hosts file or reach it via the wildcard Ingress (see
`deploy/k8s/ingress/README.md`) rather than Vite's own dev-server host.

## Env vars

- `VITE_API_BASE_URL` — REST base URL, `npm run dev` only.
- `VITE_BASE_HOST` — the platform's base host suffix in production (e.g.
  `example.com`), needed so `useSubdomainTenant.ts` can tell a tenant
  subdomain apart from this app's own bare host. Not needed locally —
  any `<x>.localhost` host is recognized natively. See `.env.example` and
  `GAPS.md`'s "Tenant Portal base-host detection" entry.

## Structure

- `src/services/` — `authApi.ts` (login, no application filter),
  `subdomainApi.ts` (hostname resolution), `sessionClaims.ts`,
  `sharedSession.ts` (host-only cookie and token handoff), `config.ts`, `debugLog.ts`
  (a permanent no-op sink here — this app has no debug console)
- `src/hooks/useSubdomainTenant.ts` — root-subdomain resolution
- `src/context/AuthContext.tsx` — unlike every other workspace app's,
  does NOT gate login on a specific role
- `src/pages/` — `LoginPage`, `PortalPage` (the role-links grid)

## Containers

`Dockerfile` (poutine-poc) / `Dockerfile.local-dev` (Docker Desktop K8s)
multi-stage build (`npm run build` -> static `dist/`) into
`nginx:1.27-alpine`, same pattern as every other workspace in this repo —
see `ARCHITECTURE_FLOW.md` and `HOW_TO_UPDATE_A_SERVICE.md`, swapping in
`tenant-portal` for `{name}`. Reached in normal use through the wildcard
Ingress's catch-all rule (`deploy/k8s/ingress/`), not its own NodePort
directly.

## Not yet done

- No link to Reporting Workspace yet — that app has no subdomain-login
  wiring of its own (`useSubdomainTenant`/Ingress rule) yet; see
  `src/pages/PortalPage.tsx`'s own comment.
- `VITE_BASE_HOST` production subdomain detection is a simple suffix
  match, not configurable per-request or multi-base-host aware — see
  `GAPS.md`.
