# ProjectPoutine V2 Docker setup guide

**Select components before installing.** Use the base application alone by default. [Optional verification profiles](../deploy/local/verification/README.md) add the development worker pair or run one disposable validation container. Omit both on fresh production installs. Keep test data, runners and simulated endpoints separate from application images. Docker owns local runtime storage, including the gateway TLS volume. Host tools are for setup and maintenance only. Do not register Windows startup jobs.

**Local Docker runs the production architecture.** Docker Desktop supplies the local host only. Production uses the same containerized services on Kubernetes without Docker Desktop. Apply the [production implementation standard](SYSTEM_BUILD_SPEC.md#production-implementation-standard) to every local build, installation and update. Keep host provisioning, sizing, placement, secrets and endpoints in environment configuration.

The local V2 runtime is a dedicated k3d/K3s cluster on Windows Docker Desktop. Start with the [V2 handoff](V2_HANDOFF.md) for the current deployment, the [local runbook](../deploy/local/README.md) for install and test commands, and the [implementation plan](V2_IMPLEMENTATION_PLAN.md) for the product and hosted release gates.

## Mandatory voice-provider restriction

**Never register anything with SignalWire.** This applies to every environment and run, including development, CI, staging, smoke tests, demos and recovery drills. It covers DIDs, trunks, gateways, agent and supervisor stations, SIP softphones, and browser SDK or subscriber registrations. A five-second registration still incurs a cost. The owner is charged per registration on a cumulative basis, so sharing a concurrency limit or unregistering afterward does not address the cost.

- Use **self-hosted FreeSWITCH** with synthetic local extensions and DIDs. Use a local test caller and a browser or SIP client pointed only at the local switch. Generate fresh test credentials.
- Keep SignalWire hosted voice, the paid subscriber service and legacy FreeSWITCH `mod_signalwire` disabled. Omit SignalWire project/API/SDK credentials, subscriber tokens, trunk and DID settings, gateway XML, and saved adoption state from runtime images, build inputs and volumes used for testing. Import no existing carrier configuration into the lab.
- Prevent live SignalWire contact during tests. Keep test workloads on an isolated network or use a deny-by-default egress control with only local dependencies and mock endpoints allowed. Apply the same restriction to the test browser and SIP client, including when they run outside Docker. Offline recorded fixtures and local mocks may exercise a hosted adapter's contract.
- Fail the run before starting services or opening a browser if unsafe configuration is found. Check the rendered V2 manifests and workload configuration, selected provider, browser bundle and settings, FreeSWITCH modules and SIP gateway configuration, and fixture and test targets. Reject SignalWire adapter or SDK activation, any loaded `mod_signalwire`, external registration targets and real provider credentials. Verify the no-egress rule against a controlled canary, without probing SignalWire. Capture safe refusal and blocked-egress evidence.

The restriction applies equally to retries, startup and failover recovery. Fail closed when the local provider is unavailable. Preserve this rule in CI and in any future deployment manifests. The legacy repository's hosted adapter is source evidence and may be examined offline.

## 1. Local topology and isolation

Use the [standalone infrastructure inventory and acceptance checks](INFRASTRUCTURE_REQUIREMENTS.md) when planning a new installation, upgrade or recovery drill.

Use Docker context `desktop-linux`, cluster `projectpoutine-v2-dev`, kube context `k3d-projectpoutine-v2-dev`, and namespace `projectpoutine-v2`. The cluster owns its Docker network, node and storage volume. Use `bin/projectpoutine-v2/kubeconfig.yaml` and the loopback API at `https://127.0.0.1:26472`. Docker Desktop and the workstation host both installations. V2 uses its own application images, containers, networks, storage, configuration and credentials. Keep disposable integration and restore environments scoped to their own state.

| Component | Initial Docker arrangement |
|---|---|
| PostgreSQL, Redis, NATS JetStream | Private services with readiness checks and separate persistent claims. PostgreSQL owns durable routing state, Redis indexes matching candidates, and JetStream retains published history and consumer positions. |
| Backend services | Use pinned V2 images, Kubernetes service DNS, and private service ports. Keep migrations and grants under a separate credential. Give each data owner a least-privilege, non-superuser runtime role. Allow workload traffic only along declared network paths. |
| Ingress and workspaces | Expose System Admin and tenant workspaces on separate loopback HTTPS origins through the [Docker web gateway](../deploy/local/README.md#docker-web-access). Use the V2 lab CA. See the local runbook for origins, ports and browser verification. |
| Telephony and media | The current FreeSWITCH fixture keeps SIP, RTP and authenticated ESL on pod loopback. A separate claim holds local observation data. When Agent media arrives, verify two-way audio across the selected local network boundary and put recordings and prompt assets on explicitly owned storage. |
| Operator console and test providers | The operator API and UI use separate authorization. Use synthetic tenants and local fixtures for enabled channels, with mail and TTS fixtures introduced alongside their features. Leave external provider credentials and routes absent in the lab. |

Use encrypted V2 Kubernetes Secrets for passwords and keys. Pin images or build from explicit revisions, keep secrets out of image layers and logs, and record the image digest actually running. Use the source-locked self-hosted FreeSWITCH build and its constrained module set. Resolve image dependencies from the approved build inputs.

## 2. Bootstrap in order

Inspect an existing V2 deployment before running an installer. From the repository root, use the V2 kubeconfig and context explicitly.

```powershell
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$config = '.\bin\projectpoutine-v2\kubeconfig.yaml'
& $kubectl --kubeconfig $config --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 `
  get 'deploy,statefulset,pods,pvc,svc'
```

For a fresh install, confirm the Docker endpoint, reserved port, ownership of V2 networks and volumes, and mandatory provider settings. Use the following repository installers in order and check readiness after each step.

1. Run `powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Start-V2.ps1` for the cluster and PostgreSQL, Redis and JetStream.
2. Run `powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Start-Platform.ps1` for service-owned schemas and separate System Admin and tenant services. Run `node deploy/local/Install-WebAccess.cjs install` to deploy tenant setup and web access. Bootstrap two synthetic tenants and verify scoped access and the enqueue, offer, accept, wrap-up and completion flow.
3. Run `powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Start-History.ps1` for the relay and projector. For an existing lab upgrading from before chat abandonment, deploy and verify updated history consumers before starting a platform version that emits abandonment events.
4. Run `powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\local\Start-Workflow.ps1` for the private workflow preview service.
5. Run `powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\deploy\voice\Start-Voice.ps1` for the source-locked loopback switch and observer. Follow the runbook's matched-digest SIP verification. Queue admission, Agent media, IVR, recordings, callbacks and monitoring each have their own acceptance gates in the implementation plan.

Check running image identities and service readiness. Use the [local runbook](../deploy/local/README.md#projectpoutine-v2-local-foundation) to pause just the V2 cluster and preserve its claims. Keep fixture data and test cleanup separate from durable development data. The installers compare protected non-V2 Docker inventory and default Kubernetes configuration where noted in the runbook.

## 3. Verify startup, auth and recovery

- For each build or update, run the [architecture parity check](V2_ARCHITECTURE.md#architecture-parity). Record the running image digests, enabled service profiles and workers, migration versions and any differences from the production design. Exercise the same service path that will ship.
- Test a cold boot from an empty project and a warm restart with persisted data. Confirm migrations, key continuity, consumer positions and outbox drain. Verify `INFO`/warnings/errors with tracing Off and cumulative `DEBUG` using TRC-1.
- Test cross-tenant authorization and revocation through REST, direct internal calls under actual service identities, WebSockets and recording access. Use a dedicated disposable Postgres database for integration tests. Never point tests at the development database.
- Crash a worker around commit and publication, drop a mock provider response, and simulate Redis loss. Confirm stable work IDs, elapsed deadlines, scoped resync and zero repeated mock effects. Test volume backup and restore into a third isolated project with outbound effects disabled until reconciliation passes.
- Record what the single-node lab proves. Production capacity, multi-node failover and recovery objectives require independent evidence at the [Appendix I gates](SYSTEM_BUILD_SPEC_APPENDIX_I_ARCHITECTURE_RECOVERY.md#i5-recovery-and-scale-acceptance). Use the same offline SignalWire rule for every exercise.
