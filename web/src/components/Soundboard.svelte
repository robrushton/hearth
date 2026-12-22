<script>
  import { nameOf } from '../lib/directory.svelte.js';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api.js';
  import { P } from '../lib/perms.js';
  import { board, setBoardVolume, playLocal, decodeFile, clipToWav, previewBuffer, MAX_SECONDS } from '../lib/soundboard.svelte.js';

  // anchor: the rect of the button that opened it; the panel sits above it.
  let { me, voice, anchor, onClose } = $props();

  const isAdmin = $derived((me.perms & P.ADMIN) !== 0);
  const allowed = $derived((me.perms & P.SOUNDBOARD) !== 0 || isAdmin);
  const inVoice = $derived(voice.status === 'connected');
  let error = $state('');
  let panel;

  const style = $derived.by(() => {
    const w = Math.min(360, innerWidth - 16);
    const left = Math.max(8, Math.min(anchor.left + anchor.width / 2 - w / 2, innerWidth - w - 8));
    return `left:${left}px; bottom:${innerHeight - anchor.top + 8}px; width:${w}px`;
  });

  async function play(s) {
    error = '';
    if (!inVoice) return playLocal(s); // not in a call: just a preview
    try {
      await api.playSound(s.id);
    } catch (e) {
      if (e.status !== 429) error = e.message;
    }
  }
  async function remove(s) {
    if (!confirm(`Delete the sound "${s.name}"? Anyone using it as an entrance or exit sound goes back to the chime.`)) return;
    try {
      await api.deleteSound(s.id);
    } catch (e) {
      error = e.message;
    }
  }

  // ---------- adding a sound ----------
  let adding = $state(false);
  let file = $state(null);
  let decoded = $state(null);
  let start = $state(0);
  let name = $state('');
  let emoji = $state('');
  let busy = $state(false);
  let stopPreview = null;
  const length = $derived(decoded ? Math.min(decoded.duration - start, MAX_SECONDS) : 0);
  const tooLong = $derived(decoded && decoded.duration > MAX_SECONDS + 0.05);

  async function pick(e) {
    error = '';
    decoded = null;
    file = e.currentTarget.files?.[0] ?? null;
    if (!file) return;
    if (!name) name = file.name.replace(/\.[^.]+$/, '').replace(/[_-]+/g, ' ').slice(0, 32);
    try {
      decoded = await decodeFile(file);
      start = 0;
    } catch {
      error = "That file isn't audio this app can read.";
      file = null;
    }
  }
  function preview() {
    stopPreview?.();
    stopPreview = previewBuffer(decoded, start, length);
  }
  async function upload(e) {
    e.preventDefault();
    if (!decoded) return;
    busy = true;
    error = '';
    try {
      // Short files go up as they are; long ones (or big ones) as the chosen clip.
      const asIs = !tooLong && file.size <= 1 << 20;
      const blob = asIs ? file : clipToWav(decoded, start, length);
      await api.uploadSound(blob, name.trim(), emoji.trim(), Math.round((asIs ? decoded.duration : length) * 1000));
      adding = false;
      file = decoded = null;
      name = emoji = '';
    } catch (err) {
      error = err.message;
    } finally {
      busy = false;
    }
  }

  function onDocDown(e) {
    if (panel && !panel.contains(e.target) && !e.target.closest?.('[data-soundboard-toggle]')) onClose();
  }
  $effect(() => () => stopPreview?.());
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && onClose()} />
<svelte:document onpointerdown={onDocDown} />

