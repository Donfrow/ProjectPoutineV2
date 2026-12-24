'use strict';

const { createHash, createHmac, pbkdf2Sync, randomBytes, randomUUID } = require('node:crypto');
const { readFileSync } = require('node:fs');
const { spawn } = require('node:child_process');
const { resolve } = require('node:path');
const { BoundedLines } = require('./Register-CallbackStationAttempt.cjs');
const { createNoAnswerInputPublication } = require('./Callback333NoAnswerInputPublication.cjs');
const { readInstalledNoAnswerOutcome, waitForInstalledNoAnswerResume } = require('./Callback333NoAnswerProof.cjs');
const { profileFor, trialNumber } = require('./Callback333NoAnswerProfile.cjs');

const roles = ['station', 'recipient', 'apply'];
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const hex = /^(?!0{64}$)[a-f0-9]{64}$/;
const stamp = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?Z$/;
const psql = ['exec','-i','postgres-0','--','psql','-XqAtw','-v','ON_ERROR_STOP=1','-U','v2_bootstrap','-d','poutine_v2'];
const paths = Object.freeze({
    station: '/station-no-answer-station-scope/input/scope.json',
    recipient: '/station-no-answer-recipient-scope/input/prewarm.json',
    admission: '/station-no-answer-admission-scope/input/no-answer.json',
    apply: '/station-no-answer-apply-scope/input/scope.json',
});

function check(condition) {
    if (!condition) throw new Error('The exact local no-answer host operation was refused.');
}

function scram(password) {
    const salt = randomBytes(16);
    const salted = pbkdf2Sync(password, salt, 4096, 32, 'sha256');
    const hmac = text => createHmac('sha256', salted).update(text).digest();
    const stored = createHash('sha256').update(hmac('Client Key')).digest('base64');
    return `SCRAM-SHA-256$4096:${salt.toString('base64')}$${stored}:${hmac('Server Key').toString('base64')}`;
}

const writeInput = `set -eu
test "$(id -u):$(id -g)" = 65532:65532
dest=$1; expected=$2; cutoff=$3; strategy=$4; dir=\${dest%/*}
test ! -L "$dir" && test "$(stat -c '%u:%g:%a' "$dir")" = 65532:65532:2750
test "$(date +%s%3N)" -lt "$cutoff"
umask 077
scratch=$(mktemp "$dir/.no-answer.XXXXXXXX")
trap 'rm -f "$scratch"' EXIT
head -c 2049 > "$scratch"
size=$(wc -c < "$scratch")
test "$size" -gt 0 && test "$size" -le 2048
test "$(sha256sum "$scratch" | cut -d ' ' -f 1)" = "$expected"
test "$(date +%s%3N)" -lt "$cutoff" && test ! -L "$dest"
if [ "$strategy" = fill-in-place ]; then
    test "$size" -le 512 && test -f "$dest" && test ! -s "$dest"
    test "$(stat -c '%u:%g:%a:%h' "$dest")" = 65532:65532:440:1
    inode=$(stat -c %i "$dest")
    trap 'chmod 0440 "$dest"; rm -f "$scratch"' EXIT
    chmod 0640 "$dest"
    cat "$scratch" > "$dest"
    chmod 0440 "$dest"
    test "$(stat -c %i "$dest")" = "$inode"
else
    test ! -e "$dest"
    chmod 0440 "$scratch"
    mv -T -n "$scratch" "$dest"
    test ! -e "$scratch"
fi
test "$(stat -c '%u:%g:%a:%h' "$dest")" = 65532:65532:440:1
test "$(sha256sum "$dest" | cut -d ' ' -f 1)" = "$expected"
test "$(date +%s%3N)" -lt "$cutoff"
printf '%s' "$expected"
`;

