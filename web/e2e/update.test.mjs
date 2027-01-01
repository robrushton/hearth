// The server updating itself: a stand-in for GitHub has a newer build, and an
// admin installs it from Server settings. Windows only, as released servers are.

import { test, before, after } from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdtempSync, readFileSync, readdirSync, rmSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { startServer, launchBrowser, buildServer, liveKitBinary } from './harness.mjs';

const skip = process.platform === 'win32' ? false : 'released servers are Windows programs';
let github, server, browser, ada, bob, dir;
let served; // what the download gives
const versionOf = (page) => page.eval(`return (await (await fetch('/api/me')).json()).version`).catch(() => '');

before(async () => {
  if (skip) return;
  dir = mkdtempSync(join(tmpdir(), 'hearth-new-'));
  buildServer(join(dir, 'new.exe'), { version: '0.3.0' });
  const good = readFileSync(join(dir, 'new.exe'));
  served = Buffer.concat([good, Buffer.from('tampered')]);
  const digest = 'sha256:' + createHash('sha256').update(good).digest('hex');
  github = createServer((req, res) => {
    if (req.url === '/repos/someone/hearth/releases/latest') return res.end(JSON.stringify({ tag_name: 'v0.3.0', assets: [{ name: 'hearth-server.exe', digest }] }));
    if (req.url === '/someone/hearth/releases/download/v0.3.0/hearth-server.exe') return res.end(served);
    res.writeHead(404).end();
  });
  github.good = good;
  await new Promise((r) => github.listen(0, '127.0.0.1', r));
  const at = `http://127.0.0.1:${github.address().port}`;
  server = await startServer({ voice: !!liveKitBinary(), vars: { version: '0.2.9', updateRepo: 'someone/hearth', updateAPI: at, updateSite: at } });
  browser = await launchBrowser();
  [ada, bob] = await Promise.all([browser.newPage(), browser.newPage()]);
  await ada.signUp(server.url, server.setupCode, 'ada', 'Ada');
  const code = await ada.eval(`return (await (await fetch('/api/invites', { method: 'POST', headers: { 'content-type': 'application/json' }, body: '{}' })).json()).code`);
  await bob.signUp(server.url, code, 'bob', 'Bob');
});

after(async () => {
  // A failed browser teardown must not leave the HTTP fixture listening.
  github?.close();
  github?.closeAllConnections();
  try {
    await browser?.close();
  } finally {
    if (server) {
      try {
        // Only the replacement in this run's temporary directory can be stopped.
        execFileSync('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command', `
          $ErrorActionPreference = 'Stop'
          Get-Process -Name hearth -ErrorAction SilentlyContinue |
            Where-Object { $_.Path -eq $env:HEARTH_TEST_EXE } |
            ForEach-Object { $_.Kill(); if (!$_.WaitForExit(10000)) { throw 'server did not exit' } }
          exit 0`], {
          timeout: 20000, windowsHide: true,
          env: { ...process.env, HEARTH_TEST_EXE: join(server.dir, 'hearth.exe') },
        });
      } finally {
        await server.stop();
      }
    }
    if (dir) rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  }
});

async function update() {
  await ada.click('.update button', 'Update…');
  await ada.click('.update button', 'Update and restart now');
}

test('a download that does not match its checksum is not installed', { skip }, async () => {
  await ada.send_('before the update');
  await ada.waitFor(`document.querySelector('.update-dot')`, { what: 'the mark on the settings button' });
  await ada.eval(`document.querySelector('button[title^="Server settings"]').click()`);
  if (process.env.SHOTS) await ada.screenshot('update-offer');
  await update();
  await ada.waitFor(`document.querySelector('.update .error')?.innerText.includes('checksum')`, { what: 'the error' });
  assert.equal(await versionOf(ada), '0.2.9');
  assert.deepEqual(readdirSync(server.dir).filter((f) => f.endsWith('.exe')), ['hearth.exe']);
  assert.equal(await bob.eval(`return (await fetch('/api/admin/update', { method: 'POST' })).status`), 403);
});

test('an admin installs the new version, and everyone ends up on it', { skip }, async () => {
  served = github.good;
  // Bob is typing: his page waits with reloading so he doesn't lose it.
  await bob.eval(`window.same = true; const t = document.querySelector('main textarea'); t.value = 'half a thought'; t.dispatchEvent(new Event('input', { bubbles: true }));`);
  await ada.eval(`window.same = true`);
  await update();
  await ada.waitFor(`!window.same && document.querySelector('main textarea') && document.body.innerText.includes('before the update')`, { timeout: 40000, what: 'the reloaded page' });
  assert.equal(await versionOf(ada), '0.3.0');
  assert.equal(await ada.eval(`return !!document.querySelector('.update-dot')`), false, 'nothing newer now');
  if (liveKitBinary()) {
    await ada.eval(`for (let i = 0; i < 100; i++) {
      if ((await (await fetch('/api/admin/health')).json()).livekitOk) return;
      await new Promise((r) => setTimeout(r, 200));
    }
    throw new Error('voice did not come back');`);
  }
  assert.ok(existsSync(join(server.dir, 'hearth.old.exe')), 'the old program is kept');
  assert.ok(!existsSync(join(server.dir, 'hearth.new.exe')));
  assert.equal(readdirSync(join(server.dir, 'data', 'backups')).filter((f) => f.endsWith('.zip')).length, 1);

  await bob.waitFor(`document.querySelector('.dot.on')`, { timeout: 20000, what: 'Bob reconnected' });
  assert.equal(await bob.eval(`return window.same && document.querySelector('main textarea').value`), 'half a thought');
  await bob.send_('done typing');
  await bob.waitFor(`!window.same && document.body.innerText.includes('done typing')`, { timeout: 15000, what: "Bob's page to reload" });
});
