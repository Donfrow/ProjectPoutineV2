# Tenant IVR and inbound calls in the local lab

In Tenant Admin, create a queue, then open Workflows and create a standard voice workflow. Select the queue, choose a direct route or keypad menu, and try each branch. The optional sound is a fixed tone. The local path test uses no call or recorded prompt. Save the draft and publish the voice revision. Select the revision in Inbound routing and save. Configure Hours & holidays, then check the preview at representative times. The operator details show the DID resource ID and setup revision.

## Operator activation

The local observer authenticates one generation. It cannot establish which carrier number a caller dialed. Only use a dedicated lab inlet. Never share it among tenants or numbers. At most one queue and one pinned standard voice workflow for that queue are supported. Leave an open or closed destination empty to deny that branch. Skills, extensions, SMS, callbacks and transfers are outside this activation path.

For a compatible base installation the existing Start-Platform.ps1 accepts -EnableTenantInbound along with its normal connector settings. This rebuilds the platform and installs the optional migration. Do not run the base installer against a callback deferral upgrade. For an upgraded installation, include internal/voice and internal/inbound in the next qualified platform build. Complete the [station and tenant setup migrations](TelephonyRouting.md#deployment-and-recovery) before tenant-inbound.sql under v2_bootstrap. Include the projectpoutine.tenant-inbound v1 pod template annotation with that build. Never mark an old image compatible. Keep the callback route and its deployment untouched pending a coordinated change window.

After rollout, verify the previous generation is disabled and fully drained. Obtain tenant and queue IDs from the authorized operator inventory. Match the selected DID, queue, workflow ID, published revision and setup revision. A sample PowerShell invocation using the operator's actual values follows.

```powershell
.\deploy\local\Set-VoiceRoute.ps1 -TenantId $tenantId -QueueId $queueId `
    -TenantDIDId $didResourceId -TenantSetupRevision $setupRevision `
    -WorkflowId $workflowId -WorkflowRevision $publication -EnableIVR -EnableBrowserMedia
```

For a queue-only route omit the workflow arguments and -EnableIVR. The operator transaction rejects stale settings and incompatible destinations. Check the new generation, place a lab call and verify queue admission or the voice run in Workflows. Test both open and closed branches before relying on a route.

## Changes and recovery

With TA v2 installed, use the **Activation revision** in operator details for `-TenantSetupRevision`. Permission group changes advance only the edit revision on an existing setup. Before TA v2, group edits also advance the activation revision. Changes to routes, hours, extension assignments or skills still advance the activation revision. A changed DID or active workflow revision also invalidates the pin. New calls then fail admission until the operator disables and drains the old generation and activates the replacement. Existing calls retain their initial decision. A denial closes the platform call without enqueueing. The switch's existing timeout handles the parked leg.

Before rollback, run Set-VoiceRoute.ps1 -Disable for the managed lab generation and verify it has drained completely. Older workers cannot interpret existing managed decisions. Keep the additive schema during rollback.

For integration tests use a disposable schema-initialized PostgreSQL database with tenant-inbound.sql installed and no enabled route. Point V2_INBOUND_TEST_DSN and V2_VOICE_TEST_DSN at that isolated database and run go test -count=1 ./internal/voice. Fixtures roll back their changes.