async function readVerifier(kubectl, lane, pins) {
    const name = `callback-station-no-answer-${lane}-db-${pins.replacementScope}`;
    const raw = JSON.parse(await kubectl(['get','secret',name,'-o','json']));
    check(raw.metadata.uid === pins[lane + 'DSNSecretUID'] && raw.immutable === true && !raw.metadata.deletionTimestamp &&
        raw.metadata.labels?.['projectpoutine.callback-replacement'] === pins.replacementScope &&
        raw.metadata.labels?.['projectpoutine.callback-tenant'] === pins.tenant &&
        raw.metadata.labels?.['projectpoutine.callback-purpose'] === `no-answer-${lane}-db` && Object.keys(raw.data).length === 1);
    const role = lane === 'apply' ? lane : lane + '_report';
    const pattern = `^postgres://v2_callback_no_answer_${role}:([a-f0-9]{64})@postgres\\.projectpoutine-v2\\.svc\\.cluster\\.local:5432/poutine_v2\\?sslmode=disable$`;
    const match = new RegExp(pattern).exec(Buffer.from(raw.data.dsn,'base64').toString('ascii'));
    check(match);
    return scram(match[1]);
}

async function prepareInstalledNoAnswerOperations({ target, current, interaction, agentId, sql, kubectl, path, worker, registration, operator }) {
    const original = target?.scope;
    const pins = profileFor('runtime', original?.runtime);
    check(pins);
    const trial = trialNumber(pins.replacementScope);
    const recipient = registration?.prepared?.recipientFrame?.recipient;
    const rank = current?.resumeScope;
    check(target?.noAnswer === true && target.context === 'k3d-projectpoutine-v2-dev' && target.namespace === 'projectpoutine-v2' &&
        original?.tenant === pins.tenant && original.runtime === pins.runtime && original.queue === pins.queue &&
        original.binding === pins.binding && original.voicePod === pins.podUID && original.switchCore === pins.acceptanceVoiceCore &&
        original.interaction === interaction && original.agent === agentId && rank?.interaction === interaction &&
        rank.binding === pins.binding && rank.queue === pins.queue && hex.test(original.tokenDigest) &&
        [interaction, agentId, rank.source, worker.attempt, worker.nonce, original.adapterBoot, recipient?.recipient,
            recipient?.readinessNonce].every(value => uuid.test(value)) && roles.every(lane => hex.test(pins[lane + 'Leaf'])) &&
        Number.isSafeInteger(original.offerRevision) && original.offerRevision > 0 && stamp.test(worker.deadline) && stamp.test(rank.originalEnqueuedAt));
    const bytes = readFileSync(path);
    check(bytes.length <= 4096);
    const signedPlan = JSON.parse(bytes);
    check(['tenant','queue','binding','agent','interaction','runtime','switchCore','adapterBoot','voicePod','tokenDigest']
        .every(key => signedPlan[key] === original[key]));
    const [manifestJSON, verifiers] = await Promise.all([
        sql(`SELECT json_build_object('cohort',c.cohort_id,'digest',encode(p.plan_digest,'hex'))
        FROM v2_voice.callback_333_${trial}_live_commission c JOIN v2_voice.callback_local_station_operator_plans p
          ON (p.tenant_id,p.station_generation)=(c.tenant_id,c.generation)
        WHERE (c.scope,c.tenant_id,c.queue_id,c.binding,c.runtime_id,c.generation,c.voice_pod,c.platform_pod,c.core)=
          ('${pins.replacementScope}','${pins.tenant}','${pins.queue}','${pins.binding}','${pins.runtime}','${pins.generation}',
           '${pins.podUID}','${pins.acceptancePlatformPod}','${pins.acceptanceVoiceCore}') AND c.not_before<=clock_timestamp()
          AND clock_timestamp()+interval '60 seconds'<c.not_after
          AND p.plan_digest=sha256(convert_to((convert_from(decode('${bytes.toString('base64')}','base64'),'UTF8')::jsonb)::text,'UTF8'));`),
        Promise.all(roles.map(lane => readVerifier(kubectl,lane,pins))),
    ]);
    const manifest = JSON.parse(manifestJSON);
    check(uuid.test(manifest?.cohort) && hex.test(manifest?.digest) && manifest.digest === target.planDigest);
    const originalDeadline = Date.parse(worker.deadline);
    check(Number.isSafeInteger(originalDeadline) && originalDeadline > Date.now());
    const scope = Object.freeze({ replacementScope: pins.replacementScope, tenant: pins.tenant, runtime: pins.runtime, queue: pins.queue, binding: pins.binding,
        interaction, agent: agentId, source: rank.source, originalEnqueuedAt: rank.originalEnqueuedAt, attempt: worker.attempt,
        nonce: randomUUID(), executorNonce: worker.nonce, switchCore: original.switchCore, adapterBoot: original.adapterBoot,
        tokenDigest: original.tokenDigest, cohort: manifest.cohort, planDigest: manifest.digest, offerRevision: original.offerRevision,
        claimDeadline: worker.deadline, originalDeadline, captureUntil: originalDeadline + 10000, applyUntil: originalDeadline + 25000,
        recipient: recipient.recipient, recipientReadinessNonce: recipient.readinessNonce,
        stationLeaf: pins.stationLeaf, recipientLeaf: pins.recipientLeaf, applyLeaf: pins.applyLeaf });
    return bindOperations({ target, pins, trial, scope, verifiers, sql, kubectl, path, operator });
}

