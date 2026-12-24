'use strict';

const { execFile, execFileSync } = require('node:child_process');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { waitForInstalledCallLaterResume } = require('./installed-call-later-resume.cjs');

async function main(container, clone) {
    if (!/^[a-f0-9]{64}$/.test(container) || !/^\d{15,20}$/.test(clone) || clone === '7714077369538420775') {
        throw new Error('Expected an isolated fixture container and database identity.');
    }
    const args = ['--context', 'desktop-linux', 'exec', '-i', container,
        'psql', '-XqAtw', '-v', 'ON_ERROR_STOP=1', '-U', 'v2_bootstrap', '-d', 'poutine_v2'];
    const run = statement => execFileSync('docker', args, { input: statement, encoding: 'utf8', timeout: 8000 });
    if (run('SELECT system_identifier FROM pg_control_system();').trim() !== clone) {
        throw new Error('The isolated database identity changed.');
    }
    const { scope, receipt } = JSON.parse(readFileSync(0, 'utf8'));
    const work = readFileSync(join(__dirname, 'Check-ManualStationResume.sql'), 'utf8').replace(/\r\n/g, '\n');
    let roles;
    const result = await waitForInstalledCallLaterResume(query => {
        const state = run(`BEGIN READ ONLY;\n${query}\nCOMMIT;`);
        if (!roles && state.trim() === 'before_due') {
            roles = new Promise(resolve => {
                const worker = execFile('docker', args, { timeout: 85000 }, error => resolve(error));
                worker.stdin.on('error', () => {});
                worker.stdin.end(work);
            });
        }
        return state;
    }, scope, receipt);
    const workerError = await roles;
    if (workerError) throw workerError;
    if (result.revision !== receipt.revision + 1 || result.source !== scope.source || !result.observedBeforeDue) {
        throw new Error('Installed reader returned a different revision or source.');
    }
    process.stdout.write('Exact scan and resume roles, original rank, fresh replay and installed resume reader passed.\n');
}

main(...process.argv.slice(2)).catch(error => {
    process.stderr.write(`${error.message}\n`);
    process.exitCode = 1;
});
