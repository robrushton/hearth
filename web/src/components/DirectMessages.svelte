<script>
  // The sidebar's direct messages: recent ones, newest first, and a + to
  // start one with anybody on the server.
  import Avatar from './Avatar.svelte';
  import Icon from './Icon.svelte';
  import { nameOf } from '../lib/directory.svelte.js';
  import { isUnread } from '../lib/unread.js';

  let { dms, users, me, online, selectedId, serverMuted = false, onSelect, onOpen } = $props();

  let picking = $state(false);
  let filter = $state('');
  let el = $state();

  // One without messages (new, or all of them expired) only shows while it's open.
  const shown = $derived(dms.filter((d) => d.lastAt || d.id === selectedId).sort((a, b) => (b.lastAt ?? 0) - (a.lastAt ?? 0)));
  const people = $derived(users
    .filter((u) => u.id !== me.id && nameOf(u.id).toLowerCase().includes(filter.trim().toLowerCase()))
    .sort((a, b) => online.includes(b.id) - online.includes(a.id)));

  const them = (d) => d.dm.find((p) => p.id !== me.id)?.id;
  function pick(id) {
    picking = false;
    onOpen(id);
  }
</script>

<svelte:window onpointerdown={(e) => picking && !el?.contains(e.target) && (picking = false)} />

<div class="dms" bind:this={el}>
  <div class="head">
    <span>Direct messages</span>
    <button class="icon" title="New direct message" aria-expanded={picking} onclick={() => { picking = !picking; filter = ''; }}><Icon name="plus" size={14} /></button>
  </div>
  {#if picking}
    <div class="picker" role="dialog" aria-label="New direct message">
      <!-- svelte-ignore a11y_autofocus -->
      <input bind:value={filter} placeholder="Find someone" aria-label="Find someone" autofocus
        onkeydown={(e) => { if (e.key === 'Escape') picking = false; else if (e.key === 'Enter' && people.length) pick(people[0].id); }} />
      <div class="people">
        {#each people as u (u.id)}
          <button onclick={() => pick(u.id)}><Avatar id={u.id} /><span class="name">{nameOf(u.id)}</span>
            {#if online.includes(u.id)}<span class="dot" title="Online"></span>{/if}</button>
        {:else}
          <p>{filter ? 'Nobody by that name.' : "There's nobody else here yet."}</p>
        {/each}
      </div>
    </div>
  {/if}
  {#each shown as d (d.id)}
    {@const count = isUnread(d) && d.id !== selectedId ? d.mentions ?? 0 : 0}
    <button class="dm" class:active={d.id === selectedId} class:unread={count > 0} class:muted={d.muted || serverMuted} onclick={() => onSelect(d)}
      aria-label="Direct message with {d.name}{count ? `, ${count} unread` : ''}">
      <Avatar id={them(d)} /><span class="name">{d.name}</span>
      {#if d.muted}<Icon name="bell-off" size={12} />{/if}
      {#if count}<span class="badge">{count > 99 ? '99+' : count}</span>
      {:else if online.includes(them(d))}<span class="dot" title="Online"></span>{/if}
    </button>
  {/each}
</div>

<style>
  .dms { position: relative; margin-bottom: 8px; }
  .head { display: flex; align-items: center; justify-content: space-between; padding: 10px 4px 4px 8px; font-size: 12px; font-weight: 600; text-transform: uppercase; letter-spacing: 0.02em; color: var(--text-2); }
  .dm, .people button { display: flex; align-items: center; gap: 8px; width: 100%; background: none; color: var(--text-2); text-align: left; padding: 5px 8px; border-radius: 4px; font-size: 14px; }
  .dm:hover, .people button:hover { background: var(--bg-3); color: var(--text-1); }
  .dm.active { background: var(--bg-4); color: var(--text-0); }
  .dm.unread { color: var(--text-0); font-weight: 600; }
  .dm.muted:not(.active) { opacity: 0.55; }
  .name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .dot { width: 8px; height: 8px; border-radius: 50%; background: var(--ok, #3ba55d); flex: none; }
  .badge { min-width: 16px; height: 16px; padding: 0 5px; box-sizing: border-box; border-radius: 8px; background: var(--danger); color: #fff; font-size: 11px; font-weight: 700; line-height: 16px; text-align: center; flex: none; }
  .picker { position: absolute; z-index: 10; left: 4px; right: 4px; top: 34px; background: var(--bg-1); border: 1px solid var(--bg-4); border-radius: 8px; padding: 8px; box-shadow: 0 8px 30px rgb(0 0 0 / 0.5); }
  .picker input { width: 100%; box-sizing: border-box; }
  .people { max-height: 260px; overflow-y: auto; margin-top: 6px; }
  .people p { margin: 8px; color: var(--text-3); font-size: 13px; }
</style>
