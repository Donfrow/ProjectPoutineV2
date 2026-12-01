# Reporting Workspace

This README records V1 behavior. For current V2 availability and the intended workspace layout, see the [V2 handoff](../V2_HANDOFF.md#implemented-and-verified) and [workspace plan](../V2_IMPLEMENTATION_PLAN.md#workspace-experience).

On local Docker Desktop, open `http://<tenant>.reporting.localhost/` or use the Reporting link at `http://<tenant>.localhost/`. The hostname resolves the tenant and the Portal tile hands over a one-role token; a direct visit offers sign-in. The NodePort `http://localhost:30886/` still offers manual tenant sign-in. The 2026-11-19 local deployment and route checks are recorded in [`DEPLOY_WORKSPACE_URLS_2026-11-19.md`](../DEPLOY_WORKSPACE_URLS_2026-11-19.md).

React/TypeScript workspace for queue statistics, agent statistics, interaction history and All Interactions. It calls the existing API Gateway/Historical Reporting surfaces; verified tenant identity and authorization are enforced by the owning backends. See [the flow map](../ARCHITECTURE_FLOW.md).

**2026-11-19 local update:** Interactions now exposes the existing disposition ID filter, suggests queue IDs from the queue catalog, and clears all filters together. An older in-flight page response cannot replace results from newer filters. The local fresh image is Ready with a matching digest; the served bundle contains the new controls. Signed-in browser and reporting-data checks remain open. This remains a queue-task list; use All Interactions for the wider interaction record and reported-variable filters. [Evidence](../DEPLOY_UI_2026-11-19.md).

**2026-11-19 follow-up:** The default Queue Stats page and Agent Stats now show labeled filter panels and Reset filters, and their requests ignore stale responses. The header identifies Historical reporting. Both nginx variants send `Cache-Control: no-cache, must-revalidate` for the SPA HTML entry point, so browsers discover the latest hashed bundle. The final local rollout and host route checks are in the same [evidence](../DEPLOY_UI_2026-11-19.md).

**2026-11-19 company-name correction:** The header resolves the current signed-in tenant's name with the existing registry read (`GET /v1/tenants/{id}`), aborts the lookup when the shell closes or the tenant changes, and shows **Company** while unavailable rather than printing the tenant UUID. Built and deployed locally with a matching image digest; the host serves the new bundle. [Evidence](../DEPLOY_UI_2026-11-19.md).

**2026-10-29 local rollout:** pending Custom Information display/request fixes are deployed to Docker Desktop. The fresh nginx image is Ready with matching built/runtime identity; the page and referenced bundle return HTTP 200 at `http://localhost:30886/`. [Deployment evidence](../DEPLOY_EXPANDED_REVIEW_2026-10-29.md). This is static bundle/health verification, not a browser-action or reporting-data correctness test.

Build and check from this directory: `npm ci`, `npm run build`, `npm run lint`. Deploy locally from the repository root with `./scripts/update-local.ps1 -Name reporting-workspace`. Use `Dockerfile.local-dev` for local nginx configuration; the deploy script selects it. Existing credentials/tenant configuration are not embedded in this documentation.
