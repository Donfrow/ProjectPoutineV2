# Standalone V2 connectors

The [December 22 tenant upgrade](StateRelease.md) deployed an account-free profile with its own named claim and immutable Secret. The generic installer below applies to a separate new installation. Preserve the upgraded catalog and installed storage.

See [offline backup and restore](StateBackup.md) for the Linux writer lock, volume limits and recovery checks. Use a matching Platform build before relying on the directory lock.

The tenant Platform process runs the connector workers. The System service has no connector Secret or state mount. The default installation requires no provider credentials. A local installation can run with an empty binding list and no mail egress.

The commands below separate offline validation from installation. The installation commands change V2 workloads. They have not been run against the active cluster as part of this change.

## Verification on December 22, 2026

The [sanitized results](../../build_docs_v2/evidence/acceptance-3.36-3.58/standalone.json) cover the Linux build, 29 Go packages with tests, vet, four manifest tests, four Chrome fixture suites, 15 digital cases and 12 extended cases. The design scores were 83/100 for connector infrastructure and 84/100 for the local Agent tools addition. Single-writer recovery and account-free operation are supported within the tested scope. The design trades parallel writers for simpler ownership and a short service interruption during replacement.

The disposable PostgreSQL runs exercised background dispatch, simultaneous account loading, authenticated Agent transcripts, suspension, restart, duplicate delivery, mailbox alias rejection, a new WhatsApp case after completion, reminder replay and stale reference refusal. Chrome exercised the six roles, including signed-in reference editing and reminders. The mail server and webhook senders were synthetic. No external account was used.

The local Kubernetes API accepted all ten rendered resources with strict validation in a server dry run using the installed image as a placeholder. This establishes manifest compatibility only. V2 service probes, image IDs, pod inventory and storage matched the prior snapshot. The wider host check failed because the Docker inventory hash outside V2 changed, with 19 containers in both snapshots. The cause is unresolved. No test containers remained. Keep the original baseline for investigation.

The existing upgraded cluster requires a separately qualified migration. Public webhook ingress, a trusted browser origin, provider interoperability, live WhatsApp delivery qualification, attachment processing, OAuth and the reporting relay remain open. See the [earlier engineering checklist](DeploymentRecheck.md) for native voice, station and execution dependencies outside this profile.

## Offline review

From the V2 checkout, use Node to test and inspect the proposed manifests.

```powershell
node --test deploy/local/StandaloneConnectors.test.cjs
node deploy/local/StandaloneConnectors.cjs --enable
node deploy/local/StandaloneConnectors.cjs --disable
```

The generator reads [platform.yaml](platform.yaml) and writes YAML to standard output. It accepts repeated `--imaps IPv4`, `--smtps IPv4` and `--whatsapp IPv4` flags with `--enable`. It verifies the reviewed tenant template before adding mounts and preserves image and TLS placeholders for [Start-Platform.ps1](Start-Platform.ps1). Review the pod security settings, mounts and labels again if the template changes. Do not apply the unresolved output directly.

## Configuration without accounts

For a new, dedicated V2 lab, the operator can pre-create the namespaced Secret `platform-connectors` with exactly one file key `connectors.json`. This minimal UTF-8 file starts no connector workers.

```json
{"version":1,"bindings":[]}
```

For local Agent tools without any external services, add the tenant IDs that should have the order reference and reminder. Replace the example UUID with a provisioned tenant. The same field can accompany a populated binding list.

```json
{
  "version": 1,
  "bindings": [],
  "agentToolsTenants": ["11111111-1111-4111-8111-111111111111"]
}
```

This list is optional and accepts up to 128 unique lowercase tenant UUIDs. Agents with a current session and the matching assignment revision can edit the reference and show the delivery address reminder during active or wrap-up standard nonvoice work. The reminder has an eight-hour expiry. There is no remote action. The private `agent-tools` directory holds local history and reminder data, including the acting user's ID and a session fingerprint. Protect backups as sensitive data. Removing a tenant from configuration disables its tools after restart and retains its files. The reporting relay is still open.

