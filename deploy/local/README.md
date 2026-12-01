# ProjectPoutine V2 local foundation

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

The installer runs the V2-only schema setup and starts both HTTPS services. From separate PowerShell sessions with access to the V2 cluster, start the loopback tunnels.

```powershell
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$config = '.\bin\projectpoutine-v2\kubeconfig.yaml'
& $kubectl --kubeconfig $config --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 `
  port-forward --address 127.0.0.1 service/platform-system 28444:8443
```

```powershell
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$config = '.\bin\projectpoutine-v2\kubeconfig.yaml'
& $kubectl --kubeconfig $config --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 `
  port-forward --address 127.0.0.1 service/platform-tenant 28443:8443
```

Use `https://127.0.0.1:28444/` for System Admin and `https://localhost:28443/` for the tenant workspaces. The certificates use the V2 lab CA. Its public certificate is available at `bin/projectpoutine-v2/platform-ca.pem` for this installation. The signed-in verification uses CA validation for API calls and server certificate pins in an isolated browser profile. Workstation trust settings are unchanged.

The operator token lives in the V2 Kubernetes Secret `platform-operator`. An authorized local operator can copy it directly to the clipboard for the System Admin sign-in form.

```powershell
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$config = '.\bin\projectpoutine-v2\kubeconfig.yaml'
$encoded = & $kubectl --kubeconfig $config --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 `
  get secret platform-operator -o 'jsonpath={.data.token}'
[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($encoded)) | Set-Clipboard
Remove-Variable encoded
```

In System Admin, create a synthetic tenant and its first Admin. Sign in to the tenant service using the tenant slug and the new Admin credentials. Create an Agent and queue, assign the Agent to the queue, and enqueue synthetic work using a unique intake key. Sign in as the Agent, set availability, request an offer, and advance it through acceptance, wrap-up and completion. The Admin interaction list shows its final state.

The local router selects candidates in Redis, commits offers and event intent in PostgreSQL, and relays routing events through JetStream. The [delivery milestones](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md#delivery-milestones) track additional channels and hosted ingress.

### Platform verification

With the workspace tunnels closed, run the independent checks with:

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Test-Platform.ps1 -Browser
```

The test opens its own tunnels, creates uniquely named synthetic tenants, and replaces the V2 tenant pod. Test tenants remain available in the System Admin directory for inspection.

The initial two-deployment acceptance test ran `sha256:d9120dd4519c802299c2718034d7c508ff7abe6ff1c4a05d6d81bce829e34381`. The second installer run kept the deployments, credentials and CA. The installer compared non-V2 Docker inventory and the default kubeconfig before and after.

Independent QA verified the two certificate identities, separate HTTPS hosts, Host and Origin enforcement, admin/agent role denial, two-tenant RLS with pooled transaction scope reset, provisioning and intake replay, concurrent acceptance, and requeue on offer expiry. An acceptance that started before expiry and acquired the PostgreSQL lock after expiry was refused. A completed interaction and its five outbox records survived replacement of the tenant pod. The existing data and Workflow workloads stayed healthy.

The final browser test signed in to System Admin, Admin and Agent and checked desktop and 390 CSS pixel layouts. Both local workspace tunnels passed CA-validated HTTPS checks after QA cleanup.

## Routing history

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
