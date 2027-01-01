// Keep the reader in the same tab and document throughout the run.
import { appendFileSync, existsSync, mkdirSync, mkdtempSync, writeFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';
import { join } from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import assert from 'node:assert/strict';
import { startServer, launchBrowser } from './harness.mjs';

const ready = "document.querySelector('main textarea') && !!document.querySelector('.dot.on')";
const rows = "[...document.querySelectorAll('main article[data-id]')].map(el=>Number(el.dataset.id))";
const ids = page => page.eval('return ' + rows);
const mib = bytes => Math.round(bytes / 1048576 * 10) / 10;

export function evaluate(samples, interval, budget) {
  const heaps = samples.map(s => s.heapMiB);
  const mid = values => [...values].sort((a,b) => a-b)[Math.floor(values.length / 2)];
  const n = Math.max(1, Math.floor(heaps.length / 5));
  const growthMiB = mid(heaps.slice(-n)) - mid(heaps.slice(0,n));
  const maxGapMs = Math.max(...samples.map(s => s.gapMs));
  assert.ok(maxGapMs < interval + 90000, 'sampling interrupted, check system sleep or stalls');
  assert.ok(growthMiB <= budget, 'retained JS heap growth exceeded ' + budget + ' MiB');
  return {growthMiB, peakMiB:Math.max(...heaps), maxGapMs};
}

async function compare(page, channel, expected, pin) {
  const last = expected.at(-1);
  await page.waitFor(ready + ' && ' + rows + '.at(-1) === ' + last, {what:'latest message'});
  const visible = await ids(page);
  assert.deepEqual(visible, expected.slice(-50));
  await page.waitFor(`(await (await fetch('/api/channels')).json()).find(c => c.id === ${channel}).lastRead === ${last}`,
    {what:'persisted read position'});
  await page.click('.pins .toggle');
  await page.waitFor(`document.querySelector('.pins .pin p')?.textContent === '${pin}'`, {what:'offline pin'});
  assert.equal(await page.eval("return document.querySelectorAll('.pins .pin').length"), 1);
  await page.click('.pins .toggle');
  assert.deepEqual(page.errors, []);
}

export async function soak({duration = 8*3600000, interval = 60000, budget = 32, quick = false} = {}) {
  const base = join(import.meta.dirname, 'artifacts');
  mkdirSync(base, {recursive:true});
  const dir = mkdtempSync(join(base, 'soak-'));
  console.log('Stability report', dir);
  const status = {state:'running', pid:process.pid, duration, interval, budget, quick, samples:0, outages:0, restarts:0};
  const save = () => writeFileSync(join(dir, 'status.json'), JSON.stringify(status,null,2));
  save();
  let server, browser, watchdog;
  const samples = [];
  const limit = async job => {
    try {
      return await Promise.race([job, new Promise((_,reject) => {
        watchdog = setTimeout(() => reject(Error('probe stalled')), 90000);
      })]);
    } finally { clearTimeout(watchdog); }
  };
  try {
    server = await startServer({snapshot:true});
    browser = await launchBrowser();
    const writer = await browser.newPage(), reader = await browser.newPage();
    await writer.signUp(server.url, server.setupCode, 'writer', 'Writer');
    const invite = await writer.eval(`return (await (await fetch('/api/invites', {
      method:'POST',headers:{'content-type':'application/json'},body:'{}'})).json()).code`);
    await reader.send('Page.addScriptToEvaluateOnNewDocument', {source:`
      const WS = WebSocket;
      window.WebSocket = class extends WS {
        constructor(...args) {
          super(...args);
          if (this.url.endsWith('/ws')) {
            window.chat = this;
            if (window.cut) this.addEventListener('open', () => this.close());
          }
        }
      };`});
    await reader.signUp(server.url, invite, 'reader', 'Reader');
    await reader.send('Network.enable');
    await reader.waitFor(ready);
    await writer.waitFor(ready);
    const channel = await writer.eval("return (await (await fetch('/api/channels')).json()).find(c=>c.name==='general').id");
    const origin = await reader.eval('return performance.timeOrigin');
    const expected = [];
    const start = Date.now();
    status.started = new Date(start).toISOString();
    if (!quick) status.target = new Date(start + duration).toISOString();
    let previous = start, pin;
    for (let cycle = 0; ; cycle++) {
      if (existsSync(join(dir, 'STOP'))) throw Error('operator stopped run');
      const elapsed = Date.now() - start;
      const final = quick ? cycle === 3 : elapsed >= duration;
      const restart = !status.restarts && (quick ? cycle === 2 : elapsed >= duration / 2);
      const outage = final || (!restart && cycle % 30 === 1);
      await limit((async () => {
        if (restart) {
          const disconnected = Promise.all([reader, writer].map(page =>
            page.waitFor("!document.querySelector('.dot.on')", {what:'server disconnected'})));
          await server.restart();
          await disconnected;
          status.restarts++;
          await Promise.all([reader, writer].map(async page => {
            await page.waitFor(ready, {timeout:25000, what:'server reconnected'});
          }));
        }
        if (outage) {
          await reader.send('Network.emulateNetworkConditions', {offline:true, latency:0, downloadThroughput:0, uploadThroughput:0});
          await reader.eval('window.cut=true; window.chat.close()');
          await reader.waitFor("!document.querySelector('.dot.on')", {what:'offline reader'});
        }
        let marker, id;
        for (let i = 0; i < 6; i++) {
          marker = 'probe-' + cycle + '-' + i;
          await writer.send_(marker);
          id = await writer.waitFor(`[...document.querySelectorAll('main article[data-id]')].find(e =>
            e.innerText.includes('${marker}'))?.dataset.id`, {what:'saved probe'});
          assert.ok(Number(id) > (expected.at(-1) ?? 0));
          expected.push(Number(id));
        }
        if (outage) {
          await writer.eval(`const ws = new WebSocket(location.origin.replace('http','ws')+'/ws');
            await new Promise(r => ws.onopen=r);
            if (args[0]) ws.send(JSON.stringify({type:'pin',messageId:args[0],on:false}));
            ws.send(JSON.stringify({type:'pin',messageId:args[1],on:true}));
            ws.onmessage = e => { if (JSON.parse(e.data).message?.pinnedAt) ws.close(); };`, pin?.id, Number(id));
          pin = {id:Number(id), marker};
          await writer.waitFor(`(await (await fetch('/api/channels/${channel}/pins')).json())[0]?.id === ${id}`);
          assert.ok(!(await ids(reader)).includes(Number(id)));
          await reader.eval('window.cut=false');
          await reader.send('Network.emulateNetworkConditions', {offline:false, latency:0, downloadThroughput:-1, uploadThroughput:-1});
          await compare(reader, channel, expected, marker);
          status.outages++;
        }
        await reader.waitFor(rows + '.at(-1) === ' + id, {what:'probe delivery'});
        const list = await ids(reader);
        assert.ok(list.length <= 200 && list.length >= Math.min(50, expected.length));
        assert.deepEqual(list, expected.slice(-list.length));
        assert.equal(await reader.eval('return performance.timeOrigin'), origin, 'unexpected reload');
        assert.deepEqual([...reader.errors,...writer.errors], []);
        await reader.send('HeapProfiler.collectGarbage');
        const heap = await reader.send('Runtime.getHeapUsage');
        const {nodes} = await reader.send('Memory.getDOMCounters');
        const now = Date.now();
        const sample = {time:new Date(now).toISOString(), cycle, gapMs:now-previous, id:Number(id),
          rows:list.length, nodes, heapMiB:mib(heap.usedSize), outage, restart};
        previous = now;
        samples.push(sample);
        appendFileSync(join(dir, 'samples.jsonl'), JSON.stringify(sample)+'\n');
        Object.assign(status,{samples:samples.length,last:sample});
        save();
      })());
      if (final) break;
      if (!quick) await sleep(Math.max(0, interval - (Date.now()-start-elapsed)));
    }
    await limit((async () => {
      const fresh = await browser.newPage();
      await fresh.goto(server.url);
      await fresh.waitFor("!!document.querySelector('input[type=password]')");
      await fresh.fill('Username','reader');
      await fresh.fill('Password','correct horse 1');
      await fresh.click('button[type=submit]','Sign in');
      await compare(fresh, channel, expected, pin.marker);
      assert.deepEqual(await ids(fresh), await ids(reader));
    })());
    Object.assign(status,evaluate(samples,interval,budget),{freshLogin:true, state:'passed'});
    return status;
  } catch (error) {
    status.state = 'failed';
    status.error = error.message;
    throw error;
  } finally {
    try {
      await Promise.all([browser?.close(), server?.stop()]);
    } catch (error) {
      status.state = 'failed';
      status.cleanupError = error.message;
      throw error;
    } finally {
      status.finished = new Date().toISOString();
      save();
    }
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) console.log(await soak());
