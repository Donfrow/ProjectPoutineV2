'use strict';

const profiles = require('./CallbackStationDiagnosticImages.json');

// Only these immutable commissions are recognized. Preserve chronological order
// so every successor is checked against all of its retired predecessors.
const trials = new Map([
    ['333dec1606', 'installedNoAnswer333'],
    ['333dec1607', 'installedNoAnswer333Successor'],
    ['333dec1608', 'installedNoAnswer333Retry'],
    ['333dec1609', 'installedNoAnswer333Ninth'],
    ['333dec1610', 'installedNoAnswer333Tenth'],
    ['333dec1611', 'installedNoAnswer333Eleventh'],
]);

function trialNumber(scope) {
    if (!trials.has(scope)) throw new Error('Unrecognized no-answer trial.');
    return scope.slice(-2);
}

function installedProfile(scope, registry = profiles) {
    trialNumber(scope);
    const pins = registry[trials.get(scope)];
    if (pins?.candidateScope !== scope || pins.replacementScope !== scope) {
        throw new Error('Missing exact no-answer trial profile.');
    }
    for (const [previous, name] of trials) {
        if (previous === scope) break;
        const archived = registry[name];
        if (!archived || archived.replacementScope !== previous || archived.candidateScope !== previous) {
            throw new Error('Missing archived no-answer trial profile.');
        }
        const oldLeaves = [archived.stationLeaf, archived.recipientLeaf, archived.applyLeaf];
        if (['tenant','binding','runtime','generation','deliveryCredentialScope'].some(key => !pins[key] || pins[key] === archived[key]) ||
            [pins.stationLeaf, pins.recipientLeaf, pins.applyLeaf].some(leaf => leaf && oldLeaves.includes(leaf))) {
            throw new Error('No-answer successor reuses archived identity or trust.');
        }
    }
    return pins;
}

function profileFor(key, value) {
    if (!value || !['tenant','rollout','runtime'].includes(key)) return undefined;
    const matches = [...trials].filter(([, name]) => profiles[name]?.[key] === value);
    if (matches.length > 1) throw new Error('Ambiguous no-answer trial identity.');
    return matches.length ? installedProfile(matches[0][0]) : undefined;
}

module.exports = { installedProfile, trialNumber, profileFor };
