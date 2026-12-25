# Core service implementation and verification

C5 v1, iteration 1, December 25, 2026. Approved for staged local implementation at 80/100. Security 21/25 for scoped, revocable access. Scalability 14/20 for bounded polling and single-slot capacity. Architecture 21/25 for durable replay and immutable input versions with shared PostgreSQL. Experience 12/15 for reconnect and review workflows. Functionality 12/15 for synthetic delivery and local recovery coverage. These scores assess the proposal. Each service needs separate verification.

| Owner | Intended result and acceptance check |
| --- | --- |
| API Gateway | Short-lived, single-use access to updates. Race redemption across instances and reject a replaced session. |
| Agent and Presence | Resynchronize authorized Agent and Supervisor snapshots after interruptions. Drop stale replies and deny revoked access. |
| Tenant and Identity | Version campaign destinations, enforce permissions, tags, limits and dependencies. Race edits and safe removals. |
| Task Initiator | Pin the selected campaign revision to a durable receipt. Replaying the same source must preserve its destination. |
| Task Router | Use consistent skill eligibility, priority, aging and capacity for automatic assignment, manual selection and position. Exercise overflow. |
| Digital Channels | Preserve account boundaries, inbound deduplication and reconciliation of uncertain sends across replacement. |
| Workflow and IVR | Resolve versioned schedules and prompt references, resume without replaying completed effects. |
| Voice and SIP | Reconcile interrupted local control, preserve evidence and reject stale or unauthorized actions. |
| Historical Reporting | Derive time-zone-aware rollups from deduplicated facts. Repeat queries across replay and daylight-saving boundaries. |
| Quality Management | Preserve evaluations through disputes, coaching and calibration. Recheck evidence access and role on every action. |
| Operator Backend | Check system privileges, dependency status and audit before allowing recovery. Race replay and provisioning. |

The [private service guide](../deploy/local/core-services.md) covers the first ten profiles. Tests here must distinguish embedded handling, private processes and installed behavior. A bounded refresh cannot qualify WebSockets. Multi-slot routing, production scale, external delivery, carrier registration and disaster recovery require separate evidence. Keep synthetic endpoints isolated.
