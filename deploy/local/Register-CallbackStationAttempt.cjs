'use strict';

const { spawn, spawnSync } = require('node:child_process');
const { randomBytes } = require('node:crypto');
const { resolve, win32 } = require('node:path');
const { performance } = require('node:perf_hooks');
const diagnosticImages = require('./CallbackStationDiagnosticImages.json');

const context = 'k3d-projectpoutine-v2-dev';
const namespace = 'projectpoutine-v2';
const powershell = 'C:/Windows/System32/WindowsPowerShell/v1.0/powershell.exe';
const kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe';
const kubeconfig = resolve(__dirname, '../../bin/projectpoutine-v2/kubeconfig.yaml');
const postgresPod = 'postgres-0';
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const digest = /^(?!0{64}$)[a-f0-9]{64}$/;
const outcome = new Set(['registered', 'replayed']);
const phaseFields = {
    recipient: ['challenge', 'recipient', 'request', 'readinessNonce', 'checkpointLeaf', 'eligibilityLeaf',
        'custodyWitnessLeaf', 'physicalTransferLeaf', 'readinessDigest'],
    delivery: ['bridgeRequest', 'pickupNativeSource', 'pickupStationSource', 'pickupRecipientSource',
        'pickupProjectSource', 'parkLeaf', 'bridgeLeaf', 'nativePublicKey', 'pickupNativeLeaf', 'pickupStationLeaf',
        'pickupRecipientLeaf', 'pickupProjectLeaf'],
    completion: ['brokerRequest', 'brokerLeaf', 'brokerPublicKey', 'endLeaf', 'terminalReportLeaf', 'terminalWrapLeaf'],
};
const leafKeys = Object.values(phaseFields).flat().filter(key => key.endsWith('Leaf'));

class RegistrationError extends Error {}

function requireValue(valid, message) {
    if (!valid) throw new RegistrationError(message);
}

function exactFields(value, names) {
    return value !== null && typeof value === 'object' && !Array.isArray(value) &&
        Object.keys(value).length === names.length && names.every(name => Object.hasOwn(value, name));
}

function match(value, pattern) {
    return typeof value === 'string' && pattern.exec(value)?.[0] === value;
}

function canonicalJSON(text, max, message) {
    requireValue(typeof text === 'string' && text.length > 0 && text.length <= max && /^[\x20-\x7e]+$/.test(text), message);
    let parsed;
    try { parsed = JSON.parse(text); } catch { throw new RegistrationError(message); }
    requireValue(JSON.stringify(parsed) === text, message);
    return parsed;
}

function sameWindowsPath(left, right) {
    return typeof left === 'string' && win32.isAbsolute(left) &&
        win32.normalize(left).toLowerCase() === win32.normalize(right).toLowerCase();
}

function readPreflight(reply) {
    requireValue(typeof reply === 'string' && reply.length <= 16384 && /^\S.*\r?\n$/.test(reply),
        'Station registration preflight must return one bounded JSON line.');
    const fields = canonicalJSON(reply.replace(/\r?\n$/, ''), 16384, 'Invalid Station registration preflight.');
    const names = ['plan', 'pins', 'nativePublicKey', 'postgresUID', 'system', 'oid', 'kubectl', 'kubeconfig', 'context', 'namespace'];
    requireValue(exactFields(fields, names) || exactFields(fields, [...names, 'planDigest']), 'Invalid Station registration proof fields.');
    requireValue(exactFields(fields.pins, leafKeys) &&
        leafKeys.every(key => match(fields.pins[key], digest)) && new Set(Object.values(fields.pins)).size === leafKeys.length &&
        match(fields.nativePublicKey, digest) && match(fields.postgresUID, uuid) &&
        match(fields.system, /^[1-9][0-9]{0,19}$/) && match(fields.oid, /^[1-9][0-9]{0,9}$/) &&
        fields.context === context && fields.namespace === namespace &&
        sameWindowsPath(fields.kubectl, kubectl) && sameWindowsPath(fields.kubeconfig, kubeconfig),
        'Preflight did not pin the exact local V2 registration target and actor identities.');
    const plan = canonicalJSON(fields.plan, 4096, 'The Station registration plan is invalid.');
    requireValue(plan && ['tenant', 'binding', 'queue', 'generation', 'voicePod', 'switchCore', 'adapterBoot', 'runtime']
        .every(key => match(plan[key], uuid)), 'The Station registration plan has an invalid scope.');
    const candidate = require('./Callback333NoAnswerProfile.cjs').profileFor('tenant', plan.tenant);
    const noAnswer = Boolean(candidate);
    requireValue(noAnswer ? match(fields.planDigest, digest) && fields.postgresUID === candidate.postgresPod &&
        plan.binding === candidate.binding && plan.queue === candidate.queue && plan.runtime === candidate.runtime &&
        plan.generation === candidate.generation && plan.voicePod === candidate.podUID && plan.switchCore === candidate.acceptanceVoiceCore :
        !Object.hasOwn(fields, 'planDigest'), 'The no-answer Station registration proof does not match its commissioned scope.');
    return { ...fields, scope: plan };
}

