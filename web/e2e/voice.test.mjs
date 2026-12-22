// Voice tests: the server as people run it (HTTPS, with its own LiveKit) and
// headless Chrome with a fake microphone. Skipped without LiveKit in
// tools/livekit (or LIVEKIT_BIN).

import { test, before, after } from 'node:test';
import assert from 'node:assert/strict';
import { startServer, launchBrowser, liveKitBinary } from './harness.mjs';

const skip = liveKitBinary() ? false : 'no LiveKit in tools/livekit';
let server, browser, ada, bob;
const list = (page) => page.eval(`return document.querySelector('.sidebar').innerText`);
const join = (page, name) => page.click('.sidebar .channel', name);
const connected = (page) => page.waitFor(`document.querySelector('.voice-status')?.innerText.includes('Voice Connected')`, { timeout: 20000, what: 'voice' });
const hangUp = (page) => page.eval(`[...document.querySelectorAll('.sidebar button[title]')].find((b) => /disconnect|leave/i.test(b.title)).click()`);
// Names under voice channels in the sidebar.
const inVoice = (page, name) => page.waitFor(`[...document.querySelectorAll('.sidebar [data-voice-user]')].some((e) => e.querySelector('.name').textContent === '${name}')`, { what: `${name} shown in voice` });
const notInVoice = (page, name) => page.waitFor(`![...document.querySelectorAll('.sidebar [data-voice-user]')].some((e) => e.querySelector('.name').textContent === '${name}')`, { what: `${name} gone from voice` });

before(async () => {
  if (skip) return;
  server = await startServer({ voice: true }); // first, so a failed build leaves no browser behind
  browser = await launchBrowser();
  [ada, bob] = await Promise.all([browser.newPage(), browser.newPage()]);
  await ada.signUp(server.url, server.setupCode, 'ada', 'Ada');
  const code = await ada.eval(`const h = { 'content-type': 'application/json' };
    await fetch('/api/channels', { method: 'POST', headers: h, body: JSON.stringify({ name: 'Second', kind: 'voice' }) });
    return (await (await fetch('/api/invites', { method: 'POST', headers: h, body: '{}' })).json()).code;`);
  await bob.signUp(server.url, code, 'bob', 'Bob');
});

after(async () => {
  await browser?.close();
  await server?.stop();
});

test('people in a call are shown to everyone, as LiveKit reports them', { skip }, async () => {
  await join(ada, 'General');
  await connected(ada);
  await inVoice(bob, 'Ada');
  // An app claiming to be in voice isn't believed.
  await bob.eval(`const ws = new WebSocket(location.origin.replace('http', 'ws') + '/ws');
    await new Promise((r) => (ws.onopen = r));
    const id = (await (await fetch('/api/channels')).json()).find((c) => c.kind === 'voice').id;
    ws.send(JSON.stringify({ type: 'voice_join', channelId: id }));
    window.fake = ws;`);
  await new Promise((r) => setTimeout(r, 500));
  await notInVoice(ada, 'Bob');
  await bob.eval(`window.fake.close()`);
});

test('two people with the same name are both in the call', { skip }, async () => {
  const rename = (name) => bob.eval(`return (await fetch('/api/me/name', { method: 'PUT', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ name: args[0] }) })).status`, name);
  await join(bob, 'General');
  await connected(bob);
  await inVoice(ada, 'Bob');
  assert.equal(await rename('Ada'), 200); // no need to rejoin
  await inVoice(ada, 'Ada#1');
  await inVoice(ada, 'Ada#2');
  assert.equal(await ada.eval(`return !!document.querySelector('.voice-status')`), true, 'the first Ada stays in the call');
  await rename('Bob');
  await inVoice(ada, 'Ada');
  await inVoice(ada, 'Bob');
  await hangUp(bob);
  await notInVoice(ada, 'Bob');
});

test('joining on a second device hangs up the first', { skip }, async () => {
  const phone = await browser.newPage({ cookiesOf: ada });
  await phone.goto(server.url);
  await phone.waitFor(`document.querySelector('main textarea')`);
  const left = `!document.querySelector('.voice-status') && document.body.innerText.includes('on another device')`;
  await join(phone, 'General'); // the same channel
  await connected(phone);
  await ada.waitFor(left, { what: 'first device hung up' });
  await join(ada, 'Second'); // a different one
  await connected(ada);
  await phone.waitFor(left, { what: 'second device hung up' });
  await inVoice(bob, 'Ada');
  await hangUp(ada);
  await notInVoice(bob, 'Ada');
});

test('voice works when only the app\'s own port gets through', { skip }, async (t) => {
  // Chrome without UDP, that can't use LiveKit's own TCP port either.
  const strict = await launchBrowser({ args: ['--force-webrtc-ip-handling-policy=disable_non_proxied_udp', '--webrtc-ip-handling-policy=disable_non_proxied_udp'] });
  t.after(() => strict.close());
  const [a, b] = await Promise.all([ada, bob].map(async (from) => {
    const page = await strict.newPage({ cookiesOf: from });
    await page.send('Page.addScriptToEvaluateOnNewDocument', { source: `
      const P = RTCPeerConnection.prototype, add = P.addIceCandidate, set = P.setRemoteDescription;
      window.pcs = new Set();
      P.addIceCandidate = function (c, ...r) {
        window.pcs.add(this);
        const f = c?.candidate?.split(' ');
        return f && f[5] !== location.port ? Promise.resolve() : add.call(this, c, ...r);
      };
      P.setRemoteDescription = function (d, ...r) {
        window.pcs.add(this);
        const sdp = d.sdp.split('\\r\\n').filter((l) => !l.startsWith('a=candidate') || l.split(' ')[5] === location.port).join('\\r\\n');
        return set.call(this, { type: d.type, sdp }, ...r);
      };` });
    await page.goto(server.url);
    await page.waitFor(`document.querySelector('main textarea')`);
    return page;
  }));
  await Promise.all([join(a, 'General'), join(b, 'General')]);
  await Promise.all([connected(a), connected(b)]);
  // Bob receives Ada's (fake, beeping) microphone, over TCP on the app's port.
  const got = await b.waitFor(`await (async () => {
    for (const pc of window.pcs) {
      const s = [...(await pc.getStats()).values()];
      const audio = s.find((x) => x.type === 'inbound-rtp' && x.kind === 'audio' && x.bytesReceived > 5000);
      const pair = s.find((x) => x.type === 'candidate-pair' && x.nominated && x.state === 'succeeded');
      const remote = pair && s.find((x) => x.id === pair.remoteCandidateId);
      if (audio && remote) return { protocol: remote.protocol, port: String(remote.port), here: location.port };
    }
  })()`, { timeout: 20000, what: 'sound' });
  assert.equal(got.protocol, 'tcp');
  assert.equal(got.port, got.here);
  await Promise.all([hangUp(a), hangUp(b)]);
});

test('no page errors', { skip }, () => assert.deepEqual([...ada.errors, ...bob.errors], []));
