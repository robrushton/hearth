// Electron shell for Hearth.
//
// The window has a server rail on the left (shell.html) and, beside it, one
// live page per Hearth server. A server's page is created the first time you
// open it and then stays running in the background, so you can sit in voice on
// one server while reading and sending messages on another. Each server has its
// own storage (its own sign-in).
//
// It also trusts a server's self-signed certificate once the person confirms
// its fingerprint (and warns if it later changes), opens hearth:// invite links,
// runs keybinds that work while a game has focus, and adds a native screen picker for
// screen sharing (with system audio on Windows).
const {
  app, BrowserWindow, WebContentsView, Menu, session, desktopCapturer, dialog, ipcMain, shell, globalShortcut, Notification, powerMonitor,
} = require('electron');
const crypto = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const { createGlobalKeys } = require('./global-keys.js');
const { createUpdater } = require('./updater.js');
const { ensureStartMenuShortcut } = require('./start-menu.js');

// The flame, drawn from web/public/favicon.svg by build/make-icons.js.
const ICON = path.join(__dirname, 'build', process.platform === 'win32' ? 'icon.ico' : 'icon.png');
const DEFAULT_PORT = '8443';
const RAIL_WIDTH = 72;
const PROTOCOL = 'hearth';

let mainWindow;
let pendingPick = null; // { sources, resolve, win }

// ---------- settings ----------
// servers: [{ origin, name, partition }]; partition '' = the default session
// (kept for a server added before the server list existed, so it stays signed in).
// pins: hostname -> "sha256/<base64>" certificate the person trusted.
// keybinds: shared by every server.

const settingsFile = () => path.join(app.getPath('userData'), 'settings.json');
let settings = { servers: [], active: '', pins: {}, keybinds: { mute: '', deafen: '', ptt: '', pushToTalk: false } };

