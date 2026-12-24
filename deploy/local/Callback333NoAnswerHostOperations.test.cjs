'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { PassThrough } = require('node:stream');
const { resolve, join } = require('node:path');
const { tmpdir } = require('node:os');
const { createHash, randomUUID } = require('node:crypto');
const { writeFileSync, unlinkSync } = require('node:fs');
const child = require('node:child_process');
const { installedNoAnswer333Successor: pins } = require('./CallbackStationDiagnosticImages.json');

test('warm acquisition and publishers hold one attempt, perform no early writes and reject reuse', async t => {
    const attempt = randomUUID();
    const original = child.spawn;
    const transcripts = [];
    const host = require.resolve('./Callback333NoAnswerHostOperations.cjs');
    delete require.cache[host];
    t.after(() => { child.spawn = original; delete require.cache[host]; });
    child.spawn = (_path, args) => {
        const actor = Object.assign(new EventEmitter(), { stdin:new PassThrough(), stdout:new PassThrough(), stderr:new PassThrough(),
            kill() { this.killed = true; } });
        const record = { args, bytes:'' };
        transcripts.push(record);
        const sql = args.includes('psql');
        if (!sql) {
            const script = Buffer.from(args.at(-1).split(' ')[3],'base64').toString();
            assert.ok(script.includes('NO_ANSWER_PREPARED ' + attempt));
            assert.match(script,/read -r -n 80 frame[\s\S]*head -c 2049/);
            if (process.env.V2_TEST_NO_ANSWER_BASH) {
                const gate = script.slice(script.indexOf('IFS='),script.indexOf('set --'));
                const input = 'b'.repeat(64)+' '+(Date.now()+1000)+'\n{"identity":true}';
                assert.equal(child.execFileSync(process.env.V2_TEST_NO_ANSWER_BASH,['-ec',gate+'cat'],
                    { input,encoding:'utf8',windowsHide:true }), '{"identity":true}');
            }
        }
        actor.stdin.on('data', chunk => { record.bytes += chunk; });
        queueMicrotask(() => actor.stdout.write('NO_ANSWER_PREPARED '+attempt+'\n'));
        actor.stdin.on('end', () => {
            const wire = record.bytes.slice(record.bytes.indexOf('\n')+1);
            actor.stdout.end((sql ? 't' : createHash('sha256').update(wire).digest('hex'))+'\n');
            setImmediate(() => actor.emit('close',0));
        });
        return actor;
    };
    const { prepareInstalledNoAnswerOperations } = require(host);
    const path = join(tmpdir(), 'no-answer-'+attempt+'.json');
    const interaction = randomUUID();
    const scope = { tenant:pins.tenant, binding:pins.binding, queue:pins.queue, agent:pins.agent, interaction, runtime:pins.runtime,
        switchCore:pins.acceptanceVoiceCore, adapterBoot:randomUUID(), voicePod:pins.podUID, tokenDigest:'f'.repeat(64), offerRevision:2 };
    writeFileSync(path, JSON.stringify(scope), { flag:'wx' });
    t.after(() => unlinkSync(path));
    const target = { scope,noAnswer:true,context:'k3d-projectpoutine-v2-dev',namespace:'projectpoutine-v2',system:'7714077369538420775',
        oid:'16384',postgresUID:pins.postgresPod,planDigest:'d'.repeat(64),kubectl:'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe',
        kubeconfig:resolve(__dirname,'../../bin/projectpoutine-v2/kubeconfig.yaml') };
    const deadline = Math.ceil(Date.now()/1000)*1000 + 22000;
    const stamp = millis => new Date(millis).toISOString().replace('.000Z','Z');
    const prepared = await prepareInstalledNoAnswerOperations({ target,path,interaction,agentId:pins.agent,
        current:{ resumeScope:{ ...scope, source:randomUUID(), originalEnqueuedAt:stamp(deadline-30000) } },
        worker:{attempt,nonce:randomUUID(),deadline:stamp(deadline)},
        registration:{ prepared:{ recipientFrame:{ recipient:{ recipient:randomUUID(),readinessNonce:randomUUID() } } } },
        sql:async () => JSON.stringify({ cohort:randomUUID(),digest:target.planDigest }),
        kubectl:async args => {
            const lane = args[2].split('-')[4];
            const role = lane === 'apply' ? lane : lane+'_report';
            const dsn = 'postgres://v2_callback_no_answer_'+role+':'+'a'.repeat(64)+'@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable';
            return JSON.stringify({ immutable:true,metadata:{uid:pins[lane+'DSNSecretUID'],labels:{
                'projectpoutine.callback-replacement':pins.replacementScope,'projectpoutine.callback-tenant':pins.tenant,
                'projectpoutine.callback-purpose':'no-answer-'+lane+'-db'}}, data:{dsn:Buffer.from(dsn).toString('base64')} });
        } });
    const { operations,publication } = prepared;
    t.after(operations.stopTransports);
    await operations.prepareTransports();
    assert.equal(transcripts.length,3);
    assert.match(transcripts[0].bytes,/^SELECT 'NO_ANSWER_PREPARED .* WHERE v2_voice.callback_333_07_live_target\(\);\n$/);
    assert.ok(transcripts.slice(1).every(item => !item.bytes));
    const readyUntil = deadline-15000;
    const lane = { ...prepared.scope, readyUntil, readyUntilStamp:stamp(readyUntil), forwardUntil:readyUntil-2350, acquisitionToken:randomUUID() };
    const { signal } = new AbortController();
    assert.ok(await operations.prepareOnce(lane,signal));
    await assert.rejects(operations.prepareOnce(lane,signal));
    assert.match(transcripts[0].bytes,/acquire_callback_333_07_live_actors/);
    assert.ok(await publication.publishAdmission(lane,signal));
    const claim = JSON.stringify({ tenant:lane.tenant,attempt,runtime:lane.runtime,core:lane.switchCore,generation:lane.adapterBoot,
        digest:scope.tokenDigest,statusMac:'e'.repeat(64),issuedAt:stamp(readyUntil-5000),deadline:lane.claimDeadline });
    assert.ok(await publication.publishWitnessScope({ ...lane,role:'station' },signal,claim));
    await assert.rejects(publication.publishWitnessScope({ ...lane,role:'station' },signal,claim));
    assert.equal(transcripts.length,3);
});