The database lock orders authorization and logout. File replacement and database commit are separate. After a lost response, reload the reference before editing again. Retry a reminder with the same request ID and assignment. The single writer rejects simultaneous ownership. Review retained reference history before changing tenant access.

Keep the file in a protected location outside source control. Use the V2 kubeconfig and confirm the destination cluster before provisioning. The following example assumes `$privateConfig` holds the absolute path of the protected file. Use a new Secret only when none exists. Do not print its contents.

```powershell
$kube = @('--kubeconfig', "$PWD/bin/projectpoutine-v2/kubeconfig.yaml", '--context', 'k3d-projectpoutine-v2-dev', '-n', 'projectpoutine-v2')
kubectl @kube create secret generic platform-connectors "--from-file=connectors.json=$privateConfig"
if ($LASTEXITCODE -ne 0) { throw 'Connector Secret creation failed.' }
.\deploy\local\Start-Platform.ps1 -EnableConnectors
```

The startup script builds and applies the complete local Platform stack. On an existing installation first compare its deployment spec, credentials, database migration level, sealed station profiles and recovery plan with this checkout. A fresh installation template can remove unrelated settings specific to an upgraded lab. Use a reviewed compatible upgrade for that situation.

## Configuring accounts later

The following file illustrates the shape only. It deliberately uses non-routable examples, fake identifiers and invalid credential placeholders. Omit every binding you cannot configure. Use existing active tenant and queue UUIDs and a new stable lowercase UUID for each connector. The queue must belong to that tenant and have eligible Agents.

```json
{
  "version": 1,
  "bindings": [
    {
      "tenant": "11111111-1111-4111-8111-111111111111",
      "queue": "22222222-2222-4222-8222-222222222222",
      "id": "33333333-3333-4333-8333-333333333333",
      "mail": {
        "address": "desk@example.invalid",
        "user": "desk@example.invalid",
        "password": "<mail credential>",
        "imap": "192.0.2.10:993",
        "imapServerName": "imap.example.invalid",
        "smtp": "192.0.2.11:465",
        "smtpServerName": "smtp.example.invalid",
        "caPEM": "<PEM trust anchor with JSON-escaped newlines>",
        "baseline": "2026-12-22T00:00:00Z"
      }
    },
    {
      "tenant": "11111111-1111-4111-8111-111111111111",
      "queue": "22222222-2222-4222-8222-222222222222",
      "id": "44444444-4444-4444-8444-444444444444",
      "whatsapp": {
        "business": "123456789",
        "phone": "987654321",
        "secret": "<app secret>",
        "verifyToken": "<independent random token>"
      }
    },
    {
      "tenant": "11111111-1111-4111-8111-111111111111",
      "queue": "22222222-2222-4222-8222-222222222222",
      "id": "55555555-5555-4555-8555-555555555555",
      "customApi": {
        "account": "desk01",
        "taskType": "support_chat",
        "keyHex": "<64 hex characters encoding 32 random bytes>"
      }
    }
  ]
}
```

The [loader](../../cmd/platform/connectors.go) accepts up to 32 bindings and a 256 KiB file. Each binding selects one connector type. Each tenant can have one inbox per type. Do not share a mailbox address, WhatsApp phone ID or Custom API account between bindings of that type. A binding marker prevents repointing its retained state to another tenant, queue or account. Keep IDs and mail baseline stable across ordinary restarts. Review unfinished work before changing accounts. Rotations require a controlled tenant process restart because the config is read at startup.

### Mail

The operator must reserve each mailbox for a single tenant. Each configured address, IMAP endpoint and login pair, and TLS hostname and login pair must be unique. Aliases on different mail servers cannot be detected automatically. TLS authenticates the mail server. The sender address in a message can still be spoofed. Verify the customer through a separate trusted process before disclosing private information.

