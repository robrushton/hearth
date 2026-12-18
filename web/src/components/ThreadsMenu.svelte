<script>
  import Icon from './Icon.svelte';
  import { showsUnread } from '../lib/unread.js';

  // Header button + popover listing a channel's threads, newest first.
  let { threads, onOpen } = $props();

  let open = $state(false);
  let el;
  const unread = $derived(threads.filter((t) => showsUnread(t)).length);
</script>

<svelte:window
  onpointerdown={(e) => open && el && !el.contains(e.target) && (open = false)}
  onkeydown={(e) => e.key === 'Escape' && (open = false)} />

<div class="threads" bind:this={el}>
  <button class="toggle" class:active={open} title="Threads" aria-expanded={open} onclick={() => (open = !open)}>
    <Icon name="thread" size={18} />
    {#if unread}<span class="count">{unread}</span>{/if}
  </button>

  {#if open}
    <div class="panel" role="dialog" aria-label="Threads">
      <h2>Threads</h2>
      <div class="list">
        {#each [...threads].sort((a, b) => b.id - a.id) as t (t.id)}
          <button class="thread" class:unread={showsUnread(t)} onclick={() => { open = false; onOpen(t); }}>
            <Icon name="thread" size={14} /> <span>{t.name}</span>
          </button>
        {:else}
          <div class="empty">
            <Icon name="thread" size={28} />
            <p>No threads yet. Hover a message and click the speech bubble to start one.</p>
          </div>
        {/each}
      </div>
    </div>
  {/if}
</div>

<style>
  .threads { position: relative; }
  .toggle { position: relative; display: flex; align-items: center; background: none; color: var(--text-2); padding: 6px; border-radius: 6px; }
  .toggle:hover, .toggle.active { color: var(--text-0); background: var(--bg-3); }
  .count {
    position: absolute; right: -2px; bottom: -2px; min-width: 16px; height: 16px; padding: 0 4px; border-radius: 8px;
    background: var(--accent); color: white; font-size: 10px; font-weight: 700; line-height: 16px; text-align: center;
  }
  .panel {
    position: absolute; right: 0; top: calc(100% + 8px); z-index: 20; width: 340px; max-height: min(480px, 70vh);
    display: flex; flex-direction: column; background: var(--bg-1); border: 1px solid var(--bg-4); border-radius: 10px;
    box-shadow: 0 8px 30px rgb(0 0 0 / 0.5); overflow: hidden;
  }
  h2 { margin: 0; padding: 12px 16px; font-size: 15px; border-bottom: 1px solid var(--bg-3); }
  .list { overflow-y: auto; padding: 6px; display: flex; flex-direction: column; gap: 2px; }
  .thread { display: flex; align-items: center; gap: 8px; padding: 8px 10px; border-radius: 6px; background: none; color: var(--text-2); text-align: left; font-size: 14px; }
  .thread span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .thread:hover { background: var(--bg-3); color: var(--text-1); }
  .thread.unread { color: var(--text-0); font-weight: 600; }
  .empty { text-align: center; color: var(--text-2); padding: 24px; }
  .empty p { font-size: 13px; }
</style>
