# Local callback qualification 3.35

Run from the V2 checkout on the lab workstation. Use the preserved V2 Go and browser module caches, local image imports, Chrome and the dedicated kubeconfig in `bin/projectpoutine-v2`. Keep the signed-in workspaces idle. The tests use synthetic calls only.

```powershell
node deploy/local/Callback335.test.cjs
node deploy/local/Test-Callback335.cjs
```

The first command checks the archived browser, media, no-answer and reporting records and exercises missing-evidence failures. The second runs the live local cases serially. To repeat individual cases, append one or more names, for example `node deploy/local/Test-Callback335.cjs history transfer`. Each run creates a unique directory under `bin/projectpoutine-v2` with the initial inventory, case logs and post-case snapshots. Logs may include synthetic identities. Keep raw output local.

| Case | Required observation |
| --- | --- |
| history | Both installed reader roles, four callback cohorts, completion window, foreign scope, expiry and revocation. The transaction must end in ROLLBACK. |
| worker | Disposable PostgreSQL and Redis. Cancel before due, kill the first worker before due and the second after commit. The third preserves the original resume timestamp and queue rank. A deliberately locked earlier tenant produces one expected failed scan item. |
| transfer | Cold transfer with an unread reply, reciprocal media over the original caller socket, then two 7003 calls with opposing BYE directions. Use the disposable switch because the installed observer retains its ingress configuration. |
| inbound | 7001 echo and two real 7002 dialogs on the installed private switch. The observer retains the two closed synthetic records. |
| voicemail | Disposable full recording and early caller hangup. |
| ivr | Timed treatment and Menu before scheduled close, then a second caller after close. |
| cancel, loss | Signed-in Chrome ringing cancellation, replay and reoffer. Missing terminal proof keeps the assignment held. |

The runner requires the exact sealed 3.33 voice pod and checks all 27 container identities, the mounted SIP config and the disabled admission path. A replacement pod needs fresh qualification of its layout and pins. Leave installed bindings closed. The suite compares V1 container identities and state, V2 resource identities, pod restarts, images, role seals, outbox delivery, observer health and pending work. Investigate any mismatch before retrying.

The successful installed callback and the digital browser regressions are historical evidence. The command does not place another installed outbound call or seed new Chat and SMS tenants. See the [implementation plan](../../build_docs_v2/V2_IMPLEMENTATION_PLAN.md) for the evidence boundary.