Use literal operator-approved public IPv4 endpoints with implicit TLS. Set the verification name to the matching DNS name or IP in the server certificate, and supply the trusted CA PEM. No DNS lookup is needed for the connection. The mail implementation expects printable ASCII credentials and a bounded plain-text UTF-8 or ASCII mailbox profile. Omit both SMTP fields for receive-only operation. SMTP uses the same credential and AUTH PLAIN over TLS. Set the baseline to the intended new intake time in UTC before enabling polling.

With approved real mail pins, use the same addresses as the file. The variables below hold only numeric IPs. Skip the SMTP flag for receive-only installations.

```powershell
.\deploy\local\Start-Platform.ps1 -EnableConnectors -ImapsIP @($imapAddress) -SmtpsIP @($smtpAddress)
```

The additional NetworkPolicy permits TCP 993 only to the IMAPS list and TCP 465 only to the SMTPS list. It accepts up to 16 distinct addresses per port. The generator rejects private, loopback, link-local, documentation, multicast and reserved ranges. A blank list grants no additional destinations. Kubernetes policies are additive. Check the CNI enforcement and all other policies selecting this pod. A policy cannot confine a single process within the tenant pod. Review both pins and the Secret together. The offline renderer cannot inspect the Secret or establish server trust.

### Signed webhook ingress

The existing tenant HTTPS service listens on port 8443. No public listener, DNS entry, TLS certificate or Internet ingress is created for webhooks. A separately authorized TLS reverse proxy must verify the upstream certificate and set the upstream Host to `localhost:28443`. Restrict the forwarding rules and ingress policy to trusted proxy sources. Forward the exact method, unmodified path, raw body and signature headers. Reject browser credentials at the proxy. Requests carrying Origin, Cookie or Authorization are refused. Never log query tokens or message content. POST requests do not accept query strings.

- `/webhooks/whatsapp/{tenant}/{id}` accepts GET subscription verification and POST delivery. Supply numeric business and phone IDs and separate app secret and verification token, each at least 32 bytes. The callback checks `X-Hub-Signature-256` against raw bytes and the signed account metadata. GET verification uses `hub.mode=subscribe`, `hub.verify_token` and `hub.challenge`.
- `/webhooks/custom-api/{tenant}/{id}` accepts POST only. The [fixed v1 profile](../../internal/customapi/fixture.go) checks `X-Custom-Signature` with the prefix `sha256=` followed by lowercase hexadecimal HMAC-SHA256. The input is the UTF-8 prefix `v1\nPOST\n{path}\n{account}\n{taskType}\n` with actual newline bytes, followed by the exact body. See [request examples](../../internal/customapi/fixture_test.go) for envelope construction.

Both webhooks provide incoming delivery and local task routing. They never initiate provider replies, template submissions or media downloads.

### DCH-11 WhatsApp agent replies

A verified STOP for the bound business and phone is saved before processing other events in the batch. If that write fails, the connector refuses further sends and returns an error to the webhook caller. Reconcile unacknowledged callbacks and restore durable storage before restarting the writer. A TLS failure before any HTTP write is a failed attempt. Once a write is attempted, a missing response requires delivery reconciliation.

The December 25 source adds an optional Cloud API text sender. Existing bindings remain receive-only. In a separately approved installation, the operator adds a `cloud` object inside the existing `whatsapp` binding. These illustrative placeholders deliberately fail validation.

```json
{
  "cloud": {
    "version": "vNN.0",
    "ipv4": "<approved public Graph IPv4>",
    "caPEM": "<trusted CA bundle in PEM form>",
    "accessToken": "<private system user access token>"
  }
}
```