// Open stdin only. The SELECT holds neither a transaction nor a lock. The
// publisher has no input until the authenticated claim and its digest arrive.
function prepareTransport(target, args, deadline, initial, marker) {
    check(resolve(target.kubectl) === resolve('C:/Program Files/Docker/Docker/resources/bin/kubectl.exe') &&
        resolve(target.kubeconfig) === resolve(__dirname, '../../bin/projectpoutine-v2/kubeconfig.yaml') &&
        target.context === 'k3d-projectpoutine-v2-dev' && target.namespace === 'projectpoutine-v2' &&
        deadline > Date.now() && deadline <= Date.now() + 45000);
    const child = spawn(target.kubectl, ['--kubeconfig',target.kubeconfig,'--context',target.context,'-n',target.namespace,...args],
        { windowsHide: true, shell: false, stdio: ['pipe','pipe','pipe'] });
    const lines = new BoundedLines(child.stdout, 128, 2, 'no-answer prepared transport');
    const stop = () => child.kill();
    const timer = setTimeout(stop, deadline - Date.now());
    const closed = new Promise(done => child.once('close', status => { clearTimeout(timer); done(status); }));
    child.once('error', () => lines.fail());
    child.stdin.once('error', () => { lines.fail(); stop(); });
    child.stderr.resume();
    const ready = lines.next(Math.min(5000, deadline - Date.now())).then(line => {
        check(line === marker && !child.killed && !lines.pending && !lines.lines.length && !lines.ended && !lines.error);
    });
    ready.catch(stop);
    if (initial) child.stdin.write(initial);
    let spent = false;
    return { ready, stop, async send(input, limit, signal) {
        await ready;
        check(!spent && !signal.aborted && limit <= deadline && limit > Date.now() && child.stdin.writable);
        spent = true;
        signal.addEventListener('abort', stop, { once: true });
        try {
            const result = lines.next(limit - Date.now());
            child.stdin.end(input);
            const line = await result;
            check(await closed === 0 && !lines.error && !lines.pending && !lines.lines.length && Date.now() < limit && !signal.aborted);
            return line;
        } finally {
            signal.removeEventListener('abort', stop);
            stop();
        }
    } };
}

