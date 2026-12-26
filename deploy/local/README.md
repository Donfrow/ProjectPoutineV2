# ProjectPoutine V2 local foundation

See the [Task Router deployment guide](task-router.md) for automatic matching, session prerequisites, recovery checks and rollback.

**API-1** is part of the Linux check. It verifies the [OpenAPI and Postman artifacts](../../postman/README.md#maintain)
on the host and compares registered routes and selected wire types inside
the Go suite. The optional read-only Swagger viewer is a developer tool.
Keep its npm packages out of runtime images and deployments.

**The complete application targets Linux.** From a warmed checkout run `node deploy/local/Test-Linux.cjs` for the full Go build and tests plus focused vet in an offline Linux amd64 container. This uses Git, Node, the local `golang:1.27` image and the V2 module download cache. Windows hosts use the Docker Desktop Linux context. On Linux check the active local Docker context first. Operator and tenant workspaces run in browsers and have separate browser checks.

See [private core services](core-services.md) for the sixteen opt-in profiles and [System Admin service health](ServiceHealth.md) for observation and instance controls.

Omit development tools from a base installation. See the [optional Docker profiles](verification/README.md) for the System Admin verifier, one-shot validation and removal. Never register Poutine sign-in tasks.

**Every local build and update must match the production architecture.** Docker Desktop hosts the local cluster only. Apply the [production implementation standard](../../build_docs_v2/SYSTEM_BUILD_SPEC.md#production-implementation-standard) and check [architecture parity](../../build_docs_v2/V2_ARCHITECTURE.md#architecture-parity) before reporting the change complete. Verify the same service and worker paths through a restart. Run disposable tests separately and preserve the installed configuration and business data.

See [System Admin console](SystemAdminConsole.md) for tenant edits, operator roles, tenant-specific URLs, provider and dial-plan configuration, and isolated FreeSWITCH verification.

**FreeSWITCH is the native voice infrastructure for ProjectPoutine V2.** Verify the running switch, its station topology and each feature separately. A stale pod identity or missing station launcher calls for requalification. Local voice tests use FreeSWITCH without an external carrier. [FreeSWITCH qualification and station recovery](FreeSwitch.md).

See [standalone connectors and Agent tools](StandaloneConnectors.md) for account-free startup, tenant opt-in, persistent state, signed webhooks and mail configuration. The base installer refuses upgraded deferral catalogs.

The [implementation plan](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md) covers the product and hosted release. This directory runs the standalone V2 infrastructure, workspaces, routing and workflow services on Windows Docker Desktop.

| Item | Local configuration |
| --- | --- |
| Engine | Docker Desktop Linux context `desktop-linux` |
| Cluster | `projectpoutine-v2-dev`, k3d 5.9.0, one K3s 1.35.10 node |
| Kubernetes API | `https://127.0.0.1:26472` |
| Namespace | `projectpoutine-v2` |
| Network and storage | `k3d-projectpoutine-v2-dev` and `projectpoutine-v2-dev-storage` |
| Data dependencies | PostgreSQL 16.16, Redis 7.4, NATS 2.14.10 with JetStream file storage |
| Access | Private Kubernetes services. Data ports have no host mappings. The V2-only kubeconfig is restricted to the current user, administrators and SYSTEM. |

Run from the V2 repository in PowerShell with access to the Docker Desktop Linux engine.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Start-V2.ps1
```

The bootstrap checks the Docker endpoint, ownership, port, volumes, API and namespace. It downloads a checksum-verified k3d binary into the ignored `bin/projectpoutine-v2` directory when needed and uses immutable image references. It generates fresh local credentials in the V2 Kubernetes Secret and enables Kubernetes secret encryption. It stops the k3d setup helper after bootstrap. Re-running preserves the existing persistent claims and credentials.

```powershell
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$config = '.\bin\projectpoutine-v2\kubeconfig.yaml'
& $kubectl --kubeconfig $config --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 get 'pods,pvc,svc'
```

To pause only the V2 cluster and preserve its volumes, use a dedicated PowerShell session and run:

```powershell
$env:DOCKER_HOST = 'npipe:////./pipe/dockerDesktopLinuxEngine'
Remove-Item Env:DOCKER_CONTEXT -ErrorAction SilentlyContinue
& .\bin\projectpoutine-v2\k3d.exe cluster stop projectpoutine-v2-dev
```

Restart with `Start-V2.ps1`. The Docker engine and workstation are common host infrastructure. Local-path storage provides single-node persistence. Provider wiring, application services, workspaces, backups and hosted recovery follow the milestones in the plan.

Run the foundation verification while the V2 lab can tolerate pod replacement. It writes temporary synthetic data, recreates the three V2 data pods, checks the data and consumer position, and removes its fixtures.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-V2.ps1
```

## Deployment evidence

On November 30, 2026, k3d created the V2 cluster and all three StatefulSets became Ready. The bootstrap initially failed at the combined status display due to PowerShell argument parsing. The corrected rerun passed, retained the three bound claims, and verified that non-V2 Docker inventory and the default kubeconfig matched its before snapshot. Read-only inspection before the initial install and after the rerun showed the same 14 pre-existing containers stopped.

The V2 node has one host port mapping, `127.0.0.1:26472`. PostgreSQL, Redis and JetStream reported the manifest-pinned image digests and each bound a separate claim. K3s reported Kubernetes Secret encryption enabled. No voice or digital provider was configured.

Independent QA verified allowed traffic to a controlled canary and denied egress and database access. An authenticated non-owner PostgreSQL runtime role saw only its tenant's marker. The test also exercised cross-tenant reads, writes, the missing-tenant case and context cleanup after commit and rollback on one connection. Redis rejected unauthenticated access and preserved its authenticated marker. JetStream rejected unauthenticated access and preserved acknowledged messages and a durable consumer position. All three data pods had new identities after replacement and retained their original volume claims. QA removed its temporary workloads and data.

## Workflow catalog and preview

The V2 Workflow service exposes the 24 workflow nodes and five basic in-queue treatment steps described in [Appendix C](../../build_docs_v2/SYSTEM_BUILD_SPEC_APPENDIX_C_WORKFLOW_CATALOGUES.md). The catalog describes which nodes can appear by channel and role, the expected exits, and which nodes preview can run. Structural validation checks graph shape, exits, allowed placement and explicit in-queue loops. The basic audio and DTMF treatment list applies to voice Enqueue. Full node settings, reference checks and publication are later milestones.

Build and deploy with the local Go toolchain and V2 Docker and Kubernetes access.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Start-Workflow.ps1
```

The service uses a private ClusterIP and denies pod ingress and egress. For a local synthetic test, a Kubernetes principal with port-forward permission can open a loopback tunnel.

```powershell
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$config = '.\bin\projectpoutine-v2\kubeconfig.yaml'
& $kubectl --kubeconfig $config --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 `
  port-forward --address 127.0.0.1 service/workflow 28080:8080
```

| Endpoint | Result |
| --- | --- |
| `GET /v1/workflows/catalog` | Versioned node, placement, exit and preview metadata |
| `POST /v1/workflows/validate` | Structural issues or the submitted snapshot's SHA-256 digest. Send a graph object directly. |
| `POST /v1/workflows/preview` | Synthetic run with an ordered node/exit trace. Send `graph`, optional `variables`, and optional `expectedDigest` from validation. A mismatch returns HTTP 409. |

From a second PowerShell session, run a minimal preview while the tunnel is open.

```powershell
$body = @'
{
  "graph": {
    "revision": "example-1",
    "channel": "digital",
    "role": "standard",
    "nodes": [
      {"id":"start","kind":"start","exits":{"next":"done"}},
      {"id":"done","kind":"disconnect"}
    ]
  }
}
'@
Invoke-RestMethod -Method Post -Uri 'http://127.0.0.1:28080/v1/workflows/preview' -ContentType 'application/json' -Body $body
```

Preview supports Initiator, Disconnect, Condition with ordered boolean tests and [whole-number comparisons](#whole-number-workflow-examples), Set Variable with primitive literals and counter operations, and [weekly Schedule](#weekly-schedule-in-workflows). Condition branches use `branch:<id>` exit names and an `otherwise` exit. A boolean branch can use `{"branches":[{"exit":"branch:yes","variable":"ready"}]}`. Set Variable can use `{"variable":"ready","value":true}`. Preview evaluates at most 128 visits, accepts up to 128 input variables, and stores no workflow or input values. Encountering a node or setting that needs live execution returns `runtime_required` with the node ID. Use synthetic fixtures. Kubernetes authenticates tunnel access to the standalone preview API. Tenant Admin controls publishing through the signed-in workspace.

### Workflow verification

The current deployment uses `sha256:b75a5ffe671cca4baf15dab22c76d1808ce0dcb81fcc0d844fee44282a99ca7f`. Through the authorized loopback tunnel, QA verified the 24+5 entries, structural validation, preview traces, runtime-required results, stale digests, malformed and oversized requests, and duplicate or case-variant DTO keys. A Workflow pod replacement retained the original verified image and returned the same deterministic preview result. The Kubernetes operator could open a port-forward, and Kubernetes denied the namespace's default service account that permission. The installer verified non-V2 Docker inventory and the default kubeconfig against the baseline.

A temporary probe reached the allowed canary and could not reach the Workflow pod IP or ClusterIP. The service has no external IP or NodePort. QA removed the temporary network probes and their policies.

## Signed-in platform

The V2 cluster hosts separate System Admin and tenant services. The tenant service opens the Admin, Agent, Supervisor, Quality or Reporting workspace based on the authenticated account. Tenant provisioning and work records use the private V2 PostgreSQL instance.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Start-Platform.ps1
```

### Docker web access

On a fresh V2 installation, finish the platform deployment above first. On a commissioned cluster with the two platform services already installed, skip the base installer. From the repository root run

```powershell
node deploy/local/Install-WebAccess.cjs install
node deploy/local/web/check.cjs
```

The installation command needs Windows Docker Desktop with Linux containers, Compose, Go, Node, kubectl, the private V2 kubeconfig and access to the V2 cluster. It builds from this checkout. If both setup resources are absent, it builds and imports the Linux setup image, initializes its database role and schema, and deploys the image by digest. It leaves existing setup releases in place. Use `node deploy/local/Install-WebAccess.cjs check-setup` for a build and server dry run without installation.

The installer creates missing portal certificates and copies the public platform CA when absent. Keep the three source files under `bin/projectpoutine-v2` protected for recovery and local checks. Preload `node:24.24.0-alpine` for the network-disabled setup helper. The installer copies them into a Docker volume named from the public certificates. The gateway mounts this volume read-only at `/runtime`. Rotation creates a new volume. Protect the old volume for rollback. No kubeconfig or platform signing key goes into the gateway. The portal certificate is self-signed. Check expiry before rotation and recreate the gateway after replacing certificate files.

On first install the gateway checks ports 29443 through 29446 on loopback before taking over 28443 through 28446. It disables only matching legacy web tasks and records their previous states under `bin/projectpoutine-v2/web-tasks.json`. Docker restarts the gateway and the k3d node unless explicitly stopped. The gateway supervises the tenant portal as a child. The two restart together if either exits. No terminal or Windows sign-in task is required to serve web traffic once Docker is running.

The three added NodePort services use local traffic policy on the single V2 node. An ingress policy permits the gateway's fixed Docker address on TCP 8443. The gateway accepts the Docker bridge host and the portal's two required loopback routes. It relays TLS to the platform without terminating it. The tenant portal terminates its own TLS on loopback. See [tenant URLs](SystemAdminConsole.md). Port 28446 serves the authenticated setup API. This configuration assumes a trusted Docker host and a dedicated V2 network. It does not expose remote access or provide multi-node failover.

Rerun the installer to rebuild or reconcile. Retain the previous source revision for upgrade rollback. To remove web access and restore any saved legacy tasks, run `node deploy/local/Install-WebAccess.cjs remove` before removing the cluster. This leaves application data, setup and certificate files intact. To check isolation with a locally available Node image, run

```powershell
Get-Content -Raw deploy/local/web/deny.cjs | docker --context desktop-linux run --rm -i --pull=never --network k3d-projectpoutine-v2-dev --user 65532:65532 --cap-drop ALL --read-only node:22-alpine node -
```

Use `https://127.0.0.1:28444/` for System Admin and `https://localhost:28443/` for the tenant workspaces. The certificates use the V2 lab CA. Its public certificate is available at `bin/projectpoutine-v2/platform-ca.pem` for this installation. The signed-in verification uses CA validation for API calls and server certificate pins in an isolated browser profile. Workstation trust settings are unchanged.

Sign in to System Admin with a system username and password. On first sign-in, replace the temporary password before continuing. Choose **Admin users** to list accounts and create another full System Admin. Choose **Change password** to rotate your own password. Accounts persist in PostgreSQL. Browser sessions expire after eight hours or when the system service restarts. Temporary sessions last ten minutes.

The installer creates an empty account table on a fresh database. A local database administrator must seed the first row in `v2_identity.system_accounts` with a lowercase username and a bcrypt password hash at cost 12. Leave `must_change` set to true. No default password ships with the application. The `platform-operator` Kubernetes secret remains in use for provisioning and existing API automation. Browser tests against a running deployment use a dedicated, already rotated test account via `V2_TEST_SYSTEM_USERNAME` and `V2_TEST_SYSTEM_PASSWORD`.

In System Admin, create a synthetic tenant and its first Admin. Sign in to the tenant service using the tenant slug and the new Admin credentials. Create an Agent and queue, assign the Agent to the queue, and enqueue synthetic work using a unique intake key. Sign in as the Agent, set availability, request an offer, and advance it through acceptance, wrap-up and completion. The Admin interaction list shows its final state.

The local router selects candidates in Redis, commits offers and event intent in PostgreSQL, and relays routing events through JetStream. The [delivery milestones](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#delivery-milestones) track additional channels and hosted ingress.

### Platform verification

Run the independent checks in a disposable test environment.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-Platform.ps1 -Browser
```

The test uses the installed Docker gateway when present, falls back to temporary tunnels on legacy installations, creates uniquely named synthetic tenants, and replaces the V2 tenant pod. Test tenants remain available in the System Admin directory for inspection.

The initial two-deployment acceptance test ran `sha256:d9120dd4519c802299c2718034d7c508ff7abe6ff1c4a05d6d81bce829e34381`. The second installer run kept the deployments, credentials and CA. The installer compared non-V2 Docker inventory and the default kubeconfig before and after.

Independent QA verified the two certificate identities, separate HTTPS hosts, Host and Origin enforcement, admin/agent role denial, two-tenant RLS with pooled transaction scope reset, provisioning and intake replay, concurrent acceptance, and requeue on offer expiry. An acceptance that started before expiry and acquired the PostgreSQL lock after expiry was refused. A completed interaction and its five outbox records survived replacement of the tenant pod. The existing data and Workflow workloads stayed healthy.

The final browser test signed in to System Admin, Admin and Agent and checked desktop and 390 CSS pixel layouts. Both local workspace tunnels passed CA-validated HTTPS checks after QA cleanup.

## Routing history

For a site upgrading to synthetic Admin receipt history, follow the
[intake upgrade sequence](task-router.md#intake-history-upgrade) first.
The History relay publishes `tenant.<tenantId>.routing.task.received` using
the original receipt event ID. Revision 0 records receipt. Revision 1
records queue admission and starts queue wait. Only new Admin receipts
have the extra event. The Router's dispatch path stays independent of this stream.

The V2 relay delivers the existing PostgreSQL routing outbox to the file-backed `V2_ROUTING_HISTORY` JetStream stream. The `V2_HISTORY` durable consumer projects events into PostgreSQL and acknowledges after commit. The relay and projector use separate scoped broker and database identities. Existing outbox events are picked up on first install.

Install after the [signed-in platform](#signed-in-platform). The installer validates the broker configuration, reloads V2 authorization, and creates or verifies the dedicated stream and consumer. It preserves the foundation credentials and PVC.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Start-History.ps1
```

Sign into the tenant workspace as a tenant Admin and select **History**. The view lists up to 50 recent events by source time. It includes the interaction identifier, revision and event kind. Agent and System Admin accounts have their own workspace access. The stream carries lifecycle data without customer message text.

The stream has a 64 MiB lab cap with discard-new behavior. At the cap, the relay retains undelivered work in the outbox and retries. A source row with an unsupported event can block that tenant's relay until the row is investigated. Production capacity, retention, monitoring and repair are separate release work.

### History verification

The initial backfill delivered and projected all 33 existing routing events. The relay and projector deployed at `sha256:1831be316dec42c8f4bc88a9d9660486d22edc66dc3e8a909bfad35faba5f19f`; the updated platform deployed at `sha256:71f078eeadca636c587d9410a345e1286b935b357ad6c5b941ade5e4f524f343`.

Independent QA exercised ordered lifecycle revisions, two-tenant isolation, Agent denial, signed-in Admin browser rendering, scoped broker credentials, and the existing V2 storage and Docker boundaries. Replaying a synthetic event without its broker deduplication header delivered the duplicate to the projector and kept one history row. Replaying the same outbox identity after removing its synthetic delivery marker restored the marker without adding history. Conflicting and invalid envelopes went to quarantine. A new interaction published while the projector was stopped appeared after the worker resumed the durable consumer.

The post-QA installer rerun verified the existing stream and durable consumer, preserved the JetStream pod and PVC, and left both worker deployments unchanged. Non-V2 Docker inventory and the default kubeconfig matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-History.ps1 -ReplayRelayMarker -Browser
```

The check creates synthetic tenants and temporarily stops the V2 projector. The replay switch rewinds a delivery marker only for a fixture it creates. Synthetic fixtures remain available for inspection.

## Workflow authoring

Sign in as a tenant Admin and select **Workflows**. Choose a workflow context to see its node palette, create a draft, and edit its graph JSON. **Preview** runs supported nodes with synthetic variables. **Save draft** appends a revision, and **Publish local revision** applies the all-path synthetic validation and records which saved revision is active. The read-only revision view displays the stored graph and its SHA-256 digest. Concurrent changes retain the editor text and require reloading the saved draft before retry.

Drafts use the full existing catalog. Local publication accepts standard workflows made of Initiator, Condition, Set Variable, weekly Schedule and Disconnect. It validates every branch, rejects cycles and bounds paths to 128 nodes. Publication records local artifact state. Live execution and campaign binding have separate release gates.

Independent QA verified same-named workflows in two tenants, foreign-ID and Agent denial, competing saves, idempotent publication with a later active revision, and rejection of an unsupported node on a branch skipped by preview. The snapshot bytes, digest and active revision survived replacement of the tenant pod. Chrome verified the signed-in library, revision view, preview and narrow layout. V1 metadata and V2 dependency storage matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-WorkflowAuthor.ps1 -Browser
```

## Local browser chat

In the tenant Admin workspace, open **Interactions**, select a queue, and create a chat invitation. Open the generated `/chat` link in an isolated browser window to act as a visitor. Submit the first message. The chat worker adds the conversation to the selected queue.

In the Agent workspace, sign in with an account assigned to that queue, set availability, request an interaction, and accept the Web chat offer. The active interaction displays the transcript and reply form. The visitor page polls for replies and retains the transcript during wrap-up and after completion. New messages require an open conversation.

Invitations expire after 15 minutes. Visitor sessions expire after eight hours. The visitor uses a dedicated cookie and the routing history receives only lifecycle metadata. This flow runs on the private V2 tenant HTTPS service and uses the lab router.

Independent QA verified concurrent invitation redemption and message replay, rejection of changed payloads, visitor and staff cookie separation, two-tenant and assignment isolation, a reply racing with wrap-up, and a transcript surviving tenant pod replacement. The recovery test cleared a fixture's chat link and verified that intake reattached the original routing interaction. A visitor and Agent exchanged messages in separate Chrome sessions. The browser displayed message markup as text and fit the narrow viewport. V1 metadata and V2 dependency identities matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-Chat.ps1 -Browser
```

## Supervisor and Reporting

In tenant Admin, open **Operations** to create a Supervisor or Reporting account. Assign queue grants to a Supervisor. Signing in as that Supervisor opens the live board with the granted queues, their current work counts, oldest pending wait and visible members. Clearing the grants empties the board on its next poll.

A Reporting account opens UTC-filtered interaction counts and duration samples. The start is inclusive and the end exclusive. The interval is limited to 31 days. Entered and completed counts use their own timestamps. The three averages use independently measured lifecycle stages from completed interactions. An unavailable average shows zero measured samples. The latest projected receipt is an observation timestamp.

Independent QA verified foreign grant rejection, disjoint queue scopes, revocation and all work states. Reporting passed two-tenant isolation, exact UTC boundaries, earlier prerequisites and missing-stage denominator cases. Signed-in Chrome and tenant pod replacement preserved scopes and report results. V1 and dependency storage matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-Operations.ps1 -Browser
```

## Quality

In tenant Admin **Operations**, create a Quality account. Sign in as that reviewer and open **Chat reviews**. The worklist contains completed web chats. Opening a transcript records a content-free evidence access audit. **Scorecards** creates weighted Yes/No questions and appends versions. A submitted grade pins the selected version and records earned points, possible points and the server grade.

Independent QA verified tenant and role isolation, denial of active evidence, audited access, an 80% weighted fixture, immutable prior scorecard versions and exact submission replay. A scoped audit write failure returned no transcript. Signed-in Chrome verified the transcript and grade at a narrow viewport. The session, pinned rubric and evaluation survived replacement of the tenant pod. V1 metadata and V2 dependency identities matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-Quality.ps1 -Browser
```

## Redis offer selection

The platform installer adds a dedicated Redis matcher user and the tenant-only network policy. It preserves foundation credentials and the existing Redis claim. Redis chooses candidates from a fresh bounded snapshot and assigns each prepared batch a short-lived key. PostgreSQL validates the pairs and commits offers and events. Existing assignments retain PostgreSQL authority.

Independent QA verified FIFO matching past a blocked head, longest-idle and cross-queue agent capacity under parallel requests, exact outbox identity, preparation expiry and ACL denial outside the matcher prefix. During a V2 Redis outage, new matching returned a retryable 503 and an issued offer advanced. Restart preserved the Redis PVC and recovered existing pending work. V1 and other V2 dependency identities matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-Matcher.ps1
```

## Private voice foundation

The FreeSWITCH installer uses pinned upstream source and a separate offline compile stage. It stages only the local module allowlist and uses a fresh Kubernetes secret for authenticated loopback ESL. The voice switch has no Service. Its network policy denies ingress and limits egress to the private V2 receipt listener.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Start-Voice.ps1
```

Independent QA verified FreeSWITCH 1.11.4, the six runtime modules, loopback SIP and ESL listeners, authenticated ESL, and denial of external pod traffic. A separate pod reached the controlled canary. The switch could neither reach the canary nor accept a connection to ESL over its pod IP. V1 and the V2 dependency identities matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Test-Voice.ps1 `
  -ExpectedDigest $voiceDigest
```

Set `$voiceDigest` to the digest reported by `Start-Voice.ps1` for the running image. The [V2 handoff](../../build_docs_v2/V2_HANDOFF.md#local-runtime-and-first-checks) also records the verified deployment.

## Loopback SIP media check

Add `-Media` to `Test-Voice.ps1` to verify two synthetic calls to extension 7001 inside the existing pod. The test requires an idle switch. It sends distinct PCMU frames, compares the echoed payloads, verifies the SIP hangup response, and confirms that the switch returns to zero channels. The fixture and canary resources are removed after the check. The SIP dialog and audio payload use the standard signaling and PCMU format. [SIP](https://www.rfc-editor.org/rfc/rfc3261) · [PCMU](https://www.rfc-editor.org/rfc/rfc3551)

Independent QA received 28 distinct echoed frames in each call, verified both matching SIP hangup responses, and confirmed the switch returned to idle. The pod, voice configuration, V2 data dependencies and V1 Docker metadata matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Test-Voice.ps1 -Media `
  -ExpectedDigest $voiceDigest
```

The [local voice queue fixture](#offering-a-local-voice-call) exercises Agent offers and withdrawal. Browser audio, recording and callbacks follow later voice milestones.

## Published local workflow runs

In tenant Admin **Workflows**, open a workflow with a published revision. **Published local runs** shows the pinned revision and accepts an optional JSON object of synthetic text, boolean and whole-number variables. **Run published revision** evaluates that revision and adds its outcome to **Run history**. The history shows up to 50 recent outcomes per workflow. The local ledger accepts up to 100 distinct run requests per workflow.

Draft preview has its own controls. A run executes Initiator, Condition, Set Variable, weekly Schedule and Disconnect. The ledger retains the outcome, revision digest and visited nodes and exits. Raw run inputs stay in memory for execution and an in-page retry.

Independent QA verified concurrent exact replay, publication fencing, scoped tenant and actor access, the safe error trace and absence of raw test input in the stored record. Signed-in Chrome ran a published workflow and cleared its variable form. Recreating the tenant pod preserved the original pinned result and history.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-WorkflowRuns.ps1 -RestartTenant -Browser
```

## Whole-number workflow examples

Use these configurations inside the corresponding nodes. Connect `branch:limit` and `otherwise` in the Condition node's exit map.

```json
{"variable":"attempts","operation":"increment","value":"1"}
```

```json
{"branches":[{"exit":"branch:limit","expression":"attempts >= 3"}]}
```

Increment and decrement accept a quoted amount from `0` through `9223372036854775807`. They start an unset counter at zero. The comparison operators are `==`, `!=`, `<`, `<=`, `>`, and `>=`. A comparison reads a signed whole number from a variable whose name starts with an ASCII letter. Wrong types, a missing comparison value, or arithmetic overflow take the node's technical error path. The browser sends whole-number JSON digits verbatim in graph edits, preview inputs and published runs.

Independent QA verified all six operators, signed boundaries, first-match order and overflow without mutation. Signed-in Chrome preserved the exact maximum integer across saved graph edits, preview and a published run. The original revision digest stayed stable, and the new run history retained only its pinned artifact and safe trace. The private preview API also selected the expected branch at the exact minimum integer.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-WorkflowCounters.ps1
```

## Local inbound SMS

In tenant Admin, open **Local SMS** and create a binding for a tenant queue. Use synthetic account and destination IDs beginning with `lab-`. The workspace reveals the local webhook path and its signing key when it creates the binding. Keep fixture credentials with the test client. The binding list displays the account, destination and queue.

Send a JSON POST to the returned path on `https://localhost:28443`. Use `Content-Type: application/json` and the V2 tenant `Origin`. The JSON object contains `account`, `destination`, `deliveryId`, `sender` and `text`. Use a `lab-` sender and a stable delivery ID. Send `X-Poutine-Timestamp` as current Unix seconds. Set `X-Poutine-Signature` to lowercase hexadecimal HMAC-SHA256 with the hex-decoded binding key. Supply the following UTF-8 prefix to the MAC, followed immediately by the exact request body bytes. Each line ends in a line feed.

```text
sms-fixture/v1
POST
<webhook path>
<unix timestamp>
```

The server accepts signatures within five minutes of its clock. A fresh signature on the same delivery returns the original receipt. Once routing offers the work, the assigned Agent accepts it and sees the inbound text until wrap-up. Each unique delivery creates a separate interaction. Replies, conversation threading and external adapters have separate delivery gates.

Independent QA verified signature and tenant boundaries, simultaneous exact retries, content-free conflict recording, the current assignment check, and repair of a missing Router link. Chrome verified the one-time key and the Agent text view. After the tenant pod was recreated on the same image, the receipt, active Router interaction and original SMS remained available. Other V2 pods and storage identities matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-SMS.ps1 -RestartTenant -Browser
```

## Weekly Schedule in workflows

Add a `schedule` node to a synthetic workflow and connect `otherwise`. The node supports optional `open`, `closed`, `evaluationError`, and `error` exits. The `open` or `closed` exit wins when connected, with `otherwise` as the fallback. A missing or invalid timestamp follows `evaluationError`, then `error`, then ends the run if neither is connected.

```json
{"mode":"weekly","zone":"America/New_York","checkAtVariable":"instant","intervals":[{"day":1,"start":"09:00","end":"17:00"}]}
```

Supply the `instant` variable in Preview or Published local runs. For example, `{"instant":"2026-12-07T16:00:00Z"}` is Monday at 11 a.m. in New York. Use a regional IANA zone or `UTC`. Weekdays run from Monday `1` to Sunday `7`. Hours are inclusive at the start and exclusive at the end. An end earlier than its start crosses midnight. Equal endpoints cover 24 hours on the local clock. Use `24:00` only at the end and `[]` for an always-closed schedule. The node accepts up to 56 intervals and treats overlapping windows as open if any window matches.

The private preview and tenant services both embed the Go time-zone database. An explicit offset makes repeated and skipped daylight-saving hours deterministic within the deployed image. Published runs store the node and exit trace with the pinned graph digest. The runner evaluates the timestamp in memory and discards it.

Independent QA verified 31 cases through both preview APIs and published runs, plus eight malformed or legacy drafts. The checks covered daylight-saving gaps and repeated hours, exact interval boundaries, fallback exits, stable replay and timestamp privacy. Chrome verified the Schedule help and a pinned run at a narrow viewport.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-WorkflowSchedule.ps1 -Browser
```

## Local SMS replies

In tenant Admin **Local SMS**, enable fixture replies when creating a binding. Existing bindings keep their saved reply setting. An Agent can send a reply while assigned to an active interaction on an enabled binding. The Agent view shows **Queued**, **Received by local fixture**, or **Blocked**. The sender and destination come from the verified inbound receipt.

To opt out, sign an inbound request with the same account and destination and a new delivery ID. Use the same sender to which replies should stop and include both `"control":"STOP"` and `"text":"STOP"`. The request returns a receipt and suppresses replies for that binding and sender. A signed message with text `STOP` and no control field remains an ordinary message.

The local lab accepts up to 250 distinct STOP receipts per tenant. Exact retries reuse their receipts. A verified STOP beyond this limit disables future fixture replies for the tenant and returns a limit error.

The worker writes to a tenant-scoped local mailbox. If it has a mailbox record but hasn’t finalized the send, it uses the existing record to settle the original reply. A STOP or assignment change blocks a queued intent when it occurs before the mailbox effect. A committed mailbox effect remains recorded. The mailbox models local acceptance. Carrier delivery and standalone outbound messages have separate delivery gates.

Independent QA verified concurrent replay, rejection of changed requests, role and assignment boundaries, signed STOP and binding isolation. A queued intent for a suppressed sender ended without a mailbox record. QA submitted 250 signed controls, verified that overflow disabled replies only for that tenant, and repeated the check after restart. Chrome submitted a reply and displayed the local receipt. The same mailbox record was recovered after recreating the tenant pod during a simulated gap between acceptance and confirmation. Other V2 workload and storage identities matched.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-SMSReply.ps1 -Browser -RestartTenant
```

## Agent wrap-up dispositions

In tenant Admin **Dispositions**, create a code and a display label. Codes start with a letter or number and can contain letters, numbers, `.`, `_`, `:`, and `-`. The `dgrp-` prefix is reserved. Labels are trimmed and unique without regard to case. The tenant catalog holds up to 100 codes.

During wrap-up, the assigned Agent can choose a code or complete with **No disposition**. The Router records the chosen code and label in the same transaction as completion. In tenant Admin **Interactions**, the completed interaction shows the recorded disposition. The browser keeps a pending request UUID in page memory so the Agent can retry the same completion after an uncertain response.

Independent QA verified tenant and role isolation, the catalog limit under concurrent writes, optional completion, and one outbox event and capacity release per completion. A signed-in Chrome test dropped the response after a committed request. The browser retried the original request and Admin displayed the saved label. A separate tenant pod recreation on the same image verified that the selected label and exact replay persisted. V1 and protected V2 resources matched their baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-Dispositions.ps1 -Browser
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-Dispositions.ps1 -RestartTenant
```

## Queue disposition groups

In tenant Admin **Dispositions**, create a named group and select its existing codes. Groups are tenant-wide and hold one to 100 codes. A tenant can define 100 groups. Under queue assignments, select a queue and choose up to 20 groups. Clearing every group restores the full tenant catalog for that queue.

The server compares the group set you loaded with the current group set before saving changes. Order has no effect on this check. If the current set differs, reload the queue before applying your changes. If an intervening edit returned the queue to the same set you loaded, the save can proceed.

At wrap-up, an Agent sees each code offered by the assigned groups once. If an Admin changes the queue settings and removes a selected code, the Agent can choose a replacement or explicitly select **No disposition**. An exact retry confirms the existing completion and preserves its original choice after a policy change.

Independent QA verified tenant isolation, exact catalog and assignment limits, and concurrent changes to assignments and completions. Chrome verified that removing a selected code prevented submission until the Agent made another explicit choice.

A tenant pod recreation on the same image preserved the queue assignments and the original completion receipt. Other V2 workload and storage identities and V1 inventory matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-DispositionGroups.ps1 -Browser
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-DispositionGroups.ps1 -RestartTenant
```

## Leaving the chat queue

A guest with a valid invitation session can select **Leave queue** while waiting. The browser binds that action to the displayed transcript, so replacing the session in another tab produces a conflict. The transcript stays readable until the guest session expires. If Agent acceptance commits first, the chat continues. If leave commits first, an outstanding offer closes and the Agent can receive more work.

Admin **History** shows an abandonment event only if Router admission already created an interaction. In **Reporting**, **Abandoned** counts admitted abandonment events from the inclusive start to the exclusive end of the UTC window. Completed interaction averages continue to use the completion cohort.

When upgrading an earlier V2 installation, run `Start-History.ps1` and wait for the relay and projector to be Ready before running `Start-Platform.ps1`. Independent QA verified both acceptance race outcomes, read-only transcript and expiry, tenant isolation, and the exact UTC count. It also verified delayed Router intake was blocked after a pre-admission leave and a missing chat link still resolved to the original Router interaction.

Recreating the tenant pod on the same image preserved visitor replay, the recorded route and its history and reporting count. Protected V2 dependency and storage identities and V1 inventory matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-ChatAbandonment.ps1 -Browser
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-ChatAbandonment.ps1 -RestartTenant
```

## Ending an active chat

After an Agent accepts, the visitor can select **End chat**. The action applies to the thread displayed in that tab and moves the interaction to **Wrap-up**. The Agent keeps the assignment until they complete it and can still select a disposition.

The conversation becomes read-only at Wrap-up. The visitor can read it until the session expires. A retry of the visitor’s committed action returns the current closed transcript. If the Agent reaches Wrap-up first, the visitor view refreshes to show that the chat ended. History records one ordinary wrap-up event, and completed chats continue through Reporting and Quality.

Independent QA verified the visitor and Agent race, message ordering, stale-tab protection, and an active chat whose Router link was still missing. Browser QA exercised ending, reloading the read-only transcript, and completing with a permitted disposition. PostgreSQL checks confirmed one wrap-up event and that the Agent kept the assignment until completion.

Recreating the tenant pod on the same image preserved exact guest replay, the same wrap-up event and scoped Quality evidence. V1 inventory and other protected V2 resources matched the baseline.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-ChatEnd.ps1 -Browser
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-ChatEnd.ps1 -RestartTenant
```

## Observing local voice calls

Extension `7002` answers and parks a synthetic loopback SIP call with a 20-second configured timeout. The passive observer subscribes to park and completed hangup events over authenticated loopback ESL. Its separate V2 volume holds a bounded journal of switch boot IDs, leg IDs, timestamps, and outcomes. A restart or lost subscription records any still-open observation as interrupted. The observer retains up to 128 keys and stops recording new keys when the journal is full.

An authorized V2 operator can inspect the current journal as JSON. The `health` command reports authenticated subscription freshness and journal availability.

```powershell
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$config = '.\bin\projectpoutine-v2\kubeconfig.yaml'
& $kubectl --kubeconfig $config --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 `
  exec deployment/voice-switch -c voice-observer -- /opt/freeswitch/bin/voicewatch snapshot
```

Run the SIP signaling, observer and isolation checks against an idle local switch. Use the digest printed by the installer for the deployed image.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Test-Voice.ps1 -Observe `
  -ExpectedDigest $voiceDigest
```

Independent QA observed a client-ended call and a switch-ended call, each with exactly one park and completed hangup on the same leg. The switch sent its timeout BYE at about 19 seconds in the test. Two calls to extension `7001` still echoed their distinct PCMU audio without adding journal entries. A separate pod reached the canary used for the traffic test, and the switch could neither reach the canary nor accept direct ESL connections over its pod IP.

Replacing only the V2 voice pod during a third synthetic call preserved the same claim and all prior closed records. The open observation became interrupted with its original park timestamp and no observed hangup timestamp. The V1 Docker inventory and the other V2 dependency identities matched their baselines.

SIP, RTP and ESL stay on pod loopback. The voice pod denies ingress and allows only the V2 voice receipt listener on TCP 9443 for egress. Calls to `7002` continue through the passive observation path.

## Offering a local voice call

Extension `7003` is the local voice queue fixture. The binding is disabled by default. A V2 operator can bind it to an existing synthetic tenant and queue when the test switch is idle. Use the tenant and queue UUIDs returned by the provisioning and queue APIs. Ensure the history relay and projector support the voice event types before updating the platform and switch on an earlier installation.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Set-VoiceRoute.ps1 `
  -TenantId $tenantId -QueueId $queueId
```

Sign in to the tenant workspace as an Agent assigned to the selected queue and set availability. From another PowerShell session at the V2 repository root, start the loopback test using the current digest printed by the voice installer.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Test-Voice.ps1 `
  -Admission -ExpectedDigest $voiceDigest
```

When the SIP fixture establishes the call, choose **Get next interaction**. The Agent sees a **Local voice offer** with its deadline and a message about Agent audio availability. The test places one caller-ended and one switch-ended call. The offer disappears when the caller leaves or the switch ends the call. Tenant Admin **History** shows the closure, Supervisor shows the selected queue's activity, and Reporting separates switch timeouts and interruptions from admitted caller abandonment. Use the opt-in [Agent answer fixture](#answering-and-completing-a-local-voice-call) for PCMU media.

The observer persists a bounded delivery spool on the existing V2 voice claim, separate from the passive observation journal. It sends typed facts over mutually authenticated HTTPS to the private voice receiver. PostgreSQL records the receipt, call state and tenant binding before routing, and releases each reservation through the voice terminal transition. The call deadline also prevents an expired offer from being returned during an interruption.

Use the scoped status command to inspect delivery state. Disable the route after testing. The disable command drains its binding and rolls only the V2 voice deployment. Finish disabling and draining before binding to a different queue.

```powershell
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$config = '.\bin\projectpoutine-v2\kubeconfig.yaml'
& $kubectl --kubeconfig $config --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 `
  exec deployment/voice-switch -c voice-observer -- /opt/freeswitch/bin/voicewatch delivery-status
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Set-VoiceRoute.ps1 -Disable
```

### Voice queue verification

Independent QA exercised the deployed switch at `sha256:35155e69adbe4229a9177e717f5003b6ac6041d1787bacb13fe724d3206d7489` and platform at `sha256:2bc69571dc69b1fe6180cb5be6481a02c788ffd1836eba8fb88ab241bb122199`. A real caller BYE took 285 ms from SIP establishment to queue visibility and 162 ms from confirmed end to server withdrawal. The real switch timeout took 101 ms and 105 ms, respectively. The signed-in Agent received each typed offer. Chrome at 390 CSS pixels verified keyboard activation, visible deadline, withdrawal announcement and retained focus. The tenant and assignment checks denied cross-tenant access and blocked the generic Agent accept and decline paths for fixture work.

The mTLS probe used the mounted switch identity. QA checked rejection of an unauthenticated peer, wrong authority, malformed payload, unknown binding and forged tenant-origin receipt. An exact replay returned its original receipt after a conflicting payload was denied. Terminal-first and retired-generation replay created no Router work. The controlled canary proved unrelated-pod denial at both the Service and receiver pod and denied voice egress to the canary.

While a real call was offered, QA briefly partitioned receipt delivery and replaced the V2 voice pod using its checked UID. During the partition, the server released the expired reservation and projected one interruption without Agent polling. After restoring receipt delivery, the spool drained on the same voice claim. The old offer stayed unavailable, the Agent retained availability, and ordinary work offered successfully. Reporting returned three queue entries, one admitted caller abandonment, one switch timeout and one interruption. Supervisor snapshots contained only granted queues and tracked pending, offered and withdrawn work. V1's Docker and kubeconfig fingerprints and the four V2 claims matched the pre-rollout baseline. The QA run left the fixture disabled. [Contract and acceptance gates](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#local-voice-queue-admission)

## Answering and completing a local voice call

The V2 Agent workspace controls Answer and Wrap-up. Paired loopback processes provide the caller and Agent station audio and verify distinct PCMU payloads each way. For an upgrade, roll out the compatible history relay and projector first, then install the platform and switch. Use an idle switch and an existing synthetic tenant and queue. If an offer-only binding is enabled, disable and drain it before enabling the media fixture.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Set-VoiceRoute.ps1 -TenantId $tenantId -QueueId $queueId -EnableMedia
```

1. Sign in as an Agent assigned to the test queue and set availability.
2. In a separate PowerShell console, set `$voiceDigest` to the digest of the current V2 switch image and start the Station command. It prepares the fixture and waits at its masked station-code prompt.

   ```powershell
   powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Invoke-VoiceMediaFixture.ps1 -Role Station -ExpectedDigest $voiceDigest
   ```

3. From another PowerShell console with the same digest, start the Caller. Wait for the `7003` establishment message. Allow at least 1.2 seconds between new local SIP legs to stay within the switch's session-start budget.

   ```powershell
   powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Invoke-VoiceMediaFixture.ps1 -Role Caller -ExpectedDigest $voiceDigest
   ```

4. In Agent, choose **Get next interaction**, then **Answer call**. The workspace shows **Connecting**, a server deadline, and the one-use station code after the Answer response is confirmed. Paste that code into the Station prompt before the deadline. The Station passes the code on standard input to its `7004` fixture. The Agent shows **Connected** after the switch verifies the bridge and clears the code.
5. Wait for both fixture consoles to report distinct peer PCMU frames and matched hangup. The Agent enters **Wrap-up** on the same assignment. Choose an optional disposition, then **Complete interaction**. For a station-ended test, pass `-StationEndsCall` to both fixture commands.
6. Drain and disable the fixture after the switch is idle and the Agent completes wrap-up.

   ```powershell
   powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Set-VoiceRoute.ps1 -Disable
   ```

Tenant Admin can see the Answer, verified bridge, Wrap-up and completion in **History**. Supervisor reports **Connecting** and **Active** in granted queues. Reporting measures pickup from verified bridge and includes handling duration when the end is observed. Browser microphone access, recording and transfers follow separate milestones. [Implementation contract](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#local-agent-answer-and-two-way-audio)

### Agent voice verification

Independent QA ran milestone 3.2 on December 1, 2026 with the platform image `sha256:472e3d2c352132d0ba6936c28dd3353919fcba11fbf960662d149b0c849a4a93` and the switch image `sha256:beec6e783b0650fc1d6c0281710228755b6872dbdbdb9747056e8a1dfb181bcb`. Each endpoint proved 12 distinct PCMU frames from the other leg. The caller-ended bridge remained Active beyond the original 20-second park deadline. A second bridge verified Station-originated hangup using the Caller PowerShell fixture entry point. Both healthy cases reached Wrap-up and saved a disposition.

At 390 CSS pixels, Chrome used keyboard Answer and retried after a deliberately dropped committed response. The tab kept its code hidden until an exact replay received confirmation. The connecting deadline stayed visible, the code cleared on connection, and focus returned to the work panel. The code was absent from the URL and browser storage. Cross-tenant, unassigned Agent and generic transition requests were denied. Wrong and reused station codes produced no peer audio. A signed-in Answer followed by caller hangup released capacity once. Its late station code reached its bounded timeout without pickup.

The recovery drill partitioned the private receiver and replaced the exact V2 voice pod while the two legs were Active. The original claim held the receipt spool. After restoring private delivery, the Router recorded one unconfirmed Wrap-up and the Agent completed with a disposition. Normal completion released capacity for a waiting ordinary interaction. Supervisor scope and Reporting's confirmed handling cohorts passed. The V1 inventory, default kubeconfig, four V2 claims and four protected foundation pod identities matched the rollout baseline. Independent QA drained and disabled the fixture.

## Ending a connected call from Agent

Use the [local voice Answer workflow](#answering-and-completing-a-local-voice-call) on an isolated test queue. For a controlled Agent-ended call, start the Station command first so the masked station-code prompt is ready. Both fixture legs wait for switch-originated hangup.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Invoke-VoiceMediaFixture.ps1 -Role Station -ExpectedDigest $voiceDigest -AgentEndsCall
```

Start the Caller from the other console with the same V2 switch digest.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Invoke-VoiceMediaFixture.ps1 -Role Caller -ExpectedDigest $voiceDigest -AgentEndsCall
```

After answering and pairing, wait for both consoles to show peer PCMU proof. In the Agent workspace, choose **End call** while the call is **Connected**. The workspace may briefly show **Ending** while the switch owns termination. It moves to **Wrap-up** after the native hangup. Both fixture consoles verify a matching BYE. Complete with an optional disposition, then drain and disable the test binding when the switch is idle.

Admin **History** records the End request and the actual Wrap-up separately. An uncertain HTTP response offers an exact retry while there is no authoritative outcome. A lost switch observation leads to unconfirmed Wrap-up. Agent capacity remains assigned through Wrap-up, and Reporting uses observed handling outcomes. [Implementation contract](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#ending-a-connected-call-from-the-agent-workspace)

### Agent End verification

Independent QA exercised the signed-in Agent at 390 CSS pixels on December 1, 2026, using platform `sha256:00946413ece5d83c30f0357c9b4ef538f9dac4063cbbff6b351293a6e9616a11` and switch `sha256:6283ecece3cb3ac108ee472cd9187ae7dccc2ed5296041d05e55cd1b8a078f34`. QA deliberately lost the first committed End response. The paired fixtures first verified distinct PCMU in both directions. Both legs then acknowledged switch BYEs within 4.2 seconds of the test step, including browser readiness and keyboard activation. The requesting Agent replayed the same request after Wrap-up. The database recorded one End request and one dispatch. The server denied stale revisions, unassigned and foreign Agents, and the tenant Admin. The UI returned focus to the work panel, and capacity stayed assigned until the Agent saved a disposition. A separate natural caller hangup completed without an End audit or dispatch. Its late End and an End UUID reused across interactions were refused.

For the outage drill, QA paused only the exact V2 observer task while the switch continued running. The Agent workspace showed **Ending** after refreshing. The accepted request had zero dispatches. Both SIP fixtures received switch BYEs around the native 45-second bound, and the Agent reached one unconfirmed Wrap-up. Resuming the observer did not dispatch the expired End request. A second drill used the checked UID to replace only the active V2 voice pod while the command was undelivered. The replacement drained the spool from its original claim and recovered one unconfirmed Wrap-up without a stale dispatch. V1 Docker metadata, the default kubeconfig, all four V2 claims and the protected foundation pods matched baseline. QA drained and disabled the fixture.

## Answering a routed call with browser audio

Use a synthetic V2 tenant, a queue with an assigned Agent, and an idle switch. The browser station is available on an opted-in binding. If a native fixture is already bound, disable and drain it before switching modes.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Set-VoiceRoute.ps1 -TenantId $tenantId -QueueId $queueId -EnableBrowserMedia
```

Open the tenant HTTPS workspace using the V2 certificate. Run the loopback media helper in its own PowerShell session and leave it open throughout the voice call. It forwards TCP 28572 and reopens the forward on the same verified V2 pod and binding if the local stream closes. [HTTPS workspace tunnel](#signed-in-platform)

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Start-BrowserMediaForward.ps1
```

1. Sign in to the tenant workspace using Chrome and set Agent availability.
2. Run the synthetic `7003` caller with the verified V2 voice image digest. Its 880 Hz tone provides a known signal in your browser.

   ```powershell
   powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Invoke-VoiceMediaFixture.ps1 -Role Caller -ExpectedDigest $voiceDigest -BrowserMedia
   ```

3. After the caller connects, choose **Get next interaction**, then **Answer call**. Allow microphone access in Chrome. **Connecting** shows the setup deadline. **Connected** follows the verified switch bridge. The local adapter handles the station SIP leg.
4. Choose **Enable audio playback** if Chrome requires a second gesture. When finished, choose **End call**, then complete **Wrap-up** with an optional disposition. Use the workspace **Refresh** action if the screen still shows Ending after the caller exits.
5. After the switch is idle, drain and disable the binding. Press **Ctrl+C** in the media helper terminal to close the forward if it is still running.

   ```powershell
   powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Set-VoiceRoute.ps1 -Disable
   ```

The signed-in tenant origin exchanges bounded audio-only SDP tied to the current Agent assignment. The peer uses temporary session authorization and sends no call audio to persistent storage or logs. Browser media, manual SIP station media and offer-only modes use separate local binding settings. [Implementation contract](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#browser-audio-for-a-routed-agent-call)

### Browser call verification

On December 1, 2026, independent QA verified a signed-in keyboard Answer on a real `7003` caller through platform `sha256:878f826124cb1e5b71e2587763961c31536fe187893a741f582df2ce5eac9244` and voice `sha256:99e6ad1fed2a0acbb5eabfbee91f2bf6404b816e6ad2f7149072a1742fe50587`. Chrome used its native `getUserMedia` path with a deterministic synthetic microphone file. The selected peer used ICE-TCP over the scoped loopback forward, and the native bridge happened before the caller's original deadline. The SIP fixture detected 12 separate 440 Hz microphone frames. Chrome decoded the caller's 880 Hz signal 57.28 dB above its 440 Hz comparison band. Keyboard End reached Wrap-up, saved a disposition, and stopped the microphone. The database held one media attempt, one station binding and one bridge.

With a 390 CSS pixel viewport, QA dropped a committed Start response. Keyboard Retry sent the original offer and reached one two-way station bridge. The server refused an altered payload, another signed-in session for the same Agent, another tenant's Agent, a tenant Admin and a mismatched Origin. A different Agent in the same tenant could neither start that offered interaction nor poll the owner's committed attempt. SDP with an oversized body, non-PCMU media or an advertised UDP candidate was rejected before it could create a reservation.

Chrome microphone refusal preserved the original offer and created no media attempt. With the ICE forward closed, signaling returned an answer while the station stayed unopened. The native park timeout released capture and capacity. Closing Chrome during a verified two-way call produced a real caller BYE in 10.05 seconds and one Wrap-up with a saved disposition. With the TCP peer connected, QA also suppressed the signed workspace polls. Authorization expiry produced caller BYE in 10.08 seconds and one Wrap-up with a saved disposition. Both fault cases retained a single station and bridge.

QA drained and disabled its browser binding and closed the media forward. The non-V2 Docker inventory, default kubeconfig, four V2 claims and 41 protected V2 Kubernetes object identities matched baseline.

## Reconnecting browser audio on an active call

Use the same opted-in browser route and local TCP media forward described above. Answer a synthetic `7003` call and wait for **Connected**. Reload the Agent page while the call is active and keep the same signed-in session. When the adapter detects the lost browser connection, the Agent sees **Audio disconnected**, **Reconnect audio** and the **Reconnect by** deadline.

Choose **Reconnect audio** and allow microphone access. The adapter keeps the original station silent until the replacement browser peer is verified. **Connected** returns after audio attaches. Choose **Enable audio playback** if Chrome prompts for a gesture. Use **End call** and complete **Wrap-up** on the same work item.

The recovery window lasts up to eight seconds from verified peer loss and ends earlier if the original native deadline arrives first. The exact request can be retried within that window. One recovered peer can attach to the original station. If the window expires without attach, the switch call ends and the Agent completes Wrap-up. [Recovery contract](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#reconnecting-browser-audio-on-an-active-call)

### Browser recovery verification

On December 1, 2026, independent QA used platform `sha256:79aa48081a1de270ce1af93a6a8d0ac068a9b13d4ee674bdd54fa0fabe6e5513` and voice `sha256:f72109205c9a0374819181459a2d37ff521efa922ff6c02c5e2e49f87ab6bfb0`. The signed-in Agent used native Chrome microphone capture at a 390 CSS pixel viewport. Before and after reload, the same `7003` caller received 12 distinct 440 Hz microphone samples. The fresh sequence followed a gap of over 180 ms. Chrome selected loopback ICE-TCP and decoded the caller's 880 Hz signal at 60.20 dB before reload and 60.11 dB after reload above the 440 Hz comparison band. The replacement attached 1.727 seconds after reload. The original media attempt, caller/station IDs, switch identity and native deadline were identical, and QA observed one station start, one bridge, one End dispatch, one Wrap-up and one saved disposition.

Microphone capture resumed only after the Agent chose **Reconnect audio**. After QA discarded a successful Recover response, keyboard **Retry reconnect** sent the same request and SDP and kept the fixed deadline. The server refused recovery while the healthy original peer was present, even with its own cookie. It also refused a new session for the same Agent, an unassigned Agent in the same tenant, a foreign tenant Agent, a tenant Admin, a mismatched Origin or revision, a changed request ID or SDP, and a poll from the obsolete peer.

In a separate call, QA reloaded Chrome and let the deadline pass. The adapter closed recovery 7.998 seconds after detaching the old peer. The caller acknowledged its native BYE 5.140 seconds after the attach deadline and 17.201 seconds after SIP establishment. The original 45-second cap stayed in place, and the Agent completed one Wrap-up and disposition.

QA held the replacement peer before its remote description could be applied and chose **End call**. The switch applied one End, and only the original audio session carried samples. In a separate call, suppressing signed-in polls while the native ICE connection stayed live caused ordinary authorization expiry. The caller received BYE after 9.910 seconds, and the adapter kept recovery closed.

Revoking the original signed-in session during grace blocked that cookie and a fresh cookie for the same Agent. The caller received native BYE 5.282 seconds after revocation. The call produced one Wrap-up and saved disposition.

For the adapter restart drill, QA held a claimed replacement before attach and sent `SIGTERM` only to the checked `voice-browser` process. The caller received native BYE in 5.204 seconds and the Agent completed one Wrap-up. Kubernetes restarted the adapter in the same pod with the same image. The server refused the old recovery candidate and stale revision, and playback stayed closed for that candidate.

The first revocation setup stopped at the initial browser ICE connection. The isolated rerun reached the original bridge and exercised revocation. Final checks found the route disabled, the switch idle, the observer healthy and TCP 28572 closed. The non-V2 Docker inventory, default kubeconfig, four V2 claims, foundation pods and 41 protected V2 identities matched baseline.

## Settling a withdrawn or unconfirmed voice Answer

Use the existing local manual station or browser route. In the Agent workspace, **Answer call** applies to the current offer and assignment. A confirmed caller hangup before connection shows **The caller ended the call before it connected.** A verified switch timeout shows **The voice call timed out before connection.** A technical or unconfirmed outcome shows **The local voice call is no longer available.** The previous assigned Agent can read the recent status for the affected interaction. The workspace clears the station code or browser audio setup and makes **Get next interaction** available after settlement.

When the switch command was claimed and terminal evidence is missing, the workspace holds the reservation until the earlier original native deadline plus the one-second allowance. After the setup deadline, it shows **Waiting for the switch to confirm the call outcome.** Positive pickup requires timely switch proof for the exact caller and station. Unconfirmed effects settle in the existing Voice interruptions cohort. A late Answer cannot reopen the work or initiate a second bridge. [Settlement contract](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#settling-a-withdrawn-or-unconfirmed-voice-answer)

### Voice settlement verification

Independent QA used platform `sha256:efab57977123d18457641c63d3a6f92f691b56daf57d4e8814b934fa0711dab4` and switch `sha256:45da3e43551ed20cc20223fc54a8ed05b6d6b8203087cedc20e82f3cdd4898e9` on December 1, 2026. QA held keyboard Answer on a manual offer while the real `7003` caller reached its switch timeout. Submitting the original request through the same signed-in session after settlement returned a denial. The Agent saw the timeout notice and the pairing code stayed clear.

On another manual offer, an exact Answer replay succeeded during Connecting. The real caller sent BYE before the station connected. The same request then returned HTTP 409. The original code was used in a late `7004` fixture, which reached its native timeout without binding a station or carrying peer audio. Reporting counted one admitted abandonment and one voice timeout, with zero measured pickup or handling. Supervisor showed the released reservation, and the same Agent completed the next queued interaction. An unassigned Agent in the same tenant, a foreign tenant Agent and a tenant Admin could not read the private reason.

With the Chrome workspace at 390 CSS pixels, native caller BYE withdrew a displayed offer before microphone use. The live region explained the caller action, and keyboard focus stayed in the work panel. In another call, QA withheld the result of Chrome's native microphone request until after the caller left. The late track stopped before any peer or browser Start request was created.

QA also held Chrome's genuine Pion answer before ICE setup could complete and kept the assigned session's lease fresh. The adapter released the pending worker 5.041 seconds after SDP acceptance when ICE stayed unready, 793 milliseconds before the normalized caller terminal event. Native terminal evidence arrived 4.986 seconds after the client BYE trigger, and the caller received the matching SIP response after 5.005 seconds. The Agent regained capacity and Chrome released capture. The old Start and Poll were refused, and no station, bridge or pickup was recorded. A separate component test verified that revoked setup authorization stops the waiting worker on its first failed check.

In a companion live call, QA revoked the exact browser session while the genuine Pion answer was held. The adapter detected loss of setup authorization in 136 milliseconds. The old Poll returned HTTP 401. The original caller then sent BYE, and a new login for the same Agent verified one abandonment, zero station bindings or bridges and another available work slot.

The same Agent received another routed call using the same binding and adapter pod. The native caller decoded 12 distinct microphone packets, and Chrome decoded the caller's 880 Hz tone at 60.11 dB above the comparison band. Keyboard End, a matched native BYE and one saved disposition completed the call.

The browser reload regression restored audio in 3.349 seconds on the original SIP pair and deadline. The caller received 12 new microphone samples after a gap, and Chrome decoded the caller's tone at 57.12 dB above the comparison band after attach. Exact retry and scoped denial checks passed. End produced one native BYE, one Wrap-up and one disposition.

Eight controlled rollback cases against the deployed PostgreSQL schema exercised receipt timing, wrong legs and observations, station/caller terminal order, and the reservation hold across retirement or disablement. A timely matching bridge opened one handling segment. A late bridge fact could not open a segment. A claim that remained unconfirmed at its cutoff produced one interruption. An observer component test separately verified the one-write behavior for an unknown command result. These cases used controlled observations. The SIP and Chrome checks above exercised the running switch and adapter. [Controlled verification](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#settling-a-withdrawn-or-unconfirmed-voice-answer)

The final platform build changed only the pending-outcome wording. Its tenant HTTPS endpoint served the updated Agent asset. The [handoff](../../build_docs_v2/V2_HANDOFF.md#local-runtime-and-first-checks) records the running image.

After QA, the voice binding was disabled, switch channels and pending observer events were both zero, and TCP 28572 was closed. V1 Docker metadata, the default kubeconfig, four V2 claims, foundation pods and all 41 protected V2 object identities matched baseline.

## Native cold-transfer qualification

Run the disposable switch trial with the current deployed voice image digest. The command uses the V2 kubeconfig, the current image and a copy of the local dialplan. It creates a deny-all network policy before creating the temporary switch and uses an ephemeral ESL credential scoped to that pod. It removes the temporary pod, immutable configuration and policy by UID.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Test-Voice.ps1 -TransferQualification -ExpectedDigest $voiceDigest
```

The trial checks direct SIP rejection of private extension `7005`, opens native caller `7003` and station `7004`, and verifies two-way PCMU. It checks the reciprocal pair before the fixed same-caller repark command. It never reads that command's reply. The second station opens only after the original caller's private park event and the old station's terminal event and matched SIP BYE. The test then measures the second bridge, the original native timeout and channel drain. Run this separately from the live voice restart check.

On switch image `sha256:45da3e43551ed20cc20223fc54a8ed05b6d6b8203087cedc20e82f3cdd4898e9`, the direct SIP call received a matched 404, both bridges passed 12 distinct PCMU packets in each direction and only one transfer write occurred. The original caller reparked at 8.56 seconds and received the scheduled BYE at 45.3 seconds. The copied caller dialplan needed `max_session_transfers=2` for the single move because the fixture uses `Max-Forwards: 1`. [Trial scope and product dependencies](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#qualifying-the-native-cold-transfer-path)

The scratch switch drained, and all temporary resources were removed. V1 inventory, the default kubeconfig, four V2 claims and 44 established V2 resource identities matched their baseline.

## Transferring a manual SIP call to another queue

Use an idle V2 switch, two queues in the same synthetic tenant and a signed-in Agent in each queue. Bind the source queue and the one Agent authorized to transfer to the configured destination.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Set-VoiceRoute.ps1 -TenantId $tenantId -QueueId $sourceQueueId -EnableMedia -TransferAgentId $sourceAgentId -TransferQueueId $destinationQueueId
```

Answer the original call through the first `7004` fixture. In the source Agent workspace, choose **Transfer to queue**, check the destination name and choose **Transfer call**. Wait for the source station to receive BYE. The destination Agent can then get the queued interaction, answer with a fresh `7004` station code, and use **End call** and the ordinary Wrap-up. Stage the destination station prompt before transfer. The new queue visit has up to eight seconds from native repark to connect, within the original caller deadline. Disable the binding after the switch drains. [Manual station instructions](#answering-and-completing-a-local-voice-call)

### Manual cold-transfer verification

Independent QA used platform `sha256:a864ff040dcf115ada3d837f233814bce07d1ff596b53b925464c41690abda6c`, voice `sha256:0fdd3d8ef5596111bc4bac5ce16611bdc1b17ba9e612993b9c4ffc2cb483b985`, and history `sha256:28fde777a295929584977b456a0dbb036b831563a03dca2da5b1da0105d21118`. Two separate signed-in Agent workspaces at 390 CSS pixels accepted the same native caller sequentially. Each station and the caller verified 12 distinct PCMU packets through both phases. The first station acknowledged native BYE before the second opened. PostgreSQL retained the same caller and original deadline, one source task, one linked destination task and two distinct media attempts.

QA discarded the committed keyboard Transfer response and replayed the exact request. One authorized destination task appeared. Other tenant and role requests, an unassigned Agent, stale revision and unapproved target queue were denied. The source task reached Transferred and released its capacity. The destination Agent ended both native legs and recorded one Wrap-up and saved disposition. The first QA pass reached target Active and the test harness pressed End before the control was ready. The rerun waited for the keyboard control and completed End. V1 inventory, four V2 claims and 41 protected V2 identities matched baseline after cleanup.

With the destination Agent unavailable, a separate manual transfer admitted one target visit and offered it to no Agent. The original caller sent native BYE. The destination recorded one abandonment, the source retained its Transferred outcome, and the station ledger contained only the original attempt.

## Transferring browser audio to another queue

Configure the same two-queue synthetic tenant and source Agent. Enable browser media on the binding and start the shipped loopback helper before sign-in.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Set-VoiceRoute.ps1 -TenantId $tenantId -QueueId $sourceQueueId -EnableBrowserMedia -TransferAgentId $sourceAgentId -TransferQueueId $destinationQueueId
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Start-BrowserMediaForward.ps1
```

Use separate Chrome sessions for the two Agents. The source Agent answers with the microphone, chooses **Transfer to queue**, confirms the named queue and waits for the transfer result. The destination Agent selects **Get next interaction**, chooses **Answer call**, and allows microphone access. The destination session receives audio from the original caller. The original call deadline and the eight-second transfer park limit bound this setup. The destination Agent ends the call and completes Wrap-up. After the switch drains, disable the binding and press **Ctrl+C** in the media helper terminal if it remains open.

### Browser cold-transfer verification

Independent QA used platform `sha256:245bc5d96e59913acc15c4c192ff53b8a62a69655c49f42e1f15afd6e9cde42f` and voice `sha256:478a77fc41e19fe17eefb68014bc9b30f5526cb411cbffc223ede2a033b5ae95`. The original SIP caller decoded 12 distinct PCMU packets from each Chrome session's native capture, using 440 Hz before transfer and 660 Hz after transfer. Both Chrome sessions independently decoded the caller's 880 Hz tone at 55.93 dB above the comparison band through selected ICE-TCP. After the source station received BYE, the shipped helper reopened TCP 28572 once on the same pod and binding before the destination answered. The caller leg, switch identity and hard deadline stayed the same, while the two station legs and linked queue tasks stayed distinct.

The source Chrome session stopped its microphone and playback after handoff. The server denied its old Start and Poll requests, its recovery status query and its attempt to poll the destination session. The destination keyboard End produced one native caller BYE and one Wrap-up and disposition. Reporting and both Supervisor scopes passed on the same transferred call.

In a separate call, Chrome denied microphone access to the destination. The destination created no new peer or station attempt. The original caller received BYE when the transfer park expired, and one target Voice Timeout released its reservation. The live trace that led to the loopback helper showed that a plain Windows `kubectl port-forward` could exit as the source station closed. The helper now reopens that endpoint while the same V2 pod and binding remain current.

## Reviewing queue transfers in Reporting and Supervisor

In Reporting, run the **Routing report** over a UTC date range. **Original interactions** counts initial admissions. **Queue visits** includes transfer arrivals. The queue table shows the source transfer-out and the destination arrival separately. Wait runs from the visit's queue entry to its verified pickup. Handling ends at confirmed transfer or the end of the connected segment. Wrap-up is measured when the Agent completes the task. The report includes the start boundary and excludes the end boundary. A duration can use earlier events when the event that completes the measure falls inside the range.

In Supervisor, each granted queue shows transfer arrivals and transfers out from the last 24 hours. A Supervisor sees only the queues granted to that account. The Reporting role can read the tenant's historical report.

### Transfer report verification

On platform `sha256:245bc5d96e59913acc15c4c192ff53b8a62a69655c49f42e1f15afd6e9cde42f`, independent QA completed a real native cold transfer and verified one original entry, one final completion, two queue visits, one transfer arrival and one transfer-out. Both queue visits had one measured pickup, wait and handling interval. The destination alone had a wrap-up interval. An interval ending at the exact source transfer timestamp excluded the transfer. An interval starting at the same timestamp included its source handling duration. A source-only Supervisor saw one transfer-out in the source queue. A destination-only Supervisor saw one arrival in the destination queue. A foreign tenant's report returned no activity from the fixture, and the Agent role was denied the report. Signed-in Reporting rendered both queue rows and the totals at 390 CSS pixels.

After the transfer fixtures drained, the browser route was disabled, the switch had zero channels, the observer had zero pending events and the local media forward was closed. V1 Docker metadata, the default kubeconfig, four V2 claims, foundation pods and all 41 protected V2 identities matched baseline.

## Holding an active local voice call

Use an idle switch and a synthetic tenant and queue. Add `-EnableHold` to the [manual media route](#answering-and-completing-a-local-voice-call) or the [browser media route](#answering-a-routed-call-with-browser-audio). Reuse the same station and browser forward procedures. For a manual test, start the Caller with `-AgentEndsCall` so it waits for switch termination. For Chrome, run the Caller with `-BrowserMedia`.

After the Agent sees **Connected**, select **Hold call**. **Holding** is pending. **Held** means the switch has confirmed hold for that pair. Both directions of participant audio pause. Choose **Resume call** and wait for **Connected** to restore the original call. **End call** is also available while held. Complete the same interaction in Wrap-up, then drain and disable the route. The original native deadline applies during hold.

For a connected Chrome call, **Mute microphone** disables the current browser microphone track while incoming audio continues. **Unmute microphone** restores microphone transmission. Hold pauses both directions and maintains the current microphone setting.

### Hold verification

On platform `sha256:e2639e8e2344f8a4f6b5c6f00d521d0269de7cfa74908bfb36a0c07360236dcb` and voice `sha256:d9eb8027fd3ed9416ac56a919360cd360e89515eec8d27975b2f563676e7551b`, the signed-in Agent sent Hold, Resume and a second Hold from the workspace. Independent UDP sampling received 45 distinct peer PCMU frames in each direction before Hold, zero while Held, and 45 in each direction after Resume. The station confirmed its matched SIP re-INVITEs with `recvonly`, `sendrecv`, then `recvonly`. The caller and station IDs, confirmed bridge, media attempt and deadline stayed fixed. Exactly three durable intents were confirmed. An exact request replay succeeded, and changed, stale, unassigned and foreign-tenant requests were denied. Ending while held produced both native BYEs, one Wrap-up and one disposition. The Agent regained capacity.

Chrome separately verified microphone mute and native Hold. After a 250 millisecond buffer allowance, the caller received no 440 Hz microphone frames while Chrome continued to decode the caller's 880 Hz signal. Unmute restored the microphone. A subsequent Hold paused the caller's audio in Chrome and reduced the caller's peer sample count from 45 to zero. The microphone track remained enabled. Resume restored 45 peer frames, and the same pair completed native BYE and one disposition after the Agent used End while held.

In the separate disposable native qualification, Hold silenced both directions for a full second and Resume restored 12 distinct peer frames each way. The original pair remained on its own sockets. This call reached the original 45-second cap at 44.74 seconds of fixture time. A second disposable call demonstrated native End while held. The qualification pod and its network policy were removed by UID and the protected baseline matched.

## Planning and binding workflow Enqueue

In Tenant Admin, create a standard Voice workflow that reaches an Enqueue step with a fixed `{"queueId":"<same-tenant queue UUID>"}` configuration. Each graph branch must reference an available queue. **Preview** and **Run published revision** show the planned destination and trace without creating queue work.

For a live synthetic call, publish the approved revision. Bind its exact version to the local fixture with `Set-VoiceRoute.ps1 -TenantId $tenantId -QueueId $queueId -WorkflowId $workflowId -WorkflowRevision $revision`. The selected Enqueue queue must match the bound queue. The binding keeps the installed revision digest even if a newer revision is published. A normal Enqueue creates one queue admission. Disconnect declines admission, and the switch's original park limit releases the caller. Drain the idle route before binding a different revision.

Independent QA verified a 390 CSS pixel keyboard Admin preview, immutable synthetic run replay after republish, foreign and missing queue denial across all branches, and legacy digital Disconnect. A real `7003` call took the pinned revision 1 Enqueue path after revision 2 was published, produced one trace and one offered task, and ended by caller BYE. Revision 2 used live switch arrival time for its schedule instead of the synthetic input's future time. Its Disconnect path produced one declined trace, zero routed work and a matched native BYE after 19.502 seconds. The original direct fixture still admitted calls without a workflow run. The V1 and protected V2 baselines matched.

## Running the local IVR fixture

Build a standard Voice graph with an Initiator, an Audio node configured with `{}`, and a Menu node configured with `{"digit":"1"}`. Connect Audio's `next` exit to Menu. Connect the Menu exits `digit:1`, `noInput` and `error` to the intended steps. A synthetic test can send `digit:1` to an Enqueue step targeting the bound queue, with Disconnect for the other two exits. **Publish voice revision** checks the live graph and its queue references. Use **Live voice runs** and **View trace** to inspect the pinned revision, digest and semantic branch outcome.

Enable the approved publication on an idle synthetic route using its exact workflow ID and revision.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Set-VoiceRoute.ps1 `
  -TenantId $tenantId -QueueId $queueId -WorkflowId $workflowId -WorkflowRevision $revision -EnableIVR
```

Add `-EnableBrowserMedia` and start the [browser forward](#answering-a-routed-call-with-browser-audio) when the selected branch should reach a signed-in Chrome Agent. The Audio step generates one fixed 440 Hz cue, and Menu accepts one bounded synthetic telephone-event input. The trace records a semantic outcome such as `chosen`, `invalid` or `no_input`. The original native park deadline bounds pre-admission work. Drain and disable the fixture before changing the binding.

### Local IVR verification

On platform `sha256:bb5a7f862741c97beb7ac3d131e9a7f74b07019040b674050ac0a5f4a1d08e89` and voice `sha256:8a48dfcda3855394c2ea6f9a2f1ae03e99a9c8f2ba8a7b1f3fea970269ca8443`, real synthetic SIP callers each decoded 12 distinct PCMU frames from the generated 440 Hz cue. The no-input call traversed the armed Menu to Disconnect and acknowledged native BYE 19.180 seconds from original park start. Caller BYE during a separate armed Menu interrupted the cursor at 1.660 seconds. Both cases created zero tasks and station attempts.

An exact V2 observer-only restart while Menu was armed interrupted the old cursor. The menu dispatch remained a single durable record before and after restart. The switch container, pod UID and volume claim stayed in place, no task or station appeared, and the original SIP caller acknowledged native BYE after 19.962 seconds.

On the final switch configuration, the native caller negotiated RTP telephone-event payload 101. The switch confirmed the received synthetic choice with the exact Menu operation and local caller scope. The pinned graph created one trace and one queue task. A signed-in Chrome Agent took it on the original SIP caller and verified 880 Hz caller audio and 440 Hz microphone audio using PCMU over selected ICE-TCP. The Agent also held and resumed the call with the microphone still muted. Resume restored incoming audio. End stopped the browser microphone and produced a matched native BYE, one Wrap-up and one disposition.

A separate native telephone event took the `invalid` exit to Disconnect, with zero queue tasks or station attempts and matched BYE 19.140 seconds from original park start. Keyboard Admin verification rendered the pinned revision, digest and trace at 390 CSS pixels. Another tenant's Admin and the Agent role could not read it. Reporting counted one entry, one queue visit, one pickup, one measured handling and Wrap-up, and one completion for the chosen call. Each pre-admission case had zero routing rows.

At the end of QA the route was disabled, the observer had zero pending events and the media forward was closed. V1 Docker metadata, the default kubeconfig, the four V2 claims, foundation pods and all 41 protected V2 identities matched the baseline.

## Timing a local voice treatment

On the same [local IVR binding](#running-the-local-ivr-fixture), add **Music on Hold** with `{"seconds":2}` and connect its `next` exit. The local switch generates a fixed 440 Hz tone. PostgreSQL preserves the saved wake time and the original caller deadline. The workflow advances after the wake is due and the switch confirms that the treatment finished on the original caller.

For two distinct menu branches, set Menu to `{"digits":["1","2"]}` and connect `digit:1`, `digit:2`, `noInput` and `error`. The earlier single-choice `{"digit":"1"}` configuration still works. In **Live voice runs**, **View trace** shows `elapsed` for successful treatment and a semantic Menu result such as `chosen` or `alternative`.

### Timed treatment verification

Independent QA used platform `sha256:7a82c7c48072f6d578097831af0d04911644be4beb473f72efca702dd4a659d4` and voice `sha256:8e53cee04802f6191a68a5c43488854985ea2878e0bf931e74f79a921eddb343`. Two real native SIP callers each decoded 75 distinct 440 Hz PCMU frames. The first 75 arrived across 1.479 and 1.480 seconds, respectively. The saved delay was 2,000 milliseconds, and the exact Menu armed after that due time. A real digit chose Enqueue and reached a signed-in Chrome Agent on the original caller with two-way ICE-TCP audio, End and disposition. A separate native digit selected the distinct Alternative branch and created zero tasks or station attempts. The caller acknowledged native BYE at 19.262 seconds.

Invalid input and no input followed their separately configured Disconnect nodes with native BYE at 19.381 and 19.362 seconds. Input sent during treatment never became an eligible Menu choice. A caller-originated BYE stopped a pending treatment after 762 milliseconds with zero tasks and station attempts.

An unanswered Enqueue retained the original native cutoff and acknowledged BYE at 19.342 seconds. Restarting only the V2 observer during unresolved music left the original switch container, pod and claim in place. The old cursor was interrupted, its single attempted operation stayed fenced, and no task or station appeared. The same SIP caller acknowledged BYE at 19.861 seconds. The signed-in Admin selected the pinned workflow run by keyboard at 390 CSS pixels.

## Qualifying native voicemail capture

The disposable native trial uses an explicitly imported V2 candidate image. From the V2 repository root, supply the active voice image digest and the qualification image digest.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Test-Voice.ps1 `
  -VoicemailQualification -ExpectedDigest $voiceDigest -QualificationImageDigest $qualificationDigest
```

The isolated scratch switch verified the announcement and closed recording from the original synthetic caller. The final 20,480 PCMU bytes contained the caller's 880 Hz signal and represented 2.56 seconds. An early caller BYE closed 7,680 bytes, below the one-second archive minimum. The original native cap sent BYE after 19.46 seconds. The trial used a unique disposable pod and policy and left the installed switch, V2 claims and V1 inventory at baseline.

## Capturing and reviewing a local voicemail

In the synthetic tenant, build a standard Voice graph with an **Audio** cue immediately before a terminal **Voicemail** node. Configure the cue with `{}` and Voicemail with `{"queueId":"<bound queue UUID>"}`. Publish the exact version using **Publish voice revision**. Use a synthetic local caller and an idle switch.

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Set-VoiceRoute.ps1 `
  -TenantId $tenantId -QueueId $queueId -WorkflowId $workflowId -WorkflowRevision $revision `
  -EnableIVR -EnableVoicemail
```

The switch plays the generated announcement, records the caller in private temporary storage and closes the recording. The platform verifies the exact native capture and commits one encrypted archive and one voicemail task together. Audio uses canonical mono 8 kHz PCM WAV for playback and is available for up to 24 hours. The local archive accepts recordings from one to three seconds and checks that they contain audible content. Its metadata survives expiry or purge. The original switch cutoff remains in force.

1. As an assigned Agent, choose **Get next interaction**, **Accept** and **Open player**. Play the recording with the browser audio controls. Use **Start wrap-up** and **Complete interaction** to save an optional disposition. Voicemail uses ordinary Agent capacity.
2. In Admin **Operations**, choose a Quality reviewer and the queue, then **Grant access**. In Quality **Voicemail reviews**, choose a completed item and **Open player**. Removing the grant disables later reads and unloads the open player on refresh.
3. The tenant Admin can purge a completed recording through the signed-in `POST /api/admin/voicemail/{interactionId}/purge` endpoint with an empty JSON object. The same request can be repeated. Retained metadata includes the task record and the audited purge.
4. Supervisor shows waiting and handling counts for voicemail within its granted queues. Reporting includes separate voicemail queued, accepted and completed totals and live-call pickups.
5. After the synthetic caller clears the switch, drain and disable the fixture using `Set-VoiceRoute.ps1 -Disable`.

### Local voicemail verification

Independent QA used the same platform and voice images as [timed treatment](#timed-treatment-verification). One actual synthetic SIP caller heard the cue. The workflow produced one archive and one voicemail task, with zero live media attempts. The Agent played 2.060 seconds of the caller's 880 Hz signal, selected Wrap-up and completed the task with one disposition. The private playback API returned a canonical WAV and a matching single byte range. A multi-range request was rejected, and other roles, tenants and unassigned Agents were denied access.

A separate caller BYE during claimed recording left zero playable archives and tasks. After the completed recording's native BYE, restarting only the V2 observer preserved the same archive digest, task and single attempted recording. The original switch container, pod and claim stayed in place, and the switch capture folder remained empty.

Signed-in Quality used an explicit Admin queue grant to play the completed recording. Grant removal denied further reads and cleared the active browser player. Two signed Admin purge requests left one purge audit, cleared encrypted audio and preserved the completed task.

Reporting showed one voicemail queued, accepted and completed, with zero live-call pickups. The counts also rendered in the signed-in Reporting workspace at 390 CSS pixels. The granted Supervisor queue showed one waiting voicemail, one handling voicemail after acceptance, and zero after completion. A foreign tenant's totals remained zero.

The final cleanup check found the route disabled, no native channels or pending observer events, and the local media forward closed. V1 Docker metadata, the default kubeconfig, the four V2 claims, foundation pods and all 41 protected V2 identities matched the pre-test baseline.

## Building the callback deferral worker candidate

Build the worker as a Linux amd64 static binary with the local lab's offline Go module cache. Place the binary at `callbackdeferral` in a dedicated image build directory and build it with [callback-deferral.Dockerfile](callback-deferral.Dockerfile).

```powershell
$candidate = Join-Path (Resolve-Path .).Path 'bin/projectpoutine-v2/callback-deferral-image'
New-Item -ItemType Directory -Force -Path $candidate | Out-Null
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
$env:GOMODCACHE = (Resolve-Path 'bin/projectpoutine-v2/go-module-cache').Path
$env:GOPROXY = 'off'
$env:GOSUMDB = 'off'
go build -trimpath -o (Join-Path $candidate 'callbackdeferral') ./cmd/callbackdeferral
if ($LASTEXITCODE -ne 0) { throw 'Callback deferral worker build failed.' }
docker --context desktop-linux build --network none --pull=false -f deploy/local/callback-deferral.Dockerfile -t projectpoutine-v2/callback-deferral:local $candidate
```

The [worker manifest](callback-deferral.yaml) starts at zero replicas. Its separate scan and resume Secret volumes each project a `database-url` key. Use independent credentials for `v2_callback_deferral_scan_runtime` and `v2_callback_deferral_mutate_runtime`, with the private PostgreSQL service `postgres.projectpoutine-v2.svc.cluster.local:5432` and database `poutine_v2`. The worker checks both database authorities and exits to reload rotated Secret inputs. Keep the worker running while committed deferrals drain if the Agent action is disabled.

The [installed 3.33 worker deployment](Deploy-Callback333DueWorker.ps1) pins the reviewed local image and the installed PostgreSQL endpoint. It launches one worker after creating the two immutable Secrets and verifies both authenticated database sessions and three clean sweeps. The deployment leaves Call Later disabled and the existing callback policy unchanged.

The tenant Platform flag `V2_CALLBACK_CALL_LATER_ENABLED=true` requires the installed physical callback owner and both Call Later procedures. The release sequence and outstanding acceptance checks are in the [3.33 qualification plan](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#333-installed-integration-plan-and-qualification).

The platform retry candidate uses `V2_CALLBACK_PLATFORM_PREFLIGHT_ENABLED=true` on the tenant Platform and `V2_CALLBACK_STATION_PREFLIGHT_FAULT=1` on the exact protected physical Station Executor. Both default to off. The only eligible fault is a confirmed missing local recipient guard before Claim. For database verification, apply the due and preflight catalogs to an independent installed-schema clone and run the [rollback-only catalog fixture](../voice/callback332/Test-PlatformPreflightCatalog.sql) with `psql -v clone_system_identifier=<clone identifier>`.

Run [the disposable Chrome Call Later qualification](../voice/callback332/Test-DisposableCallLaterChrome.ps1) for the normal Agent route, exact response recovery, and durable due readback using synthetic V6 terminal evidence. For a real FreeSWITCH profile check, build the Linux amd64 test binary from `./internal/stationrelay` with `go test -c` and pass it to [the isolated native preflight fixture](../voice/callback332/Test-NativePlatformPreflight.ps1) with the pinned local Voice digest. The fixture creates its own denied network namespace and changes only its disposable guard profile.

[The combined 3.33 runner](../voice/callback332/Test-Callback333.ps1) runs the native preflight, Chrome Call Later, platform retry mTLS, and pinned physical no-answer SIP fixtures. It submits the original native no-answer evidence through the two witness endpoints and applies it through a third authenticated endpoint in a disposable PostgreSQL clone. It requires the offline candidate archive and both pinned digests. The applied fixture uses authority rows recreated from the original native IDs and clocks.

[The opt-in candidate render](CallbackStationNoAnswerWorkerLayout.ps1) adds three actors with separate identities and two distinct witness PVCs. [The candidate sequencing module](Callback333NoAnswerActors.cjs) requires a protected caller to acquire the scope once, publish the exact input for each actor, and read the durable receipts independently. Resealing requires the same acquisition token, including after a lost acquisition acknowledgment. The deployment template leaves these actors out unless the candidate scope and both PVC names are supplied. [Render fixture](../voice/callback332/Test-StationNoAnswerWorkerLayout.ps1)

Run `node --test deploy/local/Callback333NoAnswerActors.test.cjs` to exercise the sequence and recovery logic. Set `V2_QUALIFY_NO_ANSWER_EXEC=1` to include the subprocess `kubectl` fixture where Go and Node subprocesses can run. The fixture validates the launch arguments and the acknowledgment frames with disposable actors.
