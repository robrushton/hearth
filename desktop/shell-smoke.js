// Run the actual Electron main and preload scripts with an isolated userData.
// Only the native decisions and toast display are replaced by test doubles.
const { app, dialog, Notification, webContents } = require('electron');
const assert = require('node:assert/strict');
const { join } = require('node:path');
const { readFileSync } = require('node:fs');
const { setTimeout: sleep } = require('node:timers/promises');
const { HEARTH_TEST_URL: server, HEARTH_TEST_FP: fp, HEARTH_TEST_PROFILE: dir } = process.env;

async function run() {
  assert.equal(app.isPackaged, false);
  assert.equal(app.getPath('userData'), dir);
  assert.match(server, /^https:\/\/127\.0\.0\.1:\d+$/);
  const changed = process.argv.includes('changed');
  const prompts = [];
  let toast;
  app.on('browser-window-created', (_, win) => {
    win.isFocused = () => false;
    win.flashFrame = () => {};
    win.on('show', () => win.hide());
    win.hide();
  });
  dialog.showMessageBox = async (_, options) => {
    prompts.push(options);
    return { response: options.title === 'Join a Hearth server' ? 0 : 1 };
  };
  Notification.isSupported = () => true;
  Notification.prototype.show = function () { toast = this; };
  if (!changed) process.argv.push('hearth://join?' + new URLSearchParams({server, fp, code:'demo-123'}));
  // Run the installed archive under development Electron so protocol
  // registration stays disabled even while testing the packaged preload.
  const archive = process.env.HEARTH_TEST_ARCHIVE;
  require(archive ? join(archive, 'main.js') : './main');
  await app.whenReady();
  const settings = () => JSON.parse(readFileSync(join(dir, 'settings.json'), 'utf8'));
  for (let i = 0; i < 150; i++) {
    await sleep(100);
    if (changed) {
      const warning = prompts.find(p => p.title === 'Server certificate changed');
      if (!warning) continue;
      assert.equal(warning.defaultId, warning.cancelId);
      assert.ok(warning.detail.includes(fp));
      assert.notEqual(settings().pins['127.0.0.1'], fp);
      return;
    }
    const page = webContents.getAllWebContents().find(w => w.getURL().startsWith(server + '/'));
    if (!page || page.isLoading()) continue;
    const code = await page.executeJavaScript("document.querySelector('input.code')?.value");
    if (!code) continue;
    assert.equal(code, 'demo-123');
    assert.deepEqual(prompts.map(p => p.title), ['Join a Hearth server']);
    assert.equal(settings().pins['127.0.0.1'], fp);
    await page.executeJavaScript("window.hearthDesktop.notify({title:'Mention',body:'Sample'})");
    for (let j = 0; j < 50 && !toast; j++) await sleep(50);
    assert.equal(toast?.title, 'Mention');
    assert.equal(toast.body, 'Sample');
    return;
  }
  throw Error('Shell failed to open ' + (changed ? 'certificate warning' : 'invite') +
    ', prompts: ' + prompts.map(p => p.title));
}
run().then(() => app.exit(0), err => { console.error(err); app.exit(1); });
