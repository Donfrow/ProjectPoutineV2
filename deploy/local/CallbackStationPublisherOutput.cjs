'use strict';

const podJSONLimit = 512 * 1024;

function boundedOutput(limit = 100000) {
    const chunks = [];
    let bytes = 0;
    let exceeded = false;
    return {
        add(chunk) {
            if (exceeded || bytes + chunk.length > limit) {
                exceeded = true;
                return false;
            }
            bytes += chunk.length;
            chunks.push(chunk);
            return true;
        },
        get exceeded() { return exceeded; },
        text() { return Buffer.concat(chunks, bytes).toString('utf8'); },
    };
}

module.exports = { boundedOutput, podJSONLimit };
