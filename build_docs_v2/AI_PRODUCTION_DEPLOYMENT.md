# ProjectPoutine V2 production deployment guide for AI agents

## Select the production runtime by default

For every new site, start with only operational workloads. Promote the tested application digests. Exclude development and validation images, switch-verifier workloads, test roles and Secrets, simulators, fixture data, lab keys and host startup tasks. Inspect rendered manifests and storage before applying them. Stop if any lab-only dependency is required. Provision site certificates through managed secrets. Verify the application starts without a user session and System Admin handles an absent verifier.

The [local profiles](../deploy/local/verification/README.md) are separate from site provisioning. Development requires an explicit lab selection. Run disposable validation in an isolated environment and retain sanitized evidence. Continue required production readiness and acceptance checks. Never copy the local cluster to a new site or treat the profile command as a production installer.

**Deploy the same V2 architecture tested in local Docker to the production Kubernetes cluster without Docker Desktop.** Follow the [production implementation standard](SYSTEM_BUILD_SPEC.md#production-implementation-standard). Promote the application images verified in Docker by digest, apply the site overlay and verify the target environment. Any change to an application image requires a fresh local qualification of that candidate.

**Release decision on December 23, 2026 — blocked for hosted production.** This is the deployment plan for an AI agent installing and operating the contact center. It assumes no model inference service or GPU requirement. Only the local V2 installation has qualification evidence. The repository does not yet supply a complete production installer.

Read the [infrastructure inventory](INFRASTRUCTURE_REQUIREMENTS.md), [service ownership map](SYSTEM_BUILD_SPEC.md#4-service-decomposition-and-ownership), [architecture and recovery requirements](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md) and [handoff](V2_HANDOFF.md) before selecting a target. Use the [AI build guide](AI_BUILD_GUIDE.md) to implement missing components. This document grants no permission to create billable resources, expose endpoints, move customer data or send provider traffic.

## 1. Choose the operation and identify the target

Start in read-only discovery. Record one operation per change window.

| Operation | First check | Stop condition |
|---|---|---|
| Fresh installation | Inventory the account, networks, DNS zones, cluster, databases, storage and identities. Prove the proposed names and addresses are unused. | An existing installation or unexplained resources occupy the target. Switch to upgrade discovery. |
| Upgrade | Match the live release, owners, schema history, worker generations, pending effects and storage identities to the last accepted receipt. | Drift, unavailable rollback artifacts, active work outside the drain policy or an untested migration path. |
| Disaster recovery | Identify the last consistent recovery point and isolate both sites from outbound effects. Follow section 8. | The old owner can still send, relevant keys are missing or the recovery point cannot be reconciled. |
| Local verification | Use the explicit V2 context and the read-only instructions in section 2. | A host, credential, context or resource belongs to V1 or another installation. |

Create a private change record using the following fields. Populate values from approved site records and discovery. Leave unknowns empty and list them as blockers. Store only references to credentials. Continue independent preparation when a gate blocks a later phase.

~~~yaml
change_id:
operation:
environment:
owner_and_approval_reference:
target: {account_id: null, region: null, cluster_uid: null, api_server: null, namespace: null, namespace_uid: null}
failure_domains: []
release: {source_revision: null, artifact_manifest_digest: null, migration_set: null, previous_release: null}
network: {private_cidrs: [], dns_zones: [], edge_addresses: [], allowed_peers: [], rtp_range: null}
identity: {issuer: null, trust_bundle_ref: null, secret_store_ref: null, key_recovery_ref: null}
workload: {tenants: null, online_agents: null, calls: null, call_starts_per_second: null, digital_events_per_second: null, burst_seconds: null, sockets: null}
storage: {recorded_minutes_per_day: null, attachment_gb_per_day: null, retention_by_class: null, backup_destination: null}
objectives: {latency_percentiles: null, error_budget: null, max_queue_age: null, revocation_seconds: null, recovery_by_class: null}
rollout: {window_utc: null, cohort: null, soak_minutes: null, abort_limits: null, rollback_owner: null}
external_accounts: []
evidence_location:
~~~

Record numeric recovery point objective (RPO, maximum tolerable data loss) and recovery time objective (RTO, time until the named flow works) for identity/configuration, actionable work, content/evidence, reporting and new-call admission. Record expected active-call behavior separately. Include residency, legal holds, deletion deadlines and the owners of each decision.

## 2. Establish the baseline and missing deliverables

Compare the proposed site with the [V2 runtime map](V2_ARCHITECTURE.md#runtime-map) and [capacity checks](V2_ARCHITECTURE.md#capacity-checks). Include workers that start before gateway selection, shared database pools and single-writer storage in the deployment and recovery plans.

For [private callbacks](../deploy/local/CallbackService.md), provision a guarded FreeSWITCH instance, isolated worker and receiver, native witness, browser adapter, station executor and tenant control service. PostgreSQL TLS and the inactive lifecycle schema are installed locally. Require six separate expiring database credentials, authenticated SIP directory identities, one approved return route per identity, private UDP signaling and scoped PCMU media, plus an authenticated browser media path. Requalify the switch identity after replacement. Budget one serial station per supported installation until concurrency and recovery are qualified. The local tenant is for testing. Public telephone delivery still requires a carrier integration and trunk.

On the current Windows V2 workstation only, run these from the repository root in sequence. They expect the dedicated kubeconfig, Docker Desktop and a drained installation. Stop on a nonzero exit and retain the failing phase. [Callback qualification](../deploy/local/CallbackC8-C13.md) covers System generation 61 and the tenant setup service. Run `node deploy/local/CallbackReadiness.cjs` for missing station configuration and `node deploy/local/CallbackMonitor.cjs` for sealed-state diagnostics. Production requires separate active-service telemetry, paging and failover tests.

~~~powershell
node bin/projectpoutine-v2/Check-StateRelease.cjs
if ($LASTEXITCODE) { throw 'Installed release verification failed' }
node deploy/local/Release-CallbackC1.cjs verify
if ($LASTEXITCODE) { throw 'Switch or trust verification failed' }
~~~

The [U1 receipt](evidence/voice-u1/verified.json) recorded one local node, 15 ready pods, 227 claims, 83 archived interactions, a switch with 27 runtime and six init containers, and five dormant launchers. Both application health endpoints returned 204. Investigate the four recorded quarantine entries and replay safety before migration.

**Station recovery blocked.** The [December 25 diagnosis](../deploy/local/FreeSwitch.md#december-25-launcher-recovery) found five terminal launchers, missing retirement evidence and a changed tenant inventory. Preserve both tenants and prior receipts. The [December 26 control tests](evidence/core-services-2026-12-26/stations.md) used a synthetic switch in isolation. The first recorded launcher certificate expires **December 28, 2026 at 21:02:03 UTC**. Verify predecessor retirement, recommission trust and pass the [switch release gates](../deploy/local/TelephonyRouting.md#switch-release-gates) before enabling delivery.

| Existing evidence or source | Production deliverable still required |
|---|---|
| [Docker setup](DOCKER_SETUP_GUIDE.md), [local installer](../deploy/local/README.md) and [foundation manifest](../deploy/local/foundation.yaml) | Reviewed infrastructure as code for the chosen site, reproducible bare-host provisioning, HA data services, storage, ingress, policy and monitoring. |
| [Platform manifest](../deploy/local/platform.yaml), [history](../deploy/local/history.yaml), [workflow](../deploy/local/workflow.yaml) and [callback worker](../deploy/local/callback-deferral.yaml) | Production image lock, workload identities, deployment packages, complete migration chain, ownership fencing and mixed-version tests. |
| [Tenant state](../deploy/local/StateRelease.md) and [offline backup](../deploy/local/StateBackup.md) | One writer owns the connector directory. Supply tested failover with exclusive attachment or migrate to a replicated transactional store before scaling that writer. |
| [Commissioned FreeSWITCH](../deploy/local/VoiceU1.md), [voice controls](../deploy/local/VoiceControls.md) and [protected digit lab](../deploy/voice/protected/README.md) | Independently provisioned switches, production media edge, fresh station enrollment, failover and signed-in end-to-end acceptance for 3.58, 3.40, 3.41, 3.42 and 3.56. |
| [Connector lab](../deploy/local/ConnectorLab.md) and [standalone adapters](../deploy/local/StandaloneConnectors.md) | Approved provider contracts, isolated staging evidence, production account binding, reconciliation and operator controls for selected channels. |

Never point the local scripts at a production cluster or copy workstation secrets, fixture accounts, launcher receipts or local PVC sizes into production. The bootstrap switch manifest cannot preserve a commissioned topology. For each missing package, implement and test the actual provision, plan, deploy, check, restore and rollback commands in staging. Attach the exact versioned commands and output hashes to the change record. **Stop before provisioning production if the approved package or its tested commands are absent.**

## 3. Plan servers and capacity

The following is a proposed self-managed starting layout for benchmarking across three independent failure domains. All figures are engineering estimates. They are not measured minimums, customer capacity promises or purchasing instructions. Each cell gives machine count × vCPU / GiB RAM / GiB usable local SSD **per machine**. Separate attached data volumes, replicas, object storage and backups are additional.

| Pool | Pilot, 25 agents / 10 calls | Regional, 250 agents / 100 calls | Larger, 1,000 agents / 400 calls |
|---|---|---|---|
| Kubernetes control plane and control store | 3 × 2 / 8 / 80 | 3 × 4 / 16 / 120 | 3 × 8 / 32 / 200 |
| Application, ingress and worker nodes | 3 × 4 / 16 / 100 | 6 × 8 / 32 / 150 | 12 × 16 / 64 / 250 |
| PostgreSQL | 3 × 4 / 16 / 100 | 3 × 8 / 64 / 150 | 3 × 16 / 128 / 200 |
| Redis | 3 × 2 / 8 / 50 | 3 × 4 / 16 / 80 | 3 × 8 / 32 / 100 |
| NATS JetStream | 3 × 2 / 8 / 80 | 3 × 4 / 16 / 100 | 3 × 8 / 32 / 150 |
| Dedicated voice and media nodes | 3 × 4 / 8 / 100 | 6 × 8 / 16 / 150 | 12 × 16 / 32 / 250 |
| Monitoring and log collection | 3 × 2 / 8 / 80 | 3 × 4 / 16 / 100 | 3 × 8 / 32 / 200 |
| **Total machines** | **21** | **27** | **39** |

These totals assume managed load balancers, DNS, object and backup storage, registry, key management and an independently available identity service. Budget those services and a recovery site separately. Replace pools with managed equivalents only after documenting failure domains, recovery controls and cost. For physical hosts, map each VM to its actual power, storage and network dependencies.

**Derive the final bill of materials from tests.**

1. Measure CPU, memory, connections, IOPS, disk latency and bandwidth per workload at peak and during replay. Include reporting, simultaneous logins, transfers, codec conversion, recording, monitoring and reconnect storms. Bound per-tenant work and reserve capacity for recovery.
2. For each scalable pool, require that machines remaining after loss of the largest domain can carry the agreed peak plus growth at the tested utilization limit. Example: six media nodes split evenly leave four. At 100 calls and 20% reserve above demand, prove at least 30 representative calls per surviving node. Test call starts separately. Increase nodes or reduce admission when measurements fail.
3. Size recording bytes as daily recorded minutes × 60 × encoded bits/s ÷ 8 × retained days × tracks. At 10,000 minutes/day, 64,000 bits/s and 30 days, one track needs 144 GB decimal before overhead. Add attachments, voicemail, versions, replicas, encryption overhead, hold growth and independent backups. Verify actual file formats.
4. Size database storage from measured daily growth, indexes, maintenance space, WAL retention and restore staging. Size JetStream per stream from peak sustained bytes/s × replay window × replica count plus overhead. Size Redis from measured peak working set and rebuild headroom. Cap total connection pools below the tested database limit with maintenance capacity reserved.
5. Size network links from measured wire rate per direction × concurrent media legs, plus signaling, replication and backup traffic. The local switch accepted seven inbound echo calls and rejected the eighth. A bridged call can consume several legs. Requalify new media limits and RTP port ranges under the intended traffic mix.

## 4. Build the production topology

| Component | Placement and ownership | Required failure test |
|---|---|---|
| Cluster | Private control plane, one voting member per domain, redundant API endpoint, independent storage paths. Spread stateless replicas, set resource requests, readiness checks and disruption budgets. | Drain one node and isolate one domain. Check scheduling, remaining capacity and operator access. |
| PostgreSQL | One writable primary, two replicas on separate domains, a tested election and old-primary fencing mechanism. Choose synchronous acknowledgement policy against the approved RPO. Keep migration, runtime and backup roles separate. | Partition the primary, prove one writer, compare acknowledged commits, reconnect clients and restore to a selected point in time. |
| Redis | Primary and replicas across domains with independent failover voters or an equivalent managed service. Keep durable assignment authority in PostgreSQL. | Lose the index, rebuild from durable state and prove no double assignment. |
| NATS JetStream | Three servers with independent persistent disks. Configure replication for each durable stream and consumer, explicit acknowledgements, replay limits and dead-letter ownership. | Lose a member, replay duplicates and verify stable event IDs, consumer recovery and projection catch-up. |
| Workspace and jobs | Separate operator and tenant origins. Spread stateless endpoints. Fence dispatch, mailbox, scheduler and connector writers with durable ownership generations enforced at the effect boundary. | Pause an old worker, transfer ownership and prove it cannot send when resumed. Test expiry, retries and reconnects. |
| FreeSWITCH | Independent switch identities, journals, station trust and media addresses. Route new calls only to healthy owners with spare capacity. Keep existing dialogs on their original switch during drain. | Remove a switch, redirect new calls, account for every active leg, finalize or quarantine recordings, and reconcile pending dial attempts before retry. |
| Content and backups | Private encrypted object storage with scoped access, retention, legal hold and deletion controls. Maintain separate recovery credentials and immutable backup copies outside the primary failure domain. | Restore objects, metadata, keys and access policy together. Confirm deleted content and revoked access stay unavailable. |

Never promote a second owner solely because a lease expired. Require evidence that the former owner cannot reach the provider or that the effect boundary rejects its generation. During uncertainty, hold outbound work for reconciliation.

## 5. Configure networking, trust and secrets

Start every zone with ingress and egress denied. Generate policy from source identity, destination identity, protocol, port, direction and purpose. The following is a proposed allowlist. Ports from local manifests identify service contracts. Resolve all site-specific values against the approved rendered package before applying policy.

| Source → destination | Proposed protocol and port | Restriction |
|---|---|---|
| Workspace clients → tenant gateway | HTTPS and WSS, TCP 443 | Tenant origin only. Validate tokens, ticket scope, logout and reconnect. |
| Operators → operator gateway | HTTPS, TCP 443 | Separate private origin, managed access path and strong authentication. Deny tenant credentials. |
| Providers and widget → digital edge | HTTPS, TCP 443 | Separate routes, signed requests where applicable, replay protection, quotas and tenant binding. |
| Gateways → matching platform service | HTTPS, TCP 8443 | Match operator or tenant identity. Do not forward arbitrary hosts or trust unverified proxy headers. |
| Voice observer and authorized station services → tenant voice ingress | Mutual TLS, TCP 9443 | Pin service identity and tenant scope. No public listener. |
| Selected carrier or station → telephony edge | Proposed SIP/TLS TCP 5061, browser WSS TCP 443, negotiated UDP media range | Confirm exact peer addresses, NAT, advertised media addresses, relay needs, encryption and session affinity. Open only the approved range. |
| Switch-local clients → FreeSWITCH | Local SIP 5060, guarded UDP 5072/5074, ESL TCP 8021, lab RTP UDP 16384–16407 | Preserve loopback isolation. Never publish the lab listeners or event socket. |
| Authorized services → private stores | PostgreSQL TCP 5432, Redis TCP 6379, NATS TCP 4222 | Authenticate and encrypt each connection. Restrict replication and election traffic to the actual peer set. |
| Collectors → diagnostics | Private health TCP 8080 and NATS monitoring TCP 8222 where configured | No public exposure. Restrict probes to the owner or monitoring identity. |
| Workloads → approved dependencies | DNS UDP/TCP 53, time service UDP 123 if used, HTTPS TCP 443 to named destinations | Separate registry, vault, object storage, backup and provider allowlists. Deny arbitrary internet access. |

Add explicit rules for the selected cluster API, node control, overlay, storage, replication, load-balancer probes and any media relay. Record both positive and negative connectivity tests, including an unauthorized namespace, a public-to-private denial and a controlled blocked-egress canary. Use protocol-aware routing for SIP and RTP. Verify bidirectional audio across NAT, failover of new sessions, WebSocket idle timeouts and drain behavior.

**Never contact or register with SignalWire.** Enforce the [provider restriction](DOCKER_SETUP_GUIDE.md#mandatory-voice-provider-restriction) across builds, clients, recovery and tests. Keep paid accounts absent by default. Reject incomplete configuration before opening a connection. Use synthetic destinations until the selected provider, account, costs and test scope have explicit authorization.

Issue distinct workload identities per environment and role. Store secrets in the approved secret manager, deliver them through scoped mounts and keep plaintext, private keys, customer payloads and digit values out of logs and receipts. Configure automatic renewal with an owner and alert deadline earlier than the rotation lead time. Rehearse overlapping trust, reload, new-client success, revocation and rejection of the old identity. Reissue pinned station identities through commissioning. Never edit expiry dates or copy workstation-bound backup keys to another host.

## 6. Execute the deployment in order

Use a unique change ID and an exclusive deployment lock. Before every write, compare target identifiers and expected resource revisions again. Save the plan hash, redacted before-state, exact artifact digests, operator and UTC time. Abort on unexpected deletes, replacements, an unapproved target or concurrent ownership change.

| Step | Action | Evidence required before continuing |
|---|---|---|
| 1. Prepare the release | Select the candidate tested in local Docker. Verify its source revision, tests, scans and dependency inventory. Sign and mirror the images by digest. Compare the rendered workloads using the [architecture parity check](V2_ARCHITECTURE.md#architecture-parity). Retain the last known good release. | Matching digests, verified signatures and provenance, documented site differences, tested installation and reversal in a clean staging environment. |
| 2. Prepare hosts | Provision approved networks, compute and disks. Apply the site OS baseline, time sync, DNS, host firewall, patching, disk encryption and restricted administrator access. | Host inventory, distinct failure domains, storage throughput and clock checks. |
| 3. Bootstrap the cluster | Install the selected Kubernetes distribution, policy-capable networking, storage drivers, ingress, certificate issuer, secret integration and telemetry. Apply quotas and least-privilege roles. | Healthy control plane, verified API identity, test volume reattachment, isolation probes and working alerts. |
| 4. Start data services | Initialize PostgreSQL roles and replication, Redis, JetStream, private object storage and backups. Keep outbound workers stopped. | Authenticated connections, unavailable-public-port checks, leadership and restore evidence for each store. |
| 5. Migrate | Capture a recoverable checkpoint. Run each versioned migration once under a migration lock. Expand schemas before deploying new readers and writers. Backfill in bounded batches. | Schema ledger, counts, tenant isolation, grant checks, previous-version read/write compatibility and repeat-run safety. Defer destructive cleanup until rollback expires. |
| 6. Start applications | Start identity, configuration, System and tenant services, then history, routing, workflow and job workers with effects disabled. Install role-specific workspaces and provision a controlled synthetic tenant. | Trusted HTTPS, normal login and logout, wrong-role denial, durable outbox, projection catch-up, original deadlines and no duplicate work. |
| 7. Commission channels | Bind dedicated switch identities, journals and stations. Configure telephony and digital edges without public delivery. Enable recording storage only after consent, access and deletion checks. | Synthetic SIP and digital journeys, two-way media, transfer, caller abandon, voicemail, audit, scoped replay and verified teardown. |
| 8. Qualify under failure | Run sections 7 and 8, including overload, restore and mixed-version rollback. Check the [human-required tests](HUMAN_REQUIRED_TESTS.md). | Results mapped to approved objectives, residual risk, operator sign-off and evidence from the actual release candidate. |
| 9. Cut over | With release authorization, open one approved cohort. Observe for the recorded soak period. Expand in measured increments within the agreed limits. Keep pending capabilities disabled. | Per-cohort error, latency, backlog, media and duplicate-effect checks. Verify again through normal user entry points after deployment. |
| 10. Hand over | Remove temporary access, revoke test sessions, reconcile test data, verify the scheduled backup and publish a redacted release record. | On-call owner, runbooks, next certificate deadlines, next restore drill, rollback deadline and final release decision. |

For an upgrade, skip creation of already verified resources. Rehearse against a sanitized copy of the actual prior schema. Drain incompatible workers and calls before replacing their owners. Preserve volumes and identities unless the approved plan explicitly replaces them. A timeout after a write requires reading back the resulting state before deciding whether to retry.

## 7. Set monitoring and release gates

Configure collection before admitting work. For every signal, record an owner, dashboard, threshold, evaluation window, paging destination, runbook and test alert. Use synthetic probes to confirm delivery to the approved monitoring sink. Correlate by opaque interaction, attempt and release IDs. Keep tenant content and high-cardinality identifiers out of metric labels.

| Owner | Signals and required response |
|---|---|
| Operations | Node and domain readiness, scheduling headroom, restart loops, CPU throttling, memory, disk latency and free space. Pause expansion on loss of redundancy or capacity. |
| Data | Replication lag, leader changes, WAL archive age, connection saturation, stream retention, consumer lag, Redis rebuild, dead letters and restore age. Stop unsafe writes on ambiguous ownership. |
| Applications | Login failures, API latency and errors, reconnects, oldest due task, assignment conflicts, retries, duplicate effects and tenant fairness. Throttle overload and isolate the affected cohort. |
| Telecom | Registration failures, setup latency, answer and failure codes, concurrent legs, packet loss, jitter, one-way audio, orphan channels, missing recording finalization and observer backlog. Drain unhealthy switches. |
| Security and recovery | Certificate runway, revoked-session acceptance, cross-tenant access, secret exposure, backup failures and deletion lag. Isolate suspected exposure immediately. |

Exercise representative normal traffic, bursts, sustained load, one noisy tenant, node and domain loss, expired credentials, failed dependencies and backlog replay. Record offered and accepted rates, p50/p95/p99 latency, error counts, queue age and recovery duration for each scenario. Require zero cross-tenant disclosures, unauthorized effects, duplicate committed assignments and captured protected digits. Stop the affected rollout immediately on any such event. For latency, error, backlog or availability breaches, use the recorded abort limits. Missing thresholds block cutover.

## 8. Roll back or recover

**Application rollback.** Stop expansion, fence new effects, drain or account for active work and capture current versions, cursors, ownership generations and uncertain attempts. Restore the last accepted images and matching configuration only when the schema and persisted state remain compatible. Verify health, role boundaries, routing, media, backlog and duplicate prevention before reopening. If the schema is incompatible, use a tested forward repair or isolated restore. Never overwrite newer customer work with an old snapshot as a routine rollback.

**Backup scope.** Schedule encrypted database base backups and WAL archiving, configuration and migration history, stream and consumer recovery data, connector state, switch journals, recording and attachment objects, audit and deletion records, and separately protected keys. Derive frequency from each RPO. Record a common checkpoint with hashes, object versions and cursors. The local state backup CLI covers only its directory and requires the writer to be stopped.

**Disaster recovery drill**

1. Declare the incident and record the interruption time. Fence prior writers, provider access and ingress. Keep all recovery effects disabled.
2. Create an isolated recovery target. Verify backup integrity and key recovery under separate authority. Restore identity, configuration and PostgreSQL to the selected checkpoint.
3. Restore connector and media state, object versions and event positions. Apply later revocations, tenant deletions, retention decisions and legal holds before exposing restored data.
4. Rebuild matching indexes and projections. Check leases, original deadlines, queue membership, pending outbox entries and externally acknowledged attempts. Reconcile unknown outcomes with authoritative receipts before sending again.
5. Test sign-in, denial, queue delivery, new-call admission, playback permissions and audit. Record active-call losses separately. Measure RPO from the last recoverable acknowledged write and RTO until each named user flow succeeds.
6. Reopen one cohort only after the old owner is fenced and objectives pass. Monitor backlog drain. Apply the same reconciliation and fencing during failback.

## 9. Return an evidence-based decision

Write one row per gate and capability. Use **verified**, **failed**, **pending evidence** or **out of release scope**. Attach sanitized evidence in the approved restricted location. Never include secrets, raw traces containing customer data or live provider credentials in the repository.

| Gate | Environment and release | Objective | Observed result | Evidence and UTC time | Owner | Status |
|---|---|---|---|---|---|---|
| Example — host failover | Local U1 | Recover new admission after host loss | Only an isolated switch process restart was exercised | [U1 evidence](evidence/voice-u1/verified.json) | Operations | Pending evidence |

Report the exact deployed versions, remaining disabled features, unresolved risks, rollback path and next action. A failure or missing proof blocks the affected capability. A shared identity, isolation, integrity or recovery failure blocks the whole release. Do not mark a deployment complete from successful builds, readiness probes or local simulations alone.
