# Tenant Admin local deployment, 2026-12-24

Source `ce0807b2bf27c4fcbd773bd062150943c0024cd4` covers PERM-4, REF-1 and REF-5 for tenant setup. Target was the local Docker Desktop V2 gateway and the `projectpoutine-v2` namespace in `k3d-projectpoutine-v2-dev`.

| Component | Installed identity |
| --- | --- |
| Tenant setup, generation 4 | `docker.io/projectpoutine-v2/tenantadmin@sha256:d939774a284def83d0c32923a326435c2a0c8f4a528d47510ce964e5009a9f11` |
| Gateway with embedded portal | Local image ID `sha256:c585f6db8b41283fb844092117c6f7b7324641546c79976383b1157ef328302a` |

The prior setup Deployment matched the recorded generation 3 specification. No setup queries were active and no voice bindings were enabled. The server dry run accepted the image and Recreate strategy. Kubernetes replaced the old replica before starting the new one. The sole ready endpoint matched the imported digest with zero restarts. Compose replaced only the gateway, retaining its read-only certificate volume and loopback ports. No database migration or voice workload change was made.

## Installed checks

- `node deploy/local/web/check.cjs` passed before and after replacement. TLS, tenant and system pages, anonymous denial and host checks passed. The four served admin scripts matched the checkout byte for byte. The Agent hostname denied the admin script. The [sibling container test](../../deploy/local/web/deny.cjs) reached the control endpoint and failed to open TLS to all web routes as expected.
- A synthetic tenant signed in through the tenant portal. The owner created a group assigned to that owner, received HTTP 409 on stale deletion and HTTP 400 when attempting to change the owner's immutable account grants. Deleting the assigned last group succeeded. Reload showed an empty group list, an explicit empty account map, edit revision 2, unchanged activation revision 1 and two audit entries. A different tenant hostname returned HTTP 403. The tenant was suspended and its sessions purged. Session reuse and login were denied. The disabled acceptance record remains.
- The [isolated PostgreSQL regression](../../cmd/tenantadmin/groups_db_test.go) and [Chrome regression](../../cmd/tenantportal/people.test.cjs) cover delegated grants and overlapping permissions. The installed owner test did not exercise a second admin, reactivation or live calls.

## Separate recovery qualification

The full release preflight failed before rollout at `Check-RecoveryHost.cjs` line 45. Five station enrollment launchers were in Failed phase. Switch verification stopped at that gate. The historical voice inventory also pins the previous setup replica. Requalify the host and reconcile the new setup identity before using that baseline for voice work. No historical acceptance checks were relaxed. This receipt covers the local admin deployment only.
