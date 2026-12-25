# V2 local operator workbench

See [Callback C1](CallbackC1.md) for the installed callback behavior, current image pair and verification commands.

Use the installed service from the repository root with Docker Desktop running. It has its own database, simulator and synthetic accounts. Commands select test identities. Anyone with local Docker access can select any role. Never supply customer data, provider tokens or real phone numbers. Use one operator at a time, finish each pair before starting another and use a fresh ID for each example.

~~~powershell
$w = 'bin/projectpoutine-v2/workbench/current/Workbench.cjs'
node $w status
node $w inventory
$id = [guid]::NewGuid().ToString('N')
~~~

## Schedule and inspect a callback

The callback release runs alongside the original Workbench. Use its own launcher for the scheduling and pickup examples. The original installation retains its database and earlier test records.

~~~powershell
$w = 'bin/projectpoutine-v2/workbench/callbacks/Workbench.cjs'
node $w admin callback book $id 15
node $w admin callback status $id
Start-Sleep -Seconds 18
node $w station callback position $id
node $w admin callback status $id
~~~

Delay is in seconds. Use `admin callback cancel ID` before admission. Reusing the ID with a changed delay fails. The station sees the booking and compares Agent and IVR reads for another parked caller. Insufficient history suppresses the estimate. No audio plays and no call leaves the lab. The automatic test closes and reopens notification hours for the whole fixture. Check for one completed alert after the worker runs. A crash after recording the firing decision can suppress execution.

## Pick up and finish the callback

Use the same booking ID after admission. The router offers the oldest eligible call to the synthetic station. Finish earlier bookings first. An offer expires after 30 seconds. Run `next` again for a fresh offer. Each action takes the revision from the previous response.

~~~powershell
$offer = node $w station callback next $id | ConvertFrom-Json
$picked = node $w station callback pickup $id $offer.revision | ConvertFrom-Json
$active = node $w station callback answer $id $picked.revision | ConvertFrom-Json
$wrap = node $w station callback end $id $active.revision | ConvertFrom-Json
node $w station callback complete $id $wrap.revision
node $w admin callback status $id
~~~

For failure drills, substitute one of these commands for `answer` on a fresh pickup.

* `noanswer` spends a customer attempt. The third failure exhausts the callback. Earlier failures resume after five seconds.
* `fault` spends a separate platform retry. Three retries are available with a three-second delay each.
* `unknown` holds the station across replacement. Only `connected` or `unanswered` can reconcile that revision. Use `connected` to proceed to End or `unanswered` to record a customer failure.

At wrap-up use `later` instead of `complete` to reschedule while another customer attempt remains. After a delay, inspect `delivery` in Admin status for the original enqueue timestamp, counters and current revision. Use `next` again once the state returns to `callback_waiting`. The station simulates all media outcomes in its own database. No physical station, recipient or external provider participates.

## Handle a message and recover a reply

~~~powershell
$w = 'bin/projectpoutine-v2/workbench/current/Workbench.cjs'
$id = [guid]::NewGuid().ToString('N')
node $w submit $id
$task = (node $w accept | ConvertFrom-Json).tasks[0]
node $w admin digital delivered $id
node $w mail $id
node $w replace
node $w admin digital receipt $id
node $w reconcile $id
node $w effects
node $w mailadmin digital rollover
~~~

The two Custom API accounts get distinct tasks. The mailbox uses a separate reusable thread. A lost SMTP acknowledgement leaves its reply unknown until reconciliation. Rollover checks epoch 12, cursor 3, one routed message and quarantine of a forged reply. The simulator remains running during tenant replacement.

## Work on the first task and complete both

~~~powershell
node $w agent tools save $task 0 Case124
node $w agent tools lookup $task
node $w agent tools press $task notify
node $w agent tools read $task
node $w admin tools grant $task
node $w agent tools clear $task 1
node $w reporting tools history $task
node $w admin tools revoke $task
node $w finish
node $w admin tools finalize $task
~~~

Read shows the reference and reminder deadline. Pressing again with the same key reuses the result. Finalization runs the near-end and wrap jobs in order. Digital tasks exclude surveys. This path does not exercise an eligible voice survey.

## Exercise WhatsApp delivery and STOP

~~~powershell
$id = [guid]::NewGuid().ToString('N')
node $w admin whatsapp intake $id
node $w agent whatsapp reply $id
node $w admin whatsapp stop $id
node $w agent whatsapp finish $id
~~~

## Compare two reviews and settle an appeal

Use `node deploy/local/Install-Workbench.cjs --test quality` for a disposable
run with the updated launcher and synthetic accounts. The following example
requires a workbench provisioned from this version. Earlier installations lack
the second reviewer. The example replaces the tenant process, so run it while
the workbench is idle.

~~~powershell
$w = 'bin/projectpoutine-v2/workbench/current/Workbench.cjs'
$id = [guid]::NewGuid().ToString('N')
node $w admin quality create $id
node $w admin quality grant $id
node $w admin quality grant-peer $id
node $w admin quality grant-calibration $id
node $w quality quality listen $id
node $w peer quality listen $id
node $w quality quality publish $id 0
node $w quality quality start $id 1
node $w peer quality start $id 1
node $w quality quality submit $id 1 yes
node $w peer quality submit $id 1 no
node $w replace
node $w quality quality calibrate $id 1
node $w admin quality revoke-calibration $id
node $w admin quality revoke-peer $id
node $w quality quality share $id 2
node $w agent quality dispute $id 3 review_tone
node $w quality quality uphold $id 4 verified
node $w quality quality coach $id 5 verify_greeting
node $w agent quality acknowledge $id 6
node $w quality quality follow-up $id 7 completed
node $w agent quality view $id
node $w admin quality revoke $id
node $w admin quality withdraw-consent $id
node $w admin quality purge $id
node $w admin quality audit $id
~~~

