<script>
  import { isVideo } from '../lib/embeds.js';
  import { previewText } from '../lib/markdown.js';
  import { authorName, nameOf } from '../lib/directory.svelte.js';
  import Avatar from './Avatar.svelte';
  import Icon from './Icon.svelte';

  // Header button + popover listing a channel's pinned messages.
  let { pins, retentionDays, canPin, onJump, onUnpin } = $props();

  let open = $state(false);
  let el;

  function fmtDate(ms) {
    return new Date(ms).toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' });
  }

  function unpin(m) {
    const old = retentionDays > 0 && Date.now() - m.createdAt > retentionDays * 86_400_000;
    if (old && !confirm(`This message is older than ${retentionDays} days, so it will be deleted for good soon after you unpin it. Unpin anyway?`)) return;
    onUnpin(m);
  }
</script>

<svelte:window
  onpointerdown={(e) => open && el && !el.contains(e.target) && !e.target.closest?.('dialog') && (open = false)}
  onkeydown={(e) => e.key === 'Escape' && (open = false)} />

<div class="pins" bind:this={el}>
  <button class="toggle" class:active={open} title="Pinned messages" aria-expanded={open} onclick={() => (open = !open)}>
    <Icon name="pin" size={18} />
    {#if pins.length}<span class="count">{pins.length}</span>{/if}
  </button>

  {#if open}
    <div class="panel" role="dialog" aria-label="Pinned messages">
      <h2>Pinned messages</h2>
      <div class="list">
        {#each pins as m (m.id)}
          <div class="pin">
            <div class="top">
              <Avatar id={m.authorId} name={m.author} />
              <strong>{authorName(m)}</strong>
              <time>{fmtDate(m.createdAt)}</time>
              <div class="btns">
                <button class="jump" onclick={() => { open = false; onJump(m.id); }}>Jump</button>
                {#if canPin}
                  <button class="icon" title="Unpin" onclick={() => unpin(m)}><Icon name="x" size={14} /></button>
                {/if}
              </div>
            </div>
            {#if m.content}<p>{previewText(m.content)}</p>{/if}
            <!-- svelte-ignore a11y_media_has_caption -->
            {#if m.fileName}<a href={m.imageUrl} download={m.fileName}>Download <bdi>{m.fileName}</bdi></a>{:else if m.imageUrl && isVideo(m.imageUrl)}<video src={m.imageUrl} controls preload="metadata"></video>{:else if m.imageUrl}<img src={m.imageUrl} alt="pinned attachment from {authorName(m)}" loading="lazy" />{/if}
            <div class="by">Pinned by {nameOf(m.pinnedBy)} on {fmtDate(m.pinnedAt)}</div>
          </div>
        {:else}
          <div class="empty">
            <Icon name="pin" size={28} />
            <p>No pinned messages yet.{#if canPin} Hover a message and click the pin to keep it here.{/if}</p>
          </div>
        {/each}
      </div>
      {#if retentionDays}
        <footer>Pinned messages are kept forever. Everything else is deleted after {retentionDays} days.</footer>
      {/if}
    </div>
  {/if}
</div>

<style>
  .pins { position: relative; }
  .toggle {
    position: relative;
    display: flex;
    align-items: center;
    background: none;
    color: var(--text-2);
    padding: 6px;
    border-radius: 6px;
  }
  .toggle:hover, .toggle.active { color: var(--text-0); background: var(--bg-3); }
  .count {
    position: absolute;
    right: -2px;
    bottom: -2px;
    min-width: 16px;
    height: 16px;
    padding: 0 4px;
    border-radius: 8px;
    background: var(--accent);
    color: white;
    font-size: 10px;
    font-weight: 700;
    line-height: 16px;
    text-align: center;
  }
  .panel {
    position: absolute;
    right: 0;
    top: calc(100% + 8px);
    z-index: 20;
    width: 420px;
    max-height: min(560px, 75vh);
    display: flex;
    flex-direction: column;
    background: var(--bg-1);
    border: 1px solid var(--bg-4);
    border-radius: 10px;
    box-shadow: 0 8px 30px rgb(0 0 0 / 0.5);
    overflow: hidden;
  }
  h2 { margin: 0; padding: 12px 16px; font-size: 15px; border-bottom: 1px solid var(--bg-3); }
  .list { overflow-y: auto; padding: 8px; display: flex; flex-direction: column; gap: 8px; }
  .pin { background: var(--bg-2); border: 1px solid var(--bg-3); border-radius: 8px; padding: 10px 12px; }
  .top { display: flex; align-items: center; gap: 8px; }
  .top :global(.avatar) { width: 24px; height: 24px; font-size: 11px; }
  .top time { color: var(--text-3); font-size: 12px; }
  .btns { margin-left: auto; display: flex; gap: 4px; align-items: center; opacity: 0; }
  .pin:hover .btns, .pin:focus-within .btns { opacity: 1; }
  .jump { font-size: 12px; padding: 3px 8px; border-radius: 4px; background: var(--bg-4); }
  .jump:hover { background: var(--accent); color: white; }
  p { margin: 6px 0 0; white-space: pre-wrap; word-wrap: break-word; line-height: 1.4; font-size: 14px; }
  img, video { display: block; margin-top: 6px; max-width: 100%; max-height: 180px; border-radius: 6px; }
  .by { margin-top: 6px; font-size: 11px; color: var(--text-3); }
  .empty { text-align: center; color: var(--text-2); padding: 28px 24px; }
  .empty p { font-size: 13px; }
  footer { padding: 8px 16px; font-size: 12px; color: var(--text-3); border-top: 1px solid var(--bg-3); }
</style>
