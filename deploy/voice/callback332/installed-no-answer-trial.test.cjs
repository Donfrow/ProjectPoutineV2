'use strict';

const assert = require('node:assert/strict');
const { test } = require('node:test');
const { waitForNoAnswerTrialCutoffs } = require('./installed-physical-acceptance.cjs');

test('06 recovery waits strictly beyond the original response capture window', async () => {
    const deadline = 100000;
    const capture = deadline + 10000;
    let clock = deadline - 125;
    let slept = 0;
    await waitForNoAnswerTrialCutoffs(deadline, capture, () => clock, async millis => { slept = millis; clock += millis; });
    assert.equal(slept, 10375);
    assert.ok(clock > capture);
    await waitForNoAnswerTrialCutoffs(deadline, capture, () => clock, async () => assert.fail('Already past capture'));
});

test('06 recovery uses the full reviewed capture ceiling before Host readback and refuses early or changed clocks', async () => {
    const deadline = 100000;
    let clock = deadline;
    await waitForNoAnswerTrialCutoffs(deadline, undefined, () => clock, async millis => { clock += millis; });
    assert.equal(clock, deadline + 30250);
    await assert.rejects(waitForNoAnswerTrialCutoffs(deadline, deadline + 30001, () => clock), /cutoffs are unavailable/);
    await assert.rejects(waitForNoAnswerTrialCutoffs(deadline, deadline + 10000, () => deadline, async () => {}), /has not elapsed/);
    await assert.rejects(waitForNoAnswerTrialCutoffs(deadline, deadline + 30000, () => deadline - 31000), /cutoffs are unavailable/);
});