The first word selects the account and the second selects the module.
`quality` and `peer` sign in separately as Quality reviewers. Listen checks
access to 8,000 synthetic samples and returns the count. Both reviewers start
on the same form version. The peer can score only their own review.

Calibration requires a separate grant, current recording access and at least
two independent submissions on the same segment and form version. Open or
accepted disputes exclude a submission. The example returns two submissions
with scores ranging from 0 to 100 and a disagreement on `tone`. The Agent sees
only the shared primary review. Revoking the primary grant also removes
calibration access. Withdrawing consent or purging audio blocks listening and
calibration. Purging permanently removes the samples but preserves feedback
and audit history.

Coaching requires a shared submission with no unresolved or accepted dispute.
The original agent acknowledges the plan before the evaluator can follow up.
The score remains unchanged. If login throttling occurs, wait one minute
before retrying.

## Release and recovery

On a fresh host with the project Go caches and pinned PostgreSQL image, run `node deploy/local/Install-Workbench.cjs`. The installer tests a disposable candidate, checks the same binary on persistent storage and promotes the launcher only after the installed suite passes. It refuses to overwrite current. Use `--test` for a disposable build alone. Run `node deploy/local/Test-Workbench.cjs` against an idle installation. It creates retained synthetic data, replaces the tenant process and changes fixture hours. [Qualification record](../../build_docs_v2/evidence/closure-3.36-3.58/qualification.json).

Use `node $w stop` to withdraw the tenant process and `node $w start` to resume it. Keep the simulator, selected manifest, container and both volumes together. Do not prune or restart the container. A failed persistent verification leaves the stopped container and pending records for investigation. This release does not recover a lost simulator or host. The earlier connector lab and Kubernetes services remain independently installed.


## Acceptance by capability

The [qualification record](../../build_docs_v2/evidence/closure-3.36-3.58/qualification.json) covers candidate, installed and independent runs of release 9e629fc90481. The workbench uses [tagged handlers](../../cmd/platform/bench_linux.go) and the [installed workflow suite](Test-Workbench.cjs). The [existing platform record](../../build_docs_v2/evidence/state-3.74-3.93/qualification.json) and [signed-in checks](DeploymentAcceptance.md) cover capabilities already deployed there. The new workbench does not add routes to that tenant.

| IDs | User outcome and verification |
| --- | --- |
| 3.36-3.38 | Admin schedules or cancels, a station compares Agent and IVR reads and the alert worker honors closed hours. Independent QA saw both reads at position 3, unavailable wait and one completed alert across replacement. Scope ends at admission, queue reads and local notification. |
| 3.39, 3.43 | Quality reads synthetic evidence under a current grant and resolves an Agent appeal against the original form. Revocation, withdrawn consent, stale revisions and purge were exercised. |
| 3.44-3.45 | The installed Reporting user downloaded a single-use CSV and Agent handled a signed SMS thread with STOP. The installed joint recovery package separately exercised DST, transfer counts and SMS recovery in disposable databases. |
| 3.46-3.49 | Mailbox rollover retained one route. The second QA run raised cumulative SMTP sends from one to two, despite lost acknowledgement. WhatsApp ran through delivery and STOP. Custom API admitted 64 events in a test burst and refused overflow with HTTP 429. |
| 3.50, 3.52, 3.54 | Existing local System and tenant APIs provide workspace removal, suspension, typed rows, scoped grants and contact lookup. Extended database tests covered revoked access, contact edits, stale revisions and case-insensitive book names. Only selected lifecycle references and fixed table schemas are covered. |
| 3.51 | Supporting verification only. Six keyboard journeys at 390 CSS pixels passed in the harness. Offline restore took 2,075 ms with effects disabled, removed access preserved and stale offer rejected. The separate recovery exercise took 3,511 ms and recovered one of two acknowledged sentinels under deliberate loss. |
| 3.53, 3.55, 3.57 | Agent performed a pinned lookup, saved and cleared a reference, and pressed a reminder action. QA confirmed one POST, zero on replay, two history rows, and denial after revocation. |
| 3.58 | Partial. Ordered digital finalization and replay passed with survey exclusion. An eligible live caller, survey execution, timeout and release still need installed media verification. |

### Native follow-up

The [FreeSWITCH recovery and native suite](FreeSwitch.md) supersede the earlier missing launcher finding. All five launchers are restored. Native recording, voicemail, intervention and survey behavior passed on an isolated switch. Protected digit collection still requires the approved Lua runtime.

Direct Chrome trust and browser-native cookie transport remain unverified. The earlier [certificate failure](DeploymentRecheck.md) and [human checks](../../build_docs_v2/HUMAN_REQUIRED_TESTS.md) remain open. The Go run had 727 passes, 47 skips and no failures. Separate fixture suites overlap with those tests. Skips do not count as passes.