function readPhase(text, expected, target) {
    const bad = `Invalid Station registration ${expected} inputs.`;
    const sections = expected === 'recipient' ? ['recipient'] : ['delivery', 'completion'];
    const frame = canonicalJSON(text, 4096, bad);
    const fields = expected === 'recipient' ? ['phase', ...sections] : ['phase', 'grant', ...sections];
    requireValue(exactFields(frame, fields) && frame.phase === expected, bad);
    for (const section of sections) {
        const values = frame[section];
        requireValue(exactFields(values, phaseFields[section]), bad);
        for (const key of phaseFields[section]) {
            const value = values[key];
            if (key.endsWith('Leaf')) {
                requireValue(value === target.pins[key], bad);
            } else if (key === 'nativePublicKey') {
                requireValue(value === target.nativePublicKey, bad);
            } else {
                requireValue(match(value, /(?:Digest|PublicKey)$/.test(key) ? digest : uuid), bad);
            }
        }
        requireValue(new Set(Object.values(values)).size === Object.keys(values).length, bad);
    }
    return frame;
}

function readTransferChallenge(grant, custody, wallNow = Date.now, monotonicNow = () => performance.now()) {
    const bad = 'Station registration transfer challenge did not match the original live window.';
    const utc = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,8}[1-9])?Z$/;
    requireValue(exactFields(grant, ['nonce', 'attempt', 'grantDigest', 'executeUntil']) &&
        custody && match(custody.attempt, uuid) && grant.attempt === custody.attempt &&
        match(grant.nonce, /^(?!0{32}$)[a-f0-9]{32}$/) && match(grant.grantDigest, digest) &&
        match(grant.executeUntil, utc) && match(custody.deadline, utc), bad);
    const precise = value => `${value.slice(0, 19)}.${value.slice(20, -1).padEnd(9, '0')}`;
    requireValue(precise(grant.executeUntil) <= precise(custody.deadline), bad);
    const wallCutoff = Date.parse(grant.executeUntil);
    const start = monotonicNow();
    const window = wallCutoff - wallNow();
    requireValue(window > 0 && window <= 1000 &&
        new Date(wallCutoff).toISOString().slice(0, 19) === grant.executeUntil.slice(0, 19), bad);
    const monotonicCutoff = start + window;
    return {
        ack: { nonce: grant.nonce, grantDigest: grant.grantDigest },
        remaining: () => {
            const remaining = Math.floor(Math.min(wallCutoff - wallNow(), monotonicCutoff - monotonicNow()));
            requireValue(remaining > 0, 'Station registration transfer challenge expired.');
            return remaining;
        },
    };
}

function sqlJSON(text) {
    return `convert_from(decode('${Buffer.from(text, 'utf8').toString('base64')}','base64'),'UTF8')::jsonb`;
}

function sqlInputs(frame, section) {
    return sqlJSON(JSON.stringify(frame[section]));
}

function sqlHello(prefix, target) {
    return `SET idle_session_timeout = '27s';
SET idle_in_transaction_session_timeout = '2s';
SET synchronous_commit = 'on';
SELECT '${prefix}|ready' WHERE SESSION_USER = 'v2_bootstrap' AND CURRENT_USER = 'v2_bootstrap'
      AND current_database() = 'poutine_v2' AND (SELECT system_identifier::text FROM pg_catalog.pg_control_system()) = '${target.system}'
      AND (SELECT oid::text FROM pg_catalog.pg_database WHERE datname = current_database()) = '${target.oid}';\n`;
}

