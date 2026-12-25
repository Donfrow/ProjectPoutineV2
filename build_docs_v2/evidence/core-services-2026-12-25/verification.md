# Local core service verification

December 25, 2026. Source baseline `6c7e1410`. Candidate through `b46f63ea`.
[Scope and remaining work](../../CORE_SERVICE_WORK.md) and
[reproduction commands](../../../deploy/local/core-services.md#local-verification).

## Candidate checks

| Check | Result |
| --- | --- |
| Go | Windows and isolated Linux builds and full test suites passed from clean source copies with local module caches. Focused Linux vet passed, including the tagged platform build. Docker fixtures exercise environment-gated integration paths separately. |
| Gateway and services | The [ten-process harness](../../../cmd/platform/core_services_linux_test.go) passed TLS, role and tenant rejection, readiness under grant changes, individual outage and recovery, receipt replay, session replacement, limited ticket redemption and stale revision handling. |
| Data lifecycle | The fixtures rejected active or mismatched tenant purges, retained worker receipts until upstream completions were cleared, protected required references and exercised safe removal. The campaign and IVR purge checks roll back after verification. |
| Routing, history and callbacks | All four Task Router command variants passed. Two-tenant recovery exercised 72 and 44 receipts with relay scaling from one to two and back. Redis interruption, broker restart, projector replacement, report cutoffs and delayed reserve eligibility passed. This synthetic load does not establish production capacity. |
| Admin, operator and reporting | Schedule and report date boundaries, campaign version pins, delegated and revoked access, priority readiness and operator audit checks passed. Competing owner grants and job retries each produced one successful action. IVR recovered a saved publication, schedule and prompt after source edits and rejected conflicting menu outcomes. |
| Digital and Quality | [Disposable Workbench](../../../deploy/local/Workbench.md) tests passed digital delivery, tools, Quality, WhatsApp and callback flows. A final digital and Quality repeat recovered one uncertain send with one delivery. Calibration compared two submissions, with one disagreement. The shared review retained its score through the dispute and coaching workflow. The test recorded 14 audit events and two permitted listens. |
| Voice | Offline tests covered interrupted observer checkpoints, stale claims, uncertain writes, conflicting evidence and rejected retirement. Five FreeSWITCH topology tests used fixtures. |
| Browser logic and deployment | 69 JavaScript tests passed, including the five topology tests. The Postman validator checked 23 requests and script syntax. This is separate from a full signed-in browser or accessibility exercise. |
| Independent review | QA repeated the Docker integration, selected Go and JavaScript tests, seven Linux observer checks and the disposable digital and two-reviewer Quality journeys. |

## Findings and corrections

The first active-tenant log purge test reproduced an unsafe deletion. The
corrected migration rejected it. Review also identified missing routing
authorization, stale workspace responses and lost email-receipt state.
The final tests exercised the corrected paths. An initial Quality run hit
the existing login limit. The fixture now checks recovery across process
replacement between phases and keeps the same limiter. CLI subprocess tests
required a rerun outside the restricted shell. A staged-source rerun isolated
reporting while adjacent implementation files were incomplete.

## Existing installation

A read-only check in the dedicated V2 namespace found the voice switch ready
with 27 of 27 containers. All five station enrollment launcher pods were
in phase `Failed`, each with zero of two containers ready and termination
reason `Unknown`. The available event listing did not establish the cause.
Resolve this separately and repeat [station verification](../../../deploy/local/FreeSwitch.md)
before any station activation. No installed binaries, station credentials,
provider settings or live routes were changed. This candidate has no installed
acceptance or production release claim.
