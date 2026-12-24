'use strict';

const { spawn } = require('node:child_process');
const { performance } = require('node:perf_hooks');
const { BoundedLines } = require('./Register-CallbackStationAttempt.cjs');
const diagnosticImages = require('./CallbackStationDiagnosticImages.json');

const error = 'The installed original Station claim or Browser ready window could not be verified.';
const postgresPod = 'postgres-0';
const database = 'poutine_v2';
const postgresUser = 'v2_bootstrap';
const postgresSystem = '7714077369538420775';
const postgresOID = '16384';
const preparedMarker = 'STATION_INSTALLED_CLAIM_READER_PREPARED';
const id = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const stamp = column => `regexp_replace(regexp_replace(to_char(${column} AT TIME ZONE 'UTC',
    'YYYY-MM-DD"T"HH24:MI:SS.US'),'0+$',''),'\\.$','') || 'Z'`;

function claimSQL(target, worker, readyUntil) {
    const plan = Buffer.from(target.plan).toString('base64');
    const clock = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,5}[1-9])?Z$/;
    if (typeof worker.attempt !== 'string' || id.exec(worker.attempt)?.[0] !== worker.attempt ||
        typeof readyUntil !== 'string' || clock.exec(readyUntil)?.[0] !== readyUntil ||
        target.system !== postgresSystem || target.oid !== postgresOID) throw new Error(error);
    return `BEGIN READ ONLY;
SET LOCAL search_path=pg_catalog,pg_temp;
SET LOCAL lock_timeout='150ms';
SET LOCAL statement_timeout='500ms';
WITH input AS (SELECT convert_from(decode('${plan}','base64'),'UTF8')::jsonb AS p)
SELECT concat_ws('|',c.tenant_id,c.attempt_id,c.runtime_id,x.native_request_id,c.binding,c.queue_id,c.switch_core,
    c.adapter_boot,c.observation_id,encode(c.token_digest,'hex'),${stamp('c.issued_at')},${stamp('c.deadline')},${stamp('l.ready_until')})
FROM input
JOIN v2_voice.callback_local_station_operator_plans o ON (o.tenant_id,o.station_generation,o.plan_digest)=
    ((p->>'tenant')::uuid,(p->>'generation')::uuid,sha256(convert_to(p::text,'UTF8')))
JOIN v2_voice.callback_local_station_native_arms a USING (tenant_id,station_generation)
JOIN v2_voice.callback_enrollment_qa_authority e USING (tenant_id,station_generation)
JOIN v2_voice.callback_local_station_native_escrows x USING (tenant_id,station_generation,attempt_id,runtime_id)
JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id,runtime_id)
JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
WHERE (c.attempt_id,c.binding,c.queue_id,c.switch_core,c.adapter_boot,c.observation_id,c.token_digest)=
    ('${worker.attempt}',(p->>'binding')::uuid,(p->>'queue')::uuid,(p->>'switchCore')::uuid,
     (p->>'adapterBoot')::uuid,(p->>'observation')::uuid,decode(p->>'tokenDigest','hex'))
  AND (e.voice_pod,x.native_request_id,c.runtime_id) =
    ((p->>'voicePod')::uuid,(p->>'nativeRequest')::uuid,(p->>'runtime')::uuid)
  AND e.enabled AND l.enabled AND c.settled_at IS NULL AND a.deadline=c.deadline
  AND (l.browser_request_id,l.browser_revision,l.bound_epoch)=(x.browser_request_id,x.browser_revision,x.bound_epoch)
  AND a.armed_at<=c.issued_at AND l.ready_at<=c.issued_at AND c.issued_at<=clock_timestamp()
  AND l.ready_until='${readyUntil}'::timestamptz AND clock_timestamp()<l.ready_until AND l.ready_until<c.deadline
  AND session_user='${postgresUser}' AND current_user='${postgresUser}' AND current_database()='${database}'
  AND (SELECT oid::text FROM pg_database WHERE datname=current_database())='${target.oid}'
  AND (SELECT system_identifier::text FROM pg_control_system())='${target.system}'
LIMIT 2;
COMMIT;
`;
}