function loadSettings() {
  let s = {};
  try {
    s = JSON.parse(fs.readFileSync(settingsFile(), 'utf8'));
  } catch {
    // first run
  }
  const servers = Array.isArray(s.servers)
    ? s.servers.filter((x) => x && typeof x.origin === 'string' && normalizeAddress(x.origin) === x.origin)
        .map((x) => ({ origin: x.origin, name: String(x.name || ''), partition: typeof x.partition === 'string' ? x.partition : '' }))
    : [];
  if (!servers.length && typeof s.server === 'string' && s.server) servers.push({ origin: s.server, name: '', partition: '' });
  settings = {
    servers,
    active: typeof s.active === 'string' ? s.active : servers[0]?.origin ?? '',
    pins: s.pins && typeof s.pins === 'object' ? s.pins : {},
    keybinds: { ...settings.keybinds, ...(s.keybinds && typeof s.keybinds === 'object' ? s.keybinds : {}) },
  };
  if (process.env.HEARTH_URL) {
    const origin = normalizeAddress(process.env.HEARTH_URL);
    if (origin) {
      addServer(origin);
      settings.active = origin;
    }
  }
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

const serverFor = (origin) => settings.servers.find((s) => s.origin === origin);
const hostOf = (origin) => new URL(origin).hostname;

function addServer(origin) {
  let s = serverFor(origin);
  if (!s) {
    // The first server uses the default session; later ones get their own storage.
    const partition = settings.servers.length ? `persist:server-${crypto.randomBytes(6).toString('hex')}` : '';
    s = { origin, name: '', partition };
    settings.servers.push(s);
  }
  saveSettings();
  return s;
}

// ---------- views: one per opened server, plus the "add a server" page ----------

const views = new Map(); // origin -> { view, inVoice, failed }
let connectView = null;
let connectState = { server: '', error: '', canCancel: false };
let shown = null; // the WebContentsView on screen beside the rail

function layout() {
  if (!mainWindow || !shown) return;
  const { width, height } = mainWindow.getContentBounds();
  shown.setBounds({ x: RAIL_WIDTH, y: 0, width: Math.max(0, width - RAIL_WIDTH), height });
}

function show(view) {
  for (const v of [...[...views.values()].map((x) => x.view), connectView]) {
    if (v && v !== view) v.setVisible(false);
  }
  shown = view;
  view.setVisible(true);
  layout();
  view.webContents.focus();
  updateRail();
}

function sessionFor(partition) {
  const ses = partition ? session.fromPartition(partition) : session.defaultSession;
  setupSession(ses);
  return ses;
}

function createServerView(server, firstUrl) {
  const view = new WebContentsView({
    webPreferences: {
      contextIsolation: true,
      sandbox: true,
      preload: path.join(__dirname, 'app-preload.js'),
      session: sessionFor(server.partition),
      backgroundThrottling: false, // keep voice and chat live while another server is shown
    },
  });
  view.setBackgroundColor('#111216');
  const entry = { view, inVoice: false, failed: false };
  views.set(server.origin, entry);
  mainWindow.contentView.addChildView(view);
  const wc = view.webContents;
  wc.setWindowOpenHandler(({ url, frameName }) => {
    // A popped-out stream: a plain window the page fills in itself.
    if (url === 'about:blank' && frameName.startsWith('hearth-stream-')) {
      return {
        action: 'allow',
        overrideBrowserWindowOptions: {
          icon: ICON,
          width: 1280,
          height: 720,
          minWidth: 320,
          minHeight: 180,
          backgroundColor: '#000000',
          autoHideMenuBar: true,
          webPreferences: { sandbox: true, contextIsolation: true, backgroundThrottling: false },
        },
      };
    }
    if (/^https?:\/\//.test(url)) shell.openExternal(url);
    return { action: 'deny' };
  });
  wc.on('will-navigate', (e, url) => {
    let origin = '';
    try {
      origin = new URL(url).origin;
    } catch {}
    if (origin !== server.origin) {
      e.preventDefault();
      if (/^https?:\/\//.test(url)) shell.openExternal(url);
    }
  });
  wc.on('did-fail-load', (_e, code, desc, _url, isMainFrame) => {
    if (!isMainFrame || code === -3 /* aborted */) return;
    entry.failed = true;
    if (settings.active === server.origin) {
      showConnect({
        server: server.origin,
        error: `Couldn't connect to ${server.origin} (${desc}). Check that the server is running and reachable, then press Connect to try again.`,
      });
    }
  });
  wc.on('did-finish-load', () => (entry.failed = false));
  wc.on('render-process-gone', () => {
    entry.inVoice = false;
    updateKeybinds();
    updateRail();
  });
  wc.loadURL(firstUrl || server.origin);
  return entry;
}

function destroyView(origin) {
  const entry = views.get(origin);
  if (!entry) return;
  views.delete(origin);
  updateKeybinds();
  mainWindow.contentView.removeChildView(entry.view);
  entry.view.webContents.close();
}

function selectServer(origin, firstUrl) {
  const server = serverFor(origin);
  if (!server) return;
  settings.active = origin;
  saveSettings();
  let entry = views.get(origin);
  if (entry?.failed) {
    destroyView(origin);
    entry = null;
  }
  if (!entry) entry = createServerView(server, firstUrl);
  else if (firstUrl) entry.view.webContents.loadURL(firstUrl);
  show(entry.view);
}

function showConnect({ server = '', error = '' } = {}) {
  connectState = { server, error, canCancel: settings.servers.some((s) => views.has(s.origin) && !views.get(s.origin).failed) };
  if (!connectView) {
    connectView = new WebContentsView({
      webPreferences: { contextIsolation: true, sandbox: true, preload: path.join(__dirname, 'app-preload.js') },
    });
    connectView.setBackgroundColor('#111216');
    mainWindow.contentView.addChildView(connectView);
    connectView.webContents.on('will-navigate', (e) => e.preventDefault());
  }
  connectView.webContents.loadFile(path.join(__dirname, 'connect.html'));
  settings.active = '';
  show(connectView);
}

function createWindow() {
  mainWindow = new BrowserWindow({
    width: 1320,
    height: 820,
    minWidth: 860,
    minHeight: 500,
    backgroundColor: '#0b0c0f',
    autoHideMenuBar: true,
    title: 'Hearth',
    icon: ICON,
    webPreferences: { contextIsolation: true, sandbox: true, preload: path.join(__dirname, 'rail-preload.js') },
  });
  mainWindow.loadFile(path.join(__dirname, 'shell.html'));
  mainWindow.webContents.on('will-navigate', (e) => e.preventDefault());
  mainWindow.on('resize', layout);
  mainWindow.on('focus', () => mainWindow.flashFrame(false));
  mainWindow.on('closed', () => {
    mainWindow = null;
    views.clear();
    connectView = null;
    shown = null;
  });
  if (settings.active && serverFor(settings.active)) selectServer(settings.active);
  else if (settings.servers.length) selectServer(settings.servers[0].origin);
  else showConnect();
}

// ---------- the rail ----------

const fromShell = (e) => e.sender === mainWindow?.webContents;

function railState() {
  return {
    active: settings.active,
    adding: shown === connectView,
    update: updater?.state ?? null,
    servers: settings.servers.map((s) => ({
      origin: s.origin,
      name: s.name || hostOf(s.origin),
      host: new URL(s.origin).host,
      loaded: views.has(s.origin),
      inVoice: !!views.get(s.origin)?.inVoice,
      unread: !!views.get(s.origin)?.unread,
      mentions: views.get(s.origin)?.mentions ?? 0,
    })),
  };
}

function updateRail() {
  if (mainWindow && !mainWindow.webContents.isDestroyed()) mainWindow.webContents.send('rail:update', railState());
}

ipcMain.handle('rail:state', (e) => (fromShell(e) ? railState() : null));
ipcMain.on('rail:select', (e, origin) => {
  if (fromShell(e) && serverFor(origin)) selectServer(origin);
});
ipcMain.on('rail:add', (e) => {
  if (fromShell(e)) showConnect();
});
ipcMain.on('rail:install-update', (e) => {
  if (fromShell(e)) installUpdate();
});
ipcMain.on('rail:menu', (e, origin) => {
  const server = fromShell(e) && serverFor(origin);
  if (!server) return;
  Menu.buildFromTemplate([
    { label: 'Reload', enabled: views.has(origin), click: () => views.get(origin)?.view.webContents.reload() },
    { type: 'separator' },
    { label: 'Remove server…', click: () => removeServer(origin) },
  ]).popup({ window: mainWindow });
});

async function removeServer(origin) {
  const server = serverFor(origin);
  if (!server) return;
  const { response } = await dialog.showMessageBox(mainWindow, {
    type: 'question',
    title: 'Remove server',
    message: `Remove ${server.name || new URL(origin).host} from Hearth?`,
    detail: "You'll be signed out of it here. Your account on that server isn't deleted, and you can add it again later.",
    buttons: ['Remove', 'Cancel'],
    defaultId: 1,
    cancelId: 1,
    icon: ICON,
  });
  if (response !== 0) return;
  destroyView(origin);
  settings.servers = settings.servers.filter((s) => s.origin !== origin);
  const ses = server.partition ? session.fromPartition(server.partition) : session.defaultSession;
  await ses.clearStorageData({ origin }).catch(() => {});
  if (settings.active === origin || !settings.active) {
    const next = settings.servers.find((s) => views.has(s.origin)) ?? settings.servers[0];
    if (next) selectServer(next.origin);
    else showConnect();
  }
  saveSettings();
  updateRail();
}

// ---------- the "add a server" page ----------

const fromConnectPage = (e) =>
  !!connectView && e.sender === connectView.webContents && !!e.senderFrame && e.senderFrame.url.startsWith('file:');

ipcMain.handle('connect:state', (e) => (fromConnectPage(e) ? connectState : {}));
ipcMain.handle('connect:go', (e, address) => {
  if (!fromConnectPage(e)) return { error: 'not allowed' };
  const origin = normalizeAddress(address);
  if (!origin) return { error: "That doesn't look like a server address. Try something like 203.0.113.7:8443." };
  addServer(origin);
  selectServer(origin);
  return {};
});
ipcMain.on('connect:cancel', (e) => {
  if (!fromConnectPage(e)) return;
  const back = settings.servers.find((s) => views.has(s.origin) && !views.get(s.origin).failed);
  if (back) selectServer(back.origin);
});

// ---------- messages from a server's page ----------

function viewOf(e) {
  for (const [origin, entry] of views) {
    if (entry.view.webContents === e.sender) {
      try {
        if (new URL(e.senderFrame.url).origin === origin) return { origin, entry };
      } catch {}
      return null;
    }
  }
  return null;
}

ipcMain.on('server:change', (e) => {
  if (viewOf(e)) showConnect();
});

// The page tells us its name (for the rail) and whether it is in a voice call.
ipcMain.on('server:info', (e, info) => {
  const v = viewOf(e);
  if (!v || !info || typeof info !== 'object') return;
  const server = serverFor(v.origin);
  const name = typeof info.name === 'string' ? info.name.slice(0, 40) : '';
  if (server && name && server.name !== name) {
    server.name = name;
    saveSettings();
  }
  if (typeof info.unread === 'boolean') v.entry.unread = info.unread; // any unread channel
  if (Number.isInteger(info.mentions) && info.mentions >= 0) v.entry.mentions = info.mentions;
  if (typeof info.inVoice === 'boolean') {
    v.entry.inVoice = info.inVoice;
    if (info.inVoice) {
      // Only one call at a time: joining voice here leaves it on any other server.
      for (const [origin, other] of views) {
        if (origin !== v.origin && other.inVoice) other.view.webContents.send('voice:leave');
      }
    }
    updateKeybinds();
  }
  updateRail();
});

// Someone @mentioned you on a server: a system notification (unless you're
// looking at that server), and the taskbar button flashes until you come back.
ipcMain.on('server:notify', (e, n) => {
  const v = viewOf(e);
  if (!v || !n || typeof n !== 'object' || !mainWindow) return;
  const focused = mainWindow.isFocused();
  if (focused && shown === v.entry.view) return;
  if (!focused) mainWindow.flashFrame(true);
  if (!Notification.isSupported()) return;
  const server = serverFor(v.origin);
  const title = String(n.title ?? '').slice(0, 120);
  const note = new Notification({
    title: settings.servers.length > 1 && server?.name ? `${title} · ${server.name}` : title,
    body: String(n.body ?? '').slice(0, 300),
    icon: ICON,
    silent: true, // the page plays its own ping
  });
  note.on('click', () => {
    if (!mainWindow) return;
    if (mainWindow.isMinimized()) mainWindow.restore();
    mainWindow.show();
    mainWindow.focus();
    if (!views.has(v.origin)) return;
    selectServer(v.origin);
    if (Number.isInteger(n.channelId)) v.entry.view.webContents.send('open-channel', n.channelId);
  });
  note.show();
});

// ---------- updates ----------

let updater = null;

function startUpdater() {
  updater = createUpdater({
    load: () => require('electron-updater').autoUpdater,
    configFile: path.join(process.resourcesPath, 'app-update.yml'),
    portable: !!process.env.PORTABLE_EXECUTABLE_FILE,
    onChange: updateRail,
  });
  updater.start();
}

// The update button in the rail.
async function installUpdate() {
  if (updater.state.status === 'available') {
    if (updater.page) shell.openExternal(updater.page);
    return;
  }
  if ([...views.values()].some((v) => v.inVoice)) {
    const { response } = await dialog.showMessageBox(mainWindow, {
      type: 'question',
      title: 'Update Hearth',
      message: 'Restart now? You will leave the call.',
      detail: 'Otherwise the update installs when you quit Hearth.',
      buttons: ['Restart', 'Later'],
      defaultId: 1,
      cancelId: 1,
      icon: ICON,
    });
    if (response !== 0) return;
  }
  updater.install();
}

async function checkForUpdates() {
  let message = `This is the newest version (${app.getVersion()}).`;
  if (!updater?.enabled) message = `Hearth ${app.getVersion()}. This build doesn't look for updates.`;
  else {
    try {
      const version = await updater.check();
      if (version) {
        message = updater.state.status
          ? `Hearth ${version} is ready: use the arrow button in the server list.`
          : `Hearth ${version} is downloading. An arrow button appears in the server list when it's ready.`;
      }
    } catch {
      message = "Couldn't check for updates. Try again later.";
    }
  }
  if (mainWindow) dialog.showMessageBox(mainWindow, { type: 'info', title: 'Hearth updates', message, icon: ICON });
}

// ---------- keybinds: shared by every server ----------
// While you're in voice, a keyboard and mouse hook (global-keys.js) makes mute,
// deafen and push to talk work while a game has focus. They go to the server
// you're in voice on. While a Hearth page has focus it handles the keys itself.
//
// If the hook can't start, mute and deafen fall back to Electron's global
// shortcuts, which take the key from other programs and have no key-up, so push
// to talk then works only while Hearth has focus.

// hook: the page can rely on the hook to report releases after it loses focus.
let globalState = { registered: [], failed: [], hook: false };
let globalKeys = null;

function startGlobalKeys() {
  try {
    globalKeys = createGlobalKeys({
      lib: require('uiohook-napi'),
      pageHasFocus: () => !!mainWindow?.isFocused() && [...views.values()].some((v) => v.view.webContents.isFocused()),
      onTalk: (held) => {
        for (const entry of views.values()) if (entry.inVoice) entry.view.webContents.send('ptt', held);
      },
      onToggle: (action) => voiceTarget()?.webContents.send('shortcut', action),
    });
  } catch (e) {
    console.error('keyboard hook unavailable:', e);
  }
  for (const event of ['lock-screen', 'suspend']) powerMonitor.on(event, () => globalKeys?.letGo());
  updateKeybinds();
}

// Call when the keybinds change or you join or leave voice.
function updateKeybinds() {
  if (globalKeys) {
    try {
      globalKeys.update(settings.keybinds, [...views.values()].some((v) => v.inVoice));
      globalState = { registered: [], failed: [], hook: true };
      return;
    } catch (e) {
      console.error('keyboard hook failed:', e);
      globalKeys = null;
    }
    registerShortcuts();
    for (const entry of views.values()) entry.view.webContents.send('keybinds', { binds: settings.keybinds, global: globalState });
    return;
  }
  registerShortcuts();
}

function registerShortcuts() {
  globalShortcut.unregisterAll();
  const registered = [], failed = [];
  const seen = new Set();
  for (const action of ['mute', 'deafen']) {
    const acc = settings.keybinds[action];
    if (!acc || typeof acc !== 'string' || acc.startsWith('Mouse') || seen.has(acc)) continue;
    let ok = false;
    try {
      ok = globalShortcut.register(acc, () => voiceTarget()?.webContents.send('shortcut', action));
    } catch {
      ok = false;
    }
    seen.add(acc);
    (ok ? registered : failed).push(action);
  }
  globalState = { registered, failed, hook: false };
}

function voiceTarget() {
  for (const entry of views.values()) if (entry.inVoice) return entry.view;
  return views.get(settings.active)?.view ?? null;
}

// Push to talk pressed on a server page that isn't in voice: pass it to the one that is.
ipcMain.on('ptt:press', (e, held) => {
  const v = viewOf(e);
  if (!v) return;
  for (const entry of views.values()) {
    if (entry.inVoice && entry !== v.entry) entry.view.webContents.send('ptt', !!held);
  }
});

ipcMain.handle('keybinds:get', (e) => (viewOf(e) ? { binds: settings.keybinds, global: globalState } : null));
ipcMain.handle('keybinds:set', (e, b) => {
  const v = viewOf(e);
  if (!v || !b || typeof b !== 'object') return null;
  const str = (x) => (typeof x === 'string' ? x.slice(0, 40) : '');
  settings.keybinds = { mute: str(b.mute), deafen: str(b.deafen), ptt: str(b.ptt), pushToTalk: !!b.pushToTalk };
  saveSettings();
  updateKeybinds();
  for (const entry of views.values()) {
    if (entry !== v.entry) entry.view.webContents.send('keybinds', { binds: settings.keybinds, global: globalState });
  }
  return { binds: settings.keybinds, global: globalState };
});
// A second copy quits before it is ready, and globalShortcut can't be used then.
app.on('will-quit', () => {
  globalKeys?.stop();
  if (app.isReady()) globalShortcut.unregisterAll();
});

// ---------- invite links: hearth://join?server=…&code=…&fp=… ----------

async function openInvite(link) {
  let u;
  try {
    u = new URL(link);
  } catch {
    return;
  }
  if (u.protocol !== `${PROTOCOL}:` || u.hostname !== 'join') return;
  const origin = normalizeAddress(u.searchParams.get('server'));
  if (!origin) return;
  const code = (u.searchParams.get('code') || '').replace(/[^A-Za-z0-9-]/g, '').slice(0, 20);
  const fp = u.searchParams.get('fp') || '';
  const host = hostOf(origin);
  if (!serverFor(origin)) {
    const { response } = await dialog.showMessageBox(mainWindow, {
      type: 'question',
      title: 'Join a Hearth server',
      message: `Add the server at ${new URL(origin).host}?`,
      detail: `You opened an invite link${code ? ` with the code ${code}` : ''}. Only continue if you trust whoever sent it.`,
      buttons: ['Add server', 'Cancel'],
      defaultId: 0,
      cancelId: 1,
      icon: ICON,
    });
    if (response !== 0) return;
    // The link vouches for the server's certificate, so there's nothing to compare by hand.
    if (/^sha256\/[A-Za-z0-9+/]{43}=$/.test(fp) && !settings.pins[host]) settings.pins[host] = fp;
    addServer(origin);
  }
  const entry = views.get(origin);
  selectServer(origin, !entry && code ? `${origin}/?invite=${encodeURIComponent(code)}` : undefined);
}

const inviteArg = (argv) => argv.find((a) => typeof a === 'string' && a.toLowerCase().startsWith(`${PROTOCOL}://`));

function registerProtocol() {
  if (!app.isPackaged) return; // `electron .` would register the bare Electron binary
  // The portable build runs from a temporary copy; point links at the .exe itself.
  const exe = process.env.PORTABLE_EXECUTABLE_FILE;
  if (exe) app.setAsDefaultProtocolClient(PROTOCOL, exe, []);
  else app.setAsDefaultProtocolClient(PROTOCOL);
}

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

// Called for every HTTPS/WSS connection. Certificates a public authority
// vouches for pass as normal. A server's own (self-signed) certificate is
// accepted only for servers in the list, after the person confirmed its
// fingerprint once (or an invite link vouched for it); a different one later
// gets a loud warning.
function verifyCertificate(req, callback) {
  const { hostname, certificate, errorCode } = req;
  const fp = certificate.fingerprint;
  if (errorCode === 0) return callback(-3); // valid for this name: Chromium's normal answer
  const pinned = settings.pins[hostname];
  if (pinned === fp) return callback(0);
  if (!settings.servers.some((s) => hostOf(s.origin) === hostname)) return callback(-3);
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
}

// ---------- per-session setup: certificates, permissions, screen sharing ----------

const setUp = new WeakSet();

function setupSession(ses) {
  if (setUp.has(ses)) return;
  setUp.add(ses);
  ses.setCertificateVerifyProc(verifyCertificate);

  const allowed = new Set(['media', 'display-capture', 'fullscreen', 'clipboard-sanitized-write', 'speaker-selection']);
  // Only a server's own page (not an embed inside it) gets the mic, camera and screen.
  const fromServer = (wc, origin) => {
    for (const [o, entry] of views) {
      if (entry.view.webContents === wc) {
        try {
          return new URL(origin || wc.getURL()).origin === o;
        } catch {
          return false;
        }
      }
    }
    return false;
  };
  ses.setPermissionRequestHandler((wc, permission, cb, details) => {
    // Fullscreen is harmless from anywhere (a YouTube embed's fullscreen button).
    cb(permission === 'fullscreen' || (allowed.has(permission) && fromServer(wc, details.requestingUrl)));
  });
  ses.setPermissionCheckHandler((wc, permission, origin) => allowed.has(permission) && fromServer(wc, origin));

  // getDisplayMedia() in the page lands here; we show our own picker.
  ses.setDisplayMediaRequestHandler(async (request, callback) => {
    try {
      const sources = await desktopCapturer.getSources({ types: ['screen', 'window'], thumbnailSize: { width: 320, height: 180 } });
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
      webPreferences: { preload: path.join(__dirname, 'picker-preload.js'), contextIsolation: true, sandbox: true },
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
          { label: 'Add a server…', click: () => mainWindow && showConnect() },
          { label: 'Reload this server', accelerator: 'CmdOrCtrl+R', click: () => shown?.webContents.reload() },
          { label: 'Developer tools', accelerator: 'CmdOrCtrl+Shift+I', click: () => shown?.webContents.toggleDevTools() },
          { label: 'Check for updates…', click: checkForUpdates },
          { type: 'separator' },
          { role: 'quit' },
        ],
      },
      { role: 'editMenu' },
      {
        label: 'View',
        submenu: [{ role: 'resetZoom' }, { role: 'zoomIn' }, { role: 'zoomOut' }, { type: 'separator' }, { role: 'togglefullscreen' }],
      },
    ]),
  );
}

function startMenuShortcut() {
  const exe = process.env.PORTABLE_EXECUTABLE_FILE;
  if (process.platform !== 'win32' || !exe) return;
  try {
    ensureStartMenuShortcut(
      { exe, appId: APP_ID, programsDir: path.join(app.getPath('appData'), 'Microsoft', 'Windows', 'Start Menu', 'Programs') },
      { shell, existsSync: fs.existsSync, log: console.warn },
    );
  } catch (err) {
    console.warn('start menu shortcut:', err.message);
  }
}

// Groups the taskbar button under Hearth rather than Electron.
const APP_ID = 'app.hearth.desktop'; // same as build.appId in package.json
if (process.platform === 'win32') app.setAppUserModelId(APP_ID);

// One copy at a time: a second launch (or an invite link) goes to the first.
if (!app.requestSingleInstanceLock()) {
  app.quit();
} else {
  app.on('second-instance', (_e, argv) => {
    if (mainWindow) {
      if (mainWindow.isMinimized()) mainWindow.restore();
      mainWindow.focus();
    }
    const link = inviteArg(argv);
    if (link && mainWindow) openInvite(link);
  });
  app.on('open-url', (e, url) => {
    e.preventDefault();
    if (mainWindow) openInvite(url);
  });

  app.whenReady().then(() => {
    loadSettings();
    setupMenu();
    setupSession(session.defaultSession);
    startGlobalKeys();
    registerProtocol();
    startMenuShortcut();
    createWindow();
    const link = inviteArg(process.argv);
    if (link) openInvite(link);
    startUpdater();
    app.on('activate', () => {
      if (BrowserWindow.getAllWindows().length === 0) createWindow();
    });
  });
}

app.on('window-all-closed', () => {
  if (process.platform !== 'darwin') app.quit();
});