function bindOperations({ target, pins, trial, scope, verifiers, sql, kubectl, path, operator }) {
    const transports = new Map();
    const prepareTransports = () => {
        check(!transports.size && target.postgresUID === pins.postgresPod && target.system === '7714077369538420775' &&
            target.oid === '16384' && uuid.test(scope.attempt));
        const marker = 'NO_ANSWER_PREPARED ' + scope.attempt;
        const initial = `SELECT '${marker}' WHERE v2_voice.callback_333_${trial}_live_target();\n`;
        transports.set('acquire', prepareTransport(target, psql, scope.originalDeadline, initial, marker));
        for (const role of ['station','admission']) {
            const script = `set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
printf '%s\\n' '${marker}'
IFS= read -r -n 80 frame
[[ $frame =~ ^[a-f0-9]{64}\\ [0-9]{13}$ ]]
IFS=' ' read -r hash limit <<< "$frame"
test "$limit" -lt '${scope.originalDeadline}'
set -- '${paths[role]}' "$hash" "$limit" '${role === 'station' ? 'exclusive' : 'fill-in-place'}'
${writeInput}
printf '\\n'`;
            const encoded = Buffer.from(script).toString('base64');
            transports.set(role, prepareTransport(target, ['exec','-i',pins.pod,'-c','station-completion-plan-publisher','--',
                'timeout','--kill-after=1s','45s','/bin/bash','-o','pipefail','-ec',`source <(printf %s ${encoded} | base64 -d)`],
            scope.originalDeadline, null, marker));
        }
        return Promise.all([...transports.values()].map(transport => transport.ready));
    };
    function authorize(lane) {
        check(lane && Object.entries(scope).every(([key,value]) => value === lane[key]) && uuid.test(lane.acquisitionToken));
    }
    const applySQL = (query, signal) => {
        check(!signal?.aborted);
        return kubectl(psql, 3000, `BEGIN; SET LOCAL statement_timeout='2s';\n${query}\nCOMMIT;\n`);
    };
    const readCandidatePod = async signal => {
        check(!signal?.aborted);
        const pod = JSON.parse(await kubectl(['get','pod',pins.pod,'-o','json']));
        check(!signal?.aborted && pod.metadata.uid === pins.podUID);
        return pod;
    };
    const published = createNoAnswerInputPublication({ scope, async writeProtectedInput({ wire, limit, ...identity }, signal) {
        check(!signal?.aborted && identity.container === 'station-completion-plan-publisher' &&
            Object.hasOwn(paths, identity.role) && paths[identity.role] === identity.path && identity.mode === '0440' &&
            hex.test(identity.sha256) && (identity.role === 'admission' ? identity.strategy === 'fill-in-place' : identity.strategy === 'exclusive'));
        const remaining = limit - Date.now();
        check(remaining > 0);
        const encoded = Buffer.from(writeInput).toString('base64');
        const result = transports.has(identity.role) ?
            await transports.get(identity.role).send(`${identity.sha256} ${limit}\n${wire}`, limit, signal) :
            await kubectl(['exec','-i',pins.pod,'-c',identity.container,'--','/bin/bash','-ec',
            `source <(printf %s ${encoded} | base64 -d)`, 'callback-no-answer', identity.path, identity.sha256,
            String(limit), identity.strategy], Math.min(3000,remaining), wire);
        check(!signal?.aborted && result === identity.sha256);
        return identity;
    } });
    let acquisitionStarted = false;
    let applied;
    const consumed = new Set();
    return { scope,
        publication: Object.freeze({ ...published, async publishApplyOnce(lane, value, signal) {
            authorize(lane);
            applied = { lane, value };
            return published.publishApplyOnce(lane,value,signal);
        } }),
        operations: Object.freeze({
            prepareTransports,
            stopTransports() { for (const transport of transports.values()) transport.stop(); },
            readCandidatePod,
            readDurableSQL: sql,
            async prepareOnce(lane, signal) {
                authorize(lane);
                check(!acquisitionStarted && stamp.test(lane.readyUntilStamp) && Date.parse(lane.readyUntilStamp) === lane.readyUntil &&
                    Number.isSafeInteger(lane.forwardUntil) && Date.now() < lane.forwardUntil && lane.forwardUntil <= lane.readyUntil - 2350);
                acquisitionStarted = true;
                const iso = value => new Date(value).toISOString();
                const positional = [lane.cohort,lane.tenant,lane.attempt,lane.runtime,lane.nonce,lane.acquisitionToken,
                    iso(lane.forwardUntil),lane.readyUntilStamp,lane.claimDeadline,iso(lane.captureUntil),iso(lane.applyUntil)];
                const args = positional.map(value => `'${value}'`).concat(roles.map(role => `decode('${lane[role + 'Leaf']}','hex')`),
                    verifiers.map(value => `'${value}'`), `decode('${lane.planDigest}','hex')`).join(',');
                const query = `BEGIN; SET LOCAL statement_timeout='2s';
SELECT v2_voice.acquire_callback_333_${trial}_live_actors(${args});
COMMIT;
\\q
`;
                const reply = await transports.get('acquire').send(query, lane.forwardUntil, signal);
                check(reply === 't' || reply === 'f');
                return reply === 't';
            },
            async readOwnership(lane, signal) {
                authorize(lane);
                check(!signal?.aborted);
                const reply = await sql(`SELECT row_to_json(o) FROM v2_voice.read_callback_333_${trial}_live_ownership(
                    '${lane.cohort}','${lane.tenant}','${lane.attempt}','${lane.runtime}') o;`);
                check(!signal?.aborted && reply.length <= 512);
                if (!reply.trim()) return undefined;
                const row = JSON.parse(reply);
                return row.closed_at === null ? { tenant: row.tenant, attempt: row.attempt, runtime: row.runtime,
                    nonce: row.nonce, acquisitionToken: row.acquisition_token } : undefined;
            },
            consumeReady(lane, signal) {
                authorize(lane);
                check(!signal?.aborted && Date.now() < lane.forwardUntil && ['station','recipient'].includes(lane.role) && !consumed.has(lane.role));
                consumed.add(lane.role);
                return true;
            },
            async reseal(lane, signal) {
                authorize(lane);
                const result = await applySQL(`SELECT v2_voice.close_callback_333_${trial}_live_actors('${lane.cohort}',
                    '${lane.tenant}','${lane.attempt}','${lane.runtime}','${lane.nonce}','${lane.acquisitionToken}');`,signal);
                if (result.trim() !== 't') return false;
                const names = "'v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'";
                const exactOwner = `EXISTS (SELECT FROM v2_voice.read_callback_333_${trial}_live_ownership('${lane.cohort}',
                    '${lane.tenant}','${lane.attempt}','${lane.runtime}') o WHERE o.closed_at IS NOT NULL
                    AND (o.nonce,o.acquisition_token)=('${lane.nonce}','${lane.acquisitionToken}'))`;
                const sealed = `(SELECT count(*) FROM pg_authid WHERE rolname IN (${names}) AND NOT rolcanlogin AND rolpassword IS NULL)=3`;
                const drain = await applySQL(`SELECT ${exactOwner} AND ${sealed} AND coalesce((SELECT bool_and(pg_terminate_backend(a.pid,500))
                    FROM pg_stat_activity a WHERE a.usename IN (${names}) AND a.backend_type='client backend'),true);`,signal);
                return drain.trim() === 't' && (await sql(`SELECT ${exactOwner} AND ${sealed}
                    AND NOT EXISTS (SELECT FROM pg_stat_activity a WHERE a.usename IN (${names}));`)).trim() === 't';
            },
        }),
        async finish({ result }) {
            check(applied && ['stored','replayed'].includes(result?.outcome));
            const { lane, value } = applied;
            const outcome = await readInstalledNoAnswerOutcome(sql,lane,value);
            const seal = operator(path,'Reseal',['-NoAnswerStationDigest',value.input.stationDigest,
                '-NoAnswerRecipientDigest',value.input.recipientDigest],12000);
            const [resume, sealed] = await Promise.all([waitForInstalledNoAnswerResume(sql,lane,value,outcome),seal]);
            check(/^No-answer Station worker credentials (?:resealed|replayed)\.$/.test(sealed.trim()));
            return { proof: { outcome, stationDigest: value.input.stationDigest, recipientDigest: value.input.recipientDigest }, resume };
        },
    };
}

module.exports = { prepareInstalledNoAnswerOperations };
