# Local V2 verification follow-up

December 22, 2026 · [Results and skipped test names](../../build_docs_v2/evidence/acceptance-3.36-3.58/recheck.json) · [Earlier signed-in acceptance](DeploymentAcceptance.md) · [Human-required tests](../../build_docs_v2/HUMAN_REQUIRED_TESTS.md)

**Both direct Chrome login pages failed certificate trust.** Fresh headless profiles navigating through loopback service forwards to https://localhost:28443 and https://127.0.0.1:28444 returned `net::ERR_CERT_AUTHORITY_INVALID`. No credentials were submitted. The earlier successful signed-in journeys used a harness that explicitly trusts the service certificate. The machine trust store was left unchanged.

## Installed checks

The team scored the verification plan 89/100. The scope was read-only on installed V2. No new tenants, release changes, live media or provider requests were needed. No additional milestone earned full installed acceptance.

- `node deploy/local/Rollout-Acceptance.cjs verify` passed before and after. The two snapshots matched apart from timestamps. All ten pods were ready, both platform pods had zero restarts, and both service health checks returned 204. The 83-interaction fingerprint, four quarantine rows and three suspended fixtures without sessions were unchanged. The email read, reply and tools routes still returned 404.
- A read-only database transaction checked forced row-level security on all four directory tables. The directory role saw zero books without tenant scope. Each of the three synthetic scopes showed two books, one contact and zero foreign rows. The operator role could invoke the lifecycle function and the directory role could not. This checked database scoping independently from login denial.
- Zero of five required station launcher pods were present. The switch UID still differs from the [qualified baseline](DeploymentVerification.md). Native execution was blocked. Linux vet and compilation with `-tags=securepauseqa` passed for `./cmd/voicewatch`.

## Automated coverage outside the deployment

| Run | Result |
| --- | --- |
| Go test with shuffle across cmd, internal and deploy | 219 top-level passes, 45 skips, zero failures. Separate runs covered 29 skipped names. See the 16 remaining names in the evidence. |
| Go vet and three shuffled repetitions across eight packages | Passed for recording, call media, voicemail return, quality, interaction tools, protected digits, guarded web and Custom API |
| Test-CallbackNext.cjs in default, --digital and --extended modes | 8, 11 and 12 required cases passed with no skips. Six fixture role journeys and offline logical restore passed. |
| Additional disposable PostgreSQL run | 15 passes including session locking, voice settlement, voicemail, transfer reports, callback reservations and station claims. The first attempt stopped at an unconfigured authority pilot. The rerun selected only compatible tests. |
| Chrome fixture scripts for CallbackAdmin, Position, Reporting and Mail | All four passed at 390 pixels using synthetic data |
| Test-CallbackNext.cjs --recovery | Local drill passed in its defined scope. Recovery took 3,180 ms. One of two sentinel writes was lost across the controlled backup boundary. This does not establish zero data loss or hosted recovery. |

The additional run used a temporary copy of the fixture runner with the extended schema and local Unix socket DSNs for identity, voice and callback tests. All disposable database runs reported cleanup, including the incomplete attempt. Counts overlap across suites. No installed restore was performed.

## Later local verification

See [workbench acceptance](Workbench.md#acceptance-by-capability) for the subsequent installation, remaining native gates and links to results. The following table records the earlier gaps.

## Engineering work identified at recheck

| Milestones | Prerequisite and automated retest |
| --- | --- |
| 3.36–3.38 | Connect booking dispatch, IVR and alert execution. Verify actual due times, closed hours, wait fallback, duplicate prevention and restart recovery. |
| 3.39–3.43 | Requalify the switch and station topology with identity checks intact. Integrate recording, grants, voicemail return, intervention and appeals. Run native capture, audience separation, exact-leg and revocation tests. |
| 3.44–3.45 | Expand installed report coverage to DST boundaries and test the SMS delivery adapter against an approved simulator, including STOP and delayed receipts. |
| 3.46–3.49 | Supply mailbox workers, reply routes, WhatsApp and Custom API adapters. Exercise retry, throttling, deduplication and opt-out through installed services. |
| 3.50–3.52, 3.54 | Provision a trusted test origin and disposable identities. Repeat direct browser login, cookie transport, workspace removal, reactivation, directory edits and scoped reads. Test restoration in an isolated copy with newer denials preserved. |
| 3.53, 3.55–3.58 | Connect the workflow HTTP worker, persistent Agent tools, protected digit path, reminders and survey executor. Verify retry isolation, recording exclusion, history, final-leg eligibility and replay. |

The 16 outstanding host tests include one dedicated station authority pilot, three station service HTTP tests, four disposable installed-platform scenarios and eight native voice tests. These require specialized fixtures. They are separate from the human observation checklist.
