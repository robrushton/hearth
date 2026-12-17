// Electron shell for Hearth. Asks which server to use, loads the web app from
// it, trusts a server's self-signed certificate once the person confirms its
// fingerprint (and warns if it later changes), and adds a native
// screen/window picker for screen sharing (with system audio on Windows).
const { app, BrowserWindow, Menu, session, desktopCapturer, dialog, ipcMain, shell, globalShortcut } = require('electron');
const fs = require('node:fs');
const path = require('node:path');

// The flame, drawn from web/public/favicon.svg by build/make-icons.js.
// Windows prefers the multi-size .ico (crisp in the taskbar and title bar).
const ICON = path.join(__dirname, 'build', process.platform === 'win32' ? 'icon.ico' : 'icon.png');
const DEFAULT_PORT = '8443';

let mainWindow;
let pendingPick = null; // { sources, resolve, win }
let connectError = '';

// ---------- settings: the server, and the certificates the person trusted ----------

const settingsFile = () => path.join(app.getPath('userData'), 'settings.json');
let settings = { server: '', pins: {} }; // pins: hostname -> "sha256/<base64>"

function loadSettings() {
  try {
    const s = JSON.parse(fs.readFileSync(settingsFile(), 'utf8'));
    settings = { server: typeof s.server === 'string' ? s.server : '', pins: s.pins && typeof s.pins === 'object' ? s.pins : {} };
  } catch {
    // first run
  }
  if (process.env.HEARTH_URL) settings.server = normalizeAddress(process.env.HEARTH_URL) || settings.server;
}

function saveSettings() {
  fs.mkdirSync(path.dirname(settingsFile()), { recursive: true });
  fs.writeFileSync(settingsFile(), JSON.stringify(settings, null, 2));
}

// "1.2.3.4" -> "https://1.2.3.4:8443"; "https://chat.example.com" stays as is.
function normalizeAddress(input) {
  let s = String(input || '').trim().replace(/\/+$/, '');
  if (!s) return '';
  const bare = !/^[a-z][a-z0-9+.-]*:\/\//i.test(s);
  if (bare) s = 'https://' + s;
  let u;
  try {
    u = new URL(s);
  } catch {
    return '';
  }
  if (u.protocol !== 'https:' && u.protocol !== 'http:') return '';
  if (bare && !u.port) u.port = DEFAULT_PORT;
  return u.origin;
}

const serverOrigin = () => settings.server;
const serverHost = () => (settings.server ? new URL(settings.server).hostname : '');

// ---------- windows ----------

