<script>
  import Avatar from './Avatar.svelte';
  import { nameOf } from '../lib/directory.svelte.js';
  // Popover with per-person volume sliders. Opened by right-clicking a person
  // (sidebar or call tile) or the speaker button on their tile.
  // mod: moderator actions when allowed: { canMove, canKick, serverMuted, inVoice, channels, onMute, onMove, onKick }
  let { menu, voice, mod = null, onClose } = $props(); // menu = { id, x, y }
  let kickArmed = $state(false);

  let el;
  const v = $derived(voice.volumeOf(menu.id));
  const sharing = $derived(voice.participants.find((p) => p.identity === menu.id)?.sharing ?? false);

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

<div class="menu" bind:this={el} style:left="{pos.left}px" style:top="{pos.top}px" role="dialog" aria-label="Volume for {nameOf(menu.id)}">
  <div class="who"><Avatar id={menu.id} />{nameOf(menu.id)}</div>

  {@render slider('User volume', 'voice', v.voice)}
  {@render slider(sharing ? 'Stream volume' : 'Stream volume (when they share)', 'stream', v.stream)}

  <div class="foot">
    <span class="hint">Saved for {nameOf(menu.id)} everywhere</span>
    <button class="reset" disabled={v.voice === 1 && v.stream === 1}
      onclick={() => { voice.setVolume(menu.id, 'voice', 1); voice.setVolume(menu.id, 'stream', 1); }}>Reset</button>
  </div>

  {#if mod && (mod.canMove || mod.canKick)}
    <div class="mod">
      {#if mod.canMove}
        <button onclick={() => { mod.onMute(!mod.serverMuted); onClose(); }}>{mod.serverMuted ? 'Server unmute' : 'Server mute'}</button>
        {#if mod.inVoice && mod.channels.length}
          <label class="move">Move to
            <select onchange={(e) => { const id = Number(e.currentTarget.value); if (id) { mod.onMove(id); onClose(); } }}>
              <option value="">Choose…</option>
              {#each mod.channels as ch (ch.id)}<option value={ch.id}>{ch.name}</option>{/each}
            </select>
          </label>
        {/if}
      {/if}
      {#if mod.canKick}
        <button class="danger" onclick={() => { if (kickArmed) { mod.onKick(); onClose(); } else kickArmed = true; }}>
          {kickArmed ? `Click again to kick ${nameOf(menu.id)}` : 'Kick from server'}</button>
      {/if}
    </div>
  {/if}
</div>

{#snippet slider(label, kind, value)}
  <label>
    <span class="row"><span>{label}</span><strong>{Math.round(value * 100)}%</strong></span>
    <input type="range" min="0" max="200" step="1" value={Math.round(value * 100)}
      style:--fill="{value * 50}%"
      oninput={(e) => voice.setVolume(menu.id, kind, e.currentTarget.valueAsNumber / 100)} />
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
  .mod { display: flex; flex-direction: column; gap: 6px; border-top: 1px solid var(--bg-4); padding-top: 10px; }
  .mod button { text-align: left; font-size: 13px; }
  .mod .danger { color: var(--danger); }
  .move { flex-direction: row; align-items: center; justify-content: space-between; color: var(--text-2); }
  .move select { padding: 4px 6px; background: var(--bg-2); color: var(--text-0); border: 1px solid var(--bg-4); border-radius: 6px; }
</style>
