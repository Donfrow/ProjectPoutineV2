# ProjectPoutine V2 standalone infrastructure requirements

The [production implementation standard](SYSTEM_BUILD_SPEC.md#production-implementation-standard) applies to every dependency. Supply a reproducible installation, persistent storage where required, service identity, health checks and a tested upgrade and recovery path. Document what changes between local Docker and the hosted environment.

Use the [AI production deployment guide](AI_PRODUCTION_DEPLOYMENT.md) for the proposed server layouts, network rules, installation sequence, failover tests and release decision. The [December 23 switch upgrade](../deploy/local/VoiceU1.md) supersedes the earlier local voice baseline below.

**FreeSWITCH is the native voice infrastructure for ProjectPoutine V2.** Verify the running switch, its station topology and each feature separately. A stale pod identity or missing station launcher calls for requalification. Local voice tests use FreeSWITCH without an external carrier. [FreeSWITCH qualification and station recovery](../deploy/local/FreeSwitch.md).

Applies to every milestone, including upgrades and recovery. The implementation status below reflects the December 22, 2026 evidence. Update it when delivery or verification changes.

## Who supplies what

**3.124 installed synthetic service.** Connectivity supplies the [loopback service, account fixtures and CLI](../deploy/local/ConnectorLab.md). Operations maintains the two private Docker volumes and pinned local PostgreSQL image. The [installed verification](evidence/connectors-3.124/qualification.json) covers replacement of the tenant process with the database and simulator still running. Container and simulator recovery remain open.

**Local package 3.94–3.123.** Operations supplies the [host qualification package and recovery procedure](../deploy/local/Vault.md). Connectivity supplies the TLS mailbox and signed webhook substitutes. The package uses Docker Desktop, pinned PostgreSQL, Node, Windows PowerShell and CurrentUser DPAPI. No purchased account is needed. [Installed results](evidence/vault-3.94-3.123/qualification.json) cover two protected generations and fixed synthetic deletion replay. Operator retention is manual. Key portability, ongoing deletion capture and persistent tenant endpoint qualification remain open.

**The feature team owns every software dependency required to run its feature.** Provide the software or a supported installation path, pinned versions, configuration, migrations, startup and shutdown, health checks, diagnostics, backup and recovery, and repeatable tests. Existing third-party software can satisfy a dependency when the team integrates it and proves it works on a clean installation.

| Responsibility | Examples |
| --- | --- |
| Platform engineering | Installer, runtime, data services, storage, network policies, certificate lifecycle, service identities, monitoring, upgrade and rollback |
| Feature engineering | Workers, schedulers, adapters, endpoints, permissions, configuration screens, retries, reconciliation, local simulators and automated acceptance |
| Site operator | Host capacity, network assignments, domain and certificate policy, protected secret values, retention choices and backup destination |
| External subscriber | Optional mailbox, WhatsApp Business account, carrier or other paid subscription, provider approval and issued credentials |

A fresh installation must start with no paid accounts. An unconfigured channel must stay inactive, make no provider requests and show its status to the authorized administrator. Invalid partial configuration must fail safely and identify the affected component without logging secrets. An unavailable account can block live provider verification. Engineering still delivers and tests the adapter, storage, routing and failure handling with isolated substitutes.

## Deployment inventory and remaining work

The local reference environment uses Windows, Docker Desktop Linux containers and a dedicated k3d/K3s cluster. Keep V2 credentials, databases, networks, volumes and application resources separate from V1. See the [setup guide](DOCKER_SETUP_GUIDE.md) and [local runbook](../deploy/local/README.md) for versions, origins, ports and startup commands. This reference setup does not establish production sizing or high availability.

| Owner and area | Required infrastructure | Evidence and next acceptance check |
| --- | --- | --- |
| Platform · installation | Versioned images, runtime prerequisites, resource checks, private service discovery, persistent volumes, startup order, readiness, safe upgrades and rollback | Local foundation installed. Qualify a clean install and an upgrade from the existing deferral catalog. The base installer refuses that upgraded catalog. |
| Data · storage and messaging | PostgreSQL 16 with tenant isolation, separate migration and runtime roles, Redis matching state, NATS JetStream, job leases, replay and dead-letter handling | Local services installed. Verify restart, cursor recovery, projection catch-up and tenant isolation after each schema change. Investigate the four existing quarantine rows before clearing them. |
| Security · access and trust | Separate operator and tenant origins, trusted TLS, certificate renewal, secret rotation, scoped identities, authenticated internal services and restricted network routes | [Clean Chrome checks](../deploy/local/DeploymentRecheck.md) failed certificate trust. Verify normal browser login, cookie transport, logout and renewal without trust bypasses. |
| Routing · workflow and callbacks | Queue matching, workflow execution, booking dispatch, time-zone handling, alert scheduling, retries and reconciliation | Booking and alert previews passed. Exercise due work, closed hours, recovery and duplicate prevention on installed workers. |
| Telephony · stations and media | Self-hosted FreeSWITCH, SIP/WSS and RTP, private control endpoints, station provisioning, browser media, prompt and recording storage, voicemail, protected digits and intervention controls | [December 25 recovery](../deploy/local/FreeSwitch.md#december-25-launcher-recovery) was blocked by five failed launchers and missing predecessor evidence. [C15–C17](evidence/core-services-2026-12-26/stations.md) used an isolated synthetic switch. Keep delivery disabled pending retirement proof, renewed trust and switch qualification. Verify two-way media, recording exclusion, recipient isolation, transfer and clean teardown using synthetic calls. |
| Connectivity · digital edge | Separate signed webhook ingress, TLS, account binding, quotas, receipt storage, replay protection, queue dispatch, delivery tracking and administrator diagnostics | [Standalone profile](../deploy/local/StandaloneConnectors.md) tested in isolation. Qualify the provider-facing edge, trusted forwarding, persistent volumes and upgrade path before live delivery. |
| Experience · workspaces | System, Admin, Agent, Supervisor, Reporting and Quality workspaces, accessible controls, assignment checks, directory access and persistent interaction tools | Six role journeys exercised through a harness. Verify direct browser access, installed references and reminders, reported-field history, contact management and survey execution. |
| Operations · observability and recovery | Redacted logs, health metrics, alarms for queue delay and storage pressure, audit history, protected backups, restore and reconciliation of ambiguous sends | [Local recovery evidence](../deploy/local/RecoveryNext.md) covers controlled drills. Include connector state, media, keys and tool history. Measure actual data loss and time to recover before claiming recovery targets. |

## External service boundary

Platform and Operations own [standalone recovery](../deploy/local/StateRelease.md). The tenant Platform now mounts the platform-state-391 claim and immutable Secret. The build host has the recovery drill and read-only status command. [Local results](evidence/state-3.74-3.93/qualification.json) cover paired synthetic restores, access replay, duplicate prevention and installed claim persistence across replacement. Next verify durable custody of the checkpoint and SQL backup, deletion replay, media and larger-volume recovery.

| Channel | Application implementation | Operator input and outstanding proof |
| --- | --- | --- |
| Email | IMAPS intake, cursor and message deduplication, assignment-scoped reads, optional SMTPS replies, TLS validation and uncertain-send reconciliation | Mailbox, server addresses, trust anchors and credentials. The tested profile supports plain text and password authentication. OAuth, multipart and attachment handling remain open. |
| WhatsApp | Signed verification and inbound delivery, account isolation, deduplication, consent handling, conversation routing and assigned transcript display | Business account, phone ID, app secret and verification token. Provider-facing ingress, outbound delivery, templates and media still need implementation or qualification. |
| Custom API | Versioned signed intake, throttling, replay and conflict handling, durable routing and Agent transcript | Partner identity, agreed contract and signing key. The current profile is receive-only. Qualify exposed delivery paths and any required outbound operations separately. |
| Chat, SMS and voice | Local channel services, routing, state, media handling and delivery adapters for each supported connection | External numbers, trunk or messaging service only where selected. Verify local alternatives with synthetic traffic. Follow the [provider restrictions](DOCKER_SETUP_GUIDE.md), including the prohibition on SignalWire contact. |

## Capacity and operational inputs

Before approving a target environment, record peak simultaneous agents and voice calls, channel arrival rates, queue depth and burst duration, expected recording minutes, attachment volume, retention, backup frequency, recovery time and allowable data loss. Derive CPU, memory, database connections, storage and network bandwidth from representative load tests. Include growth, replay and restore headroom. Record the measured limits and overload behavior. The local lab and its single-writer connector volume do not establish minimum production hardware.

## Acceptance checklist for each milestone

1. **Plan** the dependency, owner, version, entry point, required permissions, network flows, state location, failure behavior and recovery procedure. Update this inventory and the service contract catalogue.
2. **Install** from a clean environment without purchased credentials. Verify health, tenant separation, disabled channel status and absence of unintended external traffic. Exercise the supported upgrade path separately.
3. **Exercise** the real application entry points against isolated substitutes. Cover invalid configuration, authorization denial, cross-tenant access, retries, conflicting replay, restart during work and dependency outages.
4. **Recover** data and service ownership. Verify pending work, session revocation, audit history, rollback compatibility and duplicate prevention. Record elapsed recovery time and observed loss.
5. **Record evidence** for each environment. Distinguish implemented, isolated tests passed, installed acceptance passed, and external verification pending. A manifest dry run proves API validation only. Leave standalone acceptance open until the installed workflow passes.

For each gap, record the milestone, component, responsible team, missing deliverable, next automated check and evidence link in the [implementation plan](V2_IMPLEMENTATION_PLAN.md) and [handoff](V2_HANDOFF.md). Reserve [human-required tests](HUMAN_REQUIRED_TESTS.md) for judgments such as audibility, intelligibility and workflow comprehension.

See the [build specification](SYSTEM_BUILD_SPEC.md) and [Appendix I](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md) for detailed service boundaries, durability and recovery requirements.

## V2 local workbench

**December 22, 2026 · Local acceptance for 3.36–3.58.** The new synthetic workbench runs release 9e629fc90481 on desktop-linux. The serving Kubernetes tenant and 3.124 lab are unchanged. [Workbench commands and limits](../deploy/local/Workbench.md) · [Release and independent QA](evidence/closure-3.36-3.58/qualification.json).

Reserve a separate Docker Desktop container with networking disabled, a 1 GiB limit, 256 PID limit and separate database and lab volumes. Keep the pinned image, operator files and simulator together. The installation uses no external account or Kubernetes rollout. Verify status after process replacement and repeat the installed suite only on an idle fixture.
