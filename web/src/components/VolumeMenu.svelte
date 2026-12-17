<script>
  import Avatar from './Avatar.svelte';
  // Popover with per-person volume sliders. Opened by right-clicking a person
  // (sidebar or call tile) or the speaker button on their tile.
  let { menu, voice, onClose } = $props(); // menu = { name, x, y }

  let el;
  const v = $derived(voice.volumeOf(menu.name));
  const sharing = $derived(voice.participants.find((p) => p.identity === menu.name)?.sharing ?? false);

  // keep the popover on screen
  let pos = $state({ left: 0, top: 0 });
  $effect(() => {
    const w = el?.offsetWidth ?? 260;
    const h = el?.offsetHeight ?? 200;
    pos = {
      left: Math.min(menu.x, innerWidth - w - 8),
      top: Math.min(menu.y, innerHeight - h - 8),
    };
  });

  function onWindowPointer(e) {
    if (el && !el.contains(e.target)) onClose();
  }
</script>

<svelte:window onpointerdown={onWindowPointer} onkeydown={(e) => e.key === 'Escape' && onClose()} />

<div class="menu" bind:this={el} style:left="{pos.left}px" style:top="{pos.top}px" role="dialog" aria-label="Volume for {menu.name}">
  <div class="who"><Avatar name={menu.name} />{menu.name}</div>

  {@render slider('User volume', 'voice', v.voice)}
  {@render slider(sharing ? 'Stream volume' : 'Stream volume (when they share)', 'stream', v.stream)}

  <div class="foot">
    <span class="hint">Saved for {menu.name} everywhere</span>
    <button class="reset" disabled={v.voice === 1 && v.stream === 1}
      onclick={() => { voice.setVolume(menu.name, 'voice', 1); voice.setVolume(menu.name, 'stream', 1); }}>Reset</button>
  </div>
</div>

{#snippet slider(label, kind, value)}
  <label>
    <span class="row"><span>{label}</span><strong>{Math.round(value * 100)}%</strong></span>
    <input type="range" min="0" max="200" step="1" value={Math.round(value * 100)}
      style:--fill="{value * 50}%"
      oninput={(e) => voice.setVolume(menu.name, kind, e.currentTarget.valueAsNumber / 100)} />
  </label>
{/snippet}

<style>
  .menu {
    position: fixed;
    z-index: 20;
    width: 260px;
    background: var(--bg-1);
    border: 1px solid var(--bg-4);
    border-radius: 10px;
    padding: 12px;
    box-shadow: 0 8px 30px rgb(0 0 0 / 0.5);
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .who { display: flex; align-items: center; gap: 8px; font-weight: 700; color: var(--text-0); }
  .who :global(.avatar) { width: 26px; height: 26px; font-size: 12px; }
  label { display: flex; flex-direction: column; gap: 6px; font-size: 13px; }
  .row { display: flex; justify-content: space-between; color: var(--text-2); }
  .row strong { color: var(--text-0); font-variant-numeric: tabular-nums; }
  .foot { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  .hint { font-size: 11px; color: var(--text-3); }
  .reset { font-size: 12px; padding: 4px 10px; }
</style>