function claimResult(output, worker, readyUntil, cutoff, limit) {
    const records = output.split(/\r?\n/);
    const fields = records[0].split('|');
    const names = ['tenant', 'attempt', 'runtime', 'request', 'binding', 'queue', 'switchCore', 'adapterBoot',
        'observationId', 'tokenDigest', 'issuedAt', 'deadline', 'browserReadyUntil'];
    if (records.length !== 2 || records[1] || fields.length !== names.length || fields.some(value => !value) ||
        fields.at(-1) !== readyUntil || fields.at(-2) !== worker.deadline ||
        performance.now() >= cutoff || Date.now() >= limit) throw new Error(error);
    return JSON.stringify({ outcome: 'stored', ...Object.fromEntries(names.map((name, i) => [name, fields[i]])) });
}

async function readClaim(target, worker, readyUntil) {
    const limit = Date.parse(readyUntil);
    const time = Math.min(2000, limit - Date.now());
    const cutoff = performance.now() + time;
    if (time <= 0) throw new Error(error);
    const sql = claimSQL(target, worker, readyUntil);
    const flags = ['--kubeconfig', target.kubeconfig, '--context', target.context, '-n', target.namespace];
    const output = await new Promise((resolve, reject) => {
        const child = spawn(target.kubectl, [...flags, 'exec', '-i', postgresPod, '--',
            'psql', '-XqAtw', '-v', 'ON_ERROR_STOP=1', '-U', postgresUser, '-d', database],
        { windowsHide: true, shell: false });
        const timer = setTimeout(() => child.kill(), time);
        let reply = '';
        child.stdout.on('data', piece => {
            reply += piece;
            if (reply.length > 1800) child.kill();
        });
        child.stderr.resume();
        child.stdin.on('error', () => child.kill());
        child.once('error', () => reject(new Error(error)));
        child.once('close', status => {
            clearTimeout(timer);
            if (status === 0) resolve(reply);
            else reject(new Error(error));
        });
        child.stdin.end(sql);
    });
    return claimResult(output, worker, readyUntil, cutoff, limit);
}

