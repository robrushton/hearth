import { test, before, after } from 'node:test';
import assert from 'node:assert/strict';
import { startServer, launchBrowser } from './harness.mjs';

let server, browser, ada, bob, cam;
const general = async () => {
  await ada.click('.sidebar .channel', 'general');
  await ada.waitFor("document.querySelector('main h1')?.textContent === 'general'");
};
const dm = async () => {
  await ada.click('.members .member', 'Bob');
  await ada.waitFor("document.querySelector('main h1')?.textContent === 'Bob'");
};
const draft = () => ada.eval("return document.querySelector('main textarea').value");
const type = (text) => ada.eval(`const t = document.querySelector('main textarea');
  t.value = args[0]; t.dispatchEvent(new Event('input', { bubbles: true }));`, text);
const history = (id) => ada.eval("return (await fetch('/api/channels/' + args[0] + '/messages')).json()", id);
const channels = () => ada.eval("return (await fetch('/api/channels')).json()");

before(async () => {
  server = await startServer();
  browser = await launchBrowser();
  [ada, bob, cam] = await Promise.all([browser.newPage(), browser.newPage(), browser.newPage()]);
  await ada.signUp(server.url, server.setupCode, 'ada', 'Ada');
  for (const [page, name] of [[bob, 'Bob'], [cam, 'Cam']]) {
    const code = await ada.eval(`return (await (await fetch('/api/invites', {
      method: 'POST', headers: {'content-type':'application/json'}, body: '{}'
    })).json()).code`);
    await page.signUp(server.url, code, name.toLowerCase(), name);
  }
  await ada.waitFor("document.querySelector('.members')?.innerText.includes('Bob')");
});

after(async () => {
  await browser?.close();
  await server?.stop();
});

// Hold the actual multipart request until navigation has finished.
async function pendingUpload(caption, container = 'main', page = ada) {
  await page.eval(`
    const t = document.querySelector(args[0] + ' textarea');
    const png = await new Promise(r => document.createElement('canvas').toBlob(r));
    const files = new DataTransfer();
    files.items.add(new File([png], 'sample.png', {type:'image/png'}));
    t.dispatchEvent(new ClipboardEvent('paste', {bubbles:true, clipboardData:files}));
    const send = XMLHttpRequest.prototype.send;
    XMLHttpRequest.prototype.send = function(body) {
      XMLHttpRequest.prototype.send = send;
      window.finishUpload = () => send.call(this, body);
    };`, container);
  await page.send_(caption, container);
  await page.waitFor('!!window.finishUpload');
}

async function checkDestination(id, caption) {
  await general();
  await ada.eval('window.finishUpload(); delete window.finishUpload');
  const publicId = (await channels()).find(c => c.name === 'general').id;
  await ada.waitFor(`(await Promise.all([${id},${publicId}].map(async id =>
    (await (await fetch('/api/channels/' + id + '/messages')).json()).some(m => m.content === '${caption}')))).some(Boolean)`);
  assert.equal((await history(publicId)).some(m => m.content === caption), false);
  const saved = (await history(id)).filter(m => m.content === caption);
  assert.equal(saved.length, 1);
  assert.ok(saved[0].imageUrl);
  assert.equal(await cam.eval('return (await fetch(args[0])).status', saved[0].imageUrl), 404);
  assert.equal(await cam.eval('return document.body.innerText.includes(args[0])', caption), false);
}

test('a DM upload stays private when switching to general', async () => {
  await dm();
  const id = (await channels()).find(c => c.dm).id;
  await pendingUpload('only for Bob');
  await checkDestination(id, 'only for Bob');
  await bob.click('.dms .dm', 'Ada');
  await bob.waitFor("document.querySelector('article .img img')?.naturalWidth > 0");
});

test('unsent drafts belong to their original conversation', async () => {
  await dm();
  await type('private draft');
  await general();
  assert.equal(await draft(), '');
  await type('public draft');
  await dm();
  assert.equal(await draft(), 'private draft');
  await general();
  assert.equal(await draft(), 'public draft');
  await type('');
});

test('private channel and thread uploads stay put when leaving the view', async () => {
  const id = await ada.eval(`const headers = {'content-type':'application/json'};
    const ch = await (await fetch('/api/channels', {method:'POST', headers, body: JSON.stringify({name:'staff', kind:'text'})})).json();
    await fetch('/api/channels/' + ch.id + '/access', {method:'PUT', headers, body:JSON.stringify({private:true,roles:[]})});
    return ch.id;`);
  await ada.waitFor("document.querySelector('.sidebar')?.innerText.includes('staff')");
  await ada.click('.sidebar .channel','staff');
  await ada.waitFor("document.querySelector('main h1')?.textContent === 'staff'");
  await pendingUpload('staff only');
  await checkDestination(id, 'staff only');
  await ada.click('.sidebar .channel','staff');
  await ada.waitFor("document.querySelector('article button[title=\"Create thread\"]')");
  await ada.eval(`document.querySelector('article button[title="Create thread"]').click()`);
  await ada.waitFor("document.querySelector('.thread-panel textarea')");
  const thread = (await channels()).find(c => c.parentId === id);
  await pendingUpload('thread only', '.thread-panel');
  await checkDestination(thread.id, 'thread only');
});

