// Find the latest full-length runs, ignoring the short CI probes.
import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';

export function verdict(state, last, now = Date.now()) {
  if (state === 'failed' || state === 'passed') return state;
  if (!Number.isFinite(Date.parse(last)) || now - Date.parse(last) > 150000) return 'stale';
  return 'running';
}

export function reports(base) {
  const found = [];
  for (const name of existsSync(base) ? readdirSync(base) : []) {
    const chat = name.startsWith('soak-');
    if (!chat && !name.startsWith('call-')) continue;
    const path = join(base, name, chat ? 'status.json' : 'events.jsonl');
    if (!existsSync(path)) continue;
    const raw = readFileSync(path, 'utf8').trim();
    if (!raw) continue;
    if (chat) {
      const run = JSON.parse(raw);
      if (run.quick || run.duration !== 28800000) continue;
      const last = run.finished || run.last?.time || run.started;
      found.push({kind:'chat', path, started:run.started, last, state:verdict(run.state,last),
        samples:run.samples, outages:run.outages, restarts:run.restarts,
        heapMiB:run.last?.heapMiB, growthMiB:run.growthMiB, freshLogin:run.freshLogin, error:run.error});
    } else {
      const events = raw.split(/\r?\n/).map(line => JSON.parse(line));
      if (events[0].duration !== 7200000) continue;
      const last = events.at(-1).time;
      found.push({kind:'call', path, started:events[0].time, last, state:verdict(events.at(-1).state,last),
        samples:events.filter(e=>e.state==='sample').length});
    }
  }
  found.sort((a,b) => Date.parse(b.started) - Date.parse(a.started));
  return ['chat','call'].map(kind => found.find(r => r.kind === kind) ?? {kind, state:'missing'});
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const results = reports(join(import.meta.dirname,'artifacts'));
  console.log(JSON.stringify(results,null,2));
  if (results.some(r => ['failed','stale','missing'].includes(r.state))) process.exitCode = 1;
  else if (results.some(r => r.state === 'running')) process.exitCode = 2;
}
