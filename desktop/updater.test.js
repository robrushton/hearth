const { test } = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { createUpdater, releasesPage } = require('./updater.js');

const YML = 'owner: some-one\nrepo: hearth.releases\nprovider: github\nupdaterCacheDirName: x\n';

function setup(t, portable) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-upd-'));
  t.after(() => fs.rmSync(dir, { recursive: true }));
  const configFile = path.join(dir, 'app-update.yml');
  fs.writeFileSync(configFile, YML);
  const fake = Object.assign(new EventEmitter(), { installs: 0, quitAndInstall() { this.installs++; } });
  const changes = [];
  const u = createUpdater({ load: () => fake, configFile, portable, onChange: (s) => changes.push({ ...s }), log() {} });
  return { fake, changes, u };
}

test('releases page', () => {
  assert.equal(releasesPage(YML), 'https://github.com/some-one/hearth.releases/releases/latest');
  assert.equal(releasesPage('provider: generic\nurl: http://x'), '');
});

test('a build with no release repo never loads the updater', () => {
  const u = createUpdater({ load: () => assert.fail('loaded'), configFile: '/nope/app-update.yml', onChange() {} });
  assert.equal(u.enabled, false);
  u.start();
});

test('installed: downloads, then installs only once ready', (t) => {
  const { fake, changes, u } = setup(t, false);
  assert.equal(fake.autoDownload, true);
  fake.emit('update-available', { version: '0.2.0' });
  u.install();
  assert.equal(fake.installs, 0);
  fake.emit('update-downloaded', { version: '0.2.0' });
  assert.deepEqual(changes, [{ status: 'ready', version: '0.2.0' }]);
  u.install();
  assert.equal(fake.installs, 1);
});

test('portable: only says there is a new version', (t) => {
  const { fake, changes, u } = setup(t, true);
  assert.equal(fake.autoDownload, false);
  assert.equal(fake.autoInstallOnAppQuit, false);
  fake.emit('update-available', { version: '0.2.0' });
  assert.deepEqual(changes, [{ status: 'available', version: '0.2.0' }]);
  u.install();
  assert.equal(fake.installs, 0);
});

test('repeated restart clicks install once and a failure permits a retry', t => {
  const { fake, u } = setup(t, false);
  fake.emit('update-downloaded', { version: '0.2.5' });
  u.install();
  u.install();
  assert.equal(fake.installs, 1);
  fake.emit('error', new Error('file locked'));
  u.install();
  assert.equal(fake.installs, 2);
});

test('offline check is recoverable and a failed download cannot install', async t => {
  const { fake, u } = setup(t, false);
  fake.checkForUpdates = async () => { throw new Error('offline'); };
  await assert.rejects(u.check(), /offline/);
  fake.checkForUpdates = async () => ({ isUpdateAvailable: true, updateInfo: { version: '0.2.5' }, downloadPromise: Promise.reject(new Error('interrupted')) });
  assert.equal(await u.check(), '0.2.5');
  u.install();
  assert.equal(fake.installs, 0);
});
