# Callback build and acceptance record

See the [C27 follow-up](CALLBACK_C27_ACCEPTANCE.md) for subsequent changes to scheduling, event delivery, capacity and release verification.

December 23, 2026 (Eastern). This record covers the private callback path in the local production-style Docker and Kubernetes installation. It follows [CB-1](SYSTEM_BUILD_SPEC.md) and [Appendix F](SYSTEM_BUILD_SPEC_APPENDIX_F_CAPABILITIES_ROUTING_TIME.md). See the [runbook](../deploy/local/CallbackService.md) and [test evidence](evidence/callback-c26/verification.json).

## Release boundary

The C26 database upgrade was rehearsed with rollback, committed on the idle installation and verified again. The original C15 receipt is preserved. Run `node deploy/local/CallbackC26.cjs status` from the repository root to check both receipts. Re-running install checks a previously recorded release without replaying the DDL. Never remove the receipt to force an upgrade. A failed rehearsal rolls back. After commit, keep admission closed and use an independently reviewed forward migration or a verified database recovery point for database recovery.

The setup service moved to generation 3. The current image matches tenant-admin.yaml. Substituting the previous image and ReplicaSet label reproduces the prior template digests. The setup service, endpoint, pod and earlier station inventory remain checked. The running tenant and switch are still C1. Four Linux images are staged in local Docker. Client dry runs parsed eight Kubernetes resources. No route, credentials, switch activation or live calls were created. The existing resume deployment was ready. The permanent test agent and Private Callbacks queue are retained.

## Requirements and evidence

The table distinguishes isolated behavior from operational acceptance. The private lifecycle tests drive real PostgreSQL procedures using synthetic native observations. Browser layout tests use synthetic HTTP responses. The separate Go handler test uses authenticated requests and PostgreSQL in a network-isolated container. No result below certifies carrier connectivity.

| Appendix F | Behavior checked or implemented | Verification boundary |
| --- | --- | --- |
| CBK-1 | Active Call Later requires both terminal events before release. Wrap-up defers directly. Exact retry creates one episode and one due row. | PrivatePause and Lifecycle. Loss of definitive terminal evidence keeps custody closed. |
| CBK-2 | Current ordinal, customer limit and separate fault budget are evaluated under a tenant lock. Changed requests conflict. | PrivatePause and telecom. Repeated customer attempts to exhaustion on an actual endpoint remain untested. |
| CBK-3 | Durable due index, revalidation, original enqueue timestamp, scheduled duration and single settlement. | PrivatePause with --due and the installed resume worker. No production multi-replica load claim. |
| CBK-4 | Versioned reasons and ordered lists, queue selection and de-duplication. | Policy and Chrome checks. Full tenant erasure across linked history needs separate verification. |
| CBK-5 | Registry, legacy and free-text validation, reserved codes, notes and dual custom-time grants. Policy revisions guard against stale submissions. | Go policy tests, HTTPS and SQL replay after permission revocation. |
| CBK-6 | Durable event projection joins outbox and pause on tenant, interaction and revision. It carries kind, reason, note, minutes, source and fault flag. Last non-empty note is retained. | Tenant-scoped database projection verified. External bus delivery of the complete private payload remains unverified. |
| CBK-7 | Agent assignments and supervisor queue grants bound access. History shows note presence. The alert worker receives a filtered view, without notes or free-text labels. | SQL, workflow and Chrome tests cover isolation, revocation and safe rendering. |
| CBK-8 | Proven no answer spends a customer attempt. Platform faults use a separate budget. Busy and decline end the callback. Unknown delivery stays quarantined. Faults have distinct agent, supervisor and history indicators. | Telecom, native and Chrome tests. All agent-side and upstream failure stages have not been independently qualified. |
| CBK-9 | Secure variable markers, snapshot replacement, error indication, completion and cancellation cleanup, configurable retention and operator purge. | Workflow clone. The backstop worker and history UI require the new tenant image. |
| CBK-10 | Wait and position thresholds support standard settings, literals, overrides and variable references. | Reference workflows need a published fallback and matching approved hours. Overrides are binding-scoped. |
| CBK-11 | Conditional firing, lowered thresholds and restart or continuation after manual pause. | Rule tests include a variable larger than the literal and platform-fault behavior. |
| CBK-12 | Leased watch processing, position lookup, variable merge, remembered defaults and runtime overrides. | PostgreSQL and rule tests. No independent campaign registry or measured multi-replica throughput. |
| CBK-13 | Approved opening and closing windows with a closing margin. | Fixed windows are qualified. Full recurring initiator schedule behavior remains unverified. |
| CBK-14 | Digital alert workflow selection, restricted execution, protected callback facts and references. | Workflow, CLI, HTTP and Chrome suites. |
| CBK-15 | Booked callbacks wait for admission. Booking cancellation, clock handling, pending rank, position and recovery have automated tests. | CallbackNext and Go time-zone tests. No full live inbound workflow run. |
| CBK-16 | Deferral and resume records, terminal cleanup and watch refresh. | Local projections and triggers tested. End-to-end broker replay of every event remains unverified. |
| CBK-17 | Collapsed active-call controls, open wrap-up, reason, note and local-time input, pending status and exact retry. | Chrome at 390 px and separate server-side request tests. |

## Before operational sign-off

1. Complete the outstanding design checks above. Qualify the new tenant and switch controllers and rollback against the pinned C1 identities. A client dry run cannot certify a rollout.
2. Review the dormant certificate expiring December 28, 2026 at 21:02:03 UTC and the neighboring Docker image warning. The strict release inventory and isolation checks passed.
3. Provide an authorized private SIP endpoint, authenticated directory identity and controlled media path. Commission the binding, workflow, retry policy, credentials, return route and station under the runbook. Public phone calls also require a carrier trunk.
4. Qualify timing and capacity before sustained service. One station handles one callback at a time. The browser readiness window is five seconds and the reservation cutoff is at most 30 seconds. The native switch ledger has 64 permits. C26 stops at 63 reservations per switch boot to preserve headroom. Re-enrollment on the same boot cannot reset that counter. Longer conversations and automatic rollover remain open engineering work.
5. Verify real pickup, two-way audio, End, cancellation, supervised retry, exhaustion, recovery, revocation and duplicate prevention with the commissioned route. No live testing was requested in this pass.

The first C26 proposal scored 84/100, with security 23/25, scale 15/20, architecture 22/25, UX 12/15 and functionality 12/15. The review favored authenticated custody, exact replay and tenant isolation. It identified short leases, serial capacity, controller identity changes and limited real-world evidence as risks. The score approved implementation and isolated testing only.
