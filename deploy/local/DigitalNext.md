# Reporting and digital channels, 3.44 through 3.48

## Review and scope

The independent Decision Agent approved proposal v1 at iteration 1 for isolated V2 implementation. The score was **84/100**.

| Dimension | Score | Reason and limits |
| --- | --- | --- |
| Security | 22/25 | Recheck role, session and dispatch ownership. Verify TLS and signed envelopes. The fixtures supply synthetic credentials. |
| Scalability | 14/20 | Limit pages, snapshots and transcripts. Single-writer files and tenant locks still need load and recovery tests. |
| Architecture | 22/25 | Distinguish receipts, conversations and send attempts. Persist cursor changes with intake and fence uncertain sends. Distributed ownership remains open. |
| Experience | 12/15 | Agent reply and Reporting download controls support keyboard use. Full browser journeys against installed services remain open. |
| Functionality | 14/15 | All five milestones have local acceptance tests. External provider compatibility remains untested. |

The main benefit is reuse of the Router and current identity checks. The cost is serialized writes to small private fixture stores. No installed schema upgrade, workload change or provider contact was part of this run.

## Rerun

Run these commands separately from the V2 checkout and check every exit code. Use the local V2 Go caches, the pinned PostgreSQL image in Docker Desktop and local Chrome.

```powershell
$env:GOCACHE="$PWD/bin/projectpoutine-v2/go-cache"
$env:GOMODCACHE="$PWD/bin/projectpoutine-v2/go-module-cache"
$env:GOPROXY="off"
go test -count=1 ./cmd/... ./internal/... ./deploy/...
go vet ./cmd/... ./internal/... ./deploy/...
node deploy/local/Test-CallbackNext.cjs --digital
node deploy/local/Test-CallbackNext.cjs
node deploy/local/Test-ReportingChrome.cjs
node deploy/local/Test-MailChrome.cjs
```

The database runs build Linux binaries and use separate disposable PostgreSQL containers with external networking disabled. Loopback remains available inside each container. Require all named tests, no skips and successful removal. The browser runs use temporary profiles and synthetic responses. The server tests use database-backed sessions separately.

The [December 22 evidence](../../build_docs_v2/evidence/digital-3.44-3.48/qualification.json) covers 25 host packages with tests, vet, 11 digital checks, eight callback regressions and two narrow Chrome runs.

## Acceptance and limitations

**3.44** Reporting uses inclusive start and exclusive end at midnight in an IANA zone for up to 31 civil days. Existing UTC queries retain the 744-hour limit. Entry, queue visit and acceptance events have separate counts. Reviewed segments use end time. Current submitted evaluations use the original submission instant across sharing and dispute decisions. The owner projection is explicit through `history.ProjectCurrentReview`. Only projected reviews contribute. There is no continuous synchronization worker. The CSV is a fresh summary for the current Reporting session. A later export replaces its predecessor. Each download checks the session again and consumes the snapshot once within 60 seconds.

**3.45** SMS binds a delivery to its authenticated account and destination. The first receipt owns routing. Follow-ups for the same sender and binding join pending, offered or active work. Wrap-up starts a successor because SMS reply access ends at Wrap-up. The Agent sees up to 50 recent inbound messages. Only signed STOP controls suppress sends, including conflicting control IDs. An interrupted local mailbox confirmation is reconciled without a second send. The received label describes the local mailbox.

**3.46** The mailbox uses verified TLS, INBOX UID metadata, second-resolution baseline, UIDVALIDITY reset and a server-supplied participant assertion. A private single-writer snapshot stores receipts, messages, routing intents and the cursor. The Router reuses the deterministic enqueue key after an interrupted link. An unresolved parent blocks cursor advancement until dispatch resolves. Tests cover conflicting IDs, spoofed parents, poison input, replacement epochs and restart. Only plain UTF-8 fixture mail and synthetic addresses are accepted.

**3.47** The signed-in Agent route resolves the Router interaction to a mailbox task, checks current assignment and uses the latest verified parent. An unknown SMTP result blocks another send until a matching receipt reconciles the stable Message-ID. The disposable test drives offer, acceptance, reply, loss of acknowledgment, recovery, completion and a successor in the same thread. It also denies the foreign tenant. The Agent panel is available when the mailbox adapter is supplied. The installed process has no mailbox provisioned.

**3.48** The HTTP stand-in verifies the subscription token and raw webhook signature, business account and phone. It stages route and transcript intents locally. Unsupported media is a notice and no URL is fetched. The fixture permits owned text replies inside the 24-hour window and rejects template and media sends. Tests include conflicting STOP, restart, expiry, early status and delivery conflicts. It has no external provider transport or deployed Router worker.

Before installed use, qualify migration and rollback of the SMS and reporting schemas, protected storage, mailbox configuration and worker lifecycle, provider-specific delivery and reconciliation, and integrated signed-in browser flows. Keep the V2 station profiles sealed.
