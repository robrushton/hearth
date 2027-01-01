// Launched only by smoke.test.mjs with a disposable Chromium data directory.
const { app, BrowserWindow } = require('electron');
const { HEARTH_TEST_URL: url, HEARTH_TEST_CODE: setup, HEARTH_TEST_FP: fp } = process.env;
const windows = [];
const assert = require('node:assert/strict');
const { join, dirname } = require('node:path');
const { readFileSync, appendFileSync, existsSync } = require('node:fs');
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
// The Windows hosted runner has no interactive GPU or speaker endpoint.
if (process.env.CI) app.disableHardwareAcceleration();
app.commandLine.appendSwitch('use-fake-device-for-media-stream');
app.commandLine.appendSwitch('autoplay-policy', 'no-user-gesture-required');

async function run() {
  if (!app.commandLine.hasSwitch('user-data-dir') || !/^https:\/\/127\.0\.0\.1:\d+$/.test(url) || !fp)
    throw Error('Run npm run test:smoke with a local server');
  const { Page } = await import('../web/e2e/harness.mjs');
  function client(name) {
    const win = new BrowserWindow({ show: false, width: 1200, height: 800, webPreferences: {
      partition: 'persist:' + name, backgroundThrottling: false, sandbox: true,
    } });
    win.webContents.setAudioMuted(true);
    windows.push(win);
    const wc = win.webContents;
    wc.session.setCertificateVerifyProc((req, done) =>
      done(req.hostname === '127.0.0.1' && req.certificate.fingerprint === fp ? 0 : -2));
    wc.session.setPermissionRequestHandler((_, permission, done) => done(permission === 'media'));
    const page = new Page({ on() {} });
    page.session = wc.session;
    page.goto = address => win.loadURL(address);
    page.eval = (body, ...args) => wc.executeJavaScript(
      '(async (args) => {' + body + '})(' + JSON.stringify(args) + ')', true);
    return page;
  }

  const stage = name => console.error('HEARTH_STAGE ' + name);
  stage('accounts');
  const ada = client('ada'), bob = client('bob');
  if (process.argv.includes('reopen')) {
    for (const page of [ada, bob]) {
      await page.goto(url);
      await page.waitFor("document.querySelector('main textarea') !== null", { what: 'restored login' });
    }
    return;
  }
  await ada.signUp(url, setup, 'ada', 'Ada');
  assert.equal(await ada.eval("return await (await fetch('/LICENSE-Hearth.txt')).text()"),
    readFileSync(join(__dirname, '../LICENSE'), 'utf8'));
  const code = await ada.eval(`return (await (await fetch('/api/invites', {
    method:'POST', headers:{'content-type':'application/json'}, body:'{}'
  })).json()).code`);
  const recovery = await bob.signUp(url, code, 'bob', 'Bob');
  assert.ok(recovery);
  stage('recovery');
  const phone = client('recovery');
  await phone.goto(url);
  await phone.waitFor("document.body.innerText.includes('Forgot your password?')");
  await phone.click('button','Forgot your password?');
  await phone.fill('Recovery or reset code', recovery);
  await phone.fill('New password','battery staple 3');
  await phone.fill('Confirm password','battery staple 3');
  await phone.click('button[type=submit]','Set password');
  const rotated = await phone.waitFor("document.querySelector('.recovery')?.textContent");
  assert.ok(rotated !== recovery, 'recovery code must rotate');
  await bob.waitFor("!!document.querySelector('input[type=password]')");
  await bob.fill('Username','bob');
  await bob.fill('Password','battery staple 3');
  await bob.click('button[type=submit]','Sign in');
  await bob.waitFor("!!document.querySelector('main textarea')");

  stage('attachment');
  await ada.eval(`const input = document.querySelector('main input[type=file]');
    const data = new DataTransfer();
    data.items.add(new File(['sample attachment'], 'pilot notes.txt', {type:'text/plain'}));
    input.files = data.files;
    input.dispatchEvent(new Event('change',{bubbles:true}));`);
  await ada.waitFor("document.querySelector('.pending')?.textContent.includes('pilot notes.txt')");
  await ada.send_('');
  await bob.waitFor("!!document.querySelector('a.download')");
  const file = join(app.getPath('userData'), 'saved.txt');
  const download = new Promise(resolve => {
    bob.session.once('will-download', (_, item) => {
      const name = item.getFilename();
      item.setSavePath(file);
      item.once('done', (_, state) => resolve({name, state}));
    });
  });
  await bob.click('a.download');
  assert.deepEqual(await download, {name:'pilot notes.txt', state:'completed'});
  assert.equal(readFileSync(file, 'utf8'), 'sample attachment');
  await ada.eval("localStorage.setItem('hearth.keybinds', JSON.stringify({ptt:'F8',pushToTalk:true}))");
  await ada.goto(url);
  await ada.waitFor("!!document.querySelector('main textarea')");
  stage('synthetic-media');
  // Capture only an animated test canvas. Never sample the desktop.
  await ada.eval(`navigator.mediaDevices.getUserMedia = async () => {
    const ctx = window.testTone = new AudioContext({sinkId:{type:'none'}, sampleRate:48000});
    await ctx.resume();
    const dest = ctx.createMediaStreamDestination();
    const osc = ctx.createOscillator();
    osc.frequency.value = 620;
    osc.connect(dest);
    osc.start();
    return dest.stream;
  };
  navigator.mediaDevices.getDisplayMedia = async () => {
    const c = document.createElement('canvas');
    c.width = 640; c.height = 360;
    const ctx = c.getContext('2d');
    setInterval(() => {
      ctx.fillStyle = 'hsl(' + Date.now() % 360 + ',80%,60%)';
      ctx.fillRect(0, 0, 640, 360);
    }, 100);
    const stream = c.captureStream(10);
    const audio = await navigator.mediaDevices.getUserMedia();
    stream.addTrack(audio.getAudioTracks()[0]);
    return stream;
  }`);
  await bob.eval(`const ctx = window.meter = new AudioContext({sinkId:{type:'none'}, sampleRate:48000});
    await ctx.resume();
    const analyser = ctx.createAnalyser();
    const buffer = new Float32Array(analyser.fftSize);
    window.volume = (index = 0) => {
      const audio = document.querySelectorAll('audio[data-hearth-audio]')[index];
      if (!audio?.srcObject) return -1;
      audio.muted = true;
      if (window.source?.mediaStream !== audio.srcObject) {
        window.source?.disconnect();
        window.source = ctx.createMediaStreamSource(audio.srcObject);
        window.source.connect(analyser);
      }
      analyser.getFloatTimeDomainData(buffer);
      return Math.max(...buffer.map(Math.abs));
    }`);
  stage('join-voice');
  for (const page of [ada, bob]) {
    await page.click('.sidebar .channel', 'General');
    await page.waitFor("document.querySelector('.voice-status')?.innerText.includes('Voice Connected')",
      { timeout: 20000, what: 'connected' });
  }
  await ada.waitFor("!!document.querySelector('.sidebar button[title=Mute]')", {what:'mic enabled'});
  const press = type => ada.eval("window.dispatchEvent(new KeyboardEvent(args[0], {code:'F8'}))", type);
  const quiet = async () => {
    // Allow the PTT release delay and buffered packets to drain.
    await new Promise(resolve => setTimeout(resolve, 1000));
    for (let i = 0; i < 10; i++) {
      const peak = await bob.eval('return window.volume()');
      if (peak > 0.01) throw Error('Received sound after release or mute: ' + peak);
      await new Promise(resolve => setTimeout(resolve, 100));
    }
  };
  stage('delayed-capture');
  // Release while Chromium is still waiting for microphone access. The
  // returned track must be stopped without ever reaching the other party.
  await ada.eval(`const acquire = navigator.mediaDevices.getUserMedia;
    navigator.mediaDevices.getUserMedia = async (...args) => {
      navigator.mediaDevices.getUserMedia = acquire;
      await new Promise(resolve => window.allowMic = resolve);
      const stream = await acquire(...args);
      window.delayedTrack = stream.getAudioTracks()[0];
      return stream;
    }`);
  await press('keydown');
  await ada.waitFor("typeof window.allowMic === 'function'");
  await press('keyup');
  await ada.waitFor("!document.querySelector('.ptt.on')");
  await ada.eval('window.allowMic()');
  await ada.waitFor("window.delayedTrack?.readyState === 'ended'", {what:'released delayed mic'});
  assert.equal(await bob.eval("return document.querySelectorAll('audio[data-hearth-audio]').length"),0);
  stage('microphone');
  await press('keydown');
  await bob.waitFor('window.volume() > 0.1', { timeout: 20000, what: 'decoded test tone' });
  await press('keyup');
  await quiet();
  await press('keydown');
  await bob.waitFor('window.volume() > 0.1', { what: 'PTT resumes' });
  await ada.eval("window.dispatchEvent(new Event('blur'))");
  await quiet();
  await press('keyup');
  await press('keydown');
  await bob.waitFor('window.volume() > 0.1', { what: 'PTT after focus change' });
  await ada.click('.sidebar button[title="Mute"]');
  await quiet();
  await press('keyup');
  await bob.waitFor(`[...document.querySelectorAll('[data-voice-user]')].some(e =>
    e.textContent.includes('Ada') && e.querySelector('[title="Muted"]'))`, { what: 'remote mute' });
  stage('screen-video');
  await ada.click('.sidebar button[title="Share screen"]');
  await bob.waitFor(`[...document.querySelectorAll('video')].some(v =>
    v.videoWidth > 0 && v.getVideoPlaybackQuality().totalVideoFrames > 2)`,
    { timeout: 20000, what: 'decoded screen frames' });
  stage('screen-audio');
  await bob.waitFor('window.volume(1) > 0.1', {what:'screen audio with muted microphone'});
  await ada.click('.sidebar button[title="Stop sharing"]');
  await bob.waitFor("document.querySelectorAll('audio[data-hearth-audio]').length === 1", {what:'screen audio stopped'});
  await quiet();
  // A synthetic call keeps the mic open between checks, then releases and
  // presses PTT once per minute. The listener must hear both transitions.
  const duration = Number(process.env.HEARTH_CALL_MS || 0);
  if (duration) {
    const report = process.env.HEARTH_CALL_REPORT;
    const record = state => appendFileSync(report, JSON.stringify({ time:new Date().toISOString(), ...state }) + '\n');
    const start = Date.now();
    let previous = start, checks = 0;
    record({state:'connected', duration});
    await ada.click('.sidebar button[title="Unmute"]');
    await press('keydown');
    do {
      await bob.waitFor('window.volume() > 0.1', {what:'live call audio'});
      await sleep(Math.min(60000, Math.max(0, duration - (Date.now()-start))));
      if (existsSync(join(dirname(report), 'STOP'))) throw Error('operator stopped run');
      const gap = Date.now() - previous;
      assert.ok(gap < 90000, 'call sample missed, check sleep or stalls');
      previous = Date.now();
      for (const page of [ada,bob])
        assert.equal(await page.eval("return document.querySelector('.voice-status')?.innerText.includes('Voice Connected')"), true);
      const peak = await bob.eval('return window.volume()');
      assert.ok(peak > 0.1, 'test tone missing');
      await press('keyup');
      await quiet();
      record({state:'sample', checks:++checks, gap, peak, silence:true});
      if (Date.now()-start >= duration) break;
      await press('keydown');
    } while (true);
    record({state:'call complete', checks});
  }
  for (const win of windows) await win.webContents.session.cookies.flushStore();
}
app.whenReady().then(run).then(() => app.exit(0), err => { console.error(err); app.exit(1); });