test('oversized UTF-8 stays editable, including after reload', async () => {
  await general();
  const long = '😀'.repeat(1001);
  await ada.send_(long);
  await ada.waitFor("document.querySelector('.composer .error')?.innerText.includes('4,000')");
  assert.equal(await draft(), long);
  await ada.goto(server.url);
  await ada.waitFor("document.querySelector('main textarea')?.value.length === 2002");
  await ada.send_('edited down');
  await ada.waitFor("document.querySelector('main textarea').value === ''");
  await cam.waitFor("document.body.innerText.includes('edited down')");
  await ada.eval(`document.querySelector('main article button[title="Edit"]').click()`);
  await ada.send_('x'.repeat(4001), '.edit');
  await ada.waitFor("document.querySelector('.edit textarea')?.value.length === 4001 && document.querySelector('.composer .error')");
  await ada.click('.edit button', 'cancel');
});

test('a lost acknowledgement and retry after reload persist one message', async () => {
  await ada.eval(`
    const send = WebSocket.prototype.send;
    WebSocket.prototype.send = function(data) {
      if (JSON.parse(data).type === 'send') {
        const receive = this.onmessage;
        this.onmessage = e => {
          if (JSON.parse(e.data).type === 'saved') this.close();
          else receive(e);
        };
        WebSocket.prototype.send = send;
      }
      return send.call(this, data);
    };`);
  await ada.send_('retry only once');
  await ada.waitFor("document.querySelector('.composer .error')?.innerText.includes('Connection lost')");
  await cam.waitFor("document.body.innerText.includes('retry only once')");
  await ada.goto(server.url);
  await ada.waitFor("document.querySelector('main textarea')?.value === 'retry only once' && document.querySelector('.dot.on')");
  await ada.eval(`document.querySelector('main textarea').dispatchEvent(new KeyboardEvent('keydown', {key:'Enter', bubbles:true}))`);
  await ada.waitFor("document.querySelector('main textarea').value === ''");
  const publicId = (await channels()).find(c => c.name === 'general').id;
  assert.equal((await history(publicId)).filter(m => m.content === 'retry only once').length, 1);
  assert.equal(await cam.eval("return [...document.querySelectorAll('article')].filter(a => a.innerText.includes('retry only once')).length"), 1);
});

test('a permission change while sending keeps the rejected draft for retry', async () => {
  const original = await ada.eval("return (await (await fetch('/api/roles')).json()).find(r => r.id === 1).perms");
  const setPerms = perms => ada.eval(`return (await fetch('/api/roles/1', {method:'PATCH',
    headers:{'content-type':'application/json'},body:JSON.stringify({perms:args[0]})})).status`, perms);
  await cam.eval(`
    const send = WebSocket.prototype.send;
    WebSocket.prototype.send = function(data) {
      if (JSON.parse(data).type !== 'send') return send.call(this,data);
      WebSocket.prototype.send = send;
      window.releaseSend = () => send.call(this,data);
    };`);
  await cam.send_('retain this text');
  await cam.waitFor('!!window.releaseSend');
  try {
    assert.equal(await setPerms(original & ~(1 << 5)), 200);
    await cam.eval('window.releaseSend()');
    await cam.waitFor("document.querySelector('.composer .error')?.innerText.includes('permission')");
  } finally {
    await setPerms(original);
  }
  await cam.waitFor("document.querySelector('main .input-row textarea')?.value === 'retain this text'");
  assert.equal(await ada.eval("return document.body.innerText.includes('retain this text')"), false);
  await cam.send_('retain this text');
  await ada.waitFor("document.body.innerText.includes('retain this text')");
});

