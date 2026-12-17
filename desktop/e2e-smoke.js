// Smoke test: an Electron client "carol" with a fake microphone joins the
// first voice channel and shares the first screen, then stays for a while so
// another client can verify audio + video arrive. Run: npx electron e2e-smoke.js
const { app, BrowserWindow, session, desktopCapturer } = require('electron');

const APP_URL = process.env.HEARTH_URL || 'http://localhost:8080';
const STAY_MS = Number(process.env.STAY_MS || 30000);

app.commandLine.appendSwitch('use-fake-device-for-media-stream');
app.commandLine.appendSwitch('use-fake-ui-for-media-stream');

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

app.whenReady().then(async () => {
  session.defaultSession.setDisplayMediaRequestHandler(async (_req, cb) => {
    const [screen] = await desktopCapturer.getSources({ types: ['screen'] });
    cb({ video: screen });
  });
  const win = new BrowserWindow({ width: 1100, height: 700, show: false });
  win.webContents.on('console-message', (e) => console.log('[page]', e.message));
  await win.loadURL(APP_URL);
  await win.webContents.executeJavaScript(`localStorage.setItem('username','carol'); location.reload()`);
  await sleep(2000);
  const js = (code) => win.webContents.executeJavaScript(code, true);

  await js(`[...document.querySelectorAll('nav .channel')].find(b => b.textContent.trim() === 'Lounge').click()`);
  await sleep(4000);
  console.log('joined:', await js(`document.querySelector('.voice-status strong')?.textContent`));
  console.log('mic muted:', await js(`!!document.querySelector('.user-panel .icon.danger')`));

  await js(`document.querySelector('.controls .round[title="Share screen"]').click()`);
  await sleep(4000);
  console.log('sharing:', await js(`!!document.querySelector('.controls .round.active')`));
  console.log('local screen tiles:', await js(`document.querySelectorAll('.tile.screen video').length`));

  console.log(`staying ${STAY_MS / 1000}s for the other client to check…`);
  await sleep(STAY_MS);
  await js(`document.querySelector('.controls .round.hang').click()`);
  await sleep(1000);
  app.quit();
});
