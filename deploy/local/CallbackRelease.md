# Callbacks on local V2

Use [C1](CallbackC1.md) for the current installed callback checks and booking controls. The image references below describe earlier releases.

The [December 23 tenant upgrade](VoiceControls.md) supersedes the image check below. It preserves the callback configuration and the original switch installation.

The December 22, 2026 release updates the tenant service on k3d-projectpoutine-v2-dev. The System image, tenant claim, connector configuration and five dormant station launchers are unchanged. The separate [callback Workbench](Workbench.md#schedule-and-inspect-a-callback) runs with synthetic accounts, no network and no real numbers.

## Operator guide

1. Open **Callbacks** in Admin. Create reasons and ordered lists, assign them to a queue, and save. The first occurrence of a reason wins. Refresh after a conflicting edit. A queue must permit each optional choice and the agent must have the matching permission.
2. For an alert, publish a digital callback alert workflow with a schedule ID. Select a callback-enabled voice binding, trigger, threshold, workflow revision and opening window. The editor shows incomplete runs. The background worker checks eligible tenants, admits due bookings, and runs the pinned workflow in its sandbox. New conversions enroll when a rule is enabled. Older calls are not enrolled retroactively.
3. At verified physical wrap-up the Agent can choose Call Later while an attempt remains. A configured list requires one selection or authorized free text. Without a list, the Agent can choose a standard reason. A blank note preserves the earlier note for the next assigned agent. Supervisors can read deferred callbacks in their queues. Admin history masks free-text reasons and indicates whether a note was supplied.
4. For local pickup, retries and completion, follow the Workbench example. The simulator uses seconds for its test delays. Its journal cannot authorize a physical call.

## Verification

Run from the repository root with Docker Desktop running. The first three checks read installed state. The last command creates synthetic callbacks and replaces the callback Workbench process. Run it with no other operator using that simulator.

~~~powershell
node bin/projectpoutine-v2/Check-StateRelease.cjs
node deploy/local/Release-Callbacks.cjs verify
node bin/projectpoutine-v2/workbench/callbacks/Workbench.cjs status
node deploy/local/Test-Workbench.cjs --callbacks
~~~

The approved proposal scored 84/100 in iteration 1. Security earned 22/25, scalability 15/20, architecture 22/25, experience 12/15 and functionality 13/15. It retained the existing physical and replay checks. The costs were separate migrations and separate tenant and simulator qualification.

* Tenant image `34bc5a6c21346abcf227e5adfbf1736c846b3070d7d09503d094664edfa0a73d` passed the isolated startup check alongside the previous image. The deployment guard verified the user-encrypted database backup, repeated the migration inside a rolled-back transaction and checked the installed image after switching. Keep the private release files under `bin/projectpoutine-v2/release-callbacks`. The rollout command is single-use. The image rollback guard preserves additive data. The separate delay rollback script restores only the earlier deferral function and removes its policy access.
* `node deploy/local/Accept-Platform.cjs --callbacks` tested authenticated policy writes, stale edits, private reads, denied roles, UTC booking preview, alert validation, queue position, ordinary routing and six narrow-screen login journeys. The harness trusts the service certificate through a Kubernetes forward. The synthetic tenant was suspended and sessions purged.
* `Test-CallbackNext.cjs` passed nine PostgreSQL and HTTP cases including the installed worker loop under routing credentials in isolation. `Test-CallbackPolicySQL.cjs` used a schema clone for a 13-minute deferral, exact replay, rollback and Supervisor authorization. Three Chrome suites used simulated responses for the new controls and position and workflow checks.
* Workbench release `a8284524af0d` passed both disposable and installed trials. A platform failure preserved the customer budget. The same task resumed after a missed call, held an unknown outcome through restart, reconciled and completed at revision 15. A second task reached exhaustion at revision 14 after Call Later and two missed calls. Both the old Workbench and its storage remain available.

## Release limits

The installed switch is healthy with voice and media disabled. There are no configured providers. The tenant cannot make customer calls or send external alerts in this configuration. Requalify the physical station pair, trust generation and voice binding before enabling traffic. Verify actual caller audio, booking, pickup, retry and wrap-up on that pair. Active-call deferral remains unavailable until paired End proof. This release does not establish carrier delivery, spoken IVR position, sustained load or hosted failover. A crash between a committed alert decision and execution leaves an incomplete run. The worker avoids replaying it automatically.
