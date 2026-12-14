'use strict';

const assert = require('node:assert/strict');
const { test } = require('node:test');
const { boundedOutput, podJSONLimit } = require('./CallbackStationPublisherOutput.cjs');

test('the installed Pod metadata can exceed the publisher reply limit', () => {
    const snapshot = Buffer.from(JSON.stringify({ items: [{ fixtures: 'x'.repeat(286243) }] }));
    const reply = boundedOutput();
    const pod = boundedOutput(podJSONLimit);
    for (let offset = 0; offset < snapshot.length; offset += 16384) {
        const chunk = snapshot.subarray(offset, offset + 16384);
        reply.add(chunk);
        assert.equal(pod.add(chunk), true);
    }
    assert.equal(reply.exceeded, true);
    assert.equal(pod.exceeded, false);
    assert.deepEqual(Buffer.from(pod.text()), snapshot);
});

test('the byte limit handles split UTF-8 and rejects a trailing chunk permanently', () => {
    const euro = Buffer.from('€');
    const response = boundedOutput(euro.length);
    assert.equal(response.add(euro.subarray(0, 1)), true);
    assert.equal(response.add(euro.subarray(1)), true);
    assert.equal(response.text(), '€');
    assert.equal(response.add(Buffer.from('!')), false);
    assert.equal(response.add(Buffer.alloc(0)), false);
    assert.equal(response.exceeded, true);
});
