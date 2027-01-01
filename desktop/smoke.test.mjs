import test from 'node:test';
import assert from 'node:assert/strict';
import { execFile, execFileSync } from 'node:child_process';
import { promisify } from 'node:util';
import { join } from 'node:path';
import { mkdirSync, mkdtempSync, appendFileSync, readFileSync, writeFileSync } from 'node:fs';
import electron from 'electron';
import { liveKitBinary, startServer } from '../web/e2e/harness.mjs';

test('two Electron profiles receive voice and screen, then reopen signed in', async () => {
  const duration = Number(process.env.HEARTH_CALL_MS || 0);
  if (!Number.isSafeInteger(duration) || duration < 0 || duration > 7200000)
    throw Error('HEARTH_CALL_MS must be an integer from 0 through 7200000');
  let report;
  if (duration) {
    const base = join(import.meta.dirname, '../web/e2e/artifacts');
    mkdirSync(base, {recursive:true});
    report = join(mkdtempSync(join(base, 'call-')), 'events.jsonl');
    console.log('Call report', report);
  }
  const record = state => {
    if (report) appendFileSync(report, JSON.stringify({time:new Date().toISOString(), state}) + '\n');
  };
  const packaged = process.env.HEARTH_TEST_SERVER;
  if (packaged) {
    assert.deepEqual(execFileSync(packaged, ['--license'], {timeout:10000, windowsHide:true}),
      readFileSync(join(import.meta.dirname, '../LICENSE')));
  }
  if (!packaged && !liveKitBinary()) throw Error('Provide tools/livekit or LIVEKIT_BIN');
  const server = await startServer({ voice: true, packaged });
  let stage = 'startup';
  try {
    for (let i = 0; i < 100 && !server.log().includes('Certificate:'); i++)
      await new Promise(resolve => setTimeout(resolve, 100));
    const env = { ...process.env, HEARTH_TEST_URL: server.url, HEARTH_TEST_CODE: server.setupCode,
      HEARTH_TEST_FP: /Certificate:\s+(sha256\/\S+)/.exec(server.log())?.[1] };
    if (report) env.HEARTH_CALL_REPORT = report;
    delete env.ELECTRON_RUN_AS_NODE;
    delete env.PORTABLE_EXECUTABLE_FILE;
    delete env.HEARTH_URL;
    const profile = join(server.dir, 'shell');
    const shell = (mode, dir = profile) => promisify(execFile)(electron, ['--user-data-dir=' + dir,
      join(import.meta.dirname, 'shell-smoke.js'), mode], {
      env: {...env, HEARTH_TEST_PROFILE:dir}, timeout: 30000, windowsHide: true,
    });
    stage = 'invite';
    await shell('invite');
    const file = join(profile, 'settings.json');
    const settings = JSON.parse(readFileSync(file, 'utf8'));
    settings.pins['127.0.0.1'] = 'sha256/' + Buffer.alloc(32).toString('base64');
    // Carry over the saved settings without reusing Chromium's profile lock.
    const changed = join(server.dir, 'changed');
    mkdirSync(changed);
    writeFileSync(join(changed, 'settings.json'), JSON.stringify(settings));
    stage = 'certificate';
    await shell('changed', changed);
    for (const mode of ['join', 'reopen']) {
      stage = mode;
      await promisify(execFile)(electron, ['--user-data-dir=' + join(server.dir, 'electron'),
        join(import.meta.dirname, 'e2e-smoke.js'), mode], { env, timeout: 80000 + (mode === 'join' ? duration : 0), windowsHide: true });
    }
  } catch (error) {
    const output = error.stderr || '';
    const step = [...output.matchAll(/HEARTH_STAGE ([a-z-]+)/g)].at(-1)?.[1] || 'start';
    const line = /(?:e2e-smoke|shell-smoke)\.js:(\d+)/.exec(output)?.[1] || 'unknown';
    const reason = error.killed ? 'timeout' : /timed out waiting/.test(output) ? 'wait' : 'error';
    console.error('HEARTH_FAILURE', stage, step, reason, 'line', line);
    record('failed');
    throw error;
  } finally {
    await server.stop();
  }
  record('passed');
});
