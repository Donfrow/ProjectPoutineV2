# Completed chat reviews

This signed-in workflow covers completed chat steps from QM-1, QMG-1 and QMG-10 through QMG-13. It uses the existing tenant gateway and Quality database. The local scope is one primary grade, one independent calibration, one dispute and one coaching plan per completed chat. The Quality role retains tenant-wide access to completed chat transcripts. Queue-specific reviewer grants, recording consent, media access, sampling and reporting projections have separate gates.

The reviewer list prioritizes disputes awaiting that reviewer. The agent list prioritizes open coaching and disputes. Each list shows up to 100 chats. Completed evaluations remain available by interaction ID while the evidence and permissions are current.

## Deployment prerequisites

Use the normal migration transaction as the schema owner. Apply Identity, [tenant configuration](../../internal/identity/consoletenants.sql), Routing and Chat before the [Quality schema](../../internal/quality/schema.sql). Keep the lifecycle migration and the tenant portal in sync with the gateway. A qualified upgrade is required for an installed callback catalog. Never rerun the base development installer over a commissioned callback deployment.

Enable Quality explicitly for the tenant in System Admin. Missing configuration, disabled Quality, archived or suspended tenants and invalid sessions deny access. The chat and scorecard endpoints use this check too. The gateway connects as `v2_quality`, with access to narrowly scoped database functions for identity and completed evidence. A role change or removal cannot strand an open dispute or a coaching plan. Resolve or withdraw the dispute and finish the coaching first. Temporarily disabling Quality preserves the work and its removal protection.

## Using the workspaces

1. As a Quality reviewer, open a completed chat in **Chat reviews**. Select the scorecard version, answer every question and submit. The submission and the answers remain immutable.
2. A different Quality reviewer opens that chat and independently scores the same version. The comparison shows both percentages and the questions where answers differ. A third reviewer cannot read the scores or calibration. The handling agent cannot score their own chat.
3. The primary reviewer shares the evaluation. The handling agent can open it from **My Quality**, which lists their 100 most recent shared chat reviews. They see their evaluated answers and any exchanges. The response omits the transcript, evaluator identities and calibration.
4. A dispute requires a reason. The agent can withdraw it. The primary reviewer can keep the score or accept the dispute with a written explanation. Acceptance ends the workflow and preserves the original grade for audit. An open dispute pauses coaching.
5. The primary reviewer can assign a coaching plan. The agent acknowledges it and finishes with a note. The service enforces the configured open follow-up limit per agent and the smaller of the configured note limit and 1,000 characters.

A refresh or reopening the review retrieves its current revision. The browser rechecks open feedback every ten seconds and clears it on loss of access, sign-out or hiding the tab. Each server call rechecks access in its own transaction. The handling agent, exact chat thread, current completion event and original pinned questions are checked before a transition.

## API and checks

| Signed-in caller | Request |
| --- | --- |
| Quality | `GET` or `POST /api/quality/evidence/{id}/feedback` |
| Agent | `GET /api/agent/quality` |
| Agent | `GET` or `POST /api/agent/quality/{id}` |

Use the returned `actions` and `revision`. A write includes `action` and `expectedRevision`. Calibration needs a Boolean `answers` map. Dispute, uphold, accept, coach and finish require `note`. A matching retry by the original actor returns the current authorized view. Conflicting requests for the same revision return HTTP 409. Refresh after an uncertain result.

Run `node --test --test-isolation=none cmd/platform/quality-feedback.test.mjs` for control and revocation tests. Run `node deploy/local/Test-CallbackNext.cjs --extended` for the disposable PostgreSQL fixture and role checks. The fixture covers independent scoring, revisions, restart, evidence and access revocation, and removal during open work. These checks do not deploy to the installed cluster.

To suspend chat reviews, turn off Quality for the tenant. Keep the history and dependency triggers in place. Older gateways that exposed grades to every reviewer are unsafe during a rollback. Route traffic only to gateways enforcing the same restrictions.
