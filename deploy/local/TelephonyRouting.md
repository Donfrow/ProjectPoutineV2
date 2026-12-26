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
node deploy/local/Test-CallbackNext.cjs --telephony
node deploy/local/Test-CallbackNext.cjs --extended
```

The telephony run creates a disposable network-disabled PostgreSQL
container. It builds Linux test executables with the shipping handlers,
publishes the Admin template, applies the route SQL and starts private
HTTP on loopback with temporary client and server certificates. The
synthetic peer reports station and recording events. Check for
`enqueued`, `callback_queued without station delivery` and
`voicemail_ready`, all 22 tests passing, no skips and container removal.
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
