<script>
  import { onMount } from 'svelte';

  // Live connection numbers for the voice call, refreshed every 2 seconds while shown.
  let { voice } = $props();
  let s = $state(null);

  onMount(() => {
    let alive = true;
    const tick = async () => {
      const next = await voice.stats().catch(() => null);
      if (alive) s = next;
    };
    tick();
    const t = setInterval(tick, 2000);
    return () => {
      alive = false;
      clearInterval(t);
    };
  });

  const ms = (v) => (v == null ? '—' : `${Math.round(v)} ms`);
  const pct = (v) => (v == null ? '—' : `${v < 10 ? v.toFixed(1) : Math.round(v)}%`);
  const grade = (ping) => (ping == null ? '' : ping < 80 ? 'good' : ping < 200 ? 'ok' : 'bad');
</script>

<div class="stats" role="tooltip">
  <div class="title">Voice connection</div>
  <dl>
    <dt>Ping</dt><dd class={grade(s?.ping)}>{ms(s?.ping)}</dd>
    <dt>Packet loss (in)</dt><dd class:bad={s?.inLoss > 5}>{pct(s?.inLoss)}</dd>
    <dt>Packet loss (out)</dt><dd class:bad={s?.outLoss > 5}>{pct(s?.outLoss)}</dd>
    <dt>Jitter</dt><dd>{ms(s?.jitter)}</dd>
  </dl>
  <p>Ping is the round trip to the voice server. Loss "in" is voice you receive; "out" is yours that the server reports lost.</p>
</div>

<style>
  .stats {
    position: absolute;
    bottom: calc(100% + 6px);
    left: 8px;
    width: 230px;
    z-index: 20;
    background: var(--bg-0);
    border: 1px solid var(--bg-3);
    border-radius: 8px;
    padding: 10px 12px;
    box-shadow: 0 8px 24px rgb(0 0 0 / 0.5);
    font-size: 13px;
  }
  .title { font-weight: 700; margin-bottom: 6px; }
  dl { display: grid; grid-template-columns: 1fr auto; gap: 4px 12px; margin: 0; }
  dt { color: var(--text-2); }
  dd { margin: 0; text-align: right; font-variant-numeric: tabular-nums; }
  .good { color: var(--ok); }
  .ok { color: var(--warn); }
  .bad { color: var(--danger); }
  p { color: var(--text-3); font-size: 11px; line-height: 1.4; margin: 8px 0 0; }
</style>
