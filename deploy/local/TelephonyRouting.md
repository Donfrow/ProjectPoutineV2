# Local telephony routing

Use the isolated runner to qualify a script before considering any switch
change. The base platform has no disposable IVR tenant. Keep the installed
route disabled while [station recovery](FreeSwitch.md#december-25-launcher-recovery)
is blocked. Follow the [mandatory provider restriction](../../build_docs_v2/DOCKER_SETUP_GUIDE.md#mandatory-voice-provider-restriction).
Use synthetic identities and audio only. Never register with SignalWire.

## Verify without installing a route

Use the [offline prerequisites](core-services.md#local-verification), the
cached PostgreSQL image pinned in [the runner](Test-CallbackNext.cjs) and
local Chrome. Run each check from the repository root. Stop on failure.

```powershell
& ./deploy/local/Test-LocalMixedIVR.ps1
node deploy/local/Test-CombinedIVRChrome.cjs
node deploy/local/Test-StationControlChrome.cjs
node deploy/local/Test-CallbackNext.cjs --telephony
node deploy/local/Test-CallbackNext.cjs --extended
```

The telephony run creates a disposable network-disabled PostgreSQL
container. It builds Linux test executables with the shipping handlers,
publishes the Admin template, applies the route SQL and starts private
HTTP on loopback with temporary client and server certificates. The
synthetic peer reports station and recording events. Check for
`enqueued`, `callback_queued without station delivery` and
`voicemail_ready`, all 26 tests passing, no skips and container removal.
The extended suite checks signed-in Admin and Quality access separately.
These runs do not transmit SIP or RTP.

## What the caller can choose

In Admin, open Workflows, choose Voice / Standard and select **Queue,
callback or voicemail**. Set every destination to the same queue. Use
Simulate, save the draft and publish a voice revision. The published
revision remains separate from switch activation.

| Input in the supplied template | Result |
| --- | --- |
| 1 | Join the live queue. An offer requires an eligible agent and the call remains unconnected until the switch confirms the bridge. |
| 2, 1, 1 | Open the second menu, choose callback and confirm with a separate keypress. Convert the reserved source task once. |
| 2, 2 | Play the fixed audio cue and collect up to three seconds of local voicemail. The assigned agent can play the sealed message after acceptance. |
| No input, invalid key or refused conversion | Use the same live Enqueue step. |
| Hangup before confirmation | Interrupt the workflow and prevent conversion. |

**Use only a disposable tenant.** The combined script tests immediate
callback admission. There is no dial, Agent callback offer or station
delivery on this binding. An immediate request cannot use scheduled
booking cancellation. Waiting requests consume the tenant's 1,000-item
dormant callback budget until the disposable environment is removed.
Use a separate workflow and the [private callback commissioning procedure](CallbackService.md)
for real delivery qualification. Keep scheduled bookings, managed DIDs,
transfer grants, replacement plans and station offers off the mixed route.

## Deployment and rollback

1. Qualify the dedicated V2 environment, operator authorization, switch
   identity, dormant stations and network isolation first. A failed
   read-only diagnosis stops installed work. The isolated runner above
   needs no installed credentials or changes.
2. For an authorized disposable lab, deploy the matching tenant portal
   assets and tenant platform. Apply the full [voice schema](../../internal/voice/schema.sql)
   through [Start-Platform.ps1](Start-Platform.ps1) with
   `-DisposableIVRTenant <tenant UUID>`. This adds a tenant-specific
   marker for the route tool. A recording-only upgrade does not install
   the binding guards. Check the ingress listener, voicemail secret
   reference and the active workflow revision before proceeding.
3. For a fresh, idle lab generation, [Set-VoiceRoute.ps1](Set-VoiceRoute.ps1)
   requires the same `-TenantId`, `-QueueId`, `-WorkflowId` and
   `-WorkflowRevision` along with `-EnableIVR -EnableCallback -EnableVoicemail
   -EnableLocalMixedIVR` and either `-EnableMedia` or `-EnableBrowserMedia`.
   This switch path has not been commissioned on the installed cluster.
   Verify each route, abandoned calls, late events, recording consent,
   secure pause audio, authorized playback and revocation on that specific
   generation before relying on it.
4. For rollback in that lab, stop new calls, wait for zero channels and
   use the ordinary route tool's `-Disable` path. Verify no enabled or
   undrained generation remains. Preserve the database, keys, immutable
   publications and receipts. Restore the previous qualified binaries
   and remove the disposable marker only after draining. Keep the additive
   schema. Never force a mixed binding into an older single-purpose mode.
   Requalify the previous route before restoring traffic.

## Recording and review

Only the assigned agent can confirm consent on the current bridge.
Wait for **Secure Pause confirmed** before proceeding. If confirmation
is missing or a transfer is pending, do not share sensitive information.
Withdrawal prevents playback and late uploads cannot restore it.
An Admin selects a reviewer and queue to manage voicemail and recording
access independently. If the reviewer becomes inactive, remove the old
grant before reusing the account. The browser waits for a complete list
before enabling changes. Refresh if access cannot be verified.

See [acceptance evidence](../../build_docs_v2/evidence/core-services-2026-12-25/telephony.md)
for the exact scope and remaining release checks.

## Station registration and browser control

1. Sign in as a full or telephony administrator. In **System Admin →
   Telephony → Stations**, select and pin the tenant. Search for a name,
   email, extension, SIP domain or exact station ID. Filter by registration
   status. Pages contain up to 50 records. **Refresh** retrieves a new
   snapshot. Check the tenant name, login slug and observation time.
2. Read the **assigned user** from the directory. The switch observes an
   extension at its SIP domain. It cannot identify who is using the device.
   A logical station can exist without an extension. An extension can also
   exist without a user. Browser control and queue availability are separate.
3. **Registered** means a fresh switch report includes this address.
   **Unregistered** requires its absence from a complete, current report.
   **Unknown** includes stale or unavailable evidence, ambiguous assignment
   and an unverified change. The display expires evidence locally. Refresh
   to obtain the latest reading.
4. When an address is first linked, reused, renumbered or given new
   credentials, keep the previous endpoint disconnected. The first complete
   report after the edit establishes a cutoff. A later report must show
   the address absent before a subsequent registration can be attributed
   to it. This also applies to addresses present at upgrade. With continuous
   registration the new owner may continue to see **Unknown**.
5. In Agent, expand **Phone control**. Select **Use my phone here** to
   claim control or take it from another tab. **Release phone** frees it.
   The current tab renews every five seconds. A lost tab can hold control
   for up to 45 seconds, including if the page closes during an acquire.
   A replaced tab loses renewal. Sign-out and station removal revoke the
   lease. A browser lease alone grants no permission to dial or register.
6. To recover a stuck lease in System Admin, refresh the station, verify
   the user, choose **Stuck browser** or **Security concern**, select
   **Release lease** and confirm the tenant and station. Refresh after a
   conflict. Resolve active assignments and reconcile outstanding calls
   first. The transaction records the actor, tenant, station and reason.
   It leaves SIP registration, existing calls and the user's account intact.

The local observer issues the fixed read-only command
`api show registrations as json` on authenticated loopback ESL every five
seconds while subscribed to a binding. Only the switch identity can post
to `/internal/voice/v1/registrations`. The service resolves the tenant from
the enabled binding and requires its open observation. Snapshots must
advance, be at most ten seconds old and contain no future capture time.
Evidence expires after 15 seconds or at the earlier contact expiry.
Keep host and database clocks synchronized. A malformed, oversized,
duplicate or unmapped report cannot establish absence. The raw ESL frame
limit is 128 KiB. It can be reached before the 512-entry wire limit.
Evaluate actual switch inventory size and tenant isolation before use.
Raw contacts, tokens, device addresses and switch credentials must stay
out of reports, logs and audit entries.

An extension assigned only to a user may be deleted. The system clears
the optional association and advances the edit revision. If an inbound
route pins the current extension or number, update or remove that route
in Tenant Admin first, including open and closed branches. Refresh the
operator editor after the route change.

## Station lifecycle and dial permission

Use **System Admin → Tenants → Limits → Agent stations** to set the
maximum number of active agent accounts. The default is 10,000 and the
ceiling is 100,000. Zero prevents creation and reactivation. A limit
below the current count is refused, including a reset to a lower default.
An existing larger directory within the ceiling keeps its occupied seats.
The operator's extension and switch dial plan limits are separate.

1. Open **Admin → Team → People** or **Team → Agents**. Creating an
   agent reserves one logical station. Other workspace roles consume none.
   The station ID is independent of the extension, browser tab and SIP
   registration. The People view can look up agents beyond the first page.
2. The settings owner opens **Routing → Dial plans**. Save a named
   list of one to 100 unique patterns. A literal digit matches itself,
   `X` matches one digit and an initial `+` is literal. The entire entry
   must match. The maximum length is 32 including the optional plus.
   Assign a plan directly or to existing permission groups. Set agent
   membership there without granting administrative permissions.
3. Check a saved policy in that editor or use **Check dialing permission**
   in Agent. For example, `2XXX` accepts `2010` and denies `20101` and
   `+12010`. No plan denies every number. Removing a group clears its
   grants and agent roster while preserving direct grants. Save a plan
   without assignments before deleting or renaming it.
4. To retire an agent, the settings owner selects **Remove agent**.
   Resolve outstanding work, open quality follow-ups and uncertain calls.
   Have the operator replace or disable and drain any immutable transfer
   route naming this agent. Retirement ends access, releases the station
   and optional extension assignment, and removes the agent from queues,
   skills and dial grants. Account history and the email reservation stay
   intact. An unstaffed skill keeps its queue requirements.

### Deployment and recovery

For a compatible fresh site, [Start-Platform.ps1](Start-Platform.ps1)
loads [Identity](../../internal/identity/schema.sql), the operator schemas,
Routing and [lifecycle](../../internal/identity/lifecycle.sql) in order.
The tenant manifest requires lifecycle access. Install the matching
Tenant Admin, portal and Platform applications together. The existing
[setup initializer](Initialize-TenantAdmin.ps1) applies
[tenant-admin.sql](tenant-admin.sql), [tenant-dial-cleanup.sql](tenant-dial-cleanup.sql),
[tenant-profile.sql](tenant-profile.sql) and [station-observation.sql](station-observation.sql).
The base installer applies [phone.sql](../../internal/identity/phone.sql)
and [console_stations.sql](../../internal/identity/console_stations.sql)
after Voice. A base site without Tenant Admin has no verified assignment
or switch state and cannot verify manual work for control changes. Deploy
the matching observer before qualifying switch evidence. Apply these before enabling
setup or accepting workspace changes. Inbound sites also require
[tenant-inbound.sql](tenant-inbound.sql). Without these decision inputs
dial checks refuse access. Never apply a base installation over a
commissioned callback deployment.

For an upgrade, stop writers, save the prior versions and a consistent
database backup, review the site-specific migration and rehearse it on
a restored copy. Check station count against active agents, compare IDs
before and after reapplication, test a denied direct request and revoke
a group grant. Keep old setup writers offline because they can discard
unrecognized fields. On failure keep signaling disabled, roll back the
transaction or restore matching schema and applications together. Fence
old offers before retiring users, clear stale sessions, replay retirement
records and reconcile uncertain calls against trusted switch evidence.
Never clear pending intents to force another call.

### Switch release gates

Agent and Admin checks do not initiate calls. The gateway checks the
caller's own session, station, entitlement, plan and exact digits before
building any manual destination. It denies unverified country choices,
routes and transfer legs. This build has no commissioned manual adapter.
Its synthetic adapter is compiled only for the disposable suite.
Outbound policy cannot be enforced by a browser alone. An eventual
registration context must reject direct dialed destinations and REFER.
Do not point a registering phone at the local loopback test profile.

Follow [station recovery](FreeSwitch.md#december-25-launcher-recovery)
and the [voice requirements inventory](../../build_docs_v2/evidence/core-services-2026-12-25/stations.md#voice-coverage).
Require a current directory, short-lived credentials, a single current
phone lease and a verified server-only switch path before enabling
manual delivery. Confirm both media directions, denial of direct SIP
requests, setup-leg identity, revocation, takeover and recovery on the
actual instance. Keep paid registrations disabled.
