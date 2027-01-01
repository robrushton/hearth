import test from 'node:test';
import assert from 'node:assert/strict';
import { soak, evaluate } from './soak.mjs';

test('a missing sampling window or sustained heap growth fails the soak', () => {
  const samples = Array.from({length:10}, () => ({gapMs:60000,heapMiB:10}));
  samples[5].heapMiB = 90;
  assert.equal(evaluate(samples,60000,32).growthMiB,0);
  samples[9].gapMs = 240000;
  assert.throws(() => evaluate(samples,60000,32), /interrupted/);
  samples[9].gapMs = 60000;
  samples[8].heapMiB = samples[9].heapMiB = 50;
  assert.throws(() => evaluate(samples,60000,32), /growth/);
});

test('unchanged tab recovers offline messages, pins and a server restart like a fresh login', async () => {
  const report = await soak({quick:true});
  assert.equal(report.state,'passed');
  assert.equal(report.restarts,1);
  assert.equal(report.outages,2);
  assert.equal(report.freshLogin,true);
});

test('stalled runs cannot be mistaken for a final pass', async () => {
  const {verdict} = await import('./stability-status.mjs');
  const time = '2027-01-01T00:00:00Z';
  const now = Date.parse(time) + 160000;
  assert.equal(verdict('sample',time,now), 'stale');
  assert.equal(verdict('running',time,now-30000), 'running');
  assert.equal(verdict('failed',time,now), 'failed');
  assert.equal(verdict('passed',time,now), 'passed');
});