function createWindow() {
  mainWindow = new BrowserWindow({
    width: 1280,
    height: 820,
    minWidth: 800,
    minHeight: 500,
    backgroundColor: '#111216',
    autoHideMenuBar: true,
    title: 'Hearth',
    icon: ICON,
    webPreferences: { contextIsolation: true, sandbox: true, preload: path.join(__dirname, 'app-preload.js') },
  });
  openServer();

  // Open external links in the real browser, never inside the app.
  mainWindow.webContents.setWindowOpenHandler(({ url }) => {
    if (/^https?:\/\//.test(url)) shell.openExternal(url);
    return { action: 'deny' };
  });
  mainWindow.webContents.on('will-navigate', (e, url) => {
    let origin = '';
    try {
      origin = new URL(url).origin;
    } catch {}
    if (origin !== serverOrigin()) {
      e.preventDefault();
      if (/^https?:\/\//.test(url)) shell.openExternal(url);
    }
  });
  mainWindow.webContents.on('did-fail-load', (_e, code, desc, url, isMainFrame) => {
    if (!isMainFrame || code === -3 /* aborted, e.g. by our own navigation */) return;
    if (url.startsWith('file:')) return;
    showConnect(`Couldn't connect to ${serverOrigin()} (${desc}). Check the address, and that the server is running and reachable.`);
  });
}

function openServer() {
  if (!serverOrigin()) return showConnect('');
  mainWindow.loadURL(serverOrigin());
}

function showConnect(error) {
  connectError = error || '';
  mainWindow.loadFile(path.join(__dirname, 'connect.html'));
}

const fromConnectPage = (e) => e.sender === mainWindow?.webContents && !!e.senderFrame && e.senderFrame.url.startsWith('file:');

ipcMain.handle('connect:state', (e) => (fromConnectPage(e) ? { server: serverOrigin(), error: connectError } : {}));
ipcMain.handle('connect:go', (e, address) => {
  if (!fromConnectPage(e)) return { error: 'not allowed' };
  const origin = normalizeAddress(address);
  if (!origin) return { error: "That doesn't look like a server address. Try something like 203.0.113.7:8443." };
  settings.server = origin;
  saveSettings();
  openServer();
  return {};
});
ipcMain.on('server:change', (e) => {
  if (e.sender === mainWindow?.webContents) showConnect('');
});

// Global mute / deafen keys, so they work while another app (a game) has focus.
// The page sends its combos; pressing one sends 'shortcut' back to the page.
const fromServerPage = (e) => {
  try {
    return e.sender === mainWindow?.webContents && new URL(e.senderFrame.url).origin === serverOrigin();
  } catch {
    return false;
  }
};
let shortcuts = [];
ipcMain.handle('shortcuts:set', (e, combos) => {
  if (!fromServerPage(e)) return { registered: [], failed: [] };
  for (const acc of shortcuts) globalShortcut.unregister(acc);
  shortcuts = [];
  const registered = [], failed = [];
  for (const action of ['mute', 'deafen']) {
    const acc = typeof combos?.[action] === 'string' ? combos[action] : '';
    if (!acc || acc.startsWith('Mouse') || shortcuts.includes(acc)) continue;
    let ok = false;
    try {
      ok = globalShortcut.register(acc, () => mainWindow?.webContents.send('shortcut', action));
    } catch {
      ok = false;
    }
    if (ok) {
      shortcuts.push(acc);
      registered.push(action);
    } else failed.push(action);
  }
  return { registered, failed };
});
app.on('will-quit', () => globalShortcut.unregisterAll());

// ---------- certificates ----------

const prompts = new Map(); // "host fingerprint" -> Promise<boolean>, so parallel requests ask once

function ask(key, options) {
  if (!prompts.has(key)) {
    prompts.set(
      key,
      dialog.showMessageBox(mainWindow, options).then((r) => {
        prompts.delete(key);
        return r.response === 0;
      }),
    );
  }
  return prompts.get(key);
}

function setupCertificates() {
  // Called for every HTTPS/WSS connection. Certificates a public authority
  // vouches for pass as normal. A server's own (self-signed) certificate is
  // accepted only for the chosen server, after the person confirmed its
  // fingerprint once; a different one later gets a loud warning.
  session.defaultSession.setCertificateVerifyProc((req, callback) => {
    const { hostname, certificate, errorCode } = req;
    const fp = certificate.fingerprint;
    if (errorCode === 0) return callback(-3); // valid for this name: Chromium's normal answer
    const pinned = settings.pins[hostname];
    if (pinned === fp) return callback(0);
    if (hostname !== serverHost()) return callback(-3);
    const trust = (ok) => {
      if (ok) {
        settings.pins[hostname] = fp;
        saveSettings();
      }
      callback(ok ? 0 : -2);
    };
    if (pinned) {
      ask(`${hostname} ${fp}`, {
        type: 'warning',
        title: 'Server certificate changed',
        message: `The certificate for ${hostname} has changed`,
        detail:
          `Trusted before:\n${pinned}\n\nNow:\n${fp}\n\n` +
          `This is expected only if the server was reinstalled or its certificate replaced. ` +
          `Otherwise someone may be intercepting the connection. Ask whoever runs the server before continuing.`,
        buttons: ['Trust the new certificate', 'Cancel'],
        defaultId: 1,
        cancelId: 1,
        icon: ICON,
      }).then(trust);
      return;
    }
    ask(`${hostname} ${fp}`, {
      type: 'question',
      title: 'Connect to this server?',
      message: `First time connecting to ${hostname}`,
      detail:
        `This server uses its own certificate rather than one from a public authority, which is normal for a self-hosted Hearth server.\n\n` +
        `Its fingerprint is:\n${fp}\n\n` +
        `The server window shows its fingerprint when it starts. If someone else runs the server, check with them that it matches. ` +
        `Hearth will remember this server and warn you if its certificate ever changes.`,
      buttons: ['Trust and connect', 'Cancel'],
      defaultId: 0,
      cancelId: 1,
      icon: ICON,
    }).then(trust);
  });
}

// ---------- permissions and screen sharing ----------

function setupPermissions() {
  const allowed = new Set(['media', 'display-capture', 'fullscreen', 'clipboard-sanitized-write', 'speaker-selection']);
  const fromApp = (wc, origin) => {
    try {
      return !!serverOrigin() && new URL(origin || wc.getURL()).origin === serverOrigin();
    } catch {
      return false;
    }
  };
  session.defaultSession.setPermissionRequestHandler((wc, permission, cb, details) => {
    // Fullscreen is harmless from anywhere (a YouTube embed's fullscreen button).
    cb(permission === 'fullscreen' || (allowed.has(permission) && fromApp(wc, details.requestingUrl)));
  });
  session.defaultSession.setPermissionCheckHandler((wc, permission, origin) => {
    return allowed.has(permission) && fromApp(wc, origin);
  });

  // getDisplayMedia() in the page lands here; we show our own picker.
  session.defaultSession.setDisplayMediaRequestHandler(async (request, callback) => {
    try {
      const sources = await desktopCapturer.getSources({
        types: ['screen', 'window'],
        thumbnailSize: { width: 320, height: 180 },
      });
      const choice = await pickSource(sources);
      const source = choice && sources.find((s) => s.id === choice.id);
      if (!source) return callback({});
      const streams = { video: source };
      // System audio capture ("loopback") is supported on Windows.
      if (choice.audio && process.platform === 'win32') streams.audio = 'loopback';
      callback(streams);
    } catch (e) {
      console.error('screen picker failed', e);
      callback({});
    }
  });
}

function pickSource(sources) {
  if (pendingPick) {
    pendingPick.win.focus();
    return Promise.resolve(null);
  }
  return new Promise((resolve) => {
    const win = new BrowserWindow({
      parent: mainWindow,
      modal: true,
      width: 760,
      height: 560,
      resizable: false,
      minimizable: false,
      maximizable: false,
      autoHideMenuBar: true,
      backgroundColor: '#1e1f25',
      title: 'Share your screen',
      icon: ICON,
      webPreferences: {
        preload: path.join(__dirname, 'picker-preload.js'),
        contextIsolation: true,
        sandbox: true,
      },
    });
    pendingPick = { sources, resolve, win };
    win.on('closed', () => {
      if (pendingPick?.win === win) {
        pendingPick = null;
        resolve(null);
      }
    });
    win.loadFile(path.join(__dirname, 'picker.html'));
  });
}

ipcMain.handle('picker:sources', () => {
  if (!pendingPick) return { sources: [], audioSupported: false };
  return {
    audioSupported: process.platform === 'win32',
    sources: pendingPick.sources.map((s) => ({
      id: s.id,
      name: s.name,
      screen: s.id.startsWith('screen:'),
      thumbnail: s.thumbnail.toDataURL(),
    })),
  };
});

ipcMain.on('picker:choose', (_e, choice) => {
  if (!pendingPick) return;
  const { resolve, win } = pendingPick;
  pendingPick = null;
  resolve(choice && typeof choice.id === 'string' ? { id: choice.id, audio: !!choice.audio } : null);
  win.close();
});

// ---------- app ----------

function setupMenu() {
  // Hidden until Alt is pressed (autoHideMenuBar).
  Menu.setApplicationMenu(
    Menu.buildFromTemplate([
      {
        label: 'Hearth',
        submenu: [
          { label: 'Change server…', click: () => mainWindow && showConnect('') },
          { role: 'reload' },
          { role: 'toggleDevTools' },
          { type: 'separator' },
          { role: 'quit' },
        ],
      },
      { role: 'editMenu' },
      { role: 'viewMenu' },
    ]),
  );
}

// Groups the taskbar button under Hearth rather than Electron.
if (process.platform === 'win32') app.setAppUserModelId('app.hearth.desktop');

// One copy at a time: a second launch focuses the first.
if (!app.requestSingleInstanceLock()) {
  app.quit();
} else {
  app.on('second-instance', () => {
    if (mainWindow) {
      if (mainWindow.isMinimized()) mainWindow.restore();
      mainWindow.focus();
    }
  });

  app.whenReady().then(() => {
    loadSettings();
    setupMenu();
    setupCertificates();
    setupPermissions();
    createWindow();
    app.on('activate', () => {
      if (BrowserWindow.getAllWindows().length === 0) createWindow();
    });
  });
}

app.on('window-all-closed', () => {
  if (process.platform !== 'darwin') app.quit();
});
