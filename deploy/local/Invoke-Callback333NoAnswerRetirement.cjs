'use strict';

const { execFileSync } = require('node:child_process');
const { createHash } = require('node:crypto');
const { lstatSync, readFileSync, realpathSync } = require('node:fs');
const { resolve, sep } = require('node:path');
const { installedProfile, trialNumber } = require('./Callback333NoAnswerProfile.cjs');
const scope = process.argv[4] ?? '333dec1606';
const trial = trialNumber(scope);
const pins = installedProfile(scope);

const root = resolve(__dirname,'../..');
const kubePath = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe';
const kubeFlags = ['--kubeconfig',resolve(root,'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev',
    '-n','projectpoutine-v2','--request-timeout=12s'];
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const hash = /^(?!0{64}$)[a-f0-9]{64}$/;
const digest = value => createHash('sha256').update(value).digest('hex');
// /station-executor holds the private receipts and is limited to 1 MiB.
// Place each probe on the switch-only runtime volume in its own private directory.
const binaryDir = ['08','09','10','11'].includes(trial) ? `/voice-runtime/.retire-${scope}` : '/station-executor';
const binaryPath = trial === '10' ? `${binaryDir}/retire-pair-10` : `${binaryDir}/retire-no-answer-${trial}`;
// The separate 07 pre-Park recovery artifact remains .cache/claim333-prepark07
// (SHA256 7a23d80c91aec32fcd3f710899146ed8aad59893e02f23d7c649d7deb775a9c4).
// The separate 08 parked recovery artifact remains .cache/claim333-parked08
// (SHA256 5108cf85638e72d2832c0c76a17106e8f55570659bf6bcfac57b154b50c118f0).
// The separate 09 eligibility recovery artifact remains .cache/claim333-eligible09
// (SHA256 eb3977049469cbf0b168961b1a16c6bb92c7aaa9bcf31450d03fff1fe5ce14f1).
// Keep the original 10 build 374f215fa653fb7b60f1c683501515380d1e9603a4010b31c6a95873cad3e2fc
// archived. Its replacement additionally binds the exact paired receipts and native admission.
// The first staged 10 probe (3c31c6553caa27aec3f463bf62a95b8c61647727d64fdf89643e9f245c1ba983)
// refused embedded scope fields. The corrected decoder uses its own destination.
const binarySHA256 = trial === '11' ? '5d2f432aec57ec854d4bb87cab97989811adac3cad7dfaceedb325c3200088ac' :
     trial === '10' ? 'f1d65519d09c94fc9bbaa4900934e7285556c33f3fe88df09a6d911714617d84' :
     trial === '09' ? '2e7bf589569a91a049b632b0f8d5fa40cecf792e79b1152c9e8a398493aa1968' :
     trial === '08' ? 'da9947a89c78e7218e8d826cbba92b2514d64af48f899dcdbf13a2d87b578598' :
     trial === '07' ? 'e9778cf886115ca9f0e708fa7bd579d802f132bdf9dc67d16f3cb570fb8c8258' :
     'f6d210c5ccf32219bf472373ddb4f3ed273c7a25d7e2c7e7284c96fe0ecc2dd0';
const sealedRoles = ['v2_callback_browser_link_runtime','v2_callback_station_service_executor','v2_callback_station_witness',
    'v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer',
    'v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'].map(role => `'${role}'`).join(',');

function check(condition, message = 'The exact installed retirement boundary changed.') {
    if (!condition) throw new Error(message);
}

function kube(args,input) {
    try {
        return execFileSync(kubePath,[...kubeFlags,...args],{ cwd: root, input, encoding:'utf8', timeout:15000,
            maxBuffer:1024 * 1024, windowsHide:true, stdio:['pipe','pipe','pipe'] });
    } catch {
        throw new Error('The exact local retirement command was not acknowledged.');
    }
}

function safeFile(path,max) {
    const name = resolve(path);
    const info = lstatSync(name);
    const scratch = resolve(root,'.cache') + sep;
    check(name.toLowerCase().startsWith(scratch.toLowerCase()) && realpathSync(name).toLowerCase() === name.toLowerCase() &&
        info.isFile() && !info.isSymbolicLink() && info.size > 0 && info.size <= max);
    const data = readFileSync(name);
    check(data.length === info.size);
    return data;
}

function sql(query, write = false) {
    return kube(['exec','-i','postgres-0','--','psql','-XqAtw','-v','ON_ERROR_STOP=1','-U','v2_bootstrap','-d','poutine_v2'],
        `BEGIN${write ? '' : ' READ ONLY'};\nSET LOCAL lock_timeout='250ms';\n${query}\n${write ? 'COMMIT' : 'ROLLBACK'};\n`).trim();
}

function readCurrent() {
    check(kube(['config','view','--minify','-o','jsonpath={.clusters[0].cluster.server}']).trim() === 'https://127.0.0.1:26472' &&
        kube(['get','pod','postgres-0','-o','jsonpath={.metadata.uid}']).trim() === pins.postgresPod);
    const { items } = JSON.parse(kube(['get','pod','-l','app.kubernetes.io/name=voice-switch','-o','json']));
    const [pod] = items;
    check(items.length === 1 && pod.metadata.uid === pins.podUID && pod.metadata.name === pins.pod && !pod.metadata.deletionTimestamp &&
        pod.metadata.ownerReferences[0].uid === pins.replicaSetUID && pod.metadata.annotations['projectpoutine.station-no-answer-candidate'] === scope &&
        pod.status.containerStatuses.length === 27 && pod.status.containerStatuses.every(actor => actor.ready && actor.imageID === pins.voice));
    check(kube(['exec',pins.pod,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x','global_getvar core_uuid','voice-switch']).trim() ===
        pins.acceptanceVoiceCore);
}

function enrollmentProof(evidence, planBytes) {
    const { attempt,interaction,runtime,proof,resume } = evidence;
    const ownership = trial === '10'
        ? readFileSync(resolve(__dirname,'Read-Callback333TenthRecoveredPair.sql'),'utf8').trim()
        : 'o.closed_at>=f.occurred_at';
    const values = [pins.tenant,attempt,runtime,interaction,pins.podUID,pins.acceptanceVoiceCore,pins.binding,pins.queue,pins.generation,resume?.source];
    check(values.every(value => uuid.test(value)) && evidence.voicePod === pins.podUID && evidence.switchCore === pins.acceptanceVoiceCore &&
        evidence.binding === pins.binding && runtime === pins.runtime && evidence.sealed === true && hash.test(proof?.stationDigest) &&
        hash.test(proof?.recipientDigest) && proof.stationDigest !== proof.recipientDigest && resume.observedBeforeDue === true &&
        Number.isSafeInteger(resume.revision) && resume.revision === proof.outcome?.revision + 1);
    return `SELECT v.tenant_id,v.runtime_id,v.switch_core,v.adapter_boot,v.observation_id,v.binding,v.queue_id,v.retired_at,v.drained_at,
      replace(encode(a.canonical_body,'base64'),chr(10),'') AS station_body,
      replace(encode(b.canonical_body,'base64'),chr(10),'') AS recipient_body
    FROM v2_voice.callback_local_no_answer_outcomes f
    JOIN v2_voice.callback_local_no_answer_receipts a ON (a.tenant_id,a.attempt_id,a.runtime_id,a.kind,a.digest)=
      (f.tenant_id,f.attempt_id,f.runtime_id,'station',f.station_digest)
    JOIN v2_voice.callback_local_no_answer_receipts b ON (b.tenant_id,b.attempt_id,b.runtime_id,b.kind,b.digest)=
      (f.tenant_id,f.attempt_id,f.runtime_id,'recipient',f.recipient_digest)
    JOIN v2_voice.callback_333_${trial}_live_intake k ON (k.tenant_id,k.attempt_id,k.runtime_id)=(f.tenant_id,f.attempt_id,f.runtime_id)
    JOIN v2_voice.callback_333_${trial}_live_commission c ON (c.cohort_id,c.tenant_id,c.runtime_id)=(k.cohort_id,k.tenant_id,k.runtime_id)
    JOIN v2_voice.callback_local_no_answer_actor_ownership o ON (o.tenant_id,o.attempt_id,o.runtime_id,o.nonce,o.acquisition_token)=
      (k.tenant_id,k.attempt_id,k.runtime_id,k.nonce,k.acquisition_token)
    JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.switch_core,v.adapter_boot,v.binding,v.queue_id)=
      (c.tenant_id,c.runtime_id,c.core,a.adapter_boot,c.binding,c.queue_id)
    JOIN v2_voice.callback_enrollment_qa_authority g ON (g.tenant_id,g.station_generation,g.voice_pod,g.switch_core,g.adapter_boot)=
      (c.tenant_id,c.generation,c.voice_pod,c.core,a.adapter_boot)
    JOIN v2_voice.callback_station_claims s ON (s.tenant_id,s.runtime_id,s.attempt_id,s.station_leg,s.settled_at,s.settlement_kind)=
      (f.tenant_id,f.runtime_id,f.attempt_id,a.station_leg,f.occurred_at,'station-terminal')
    JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg,j.finalized_at,j.final_outcome)=
      (f.tenant_id,f.attempt_id,a.station_leg,b.recipient_leg,f.occurred_at,'no-bridge')
    JOIN v2_voice.callback_local_deferral_episodes e ON (e.tenant_id,e.interaction_id,e.attempt_id,e.source_kind,e.source_key,e.deferred_revision,e.due_at)=
      (f.tenant_id,f.interaction_id,f.attempt_id,'no_answer',f.attempt_id,f.revision,f.due_at)
    JOIN v2_voice.callback_local_deferral_transitions h ON (h.tenant_id,h.interaction_id,h.action)=(e.tenant_id,e.interaction_id,'resume')
    JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.enqueued_at)=(e.tenant_id,e.interaction_id,c.queue_id,e.original_enqueued_at)
    WHERE (f.tenant_id,f.attempt_id,f.runtime_id,f.interaction_id,c.voice_pod,c.core,c.binding,c.queue_id,c.generation,e.source_task)=
      (${values.map(value => `'${value}'`).join(',')}) AND c.scope='${scope}'
      AND k.plan_digest=sha256(convert_to((convert_from(decode('${planBytes.toString('base64')}','base64'),'UTF8')::jsonb)::text,'UTF8'))
      AND (f.station_digest,f.recipient_digest)=(decode('${proof.stationDigest}','hex'),decode('${proof.recipientDigest}','hex'))
      AND a.digest=sha256(a.canonical_body) AND b.digest=sha256(b.canonical_body)
      AND a.sequence>b.sequence AND a.terminal_raw_at>=b.timer_at
      AND (a.sequence,a.terminal_raw_at,b.sequence,b.terminal_raw_at)=
          (j.station_terminal_seq,j.station_terminal_at,j.recipient_terminal_seq,j.recipient_terminal_at)
      AND j.bridge_at IS NULL AND j.bridge_claimed_at IS NULL AND o.closed_at IS NOT NULL AND clock_timestamp()>o.apply_until
      AND ${ownership}
      AND f.customer_attempt_count=1 AND f.due_at=f.occurred_at+interval '60 seconds' AND h.occurred_at>=e.due_at
      AND i.state='callback_waiting' AND i.revision=e.deferred_revision+1 AND i.revision=${resume.revision}
      AND NOT g.enabled AND (SELECT count(*) FROM pg_authid WHERE rolname IN (${sealedRoles}) AND NOT rolcanlogin AND rolpassword IS NULL)=10
      AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usename IN (${sealedRoles}))
      AND (SELECT count(*) FROM v2_voice.callback_local_deferral_transitions z WHERE (z.tenant_id,z.interaction_id)=(f.tenant_id,f.interaction_id))=1
      AND (SELECT count(*) FROM v2_routing.outbox z WHERE (z.tenant_id,z.interaction_id,z.revision,z.event_kind,z.occurred_at)=
        (f.tenant_id,f.interaction_id,i.revision,'interaction.callback_resumed',h.occurred_at))=1
      AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults z WHERE (z.tenant_id,z.interaction_id)=(f.tenant_id,f.interaction_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due z WHERE (z.tenant_id,z.interaction_id)=(f.tenant_id,f.interaction_id))
      AND v.retired_at IS NOT DISTINCT FROM v.drained_at
      AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
      AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384 AND session_user='v2_bootstrap' AND inet_server_addr() IS NULL`;
}

function native(container, script, args = [], input) {
    const encoded = Buffer.from(script).toString('base64');
    return kube(['exec','-i',pins.pod,'-c',container,'--','/bin/bash','-ec',
        `source <(printf %s ${encoded} | base64 -d)`, 'callback333',...args], input);
}

const verifyTool = `set -eu
test "$(id -u):$(id -g)" = 65532:65532
test "$(stat -c '%u:%g:%a' /station-executor)" = 65532:65532:700
test ! -L ${binaryDir} && test "$(stat -c '%F:%u:%g:%a' ${binaryDir})" = 'directory:65532:65532:700'
test "$(/opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch)" = "$2"
test ! -L "$1" && test "$(stat -c '%F:%u:%g:%a:%h' "$1")" = 'regular file:65532:65532:500:1'
test "$(sha256sum "$1" | cut -d ' ' -f 1)" = "$3"
`;

function stageTool(path) {
    const binary = safeFile(path,16 * 1024 * 1024);
    check(digest(binary) === binarySHA256);
    check(native('voice-switch', `set -eu
test "$(id -u):$(id -g)" = 65532:65532
test "$(stat -c '%u:%g:%a' /station-executor)" = 65532:65532:700
umask 077
if [ ! -e ${binaryDir} ]; then
    mkdir ${binaryDir}
    chmod g-s ${binaryDir}
fi
test ! -L ${binaryDir} && test "$(stat -c '%F:%u:%g:%a' ${binaryDir})" = 'directory:65532:65532:700'
test ! -e "$1" && test ! -L "$1"
pending=$(mktemp ${binaryDir}/.retire-${trial}.XXXXXXXX)
trap 'rm -f "$pending"' EXIT
head -c 16777217 > "$pending"
test "$(sha256sum "$pending" | cut -d ' ' -f 1)" = "$2"
chmod 0500 "$pending"
mv -T -n "$pending" "$1"
test ! -e "$pending"
printf '%s' "$2"
`, [binaryPath,binarySHA256], binary) === binarySHA256);
}

function readAdmission() {
    const raw = native('station-relay', `set -eu
test "$(id -u):$(id -g)" = 65532:65532
scope=/station-recipient-admission-plan/input/scope.json
park=/station-recipient-admission-evidence/store/receipt.json
test ! -L "$scope" && test "$(stat -c '%F:%u:%g:%a:%h' "$scope")" = 'regular file:65532:65532:440:1'
test ! -L "$park" && test "$(stat -c '%F:%u:%g:%a:%h' "$park")" = 'regular file:65539:65532:440:1'
test "$(wc -c < "$scope")" -le 1536 && test "$(wc -c < "$park")" -le 768
base64 -w 0 "$scope"
printf '\\n'
base64 -w 0 "$park"
`);
    const lines = raw.trim().split('\n');
    check(lines.length === 2 && lines.every(line => line && /^[a-zA-Z0-9+/]+={0,2}$/.test(line)));
    return lines.map(line => Buffer.from(line,'base64').toString('utf8').trimEnd());
}

function verifyAndRetire(mode,evidence) {
    const plan = safeFile(evidence.planPath,4096);
    const selection = enrollmentProof(evidence,plan);
    const read = () => JSON.parse(sql(`SELECT row_to_json(q) FROM (${selection}) q;`));
    const opening = read();
    const station = Buffer.from(opening.station_body,'base64').toString('utf8');
    const recipient = Buffer.from(opening.recipient_body,'base64').toString('utf8');
    check(digest(station) === evidence.proof.stationDigest && digest(recipient) === evidence.proof.recipientDigest);
    const [admissionScope,admission] = readAdmission();
    const wire = `{"station":${station},"recipient":${recipient},"admissionScope":${admissionScope},"admission":${admission}}\n`;
    check(Buffer.byteLength(wire) <= 4096);
    const markerDigest = digest(wire);
    if (trial === '10') check(markerDigest === 'c6b47aa09a5bfa355af8f5ae5cd4a825985e6cad4b46367a7abee533bb218e40',
        'The recovered 10 original receipt or native admission bytes changed.');
    const preview = mode === '--preview';
    const command = `native-no-answer-${trial}${preview ? '-check' : ''}`;
    const marker = `STATION_NO_ANSWER_${trial}_${preview ? 'RETIRE_READY' : 'RETIRED'} ${evidence.attempt} ${markerDigest}`;
    const reply = native('voice-switch', verifyTool + '\n"$1" "$4"\n',
        [binaryPath,pins.acceptanceVoiceCore,binarySHA256,command],wire);
    check(reply.trim() === marker,'The original native core did not return the exact retirement marker.');
    readCurrent();
    if (!preview) {
        const acknowledged = sql(`SET LOCAL synchronous_commit=on;
        SELECT pg_advisory_xact_lock(963634) AS scope_lock \\gset
        SELECT pg_advisory_xact_lock(hashtextextended('${pins.tenant}',963634)) AS tenant_lock \\gset
        WITH candidate AS MATERIALIZED (${selection}), changed AS (
          UPDATE v2_voice.callback_station_runtimes r SET retired_at=statement_timestamp(),drained_at=statement_timestamp()
          FROM candidate c WHERE (r.tenant_id,r.runtime_id,r.switch_core,r.adapter_boot,r.observation_id,r.binding,r.queue_id)=
          (c.tenant_id,c.runtime_id,c.switch_core,c.adapter_boot,c.observation_id,c.binding,c.queue_id)
          AND r.retired_at IS NULL AND r.drained_at IS NULL RETURNING r.runtime_id
        ) SELECT (SELECT count(*) FROM candidate)=1 AND ((SELECT count(*) FROM changed)=1 OR
          EXISTS (SELECT FROM candidate WHERE retired_at IS NOT NULL AND retired_at=drained_at));`, true);
        check(acknowledged === 't');
        const final = read();
        check(final.retired_at && final.retired_at === final.drained_at);
    }
    return { scope,attempt:evidence.attempt,runtime:pins.runtime,switchCore:pins.acceptanceVoiceCore,
        voicePod:pins.podUID,stationDigest:evidence.proof.stationDigest,recipientDigest:evidence.proof.recipientDigest,nativeAcknowledgment:marker };
}

if (require.main === module) {
    try {
        const [mode, path,,...extra] = process.argv.slice(2);
        check(!extra.length && path && ['--stage-tool','--preview','--retire'].includes(mode));
        readCurrent();
        if (mode === '--stage-tool') {
            stageTool(path);
            process.stdout.write(JSON.stringify({ scope,action:'tool-staged',binarySHA256 }) + '\n');
        } else {
            process.stdout.write(JSON.stringify(verifyAndRetire(mode,JSON.parse(safeFile(path,16384)))) + '\n');
        }
    } catch (error) {
        process.stderr.write(error.message + '\n');
        process.exitCode = 1;
    }
}
