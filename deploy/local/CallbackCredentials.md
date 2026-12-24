# Callback credentials for the installed local V2 service

Run from the repository root on a trusted operator host. The operations below affect the dedicated V2 cluster. Use one operator at a time during a maintenance window. Keep workloads scaled down, stop any controller that might restart them, revoke station enrollments and reconcile all nonterminal deliveries first. Issuance refuses active sessions and consumers. Restore the drained C1 baseline and remove the private credential mounts before revocation. Check the strict C1 release gate, C14 service migration, C15 verified database TLS and the C15a witness HBA overlay and namespace RBAC before use. The Go build must work offline.

## Issue

Use an authorized JSON file outside source control with exactly five string fields.

| Field | Value |
|---|---|
| tenant | Active tenant UUID |
| runtime | Installed station runtime UUID a16590e0-d0a2-412b-bdd0-5fddfa3dda13 |
| station | Approved station UUID |
| adapterBoot | UUID of its commissioned adapter boot |
| target | One to 512 distinct private SIP addresses separated by LF, at most 16,384 bytes total |

Use lowercase canonical UUIDs. Format each destination as `sip:<2–12 digits>@<RFC1918 IPv4>:5060`. The operator must verify tenant ownership, station binding and recipient authorization separately. The worker scope is an immutable ConfigMap and exposes the approved destination list to principals with ConfigMap read access. Permit only appropriate readers.

    node deploy/local/CallbackCredentials.cjs issue <approved-profile.json>

The operator creates immutable Secrets callback-service-db, callback-service-tls, callback-native, callback-witness, callback-private-station, callback-private-adapter and callback-private-executor, and the immutable callback-service-scope ConfigMap. It verifies object identity and contents before opening the worker, receiver, witness, control, adapter and executor logins. Each login has a random password and a 30-day expiry. The one-time TLS issuers export only their public certificates. The worker and receiver leaf certificates have distinct purposes, keys and reciprocal SHA-256 pins.

Project callback-native together with the switch’s commissioned esl.password and guard.key into /callback-native with file mode 0440 and appropriate group ownership. Project callback-witness together with the commissioned guard.key and esl.password into /callback-witness. Never invent a substitute for the switch signer. The switch signer, witness schema, HBA installation, workloads, policies, station enrollment and route activation are separate commissioning steps. Issuance makes no call and gives no new grants.

Mount callback-private-station on the tenant platform at /callback-private-station. Use the generated init container to copy only tls.crt, tls.key and ca.crt from callback-private-adapter into a dedicated tmpfs. Mount its private directory read-only at /station-browser-adapter-tls. Mount callback-private-executor plus the commissioned guard.key and esl.password at /callback-private-executor on the executor. Set permissions to 0440. Use each actor’s own ingress and server.sha256 keys as V2_CALLBACK_WORKER_INGRESS and V2_CALLBACK_WORKER_SERVER_SHA256. Use the adapter’s tenant and runtime keys as V2_CALLBACK_PRIVATE_TENANT and V2_CALLBACK_PRIVATE_RUNTIME. The clients have separate one-time CA keys and clientAuth-only certificates. Their server trust comes from the verified existing voice-ingress certificate and pinned public CA. Keep the private station Secret exclusive to the tenant platform.

## Candidate rendering

Call CallbackWorkloads.cjs render with the unmodified C1 tenant and voice Deployment objects, the above profile, binding UUID, integer rtpMin and rtpMax and immutable image references workerImage, nativeImage, tenantImage and mediaImage. It verifies public metadata and renders manifests with kubectl client-side dry runs. The worker starts at zero replicas. Match all image references against the build and import receipts before rollout. Restrict NetworkPolicy egress to the private IPs in the profile on UDP 5060 and the assigned RTP range. The policy applies to the whole voice pod. Verify other policies do not permit wider egress.

The current V2 installation exposes the station signer under station-qa-key. The renderer pins the immutable source Secret UID and existing runtime. The existing ESL Secret is mutable. Keep it stable during operation and repeat commissioning if its value changes. The witness obtains the switch core UUID over authenticated local ESL on startup. Commission the station against that current UUID.

## Revoke and rotate

    node deploy/local/CallbackCredentials.cjs revoke

Revocation requires the same drained maintenance conditions. It seals all six owned DB roles, terminates stale client sessions for these roles in poutine_v2 after the seal commits, checks sessions again, and deletes only matching resources with UID preconditions. Run issue again with current approved inputs for rotation. Plan rotation before expiry. There is no overlapping credential period or background renewal.

Kubernetes and PostgreSQL do not share a transaction. Keep bin/projectpoutine-v2/callback-credentials/active.json protected and backed up. It stores identifiers and fingerprints, with no private key, password, or destination. If issuance stops after journaling, leave workloads stopped and run revoke before retrying. A lost creation acknowledgement can be reconciled only when the generation label and exact content fingerprint match. On drift, missing journal or failed release gate, keep service offline and reconcile ownership under release control. Never delete another generation or bypass the gate.

## Isolated tests

    node --test deploy/local/CallbackCredentials.test.cjs
    node deploy/local/CallbackCredentials.pg.cjs

The second test uses the pinned local PostgreSQL image in a disposable container without network access or host mounts. Neither test uses the installed cluster.




