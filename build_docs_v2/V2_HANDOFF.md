# ProjectPoutine V2 handoff

Verified on December 1, 2026. The standalone local lab supports signed-in workspaces for all six roles, synthetic routing, local web chat and SMS, workflow authoring and synthetic execution, and private SIP calling. The latest delivered product milestone is **3.3, Agent End call**. The Agent workspace controls Answer, End and Wrap-up while a loopback station carries audio. A disposable trial independently qualified two-way Chrome audio over the V2 loopback ICE-TCP path. The next product slice connects that transport to an authenticated Agent's routed call. [Agent End](V2_IMPLEMENTATION_PLAN.md#ending-a-connected-call-from-the-agent-workspace) · [Browser transport evidence](V2_IMPLEMENTATION_PLAN.md#qualifying-the-browser-media-transport)

## Requirements to carry forward

- Build V2 in `C:\Users\brent\Documents\ProjectPoutineV2`. V1 is the existing Docker installation. Keep V2 application containers, networks, storage, Kubernetes resources, configuration and credentials dedicated to V2. Both installations use the workstation and Docker Desktop as host infrastructure.
- Use the `contact-center-team` skill at `C:\Users\brent\.codex\skills\contact-center-team\SKILL.md` for continued design, implementation and independent verification. Base new designs on the V2 build documents and intended user journeys. Use `C:\Users\brent\Documents\ProjectPoutine` only to verify configuration that the V2 documents leave unclear.
- Keep provider setup within the mandatory local telephony rules. SignalWire registration and live service contact are prohibited in every environment. Use synthetic traffic and local fixtures. Any other live provider hookup needs a separate decision. [Docker setup guide](DOCKER_SETUP_GUIDE.md)
- Keep the provider-only System Admin origin separate from tenant workspaces. Continue modern, keyboard-accessible, responsive workspace layouts and verify authorization on the server as well as in the browser. [Workspace requirements and delivery milestones](V2_IMPLEMENTATION_PLAN.md)

## Implemented and verified

| Area | Available in V2 today |
| --- | --- |
| Local infrastructure | Dedicated single-node k3d/K3s cluster on Docker Desktop, using private PostgreSQL, Redis and NATS JetStream with separate persistent claims. Kubernetes Secrets are encrypted. Independent QA exercised scoped access, PostgreSQL row-level security, positive and negative network controls, and data recovery after replacing the three data pods. |
| System Admin | Separate provider-only HTTPS service and authentication. Provisions a tenant and its initial tenant Admin. Tenant accounts use the separate tenant service. |
| Tenant Admin | Creates local role accounts, queues and assignments, and configures Supervisor queue grants. Supports synthetic intake, interaction and history views, workflow authoring, chat invites, local SMS bindings, and disposition codes and groups. Queue group edits check the previously loaded set. |
| Agent and Router | Agent availability, offers, acceptance, active work, wrap-up and completion. On an opt-in voice route, Answer holds capacity while the local SIP station connects. A confirmed bridge permits End call. The End request holds capacity until switch evidence and wrap-up completion. Normal completion saves an optional disposition. Redis selects candidate pairs. PostgreSQL owns offers, capacity, lifecycle state and the outbox. |
| History and Reporting | A PostgreSQL outbox relays lifecycle events through JetStream. A durable consumer projects them back into PostgreSQL. Admin can inspect recent events. Within the local 31-day query limit, Reporting shows UTC-filtered entries, completions, admitted abandonments, voice timeouts, voice interruptions and measured lifecycle durations. |
| Supervisor | Polling live board with granted queues, work-state counts including voice Connecting and Active, oldest pending wait and visible members. Removing a queue grant removes its visibility on refresh. |
| Quality | Completed web chat worklist, audited transcript access, versioned weighted Yes/No scorecards and replay-safe submissions pinned to a scorecard version. |
| Web chat | Tenant queue invitations, signed-in Agent and separate guest session, two-way messages, replay-safe intake and replies, and retained transcripts. A guest can leave before acceptance or end an accepted chat. Ending an active chat moves it to Wrap-up and leaves Agent completion available. |
| SMS | Signed local incoming webhook, tenant and queue binding, replay-safe intake, Agent text view and assignment-scoped replies. The local mailbox records acceptance. Signed STOP controls suppress later replies. Each unique inbound delivery currently creates its own interaction. |
| Workflow nodes | The palette and structural validator cover 24 graph nodes and five basic in-queue treatment steps. Admin can save revisioned graphs, preview synthetic inputs, publish validated local revisions, run a pinned revision and inspect its trace. **Executable today:** Initiator, Condition, Set Variable, weekly Schedule and Disconnect. Includes exact signed whole-number comparisons and counters, and IANA timezone and DST handling for schedules. Other catalog nodes need execution handlers. |
| Voice | Private FreeSWITCH with SIP and authenticated ESL on loopback. Extension `7001` echoes PCMU. Extension `7002` records observations. Extension `7003` routes the test caller. When the operator enables media, Answer pairs that caller with a one-use `7004` station and verified two-way PCMU. Agent End authorizes one checked switch command for the verified pair. Hangup advances the same assignment to Wrap-up. The durable spool and mTLS receiver preserve normalized voice facts and replay receipts. |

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
| Platform image | `sha256:00946413ece5d83c30f0357c9b4ef538f9dac4063cbbff6b351293a6e9616a11` in both platform services |
| Voice image | `sha256:6283ecece3cb3ac108ee472cd9187ae7dccc2ed5296041d05e55cd1b8a078f34` in both voice containers |
| History image | `sha256:bcd2459b561be86054119a8661b6923c704473543dad69375a620ed0205f83ba` in relay and projector |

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

