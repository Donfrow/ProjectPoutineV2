# Commissioned FreeSWITCH upgrade U1

See [Callback C1](CallbackC1.md) for the installed callback behavior, current image pair and verification commands.

December 23, 2026. Use the dedicated local V2 cluster only. The active Deployment is voice-switch, UID 4a0a8333-d8c8-4ca5-8475-36fb6679e559. The change is a maintenance-window release on one node. Recreate interrupts service. Never add replicas sharing the observer journal or station credentials.

The controller still owns 27 containers and six init containers. The switch and observer use the same offline derivative a7ea3443714c of commissioned image 3c2bade5cdc7. Its only new files are the current voicewatch binary and the PCMU survey prompt. The new immutable voice-u1-a7ea3443714c ConfigMap preserves the commissioned SIP guard and adds a private survey context. The other 31 image references, security contexts, probes, secrets, claims, network policy and loopback bindings remain in place. No Service exposes the switch.

## Check before operating

Run from the repository root. Each command exits nonzero on drift. The release checks assume a drained system. Keep the original receipt directory and both image digests in the dedicated node store.

~~~powershell
node bin/projectpoutine-v2/Check-StateRelease.cjs
node deploy/local/Release-VoiceU1.cjs verify
node deploy/local/Check-VoiceU1Trust.cjs
~~~

The first of five launcher certificates expires December 28, 2026 at 21:02:03 UTC. Issue and commission new scoped identities before use beyond expiry. All five launchers remain dormant. Retired stations and superseded single-image scripts cannot authorize calls on this pod. Never substitute fresh UIDs in historical receipts. The new receipt is bin/projectpoutine-v2/voice-u1/accepted.json. Protect this directory and the pre-change template with the same access controls as the local kubeconfig.

## Change and recovery

The reviewed first upgrade used Build-VoiceU1.cjs, then Release-VoiceU1.cjs canary, then upgrade. Canary is specific to the original predecessor. It isolates both switch and observer with temporary authentication, memory-backed observations, loopback SIP and deny-all policy. A dry run compares the exact target template. A guarded JSON patch tests Deployment UID, resource version, both old images and config reference before replacing those three fields. The gate requires idle applications and delivery, no active station arms or plans, no channels and an empty capture directory.

* For an accepted U1 deployment requiring reversal, drain all activity and run **node deploy/local/Release-VoiceU1.cjs rollback**. This replaces the pod and checks the original image and XML against the same SIP tests. Verify again. Use **upgrade** to return from an accepted rollback.
* For interruption after the first forward patch and before publishing the receipt, inspect the Deployment generation, pod and pre-change evidence. Use **recover** only for an unaccepted U1 target while still drained. It restores the prior template using the immutable predecessor hash. Do not clear an unknown journal or retry a pending dial.
* If verification fails, leave routes disabled. Preserve the switch journal and all actor volumes. Inspect rollout events, image availability and certificate validity. Never run the bootstrap installer to recover commissioned stations.
* For an isolated switch restart exercise use **node deploy/local/Release-VoiceU1.cjs drill**. Run it separately from inventory checks because it creates a short-lived pod. The observer must detect disconnect, lose readiness, authenticate again and retain observations. The drill repeats the capacity test before cleanup.

## Capacity and release limits

The configured limit is eight sessions and three starts per second. Sofia counts the incoming session before its final admission check. Seven simultaneous inbound echo calls exchanged distinct PCMU media. The eighth received SIP 503. All seven BYEs were acknowledged and a new call succeeded. Direct 9358 returned 404. Bridged calls use multiple legs. Do not size agent capacity from this echo test.

The release has no provider traffic. The tenant-to-switch workflows still require separate commissioning and tests. Protected DTMF remains in its isolated Lua lab. A hosted production release needs separate failure domains, switch ownership and routing failover, recovery objectives, tested call load, a credential rotation plan and operational alerting. A single-node restart exercise cannot establish high availability.