function fastTransferRegistration(target) {
    const noAnswer = require('./Callback333NoAnswerProfile.cjs').profileFor('tenant', target.scope?.tenant);
    return match(target.scope?.tenant, uuid) && (
        (noAnswer && target.scope.tenant === noAnswer.tenant &&
            target.scope.queue === noAnswer.queue && target.scope.binding === noAnswer.binding &&
            target.scope.runtime === noAnswer.runtime && target.scope.voicePod === noAnswer.podUID && target.scope.switchCore === noAnswer.acceptanceVoiceCore) ||
        [diagnosticImages.manual333, diagnosticImages.manual333Retry, diagnosticImages.manual333Next].some(profile =>
            target.scope.tenant === profile.tenant && target.scope.queue === profile.queue && target.scope.binding === profile.binding) ||
        (diagnosticImages.thirteenthReplacement === '332dec13f9' && target.scope.tenant === diagnosticImages.thirteenthTenant) ||
        (diagnosticImages.fourteenthReplacement === '332dec13fa' && target.scope.tenant === diagnosticImages.fourteenthTenant) ||
        (diagnosticImages.fifteenthReplacement === '332dec13fb' && target.scope.tenant === diagnosticImages.fifteenthTenant) ||
        (diagnosticImages.sixteenthReplacement === '332dec13fc' && target.scope.tenant === diagnosticImages.sixteenthTenant) ||
        (diagnosticImages.seventeenthReplacement === '332dec13fd' && target.scope.tenant === diagnosticImages.seventeenthTenant) ||
        (diagnosticImages.eighteenthReplacement === '332dec13fe' && target.scope.tenant === diagnosticImages.eighteenthTenant) ||
        (diagnosticImages.nineteenthReplacement === '332dec13ff' && target.scope.tenant === diagnosticImages.nineteenthTenant));
}

function sqlRegistration(prefix, target, frame) {
    const plan = sqlJSON(target.plan);
    const orderedJoins = frame.phase === 'delivery' && fastTransferRegistration(target) ?
        'SET LOCAL join_collapse_limit = 1;\n' : '';
    const transaction = `BEGIN ISOLATION LEVEL READ COMMITTED;
SET LOCAL search_path = pg_catalog, pg_temp;
SET LOCAL lock_timeout = '250ms';
SET LOCAL statement_timeout = '${frame.phase === 'recipient' ? '2000ms' : '1000ms'}';
${orderedJoins}`;
    if (frame.phase === 'recipient') {
        return `${transaction}DO $registration$
DECLARE result record;
BEGIN
    SELECT * INTO STRICT result FROM v2_voice.register_local_callback_station_recipient(${plan}, ${sqlInputs(frame, 'recipient')});
    IF result.outcome IS NULL OR result.outcome NOT IN ('registered','replayed') OR result.custody_plan IS NULL
        OR octet_length(result.custody_plan) NOT BETWEEN 1 AND 1024 THEN
        RAISE EXCEPTION 'Station recipient registration was refused';
    END IF;
    PERFORM set_config('app.station_driver_recipient', result.outcome, false);
    PERFORM set_config('app.station_driver_custody', replace(encode(convert_to(result.custody_plan,'UTF8'),'base64'), chr(10), ''), false);
END;
$registration$;
COMMIT;
SELECT '${prefix}|recipient|' || current_setting('app.station_driver_recipient') || '|' || current_setting('app.station_driver_custody');
`;
    }
    return `${transaction}DO $registration$
DECLARE delivery_result text; completion_result text;
BEGIN
    delivery_result := v2_voice.register_local_callback_station_delivery(${plan}, ${sqlInputs(frame, 'delivery')});
    IF delivery_result IS NULL OR delivery_result NOT IN ('registered','replayed') THEN
        RAISE EXCEPTION 'Station delivery registration was refused';
    END IF;
    completion_result := v2_voice.register_local_callback_station_completion(${plan}, ${sqlInputs(frame, 'completion')});
    IF completion_result IS NULL OR completion_result NOT IN ('registered','replayed') THEN
        RAISE EXCEPTION 'Station completion registration was refused';
    END IF;
    PERFORM set_config('app.station_driver_delivery', delivery_result, false);
    PERFORM set_config('app.station_driver_completion', completion_result, false);
END;
$registration$;
COMMIT;
SELECT '${prefix}|delivery|' || current_setting('app.station_driver_delivery') || '|' || current_setting('app.station_driver_completion');
`;
}

