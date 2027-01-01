// Dedicated long run. Keep ordinary CI on the short smoke path.
process.env.HEARTH_CALL_MS = '7200000';
await import('./smoke.test.mjs');
