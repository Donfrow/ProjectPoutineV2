# Optional switch verification

Use the same application images across environments. Choose the optional components separately. The commands below run from the repository root. This tool handles the verification add-on only.

| Selection | Command | Result |
| --- | --- | --- |
| Production (default) | Omit the add-on or run `node deploy/local/verification/profile.cjs production` | No Docker or database operations. Existing resources are left alone. |
| Development | `node deploy/local/verification/profile.cjs development` | Validate first, then install or reconcile the two workers in the local Docker k3d cluster. |
| Validation | `node deploy/local/verification/profile.cjs validation` | Run synthetic XML and dial-pattern checks in one disposable container with networking disabled. Remove the container and temporary image tag. No cluster or tenant access. |
| Retire development workers | `node deploy/local/verification/profile.cjs remove` | Refuse outstanding jobs. Remove the two deployments, socket claim and verifier policies. Retain the Secret, role, grants and inactive heartbeat for reinstall. |

A fresh production install needs none of these resources. Never promote a development database, namespace, Secret, socket volume or lab certificate bundle to production. The production selection does not convert an existing lab into a production site. Follow the [production guide](../../../build_docs_v2/AI_PRODUCTION_DEPLOYMENT.md) and its release gates.

## Requirements and safety

- Local development uses Docker Desktop Linux amd64, the desktop-linux context and the single-node k3d-projectpoutine-v2-dev cluster. The installer uses Node.js, kubectl and the private bin/projectpoutine-v2/kubeconfig.yaml during setup. No host process polls the queue. Use the current System Admin binary and [console schema](../SystemAdminConsole.md#local-operation) first.
- Preload node:24.24.0-alpine and postgres:16-alpine from the approved image inventory. The reviewed offline voice image must be tagged projectpoutine-v2/voice:ppv2-333-reviewed-base and match the ID in [profile.cjs](profile.cjs). Obtain the reviewed archive from the lab image inventory and use docker load. If missing, leave this optional profile off until the image is qualified. Never substitute a live switch snapshot. Validation needs only the Node and voice images.
- Require enforced network policies, local-path storage and PostgreSQL TLS. Keep the [provider restrictions](../../../build_docs_v2/DOCKER_SETUP_GUIDE.md#mandatory-voice-provider-restriction) in force. The engine has no network grants, credentials, Docker socket or Kubernetes token. A fresh FreeSWITCH process uses loopback stubs and temporary memory storage per request. The queue worker uses DNS and PostgreSQL only. A Unix socket on the shared volume carries job data. Only validation includes the synthetic dial-pattern vectors.
- Before upgrading from the legacy task, drain outstanding requests. Once both deployments are ready and the heartbeat is current, disable the matching Windows task **ProjectPoutine V2 Isolated Switch Verification**. Never create it on a new installation. Restoring an old task requires matching old code. The current script has no host watch mode.

## Acceptance

Run `node --test deploy/local/verification/profile.test.cjs` and `go test ./cmd/platform`. Check the rendered roles and policies with [resources.cjs](resources.cjs). Verify both deployments are Ready. Use a local controlled TCP target such as the PostgreSQL pod on port 5432 to confirm the worker can connect and the engine cannot. Stop if the engine connects. Never probe an external service.

Use **Test configuration** only with a disposable tenant. Expect a verified revision and no changes to the commissioned switch. Refresh after removing the add-on. A missing heartbeat table or heartbeat older than 90 seconds hides the action and causes direct queue submissions to return HTTP 503. An already queued request can resume when the worker returns. Do not remove while operators are submitting requests. Preserve rollback material and keep Secrets out of logs and source control.