function readRegistration(line, prefix, target, frame) {
    const [nonce, phase, first, second, ...extra] = line.split('|');
    const bad = 'Station registration did not return one exact committed outcome.';
    requireValue(nonce === prefix && phase === frame.phase && outcome.has(first) && !extra.length && second, bad);
    if (phase === 'delivery') {
        requireValue(outcome.has(second), bad);
        return { phase, delivery: first, completion: second };
    }
    const decoded = Buffer.from(second, 'base64');
    requireValue(decoded.toString('base64') === second, bad);
    const custodyPlan = decoded.toString('utf8');
    const custody = canonicalJSON(custodyPlan, 1024, bad);
    const clock = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?Z$/;
    requireValue(exactFields(custody, ['tenant', 'attempt', 'runtime', 'core', 'generation', 'recipient', 'deadline', 'captureUntil']) &&
        custody.tenant === target.scope.tenant && match(custody.attempt, uuid) && custody.runtime === target.scope.runtime &&
        custody.core === target.scope.switchCore && custody.generation === target.scope.adapterBoot &&
        custody.recipient === frame.recipient.recipient && match(custody.deadline, clock) && match(custody.captureUntil, clock) &&
        Date.parse(custody.captureUntil) - Date.parse(custody.deadline) === 20000 &&
        custody.deadline.slice(19, -1) === custody.captureUntil.slice(19, -1), bad);
    return { phase, outcome: first, custodyPlan };
}

class BoundedLines {
    constructor(stream, limit, count, label) {
        this.limit = limit;
        this.count = count;
        this.label = label;
        this.lines = [];
        this.pending = '';
        stream.on('data', chunk => this.receive(chunk));
        stream.on('end', () => {
            if (this.pending) this.fail();
            this.ended = true;
            this.notify();
        });
        stream.on('error', () => this.fail());
    }

    receive(chunk) {
        if (this.error) return;
        if (chunk.length > (this.limit + 2) * this.count) return this.fail();
        const text = chunk.toString('latin1');
        if (!/^[\r\n\x20-\x7e]*$/.test(text)) return this.fail();
        const lines = (this.pending + text).split('\n');
        this.pending = lines.pop();
        if (this.pending.length > this.limit + 1 || lines.length > this.count ||
            (lines.length === this.count && this.pending.length)) return this.fail();
        for (const value of lines) {
            const line = value.endsWith('\r') ? value.slice(0, -1) : value;
            if (line.length > this.limit || !/^[\x20-\x7e]+$/.test(line)) return this.fail();
            this.lines.push(line);
            this.count--;
        }
        this.notify();
    }

    fail() {
        this.error = new RegistrationError(`Station registration ${this.label} failed.`);
        this.notify();
    }

    notify() {
        if (!this.waiter || (!this.error && !this.ended && !this.lines.length)) return;
        const { resolve: deliver, reject, timer } = this.waiter;
        this.waiter = undefined;
        clearTimeout(timer);
        if (this.error || !this.lines.length) reject(this.error || new RegistrationError(`Station registration ${this.label} closed.`));
        else deliver(this.lines.shift());
    }

    next(ms) {
        requireValue(!this.waiter && ms > 0, `Station registration ${this.label} expired.`);
        return new Promise((deliver, reject) => {
            const timer = setTimeout(() => this.fail(), ms);
            this.waiter = { resolve: deliver, reject, timer };
            this.notify();
        });
    }
}

function verifiedCommand(command, args, timeout, message) {
    const result = spawnSync(command, args, { windowsHide: true, shell: false, encoding: 'utf8', timeout, maxBuffer: 16384 });
    requireValue(!result.error && result.status === 0 && !result.stderr, message);
    return result.stdout;
}

async function waitForClose(closed, milliseconds) {
    if (milliseconds <= 0) return undefined;
    let timer;
    try {
        return await Promise.race([closed, new Promise(finish => { timer = setTimeout(finish, milliseconds); })]);
    } finally {
        clearTimeout(timer);
    }
}

