# Local V2 deployment acceptance for 3.36–3.58

On December 22, 2026, the active System and tenant services passed the [recorded checks](../../build_docs_v2/evidence/acceptance-3.36-3.58/result.json) on k3d-projectpoutine-v2-dev. Six of the nine missing routes in the [baseline](DeploymentVerification.md) now require authentication and passed signed-in tests. Agent email read, email reply and tools still returned 404.

## Installed results

See the [subsequent automated recheck](DeploymentRecheck.md) for the direct Chrome certificate failure, and the [human test checklist](../../build_docs_v2/HUMAN_REQUIRED_TESTS.md) for outstanding user observations.

| Milestone | Scope exercised | Remaining limits |
| --- | --- | --- |
| 3.36 | UTC booking preview | No scheduled call or delivery |
| 3.37 | Queue position, scoped Supervisor view, Agent offer to completion | No IVR playback |
| 3.38 | Alert preview and invalid schedule rejection | Alert tables are inert without a worker |
| 3.44 | Two completed interactions, queue visits, accepted legs and single-use CSV | Local dataset only |
| 3.45 | Signed SMS thread, duplicate, conflict, reply and STOP | Local delivery only |
| 3.50 | Workspace revocation, stale revision rejection, suspension, session purge and denied login | Reactivation tested on the restored copy only |
| 3.51 | System, Agent, Supervisor, Reporting, Quality and Admin signed in, loaded their workspace and signed out by keyboard at 390 CSS pixels | No active restore or hosted failover |
| 3.52 | Typed rows, normalization, segment grants and masked notes | API coverage |
| 3.54 | Contact permissions and scoped search | API coverage |

Chrome used a temporary profile. DevTools forwarded requests to the installed services over certificate-verified HTTPS through loopback Kubernetes forwards. The harness can forward a secure HttpOnly session cookie from Chrome's cookie store. This tests real sign-in and service responses, while direct browser ingress and native cookie transport remain separate checks. The initial anonymous session returned 401 as expected. Favicon requests returned 404.

## Open acceptance

- 3.39–3.43 require integrated recording and review, native Secure Pause, voicemail return, live intervention and appeals. The switch UID differs from the qualified baseline and five standalone enrollment launchers are absent. Voice and media stayed disabled.
- 3.46–3.49 require installed IMAP, SMTP, WhatsApp and Custom API delivery paths. No external provider was contacted.
- 3.53 and 3.55–3.58 require the deployed workflow connector, persistent Agent tools and reporting, native protected digits, reminders and survey execution. Package and isolated tests remain separate evidence.

## Change and recovery record

The team scored this limited deployment 84/100, with security 21, scalability 14, architecture 22, user experience 13 and functionality 14. A user-encrypted database backup was restored in isolation before the additive [migration](AcceptanceMigration.sql). Rehearsal covered transaction rollback, reapplication, role restrictions and legacy projections. The installed migration remains applied. Only the tenant platform received directory credentials. Both services enable lifecycle operations.

The [rollout guard](Rollout-Acceptance.cjs) replaced one service at a time, with a brief interruption to avoid concurrent writers. It restored prior images twice, first after a startup restart and later after an inconclusive HTTPS probe. The final run used bounded database startup retries and up to three read-only probe attempts. Both new pods passed with zero restarts. All ten pods were ready. The host inventory includes one pre-existing restart.

Two earlier browser runs stopped at Agent sign-in and Supervisor sign-out. The [browser harness](Accept-Browser.cjs) now checks Chrome cookies and waits for controls to settle. The final [signed-in run](Accept-Platform.cjs) passed. All three synthetic tenants remain suspended with zero sessions. Test identities, interactions and history remain for audit. Avoid legacy image rollback after thread writes. Use a compatible forward fix or separately reviewed data recovery.

Run `node deploy/local/Rollout-Acceptance.cjs verify` from the original checkout with the local journals and idle lab for read-only verification. The recorded counts cover unexpired sessions, enabled or undrained voice bindings, due callbacks, quarantine, undelivered events, queued SMS replies and pending primary SMS receipts, in order. Only quarantine was nonzero, unchanged at four. The archive field records the unchanged count and SHA-256 of 83 offered, active, wrap-up or connecting interactions. The host inventory matched the post-rollout snapshot. Repeating the signed-in run creates another retained tenant. Preserve prior journals before repeating it.
