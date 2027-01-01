const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { loadProfile, saveProfile, registerProtocol } = require('./profile.js');

function profile(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-profile-'));
  t.after(() => fs.rmSync(dir, { recursive: true }));
  return path.join(dir, 'settings.json');
}

test('first launch and upgrade preserve the original cookie partition, trust and bindings', t => {
  const file = profile(t);
  assert.deepEqual(loadProfile(file).servers, []);
  const origin = 'https://chat.test:8443';
  const pins = { 'chat.test': 'trusted fingerprint' };
  fs.writeFileSync(file, JSON.stringify({ server: origin, pins, keybinds: { mute: 'F8' } }));
  const migrated = loadProfile(file);
  assert.deepEqual(migrated.servers, [{ origin, name: '', partition: '' }]);
  assert.equal(migrated.active, origin);
  assert.deepEqual(migrated.pins, pins);
  assert.equal(migrated.keybinds.mute, 'F8');
  migrated.servers.push({ origin: 'https://another.test', name: 'Test', partition: 'persist:server-987' });
  migrated.active = migrated.servers[1].origin;
  saveProfile(file, migrated);
  assert.deepEqual(loadProfile(file), migrated);
  fs.writeFileSync(file, '{');
  assert.deepEqual(loadProfile(file), migrated);
});

test('fallback settings cannot bring back a removed server', t => {
  const file = profile(t);
  const settings = loadProfile(file);
  settings.servers.push({ origin: 'https://one.test', name: '', partition: '' });
  saveProfile(file, settings);
  settings.servers = [];
  saveProfile(file, settings);
  fs.writeFileSync(file, 'null');
  assert.deepEqual(loadProfile(file).servers, []);
});

test('portable startup preserves installed invite handling, repairs a missing handler', async () => {
  const calls = [];
  const app = {
    isPackaged: true,
    getApplicationInfoForProtocol: async () => ({ path: 'C:/installed/Hearth.exe' }),
    setAsDefaultProtocolClient: (...args) => calls.push(args),
  };
  const exe = 'D:/Hearth-Portable.exe';
  await registerProtocol(app, 'hearth', exe, () => true);
  assert.equal(calls.length, 0);
  await registerProtocol(app, 'hearth', exe, () => false);
  await registerProtocol(app, 'hearth');
  app.isPackaged = false;
  await registerProtocol(app, 'hearth');
  assert.deepEqual(calls, [['hearth', exe, []], ['hearth']]);
});

test('Windows application identity and version agree across builds', () => {
  const pkg = require('./package.json');
  const lock = require('./package-lock.json');
  assert.equal(pkg.version, lock.version);
  assert.equal(pkg.version, lock.packages[''].version);
  assert.equal(pkg.build.appId, 'app.hearth.desktop');
  assert.equal(pkg.build.nsis.perMachine, false);
  assert.deepEqual(pkg.build.protocols[0].schemes, ['hearth']);
});

test('release metadata must match the installer version, size and bytes', () => {
  const { verifyUpdate } = require('./release-files');
  const bytes = Buffer.from('setup');
  const sha512 = require('node:crypto').createHash('sha512').update(bytes).digest('base64');
  const path = 'Hearth-Setup-1.2.3.exe';
  const manifest = { version:'1.2.3', path, sha512, files:[{url:path, size:bytes.length, sha512}] };
  verifyUpdate('1.2.3', manifest, bytes);
  assert.throws(() => verifyUpdate('1.2.4', manifest, bytes));
  assert.throws(() => verifyUpdate('1.2.3', manifest, Buffer.from('other')));
  manifest.files[0].size++;
  assert.throws(() => verifyUpdate('1.2.3', manifest, bytes));
});

test('both clients declare MIT and distribute the repository license', () => {
  const license = fs.readFileSync(path.join(__dirname,'../LICENSE'), 'utf8');
  assert.match(license, /^MIT License/);
  assert.match(license, /THE SOFTWARE IS PROVIDED "AS IS"/);
  for (const name of ['desktop','web']) {
    assert.equal(require('../' + name + '/package.json').license, 'MIT');
    assert.equal(require('../' + name + '/package-lock.json').packages[''].license, 'MIT');
  }
  const {build} = require('./package.json');
  assert.ok(license.includes(build.copyright));
  assert.ok(build.extraResources.some(r => r.from === '../LICENSE' && r.to === 'LICENSE-Hearth.txt'));
});