Select an explicit supported version and authorize the business phone and callback in [Meta's WhatsApp platform](https://developers.facebook.com/documentation/business-messaging/whatsapp/overview). Compare with the [official text message request](https://www.postman.com/meta/whatsapp-business-platform/request/8gvd47s/send-text-message). Use independent credentials of at least 32 bytes each, up to 8192 bytes combined for the access token, verification token and app secret. Protect the mounted Secret with encryption at rest and access controls. Never send credentials to the browser. Version and address syntax checks do not establish account authorization or provider compatibility.

The sender opens one direct TLS connection to the pinned IP on TCP 443 and verifies `graph.facebook.com` against the configured roots. There is no DNS, proxy, redirect or automatic retry. The offline renderer flag `--whatsapp IPv4` adds exactly a /32 on this port. The corresponding installer option is `-EnableConnectors -WhatsAppIP @($graphAddress)`. Review all pins and the Secret together, including any existing mail pins. A provider address or CA rotation requires a controlled configuration update and restart.

The Agent workspace reads the last 50 outbound attempts using `GET /api/agent/connectors/whatsapp/{task}/replies`. POST to the same route accepts only the assignment revision, a UUID requestId and plain text up to 4096 characters. The server selects the original account and customer. An active session, matching assignment in active or wrap-up, and a customer message within 24 hours are required. STOP survives task changes. The single writer persists the intent before connecting, then checks ownership again immediately before writing. Limits are one reply per recipient per six seconds and five per account per second. Provider rate-limit responses can extend the pause.

After an interrupted submission, read status before doing anything else. Replaying the same request on the same assignment returns the stored outcome. The journal distinguishes acceptance from signed sent, delivered, read and failure receipts. An ambiguous response or an interrupted send older than two minutes pauses further replies for that customer. A signed matching `biz_opaque_callback_data` receipt can recover an unknown outcome after restart. If correlation is absent or conflicting, retain the evidence and investigate with the provider. Never issue a new request ID to bypass a hold. To withdraw outbound access, preserve the binding, inbox and webhook, remove `cloud` and its IP pin together and restart under the same single-writer policy.

Offline checks use `go test ./internal/whatsapp`, `node --test cmd/platform/whatsapp.test.mjs deploy/local/StandaloneConnectors.test.cjs` and `node deploy/local/Test-CallbackNext.cjs --digital`. TLS peers, accounts and receipt events are synthetic. Provider interoperability, public ingress, live volume, operator secret custody, provider traffic and an installed migration remain outside this evidence.

## Validation and rollback

1. Check that `platform-tenant` becomes Ready with one replica and the intended image. Confirm the existing System deployment lacks the mounts. Inspect the claim `platform-connectors-state` and policy `platform-connectors-mail` in the V2 namespace. Keep the operator Secret separate from the connector Secret.
2. As the signed-in tenant Admin, request `GET /api/admin/connectors`. The empty config should return `not configured` for mail, WhatsApp and Custom API. A populated config reports worker state. Readiness alone does not establish delivery. Investigate binding, polling or routing failures before admitting traffic.
3. In an authorized synthetic environment verify one delivery, exact replay, conflicting replay, wrong account, assigned Agent access and a restart. Check `GET /api/agent/connectors/{kind}/{task}` for WhatsApp and Custom API using `whatsapp` or `customApi`, and `GET /api/agent/email/{task}` for mail. Reconcile unknown SMTP results by stored message identity before sending again.
4. To disable, stop upstream deliveries, reconcile outstanding work and use `.\deploy\local\Start-Platform.ps1 -DisableConnectors` on a compatible installation. This withdraws the additional connector egress and removes the mounts and environment settings. Keep the Secret and PVC protected. Verify the tenant source and any remaining delayed effects before re-enabling.

The tenant uses Recreate, a single non-root writer with group 65532 and a retained 1 GiB ReadWriteOnce claim at `/var/lib/poutine-connectors`. The Secret file is projected read-only at `/etc/poutine-connectors/connectors.json`. Verify the storage driver supports group write access and exclusive locks. Plan for an interruption during replacement. The standalone claim survives workload changes, but deleting the claim can destroy data under the storage class reclaim policy. Snapshots contain message content. Backup, encryption at rest, capacity monitoring, retention and purge are operator responsibilities. No provider delivery, hosted failover, multi-replica ownership or live rollout is established by the offline tests.