<div class="board" bind:this={panel} {style} role="dialog" aria-label="Soundboard">
  <header>
    <strong>Soundboard</strong>
    <label class="vol" title="Soundboard volume (only for you)">
      <Icon name="speaker" size={14} />
      <input type="range" min="0" max="1" step="0.05" value={board.volume}
        oninput={(e) => setBoardVolume(e.currentTarget.valueAsNumber)} aria-label="Soundboard volume" />
    </label>
  </header>
  {#if !inVoice}<p class="hint">Join a voice channel to play sounds for everyone. Here they only play for you.</p>{/if}

  {#if board.sounds.length}
    <div class="grid">
      {#each board.sounds as s (s.id)}
        <div class="sound">
          <button class="play" disabled={!allowed} onclick={() => play(s)} title="{s.name} · {(s.millis / 1000).toFixed(1)} s · added by {nameOf(s.uploader)}">
            <span class="emoji">{s.emoji || '🔊'}</span><span class="name">{s.name}</span>
          </button>
          <div class="tools">
            {#if inVoice}<button class="icon" title="Preview (only you hear it)" onclick={() => playLocal(s)}><Icon name="play" size={12} /></button>{/if}
            {#if isAdmin || s.uploader === me.id}
              <button class="icon danger" title="Delete sound" onclick={() => remove(s)}><Icon name="trash" size={12} /></button>
            {/if}
          </div>
        </div>
      {/each}
    </div>
  {:else}
    <p class="hint">No sounds yet.{allowed ? ' Add the first one.' : ''}</p>
  {/if}

  {#if allowed}
    {#if adding}
      <form class="add" onsubmit={upload}>
        <input type="file" accept="audio/*,.mp3,.wav,.ogg,.m4a,.webm" onchange={pick} />
        {#if decoded}
          {#if tooLong}
            <label class="range">
              <span>It's {decoded.duration.toFixed(1)} s long; keep {MAX_SECONDS} s from {start.toFixed(1)} s</span>
              <input type="range" min="0" max={Math.max(0, decoded.duration - MAX_SECONDS)} step="0.1" bind:value={start} />
            </label>
          {:else}
            <span class="len">{decoded.duration.toFixed(1)} s</span>
          {/if}
          <div class="row">
            <input class="emoji-in" bind:value={emoji} placeholder="🔊" maxlength="8" aria-label="Emoji" />
            <input class="grow" bind:value={name} placeholder="Name" maxlength="32" required aria-label="Name" />
            <button type="button" class="icon" title="Preview" onclick={preview}><Icon name="play" size={14} /></button>
          </div>
        {/if}
        <div class="row end">
          <button type="button" onclick={() => { adding = false; file = decoded = null; }}>Cancel</button>
          <button type="submit" class="primary" disabled={busy || !decoded || !name.trim()}>{busy ? 'Uploading…' : 'Add sound'}</button>
        </div>
      </form>
    {:else}
      <button class="add-btn" onclick={() => (adding = true)}><Icon name="plus" size={14} /> Add sound</button>
    {/if}
  {/if}
  {#if error}<p class="error">{error}</p>{/if}
</div>

<style>
  .board {
    position: fixed;
    z-index: 60;
    max-height: 70vh;
    overflow-y: auto;
    background: var(--bg-1);
    border: 1px solid var(--bg-4);
    border-radius: 10px;
    box-shadow: 0 10px 30px rgb(0 0 0 / 0.45);
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  header { display: flex; align-items: center; justify-content: space-between; }
  .vol { display: flex; align-items: center; gap: 6px; color: var(--text-2); }
  .vol input { width: 110px; }
  .hint { margin: 0; color: var(--text-2); font-size: 12px; }
  .grid { display: grid; grid-template-columns: repeat(3, 1fr); gap: 6px; }
  .sound { position: relative; }
  .play {
    width: 100%;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
    padding: 8px 4px;
    border-radius: 8px;
    background: var(--bg-2);
    color: var(--text-1);
    font-size: 12px;
  }
  .play:hover:not(:disabled) { background: var(--bg-3); }
  .play:active:not(:disabled) { transform: scale(0.97); }
  .emoji { font-size: 20px; line-height: 1.2; }
  .name { max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .tools { position: absolute; top: 2px; right: 2px; display: none; gap: 2px; }
  .sound:hover .tools { display: flex; }
  .tools .icon { padding: 3px; border-radius: 4px; background: var(--bg-1); }
  .tools .danger:hover { color: var(--warn); }
  .add-btn { align-self: flex-start; display: flex; align-items: center; gap: 6px; font-size: 13px; }
  .add { display: flex; flex-direction: column; gap: 8px; font-size: 12px; }
  .row { display: flex; gap: 6px; align-items: center; }
  .row.end { justify-content: flex-end; }
  .grow { flex: 1; min-width: 0; }
  .emoji-in { width: 44px; text-align: center; }
  .range { display: flex; flex-direction: column; gap: 4px; color: var(--text-2); }
  .len { color: var(--text-2); }
  .error { margin: 0; color: var(--warn); font-size: 12px; }
</style>
