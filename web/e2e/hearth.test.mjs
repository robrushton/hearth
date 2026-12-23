// Browser tests: two people use Hearth in headless Chrome against a fresh
// server. Run from web/ after `npm run build`:  npm run test:e2e
// (needs Go and Chrome/Chromium/Edge; set CHROME_PATH if it isn't found)

import { test, before, after, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { startServer, launchBrowser } from './harness.mjs';

let server, browser, ada, bob, github;
let bobsCode;

before(async () => {
  // A stand-in for GitHub, where version 0.3.0 is out.
  github = createServer((_req, res) => res.end('{"tag_name":"v0.3.0"}'));
  await new Promise((r) => github.listen(0, '127.0.0.1', r));
  server = await startServer({ vars: { version: '0.2.9', updateRepo: 'someone/hearth', updateAPI: `http://127.0.0.1:${github.address().port}` } });
  browser = await launchBrowser();
  ada = await browser.newPage();
  bob = await browser.newPage();
});

after(async () => {
  await browser?.close();
  await server?.stop();
  github?.close();
});

// Keep a picture of whatever failed.
afterEach(async (t) => {
  if (t.passed === false || t.error) {
    const name = t.name.replace(/\W+/g, '-');
    await ada?.screenshot(`${name}-ada`).catch(() => {});
    await bob?.screenshot(`${name}-bob`).catch(() => {});
  }
});

const messageTexts = (page, container = 'main > .body > .chat, main .chat') =>
  page.eval(`return [...document.querySelector(args[0]).querySelectorAll('article .body')].map((b) => b.innerText.trim());`, container);

test('the first account is made with the setup code and becomes admin', async () => {
  await ada.goto(server.url);
  await ada.waitFor(`document.querySelector('input.code')`);
  await ada.fill('Setup code', server.setupCode);
  await ada.click('button[type=submit]', 'Continue');
  await ada.waitFor(`document.body.innerText.includes('Code accepted')`);
  await ada.fill('Username', 'ada');
  await ada.fill('Display name', 'Ada');
  await ada.fill('Password', 'correct horse 1');
  await ada.fill('Confirm password', 'correct horse 1');
  await ada.click('button[type=submit]', 'Create account');
  await ada.waitFor(`document.querySelector('main h1')?.textContent === 'general'`, { what: '#general to open' });
  await ada.waitFor(`/^\\w{5}(-\\w{5}){3}$/.test(document.querySelector('.recovery')?.textContent)`, { what: 'the recovery code' });
  await ada.click('button', "I've saved it");
  assert.ok(await ada.eval(`return !!document.querySelector('button[title^="Server settings"]')`), 'admin sees server settings');
});

test('a second person joins with an invite code', async () => {
  const code = await ada.eval(`const r = await fetch('/api/invites', { method: 'POST', headers: { 'content-type': 'application/json' }, body: '{}' }); return (await r.json()).code;`);
  await bob.goto(server.url);
  await bob.waitFor(`document.body.innerText.includes('Create an account')`, { what: 'sign-in form' });
  await bob.click('button', 'Create an account');
  await bob.fill('Invite code', code);
  await bob.click('button[type=submit]', 'Continue');
  await bob.waitFor(`document.body.innerText.includes('Code accepted')`);
  await bob.fill('Username', 'bob');
  await bob.fill('Display name', 'Bob');
  await bob.fill('Password', 'battery staple 2');
  await bob.fill('Confirm password', 'battery staple 2');
  await bob.click('button[type=submit]', 'Create account');
  await bob.waitFor(`document.querySelector('main h1')?.textContent === 'general'`);
  bobsCode = await bob.eval(`return document.querySelector('.recovery').textContent`);
  await bob.click('button', "I've saved it");
  await ada.waitFor(`document.querySelector('.members')?.innerText.includes('Bob')`, { what: 'Bob online for Ada' });
});

test('a recovery code gets you back in without an admin', async () => {
  const phone = await browser.newPage();
  await phone.goto(server.url);
  await phone.waitFor(`document.body.innerText.includes('Forgot your password?')`, { what: 'sign-in form' });
  await phone.click('button', 'Forgot your password?');
  await phone.fill('Recovery or reset code', bobsCode);
  await phone.fill('New password', 'battery staple 3');
  await phone.fill('Confirm password', 'battery staple 3');
  await phone.click('button[type=submit]', 'Set password');
  const next = await phone.waitFor(`document.querySelector('.recovery')?.textContent`, { what: 'the next code' });
  assert.notEqual(next, bobsCode);
  // Everywhere else he's signed out, and signs back in with the new password.
  await bob.waitFor(`document.body.innerText.includes('Forgot your password?')`, { what: 'signed out' });
  await bob.fill('Username', 'bob');
  await bob.fill('Password', 'battery staple 3');
  await bob.click('button[type=submit]', 'Sign in');
  await bob.waitFor(`document.querySelector('main h1')?.textContent === 'general'`);
});

test('messages arrive live, with Markdown', async () => {
  await ada.send_('Hello **everyone**, try `code` and ||a spoiler||');
  await bob.waitFor(`document.querySelector('main article .body strong')?.textContent === 'everyone'`, { what: 'bold text at Bob' });
  const ok = await bob.eval(`const b = document.querySelector('main article .body strong').closest('.body');
    return { code: b.querySelector('code')?.textContent, spoiler: b.querySelector('.spoiler')?.textContent };`);
  assert.deepEqual(ok, { code: 'code', spoiler: 'a spoiler' });
  await bob.send_('Hi Ada');
  await ada.waitFor(`[...document.querySelectorAll('main article .body')].some((b) => b.innerText.includes('Hi Ada'))`);
});

test('editing and deleting a message reach the other person', async () => {
  await bob.send_('tpyo here');
  await ada.waitFor(`document.body.innerText.includes('tpyo here')`);
  // Bob edits his last message.
  await bob.eval(`const a = [...document.querySelectorAll('main article')].at(-1); a.querySelector('button[title="Edit"]').click();`);
  await bob.waitFor(`document.querySelector('main .edit textarea')`);
  await bob.eval(`const t = document.querySelector('main .edit textarea'); t.value = 'typo fixed'; t.dispatchEvent(new Event('input', { bubbles: true })); t.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));`);
  await ada.waitFor(`document.body.innerText.includes('typo fixed') && !document.body.innerText.includes('tpyo here')`, { what: 'edit at Ada' });
  // Shift-click delete skips the confirmation.
  await bob.eval(`const a = [...document.querySelectorAll('main article')].at(-1); a.querySelector('button.danger').dispatchEvent(new MouseEvent('click', { bubbles: true, shiftKey: true }));`);
  await ada.waitFor(`!document.body.innerText.includes('typo fixed')`, { what: 'delete at Ada' });
});

test('a thread opens beside the channel and shows its reply count', async () => {
  await ada.send_('Game tonight?');
  await bob.waitFor(`document.body.innerText.includes('Game tonight?')`);
  await bob.eval(`const a = [...document.querySelectorAll('main article')].find((a) => a.innerText.includes('Game tonight?')); a.querySelector('button[title="Create thread"]').click();`);
  await bob.waitFor(`document.querySelector('.thread-panel textarea')`, { what: 'thread panel' });
  assert.ok(await bob.eval(`return document.querySelector('.thread-panel').innerText.includes("Started from Ada's message");`));
  await bob.send_("I'm in", '.thread-panel');
  await ada.waitFor(`document.querySelector('.thread-chip')?.innerText.includes('1 message')`, { what: 'thread line at Ada' });
  await ada.click('.thread-chip');
  await ada.waitFor(`document.querySelector('.thread-panel')?.innerText.includes("I'm in")`);
});

test('search finds a message and jumps to it', async () => {
  await ada.eval(`const i = document.querySelector('input[aria-label="Search messages"]'); i.focus(); i.value = 'everyone'; i.dispatchEvent(new Event('input', { bubbles: true })); i.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));`);
  await ada.waitFor(`document.querySelector('.search .panel')?.innerText.includes('everyone')`, { what: 'search results' });
});

test('direct messages reach only the other person', async () => {
  await ada.eval(`document.querySelector('[title="Close thread"]')?.click()`);
  await ada.waitFor(`document.querySelector('.members .member')`);
  await ada.click('.members .member', 'Bob');
  await ada.waitFor(`document.querySelector('main h1')?.textContent === 'Bob'`);
  await ada.send_('Just between us');
  await bob.waitFor(`document.querySelector('.dms .dm.unread')?.innerText.includes('Ada')`, { what: 'the unread message at Bob' });
  assert.equal(await bob.eval(`return document.querySelector('.dms .badge').textContent`), '1');
  await bob.click('.dms .dm', 'Ada');
  await bob.waitFor(`document.querySelector('main .chat').innerText.includes('Just between us')`);
  await bob.waitFor(`!document.querySelector('.dms .badge')`, { what: 'read' });
  assert.equal(await bob.eval(`return !!document.querySelector('.members')`), false);
  await bob.send_('Got it');
  await ada.waitFor(`document.querySelector('main .chat').innerText.includes('Got it')`);
  if (process.env.SHOTS) await ada.screenshot('dm');
  for (const p of [ada, bob]) {
    await p.click('.sidebar .channel', 'general');
    await p.waitFor(`document.querySelector('main h1')?.textContent === 'general'`);
  }
});

test('two people can have the same name', async () => {
  const rename = (name) => bob.eval(`return (await fetch('/api/me/name', { method: 'PUT', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ name: args[0] }) })).status`, name);
  const members = `[...document.querySelectorAll('.members .member')].map((m) => m.lastChild.textContent).join()`;
  assert.equal(await rename('Ada'), 200);
  for (const p of [ada, bob]) await p.waitFor(`${members} === 'Ada#1,Ada#2'`, { what: 'both, told apart' });
  // Bob's messages are still his and Ada's still hers.
  await bob.send_('which one am I?');
  await ada.waitFor(`[...document.querySelectorAll('main article')].at(-1).innerText.includes('which one am I?')`);
  assert.equal(await ada.eval(`return [...document.querySelectorAll('main article .meta strong')].at(-1).textContent`), 'Ada#2');
  const edits = (p, text) => p.eval(`return !!([...document.querySelectorAll('main article')].findLast((a) => a.innerText.includes(args[0])).querySelector('button[title="Edit"]'))`, text);
  assert.equal(await edits(bob, 'Game tonight?'), false, "Bob can't edit Ada's message");
  assert.equal(await edits(bob, 'which one am I?'), true);
  // A mention says which one, and reaches only them.
  await ada.send_('you are @Ada#2, right?');
  await bob.waitFor(`[...document.querySelectorAll('main article.mentions-me')].some((a) => a.innerText.includes('you are @Ada#2, right?'))`, { what: 'the mention at Bob' });
  if (process.env.SHOTS) await ada.screenshot('same-name');
  assert.equal(await rename('Bob'), 200);
  for (const p of [ada, bob]) await p.waitFor(`${members} === 'Ada,Bob'`, { what: 'plain names again' });
  await ada.waitFor(`document.querySelector('main .chat').innerText.includes('you are @Bob')`, { what: 'the mention under the new name' });
});

test('an uploaded image shows for people who can see it, and nobody else', async () => {
  const up = (page) => page.eval(`const b = await new Promise((r) => { const c = document.createElement('canvas'); c.width = c.height = 8; c.toBlob(r); });
    const f = new FormData(); f.append('file', b, 'a.png');
    return (await (await fetch('/api/upload', { method: 'POST', body: f })).json()).url;`);
  const status = (page, url) => page.eval(`return (await fetch('${url}')).status`);
  const send = (page, url) => page.eval(`const id = (await (await fetch('/api/channels')).json()).find((c) => c.name === 'general').id;
    const ws = new WebSocket('ws://' + location.host + '/ws');
    await new Promise((r) => (ws.onopen = r));
    ws.send(JSON.stringify({ type: 'send', channelId: id, content: 'a picture', imageUrl: '${url}' }));
    await new Promise((r) => setTimeout(r, 500)); ws.close();`);
  const url = await up(ada);
  assert.equal(await status(ada, url), 200);
  assert.equal(await status(bob, url), 404, 'not posted yet');
  await send(bob, url);
  assert.equal(await status(bob, url), 404, 'posting it yourself does not open it');
  await send(ada, url);
  await bob.waitFor(`[...document.querySelectorAll('img')].some((i) => i.src.endsWith('${url}') && i.naturalWidth === 8)`, { what: 'the picture' });
  assert.equal((await fetch(server.url + url)).status, 401);
  assert.equal((await fetch(server.url + '/uploads/')).status, 404);
});

test('admins are told about a new server version', async () => {
  await ada.waitFor(`document.querySelector('.update-dot')`, { what: 'the mark on the settings button' });
  assert.match(server.log(), /Hearth 0\.3\.0 is out \(this is 0\.2\.9\)/);
  assert.equal(await bob.eval(`return !!document.querySelector('.update-dot') || 'serverUpdate' in await (await fetch('/api/me')).json()`), false);
  await ada.eval(`document.querySelector('button[title^="Server settings"]').click()`);
  await ada.waitFor(`document.querySelector('.update')?.innerText.includes('Update available: Hearth 0.3.0')`, { what: 'the notice' });
  assert.equal(await ada.eval(`return document.querySelector('.update a').href`), 'https://github.com/someone/hearth/releases/tag/v0.3.0');
  if (process.env.SHOTS) await ada.screenshot('server-update');
  await ada.eval(`document.querySelector('button[title="Close (Esc)"]').click()`);
});

test('on a phone the channel list is a drawer', async () => {
  await bob.viewport(375, 812, true);
  await bob.waitFor(`getComputedStyle(document.querySelector('header .menu')).display !== 'none'`, { what: 'menu button' });
  // The drawer slides away once the layout switches.
  await bob.waitFor(`document.querySelector('.sidebar').getBoundingClientRect().right <= 0`, { what: 'drawer starts closed' });
  await bob.click('header .menu');
  await bob.waitFor(`document.querySelector('.sidebar').getBoundingClientRect().left >= 0`, { what: 'drawer open' });
  await bob.click('.sidebar .channel', 'general');
  await bob.waitFor(`!document.querySelector('.app').classList.contains('nav-open')`, { what: 'drawer closes' });
  await bob.viewport(1280, 800);
});

test('no page errors', () => {
  assert.deepEqual([...ada.errors, ...bob.errors], []);
});
