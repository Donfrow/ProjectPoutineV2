# Recording, voicemail return and Quality verification

## Decision

The independent Decision Agent approved proposal v1 in iteration 1 for isolated V2 work on 3.39 through 3.43. The score was **85/100**.

| Dimension | Points | Evidence and remaining uncertainty |
| --- | --- | --- |
| Security | 22/25 | Exact identities and current grants, protected digits and audit before playback. Trusted synthetic adapters supply the permissions. |
| Scalability | 15/20 | Bounded audio and wait times. Synchronous checks and file replacement have no hosted load evidence. |
| Architecture | 22/25 | Separate archive owner, single-use dial claims and immutable revisions. The private directory requires one owner. |
| Experience | 12/15 | Agent notification, audible recipient treatment and appeal feedback. Signed-in workspace accessibility is untested. |
| Functionality | 14/15 | Each milestone has a local test path. A browser Supervisor SIP join remains open. |

The design reuses the evidence policy and weighted score calculation. Its costs include checking grants on each frame and maintaining distinct native and local media tests.

## Current installation

Use [FS-v1](FreeSwitch.md) for the current FreeSWITCH instance. The commands below preserve the historical 3.35 deployment requirements.

## Historical rerun

Use the V2 checkout with the local Go caches and the verified offline switch image already cached on the dedicated node. Leave the product route disabled. Run each command separately and check its exit code. Never use live endpoints.

```powershell
$env:GOCACHE="$PWD/bin/projectpoutine-v2/go-cache"
$env:GOMODCACHE="$PWD/bin/projectpoutine-v2/go-module-cache"
$env:GOPROXY="off"
go test -count=1 ./cmd/... ./internal/... ./deploy/...
go vet ./cmd/... ./internal/... ./deploy/...
go test -count=3 -shuffle=on ./internal/recordingevidence ./internal/callmedia ./internal/voicemailreturn ./internal/quality
node deploy/local/Read-Callback335Baseline.cjs
& ./deploy/voice/Test-Voice.ps1 -SecurePauseQualification -Callback335Baseline `
    -ExpectedDigest sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74 `
    -QualificationImageDigest sha256:879d3dff640cdec00ed9527407aac9815f521b5e81586dcb6d17f9df515ad9d4
```

The offline build used the pinned recipient base, the station overlays and [PCMU patch](../voice/qualification/secure-pause-pcmu.patch). It preserved all 20 parent layers and the runtime configuration. The disposable pod has no Service and denies network ingress and egress. The runner checks the image, native test markers, channel drain, cleanup and protected inventory.

## Local acceptance

The [native results](../../build_docs_v2/evidence/recording-3.39-3.43/native.txt) show an 825 ms mask on two 2,040 ms channels. After transfer, explicit resume captured at least 12 distinct frames from each current source with no old station frames. Each voicemail case issued one unique INVITE. Cleanup preserved 1,251 protected identities and the idle baseline. The host Go suite passed in 22 packages with tests. Independent QA repeated shuffled tests on the four affected packages. Host vet and Linux vet with the securepauseqa tag passed.

* **3.39** The evidence owner stores synthetic PCMU and actor audit together. Playback checks the session and exact original leg each time. Failed replacement returns no bytes. Restart discards grants. Purge removes audio and retains a tombstone. Concurrent purge and playback serialize.
* **3.40** Distinct tones including in-band DTMF travel over the live bridge. Both captures must contain encoded silence in the protected interval and the expected signals on either side. The Hold test checks station re-INVITEs and silent recording through Resume. Transfer closes the old segment before releasing its leg. The local bridge also rejects stale frames, carries the pause deadline forward and checks final consent.
* **3.41** A claim precedes the native INVITE. The fixture identifies one recipient from a synthetic finalized archive and exercises no answer, late answer, missing station and confirmed pickup. An answered recipient hears a tone. Only the exact bridge counts as pickup. File-backed tests cover competing claims, a changed session, torn state, unknown outcomes and simulated process replacement. An ambiguous attempt requires independent terminal proof. These fixtures never issue a second permit for the same archive.
* **3.42** The three-party RTP test checks source sockets and payloads at each endpoint. Listen conveys both channels, Coach reaches only the Agent and Barge reaches both. Tests cover a return to Coach, recording exclusion, revocation, protected collection and teardown. The intervention log is bounded and in memory. This is a synthetic Go media bridge with one Supervisor.
* **3.43** The native review uses captured audio for authorized playback, scoring, sharing, dispute and decision. Go tests cover pinned revisions, simultaneous edits and decisions, revoked access and restart. The Agent can still contest shared feedback after purge. A scoped resolver can decide the dispute, but reopening scoring requires playable evidence.

## Release boundaries

The test adapters supply identity, archive, assignment and consent. The local owners use private disposable directories, with an 8 MiB recording limit and 4,096 listens per media version. Do not store customer audio here. No installed service or workspace was enabled. Before rollout, qualify real session and archive adapters, protected persistent storage and retention, authenticated Supervisor media, durable intervention audit, browser workflows, worker recovery, load and rollback. Keep provider contact disabled.
