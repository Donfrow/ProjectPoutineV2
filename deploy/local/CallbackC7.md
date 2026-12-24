# C7 station bootstrap with callback alerts

This record describes generation 59. The current checker follows [C8 through C13](CallbackC8-C13.md) with System generation 61 and tenant setup.

The C7 profile is a server-validated commissioning candidate for this Windows V2 installation. It preserves the C1 callback worker while configuring local station enrollment, promotion paths, browser binding and station activation. It supports the current split switch images and checks exact System generation 59. The earlier launcher scripts remain historical.

## Run the qualification

From the repository root with Docker Desktop and the local V2 cluster available, run the following commands in sequence. The first requires a drained installation. The second runs profile rejection tests. The third performs a Kubernetes server dry run and disposable PostgreSQL test.

~~~powershell
node deploy/local/Release-CallbackC1.cjs verify
node deploy/local/CallbackC7Profile.test.cjs
node deploy/local/CallbackC7.cjs
~~~

A successful run emits a sanitized JSON receipt under bin/projectpoutine-v2/callback-c1. The candidate and all private test credentials are ephemeral. The command has no apply option. It leaves the installed tenant, launchers, credentials and route untouched.

## What the test establishes

1. Verify the C1 tenant and switch templates, System owner chain and idle state. Require five sealed station roles, no open calls, no active reservations and no active station runtime. Permit precisely the existing V2_CALLBACK_ALERTS=true in the V2_CALLBACK_ and VOICE_CALLBACK_ namespaces. Reject duplicate keys, hidden environment sources and unknown predecessors.
2. Use the public ingress certificates to issue a fresh launcher, browser adapter, claim and witness identity. Check separate issuers, leaf validity, private key pairing and server pin. Remove the two retired standby references from the candidate and assign a fresh scope. Keep the live configuration unchanged.
3. Validate the prospective Deployment through Kubernetes server dry run. Resolve the returned environment, role references and trust mount in memory against temporary secrets and CA files. Kubernetes validates the Deployment shape. The exercise does not create Secrets or start a new installed tenant pod.
4. Restore only schema, constrained roles and eight public release markers into an empty, network-isolated PostgreSQL container. Use new credentials. Only the clone's routing, enrollment and browser-control roles get login access. The runtime, claim and witness roles stay sealed.
5. Exercise the installed-local constructors compiled from this checkout. Reject a mismatched release, incomplete browser settings, a reused station pin and missing promotion. Confirm independent trust roots, tenant routing isolation and zero runtime connections.
6. In that same process, seed a short-lived synthetic Agent session. Leave the agent unavailable. Admit one due booking, process the position alert, check the variable change and replay without a second alert. Revoke temporary login roles, remove the container and check the original deployment again.

## Release status

[Qualification evidence](../../build_docs_v2/evidence/callback-c7/qualification.json) separates isolated bootstrap checks from [installed readiness](../../build_docs_v2/evidence/callback-c7/readiness.json). The test uses production configuration functions in a tagged Go test binary. It does not run the deployed tenant entrypoint, launch an installed station or place an outbound call. The existing [C3 browser checks](CallbackC2-C6.md) remain separate.

To commission a serving station, provision a new launcher and publisher with private credential custody, a scoped enrollment plan and a fresh synthetic tenant. Bind database role activation, runtime identity, browser reservation and promotion to that scope. Capture the changed topology in a new release receipt with tested rollback. Verify the same attempt from signed-in booking through pickup, reciprocal audio, End and disposition, then reconcile reporting and drain the route. Never use a test receipt as a station credential.

The first dormant launcher certificate expires December 28, 2026 at 21:02:03 UTC. The C7 test identities are discarded after each run.

## Review

C7 v1 scored 87/100 in iteration 1. C7 v2 scored 88/100 in iteration 2 (23 security, 16 scalability, 23 architecture, 12 experience, 14 functionality). The review covered the local checker update and isolated bootstrap. This preserves active alert behavior and exercises role separation. The tests do not establish throughput, installed station availability or active-call recovery.
