# Protected digit candidate

From the repository root run the following commands separately in PowerShell.

~~~powershell
go test ./internal/protecteddigits
powershell.exe -NoProfile -File deploy/voice/protected/Test.ps1
powershell.exe -NoProfile -File deploy/voice/protected/Build.ps1
~~~

The scripts use Docker Desktop desktop-linux, the cached V2 callback-332-offline layouts and Debian signed packages. Test builds a Linux test binary and calls the Go receiver from Lua over mutual TLS inside a network-isolated build step. The Lua session is synthetic. The test compares the sealed result with known input and verifies replay cannot reach a second read. Build adds mod_lua, mod_sndfile and the Lua client to the Secure Pause candidate and exports an OCI archive without importing or activating it.

## Remaining serving integration

Run the receiver in the switch network namespace using ServeLoopback. Issue fresh dedicated credentials. Mount only ca.pem, client.pem, client.key and server.sha256 (lowercase SHA-256 of gateway leaf DER) at /run/protected-digits in the switch. Keep the gateway key private to its owner. Supply an approved WAV at /voice-runtime/prompts/secure.wav and load both new modules only on the isolated candidate. Keep the script directory immutable.

Before calling Begin, bind the workflow service, tenant epoch and exact parked caller UUID, enforce sensitive_dtmf and critical logging, and exclude recording, bridge, media bugs and transcription through hangup. Execute collect.lua with only the returned operation ID. Terminate on ambiguous launch, failed script, overflow or expiry. Release only after matching native execution completion. Never use raw ESL input. Confirm no input in logs, event bodies, recording or variables and prove rejection after grant loss and transfer. This candidate covers the fixed barge-in flow only. Menu handling, workflow classification, serving tenant media and installed tenant qualification remain open.

## December 23 candidate evidence

The local desktop-linux build exported protected-14871d21ba314736a11d8e1e9a9c41bb.oci.tar under bin/projectpoutine-v2/callback-332-offline with archive SHA-256 5b0c68c477fdbb75d1650fc2095264cdd1026127560cd1872fc740f1c00ab416 and OCI manifest SHA-256 19aba3d88655573e2547ea63cd16cf4a026eb715b2caa0531ac9d8afdac36022. The linker resolved both added modules. The non-root image loaded the script and imported LuaSec 1.3.2-2+b2 and LuaSocket 3.1.0-1+b2 under Lua 5.3.6-2+b4. libsndfile1 was 1.2.2-2+deb13u1. Rebuilds use the current Debian package indexes and can produce different digests.

The Go package and the separate isolated Lua protocol test passed. The protocol tests used synthetic sessions. The native run below used the exported archive.


## Installed isolated native lab on December 23

Run the installed synthetic exercise without rebuilding.

~~~powershell
powershell.exe -NoProfile -File deploy/voice/protected/Run.ps1
~~~

Run checks the V2 local tag against bin/projectpoutine-v2/digit-image.id and starts the exact image with no external network, no capabilities, read-only root and private temporary files. This requires desktop-linux. The probe starts an isolated switch, generates temporary trust material and a WAV, places a loopback SIP call and verifies the parked UUID and sensitive flag. It waits for native non-silent PCMU before sending synthetic RFC 4733 input. It subscribes only to park, execution completion and hangup completion. It checks the switch UUID, call UUID, script and operation before releasing the sealed result. The operator sees status only. The container is removed on exit.

Native.ps1 builds and checks the lab from the exact archived candidate above. It installs a passing version under projectpoutine-v2/digit-lab:local. Retain the previous image ID before rebuilding. A retained image can be exercised with Run.ps1 -Image followed by its full sha256 ID. No serving tenant, cluster manifest, real telephone number or provider is used.

Candidate verification passed in 6.83 seconds. After installation, Run.ps1 passed in 7.11 seconds against image sha256:84b6a5c2e29db826c4d29bfa87c8a4fc79ab6efeae9dc1b9295766c93a989d7b. Both verified the one-use claim, prompt, matching execution completion, exact sealed payload, duplicate release refusal, matching terminal event and empty recording directory. This is an operator qualification tool. The call and media are real loopback traffic. Tenant, workflow, permission and classification facts are synthetic. The run checks for a complete marker in captured switch output and subscribed events. Comprehensive leakage testing, rejection on real tenant state changes, no-barge menus and serving rollout remain open.
