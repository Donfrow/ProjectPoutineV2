# Synthetic connector service 3.124

A local operator can send a signed synthetic event to two independent accounts, accept the resulting work, and resolve a lost email acknowledgement across replacement of the tenant process. [Installed results](../../build_docs_v2/evidence/connectors-3.124/qualification.json) cover two successive workflows on the same installation.

## Use the installed service

Run from the repository root with Docker Desktop running. This service is already installed. The first two commands inspect the active process and the task list.

~~~powershell
$lab = 'bin/projectpoutine-v2/connector-lab/ConnectorLab.cjs'
node $lab status
node $lab inventory
~~~

The three statuses correspond to alpha, beta and mail. The two Custom API agents are ready to take work. The email agent keeps one active synthetic conversation for repeated reply exercises. Choose a fresh ID for each run. The CLI accepts 1 to 48 letters, digits, underscores or hyphens. Use synthetic IDs only.

~~~powershell
$id = [guid]::NewGuid().ToString('N')
node $lab effects
node $lab submit $id
node $lab accept
node $lab mail $id
node $lab replace
node $lab submit $id
node $lab accept
node $lab mail $id
node $lab reconcile $id
node $lab effects
node $lab finish
node $lab inventory
~~~

Submit signs and stores the two account envelopes before posting them. An identical ID replays the original bytes. Accept signs in both agents, takes the oldest offered work or resumes the active task, checks its transcript and verifies denial across tenants. Work one pair at a time. Finish wraps and completes both Custom API tasks. Inventory lists all task IDs and states without transcript content.

Mail sends one fixed synthetic reply. The simulator accepts it and drops the acknowledgement. The first result is unknown. Reuse the same ID after replacement. Both custom task IDs and the email message hash should stay the same. Reconcile looks up the stored attempt under the assigned agent, rejects a mismatched recipient and uses the simulator's observed SMTP receipt to confirm delivery. It does not initiate a send. Expect one additional send and no additional fetch. A different reply is blocked until the uncertain attempt is resolved. The reject command with a fresh ID checks invalid signatures, wrong recipients and conflicting events using reserved probe IDs.

## Installation and boundaries

Connectivity owns the tagged Linux connectorlab build and simulator. Operations owns the trusted host and Docker volumes. The installer requires the local Go module cache, Node, Docker Desktop and the pinned PostgreSQL 16 image already on desktop-linux. It builds offline, exercises a disposable candidate, removes it, then repeats the checks on a new persistent installation. It refuses to overwrite an existing installation.

~~~powershell
node --test deploy/local/ConnectorLab.test.cjs
node deploy/local/Install-ConnectorLab.cjs --test
# On a clean V2 installation only
node deploy/local/Install-ConnectorLab.cjs
~~~

The CLI verifies the selected container, volumes and binary. It runs a client inside the container. The service listens on TLS 1.3 loopback port 8443 with a fresh pinned certificate. There are no published host ports or external network interfaces. The two synthetic Custom API accounts use different keys. Mail uses loopback IMAPS and SMTPS. The isolated PostgreSQL server uses a Unix socket and application roles. The Docker operator has privileged access. The installed record under bin/projectpoutine-v2/connector-lab identifies the two volumes for /lab and PostgreSQL. Keep them private. The lab stores synthetic credentials and task data and has no automatic retention policy.

## Stop, restart and recovery

Use stop to drain the tenant process and start to bring it back. Replace performs both and checks for a new instance. The simulator and database stay up. A missing simulator, mismatched package or unavailable store blocks operation. Check effects for simulator continuity and inventory for the last task states. Wait for the one-minute login limit to reset after eight logins per account. An interrupted launcher may leave a busy file. Confirm there is no active command before clearing that file.

For rollback, stop the new service and leave its private volumes intact. No Kubernetes manifest, serving tenant image or existing database needs reverting. This release supports tenant process replacement only. Restarting Docker or the entire container interrupts the simulator and requires separate recovery work. Do not reset the mailbox cursor or manufacture a receipt to clear an unknown send. External provider traffic, browser access and host recovery are outside this deployment.