async function main() {
    requireValue(process.argv.length === 3, 'Usage: node Register-CallbackStationAttempt.cjs <planPath>');
    const deadline = performance.now() + 55000;
    const time = max => Math.min(max, Math.floor(deadline - performance.now()));
    const target = readPreflight(verifiedCommand(powershell, ['-NoLogo', '-NoProfile', '-NonInteractive', '-File',
        resolve(__dirname, 'Invoke-CallbackStationOperator.ps1'), '-Action', 'RegistrationPreflight',
        '-PlanPath', resolve(process.argv[2])], 15000, 'Station registration preflight failed.'));
    const flags = ['--kubeconfig', target.kubeconfig, '--context', context, '-n', namespace];
    const podUID = verifiedCommand(target.kubectl, [...flags, '--request-timeout=4s', 'get', 'pod', postgresPod,
        '-o', 'jsonpath={.metadata.uid}'], 5000, 'Station registration could not verify the PostgreSQL pod.');
    requireValue(podUID === target.postgresUID, 'The preflight PostgreSQL pod changed.');

    const prefix = randomBytes(16).toString('hex');
    const child = spawn(target.kubectl, [...flags, 'exec', '-i', postgresPod, '--', 'psql', '-XqAtw',
        '-v', 'ON_ERROR_STOP=1', '-U', 'v2_bootstrap', '-d', 'poutine_v2'], { windowsHide: true, shell: false });
    const input = new BoundedLines(process.stdin, 4096, 2, 'input');
    const responses = new BoundedLines(child.stdout, 4096, 3, 'database response');
    let errorBytes = 0;
    child.on('error', () => responses.fail());
    child.stdin.on('error', () => responses.fail());
    child.stderr.on('error', () => responses.fail());
    child.stderr.on('data', chunk => {
        errorBytes += chunk.length;
        if (errorBytes > 4096) responses.fail();
    });
    process.stdout.on('error', () => { input.fail(); responses.fail(); });
    const closed = new Promise(finish => child.once('close', finish));
    const emit = value => new Promise((done, reject) => {
        process.stdout.write(`${JSON.stringify(value)}\n`, error => {
            if (error) reject(new RegistrationError('Station registration output failed.'));
            else done();
        });
    });
    const exchange = (sql, max, finish = false) => {
        const response = responses.next(time(max));
        if (finish) child.stdin.end(sql + '\\q\n');
        else child.stdin.write(sql);
        return response;
    };
    try {
        requireValue(await exchange(sqlHello(prefix, target), 5000) === `${prefix}|ready`,
            'Station registration SQL session did not match the preflight identity.');
        await emit({ phase: 'ready' });
        let recipientCustody;
        const combineDeliveryClose = fastTransferRegistration(target);
        for (const [phase, inputTimeout, databaseTimeout] of [['recipient', 24000, 2500], ['delivery', 12000, 1250]]) {
            const frame = readPhase(await input.next(time(inputTimeout)), phase, target);
            const transfer = phase === 'delivery' ? readTransferChallenge(frame.grant, recipientCustody) : null;
            const sql = sqlRegistration(prefix, target, frame);
            const closeWithSQL = Boolean(transfer && combineDeliveryClose);
            const reply = await exchange(sql, transfer ? Math.min(databaseTimeout, transfer.remaining()) : databaseTimeout, closeWithSQL);
            const result = readRegistration(reply, prefix, target, frame);
            if (transfer) {
                transfer.remaining();
                if (!closeWithSQL) child.stdin.end('\\q\n');
                requireValue(await waitForClose(closed, time(transfer.remaining())) === 0,
                    'Station registration SQL session did not close cleanly.');
                requireValue(!process.stdout.writableNeedDrain && process.stdout.writableLength === 0,
                    'Station registration acknowledgment output is blocked.');
                result.ack = transfer.ack;
            } else {
                recipientCustody = JSON.parse(result.custodyPlan);
            }
            if (input.error || responses.error) throw input.error || responses.error;
            if (transfer) transfer.remaining();
            await emit(result);
        }
    } finally {
        process.stdin.pause();
        child.stdin.destroy();
        if (await waitForClose(closed, 500) === undefined) {
            child.kill();
            await waitForClose(closed, 500);
        }
    }
}

if (require.main === module) {
    main().catch(error => {
        process.stderr.write(`${error instanceof RegistrationError ? error.message : 'Station registration failed.'}\n`);
        process.exitCode = 1;
    });
}

module.exports = { BoundedLines, canonicalJSON, readPhase, readPreflight, readRegistration, readTransferChallenge, sqlHello, sqlRegistration };
