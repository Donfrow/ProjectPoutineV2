# Callback C1 on local V2

See [C2 through C6](CallbackC2-C6.md) for subsequent qualification and [C7](CallbackC7.md) for current System generation 59 compatibility.

December 23, 2026. [Redacted verification](../../build_docs_v2/evidence/callback-c1/verified.json) covers the dedicated k3d-projectpoutine-v2-dev installation. The route returns to disabled after testing. No provider, trunk or station is activated by the release.

## Operator workflow

1. In Admin, publish a booked voice workflow with a future UTC time and a callback queue. A published workflow requires an enabled voice binding for that exact tenant, queue and revision. The test harness creates its own temporary one.
2. Under Callbacks choose **Booking queue**. Inspect scheduled, cancelled and admitted requests. Confirm cancellation before admission. A changed time or admitted request requires refreshing the list. Repeating the same cancellation is safe. A cancelled request remains in history and cannot route.
3. A waiting, parked caller can hear their queue position once. Estimated wait depends on live samples. The observer skips unavailable estimates. It checks the caller leg before playing temporary PCMU audio.
4. Publish a digital callback alert, then enable its rule before conversion. The worker commits each new alert, local sandbox result and variable updates together. Existing incomplete records require review. The sandbox sends no SMS or email.
5. Follow [callback policy and wrap-up](CallbackRelease.md) for reason lists and Call Later. The [Workbench](Workbench.md) exercises synthetic delivery separately.

## Verify or recover

From the repository root on the dedicated Windows host, use Docker Desktop and the existing V2 credentials.

~~~powershell
node deploy/local/Release-CallbackC1.cjs verify
node deploy/local/Test-CallbackNext.cjs
~~~

The first command checks the installed pair, state, trust and journal. The second uses an isolated PostgreSQL fixture. For an idle maintenance window only, run the following acceptance command. It replaces the single switch pod twice, so allow several minutes and stop other voice or deployment activity.

~~~powershell
node deploy/local/Accept-Platform.cjs --callback-c1
~~~

The trial signs into five tenant workspaces, exercises the System API, places two private IVR calls with keypad input and checks a third caller's audio over RTP. It tests booking actions through authenticated HTTP. One booking cancels and the other becomes eligible. It checks one local alert. Reservations are disabled throughout. A successful trial disables and drains the generation and restores the previous template. The lifecycle service refuses suspension with open work. The harness disables the five generated identities, purges sessions and removes temporary alert watches. The tenant stays active with retained synthetic records. The journal's disabled state refers to accounts. Inspect its disposition field.

If interrupted, identify the exact binding from the trial log and matching trial receipt in bin/projectpoutine-v2/callback-c1. Run the following steps separately, checking each exit code. Stop on a scope mismatch. Never edit a receipt to force a match.

~~~powershell
node deploy/local/CallbackC1Trial.cjs '<binding-uuid>'
node -e "require('./deploy/local/CallbackC1Trial.cjs').seal('<binding-uuid>')"
node deploy/local/Release-CallbackC1.cjs verify
~~~

The second command requires the current acceptance journal and an already drained QA binding. Retain evidence of any failed or incomplete run. Verify the synthetic account and booking counts before another trial.

## Release boundary

The voice build uses node deploy/local/Build-VoiceU1.cjs --callback-c1 and the platform uses Release-State.cjs build helpers. The paired release script pins exact image digests and prior templates. Its stage and deploy commands are for initial commissioning only. Keep the private stage, prior and accepted receipts on the commissioning host. For rollback with the installation idle, run node deploy/local/Release-CallbackC1.cjs rollback and then verify. This restores the U1 and prior tenant images. It leaves database history intact. New builds need fresh validation and pins.

| Proposal, iteration 1 | Security | Scale | Architecture | Experience | Functionality | Total |
|---|---:|---:|---:|---:|---:|---:|
| C1 v1 | 22 | 16 | 21 | 12 | 13 | 84 |
| C1a v1 | 23 | 15 | 22 | 12 | 13 | 85 |

Both proposals passed. The design reuses authenticated private media and bounded queue lookups, limits booking actions to Admin and isolates each alert transaction. Costs include a maintenance interruption, retained synthetic work and separate media and station tests.

## Remaining full delivery gate

The isolated U1 switch exercised reciprocal pickup, end, no answer and receipt spooling. The installed C1 tests stop at admission. The five historical launchers are dormant. Their first certificate expiry is December 28, 2026 at 21:02:03 UTC. Provision a fresh station identity, tenant enrollment profile and browser binding with matching promotion paths and current split-image topology. Verify the live image and identity pins before enabling reservations. Keep retired enrollments closed.

With the new station, verify signed-in Agent acceptance, customer pickup and two-way audio, end and disposition, Call Later and redelivery, no answer and exhaustion, Supervisor visibility and reporting totals. Confirm zero orphan legs, duplicate attempts or reservations after recovery. Validate the cancelled request against tenant suspension after all eligible work finishes. External dialing needs separate provider commissioning and [production infrastructure](../../build_docs_v2/AI_PRODUCTION_DEPLOYMENT.md).