async function prepareInstalledClaimReader(target, cutoff) {
    const budget = cutoff - Date.now();
    const monotonicCutoff = performance.now() + budget;
    const { tenant } = target.scope;
    const { plan, postgresUID, kubectl } = target;
    const noAnswer = require('./Callback333NoAnswerProfile.cjs').profileFor('tenant', tenant);
    const claimTenant = (target.noAnswer === true && noAnswer &&
        tenant === noAnswer.tenant && target.scope.binding === noAnswer.binding && target.scope.queue === noAnswer.queue &&
        target.scope.runtime === noAnswer.runtime && target.scope.switchCore === noAnswer.acceptanceVoiceCore && target.scope.voicePod === noAnswer.podUID &&
        postgresUID === noAnswer.postgresPod) || [diagnosticImages.manual333, diagnosticImages.manual333Retry, diagnosticImages.manual333Next].some(profile =>
        tenant === profile.tenant && target.scope.binding === profile.binding && target.scope.queue === profile.queue &&
        postgresUID === '36740ce8-b923-4849-82e0-903180fd8c94') ||
        (diagnosticImages.fifteenthReplacement === '332dec13fb' && tenant === diagnosticImages.fifteenthTenant) ||
        (diagnosticImages.sixteenthReplacement === '332dec13fc' && tenant === diagnosticImages.sixteenthTenant) ||
        (diagnosticImages.seventeenthReplacement === '332dec13fd' && tenant === diagnosticImages.seventeenthTenant) ||
        (diagnosticImages.eighteenthReplacement === '332dec13fe' && tenant === diagnosticImages.eighteenthTenant) ||
        (diagnosticImages.nineteenthReplacement === '332dec13ff' && tenant === diagnosticImages.nineteenthTenant);
    if (!claimTenant ||
        typeof tenant !== 'string' || id.exec(tenant)?.[0] !== tenant ||
        typeof postgresUID !== 'string' || id.exec(postgresUID)?.[0] !== postgresUID ||
        target.system !== postgresSystem || target.oid !== postgresOID || target.context !== 'k3d-projectpoutine-v2-dev' ||
        target.namespace !== 'projectpoutine-v2' || typeof plan !== 'string' || !plan.length || plan.length > 4096 ||
        !Number.isSafeInteger(cutoff) || budget <= 0 || budget > 30000) throw new Error(error);
    const remaining = () => Math.floor(Math.min(cutoff - Date.now(), monotonicCutoff - performance.now()));
    const flags = ['--kubeconfig', target.kubeconfig, '--context', target.context, '-n', target.namespace];
    await new Promise((approve, deny) => {
        const reader = spawn(kubectl, [...flags, '--request-timeout=3s', 'get', 'pod', postgresPod,
            '-o', 'jsonpath={.metadata.uid}|{.metadata.deletionTimestamp}'], { windowsHide: true, shell: false });
        const timer = setTimeout(() => reader.kill(), Math.max(1, Math.min(3500, remaining())));
        const expected = postgresUID + '|';
        let output = '';
        reader.stdout.on('data', chunk => {
            output += chunk.toString('latin1');
            if (!expected.startsWith(output)) reader.kill();
        });
        reader.stderr.resume();
        reader.stdin.once('error', () => reader.kill());
        reader.stdin.end();
        reader.once('error', () => deny(new Error(error)));
        reader.once('close', status => {
            clearTimeout(timer);
            if (status !== 0 || output !== expected || remaining() <= 0) deny(new Error(error));
            else approve();
        });
    });
    if (remaining() <= 0) throw new Error(error);
    const child = spawn(kubectl, [...flags, 'exec', '-i', postgresPod, '--',
        'psql', '-XqAtw', '-v', 'ON_ERROR_STOP=1', '-U', postgresUser, '-d', database], { windowsHide: true, shell: false });
    const lines = new BoundedLines(child.stdout, 1798, 2, 'prepared original Station claim reader');
    const stop = () => child.kill();
    const outerTimer = setTimeout(stop, Math.max(1, remaining()));
    const closed = new Promise(finish => child.once('close', status => {
        clearTimeout(outerTimer);
        finish(status);
    }));
    child.once('error', () => lines.fail());
    child.stdin.once('error', () => { lines.fail(); stop(); });
    child.stderr.resume();
    const alive = () => !child.killed && child.exitCode === null && child.signalCode === null &&
        !child.stdin.writableEnded && !lines.ended && !lines.error;
    try {
        const prepared = lines.next(Math.max(1, Math.min(3500, remaining())));
        // This autocommit SELECT opens no continuing transaction or advisory lock.
        child.stdin.write(`SELECT '${preparedMarker}' WHERE session_user='${postgresUser}' AND current_user='${postgresUser}'
    AND current_database()='${database}' AND (SELECT oid::text FROM pg_database WHERE datname=current_database())='${postgresOID}'
    AND (SELECT system_identifier::text FROM pg_control_system())='${postgresSystem}';\n`);
        if (await prepared !== preparedMarker || !alive() || lines.lines.length || lines.pending || remaining() <= 0) throw new Error(error);
    } catch {
        stop();
        throw new Error(error);
    }

    let released = false;
    return Object.freeze({ stop, async read(original, worker, readyUntil, executorMarker) {
        if (released) throw new Error(error);
        released = true;
        let timer;
        try {
            const readyLimit = Date.parse(readyUntil);
            const originalLimit = Date.parse(worker.deadline);
            const time = Math.min(2000, readyLimit - Date.now(), remaining());
            const readCutoff = performance.now() + time;
            if (original !== target || original.plan !== plan || original.postgresUID !== postgresUID || original.scope.tenant !== tenant ||
                typeof worker.nonce !== 'string' || id.exec(worker.nonce)?.[0] !== worker.nonce || !Number.isSafeInteger(time) || time <= 0 ||
                !Number.isFinite(originalLimit) || readyLimit >= originalLimit || readyLimit > cutoff || !alive() ||
                typeof executorMarker !== 'string' ||
                new RegExp(`^STATION_EXECUTOR_RELAY_SCOPE ${worker.nonce} [a-f0-9]{64}$`).exec(executorMarker)?.[0] !== executorMarker) {
                throw new Error(error);
            }
            const sql = claimSQL(original, worker, readyUntil);
            const reply = lines.next(time);
            timer = setTimeout(stop, time);
            child.stdin.end(sql + '\\q\n');
            const line = await reply;
            if (await closed !== 0 || lines.error || lines.lines.length || lines.pending || remaining() <= 0) throw new Error(error);
            return claimResult(line + '\n', worker, readyUntil, readCutoff, readyLimit);
        } catch {
            stop();
            throw new Error(error);
        } finally {
            clearTimeout(timer);
        }
    } });
}

module.exports = { claimSQL, readClaim, prepareInstalledClaimReader };
