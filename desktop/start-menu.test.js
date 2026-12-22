const test = require('node:test');
const assert = require('node:assert/strict');
const { ensureStartMenuShortcut } = require('./start-menu.js');

const at = { exe: 'D:\\Apps\\Hearth-Portable-0.2.0.exe', appId: 'app.hearth.desktop', programsDir: 'C:\\Menu' };
const LNK = 'C:\\Menu\\Hearth.lnk';

function run(link, files = []) {
  const writes = [];
  const wrote = ensureStartMenuShortcut(at, {
    existsSync: (p) => (p === LNK ? link !== undefined : files.includes(p)),
    shell: {
      readShortcutLink: () => {
        if (link === 'broken') throw new Error('unreadable');
        return link;
      },
      writeShortcutLink: (p, op, o) => writes.push({ p, op, ...o }) > 0,
    },
  });
  assert.equal(wrote, writes.length === 1);
  return writes[0];
}

test('makes a shortcut with the app id when there is none', () => {
  const w = run(undefined);
  assert.deepEqual([w.p, w.op, w.target, w.appUserModelId], [LNK, 'create', at.exe, at.appId]);
});

test('leaves its own shortcut and an installed Hearth alone', () => {
  assert.equal(run({ target: at.exe.toUpperCase(), appUserModelId: at.appId }), undefined);
  assert.equal(run({ target: 'C:\\Programs\\Hearth.exe', appUserModelId: at.appId }, ['C:\\Programs\\Hearth.exe']), undefined);
});

test('replaces one that is stale, broken or missing the app id', () => {
  assert.equal(run({ target: 'C:\\Old\\Hearth-Portable-0.1.0.exe', appUserModelId: at.appId }).op, 'replace');
  assert.equal(run('broken').op, 'create');
  assert.equal(run({ target: at.exe, appUserModelId: '' }).op, 'replace');
});

test('every file main.js needs is packed into the app', () => {
  const main = require('node:fs').readFileSync(require('node:path').join(__dirname, 'main.js'), 'utf8');
  const { files } = require('./package.json').build;
  for (const [, f] of main.matchAll(/require\('\.\/([^']+)'\)/g)) assert.ok(files.includes(f), `${f} is missing from build.files`);
});