## Remaining work in delivery order

1. **Agent telephony and live workflow execution.** Connect the Agent browser to a local media endpoint with scoped authorization. Use the qualified [Windows-to-V2 ICE-TCP path](V2_IMPLEMENTATION_PLAN.md#qualifying-the-browser-media-transport) to verify microphone permission, answer, two-way audio, hangup and reconnect. Expand call controls and cover late answer, transfer, caller abandonment and ambiguous effects. Then add live workflow bindings, remaining node handlers, IVR and DTMF, durable park and timed resume, voicemail, callbacks, recording and authorized playback. Finish the workflow canvas and its keyboard-accessible editor as live node configuration matures.
2. **Digital expansion and production delivery.** Build local email IMAP/SMTP fixtures, SMS threading, and provider delivery and reconciliation. Add WhatsApp and the Custom API per the build plan. Verify replay and altered payloads, opt-outs, connector isolation, uncertain outbound effects and recovery. Telegram and X are reserved pending explicit scope in the current plan.
3. **Workspace and governance completion.** Expand tenant administration, permission and lifecycle controls, references and purge, audit, entitlements and quotas. Complete Supervisor intervention and distinct listen, coach and barge permissions, Quality playback, appeals and calibration, and richer Reporting with scoped drilldowns, queue and agent metrics, transfers, SLA definitions and exports. Run keyboard, screen-reader, zoom and narrow-screen checks for all six workspaces. Add Data Tables and Access Rules, guarded web requests, contacts, reporting variables and Agent tools as defined in the build specifications.
4. **Hosted qualification.** Define the cloud region and residency, capacity and recovery objectives, retention, consent and evidence policy. Qualify managed multi-zone Kubernetes, private PostgreSQL with point-in-time recovery, replicated messaging, encrypted object storage, identity and MFA, ingress and a dedicated UDP-capable media edge. Verify backup restoration, failover and fencing, workload limits, noisy-tenant isolation, monitoring and incident operations before any customer rollout.

Use the [implementation plan](V2_IMPLEMENTATION_PLAN.md) for the scored decisions and acceptance gates, the [system build specification](SYSTEM_BUILD_SPEC.md) for detailed contracts, and the [workspace READMEs](Workspaces/) for each role’s functional requirements.