test('file attachments have private, named downloads and searchable names', async () => {
  await dm();
  const name = 'meeting notes.txt';
  await ada.eval(`const input = document.querySelector('main input[type=file]');
    const data = new DataTransfer();
    data.items.add(new File(['test file contents'], args[0], {type:'text/plain'}));
    input.files = data.files;
    input.dispatchEvent(new Event('change',{bubbles:true}));`, name);
  await ada.waitFor("document.querySelector('.pending')?.textContent.includes('meeting notes.txt')");
  await ada.send_('');
  const url = await bob.waitFor("document.querySelector('a.download')?.href");
  assert.equal(await bob.eval("return document.querySelector('a.download').download"), name);
  const file = await bob.eval(`const r = await fetch(args[0]); return {
    type:r.headers.get('content-type'), mode:r.headers.get('content-disposition'),
    sniff:r.headers.get('x-content-type-options'), body:await r.text()
  }`, url);
  assert.equal(file.body, 'test file contents');
  assert.equal(file.type, 'application/octet-stream');
  assert.match(file.mode, /^attachment;.*meeting notes\.txt/);
  assert.equal(file.sniff, 'nosniff');
  assert.equal(await cam.eval("return (await fetch(args[0])).status", url), 404);
  assert.equal((await fetch(url)).status, 401);
  const search = p => p.eval("return (await (await fetch('/api/search?q=meeting')).json()).map(m => m.fileName)");
  assert.deepEqual(await search(bob), [name]);
  assert.deepEqual(await search(cam), []);
  await ada.eval(`document.querySelector('a.download').closest('article').querySelector('button.danger')
    .dispatchEvent(new MouseEvent('click',{bubbles:true,shiftKey:true}));`);
  await bob.waitFor("!document.querySelector('a.download')");
  assert.equal(await bob.eval("return (await fetch(args[0])).status", url), 404);
  await general();
  assert.deepEqual([...ada.errors,...bob.errors,...cam.errors],[]);
});

test('logout discards an unfinished send before the next account signs in', async () => {
  const publicId = (await channels()).find(c => c.name === 'general').id;
  await pendingUpload('discard at logout', 'main', cam);
  await cam.waitFor("Object.keys(sessionStorage).some(k => k.startsWith('hearth:send:'))");
  await cam.eval("await fetch('/api/auth/logout', {method:'POST'})");
  await cam.waitFor("document.querySelector('input[type=password]')");
  assert.equal(await cam.eval("return Object.keys(sessionStorage).some(k => k.startsWith('hearth:send:'))"), false);
  await cam.fill('Username', 'bob');
  await cam.fill('Password', 'correct horse 1');
  await cam.click('button[type=submit]', 'Sign in');
  await cam.waitFor("document.querySelector('main textarea') && document.querySelector('.dot.on')");
  await cam.eval("try { window.finishUpload(); } catch (e) { if (e.name !== 'InvalidStateError') throw e; }");
  await cam.send_('new session ready');
  await ada.waitFor("document.body.innerText.includes('new session ready')");
  assert.equal((await history(publicId)).some(m => m.content === 'discard at logout'), false);
  assert.deepEqual(cam.errors, []);
});

test('burst, paging and a reconnect restore the server tail and offline pin', async () => {
  const reader = await browser.newPage({cookiesOf: bob});
  await reader.send('Page.addScriptToEvaluateOnNewDocument', {source:`
    const Socket = WebSocket;
    window.WebSocket = class extends Socket {
      constructor(...args) { super(...args); window.chatSocket = this; }
    };`});
  await reader.goto(server.url);
  await reader.waitFor("document.querySelector('main textarea') && document.querySelector('.dot.on')");
  const id = (await channels()).find(c => c.name === 'general').id;
  await ada.eval(`
    const ws = window.burst = new WebSocket(location.origin.replace('http', 'ws') + '/ws');
    await new Promise(resolve => ws.onopen = resolve);
    for (let i = 1; i <= 211; i++) {
      await new Promise((resolve,reject) => {
        ws.onmessage = e => {
          const m = JSON.parse(e.data);
          if (m.type === 'error') reject(Error(m.error));
          if (m.type === 'message' && m.message.content === 'burst-' + i) resolve();
        };
        ws.send(JSON.stringify({type:'send', channelId:args[0], content:'burst-' + i}));
        setTimeout(() => reject(Error('burst timeout')), 5000);
      });
    }`, id);
  const rows = "document.querySelectorAll('main article[data-id]')";
  await reader.waitFor("document.querySelector('main .messages').innerText.includes('burst-211')");
  assert.equal(await reader.eval('return ' + rows + '.length'), 200);
  await reader.click('main button.older');
  await reader.waitFor(rows + '.length > 211');
  const last = (await history(id)).at(-1).id;
  await reader.eval('window.chatSocket.close()');
  await reader.waitFor('window.chatSocket.readyState === 3');
  await ada.eval(`burst.send(JSON.stringify({type:'pin',messageId:args[0],on:true}));
    burst.send(JSON.stringify({type:'send',channelId:args[1],content:'during reconnect'}));`, last, id);
  await reader.waitFor("document.querySelector('.pins .count') && document.querySelector('main .messages').innerText.includes('during reconnect')");
  const tail = await history(id);
  assert.deepEqual(await reader.eval('return [...' + rows + '].map(e=>Number(e.dataset.id))'), tail.map(m=>m.id));
  await reader.send('Page.bringToFront');
  await reader.waitFor(`(await (await fetch('/api/channels')).json()).find(c => c.id === ${id}).lastRead === ${tail.at(-1).id}`,
    {what: 'read marker catches up after reconnect'});
  await reader.click('.pins .toggle');
  await reader.waitFor("document.querySelector('.pins .panel').innerText.includes('burst-211')");
  await ada.eval("burst.close()");
  assert.deepEqual(reader.errors, []);
});
