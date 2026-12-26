# ProjectPoutine V2 handoff

**Standing direction for all builds and updates.** Local Docker and production share [one V2 architecture](V2_ARCHITECTURE.md#architecture-parity). Docker Desktop hosts local V2 only. The production Kubernetes cluster runs the same tested application images. Follow the [production implementation standard](SYSTEM_BUILD_SPEC.md#production-implementation-standard), record configuration differences and keep unverified production requirements open. Limit disposable resources to isolated tests.

**December 26, API-1 is mandatory for all V2 API changes.** Use the
[Swagger and Postman guide](../postman/README.md) for the grouped reference,
local viewer, generation and review steps. The Linux check now verifies
generated artifacts and route coverage. The initial review documented
32 of 221 registered operations. [Earlier gaps](../postman/api/remaining.json)
remain open and must be closed when those operations change. The portal
also permits the bare `POST /api/agent/voice` path without a matching mux
handler. Only its implemented subpaths count. Keep installed verification
separate from offline documentation checks.

**December 26, O4 verified in isolation.** [Digital workflow rules](evidence/core-services-2026-12-26/digital-rules.md)
cover 20 authoring and execution features for standard digital graphs.
The tenant settings owner can build rules, test sample values and edit
drafts. Publication and synthetic runs enforce declaration compatibility.
Keep the [readers and writers together](../deploy/local/core-services.md#digital-workflow-rules)
when upgrading. O2 remains installed. Live delivery is outside O4.

**December 26, O3 verified in isolation.** [Nested historical search and bilingual help](evidence/core-services-2026-12-26/interface-help.md) adds explicit group previews, a language selector and Markdown-backed help. Use the [V2 interface inventory](Workspaces/V2_INTERFACES.md) for any UI change or redesign. O2 remains installed.

**December 26, O2 installed locally.** [Search and tenant settings](evidence/core-services-2026-12-26/search-settings.md)
supersedes O1's installation status. The local Docker gateway, Tenant Admin,
tenant Platform, History projector and relay now include O1 and O2. Both
current and former login IDs resolve prior work to the same staff UUID.
Tenant Admin includes all 18 declaration types and 14 system default keys.
Time zone has connected consumers. The other defaults support validation,
storage and precedence preview. Keep customer voice delivery disabled.
Use the [guarded release procedure](../deploy/local/core-services.md#installed-workspace-release)
for this installation. Earlier platform and switch receipts describe
predecessors and must be reconciled before a future paired voice rollout.

**December 26, O1.** [Ten workspace workflows](evidence/core-services-2026-12-26/workspaces.md)
passed in isolated Linux. Reporting has seven new operational views under
**Explore this period**. Supervisor can inspect waiting work and individual
assignments. Agent can find their own pickups in **My handled work**.
The additional review coverage view requires explicitly projected review
facts. Continuous review synchronization is open. See the
[contracts](V2_IMPLEMENTATION_PLAN.md#o1-reporting-agent-history-and-live-supervision),
[decision](CORE_SERVICE_WORK.md#o1-reporting-and-work-history) and
[upgrade procedure](../deploy/local/core-services.md#reporting-and-live-work).
The installed cluster is unchanged.

**December 26, architecture review.** The [V2 architecture and resilience audit](V2_ARCHITECTURE.md)
maps the service profiles, shared stores and worker startup paths at `b5831f0f`.
Before expanding capacity, review the [prioritized findings](V2_ARCHITECTURE.md#findings-and-owners)
and [recovery gates](V2_ARCHITECTURE.md#evidence-and-release-gates). This documentation review
changed no runtime or installation. Hosted release and station delivery remain blocked.

**December 26, C15 to C17.** Three [station workflows](evidence/core-services-2026-12-26/stations.md)
passed in the isolated Linux deployment. Full and telephony administrators
can pin a tenant in **System Admin → Telephony → Stations**, see assignments
and switch evidence, and release a stuck browser lease. Agents choose
**Phone control → Use my phone here**. The console shows **Unknown** until it
can verify the switch state. The installed cluster is unchanged. Keep live
delivery disabled pending [station recovery](../deploy/local/FreeSwitch.md#december-25-launcher-recovery)
and [switch qualification](../deploy/local/TelephonyRouting.md#switch-release-gates).
See the [decision](CORE_SERVICE_WORK.md#c15-to-c17-station-control-decisions)
and [contracts](V2_IMPLEMENTATION_PLAN.md#c15-to-c17-station-registration-and-control).

**December 25, C13 and C14.** [Agent stations and dial permissions](evidence/core-services-2026-12-25/stations.md)
passed locally. The signed-in tests include station creation, quota races,
owner retirement, direct and inherited dial permissions, revocation and
voicemail return through Quality review. These are logical stations.
No installed switch, gateway or tenant was changed. Keep manual dialing
and unmanaged transfers disabled until the [station and switch gates](../deploy/local/TelephonyRouting.md#station-lifecycle-and-dial-permission)
pass. Review the [decision](CORE_SERVICE_WORK.md#c13-and-c14-station-and-dialing-decisions)
and [contracts](V2_IMPLEMENTATION_PLAN.md#c13-and-c14-agent-stations-and-dial-policy)
before any upgrade.

**December 25, C11 and C12.** Two [telephony milestones](evidence/core-services-2026-12-25/telephony.md)
passed in disposable Linux Docker. Admin can publish a combined queue,
callback and voicemail IVR for one disposable tenant. Agent and Quality
have stricter recording controls and separate playback permissions. The
[operator guide](../deploy/local/TelephonyRouting.md) covers prerequisites,
verification and rollback. Synthetic callback requests stay queued without
dialing or station delivery. Never use that route for customers.

The read-only station diagnosis still reported five terminal launchers and
an unverified predecessor retirement. Keep installed delivery disabled.
No installed workload, tenant data, provider account or station was changed.
The [remaining acceptance work](evidence/core-services-2026-12-25/telephony.md#release-gates)
includes actual SIP, audio, outbound delivery and recovery.

**December 25, C10.** The [digital channel capacity milestone](evidence/core-services-2026-12-25/channel-capacity.md)
passed in a disposable Linux Docker deployment. Admin can set per-agent
limits and pause individual digital channels across queues. Agent shows
current usage. See [upgrade and rollback](../deploy/local/core-services.md#shared-digital-capacity).
The installed cluster remains on its previous versions.

**December 24, optional verification.** The local System Admin rollout and [Docker verifier](../deploy/local/verification/README.md) replace the Windows Node.js watcher. All five Poutine sign-in tasks and their obsolete web migration record were removed from the local machine. All four web endpoints passed verification after removal. The gateway reads TLS files from a read-only Docker volume. Keep the verifier off fresh production installs. This change does not qualify the installed voice stations or change the hosted release decision.

**December 23, C28**. The [private callback acceptance record](CALLBACK_C28_ACCEPTANCE.md) covers the installed connected-session and private offer migrations, exhausted retries, signed successor rendering and isolated rollback. The running tenant and voice controllers remain on their predecessor images.

**December 23, C27**. See [C27 callback acceptance](CALLBACK_C27_ACCEPTANCE.md) for recurring hours, history replay, controlled rotation, server validation and remaining activation work. C27 is installed in PostgreSQL. Five application images are staged.

**December 23, C26**. The [callback acceptance record](CALLBACK_C26_ACCEPTANCE.md) supersedes earlier callback status. The database upgrade is installed. New images are staged and live traffic is disabled.

**December 23, 2026** · [Private callback build and commissioning](../deploy/local/CallbackService.md) covers the installed C14 outbox, TLS, return routing, station evidence, retries and wrap-up. The authorized reset left one test tenant. Its reusable Callback Agent can sign in and belongs to Private Callbacks. [The installed monitor](evidence/callback-c15/monitor.json) found no active voice binding or commissioned station. Four [local images](evidence/callback-c15/images.json) await rollout. Keep customer delivery disabled until the authorized SIP endpoint, authenticated inbound identity, release and acceptance checks are complete. No trunk is configured.

[Callback C8 through C13](../deploy/local/CallbackC8-C13.md) covers System generation 61, the tenant setup deployment, isolated Chrome history and no-answer recovery, and read-only monitoring. Installed delivery remains disabled. The first dormant launcher certificate expires December 28, 2026 at 21:02:03 UTC.

[Callback C2 through C6](../deploy/local/CallbackC2-C6.md) records isolated Agent pickup and reciprocal media on the C1 image, retry and reporting checks, plus the installed readiness blockers. [C7](../deploy/local/CallbackC7.md) verified System generation 59 and tested fresh station settings alongside callback alerts. Installed delivery remains disabled pending a serving launcher and scoped enrollment.

**December 23, 2026** · [Callback C1](../deploy/local/CallbackC1.md) supersedes the earlier 3.36–3.38 preview and image checks. The installed V2 path supports scheduling, Admin cancellation, spoken position and local workflow alerts. Fresh signed-in station delivery remains open.

For deployment beyond the local installation, start with the [AI production deployment guide](AI_PRODUCTION_DEPLOYMENT.md). It identifies the missing production packages and the evidence required for cutover.

The standalone local lab supports signed-in workspaces for all six roles, synthetic routing, local web chat and SMS, workflow authoring and execution, and private SIP calls. **Milestones 3.20–3.29 add timed Music on Hold, a two-choice inbound IVR menu, and routing and protected playback for synthetic voicemail.** Existing live Agent controls include Hold, Resume, microphone mute, End and cold transfer to a configured queue in the same tenant. [Timed treatment](../deploy/local/README.md#timed-treatment-verification) · [Local voicemail](../deploy/local/README.md#local-voicemail-verification) · [Agent Hold](../deploy/local/README.md#hold-verification)

## Requirements to carry forward

- Apply [standalone infrastructure requirements](INFRASTRUCTURE_REQUIREMENTS.md) to **every future milestone**. Engineering owns application dependencies and provider integration software. Carry unfinished work forward with an owner, evidence and the next acceptance check. Operators provide site configuration and optional accounts.

- Build V2 in `C:\Users\brent\Documents\ProjectPoutineV2`. V1 is the existing Docker installation. Keep V2 application containers, networks, storage, Kubernetes resources, configuration and credentials dedicated to V2. Both installations use the workstation and Docker Desktop as host infrastructure.
- Use the `contact-center-team` skill at `C:\Users\brent\.codex\skills\contact-center-team\SKILL.md` for continued design, implementation and independent verification. Base new designs on the V2 build documents and intended user journeys. Use `C:\Users\brent\Documents\ProjectPoutine` only to verify configuration that the V2 documents leave unclear.
- Keep provider setup within the mandatory local telephony rules. SignalWire registration and live service contact are prohibited in every environment. Use synthetic traffic and local fixtures. Any other live provider hookup needs a separate decision. [Docker setup guide](DOCKER_SETUP_GUIDE.md)
- Keep the provider-only System Admin origin separate from tenant workspaces. Continue modern, keyboard-accessible, responsive workspace layouts and verify authorization on the server as well as in the browser. [Workspace requirements and delivery milestones](V2_IMPLEMENTATION_PLAN.md)

## Implemented and verified

| Area | Available in V2 today |
| --- | --- |
| Local infrastructure | Dedicated single-node k3d/K3s cluster on Docker Desktop, using private PostgreSQL, Redis and NATS JetStream with separate persistent claims. Kubernetes Secrets are encrypted. Independent QA exercised scoped access, PostgreSQL row-level security, positive and negative network controls, and data recovery after replacing the three data pods. |
| System Admin | Separate provider-only HTTPS service and authentication. Provisions a tenant and its initial tenant Admin. Tenant accounts use the separate tenant service. |
| Tenant Admin | Creates local role accounts, queues and assignments, and configures Supervisor queue grants and Quality voicemail access. Supports synthetic intake, interaction and history views, workflow authoring, chat invites, local SMS bindings, and disposition codes and groups. Queue group edits check the previously loaded set. |
| Agent and Router | Agent availability, offers, acceptance, active work, wrap-up and completion. On an opt-in voice route, the Agent answers through the local SIP fixture or Chrome, and Answer holds capacity during setup. The original Agent sees a recent, verified withdrawal reason and can take new work after settlement. An authorized Agent can transfer an active call to one configured queue. After the adapter confirms the active Chrome peer is gone, the same signed-in session can reconnect once within the fixed recovery window. A confirmed switch bridge permits End call. The reservation stays held through Wrap-up and optional disposition. Redis selects candidate pairs. PostgreSQL owns offers, capacity, lifecycle state and the outbox. |
| History and Reporting | A PostgreSQL outbox relays lifecycle events through JetStream. A durable consumer projects them back into PostgreSQL. Admin can inspect recent events. Within the local 31-day query limit, Reporting shows UTC-filtered entries, completions, admitted abandonments, voice timeouts, voice interruptions, queue visits, source and destination transfer measures, live voice pickups and separate voicemail totals. |
| Supervisor | Polling live board with granted queues, voice Connecting and Active, voicemail waiting and handling, oldest pending wait, visible members and recent queue transfer counts. Removing a queue grant removes its visibility on refresh. |
| Quality | Completed web chat worklist, audited transcript access, versioned weighted Yes/No scorecards and replay-safe submissions pinned to a scorecard version. Scoped voicemail playback requires a completed task and explicit queue access. |
| Web chat | Tenant queue invitations, signed-in Agent and separate guest session, two-way messages, replay-safe intake and replies, and retained transcripts. A guest can leave before acceptance or end an accepted chat. Ending an active chat moves it to Wrap-up and leaves Agent completion available. |
| SMS | Signed local incoming webhook, tenant and queue binding, replay-safe intake, Agent text view and assignment-scoped replies. The local mailbox records acceptance. Signed STOP controls suppress later replies. Each unique inbound delivery currently creates its own interaction. |
| Workflow nodes | The palette and structural validator cover 24 graph nodes and five basic in-queue treatment steps. Admin can save revisioned graphs, preview synthetic inputs, publish validated local revisions, run a pinned revision and inspect its trace. Synthetic execution supports Initiator, Condition, Set Variable, weekly Schedule, Disconnect and fixed-queue Enqueue. An opt-in live route runs pinned Voice Audio, elapsed Music on Hold and bounded Menu. A separately enabled route can record an exact Voicemail terminal after its Audio cue. Includes exact signed whole-number comparisons and counters, and IANA timezone and DST handling for schedules. Other catalog nodes need execution handlers. |
| Voice | Private FreeSWITCH with SIP and authenticated ESL on loopback. Extension `7001` echoes PCMU. Extension `7002` records observations. Extension `7003` routes the test caller. The operator can choose offer-only, a manual `7004` station, or a browser media sidecar using the same verified station. Browser media uses an explicit loopback TCP forward. Opt-in Hold and Resume use confirmed switch evidence for the existing pair. Chrome microphone mute keeps incoming audio available. Agent End authorizes one checked switch command. Hangup advances the same assignment to Wrap-up. |

Independent 3.12–3.14 QA verified native Hold and Resume on the same pair. The disposable call reached its original native cap after 44.74 seconds. Signed-in manual and Chrome calls each had audible peer media before Hold, no peer signal while Held and fresh media after Resume. Chrome mute separately silenced the microphone after its buffer drained while the incoming tone remained audible. Both Agents ended while Held and reached one Wrap-up and disposition. Exact, changed and stale action and assignment checks confirmed three durable requests per call and the original deadline. [Hold verification](../deploy/local/README.md#hold-verification)

Independent 3.15–3.16 QA verified keyboard Admin synthetic Enqueue preview, immutable replay after republishing, all-branch queue authorization and zero Router writes during simulation. A real `7003` call used its pinned Enqueue publication after an Admin published a newer revision. The newer schedule evaluated the real switch arrival time, took Disconnect and reached native BYE without routing work. The direct binding and legacy digital Disconnect still worked. [Workflow Enqueue](../deploy/local/README.md#planning-and-binding-workflow-enqueue)

Independent 3.20–3.22 QA verified the two-second durable wake and native 440 Hz Music on Hold. A two-choice Menu sent real RTP inputs to distinct branches. The Enqueue branch kept the original caller and reached signed-in Chrome for two-way media, End and disposition. The Alternative, invalid, no-input and early-input cases created zero queue tasks. Caller hangup and an observer-only restart interrupted unresolved treatment. The restart kept the original switch container and claim, one dispatch and the original native deadline. [Timed treatment verification](../deploy/local/README.md#timed-treatment-verification)

Independent 3.23–3.28 QA verified the native closed recording and the opted-in product route. One synthetic caller produced one encrypted archive and one voicemail task with zero live media attempts. Restarting just the V2 observer after native BYE preserved the exact asset, digest, recording dispatch and task. The assigned Agent played 2.060 seconds of the native caller tone and completed the task by keyboard. A short caller hangup produced zero assets and tasks. Completed-recording Quality access required an explicit queue grant. Revocation cleared the same browser's player, and repeated Admin purge retained one audit and the completed task. [Local voicemail verification](../deploy/local/README.md#local-voicemail-verification)

Independent 3.29 QA verified one voicemail entry, acceptance and completion, with zero live-call pickups. Supervisor counts tracked waiting and handling only in the granted queue. The signed-in Reporting workspace displayed the same totals at 390 CSS pixels. [Local voicemail verification](../deploy/local/README.md#local-voicemail-verification)

Milestone 3.30 qualified six real agent-first SIP scenarios in a disposable V2 switch. Milestone 3.31 independently verified a real caller converting one held queue task into one dormant callback at the same queue rank. Invalid or missing input restored the exact original task. Early BYE created no callback. The source leg ended after one checked release, and the test binding drained and was disabled. [Native evidence](V2_IMPLEMENTATION_PLAN.md#330-native-qualification-passed) · [Conversion evidence](V2_IMPLEMENTATION_PLAN.md#331-pinned-queue-callback-conversion)

The installed local V2 callback slice completed milestone 3.32 on December 13, 2026 (Eastern time). [Installed acceptance](V2_IMPLEMENTATION_PLAN.md#332-installed-acceptance) Disposable qualification verified real physical pickup, Agent End, paired Wrap-up, ordinary Complete, and exact completion recovery after a lost TLS response. The original Chrome and SIP endpoints carried reciprocal audio beyond the five-second setup cutoff. In a separate run the connected broker lost its first committed claim response, replay returned only the outcome, and the original peer reached setup expiry without native promotion. PostgreSQL and Redis also verified customer deferral, separate platform retry races, and a real deferral worker replaced before due time and after commit. Scoped physical pickup History and the 390-pixel lifecycle view passed. [Physical completion and connected lease](V2_IMPLEMENTATION_PLAN.md#332-durable-end-request-on-the-original-physical-pair) · [Platform retries and worker](V2_IMPLEMENTATION_PLAN.md#333-scratch-pre-forward-platform-fault-retries) · [Callback lifecycle](V2_IMPLEMENTATION_PLAN.md#334-scratch-queue-scoped-callback-pickup-counts)

The inbound, cold-transfer, timed IVR, voicemail, Chat End, and local SMS reply regressions passed in the pinned V2 lab. The digital regressions kept their generated synthetic data. The booked callback preview resolves the planned UTC instant and is still unavailable to the live voice publisher. [Regression evidence](V2_IMPLEMENTATION_PLAN.md#earlier-regression-runs) · [Booked preview](V2_IMPLEMENTATION_PLAN.md#336-booked-callback-time-preview)

The December 8, 2026 continuation qualified natural recipient Wrap-up, both writer failure cases, terminal-pair TLS response loss, and connected native acknowledgment loss in disposable runs. The terminal-pair TLS loss run used the optional CPU headroom profile. Agent End after setup, production deferral startup and reporting across a completed physical callback’s history remain open. Milestones 3.36–3.39 have tested preview and policy components for booked time, queue position and wait, pre-notification, and synthetic recording evidence. Those components still need their live integration. The Secure Pause patch applies to the locked native source, and its image and audio qualification are pending. Recipient-first voicemail return has an approved scratch authorization design and no qualified implementation. The installed V2 product stayed at 3.31 throughout. [Remaining qualification](V2_IMPLEMENTATION_PLAN.md#340-through-343-isolated-qualification)

The final local QA left the route disabled, the switch idle, the observer queue empty and the browser media forward closed. V1 Docker inventory, the default kubeconfig, the four V2 claims, foundation pods and 41 protected V2 Kubernetes identities matched baseline. [Local voicemail verification](../deploy/local/README.md#local-voicemail-verification)

Independent 3.17–3.19 QA verified 12 distinct PCMU frames from the generated 440 Hz cue, an exact armed Menu, and genuine RTP telephone events from synthetic SIP callers. The chosen branch created one trace and one task, then connected the original caller to a signed-in Chrome Agent over ICE-TCP. The Agent verified two-way audio, held and resumed while muted, then ended and completed the same task. Invalid input and no input produced declined traces. An early caller BYE interrupted the cursor. All three produced zero Router tasks and station attempts. Restarting just the V2 observer while Menu was armed interrupted the cursor and preserved one attempted operation, the original switch container and its claim. The caller acknowledged native BYE at 19.962 seconds. [Local IVR verification](../deploy/local/README.md#local-ivr-verification)

Keyboard Admin review showed the pinned revision, digest and trace at 390 CSS pixels. Reporting counted one visit and completion for the chosen call. Role and tenant checks protected live traces. After QA, the route was disabled, observer events had drained and the media forward was closed. V1 inventory, the default kubeconfig, the four V2 claims, foundation pods and all 41 protected V2 identities matched baseline. [Local IVR verification](../deploy/local/README.md#local-ivr-verification)

Independent 3.9 QA verified manual cold transfer through two signed-in Agent workspaces, an exact retry after a discarded response, and 12 distinct two-way PCMU packets at each station. The first station received BYE before the second opened. The source task became Transferred, and the destination Agent completed native End and one disposition on the original caller. The original deadline and call identity remained the same. A separate caller BYE with the destination Agent unavailable produced one destination abandonment and only the original station attempt. [Manual transfer verification](../deploy/local/README.md#manual-cold-transfer-verification)

Independent 3.10 QA verified two distinct signed-in Chrome sessions on the same caller. The caller decoded 12 packets from each microphone, and each session heard the caller over selected ICE-TCP. The shipped helper reopened the loopback forward once after the source station ended. The destination used a new station on the original caller deadline. Stale source controls were refused, and the destination completed End and disposition. Chrome microphone refusal in a separate destination session produced one native Voice Timeout and zero second station attempts. [Browser transfer verification](../deploy/local/README.md#browser-cold-transfer-verification)

Independent 3.11 QA used a completed transfer to verify one original entry and completion, two queue visits and pickups, and separate source transfer-out and destination arrival. Both queues had measured handling. Only the destination recorded Wrap-up. The Reporting workspace showed the same totals at 390 CSS pixels, and each Supervisor saw only the independently granted queue. [Transfer report verification](../deploy/local/README.md#transfer-report-verification)

After the transfer fixtures, the voice route was disabled, the switch and observer had nothing pending, and the host media forward was closed. V1 Docker inventory, the default kubeconfig, four bound V2 claims, foundation pods and 41 protected V2 identities matched baseline. [Transfer verification](../deploy/local/README.md#transfer-report-verification)

Independent 3.7 QA verified late manual Answer after switch timeout, exact Answer replay during Connecting and denial after native caller BYE, and a late `7004` station that reached native timeout without a binding or peer audio. Signed-in Chrome showed the private caller notice when the caller left before microphone use, during a held microphone result and during authorized pre-ICE setup. Each verified caller BYE produced one abandonment. These calls and the separate switch timeout contributed zero measured pickup, handling or Wrap-up. The same Agent completed subsequent work and a fresh two-way call on the original browser binding. [Voice settlement verification](../deploy/local/README.md#voice-settlement-verification)

Revoking the exact Chrome session stopped its live pre-ICE worker in 136 milliseconds. A separate live reload regression reattached Chrome in 3.349 seconds on the original SIP pair and native deadline, then completed End, Wrap-up and disposition. [Local measurements](../deploy/local/README.md#voice-settlement-verification)

Eight separate PostgreSQL rollback cases verified late and mismatched proofs, terminal ordering and settlement at the original native deadline across retirement and disablement. The live fixtures drained with the route disabled, zero switch channels, zero pending observer events and the media port closed. V1 inventory, the default kubeconfig, four V2 claims, foundation pods and 41 protected V2 identities matched baseline. [Verification scope](V2_IMPLEMENTATION_PLAN.md#settling-a-withdrawn-or-unconfirmed-voice-answer)

Independent 3.6 QA reloaded signed-in Chrome at a 390 CSS pixel viewport during a live two-way call. Keyboard **Reconnect audio** restored sound over a fresh selected ICE-TCP connection 1.727 seconds after reload. The original caller detected separate groups of 12 microphone frames before and after a gap, and Chrome decoded the caller's 880 Hz signal at 60.20 and 60.11 dB above the comparison band. A deliberately dropped response was retried with the same request and SDP, keeping the fixed recovery deadline. The same cookie could not replace a healthy peer. Other sessions, roles, tenants, unassigned Agents, changed requests and a mismatched Origin were denied. The original SIP pair, bridge and native deadline stayed in place through End, one Wrap-up and disposition. [Browser recovery verification](../deploy/local/README.md#browser-recovery-verification)

Leaving the window unused closed recovery after 7.998 seconds. The caller acknowledged BYE within the original 45-second native cap. A pending replacement lost to Agent End. Suppressing heartbeats while the ICE peer was connected expired ordinary authorization. Revoking the owner session during grace ended the call and denied a new login for that Agent access to the recovery. Restarting only the browser adapter ended the call, and the server refused the old candidate after restart. Each fault produced one Wrap-up and disposition. The lab route was disabled and the media forward closed after QA. [Browser recovery fault timings](../deploy/local/README.md#browser-recovery-verification)

Independent 3.5 QA verified one real native bridge and two-way browser audio. Chrome used its microphone API with a synthetic input fixture. The SIP caller detected 12 separate 440 Hz input frames. Chrome decoded the caller's 880 Hz signal 57.28 dB above its 440 Hz comparison band over the selected ICE-TCP connection. Keyboard End led to Wrap-up, stopped the microphone and saved a disposition. [Browser call verification](../deploy/local/README.md#browser-call-verification)

Exact retry after dropping the Start response held one media attempt and one station. Wrong Origin, altered SDP, a different session, an unassigned Agent in the same tenant and foreign tenant access were denied. Microphone refusal and the closed media tunnel created no station. Closing Chrome and separately letting its authorization expire while TCP remained connected ended the real caller in 10.05 and 10.08 seconds respectively, with one Wrap-up each. QA drained and disabled the route. [Local setup and verification](../deploy/local/README.md#answering-a-routed-call-with-browser-audio)

Independent QA verified keyboard End on a real two-way SIP pair, exact retry after a deliberately lost response, and one switch dispatch. Both legs acknowledged native hangup. Natural caller hangup required no End command, and stale or foreign requests were denied. With the V2 observer paused, the Agent saw Ending, both legs terminated within their native bound, and the expired command stayed undispatched. A separate exact V2 pod replacement recovered one unconfirmed Wrap-up on the original claim. QA drained and disabled its fixture. [Agent End verification](../deploy/local/README.md#agent-end-verification)

Milestone 3.2 verified signed-in keyboard Answer and exact retry, 12 distinct PCMU samples in each direction, caller and station hangup, and disposition before new work. A caller ending before bridge released capacity without pickup. During an active receiver partition and voice pod replacement, the original claim retained its spool and the Agent received one unconfirmed Wrap-up. [Agent voice verification](../deploy/local/README.md#agent-voice-verification)

Milestone 3.1 verified caller hangup and switch timeout, automatic Agent withdrawal, authenticated receipt replay, conflicting duplicates, terminal-first ordering, and controlled network paths. Milestone 3.0 records `7001` echo, `7002` observation and passive-journal recovery. [Earlier voice verification](../deploy/local/README.md#voice-queue-verification)

## Local runtime and first checks

| Item | Current deployment |
| --- | --- |
| Docker and Kubernetes | Docker context `desktop-linux`, k3d cluster `projectpoutine-v2-dev`, kube context `k3d-projectpoutine-v2-dev`, namespace `projectpoutine-v2`, API `https://127.0.0.1:26472` |
| V2 kubeconfig and TLS | `bin/projectpoutine-v2/kubeconfig.yaml` and `bin/projectpoutine-v2/platform-ca.pem` |
| Workspaces | System Admin `https://127.0.0.1:28444/` and tenant `https://localhost:28443/` when their loopback port-forwards are running. The lab CA serves both. Use the local runbook to open tunnels and retrieve the operator token through the V2 Secret. |
| Last readiness check | `platform-system`, `platform-tenant`, `workflow`, `history-relay`, `history-projector` and `voice-switch` Ready. `postgres`, `redis` and `jetstream` Ready. Four V2 PVCs Bound, including `voice-observations`. |
| Platform image | Tenant `sha256:065038a4f1e5b959146ab32153c5221fdef2930ada66ddd2044e5cb42ff8144e`, System `sha256:a0b585ce0a29c2879fd6737b83af960b3006f4a84b194b8c37e173b69a97aaad` |
| Workflow image | `sha256:8c69bfc70a2bf84f3e751277a54fd383e799d84a529fecb17bbab3f0d0e382f1` |
| Voice image | `sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74` in the switch |
| History image | `sha256:bef5600aefb533f01c2c62be4debec1ba74cb2f9f700e6484bf0241a82b1cde2` in relay and projector |

Read-only checks confirmed the K3s node Ready, all six deployments available, all three StatefulSets Ready, four bound claims, ClusterIP services, and healthy ESL observation. Docker listed the separate V2 server and setup helper alongside 14 stopped V1 containers. V2 and V1 share the Docker engine and workstation. The two stopped setup helpers reference the engine socket, and inventory showed zero shared Docker networks or application mount sources. The prior milestone records the SIP, persistence and traffic tests.

From the V2 repository, check the running installation before invoking an installer.

```powershell
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$config = '.\bin\projectpoutine-v2\kubeconfig.yaml'
$scope = @('--kubeconfig', $config, '--context', 'k3d-projectpoutine-v2-dev', '-n', 'projectpoutine-v2')
& $kubectl @scope get 'deploy,statefulset,pods,pvc,svc'
& $kubectl @scope exec deployment/voice-switch -c voice-observer -- /opt/freeswitch/bin/voicewatch health
```

Installers and QA scripts live in [`deploy/local`](../deploy/local/) and [`deploy/voice`](../deploy/voice/). When upgrading an earlier V2 installation, deploy the compatible history consumers before enabling new chat or voice terminal events. On an idle V2 switch, run `deploy/voice/Test-Voice.ps1 -Observe -Admission -ExpectedDigest <deployed voice digest>` for the local voice regression fixtures. `-RestartVoice` is a separate check that replaces the V2 voice pod and requires the exact original pod UID. Use the [voice fixture runbook](../deploy/local/README.md#offering-a-local-voice-call) to enable and drain the operator-managed queue route for a signed-in test. The source entry points are [`cmd/platform`](../cmd/platform/), [`cmd/workflow`](../cmd/workflow/), [`cmd/events`](../cmd/events/) and [`cmd/voicewatch`](../cmd/voicewatch/). Service logic is under [`internal`](../internal/).

## Start here in a new AI session

**December 23, 2026 · Local tenant release faaf1891acaf.** Read [Voice controls](../deploy/local/VoiceControls.md) and the [installed evidence](evidence/voice-controls/final.json) before using an older release command. The database and tenant workspace now support survey review, connected recording controls, voicemail return and Supervisor permissions. The [protected digit lab](../deploy/voice/protected/README.md) is installed separately. Thirteen signed-in checks passed. No user call crossed the deployed tenant and the commissioned switch during acceptance.

**December 23 commissioned switch upgrade.** [U1 operations and recovery](../deploy/local/VoiceU1.md) and [release evidence](evidence/voice-u1/verified.json) supersede earlier single-image instructions. The Deployment retained all 27 runtime and six init containers. The new switch and observer run image a7ea3443714c. The first launcher certificate expires December 28 at 21:02:03 UTC. Use synthetic V2 traffic only. All five launchers remain dormant. Queue bindings and external providers remain disabled. Keep all five serving milestones open pending station commissioning and tenant workflow acceptance.

**FreeSWITCH is the native voice infrastructure for ProjectPoutine V2.** Verify the running switch, its station topology and each feature separately. A stale pod identity or missing station launcher calls for requalification. Local voice tests use FreeSWITCH without an external carrier. [FreeSWITCH qualification and station recovery](../deploy/local/FreeSwitch.md).

December 22, 2026. All five dormant station launchers were restored. The installed FreeSWITCH process passed readiness, identity, SIP isolation and idle checks. A separate pinned FreeSWITCH fixture passed recording, Secure Pause, Hold, transfer, recipient-first voicemail, Supervisor audio and survey checks. These results qualify native behavior. Serving workspace integration remains open. The current image lacks the protected digit Lua runtime. [FS-v1 evidence](evidence/freeswitch-v1/qualification.json).

**Count a milestone as complete only when meaningful, independently usable functionality has been implemented, automatically tested, deployed and verified after deployment.** Follow the [milestone completion criteria](SYSTEM_BUILD_SPEC.md#milestone-completion-criteria). Record evidence for all four steps and keep incomplete capabilities open.

**December 22, 2026 · Local acceptance for 3.36–3.58.** The new synthetic workbench runs release 9e629fc90481 on desktop-linux. The serving Kubernetes tenant and 3.124 lab are unchanged. [Workbench commands and limits](../deploy/local/Workbench.md) · [Release and independent QA](evidence/closure-3.36-3.58/qualification.json).

Preserve the workbench container and both volumes. See [acceptance by capability](../deploy/local/Workbench.md#acceptance-by-capability).

**December 22, 2026. Milestone 3.124 complete for local synthetic use.** The [installed connector service](../deploy/local/ConnectorLab.md) lets an operator submit signed work, replace the tenant process and resolve a lost email acknowledgement. See the [implementation and tests](V2_IMPLEMENTATION_PLAN.md#3124-synthetic-connector-service) and [deployment and independent QA evidence](evidence/connectors-3.124/qualification.json). Release 3c9e52016445 is running on desktop-linux. Two Custom API tasks per run completed, and the mail task stays active for reuse. Preserve this lab, its simulator and volumes. Its single container accounts for the increase from 19 to 20 containers outside the V2 cluster.

**December 22, 2026. Checks 3.94–3.123 passed for one local qualification package.** Read the [30 checks and decision](V2_IMPLEMENTATION_PLAN.md#local-connector-and-recovery-qualification), [installed results](evidence/vault-3.94-3.123/qualification.json) and [recovery commands](../deploy/local/Vault.md). The separate package eea5769626de exercises synthetic TLS endpoints and protected recovery in isolated containers. The serving tenant and earlier recovery package are unchanged. Four prior quarantine entries remain open.

**Next work.** Operations should qualify a mutable deletion journal, key rotation and managed retention against an older account checkpoint. Connectivity owns recovery after loss of the simulator or container. Quality should verify native recording and consent recovery when the voice prerequisites are met. Preserve the installed sets and original Windows profile. No external provider or hosted recovery rollout is qualified.

**December 22 · 3.69–3.93 tested and deployed locally.** The [release runbook](../deploy/local/StateRelease.md) and [evidence](evidence/state-3.74-3.93/qualification.json) cover the installed recovery drill, tenant Platform upgrade and post-deployment verification. Run `node bin/projectpoutine-v2/Check-StateRelease.cjs` for read-only status. Tenant image `050221177eaa` includes the backup command. The System image remains `5414fdbac335`. The only tools-enabled synthetic tenant is suspended with no sessions. The configuration has no provider accounts.

**Delivery instruction.** Test each change, deploy passing releases to the dedicated local V2 environment, then repeat the relevant checks there. Record evidence of the installed version and rollback path. Maintain the provider and V1 boundaries.

**Earlier installed acceptance.** See [the nine initial signed-in checks](../deploy/local/DeploymentAcceptance.md) and [earlier baseline](../deploy/local/DeploymentVerification.md). Avoid reverting to legacy SMS writers after thread data was created. The changed switch UID and missing station launchers still block native testing.

**Direct Chrome access remains blocked by certificate trust on both V2 origins.** See [automated recheck and engineering work](../deploy/local/DeploymentRecheck.md) and [human-required tests](HUMAN_REQUIRED_TESTS.md). No human sign-off is recorded.

**Standalone installation scope** — Bundle the services, storage, workers, configuration and diagnostics needed by the application. External accounts and their credentials are optional operator inputs. The [connector installer](../deploy/local/StandaloneConnectors.md) adds a tenant-only profile for IMAPS, optional SMTPS, signed WhatsApp and Custom API intake, and persistent Agent tools. The current deployment uses the dedicated platform-state-391 claim and Secret. Preserve both on upgrade. Do not run the base installer against the upgraded deferral catalog.

**The 3.59 through 3.68 recovery kit is installed and verified on the local V2 host.** Run `node bin/projectpoutine-v2/recovery/Recovery.cjs status` to check the release. [Installed results and rollback](../deploy/local/RecoveryNext.md#installed-v2-operator-release). Earlier milestone batches retain their existing deployment status. Numbers 3.52 through 3.58 cover the F5 extension and 3.59 through 3.68 are working labels for local F6 prerequisites.

The December 22 physical recovery drill reached a new PostgreSQL timeline and completed signed-in intake and reporting in 3,965 ms from source isolation. One of two synthetic acknowledgments fell after the selected recovery point and was deliberately excluded. Read the [measured local results and remaining release dependencies](../deploy/local/RecoveryNext.md). The installed environment was unchanged.

On December 22, reporting and CSV exports, threaded SMS, IMAP intake, SMTP replies and the WhatsApp stand-in passed 11 digital checks. The eight callback regressions passed. Chrome exercised Reporting and Agent email at 390 pixels using synthetic responses. Read the [verification record and installed integration limits](../deploy/local/DigitalNext.md) for the digital baseline. See [extended qualification](../deploy/local/ExtendedNext.md) for the scoped Custom API, lifecycle, six-role restore exercise and F5 fixtures.

The disposable switch exercised recording, Secure Pause across Hold and transfer, recipient-first voicemail and a Quality appeal using native audio. Supervisor modes used a separate RTP loopback. Preserve the sealed station profiles and 3.34 reader configuration. See [verification and remaining integration work](../deploy/local/RecordingNext.md) before using these fixtures for historical reporting.

3.35 rechecked the installed history reader, disposable worker restart, ringing cancellation and receipt loss, inbound SIP, cold transfer, voicemail and timed IVR. Installed completion, Chat and SMS use historical evidence. All 14 V1 containers stayed stopped. The final V2 check found 15 ready pods, 1,251 protected identities, 22 sealed logins and no enabled binding, live session, open channel, pending delivery or due callback. [Qualification record](evidence/callback-3.35/qualification.json) · [Rerun](../deploy/local/Callback335.md)

**Milestone 3.34 is closed for installed local V2.**

The installed Supervisor and Reporting callback panels passed signed-in keyboard checks at 390 pixels. Both showed one distinct callback, one verified pickup and one completion for the December 14 call. Foreign queues returned 404. Revocation cleared the Supervisor panel in the same session. [Installed evidence](evidence/callback-3.34/installed.json) · [Decision and evidence](V2_IMPLEMENTATION_PLAN.md#334-callback-operations-on-local-v2-data) · [Configuration and rerun](../deploy/local/Callback334.md)

The updated History projector and relay delivered all 16 pending events including 14 callback events. Tenant Platform uses the dedicated reader Secret. Preserve this configuration on subsequent upgrades. The temporary QA identities, sessions and port forward are gone. Voice bindings remain disabled and FreeSWITCH is idle.

**Milestone 3.33 is closed for installed local V2.**

The signed-in Chrome no-answer trial `333dec1611` rang 1.433 seconds after Ready and produced two authenticated terminal receipts. Automatic settlement charged one customer attempt and no platform fault. The due worker resumed the same task exactly once, 0.990 seconds after its one-minute delay, with the source and enqueue timestamp unchanged. All 10 actor roles and 12 receiver logins were sealed. The route is disabled, the runtime drained and the switch idle. [Installed evidence](evidence/callback-3.33/installed-customer-no-answer.json) · [Implementation history](V2_IMPLEMENTATION_PLAN.md#333-installed-integration-plan-and-qualification)

The prior trial required [audited recovery](evidence/callback-3.33/installed-no-answer-reconciliation.json) after the custody guard denied its terminal update. During historical verification, two large queries exhausted the local PostgreSQL container’s memory. The closure scripts now limit query planning and memory per session. Use those scripts for combined history verification. The database and due worker recovered, and the independent proof passed again after closure. Retain the sealed profiles and original local evidence for future predecessor checks.

**Milestone 3.32 is closed for installed local V2.**

Scope `332dec13ff` converted one native menu call into callback `8ac4d576-63b8-421d-8e58-64f0e66bbfa4` and completed its original signed-in Chrome attempt `2593a43f-6d51-496d-ba2f-7525ece6fb5f`. Independent readback confirmed Agent Park before recipient admission, one native Bridge, 12 authenticated PCMU packets per leg, and Pickup at revision 4 within the original Ready window. The original keyboard End spent one native claim on the same FreeSWITCH core. Both terminal receipts produced Wrap-up at revision 5. Ordinary Complete committed at revision 6, replay returned the original result, and Next offered the expected interaction after capacity was released. All seven attempt roles were resealed, all 18 predecessor histories matched, and all six ordinary SIP scenarios passed with 785 protected V2 identities and V1 unchanged. The installed 3.33 regression check reconfirmed this result. [Signed-in Chrome result](evidence/callback-3.32/installed-acceptance.json) · [Independent durable proof](evidence/callback-3.32/independent-completion.json) · [Independent native timeline](evidence/callback-3.32/independent-native-timeline.json) · [Ordinary SIP regressions](../bin/projectpoutine-v2/callback-332-protected-release/nineteenth-ordinary-sip-dec13.log)

Scope `332dec13fe` passed all six ordinary SIP checks and the V1 comparison. The installed callback reached Browser Ready, claimed the Station, recorded Agent Park, and persisted recipient eligibility and custody attestation. PostgreSQL timed out on the first tenant advisory lock in the protected custody transfer while 347 ms remained before attestation expiry. Signed recovery retired and drained the exact runtime at `02:42:32.746473 UTC` on December 14. All seven worker roles were sealed, and all 18 predecessor histories matched. The `332dec13ff` candidate recovered from this exact lock fault once in isolated PostgreSQL and private mTLS tests. A separate disposable signed-in Chrome run reached reciprocal Pickup, Connected, keyboard End, paired terminal receipts, Wrap-up, and Complete. [Installed callback ledger](../bin/projectpoutine-v2/callback-332-protected-release/eighteenth-attempt-ledger-independent-dec13.log) · [Exact PostgreSQL lock trace](../bin/projectpoutine-v2/callback-332-protected-release/eighteenth-transfer-first-advisory-timeout-dec13.log) · [Signed recovery readback](../bin/projectpoutine-v2/callback-332-protected-release/nineteenth-eighteenth-recovery-stamps-and-seals-dec13.log) · [Disposable native and Chrome tests](../bin/projectpoutine-v2/callback-332-protected-release/f19-authenticated-full-disposable-final-dec13.log)

Scope `332dec13fd` passed all six ordinary SIP checks and the V1 comparison. The installed call reached both Park points, committed one native Bridge, and stored 12 authenticated PCMU frames from each leg. The last media receipt committed 300.781 ms before the original Browser Ready cutoff. The installed ledger stopped before durable Pickup projection. Signed recovery retired the original native runtime at `02:16:38.807839 UTC` on December 14, sealed all seven worker roles, and preserved all three authenticated witnesses and all 17 attempt histories. Isolated work for `332dec13fe` verified the protected Pickup projection with the original authority and deadlines, using a transaction-local PostgreSQL planning setting. [Installed callback ledger](../bin/projectpoutine-v2/callback-332-protected-release/seventeenth-attempt-ledger-independent-dec13.log) · [Reciprocal-media timing](../bin/projectpoutine-v2/callback-332-protected-release/seventeenth-pickup-witness-timing-dec13.log) · [Recovery readback](../bin/projectpoutine-v2/callback-332-protected-release/eighteenth-seventeenth-recovery-stamps-and-seals-dec13.log) · [Pickup planner qualification](../bin/projectpoutine-v2/callback-332-protected-release/f18-pickup-predecessor-planner-disposable-dec13.log)

Scope `332dec13fc` passed all six ordinary SIP scenarios and the V1 comparison. Its installed callback committed the original Browser checkout and native answer. Chrome closed before it received the answer or reached Ready. The signed recovery drained the exact unclaimed runtime at `01:44:17.218930 UTC` on December 14. Readback preserved the original answer, seven sealed roles, and all 16 attempt histories. The `332dec13fd` candidate passed isolated signed HTTPS Agent and private mTLS tests on real PostgreSQL. A canceled or lock-timed-out pre-Ready authorization read withheld the answer on that request, and the same owner later received the exact original SDP within the original cutoff. [Installed Browser diagnostics](../bin/projectpoutine-v2/callback-332-protected-release/sixteenth-installed-acceptance-stderr-dec13.log) · [Recovery readback](../bin/projectpoutine-v2/callback-332-protected-release/seventeenth-sixteenth-recovery-stamps-and-seals-dec13.log) · [History verification](../bin/projectpoutine-v2/callback-332-protected-release/seventeenth-history-verified-dec13.log) · [Signed authorization qualification](../bin/projectpoutine-v2/callback-332-protected-release/f17-pre-ready-authorization-disposable-dec13.log)

Scope `332dec13fb` converted one native menu call and reached the original Browser Ready, Station Park, protected recipient admission and Park, and a committed native Bridge. PostgreSQL retained the signed Bridge witness. The original peer closed before reciprocal media and Pickup were confirmed. Signed recovery retired and drained the exact loopback fixture at `01:25:35.684176 UTC` on December 14, sealed all seven worker roles, and preserved the Bridge witness and all 15 attempt histories. The `332dec13fc` Platform candidate then passed isolated signed Agent and private mTLS tests for one PostgreSQL owner-lease lock retry within the original cutoff. [Installed Bridge timeline](../bin/projectpoutine-v2/callback-332-protected-release/fifteenth-attempt-phase-timing-dec13.log) · [Recovery readback](../bin/projectpoutine-v2/callback-332-protected-release/sixteenth-fifteenth-recovery-stamps-and-seals-dec13.log) · [History verification](../bin/projectpoutine-v2/callback-332-protected-release/sixteenth-history-verified-dec13.log) · [Owner-lease tests](../bin/projectpoutine-v2/callback-332-protected-release/f16-owner-lease-exact-facade-disposable-dec13.log)

Scope `332dec13fa` installed the bounded Station claim lock recovery. Its signed Browser run reached the original claim, Agent Park, custody transfer and native recipient admission. The authenticated recipient admission committed about 5.6 ms before the custody execution grant expired. No durable recipient Park proof, Bridge, Pickup, End or Complete followed. All six ordinary SIP checks passed with 595 protected V2 resource identities and V1 unchanged. [Installed callback boundary](../bin/projectpoutine-v2/callback-332-protected-release/fourteenth-attempt-ledger-independent-dec13.log) · [Original grant limits](../bin/projectpoutine-v2/callback-332-protected-release/fourteenth-original-admission-ceilings-dec13.log) · [Authenticated lock test](../bin/projectpoutine-v2/callback-332-protected-release/f14-claim-lock-mtls-postgres-final-dec13.log) · [Ordinary SIP regression](../bin/projectpoutine-v2/callback-332-protected-release/fourteenth-ordinary-sip-dec13.log)

Scope `332dec13f9` converted one native menu call and verified the signed-in Browser's original answer and TCP Ready. The first native claim failed when PostgreSQL timed out acquiring the tenant advisory lock. No claim, Park, recipient admission, Pickup or terminal receipt persisted. The signed recovery drained the runtime at `00:23:50.161178 UTC` on December 14 and preserved the original Browser evidence and seven sealed worker roles. All thirteen original attempt histories passed readback. [Claim lock trace](../bin/projectpoutine-v2/callback-332-protected-release/thirteenth-station-claim-postgres-lock-dec13.log) · [Independent recovery readback](../bin/projectpoutine-v2/callback-332-protected-release/thirteenth-ready-unclaimed-postread-dec13.log) · [History verification](../bin/projectpoutine-v2/callback-332-protected-release/fourteenth-history-verified-dec13.log)

Scope `332dec13f8` installed the verified pre-answer Browser retry and passed all six ordinary SIP checks with 519 protected V2 identities and V1 unchanged. Signed-in Chrome applied the original answer on the expected TCP pair and reached Ready. The original Station reached Park. PostgreSQL stored eligibility, custody transfer, and delivery and completion registrations. The final registration sampled the clock about 54 ms before the original transfer grant expired. The custody writer retained its anchor, and no protected recipient admission or Pickup followed. [Installed Browser and transfer trace](../bin/projectpoutine-v2/callback-332-protected-release/twelfth-installed-acceptance-stderr-dec13.log) · [Transfer chronology](../bin/projectpoutine-v2/callback-332-protected-release/twelfth-transfer-diagnosis-dec13.log) · [Voice regressions](../bin/projectpoutine-v2/callback-332-protected-release/twelfth-ordinary-sip-dec13.log)

Scope `332dec13f7` retained 71 storage pairs, added seven disjoint pairs, and passed all six ordinary SIP checks with 481 protected V2 identities and V1 unchanged. Two isolated Chrome runs used the exact native adapter and loopback forward to reach Ready. The installed Chrome run received an HTTP 200 containing an answer, and its original peer closed before applying an answer. The media forward remained listening. The signed recovery sealed the attempt's seven worker roles. [Eleventh SIP checks](../bin/projectpoutine-v2/callback-332-protected-release/eleventh-ordinary-sip-dec13.log) · [Isolated ICE checks](../bin/projectpoutine-v2/callback-332-protected-release/isolated-ice-fixture-dec13.log) · [Installed Chrome diagnostics](../bin/projectpoutine-v2/callback-332-protected-release/eleventh-installed-acceptance-stderr-dec13.log)

Scope `332dec13f6` retained 64 storage pairs, added seven disjoint pairs, and passed all six ordinary SIP checks with 443 protected V2 identities and V1 unchanged. The installed callback `5bf1a861-758f-462a-acc9-66f4ec212003` committed Browser checkout and answer. The adapter exited without a verified ICE TCP pair, so the original attempt expired before Browser Ready, Station claim, or Park. The signed recovery sealed all seven attempt roles. [Tenth SIP checks](../bin/projectpoutine-v2/callback-332-protected-release/tenth-ordinary-sip-dec13.log) · [Browser Ready failure](../bin/projectpoutine-v2/callback-332-protected-release/tenth-installed-acceptance-stderr-dec13.log) · [Recovered rows](../bin/projectpoutine-v2/callback-332-protected-release/tenth-recovered-rows-dec13.log)

The ninth installed recovery received the original native terminal leg and authenticated retirement acknowledgment, and durably settled the expired claim at `22:52:06.431911 UTC`. The exact-image disposable Park test reproduced the premature read and verified the corrected coordinator's single witness read after socket availability. The original Ready cutoff still governs the witness. [Installed recovery](../bin/projectpoutine-v2/callback-332-protected-release/ninth-claim-recovery-installed-dec13.log) · [Disposable Park test](../bin/projectpoutine-v2/callback-332-protected-release/prepared-park-disposable-proof-dec13.log)

Scope `332dec13f5` preserved 57 bound storage pairs, added seven disjoint spools, and passed all six ordinary SIP checks with 405 protected V2 identities. Signed-in Chrome reached Browser checkout, answer, and a five-second Ready window. The original native switch accepted the protected Station leg at `22:35:17.659940 UTC`. The installed coordinator launched the one-use Park witness before the relay had created its socket. The exact attempt expired with one Station claim and zero Park or recipient receipts. An independent review approved the bounded Park handshake, exact terminal-runtime recovery, and tenth rollout design at **92/100**. [Ninth SIP regressions](../bin/projectpoutine-v2/callback-332-protected-release/ninth-ordinary-sip-dec13.log) · [Original claim and receipt counts](../bin/projectpoutine-v2/callback-332-protected-release/ninth-claim-readonly-dec13.log) · [Signed native terminal status](../bin/projectpoutine-v2/callback-332-protected-release/ninth-native-signed-status-dec13.log)

Scope `332dec13f4` installed the two protected loopback SIP profiles and passed all six ordinary SIP checks with 367 protected V2 identities and V1 unchanged. Its scoped configuration set the FreeSWITCH limit to three because the bundled switch refuses a new session when the decremented count reaches zero. The exact-image comparison admitted both guarded legs at three and stalled after the Station leg at two. The installed Chrome attempt reached the original bound offer, signed Arm and publication. Its Browser process exited before the required native listener marker, with no durable checkout or Station claim. The exact published-unused recovery retired the runtime, disabled the two preparations and service intent, and preserved the original bound Browser ledger and all published files. The ninth runner prepares the exact Browser execution connection before staging and releases one verified native start after the original signed Arm and worker-file acknowledgment. [Protected SIP qualification](../bin/projectpoutine-v2/callback-332-protected-release/eighth-protected-sip-exact-image-isolated-dec13.log) · [Eighth SIP regressions](../bin/projectpoutine-v2/callback-332-protected-release/eighth-ordinary-sip-dec13.log) · [Installed eighth recovery](../bin/projectpoutine-v2/callback-332-protected-release/eighth-published-unused-drain-installed-dec13.log)

Scope `332dec13f3` preserved 43 bound storage pairs and added seven disjoint spools. All six SIP regressions passed with 329 protected V2 identities and V1 unchanged. The installed Chrome callback `3075477f-b797-486f-b04e-ca7369b33bb0` reached Browser Ready with a five-second setup window ending 4.737 seconds before the original deadline. It committed one Station claim, and the original native core reported an armed permit with no leg or commit. The Browser adapter sends protected Station SIP to loopback UDP 5074. The installed switch had only the ordinary SIP profile on loopback UDP 5060. The guarded path held capacity until the original permit retired. Signed recovery recorded a native runtime drain, released the expired reservation, and sealed all seven worker roles. The corrected configuration passed the exact-image private SIP tests. This run ended before installed end-to-end acceptance. [Seventh SIP regressions](../bin/projectpoutine-v2/callback-332-protected-release/seventh-ordinary-sip-dec13.log) · [Seventh claim](../bin/projectpoutine-v2/callback-332-protected-release/seventh-claim-readonly-dec13.log) · [Signed native status](../bin/projectpoutine-v2/callback-332-protected-release/seventh-native-signed-status-dec13.log)

Scope `332dec13e2` preserved 36 bound storage pairs, added seven disjoint spools, and passed all six SIP regressions with 292 protected V2 identities. The installed Chrome callback `acd2feb4-3fcd-48fd-90e0-dd05b49085d3` committed one Browser checkout, answer, and Ready. Ready arrived 3.645 seconds before the original deadline. The five-second Ready window was capped at that deadline, leaving no interval for the connected lease. No Station claim, Park, or native evidence committed. The independently approved signed recovery retired the exact runtime, disabled its remaining three grants, and resealed all seven worker roles. Readback preserved the Browser receipts, published files, and native custody journal. The next acceptance runner prepares read-only checks earlier and starts Browser checkout after the same signed Arm while recipient publications finish. The native claim still waits for all publications and a Ready window ending before the original deadline. [Sixth SIP regressions](../bin/projectpoutine-v2/callback-332-protected-release/sixth-ordinary-sip-dec13.log) · [Original attempt timing](../bin/projectpoutine-v2/callback-332-protected-release/sixth-authority-timing-dec13.log) · [Installed recovery](../bin/projectpoutine-v2/callback-332-protected-release/sixth-ready-unclaimed-installed-dec13.log) · [Independent readback](../bin/projectpoutine-v2/callback-332-protected-release/sixth-ready-unclaimed-independent-dec13.log)

The first 24-container Voice standby ran at `sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481` with the original observation claim and native identity. Installed Chrome Reserve and launcher preparation committed for callback `371a79ac-83fc-4122-abbc-ff3bcbcdc2aa`. Promotion required epoch 1, while ordinary Browser Start could claim that epoch only after promotion. The reservation expired, recovery closed its authority, and readback verified all seven attempt roles sealed and zero promotions, native arms and claims. Exact signed plans can now promote at epoch 0, with Browser Start still owning the advance to epoch 1. The first attempt remains in the immutable ledger. [Standby rollout](../bin/projectpoutine-v2/callback-332-protected-release/physical-standby-install-dec13.log) · [Installed promotion correction](../bin/projectpoutine-v2/callback-332-protected-release/promotion-epoch-zero-installed-dec13.log)

Replacement scope `332dec13ae` rekeyed all 24 Voice containers and preserved the original observation claim and seven prior spools. The original route drained, Platform sealed all twelve old receiver roles, and the replacement became the only selected Platform profile and Voice route at generation `da802946-869b-4b0d-a1df-77c167a1cc32`. Credential readback verified all twelve replacement credentials and denial of all twelve retired credentials. All six ordinary SIP scenarios passed on the rekeyed standby. [Platform handoff](../bin/projectpoutine-v2/callback-332-protected-release/replacement-platform-route-dec13.log) · [Physical worker rekey](../bin/projectpoutine-v2/callback-332-protected-release/physical-replacement-rekey-dec13.log)

The next installed Chrome run reserved and promoted callback `af4f4a77-f05c-4787-9acb-ac6f1afcb93c` at epoch 0. The harness timed out waiting for Connect, and the original offer expired with no Browser binding or native arm. Guarded recovery disabled the exact authority and verified all seven attempt roles sealed. The signed unused-runtime drain disabled its unclaimed intent and set identical retirement and drain timestamps. Replay retained the original cutoff, immutable promotion, and drain timestamps. The Browser harness now refreshes the signed-in Agent view after authoritative promotion and Wrap-up, including when Chrome suppresses polling for a hidden page. A fresh installed attempt must still prove reciprocal PCMU, Pickup, End, the paired terminal receipts, Wrap-up, Complete and exact replay, Next, and credential reseal. [Second installed attempt](../bin/projectpoutine-v2/callback-332-protected-release/installed-replacement-physical-acceptance-dec13.log) · [Drain and replay](../bin/projectpoutine-v2/callback-332-protected-release/installed-unarmed-drain-dec13.log) · [Browser regression tests](../bin/projectpoutine-v2/callback-332-protected-release/third-browser-refresh-unit-dec13.log)

Scope `332dec13bf` activated with one synthetic binding, preserved all 15 existing PVC/PV pairs, and added seven disjoint spools. All six SIP cases passed with 181 protected V2 resource identities and V1 unchanged. Installed Chrome bound the original callback `0cdfd7a8-f8ab-47ba-9fc7-a7366fde3552` at epoch 1 and the exact signed native arm committed. The publisher preparation failed before any actor started. Its Pod JSON read exceeded the old 100,000-byte response limit. Guarded recovery revoked that attempt's authority and resealed its seven roles. Publisher preflights now have a dedicated 512 KiB ceiling for Pod metadata. Media, Pickup, End, Wrap-up and Complete still require an installed success. [Third SIP regression run](../bin/projectpoutine-v2/callback-332-protected-release/third-ordinary-sip-dec13.log) · [Installed Browser attempt](../bin/projectpoutine-v2/callback-332-protected-release/third-installed-acceptance-dec13.log) · [Publisher regressions](../bin/projectpoutine-v2/callback-332-protected-release/installed-publisher-budget-tests-dec13.log)

Scope `332dec13c0` preserved all three earlier attempt histories, 22 bound PVC/PV pairs and the native key. It added seven disjoint spools, and all six SIP cases passed while preserving 218 V2 resource identities and V1. The installed Chrome attempt for callback `6d0cd49d-a48c-4333-81e2-0ffa5008b7ee` reached Browser adapter startup after Arm and protected input publication. The adapter exited before checkout, answer or Ready. The original reservation expired with zero Station claims, Pickup or terminal receipts. Guarded recovery resealed the seven worker credentials, disabled the exact two expired preparations and unused intent, and drained the runtime with its Browser binding and native evidence intact. A subsequent read-only probe verified the installed adapter's mounted trust, pinned mTLS and Pion listener. A disposable copy of the installed catalog authorized and stored checkout for the restored original attempt phase. The historical adapter exit cause remains unconfirmed. [Fourth SIP regression run](../bin/projectpoutine-v2/callback-332-protected-release/fourth-ordinary-sip-dec13.log) · [Fourth installed attempt](../bin/projectpoutine-v2/callback-332-protected-release/fourth-installed-acceptance-dec13.log) · [Adapter diagnostics](../bin/projectpoutine-v2/callback-332-protected-release/fourth-browser-native-readonly-dec13.log) · [Installed drain](../bin/projectpoutine-v2/callback-332-protected-release/fourth-published-unused-drain-installed-dec13.log)

Scope `332dec13d1` preserved all four earlier histories and 29 bound storage pairs, and it added seven disjoint spools. All six SIP regressions passed with 255 V2 resource identities and V1 unchanged. Forty-three Browser and publisher tests covered the original Chrome offer acknowledgment, the nonce-specific native listener marker and the published file boundaries. The fifth installed run passed both exact gates. The Browser worker reported an unconfirmed checkout after 227 ms. PostgreSQL recorded no checkout, answer, Ready, Station claim or Pickup for callback `8330b5be-a113-4fae-be49-21ed4cdee5e4`. Signed recovery disabled its authority, two expired preparations and unused intent, recorded matching retirement and drain timestamps, and resealed the seven worker credentials. Real SCRAM, pgx, mTLS, the exact Platform checkout handler and a canonical native response all passed in a disposable current catalog. The installed failure remains unconfirmed. [Fifth SIP regression run](../bin/projectpoutine-v2/callback-332-protected-release/fifth-ordinary-sip-dec13.log) · [Checkout failure](../bin/projectpoutine-v2/callback-332-protected-release/fifth-installed-acceptance-stderr-dec13.log) · [Published-unused drain](../bin/projectpoutine-v2/callback-332-protected-release/fifth-published-unused-drain-installed-dec13.log) · [Isolated checkout](../bin/projectpoutine-v2/callback-332-protected-release/fifth-checkout-http-isolated-dec13.log)

An earlier default-off acceptance preflight found the guarded Browser owner procedure, bind epoch, connected End claim and terminal receipt table installed, with zero enabled callback bindings, promotion authority, Station grants, Browser links, terminal receipts or receiver logins. The full run passed in disposable V2 on the exact installed protected voice digest. Signed-in Chrome carried reciprocal media after setup, a single End spend produced two matched terminal receipts, and one disposition completed Wrap-up and released capacity for Next. The fixture exited successfully and preserved the 68 protected V2 identities and V1 baseline. [Current installed preflight](../bin/projectpoutine-v2/callback-332-protected-release/installed-332-acceptance-preflight-after-browser-binding.log) · [Disposable acceptance run](../bin/projectpoutine-v2/callback-332-protected-release/acceptance-disposable-3471a5b1.log)

The joined End claim-loss run committed the exact worker claim and dropped the TLS reply before sending HTTP bytes. Exact replay returned only the historical outcome. The worker made zero native spends and both legs stayed live until separately signed retirement. The earlier connected media broker loss run also passed and closed its browser peer at setup expiry. Disposable qualification kept the original deadlines. The classic End smoke used its original dispatcher with joined mode disabled. [Connected regression evidence](V2_IMPLEMENTATION_PLAN.md#332-durable-end-request-on-the-original-physical-pair)

The durable dispatcher returns only request identifiers. A separate mTLS claim supplies execution authority, and a tenant-and-attempt spool preserves both spend markers during worker process replacement. Disposable V2 passed the separate-pod ClusterIP and client trust checks. The 14-module migration replay preserved the synthetic tenant, queue and parked Chat and rolled back an injected late failure. Platform and stock voice archives are staged under `bin/projectpoutine-v2/callback-332-installed-candidates-dec09/`. The protected voice archive and its fixture evidence are under `bin/projectpoutine-v2/callback-332-protected-release/`.

The latest image-only rollout deployed the Browser and linked Station Platform image at `sha256:8d2312a710a199f422dc12b01c3f4e680e5470a2fbc36809f93b70880ed3dca9` to both local Platform Deployments with callback activation disabled. A signed-in canary on the installed schema completed synthetic work, verified cross-tenant and cross-role rejection, and confirmed that disabled callback routes returned 404. The protected voice image remains pinned at `sha256:fe12e2d6772e2b14a193219e342e5d00b681e2c26904e1ec7842dfabbb12e36a`. Installed readback confirmed zero enabled callback bindings, grants and actor logins. [Installed rollout and signed-in canary](../bin/projectpoutine-v2/callback-332-protected-release/installed-station-activation-default-off-rollout-retry.log) · [Installed activation readback](../bin/projectpoutine-v2/callback-332-protected-release/installed-station-activation-default-off-readback.log)

The Station migration created the protected joined-attempt table and sealed the Station executor and witness before commit. Its independent clone passed lock refusal, full schema and global-role rollback, exact function ACLs, credential refusal and replay. The installed read-only verification confirmed matching migration hashes, zero enabled bindings, zero open calls and empty Station tables. [Sealed Station install and readback](../bin/projectpoutine-v2/callback-332-protected-release/installed-sealed-station.log)

The exact Offer and Reserve migration passed independently rehearsed advisory and row-lock refusal, rollback and no-op replay. It committed with both callback flags off. The current and fallback Platform pins both passed ordinary signed-in routing on clones of that updated catalog. The Browser Station migration then committed with no actor logins, no grants enrolled and no owner-intent execution for the routing role. [Installed routing receipt](../bin/projectpoutine-v2/callback-332-protected-release/installed-offer-reservation-compatibility.log) · [Installed Browser Station readback](../bin/projectpoutine-v2/callback-332-protected-release/installed-sealed-browser-station.log)

The old 3.31 observer reopened the candidate-written journal after both directions of ordinary 7002 BYE in a disposable switch. It retained 32 old observations, the two exact new observations and the original delivery bytes. The subsequent installed replacement retained the original PVC and journal and appended only the two expected live smoke observations. [Ordinary-call rollback rehearsal](../bin/projectpoutine-v2/callback-332-protected-release/ordinary-observer-journal.log)

The End spend fences survived a same-node disposable Pod replacement on the original PVC and PV. The replacement rejected both pre-existing spends and allowed a fresh attempt. Installed workers still need the scoped runtime identities and the separate terminal reporter volume before the one-tenant flow. [End spool replacement evidence](../bin/projectpoutine-v2/callback-332-protected-release/end-spool-pvc-remount-final.log)

Receipt-only enrollment passed on a post-migration clone with the normal Reserve path and a dedicated private mTLS endpoint. Its committed response-loss test returned only the recorded outcome on exact replay. Independent PostgreSQL readback verified one receipt before the original cutoff, zero Station claims and a resealed executor. The next increment must promote a receipt into live Station and Browser grants under the original cutoff, wire the installed worker and terminal reporter, and qualify the single synthetic tenant. [Private enrollment qualification](../bin/projectpoutine-v2/callback-332-protected-release/enrollment-private-transport-readback.log)

The isolated promotion passed at the original reservation cutoff using the ordinary Reserve and Browser Start methods and the scoped Browser bind procedure. Its restricted launcher resolves only the prearmed Reserve. Promotion commits one runtime, Browser-mode Station intent and unbound Browser link. The tests verified rollback, one concurrent winner, inert replay, ended-session and cancellation refusal, observation retirement, expiry, and revocation before bind. The sealed enrollment promotion is installed and its routing execute grant and actor logins are closed. [Promotion qualification](../bin/projectpoutine-v2/callback-332-protected-release/enrollment-promotion-qualification-final.log) · [Installed enrollment receipt](../bin/projectpoutine-v2/callback-332-protected-release/installed-sealed-enrollment-promotion.log)

The sealed physical callback catalog is installed. It preserves all 66 retired binding rows and rejects current callback authority during migration. The rehearsal verified seven independent refusals, exact replay, late rollback, 18 sealed roles and 21 empty ledgers. The current and fallback Platform pins each passed an ordinary signed-in canary on a clone of the installed catalog. [Migration rehearsal](../bin/projectpoutine-v2/callback-332-protected-release/sealed-physical-retired-bindings-rehearsal.log) · [Installed receipt](../bin/projectpoutine-v2/callback-332-protected-release/installed-sealed-physical-final.log) · [Current Platform canary](../bin/projectpoutine-v2/callback-332-protected-release/post-physical-platform-canary.log) · [Fallback Platform canary](../bin/projectpoutine-v2/callback-332-protected-release/post-physical-platform-fallback-canary.log)

Default-off Platform profiles for enrollment, End, paired terminal reports and Wrap projection are deployed. The signed-in canary confirmed ordinary routing and 404 for disabled Browser and private routes on the public listener. All four receiver logins remain sealed. The read-only readiness probes were installed after a separate clone verified exact hashes, cross-purpose denials, late rollback and no-op replay. The reporter volume independently reopened both original V6 receipts under the protected voice image. The sealed bind-only SQL is installed after exact ACL, role, and cutoff qualification. It enables the guarded intent grant and leaves Browser runtime checkout, answer and ready inaccessible. [Installed receiver receipt](../bin/projectpoutine-v2/callback-332-protected-release/installed-sealed-receiver-readiness.log) · [Installed Browser binding receipt](../bin/projectpoutine-v2/callback-332-protected-release/installed-sealed-browser-binding.log) · [Reporter volume replay](../bin/projectpoutine-v2/callback-332-protected-release/terminal-reporter-pvc-remount-peer.log)

The exact confirmed-bind Platform image and standalone launcher passed the disposable composed test. One signed-in Chrome session sent the unchanged keyboard Reserve, the separate launcher promoted the exact attempt over private mTLS, and Chrome Connect bound epoch 1 and the original SDP digest. Independent PostgreSQL readback confirmed the original cutoff, before-cutoff revocation and zero native authority. The scratch namespace was removed by UID. [Composed Browser bind](../bin/projectpoutine-v2/callback-332-protected-release/composed-browser-bind-ecdsa.log)

Delivery compatibility is installed and its exact receipt was verified. The protected fixture on an independent clone of the installed schema passed reciprocal media, one post-setup End, matched V6 terminal receipts, Wrap-up at revision 5, Complete and exact replay at revision 6, and Next. The corrected deferred Reserve check retains its existing routing authorization with transaction-local tenant scope supplied by the physical completion caller. One-tenant activation still needs a product transition from the sealed Browser binding to native attempt authority, dedicated workers and their private routes, and the same acceptance flow through the installed Agent UI. [Installed delivery receipt](../bin/projectpoutine-v2/callback-332-protected-release/installed-delivery-compatibility-v2.log) · [Exact installed-shaped projector qualification](../bin/projectpoutine-v2/callback-332-protected-release/installed-shape-projector-owner-scope.log)

Post-rollout readback confirmed zero enabled callback bindings, enrolled authorities, actor logins, active calls and terminal receipts. The staged Park receiver uses one tenant and runtime, a separate mTLS trust root, one pinned reporter leaf and an execute-only PostgreSQL role. An isolated native run dropped the first response after commit. A replacement reporter recovered the original digest and timestamp, and PostgreSQL held one proof and two native sequence rows. The 68 protected V2 resource identities and installed database fingerprint matched after cleanup. [Installed activation readback](../bin/projectpoutine-v2/callback-332-protected-release/installed-post-completion-preflight.log) · [Park native mTLS replay](../bin/projectpoutine-v2/callback-332-protected-release/park-dedicated-mtls-native-loss.log)

On an independent clone, a signed-in Chrome reservation and private mTLS promotion produced one immutable, disabled native preparation record after Browser binding. Repeat requests after revocation returned only the recorded outcome. Changed selectors, cancellation and first-use revocation were denied. Preparation created zero native grants or claims. The installed callback environment is still sealed. [Native preparation qualification](../bin/projectpoutine-v2/callback-332-protected-release/native-escrow-composed-browser-r3.log)

A second signed-in clone rehearsal raced two requests to arm that preparation. One inserted the exact Station claim and witness grants with the original cutoffs. The other returned an inert replay. Browser checkout stayed sealed, no native claim occurred, and authority revocation disabled both grants in one transaction. [Station grant qualification](../bin/projectpoutine-v2/callback-332-protected-release/native-arm-composed-browser.log)

Bridge and Pickup now have a default-off private receiver with distinct pinned leaves and database credentials. Independent SCRAM tests verified the five roles and rejected altered receipts, missing grants and extra privileges. The protected joined run sent a Bridge grant request, three Pickup evidence reports and one Pickup projection through the new mTLS group. Signed-in Chrome verified reciprocal media and one End, followed by two terminal receipts, Wrap-up, Complete replay and Next. The independent release candidate also passed a default-off signed-in canary. [Bridge and Pickup SQL qualification](../bin/projectpoutine-v2/callback-332-protected-release/physical-delivery-readiness-scram-matrix.log) · [Protected joined qualification](../bin/projectpoutine-v2/callback-332-protected-release/bridge-pickup-dedicated-mtls-joined.log)

The guarded Browser procedure passed separate claim-first and revoke-first SCRAM rehearsals after real signed-in Chrome bind. A winning claim preserved only its original witness grant when authority was revoked. A winning revoke blocked the subsequent claim and disabled both grants. The Browser runtime could neither authorize nor check out before arming. [Claim-first rehearsal](../bin/projectpoutine-v2/callback-332-protected-release/native-browser-facade-claim-first.log) · [Revoke-first rehearsal](../bin/projectpoutine-v2/callback-332-protected-release/native-browser-facade-revoke-first-retry.log)

The untagged Platform now hands the committed Browser slot to the guarded runtime without a second bind or epoch advance. The bound owner receives the exact first SDP answer before Ready. After Ready, the owner lease is required. An early exact checkout while the Browser runtime role was sealed did not consume the offer. Independent rehearsals of the deployed digest opened the Browser and Station SCRAM roles after arm and verified one accepted mTLS checkout. Claim-first retained exactly two witness evidence rows after revocation, and revoke-first left zero claims and evidence. Each run preserved the original cutoff. [Claim-first qualification](../bin/projectpoutine-v2/callback-332-protected-release/station-activation-final-claim-first-dec10.log) · [Revoke-first qualification](../bin/projectpoutine-v2/callback-332-protected-release/station-activation-final-revoke-first-verified-dec10.log)

The installed activation catalog now contains escrow, grant arm, guarded Browser runtime, Park readiness and physical delivery readiness. The installed renderer binds the operator entry points to the exact local PostgreSQL system and database OID. The independent clone refused the wrong target, wrong role and held migration lock. An injected late fault rolled back the catalog changes, and apply, replay and readback returned the same receipt. The installed migration committed with actor logins sealed and no native grants or claims. A signed-in canary passed against the updated catalog. [Independent catalog qualification](../bin/projectpoutine-v2/callback-332-protected-release/station-activation-catalog-clone-final-dec10.log) · [Installed catalog receipt](../bin/projectpoutine-v2/callback-332-protected-release/installed-station-activation-catalog.log) · [Post-migration canary](../bin/projectpoutine-v2/callback-332-protected-release/installed-station-activation-catalog-canary.log)

The staged pre-bridge Platform profile provides Park checkpoint, recipient eligibility, physical custody attestation and physical transfer through four purpose-pinned roles on the same tenant and runtime as Browser and Station activation. The installed-schema clone verified four independent SCRAM and mTLS roles, then processed the scoped Park-to-custody flow using fixture evidence. Dropping the transfer response after commit produced one stored transfer and an outcome-only replay. The Linux Browser adapter and `voicewatch` binaries build with a direct private transport that requires a fixed address, exact server certificate fingerprint and purpose-specific TLS identity. Ordinary deployments and legacy fixture clients use their original transport when the profile is absent. [Recipient clone](../bin/projectpoutine-v2/callback-332-protected-release/recipient-activation-clone.log) · [Worker tests](../bin/projectpoutine-v2/callback-332-protected-release/recipient-activation-worker-tests.log) · [Staged Platform canary](../bin/projectpoutine-v2/callback-332-protected-release/recipient-activation-default-off-canary.log)

The native Pickup reporter is now part of the Linux `voicewatch` binary. The custody relay hands it the verified FreeSWITCH Bridge observation after matching the committed grant to the acknowledged recipient Park proof. The reporter runs under its own Unix identity, consumes the observation once, and submits the original event sequence and clocks to the Pickup receiver. The isolated local FreeSWITCH run used the untagged relay and reporter with a synthetic SIP caller. Signed-in Chrome reached Connected with reciprocal PCMU, End, Wrap-up and Complete. [Joined qualification](../bin/projectpoutine-v2/callback-332-protected-release/native-pickup-production-joined.log)

The Bridge broker now publishes its committed grant before the first FreeSWITCH command. The relay and Pickup reporter derive both inputs from the same canonical file, using separate read-only mounts of the broker's Pod volume. The joined synthetic call confirmed this publication, durable Pickup, reciprocal PCMU, End, paired terminal receipts, Wrap-up, Complete, and Next. [Bridge broker qualification](../bin/projectpoutine-v2/callback-332-protected-release/native-bridge-audit-joined.log)

The installed Platform adds a default-off Connected Broker profile and exact tenant/runtime owner entry points for End, Wrap-up, and Complete. Catalog apply, replay, owner/ACL checks, and missing-scope denial passed on the installed-schema clone. The additive catalog is installed, and the Platform candidate passed its ordinary signed-in canary before both deployments rolled out. [Owner catalog qualification](../bin/projectpoutine-v2/callback-332-protected-release/physical-owner-facade-clone.log) · [Installed owner catalog](../bin/projectpoutine-v2/callback-332-protected-release/physical-owner-catalog-installed.log) · [Platform canary](../bin/projectpoutine-v2/callback-332-owner-candidate/default-off-canary.log)

The installed FreeSWITCH Deployment is Ready on the native-worker image. Its rollout retained the original journal volume and delivery journal and passed two ordinary call observations and the isolated SIP admission checks. A signed-in Platform canary passed again after both rollouts. [Installed FreeSWITCH verification](../bin/projectpoutine-v2/callback-332-owner-candidate/voice-installed.log) · [Post-rollout Platform canary](../bin/projectpoutine-v2/callback-332-owner-candidate/installed-platform-canary.log)

Installed V2 now has the Station operator catalog and the plan-pinned Linux enrollment launcher. The operator checks the signed plan, offer revision, current switch and Platform scope before staging. It can invoke the dedicated enrollment actor and atomically prepare and arm the exact promoted reservation when the registered worker is present. The independent clone verified insertion from a matching offer, rollback, replay, revoked replay, and rejection of changed or invalid offer revisions. The `Set-VoiceRoute.ps1` local Station opt-in passed separate clone checks for fresh binding and epoch initialization, exact replay, wrong workflow, and refusal to widen an existing route. [Operator catalog qualification](../bin/projectpoutine-v2/callback-332-protected-release/station-operator-plan-clone.log) · [Installed operator catalog](../bin/projectpoutine-v2/callback-332-operator-candidate/installed-operator-catalog.log) · [Route qualification](../bin/projectpoutine-v2/callback-332-protected-release/station-voice-route-clone.log) · [Installed launcher](../bin/projectpoutine-v2/callback-332-operator-candidate/voice-installed.log)

The dedicated Station enrollment Pod is installed and Ready. It runs separately from FreeSWITCH, has its own mTLS client identity, and can reach only the Platform enrollment port. The publisher has a writable plan mount and no access to the launcher's TLS volume. The isolated test accepted byte-identical replay and rejected a changed plan. The operator now derives the launcher plan from the original reservation and private ingress, and runs enrollment separately from arm so Chrome can bind between them. [Isolated launcher qualification](../bin/projectpoutine-v2/callback-332-operator-candidate/launcher-isolated.log) · [Installed launcher](../bin/projectpoutine-v2/callback-332-operator-candidate/launcher-installed.log) · [Network readback](../bin/projectpoutine-v2/callback-332-operator-candidate/launcher-network-readback.log)

The Platform rollout moved Browser epoch acquisition to the first authenticated, committed Start. Startup can verify the control role without spending the epoch. Connected and Owner checks run after the protected Browser and Station services are associated. The installed signed-in default-off canary passed. [Platform canary](../bin/projectpoutine-v2/callback-332-bootstrap-order-candidate/installed-platform-canary.log)

The installed FreeSWITCH runtime now loads independent Station credentials. It answered signed, read-only Station and recipient admission status challenges and rejected altered signatures. The rollout retained the observation volume and delivery journal. Ordinary SIP, reciprocal PCMU, journal, and local isolation checks passed afterward. [Native Station rollout](../bin/projectpoutine-v2/callback-332-protected-release/installed-native-station.log) · [Ordinary call verification](../bin/projectpoutine-v2/callback-332-protected-release/installed-native-station-ordinary.log)

The installed Platform tenant profile is Ready with dedicated Browser and Station client CAs and the existing Enrollment launcher identity. The synthetic tenant `f5bbc6f9-e004-477e-8953-0788632f00cc` has one published callback workflow and one enabled local route, generation `1a53a236-fce9-4d4c-a41f-c4651cf9450d`. Browser runtime, Station claim, and Station witness database logins stay sealed before arm. The installed recipient registration operation requires the exact staged plan, armed reservation, and live Browser scope; a readback on the installed catalog verified that unstaged registration is denied. [Platform profile](../bin/projectpoutine-v2/callback-332-worker-trust-candidate/installed-bootstrap-profile.log) · [Local route](../bin/projectpoutine-v2/callback-332-worker-trust-candidate/installed-synthetic-voice-route.log) · [Recipient registration](../bin/projectpoutine-v2/callback-332-worker-trust-candidate/installed-recipient-registration.log)

The December 13 rollout qualified the exact worker layout in an isolated Pod with denied ingress and egress. It then added the three standby workers to installed Voice on the existing digest and observation storage. The normal loopback echo and both client- and switch-originated teardown paths passed for observed and admitted calls. The bare enrollment Pod was reconstructed with the original immutable identity after it failed during the lab restart. Its plan volume is empty. [Worker installer](../deploy/local/Install-CallbackStationWorkers.ps1) · [Launcher readback](../deploy/local/Install-CallbackStationLauncher.ps1)

The offer-plan command now requires the UUID and revision from the original signed-in Reserve request. Independent PowerShell verification covered exact preservation and rejection before capability publication. The signed-in Chrome composition still has to exercise the command on an independent clone, then use the installed scoped actors to verify recipient order, reciprocal media, Pickup, End, Wrap-up, Complete replay, and Next. [Offer plan](../deploy/local/New-CallbackStationOfferPlan.ps1)

The registration driver now verifies the installed purpose pins and opens one bounded PostgreSQL session. Delivery and completion register together before the driver acknowledges the exact native transfer challenge. The opt-in transfer worker holds the authenticated grant until the matching acknowledgment and EOF arrive inside the original cutoff. PostgreSQL transport, Linux pipes, and lost-acknowledgment behavior passed separate checks. The current installed image still runs the original workers. Closeout requires composing and qualifying the protected actors, private pipes, and durable End and terminal spools before the installed attempt. [Registration driver](../deploy/local/Register-CallbackStationAttempt.cjs) · [Native transfer gate](../cmd/voicewatch/station_physical_transfer_gate_linux.go)

Fresh local SIP intake on the current Voice boot produced a waiting callback. The original synthetic Agent took the older offer whose native call row had aged out. The approved second synthetic Agent received the fresh offer through keyboard Next. With the original keyboard Reserve paused in Chrome, the installed offer-plan command preserved its exact UUID, offer revision, session digest, and switch core before the original cutoff. Both browser sessions closed and the temporary capability was removed by matching its digest to the same Voice Pod. The second Agent and its membership remain in the synthetic acceptance tenant. PostgreSQL showed zero operator plans, held reservations, and unsettled claims. [Local intake verifier](../cmd/voicewatch/callback_intake_installed_linux_test.go) · [Installed offer-plan command](../deploy/local/New-CallbackStationOfferPlan.ps1)

Recipient eligibility and custody schema is installed with all eight new roles sealed and no enrollment or enabled binding. The independent catalog rehearsal passed lock refusal, late rollback of all eight roles and the related schema changes, replay, and ordinary-row preservation. The current Platform image passed signed-in routing on a clone of that installed schema. [Installed receipt](../bin/projectpoutine-v2/callback-332-protected-release/installed-sealed-recipient-custody.log) · [Post-install Platform canary](../bin/projectpoutine-v2/callback-332-protected-release/post-recipient-custody-platform-canary.log)

The signed-in browser and untagged adapter reached the exact protected Agent Park and committed one physical custody transfer. A fresh grant admitted one real recipient inside the shorter native deadline, and the read-only inspector recovered both terminal receipts after the writer was killed. Losing the first response left the original anchor unchanged through Agent hangup and created no recipient action. Both runs kept capacity held. Continue with the separate bridge authority, native bridge commitment, authenticated pickup, and normal joined End and disposition. [Physical transfer](V2_IMPLEMENTATION_PLAN.md#332-short-lived-physical-custody-transfer-grant) · [Native deadline](V2_IMPLEMENTATION_PLAN.md#332-native-recipient-admission-window) · [Paired custody](V2_IMPLEMENTATION_PLAN.md#332-physical-recipient-admission-and-paired-terminal-custody)

Signed-in qualification also verified the exact recipient's protected Answer and Park and the original writer's durable version 5 proof. A pidfd kill before rename preserved version 4. A kill after durable rename and before acknowledgment preserved version 5. Both originals stayed byte-identical through independent SIP teardown of both legs and capacity remained held. The scratch no-answer due worker passed PostgreSQL and Redis restart and capacity controls. [Physical Park proof](V2_IMPLEMENTATION_PLAN.md#332-local-physical-b-answer-and-park-proof-custody) · [Scratch due resumption](V2_IMPLEMENTATION_PLAN.md#333-scratch-due-resumption-after-a-verified-no-answer)

The original physical pair has verified reciprocal PCMU, authenticated pickup, keyboard End, version 6 terminal intake, and Wrap-up. Ordinary Complete and Next passed, including exact completion recovery after TLS response loss. Signed-in Call Later passed actual TLS response loss after independent PostgreSQL readback. The lifecycle API passed PostgreSQL scope, revocation, and cohort limit checks. Scoped physical pickup History and the 390-pixel lifecycle view passed. [Physical pickup](V2_IMPLEMENTATION_PLAN.md#332-physical-pickup-after-independently-verified-reciprocal-media) · [Physical End and Wrap-up](V2_IMPLEMENTATION_PLAN.md#332-durable-end-request-on-the-original-physical-pair) · [Manual Call Later](V2_IMPLEMENTATION_PLAN.md#333-scratch-manual-call-later-from-verified-wrap-up)

**Callback quota and menu-proof hardening is installed on local V2.** Both exact Platform Deployments and the voice Deployment became Ready at the hardened 3.31 pins. The journal rollback command passed a disposable rehearsal with the exact prior observer. Use it only after reconciliation with the active writer stopped. [Remediation decisions](V2_IMPLEMENTATION_PLAN.md#331-security-remediations-for-callback-availability) · [Rollback preparation](V2_IMPLEMENTATION_PLAN.md#331-observer-rollback-preparation)

The default-off private Platform claim and physical relay have now passed end to end. PostgreSQL stored the two unchanged raw event clocks and the separate signed Answer commitment, and a fresh witness recovered the original receipt after the first acknowledgment was dropped. The v2 claim passed first-response and rollback tests. The untagged executor then passed simulated TLS and native command tests. The next gate puts that executor and its protected capability handoff on a live pinned switch. [Physical delivery](V2_IMPLEMENTATION_PLAN.md#332-physical-evidence-delivery-under-the-original-station-claim) · [Executor claim](V2_IMPLEMENTATION_PLAN.md#332-committed-metadata-for-the-private-agent-station-executor) · [Executor protocol](V2_IMPLEMENTATION_PLAN.md#332-untagged-agent-station-executor-protocol)

The signed-in durable End fixture passed both committed teardown and proof loss on the pinned native End candidate. Both SIP peers closed in each run. The existing paired proof path allowed original-owner disposition in the successful case. In the proof-loss case the callback stayed active, its revision was unchanged, and settlement and disposition were denied. [Joined End](V2_IMPLEMENTATION_PLAN.md#332-joined-signed-in-durable-end-fixture)

The protected receipt spool reopened 192 slots and replayed old-boot evidence. Separate tests covered lost acknowledgements after database commit. The combined live run replaced the receipt-only observer after SIGKILL, acquired the same writer lock and delivered all three saved receipts with their original digest. Missing native events still require exact proof or independently verified runtime drain. [Receipt recovery pilot](V2_IMPLEMENTATION_PLAN.md#332-protected-callback-receipt-recovery-pilot) · [Live observer replacement](V2_IMPLEMENTATION_PLAN.md#332-live-callback-receipt-observer-replacement)

The inbound End, browser session fence, typed callback offer and no-dispatch reservation passed isolated PostgreSQL checks. The normal HTTP and Chrome reservation and cancellation paths passed with two signed-in sessions. The shared native recipient admission fixture passed matched Agent BYE, revocation, expiry and lost-reply cases. The protected Sofia fixture verified exact Answer and Park, peer BYE after commitment, peer CANCEL before commitment, and silent BYE or timeout with zero incoming RTP. The deployed schema is still 3.31 and product callback flags default off. [Offers and reservations](V2_IMPLEMENTATION_PLAN.md#332-callback-offers-and-no-dispatch-reservations) · [Native recipient admission](V2_IMPLEMENTATION_PLAN.md#332-shared-native-admission-and-revocation-trial) · [Protected station trial](V2_IMPLEMENTATION_PLAN.md#332-protected-agent-station-trial)

The signed-in protected Agent station qualification passed in one disposable V2 run. Chrome reserved the callback, selected loopback ICE-TCP and reached native Answer and Park. The signed-in cancellation kept capacity occupied while the terminal receipt was withheld. A changed digest was rejected, and the exact native terminal receipt released the assignment once. The two-session no-dispatch regression passed. In the separate native recipient trial, an exact signed join allowed one local SIP dialog. Revocation, Agent BYE, generation retirement and expiry blocked admission. Loss of terminal evidence after possible origination must retain capacity until every required leg has exact proof or the old runtime generation is independently verified drained. [Joined station qualification](V2_IMPLEMENTATION_PLAN.md#332-signed-in-protected-agent-station-qualification) · [Protected recipient fixture](V2_IMPLEMENTATION_PLAN.md#332-native-recipient-admission-from-the-protected-agent-station)

The hardened Platform passed dependency-backed startup and signed-in routing against the scratch database and loopback Redis before rollout. The canary preserved the installed database fingerprint and all 12 parked Chat threads. The hardened observer passed six stock SIP regressions in a disposable switch. [Packaging and qualification evidence](V2_IMPLEMENTATION_PLAN.md#331-observer-rollback-preparation)

### Before making changes

1. Use the contact-center-team skill. Review [the deployed release](../deploy/local/StateRelease.md), [local recovery](../deploy/local/RecoveryNext.md), [extended qualification](../deploy/local/ExtendedNext.md), Appendices E through I and the relevant workspace requirements. Identifiers through 3.124 are reserved for existing records. Do not infer the completed milestone count from the last identifier. Score the exact integration proposal before implementation. [Implementation plan](V2_IMPLEMENTATION_PLAN.md) / [Workspace requirements](Workspaces/)
2. Run `git status --short`, `git log -1 --oneline`, and inspect the existing diff. At the 3.38 handoff HEAD was `17e56473`, with substantial verified work in modified and untracked files. Continue from the current local tree. If resuming from a fresh checkout, obtain a checkpoint containing that work first. Preserve existing edits and leave commit and push for a separate request.
3. Run the read-only checks above against `desktop-linux` and the V2 kubeconfig, context and namespace. Confirm image digests, workload readiness, disabled voice fixture bindings and zero live sessions before changing the lab. Keep all candidate workloads, ports, credentials and state V2-owned. Use only synthetic loopback endpoints. Leave the default kubeconfig and V1 resources untouched. V1 may supply missing configuration facts when V2 documentation is insufficient. Base design on the V2 requirements. [Local runtime runbook](../deploy/local/README.md)

### Rerun physical terminal and connected teardown cases

Run each case serially against the disposable switch so each verifies its own cleanup. The natural recipient case uses the physical bridge candidate and requires signed-in pickup plus the original V6 anchor before the recipient sends BYE. For terminal faults, use `-CallbackStationPhysicalWrapRecipientBye -CallbackStationPhysicalWrap loss`, `partial` or `preack` with the same candidate and common options. Include `-CallbackStationPhysicalCPUHeadroom` to reproduce the successful TLS response-loss run with two-core caps for disposable Platform and PostgreSQL. [Physical terminal qualification](V2_IMPLEMENTATION_PLAN.md#332-durable-end-request-on-the-original-physical-pair)

```powershell
$physical = @{
    CallbackQualification = $true
    CallbackStation = $true
    CallbackStationRelayNativeMode = 'browser-delivery'
    CallbackStationRecipientProof = 'live'
    CallbackStationPhysicalCustody = 'live'
    CallbackStationCustodyContinuity = 'live'
    CallbackStationPhysicalTransfer = 'live'
    CallbackStationPhysicalAdmission = $true
    CallbackStationPhysicalParkProof = 'live'
    CallbackStationPhysicalParkIntake = 'live'
    CallbackStationPhysicalBridge = 'live'
    CallbackStationPhysicalPickup = 'live'
    ExpectedDigest = 'sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e'
}
$bridgeCandidate = 'sha256:d528a1cf6ce449a6b3b824290319cea156eaacf64c890ef14e43a655c8de4bdf'
& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $bridgeCandidate -CallbackStationPhysicalWrap natural

$connectedCandidate = 'sha256:03d87f269580d7f6add16202f105999ca85084f1757a7dcd1cc8fabd57dfe9be'
& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedCandidate `
    -CallbackStationPhysicalConnectedMint live -CallbackStationPhysicalConnectedMedia native-ack-loss

& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedCandidate `
    -CallbackStationPhysicalConnectedMint live -CallbackStationPhysicalConnectedMedia adapter-loss `
    -CallbackStationPhysicalCPUHeadroom

& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedCandidate `
    -CallbackStationPhysicalConnectedMint live -CallbackStationPhysicalConnectedMedia generation-retire `
    -CallbackStationPhysicalCPUHeadroom

& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedCandidate `
    -CallbackStationPhysicalConnectedMint live -CallbackStationPhysicalConnectedMedia generation-retire `
    -CallbackStationPhysicalConnectedEndAuthority -CallbackStationPhysicalCPUHeadroom

$connectedEndCandidate = 'sha256:d543d559ad1759397fa7fd7ec825394e5298645f316257c4ade4457aab00724e'
& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedEndCandidate `
    -CallbackStationPhysicalConnectedMint live -CallbackStationPhysicalConnectedMedia end-after-setup `
    -CallbackStationPhysicalCPUHeadroom

& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedEndCandidate `
    -CallbackStationPhysicalConnectedMint live -CallbackStationPhysicalConnectedMedia end-after-setup `
    -CallbackStationPhysicalConnectedEndReplyLoss -CallbackStationPhysicalCPUHeadroom

& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedEndCandidate `
    -CallbackStationPhysicalConnectedMint live -CallbackStationPhysicalConnectedMedia end-after-setup `
    -CallbackStationPhysicalConnectedEndRetireFirst -CallbackStationPhysicalCPUHeadroom

& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedEndCandidate `
    -CallbackStationPhysicalConnectedMint live -CallbackStationPhysicalConnectedMedia end-after-setup `
    -CallbackStationPhysicalConnectedAgentEnd live -CallbackStationPhysicalWrap live -CallbackStationPhysicalComplete live `
    -CallbackStationPhysicalCPUHeadroom

& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedEndCandidate `
    -CallbackStationPhysicalConnectedMint live -CallbackStationPhysicalConnectedMedia generation-retire `
    -CallbackStationPhysicalConnectedAgentEnd loss -CallbackStationPhysicalCPUHeadroom

& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedEndCandidate `
    -CallbackStationPhysicalConnectedMint live -CallbackStationPhysicalConnectedMedia end-after-setup `
    -CallbackStationPhysicalConnectedAgentEnd live -CallbackStationPhysicalEndDispatch `
    -CallbackStationPhysicalWrap live -CallbackStationPhysicalComplete live -CallbackStationPhysicalCPUHeadroom

& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedEndCandidate `
    -CallbackStationPhysicalConnectedMint live -CallbackStationPhysicalConnectedMedia generation-retire `
    -CallbackStationPhysicalConnectedAgentEnd loss -CallbackStationPhysicalEndDispatch -CallbackStationPhysicalCPUHeadroom

& ./deploy/voice/Test-Voice.ps1 @physical -QualificationImageDigest $connectedEndCandidate `
    -CallbackStationPhysicalEnd live -CallbackStationPhysicalWrap live -CallbackStationPhysicalComplete live `
    -CallbackStationPhysicalCPUHeadroom
```

### Rerun the 3.32 signed-in callback and terminal proof loss

Run both disposable browser cases from the repository root. The second run verifies retained capacity after losing authenticated terminal proof. [Browser and proof-loss evidence](V2_IMPLEMENTATION_PLAN.md#332-signed-in-callback-bridge-and-disposition)

```powershell
$joinedCallback = @{
    CallbackQualification = $true
    CallbackStation = $true
    CallbackStationBrowser = $true
    CallbackStationBrowserBridge = $true
    ExpectedDigest = 'sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e'
    QualificationImageDigest = 'sha256:cad3ae9e196f235556f8a75e3feacef02e88b3fb5b1f22ebede18b312ad81d87'
}
& ./deploy/voice/Test-Voice.ps1 @joinedCallback
& ./deploy/voice/Test-Voice.ps1 @joinedCallback -CallbackStationProofLoss
```

### Rerun the 3.32 private Agent station service

The disposable database receives the separate executor and witness roles. The untagged Platform test uses the normal private mTLS handler and synthetic station evidence. [Private service scope](V2_IMPLEMENTATION_PLAN.md#332-default-off-private-agent-station-service)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationBrowser `
    -CallbackStationPersistence -CallbackStationService `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717
```

### Rerun the 3.32 Agent station evidence relay

The protocol run uses fake ESL frames and real Linux Unix credentials. Each native mode uses a fresh disposable pod with separate relay and witness processes. [Relay protocol](V2_IMPLEMENTATION_PLAN.md#332-read-only-agent-station-evidence-relay-protocol) · [Physical relay](V2_IMPLEMENTATION_PLAN.md#332-physical-agent-station-evidence-relay)

```powershell
$stationRelay = @{
    CallbackQualification = $true
    CallbackStation = $true
    ExpectedDigest = 'sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e'
    QualificationImageDigest = 'sha256:eb046d8bc51f6ed854e5cfef867298699ca8093f8e2a5389d10480c0c91426e8'
}
& ./deploy/voice/Test-Voice.ps1 @stationRelay -CallbackStationRelayProtocol
& ./deploy/voice/Test-Voice.ps1 @stationRelay -CallbackStationExecutorProtocol
foreach ($mode in @('positive','bad-password','bad-mac','kill-after-park','pair-delivery','executor-delivery','executor-stale-ready')) {
    & ./deploy/voice/Test-Voice.ps1 @stationRelay -CallbackStationRelayNativeMode $mode
}
```

The executor delivery mode exercises the first v2 claim and the one-use SIP handoff. The stale readiness mode verifies that the original claim stays held and the switch creates no Agent leg. [Executor evidence](V2_IMPLEMENTATION_PLAN.md#332-live-agent-station-executor-and-one-use-sip-handoff)

### Rerun the 3.32 signed-in pending connection

The disposable run exercises normal Agent Connect and Poll in Chrome. It preserves the exact session and hash-only intent across a Platform process replacement, then runs the default-off reservation. The separate persistence mode verifies that only a fresh committed intent publishes one in-memory offer. The private adapter link exercises the default-off mTLS signaling and linked station claim with synthetic signaling. Continue by connecting a real Chrome peer through browsermedia to one protected Agent leg. [Pending connection evidence](V2_IMPLEMENTATION_PLAN.md#332-signed-in-pending-callback-connection) · [Signaling handoff evidence](V2_IMPLEMENTATION_PLAN.md#332-bounded-callback-signaling-handoff) · [Private adapter evidence](V2_IMPLEMENTATION_PLAN.md#332-private-browser-adapter-signaling-and-station-claim-link)

```powershell
$pendingCallback = @{
    CallbackQualification = $true
    CallbackStation = $true
    CallbackStationBrowser = $true
    ExpectedDigest = 'sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e'
    QualificationImageDigest = 'sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717'
}
& ./deploy/voice/Test-Voice.ps1 @pendingCallback -CallbackStationBrowserIntent
& ./deploy/voice/Test-Voice.ps1 @pendingCallback -CallbackStationPersistence
& ./deploy/voice/Test-Voice.ps1 @pendingCallback -CallbackStationPersistence -CallbackStationService -CallbackStationBrowserLink
& ./deploy/voice/Test-Voice.ps1 @pendingCallback -CallbackStationPersistence -CallbackStationService -CallbackStationBrowserLink -CallbackStationRecipientEligibility
```

### Rerun the 3.32 protected Agent browser media fixture

The disposable browser-media modes use the imported executor candidate, an untagged browser adapter and private PostgreSQL. The positive mode verified advancing Chrome PCMU, one protected Agent Park and terminal, and exact witness replay. The delayed mode withheld readiness past the cutoff and verified no Agent leg with the original claim still held. The normal local recipient and joined Agent workflow are the remaining product integration. [Active browser evidence](V2_IMPLEMENTATION_PLAN.md#332-live-browser-media-at-the-protected-agent-station)

```powershell
$browserMedia = @{
    CallbackQualification = $true
    CallbackStation = $true
    ExpectedDigest = 'sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e'
    QualificationImageDigest = 'sha256:eb046d8bc51f6ed854e5cfef867298699ca8093f8e2a5389d10480c0c91426e8'
}
& ./deploy/voice/Test-Voice.ps1 @browserMedia -CallbackStationRelayNativeMode browser-delivery
& ./deploy/voice/Test-Voice.ps1 @browserMedia -CallbackStationRelayNativeMode browser-stale-ready
```

### Rerun the 3.32 one-use Park checkpoint

The disposable executor fixture runs the read-only Park observer alongside the final-pair relay. It verifies one exact observation before BYE and refusal after either a prior read or an observed terminal. [Park checkpoint scope](V2_IMPLEMENTATION_PLAN.md#332-one-use-native-agent-park-observation)

```powershell
& ./deploy/voice/Test-Voice.ps1 @browserMedia -CallbackStationRelayNativeMode executor-delivery -CallbackStationParkCheckpoint live
& ./deploy/voice/Test-Voice.ps1 @browserMedia -CallbackStationRelayNativeMode executor-delivery -CallbackStationParkCheckpoint terminal-first
& ./deploy/voice/Test-Voice.ps1 @browserMedia -CallbackStationRelayProtocol
```

### Rerun 3.32 physical eligibility and terminal custody

Use the same `$browserMedia` configuration. The first two runs compare live Park intake, expiry and paired witness recovery. The next two reopen the read-only terminal journal after the original writer is killed.

```powershell
& ./deploy/voice/Test-Voice.ps1 @browserMedia -CallbackStationRelayNativeMode browser-delivery -CallbackStationRecipientProof live
& ./deploy/voice/Test-Voice.ps1 @browserMedia -CallbackStationRelayNativeMode browser-delivery -CallbackStationRecipientProof stale
& ./deploy/voice/Test-Voice.ps1 @browserMedia -CallbackStationRecipient -CallbackStationTerminalCustody both
& ./deploy/voice/Test-Voice.ps1 @browserMedia -CallbackStationRecipient -CallbackStationTerminalCustody partial
```

### Rerun the 3.32 station claim authority pilot

The runner installs the optional migration twice in scratch PostgreSQL. It checks distinct login credentials and runs joined lifecycle, offer, reservation and station regressions. [Pilot evidence](V2_IMPLEMENTATION_PLAN.md#332-least-privilege-station-claim-pilot)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationBrowser `
    -CallbackStationPersistence -CallbackStationClaimAuthority `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717
```

### Rerun the 3.32 protected receipt recovery pilot

The protected bridge runner also exercises the tagged receipt spool in its private Linux pod. [Receipt and bridge evidence](V2_IMPLEMENTATION_PLAN.md#332-protected-callback-receipt-recovery-pilot)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationRecipient -CallbackStationBridge `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:cad3ae9e196f235556f8a75e3feacef02e88b3fb5b1f22ebede18b312ad81d87
```

### Rerun the 3.32 authenticated receipt ingestion pilot

The combined scratch run tests the receipt inbox and station claim authority with independent PostgreSQL logins. The receiver uses test certificates over TLS 1.3 on pod loopback. [Ingestion qualification](V2_IMPLEMENTATION_PLAN.md#332-authenticated-callback-receipt-ingestion-pilot)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationBrowser `
    -CallbackStationPersistence -CallbackStationClaimAuthority -CallbackStationReceiptIngress `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717
```

### Rerun the 3.32 live receipt observer replacement

Run both cases from the repository root. Each uses its own private rootless pod, scratch database and signed-in browser session. [Observer recovery evidence](V2_IMPLEMENTATION_PLAN.md#332-live-callback-receipt-observer-replacement)

```powershell
$observerRecovery = @{
    CallbackQualification = $true
    CallbackStation = $true
    CallbackStationBrowser = $true
    CallbackStationBrowserBridge = $true
    CallbackStationObserverRecovery = $true
    ExpectedDigest = 'sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e'
    QualificationImageDigest = 'sha256:cad3ae9e196f235556f8a75e3feacef02e88b3fb5b1f22ebede18b312ad81d87'
}
& ./deploy/voice/Test-Voice.ps1 @observerRecovery
& ./deploy/voice/Test-Voice.ps1 @observerRecovery -CallbackStationProofLoss
```

### Rerun the 3.32 authenticated pickup projection pilot

The scratch runner applies the separate claim, receipt intake and pickup projection migrations twice. It checks the three runtime credentials, exact pickup, rollback and replay alongside the callback lifecycle regressions. [Pickup projection](V2_IMPLEMENTATION_PLAN.md#332-authenticated-receipt-pickup-projection-pilot)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationBrowser `
    -CallbackStationPersistence -CallbackStationClaimAuthority -CallbackStationReceiptIngress -CallbackPickupProjection `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717
```

### Rerun the 3.32 physical Park proof intake

Run the pinned physical admission command with `-CallbackStationPhysicalParkProof live -CallbackStationPhysicalParkIntake live` and use candidate `sha256:0b139e3afd544996410f6b52949b7cc2abc2e0a3783bfdae2f1e4d8ec7d865e5`. For true response loss, change intake to `loss`. For the original writer kill before acknowledgment, use `-CallbackStationPhysicalParkProof pre-ack -CallbackStationPhysicalParkIntake preack`. [Physical proof intake](V2_IMPLEMENTATION_PLAN.md#332-durable-intake-for-the-physical-park-proof)

### Rerun the 3.34 scoped pickup History pilot

To run only the 3.34 scoped History read with the same private authenticated pickup dependency, add `-CallbackQualifiedPickupHistory` to the preceding pickup command. This uses the real History relay and projector with separate PostgreSQL logins and tests current Supervisor and Reporting sessions. [Scoped History evidence](V2_IMPLEMENTATION_PLAN.md#334-scratch-queue-scoped-callback-pickup-counts)

### Rerun the 3.32 authenticated paired terminal settlement pilot

The disposable runner installs the claim, intake, pickup and Wrap-up authorities twice and tests their distinct PostgreSQL logins. [Paired terminal settlement](V2_IMPLEMENTATION_PLAN.md#332-authenticated-paired-terminal-settlement-pilot)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationBrowser `
    -CallbackStationPersistence -CallbackStationClaimAuthority -CallbackStationReceiptIngress `
    -CallbackPickupProjection -CallbackTerminalSettlement `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717
```

### Rerun the 3.32 durable callback End intent and claim pilot

This run checks the distinct owner and worker credentials in the same disposable database as the earlier receipt and lifecycle pilots. [Durable End intent and claim](V2_IMPLEMENTATION_PLAN.md#332-durable-callback-end-intent-and-claim-pilot)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationBrowser `
    -CallbackStationPersistence -CallbackStationClaimAuthority -CallbackStationReceiptIngress `
    -CallbackPickupProjection -CallbackTerminalSettlement -CallbackDurableEnd `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717
```

### Rerun the 3.32 signed-in native End and proof loss

Both cases use the pinned End image and their own signed-in Chrome and scratch PostgreSQL fixtures. [Joined End qualification](V2_IMPLEMENTATION_PLAN.md#332-joined-signed-in-durable-end-fixture)

```powershell
$nativeEnd = @{
    CallbackQualification = $true
    CallbackStation = $true
    CallbackStationBrowser = $true
    CallbackStationBrowserBridge = $true
    CallbackStationBrowserNativeEnd = $true
    ExpectedDigest = 'sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e'
    QualificationImageDigest = 'sha256:ef25719b3c6713386610b41f14bea2b071625bcf52310341c43c1507ce687da8'
}
& ./deploy/voice/Test-Voice.ps1 @nativeEnd
& ./deploy/voice/Test-Voice.ps1 @nativeEnd -CallbackStationProofLoss
```

### Rerun the 3.32 typed timer inbox and Wrap-up recovery

The isolated service logins exercise mTLS intake, durable End and same-Agent recovery without opening a product route. [Typed intake and command scope](V2_IMPLEMENTATION_PLAN.md#332-authenticated-typed-no-answer-receipt-intake) · [Wrap-up recovery evidence](V2_IMPLEMENTATION_PLAN.md#332-wrap-up-recovery-after-the-original-agent-session-ends)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationBrowser `
    -CallbackStationPersistence -CallbackStationClaimAuthority -CallbackStationReceiptIngress `
    -CallbackTimerReceiptIngress -CallbackPickupProjection -CallbackTerminalSettlement -CallbackDurableEnd `
    -CallbackWrapRecovery -CallbackNoAnswerClassification -CallbackNoAnswerConsume `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717
```

### Rerun the 3.32 signed-in Ringing outcomes

Run each switch separately in the V2 lab. The pinned timer candidate exercises authenticated observer replacement and no-answer deferral. The pinned Cancel candidate exercises exact release and the separate missing-Agent-receipt case. [No-answer application](V2_IMPLEMENTATION_PLAN.md#332-signed-in-no-answer-deferral-and-capacity-release) · [Ringing Cancel](V2_IMPLEMENTATION_PLAN.md#332-signed-in-ringing-cancellation)

```powershell
$ringing = @{
    CallbackQualification = $true
    CallbackStation = $true
    CallbackStationBrowser = $true
    CallbackStationBrowserBridge = $true
    ExpectedDigest = 'sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e'
}
$timer = 'sha256:baf63b84de9b7815d0fee3e4468570995eefbc7e2ffc9498a674c4ca8c4d8b91'
$cancel = 'sha256:eb046d8bc51f6ed854e5cfef867298699ca8093f8e2a5389d10480c0c91426e8'
& ./deploy/voice/Test-Voice.ps1 @ringing -QualificationImageDigest $timer -CallbackStationBrowserRingingReceipt -CallbackStationBrowserRingingApply
& ./deploy/voice/Test-Voice.ps1 @ringing -QualificationImageDigest $cancel -CallbackStationBrowserRingingCancel
& ./deploy/voice/Test-Voice.ps1 @ringing -QualificationImageDigest $cancel -CallbackStationBrowserRingingCancel -CallbackStationBrowserRingingCancelLoss
```

### Rerun the 3.32 protected native no-answer diagnostic

This disposable V2 run checks the exact ringing and cancellation transaction, protected bridge regressions and native retirement. [Diagnostic evidence](V2_IMPLEMENTATION_PLAN.md#332-protected-native-no-answer-diagnostic)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation `
    -CallbackStationRecipient -CallbackStationBridge -CallbackStationNoAnswer `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:ef25719b3c6713386610b41f14bea2b071625bcf52310341c43c1507ce687da8
```

### Rerun the 3.32 qualified native global timer

Use the corrected, digest-pinned offline candidate for native timer, native End and stock SIP regression runs. Each command owns and drains its temporary pod. [Native timer qualification](V2_IMPLEMENTATION_PLAN.md#332-protected-global-timer-provenance)

```powershell
$timerCandidate = @{
    CallbackQualification = $true
    ExpectedDigest = 'sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e'
    QualificationImageDigest = 'sha256:baf63b84de9b7815d0fee3e4468570995eefbc7e2ffc9498a674c4ca8c4d8b91'
}
$protectedStation = @{ CallbackStation = $true; CallbackStationRecipient = $true; CallbackStationBridge = $true }
& ./deploy/voice/Test-Voice.ps1 @timerCandidate @protectedStation -CallbackStationTimerProvenance
& ./deploy/voice/Test-Voice.ps1 @timerCandidate @protectedStation -CallbackStationTimerWitness
& ./deploy/voice/Test-Voice.ps1 @timerCandidate @protectedStation -CallbackStationTimerObserver
& ./deploy/voice/Test-Voice.ps1 @timerCandidate @protectedStation -CallbackStationNativeEnd
& ./deploy/voice/Test-Voice.ps1 @timerCandidate
```

### Rerun the 3.30 native qualification

From the repository root, use the known image digest on the drained V2 runtime. The runner creates and cleans its own candidate and compares the V1 and V2 baselines. [Native evidence](V2_IMPLEMENTATION_PLAN.md#330-native-qualification-passed)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:8e53cee04802f6191a68a5c43488854985ea2878e0bf931e74f79a921eddb343
```

### Rerun the 3.32 isolated native trial

The patched image is imported into the local V2 image store. All ten guarded and six stock-profile cases ran in the disposable lab. The matched Agent BYE and the expiry case each produced zero INVITEs before authorization. The test-only post-authorization pause produced an INVITE 30 ms after cutoff, keeping product activation gated. The lab drained and the deployed 3.31 voice pod stayed in place. [Offline build evidence and native gate](V2_IMPLEMENTATION_PLAN.md#332-native-execution-gate)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackNativeGuard `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:d30feccd5acd45e00e1e22abb6c353eee82f827eabc3fa0eb540a02bce31d1e1
```

### Run the 3.32 kernel receive timestamp witness

The v3 candidate passed timestamp qualification in the V2 lab. The exact negative-control INVITE reached the kernel 30.279 ms after cutoff. This command reproduces the calibration and control in a disposable pod without new privileges. The external physical delivery gate remains open. [Receive timestamp evidence](V2_IMPLEMENTATION_PLAN.md#332-rootless-receive-timestamp-witness)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackNativeGuard -CallbackReceiveTimestamp `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:d30feccd5acd45e00e1e22abb6c353eee82f827eabc3fa0eb540a02bce31d1e1
```

### Rerun the 3.32 local recipient acceptance trial

Use the same pinned v3 image to exercise the local recipient gate, including the deliberate sender pause and a packet received before cutoff but processed after cutoff. The runner also checks exact retransmissions and permits on disposable loopback sockets. [Local acceptance evidence](V2_IMPLEMENTATION_PLAN.md#332-local-recipient-acceptance-deadline)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackNativeGuard -CallbackRecipientAcceptance `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:d30feccd5acd45e00e1e22abb6c353eee82f827eabc3fa0eb540a02bce31d1e1
```

### Rerun the 3.32 native bridge commitment trial

This command uses the imported v4 candidate to verify terminal and expiry ordering at the bridge handoff, protected-pair routing, and the exact native commitment followed by reciprocal media. [Bridge evidence](V2_IMPLEMENTATION_PLAN.md#332-isolated-bridge-commitment-trial)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackNativeGuard -CallbackNativeBridge `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:a79b0fa2bdd57a0d6ce1e0001381775821fb6d64943e3fff702c3247fb5e6fd3
```

### Rerun the 3.32 Agent peer BYE trial

Use the offline peer overlay already imported into the V2 image store. This command verifies the Agent endpoint's own matched BYE while bridge commitment is paused and again after confirmed media. [Peer BYE evidence](V2_IMPLEMENTATION_PLAN.md#332-agent-peer-bye-continuation)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackNativeGuard -CallbackNativeBridge -CallbackPeerBye `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:1962a42b22ce86ccbf5f2ff8478586f1efad75e96dac41862d582dcde673c314
```

### Rerun the 3.32 protected Agent station trial

Use the isolated station image already imported into the V2 image store. The runner adds the private UDP station profile only to its disposable pod and verifies station admission, exact terminal and the silent Park timeout. [Station trial evidence](V2_IMPLEMENTATION_PLAN.md#332-protected-agent-station-trial)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717
```

### Rerun the signed-in protected Agent station qualification

From the V2 repository root, run the joined fixture on the drained lab. It uses the imported station image, a disposable PostgreSQL database, Chrome and Node.js. The runner also exercises two signed-in sessions with the adapter stopped and checks UID-scoped cleanup. [Joined evidence](V2_IMPLEMENTATION_PLAN.md#332-signed-in-protected-agent-station-qualification)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationBrowser `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717
```

### Rerun native recipient admission from the protected station

Use the imported candidate on the drained V2 lab. The runner combines the two private loopback profiles in its disposable pod and checks exact recipient admission and teardown. [Native verification](V2_IMPLEMENTATION_PLAN.md#332-native-recipient-admission-from-the-protected-agent-station)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationRecipient `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:7772ce5315fa761133b5a3e729ec98b277e8393f13efb779ebfa0ddbc0052752
```

### Rerun the shorter native recipient admission window

Use the pinned offline candidate already imported into the V2 lab. The runner verifies timely admission, a queued send that expires before emitting a packet, and a timely packet denied at late admission while the Agent stays parked. [Native admission window evidence](V2_IMPLEMENTATION_PLAN.md#332-native-recipient-admission-window)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationRecipient -CallbackStationAdmissionWindow `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:630c874015ad1d6b21b0840bb7e2ee0a9a777c5736c1c12e2cb317f475a1728b
```

### Rerun physical recipient admission and paired terminal custody

Run each case separately in the V2 lab. The fresh grant produces one recipient and two terminal receipts. The lost response preserves the original anchor and holds the reservation through Agent hangup. [Qualification evidence](V2_IMPLEMENTATION_PLAN.md#332-physical-recipient-admission-and-paired-terminal-custody)

```powershell
foreach ($case in @('live', 'loss')) {
    & ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationRelayNativeMode browser-delivery `
        -CallbackStationRecipientProof live -CallbackStationPhysicalCustody live -CallbackStationCustodyContinuity live `
        -CallbackStationPhysicalTransfer $case -CallbackStationPhysicalAdmission `
        -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
        -QualificationImageDigest sha256:630c874015ad1d6b21b0840bb7e2ee0a9a777c5736c1c12e2cb317f475a1728b
}
```

### Rerun scoped native bridge authorization

The pinned native fixture checks a separate bridge window, exact grant-bound commitment, reciprocal PCMU, and denial after expiry, revocation, or either leg ending. [Qualification evidence](V2_IMPLEMENTATION_PLAN.md#332-scoped-native-bridge-authorization)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationRecipient -CallbackStationWindowedBridge `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:e9f033408bc82a9eeb760d5023f413ab1e564d4878219ee0c9564da351b7ca01
```

### Rerun authenticated physical recipient admission

The pinned native trial runs one isolated recipient reader and one authenticated broker. The separate inspector verifies the receipt with the native public key after teardown. [Native receipt evidence](V2_IMPLEMENTATION_PLAN.md#332-authenticated-physical-recipient-admission-receipt)

```powershell
foreach ($case in @('live', 'late', 'recovery')) {
    & ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationRecipient `
        -CallbackStationRecipientProvenance $case `
        -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
        -QualificationImageDigest sha256:ffb633fc5e3e56c8e7a90526ff08ec2baf4b02060357172f0d4bd191d15188bb
}
```

### Rerun scratch callback deferral and resumption

The disposable PostgreSQL and Redis fixture waits for the original one-minute policy delay. It verifies the callback is absent from candidate matching before it is due, then checks exact queue rank, capacity recovery, competing workers and immutable cancellation and replay. [Due queue design](V2_IMPLEMENTATION_PLAN.md#333-scratch-due-resumption-after-a-verified-no-answer)

```powershell
& ./deploy/voice/Test-Voice.ps1 -CallbackQualification -CallbackStation -CallbackStationBrowser `
    -CallbackStationPersistence -CallbackStationClaimAuthority -CallbackStationReceiptIngress `
    -CallbackTimerReceiptIngress -CallbackPickupProjection -CallbackTerminalSettlement -CallbackDurableEnd `
    -CallbackWrapRecovery -CallbackNoAnswerClassification -CallbackNoAnswerConsume -CallbackDeferral `
    -ExpectedDigest sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e `
    -QualificationImageDigest sha256:516f5be4abe6c53b755e82c99411aa13f05877cd0af6f99b3868fe2572c17717
```

### Proposed order after qualification

The [original milestone sequence](V2_IMPLEMENTATION_PLAN.md#original-scope-and-earlier-test-history) runs from 3.32 through 3.51. The table below keeps the existing callback gates.

| Milestone | Deliverable and exit evidence |
| --- | --- |
| 3.31 · Verified | One pinned, tenant-scoped callback conversion preserves the source and queue order, queues one dormant callback, and ends the inbound leg. Invalid or missing input restores the source. Early BYE creates no callback. |
| 3.32 (closed) | Wire Agent acceptance and native agent-first origination to the durable attempt. Recheck ownership, tenant, assignment and deadline before originating and bridging. Signed-in Chrome completes a real synthetic callback and disposition. Cancel, no-answer, and observer loss release capacity without phantom pickup. |
| 3.33 (closed locally) | Installed V2 passed [signed-in Call Later](evidence/callback-3.33/installed-manual-call-later.json), [platform fault retry](evidence/callback-3.33/installed-platform-preflight-retry.json) and [automatic customer no-answer](evidence/callback-3.33/installed-customer-no-answer.json). The due worker resumed each callback once at its original rank. All trial routes are disabled and drained. |
| 3.34 (closed locally) | Both installed panels verified queue-scoped activity, distinct callbacks, reciprocal pickup, completion, revocation and keyboard use at 390 pixels. |
| 3.35 (closed locally) | [Cumulative local qualification](evidence/callback-3.35/qualification.json) covers delivery, cancellation, replay, worker restart and the six regression areas. |
| 3.36-3.38 (earlier isolated evidence) | Booked admission, shared queue reads and durable alert decisions passed [37 checks](evidence/callback-3.36-3.38/qualification.json). [Rerun and limits](../deploy/local/CallbackNext.md). Installed inventory matched 3.35. |

Before enabling local outbound calls in 3.32, verify exact cancellation and recipient acceptance at the original deadline through the product path. Keep the one-shot fence through outcome reconciliation and the exact native bridge check through media commitment. External routes retain their physical transport gate. Reuse the existing workflow authoring, routing, observer and history entry points where their contracts fit. Update the handoff and plan after each verified milestone. [Existing workflow authoring](../internal/workflowauthor/) · [Platform handlers and workspaces](../cmd/platform/) · [History entry point](../cmd/events/)

### Prompt to paste into a new AI session

> Continue ProjectPoutine V2 in `C:\Users\brent\Documents\ProjectPoutineV2`. Use the `contact-center-team` skill and follow **Start here in a new AI session** in `build_docs_v2/V2_HANDOFF.md`. Preserve verified milestone 3.31, the verified security patches, and the isolated 3.32 trials. Apply the numbered sequence and exit evidence in the implementation plan. Keep the tests on V2 loopback and check the V1 baseline. Record what passes and update the resume point after each gate.

## Remaining work in delivery order

**Tenant Admin deployed to local V2 on 2026-12-24.** In **Permission groups**, settings owners can edit direct account access and delete an assigned group, including the last ordinary group. Members keep account grants and those from other groups. Both operations preserve the inbound activation revision. Older setup services cannot interpret explicit empty permissions. See the [installation receipt](evidence/tenant-admin-v3.md) and [upgrade constraints](V2_IMPLEMENTATION_PLAN.md#workspace-experience).

1. **Agent telephony and live workflow execution.** Expand call controls and workflow bindings. Continue with additional node handlers and IVR choices, configurable voicemail admission, caller returns and queue callbacks, and recording and authorized playback for connected calls. [Implementation plan](V2_IMPLEMENTATION_PLAN.md)
2. **Digital expansion and production delivery.** Build local email IMAP/SMTP fixtures, SMS threading, and provider delivery and reconciliation. Add WhatsApp and the Custom API per the build plan. Verify replay and altered payloads, opt-outs, connector isolation, uncertain outbound effects and recovery. Telegram and X are reserved pending explicit scope in the current plan.
3. **Workspace and governance completion.** Expand tenant administration, permission and lifecycle controls, references and purge, audit, entitlements and quotas. Complete Supervisor intervention and distinct listen, coach and barge permissions, Quality playback, appeals and calibration, and richer Reporting with scoped drilldowns, queue and agent metrics, transfers, SLA definitions and exports. Run keyboard, screen-reader, zoom and narrow-screen checks for all six workspaces. Add Data Tables and Access Rules, guarded web requests, contacts, reporting variables and Agent tools as defined in the build specifications.
4. **Hosted qualification.** Define the cloud region and residency, capacity and recovery objectives, retention, consent and evidence policy. Qualify managed multi-zone Kubernetes, private PostgreSQL with point-in-time recovery, replicated messaging, encrypted object storage, identity and MFA, ingress and a dedicated UDP-capable media edge. Verify backup restoration, failover and fencing, workload limits, noisy-tenant isolation, monitoring and incident operations before any customer rollout.

Use the [implementation plan](V2_IMPLEMENTATION_PLAN.md) for the scored decisions and acceptance gates, the [system build specification](SYSTEM_BUILD_SPEC.md) for detailed contracts, and the [workspace READMEs](Workspaces/) for each role’s functional requirements.
