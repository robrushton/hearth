// Real NSIS install, update, downgrade and uninstall under a disposable
// application ID. Never register the Hearth scheme or launch the real profile.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import { createRequire } from 'node:module';

if (process.platform !== 'win32') throw new Error('This check requires Windows');
const require = createRequire(import.meta.url);
const asar = require('@electron/asar');
const root = resolve(import.meta.dirname, '..');
const dir = mkdtempSync(join(tmpdir(), 'ht-'));
const id = 'HearthTest' + randomBytes(6).toString('hex');
const target = join(dir, 'installed');
const exe = join(target, id + '.exe');
const uninstall = join(target, 'Uninstall ' + id + '.exe');
const profile = join(process.env.APPDATA, id);
const link = join(process.env.APPDATA, 'Microsoft', 'Windows', 'Start Menu', 'Programs', id + '.lnk');
assert.ok(!existsSync(profile) && !existsSync(link));
const options = { windowsHide: true, timeout: 180000, stdio: 'inherit' };
const read = path => JSON.parse(readFileSync(path, 'utf8'));
const baseline = 'v0.2.4';
let stage = 'prepare';
process.on('uncaughtExceptionMonitor', error => {
  // Child commands may contain private paths. Only report the test stage,
  // source line and error category to the GitHub check annotation.
  const line = /windows-install\.mjs:(\d+)/.exec(error.stack)?.[1] || 'unknown';
  console.error('::error title=Windows installer::' + stage + ' line ' + line + ' ' + (error.code || error.name));
});

function build(source) {
  const manifest = join(source, 'package.json');
  const pkg = read(manifest);
  pkg.name = id.toLowerCase();
  pkg.productName = pkg.build.productName = id;
  pkg.build.appId = 'app.hearth.test.' + id;
  pkg.build.protocols = [{ name: id, schemes: [id.toLowerCase()] }];
  pkg.build.nsis.shortcutName = id;
  pkg.build.nsis.createDesktopShortcut = false;
  pkg.build.nsis.runAfterFinish = false;
  pkg.build.compression = 'store';
  writeFileSync(manifest, JSON.stringify(pkg));
  stage = 'dependencies ' + pkg.version;
  execFileSync('cmd.exe', ['/d','/c','npm.cmd ci --no-audit --no-fund'], { ...options, cwd: source });
  const builder = join(source, 'node_modules', 'electron-builder', 'out', 'cli', 'cli.js');
  stage = 'package ' + pkg.version;
  execFileSync(process.execPath, [builder, '--win', 'nsis', '--publish', 'never'], { ...options, timeout: 360000, cwd: source });
  return { installer: join(source, 'dist', 'Hearth-Setup-' + pkg.version + '.exe'), version: pkg.version };
}

function install(build, update = false) {
  stage = (update ? 'replace ' : 'install ') + build.version;
  const args = update ? ['--updated', '/S'] : ['/S', '/D=' + target];
  execFileSync(build.installer, args, options);
  assert.ok(existsSync(exe) && existsSync(uninstall), 'missing executable or uninstaller');
  const archive = join(target, 'resources', 'app.asar');
  asar.uncache(archive); // NSIS replaces the archive at the same path.
  const pkg = JSON.parse(asar.extractFile(archive, 'package.json'));
  assert.equal(pkg.version, build.version);
  assert.ok(asar.extractFile(archive, 'main.js').length);
  assert.ok(existsSync(link), 'missing Start menu shortcut');
  console.log('Installed and verified', pkg.version);
}

try {
  const previous = join(dir, 'previous');
  const current = join(dir, 'candidate');
  mkdirSync(previous);
  const tar = join(dir, 'previous.tar');
  execFileSync('git', ['archive', '--format=tar', '--output', tar, baseline, 'desktop'], { ...options, cwd: root });
  execFileSync('tar.exe', ['-xf', tar, '-C', previous], options);
  cpSync(import.meta.dirname, current, { recursive: true,
    filter: src => !['node_modules','dist','.git'].includes(src.split(/[\\/]/).pop()) });
  cpSync(join(root, 'LICENSE'), join(dir, 'LICENSE'));
  const old = build(join(previous, 'desktop'));
  const next = build(current);
  assert.notEqual(old.version, next.version);
  install(old);
  mkdirSync(profile, {recursive:true});
  const settingsFile = join(profile, 'settings.json');
  const settings = {servers:[{origin:'https://example.test', partition:'persist:test', name:'Example'}],
    active:'https://example.test', pins:{'example.test':'sample'}, keybinds:{mute:'F8'}};
  writeFileSync(settingsFile, JSON.stringify(settings));
  for (const build of [next, old]) {
    install(build, true);
    if (build === next) {
      stage = 'installed license';
      assert.deepEqual(readFileSync(join(target, 'resources', 'LICENSE-Hearth.txt')), readFileSync(join(root, 'LICENSE')));
    }
    if (build === next && process.argv.includes('--smoke')) {
      stage = 'installed app smoke';
      const env = { ...process.env, HEARTH_TEST_ARCHIVE: join(target, 'resources', 'app.asar') };
      delete env.HEARTH_CALL_MS;
      execFileSync(process.execPath, ['--test','smoke.test.mjs'], { ...options, cwd:import.meta.dirname, env });
    }
    stage = 'settings ' + build.version;
    assert.deepEqual(read(settingsFile), settings);
  }
  stage = 'uninstall';
} finally {
  if (existsSync(uninstall)) {
    execFileSync(uninstall, ['/S'], options);
    for (let i = 0; i < 100 && (existsSync(exe) || existsSync(link)); i++) await sleep(100);
    assert.ok(!existsSync(exe) && !existsSync(link), 'uninstall did not finish');
  }
  if (stage === 'uninstall') stage = 'remove test files';
  rmSync(profile, {recursive:true, force:true, maxRetries:5});
  rmSync(dir, {recursive:true, force:true, maxRetries:5, retryDelay:300});
}
