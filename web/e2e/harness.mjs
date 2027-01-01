// Browser-test harness with no dependencies: builds and starts a throwaway
// Hearth server, launches the Chrome (or Chromium/Edge) already installed in
// headless mode, and drives pages over the Chrome DevTools Protocol.

import { spawn, execFileSync } from 'node:child_process';
import { cpSync, copyFileSync, existsSync, realpathSync, mkdtempSync, rmSync, mkdirSync, writeFileSync } from 'node:fs';
import { randomBytes } from 'node:crypto';
import { createServer } from 'node:net';
import { networkInterfaces, tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const root = resolve(import.meta.dirname, '..', '..');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// This computer's address on its network: LiveKit doesn't offer loopback ones.
function lanIP() {
  const all = Object.values(networkInterfaces()).flat().filter((a) => a.family === 'IPv4' && !a.internal);
  return (all.find((a) => /^(192\.168|10\.|172\.(1[6-9]|2\d|3[01]))\./.test(a.address)) ?? all[0]).address;
}

function freePort() {
  return new Promise((res, rej) => {
    const s = createServer();
    s.listen(0, '127.0.0.1', () => {
      const { port } = s.address();
      s.close(() => res(port));
    });
    s.on('error', rej);
  });
}

// ---------- the server ----------

/** The LiveKit that voice tests need: tools/livekit, or LIVEKIT_BIN. "" if there is none. */
export function liveKitBinary() {
  const p = process.env.LIVEKIT_BIN || join(root, 'tools', 'livekit', process.platform === 'win32' ? 'livekit-server.exe' : 'livekit-server');
  return existsSync(p) ? p : '';
}

/**
 * Builds the Go server and starts it on a free port with empty data: in dev mode
 * without voice, or with `voice` as people run it (HTTPS, running LiveKit itself).
 * vars: what a release build sets in package main, e.g. { version: '0.2.0' }.
 */
export function buildServer(exe, vars = {}) {
  const ldflags = Object.entries(vars).map(([k, v]) => `-X main.${k}=${v}`).join(' ');
  execFileSync(process.env.GO || 'go', ['build', '-ldflags', ldflags, '-o', exe, '.'], { cwd: join(root, 'backend'), stdio: 'inherit' });
}

export async function startServer({ snapshot = false, packaged = '', voice = false, vars = {}, restore = '', copyBackups = false } = {}) {
  // Get-Process returns long paths even when the runner's TEMP uses an
  // 8.3 alias. Keep the replacement server's path comparable during teardown.
  const dir = realpathSync.native(mkdtempSync(join(tmpdir(), 'hearth-e2e-')));
  const exe = join(dir, process.platform === 'win32' ? 'hearth.exe' : 'hearth');
  if (packaged) copyFileSync(packaged, exe);
  else buildServer(exe, vars);
  const port = await freePort();
  const env = { ...process.env };
  const ports = {};
  if (voice) {
    for (const k of ['httpPort', 'rtcTcpPort', 'rtcUdpPort']) ports[k] = await freePort();
    delete env.HEARTH_DEV;
    Object.assign(env, { HEARTH_HOME: dir, WEB_DIR: packaged ? '' : join(root, 'web', 'dist') });
    writeFileSync(join(dir, 'hearth.json'), JSON.stringify({
      listen: `127.0.0.1:${port}`,
      backupCopyDir: copyBackups ? join(dir, 'copies') : '',
      livekit: { mode: 'bundled', apiKey: 'e2e', apiSecret: randomBytes(32).toString('hex'), binary: packaged ? '' : liveKitBinary(), nodeIp: lanIP(), ...ports },
    }));
  } else {
    // dev mode serves ../web/dist
    Object.assign(env, { HEARTH_DEV: '1', ADDR: `127.0.0.1:${port}`, DATA_DIR: join(dir, 'data'), LIVEKIT_URL: 'ws://127.0.0.1:9' });
  }
  if (snapshot) {
    env.WEB_DIR = join(dir, 'web');
    cpSync(join(root, 'web', 'dist'), env.WEB_DIR, {recursive:true});
  }
  if (restore) execFileSync(exe, ['--restore', restore], { cwd: dir, env });
  const launch = () => spawn(exe, [], {
    windowsHide: true,
    cwd: join(root, 'backend'),
    env,
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  let proc = launch();
  let log = '';
  const setupCode = await new Promise((res, rej) => {
    const timer = setTimeout(() => rej(new Error(`server didn't start:\n${log}`)), 20000);
    const onData = (b) => {
      log = (log + b).slice(-65536);
      const m = /setup code: (\S+)/.exec(log);
      if (restore ? log.includes('On this computer:') : m) {
        clearTimeout(timer);
        res(m?.[1]);
      }
    };
    proc.stdout.on('data', onData);
    proc.stderr.on('data', onData);
    proc.on('exit', (code) => rej(new Error(`server exited (${code}):\n${log}`)));
  });
  return {
    url: `${voice ? 'https' : 'http'}://127.0.0.1:${port}`,
    dir,
    ports,
    setupCode,
    log: () => log,
    get pid() { return proc.pid; },
    async restart(whileOffline) {
      if (proc.exitCode !== null || proc.signalCode) throw Error('server already exited');
      await new Promise(resolve => { proc.once('exit', resolve); proc.kill(); });
      await whileOffline?.();
      proc = launch();
      const record = b => { log = (log + b).slice(-65536); };
      proc.stdout.on('data', record);
      proc.stderr.on('data', record);
    },
    async stop() {
      proc.kill();
      // A self-update hands the original pipes to a new process. Release
      // our handles even if cleanup fails so the test can report the failure.
      proc.stdout.destroy();
      proc.stderr.destroy();
      await sleep(300);
      rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
    },
  };
}

// ---------- the browser ----------

function findChrome() {
  if (process.env.CHROME_PATH) return process.env.CHROME_PATH;
  const pf = [process.env.PROGRAMFILES, process.env['PROGRAMFILES(X86)'], process.env.LOCALAPPDATA].filter(Boolean);
  const candidates = [
    ...pf.map((p) => join(p, 'Google', 'Chrome', 'Application', 'chrome.exe')),
    ...pf.map((p) => join(p, 'Microsoft', 'Edge', 'Application', 'msedge.exe')),
    '/usr/bin/google-chrome',
    '/usr/bin/google-chrome-stable',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  ];
  const found = candidates.find((p) => existsSync(p));
  if (!found) throw new Error('No Chrome, Chromium or Edge found; set CHROME_PATH');
  return found;
}

class CDP {
  #id = 0;
  #pending = new Map();
  #listeners = new Set();
  constructor(ws) {
    this.ws = ws;
    ws.addEventListener('close', () => {
      for (const { rej } of this.#pending.values()) rej(Error('Chrome disconnected'));
      this.#pending.clear();
    });
    ws.addEventListener('message', (m) => {
      const d = JSON.parse(m.data);
      if (d.id && this.#pending.has(d.id)) {
        const { res, rej } = this.#pending.get(d.id);
        this.#pending.delete(d.id);
        d.error ? rej(new Error(`${d.error.message} ${d.error.data ?? ''}`)) : res(d.result);
      } else {
        for (const l of this.#listeners) l(d);
      }
    });
  }
  send(method, params = {}, sessionId) {
    const id = ++this.#id;
    this.ws.send(JSON.stringify({ id, method, params, sessionId }));
    return new Promise((res, rej) => this.#pending.set(id, { res, rej }));
  }
  on(fn) {
    this.#listeners.add(fn);
    return () => this.#listeners.delete(fn);
  }
}

export async function launchBrowser({ args: extra = [] } = {}) {
  const profile = mkdtempSync(join(tmpdir(), 'hearth-chrome-'));
  const args = [
    '--headless=new',
    '--remote-debugging-port=0',
    `--user-data-dir=${profile}`,
    '--no-first-run',
    '--no-default-browser-check',
    '--disable-gpu',
    '--use-fake-ui-for-media-stream',
    '--use-fake-device-for-media-stream',
    '--autoplay-policy=no-user-gesture-required',
    '--window-size=1280,800',
    '--ignore-certificate-errors', // the voice tests' self-signed certificate
  ];
  if (process.env.CI) args.push('--no-sandbox');
  const proc = spawn(findChrome(), [...args, ...extra, 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] });
  const wsUrl = await new Promise((res, rej) => {
    let err = '';
    const timer = setTimeout(() => rej(new Error(`Chrome didn't start:\n${err}`)), 20000);
    proc.stderr.on('data', (b) => {
      err = (err + b).slice(-8192);
      const m = /DevTools listening on (ws:\/\/\S+)/.exec(err);
      if (m) {
        clearTimeout(timer);
        res(m[1]);
      }
    });
    proc.on('exit', (code) => rej(new Error(`Chrome exited (${code}):\n${err}`)));
  });
  const ws = new WebSocket(wsUrl);
  await new Promise((res, rej) => {
    ws.addEventListener('open', res, { once: true });
    ws.addEventListener('error', rej, { once: true });
  });
  const cdp = new CDP(ws);
  return {
    /** A new page in its own browser context: separate cookies, like another person or device. */
    async newPage({ cookiesOf } = {}) {
      const { browserContextId } = await cdp.send('Target.createBrowserContext');
      const { targetId } = await cdp.send('Target.createTarget', { url: 'about:blank', browserContextId });
      const { sessionId } = await cdp.send('Target.attachToTarget', { targetId, flatten: true });
      const page = new Page(cdp, sessionId);
      if (cookiesOf) {
        const { cookies } = await cookiesOf.send('Network.getCookies', {});
        await page.send('Network.setCookies', { cookies: cookies.map(({ name, value, domain, path }) => ({ name, value, domain, path, secure: true })) });
      }
      await page.send('Page.enable');
      await page.send('Runtime.enable');
      // Headless pages never have focus; the app marks channels read only with it.
      await page.send('Emulation.setFocusEmulationEnabled', { enabled: true });
      return page;
    },
    async close() {
      ws.close();
      proc.kill();
      await sleep(500);
      rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
    },
  };
}

export class Page {
  errors = [];
  constructor(cdp, sessionId) {
    this.cdp = cdp;
    this.sessionId = sessionId;
    cdp.on((d) => {
      if (d.sessionId !== sessionId) return;
      if (d.method === 'Runtime.exceptionThrown') this.errors.push(d.params.exceptionDetails.exception?.description ?? d.params.exceptionDetails.text);
    });
  }
  send(method, params) {
    return this.cdp.send(method, params, this.sessionId);
  }

  async goto(url) {
    const loaded = new Promise((res) => {
      const off = this.cdp.on((d) => {
        if (d.sessionId === this.sessionId && d.method === 'Page.loadEventFired') {
          off();
          res();
        }
      });
    });
    await this.send('Page.navigate', { url });
    await loaded;
  }

  /** Runs an async function body in the page and returns its (JSON) result. */
  async eval(body, ...args) {
    const r = await this.send('Runtime.evaluate', {
      expression: `(async (...args) => { ${body} })(...${JSON.stringify(args)})`,
      awaitPromise: true,
      returnByValue: true,
      userGesture: true,
    });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? r.exceptionDetails.text);
    return r.result.value;
  }

  /** Waits until the expression is truthy; returns its value. */
  async waitFor(expression, { timeout = 10000, what = expression } = {}) {
    const end = Date.now() + timeout;
    for (;;) {
      const v = await this.eval(`return (${expression});`).catch(() => undefined);
      if (v) return v;
      if (Date.now() > end) throw new Error(`timed out waiting for: ${what}`);
      await sleep(100);
    }
  }

  /** Types into the input under the label whose text starts with `label`. */
  fill(label, value) {
    return this.eval(
      `const [label, value] = args;
      const l = [...document.querySelectorAll('label')].find((l) => l.textContent.trim().startsWith(label));
      const input = l?.querySelector('input, textarea, select');
      if (!input) throw new Error('no field labelled ' + label);
      input.value = value;
      input.dispatchEvent(new Event('input', { bubbles: true }));`,
      label,
      value,
    );
  }

  /** Clicks the first visible element matching `selector` (and containing `text`). */
  click(selector, text = '') {
    return this.eval(
      `const [selector, text] = args;
      const el = [...document.querySelectorAll(selector)].find((e) => e.textContent.includes(text) && e.getClientRects().length);
      if (!el) throw new Error('nothing to click: ' + selector + ' ' + text);
      el.click();`,
      selector,
      text,
    );
  }

  /** Sends a chat message from the composer of the given container. */
  send_(text, container = 'main') {
    return this.eval(
      `const [text, container] = args;
      const box = document.querySelector(container + ' textarea');
      box.value = text;
      box.dispatchEvent(new Event('input', { bubbles: true }));
      box.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));`,
      text,
      container,
    );
  }

  /** Fills in the sign-up form with an invite or setup code. */
  async signUp(url, code, username, displayName) {
    await this.goto(url);
    // A new server goes straight to the code; otherwise it's a click away.
    await this.waitFor(`document.querySelector('input.code')
      || ([...document.querySelectorAll('button')].find((b) => b.textContent.includes('Create an account'))?.click(), false)`, { what: 'the code form' });
    await this.eval(`const i = document.querySelector('input.code'); i.value = args[0]; i.dispatchEvent(new Event('input', { bubbles: true }));`, code);
    await this.click('button[type=submit]', 'Continue');
    await this.waitFor(`document.body.innerText.includes('Code accepted')`);
    await this.fill('Username', username);
    await this.fill('Display name', displayName);
    await this.fill('Password', 'correct horse 1');
    await this.fill('Confirm password', 'correct horse 1');
    await this.click('button[type=submit]', 'Create account');
    await this.waitFor(`document.querySelector('main textarea')`, { what: 'signed in' });
    const recovery = await this.eval("return document.querySelector('.recovery')?.textContent");
    await this.click('button', "I've saved it");
    return recovery;
  }

  viewport(width, height, mobile = false) {
    return this.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile });
  }

  async screenshot(name) {
    const { data } = await this.send('Page.captureScreenshot', { format: 'png' });
    const dir = join(import.meta.dirname, 'artifacts');
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, `${name}.png`), Buffer.from(data, 'base64'));
  }
}
